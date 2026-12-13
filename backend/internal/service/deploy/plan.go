// Package deploy —— 部署服务层（WP-04）：计划解析、部署预检、步骤构建、执行引擎。
// 上层（api）只做参数校验与契约出入参；本包持有 HostChannel 与状态机（SPEC 10.2/10.4）。
package deploy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// PlanResolver 计划解析（WP-02 preview 与 WP-04 建单共用同一解析，防两处口径漂移）。
type PlanResolver struct {
	DB *repo.DB
}

// ResolvedPlan 解析结果（preview 出参与建单入参的共同事实源）。
type ResolvedPlan struct {
	OrderKeys     []string // 拓扑序组件键（depends_on 补齐后）
	RequestedKeys []string
	AutoAdded     []map[string]string
	Components    map[string]model.Component
	// Versions 版本钉定（component_key → 所选 component_versions 行）：有据锁定版本在计划内钉住，
	// 未钉住（或钉住位自身 digest_pending）的组件按 digest_pending 显形。
	Versions      map[string]model.ComponentVersion
	DigestPending bool
	Hosts         []model.Host
	PlanHash      string
}

// ResolvePlan 解析计划：依赖闭包拓扑序 + 主机校验 + 版本钉定 + 计划哈希。哈希输入与 WP-02 preview 基线一致
// （拓扑序组件键 + 排序主机 ID + 空版本计划位），并按 WP-02 交接注记自然扩展：计划含产物/配置包/版本钉定时
// 以 {artifacts:{key:sha256}, configs:{key:version_id}, versions:{key:version_id}} 进哈希原文——版本是计划内容
// 的一部分（SPEC 10.2.1 第 2 步），preview（无产物）与 WP-02 记录哈希保持逐字节兼容。
func (r *PlanResolver) ResolvePlan(componentKeys []string, versions map[string]int64, hostIDs []string, hostIDsInt []int64, extras ...map[string]any) (*ResolvedPlan, error) {
	comps, _, err := r.DB.ListComponents("", nil, 1, 200)
	if err != nil {
		return nil, err
	}
	byKey := map[string]model.Component{}
	for _, comp := range comps {
		byKey[comp.Key] = comp
	}
	requested := map[string]bool{}
	for _, k := range componentKeys {
		if _, ok := byKey[k]; !ok {
			return nil, &UserError{Code: "unknown_component", Msg: "组件不存在于注册表: " + k}
		}
		requested[k] = true
	}
	var order []string
	visiting := map[string]bool{}
	visited := map[string]bool{}
	var dfs func(key string) error
	dfs = func(key string) error {
		if visiting[key] {
			return &UserError{Code: "dependency_error",
				Msg: fmt.Sprintf("依赖环：组件 %s 的 depends_on 成环（拒绝出计划）", key)}
		}
		if visited[key] {
			return nil
		}
		visiting[key] = true
		comp := byKey[key]
		for _, dep := range comp.DependsOn {
			if _, ok := byKey[dep]; !ok {
				return &UserError{Code: "dependency_error",
					Msg: fmt.Sprintf("组件 %s 依赖的 %s 不存在于注册表", key, dep)}
			}
			if err := dfs(dep); err != nil {
				return err
			}
		}
		visiting[key] = false
		visited[key] = true
		order = append(order, key)
		return nil
	}
	for _, k := range componentKeys {
		if err := dfs(k); err != nil {
			return nil, err
		}
	}
	autoAdded := []map[string]string{}
	for _, k := range order {
		if !requested[k] {
			autoAdded = append(autoAdded, map[string]string{
				"key":    k,
				"reason": "所勾组件的 depends_on 自动补齐（SPEC 10.2.1 第 1 步）",
			})
		}
	}
	// 主机校验：未纳管（不存在）/已退役 → 422（未纳管主机不许被部署计划引用）
	hosts := []model.Host{}
	for _, id := range hostIDsInt {
		exists, retired, err := r.DB.HostExistsAny(id)
		if err != nil {
			return nil, err
		}
		switch {
		case !exists:
			return nil, &UserError{Code: "host_not_managed",
				Msg: fmt.Sprintf("部署计划引用了未纳管主机（host_id=%d 不存在于主机资产）", id)}
		case retired:
			return nil, &UserError{Code: "host_not_managed",
				Msg: fmt.Sprintf("部署计划引用了已退役主机（host_id=%d），不能进入部署计划", id)}
		}
		h, err := r.DB.GetHost(id)
		if err != nil || h == nil {
			return nil, &UserError{Code: "host_not_managed", Msg: fmt.Sprintf("主机不可用（host_id=%d）", id)}
		}
		hosts = append(hosts, *h)
	}
	// 已部署依赖剔除：自动补齐的依赖若已在全部目标主机部署，不进计划（不重装、
	// 不索产物；telegraf 依赖 VM 已运行却被索 systemd 产物实锤）。请求组件不剔。
	if len(hosts) > 0 {
		filtered := order[:0]
		for _, k := range order {
			if !requested[k] {
				// 依赖满足口径：全部目标主机已部署，或任一主机已有运行实例
				// （VM 类中心服务跨机可用，Rocky 容器在跑但实例行 undeployed 实锤）。
				allDeployed := true
				for _, h := range hosts {
					inst, ierr := r.DB.InstanceForDeployCheck(byKey[k].ID, h.ID)
					if ierr != nil || inst == nil || inst.Status == "undeployed" {
						allDeployed = false
						break
					}
				}
				if !allDeployed {
					if insts, ierr := r.DB.ListInstances(); ierr == nil {
						for _, inst := range insts {
							if inst.ComponentID == byKey[k].ID && inst.Status != "undeployed" && inst.Status != "" {
								allDeployed = true
								break
							}
						}
					}
				}
				if allDeployed {
					continue
				}
			}
			filtered = append(filtered, k)
		}
		order = filtered
	}
	// 版本钉定解析：所选版本必须存在且归属该组件（在计划拓扑序内的组件才可钉版）；
	// 钉住且锁定（digest_pending=0）的组件不再显形 digest_pending——该标记只在真无锁定版本时出现。
	resolvedVersions := map[string]model.ComponentVersion{}
	for k, vid := range versions {
		if _, inPlan := byKey[k]; !inPlan {
			return nil, &UserError{Code: "unknown_component", Msg: "版本引用的组件不存在于注册表: " + k}
		}
		inPlan := false
		for _, orderedKey := range order {
			if orderedKey == k {
				inPlan = true
				break
			}
		}
		if !inPlan {
			return nil, &UserError{Code: "unknown_component", Msg: "版本引用的组件不在计划内: " + k}
		}
		v, err := r.DB.GetVersionByID(byKey[k].ID, vid)
		if err != nil {
			return nil, err
		}
		if v == nil {
			return nil, &UserError{Code: "version_not_found",
				Msg: fmt.Sprintf("组件 %s 所选版本不存在于版本库（version_id=%d）", k, vid)}
		}
		resolvedVersions[k] = *v
	}
	// digest_pending 语义位：未钉住（注册表 digest_pending=1）或钉住版本自身未锁定 → 显形
	digestPending := false
	for _, k := range order {
		if v, pinned := resolvedVersions[k]; pinned {
			if v.DigestPending == 1 {
				digestPending = true
				break
			}
			continue
		}
		if byKey[k].DigestPending == 1 {
			digestPending = true
			break
		}
	}
	// 计划哈希：拓扑序组件键 + 排序主机 ID + 版本钉定位（同入参哈希稳定；§3.4 plan_hash 幂等口径）；
	// 无钉定时版本位保持空数组（WP-02 基线逐字节兼容）；extras 非空键追加进哈希原文
	// （产物 sha256 / 配置版本 ID——计划内容含配置包，内容变则计划变）
	sortedHosts := append([]int64{}, hostIDsInt...)
	sort.Slice(sortedHosts, func(i, j int) bool { return sortedHosts[i] < sortedHosts[j] })
	var versionHash any = []string{}
	if len(resolvedVersions) > 0 {
		pinned := map[string]any{}
		for k, v := range resolvedVersions {
			pinned[k] = v.ID
		}
		versionHash = pinned
	}
	hashMap := map[string]any{
		"components": order,
		"hosts":      sortedHosts,
		"versions":   versionHash,
	}
	for _, ex := range extras {
		for k, v := range ex {
			if v == nil {
				continue
			}
			if m, ok := v.(map[string]any); ok && len(m) == 0 {
				continue // 空集不进哈希（保持 WP-02 无产物基线逐字节一致）
			}
			hashMap[k] = v
		}
	}
	hashInput, _ := json.Marshal(hashMap)
	sum := sha256.Sum256(hashInput)
	return &ResolvedPlan{
		OrderKeys: order, RequestedKeys: componentKeys, AutoAdded: autoAdded,
		Components: byKey, Versions: resolvedVersions, DigestPending: digestPending, Hosts: hosts,
		PlanHash: hex.EncodeToString(sum[:]),
	}, nil
}

