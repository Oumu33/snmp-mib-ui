// runner —— 平台采集轮执行器（对 N 台模拟设备）。
//
// 两种模式：
//
//	runner -mode collect  -profiles corpus/profiles/demo6.yaml -out report.json
//	                       对 profiles 设备群逐台执行必采 OID 集（SPEC 6.3.5 镜像）采集轮，
//	                       输出逐设备结果（JSON + 人读表）。
//	runner -mode parity   -corpus-dir corpus/walks -out parity.json
//	                       回放一致性检验：语料 → 虚拟设备 → 真 gosnmp 全树 walk → 逐项比对
//	                       （round12 验收 2 的交付件）。
//
// 红线三（模拟器验过 ≠ 真机验过）：报告 evidence_class 恒 "simulator"、simulated 恒 true、
// verdict 词表只有 sim_pass/sim_failed；人读输出每行带 SIM 前缀与顶部免责声明。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"

	"mibui-fusion/testbed/simulator/internal/agent"
	"mibui-fusion/testbed/simulator/internal/collection"
	"mibui-fusion/testbed/simulator/internal/corpus"
	"mibui-fusion/testbed/simulator/internal/profiles"
	"mibui-fusion/testbed/simulator/internal/report"
)

// corpusGapNote 厂商语义缺口（随每份报告走——round12 验收 1 的如实登记）。
const corpusGapNote = "厂商语义缺口登记：当前入库语料仅 net-snmp 一类厂商实现语义" +
	"（+ synthetic 边界用例），Cisco/Huawei/H3C/UPS-MIB 等真机语义本机不可得；" +
	"规模基线结论只能表述为「模拟基线下成立 + 形状多样性（非厂商语义多样性）」。"

func main() {
	mode := flag.String("mode", "collect", "collect | parity")
	profilesPath := flag.String("profiles", "", "collect: profiles 文件")
	corpusDir := flag.String("corpus-dir", "corpus/walks", "parity: 语料目录")
	out := flag.String("out", "", "报告 JSON 输出路径（缺省不落盘只打印）")
	tier := flag.String("tier", "access", "collect: 设备档次 core|access（GETBULK max-repetitions 分档）")
	modulesFlag := flag.String("modules", "all", "collect: 逗号分隔模块名，或 all")
	only := flag.String("only", "", "collect: 逗号分隔只测指定设备 name")
	flag.Parse()

	switch *mode {
	case "collect":
		runCollect(*profilesPath, *out, *tier, *modulesFlag, *only)
	case "parity":
		runParity(*corpusDir, *out)
	default:
		fmt.Fprintln(os.Stderr, "runner: 未知 mode "+*mode)
		os.Exit(2)
	}
}

// ---------- collect ----------

func runCollect(profilesPath, outPath, tier, modulesFlag, only string) {
	if profilesPath == "" {
		fatal("collect 需要 -profiles")
	}
	pf, err := profiles.Load(profilesPath)
	fatalIf(err)
	devices := filterDevices(pf.Devices, only)
	mods := selectModules(collection.DefaultModules(), modulesFlag)
	params := collection.Params{MaxRepetitions: collection.MaxRepetitionsForTier(tier), Retries: 1}.WithDefaults()

	rep := report.NewReport("simulator-collection-round", time.Now().UTC().Format(time.RFC3339), map[string]any{
		"tier": tier, "max_repetitions": params.MaxRepetitions,
		"timeout": "2s", "retries": 1, "max_oids": 16,
		"modules": moduleNames(mods),
		"oid_set": "SPEC 6.3.5 必采 OID 集 v1 镜像（41 对象定义）",
	}, corpusGapNote)

	wallStart := time.Now()
	for _, p := range devices {
		dr := collectDevice(p, mods, params)
		rep.Devices = append(rep.Devices, *dr)
		rep.Summary.PDUsSent += sumPDUs(dr)
		rep.Summary.InstancesTotal += sumInstances(dr)
		switch dr.Verdict {
		case report.VerdictSimPass:
			rep.Summary.SimPass++
		default:
			rep.Summary.SimFailed++
		}
	}
	rep.Summary.DevicesTotal = len(rep.Devices)
	rep.Summary.WallMS = time.Since(wallStart).Milliseconds()

	writeOut(outPath, rep)
	printHumanCollect(rep)
}

