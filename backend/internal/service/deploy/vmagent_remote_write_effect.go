// vmagent_remote_write_effect.go —— REWORK-ASSOC.md 口径二：写入指向真进配置版本/订单，
// 下发后目标机 unit 实际生效的 remoteWrite 以旗标版本为准（硬规矩②：不降级为只改旗标关联行）。
//
// 背景（为何需要专门一个效果步，而不是复用既有 restart/reload）：
//   - vmagent 的 -remoteWrite.url 是启动旗标，不支持 SIGHUP 热加载（只有 -promscrape.config
//     支持；effectReloadVMAgent 走的是那条路，与本件无关）。
//   - vmagent 当前在 systemd 通道的 ExecStart 是"直写形态"（安装/升级时把旗标值静态拼进
//     ExecStart 字符串，见 systemd_unit.go systemdUnitContent 的 direct-form 分支）——单纯
//     下发一个新文件、重启同一个 unit，并不会让新 remoteWrite 值生效，因为 ExecStart 的内容
//     根本没变。必须在生效前重新按模板算一遍 ExecStart、重写 unit 文件、daemon-reload，
//     新值才会被真进程吃到。
//
// 口径：旗标内容的事实源＝本次下发的版本内容（从目标机刚写好的 remote-write.flags 回读，
// 不是重新读一遍 component_links——避免生成与下发之间 component_links 被改动造成版本与
// 下发结果不一致，严格做到"以版本为准覆盖"）。未选写入目的地（urls 为空）时，必须显式把
// 默认值一起清空（不是不设置覆盖项、放行模板里悄悄带的 127.0.0.1 默认目标）。
//
// 已知范围边界（交付面向专线真机验收，不自称"已跑通"）：
//   - 本文件只覆盖 systemd 通道。docker 通道的旗标型配置已有既有机制（effectFlagsDockerRecreate，
//     ）覆盖，走 compose 重建消费，未改动、未新增代码（见 dispatch_exec.go stepDispatchEffect
//     现有 docker 分支）。
//   - unit 重渲染是本文件自成一体的最小复刻（dockerTemplates["vmagent"] 的 direct-form 拼接逻辑），
//     没有复用 systemd_unit.go 的 systemdUnitContent——那个函数签名要的是安装引擎的
//     *model.OrderTargetPlan（Components/ClusterSpec 等一整套字段），下发链路的
//     *model.DispatchTargetPlan 是另一套更窄的 schema，硬凑一个假 OrderTargetPlan 去复用那个函数
//     风险更高；本文件改为直接复刻同一套模板拼接规则（tpl.args + dataContainerPath 替换 +
//     configFlag 替换 + applyArgOverrides），与 systemdUnitContent 的 direct-form 分支逐行对应，
//     两处如有一处改了拼接规则，另一处要同步看。
//   - 不含 unit 文件本身的备份轮转（与 stepSystemdUnit 的既有口径一致：unit 文件走哈希比对，
//     不同才覆盖，没有 .platform-backups 滚动——这是 unit 文件这一类既有的处理方式，非本次新定）。
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// isVMAgentRemoteWriteFlagsFile 识别本次下发是否为「写入指向」旗标目标（与抓取配置的
// prometheus.yml、以及 vmagent_merge.go 覆盖的抓取合并完全是两个目标，互不干扰：
// 抓取配置文件名不会以这个后缀结尾)。docker 通道不走本效果步（已有 effectFlagsDockerRecreate）。
func isVMAgentRemoteWriteFlagsFile(plan *model.DispatchTargetPlan, sl *model.DispatchSlice) bool {
	return plan.ComponentKey == "vmagent" && sl.ContainerName == "" &&
		strings.HasSuffix(sl.FilePath, "remote-write.flags")
}

var remoteWriteFlagLineRe = regexp.MustCompile(`(?m)^-remoteWrite\.url=(.+)$`)

