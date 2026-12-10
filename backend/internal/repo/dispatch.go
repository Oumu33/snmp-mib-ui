// dispatch.go —— 配置下发数据层（WP-04 批次二；config_versions 状态机 + deploy_orders 关联 + 审计同事务）：
//
//	状态迁移走 model.LegalConfigVersionTransition 守卫（generated→dispatched→verifying→active /
//	dispatch_failed / verify_failed / rolled_back / superseded）；下发建单、状态迁移、active 指针推进
//	全部与审计同事务（audit_log 只增不改，SPEC B3/13.2）。
//	diff 摘要与期望样本变化在建单时点落库（SPEC 3.1：下发当时必须生成 diff_summary，事后补不回历史）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// VersionStateError 版本状态机拒绝 dispatched 登记（请求语义冲突，非基础设施故障——FT-3 连带偏差：
// 该拒绝原以普通 error 裸漏 500 dispatch_failed；service 层映射 409 version_state_rejected）。
type VersionStateError struct {
	VersionID int64
	From      string
}

func (e *VersionStateError) Error() string {
	return fmt.Sprintf("版本 %d 状态机禁止 %s → dispatched（版本单调/重复下发拦截）", e.VersionID, e.From)
}

// MarkVersionDispatched 版本下发建单登记（generated→dispatched；deploy_order_id + diff 摘要 +
// 期望样本变化同事务落库，SPEC 10.3/3.1）。幂等护栏：非 generated（或 draft 的 edited/imported 特例）
// 状态拒绝——旧版本不许覆盖新版本（版本单调由 UNIQUE(target_id,version_no)+本守卫共同保证）。
// 状态机拒绝返回 *VersionStateError（请求语义冲突）；下发建单链应改走 CreateOrderAndDispatchVersion
// （建单+登记同事务，半途失败整体回滚不留 queued 孤儿单——FT-3）。
func (d *DB) MarkVersionDispatched(versionID, orderID int64, diffSummary, expectedDelta json.RawMessage, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		return markVersionDispatchedTx(tx, versionID, orderID, diffSummary, expectedDelta, actor)
	})
}

// markVersionDispatchedTx dispatched 登记事务体（MarkVersionDispatched 与 CreateOrderAndDispatchVersion
// 组合写共用同一实现，禁两套登记造成状态机/审计分叉——FT-3 修复引入）。
func markVersionDispatchedTx(tx *sql.Tx, versionID, orderID int64, diffSummary, expectedDelta json.RawMessage, actor AuditActor) error {
	var status string
	var targetID int64
	if err := tx.QueryRow(`SELECT status,target_id FROM config_versions WHERE id=?`, versionID).Scan(&status, &targetID); err != nil {
		return fmt.Errorf("版本 %d 不可读: %w", versionID, err)
	}
	if !model.LegalConfigVersionTransition(status, model.CVStatusDispatched) {
		return &VersionStateError{VersionID: versionID, From: status}
	}
	if _, err := tx.Exec(`UPDATE config_versions SET status=?, deploy_order_id=?, diff_summary=?,
	    expected_sample_delta=?, validated_at=COALESCE(validated_at,?) WHERE id=?`,
		model.CVStatusDispatched, orderID, nullJSON(diffSummary), nullJSON(expectedDelta), now(), versionID); err != nil {
		return err
	}
	detail, _ := json.Marshal(map[string]any{
		"version_id": versionID, "deploy_order_id": orderID, "from_status": status,
		"note": "下发建单（generated→dispatched）；diff 摘要与期望样本变化建单时点落库（事后补不回历史）",
	})
	return appendAuditTx(tx, AuditEntry{
		ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionConfigDispatch,
		TargetType: model.AuditTargetConfigVersion, TargetID: fmt.Sprintf("%d", versionID), Detail: detail,
	})
}

