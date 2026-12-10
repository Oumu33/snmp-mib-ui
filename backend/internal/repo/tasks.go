// tasks.go —— 统一任务中心数据访问（B4；DESIGN §3.1 tasks/task_events 表）：
//
//	订单型任务由部署引擎装配（service/deploy/taskfeed.go），批量动作任务走 repo/batch.go；
//	task_events seq 单任务内单调递增（UNIQUE(task_id, seq)），seq 分配在串行写事务内
//	（MAX(seq)+1），与 DB.mu 单写通道叠加保证不重不跳；SSE 断线重连按 last_seq 补拉。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// EnsureOrderTask 订单型任务行装配（幂等：idempotency_key="deploy-order:<orderID>"）。
// 已存在 → 回填 deploy_orders.task_id（若空）并返回既有行；不存在 → 建行（status=queued）+
// 回填 task_id + 落首个 state 事件（seq=1）。返回（taskID, 是否新建）。
func (d *DB) EnsureOrderTask(kind, title string, orderID int64, payload json.RawMessage, createdBy *int64) (int64, bool, error) {
	key := fmt.Sprintf("deploy-order:%d", orderID)
	var taskID int64
	created := false
	err := d.Write(func(tx *sql.Tx) error {
		err := tx.QueryRow(`SELECT id FROM tasks WHERE idempotency_key=?`, key).Scan(&taskID)
		if err == nil {
			// 既有任务（续装/重复入队）：只补 task_id 指针，不重复建行
			return backfillOrderTaskID(tx, orderID, taskID)
		}
		if err != sql.ErrNoRows {
			return err
		}
		var creator any
		if createdBy != nil {
			creator = *createdBy
		}
		res, err := tx.Exec(`INSERT INTO tasks(kind,title,status,progress,idempotency_key,payload,created_by,created_at)
		    VALUES(?,?,?,0,?,?,?,?)`,
			kind, title, model.TaskStatusQueued, key, string(payload), creator, now())
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				// 并发竞态：另一路已建行 → 按既有处理
				if err2 := tx.QueryRow(`SELECT id FROM tasks WHERE idempotency_key=?`, key).Scan(&taskID); err2 == nil {
					return backfillOrderTaskID(tx, orderID, taskID)
				}
			}
			return fmt.Errorf("建任务行: %w", err)
		}
		if taskID, err = res.LastInsertId(); err != nil {
			return err
		}
		if err := backfillOrderTaskID(tx, orderID, taskID); err != nil {
			return err
		}
		created = true
		ev := mustJSON(map[string]any{
			"kind": "task", "task_status": model.TaskStatusQueued,
			"order_id": orderID, "note": "任务行建立（订单入队；事件流自此起 seq 单调递增，SSE 断线按 last_seq 补拉）",
		})
		return appendEventsTx(tx, taskID, []TaskEventIn{{Type: model.TaskEventState, Payload: ev}})
	})
	return taskID, created, err
}

// backfillOrderTaskID deploy_orders.task_id 指针回填（B4 前恒 null 的关联位自此点亮）。
func backfillOrderTaskID(tx *sql.Tx, orderID, taskID int64) error {
	_, err := tx.Exec(`UPDATE deploy_orders SET task_id=? WHERE id=? AND task_id IS NULL`, taskID, orderID)
	return err
}

// TaskEventIn 待追加事件（seq 由层内按 MAX(seq)+1 顺次分配，禁调用方自带 seq）。
type TaskEventIn struct {
	Type    string
	Payload json.RawMessage
}

// appendEventsTx 事务内追加事件（seq=COALESCE(MAX(seq),0)+1 顺次；禁调用方自带 seq）。
func appendEventsTx(tx *sql.Tx, taskID int64, evs []TaskEventIn) error {
	if len(evs) == 0 {
		return nil
	}
	var seq int64
	if err := tx.QueryRow(`SELECT COALESCE(MAX(seq),0) FROM task_events WHERE task_id=?`, taskID).Scan(&seq); err != nil {
		return err
	}
	ts := now()
	for _, ev := range evs {
		seq++
		if _, err := tx.Exec(`INSERT INTO task_events(task_id,seq,type,payload,created_at) VALUES(?,?,?,?,?)`,
			taskID, seq, ev.Type, string(ev.Payload), ts); err != nil {
			return fmt.Errorf("追加任务事件 seq=%d: %w", seq, err)
		}
	}
	return nil
}

