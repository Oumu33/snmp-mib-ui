// clusterdeploy.go —— 集群部署组账（M-03 缺口批，0019 迁移）：组行登记/状态迁移/终判落账 +
// 整组原子建单（组内任一节点建单失败则全组回滚、零半组落地——②整组不下发的库侧承载）。
// 逐节点订单本体复用既有 deploy_orders 行与 install 订单链（禁第二套建单实现——
// createOrderTx 共用同一事务体；FT-3 同纪律）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// CreateClusterDeployGroupParams 组行建档入参（spec_snapshot 为档位快照 JSON；order_ids 由
// DispatchClusterGroup 回填——planning 态先落账，整组建单成功才迁 dispatched）。
type CreateClusterDeployGroupParams struct {
	TemplateID      int64
	TemplateName    string
	TemplateVersion int64
	Tier            string
	SpecSnapshot    json.RawMessage
	ScaleNote       string
	// AuthCredentialID 方案 B：vmauth 入口凭据档案 id（可空；凭据本体在凭据库）。
	AuthCredentialID *int64
	// AuthReadCredentialID ：只读凭据档案 id（可空；空=读写同凭据）。
	AuthReadCredentialID *int64
	CreatedBy            *int64
	Actor                AuditActor
}

// CreateClusterDeployGroup 组行落账（status=planning 起步；审计同事务）。
func (d *DB) CreateClusterDeployGroup(p CreateClusterDeployGroupParams) (int64, error) {
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		ts := now()
		var actorID any
		if p.CreatedBy != nil {
			actorID = *p.CreatedBy
		}
		var credID, readCredID any
		if p.AuthCredentialID != nil {
			credID = *p.AuthCredentialID
		}
		if p.AuthReadCredentialID != nil {
			readCredID = *p.AuthReadCredentialID
		}
		//  隔离基分配：无任何存量组时 0（第一组=存量口径）；已有组时
		// MAX+1（组 7 等存量组恒 0、新组依次领 1、2、3…，只增不复用）。
		var groupCount, maxBase int64
		if err := tx.QueryRow(`SELECT COUNT(*), COALESCE(MAX(isolation_base),0) FROM cluster_deploy_groups`).Scan(&groupCount, &maxBase); err != nil {
			return fmt.Errorf("隔离基分配: %w", err)
		}
		isolationBase := int64(0)
		if groupCount > 0 {
			isolationBase = maxBase + 1
		}
		res, err := tx.Exec(`INSERT INTO cluster_deploy_groups(template_id,template_name,template_version,tier,spec_snapshot,order_ids,status,scale_note,auth_credential_id,auth_read_credential_id,created_by,created_at,updated_at,isolation_base)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			p.TemplateID, p.TemplateName, p.TemplateVersion, p.Tier, p.SpecSnapshot, `[]`, model.ClusterGroupPlanning,
			p.ScaleNote, credID, readCredID, actorID, ts, ts, isolationBase)
		if err != nil {
			return fmt.Errorf("建集群部署组: %w", err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"template_id": p.TemplateID, "template": p.TemplateName,
			"version": p.TemplateVersion, "tier": p.Tier, "status": model.ClusterGroupPlanning,
			"note": "集群部署组落账（②按组生成起步态；整组建单成功才迁 dispatched）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: p.CreatedBy, ActorName: p.Actor.Name, Action: "cluster_group_create",
			TargetType: model.AuditTargetClusterGroup, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	return id, err
}

// ClusterGroupOrderBinding 整组建单绑定（组行回填 order_ids + 状态迁移，同事务）。
// 单独成函数供原子建单失败后的失败落账复用（状态机迁移表见 markClusterGroupTerminal）。
func (d *DB) BindClusterGroupOrders(groupID int64, orderIDs []int64, actor AuditActor) error {
	if len(orderIDs) == 0 {
		return fmt.Errorf("整组建单结果不可为空（空集应走 failed_planning 落账）")
	}
	b, err := json.Marshal(orderIDs)
	if err != nil {
		return err
	}
	return d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE cluster_deploy_groups SET order_ids=?, status=?, updated_at=? WHERE id=? AND status=?`,
			b, model.ClusterGroupDispatched, now(), groupID, model.ClusterGroupPlanning)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("集群组 %d 状态不可从 planning 迁 dispatched（现状态非 planning）", groupID)
		}
		detail, _ := json.Marshal(map[string]any{"order_ids": orderIDs, "status": model.ClusterGroupDispatched,
			"note": "整组原子建单成功（组内任一节点建单失败即全组回滚，禁半组落地）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "cluster_group_dispatch",
			TargetType: model.AuditTargetClusterGroup, TargetID: fmt.Sprintf("%d", groupID), Detail: detail,
		})
	})
}

