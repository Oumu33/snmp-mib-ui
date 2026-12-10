// reconcile.go —— 件13 实例状态复探对账的库侧（0040 迁移三表：instance_reconcile_state /
// instance_reconcile_runs / oneshot_runs）。
// 口径：
//   - 复探只改 component_instances.status 一列（与 deploy 回写同列、同语义），改标走 CAS：
//     本轮开始时读到的登记态 ≠ 写回时的现态（部署链并发推进）即放弃本轮改标，不抢写。
//   - 状态翻转（final≠登记）同事务落 audit_log + platform_events 各一行；未翻转只刷新
//     对账行（checked_at/reason/evidence），不落审计不发事件——防 5 分钟一轮刷屏。
//   - Agent 快照只读 component_status_observations（source=agent_local）最近一行，不改写。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// 复探对账审计/事件口径（集中落字；model 包为多线共改文件，本件不往里加常量）。
const (
	ReconcileAuditActionFlip = "instance_reconcile_flip" // 复探改标（每次翻转一行）
	ReconcileAuditActionRun  = "instance_reconcile_run"  // 手动触发一轮（操作者留痕）
	ReconcileAuditTarget     = "component_instance"
	ReconcileEventKind       = "instance_state_flip"
	ReconcileEventSource     = "reconcile"
)

// ReconcileTarget 复探对象：已部署实例 + 主机 + 注册表组件事实（探活类型/端口——一次性判定依据）。
type ReconcileTarget struct {
	InstanceID    int64
	HostID        int64
	HostName      string
	ComponentKey  string
	InstanceName  string
	UnitName      string
	ContainerName string
	Status        string
	Probe         model.HealthProbe
	Ports         []model.PortEntry
}

