package deploy

// systemd_unit.go —— PACK2 件五 F2：systemd 通道 unit 平台生成。
//
// 此前 systemd 通道的 unit 靠靶机预置，关联派生旗标（vmagent 的
// -remoteWrite.url 等）落不了地——docker 通道有 dockerArgOverrides 在
// compose 渲染时落旗标，systemd 通道没有等价物。本件把 unit 生成收回
// 平台：install/upgrade 的 service_start 步在 systemctl start 之前按
// 组件渲染 mibui-<key>.service 并落盘（内容变更才重写，留痕新旧哈希）：
//
//   - 旗标类组件（计划携 <key>.flags 配置）：ExecStart 经 sh -c 读 flags
//     文件展开（与既有靶机 unit 形态一致）；有关联覆盖时先把覆盖应用到
//     flags 行生成 <key>.effective.flags 再引用它（版本化配置本体不改，
//     下发对账口径不变）。
//   - 配置类组件（docker 模板有 configFlag）：ExecStart 直写——模板 args
//     与 configFlag 的容器路径改写为主机路径（配置=计划落盘位、数据=
//     <deploy_root>/data/<key>），与 真机 靶机已验证 unit 形态同款。
//   - 无配置的纯模板组件（victoria-metrics 类）：模板 args 改写直写。
//   - 以上都不命中的组件：不生成（沿用靶机预置 unit，老路径行为不变）。
//
// 旗标覆盖与 docker 通道完全同源：dockerArgOverrides 解析＋
// applyArgOverrides 应用，两通道一份实现（docker.go）。
// 落盘通道：PutFile 到 <deploy_root>/var/unit-stage/ 暂存 → sudo cp 到
// /etc/systemd/system/mibui-<key>.service（白名单新增唯一一条 cp 项，
// 见 NewEngine 装配 unitStageWhitelist）→ sudo systemctl daemon-reload
// （既有白名单项）。目标机 sudoers 须同批加该 cp 授权行（台账留痕）。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/dispatch"
	"mibui-fusion/backend/internal/sshx"
)

// resolveConfigHostPath 部署期配置的主机落盘位（unit 渲染与落盘步共用一份
// 解析，禁两处各拼一套）：ref 给绝对路径直用；只给版本时以版本目标的登记名
// （config_targets.file_path，如 prometheus.yml）经 dispatch.NormalizeDeployPath
// 归一化（与下发链落盘同一口径）；查不到目标时以 ref.FilePath 归一化兜底
// （空 → …/etc/<key>/config 旧缺省）。 实锤：unit 指向 prometheus.yml 而
// 落盘步按旧缺省写到 …/config，两边不一致致 vmagent 读不到配置 fatal 退出。
func (e *Engine) resolveConfigHostPath(ref model.ConfigPayloadRef, key string) string {
	root := e.cfg.DeployRoot
	if strings.HasPrefix(ref.FilePath, "/") {
		return ref.FilePath
	}
	if ref.ConfigVersionID != 0 {
		if cv, err := e.db.GetConfigVersion(ref.ConfigVersionID); err == nil && cv != nil {
			if tgt, terr := e.db.GetConfigTarget(cv.TargetID); terr == nil && tgt != nil && tgt.FilePath != "" {
				return dispatch.NormalizeDeployPath(root, tgt.FilePath, key)
			}
		}
	}
	return dispatch.NormalizeDeployPath(root, ref.FilePath, key)
}

// systemdUnitRender unit 渲染结果（effective 非空=须先落 effective flags 文件）。
type systemdUnitRender struct {
	Content         string
	EffectivePath   string
	EffectiveBody   string
	Form            string // flags|direct
	OverrideApplied bool
	// ：vmagent 凭据 env 文件（非空=渲染步须以 0600 落盘并对账）。
	EnvFilePath string
	EnvFileBody string
	EnvCredID   int64
}

