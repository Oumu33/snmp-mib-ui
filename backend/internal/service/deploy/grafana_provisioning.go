package deploy

// grafana_provisioning.go —— 件⑩关联推广第二半（grafana 数据源）：
// grafana 的数据源不在 grafana.ini 里、走 provisioning 文件。数据源关联
// （component_links，ds_metrics_url / ds_logs_url，旗标型）只落库；部署
// grafana 走到「渲染配置」步时，引擎按该主机上的 active 关联生成
// provisioning/datasources/mibui.yaml 落盘：
//   - systemd 通道：grafana.ini 模板的 provisioning 路径本就指向
//     <deploy_root>/etc/grafana/provisioning，落盘即生效（服务启动时读）。
//   - docker 通道：compose 另把该目录 bind 到 /etc/grafana/provisioning:ro
//     （官方镜像 GF_PATHS_PROVISIONING 缺省即此位），见 stepRenderConfigDocker。
// 无任何关联时不生成、不落盘（如实跳过，不造空文件）。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// grafanaProvisioningPath provisioning 数据源文件落盘路径（双通道同位）。
func (e *Engine) grafanaProvisioningPath() string {
	return fmt.Sprintf("%s/etc/grafana/provisioning/datasources/mibui.yaml", e.cfg.DeployRoot)
}

// grafanaProvisioningDir provisioning 目录（docker 通道 bind 挂载源）。
func (e *Engine) grafanaProvisioningDir() string {
	return fmt.Sprintf("%s/etc/grafana/provisioning", e.cfg.DeployRoot)
}

// grafanaProvisioningContent 按主机上的 active 数据源关联生成 provisioning
// YAML；无关联返回 ok=false。指标源在前且为默认源（grafana 面板主查询面）。
// ：关联目标数据源带 basic 凭据时渲染 basicAuth + secureJsonData 口令
// （渲染瞬间在后端进程内解密）；credBearing=true 表示产物含口令、落盘须 0600。
func (e *Engine) grafanaProvisioningContent(hostID int64) (content string, credBearing bool, ok bool) {
	first := func(field string) (model.ComponentLink, bool) {
		links, err := e.db.ListLinksForField(hostID, "grafana", field)
		if err != nil || len(links) == 0 {
			return model.ComponentLink{}, false
		}
		return links[0], true
	}
	metricsLink, hasMetrics := first("ds_metrics_url")
	logsLink, hasLogs := first("ds_logs_url")
	metrics, logs := "", ""
	if hasMetrics {
		metrics = metricsLink.RenderedURL
	}
	if hasLogs {
		logs = logsLink.RenderedURL
	}
	if metrics == "" && logs == "" {
		return "", false, false
	}
	var b strings.Builder
	b.WriteString("# 由 mibui-fusion 部署引擎按数据源关联生成（禁手改；改关联后重新部署 grafana 生效）\n")
	b.WriteString("apiVersion: 1\n")
	b.WriteString("datasources:\n")
	writeDS := func(name, typ, url string, link model.ComponentLink, isDefault bool) {
		b.WriteString("  - name: " + name + "\n")
		b.WriteString("    type: " + typ + "\n")
		b.WriteString("    access: proxy\n")
		fmt.Fprintf(&b, "    url: %s\n", url)
		if isDefault {
			b.WriteString("    isDefault: true\n")
		}
		if a, has := e.resolveBasicAuthForLink(link, nil); has {
			credBearing = true
			b.WriteString("    basicAuth: true\n")
			fmt.Fprintf(&b, "    basicAuthUser: %s\n", a.User)
			b.WriteString("    secureJsonData:\n")
			fmt.Fprintf(&b, "      basicAuthPassword: %s\n", a.Pass)
		}
		b.WriteString("    editable: false\n")
	}
	if metrics != "" {
		writeDS("VictoriaMetrics", "prometheus", metrics, metricsLink, true)
	}
	if logs != "" {
		writeDS("Loki", "loki", logs, logsLink, false)
	}
	return b.String(), credBearing, true
}