// UserError 业务校验错误（api 层映射 4xx；引擎层不产生）。
type UserError struct {
	Code string
	Msg  string
}

func (e *UserError) Error() string { return e.Msg }

// DeployModesView 通道模式进计划哈希的视图（component_key → docker；全 systemd=空 map 不进哈希，
// 保持 WP-02 无模式基线逐字节兼容——systemd 链零回归的哈希面护栏）。
func DeployModesView(deployMode string, deployModes map[string]string) map[string]string {
	m := map[string]string{}
	if deployMode == model.DeployModeDocker {
		m["*"] = model.DeployModeDocker
	}
	for k, v := range deployModes {
		if v == model.DeployModeDocker {
			m[k] = model.DeployModeDocker
		}
	}
	if len(m) == 0 {
		return map[string]string{}
	}
	return m
}

// ValidateDeployModes 通道模式校验与 docker 建单闸（混合部署线）：
//   - 值域：systemd|docker（整单缺省 deploy_mode 可空=systemd；逐组件 deploy_modes 键必须在计划内）；
//   - docker 模式组件必须钉定版本库锁定版本（versions 钉定存在、digest_pending=0）且
//     image_digest_oci 非空——无锁定镜像不许部署（不编造摘要）；
//   - docker 模式组件必须被通道容器模板覆盖（未登记组件拒绝，不猜容器参数）。
//
// 返回归一后的整单缺省与逐组件覆盖（进计划计划载体）。
func ValidateDeployModes(resolved *ResolvedPlan, deployMode string, deployModes map[string]string) (string, map[string]string, error) {
	if deployMode != "" && deployMode != model.DeployModeSystemd && deployMode != model.DeployModeDocker {
		return "", nil, &UserError{Code: "bad_request",
			Msg: "deploy_mode 只许 systemd|docker（空=systemd）: " + deployMode}
	}
	inPlan := map[string]bool{}
	for _, k := range resolved.OrderKeys {
		inPlan[k] = true
	}
	modes := map[string]string{}
	for k, v := range deployModes {
		if !inPlan[k] {
			return "", nil, &UserError{Code: "unknown_component", Msg: "deploy_modes 引用的组件不在计划内: " + k}
		}
		if v != model.DeployModeSystemd && v != model.DeployModeDocker {
			return "", nil, &UserError{Code: "bad_request",
				Msg: "deploy_modes 值只许 systemd|docker: " + k + "=" + v}
		}
		modes[k] = v
	}
	dockerKeys := []string{}
	if deployMode == model.DeployModeDocker {
		for _, k := range resolved.OrderKeys {
			if modes[k] != model.DeployModeSystemd {
				dockerKeys = append(dockerKeys, k)
			}
		}
	}
	for k, v := range modes {
		if v == model.DeployModeDocker {
			dockerKeys = append(dockerKeys, k)
		}
	}
	sort.Strings(dockerKeys)
	for _, k := range dockerKeys {
		if !DockerChannelCovered(k) {
			return "", nil, &UserError{Code: "docker_channel_uncovered",
				Msg: fmt.Sprintf("组件 %s 未被 docker 通道覆盖（容器定版模板未登记，不猜参数；首批覆盖以 DockerChannelCovered 为准）", k)}
		}
		pin, pinned := resolved.Versions[k]
		switch {
		case !pinned:
			return "", nil, &UserError{Code: "no_locked_image",
				Msg: fmt.Sprintf("组件 %s docker 模式要求钉定版本库锁定版本（未选版）——无锁定镜像不许部署", k)}
		case pin.DigestPending == 1:
			return "", nil, &UserError{Code: "no_locked_image",
				Msg: fmt.Sprintf("组件 %s 所钉版本 %s 自身 digest_pending——无锁定镜像不许部署", k, pin.Version)}
		case pin.ImageDigestOCI == "":
			return "", nil, &UserError{Code: "no_locked_image",
				Msg: fmt.Sprintf("组件 %s 所钉版本 %s 未锁定镜像 manifest 摘要（image_digest_oci 空）——无锁定镜像不许部署（先按台账登记 registry 实测摘要）", k, pin.Version)}
		}
	}
	return deployMode, modes, nil
}

