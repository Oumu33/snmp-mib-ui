// digestfill —— 版本摘要回填工具（14 件批次·件9）：读 version-locks.yaml 台账，对每条未验版本按
// 官方来源下载制品实算 sha256，三对证据（tag 在案 / 资产名在案 / 官方校验物原值=下载实算）一致才把
// 该条翻 verified 并写证据；任何一步不一致或下载失败保持原验态并在 note 写原因。
//
// 用法（在 backend/ 目录下）：
//
//	go run ./cmd/digestfill -dry-run -component vmagent -out digestfill-report.json
//	go run ./cmd/digestfill -component alertmanager,snmp-exporter -version v0.34.0
//
// 只改台账文件；平台数据库经 seedgen 重生成 components.yaml → 服务启动种子重播同步（见 README 件9 节）。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"mibui-fusion/backend/internal/service/digestfill"
)

func main() {
	ledger := flag.String("ledger", "seed/version-locks.yaml", "版本锁定台账路径（默认在 backend/ 目录下运行）")
	dryRun := flag.Bool("dry-run", false, "只下载核验并出报告，不改台账文件")
	component := flag.String("component", "", "只处理这些组件（逗号分隔，如 vmagent,alertmanager；空=全部）")
	version := flag.String("version", "", "只处理这些版本（逗号分隔，v 前缀可有可无；空=全部）")
	out := flag.String("out", "", "JSON 报告输出路径（空=不落文件，只打印汇总）")
	apiBase := flag.String("github-api", "", "GitHub API 基址（空=MIBUI_UPSTREAM_GITHUB_API 或 https://api.github.com）")
	webBase := flag.String("github-web", "", "GitHub 下载基址（空=MIBUI_UPSTREAM_GITHUB_WEB 或 https://github.com）")
	grafanaDL := flag.String("grafana-dl", "", "Grafana 官方门户基址（空=https://dl.grafana.com）")
	influxDL := flag.String("influx-dl", "", "InfluxData 官方门户基址（空=https://dl.influxdata.com）")
	timeout := flag.Duration("timeout", 10*time.Minute, "单次 HTTP 请求超时（含大制品下载）")
	tmpDir := flag.String("tmp", "", "下载临时目录的父目录（空=系统临时目录；结束自动清理）")
	flag.Parse()

	client := &http.Client{Timeout: *timeout, Transport: newTransport()}
	v, err := digestfill.NewVerifier(digestfill.Config{
		APIBase: *apiBase,
		WebBase: *webBase,
		ExternalBases: map[string]string{
			digestfill.BaseGrafanaDL: *grafanaDL,
			digestfill.BaseInfluxDL:  *influxDL,
		},
		Client:  client,
		Token:   strings.TrimSpace(os.Getenv("GITHUB_TOKEN")),
		TempDir: *tmpDir,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "digestfill:", err)
		os.Exit(1)
	}
	rep, runErr := digestfill.Run(digestfill.Options{
		LedgerPath: *ledger,
		DryRun:     *dryRun,
		Components: splitList(*component),
		Versions:   splitList(*version),
	}, v)
	if cerr := v.Close(); cerr != nil {
		fmt.Fprintln(os.Stderr, "digestfill: 临时目录清理失败:", cerr)
	}
	if rep != nil {
		printSummary(rep)
		if *out != "" {
			if err := writeReport(*out, rep); err != nil {
				fmt.Fprintln(os.Stderr, "digestfill: 报告写入失败:", err)
				os.Exit(1)
			}
			fmt.Printf("报告已写入 %s\n", *out)
		}
	}
	if runErr != nil {
		fmt.Fprintln(os.Stderr, "digestfill:", runErr)
		os.Exit(1)
	}
}

// newTransport 可选显式代理（与 upstream 服务同一环境变量 MIBUI_UPSTREAM_PROXY）。
func newTransport() http.RoundTripper {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if p := strings.TrimSpace(os.Getenv("MIBUI_UPSTREAM_PROXY")); p != "" {
		if u, err := url.Parse(p); err == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	return tr
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func printSummary(rep *digestfill.Report) {
	mode := "写回模式"
	if rep.DryRun {
		mode = "dry-run（不改文件）"
	}
	fmt.Printf("台账 %s ｜ %s\n", rep.Ledger, mode)
	s := rep.Summary
	fmt.Printf("候选 %d 条：翻 verified %d ｜ 保持 pending %d ｜ 不支持 %d ｜ 已是 verified 跳过 %d\n",
		s.Candidates, s.Verified, s.Pending, s.Unsupported, s.SkippedVerified)
	for _, e := range rep.Entries {
		detail := e.Reason
		if e.Outcome == digestfill.OutcomeVerified {
			detail = "image_digest=" + e.After.ImageDigest
		}
		fmt.Printf("  [%s] %s %s：%s\n", e.Outcome, e.Component, e.Version, detail)
	}
	if rep.Written {
		fmt.Println("台账已写回（只改上述条目的 image_digest/digest_pending/verify_status/note 四行）")
	} else if !rep.DryRun {
		fmt.Println("台账未改动")
	}
}

func writeReport(p string, rep *digestfill.Report) error {
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, append(b, '\n'), 0o644)
}
