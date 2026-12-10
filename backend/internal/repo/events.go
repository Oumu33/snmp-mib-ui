// events.go —— 站内事件中心（SPEC B17）的库侧：platform_events 读侧筛选/分页 +
// 产生方落点 InsertPlatformEvent。
// 口径：
//   - 本表只装平台事件（部署失败/备份失败/健康转红等）；Agent 增量补报在
//     agent_events、任务进度在 task_events、SNMP Trap 一期不落库——三者不并入
//     本表、不混称（B17 定版）。
//   - 产生方接线现状：部署引擎已接线（F-2：部署订单真实失败终态经
//     InsertPlatformEvent 落一行）；备份与健康合成已接线（R7 低项收尾：
//     backupsvc.Create 成功/失败各一行、healthsynth.Engine 每轮完成一行
//     —— 起同签名去重收敛，见 healthsynth.emitRoundEvent），
//     读侧对未接产生方如实空集，禁投影拼凑其他表冒充事件流。
//   - 排序写死 created_at DESC, id DESC（DESIGN §4「明确排序」）；分页钳制与
//     ListTasks 同口径（page<1→1；page_size<1 或 >200→50）。
package repo

import (
	"database/sql"
	"strings"
)

// PlatformEvent 站内事件行（B17）。
type PlatformEvent struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Severity  string `json:"severity"`
	Title     string `json:"title"`
	Detail    string `json:"detail,omitempty"`
	Source    string `json:"source,omitempty"`
	RefType   string `json:"ref_type,omitempty"`
	RefID     *int64 `json:"ref_id,omitempty"`
	Read      bool   `json:"read"`
	ReadAt    *int64 `json:"read_at,omitempty"`
	CreatedAt int64  `json:"created_at"`
}

// PlatformEventFilter 列表筛选（零值=不限）。Read 非 nil 时按已读状态过滤；
// From/To 为 ms epoch、闭区间，<=0 表示不限。
type PlatformEventFilter struct {
	Kind     string
	Severity string
	Read     *bool
	From     int64
	To       int64
}

// PlatformEventSeverities severity 合法枚举（与 platform_logs 级别口径一致）。
var PlatformEventSeverities = map[string]bool{"info": true, "warn": true, "error": true}

// InsertPlatformEvent 产生方落点：部署/备份/健康等产生方统一经此落事件行。
// created_at<=0 时取当前时刻（ms）。返回新行 id。
func (d *DB) InsertPlatformEvent(ev PlatformEvent) (int64, error) {
	if ev.CreatedAt <= 0 {
		ev.CreatedAt = now()
	}
	var detail, source, refType any
	if ev.Detail != "" {
		detail = ev.Detail
	}
	if ev.Source != "" {
		source = ev.Source
	}
	if ev.RefType != "" {
		refType = ev.RefType
	}
	var refID any
	if ev.RefID != nil {
		refID = *ev.RefID
	}
	var readAt any
	if ev.ReadAt != nil {
		readAt = *ev.ReadAt
	}
	res, err := d.Exec(`INSERT INTO platform_events(kind,severity,title,detail,source,ref_type,ref_id,read_at,created_at)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		ev.Kind, ev.Severity, ev.Title, detail, source, refType, refID, readAt, ev.CreatedAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListPlatformEvents 筛选 + 分页（total 为同筛选全量计数）。
func (d *DB) ListPlatformEvents(f PlatformEventFilter, page, pageSize int) ([]PlatformEvent, int, error) {
	where := "1=1"
	args := []any{}
	if k := strings.TrimSpace(f.Kind); k != "" {
		where += " AND kind=?"
		args = append(args, k)
	}
	if f.Severity != "" {
		where += " AND severity=?"
		args = append(args, f.Severity)
	}
	if f.Read != nil {
		if *f.Read {
			where += " AND read_at IS NOT NULL"
		} else {
			where += " AND read_at IS NULL"
		}
	}
	if f.From > 0 {
		where += " AND created_at>=?"
		args = append(args, f.From)
	}
	if f.To > 0 {
		where += " AND created_at<=?"
		args = append(args, f.To)
	}
	var total int
	if err := d.QueryRow(`SELECT COUNT(*) FROM platform_events WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 50
	}
	q := `SELECT id,kind,severity,title,COALESCE(detail,''),COALESCE(source,''),
		COALESCE(ref_type,''),ref_id,read_at,created_at
		FROM platform_events WHERE ` + where + ` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []PlatformEvent{}
	for rows.Next() {
		var ev PlatformEvent
		var refID, readAt sql.NullInt64
		if err := rows.Scan(&ev.ID, &ev.Kind, &ev.Severity, &ev.Title, &ev.Detail,
			&ev.Source, &ev.RefType, &refID, &readAt, &ev.CreatedAt); err != nil {
			return nil, 0, err
		}
		if refID.Valid {
			v := refID.Int64
			ev.RefID = &v
		}
		if readAt.Valid {
			v := readAt.Int64
			ev.ReadAt = &v
			ev.Read = true
		}
		out = append(out, ev)
	}
	return out, total, rows.Err()
}

// CountUnreadPlatformEvents 未读总数（事件中心角标口径；全表计，不受列表筛选影响）。
func (d *DB) CountUnreadPlatformEvents() (int, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM platform_events WHERE read_at IS NULL`).Scan(&n)
	return n, err
}

// LatestPlatformEventByKind 某 kind 的最近一行（无行返回 nil,nil）。
// 周期性产生方的去重判定面（：healthsynth 每轮事件与上一行同签名时收敛不刷条）。
func (d *DB) LatestPlatformEventByKind(kind string) (*PlatformEvent, error) {
	var ev PlatformEvent
	var detail, source, refType sql.NullString
	var refID, readAt sql.NullInt64
	err := d.QueryRow(`SELECT id,kind,severity,title,detail,source,ref_type,ref_id,read_at,created_at
		FROM platform_events WHERE kind=? ORDER BY created_at DESC, id DESC LIMIT 1`, kind).
		Scan(&ev.ID, &ev.Kind, &ev.Severity, &ev.Title, &detail, &source, &refType, &refID, &readAt, &ev.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ev.Detail, ev.Source, ev.RefType = detail.String, source.String, refType.String
	if refID.Valid {
		v := refID.Int64
		ev.RefID = &v
	}
	if readAt.Valid {
		v := readAt.Int64
		ev.ReadAt = &v
		ev.Read = true
	}
	return &ev, nil
}
