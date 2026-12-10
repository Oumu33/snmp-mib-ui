// cluster.go —— 集群部署组规划器（M-03 缺口批 ②按组生成；任务书 CLUSTER-TEMPLATE-PACKAGE）。
// 职责：模板集群档位展开为逐节点部署计划——复用既有 PlanResolver（计划解析与 preview/建单
// 同源，防两处口径漂移）与 install 订单链（禁第二套下发实现）；组内任一节点计划生成失败，
// 整组不下发（零半组落地；库侧最后防线=repo.CreateOrdersAtomic 同事务整组建单）。
// flags 渲染（RenderClusterFlags）从模板拓扑推导 VM 集群启动旗标（-storageNode 列表 /
// -replicationFactor 在 vminsert 侧定），随逐节点计划落账可追溯；边界：不做数据自动再平衡（④）。
package deploy

import (
	"fmt"
	"sort"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// ClusterPlanner 集群组规划器（api 层建组入口调用；DB 只读用于计划解析）。
// ArtifactsRoot 产物根目录（execute 模式产物校验护栏，与引擎同一取值——api 层装配注入）。
type ClusterPlanner struct {
	DB            *repo.DB
	ArtifactsRoot string
	// DockerKeys docker 通道组件集（方案 B 组合下单）：这些组件在 execute 产物闸
	// 豁免（镜像摘要钉定口径）；nil=全组件走 systemd 产物闸（存量模板流不变）。
	DockerKeys map[string]bool
}

// ClusterNodePlan 单节点展开结果（逐节点部署计划；OrderID 由整组建单回填）。
type ClusterNodePlan struct {
	NodeIndex     int               `json:"node_index"`
	HostID        int64             `json:"host_id"`
	HostName      string            `json:"host_name"`
	MgmtIP        string            `json:"mgmt_ip"`
	Roles         []string          `json:"roles"`
	ComponentKeys []string          `json:"component_keys"` // 拓扑序（storage 先行：写读两面依赖存储面在场）
	PlanHash      string            `json:"plan_hash"`
	Flags         map[string]string `json:"flags"` // component_key → 渲染旗标（从模板拓扑推导；随单落账）
}

// ClusterGroupPlan 整组展开结果（逐节点计划 + 共用产物/组件快照；入组账 spec_snapshot 之外的
// 执行事实源）。
type ClusterGroupPlan struct {
	Tier            string                           `json:"tier"`
	Spec            model.ClusterSpec                `json:"spec"`
	Nodes           []ClusterNodePlan                `json:"nodes"`
	Components      map[string]model.Component       `json:"components"`
	Artifacts       map[string]model.ArtifactRef     `json:"artifacts"`
	Versions        map[string]model.OrderVersionPin `json:"versions,omitempty"`
	ExecMode        string                           `json:"exec_mode"`
	ScaleNote       string                           `json:"scale_note"`
	TemplateID      int64                            `json:"template_id"`
	TemplateName    string                           `json:"template_name"`
	TemplateVersion int64                            `json:"template_version"`
}

// NodePlanFailure 单节点计划生成失败回执（整组不下发时的逐节点原因清单）。
type NodePlanFailure struct {
	NodeIndex int    `json:"node_index"`
	HostID    int64  `json:"host_id"`
	Reason    string `json:"reason"`
}

// ClusterPlanError 整组规划失败（逐节点原因聚合；api 层映射 422）。
type ClusterPlanError struct {
	Failures []NodePlanFailure
}

func (e *ClusterPlanError) Error() string {
	parts := make([]string, 0, len(e.Failures))
	for _, f := range e.Failures {
		parts = append(parts, fmt.Sprintf("节点 %d（host_id=%d）: %s", f.NodeIndex, f.HostID, f.Reason))
	}
	return "集群组规划失败（整组不下发）: " + strings.Join(parts, "；")
}

// clusterRoleKeyOrder 单节点组件拓扑序：storage 先行（vminsert/vmselect 写读面依赖存储面在场），
// 其余按 insert→select→auth 定序（vmauth 入口最后起，后端在场才有意义；同序输出稳定，防 map 遍历漂移）。
func clusterRoleKeyOrder(roles []string) []string {
	priority := map[string]int{model.ClusterRoleStorage: 0, model.ClusterRoleInsert: 1, model.ClusterRoleSelect: 2, model.ClusterRoleAuth: 3}
	type kv struct {
		role string
		pri  int
	}
	var kvs []kv
	for _, r := range roles {
		kvs = append(kvs, kv{r, priority[r]})
	}
	sort.Slice(kvs, func(i, j int) bool { return kvs[i].pri < kvs[j].pri })
	keys := make([]string, 0, len(kvs))
	for _, k := range kvs {
		keys = append(keys, model.ClusterRoleComponent[k.role])
	}
	return keys
}

// nodeRolesFor 按 host_id 取节点角色集（规划入参归一）。
func nodeRolesFor(spec model.ClusterSpec) map[int64][]string {
	out := map[int64][]string{}
	for _, n := range spec.Nodes {
		roles := append([]string{}, n.Roles...)
		sort.Strings(roles)
		out[n.HostID] = roles
	}
	return out
}

// Plan 展开集群档位为逐节点部署计划（②整组原子口径的第一闸：本函数任一节点失败即返回
// *ClusterPlanError，调用方整组不下发）。artifacts 仅 execute 模式必填（与既有 install 单
// 建单闸同口径：systemd 组件逐组件登记产物）；versions 可选（逐组件钉版，随组全节点生效）。
// clusterGroupID 进计划哈希原文（同组重派=同哈希幂等回放；不同组=不同计划，防跨组吞单）。
func (p *ClusterPlanner) Plan(tpl *model.DeployPlanTemplate, execMode string,
	artifactsIn map[string]model.ArtifactRef, versions map[string]int64,
	deployRoot string, clusterGroupID int64, base int) (*ClusterGroupPlan, error) {

	spec, err := model.ClusterSpecOf(tpl.ClusterSpec)
	if err != nil {
		return nil, &ClusterPlanError{Failures: []NodePlanFailure{{Reason: "模板集群档位不可解析: " + err.Error()}}}
	}
	if spec == nil {
		return nil, &ClusterPlanError{Failures: []NodePlanFailure{{Reason: "模板无集群档位（cluster_spec 空）——非集群模板不许按组下发"}}}
	}
	if execMode != model.ExecModeDryRun && execMode != model.ExecModeExec {
		return nil, &ClusterPlanError{Failures: []NodePlanFailure{{Reason: "exec_mode 只许 dry_run|execute: " + execMode}}}
	}
	resolver := &PlanResolver{DB: p.DB}
	roleSet := nodeRolesFor(*spec)
	out := &ClusterGroupPlan{
		Tier: spec.Tier, Spec: *spec, ExecMode: execMode,
		Artifacts: map[string]model.ArtifactRef{}, Components: map[string]model.Component{},
		Versions:   map[string]model.OrderVersionPin{},
		ScaleNote:  model.ClusterScaleAnnotation,
		TemplateID: tpl.ID, TemplateName: tpl.Name, TemplateVersion: tpl.Version,
	}
	failures := []NodePlanFailure{}
	usedKeys := map[string]bool{}
	// 全部节点主机先行收集（flags 渲染需要整组 storage 节点 IP 列表——活体  订单实抓
	// 缺陷修正：此前把逐节点解析的单台 hosts 传给渲染器，storageNode 列表塌缩为本机一项）。
	allHosts := []model.Host{}
	hostByName := map[int64]model.Host{}
	for i, n := range spec.Nodes {
		h, herr := p.DB.GetHost(n.HostID)
		if herr != nil || h == nil {
			failures = append(failures, NodePlanFailure{NodeIndex: i, HostID: n.HostID,
				Reason: fmt.Sprintf("主机档案不可读（host_id=%d）——集群拓扑不完整，整组不下发", n.HostID)})
			continue
		}
		allHosts = append(allHosts, *h)
		hostByName[n.HostID] = *h
	}
	clusterFlags := map[string]string{}
	if len(failures) == 0 {
		clusterFlags = RenderClusterFlags(*spec, allHosts, deployRoot, base)
	}
	for i, n := range spec.Nodes {
		keys := clusterRoleKeyOrder(roleSet[n.HostID])
		for _, k := range keys {
			usedKeys[k] = true
		}
		// 版本钉定按节点过滤：versions 是整群全集（含本节点没有的角色组件，如无
		// auth 角色节点不带 vmauth）——ResolvePlan 要求钉版键必须在本节点计划内，
		// 全集直传会被判「版本引用的组件不在计划内」（方案 B 活体验收实证）。
		nodeVersions := map[string]int64{}
		for _, k := range keys {
			if vid, ok := versions[k]; ok {
				nodeVersions[k] = vid
			}
		}
		extras := map[string]any{"cluster_group_id": clusterGroupID, "cluster_base": base}
		resolved, rerr := resolver.ResolvePlan(keys, nodeVersions, nil, []int64{n.HostID}, extras)
		if rerr != nil {
			reason := rerr.Error()
			if ue, ok := rerr.(*UserError); ok {
				reason = ue.Msg
			}
			failures = append(failures, NodePlanFailure{NodeIndex: i, HostID: n.HostID, Reason: reason})
			continue
		}
		np := ClusterNodePlan{
			NodeIndex: i, HostID: n.HostID, Roles: roleSet[n.HostID],
			ComponentKeys: resolved.OrderKeys, PlanHash: resolved.PlanHash,
			Flags: clusterFlags,
		}
		if h, ok := hostByName[n.HostID]; ok {
			np.HostName = h.Name
			np.MgmtIP = h.MgmtIP
		}
		out.Nodes = append(out.Nodes, np)
		for _, k := range resolved.OrderKeys {
			out.Components[k] = resolved.Components[k]
		}
		for k, v := range resolved.Versions {
			out.Versions[k] = model.OrderVersionPin{VersionID: v.ID, Version: v.Version, ImageDigest: v.ImageDigest, ImageDigestOCI: v.ImageDigestOCI}
		}
	}
	// 整组原子第一闸：任一节点计划失败→聚合逐节点原因返回，整组不下发（api 层落 failed_planning 组账+事件）。
	if len(failures) > 0 {
		sort.Slice(failures, func(a, b int) bool { return failures[a].NodeIndex < failures[b].NodeIndex })
		return nil, &ClusterPlanError{Failures: failures}
	}
	// 产物闸（execute 模式，逐组件一份、全组同组件共用；与 install 单建单闸同源 ValidateArtifact）：
	// 任一组件产物缺失/非法→整组不下发（归组级失败行，node_index=-1）。
	// docker 通道组件（p.DockerKeys）豁免本闸：镜像按版本行 OCI 摘要钉定拉取，
	// 与 install 单 docker 口径一致（无本地二进制产物语义）。
	if execMode == model.ExecModeExec {
		keys := make([]string, 0, len(usedKeys))
		for k := range usedKeys {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if p.DockerKeys[k] {
				continue
			}
			art, ok := artifactsIn[k]
			if !ok {
				failures = append(failures, NodePlanFailure{NodeIndex: -1, Reason: fmt.Sprintf("组件 %s 缺产物引用（execute 模式 systemd 组件必须登记 local_file 产物）", k)})
				continue
			}
			valid, verr := ValidateArtifact(p.ArtifactsRoot, k, art)
			if verr != nil {
				failures = append(failures, NodePlanFailure{NodeIndex: -1, Reason: fmt.Sprintf("组件 %s 产物非法: %s", k, verr.Error())})
				continue
			}
			out.Artifacts[k] = valid
		}
		if len(failures) > 0 {
			sort.Slice(failures, func(a, b int) bool { return failures[a].NodeIndex < failures[b].NodeIndex })
			return nil, &ClusterPlanError{Failures: failures}
		}
	}
	if len(out.Versions) == 0 {
		out.Versions = nil // 空集不落（与 install 单 targets 口径一致）
	}
	return out, nil
}

// ----  集群按组隔离（隔离基 base：端口偏移=base×100、落位 slug 带 -g<base>）----

// ClusterPortOffset 隔离基 → 端口偏移（base 0 = 存量定版端口，零迁移）。
func ClusterPortOffset(base int) int { return base * 100 }

// ClusterPort 端口按隔离基偏移。
func ClusterPort(base, port int) int { return port + ClusterPortOffset(base) }

// IsClusterComponentKey 是否 VM 集群四组件（隔离只作用于集群组单内的四件）。
func IsClusterComponentKey(key string) bool {
	switch key {
	case "vminsert", "vmselect", "vmstorage", "vmauth":
		return true
	}
	return false
}

// InstanceSlug 组件在目标机上的落位标识（目录/容器/unit 名共用）：
// base>0 且集群组件 → <key>-g<base>；其余恒等于组件键（存量零扰动）。
func InstanceSlug(base int, key string) string {
	if base > 0 && IsClusterComponentKey(key) {
		return fmt.Sprintf("%s-g%d", key, base)
	}
	return key
}

// PlanSlug 按订单计划取落位标识（plan 为 nil/非集群单恒原键）。
func PlanSlug(plan *model.OrderTargetPlan, key string) string {
	if plan == nil {
		return key
	}
	return InstanceSlug(plan.ClusterBase, key)
}

// ResolveNodeForOrder 逐节点建单复解析（携整组 extras 重出计划哈希；与 Plan 同参同源，
// 供 api 层建单体使用——禁第二套解析）。
func (p *ClusterPlanner) ResolveNodeForOrder(keys []string, versions map[string]int64, hostID int64, extras map[string]any) (*ResolvedPlan, error) {
	resolver := &PlanResolver{DB: p.DB}
	return resolver.ResolvePlan(keys, versions, nil, []int64{hostID}, extras)
}

// RenderClusterFlags 集群启动旗标渲染（模板拓扑 → VM 集群三件启动旗标；同名组件全节点同值）：
//   - vminsert：-httpListenAddr=:8480 -storageNode=<全部 storage 节点 mgmt_ip:8400> -replicationFactor=<rf>
//     （副本因子在 vminsert 侧定——任务书①口径）
//   - vmselect：-httpListenAddr=:8481 -storageNode=<全部 storage 节点 mgmt_ip:8401>
//   - vmstorage：-httpListenAddr=:8482 -vminsertAddr=:8400 -vmselectAddr=:8401
//     -storageDataPath=<deploy_root>/data/vmstorage -retentionPeriod=1
//
// 拓扑变化（节点清单/分片/副本）即旗标变化——渲染结果随逐节点计划落账，禁运行期漂移；
// 端口取注册表定版（vminsert 8480/vmselect 8481/vmstorage 8482+8400+8401——components.yaml）。
func RenderClusterFlags(spec model.ClusterSpec, hosts []model.Host, deployRoot string, base int) map[string]string {
	// hosts 与 spec.Nodes 同序（ResolvePlan 按入参 hostIDs 顺序返回）；storage 角色节点 IP 列表
	// 按模板节点顺序（分片顺序=登记顺序）。
	storageIPs := []string{}
	hi := map[int64]model.Host{}
	for _, h := range hosts {
		hi[h.ID] = h
	}
	for _, n := range spec.Nodes {
		hasStorage := false
		for _, r := range n.Roles {
			if r == model.ClusterRoleStorage {
				hasStorage = true
				break
			}
		}
		if hasStorage {
			if h, ok := hi[n.HostID]; ok {
				storageIPs = append(storageIPs, h.MgmtIP)
			}
		}
	}
	insertNodes := make([]string, 0, len(storageIPs))
	selectNodes := make([]string, 0, len(storageIPs))
	for _, ip := range storageIPs {
		insertNodes = append(insertNodes, fmt.Sprintf("%s:%d", ip, ClusterPort(base, 8400)))
		selectNodes = append(selectNodes, fmt.Sprintf("%s:%d", ip, ClusterPort(base, 8401)))
	}
	if deployRoot == "" {
		deployRoot = "/opt/mibui-testbed"
	}
	storageSlug := InstanceSlug(base, "vmstorage")
	authSlug := InstanceSlug(base, "vmauth")
	flags := map[string]string{
		model.ClusterRoleComponent[model.ClusterRoleInsert]: fmt.Sprintf(
			"-httpListenAddr=:%d -storageNode=%s -replicationFactor=%d",
			ClusterPort(base, 8480), strings.Join(insertNodes, ","), spec.ReplicationFactor),
		model.ClusterRoleComponent[model.ClusterRoleSelect]: fmt.Sprintf(
			"-httpListenAddr=:%d -storageNode=%s",
			ClusterPort(base, 8481), strings.Join(selectNodes, ",")),
		model.ClusterRoleComponent[model.ClusterRoleStorage]: fmt.Sprintf(
			"-httpListenAddr=:%d -vminsertAddr=:%d -vmselectAddr=:%d -storageDataPath=%s/data/%s -retentionPeriod=1",
			ClusterPort(base, 8482), ClusterPort(base, 8400), ClusterPort(base, 8401), deployRoot, storageSlug),
		// vmauth（方案 B）：监听 8427+偏移，auth 配置由组生成时渲染为 vmauth.yml 配置版本随单落盘
		//（路径与 docker 模板 configFlag 口径一致：<deployRoot>/etc/<slug>/vmauth.yml）。
		model.ClusterRoleComponent[model.ClusterRoleAuth]: fmt.Sprintf(
			"-httpListenAddr=:%d -auth.config=%s/etc/%s/vmauth.yml", ClusterPort(base, 8427), deployRoot, authSlug),
	}
	return flags
}

// RenderVMAuthConfig 集群 vmauth.yml 渲染（方案 B）：读写分流按构成自动生成——
// /insert/* → 全部 vminsert 主机 :8480、/select/* → 全部 vmselect 主机 :8481
// （逐台 url_prefix 列表由 vmauth 负载均衡，与向导模板同口径）。
//  修正：unauthorized_user 只给查询面（/select）——此前实现把 insert+select
// 全图给了未认证用户、与本注释口径矛盾，等于没锁（组 7 活体实证）。
// 传输口径（硬化⑤）：内网可信段 HTTP 为现行假设，跨段必须 TLS（文件头注释同记）。
func RenderVMAuthConfig(spec model.ClusterSpec, hosts []model.Host, username, password string, base int) string {
	return renderVMAuthConfig(spec, hosts, username, password, "", "", base)
}

// RenderVMAuthConfigSplit 写/查分用户渲染（ 硬化④）：写入用户持全图
// （insert+select），只读用户只持 /select；两组凭据分别入库（组账
// auth_credential_id=写入、auth_read_credential_id=只读）。
func RenderVMAuthConfigSplit(spec model.ClusterSpec, hosts []model.Host, writeUser, writePass, readUser, readPass string, base int) string {
	return renderVMAuthConfig(spec, hosts, writeUser, writePass, readUser, readPass, base)
}

func renderVMAuthConfig(spec model.ClusterSpec, hosts []model.Host, username, password, readUser, readPass string, base int) string {
	hi := map[int64]model.Host{}
	for _, h := range hosts {
		hi[h.ID] = h
	}
	ipsOf := func(role string) []string {
		var out []string
		for _, n := range spec.Nodes {
			for _, r := range n.Roles {
				if r == role {
					if h, ok := hi[n.HostID]; ok && h.MgmtIP != "" {
						out = append(out, h.MgmtIP)
					}
					break
				}
			}
		}
		if len(out) == 0 {
			out = []string{"127.0.0.1"}
		}
		return out
	}
	insertIPs, selectIPs := ipsOf(model.ClusterRoleInsert), ipsOf(model.ClusterRoleSelect)
	// urlMap 按基准缩进渲染：unauthorized_user 的键在 2 空格层（pad=""），
	// users 列表项的键在 4 空格层（pad="  "）——缩进错位会让 vmauth 解析时
	// 报「did not find expected '-' indicator」（订单 77 活体实证）。
	urlMap := func(b *strings.Builder, pad string, full bool) {
		if full {
			b.WriteString(pad + "  url_map:\n" + pad + "    - src_paths:\n" + pad + "        - \"/insert/.*\"\n" + pad + "      url_prefix:\n")
			for _, ip := range insertIPs {
				fmt.Fprintf(b, "%s        - \"http://%s:%d/\"\n", pad, ip, ClusterPort(base, 8480))
			}
		} else {
			b.WriteString(pad + "  url_map:\n")
		}
		b.WriteString(pad + "    - src_paths:\n" + pad + "        - \"/select/.*\"\n" + pad + "      url_prefix:\n")
		for _, ip := range selectIPs {
			fmt.Fprintf(b, "%s        - \"http://%s:%d/\"\n", pad, ip, ClusterPort(base, 8481))
		}
	}
	var b strings.Builder
	b.WriteString("# vmauth.yml —— 平台按集群构成自动生成（读写分流可在配置管理中改版重下发）\n")
	b.WriteString(fmt.Sprintf("# 启动参数：-auth.config=<本文件路径>（监听 :%d）\n", ClusterPort(base, 8427)))
	b.WriteString("# 认证口径：未认证仅可查询（/select）；写入（/insert）须凭据。\n")
	b.WriteString("# 传输口径：内网可信段 HTTP 为现行假设，跨段部署必须 TLS。\n")
	selPrefix := fmt.Sprintf("http://%s:%d/", selectIPs[0], ClusterPort(base, 8481))
	b.WriteString("unauthorized_user:\n  url_prefix: \"" + selPrefix + "\"\n")
	urlMap(&b, "", false)
	b.WriteString("users:\n  - username: " + username + "\n    password: \"" + password + "\"\n    url_prefix: \"" + selPrefix + "\"\n")
	urlMap(&b, "  ", true)
	if readUser != "" {
		b.WriteString("  - username: " + readUser + "\n    password: \"" + readPass + "\"\n    url_prefix: \"" + selPrefix + "\"\n")
		urlMap(&b, "  ", false)
	}
	return b.String()
}
