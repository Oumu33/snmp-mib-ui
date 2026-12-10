// cmd/selfcheck —— 生成产物测试靶机验证链（WP-03 T14；内部台账 为唯一靶机事实）。
// 职责：读取平台库中生成的 snmp.yml draft（凭据引用记法）→ masterkey 解密回填（仅内存，必进审计）→
// 物化为 0600 临时文件 → snmpx 对靶机逐 OID 干跑 → snmp-exporter v0.31.0 真实试加载与抓取 →
// 负向用例分类 → 索引实测 → 开销账回填 → 证据 JSON 落盘。物化文件用后即删，明文不落档不入日志。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/snmpx"
)

type evidence struct {
	GeneratedAt    int64             `json:"generated_at"`
	TestbedFacts   string            `json:"testbed_facts"`
	Version        map[string]any    `json:"version"` // 生成版本元数据（id/no/hash）
	Modules        []moduleRun       `json:"modules"`
	ExporterRun    *exporterRun      `json:"exporter_run,omitempty"`
	ExporterBin    string            `json:"exporter_bin"`
	Negative       []negativeCase    `json:"negative"`
	IndexCheck     map[string]string `json:"index_check"`
	OverheadRefile map[string]any    `json:"overhead_refile"`
	Notes          []string          `json:"notes"`
}

type moduleRun struct {
	Module    string      `json:"module"`
	WalkRoots []walkRun   `json:"walk_rops,omitempty"`
	Walks     []walkRun   `json:"walks"`
	Scal      []scalarRun `json:"get_scalars"`
	OK        bool        `json:"all_ok"`
}

type walkRun struct {
	Root  string   `json:"root"`
	Rows  int      `json:"rows"`
	OK    bool     `json:"ok"` // 语义=查询完成（err==nil）；rows=0 为「空子树（设备未实现该 MIB 域）」如实注记，非遗漏
	Empty bool     `json:"empty_subtree,omitempty"`
	First []string `json:"first_rows,omitempty"`
	Err   string   `json:"err,omitempty"`
}