func collectDevice(p agent.Personality, mods []collection.Module, params collection.Params) *report.DeviceResult {
	dr := &report.DeviceResult{Name: p.Name, Address: fmt.Sprintf("127.0.0.1:%d", p.Port), Simulated: true}
	f, err := corpus.Load(p.Corpus)
	fatalIf(err)
	dr.Corpus = report.CorpusEcho{
		ID: f.Meta.CorpusID, Firmware: f.Meta.Firmware, CapturedAt: f.Meta.CapturedAt,
		Provenance: f.Meta.Provenance, VendorSemantic: f.Meta.VendorSemantic,
		Sanitized: f.Meta.Sanitized, Varbinds: len(f.Varbinds),
	}
	if p.IfClone > 0 {
		dr.Corpus.ShapeNote = fmt.Sprintf("if_clone=%d（形状装置：接口行克隆，值原样；非厂商语义仿真）", p.IfClone)
	}

	// 引擎侧装配（同 profiles 源；采集走真 UDP）
	dev, err := agent.BuildDevice(p, f)
	fatalIf(err)
	srv := &agent.Server{}
	srv.Register(dev)
	fatalIf(srv.Start())
	defer srv.Close()

	g := &gosnmp.GoSNMP{
		Target: "127.0.0.1", Port: uint16(p.Port), Transport: "udp",
		Community: p.Community, Version: gosnmp.Version2c,
		Timeout: params.Timeout, Retries: params.Retries,
		MaxOids: params.MaxOids, MaxRepetitions: uint32(params.MaxRepetitions),
	}
	if err := g.Connect(); err != nil {
		dr.Verdict = report.VerdictSimFailed
		dr.Note = "connect: " + err.Error()
		return dr
	}
	defer g.Conn.Close()

	failed := false
	for _, m := range mods {
		mr := collection.CollectModule(g, m, params)
		if len(mr.Errors) > 0 {
			failed = true
		}
		dr.Modules = append(dr.Modules, *mr)
	}
	if failed {
		dr.Verdict = report.VerdictSimFailed
	} else {
		dr.Verdict = report.VerdictSimPass
	}
	return dr
}

func sumPDUs(d *report.DeviceResult) int {
	n := 0
	for _, m := range d.Modules {
		n += m.PDUsSent
	}
	return n
}

func sumInstances(d *report.DeviceResult) int {
	n := 0
	for _, m := range d.Modules {
		n += m.Instances
	}
	return n
}

func printHumanCollect(rep *report.Report) {
	fmt.Println("==================================================================")
	fmt.Println("  " + report.Disclaimer)
	fmt.Println("==================================================================")
	fmt.Printf("采集轮（模拟器）：设备 %d 台 | tier=%v | 模块 %v\n",
		rep.Summary.DevicesTotal, rep.Params["tier"], rep.Params["modules"])
	for _, d := range rep.Devices {
		fmt.Printf("\n[%s] %s ← %s (fw=%s captured_at=%s)\n",
			strings.ToUpper(d.Verdict), d.Name, d.Address, d.Corpus.Firmware, d.Corpus.CapturedAt)
		if d.Corpus.ShapeNote != "" {
			fmt.Printf("      %s\n", d.Corpus.ShapeNote)
		}
		for _, m := range d.Modules {
			flag := "ok"
			if len(m.Errors) > 0 {
				flag = "ERR: " + strings.Join(m.Errors, "; ")
			} else if m.IsEmptyModule() {
				flag = "空模块（对象 0 实例——数据形态如实显形，非采集失败）"
			}
			fmt.Printf("      %-16s 对象 %d/%d 实例 %-6d PDU 发/收 %d/%d %s%s\n",
				m.Module, m.ObjectsHit, m.ObjectsSpec, m.Instances, m.PDUsSent, m.PDUsReceived, fmtDuration(m.DurationMS), flag)
			if len(m.MissingObjects) > 0 {
				fmt.Printf("      %-16s ↳ 缺失对象: %s\n", "", strings.Join(m.MissingObjects, ", "))
			}
		}
	}
	fmt.Printf("\n汇总: sim_pass=%d sim_failed=%d PDU 发送=%d 实例=%d 墙钟=%s\n",
		rep.Summary.SimPass, rep.Summary.SimFailed, rep.Summary.PDUsSent, rep.Summary.InstancesTotal, fmtDuration(rep.Summary.WallMS))
	fmt.Println("红线重申: 以上全部为模拟器证据（sim_*），不构成真机验收证据。")
	if rep.CorpusGap != "" {
		fmt.Println("缺口登记: " + rep.CorpusGap)
	}
}