// ValidateArtifact 产物引用校验（建单时落证）：source=local_file、路径限定在产物根目录内
// （Clean 归一化防 ../ 穿越，防任意文件读护栏）、文件存在、sha256 实算登记（禁调用方自报）。
// 返回引擎可用的 ArtifactRef。
func ValidateArtifact(artifactsRoot string, key string, in model.ArtifactRef) (model.ArtifactRef, error) {
	if key == "" {
		return in, &UserError{Code: "bad_request", Msg: "产物引用缺少组件键"}
	}
	if in.Source != model.ArtifactSourceLocalFile {
		return in, &UserError{Code: "bad_request",
			Msg: fmt.Sprintf("产物来源只许 local_file（镜像源 digest_pending 拦截、禁编造 digest——SPEC 10.1.0），实得 %s", in.Source)}
	}
	if in.Path == "" {
		return in, &UserError{Code: "bad_request", Msg: "产物 path 必填"}
	}
	clean := filepath.Clean(in.Path)
	root := filepath.Clean(artifactsRoot)
	if !strings.HasPrefix(clean, root+string(filepath.Separator)) {
		return in, &UserError{Code: "bad_request",
			Msg: fmt.Sprintf("产物路径须位于平台产物根目录 %s 内（防任意文件读护栏）", root)}
	}
	st, err := os.Stat(clean)
	if err != nil {
		return in, &UserError{Code: "bad_request", Msg: "产物文件不可读: " + err.Error()}
	}
	if st.IsDir() {
		return in, &UserError{Code: "bad_request", Msg: "产物须为文件: " + clean}
	}
	b, err := os.ReadFile(clean)
	if err != nil {
		return in, &UserError{Code: "bad_request", Msg: "产物读取失败: " + err.Error()}
	}
	sum := sha256.Sum256(b)
	in.Path = clean
	in.SHA256 = hex.EncodeToString(sum[:])
	in.SizeBytes = st.Size()
	in.Source = model.ArtifactSourceLocalFile
	if in.Note == "" {
		in.Note = "本地产物（sha256 建单时实算登记；镜像位 digest_pending 不冒充镜像部署）"
	}
	return in, nil
}
