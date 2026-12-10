package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"

	"mibui-fusion/backend/internal/model"
)

// graph_topology.go —— 拓扑快照导入侧的图写入（DESIGN C5：POST /api/topology/ingest 落库为
// 拓扑唯一事实源，graph-reality-check-b §0 根因二「拓扑导入通道缺失」即此）。与部署回写投影
// （graph_projection.go，主机/实例节点 + config_ref 依赖边）分域：本文件只写——
//   - 设备类图节点（kind=device；设备类节点归导入通道，主机/实例节点归部署回写）；
//   - discovery 边（快照断言即 confirmed，last_seen=快照采集时刻；幂等按 src/dst/relation/origin 去重）；
//   - 全量快照衰减：同宿主域内未随本次快照出现的存量 discovery 边置 expired（DESIGN「discovery
//     边由拓扑快照决定，带 last_seen/expires 衰减」）。
// 快照原文全量留痕 topology_snapshots（payload JSON），导入不碰 config_ref 边、不涂健康色
// （节点状态归查询侧四源合成，无记录一律 unknown——全局铁律①）。

// TopologyNodeRef 边端点引用（kind + ref_id，与图节点同一 ID 体系）。
type TopologyNodeRef struct {
	Kind  string // component_instance|device
	RefID string // component_instance:<实例ID> | device:<设备ID>
}

// TopologyDeviceNode 随快照落图的设备节点（Label=设备档案名，与 devices 行同账）。
type TopologyDeviceNode struct {
	DeviceID int64
	Label    string
}

// TopologyEdgeInput 快照断言的关系边（端点为节点引用；relation 词表校验在服务层）。
type TopologyEdgeInput struct {
	Src      TopologyNodeRef
	Dst      TopologyNodeRef
	Relation string
}

// TopologySnapshotInput 一次导入的完整输入（Payload=请求原文，全量留痕）。
type TopologySnapshotInput struct {
	HostID     int64
	BatchID    string
	CapturedAt int64 // ms；快照采集时刻（≤0 按落库时刻）
	Payload    string
	Devices    []TopologyDeviceNode
	Edges      []TopologyEdgeInput
	Actor      AuditActor
}

// TopologySnapshotResult 导入结果（计数如实透出，供响应与审计）。
type TopologySnapshotResult struct {
	SnapshotID      int64  `json:"snapshot_id"`
	BatchID         string `json:"batch_id"`
	DevicesUpserted int    `json:"devices_upserted"`
	EdgesConfirmed  int    `json:"edges_confirmed"`
	EdgesExpired    int64  `json:"edges_expired"`
}

// InstanceIDForComponentOnHost 组件键→该主机上的实例 ID（快照端点解析用）。
// 实例按 (component_id, host_id) 唯一（UpsertInstanceForDeploy 同键 upsert），无行返回 (0,nil)。
func (d *DB) InstanceIDForComponentOnHost(hostID int64, componentKey string) (int64, error) {
	var id int64
	err := d.QueryRow(`SELECT i.id FROM component_instances i
	    JOIN components c ON c.id = i.component_id
	    WHERE i.host_id=? AND c.key=?`, hostID, componentKey).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return id, nil
}

// DeviceIDByName 设备名→设备 ID（无行返回 (0,nil)）。
func (d *DB) DeviceIDByName(name string) (int64, error) {
	var id int64
	err := d.QueryRow(`SELECT id FROM devices WHERE name=?`, name).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return id, nil
}

// GraphNodeIDByRef 图节点 ref→节点 ID（无行返回 (0,nil)）。
func (d *DB) GraphNodeIDByRef(kind, refID string) (int64, error) {
	var id int64
	err := d.QueryRow(`SELECT id FROM graph_nodes WHERE kind=? AND ref_id=?`, kind, refID).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return id, nil
}

// GraphProfileCounts 图外档案计数（空态 reason 如实措辞用：档案在库而图未回填时不得误报「无档案」）。
func (d *DB) GraphProfileCounts() (hosts, instances, devices int64, err error) {
	if err = d.QueryRow(`SELECT COUNT(*) FROM hosts`).Scan(&hosts); err != nil {
		return
	}
	if err = d.QueryRow(`SELECT COUNT(*) FROM component_instances`).Scan(&instances); err != nil {
		return
	}
	err = d.QueryRow(`SELECT COUNT(*) FROM devices`).Scan(&devices)
	return
}