func fmtDuration(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000)
}

// ---------- parity ----------

func runParity(corpusDir, outPath string) {
	files, err := corpus.LoadDir(corpusDir)
	fatalIf(err)

	portBase := 10361
	parities := make([]*collection.ParityCheck, 0, len(files))
	allPass := true
	for i, f := range files {
		pc := collection.RunParity(f, portBase+i)
		parities = append(parities, pc)
		if !pc.Pass {
			allPass = false
		}
	}
	rep := report.NewReport("simulator-parity-check", time.Now().UTC().Format(time.RFC3339), map[string]any{
		"corpus_dir": corpusDir,
		"method":     "语料→虚拟设备→真 gosnmp 全树 BulkWalk 逐项比对 + noSuchInstance/endOfMibView 探针",
	}, corpusGapNote)

	type parityWrap struct {
		Parities []*collection.ParityCheck `json:"parities"`
		AllPass  bool                      `json:"all_pass"`
	}
	wrap := parityWrap{Parities: parities, AllPass: allPass}

	fmt.Println("==================================================================")
	fmt.Println("  " + report.Disclaimer)
	fmt.Println("==================================================================")
	for _, pc := range parities {
		state := "SIM-PASS"
		if !pc.Pass {
			state = "SIM-FAIL"
		}
		fmt.Printf("[%s] %s: 语料 %d 项 ↔ 回放 %d 项，逐项一致 %d（fw=%s captured_at=%s）%s\n",
			state, pc.CorpusID, pc.Varbinds, pc.Walked, pc.Matched, pc.Firmware, pc.CapturedAt, fmtDuration(pc.DurationMS))
		for _, mm := range pc.Mismatches {
			fmt.Println("        ✗ " + mm)
		}
		fmt.Printf("        探针: 标量漏.0=%s | 末尾 GETNEXT=%s\n", pc.ProbeScalarDot0, pc.ProbeGetNextEnd)
	}
	if allPass {
		fmt.Println("回放一致性: 全部语料逐项一致（SIM-PASS × " + fmt.Sprint(len(parities)) + "）——round12 验收 2 达成")
	} else {
		fmt.Println("回放一致性: 存在不一致项——见上 ✗ 明细")
	}

	// parity 报告 JSON：顶层报告 + 明细
	payload := struct {
		*report.Report
		Parity any `json:"parity"`
	}{rep, wrap}
	writeOut(outPath, payload)
	if !allPass {
		os.Exit(1)
	}
}

// ---------- 公共 ----------

func writeOut(outPath string, v any) {
	if outPath == "" {
		return
	}
	data, err := json.MarshalIndent(v, "", "  ")
	fatalIf(err)
	fatalIf(os.WriteFile(outPath, append(data, '\n'), 0644))
	fmt.Printf("报告已落盘: %s（evidence_class=simulator）\n", outPath)
}

func moduleNames(mods []collection.Module) []string {
	out := make([]string, len(mods))
	for i, m := range mods {
		out[i] = m.Name
	}
	return out
}

func selectModules(all []collection.Module, flagVal string) []collection.Module {
	if flagVal == "all" || flagVal == "" {
		return all
	}
	want := map[string]bool{}
	for _, n := range strings.Split(flagVal, ",") {
		want[strings.TrimSpace(n)] = true
	}
	var out []collection.Module
	for _, m := range all {
		if want[m.Name] {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		fatal("-modules 没有匹配项（可用: " + strings.Join(moduleNames(all), ",") + "）")
	}
	return out
}

func filterDevices(all []agent.Personality, only string) []agent.Personality {
	if only == "" {
		return all
	}
	want := map[string]bool{}
	for _, n := range strings.Split(only, ",") {
		want[strings.TrimSpace(n)] = true
	}
	var out []agent.Personality
	for _, p := range all {
		if want[p.Name] {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		fatal("-only 没有匹配到任何设备")
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "runner: "+msg)
	os.Exit(1)
}

func fatalIf(err error) {
	if err != nil {
		fatal(err.Error())
	}
}