// CreateOrderAndDispatchVersion 建单与版本 dispatched 登记同事务（FT-3 修复——fulltest-alert
// 订单 9 孤儿单：旧实现 CreateOrder 落库后 MarkVersionDispatched 半途失败，订单行 queued
// 无 task 无起止无终态永挂）。任一步失败整体回滚：零孤儿订单行、订单创建审计随事务一并回滚、
// 版本状态与既有 deploy_order_id 原样。幂等回放（同 plan_hash 既有单）短路返回既有单、
// 不动版本状态（SPEC 10.2.1 第 4 步：同计划重放返回同一订单）。
func (d *DB) CreateOrderAndDispatchVersion(versionID int64, p CreateOrderParams,
	diffSummary, expectedDelta json.RawMessage, actor AuditActor) (id int64, replay bool, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		id, replay, err = createOrderTx(tx, p)
		if err != nil || replay {
			return err
		}
		return markVersionDispatchedTx(tx, versionID, id, diffSummary, expectedDelta, actor)
	})
	return id, replay, err
}

// GroupVersionReg 分组建单的一个成员登记（版本 + 其 diff 摘要/期望样本变化）。
type GroupVersionReg struct {
	VersionID     int64
	DiffSummary   json.RawMessage
	ExpectedDelta json.RawMessage
}

// CreateOrderAndDispatchGroup 分组建单（缺口① C 案）：一张订单 + 全部成员版本
// dispatched 登记同事务（FT-3 口径与单发一致——任一成员状态机拒绝整体回滚、
// 零孤儿单）。幂等回放（同 plan_hash 既有单）短路返回既有单、不动版本状态。
func (d *DB) CreateOrderAndDispatchGroup(members []GroupVersionReg, p CreateOrderParams, actor AuditActor) (id int64, replay bool, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		id, replay, err = createOrderTx(tx, p)
		if err != nil || replay {
			return err
		}
		for _, m := range members {
			if err := markVersionDispatchedTx(tx, m.VersionID, id, m.DiffSummary, m.ExpectedDelta, actor); err != nil {
				return err
			}
		}
		return nil
	})
	return id, replay, err
}

// TransitionConfigVersion 版本状态机通用迁移（守卫+审计同事务）：verifying 推进、失败态、rolled_back、
// superseded 等全部走本口（active 指针推进走 ActivateConfigVersion 专用口）。
func (d *DB) TransitionConfigVersion(versionID int64, from, to string, actor AuditActor, extra map[string]any) error {
	return d.Write(func(tx *sql.Tx) error {
		var cur string
		if err := tx.QueryRow(`SELECT status FROM config_versions WHERE id=?`, versionID).Scan(&cur); err != nil {
			return fmt.Errorf("版本 %d 不可读: %w", versionID, err)
		}
		if cur != from {
			return fmt.Errorf("版本 %d 状态已为 %s，期望 %s（迁移被拒）", versionID, cur, from)
		}
		if !model.LegalConfigVersionTransition(cur, to) {
			return fmt.Errorf("版本状态机禁止 %s → %s", cur, to)
		}
		if _, err := tx.Exec(`UPDATE config_versions SET status=? WHERE id=?`, to, versionID); err != nil {
			return err
		}
		detail := map[string]any{"version_id": versionID, "from": from, "to": to}
		for k, v := range extra {
			detail[k] = v
		}
		raw, _ := json.Marshal(detail)
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionConfigStateMove,
			TargetType: model.AuditTargetConfigVersion, TargetID: fmt.Sprintf("%d", versionID), Detail: raw,
		})
	})
}