// MarkClusterGroupFailedPlanning 规划失败落账（status=failed_planning + 逐节点失败原因）。
func (d *DB) MarkClusterGroupFailedPlanning(groupID int64, failureDetail string, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE cluster_deploy_groups SET status=?, failure_detail=?, updated_at=? WHERE id=? AND status=?`,
			model.ClusterGroupFailedPlanning, failureDetail, now(), groupID, model.ClusterGroupPlanning)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("集群组 %d 状态不可迁 failed_planning（现状态非 planning）", groupID)
		}
		detail, _ := json.Marshal(map[string]any{"status": model.ClusterGroupFailedPlanning,
			"note": "组内节点计划生成失败——整组不下发（禁半组落地）；失败原因随组落账并进事件中心"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "cluster_group_plan_failed",
			TargetType: model.AuditTargetClusterGroup, TargetID: fmt.Sprintf("%d", groupID), Detail: detail,
		})
	})
}

// SaveClusterGroupVerdict 终判落账（③：verdict JSON + verdict_green/verdict_nongreen 状态迁移）。
func (d *DB) SaveClusterGroupVerdict(groupID int64, verdict json.RawMessage, green bool, actor AuditActor) error {
	status := model.ClusterGroupVerdictNongreen
	if green {
		status = model.ClusterGroupVerdictGreen
	}
	return d.Write(func(tx *sql.Tx) error {
		// 已回滚组落判只存 verdict 不翻 status（ 活验实锤）：回滚后自动
		// 终判（验停验空）若把 status 翻成 verdict_nongreen，组行就看不出已
		// 回滚——流程态 rolled_back 必须保住，终判徽标读 verdict 本身。
		var cur string
		if err := tx.QueryRow(`SELECT status FROM cluster_deploy_groups WHERE id=?`, groupID).Scan(&cur); err != nil {
			return err
		}
		if cur == model.ClusterGroupRolledBack {
			status = model.ClusterGroupRolledBack
		}
		res, err := tx.Exec(`UPDATE cluster_deploy_groups SET verdict=?, status=?, updated_at=? WHERE id=?`,
			verdict, status, now(), groupID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("集群组 %d 不存在（终判落账未生效）", groupID)
		}
		detail, _ := json.Marshal(map[string]any{"status": status,
			"note": "集群级终判落账（quorum/分片覆盖/副本三条件合成；未知不涂绿）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "cluster_group_verdict",
			TargetType: model.AuditTargetClusterGroup, TargetID: fmt.Sprintf("%d", groupID), Detail: detail,
		})
	})
}

// SaveClusterGroupVerdictJSON 只更新 verdict JSON（回滚验空合并落账专用）：
// 不动 status、不覆盖语义——回滚检查把 rollback_check 合并进既有 verdict 后
// 经此落账，部署终判本体与流程态都原样保住。
func (d *DB) SaveClusterGroupVerdictJSON(groupID int64, verdict json.RawMessage, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE cluster_deploy_groups SET verdict=?, updated_at=? WHERE id=?`,
			verdict, now(), groupID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("集群组 %d 不存在（验空落账未生效）", groupID)
		}
		detail, _ := json.Marshal(map[string]any{
			"note": "回滚验空合并落账（只更新 verdict.rollback_check，部署终判与组状态不动）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "cluster_group_rollback_check",
			TargetType: model.AuditTargetClusterGroup, TargetID: fmt.Sprintf("%d", groupID), Detail: detail,
		})
	})
}

