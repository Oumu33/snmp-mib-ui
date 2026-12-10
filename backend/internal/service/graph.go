// Package service —— 业务服务层：graph 服务（WP-01 只读图装配；健康合成逻辑今晚不实现，只读平台库）。
package service

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// 规模护栏（SPEC 5.1）：组件层+拓扑合计护栏 节点≈280/边<800；叠加全显上限 ≤150。
const (
	NodeGuard         = 280
	EdgeGuard         = 800
	OverlayDisplayMax = 150
)

type GraphNodeOut struct {
	ID              int64          `json:"id"`
	Kind            string         `json:"kind"`
	RefID           string         `json:"ref_id"`
	Label           string         `json:"label"`
	Layer           string         `json:"layer"`
	HostID          *int64         `json:"host_id"`
	HostName        string         `json:"host_name"`
	State           string         `json:"state"`             // 无合成记录一律 unknown，禁涂绿
	StateComputedAt *int64         `json:"state_computed_at"` // null=从未合成
	HealthBasis     string         `json:"health_basis,omitempty"`
	Demo            bool           `json:"demo"`
	Layout          *LayoutOut     `json:"layout"`
	AgentBadge      *AgentBadgeOut `json:"agent_badge,omitempty"` // 仅 host 节点
	DataTime        *int64         `json:"data_time"`
}

type LayoutOut struct {
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	Collapsed bool    `json:"collapsed"`
}

type AgentBadgeOut struct {
	State      string `json:"state"` // online|late|offline|not_installed
	LastSeenAt *int64 `json:"last_seen_at,omitempty"`
	Note       string `json:"note,omitempty"`
}

type GraphEdgeOut struct {
	ID               int64  `json:"id"`
	SrcNodeID        int64  `json:"src_node_id"`
	DstNodeID        int64  `json:"dst_node_id"`
	Origin           string `json:"origin"`
	Relation         string `json:"relation"`
	State            string `json:"state"`
	LastSeenAt       *int64 `json:"last_seen_at"`
	PrimaryMetricKey string `json:"primary_metric_key"`
	Unit             string `json:"unit"`
	Demo             bool   `json:"demo"`
}

type GraphOut struct {
	View        string         `json:"view"`
	GeneratedAt int64          `json:"generated_at"`
	DataTime    *int64         `json:"data_time"`
	DemoSeeded  bool           `json:"demo_seeded"`
	DemoNote    string         `json:"demo_note,omitempty"`
	Available   bool           `json:"available"`
	Reason      string         `json:"reason,omitempty"`
	Scale       ScaleOut       `json:"scale"`
	Nodes       []GraphNodeOut `json:"nodes"`
	Edges       []GraphEdgeOut `json:"edges"`
	// HealthGlobalNote 全局健康注记（VM 不可达全场置灰时标「健康数据不可用」，SPEC 7.1）。
	HealthGlobalNote string `json:"health_global_note,omitempty"`
}

type ScaleOut struct {
	Nodes             int  `json:"nodes"`
	Edges             int  `json:"edges"`
	NodeGuard         int  `json:"node_guard"`
	EdgeGuard         int  `json:"edge_guard"`
	OverlayDisplayMax int  `json:"overlay_display_max"`
	Truncated         bool `json:"truncated"`
}

type GraphService struct {
	DB *repo.DB
}

