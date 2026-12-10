package repo

import (
	"database/sql"
	"strconv"

	"mibui-fusion/backend/internal/model"
)

// graph_projection.go —— 部署回写侧的图投影（真机校验发现即修，TASK 2026-10-30 验收 7）：
// deploy 引擎 writeBackInstances 原只落 component_instances，graph_nodes/graph_edges 仅 demo
// 种子写入——demo:false 实例上真数据图谱恒空。本投影与 seed 演示图同构：host 节点 +
// component_instance 节点 + 组件依赖边（origin=config_ref，状态 unknown 起步；状态色由查询侧
// 四源合成——投影只负责「真数据在图上可见」，不涂色、不打演示标）。

// GraphProjectionInstance 回写投影的实例条目（component_key 供 label 与依赖边匹配）。
type GraphProjectionInstance struct {
	InstanceID   int64
	ComponentKey string
}

// GraphProjectionEdge 依赖边（from/to 为 component_key；relation 取组件依赖语义词表）。
type GraphProjectionEdge struct {
	FromKey  string
	ToKey    string
	Relation string
}

// UpsertGraphProjectionForDeploy 部署成功回写时的图投影（幂等：节点 ON CONFLICT(kind,ref_id)
// DO NOTHING，边按 src/dst/relation 去重）。label=真实组件键/主机名（无演示前缀）。
func (d *DB) UpsertGraphProjectionForDeploy(hostID int64, hostName string, instances []GraphProjectionInstance, edges []GraphProjectionEdge) error {
	return d.Write(func(tx *sql.Tx) error {
		now := now()
		hostRef := "host:" + itoa64(hostID)
		if _, err := tx.Exec(`INSERT INTO graph_nodes(kind,ref_id,label,layer,host_id,created_at,updated_at)
		    VALUES(?,?,?,?,?,?,?) ON CONFLICT(kind,ref_id) DO NOTHING`,
			"host", hostRef, hostName, "", hostID, now, now); err != nil {
			return err
		}
		var hostNodeID int64
		if err := tx.QueryRow(`SELECT id FROM graph_nodes WHERE kind=? AND ref_id=?`, "host", hostRef).Scan(&hostNodeID); err != nil {
			return err
		}
		nodeBy := map[string]int64{"host": hostNodeID}
		for _, in := range instances {
			ref := "component_instance:" + itoa64(in.InstanceID)
			if _, err := tx.Exec(`INSERT INTO graph_nodes(kind,ref_id,label,layer,host_id,created_at,updated_at)
			    VALUES(?,?,?,?,?,?,?) ON CONFLICT(kind,ref_id) DO NOTHING`,
				"component_instance", ref, in.ComponentKey, layerOfComponent(in.ComponentKey), hostID, now, now); err != nil {
				return err
			}
			var id int64
			if err := tx.QueryRow(`SELECT id FROM graph_nodes WHERE kind=? AND ref_id=?`, "component_instance", ref).Scan(&id); err != nil {
				return err
			}
			nodeBy[in.ComponentKey] = id
		}
		for _, e := range edges {
			src, okSrc := nodeBy[e.FromKey]
			dst, okDst := nodeBy[e.ToKey]
			if !okSrc || !okDst {
				continue // 依赖端不在本批回写集（如 demo 实例）——不虚构边
			}
			// graph_edges 无 (src,dst,relation) 唯一约束（0001 原文）——单写者事务内查后插幂等
			var existing int64
			if err := tx.QueryRow(`SELECT id FROM graph_edges WHERE src_node_id=? AND dst_node_id=? AND relation=?`,
				src, dst, e.Relation).Scan(&existing); err == nil {
				continue
			}
			if _, err := tx.Exec(`INSERT INTO graph_edges(src_node_id,dst_node_id,origin,relation,state,created_at,updated_at)
			    VALUES(?,?,?,?,?,?,?)`,
				src, dst, model.EdgeOriginConfigRef, e.Relation, model.EdgeStateUnknown, now, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// layerOfComponent 图层归属（与 seed layerOf 同一语义，真数据侧独立一份避免 demo 依赖）。
func layerOfComponent(key string) string {
	switch key {
	case "victoria-metrics":
		return "store"
	case "grafana":
		return "present"
	case "vmalert", "alertmanager":
		return "ingest"
	default:
		return "collect"
	}
}

func itoa64(v int64) string { return strconv.FormatInt(v, 10) }
