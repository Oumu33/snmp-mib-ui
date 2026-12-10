// deploy.go —— 部署订单数据访问（WP-04；deploy_orders 双状态机之一）：
//
//	幂等键=计划哈希（同计划重复提交只认同一订单，禁第二行）；订单与步骤(steps JSON)
//	的状态迁移走本层守卫；建单/续装与审计同事务（audit_log 只增不改）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// CreateOrderParams 建单参数（幂等在层内完成：同 plan_hash 直接回既有订单 ID）。
type CreateOrderParams struct {
	OrderType string
	PlanHash  string
	// IdempotencyKey 显式幂等键覆盖（ 实机状态闸专用；空=既有口径 plan_hash）。
	// 闸开路（历史终态单不得回放、需真建新单）携 plan_hash#实机纪元：同纪元重复提交
	// 按此键回放既有行，不产生双单。禁用户输入直达此键——只由实机闸按账面纪元派生。
	IdempotencyKey string
	Targets        json.RawMessage // model.OrderTargetPlan 序列化
	Steps          json.RawMessage // model.OrderSteps 序列化（步骤骨架，全 pending）
	CreatedBy      *int64
	Actor          AuditActor
}

// OrderInflightConflictError 同实例在途单互斥（F-race）：新单与在途单在
// （主机×组件）任一格重叠——API 层据此回 409，禁 install 在途时 retire
// 先行落账、依赖组件随后被在途单拉起成孤儿（promtail/loki 实证）。
type OrderInflightConflictError struct {
	OrderID      int64
	OrderType    string
	HostID       int64
	ComponentKey string
}

func (e *OrderInflightConflictError) Error() string {
	return fmt.Sprintf("同实例在途单互斥：组件 %s（主机 #%d）已有在途%s单 #%d 未终结，install/upgrade/uninstall 不许同格并发——请等该单终结后再建单（防退役先行落账、依赖随后被拉起成孤儿）",
		e.ComponentKey, e.HostID, e.OrderType, e.OrderID)
}

// checkInflightConflictTx 在途互斥预检（建单事务内执行，与落单同事务、
// 无竞态窗口）：仅 install/upgrade/uninstall 的 execute 单参与（互为
// 阻挡方与被阻挡方）；dry_run 不落真实变更、rollback 等内部单不参与。
// 计划解析失败按不拦处理（既有建单校验另有把关，不在此叠床）。
func checkInflightConflictTx(tx *sql.Tx, p CreateOrderParams) error {
	switch p.OrderType {
	case model.OrderTypeInstall, model.OrderTypeUpgrade, model.OrderTypeUninstall:
	default:
		return nil
	}
	var np model.OrderTargetPlan
	if err := json.Unmarshal(p.Targets, &np); err != nil {
		return nil
	}
	if np.ExecMode != model.ExecModeExec {
		return nil
	}
	// 整群回滚成员退役单豁免：组流程统一协调拆除（只对已下发组开放、
	// 先解析在场化身行才建单），不是无协调的独立退役竞态。
	if np.ClusterGroupID > 0 {
		return nil
	}
	newPairs := orderPlanHostKeyPairs(np)
	if len(newPairs) == 0 {
		return nil
	}
	rows, err := tx.Query(`SELECT id, order_type, targets FROM deploy_orders
		WHERE status IN ('draft','queued','running')
		  AND order_type IN ('install','upgrade','uninstall')`)
	if err != nil {
		return fmt.Errorf("在途单互斥预检查询: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var oid int64
		var otype, raw string
		if err := rows.Scan(&oid, &otype, &raw); err != nil {
			return fmt.Errorf("在途单互斥预检扫描: %w", err)
		}
		var op model.OrderTargetPlan
		if err := json.Unmarshal([]byte(raw), &op); err != nil {
			continue
		}
		if op.ExecMode != model.ExecModeExec {
			continue
		}
		for pair := range orderPlanHostKeyPairs(op) {
			if _, hit := newPairs[pair]; hit {
				return &OrderInflightConflictError{
					OrderID: oid, OrderType: otype,
					HostID: pair.hostID, ComponentKey: pair.key,
				}
			}
		}
	}
	return rows.Err()
}

type orderHostKeyPair struct {
	hostID int64
	key    string
}

// orderPlanHostKeyPairs 计划覆盖的（主机×组件）格集：组件集取拓扑序
// ResolvedKeys（含自动补齐的依赖——依赖组件同样被本单拉起/退役，必须
// 在互斥面内），缺省回退 ComponentKeys。
func orderPlanHostKeyPairs(p model.OrderTargetPlan) map[orderHostKeyPair]struct{} {
	keys := p.ResolvedKeys
	if len(keys) == 0 {
		keys = p.ComponentKeys
	}
	out := make(map[orderHostKeyPair]struct{}, len(p.HostIDs)*len(keys))
	for _, h := range p.HostIDs {
		for _, k := range keys {
			out[orderHostKeyPair{hostID: h, key: k}] = struct{}{}
		}
	}
	return out
}

// CreateOrder 建单（幂等键=计划哈希）。返回（orderID, 幂等回放?, error）：
// 同 plan_hash 已存在 → 返回既有 ID 且 replay=true，不产生第二行（SPEC 10.2.1 第 4 步）。
func (d *DB) CreateOrder(p CreateOrderParams) (id int64, replay bool, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		id, replay, err = createOrderTx(tx, p)
		return err
	})
	return id, replay, err
}

