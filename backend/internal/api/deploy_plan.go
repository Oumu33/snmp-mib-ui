// Package api —— 部署计划预览（WP-02 T8 点亮；SPEC 10.2.1 向导只到计划生成，执行归 WP-04 订单）。
// POST /api/deploy-plans/preview：计划解析已抽取至 service/deploy.PlanResolver（与建单共用同一解析，
// 防两处口径漂移）；本 handler 只做契约出入参，出参形状与 WP-02 验收时点一致。
package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/deploy"
)

type deployPlanPreviewRequest struct {
	ComponentKeys []string         `json:"component_keys"`
	Versions      map[string]int64 `json:"versions"` // component_key → 所选 component_versions.id（选版本步钉定；可空）
	HostIDs       []int64          `json:"host_ids"`
	// 部署通道模式（混合部署线；可空=全 systemd）：DeployMode=整单缺省、DeployModes=逐组件覆盖。
	// 模式进计划哈希（与建单同一口径——preview 哈希=建单哈希的预演）。
	DeployMode  string            `json:"deploy_mode"`
	DeployModes map[string]string `json:"deploy_modes"`
	// TemplateMode 模板模式（H13，仅 config-preview 消费）：不选主机、按平台默认值
	// 生成「模板版·未绑主机」配置文件；为 true 时 host_ids 可空，版本钉定入参不生效。
	TemplateMode bool `json:"template_mode"`
}

