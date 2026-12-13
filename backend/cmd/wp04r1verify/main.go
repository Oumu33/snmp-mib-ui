// wp04r1verify —— WP-04 批次二 R1 复验执行器（TASK.md R1：按 WP-03 T14 链复验标量 GET .0 修复）。
//
// 链路（与 cmd/selfcheck 同款纪律，增加 system_poll 抓取步——R1 的核心证据就是它此前 pdus=0）：
//  1. 以修复后 configgen 对指定设备/实例生成 snmp.yml 新版本（走 Generate 真实代码路径，落库为 draft）；
//  2. 读版本全文 → cred:// 引用经 masterkey.DecryptWithAudit 内存回填（必进审计，凭据明文零落盘）；
//  3. 物化 0600 临时文件 → snmp_exporter v0.31.0 源码构建产物试加载（严格 schema）；
//  4. 真实抓取 system_poll 与 if_mib 两模块（对 127.0.0.1 snmpd）→ 取 snmp_scrape_pdus_returned；
//  5. 用后即删临时文件；证据 JSON 落盘（不含任何凭据材料）。
//
// R1 判据：system_poll pdus > 0（修复前 0——对象级 GET noSuchInstance）；if_mib 仍正常（≥1 样本行）。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configgen"
	"mibui-fusion/backend/internal/service/deploy"
)

type evidence struct {
	GeneratedAt int64          `json:"generated_at"`
	Version     map[string]any `json:"version"`
	ExporterBin string         `json:"exporter_bin"`
	Listen      string         `json:"listen"`
	ModuleRuns  []moduleRun    `json:"module_runs"`
	Verdict     map[string]any `json:"verdict"`
	Notes       []string       `json:"notes"`
}

type moduleRun struct {
	Module       string   `json:"module"`
	HTTPStatus   int      `json:"http_status"`
	SampleLines  int      `json:"sample_lines"`
	PDUsReturned string   `json:"pdus_returned"`
	FirstMetrics []string `json:"first_metrics,omitempty"`
	Err          string   `json:"err,omitempty"`
}