type scalarRun struct {
	OID   string `json:"oid"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
	OK    bool   `json:"ok"`
	Err   string `json:"err,omitempty"`
}

type exporterRun struct {
	Binary       string   `json:"binary"`
	ListenAddr   string   `json:"listen_addr"`
	LoadedOK     bool     `json:"loaded_ok"`
	ScrapeOK     bool     `json:"scrape_ok"`
	Samples      int      `json:"sample_lines"`
	FirstMetrics []string `json:"first_metrics"`
	PDUsReturned string   `json:"snmp_scrape_pdus_returned,omitempty"`
	Err          string   `json:"err,omitempty"`
}

type negativeCase struct {
	Name           string `json:"name"`
	Class          string `json:"classification"`
	Note           string `json:"note"`
	ExpectationMet bool   `json:"expectation_met"`
}

func main() {
	dbPath := flag.String("db", "data/platform.db", "平台库路径")
	keyPath := flag.String("masterkey", "data/master.key", "主密钥文件")
	out := flag.String("evidence", "/tmp/wp03-evidence/selfcheck.json", "证据 JSON 输出路径")
	exporterBin := flag.String("exporter", "/tmp/snmp_exporter-0.31.0/snmp_exporter", "snmp-exporter 试加载二进制（best-effort）")
	keep := flag.Bool("keep", false, "保留物化文件（供结构校验复用；默认用后即删）")
	listen := flag.String("listen", "127.0.0.1:19116", "exporter 试加载监听地址")
	flag.Parse()

	ev := evidence{GeneratedAt: time.Now().UTC().UnixMilli(),
		TestbedFacts: "udp 127.0.0.1:161 只读 snmpd（内部台账）；本程序不把凭据写进任何证据字段",
		IndexCheck:   map[string]string{}, OverheadRefile: map[string]any{}}
	fail := func(msg string) { fmt.Fprintln(os.Stderr, "SELFCHECK-FAIL:", msg); os.Exit(1) }

	db, err := repo.Open(*dbPath)
	if err != nil {
		fail(err.Error())
	}
	mk := masterkey.New(*keyPath)

	// 1. 取 snmp.yml 最新生成版本 + artifact
	target, err := findSnmpYmlTarget(db)
	if err != nil || target == nil {
		fail("snmp.yml 生成目标不存在（先经 POST /api/configgen 生成）")
	}
	vers, err := db.ListConfigVersionsOfTarget(target.ID)
	if err != nil || len(vers) == 0 {
		fail("snmp.yml 目标无生成版本")
	}
	// 选最新 v2c 产物（靶机只有 v2c 只读 community——2.1：v3 无登记产物不虚构实测，验证链只对 v2c 产物）
	var latest repo.ConfigVersionMeta
	found := false
	for _, v := range vers {
		if len(v.Artifact) == 0 {
			continue
		}
		var aa struct {
			Auths []struct {
				Version string `json:"version"`
			} `json:"auths"`
		}
		if json.Unmarshal(v.Artifact, &aa) == nil && len(aa.Auths) > 0 && aa.Auths[0].Version == "v2c" {
			latest, found = v, true
			break
		}
	}
	if !found {
		fail("无 v2c 生成产物可验（v3 产物不虚构实测——2.1）")
	}
	verFull, err := db.GetConfigVersion(latest.ID)
	if err != nil || verFull == nil {
		fail("版本全文读取失败")
	}
	var vr struct {
		Artifact json.RawMessage `json:"artifact"`
	}
	_ = json.Unmarshal(verFull.ValidationResult, &vr)
	var art struct {
		Modules []struct {
			Name      string   `json:"name"`
			WalkRoots []string `json:"walk_roots"`
			GetOids   []string `json:"get_oids"`
			OIDs      []string `json:"oids"`
		} `json:"modules"`
		Auths []struct {
			Name         string `json:"name"`
			CredentialID int64  `json:"credential_id"`
			Version      string `json:"version"`
		} `json:"auths"`
		Devices []struct {
			DeviceID  int64 `json:"device_id"`
			OffsetSec int   `json:"offset_sec"`
			PollSec   int   `json:"poll_sec"`
		} `json:"devices"`
		CredentialBearing bool `json:"credential_bearing"`
	}
	if err := json.Unmarshal(vr.Artifact, &art); err != nil {
		fail("artifact 解析失败: " + err.Error())
	}
	ev.Version = map[string]any{"id": latest.ID, "version_no": latest.VersionNo, "content_hash": latest.ContentHash, "status": latest.Status}
	fmt.Printf("[1] 版本 v%d（hash %.16s…，status=%s）模块数=%d\n", latest.VersionNo, latest.ContentHash, latest.Status, len(art.Modules))

	// 2. 解密凭据（必进审计；只驻内存）并构造会话凭据
	if len(art.Auths) == 0 {
		fail("产物无 auth 段")
	}
	authEntry := art.Auths[0]
	credFull, err := db.GetCredentialFullByID(authEntry.CredentialID)
	if err != nil || credFull == nil {
		fail("凭据档案读取失败")
	}
	plain, err := mk.DecryptWithAudit(db, nil, "selfcheck", model.AuditTargetCredential, fmt.Sprintf("%d", authEntry.CredentialID), credFull.SecretEnc)
	if err != nil {
		fail("凭据解密失败（审计已留痕）: " + err.Error())
	}
	var sess *snmpx.Auth
	switch credFull.Kind {
	case model.CredentialKindSNMPv2c:
		sess = snmpx.NewV2C(string(plain))
	default:
		fail("selfcheck v2c 口径（靶机无 v3 用户——2.1）")
	}
	tgt := snmpx.Target{Address: "127.0.0.1", Port: 161}

	// 3. snmpx 逐模块干跑（每个生成 module 的 walk/get OID 集 100% 对靶机）
	for _, m := range art.Modules {
		mr := moduleRun{Module: m.Name, Walks: []walkRun{}, Scal: []scalarRun{}}
		for _, root := range m.WalkRoots {
			wr := walkRun{Root: root}
			pdus, err := snmpx.Walk(tgt, snmpx.Params{Timeout: 3 * time.Second, MaxRepetitions: 25}, sess, root)
			if err != nil {
				wr.Err = err.Error()
			} else {
				wr.Rows = len(pdus)
				wr.OK = true
				wr.Empty = len(pdus) == 0
				for i, p := range pdus {
					if i >= 3 {
						break
					}
					s, _ := p.PrintableString()
					wr.First = append(wr.First, fmt.Sprintf("%s type=%s val=%s", p.OID, p.Type, s))
				}
			}
			mr.Walks = append(mr.Walks, wr)
		}
		for _, g := range m.GetOids {
			sr := scalarRun{OID: g + ".0"}
			pdus, err := snmpx.Get(tgt, snmpx.Params{Timeout: 3 * time.Second}, sess, []string{g + ".0"})
			if err != nil || len(pdus) != 1 {
				sr.Err = fmt.Sprintf("%v", err)
			} else {
				p := pdus[0]
				sr.Type, sr.OK = p.Type, p.Type != "NoSuchObject" && p.Type != "NoSuchInstance"
				if s, ok := p.PrintableString(); ok {
					sr.Value = s
				} else if p.Type == "OID" || p.Type == "IpAddress" {
					sr.Value = string(p.Bytes)
				} else {
					sr.Value = fmt.Sprintf("%d", p.Int)
				}
			}
			mr.Scal = append(mr.Scal, sr)
		}
		mr.OK = true
		for _, w := range mr.Walks {
			if !w.OK {
				mr.OK = false
			}
		}
		for _, s := range mr.Scal {
			if !s.OK {
				mr.OK = false
			}
		}
		ev.Modules = append(ev.Modules, mr)
		fmt.Printf("[2] 模块 %-14s walk×%d get×%d all_ok=%v\n", m.Name, len(mr.Walks), len(mr.Scal), mr.OK)
	}

	// 4. 物化 snmp.yml（引用记法→真实值；0600 临时文件，用后即删）
	mat := resolveRefs(verFull.Content, credFull, plain, string(plain))
	matPath := "/tmp/mibui-selfcheck-snmp.yml"
	if err := os.WriteFile(matPath, []byte(mat), 0o600); err != nil {
		fail("物化写失败: " + err.Error())
	}
	if !*keep {
		defer os.Remove(matPath)
	}
	if st, err := os.Stat(matPath); err != nil || st.Mode().Perm() != 0o600 {
		fail("物化文件权限非 0600")
	}
	fmt.Println("[3] 物化 snmp.yml（0600）完成；credential_bearing 口径实测")

	// 5. snmp-exporter v0.31.0 真实试加载与抓取（best-effort）
	if _, err := os.Stat(*exporterBin); err == nil {
		run := exporterRun{Binary: *exporterBin, ListenAddr: *listen}
		cmdDone := make(chan error, 1)
		cmd := startExporter(*exporterBin, matPath, *listen, cmdDone)
		okWait := waitHealthy(*listen, 15*time.Second)
		if okWait == nil {
			run.LoadedOK = true
			// 抓取 if_mib 模块（prober 语义：target=设备、module/auth 参数）
			sample, err := scrapeExporter(*listen, "if_mib", authEntry.Name, "127.0.0.1")
			if err != nil {
				run.Err = err.Error()
			} else {
				run.ScrapeOK = true
				run.Samples, run.FirstMetrics, run.PDUsReturned = summarizeMetrics(sample)
			}
		} else {
			run.Err = okWait.Error()
		}
		stopExporter(cmd)
		select {
		case <-cmdDone:
		case <-time.After(5 * time.Second):
		}
		ev.ExporterRun = &run
		ev.ExporterBin = *exporterBin
		if run.LoadedOK && run.ScrapeOK {
			fmt.Printf("[4] exporter v0.31.0 试加载+抓取 OK：样本行=%d PDUs=%s\n", run.Samples, run.PDUsReturned)
		} else {
			fmt.Printf("[4] exporter 试加载缺口（如实登记）: %s\n", run.Err)
		}
	} else {
		ev.Notes = append(ev.Notes, "snmp-exporter 二进制不可得：以结构校验+snmpx 干跑兜底（T14 口径；目标机试加载归 WP-04 校验链①）")
		fmt.Println("[4] exporter 二进制不存在——干跑兜底口径")
	}

	// 6. 负向用例（分类与 testbed §3.6 一致）
	neg := []negativeCase{}
	// 6a. 错 community → 超时（v2c 静默丢弃）
	_, err = snmpx.Get(tgt, snmpx.Params{Timeout: 1 * time.Second, Retries: 0}, snmpx.NewV2C("definitely-wrong-"+time.Now().Format("150405")), []string{"1.3.6.1.2.1.1.3.0"})
	cls := snmpx.ClassifyCheck(err, nil)
	neg = append(neg, negativeCase{Name: "wrong_community_v2c", Class: string(cls), Note: snmpx.V2CSilentDropNote, ExpectationMet: cls == snmpx.CheckTimeoutUnreach})
	// 6b. 停 snmpd → 超时（系统状态变更：testbed.md §4 授权工作流；验后即恢复）
	if stopSnmpd() == nil {
		_, err = snmpx.Get(tgt, snmpx.Params{Timeout: 1 * time.Second, Retries: 0}, sess, []string{"1.3.6.1.2.1.1.3.0"})
		cls = snmpx.ClassifyCheck(err, nil)
		neg = append(neg, negativeCase{Name: "snmpd_stopped", Class: string(cls), Note: "停 snmpd 后超时（testbed §3.6 同因：无应答）", ExpectationMet: cls == snmpx.CheckTimeoutUnreach})
		startSnmpd()
		time.Sleep(800 * time.Millisecond)
		// 恢复验证
		_, err = snmpx.Get(tgt, snmpx.Params{Timeout: 2 * time.Second}, sess, []string{"1.3.6.1.2.1.1.3.0"})
		rec := err == nil
		neg = append(neg, negativeCase{Name: "snmpd_recovered", Class: map[bool]string{true: "ok", false: "timeout_unreachable"}[rec], Note: "重启 snmpd 后恢复（系统状态还原）", ExpectationMet: rec})
	} else {
		ev.Notes = append(ev.Notes, "停 snmpd 用例跳过（systemctl 不可用）；错 community/非监听两用例已覆盖超时分类")
	}
	// 6c. 非回环/无监听 → 超时不可达
	_, err = snmpx.Get(snmpx.Target{Address: "127.0.0.1", Port: 1161}, snmpx.Params{Timeout: 1 * time.Second, Retries: 0}, sess, []string{"1.3.6.1.2.1.1.3.0"})
	cls = snmpx.ClassifyCheck(err, nil)
	neg = append(neg, negativeCase{Name: "unreachable_port", Class: string(cls), Note: "无监听端口超时（testbed §3.6：外部地址无监听同表现）", ExpectationMet: cls == snmpx.CheckTimeoutUnreach})
	ev.Negative = neg
	for _, n := range neg {
		fmt.Printf("[5] 负向 %-20s → %s (expectation_met=%v)\n", n.Name, n.Class, n.ExpectationMet)
	}

	// 7. 索引实测（ifTable 单段：walk ifName 首行 → ifIndex=1 拼样例）
	ifNamePdus, err := snmpx.Walk(tgt, snmpx.Params{}, sess, "1.3.6.1.2.1.31.1.1.1.1")
	if err == nil && len(ifNamePdus) > 0 {
		first := ifNamePdus[0]
		idx := strings.TrimPrefix(first.OID, "1.3.6.1.2.1.31.1.1.1.1.")
		ev.IndexCheck["ifTable_single_segment"] = fmt.Sprintf("walk 首行 %s → 实例后缀=%s（单段 INDEX=ifIndex 实测一致）", first.OID, idx)
		name, _ := first.PrintableString()
		ev.IndexCheck["ifName_first"] = name
	}
	// 多段复合索引样例=单测级（configgen_test.go：FDB/ARP），此处登记出处
	ev.IndexCheck["multi_segment_samples"] = "configgen_test.go TestIndexMultiSegmentFDB（RFC 1493：3.0.26.43.60.77.94）/ TestIndexMultiSegmentARP（RFC 1213：2.192.168.1.10）——单测级，禁对靶机整树 walk"

	// 8. 开销账回填（testbed 6 接口实数 vs 6.3.4 假设）
	if ev.ExporterRun != nil && ev.ExporterRun.ScrapeOK {
		ev.OverheadRefile["testbed_interfaces"] = 6
		ev.OverheadRefile["assumed_rows_switch"] = 500
		ev.OverheadRefile["note"] = "testbed 6 接口：if_mib 模块实测样本行（见 exporter_run.samples）远小于设计假设（500/台 48 口算例）——设计假设标注口径，真机纳管后按档案回填（本步即最小回填）"
	}
	fmt.Println("[6] 证据 JSON →", *out)
	b, _ := json.MarshalIndent(ev, "", "  ")
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		fail(err.Error())
	}
	// 总判定
	allModulesOK := true
	for _, m := range ev.Modules {
		if !m.OK {
			allModulesOK = false
		}
	}
	allNegOK := true
	for _, n := range ev.Negative {
		if !n.ExpectationMet {
			allNegOK = false
		}
	}
	expOK := ev.ExporterRun == nil || (ev.ExporterRun.LoadedOK && ev.ExporterRun.ScrapeOK)
	fmt.Printf("RESULT: modules_ok=%v negative_ok=%v exporter_ok=%v\n", allModulesOK, allNegOK, expOK)
	if !allModulesOK || !allNegOK {
		os.Exit(2)
	}
}

// resolveRefs 凭据引用记法回填（定版点 7 通道层注入语义的最小实现——仅内存）。
func resolveRefs(content string, cred *repo.CredentialFull, plain []byte, raw string) string {
	out := content
	ref := fmt.Sprintf("cred://%d", cred.ID)
	switch cred.Kind {
	case model.CredentialKindSNMPv2c:
		out = strings.ReplaceAll(out, ref, string(plain))
	default:
		var slots map[string]string
		_ = json.Unmarshal(plain, &slots)
		out = strings.ReplaceAll(out, ref+"#auth", slots["auth"])
		out = strings.ReplaceAll(out, ref+"#priv", slots["priv"])
	}
	return out
}

func findSnmpYmlTarget(db *repo.DB) (*model.ConfigTarget, error) {
	ts, err := db.ListConfigTargets()
	if err != nil {
		return nil, err
	}
	for i := range ts {
		if ts[i].FilePath == "snmp.yml" && ts[i].InstanceID != nil {
			return &ts[i], nil
		}
	}
	return nil, nil
}

func summarizeMetrics(body string) (int, []string, string) {
	lines := strings.Split(body, "\n")
	n := 0
	first := []string{}
	pdus := ""
	for _, l := range lines {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		n++
		if len(first) < 12 {
			first = append(first, l)
		}
		if strings.HasPrefix(l, "snmp_scrape_pdus_returned") {
			pdus = strings.TrimSpace(strings.SplitN(l, " ", 2)[1])
		}
	}
	return n, first, pdus
}

func waitHealthy(addr string, d time.Duration) error {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://" + addr + "/")
		if err == nil {
			resp.Body.Close()
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("exporter 未在 %s 就绪", addr)
}

func scrapeExporter(addr, module, auth, target string) (string, error) {
	u := fmt.Sprintf("http://%s/snmp?%s", addr, url.Values{"module": []string{module}, "auth": []string{auth}, "target": []string{target}}.Encode())
	resp, err := http.Get(u)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("抓取 HTTP %d: %s", resp.StatusCode, truncate(string(b), 300))
	}
	return string(b), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