// AppendTaskEvents 追加任务事件（独立事务；步骤差分/里程碑事件入口）。
func (d *DB) AppendTaskEvents(taskID int64, evs []TaskEventIn) error {
	if len(evs) == 0 {
		return nil
	}
	return d.Write(func(tx *sql.Tx) error {
		return appendEventsTx(tx, taskID, evs)
	})
}

// SyncOrderTask 订单执行引擎 → 任务行同步（一个事务内：状态守卫 + 进度/心跳 + 终态字段 + 事件）。
//   - 任务已 cancelled（取消为本）→ status 不回写（终态胜出），仍更新进度/心跳/result/finished_at；
//   - 状态变化落 state 事件、终态落 done 事件（同一事务，事件与账面不脱节）。
//
// 返回（旧 status, 生效 status）供调用方记日志。
func (d *DB) SyncOrderTask(taskID int64, newStatus string, progress int, terminal bool, result json.RawMessage, events []TaskEventIn) (string, string, error) {
	var oldStatus, effStatus string
	err := d.Write(func(tx *sql.Tx) error {
		var cur string
		if err := tx.QueryRow(`SELECT status FROM tasks WHERE id=?`, taskID).Scan(&cur); err != nil {
			return err
		}
		oldStatus = cur
		effStatus = cur
		if cur != model.TaskStatusCancelled {
			effStatus = newStatus
		}
		sets := []string{"status=?", "heartbeat_at=?"}
		args := []any{effStatus, now()}
		p := progress
		if terminal {
			p = 100 // 终态进度恒 100（部分成功也是账面完结——禁永久执行中）
		}
		if p > 0 {
			sets = append(sets, "progress=?")
			args = append(args, p)
		}
		if effStatus == model.TaskStatusRunning && cur != model.TaskStatusRunning {
			sets = append(sets, "started_at=COALESCE(started_at,?)")
			args = append(args, now())
		}
		if terminal {
			sets = append(sets, "finished_at=COALESCE(finished_at,?)")
			args = append(args, now())
		}
		if result != nil {
			sets = append(sets, "result=?")
			args = append(args, string(result))
		}
		args = append(args, taskID)
		if _, err := tx.Exec(`UPDATE tasks SET `+strings.Join(sets, ",")+` WHERE id=?`, args...); err != nil {
			return err
		}
		if effStatus != cur {
			events = append(events, TaskEventIn{Type: model.TaskEventState, Payload: mustJSON(map[string]any{
				"kind": "task", "task_status": effStatus, "from": cur,
				"note": terminalStatusNote(effStatus),
			})})
		}
		if terminal {
			events = append(events, TaskEventIn{Type: model.TaskEventDone, Payload: mustJSON(map[string]any{
				"kind": "task", "order_final": newStatus, "task_status": effStatus, "progress": 100,
			})})
		}
		return appendEventsTx(tx, taskID, events)
	})
	return oldStatus, effStatus, err
}

func terminalStatusNote(status string) string {
	switch status {
	case model.TaskStatusSucceeded:
		return "订单终态同步：任务成功"
	case model.TaskStatusPartial:
		return "订单终态同步：部分成功（单台停余机续——SPEC 10.2.3）"
	case model.TaskStatusFailed:
		return "订单终态同步：失败"
	}
	return ""
}