// ActivateConfigVersion 三步终判全过后的 active 推进（SPEC 8.2 第 8 条：全过才许 active 指针推进）。
// 同事务：版本 verifying→active；config_targets.active_version_id=本版本；旧 active 版本→superseded；
// 漂移状态 in_sync（对账基线随激活更新）。审计（config_activate）同事务。
func (d *DB) ActivateConfigVersion(versionID int64, actor AuditActor) (previousActive int64, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		var curStatus string
		var targetID int64
		var versionNo int64
		if err := tx.QueryRow(`SELECT status,target_id,version_no FROM config_versions WHERE id=?`, versionID).Scan(&curStatus, &targetID, &versionNo); err != nil {
			return fmt.Errorf("版本 %d 不可读: %w", versionID, err)
		}
		if !model.LegalConfigVersionTransition(curStatus, model.CVStatusActive) {
			return fmt.Errorf("版本 %d 状态机禁止 %s → active（active 推进只许验活通过——8.2）", versionID, curStatus)
		}
		// 旧 active 显形让位（同事务）
		if err := tx.QueryRow(`SELECT COALESCE(active_version_id,0) FROM config_targets WHERE id=?`, targetID).Scan(&previousActive); err != nil {
			return err
		}
		if previousActive != 0 && previousActive != versionID {
			var prevStatus string
			if err := tx.QueryRow(`SELECT status FROM config_versions WHERE id=?`, previousActive).Scan(&prevStatus); err != nil {
				return err
			}
			if !model.LegalConfigVersionTransition(prevStatus, model.CVStatusSuperseded) {
				return fmt.Errorf("旧 active 版本 %d 状态 %s 不可让位 superseded", previousActive, prevStatus)
			}
			if _, err := tx.Exec(`UPDATE config_versions SET status=? WHERE id=?`, model.CVStatusSuperseded, previousActive); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE config_versions SET status=? WHERE id=?`, model.CVStatusActive, versionID); err != nil {
			return err
		}
		// 旧 verifying 草稿世系收口（2026-12-05 用户裁定）：同 target 比本版本
		// 更旧（version_no 更小）且仍挂 verifying 的版本，已被本版本实际取代——
		// 同事务标 superseded，不许永挂 verifying（如 v279/v280 被 v282 取代）。
		// 只收更旧者：更新的 verifying 版本可能正在验活途中，不许误收。
		sibRows, err := tx.Query(`SELECT id FROM config_versions
			WHERE target_id=? AND status=? AND version_no<? AND id<>? ORDER BY id`,
			targetID, model.CVStatusVerifying, versionNo, versionID)
		if err != nil {
			return err
		}
		supersededSiblings := []int64{}
		for sibRows.Next() {
			var sid int64
			if err := sibRows.Scan(&sid); err != nil {
				sibRows.Close()
				return err
			}
			supersededSiblings = append(supersededSiblings, sid)
		}
		sibRows.Close()
		if err := sibRows.Err(); err != nil {
			return err
		}
		for _, sid := range supersededSiblings {
			if _, err := tx.Exec(`UPDATE config_versions SET status=? WHERE id=?`, model.CVStatusSuperseded, sid); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE config_targets SET active_version_id=?, drift_status=?, updated_at=? WHERE id=?`,
			versionID, model.DriftInSync, now(), targetID); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"version_id": versionID, "target_id": targetID, "previous_active": previousActive,
			"superseded_siblings": supersededSiblings,
			"note": "三步终判全过 active 指针推进（8.2 第 8 条）；旧 active superseded 显形让位；同 target 更旧 verifying 草稿同事务收口 superseded",
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionConfigActivate,
			TargetType: model.AuditTargetConfigVersion, TargetID: fmt.Sprintf("%d", versionID), Detail: detail,
		})
	})
	return previousActive, err
}

// GetActiveVersionID 目标现行 active 版本（无 active 返回 0——从未下发/未推进）。
func (d *DB) GetActiveVersionID(targetID int64) (int64, error) {
	var av sql.NullInt64
	if err := d.QueryRow(`SELECT active_version_id FROM config_targets WHERE id=?`, targetID).Scan(&av); err != nil {
		return 0, err
	}
	if !av.Valid {
		return 0, nil
	}
	return av.Int64, nil
}