// systemdUnitContent 渲染目标 unit 内容；组件不在生成覆盖面时 ok=false。
func (e *Engine) systemdUnitContent(plan *model.OrderTargetPlan, hostID int64, key string) (systemdUnitRender, bool) {
	root := e.cfg.DeployRoot
	bin := fmt.Sprintf("%s/bin/%s/component-binary", root, key)
	overrides := e.dockerArgOverrides(plan, hostID, key)
	ref, hasCfg := plan.Configs[key]
	// F-C1 模板兜底（install 单）：无配置版本引用但有向导模板的组件，unit 的
	// --config.file 指模板兜底路径（与落盘步同一解析；落盘步 render_config
	// 已先行——文件不在即渲染落盘、在即不覆盖）。upgrade 单不合成（升级链
	// 另有配置交付口径，不替升级单补旗标）。
	if !hasCfg && plan.OrderType == model.OrderTypeInstall {
		if fb, ok := fallbackConfigRef(key); ok {
			ref, hasCfg = fb, true
		}
	}
	tpl, hasTpl := dockerTemplates[key]

	// ：vmagent 写入凭据（有关联凭据才启用 envflag 通道；无凭据零变化）。
	var auth basicAuth
	authOK := false
	if key == "vmagent" {
		auth, authOK = e.writeAuthForField(hostID, "vmagent", "remote_write", nil)
	}

	var execStart, form string
	var effPath, effBody string
	overrideApplied := len(overrides) > 0
	if hasCfg && strings.HasSuffix(ref.FilePath, ".flags") {
		// 旗标类：flags 文件即配置本体（计划落盘位）。
		form = "flags"
		flagsPath := ref.FilePath
		if overrideApplied || authOK {
			cv, err := e.db.GetConfigVersion(ref.ConfigVersionID)
			if err != nil || cv == nil {
				return systemdUnitRender{}, false
			}
			lines := []string{}
			for _, ln := range strings.Split(cv.Content, "\n") {
				t := strings.TrimSpace(ln)
				if t != "" && !strings.HasPrefix(t, "#") {
					lines = append(lines, t)
				}
			}
			eff := applyArgOverrides(lines, overrides)
			if authOK {
				eff = append(eff, "-envflag.enable")
			}
			effBody = "# 由 mibui-fusion 部署引擎按关联覆盖生成（源=" + path.Base(ref.FilePath) + "，禁手改）\n" +
				strings.Join(eff, "\n") + "\n"
			effPath = fmt.Sprintf("%s/etc/%s/%s.effective.flags", root, PlanSlug(plan, key), key)
			flagsPath = effPath
		}
		execStart = fmt.Sprintf("/bin/sh -c \"exec %s $(tr '\\n' ' ' < %s)\"", bin, flagsPath)
	} else if hasTpl && tpl.bareService {
		// 无参脚本类常驻服务：ExecStart 只写二进制本体（脚本自带 shebang）。
		form = "direct"
		execStart = bin
	} else if hasTpl && (len(tpl.args) > 0 || len(tpl.systemdArgs) > 0 || (hasCfg && tpl.configFlag != "")) {
		// 配置类/纯模板：模板 args＋configFlag 的容器路径改写为主机路径。
		form = "direct"
		// 配置主机路径与落盘步同一解析（resolveConfigHostPath）：旧实现直填
		// ref.FilePath，install 只携版本引用时为空，ExecStart 拼出
		// 「-promscrape.config=」空路径、进程无抓取配置空转（ 实锤）。
		cfgHostPath := ""
		if hasCfg {
			cfgHostPath = e.resolveConfigHostPath(ref, key)
		}
		rewrite := func(s string) string {
			// 先把配置容器路径换成占位符再改写数据路径：prometheus/alertmanager/loki
			// 的数据路径（/prometheus、/alertmanager、/loki）是配置路径的子串，
			// 直接 ReplaceAll 数据路径会先把配置旗标搅碎（2026-11-28 真机实测：
			// --config.file 被拼成 /etc<数据目录><配置路径> 的叠串、进程起不来）。
			const cfgPlaceholder = "\x00MIBUI_CFG_PATH\x00"
			if tpl.configContainerPath != "" && hasCfg {
				s = strings.ReplaceAll(s, tpl.configContainerPath, cfgPlaceholder)
				// 配置目录引用（如 n9e -configs /app/etc）改写为配置落盘目录
				if dir := path.Dir(tpl.configContainerPath); dir != "/" && dir != "." {
					s = strings.ReplaceAll(s, dir, path.Dir(cfgHostPath))
				}
			}
			if tpl.dataContainerPath != "" {
				s = strings.ReplaceAll(s, tpl.dataContainerPath, fmt.Sprintf("%s/data/%s", root, key))
			}
			if tpl.configContainerPath != "" && hasCfg {
				s = strings.ReplaceAll(s, cfgPlaceholder, cfgHostPath)
			}
			return s
		}
		baseArgs := tpl.args
		if tpl.systemdArgs != nil {
			baseArgs = tpl.systemdArgs
		}
		args := make([]string, 0, len(baseArgs)+1)
		for _, a := range baseArgs {
			args = append(args, rewrite(a))
		}
		if hasCfg && tpl.configFlag != "" {
			args = append(args, rewrite(tpl.configFlag))
		}
		args = applyArgOverrides(args, overrides)
		execStart = bin
		if len(args) > 0 {
			execStart += " " + strings.Join(args, " ")
		}
	} else {
		return systemdUnitRender{}, false
	}
	envLine := ""
	if authOK {
		envLine = "EnvironmentFile=" + e.vmagentAuthEnvPath() + "\n"
	}
	content := fmt.Sprintf(`# 由 mibui-fusion 部署引擎生成（禁手改；改关联/配置后重新部署刷新）
[Unit]
Description=mibui-testbed %s
After=network.target
Wants=network.target

[Service]
Type=simple
User=mibdeploy
WorkingDirectory=%s/data/%s
%sExecStart=%s
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
`, key, root, key, envLine, execStart)
	r := systemdUnitRender{
		Content: content, EffectivePath: effPath, EffectiveBody: effBody,
		Form: form, OverrideApplied: overrideApplied,
	}
	if authOK {
		r.EnvFilePath = e.vmagentAuthEnvPath()
		r.EnvFileBody = vmagentAuthEnvContent(auth)
		r.EnvCredID = auth.CredID
	}
	return r, true
}