// ListReconcileTargets 复探对象清单：软删主机上的实例、已卸载（undeployed）与部署中（deploying，
// 部署链正在推进，状态归部署链）的实例不入。hostID>0 时只取该主机。
func (d *DB) ListReconcileTargets(hostID int64) ([]ReconcileTarget, error) {
	q := `SELECT i.id,i.host_id,COALESCE(h.name,''),c.key,COALESCE(i.name,''),COALESCE(i.unit_name,''),
	      COALESCE(i.container_name,''),i.status,COALESCE(c.health_probe,'{}'),COALESCE(c.ports,'[]')
	      FROM component_instances i
	      JOIN components c ON c.id=i.component_id
	      JOIN hosts h ON h.id=i.host_id
	      WHERE h.deleted_at IS NULL AND i.status NOT IN (?,?)`
	args := []any{model.InstanceUndeployed, model.InstanceDeploying}
	if hostID > 0 {
		q += ` AND i.host_id=?`
		args = append(args, hostID)
	}
	q += ` ORDER BY i.host_id, i.id`
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReconcileTarget{}
	for rows.Next() {
		var t ReconcileTarget
		var probe, ports string
		if err := rows.Scan(&t.InstanceID, &t.HostID, &t.HostName, &t.ComponentKey, &t.InstanceName,
			&t.UnitName, &t.ContainerName, &t.Status, &probe, &ports); err != nil {
			return nil, err
		}
		if err := decodeJSONCol(probe, &t.Probe); err != nil {
			return nil, err
		}
		if err := decodeJSONCol(ports, &t.Ports); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ReconcileState 实例最新对账结论（instance_reconcile_state 一行）。
type ReconcileState struct {
	InstanceID       int64           `json:"instance_id"`
	HostID           int64           `json:"host_id"`
	ComponentKey     string          `json:"component_key"`
	Kind             string          `json:"kind"`
	Channel          string          `json:"channel"`
	Source           string          `json:"source"`
	Observed         string          `json:"observed"`
	RegisteredStatus string          `json:"registered_status"`
	FinalStatus      string          `json:"final_status"`
	Mismatch         bool            `json:"mismatch"`
	Reason           string          `json:"reason"`
	Evidence         json.RawMessage `json:"evidence,omitempty"`
	RestartCount     *int64          `json:"restart_count"`
	ExitCode         *int64          `json:"exit_code"`
	SinceAt          *int64          `json:"since_at"`
	CheckedAt        int64           `json:"checked_at"`
	FlippedAt        *int64          `json:"flipped_at"`
}

const reconcileStateCols = `instance_id,host_id,component_key,kind,channel,source,observed,registered_status,
	final_status,mismatch,COALESCE(reason,''),COALESCE(evidence,'null'),restart_count,exit_code,since_at,checked_at,flipped_at`

func scanReconcileState(scan func(dest ...any) error) (*ReconcileState, error) {
	var st ReconcileState
	var mismatch int
	var ev string
	var rc, ec, since, flipped sql.NullInt64
	if err := scan(&st.InstanceID, &st.HostID, &st.ComponentKey, &st.Kind, &st.Channel, &st.Source,
		&st.Observed, &st.RegisteredStatus, &st.FinalStatus, &mismatch, &st.Reason, &ev,
		&rc, &ec, &since, &st.CheckedAt, &flipped); err != nil {
		return nil, err
	}
	st.Mismatch = mismatch == 1
	if ev != "" && ev != "null" {
		st.Evidence = json.RawMessage(ev)
	}
	st.RestartCount, st.ExitCode, st.SinceAt, st.FlippedAt = nullInt64Ptr(rc), nullInt64Ptr(ec), nullInt64Ptr(since), nullInt64Ptr(flipped)
	return &st, nil
}

// GetReconcileState 单实例最新对账行（nil=从未复探）。
func (d *DB) GetReconcileState(instanceID int64) (*ReconcileState, error) {
	row := d.QueryRow(`SELECT `+reconcileStateCols+` FROM instance_reconcile_state WHERE instance_id=?`, instanceID)
	st, err := scanReconcileState(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return st, err
}

// ListReconcileStates 对账行清单（hostID>0 只取该主机；按实例 id 序）。
func (d *DB) ListReconcileStates(hostID int64) ([]ReconcileState, error) {
	q := `SELECT ` + reconcileStateCols + ` FROM instance_reconcile_state`
	args := []any{}
	if hostID > 0 {
		q += ` WHERE host_id=?`
		args = append(args, hostID)
	}
	q += ` ORDER BY instance_id`
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReconcileState{}
	for rows.Next() {
		st, err := scanReconcileState(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *st)
	}
	return out, rows.Err()
}

// ReconcileApplyOutcome 写回结果：Flipped=本轮改标（已落审计+事件）；Skipped=CAS 落空（并发推进，未写）。
type ReconcileApplyOutcome struct {
	Flipped   bool
	Skipped   bool
	CurStatus string
}

// ApplyReconcileResult 单实例对账写回（单事务）：CAS 校验登记态 → 翻转则改 status + 审计 + 事件 →
// upsert 对账行。st.RegisteredStatus 必须是本轮开始时读到的登记态；hostName 只进事件标题。
func (d *DB) ApplyReconcileResult(st ReconcileState, hostName string, actor AuditActor) (ReconcileApplyOutcome, error) {
	var out ReconcileApplyOutcome
	err := d.Write(func(tx *sql.Tx) error {
		var cur string
		err := tx.QueryRow(`SELECT status FROM component_instances WHERE id=?`, st.InstanceID).Scan(&cur)
		if err == sql.ErrNoRows {
			out.Skipped = true
			return nil
		}
		if err != nil {
			return err
		}
		out.CurStatus = cur
		if cur != st.RegisteredStatus {
			out.Skipped = true // 本轮读后部署链/卸载链改过状态：不抢写，下一轮再对
			return nil
		}
		ts := st.CheckedAt
		if ts <= 0 {
			ts = now()
		}
		var flippedAt any
		if st.FinalStatus != cur {
			res, err := tx.Exec(`UPDATE component_instances SET status=?, updated_at=? WHERE id=? AND status=?`,
				st.FinalStatus, ts, st.InstanceID, cur)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				out.Skipped = true
				return nil
			}
			out.Flipped = true
			flippedAt = ts
			diff, _ := json.Marshal(map[string]string{"from": cur, "to": st.FinalStatus})
			detail, _ := json.Marshal(map[string]any{
				"component_key": st.ComponentKey, "host_id": st.HostID, "kind": st.Kind,
				"channel": st.Channel, "source": st.Source, "observed": st.Observed, "reason": st.Reason,
			})
			if err := appendAuditTx(tx, AuditEntry{
				ActorID: actor.ID, ActorName: actor.Name, Action: ReconcileAuditActionFlip,
				TargetType: ReconcileAuditTarget, TargetID: fmt.Sprintf("%d", st.InstanceID),
				DiffSummary: diff, Detail: detail,
			}); err != nil {
				return err
			}
			title := fmt.Sprintf("实例状态复探改标：%s / %s  %s → %s", hostName, st.ComponentKey, cur, st.FinalStatus)
			if _, err := tx.Exec(`INSERT INTO platform_events(kind,severity,title,detail,source,ref_type,ref_id,read_at,created_at)
			    VALUES(?,?,?,?,?,?,?,NULL,?)`,
				ReconcileEventKind, reconcileSeverity(st.FinalStatus), title, st.Reason,
				ReconcileEventSource, ReconcileAuditTarget, st.InstanceID, ts); err != nil {
				return err
			}
		}
		mismatch := 0
		if st.Mismatch {
			mismatch = 1
		}
		var ev any
		if len(st.Evidence) > 0 {
			ev = string(st.Evidence)
		}
		_, err = tx.Exec(`INSERT INTO instance_reconcile_state(instance_id,host_id,component_key,kind,channel,source,observed,
		    registered_status,final_status,mismatch,reason,evidence,restart_count,exit_code,since_at,checked_at,flipped_at)
		    VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		    ON CONFLICT(instance_id) DO UPDATE SET host_id=excluded.host_id, component_key=excluded.component_key,
		      kind=excluded.kind, channel=excluded.channel, source=excluded.source, observed=excluded.observed,
		      registered_status=excluded.registered_status, final_status=excluded.final_status,
		      mismatch=excluded.mismatch, reason=excluded.reason, evidence=excluded.evidence,
		      restart_count=excluded.restart_count, exit_code=excluded.exit_code, since_at=excluded.since_at,
		      checked_at=excluded.checked_at,
		      flipped_at=COALESCE(excluded.flipped_at, instance_reconcile_state.flipped_at)`,
			st.InstanceID, st.HostID, st.ComponentKey, st.Kind, st.Channel, st.Source, st.Observed,
			st.RegisteredStatus, st.FinalStatus, mismatch, st.Reason, ev,
			nullInt64(st.RestartCount), nullInt64(st.ExitCode), nullInt64(st.SinceAt), ts, flippedAt)
		return err
	})
	return out, err
}

// reconcileSeverity 翻转事件级别：转异常=error；转降级/未知=warn；恢复（运行/最近运行成功）=info。
func reconcileSeverity(final string) string {
	switch final {
	case model.InstanceDown, "oneshot_failed":
		return "error"
	case model.InstanceRunning, "oneshot_succeeded":
		return "info"
	default:
		return "warn"
	}
}

// ReconcileRun 一轮复探运行账。
type ReconcileRun struct {
	ID         int64  `json:"id"`
	Trigger    string `json:"trigger"`
	Actor      string `json:"actor"`
	HostID     *int64 `json:"host_id"`
	StartedAt  int64  `json:"started_at"`
	FinishedAt int64  `json:"finished_at"`
	Total      int    `json:"total"`
	Mismatched int    `json:"mismatched"`
	Flipped    int    `json:"flipped"`
	Unknown    int    `json:"unknown"`
	Skipped    int    `json:"skipped"`
	Note       string `json:"note,omitempty"`
}

// InsertReconcileRun 落一轮运行账。
func (d *DB) InsertReconcileRun(r ReconcileRun) (int64, error) {
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO instance_reconcile_runs(trigger_kind,actor,host_id,started_at,finished_at,total,
		    mismatched,flipped,unknown,skipped,note) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			r.Trigger, r.Actor, nullInt64(r.HostID), r.StartedAt, r.FinishedAt, r.Total,
			r.Mismatched, r.Flipped, r.Unknown, r.Skipped, r.Note)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// LatestReconcileRun 最近一轮运行账（nil=从未运行）。
func (d *DB) LatestReconcileRun() (*ReconcileRun, error) {
	var r ReconcileRun
	var hid sql.NullInt64
	err := d.QueryRow(`SELECT id,trigger_kind,actor,host_id,started_at,finished_at,total,mismatched,flipped,unknown,skipped,
	    COALESCE(note,'') FROM instance_reconcile_runs ORDER BY started_at DESC, id DESC LIMIT 1`).Scan(
		&r.ID, &r.Trigger, &r.Actor, &hid, &r.StartedAt, &r.FinishedAt, &r.Total, &r.Mismatched,
		&r.Flipped, &r.Unknown, &r.Skipped, &r.Note)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.HostID = nullInt64Ptr(hid)
	return &r, nil
}

// OneshotRun 一次性任务型组件的一次运行记录（平台侧权威：退出码如实）。
type OneshotRun struct {
	ID           int64  `json:"id"`
	InstanceID   int64  `json:"instance_id"`
	HostID       int64  `json:"host_id"`
	ComponentKey string `json:"component_key"`
	StartedAt    *int64 `json:"started_at"`
	FinishedAt   int64  `json:"finished_at"`
	ExitCode     int64  `json:"exit_code"`
	Source       string `json:"source"`
	OrderID      *int64 `json:"order_id"`
	Note         string `json:"note,omitempty"`
	CreatedAt    int64  `json:"created_at"`
}

// RecordOneshotRun 落一次运行记录（产生方：部署引擎一次性运行 / 任务触发；复探只读不写）。
func (d *DB) RecordOneshotRun(r OneshotRun) (int64, error) {
	if r.FinishedAt <= 0 {
		return 0, fmt.Errorf("一次性运行记录缺 finished_at（无结束时刻不算一次运行）")
	}
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO oneshot_runs(instance_id,host_id,component_key,started_at,finished_at,exit_code,
		    source,order_id,note,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			r.InstanceID, r.HostID, r.ComponentKey, nullInt64(r.StartedAt), r.FinishedAt, r.ExitCode,
			r.Source, nullInt64(r.OrderID), r.Note, now())
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// LatestOneshotRun 实例最近一次运行记录（nil=无记录=未运行）。
func (d *DB) LatestOneshotRun(instanceID int64) (*OneshotRun, error) {
	var r OneshotRun
	var started, order sql.NullInt64
	err := d.QueryRow(`SELECT id,instance_id,host_id,component_key,started_at,finished_at,exit_code,source,order_id,
	    COALESCE(note,''),created_at FROM oneshot_runs WHERE instance_id=? ORDER BY finished_at DESC, id DESC LIMIT 1`,
		instanceID).Scan(&r.ID, &r.InstanceID, &r.HostID, &r.ComponentKey, &started, &r.FinishedAt, &r.ExitCode,
		&r.Source, &order, &r.Note, &r.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.StartedAt, r.OrderID = nullInt64Ptr(started), nullInt64Ptr(order)
	return &r, nil
}

// AgentInstanceObs Agent 快照里某实例的最近一行原始事实（source=agent_local）。
type AgentInstanceObs struct {
	InstanceKey  string `json:"instance_key"`
	ProcessState string `json:"process_state"`
	PID          *int64 `json:"pid"`
	StartedAt    *int64 `json:"started_at"`
	RestartCount *int64 `json:"restart_count"`
	TsRecv       int64  `json:"ts_recv"`
}

// LatestAgentObservation 实例最近一行 Agent 快照观测（nil=Agent 未报过该实例）。
func (d *DB) LatestAgentObservation(instanceID int64) (*AgentInstanceObs, error) {
	var o AgentInstanceObs
	var pid, started, rc sql.NullInt64
	err := d.QueryRow(`SELECT COALESCE(instance_key,''),COALESCE(process_state,''),pid,started_at,restart_count,ts_recv
	    FROM component_status_observations WHERE instance_id=? AND source='agent_local'
	    ORDER BY ts_recv DESC, id DESC LIMIT 1`, instanceID).Scan(&o.InstanceKey, &o.ProcessState, &pid, &started, &rc, &o.TsRecv)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	o.PID, o.StartedAt, o.RestartCount = nullInt64Ptr(pid), nullInt64Ptr(started), nullInt64Ptr(rc)
	return &o, nil
}