// Build 装配图数据（view=component|topology|overlay）。
// 状态来源：health_observations 最近一次合成结果；无记录一律 unknown（全局铁律①）。
// 健康合成逻辑按 TASK 裁决今晚不实现——本服务只读平台库。
func (s *GraphService) Build(view string) (*GraphOut, error) {
	if view == "" {
		view = "component"
	}
	out := &GraphOut{View: view, GeneratedAt: time.Now().UTC().UnixMilli(), Available: true}
	out.Scale = ScaleOut{NodeGuard: NodeGuard, EdgeGuard: EdgeGuard, OverlayDisplayMax: OverlayDisplayMax}

	var nodeKinds []string
	topologyOnly := view == "topology"
	if topologyOnly {
		nodeKinds = []string{"device", "device_port"}
	}

	nodes, err := s.DB.ListNodes(nodeKinds)
	if err != nil {
		return nil, err
	}
	edges, err := s.DB.ListEdges(topologyOnly)
	if err != nil {
		return nil, err
	}

	dataTime, err := s.DB.GraphDataTime()
	if err != nil {
		return nil, err
	}
	if dataTime > 0 {
		out.DataTime = &dataTime
	}

	hostName := map[int64]string{}
	if hosts, _, err := s.DB.ListHosts("", 1, 200); err == nil {
		for _, h := range hosts {
			hostName[h.ID] = h.Name
		}
	}

	layouts, err := s.DB.LayoutsFor("component")
	if err != nil {
		return nil, err
	}

	// 超限折叠：超出护栏的节点按主机聚合为组节点呈现标记（WP-01 规模内不触发，护栏先落）
	truncated := false
	if len(nodes) > NodeGuard || len(edges) > EdgeGuard {
		truncated = true
	}

	var hostIDs []int64
	nodeOut := make([]GraphNodeOut, 0, len(nodes))
	nodeIDs := map[int64]bool{}
	for _, n := range nodes {
		nodeIDs[n.ID] = true
		gno := GraphNodeOut{
			ID: n.ID, Kind: n.Kind, RefID: n.RefID, Label: n.Label, Layer: n.Layer,
			HostID: n.HostID, Demo: model.IsDemoLabel(n.Label),
		}
		if n.HostID != nil {
			gno.HostName = hostName[*n.HostID]
			hostIDs = append(hostIDs, *n.HostID)
		}
		if h, err := s.DB.LatestHealth("graph_node", n.RefID); err == nil && h != nil {
			gno.State = h.State
			gno.StateComputedAt = &h.ComputedAt
			gno.HealthBasis = h.Basis
		} else {
			gno.State = model.HealthUnknown // 拿不到显「未知」，禁默认绿
		}
		if l, ok := layouts[n.RefID]; ok {
			gno.Layout = &LayoutOut{X: l.X, Y: l.Y, Collapsed: l.Collapsed == 1}
		}
		// Agent 只作主机容器徽标（在线/迟到/失联/未装），不成节点、不进着色（SPEC 7.2）
		if n.Kind == "host" && n.HostID != nil {
			if ag, err := s.DB.AgentForHost(*n.HostID); err == nil && ag != nil {
				gno.AgentBadge = &AgentBadgeOut{State: ag.Status, LastSeenAt: ag.LastSeenAt, Note: ag.Note}
			}
		}
		gno.DataTime = out.DataTime
		nodeOut = append(nodeOut, gno)
	}
	out.Nodes = nodeOut

	edgeOut := make([]GraphEdgeOut, 0, len(edges))
	for _, e := range edges {
		if !nodeIDs[e.SrcNodeID] || !nodeIDs[e.DstNodeID] {
			continue // 端点节点不属于本视图（如 topology 视图的组件端），跳过
		}
		eo := GraphEdgeOut{
			ID: e.ID, SrcNodeID: e.SrcNodeID, DstNodeID: e.DstNodeID,
			Origin: e.Origin, Relation: e.Relation, State: e.State, LastSeenAt: e.LastSeenAt,
		}
		if bindings, err := s.DB.BindingsForEdge(e.ID); err == nil {
			for _, b := range bindings {
				if b.Role == model.RolePrimary {
					eo.PrimaryMetricKey = b.MetricKey
					eo.Unit = b.Unit
					break
				}
			}
		}
		// 边的演示标记随两端节点任一演示即标
		for _, n := range nodes {
			if n.ID == e.SrcNodeID && model.IsDemoLabel(n.Label) {
				eo.Demo = true
			}
			if n.ID == e.DstNodeID && model.IsDemoLabel(n.Label) {
				eo.Demo = true
			}
		}
		edgeOut = append(edgeOut, eo)
	}
	out.Edges = edgeOut
	out.Scale.Nodes = len(nodeOut)
	out.Scale.Edges = len(edgeOut)
	out.Scale.Truncated = truncated

	// 全局健康注记：任一节点带「置灰」合成态（grey）即 VM 不可达全场置灰的显形
	// （SPEC 7.1：全图置灰标「健康数据不可用」，不拿旧数据续命）。
	for _, n := range nodeOut {
		if n.State == model.HealthGrey {
			out.HealthGlobalNote = "健康数据不可用：VictoriaMetrics 不可达，数据面相关源整体不可判定，全图置灰（状态来自最近一次四源合成）"
			break
		}
	}

	// 空态：available=false + reason（禁白屏、禁拿别的对象垫数据）。
	// reason 措辞必须与库内事实相符（graph-reality-check-b §2.1 接口错教训：档案在库、空的只是
	// 图时，不得把「图未回填」误报成「无档案」误导排障方向），按计数分档如实显形。
	topologyReason := func() string {
		disc, discErr := s.DB.DiscoveryEdgeCount()
		switch {
		case len(nodes) > 0:
			// 设备面节点已在（快照已导入过），只是本视图无 discovery 边可显
			return fmt.Sprintf("无拓扑边数据（快照已导入：discovery 边 %d 条在库、设备面节点 %d 个在图，但端点均在组件面——设备面暂无邻居链路可显）", disc, len(nodes))
		case discErr == nil && disc > 0:
			return fmt.Sprintf("无拓扑边数据（已导入 discovery 边 %d 条，端点均为组件面节点；设备/端口面暂无节点）", disc)
		default:
			return "无拓扑边数据（拓扑快照导入 API 未运行，graph_edges 中无 origin=discovery 记录）"
		}
	}
	if topologyOnly && len(edgeOut) == 0 {
		out.Available = false
		out.Reason = topologyReason()
	}
	if len(nodeOut) == 0 {
		out.Available = false
		if topologyOnly {
			out.Reason = topologyReason()
			return out, nil
		}
		hosts, insts, devs, cntErr := s.DB.GraphProfileCounts()
		if cntErr != nil || hosts+insts+devs == 0 {
			out.Reason = "图数据为空（尚无主机/实例/设备档案入库）"
		} else {
			out.Reason = fmt.Sprintf("图数据为空（主机 %d 台/实例 %d 个/设备 %d 台档案已在库，图节点未回填——部署回写（实例 upsert 图投影）与拓扑快照导入未运行）", hosts, insts, devs)
		}
		return out, nil
	}

	// 演示打标：任一节点/边带演示标记即整体提示
	for _, n := range nodeOut {
		if n.Demo {
			out.DemoSeeded = true
			break
		}
	}
	if out.DemoSeeded {
		out.DemoNote = "含演示数据，非真实部署状态"
	}
	return out, nil
}

