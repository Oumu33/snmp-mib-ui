package deploy

// upgrade_docker.go —— ：docker 通道升级执行段（与 systemd 同一引擎同一
// 状态机，stage 分派内分支——SPEC 10.3 禁第二套执行体系）：
//   binary_backup：锚点=现行容器镜像（inspect 镜像 ID＋compose 镜像引用＋实例
//     登记版本），无容器=无锚点拒绝盲升级（与二进制缺失同口径）；
//   service_stop：compose stop（容器保留，换版在 start 步以新镜像重建）；
//   binary_swap：拉取目标摘要镜像并核验 → 按目标钉版重生成 compose 落盘
//     （与 install 的 render_config 同一生成器）；
//   判败恢复：按锚点旧摘要重生成 compose → up -d → inspect 运行态复核。
// 落位口径随 plan（PlanSlug：隔离组 -g<base> 与存量同源）。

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

// dockerUpgradeAnchor binary_backup(docker) 留档（判败恢复输入）。
type dockerUpgradeAnchor struct {
	ComponentKey string
	Container    string
	OldImageRef  string // compose 内镜像引用全串（ref@sha256:digest）
	OldImageID   string
	OldVersionID int64
	OldVersion   string
}

func (e *Engine) dockerAnchorOf(plan *model.OrderTargetPlan, hostID int64, key string) (*dockerUpgradeAnchor, error) {
	comp, ok := plan.Components[key]
	if !ok {
		return nil, fmt.Errorf("组件 %s 不在计划内", key)
	}
	var inst *model.ComponentInstance
	var err error
	if plan.ClusterBase > 0 && IsClusterComponentKey(key) {
		slug := PlanSlug(plan, key)
		inst, err = e.db.InstanceForDeployCheckScoped(comp.ID, hostID, "mibui-"+slug, "mibui-"+slug+".service")
	} else {
		inst, err = e.db.InstanceForDeployCheck(comp.ID, hostID)
	}
	if err != nil {
		return nil, err
	}
	if inst == nil {
		return nil, fmt.Errorf("组件 %s 在主机 %d 无实例登记——升级对象必须是已部署实例", key, hostID)
	}
	a := &dockerUpgradeAnchor{ComponentKey: key, OldVersion: inst.ExpectedVersion}
	if inst.VersionID != nil {
		a.OldVersionID = *inst.VersionID
	}
	return a, nil
}

// stepBinaryBackupDocker 升级锚点（docker）：现行容器镜像留档。
func (e *Engine) stepBinaryBackupDocker(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, hr *model.HostRun, s *model.OrderStep) (json.RawMessage, error) {
	a, err := e.dockerAnchorOf(plan, hr.HostID, s.ComponentKey)
	if err != nil {
		return nil, err
	}
	a.Container = "mibui-" + PlanSlug(plan, s.ComponentKey)
	r, err := ch.Run(ctx, "/usr/bin/docker inspect --format '{{.Image}}|{{.Config.Image}}|{{.State.Running}}' "+a.Container,
		sshx.RunOpts{Timeout: 15 * time.Second})
	if err != nil || r == nil || r.ExitCode != 0 {
		return nil, fmt.Errorf("现行容器 %s 不在场——升级无恢复锚点，拒绝盲升级（先核查现场或走 install）", a.Container)
	}
	parts := strings.Split(strings.TrimSpace(r.Stdout), "|")
	if len(parts) != 3 {
		return nil, fmt.Errorf("容器 inspect 回执不可解析: %q", strings.TrimSpace(r.Stdout))
	}
	a.OldImageID, a.OldImageRef = parts[0], parts[1]
	return mustJSON(map[string]any{
		"anchor_kind": "docker_image", "container": a.Container,
		"old_image_id": a.OldImageID, "old_image_ref": a.OldImageRef,
		"old_version_id": a.OldVersionID, "old_version": a.OldVersion,
		"was_running": parts[2] == "true",
		"note":        "docker 通道升级锚点：判败时按 old_image_ref 重生成 compose 并重建容器",
	}), nil
}

// stepServiceStopDockerUpgrade compose stop（容器保留待重建）。
func (e *Engine) stepServiceStopDockerUpgrade(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, s *model.OrderStep) (json.RawMessage, error) {
	slug := PlanSlug(plan, s.ComponentKey)
	base := "/usr/bin/docker compose -p mibui-" + slug + " -f " + e.composeFilePath(slug)
	r, err := ch.Run(ctx, base+" stop", sshx.RunOpts{Timeout: 120 * time.Second})
	if err != nil || r == nil || r.ExitCode != 0 {
		return nil, fmt.Errorf("compose stop 失败: %s", runErrText(err))
	}
	return mustJSON(map[string]any{"project": "mibui-" + slug, "note": "旧版容器已停（compose stop，容器保留；换版在 service_start 以新镜像重建）"}), nil
}