// handleDeployPlanPreview 计划预览（角色闸 operator/admin；viewer 403 走通用角色闸）。
func (s *Server) handleDeployPlanPreview(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req deployPlanPreviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	if len(req.ComponentKeys) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "component_keys 不可为空", nil)
		return
	}
	if len(req.HostIDs) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "host_ids 不可为空", nil)
		return
	}
	extras := map[string]any{"modes": deploy.DeployModesView(req.DeployMode, req.DeployModes)}
	if lv := s.linksHashView(req.HostIDs, req.ComponentKeys); len(lv) > 0 {
		extras["links"] = lv // 一键关联进计划哈希（与建单同口径，见 deploy_orders）
	}
	resolved, err := (&deploy.PlanResolver{DB: s.DB}).ResolvePlan(req.ComponentKeys, req.Versions, nil, req.HostIDs, extras)
	if err != nil {
		s.renderUserError(c, err)
		return
	}
	// 通道模式校验（与建单同口径；失败 4xx 如实回）+ blockers 显示位（硬闸在建单）
	planMode, planModes, merr := deploy.ValidateDeployModes(resolved, req.DeployMode, req.DeployModes)
	if merr != nil {
		s.renderUserError(c, merr)
		return
	}
	_ = planMode
	_ = planModes
	channelFor := func(key string) string {
		return deploy.ChannelFor(&model.OrderTargetPlan{DeployMode: req.DeployMode, DeployModes: req.DeployModes}, key)
	}
	dockerBlockers := map[string][]string{}
	for _, k := range resolved.OrderKeys {
		if channelFor(k) != model.DeployModeDocker {
			continue
		}
		var blockers []string
		if pin, pinned := resolved.Versions[k]; !pinned {
			blockers = append(blockers, "未钉定版本——docker 模式要求版本库锁定版本")
		} else if pin.ImageDigestOCI == "" || pin.DigestPending == 1 {
			blockers = append(blockers, "所钉版本未锁定镜像 manifest 摘要（image_digest_oci 空）——无锁定镜像不许部署")
		}
		if !deploy.DockerChannelCovered(k) {
			blockers = append(blockers, "docker 通道容器定版模板未覆盖该组件")
		}
		if len(blockers) > 0 {
			dockerBlockers[k] = blockers
		}
	}
	// 版本计划如实（钉定所见即所得）+ digest_pending 拦截提示（SPEC 10.2.1 第 2 步口径）
	digestPending := resolved.DigestPending
	unpinned := []string{}
	for _, k := range resolved.OrderKeys {
		if _, pinned := resolved.Versions[k]; !pinned {
			unpinned = append(unpinned, k)
		}
	}

	// 矩阵：主机 × 组件（拓扑序步骤骨架——非可执行产物，执行归 WP-04 订单引擎）
	type stepRow struct {
		Seq            int      `json:"seq"`
		ComponentKey   string   `json:"component_key"`
		EffectMode     string   `json:"effect_mode"`
		DigestPending  bool     `json:"digest_pending"`
		VersionID      int64    `json:"version_id"`
		Version        string   `json:"version"`
		ImageDigest    string   `json:"image_digest"`
		ImageDigestOCI string   `json:"image_digest_oci"`
		DeployMode     string   `json:"deploy_mode"`
		Actions        []string `json:"actions"`
	}
	type matrixRow struct {
		HostID   int64     `json:"host_id"`
		HostName string    `json:"host_name"`
		Steps    []stepRow `json:"steps"`
	}
	matrix := []matrixRow{}
	for _, h := range resolved.Hosts {
		steps := []stepRow{}
		for i, k := range resolved.OrderKeys {
			comp := resolved.Components[k]
			actions := []string{
				"预检（磁盘/端口/依赖，WP-04 落地）",
				"传输制品（digest 校验，SPEC 10.1.0）",
				"落盘配置（config_files 按组件登记）",
			}
			switch comp.EffectMode {
			case model.EffectReload:
				actions = append(actions, "生效：信号重载（按生效矩阵）", "验活（8.2 三步终判，WP-04）")
			default:
				actions = append(actions, "生效：进程重启（按生效矩阵）", "验活（8.2 三步终判，WP-04）")
			}
			step := stepRow{
				Seq: i + 1, ComponentKey: k, EffectMode: comp.EffectMode, Actions: actions,
				DeployMode: channelFor(k),
			}
			if v, pinned := resolved.Versions[k]; pinned {
				// 钉定版本随步骤显形（所选=实跑对账基准）
				step.VersionID, step.Version, step.ImageDigest = v.ID, v.Version, v.ImageDigest
				step.ImageDigestOCI = v.ImageDigestOCI
				step.DigestPending = v.DigestPending == 1
			} else {
				step.DigestPending = comp.DigestPending == 1
			}
			steps = append(steps, step)
		}
		matrix = append(matrix, matrixRow{HostID: h.ID, HostName: h.Name, Steps: steps})
	}

	notes := []string{
		"本接口只生成计划预览，不落 deploy_orders；建单/执行经 POST /api/deploy-orders（WP-04 已点亮，幂等键=本计划哈希）。",
		"计划哈希输入=拓扑序组件键+排序主机 ID+版本钉定位（无钉定时保持空版本计划位，同入参哈希稳定；§3.4 plan_hash 幂等口径）。",
	}
	if len(resolved.Versions) > 0 {
		keys := make([]string, 0, len(resolved.Versions))
		for k := range resolved.Versions {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		notes = append(notes, "所选版本已钉定："+strings.Join(keys, "、")+"（落单随单固化 version_id；产物对账以 image_digest 为准）。")
	}
	if digestPending {
		notes = append(notes, "勾选组件存在 digest_pending（未钉定/真无锁定版本："+strings.Join(unpinned, "、")+"）：正式部署前必须补锁版本摘要并拦截 digest_pending（SPEC 10.1.0/10.2.1 第 2 步）。")
	}
	if len(dockerBlockers) > 0 {
		keys := make([]string, 0, len(dockerBlockers))
		for k := range dockerBlockers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, k+"（"+strings.Join(dockerBlockers[k], "；")+"）")
		}
		notes = append(notes, "docker 模式组件存在阻断项（混合部署线）：建单将被拦——"+strings.Join(parts, "；"))
	}
	_ = u // 角色闸已验
	hostRows := make([]map[string]any, 0, len(resolved.Hosts))
	for _, h := range resolved.Hosts {
		hostRows = append(hostRows, map[string]any{"id": h.ID, "name": h.Name})
	}
	// 版本计划出参：钉定组件逐件显形（所选版本=实跑对账基准）；空集保持原口径如实呈现
	versionPlan := gin.H{
		"available": false,
		"note":      "无可选版本：源 compose 镜像 tag 全为浮动 latest，不入版本库（SPEC 10.1.0）；正式部署前必须补锁 digest 并拦截 digest_pending",
	}
	if len(resolved.Versions) > 0 {
		pinned := map[string]gin.H{}
		for k, v := range resolved.Versions {
			pinned[k] = gin.H{
				"version_id": v.ID, "version": v.Version,
				"image_digest": v.ImageDigest, "image_digest_oci": v.ImageDigestOCI,
				"digest_pending": v.DigestPending,
			}
		}
		versionPlan = gin.H{
			"available":  true,
			"components": pinned,
			"note":       "所选版本已钉定（落单随单固化 version_id；产物对账以 image_digest 为准；docker 通道镜像引用以 image_digest_oci 为准）",
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"plan_hash":                resolved.PlanHash,
		"requested_component_keys": req.ComponentKeys,
		"resolved_component_keys":  resolved.OrderKeys,
		"auto_added":               resolved.AutoAdded,
		"version_plan":             versionPlan,
		"digest_pending":           digestPending,
		"hosts":                    hostRows,
		"matrix":                   matrix,
		"docker_blockers":          dockerBlockers,
		"notes":                    notes,
		"generated_at":             nowMs(),
	})
}

var _ = json.Marshal