// NodeDetail 节点下钻（#7）：关联配置、实例状态与四源依据。
func (s *GraphService) NodeDetail(id int64) (map[string]any, error) {
	n, err := s.DB.GetNode(id)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, nil
	}
	out := map[string]any{
		"node":         n,
		"demo":         model.IsDemoLabel(n.Label),
		"generated_at": time.Now().UTC().UnixMilli(),
	}
	// 四源依据：读最近一次四源合成结果（health_observations）；无记录维持 unknown 占位
	// （全局铁律①：查询侧无记录一律 unknown，禁涂绿——合成本体见 internal/service/healthsynth）。
	if obs, err := s.DB.LatestHealth("graph_node", n.RefID); err == nil && obs != nil {
		sources := map[string]any{}
		if obs.Sources != "" {
			_ = json.Unmarshal([]byte(obs.Sources), &sources)
		}
		if sources == nil {
			sources = map[string]any{"note": "合成记录 sources 段缺失（按未知处理）"}
		}
		out["health_sources"] = sources
		out["health_state"] = obs.State
		basis := map[string]any{}
		if obs.Basis != "" {
			_ = json.Unmarshal([]byte(obs.Basis), &basis)
		}
		out["health_basis"] = basis
		out["health_note"] = "状态来自最近一次四源合成（SPEC 7.1）：最差适用源判定；合成时刻见 health_basis.computed（无记录不涂绿）"
		out["health_computed_at"] = obs.ComputedAt
	} else {
		out["health_sources"] = map[string]any{
			"deploy_record": srcUnknown("部署记录源：无合成记录（状态不落库、四源合成未运行——维持未知）"),
			"probe_ext":     srcUnknown("平台探活源：无合成记录（探活未运行——维持未知）"),
			"probe_local":   srcUnknown("Agent 本地探活源：Agent 未接入（WP-05/10）"),
			"data_plane":    srcUnknown("数据面源：无合成记录（数据面未评估——维持未知）"),
			"freshness":     srcUnknown("设备新鲜度源：无合成记录（维持未知）"),
		}
		out["health_state"] = model.HealthUnknown
		out["health_note"] = "无健康合成记录——状态显「未知」置灰（禁默认绿；运行 POST /api/health/synthesis/run 后按四源合成着色）"
	}

	switch n.Kind {
	case "component_instance":
		var instID int64
		if _, err := fmtSscanRef(n.RefID, "component_instance", &instID); err != nil {
			return out, nil
		}
		inst, err := s.DB.GetInstanceByID(instID)
		if err != nil {
			return nil, err
		}
		if inst != nil {
			out["instance"] = inst
			if comp, err := s.DB.GetComponentByKey(inst.ComponentKey); err == nil && comp != nil {
				out["component"] = comp
				out["optional_note"] = comp.OptionalNote()
				if em, err := s.DB.EffectMatrixFor(comp.ID); err == nil {
					out["effect_matrix"] = em
				}
			}
			// 关联配置（哪个文件的哪个参数）：config_targets 就绪后展示；WP-01 无配置目标
			targets, err := s.DB.ConfigTargetsForInstance(instID)
			if err == nil {
				out["config_targets"] = targets
			}
			// 端点指向（endpoints 线）：图下钻呈现四处消费面所见的同一份解析结果
			//（覆盖优先 repo.OverrideForInstance 唯一入口；无覆盖=派生默认现口径）。
			if ep, err := s.resolveInstanceEndpoint(inst); err == nil && ep != nil {
				out["endpoint"] = ep
			}
		}
	case "host":
		var hostID int64
		if _, err := fmtSscanRef(n.RefID, "host", &hostID); err != nil {
			return out, nil
		}
		h, err := s.DB.GetHost(hostID)
		if err != nil {
			return nil, err
		}
		if h != nil {
			out["host"] = h
			if insts, err := s.DB.InstancesForHost(hostID); err == nil {
				out["instances"] = insts
			}
			if ag, err := s.DB.AgentForHost(hostID); err == nil && ag != nil {
				out["agent"] = ag
			}
		}
	case "device":
		var devID int64
		if _, err := fmtSscanRef(n.RefID, "device", &devID); err != nil {
			return out, nil
		}
		dev, err := s.DB.GetDeviceByID(devID)
		if err != nil {
			return nil, err
		}
		if dev != nil {
			out["device"] = dev
		}
	}
	return out, nil
}