// dockerComposeRegen 按给定钉版重生成 compose 并落盘对账（install render 与
// upgrade swap/restore 共用同一生成器口径）。imageRepoOverride=该部署实际
// 拉取生效的仓库形（镜像加速前缀时为前缀形，空=官方形）。
func (e *Engine) dockerComposeRegen(ctx context.Context, ch sshx.Channel, o *model.DeployOrder,
	plan *model.OrderTargetPlan, hostID int64, key string, pin model.OrderVersionPin, imageRepoOverride string) (map[string]any, error) {
	configRemote := ""
	if key == "vmauth" && plan.ClusterSpec != nil {
		// 集群 vmauth 的配置在装机时已落 etc/<slug>/vmauth.yml 并被 compose
		// 挂载——升级重渲 compose 必须保持同一挂载，丢挂载=入口裸奔。
		configRemote = fmt.Sprintf("%s/etc/%s/vmauth.yml", e.cfg.DeployRoot, PlanSlug(plan, key))
	}
	if ref, ok := plan.Configs[key]; ok && ref.ConfigVersionID != 0 {
		// 与安装链同一解析（resolveConfigHostPath，）。
		configRemote = e.resolveConfigHostPath(ref, key)
	}
	content, gerr := generateComposeFile(plan, key, pin, configRemote, o.PlanHash, e.cfg.DeployRoot, o.ID,
		e.dockerArgOverrides(plan, hostID, key), "", imageRepoOverride)
	if gerr != nil {
		return nil, gerr
	}
	composePath := e.composeFilePath(PlanSlug(plan, key))
	if err := ch.PutFile(ctx, composePath, []byte(content), 0o644); err != nil {
		return nil, fmt.Errorf("compose 文件落盘失败: %w", err)
	}
	rh, err := ch.RemoteHash(ctx, composePath)
	if err != nil {
		return nil, fmt.Errorf("compose 远端哈希对账失败: %w", err)
	}
	sum := sha256.Sum256([]byte(content))
	if rh != hex.EncodeToString(sum[:]) {
		return nil, fmt.Errorf("compose 远端哈希与本地不符（落地不完整）")
	}
	comp := plan.Components[key]
	imageRepo := comp.ImageRef
	if imageRepoOverride != "" {
		imageRepo = imageRepoOverride
	}
	return map[string]any{
		"remote_path": composePath, "sha256": hex.EncodeToString(sum[:]),
		"image": imageRepo + "@sha256:" + pin.ImageDigestOCI,
	}, nil
}

// stepBinarySwapDocker 换版投递（docker）：拉新镜像核验＋compose 按目标钉版重渲。
func (e *Engine) stepBinarySwapDocker(ctx context.Context, ch sshx.Channel, o *model.DeployOrder,
	plan *model.OrderTargetPlan, hr *model.HostRun, s *model.OrderStep) (json.RawMessage, error) {
	pin, ok := plan.Versions[s.ComponentKey]
	if !ok || pin.ImageDigestOCI == "" {
		return nil, fmt.Errorf("组件 %s 目标版本未锁定 OCI 摘要——无锁版不许上机", s.ComponentKey)
	}
	comp := plan.Components[s.ComponentKey]
	out, perr := e.pullDigestImage(ctx, ch, o, hr, s, comp.ImageRef, pin.ImageDigestOCI)
	if perr != nil {
		return nil, fmt.Errorf("目标镜像拉取/核验失败（%s@sha256:%s）: %w", comp.ImageRef, pin.ImageDigestOCI, perr)
	}
	image := out.EffectiveRef
	ir, err := ch.Run(ctx, "/usr/bin/docker image inspect --format '{{.Id}}' "+image, sshx.RunOpts{Timeout: 15 * time.Second})
	if err != nil || ir == nil || ir.ExitCode != 0 || strings.TrimSpace(ir.Stdout) == "" {
		return nil, fmt.Errorf("目标镜像拉取后核验失败（inspect 无结果）: %s", image)
	}
	effectiveRepo := image
	if i := strings.Index(image, "@sha256:"); i > 0 {
		effectiveRepo = image[:i]
	}
	receipt, err := e.dockerComposeRegen(ctx, ch, o, plan, hr.HostID, s.ComponentKey, pin, effectiveRepo)
	if err != nil {
		return nil, err
	}
	receipt["pulled_image_id"] = strings.TrimSpace(ir.Stdout)
	receipt["via_mirror"] = out.ViaMirror
	if out.MirrorPrefix != "" {
		receipt["mirror_prefix"] = out.MirrorPrefix
		receipt["mirror_fallback"] = out.FellBack
	}
	receipt["note"] = "docker 通道换版：新镜像已拉取核验、compose 已按目标钉版重生成（容器在 service_start 重建）"
	return mustJSON(receipt), nil
}

