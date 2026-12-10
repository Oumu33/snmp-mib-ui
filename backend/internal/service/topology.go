package service

import (
	"fmt"
	"regexp"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// topology.go —— 拓扑快照导入服务（DESIGN C5：POST /api/topology/ingest 主路径；
// /api/topology/snapshots 为同一入口同一 schema 的别名，禁两套实现）。
// 全量快照语义：每次导入 = 该宿主拓扑的完整断言——设备类图节点由导入落图（主机/实例节点归
// 部署回写投影，graph-reality-check-b §0 根因一的领地），discovery 边随快照 confirmed 并刷新
// last_seen，未随快照出现的存量 discovery 边衰减 expired；快照原文留痕 topology_snapshots。
// 导入不涂健康色（节点状态归查询侧四源合成，无记录一律 unknown——全局铁律①），
// 不代建设备档案行（建档归 A10 纳管），不代建组件实例节点（归部署回写，顺序契约：先回写后导入）。

// TopologyService 拓扑快照导入。
type TopologyService struct {
	DB *repo.DB
}

// TopologyDeviceRef 快照声明的设备（device_id 与 name 二选一；两者都给时以 id 为准并校验名实一致）。
type TopologyDeviceRef struct {
	DeviceID *int64 `json:"device_id"`
	Name     string `json:"name"`
}

// TopologyEndpointRef 边端点引用。
//   - kind=component_instance：component=组件键，在快照宿主机域内解析唯一实例；
//   - kind=device：device_id / device_name 二选一（须已建档，导入不代建设备）。
type TopologyEndpointRef struct {
	Kind       string `json:"kind"`
	Component  string `json:"component"`
	DeviceID   *int64 `json:"device_id"`
	DeviceName string `json:"device_name"`
}

// TopologyEdgeRef 快照断言的关系边（src→dst；relation 词表 ^[a-z][a-z0-9_]{0,63}$）。
type TopologyEdgeRef struct {
	Src      TopologyEndpointRef `json:"src"`
	Dst      TopologyEndpointRef `json:"dst"`
	Relation string              `json:"relation"`
}

// TopologyIngestRequest 导入请求（原文整体留痕 topology_snapshots.payload）。
type TopologyIngestRequest struct {
	HostID     int64               `json:"host_id"`     // 快照宿主（采集侧主机，必填）
	BatchID    string              `json:"batch_id"`    // 采集批次（缺省 ingest-<时刻>）
	CapturedAt int64               `json:"captured_at"` // 快照采集时刻 ms（缺省=落库时刻）
	Devices    []TopologyDeviceRef `json:"devices"`     // 随快照落图的设备（边端点设备自动并入）
	Edges      []TopologyEdgeRef   `json:"edges"`       // 全量关系断言（缺席的存量 discovery 边将衰减）
}

// IngestError 导入可预期失败（api 层按 Status/Code 透出，禁裸 500）。
type IngestError struct {
	Status  int    `json:"-"`
	Code    string `json:"-"`
	Message string `json:"-"`
	Details any    `json:"-"`
}

func (e *IngestError) Error() string { return e.Message }

func ingestErrf(status int, code, format string, args ...any) *IngestError {
	return &IngestError{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

// relationRe 关系词表：小写蛇形（remote_write/scrape/dispatch/query/lldp_neighbor…）。
var relationRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Ingest 拓扑快照导入（payload 原文留痕；校验全过才落库，单事务）。
func (s *TopologyService) Ingest(payload []byte, req TopologyIngestRequest, actor repo.AuditActor) (*repo.TopologySnapshotResult, error) {
	if req.HostID <= 0 {
		return nil, ingestErrf(422, "invalid_snapshot", "host_id 必填（快照宿主）")
	}
	h, err := s.DB.GetHost(req.HostID)
	if err != nil {
		return nil, err
	}
	if h == nil {
		return nil, ingestErrf(422, "unknown_host", "快照宿主主机不存在: host_id=%d", req.HostID)
	}
	batchID := req.BatchID
	if batchID == "" {
		batchID = fmt.Sprintf("ingest-%d", time.Now().UTC().UnixMilli())
	}

	// 设备解析：声明列表 ∪ 边端点引用（去重）。只引用已建档设备，缺档即拒（不代建——建档归 A10）。
	devices := map[int64]repo.TopologyDeviceNode{}
	resolveDevice := func(ref TopologyDeviceRef, where string) (int64, error) {
		var (
			id  int64
			dev *model.Device
		)
		switch {
		case ref.DeviceID != nil && *ref.DeviceID > 0:
			id = *ref.DeviceID
			dev, err = s.DB.GetDeviceByID(id)
			if err != nil {
				return 0, err
			}
			if dev == nil {
				return 0, ingestErrf(422, "unknown_device", "%s 引用的设备不存在: device_id=%d（导入不代建设备，先建档）", where, id)
			}
			if ref.Name != "" && ref.Name != dev.Name {
				return 0, ingestErrf(422, "device_name_mismatch", "%s 设备名实不符: device_id=%d 档案名 %q ≠ 快照名 %q", where, id, dev.Name, ref.Name)
			}
		case ref.Name != "":
			id, err = s.DB.DeviceIDByName(ref.Name)
			if err != nil {
				return 0, err
			}
			if id == 0 {
				return 0, ingestErrf(422, "unknown_device", "%s 引用的设备不存在: name=%q（导入不代建设备，先建档）", where, ref.Name)
			}
			dev, err = s.DB.GetDeviceByID(id)
			if err != nil {
				return 0, err
			}
		default:
			return 0, ingestErrf(422, "invalid_snapshot", "%s 设备引用须提供 device_id 或 name", where)
		}
		if _, dup := devices[id]; !dup {
			devices[id] = repo.TopologyDeviceNode{DeviceID: id, Label: dev.Name}
		}
		return id, nil
	}
	for i := range req.Devices {
		if _, err := resolveDevice(req.Devices[i], fmt.Sprintf("devices[%d]", i)); err != nil {
			return nil, err
		}
	}

	// 边解析：端点→节点引用（component_instance 须已落图——部署回写先行的顺序契约）。
	edges := make([]repo.TopologyEdgeInput, 0, len(req.Edges))
	resolveEndpoint := func(ep TopologyEndpointRef, where string) (repo.TopologyNodeRef, error) {
		switch ep.Kind {
		case "component_instance":
			if ep.Component == "" {
				return repo.TopologyNodeRef{}, ingestErrf(422, "invalid_snapshot", "%s component_instance 端点缺 component 键", where)
			}
			instID, err := s.DB.InstanceIDForComponentOnHost(req.HostID, ep.Component)
			if err != nil {
				return repo.TopologyNodeRef{}, err
			}
			if instID == 0 {
				return repo.TopologyNodeRef{}, ingestErrf(422, "unknown_component_endpoint",
					"%s 组件 %s 在主机 %d 上无实例（实例由部署回写落账，导入不代建）", where, ep.Component, req.HostID)
			}
			refID := fmt.Sprintf("component_instance:%d", instID)
			nodeID, err := s.DB.GraphNodeIDByRef("component_instance", refID)
			if err != nil {
				return repo.TopologyNodeRef{}, err
			}
			if nodeID == 0 {
				return repo.TopologyNodeRef{}, ingestErrf(422, "instance_node_missing",
					"%s 组件实例节点 %s 未落图（部署回写未运行——先回写后导入，导入不代建组件节点）", where, refID)
			}
			return repo.TopologyNodeRef{Kind: "component_instance", RefID: refID}, nil
		case "device":
			devRef := TopologyDeviceRef{DeviceID: ep.DeviceID, Name: ep.DeviceName}
			id, err := resolveDevice(devRef, where)
			if err != nil {
				return repo.TopologyNodeRef{}, err
			}
			return repo.TopologyNodeRef{Kind: "device", RefID: fmt.Sprintf("device:%d", id)}, nil
		case "":
			return repo.TopologyNodeRef{}, ingestErrf(422, "invalid_snapshot", "%s 端点缺 kind（component_instance|device）", where)
		default:
			return repo.TopologyNodeRef{}, ingestErrf(422, "invalid_snapshot", "%s 端点 kind 非法: %q（只许 component_instance|device）", where, ep.Kind)
		}
	}
	for i := range req.Edges {
		e := req.Edges[i]
		if !relationRe.MatchString(e.Relation) {
			return nil, ingestErrf(422, "invalid_relation", "edges[%d] relation 非法: %q（词表 ^[a-z][a-z0-9_]{0,63}$）", i, e.Relation)
		}
		src, err := resolveEndpoint(e.Src, fmt.Sprintf("edges[%d].src", i))
		if err != nil {
			return nil, err
		}
		dst, err := resolveEndpoint(e.Dst, fmt.Sprintf("edges[%d].dst", i))
		if err != nil {
			return nil, err
		}
		edges = append(edges, repo.TopologyEdgeInput{Src: src, Dst: dst, Relation: e.Relation})
	}

	devList := make([]repo.TopologyDeviceNode, 0, len(devices))
	for _, d := range devices {
		devList = append(devList, d)
	}
	in := repo.TopologySnapshotInput{
		HostID: req.HostID, BatchID: batchID, CapturedAt: req.CapturedAt,
		Payload: string(payload), Devices: devList, Edges: edges, Actor: actor,
	}
	return s.DB.IngestTopologySnapshot(in)
}