// LatestGroupVerdictEventBefore 取某组在 beforeMs 之前最近一条终判事件
// （kind=cluster_group_verdict；回滚误判覆盖部署终判时据此恢复结论与时点）。
// 无则返回 nil。
func (d *DB) LatestGroupVerdictEventBefore(groupID, beforeMs int64) (*PlatformEvent, error) {
	row := d.QueryRow(`SELECT id,kind,severity,title,COALESCE(detail,''),COALESCE(source,''),
		COALESCE(ref_type,''),ref_id,read_at,created_at FROM platform_events
		WHERE kind='cluster_group_verdict' AND ref_type='cluster_deploy_group' AND ref_id=? AND created_at<?
		ORDER BY created_at DESC, id DESC LIMIT 1`, groupID, beforeMs)
	var ev PlatformEvent
	var refID sql.NullInt64
	var readAt sql.NullInt64
	if err := row.Scan(&ev.ID, &ev.Kind, &ev.Severity, &ev.Title, &ev.Detail, &ev.Source,
		&ev.RefType, &refID, &readAt, &ev.CreatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	if refID.Valid {
		ev.RefID = &refID.Int64
	}
	ev.Read = readAt.Valid
	if readAt.Valid {
		ev.ReadAt = &readAt.Int64
	}
	return &ev, nil
}

// GetClusterDeployGroup 组行回读（verdict/failure 原样）。
func (d *DB) GetClusterDeployGroup(id int64) (*model.ClusterDeployGroup, error) {
	row := d.QueryRow(`SELECT id,template_id,template_name,template_version,tier,spec_snapshot,
		COALESCE(order_ids,'[]'),status,COALESCE(failure_detail,''),COALESCE(verdict,''),
		COALESCE(scale_note,''),auth_credential_id,auth_read_credential_id,created_by,created_at,updated_at,
		COALESCE(auto_verdict_key,''),auto_verdict_at,COALESCE(auto_verdict_error,''),COALESCE(rollback_order_ids,'[]'),COALESCE(isolation_base,0),COALESCE(upgrade_state,'') FROM cluster_deploy_groups WHERE id=?`, id)
	g, err := scanClusterGroup(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return g, nil
}

// ListClusterDeployGroups 组清单（template_id 可选过滤；created_at DESC, id DESC）。
func (d *DB) ListClusterDeployGroups(templateID int64) ([]model.ClusterDeployGroup, error) {
	q := `SELECT id,template_id,template_name,template_version,tier,spec_snapshot,
		COALESCE(order_ids,'[]'),status,COALESCE(failure_detail,''),COALESCE(verdict,''),
		COALESCE(scale_note,''),auth_credential_id,auth_read_credential_id,created_by,created_at,updated_at,
		COALESCE(auto_verdict_key,''),auto_verdict_at,COALESCE(auto_verdict_error,''),COALESCE(rollback_order_ids,'[]'),COALESCE(isolation_base,0),COALESCE(upgrade_state,'') FROM cluster_deploy_groups WHERE 1=1`
	args := []any{}
	if templateID > 0 {
		q += ` AND template_id=?`
		args = append(args, templateID)
	}
	q += ` ORDER BY created_at DESC, id DESC`
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ClusterDeployGroup{}
	for rows.Next() {
		g, err := scanClusterGroup(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *g)
	}
	return out, rows.Err()
}

func scanClusterGroup(scan func(...any) error) (*model.ClusterDeployGroup, error) {
	var g model.ClusterDeployGroup
	var spec, orderIDs, verdict sql.NullString
	var created, cred, readCred sql.NullInt64
	var avKey, avErr, rbIDs sql.NullString
	var avAt sql.NullInt64
	var upState sql.NullString
	err := scan(&g.ID, &g.TemplateID, &g.TemplateName, &g.TemplateVersion, &g.Tier, &spec, &orderIDs,
		&g.Status, &g.FailureDetail, &verdict, &g.ScaleNote, &cred, &readCred, &created, &g.CreatedAt, &g.UpdatedAt,
		&avKey, &avAt, &avErr, &rbIDs, &g.IsolationBase, &upState)
	if upState.Valid && upState.String != "" {
		g.UpgradeState = json.RawMessage(upState.String)
	}
	if err != nil {
		return nil, err
	}
	if spec.Valid {
		g.SpecSnapshot = json.RawMessage(spec.String)
	}
	if orderIDs.Valid && orderIDs.String != "" {
		_ = json.Unmarshal([]byte(orderIDs.String), &g.OrderIDs)
	}
	if g.OrderIDs == nil {
		g.OrderIDs = []int64{} // 空集空数组禁 null（SPEC 13.4 口径）
	}
	if verdict.Valid && verdict.String != "" {
		g.Verdict = json.RawMessage(verdict.String)
	}
	if cred.Valid {
		v := cred.Int64
		g.AuthCredentialID = &v
	}
	if readCred.Valid {
		v := readCred.Int64
		g.AuthReadCredentialID = &v
	}
	if avKey.Valid {
		g.AutoVerdictKey = avKey.String
	}
	if avAt.Valid {
		v := avAt.Int64
		g.AutoVerdictAt = &v
	}
	if avErr.Valid {
		g.AutoVerdictError = avErr.String
	}
	if rbIDs.Valid && rbIDs.String != "" {
		_ = json.Unmarshal([]byte(rbIDs.String), &g.RollbackOrderIDs)
	}
	if created.Valid {
		v := created.Int64
		g.CreatedBy = &v
	}
	return &g, nil
}

// ClusterMembershipClaim 成员归属主张：归属组 id ＋ 该组隔离基——
// 退役守卫据隔离基按行身份判本行是否该组化身（base>0 组的化身是 -gN 落位行，
// 基础行不是它的成员），不再只按（主机,组件）对冒充。
type ClusterMembershipClaim struct {
	GroupID       int64
	IsolationBase int
}

// ClusterMembership 集群成员映射（配置管理成组呈现用）：键 "host_id|component_key" → 组 id。
// 由各组（已回滚组除外）订单 targets 反推；同键多组时后建的组胜出（组列表按 id 升序遍历覆盖）。
func (d *DB) ClusterMembership() (map[string]int64, error) {
	detailed, err := d.ClusterMembershipDetailed()
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(detailed))
	for k, v := range detailed {
		out[k] = v.GroupID
	}
	return out, nil
}

// ClusterMembershipDetailed 成员映射（带隔离基）：口径与 ClusterMembership
// 完全一致（已回滚组除外、后建组胜出），仅多带组隔离基供行级化身判定。
func (d *DB) ClusterMembershipDetailed() (map[string]ClusterMembershipClaim, error) {
	groups, err := d.ListClusterDeployGroups(0)
	if err != nil {
		return nil, err
	}
	out := map[string]ClusterMembershipClaim{}
	// 归属以最新组为准：同一 (主机,组件) 被多组先后部署过时，现行实例属于
	// 最后部署它的组。列表缺省按 id 倒序（UI 展示），这里按 id 升序遍历、
	// 后写覆盖先写（组 5 活体实证：旧组 1/3 曾抢走归属显示）。
	sort.Slice(groups, func(i, j int) bool { return groups[i].ID < groups[j].ID })
	for _, g := range groups {
		if g.Status == model.ClusterGroupRolledBack {
			continue
		}
		for _, oid := range g.OrderIDs {
			o, oerr := d.GetOrder(oid)
			if oerr != nil || o == nil {
				continue
			}
			var plan model.OrderTargetPlan
			if json.Unmarshal(o.Targets, &plan) != nil {
				continue
			}
			for _, hid := range plan.HostIDs {
				for _, k := range plan.ResolvedKeys {
					out[strconv.FormatInt(hid, 10)+"|"+k] = ClusterMembershipClaim{GroupID: g.ID, IsolationBase: g.IsolationBase}
				}
			}
		}
	}
	return out, nil
}

// MarkClusterGroupRolledBack 整群回滚落账（方案 B：逐成员 retire 单已建并入队后迁
// rolled_back；回滚单号随审计 detail 落账， 起同时落组行 rollback_order_ids
// ——自动终判需按组行直查回滚批次终态）。
// 同事务清 verdict：回滚后旧终判不再成立（组状态定版口径 2026-11-29：健康结论只认
// 最近一次终判，回滚/再下发等状态事件后无终判即未评估；rolled_back 仅为流程态，
// 不作健康结论，真机验停验空由终判/复探面另行给出）。
func (d *DB) MarkClusterGroupRolledBack(groupID int64, retireOrderIDs []int64, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		rbJSON, _ := json.Marshal(retireOrderIDs)
		// 2026-12-09 改版：回滚落账不再清 verdict——部署终判是带时点的历史
		// 事实，新版组行以进度条为主元素、终判降为带时点小字，保留原判＋
		// 后续回滚验空（rollback_check 合并）才是完整账；旧口径「清 verdict
		// 防旧判冒充现状」由呈现层时点标注取代。
		res, err := tx.Exec(`UPDATE cluster_deploy_groups SET status=?, rollback_order_ids=?, updated_at=? WHERE id=? AND status IN (?,?,?,?)`,
			model.ClusterGroupRolledBack, string(rbJSON), now(), groupID,
			model.ClusterGroupDispatched, model.ClusterGroupVerdictGreen, model.ClusterGroupVerdictNongreen, model.ClusterGroupRollbackIncomplete)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("集群组 %d 状态不可迁 rolled_back（未下发或已回滚）", groupID)
		}
		detail, _ := json.Marshal(map[string]any{"status": model.ClusterGroupRolledBack, "retire_order_ids": retireOrderIDs,
			"note": "整群回滚：逐成员实例 retire 单已整批建单入队（整群一个动作）；数据保留口径随 retire 单缺省（不 purge）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "cluster_group_rollback",
			TargetType: model.AuditTargetClusterGroup, TargetID: fmt.Sprintf("%d", groupID), Detail: detail,
		})
	})
}