// DiscoveryEdgeCount origin=discovery 边总数（topology 视图空态如实措辞用）。
func (d *DB) DiscoveryEdgeCount() (int64, error) {
	var n int64
	err := d.QueryRow(`SELECT COUNT(*) FROM graph_edges WHERE origin=?`, model.EdgeOriginDiscovery).Scan(&n)
	return n, err
}

// IngestTopologySnapshot 拓扑快照导入落库（单事务：快照留痕 + 设备节点 upsert + discovery 边
// confirmed/last_seen + 存量衰减 + 审计）。端点引用在事务内解析：device 引用必须已在 Devices
// 声明（服务层负责并集），component_instance 引用必须有已落图节点（部署回写先行的顺序契约）。
func (d *DB) IngestTopologySnapshot(in TopologySnapshotInput) (*TopologySnapshotResult, error) {
	res := &TopologySnapshotResult{BatchID: in.BatchID}
	err := d.Write(func(tx *sql.Tx) error {
		ts := now()
		capturedAt := in.CapturedAt
		if capturedAt <= 0 {
			capturedAt = ts
		}
		// 1. 快照全量留痕（payload 原文，status=applied）
		r, err := tx.Exec(`INSERT INTO topology_snapshots(host_id,batch_id,received_at,payload,edge_count,status,created_at)
		    VALUES(?,?,?,?,?,?,?)`, in.HostID, in.BatchID, ts, in.Payload, len(in.Edges), "applied", ts)
		if err != nil {
			return err
		}
		if res.SnapshotID, err = r.LastInsertId(); err != nil {
			return err
		}
		// 2. 设备节点 upsert（ON CONFLICT 保 id 稳定、刷新 label——设备改名随快照对齐）
		deviceNodeIDs := make(map[string]int64, len(in.Devices))
		for _, dev := range in.Devices {
			ref := "device:" + strconv.FormatInt(dev.DeviceID, 10)
			id, err := upsertGraphNodeTx(tx, "device", ref, dev.Label, "collect", &in.HostID, ts)
			if err != nil {
				return err
			}
			deviceNodeIDs[ref] = id
		}
		res.DevicesUpserted = len(in.Devices)
		// 3. discovery 边 upsert（快照断言即 confirmed；幂等）
		kept := make(map[int64]bool, len(in.Edges))
		for _, e := range in.Edges {
			src, err := resolveTopologyNodeTx(tx, e.Src, deviceNodeIDs)
			if err != nil {
				return err
			}
			dst, err := resolveTopologyNodeTx(tx, e.Dst, deviceNodeIDs)
			if err != nil {
				return err
			}
			id, err := upsertDiscoveryEdgeTx(tx, src, dst, e.Relation, capturedAt, ts)
			if err != nil {
				return err
			}
			kept[id] = true
		}
		res.EdgesConfirmed = len(in.Edges)
		// 4. 全量快照衰减：本宿主域内未随快照出现的存量 discovery 边 → expired
		expired, err := expireDiscoveryEdgesTx(tx, in.HostID, kept, capturedAt, ts)
		if err != nil {
			return err
		}
		res.EdgesExpired = expired
		// 5. 审计（与业务写同事务；只记计数与批次，不落快照原文——原文在 topology_snapshots）
		detail, _ := json.Marshal(map[string]any{
			"snapshot_id": res.SnapshotID, "batch_id": in.BatchID, "host_id": in.HostID,
			"devices": res.DevicesUpserted, "edges_confirmed": res.EdgesConfirmed, "edges_expired": expired,
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: in.Actor.ID, ActorName: in.Actor.Name,
			Action: model.AuditActionTopologyIngest, TargetType: model.AuditTargetTopologySnap,
			TargetID: strconv.FormatInt(res.SnapshotID, 10), Detail: detail,
		})
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// upsertGraphNodeTx 节点 upsert：冲突保 id、刷新 label/layer/updated_at。
func upsertGraphNodeTx(tx *sql.Tx, kind, refID, label, layer string, hostID *int64, ts int64) (int64, error) {
	var hid any
	if hostID != nil {
		hid = *hostID
	}
	if _, err := tx.Exec(`INSERT INTO graph_nodes(kind,ref_id,label,layer,host_id,created_at,updated_at)
	    VALUES(?,?,?,?,?,?,?)
	    ON CONFLICT(kind,ref_id) DO UPDATE SET label=excluded.label, layer=excluded.layer, updated_at=excluded.updated_at`,
		kind, refID, label, layer, hid, ts, ts); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRow(`SELECT id FROM graph_nodes WHERE kind=? AND ref_id=?`, kind, refID).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

// resolveTopologyNodeTx 边端点解析：device 引用取本事务刚 upsert 的节点；component_instance
// 引用必须已有节点（部署回写先落图）——缺失即整单回滚，不代建不虚构。
func resolveTopologyNodeTx(tx *sql.Tx, ref TopologyNodeRef, deviceNodeIDs map[string]int64) (int64, error) {
	switch ref.Kind {
	case "device":
		if id, ok := deviceNodeIDs[ref.RefID]; ok {
			return id, nil
		}
		return 0, fmt.Errorf("device 端点 %s 未随快照声明（devices 列表缺项）", ref.RefID)
	case "component_instance":
		var id int64
		err := tx.QueryRow(`SELECT id FROM graph_nodes WHERE kind=? AND ref_id=?`, ref.Kind, ref.RefID).Scan(&id)
		if err == sql.ErrNoRows {
			return 0, fmt.Errorf("组件实例节点 %s 不存在（部署回写未落图——先回写后导入）", ref.RefID)
		}
		return id, err
	default:
		return 0, fmt.Errorf("边端点 kind 非法: %s（只许 component_instance|device）", ref.Kind)
	}
}

// upsertDiscoveryEdgeTx discovery 边幂等 upsert：已存在（同 src/dst/relation/origin）刷新
// last_seen 与 confirmed 态；不存在插入。graph_edges 无该四元组唯一约束（0001 原文），单写者
// 事务内查后插。
func upsertDiscoveryEdgeTx(tx *sql.Tx, srcNodeID, dstNodeID int64, relation string, capturedAt, ts int64) (int64, error) {
	var id int64
	err := tx.QueryRow(`SELECT id FROM graph_edges WHERE src_node_id=? AND dst_node_id=? AND relation=? AND origin=?`,
		srcNodeID, dstNodeID, relation, model.EdgeOriginDiscovery).Scan(&id)
	if err == nil {
		if _, err := tx.Exec(`UPDATE graph_edges SET state=?, last_seen_at=?, expires_at=NULL, updated_at=? WHERE id=?`,
			model.EdgeStateConfirmed, capturedAt, ts, id); err != nil {
			return 0, err
		}
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	r, err := tx.Exec(`INSERT INTO graph_edges(src_node_id,dst_node_id,origin,relation,state,last_seen_at,created_at,updated_at)
	    VALUES(?,?,?,?,?,?,?,?)`,
		srcNodeID, dstNodeID, model.EdgeOriginDiscovery, relation, model.EdgeStateConfirmed, capturedAt, ts, ts)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

// expireDiscoveryEdgesTx 全量快照衰减：该宿主域内（端点任一挂在该主机）未随本次快照出现的
// 存量 discovery 边置 expired（expires_at=本快照时刻）。设备节点挂快照宿主（host_id），
// 组件节点由部署回写挂宿主，域判定按端点 host_id。
func expireDiscoveryEdgesTx(tx *sql.Tx, hostID int64, kept map[int64]bool, capturedAt, ts int64) (int64, error) {
	rows, err := tx.Query(`SELECT e.id FROM graph_edges e
	    JOIN graph_nodes s ON s.id = e.src_node_id
	    JOIN graph_nodes d ON d.id = e.dst_node_id
	    WHERE e.origin=? AND e.state<>? AND (s.host_id=? OR d.host_id=?)`,
		model.EdgeOriginDiscovery, model.EdgeStateExpired, hostID, hostID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var stale []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		if !kept[id] {
			stale = append(stale, id)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, id := range stale {
		if _, err := tx.Exec(`UPDATE graph_edges SET state=?, expires_at=?, updated_at=? WHERE id=?`,
			model.EdgeStateExpired, capturedAt, ts, id); err != nil {
			return 0, err
		}
	}
	return int64(len(stale)), nil
}