// createOrderTx 建单事务体（CreateOrder 与 CreateOrderAndDispatchVersion 组合写共用同一实现，
// 禁两套建单造成幂等/审计分叉——FT-3 修复引入）。幂等键缺省=plan_hash（既有口径零变化）；
// 显式幂等键（ 实机闸开路）按 idempotency_key 列独立查重——同 plan_hash 可并存多行
// （历史行+实机纪元行），行身份由 idempotency_key 区分。
func createOrderTx(tx *sql.Tx, p CreateOrderParams) (id int64, replay bool, err error) {
	lookup, lookupCol := p.PlanHash, "plan_hash"
	key := p.PlanHash
	if p.IdempotencyKey != "" {
		lookup, lookupCol, key = p.IdempotencyKey, "idempotency_key", p.IdempotencyKey
	}
	err = tx.QueryRow(`SELECT id FROM deploy_orders WHERE `+lookupCol+`=?`, lookup).Scan(&id)
	if err == nil {
		replay = true
		return id, replay, nil
	}
	if err != sql.ErrNoRows {
		return 0, false, err
	}
	// 同实例在途互斥（幂等回放在前：同计划重提是同一单、不算冲突）。
	if err := checkInflightConflictTx(tx, p); err != nil {
		return 0, false, err
	}
	var createdBy any
	if p.CreatedBy != nil {
		createdBy = *p.CreatedBy
	}
	res, err := tx.Exec(`INSERT INTO deploy_orders(order_type,plan_hash,status,targets,steps,idempotency_key,created_by,created_at)
	    VALUES(?,?, 'queued',?,?,?,?,?)`,
		p.OrderType, p.PlanHash, string(p.Targets), string(p.Steps), key, createdBy, now())
	if err != nil {
		// 并发同哈希竞态：唯一键冲突按幂等回放处理
		if strings.Contains(err.Error(), "UNIQUE") {
			err2 := tx.QueryRow(`SELECT id FROM deploy_orders WHERE `+lookupCol+`=?`, lookup).Scan(&id)
			if err2 == nil {
				return id, true, nil
			}
		}
		return 0, false, fmt.Errorf("建部署订单: %w", err)
	}
	if id, err = res.LastInsertId(); err != nil {
		return 0, false, err
	}
	detail, _ := json.Marshal(map[string]any{
		"order_type": p.OrderType, "plan_hash": p.PlanHash,
		"note": "幂等键=计划哈希（SPEC 10.2.1 第 4 步）；执行归引擎异步",
	})
	return id, false, appendAuditTx(tx, AuditEntry{
		ActorID: p.Actor.ID, ActorName: p.Actor.Name, Action: model.AuditActionDeployOrderCreate,
		TargetType: model.AuditTargetDeployOrder, TargetID: fmt.Sprintf("%d", id), Detail: detail,
	})
}