// MarkClusterGroupRollbackIncomplete 整群回滚未竟落账：本轮仍有成员对
// 的本组化身行在场且未建出退役单——组账如实落 rollback_incomplete（不落
// rolled_back），残留逐对点名随审计 detail 与组行 failure_detail 显形；已建的
// 退役单照常入队执行，处置残留后可再次整群回滚收尾。同事务清 verdict（同
// rolled_back 口径：状态事件后旧终判不再成立）。
func (d *DB) MarkClusterGroupRollbackIncomplete(groupID int64, retireOrderIDs []int64, residuals []model.ClusterRollbackResidual, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		rbJSON, _ := json.Marshal(retireOrderIDs)
		parts := make([]string, 0, len(residuals))
		for _, r := range residuals {
			parts = append(parts, fmt.Sprintf("主机 %d × %s（在场化身行 %v）：%s", r.HostID, r.ComponentKey, r.InstanceIDs, r.Reason))
		}
		failDetail := "整群回滚未竟，残留未覆盖：" + strings.Join(parts, "；")
		res, err := tx.Exec(`UPDATE cluster_deploy_groups SET status=?, verdict=NULL, rollback_order_ids=?, failure_detail=?, updated_at=? WHERE id=? AND status IN (?,?,?,?)`,
			model.ClusterGroupRollbackIncomplete, string(rbJSON), failDetail, now(), groupID,
			model.ClusterGroupDispatched, model.ClusterGroupVerdictGreen, model.ClusterGroupVerdictNongreen, model.ClusterGroupRollbackIncomplete)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("集群组 %d 状态不可迁 rollback_incomplete（未下发或已回滚）", groupID)
		}
		detail, _ := json.Marshal(map[string]any{"status": model.ClusterGroupRollbackIncomplete, "retire_order_ids": retireOrderIDs,
			"residuals": residuals,
			"note":      "整群回滚未竟：残留成员对的本组化身行仍在场且未建出退役单，逐对点名如上；组账未落 rolled_back，处置后可再次整群回滚"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "cluster_group_rollback_incomplete",
			TargetType: model.AuditTargetClusterGroup, TargetID: fmt.Sprintf("%d", groupID), Detail: detail,
		})
	})
}

