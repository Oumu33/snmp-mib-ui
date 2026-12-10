// retire.go —— 件4 卸载下线（2026-11-25）数据层：配置纳管退出 + 退役预览所需的只读查询。
//
//	① RetireConfigTargetsForInstance：卸载订单该台执行成功后，实例名下在管的 config_targets 打退出标记
//	   （retired_at/retired_reason/retired_order_id，0045 迁移），逐目标落审计 config_target_retire——
//	   不物理删，历史版本与审计全部保留。与 MarkInstanceUndeployed 同属卸载回写，失败台不调用（不误销账）。
//	② ActiveConfigTargetsForInstance：退役预览列出「将退出纳管」的目标（只列在管行）。
//	③ GraphEdgeCountForNode：退役预览列出链路图上将随节点消失的边数。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// 件4 审计动作（配置纳管退出 / 重装复位）。
const (
	AuditActionConfigTargetRetire     = "config_target_retire"
	AuditActionConfigTargetReactivate = "config_target_reactivate"
)

// RetiredConfigTarget 本次退出纳管的目标明细。
type RetiredConfigTarget struct {
	TargetID int64  `json:"target_id"`
	FilePath string `json:"file_path"`
}

// RetireConfigTargetsForInstance 实例名下在管目标退出纳管（幂等：已退出的行不重复打标、不重复审计）。
// 返回本次退出的目标（无在管目标=空切片，非错误）。
func (d *DB) RetireConfigTargetsForInstance(instanceID, orderID int64, reason string, actor AuditActor) ([]RetiredConfigTarget, error) {
	out := []RetiredConfigTarget{}
	err := d.Write(func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id, file_path FROM config_targets
		    WHERE instance_id=? AND carrier='component_instance' AND retired_at IS NULL ORDER BY id`, instanceID)
		if err != nil {
			return err
		}
		var list []RetiredConfigTarget
		for rows.Next() {
			var t RetiredConfigTarget
			if err := rows.Scan(&t.TargetID, &t.FilePath); err != nil {
				rows.Close()
				return err
			}
			list = append(list, t)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		ts := now()
		var oid any
		if orderID > 0 {
			oid = orderID
		}
		for _, t := range list {
			if _, err := tx.Exec(`UPDATE config_targets SET retired_at=?, retired_reason=?, retired_order_id=?, updated_at=? WHERE id=?`,
				ts, reason, oid, ts, t.TargetID); err != nil {
				return fmt.Errorf("配置目标 #%d 退出纳管失败: %w", t.TargetID, err)
			}
			detail, _ := json.Marshal(map[string]any{
				"instance_id": instanceID, "file_path": t.FilePath, "deploy_order_id": orderID, "reason": reason,
				"note": "实例已卸载，配置目标退出纳管（只打标不删：历史版本与审计保留；重装同文件时自动复位）",
			})
			if err := appendAuditTx(tx, AuditEntry{
				ActorID: actor.ID, ActorName: actorNameOr(actor, "system:deploy-engine"),
				Action: AuditActionConfigTargetRetire, TargetType: model.AuditTargetConfigTarget,
				TargetID: fmt.Sprintf("%d", t.TargetID), Detail: detail,
			}); err != nil {
				return err
			}
			out = append(out, t)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ActiveConfigTarget 在管目标（退役预览用）。ActiveVersionID 非空=已有
// 下发激活的版本在管该文件（兜底刷新判据）；仅草稿/生成版无激活版本时
// 目标行不治理主机现况文件——F-V3 二次打回实锤：gnmi 目标行 80 只含
// draft/generated 版、active_version_id 为空，却把旧模板刷新拦住。
type ActiveConfigTarget struct {
	TargetID        int64  `json:"target_id"`
	FilePath        string `json:"file_path"`
	Format          string `json:"format"`
	VersionCount    int    `json:"version_count"`
	ActiveVersionID *int64 `json:"active_version_id"`
}

// ActiveConfigTargetsForInstance 实例名下在管目标（retired_at IS NULL）。
func (d *DB) ActiveConfigTargetsForInstance(instanceID int64) ([]ActiveConfigTarget, error) {
	rows, err := d.Query(`SELECT t.id, t.file_path, t.format,
	      (SELECT COUNT(*) FROM config_versions v WHERE v.target_id=t.id),
	      t.active_version_id
	    FROM config_targets t
	    WHERE t.instance_id=? AND t.carrier='component_instance' AND t.retired_at IS NULL ORDER BY t.id`, instanceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ActiveConfigTarget{}
	for rows.Next() {
		var t ActiveConfigTarget
		if err := rows.Scan(&t.TargetID, &t.FilePath, &t.Format, &t.VersionCount, &t.ActiveVersionID); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GraphEdgeCountForNode 节点出入边数（退役预览：随节点一起消失的边）。
func (d *DB) GraphEdgeCountForNode(nodeID int64) (int, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM graph_edges WHERE src_node_id=? OR dst_node_id=?`, nodeID, nodeID).Scan(&n)
	return n, err
}