// GetOrder 订单全行。
func (d *DB) GetOrder(id int64) (*model.DeployOrder, error) {
	row := d.QueryRow(`SELECT id,task_id,order_type,plan_hash,status,targets,steps,reconciliation,
	      COALESCE(idempotency_key,''),created_by,started_at,finished_at,created_at FROM deploy_orders WHERE id=?`, id)
	return scanOrder(row.Scan)
}

// HasSucceededDeployment 组件是否有真部署成功记录：存在 execute 模式的
// install/upgrade 单终态 succeeded、计划含该组件，且落单钉定（pin）的
// version_id 命中现行带摘要版本行之一——即部署的正是当前登记的制品
// （历史已删版本行/旧登记下的部署不算现行验证，退役不删单、记录长存）。
func (d *DB) HasSucceededDeployment(componentKey string) (bool, error) {
	comp, err := d.GetComponentByKey(componentKey)
	if err != nil || comp == nil {
		return false, err
	}
	vrows, err := d.Query(`SELECT id FROM component_versions WHERE component_id=?
		AND (COALESCE(image_digest,'')<>'' OR COALESCE(image_digest_oci,'')<>'')`, comp.ID)
	if err != nil {
		return false, err
	}
	validIDs := map[int64]bool{}
	for vrows.Next() {
		var id int64
		if err := vrows.Scan(&id); err != nil {
			vrows.Close()
			return false, err
		}
		validIDs[id] = true
	}
	vrows.Close()
	if err := vrows.Err(); err != nil || len(validIDs) == 0 {
		return false, err
	}
	rows, err := d.Query(`SELECT targets FROM deploy_orders
		WHERE status='succeeded' AND order_type IN ('install','upgrade') ORDER BY id DESC LIMIT 2000`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return false, err
		}
		var plan model.OrderTargetPlan
		if json.Unmarshal(raw, &plan) != nil || plan.ExecMode != model.ExecModeExec {
			continue
		}
		pin, ok := plan.Versions[componentKey]
		if ok && validIDs[pin.VersionID] {
			return true, nil
		}
	}
	return false, rows.Err()
}