// GetConfigVersionMeta 版本元数据行（diff 基准取用；含 artifact——模块清单）。
func (d *DB) GetConfigVersionMeta(versionID int64) (*ConfigVersionMeta, error) {
	rows, err := d.Query(`SELECT id,version_no,origin,status,content_hash,validation_result,created_at
	    FROM config_versions WHERE id=?`, versionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m ConfigVersionMeta
		var vr sql.NullString
		if err := rows.Scan(&m.ID, &m.VersionNo, &m.Origin, &m.Status, &m.ContentHash, &vr, &m.CreatedAt); err != nil {
			return nil, err
		}
		if vr.Valid && vr.String != "" {
			var parsed struct {
				Artifact json.RawMessage `json:"artifact"`
				Engine   string          `json:"engine"`
			}
			if json.Unmarshal([]byte(vr.String), &parsed) == nil {
				m.Artifact = parsed.Artifact
				m.Engine = parsed.Engine
			}
		}
		return &m, nil
	}
	return nil, rows.Err()
}

// GetLatestVersionID 目标最新版本（闸一「校验针对当前 content_hash」的时点基准参照）。
func (d *DB) GetLatestVersionID(targetID int64) (int64, error) {
	var id sql.NullInt64
	if err := d.QueryRow(`SELECT MAX(id) FROM config_versions WHERE target_id=?`, targetID).Scan(&id); err != nil {
		return 0, err
	}
	if !id.Valid {
		return 0, nil
	}
	return id.Int64, nil
}

// GetEffectMatrixRow 组件×配置类别的生效矩阵行（锁定闸与生效动作依据；无行=未登记，按锁定处理）。
func (d *DB) GetEffectMatrixRow(componentID int64, configKind string) (*model.EffectMatrixRow, error) {
	row := d.QueryRow(`SELECT e.id,e.component_id,c.key,e.config_kind,e.effect_action,e.effect_mode,
	    COALESCE(e.effect_signal,''),e.verified,COALESCE(e.note,''),e.updated_at
	    FROM effect_matrix e JOIN components c ON c.id=e.component_id
	    WHERE e.component_id=? AND e.config_kind=?`, componentID, configKind)
	var r model.EffectMatrixRow
	var sig, note sql.NullString
	if err := row.Scan(&r.ID, &r.ComponentID, &r.ComponentKey, &r.ConfigKind, &r.EffectAction, &r.EffectMode,
		&sig, &r.Verified, &note, &r.UpdatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	r.EffectSignal, r.Note = sig.String, note.String
	return &r, nil
}

func nullJSON(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return string(raw)
}

// ListInstancesOfHost 主机实例清单（扩展分片解析用）。
// data_mode 列可空（0001 无 NOT NULL）：Scan 经 NullString 落码，NULL 行在建单前显式拦截
// （P2-⑤ 域B 落码——原实现 Scan 直落 string，NULL 行触发 converting NULL to string 运行时错）。
func (d *DB) ListInstancesOfHost(hostID int64) ([]model.ComponentInstance, error) {
	rows, err := d.Query(`SELECT id,component_id,host_id,name,data_mode,COALESCE(expected_version,''),
	    agent_managed,COALESCE(unit_name,''),COALESCE(container_name,''),status,created_at,updated_at
	    FROM component_instances WHERE host_id=? ORDER BY id`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ComponentInstance{}
	for rows.Next() {
		var i model.ComponentInstance
		var ver, dm sql.NullString
		if err := rows.Scan(&i.ID, &i.ComponentID, &i.HostID, &i.Name, &dm, &ver,
			&i.AgentManaged, &i.UnitName, &i.ContainerName, &i.Status, &i.CreatedAt, &i.UpdatedAt); err != nil {
			return nil, err
		}
		if !dm.Valid {
			return nil, fmt.Errorf("component_instances id=%d host_id=%d data_mode 为 NULL——建单前 NULL 校验拦截（扩展分片实例 data_mode 必须非空）", i.ID, i.HostID)
		}
		i.DataMode = dm.String
		i.ExpectedVersion = ver.String
		out = append(out, i)
	}
	return out, rows.Err()
}