// BumpTaskProgress 进度推进（心跳同笔；进度未变则不落 progress 事件——禁事件流同值刷屏）。
func (d *DB) BumpTaskProgress(taskID int64, progress int, event json.RawMessage) error {
	return d.Write(func(tx *sql.Tx) error {
		var cur int
		if err := tx.QueryRow(`SELECT progress FROM tasks WHERE id=?`, taskID).Scan(&cur); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE tasks SET progress=?, heartbeat_at=? WHERE id=?`, progress, now(), taskID); err != nil {
			return err
		}
		if cur == progress || event == nil {
			return nil
		}
		return appendEventsTx(tx, taskID, []TaskEventIn{{Type: model.TaskEventProgress, Payload: event}})
	})
}

// CancelTask 取消任务（CAS：仅 queued/running 可取消；取消为本终态胜出，引擎终态同步不得覆盖）。
// 返回 false=任务已终态（幂等拒绝依据）。
func (d *DB) CancelTask(taskID int64, actor AuditActor, reason string, executorActive bool) (bool, error) {
	ok := false
	err := d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE tasks SET status=?, error_class=?, finished_at=?, heartbeat_at=?,
		      result=? WHERE id=? AND status IN (?,?)`,
			model.TaskStatusCancelled, "cancelled", now(), now(),
			string(mustJSON(map[string]any{
				"cancelled": true, "cancelled_by": actor.Name, "reason": reason,
				"executor_active": executorActive,
				"note":            "用户取消（取消为本终态；执行器真停——引擎终态同步不覆盖 cancelled）",
			})),
			taskID, model.TaskStatusQueued, model.TaskStatusRunning)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n == 0 {
			return nil // 已终态：CAS 不命中
		}
		ok = true
		ev := mustJSON(map[string]any{
			"kind": "task", "task_status": model.TaskStatusCancelled, "cancel": map[string]any{
				"by": actor.Name, "reason": reason, "executor_active": executorActive,
			},
			"note": "取消指令已落（执行器真停：在途通道操作随取消上下文中止，未起跑步骤不再执行；不触发自动回滚）",
		})
		if err := appendEventsTx(tx, taskID, []TaskEventIn{{Type: model.TaskEventState, Payload: ev}}); err != nil {
			return err
		}
		detail := map[string]any{"task_id": taskID, "executor_active": executorActive}
		if reason != "" {
			detail["reason"] = reason
		}
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionCancel,
			TargetType: model.AuditTargetTask, TargetID: fmt.Sprintf("%d", taskID), Detail: mustJSON(detail),
		})
	})
	return ok, err
}