// GetOrderByPlanHash 幂等查询。
func (d *DB) GetOrderByPlanHash(hash string) (*model.DeployOrder, error) {
	row := d.QueryRow(`SELECT id,task_id,order_type,plan_hash,status,targets,steps,reconciliation,
	      COALESCE(idempotency_key,''),created_by,started_at,finished_at,created_at FROM deploy_orders WHERE plan_hash=?`, hash)
	o, err := scanOrder(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return o, err
}

// GetLatestOrderByPlanHash 幂等查询·最新行：实机闸开路后同一 plan_hash 可并存多行
// （历史行 + 实机纪元行）；回放与收口一律取最新行——最新行=最近一次真实世界状态对应的那单。
func (d *DB) GetLatestOrderByPlanHash(hash string) (*model.DeployOrder, error) {
	row := d.QueryRow(`SELECT id,task_id,order_type,plan_hash,status,targets,steps,reconciliation,
	      COALESCE(idempotency_key,''),created_by,started_at,finished_at,created_at
	      FROM deploy_orders WHERE plan_hash=? ORDER BY id DESC LIMIT 1`, hash)
	o, err := scanOrder(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return o, err
}

func scanOrder(scan func(...any) error) (*model.DeployOrder, error) {
	var o model.DeployOrder
	var taskID, createdBy, startedAt, finishedAt sql.NullInt64
	var targets, steps, recon sql.NullString
	err := scan(&o.ID, &taskID, &o.OrderType, &o.PlanHash, &o.Status, &targets, &steps, &recon,
		&o.IdempotencyKey, &createdBy, &startedAt, &finishedAt, &o.CreatedAt)
	if err != nil {
		return nil, err
	}
	nullStr := func(n sql.NullString) json.RawMessage {
		if n.Valid && n.String != "" {
			return json.RawMessage(n.String)
		}
		return nil
	}
	o.Targets, o.Steps, o.Reconciliation = nullStr(targets), nullStr(steps), nullStr(recon)
	nullI64 := func(n sql.NullInt64) *int64 {
		if n.Valid {
			v := n.Int64
			return &v
		}
		return nil
	}
	o.TaskID, o.CreatedBy, o.StartedAt, o.FinishedAt = nullI64(taskID), nullI64(createdBy), nullI64(startedAt), nullI64(finishedAt)
	return &o, nil
}

// ListOrdersSummary 订单列表摘要投影（首屏载荷治理）：与 ListOrders 同筛选/分页，
// 但不取 targets/steps/reconciliation 三列重载荷（单条可达数十 KB）——列表页只用
// id/type/status/plan_hash/时间/task_id，详情走 GetOrder 全量。摘要行三列恒 null。
func (d *DB) ListOrdersSummary(status string, page, pageSize int) ([]model.DeployOrder, int, error) {
	where := "1=1"
	args := []any{}
	if status != "" {
		where += " AND status=?"
		args = append(args, status)
	}
	var total int
	if err := d.QueryRow(`SELECT COUNT(*) FROM deploy_orders WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 50
	}
	q := `SELECT o.id,o.task_id,o.order_type,o.plan_hash,o.status,NULL,NULL,NULL,
	      COALESCE(o.idempotency_key,''),o.created_by,o.started_at,o.finished_at,o.created_at,
	      COALESCE((SELECT username FROM users u WHERE u.id=o.created_by),'')
	      FROM deploy_orders o WHERE ` + where + ` ORDER BY o.id DESC LIMIT ? OFFSET ?`
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.DeployOrder{}
	for rows.Next() {
		var o model.DeployOrder
		var taskID, createdBy, startedAt, finishedAt sql.NullInt64
		var targets, steps, recon sql.NullString
		var createdByName string
		err := rows.Scan(&o.ID, &taskID, &o.OrderType, &o.PlanHash, &o.Status, &targets, &steps, &recon,
			&o.IdempotencyKey, &createdBy, &startedAt, &finishedAt, &o.CreatedAt, &createdByName)
		if err != nil {
			return nil, 0, err
		}
		o.CreatedByName = createdByName
		if taskID.Valid {
			v := taskID.Int64
			o.TaskID = &v
		}
		if createdBy.Valid {
			v := createdBy.Int64
			o.CreatedBy = &v
		}
		if startedAt.Valid {
			v := startedAt.Int64
			o.StartedAt = &v
		}
		if finishedAt.Valid {
			v := finishedAt.Int64
			o.FinishedAt = &v
		}
		out = append(out, o)
	}
	return out, total, rows.Err()
}

// ListOrders 订单列表（状态过滤 + 分页；created_by_name 经 users 表投影）。
func (d *DB) ListOrders(status string, page, pageSize int) ([]model.DeployOrder, int, error) {
	where := "1=1"
	args := []any{}
	if status != "" {
		where += " AND status=?"
		args = append(args, status)
	}
	var total int
	if err := d.QueryRow(`SELECT COUNT(*) FROM deploy_orders WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 50
	}
	q := `SELECT o.id,o.task_id,o.order_type,o.plan_hash,o.status,o.targets,o.steps,o.reconciliation,
	      COALESCE(o.idempotency_key,''),o.created_by,o.started_at,o.finished_at,o.created_at,
	      COALESCE((SELECT username FROM users u WHERE u.id=o.created_by),'')
	      FROM deploy_orders o WHERE ` + where + ` ORDER BY o.id DESC LIMIT ? OFFSET ?`
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.DeployOrder{}
	for rows.Next() {
		var o model.DeployOrder
		var taskID, createdBy, startedAt, finishedAt sql.NullInt64
		var targets, steps, recon sql.NullString
		var createdByName string
		err := rows.Scan(&o.ID, &taskID, &o.OrderType, &o.PlanHash, &o.Status, &targets, &steps, &recon,
			&o.IdempotencyKey, &createdBy, &startedAt, &finishedAt, &o.CreatedAt, &createdByName)
		if err != nil {
			return nil, 0, err
		}
		o.CreatedByName = createdByName
		if targets.Valid && targets.String != "" {
			o.Targets = json.RawMessage(targets.String)
		}
		if steps.Valid && steps.String != "" {
			o.Steps = json.RawMessage(steps.String)
		}
		if recon.Valid && recon.String != "" {
			o.Reconciliation = json.RawMessage(recon.String)
		}
		if taskID.Valid {
			v := taskID.Int64
			o.TaskID = &v
		}
		if createdBy.Valid {
			v := createdBy.Int64
			o.CreatedBy = &v
		}
		if startedAt.Valid {
			v := startedAt.Int64
			o.StartedAt = &v
		}
		if finishedAt.Valid {
			v := finishedAt.Int64
			o.FinishedAt = &v
		}
		out = append(out, o)
	}
	return out, total, rows.Err()
}

// TransitionOrder 订单状态迁移（守卫：非法迁移拒绝；running 落 started_at，终态落 finished_at）。
func (d *DB) TransitionOrder(id int64, from, to string) error {
	return d.Write(func(tx *sql.Tx) error {
		var cur string
		if err := tx.QueryRow(`SELECT status FROM deploy_orders WHERE id=?`, id).Scan(&cur); err != nil {
			return err
		}
		if cur != from {
			return fmt.Errorf("订单 %d 状态已为 %s，期望 %s（迁移被拒）", id, cur, from)
		}
		if !model.LegalOrderTransition(cur, to) {
			return fmt.Errorf("订单状态机禁止 %s → %s", cur, to)
		}
		sets := []string{"status=?"}
		args := []any{to}
		if to == model.OrderRunning && from != model.OrderRunning {
			// 续装复归 running 时不覆盖首次 started_at
			sets = append(sets, "started_at=COALESCE(started_at,?)")
			args = append(args, now())
		}
		switch to {
		case model.OrderSucceeded, model.OrderPartialFail, model.OrderFailed, model.OrderRolledBack:
			sets = append(sets, "finished_at=?")
			args = append(args, now())
		}
		args = append(args, id)
		_, err := tx.Exec(`UPDATE deploy_orders SET `+strings.Join(sets, ",")+` WHERE id=?`, args...)
		return err
	})
}

// SaveOrderSteps 整体落 steps JSON（引擎持单写者语义：每次迁移后整存，SQLite 行级开销可接受）。
func (d *DB) SaveOrderSteps(id int64, steps json.RawMessage) error {
	_, err := d.Exec(`UPDATE deploy_orders SET steps=? WHERE id=?`, string(steps), id)
	return err
}

// ResumeReset 检查点续装的步骤复位：failed/running 步骤 → pending（保留全部 succeeded 检查点），
// 主机行状态 → pending（succeeded 主机不动——不重跑已成功主机，SPEC 10.2.3）。返回复位步骤数。
// 幂等续装语义：同一计划同一主机重复执行结果一致，已落地的成功产物不因续装而返工。
func (d *DB) ResumeReset(orderID int64, actor AuditActor) (int, error) {
	reset := 0
	err := d.Write(func(tx *sql.Tx) error {
		var raw sql.NullString
		if err := tx.QueryRow(`SELECT steps FROM deploy_orders WHERE id=?`, orderID).Scan(&raw); err != nil {
			return err
		}
		if !raw.Valid || raw.String == "" {
			return fmt.Errorf("订单 %d 无步骤视图", orderID)
		}
		var ov model.OrderSteps
		if err := json.Unmarshal([]byte(raw.String), &ov); err != nil {
			return fmt.Errorf("steps JSON 解析失败: %w", err)
		}
		for hi := range ov.Hosts {
			h := &ov.Hosts[hi]
			if h.Status == model.HostRunSucceeded || h.Status == model.HostRunSkipped {
				continue // 已成功主机不重跑
			}
			for si := range h.Steps {
				s := &h.Steps[si]
				// data_verify 是本批设计性跳过（随下发/采集链点亮），复位后重跑也会再跳，保留语义
				if s.Stage == model.StageDataVerify {
					continue
				}
				switch s.Status {
				case model.StepSucceeded:
					continue // 检查点保留（不重跑已成功步骤——SPEC 10.2.3）
				case model.StepFailed, model.StepRunning, model.StepSkipped:
					// skipped 含失败级联跳过（预检未过/前序失败）与设计性跳过：一律复位 pending，
					// 重跑时设计性跳过会再次落 skipped（语义由重跑推导，不靠复位猜测）
					s.Status = model.StepPending
					s.Error, s.ErrorClass = "", ""
					s.StartedAt, s.FinishedAt = nil, nil
					s.Detail = nil
					reset++
				}
			}
			h.Status = model.HostRunPending
			h.FailureClass, h.FailureMsg = "", ""
		}
		b, err := json.Marshal(ov)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE deploy_orders SET steps=? WHERE id=?`, string(b), orderID); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"reset_steps": reset, "note": "检查点续装：已成功步骤与主机保留（SPEC 10.2.3）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionDeployOrderResume,
			TargetType: model.AuditTargetDeployOrder, TargetID: fmt.Sprintf("%d", orderID), Detail: detail,
		})
	})
	return reset, err
}

// UpsertInstanceForDeploy 部署成功的实例面回写（SPEC 10.2.1 第 5 步：执行结果回写关系链路图
// 的实例数据底座）。按（component_id, host_id）幂等 upsert；status 只在部署链内推进
// （unknown→deploying→running；失败链不动实例状态——禁涂绿）。返回 instance id。
// containerName：docker 通道实例的容器名（mibui-<key>；systemd 通道传空串=不落容器名列）。
func (d *DB) UpsertInstanceForDeploy(componentID, hostID int64, dataMode, unitName, containerName, status, deployRoot string) (int64, error) {
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		err := tx.QueryRow(`SELECT id FROM component_instances WHERE component_id=? AND host_id=?`, componentID, hostID).Scan(&id)
		if err == nil {
			_, err := tx.Exec(`UPDATE component_instances SET status=?, unit_name=?, container_name=?, updated_at=? WHERE id=?`,
				status, unitName, containerName, now(), id)
			return err
		}
		if err != sql.ErrNoRows {
			return err
		}
		ts := now()
		res, err := tx.Exec(`INSERT INTO component_instances(component_id,host_id,name,data_mode,expected_version,
		    agent_managed,unit_name,container_name,health_probe,status,created_at,updated_at)
		    VALUES(?,?,?,?,?,0,?,?,NULL,?,?,?)`,
			componentID, hostID, "mibui-"+fmt.Sprintf("%d", componentID), dataMode, "", unitName,
			containerName, status, ts, ts)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// UpsertInstanceForDeployScoped  组隔离实例回写：按（component_id, host_id,
// 落位名）匹配——docker 按 container_name、systemd 按 unit_name——同主机同组件
// 的不同组实例各占一行，互不覆盖。仅隔离基>0 的集群组单使用；其余走
// UpsertInstanceForDeploy 存量口径。
func (d *DB) UpsertInstanceForDeployScoped(componentID, hostID int64, dataMode, unitName, containerName, status, deployRoot string) (int64, error) {
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		q := `SELECT id FROM component_instances WHERE component_id=? AND host_id=?`
		args := []any{componentID, hostID}
		if containerName != "" {
			q += ` AND container_name=?`
			args = append(args, containerName)
		} else if unitName != "" {
			q += ` AND unit_name=?`
			args = append(args, unitName)
		}
		err := tx.QueryRow(q, args...).Scan(&id)
		if err == nil {
			_, err := tx.Exec(`UPDATE component_instances SET status=?, unit_name=?, container_name=?, updated_at=? WHERE id=?`,
				status, unitName, containerName, now(), id)
			return err
		}
		if err != sql.ErrNoRows {
			return err
		}
		ts := now()
		res, err := tx.Exec(`INSERT INTO component_instances(component_id,host_id,name,data_mode,expected_version,
		    agent_managed,unit_name,container_name,health_probe,status,created_at,updated_at)
		    VALUES(?,?,?,?,?,0,?,?,NULL,?,?,?)`,
			componentID, hostID, "mibui-"+fmt.Sprintf("%d", componentID), dataMode, "", unitName,
			containerName, status, ts, ts)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// OrdersDataTime 订单域数据时刻（deploy_orders 最新写入）。
func (d *DB) OrdersDataTime() (int64, error) {
	var t sql.NullInt64
	err := d.QueryRow(`SELECT MAX(created_at) FROM deploy_orders`).Scan(&t)
	if err != nil {
		return 0, err
	}
	// started/finished 晚于建单也算域内写入
	var t2 sql.NullInt64
	_ = d.QueryRow(`SELECT MAX(COALESCE(started_at,0)) FROM deploy_orders`).Scan(&t2)
	if t2.Valid && t2.Int64 > t.Int64 {
		return t2.Int64, nil
	}
	if !t.Valid {
		return 0, nil
	}
	return t.Int64, nil
}

// ---- 生命周期线实例回写（2026-11-01 返工书 4；upgrade/uninstall 执行结果回写）----

// InstanceForDeployCheck 生命周期建单闸读取：组件×主机的既有实例行（nil=无实例）。
// 建单闸用；行含 container_name/expected_version/status 供通道/同版/已部署判定。
// 本读取只查行存在不看 status——「已部署实例」的口径判定在调用闸内（升级闸拦
// status=undeployed，lifecycle 缺口清单 B1；卸载闸对 undeployed 行放行=合法对账态）。
// InstanceForDeployCheckScoped 按落位名查实例行（ 组隔离）：同 (组件,主机)
// 可有多行（每组一行），无序单查会取到他组行——隔离组场景必须按部署时写入的
// container_name/unit_name 精确匹配。无匹配返回 nil。
func (d *DB) InstanceForDeployCheckScoped(componentID, hostID int64, containerName, unitName string) (*model.ComponentInstance, error) {
	var id int64
	var err error
	if containerName != "" {
		err = d.QueryRow(`SELECT id FROM component_instances WHERE component_id=? AND host_id=? AND container_name=?`,
			componentID, hostID, containerName).Scan(&id)
	} else {
		err = d.QueryRow(`SELECT id FROM component_instances WHERE component_id=? AND host_id=? AND unit_name=?`,
			componentID, hostID, unitName).Scan(&id)
	}
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return d.GetInstanceByID(id)
}

func (d *DB) InstanceForDeployCheck(componentID, hostID int64) (*model.ComponentInstance, error) {
	var id int64
	//  根治（ 活验实锤的陷阱）：同（组件,主机）多行并存时必须取
	// 现行行——旧查询无序、实际命中最老一行，退役预览/回写会够不着现行实
	// 例（回放旧单、老行挡路）。口径：未下线行优先、同态取最新一行；只剩
	// undeployed 行时返回最新 undeployed 行（退役预览据此判「已退役」）。
	err := d.QueryRow(`SELECT id FROM component_instances WHERE component_id=? AND host_id=?
		ORDER BY (status='undeployed') ASC, id DESC`,
		componentID, hostID).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return d.GetInstanceByID(id)
}

// UpdateInstanceVersionForUpgrade 升级成功回写实例版本（version_id + expected_version）；
// 实例行必须已存在（升级对象=已部署实例——建单闸保证，行缺失报错不静默）。
// UpdateInstanceVersionForUpgradeScoped 按落位名回写升级版本（/518）：
// 同 (组件,主机) 多行并存时只动本组行。
func (d *DB) UpdateInstanceVersionForUpgradeScoped(componentID, hostID, versionID int64, version, containerName, unitName string) error {
	return d.Write(func(tx *sql.Tx) error {
		var res sql.Result
		var err error
		if containerName != "" {
			res, err = tx.Exec(`UPDATE component_instances SET version_id=?, expected_version=?, updated_at=? WHERE component_id=? AND host_id=? AND container_name=?`,
				versionID, version, now(), componentID, hostID, containerName)
		} else {
			res, err = tx.Exec(`UPDATE component_instances SET version_id=?, expected_version=?, updated_at=? WHERE component_id=? AND host_id=? AND unit_name=?`,
				versionID, version, now(), componentID, hostID, unitName)
		}
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("升级回写落空（component_id=%d host_id=%d 落位无实例行）", componentID, hostID)
		}
		return nil
	})
}

func (d *DB) UpdateInstanceVersionForUpgrade(componentID, hostID, versionID int64, version string) error {
	return d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE component_instances SET version_id=?, expected_version=?, updated_at=? WHERE component_id=? AND host_id=?`,
			versionID, version, now(), componentID, hostID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("升级回写落空（component_id=%d host_id=%d 无实例行）", componentID, hostID)
		}
		return nil
	})
}

// SetInstanceVersionByID 按行 id 回写实例版本（：安装成功回写面——
// writeBackInstances 握有 upsert 返回的行 id，按 id 落最精确，不走名称匹配；
// 与升级面同口径落 version_id + expected_version 两列）。
func (d *DB) SetInstanceVersionByID(id, versionID int64, version string) error {
	return d.Write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE component_instances SET version_id=?, expected_version=?, updated_at=? WHERE id=?`,
			versionID, version, now(), id)
		return err
	})
}

// MarkInstanceUndeployed 卸载成功实例置态（status=undeployed）。行保留不删——config_targets
// 等归属链引用实例行，删行断链；置态后重装走 install（UpsertInstanceForDeploy 复活同 行）。

// MarkInstanceUndeployedScoped  组隔离卸载回写：按落位名定位实例行
// （docker=container_name、systemd=unit_name），不误伤同主机同组件的他组实例。
func (d *DB) MarkInstanceUndeployedScoped(componentID, hostID int64, containerName, unitName string) (int64, error) {
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		q := `SELECT id FROM component_instances WHERE component_id=? AND host_id=?`
		args := []any{componentID, hostID}
		if containerName != "" {
			q += ` AND container_name=?`
			args = append(args, containerName)
		} else if unitName != "" {
			q += ` AND unit_name=?`
			args = append(args, unitName)
		}
		err := tx.QueryRow(q, args...).Scan(&id)
		if err == sql.ErrNoRows {
			return fmt.Errorf("卸载回写落空（component_id=%d host_id=%d 落位名不匹配）", componentID, hostID)
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE component_instances SET status=?, unit_name='', container_name='', updated_at=? WHERE id=?`,
			model.InstanceUndeployed, now(), id)
		return err
	})
	return id, err
}

