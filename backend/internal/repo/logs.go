// Package repo —— 平台自身日志落库与 L1 检索投影（task-fix-placeholders）。
// L1 数据源三路：
//   - platform_logs：平台自身日志（HTTP 访问 / 应用日志，logsink 运行时写入）；
//   - deploy_orders.steps：部署订单步骤日志（JSON 执行视图，检索时投影——不复制不双账）；
//   - tasks / task_events：任务事件与任务终态（投影同上）。
//
// 设备 syslog 月分库（DESIGN §3.7）仍归 WP-08 全链，不在本文件。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// 日志级别枚举（序：info < warn < error；检索「该级及以上」按此序比较）。
const (
	LogLevelInfo  = "info"
	LogLevelWarn  = "warn"
	LogLevelError = "error"
)

// LogRank 级别序数值（未知级别按 info 处理，不放大）。
func LogRank(level string) int {
	switch level {
	case LogLevelWarn:
		return 1
	case LogLevelError:
		return 2
	default:
		return 0
	}
}

// LogRow L1 检索统一行（三源投影同形）。
type LogRow struct {
	TS        int64  `json:"ts"`
	Level     string `json:"level"`
	Source    string `json:"source"` // platform|deploy|task
	Message   string `json:"message"`
	RefKind   string `json:"ref_kind,omitempty"` // platform_log|deploy_order|task
	RefID     string `json:"ref_id,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

// Key 游标 tiebreak 键（(ts,Key) 双键 keyset；禁 offset）。同刻多行时全序稳定。
func (r LogRow) Key() string {
	return r.RefKind + ":" + r.RefID + ":" + r.Message
}

// PlatformLogIn 平台自身日志写入载体（logsink 批量通道）。
type PlatformLogIn struct {
	TS        int64
	Level     string
	Source    string
	Message   string
	RequestID string
}

// InsertPlatformLog 单条写入平台自身日志（测试与一次性路径）。
func (d *DB) InsertPlatformLog(ts int64, level, source, message, requestID string) error {
	return d.InsertPlatformLogsBatch([]PlatformLogIn{{TS: ts, Level: level, Source: source, Message: message, RequestID: requestID}})
}

// InsertPlatformLogsBatch 批量写入平台自身日志（单事务；logsink 落库唯一 SQL 位）。
func (d *DB) InsertPlatformLogsBatch(elems []PlatformLogIn) error {
	if len(elems) == 0 {
		return nil
	}
	return d.Write(func(tx *sql.Tx) error {
		for _, e := range elems {
			if _, err := tx.Exec(`INSERT INTO platform_logs(ts,level,source,message,request_id,created_at) VALUES(?,?,?,?,?,?)`,
				e.TS, e.Level, e.Source, e.Message, nullableStr(e.RequestID), e.TS); err != nil {
				return fmt.Errorf("platform_logs 写入失败: %w", err)
			}
		}
		return nil
	})
}

func nullableStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// SearchPlatformLogs 平台自身日志窗口查询（按 ts 升序读出；归并排序与游标归调用方）。
func (d *DB) SearchPlatformLogs(from, to int64, minRank int, keywords []string, capRows int) ([]LogRow, error) {
	q := `SELECT id,ts,level,source,message,COALESCE(request_id,'') FROM platform_logs WHERE ts>=? AND ts<=?`
	args := []any{from, to}
	if levels := levelList(minRank); len(levels) > 0 {
		q += ` AND level IN (` + strings.Repeat("?,", len(levels)-1) + `?)`
		for _, lv := range levels {
			args = append(args, lv)
		}
	}
	for _, kw := range keywords {
		q += ` AND message LIKE ? ESCAPE '\'`
		args = append(args, likePattern(kw))
	}
	q += ` ORDER BY ts, id LIMIT ?`
	args = append(args, capRows)
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LogRow{}
	for rows.Next() {
		var id int64
		var r LogRow
		if err := rows.Scan(&id, &r.TS, &r.Level, &r.Source, &r.Message, &r.RequestID); err != nil {
			return nil, err
		}
		r.Source, r.RefKind, r.RefID = "platform", "platform_log", fmt.Sprintf("%d", id)
		out = append(out, r)
	}
	return out, rows.Err()
}

// levelList 「该级及以上」的级别集合（minRank 0=info→全三级；1=warn 起；2=仅 error）。
func levelList(minRank int) []string {
	all := []string{LogLevelInfo, LogLevelWarn, LogLevelError}
	if minRank >= len(all) {
		minRank = len(all) - 1
	}
	return all[minRank:]
}