// CreateOrdersAtomic 整组原子建单：全部订单在同一事务内落行，任一失败整体回滚
// （②「组内任一节点计划生成失败，整组不下发——不许半组落地」的库侧最后防线：
// 计划生成面已在建单前逐节点预检，本闸防建单时刻的库层部分失败）。
// 幂等：节点计划哈希与既有单同哈希时按既有口径回放既有单 ID（replay 记录在返回值，
// 调用方据 replay 决定是否 Enqueue——与单笔建单 api 层同口径）。
func (d *DB) CreateOrdersAtomic(params []CreateOrderParams) (ids []int64, replays []bool, err error) {
	ids = make([]int64, len(params))
	replays = make([]bool, len(params))
	err = d.Write(func(tx *sql.Tx) error {
		for i := range params {
			id, replay, err := createOrderTx(tx, params[i])
			if err != nil {
				return fmt.Errorf("整组建单第 %d 个订单失败（全组回滚）: %w", i+1, err)
			}
			ids[i], replays[i] = id, replay
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return ids, replays, nil
}

// SaveClusterAutoVerdictMark  自动终判记账：批次键＋触发时刻＋失败原因
// （成功时 errText 清空）。与终判落账分开写：自动触发失败（终判未跑成）只记
// 本行显形，不动 verdict/status（未评估不许伪装结果态）。
func (d *DB) SaveClusterAutoVerdictMark(groupID int64, key string, at int64, errText string, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		var errVal any
		if errText != "" {
			errVal = errText
		}
		res, err := tx.Exec(`UPDATE cluster_deploy_groups SET auto_verdict_key=?, auto_verdict_at=?, auto_verdict_error=?, updated_at=? WHERE id=?`,
			key, at, errVal, now(), groupID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("集群组 %d 不存在（自动终判记账未生效）", groupID)
		}
		detail, _ := json.Marshal(map[string]any{"key": key, "error": errText,
			"note": " 自动终判触发记账（批次键幂等；失败原因显形于组行）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "cluster_group_auto_verdict",
			TargetType: model.AuditTargetClusterGroup, TargetID: fmt.Sprintf("%d", groupID), Detail: detail,
		})
	})
}

// SaveClusterGroupUpgradeState  滚动升级状态落组行。
func (d *DB) SaveClusterGroupUpgradeState(groupID int64, state json.RawMessage) error {
	return d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE cluster_deploy_groups SET upgrade_state=?, updated_at=? WHERE id=?`,
			string(state), now(), groupID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("集群组 %d 不存在（升级状态落账未生效）", groupID)
		}
		return nil
	})
}