// EdgeDetail 边详情（#8）：绑定指标、primary 判定依据、配置文件来源行。
func (s *GraphService) EdgeDetail(id int64) (map[string]any, error) {
	e, err := s.DB.GetEdge(id)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, nil
	}
	bindings, err := s.DB.BindingsForEdge(id)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"edge":         e,
		"bindings":     bindings,
		"generated_at": time.Now().UTC().UnixMilli(),
	}
	// primary 判定依据
	var primary *model.EdgeMetricBinding
	for i := range bindings {
		if bindings[i].Role == model.RolePrimary {
			primary = &bindings[i]
			break
		}
	}
	if primary != nil {
		out["primary_basis"] = map[string]any{
			"metric_key":   primary.MetricKey,
			"source_table": primary.SourceTable,
			"verified":     primary.Verified,
			"note":         primaryBasisNote(primary),
		}
	} else {
		out["primary_basis"] = map[string]any{"note": "无 primary 绑定：边不渲染状态色、恒显未知（SPEC 7.3）"}
	}
	// 配置文件来源行：config_ref 边由部署/配置记录生成；WP-01 无下发记录，来源行如实为空
	out["config_source"] = nil
	out["config_source_note"] = "config_ref 边的配置文件来源行（哪个文件的哪个参数把两端绑在一起）由部署与下发记录生成；当前库中无下发记录"
	// 两端端点指向呈现（endpoints 线）：图关系面读同一份端点解析（覆盖优先），两端为组件实例
	// 才有端点语义（设备/主机节点不解析）。
	if srcN, err := s.DB.GetNode(e.SrcNodeID); err == nil && srcN != nil && srcN.Kind == "component_instance" {
		if inst := s.instanceFromRef(srcN.RefID); inst != nil {
			if ep, err := s.resolveInstanceEndpoint(inst); err == nil && ep != nil {
				out["src_endpoint"] = ep
			}
		}
	}
	if dstN, err := s.DB.GetNode(e.DstNodeID); err == nil && dstN != nil && dstN.Kind == "component_instance" {
		if inst := s.instanceFromRef(dstN.RefID); inst != nil {
			if ep, err := s.resolveInstanceEndpoint(inst); err == nil && ep != nil {
				out["dst_endpoint"] = ep
			}
		}
	}
	// 演示标记：随端点节点
	src, _ := s.DB.GetNode(e.SrcNodeID)
	dst, _ := s.DB.GetNode(e.DstNodeID)
	demo := (src != nil && model.IsDemoLabel(src.Label)) || (dst != nil && model.IsDemoLabel(dst.Label))
	out["demo"] = demo
	if demo {
		out["demo_note"] = "演示边：[演示] 前缀节点之间的演示关系，非真实配置/部署记录"
	}
	return out, nil
}