// stepGrafanaProvisioning 渲染配置步的 grafana 附带步：数据源 provisioning
// 有关联才落盘并对账；面板包（PACK2 件二）按后端形态＋同机组件生成。
// 两者都不生成时也返回 detail 并如实注记跳过原因（订单里留痕，不许静默）。
// 落盘失败即整步失败（不许假装已下发）。
func (e *Engine) stepGrafanaProvisioning(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, hostID int64, dockerMode bool) (json.RawMessage, error) {
	detail := map[string]any{}
	putVerifiedMode := func(remote, content string, mode uint32) (map[string]any, error) {
		if err := ch.PutFile(ctx, remote, []byte(content), mode); err != nil {
			return nil, fmt.Errorf("grafana provisioning 落盘失败 %s: %w", remote, err)
		}
		rh, err := ch.RemoteHash(ctx, remote)
		if err != nil {
			return nil, fmt.Errorf("grafana provisioning 远端哈希对账失败 %s: %w", remote, err)
		}
		sum := sha256.Sum256([]byte(content))
		return map[string]any{
			"remote_path":    remote,
			"content_sha256": hex.EncodeToString(sum[:]),
			"remote_sha256":  rh,
		}, nil
	}
	putVerified := func(remote, content string) (map[string]any, error) {
		return putVerifiedMode(remote, content, 0o644)
	}
	content, credBearing, ok := e.grafanaProvisioningContent(hostID)
	if !ok {
		detail["datasources"] = map[string]any{"skipped": "该主机无 grafana 数据源关联（ds_metrics_url/ds_logs_url 均无 active 关联），不生成 provisioning"}
	} else {
		//  硬化②：含口令的 provisioning 落 0600。属主对齐 grafana 模板
		// user（平台 grafana 以 1000:1000 运行、直接读 bind 文件——0600 落给
		// 部署身份时容器读不到，活验实证）；对齐法与数据目录 chown 同源
		// （docker.go 模板 user），失败如实判败。
		mode := uint32(0o644)
		if credBearing {
			mode = 0o600
		}
		one, err := putVerifiedMode(e.grafanaProvisioningPath(), content, mode)
		if err != nil {
			return nil, err
		}
		one["mode"] = fmt.Sprintf("%04o", mode)
		one["credential_bearing"] = credBearing
		if credBearing {
			if tpl, ok := dockerTemplates["grafana"]; ok && tpl.user != "" {
				cr, cerr := ch.Run(ctx, "/bin/chown "+tpl.user+" "+e.grafanaProvisioningPath(), sshx.RunOpts{Timeout: 15 * time.Second})
				if cerr != nil || cr == nil || cr.ExitCode != 0 {
					return nil, fmt.Errorf("grafana provisioning 属主对齐失败（chown %s）: %v", tpl.user, cerr)
				}
				one["owner_aligned"] = tpl.user
			}
		}
		one["note"] = "数据源 provisioning 按该主机 active 关联（ds_metrics_url/ds_logs_url）生成；改关联后重新部署 grafana 生效"
		detail["datasources"] = one
	}
	// 面板包：provider 定义＋面板 JSON 一并下发（同 uid 覆盖，幂等）。
	files, uids, reason := e.grafanaPanelPack(plan, hostID)
	if len(files) == 0 {
		detail["panel_pack"] = map[string]any{"skipped": reason}
	} else {
		base := e.grafanaProvisioningDir()
		// 构成收敛：面板目录为面板包专属，先清旧 JSON 再写本次构成，
		// 组件下线/后端形态变化后不残留过期面板。
		if _, err := ch.Run(ctx, "rm -f "+base+"/dashboards/platform/*.json", sshx.RunOpts{}); err != nil {
			return nil, fmt.Errorf("grafana 面板包旧文件清理失败: %w", err)
		}
		written := []map[string]any{}
		provider, err := putVerified(base+"/dashboards/mibui.yaml", e.grafanaDashboardsProviderContent(dockerMode))
		if err != nil {
			return nil, err
		}
		written = append(written, provider)
		for _, f := range files {
			one, err := putVerified(base+"/"+f.RelPath, f.Content)
			if err != nil {
				return nil, err
			}
			written = append(written, one)
		}
		detail["panel_pack"] = map[string]any{
			"folder":     "平台组件",
			"dashboards": uids,
			"files":      written,
			"note":       "面板数据源经仪表盘变量 DS_METRICS 引用（不写死 uid/地址）；缺组件不带其面板，构成见 dashboards 列表",
		}
	}
	return mustJSONRaw(detail), nil
}
