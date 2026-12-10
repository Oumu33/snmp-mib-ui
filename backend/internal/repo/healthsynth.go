// Package repo —— 健康四源合成数据层：health_observations 结果历史写入与
// component_status_observations 平台探活原始观测落库（SPEC 7.1/7.2、DESIGN §5）。
// 查询侧（图状态/下钻）走既有 LatestHealth，本文件只补写入面。
package repo

import (
	"database/sql"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// HealthObsWrite 一轮合成的节点结果（health_observations 写入载体）。
// NodeID=graph_nodes.ref_id（如 component_instance:7），与查询侧 LatestHealth("graph_node", refID) 同键。
type HealthObsWrite struct {
	NodeKind      string
	NodeID        string
	State         string
	Sources       string // JSON：四源逐源 {state, at, note, applicable, ...}
	ProbeConflict int
	Basis         string // JSON：最差源/阈值/VM 可达性等判定依据
	ComputedAt    int64
}

// WriteHealthObservations 一轮合成结果批量落库（单事务）。
// health_observations 是结果历史（≥30 天），只追加不覆盖：同一节点多轮合成按 computed_at 排列，
// 查询侧取最近一条。
func (d *DB) WriteHealthObservations(rows []HealthObsWrite) error {
	if len(rows) == 0 {
		return nil
	}
	return d.Write(func(tx *sql.Tx) error {
		for _, r := range rows {
			_, err := tx.Exec(`INSERT INTO health_observations(node_kind,node_id,state,sources,probe_conflict,basis,computed_at,created_at)
			    VALUES(?,?,?,?,?,?,?,?)`,
				r.NodeKind, r.NodeID, r.State, r.Sources, r.ProbeConflict, r.Basis, r.ComputedAt, r.ComputedAt)
			if err != nil {
				return fmt.Errorf("health_observations 写入失败 node=%s/%s: %w", r.NodeKind, r.NodeID, err)
			}
		}
		return nil
	})
}

// AppendPlatformProbeObservation 源二平台侧原始观测落 component_status_observations
// （DESIGN §7.2：两路原始观测分开落表、冲突打标记；本平台 probe_local 一路由 Agent 承载，
// 未接入时只有 platform_probe 一路，不代拟 agent_local 行）。
func (d *DB) AppendPlatformProbeObservation(hostID int64, instanceID *int64, healthState, note string, tsRecv int64) error {
	return d.Write(func(tx *sql.Tx) error {
		var seq int64
		err := tx.QueryRow(`SELECT COALESCE(MAX(seq),0)+1 FROM component_status_observations
		    WHERE host_id=? AND instance_id IS ?`, hostID, instanceID).Scan(&seq)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO component_status_observations(host_id,instance_id,source,health_state,ts_recv,seq,created_at)
		    VALUES(?,?,?,?,?,?,?)`,
			hostID, instanceID, "platform_probe", healthState, tsRecv, seq, tsRecv)
		_ = note // note 列在该表无对应位（process_state/port_state 等留 WP-05 Agent 面扩展），注记随 health_observations.sources 落档
		return err
	})
}

// LatestHealthAll 全节点最近一次合成结果（GET /api/health/synthesis/last 出参；无记录返回空切片）。
func (d *DB) LatestHealthAll() ([]model.HealthObservation, error) {
	rows, err := d.Query(`SELECT o.id,o.node_kind,o.node_id,o.state,COALESCE(o.sources,''),o.probe_conflict,
	      COALESCE(o.basis,''),o.computed_at,o.created_at
	      FROM health_observations o
	      JOIN (SELECT node_kind, node_id, MAX(computed_at) AS mc
	            FROM health_observations GROUP BY node_kind, node_id) m
	      ON o.node_kind=m.node_kind AND o.node_id=m.node_id AND o.computed_at=m.mc
	      ORDER BY o.node_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.HealthObservation{}
	for rows.Next() {
		var o model.HealthObservation
		if err := rows.Scan(&o.ID, &o.NodeKind, &o.NodeID, &o.State, &o.Sources, &o.ProbeConflict, &o.Basis, &o.ComputedAt, &o.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// HealthPolicyGlobal 合成阈值（health_policies scope=global 行；无行用 DDL 缺省 3/2）。
// DESIGN §5：不设 probe_precedence 位——本表只供周期阈值与 VM 置灰开关。
func (d *DB) HealthPolicyGlobal() (downCycles, warnCycles int, freshnessSec int, vmGrey bool, err error) {
	var fs sql.NullInt64
	var vg int
	row := d.QueryRow(`SELECT down_cycles, warn_cycles, freshness_sec, vm_unreachable_grey
	    FROM health_policies WHERE scope='global' ORDER BY updated_at DESC LIMIT 1`)
	if err := row.Scan(&downCycles, &warnCycles, &fs, &vg); err != nil {
		if err == sql.ErrNoRows {
			return 3, 2, 0, true, nil
		}
		return 0, 0, 0, false, err
	}
	vmGrey = vg == 1
	if fs.Valid {
		freshnessSec = int(fs.Int64)
	}
	return downCycles, warnCycles, freshnessSec, vmGrey, nil
}