func primaryBasisNote(b *model.EdgeMetricBinding) string {
	if b.Verified == 0 {
		return "该 primary 指标为待核口径（verified=0）：在基准版本 /metrics 原文对齐冻结前禁入判定链，边态显「未知」"
	}
	switch b.SourceTable {
	case "platform_db":
		return "primary 指标来源为平台库（订单与版本状态机），不是 MetricsQL（SPEC 7.3 A5）"
	case "vmagent", "vm":
		return "primary 指标来自抓取面（up/样本数），按周期制判定"
	default:
		return "primary 指标来源：" + b.SourceTable
	}
}

func srcUnknown(note string) map[string]any {
	return map[string]any{"state": model.HealthUnknown, "at": nil, "note": note}
}

// resolveInstanceEndpoint 实例端点解析（图面呈现用；解析口径与端点服务 ResolveView 同源）：
// 指向覆盖（repo.OverrideForInstance 唯一入口）优先，无覆盖=mgmt_ip+注册表 ports 首条正值
// （与边 series/生成引擎数据面派生同口径）；缺位如实显形禁编造。
func (s *GraphService) resolveInstanceEndpoint(inst *model.ComponentInstance) (map[string]any, error) {
	p, err := s.DB.OverrideForInstance(inst.HostID, inst.ID, inst.ComponentKey)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"instance_id": inst.ID, "component_key": inst.ComponentKey, "host_id": inst.HostID}
	if p != nil {
		src := model.EndpointSourceOverridden
		if p.InstanceID != nil {
			src = model.EndpointSourceOverriddenI
		}
		out["endpoint"], out["source"] = p.Endpoint, src
		return out, nil
	}
	h, err := s.DB.GetHost(inst.HostID)
	if err != nil {
		return nil, err
	}
	comp, err := s.DB.GetComponentByKey(inst.ComponentKey)
	if err != nil {
		return nil, err
	}
	port := 0
	if comp != nil {
		for _, pe := range comp.Ports {
			if pe.Port > 0 {
				port = pe.Port
				break
			}
		}
	}
	if h == nil || h.MgmtIP == "" || port == 0 {
		out["endpoint"], out["source"] = "", model.EndpointSourceDerived
		out["note"] = "端点缺位（主机 mgmt_ip 或注册表端口缺位——如实显形禁编造）"
		return out, nil
	}
	out["endpoint"] = fmt.Sprintf("%s:%d", h.MgmtIP, port)
	out["source"] = model.EndpointSourceDerived
	return out, nil
}

// instanceFromRef 图节点 ref_id → 实例行（非 component_instance ref 或行不在库返回 nil）。
func (s *GraphService) instanceFromRef(refID string) *model.ComponentInstance {
	var id int64
	if _, err := fmtSscanRef(refID, "component_instance", &id); err != nil || id <= 0 {
		return nil
	}
	inst, err := s.DB.GetInstanceByID(id)
	if err != nil {
		return nil
	}
	return inst
}

func fmtSscanRef(ref, kind string, id *int64) (bool, error) {
	i := strings.IndexByte(ref, ':')
	if i < 0 {
		return false, nil
	}
	if ref[:i] != kind {
		return false, nil
	}
	v, err := strconv.ParseInt(ref[i+1:], 10, 64)
	if err != nil {
		return false, nil
	}
	*id = v
	return true, nil
}
