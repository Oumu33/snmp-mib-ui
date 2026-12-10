// Package repo —— 审计底座数据访问（B3；audit_log 只增不改：本文件及全代码库禁出现
// 针对审计表的 UPDATE/DELETE 代码路径，验收项——触达即 501 兜底）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// AuditEntry 审计写入参数（统一签名：actor/action/target_type/target_id/detail，diff_summary 硬要求随写落库）。
type AuditEntry struct {
	ActorID     *int64
	ActorName   string
	Action      string
	TargetType  string
	TargetID    string
	Result      string // success|failed|partial；空串按 success 记（写操作审计缺省成功态）
	ErrorClass  string
	DiffSummary json.RawMessage
	Detail      json.RawMessage
}

// appendAuditTx 在既有写事务内追加审计行（与业务写同事务，原子）。
func appendAuditTx(tx *sql.Tx, e AuditEntry) error {
	result := e.Result
	if result == "" {
		result = model.AuditResultSuccess
	}
	detail := string(e.Detail)
	if detail == "" {
		detail = "null"
	}
	diff := string(e.DiffSummary)
	if diff == "" {
		diff = "null"
	}
	var actorID any
	if e.ActorID != nil {
		actorID = *e.ActorID
	}
	_, err := tx.Exec(`INSERT INTO audit_log(actor_id,actor_name,action,target_type,target_id,
	    diff_summary,result,error_class,detail,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		actorID, e.ActorName, e.Action, e.TargetType, e.TargetID, diff, result, e.ErrorClass, detail, now())
	if err != nil {
		return fmt.Errorf("审计写入 %s %s/%s: %w", e.Action, e.TargetType, e.TargetID, err)
	}
	return nil
}

// AppendAudit 独立审计写入（无业务写相伴的事件，如登录成功/失败/锁定）。
func (d *DB) AppendAudit(e AuditEntry) error {
	return d.Write(func(tx *sql.Tx) error {
		return appendAuditTx(tx, e)
	})
}

// AuditFilter 查询过滤（按人 / 对象 / 时间窗三维度 + action；全 AND 口径，CSV 导出与列表共用）。
type AuditFilter struct {
	Actor      string // actor_name 精确匹配（登录事件 actor_name=用户名，匿名来源为 "system"）
	TargetType string
	TargetID   string
	Action     string
	From       int64 // UTC ms 含
	To         int64 // UTC ms 含
}

func (f AuditFilter) where() (string, []any) {
	w := []string{"1=1"}
	args := []any{}
	if f.Actor != "" {
		w = append(w, "actor_name=?")
		args = append(args, f.Actor)
	}
	if f.TargetType != "" {
		w = append(w, "target_type=?")
		args = append(args, f.TargetType)
	}
	if f.TargetID != "" {
		w = append(w, "target_id=?")
		args = append(args, f.TargetID)
	}
	if f.Action != "" {
		w = append(w, "action=?")
		args = append(args, f.Action)
	}
	if f.From > 0 {
		w = append(w, "created_at>=?")
		args = append(args, f.From)
	}
	if f.To > 0 {
		w = append(w, "created_at<=?")
		args = append(args, f.To)
	}
	return strings.Join(w, " AND "), args
}

func scanAuditRows(rows *sql.Rows) ([]model.AuditLog, error) {
	defer rows.Close()
	out := []model.AuditLog{}
	for rows.Next() {
		var a model.AuditLog
		var actorID, cvFrom, cvTo, taskID sql.NullInt64
		var diff, detail string
		if err := rows.Scan(&a.ID, &actorID, &a.ActorName, &a.Action, &a.TargetType, &a.TargetID,
			&cvFrom, &cvTo, &diff, &a.Result, &a.ErrorClass, &taskID, &detail, &a.CreatedAt); err != nil {
			return nil, err
		}
		if actorID.Valid {
			v := actorID.Int64
			a.ActorID = &v
		}
		if cvFrom.Valid {
			v := cvFrom.Int64
			a.ConfigVersionFrom = &v
		}
		if cvTo.Valid {
			v := cvTo.Int64
			a.ConfigVersionTo = &v
		}
		if taskID.Valid {
			v := taskID.Int64
			a.TaskID = &v
		}
		if diff != "" && diff != "null" {
			a.DiffSummary = json.RawMessage(diff)
		}
		if detail != "" && detail != "null" {
			a.Detail = json.RawMessage(detail)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

const auditCols = `id,actor_id,actor_name,action,target_type,target_id,config_version_from,
      config_version_to,COALESCE(diff_summary,''),result,COALESCE(error_class,''),task_id,
      COALESCE(CAST(detail AS TEXT),''),created_at`

// ListAudit 过滤分页查询（created_at 倒序）。
func (d *DB) ListAudit(f AuditFilter, page, pageSize int) ([]model.AuditLog, int, error) {
	w, args := f.where()
	var total int
	if err := d.QueryRow("SELECT COUNT(*) FROM audit_log WHERE "+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 50
	}
	rows, err := d.Query(`SELECT `+auditCols+` FROM audit_log WHERE `+w+
		` ORDER BY id DESC LIMIT ? OFFSET ?`, append(args, pageSize, (page-1)*pageSize)...)
	if err != nil {
		return nil, 0, err
	}
	out, err := scanAuditRows(rows)
	if err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// ListAuditAll 全量同口径查询（CSV 导出用；行数必须与列表 total 一致）。
func (d *DB) ListAuditAll(f AuditFilter) ([]model.AuditLog, error) {
	w, args := f.where()
	rows, err := d.Query(`SELECT `+auditCols+` FROM audit_log WHERE `+w+` ORDER BY id DESC`, args...)
	if err != nil {
		return nil, err
	}
	return scanAuditRows(rows)
}

// AuditDataTime 审计域最新数据时刻（只增表取 MAX(created_at)；无数据 0）。
func (d *DB) AuditDataTime() (int64, error) {
	var t sql.NullInt64
	if err := d.QueryRow(`SELECT MAX(created_at) FROM audit_log`).Scan(&t); err != nil {
		return 0, err
	}
	return maxNonNull(t), nil
}