// stepSystemdUnit service_start 前置：渲染并落 unit（变更才重写＋daemon-reload）。
// 组件不在覆盖面返回 nil（如实沿用预置 unit）；落盘失败即整步失败。
func (e *Engine) stepSystemdUnit(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, hostID int64, key string) (json.RawMessage, error) {
	r, ok := e.systemdUnitContent(plan, hostID, key)
	if !ok {
		return nil, nil
	}
	// 数据目录预建（订单 103 实测）：unit 的 WorkingDirectory 与 tmpDataPath 类旗标都指向
	// <root>/data/<key>，该目录此前无人创建——systemd 在 ExecStart 前 chdir 失败直接
	// 200/CHDIR 循环。与 docker 通道起容器前预建数据目录同口径，此处按 SSH 身份
	// （mibdeploy，部署根属主）mkdir -p 兜底。
	dataDir := fmt.Sprintf("%s/data/%s", e.cfg.DeployRoot, key)
	if rr, err := ch.Run(ctx, "/bin/mkdir -p "+dataDir, sshx.RunOpts{Timeout: 10 * time.Second}); err != nil {
		return nil, fmt.Errorf("数据目录预建失败（mkdir -p %s）: %w", dataDir, err)
	} else if rr.ExitCode != 0 {
		return nil, fmt.Errorf("数据目录预建非零退出 %d: %s", rr.ExitCode, strings.TrimSpace(rr.Stderr))
	}
	if r.EffectivePath != "" {
		if err := ch.PutFile(ctx, r.EffectivePath, []byte(r.EffectiveBody), 0o644); err != nil {
			return nil, fmt.Errorf("effective flags 落盘失败: %w", err)
		}
	}
	// ：凭据 env 文件落盘（0600＋哈希对账）——先于 unit 未变判定：
	// 凭据轮换时 unit 本体不变、env 内容变，必须照常刷新。
	envDetail := map[string]any(nil)
	if r.EnvFilePath != "" {
		if err := ch.PutFile(ctx, r.EnvFilePath, []byte(r.EnvFileBody), 0o600); err != nil {
			return nil, fmt.Errorf("凭据 env 文件落盘失败: %w", err)
		}
		rh, err := ch.RemoteHash(ctx, r.EnvFilePath)
		if err != nil {
			return nil, fmt.Errorf("凭据 env 文件远端哈希对账失败: %w", err)
		}
		esum := sha256.Sum256([]byte(r.EnvFileBody))
		if rh != hex.EncodeToString(esum[:]) {
			return nil, fmt.Errorf("凭据 env 文件远端哈希与本地不符（落地不完整）")
		}
		envDetail = map[string]any{"remote_path": r.EnvFilePath, "mode": "0600", "credential_id": r.EnvCredID}
	}
	unitName := "mibui-" + PlanSlug(plan, key) + ".service"
	dest := "/etc/systemd/system/" + unitName
	sum := sha256.Sum256([]byte(r.Content))
	newHash := hex.EncodeToString(sum[:])
	oldHash, herr := ch.RemoteHash(ctx, dest)
	if herr == nil && oldHash == newHash {
		detail := map[string]any{
			"unit": unitName, "unit_action": "unchanged", "form": r.Form,
			"sha256": newHash, "override_applied": r.OverrideApplied,
		}
		if envDetail != nil {
			detail["auth_env_file"] = envDetail
		}
		return mustJSONRaw(detail), nil
	}
	stage := fmt.Sprintf("%s/var/unit-stage/%s", e.cfg.DeployRoot, unitName)
	if err := ch.PutFile(ctx, stage, []byte(r.Content), 0o644); err != nil {
		return nil, fmt.Errorf("unit 暂存落盘失败: %w", err)
	}
	cpCmd := fmt.Sprintf("/usr/bin/cp %s %s", stage, dest)
	if rr, err := ch.Run(ctx, cpCmd, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 15 * time.Second}); err != nil {
		return nil, fmt.Errorf("unit 落位失败: %w", err)
	} else if rr.ExitCode != 0 {
		return nil, fmt.Errorf("unit 落位非零退出 %d: %s", rr.ExitCode, strings.TrimSpace(rr.Stderr))
	}
	if rr, err := ch.Run(ctx, "/usr/bin/systemctl daemon-reload", sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 30 * time.Second}); err != nil {
		return nil, fmt.Errorf("daemon-reload 失败: %w", err)
	} else if rr.ExitCode != 0 {
		return nil, fmt.Errorf("daemon-reload 非零退出 %d: %s", rr.ExitCode, strings.TrimSpace(rr.Stderr))
	}
	action := "installed"
	if herr == nil && oldHash != "" {
		action = "updated"
	}
	detail := map[string]any{
		"unit": unitName, "unit_action": action, "form": r.Form,
		"old_sha256": oldHash, "new_sha256": newHash,
		"override_applied": r.OverrideApplied,
		"note":             "unit 由平台按组件模板＋关联覆盖渲染；内容未变不重写、不 reload",
	}
	if envDetail != nil {
		detail["auth_env_file"] = envDetail
	}
	return mustJSONRaw(detail), nil
}