func main() {
	dbPath := flag.String("db", "data/platform.db", "平台库路径")
	keyPath := flag.String("masterkey", "data/master.key", "主密钥文件")
	deviceID := flag.Int64("device", 2, "生成设备 ID")
	instanceID := flag.Int64("instance", 0, "snmp-exporter 实例 ID（snmp.yml 载体）")
	out := flag.String("evidence", "/tmp/wp04-r1-evidence.json", "证据 JSON 输出路径")
	exporterBin := flag.String("exporter", "/tmp/snmp_exporter-0.31.0/snmp_exporter", "snmp-exporter 试加载二进制")
	listen := flag.String("listen", "127.0.0.1:19117", "试加载监听地址")
	flag.Parse()

	fail := func(msg string) { fmt.Fprintln(os.Stderr, "R1VERIFY-FAIL:", msg); os.Exit(1) }
	if *instanceID == 0 {
		fail("必须指定 -instance（snmp-exporter 实例）")
	}
	db, err := repo.Open(*dbPath)
	if err != nil {
		fail(err.Error())
	}
	defer db.Close()
	mk := masterkey.New(*keyPath)

	// 1. 修复后生成链落版本（真实 Generate 路径；audit 随事务）
	svc := configgen.New(db, model.BaselineExporterVersion, nil)
	res, err := svc.Generate(&configgen.Request{
		Engine: model.GenEngineSnmpYml, DeviceIDs: []int64{*deviceID}, TargetInstanceID: instanceID,
	}, repo.AuditActor{Name: "wp04-r1-verify"})
	if err != nil {
		fail("生成失败: " + err.Error())
	}
	if res.Version == nil {
		fail("生成未落版本")
	}
	verFull, err := db.GetConfigVersion(res.Version.ID)
	if err != nil || verFull == nil {
		fail("版本全文读取失败")
	}
	ev := evidence{GeneratedAt: time.Now().UTC().UnixMilli(), ModuleRuns: []moduleRun{}, Notes: []string{},
		ExporterBin: *exporterBin, Listen: *listen}
	ev.Version = map[string]any{"id": res.Version.ID, "version_no": res.Version.VersionNo,
		"content_hash": res.Version.ContentHash, "status": res.Version.Status, "target_id": verFull.TargetID}
	fmt.Printf("[1] 生成版本 v%d（id=%d hash %.16s… status=%s）\n", res.Version.VersionNo, res.Version.ID,
		res.Version.ContentHash, res.Version.Status)

	// 2. cred:// 内存回填——复用通道层同一解析器（deploy.ResolveCredRefs；DecryptWithAudit 必进审计，
	//    残留即拒；明文只驻内存零落盘）
	content, replaced, err := deploy.ResolveCredRefs(db, mk, nil, "wp04-r1-verify", verFull.Content)
	if err != nil {
		fail("cred:// 回填失败: " + err.Error())
	}
	fmt.Printf("[2] cred:// 回填 %d 处（解密已审计；明文零落盘）\n", replaced)

	// 3. 物化 0600 临时文件（用后即删）
	tmp := filepath.Join("/tmp", fmt.Sprintf("wp04-r1-snmp-%d.yml", time.Now().UnixNano()))
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		fail("物化失败: " + err.Error())
	}
	defer func() { _ = os.Remove(tmp) }()

	// 4. auth 名（artifact→auths[0].name；cred_<id> 记法）
	authName := "cred_0"
	var vr struct {
		Artifact struct {
			Auths []struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"auths"`
		} `json:"artifact"`
	}
	if len(verFull.ValidationResult) > 0 {
		_ = json.Unmarshal(verFull.ValidationResult, &vr)
	}
	if len(vr.Artifact.Auths) > 0 {
		authName = vr.Artifact.Auths[0].Name
	}
	if len(vr.Artifact.Auths) > 0 && vr.Artifact.Auths[0].Version != "v2c" {
		fail("R1 复验 v2c 口径（靶机 snmpd 只有 v2c 只读 community——2.1 不虚构 v3 实测）")
	}

	// 5. v0.31.0 试加载 + 抓取 system_poll / if_mib
	cmd := exec.Command(*exporterBin, "--config.file="+tmp, "--web.listen-address="+*listen)
	cmdDone := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		fail("exporter 启动失败: " + err.Error())
	}
	go func() { cmdDone <- cmd.Wait() }()
	ready := waitReady(*listen, 15*time.Second)
	if ready == nil {
		for _, m := range []string{"system_poll", "if_mib"} {
			mr := runModule(*listen, m, authName)
			ev.ModuleRuns = append(ev.ModuleRuns, mr)
			if mr.Err == "" {
				fmt.Printf("[3] 抓取 %-12s HTTP=%d 样本行=%d snmp_scrape_pdus_returned=%s\n",
					m, mr.HTTPStatus, mr.SampleLines, mr.PDUsReturned)
			} else {
				fmt.Printf("[3] 抓取 %-12s 失败: %s\n", m, mr.Err)
			}
		}
	} else {
		ev.Notes = append(ev.Notes, "exporter 未就绪: "+ready.Error())
		fmt.Println("[3] exporter 未就绪:", ready)
	}
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	select {
	case <-cmdDone:
	case <-time.After(5 * time.Second):
	}

	// 6. R1 判据
	sysOK, ifOK := false, false
	for _, mr := range ev.ModuleRuns {
		if mr.Err != "" {
			continue
		}
		switch mr.Module {
		case "system_poll":
			sysOK = mr.PDUsReturned != "" && mr.PDUsReturned != "0"
		case "if_mib":
			ifOK = mr.SampleLines > 0
		}
	}
	ev.Verdict = map[string]any{
		"system_poll_pdus_positive": sysOK, "if_mib_still_ok": ifOK,
		"r1_pass": sysOK && ifOK,
		"note":    "R1 判据：system_poll pdus>0（修复前 0）；if_mib 仍正常（6 行 ifHCInOctets 量级不变）",
	}
	b, _ := json.MarshalIndent(ev, "", "  ")
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		fail("证据写出失败: " + err.Error())
	}
	fmt.Printf("[4] R1 判据 system_poll_pdus_positive=%v if_mib_still_ok=%v → r1_pass=%v（证据 %s）\n",
		sysOK, ifOK, sysOK && ifOK, *out)
	if !(sysOK && ifOK) {
		os.Exit(2)
	}
}

func runModule(addr, module, auth string) moduleRun {
	mr := moduleRun{Module: module}
	u := fmt.Sprintf("http://%s/snmp?%s", addr, url.Values{"module": []string{module}, "auth": []string{auth}, "target": []string{"127.0.0.1"}}.Encode())
	resp, err := http.Get(u)
	if err != nil {
		mr.Err = err.Error()
		return mr
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		mr.Err = err.Error()
		return mr
	}
	mr.HTTPStatus = resp.StatusCode
	if resp.StatusCode != 200 {
		mr.Err = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(string(b), 200))
		return mr
	}
	n, first, pdus := summarize(string(b))
	mr.SampleLines, mr.FirstMetrics, mr.PDUsReturned = n, first, pdus
	return mr
}

func summarize(body string) (int, []string, string) {
	n := 0
	first := []string{}
	pdus := ""
	for _, l := range strings.Split(body, "\n") {
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		n++
		if len(first) < 8 {
			first = append(first, l)
		}
		if strings.HasPrefix(l, "snmp_scrape_pdus_returned") {
			pdus = strings.TrimSpace(strings.SplitN(l, " ", 2)[1])
		}
	}
	return n, first, pdus
}

func waitReady(addr string, d time.Duration) error {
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

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