// dockerRestoreInputOf 从主机步回执提取 docker 恢复锚点（binary_backup 步留档）。
func dockerRestoreInputOf(hr *model.HostRun, key string) *dockerUpgradeAnchor {
	for _, st := range hr.Steps {
		if st.Stage != model.StageBinaryBackup || st.ComponentKey != key || st.Status != model.StepSucceeded {
			continue
		}
		var d map[string]any
		if json.Unmarshal(st.Detail, &d) != nil {
			return nil
		}
		if d["anchor_kind"] != "docker_image" {
			return nil
		}
		a := &dockerUpgradeAnchor{ComponentKey: key}
		a.Container, _ = d["container"].(string)
		a.OldImageRef, _ = d["old_image_ref"].(string)
		a.OldImageID, _ = d["old_image_id"].(string)
		if a.OldImageRef == "" {
			return nil
		}
		return a
	}
	return nil
}

// upgradeRestoreDocker 判败恢复（docker）：按锚点旧镜像重生成 compose → up -d
// → inspect 运行态复核。回执形态与二进制恢复同位（restore 键族）。
func (e *Engine) upgradeRestoreDocker(ctx context.Context, ch sshx.Channel, o *model.DeployOrder,
	plan *model.OrderTargetPlan, hr *model.HostRun, failed *model.OrderStep) json.RawMessage {
	a := dockerRestoreInputOf(hr, failed.ComponentKey)
	if a == nil {
		e.auditRestore(o, failed, nil, nil, "无恢复锚点（binary_backup 步骤未成功留档）——不盲恢复，现场保留待人工")
		return mustJSON(map[string]string{
			"restore": "not_attempted", "reason": "无恢复锚点（binary_backup 未成功）——现场保留待人工",
		})
	}
	receipt := map[string]any{"restore": "attempted", "anchor_kind": "docker_image",
		"container": a.Container, "old_image_ref": a.OldImageRef}
	// 旧钉版：摘要从锚点镜像引用解析（ref@sha256:digest）；仓库形同取锚点
	// （现行容器实际引用的形——含镜像加速前缀形，保证重生成的 compose 在本机解析得到）。
	digest := ""
	oldRepo := ""
	if i := strings.LastIndex(a.OldImageRef, "@sha256:"); i >= 0 {
		digest = a.OldImageRef[i+len("@sha256:"):]
		oldRepo = a.OldImageRef[:i]
	}
	oldPin := model.OrderVersionPin{VersionID: a.OldVersionID, Version: a.OldVersion, ImageDigestOCI: digest}
	if _, err := e.dockerComposeRegen(ctx, ch, o, plan, hr.HostID, failed.ComponentKey, oldPin, oldRepo); err != nil {
		receipt["compose_regen"] = "失败: " + err.Error()
		e.auditRestore(o, failed, nil, receipt, "旧版 compose 重生成失败（恢复未达成）——现场保留待人工")
		return mustJSON(receipt)
	}
	receipt["compose_regen"] = "已按旧版镜像重生成"
	slug := PlanSlug(plan, failed.ComponentKey)
	base := "/usr/bin/docker compose -p mibui-" + slug + " -f " + e.composeFilePath(slug)
	r, err := ch.Run(ctx, base+" up -d", sshx.RunOpts{Timeout: dockerComposeTimeout})
	if err != nil || r == nil || r.ExitCode != 0 {
		receipt["up"] = "失败"
		e.auditRestore(o, failed, nil, receipt, "旧版容器重建失败（恢复未达成）——现场保留待人工")
		return mustJSON(receipt)
	}
	ir, _ := ch.Run(ctx, "/usr/bin/docker inspect --format '{{.State.Running}}' "+a.Container, sshx.RunOpts{Timeout: 15 * time.Second})
	running := ir != nil && strings.TrimSpace(ir.Stdout) == "true"
	receipt["up"] = fmt.Sprintf("旧版已重建（running=%v）", running)
	if !running {
		e.auditRestore(o, failed, nil, receipt, "旧版容器重建后未运行（恢复未达成）——现场保留待人工")
		return mustJSON(receipt)
	}
	e.auditRestore(o, failed, nil, receipt, "旧版镜像已恢复并重建运行（引擎内恢复达成；判败原因见步骤 Error——留痕不经回滚端点）")
	return mustJSON(receipt)
}