// likePattern 关键字转 LIKE 模式（%_与转义符自身转义；ASCII 大小写不敏感由 SQLite LIKE 承担）。
func likePattern(kw string) string {
	var b strings.Builder
	b.WriteByte('%')
	for _, c := range kw {
		switch c {
		case '\\', '%', '_':
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	b.WriteByte('%')
	return b.String()
}

// DeployLogRows 部署订单步骤日志投影：窗口内有动作的订单（创建 ≤ to 且 最近动作 ≥ from），
// steps JSON 逐步展开。ts=步骤起止时刻（缺则回退订单创建时刻——库内既有时间，不编造）；
// level：failed 步=error，skipped 步=warn（被失败截停的余步），其余=info。
// capOrders 扫描上限（防全表投影；触顶返回 truncated=true 由出参 scan_truncated 显形）。
func (d *DB) DeployLogRows(from, to int64, capOrders int) ([]LogRow, bool, error) {
	q := `SELECT id,order_type,created_at,COALESCE(steps,'') FROM deploy_orders
	      WHERE created_at<=? AND COALESCE(finished_at,started_at,created_at)>=?
	      ORDER BY id`
	rs, err := d.Query(q, to, from)
	if err != nil {
		return nil, false, err
	}
	defer rs.Close()
	out := []LogRow{}
	scanned := 0
	truncated := false
	for rs.Next() {
		var id, created int64
		var otype, stepsJSON string
		if err := rs.Scan(&id, &otype, &created, &stepsJSON); err != nil {
			return nil, false, err
		}
		scanned++
		if scanned > capOrders {
			truncated = true
			break
		}
		var steps model.OrderSteps
		if stepsJSON != "" {
			if err := json.Unmarshal([]byte(stepsJSON), &steps); err != nil {
				return nil, false, fmt.Errorf("订单 %d steps 解析失败: %w", id, err)
			}
		}
		for _, h := range steps.Hosts {
			for _, s := range h.Steps {
				ts := created
				if s.FinishedAt != nil && *s.FinishedAt > 0 {
					ts = *s.FinishedAt
				} else if s.StartedAt != nil && *s.StartedAt > 0 {
					ts = *s.StartedAt
				}
				if ts < from || ts > to {
					continue
				}
				level := LogLevelInfo
				switch s.Status {
				case model.StepFailed:
					level = LogLevelError
				case model.StepSkipped:
					level = LogLevelWarn
				}
				msg := fmt.Sprintf("部署订单 #%d [%s] 主机 %s 步骤 %d/%s %s: %s",
					id, otype, h.HostName, s.Seq, s.Stage, s.Action, s.Status)
				if s.Error != "" {
					msg += " — " + s.Error
				}
				out = append(out, LogRow{
					TS: ts, Level: level, Source: "deploy", Message: msg,
					RefKind: "deploy_order", RefID: fmt.Sprintf("%d", id),
				})
			}
		}
	}
	return out, truncated, rs.Err()
}

// TaskLogRows 任务日志投影：task_events 逐条（level=info；事件类型随消息显形）+
// 任务终态行（failed/cancelled → error/warn，ts=finished_at 缺则 heartbeat/created）。
// capEvents 扫描上限，触顶 truncated=true。
func (d *DB) TaskLogRows(from, to int64, capEvents int) ([]LogRow, bool, error) {
	q := `SELECT e.task_id,e.type,COALESCE(e.payload,''),e.created_at,t.kind
	      FROM task_events e JOIN tasks t ON t.id=e.task_id
	      WHERE e.created_at>=? AND e.created_at<=? ORDER BY e.created_at, e.id`
	rs, err := d.Query(q, from, to)
	if err != nil {
		return nil, false, err
	}
	defer rs.Close()
	out := []LogRow{}
	n := 0
	truncated := false
	for rs.Next() {
		n++
		if n > capEvents {
			truncated = true
			break
		}
		var taskID, ts int64
		var typ, payload, kind string
		if err := rs.Scan(&taskID, &typ, &payload, &ts, &kind); err != nil {
			return nil, false, err
		}
		sum := payload
		if len(sum) > 200 {
			sum = sum[:200] + "…"
		}
		out = append(out, LogRow{
			TS: ts, Level: LogLevelInfo, Source: "task",
			Message: fmt.Sprintf("任务 #%d [%s] 事件 %s: %s", taskID, kind, typ, sum),
			RefKind: "task", RefID: fmt.Sprintf("%d", taskID),
		})
	}
	if err := rs.Err(); err != nil {
		return nil, false, err
	}
	// 任务终态行：failed/cancelled 任务在窗口内收尾的，逐单一条（排障最关心的失败账面）。
	tq := `SELECT id,kind,status,COALESCE(error_class,''),COALESCE(error_msg,''),
	      COALESCE(finished_at,heartbeat_at,created_at) FROM tasks
	      WHERE status IN ('` + model.TaskStatusFailed + `','` + model.TaskStatusCancelled + `')
	      AND COALESCE(finished_at,heartbeat_at,created_at)>=? AND COALESCE(finished_at,heartbeat_at,created_at)<=?`
	trs, err := d.Query(tq, from, to)
	if err != nil {
		return nil, false, err
	}
	defer trs.Close()
	for trs.Next() {
		var id, ts int64
		var kind, status, eclass, emsg string
		if err := trs.Scan(&id, &kind, &status, &eclass, &emsg, &ts); err != nil {
			return nil, false, err
		}
		level := LogLevelError
		if status == "cancelled" {
			level = LogLevelWarn
		}
		msg := fmt.Sprintf("任务 #%d [%s] 终态 %s", id, kind, status)
		if eclass != "" {
			msg += "（" + eclass + "）"
		}
		if emsg != "" {
			msg += " — " + emsg
		}
		out = append(out, LogRow{TS: ts, Level: level, Source: "task", Message: msg,
			RefKind: "task", RefID: fmt.Sprintf("%d", id)})
	}
	return out, truncated, trs.Err()
}