func (d *DB) MarkInstanceUndeployed(componentID, hostID int64) (int64, error) {
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		err := tx.QueryRow(`SELECT id FROM component_instances WHERE component_id=? AND host_id=?
			ORDER BY (status='undeployed') ASC, id DESC`,
			componentID, hostID).Scan(&id)
		if err == sql.ErrNoRows {
			return fmt.Errorf("卸载回写落空（component_id=%d host_id=%d 无实例行）", componentID, hostID)
		}
		if err != nil {
			return err
		}
		// 件4：销部署登记——承载单元与容器名一并清空（docker 通道卸载后不再按容器名判通道；重装 Upsert 重写）
		_, err = tx.Exec(`UPDATE component_instances SET status=?, unit_name='', container_name='', updated_at=? WHERE id=?`,
			model.InstanceUndeployed, now(), id)
		return err
	})
	return id, err
}

// RemoveGraphProjectionForInstance 卸载成功图节点移除（该实例节点 + 出入边一并删——
// 拓扑真相=实例不在场；置态无状态列可依，消失是契约两选项之一）。幂等：不存在即无操作。
func (d *DB) RemoveGraphProjectionForInstance(instanceID int64) error {
	return d.Write(func(tx *sql.Tx) error {
		var nodeID int64
		err := tx.QueryRow(`SELECT id FROM graph_nodes WHERE kind=? AND ref_id=?`,
			"component_instance", fmt.Sprintf("component_instance:%d", instanceID)).Scan(&nodeID)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM graph_edges WHERE src_node_id=? OR dst_node_id=?`, nodeID, nodeID); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM graph_nodes WHERE id=?`, nodeID)
		return err
	})
}