// GetTask 任务全行（created_by_name 经 users 表投影）。
func (d *DB) GetTask(id int64) (*model.Task, error) {
	row := d.QueryRow(`SELECT id,kind,title,status,progress,COALESCE(idempotency_key,''),payload,result,
	      COALESCE(error_class,''),COALESCE(error_msg,''),created_by,started_at,finished_at,heartbeat_at,created_at,
	      COALESCE((SELECT username FROM users u WHERE u.id=tasks.created_by),'')
	      FROM tasks WHERE id=?`, id)
	t, err := scanTask(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return t, err
}

func scanTask(scan func(...any) error) (*model.Task, error) {
	var t model.Task
	var payload, result sql.NullString
	var createdBy, startedAt, finishedAt, heartbeatAt sql.NullInt64
	err := scan(&t.ID, &t.Kind, &t.Title, &t.Status, &t.Progress, &t.IdempotencyKey, &payload, &result,
		&t.ErrorClass, &t.ErrorMsg, &createdBy, &startedAt, &finishedAt, &heartbeatAt, &t.CreatedAt, &t.CreatedByName)
	if err != nil {
		return nil, err
	}
	if payload.Valid {
		t.Payload = json.RawMessage(payload.String)
	}
	if result.Valid {
		t.Result = json.RawMessage(result.String)
	}
	nullI64 := func(n sql.NullInt64) *int64 {
		if n.Valid {
			v := n.Int64
			return &v
		}
		return nil
	}
	t.CreatedBy, t.StartedAt, t.FinishedAt, t.HeartbeatAt =
		nullI64(createdBy), nullI64(startedAt), nullI64(finishedAt), nullI64(heartbeatAt)
	return &t, nil
}

// ListTasks 任务列表（kind/status 过滤 + 分页；id 倒序——新任务在前）。
func (d *DB) ListTasks(kind, status string, page, pageSize int) ([]model.Task, int, error) {
	where := "1=1"
	args := []any{}
	if kind != "" {
		where += " AND kind=?"
		args = append(args, kind)
	}
	if status != "" {
		where += " AND status=?"
		args = append(args, status)
	}
	var total int
	if err := d.QueryRow(`SELECT COUNT(*) FROM tasks WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 50
	}
	q := `SELECT id,kind,title,status,progress,COALESCE(idempotency_key,''),payload,result,
	      COALESCE(error_class,''),COALESCE(error_msg,''),created_by,started_at,finished_at,heartbeat_at,created_at,
	      COALESCE((SELECT username FROM users u WHERE u.id=tasks.created_by),'')
	      FROM tasks WHERE ` + where + ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.Task{}
	for rows.Next() {
		t, err := scanTask(rows.Scan)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *t)
	}
	return out, total, rows.Err()
}

// TaskEventsAfter seq > afterSeq 的事件（SSE 补拉与续推共用同一查询；seq 升序）。
func (d *DB) TaskEventsAfter(taskID, afterSeq int64, limit int) ([]model.TaskEvent, error) {
	if limit < 1 || limit > 500 {
		limit = 200
	}
	rows, err := d.Query(`SELECT id,task_id,seq,type,COALESCE(payload,''),created_at
	      FROM task_events WHERE task_id=? AND seq>? ORDER BY seq LIMIT ?`, taskID, afterSeq, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.TaskEvent{}
	for rows.Next() {
		var e model.TaskEvent
		var payload sql.NullString
		if err := rows.Scan(&e.ID, &e.TaskID, &e.Seq, &e.Type, &payload, &e.CreatedAt); err != nil {
			return nil, err
		}
		if payload.Valid {
			e.Payload = json.RawMessage(payload.String)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// TaskMaxSeq 任务当前最大 seq（前端从 detail 起 SSE 的续推锚点）。
func (d *DB) TaskMaxSeq(taskID int64) (int64, error) {
	var seq sql.NullInt64
	err := d.QueryRow(`SELECT MAX(seq) FROM task_events WHERE task_id=?`, taskID).Scan(&seq)
	if err != nil || !seq.Valid {
		return 0, err
	}
	return seq.Int64, nil
}

// TaskEventCount 事件计数（详情出参）。
func (d *DB) TaskEventCount(taskID int64) (int, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id=?`, taskID).Scan(&n)
	return n, err
}

// OrderTaskID 订单 → 任务行指针（deploy_orders.task_id；无关联返回 0）。
func (d *DB) OrderTaskID(orderID int64) (int64, error) {
	var taskID sql.NullInt64
	err := d.QueryRow(`SELECT task_id FROM deploy_orders WHERE id=?`, orderID).Scan(&taskID)
	if err != nil || !taskID.Valid {
		return 0, err
	}
	return taskID.Int64, nil
}

// TasksDataTime 任务域数据时刻（tasks 最新写入）。
func (d *DB) TasksDataTime() (int64, error) {
	var t sql.NullInt64
	err := d.QueryRow(`SELECT MAX(created_at) FROM tasks`).Scan(&t)
	if err != nil || !t.Valid {
		return 0, err
	}
	return t.Int64, nil
}

// ---- 简单同步任务（非订单型：mib-scan 等本地文件域任务；建行即 running，终态一次写全）----

// CreateSimpleTask 简单任务行建立（status=running，started_at 随行；payload 为任务域 JSON）。
func (d *DB) CreateSimpleTask(kind, title string, payload []byte, actor AuditActor) (int64, error) {
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		var creator any
		if actor.ID != nil {
			creator = *actor.ID
		}
		res, err := tx.Exec(`INSERT INTO tasks(kind,title,status,progress,payload,created_by,started_at,created_at)
		    VALUES(?,?,?,0,?,?,?,?)`, kind, title, model.TaskStatusRunning, string(payload), creator, now(), now())
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// CompleteSimpleTask 简单任务终态（succeeded/failed；result/error_msg 随行，finished_at 落时刻）。
func (d *DB) CompleteSimpleTask(id int64, status string, result any, errMsg string) error {
	return d.Write(func(tx *sql.Tx) error {
		var res any
		if result != nil {
			if b, err := json.Marshal(result); err == nil {
				res = string(b)
			}
		}
		_, err := tx.Exec(`UPDATE tasks SET status=?, result=?, error_msg=?, finished_at=?, heartbeat_at=? WHERE id=?`,
			status, res, errMsg, now(), now(), id)
		return err
	})
}