// parseRemoteWriteURLs 从刚落盘的旗标文件内容中逐行抠出 -remoteWrite.url= 的值（不读
// component_links——事实源＝本次下发内容本身，严格「以版本为准」）。
func parseRemoteWriteURLs(content string) []string {
	ms := remoteWriteFlagLineRe.FindAllStringSubmatch(content, -1)
	urls := make([]string, 0, len(ms))
	for _, m := range ms {
		v := strings.TrimSpace(m[1])
		if v != "" {
			urls = append(urls, v)
		}
	}
	return urls
}

// effectVMAgentRemoteWriteRestart 写入指向生效步：回读刚下发的旗标内容 → 按
// dockerTemplates["vmagent"] 模板重新拼 ExecStart（remoteWrite.url 覆盖项强制带上，
// 空集合时显式清掉模板默认的 127.0.0.1 回环目标，不许静默保留）→ unit 内容变化才重写 →
// daemon-reload → systemctl restart（复用既有 effectRestart，含 is-active 两次复核）。
func (e *Engine) effectVMAgentRemoteWriteRestart(ctx context.Context, ch sshx.Channel, plan *model.DispatchTargetPlan, sl *model.DispatchSlice) (json.RawMessage, error) {
	raw, err := ch.FetchFile(ctx, sl.FilePath, 64<<10)
	if err != nil {
		return nil, fmt.Errorf("回读刚下发的写入指向旗标文件失败: %w", err)
	}
	urls := parseRemoteWriteURLs(string(raw))

	tpl, ok := dockerTemplates["vmagent"]
	if !ok {
		return nil, fmt.Errorf("vmagent 模板登记缺失（dockerTemplates），无法重渲染 unit——禁假拼")
	}
	root := e.cfg.DeployRoot
	bin := fmt.Sprintf("%s/bin/vmagent/component-binary", root)
	cfgHostPath := fmt.Sprintf("%s/etc/vmagent/prometheus.yml", root) // 与 resolveTarget 的固定登记名一致（engine.go 6.4.1）

	args := make([]string, 0, len(tpl.args)+1)
	for _, a := range tpl.args {
		if tpl.dataContainerPath != "" {
			a = strings.ReplaceAll(a, tpl.dataContainerPath, fmt.Sprintf("%s/data/vmagent", root))
		}
		args = append(args, a)
	}
	if tpl.configFlag != "" {
		cf := tpl.configFlag
		if tpl.configContainerPath != "" {
			cf = strings.ReplaceAll(cf, tpl.configContainerPath, cfgHostPath)
		}
		args = append(args, cf)
	}
	// remoteWrite.url 覆盖项强制带上（即便 urls 为空）：空集合时 applyArgOverrides 会把
	// 模板默认的 "-remoteWrite.url=http://127.0.0.1:8428/api/v1/write" 一并摘掉、不留
	// 悬空默认目标——不许静默缺省（REWORK-ASSOC.md 口径二硬规矩）。
	overrides := argOverrides{"-remoteWrite.url=": urls}
	auth, authOK := e.writeAuthForField(sl.HostID, "vmagent", "remote_write", nil)
	if authOK {
		overrides["-envflag.enable"] = []string{""}
	}
	args = applyArgOverrides(args, overrides)
	// applyArgOverrides 对 "-envflag.enable"（无 "=" 的裸旗标）会拼成 "-envflag.enable"+""
	// 即原样——与直写形态下既有裸旗标写法一致，无需额外处理。

	envLine := ""
	if authOK {
		envLine = "EnvironmentFile=" + e.vmagentAuthEnvPath() + "\n"
	}
	execStart := bin
	if len(args) > 0 {
		execStart += " " + strings.Join(args, " ")
	}
	unitContent := fmt.Sprintf(`# 由 mibui-fusion 部署引擎生成（禁手改；改关联/配置后重新部署刷新）
[Unit]
Description=mibui-testbed vmagent
After=network.target
Wants=network.target

[Service]
Type=simple
User=mibdeploy
WorkingDirectory=%s/data/vmagent
%sExecStart=%s
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
`, root, envLine, execStart)

	var envDetail map[string]any
	if authOK {
		envBody := vmagentAuthEnvContent(auth)
		if err := ch.PutFile(ctx, e.vmagentAuthEnvPath(), []byte(envBody), 0o600); err != nil {
			return nil, fmt.Errorf("写入指向生效：凭据 env 文件落盘失败: %w", err)
		}
		rh, err := ch.RemoteHash(ctx, e.vmagentAuthEnvPath())
		if err != nil {
			return nil, fmt.Errorf("写入指向生效：凭据 env 文件远端哈希对账失败: %w", err)
		}
		esum := sha256.Sum256([]byte(envBody))
		if rh != hex.EncodeToString(esum[:]) {
			return nil, fmt.Errorf("写入指向生效：凭据 env 文件远端哈希与回填后内容不符（落地不完整）")
		}
		envDetail = map[string]any{"remote_path": e.vmagentAuthEnvPath(), "mode": "0600", "credential_id": auth.CredID}
	}

	unitName := "mibui-vmagent.service"
	dest := "/etc/systemd/system/" + unitName
	sum := sha256.Sum256([]byte(unitContent))
	newHash := hex.EncodeToString(sum[:])
	oldHash, herr := ch.RemoteHash(ctx, dest)
	unitAction := "unchanged"
	if herr != nil || oldHash != newHash {
		stage := fmt.Sprintf("%s/var/unit-stage/%s", root, unitName)
		if err := ch.PutFile(ctx, stage, []byte(unitContent), 0o644); err != nil {
			return nil, fmt.Errorf("写入指向生效：unit 暂存落盘失败: %w", err)
		}
		if rr, err := ch.Run(ctx, fmt.Sprintf("/usr/bin/cp %s %s", stage, dest), sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 15 * time.Second}); err != nil {
			return nil, fmt.Errorf("写入指向生效：unit 落位失败: %w", err)
		} else if rr.ExitCode != 0 {
			return nil, fmt.Errorf("写入指向生效：unit 落位非零退出 %d: %s", rr.ExitCode, strings.TrimSpace(rr.Stderr))
		}
		if rr, err := ch.Run(ctx, "/usr/bin/systemctl daemon-reload", sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 30 * time.Second}); err != nil {
			return nil, fmt.Errorf("写入指向生效：daemon-reload 失败: %w", err)
		} else if rr.ExitCode != 0 {
			return nil, fmt.Errorf("写入指向生效：daemon-reload 非零退出 %d: %s", rr.ExitCode, strings.TrimSpace(rr.Stderr))
		}
		if herr == nil && oldHash != "" {
			unitAction = "updated"
		} else {
			unitAction = "installed"
		}
	}
	// unit 内容未变时（unitAction=unchanged）仍重启：旗标内容来自回读文件，若 unit 哈希
	// 恰好没变说明 remoteWrite 值与上次一致——重启是幂等空操作，不省略以保持口径简单可推理。
	restartDetail, err := e.effectRestart(ctx, ch, unitName)
	if err != nil {
		return nil, fmt.Errorf("写入指向生效：unit 已更新但重启未过: %w", err)
	}
	var restartMap map[string]any
	_ = json.Unmarshal(restartDetail, &restartMap)
	out := map[string]any{
		"unit": unitName, "unit_action": unitAction,
		"remote_write_urls": urls, "write_dest_missing": len(urls) == 0,
		"old_sha256": oldHash, "new_sha256": newHash,
		"restart": restartMap,
		"note":    "写入指向生效：按模板重拼 ExecStart（remoteWrite.url 以本次下发旗标内容为准，非 component_links 实时值）→ unit 变化才重写 → daemon-reload → restart",
	}
	if envDetail != nil {
		out["auth_env_file"] = envDetail
	}
	return mustJSON(out), nil
}
