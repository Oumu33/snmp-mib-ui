// overview.go —— 件3 平台总览数据层（GET /api/overview 的唯一查询面）：各块只读真库聚合，
// 不重算判定、不编数据。口径：
//   - 演示数据（名称带 model.DemoLabelPrefix 的主机/实例/设备，或挂在演示主机上的实例与配置目标）
//     一律单列 demo 计数，不进真实计数与分布；
//   - 健康四态取健康合成最近一轮（health_observations，node_kind=graph_node，键
//     host:<id> / component_instance:<id> / device:<id>，与 configmanage/quality 同键）；
//     无记录、grey（VM 不可达置灰）、unknown 一律记 unknown，禁默认 ok；
//   - Agent 分布逐台复用 AgentForHost（未装/在线/迟到/失联同一判定，不另起口径）；
//   - 每块独立查询、独立报错：调用方据错误把该块标 available=false + 原因，禁补 0 冒充。
package repo

import (
	"database/sql"
	"encoding/json"
	"sort"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// OverviewHealth 健康四态分布。Grey/NoRecord 为 Unknown 的子集（单独透出，便于界面说明未知来源）。
type OverviewHealth struct {
	OK         int    `json:"ok"`
	Warn       int    `json:"warn"`
	Down       int    `json:"down"`
	Unknown    int    `json:"unknown"`
	Grey       int    `json:"grey"`
	NoRecord   int    `json:"no_record"`
	ComputedAt *int64 `json:"computed_at"`
}

// add 计入一个节点（obs=nil 即无合成记录 → unknown）。
func (h *OverviewHealth) add(obs *model.HealthObservation) {
	if obs == nil {
		h.Unknown++
		h.NoRecord++
		return
	}
	switch obs.State {
	case model.HealthOK:
		h.OK++
	case model.HealthWarn:
		h.Warn++
	case model.HealthDown:
		h.Down++
	case model.HealthGrey:
		h.Unknown++
		h.Grey++
	default:
		h.Unknown++
	}
	if h.ComputedAt == nil || obs.ComputedAt > *h.ComputedAt {
		v := obs.ComputedAt
		h.ComputedAt = &v
	}
}

// OverviewHealthIndex 健康合成最近一轮按节点键索引（仅 graph_node；无记录=空 map，非错误）。
func (d *DB) OverviewHealthIndex() (map[string]*model.HealthObservation, error) {
	rows, err := d.LatestHealthAll()
	if err != nil {
		return nil, err
	}
	out := make(map[string]*model.HealthObservation, len(rows))
	for i := range rows {
		if rows[i].NodeKind != "graph_node" {
			continue
		}
		o := rows[i]
		out[o.NodeID] = &o
	}
	return out, nil
}

// ovHealthOf 取节点健康（index=nil 表示健康数据不可用，由调用方另行标注）。
func ovHealthOf(index map[string]*model.HealthObservation, key string) *model.HealthObservation {
	if index == nil {
		return nil
	}
	return index[key]
}

func ovMax(cur int64, v sql.NullInt64) int64 {
	if v.Valid && v.Int64 > cur {
		return v.Int64
	}
	return cur
}

// ---- 主机 ----

// OverviewHostsBlock 主机块（软删主机不计）。Health=nil 表示健康索引不可用。
type OverviewHostsBlock struct {
	Total       int             `json:"total"`
	Demo        int             `json:"demo"`
	Health      *OverviewHealth `json:"health"`
	Docker      map[string]int  `json:"docker"` // hosts.docker_state 原值分布（installed/absent/unknown…）
	HostIDs     []int64         `json:"-"`      // 真实主机 id（Agent 块消费）
	DemoHostIDs []int64         `json:"-"`
	DataTime    int64           `json:"-"`
}

// OverviewHosts 主机计数 + 健康四态 + Docker 状态分布。
func (d *DB) OverviewHosts(health map[string]*model.HealthObservation) (*OverviewHostsBlock, error) {
	rows, err := d.Query(`SELECT id, name, COALESCE(docker_state,'unknown'), updated_at FROM hosts WHERE deleted_at IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &OverviewHostsBlock{Docker: map[string]int{}, HostIDs: []int64{}, DemoHostIDs: []int64{}}
	if health != nil {
		out.Health = &OverviewHealth{}
	}
	for rows.Next() {
		var id int64
		var name, docker string
		var upd sql.NullInt64
		if err := rows.Scan(&id, &name, &docker, &upd); err != nil {
			return nil, err
		}
		if model.IsDemoLabel(name) {
			out.Demo++
			out.DemoHostIDs = append(out.DemoHostIDs, id)
			continue
		}
		out.Total++
		out.HostIDs = append(out.HostIDs, id)
		if docker == "" {
			docker = "unknown"
		}
		out.Docker[docker]++
		out.DataTime = ovMax(out.DataTime, upd)
		if out.Health != nil {
			out.Health.add(ovHealthOf(health, "host:"+itoa64(id)))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out.Health != nil && out.Health.ComputedAt != nil && *out.Health.ComputedAt > out.DataTime {
		out.DataTime = *out.Health.ComputedAt
	}
	return out, nil
}

// ---- Agent ----

// OverviewAgentsBlock Agent 分布（真实主机逐台；演示主机单列 Demo）。
type OverviewAgentsBlock struct {
	Total        int   `json:"total"`
	Online       int   `json:"online"`
	Late         int   `json:"late"`
	Offline      int   `json:"offline"`
	NotInstalled int   `json:"not_installed"`
	Other        int   `json:"other"` // agents.status 其余原值（如 unknown）——不并入在线
	Demo         int   `json:"demo"`
	DataTime     int64 `json:"-"`
}

// OverviewAgents 逐台复用 AgentForHost 判定（与主机列表/详情同一口径）。
func (d *DB) OverviewAgents(hostIDs, demoHostIDs []int64) (*OverviewAgentsBlock, error) {
	out := &OverviewAgentsBlock{Demo: len(demoHostIDs)}
	for _, id := range hostIDs {
		ag, err := d.AgentForHost(id)
		if err != nil {
			return nil, err
		}
		out.Total++
		switch ag.Status {
		case model.AgentOnline:
			out.Online++
		case "late":
			out.Late++
		case model.AgentOffline:
			out.Offline++
		case model.AgentNotInstalled:
			out.NotInstalled++
		default:
			out.Other++
		}
		if ag.LastSeenAt != nil && *ag.LastSeenAt > out.DataTime {
			out.DataTime = *ag.LastSeenAt
		}
	}
	return out, nil
}

// ---- 组件 ----

// OverviewComponentsBlock 组件注册数 + 已部署实例（已卸载实例、软删主机上的实例不计）。
type OverviewComponentsBlock struct {
	Registered    int             `json:"registered"`
	Instances     int             `json:"instances"`
	DemoInstances int             `json:"demo_instances"`
	Status        map[string]int  `json:"status"` // component_instances.status 原值分布
	Health        *OverviewHealth `json:"health"`
	DataTime      int64           `json:"-"`
}

// OverviewComponents 注册表计数 + 实例状态/健康四态。
func (d *DB) OverviewComponents(health map[string]*model.HealthObservation) (*OverviewComponentsBlock, error) {
	out := &OverviewComponentsBlock{Status: map[string]int{}}
	var regAt sql.NullInt64
	if err := d.QueryRow(`SELECT COUNT(*), MAX(created_at) FROM components`).Scan(&out.Registered, &regAt); err != nil {
		return nil, err
	}
	out.DataTime = ovMax(0, regAt)
	if health != nil {
		out.Health = &OverviewHealth{}
	}
	rows, err := d.Query(`SELECT i.id, COALESCE(i.name,''), i.status, COALESCE(h.name,''), i.updated_at
	    FROM component_instances i JOIN hosts h ON h.id=i.host_id
	    WHERE i.status<>? AND h.deleted_at IS NULL ORDER BY i.id`, model.InstanceUndeployed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name, status, hostName string
		var upd sql.NullInt64
		if err := rows.Scan(&id, &name, &status, &hostName, &upd); err != nil {
			return nil, err
		}
		if model.IsDemoLabel(name) || model.IsDemoLabel(hostName) {
			out.DemoInstances++
			continue
		}
		out.Instances++
		out.Status[status]++
		out.DataTime = ovMax(out.DataTime, upd)
		if out.Health != nil {
			out.Health.add(ovHealthOf(health, "component_instance:"+itoa64(id)))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out.Health != nil && out.Health.ComputedAt != nil && *out.Health.ComputedAt > out.DataTime {
		out.DataTime = *out.Health.ComputedAt
	}
	return out, nil
}

// ---- 设备 ----

// OverviewDevicesBlock 设备计数 + 采集健康四态 + 探活结果分布（device_probe_states.last_result 原值；
// 无探活记录记 never_probed，不记 ok）。
type OverviewDevicesBlock struct {
	Total    int             `json:"total"`
	Demo     int             `json:"demo"`
	Probe    map[string]int  `json:"probe"`
	Health   *OverviewHealth `json:"health"`
	DataTime int64           `json:"-"`
}

// OverviewProbeNever 无探活记录的分布键。
const OverviewProbeNever = "never_probed"

// OverviewDevices 设备计数与采集状态分布（软删设备不计）。
func (d *DB) OverviewDevices(health map[string]*model.HealthObservation) (*OverviewDevicesBlock, error) {
	rows, err := d.Query(`SELECT d.id, d.name, COALESCE(p.last_result,''), d.updated_at, p.last_probe_at
	    FROM devices d LEFT JOIN device_probe_states p ON p.device_id=d.id
	    WHERE d.deleted_at IS NULL ORDER BY d.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &OverviewDevicesBlock{Probe: map[string]int{}}
	if health != nil {
		out.Health = &OverviewHealth{}
	}
	for rows.Next() {
		var id int64
		var name, probe string
		var upd, probeAt sql.NullInt64
		if err := rows.Scan(&id, &name, &probe, &upd, &probeAt); err != nil {
			return nil, err
		}
		if model.IsDemoLabel(name) {
			out.Demo++
			continue
		}
		out.Total++
		if probe == "" {
			probe = OverviewProbeNever
		}
		out.Probe[probe]++
		out.DataTime = ovMax(ovMax(out.DataTime, upd), probeAt)
		if out.Health != nil {
			out.Health.add(ovHealthOf(health, "device:"+itoa64(id)))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out.Health != nil && out.Health.ComputedAt != nil && *out.Health.ComputedAt > out.DataTime {
		out.DataTime = *out.Health.ComputedAt
	}
	return out, nil
}

// ---- 配置漂移 ----

// OverviewConfigBlock 配置纳管目标漂移分布（config_targets.drift_status 原值；只计组件实例载体，
// 与配置管理清单同口径：已卸载实例/软删主机不计）。
type OverviewConfigBlock struct {
	Total    int            `json:"total"`
	Demo     int            `json:"demo"`
	Drift    map[string]int `json:"drift"`
	DataTime int64          `json:"-"`
}

// OverviewConfigDrift 漂移计数。
func (d *DB) OverviewConfigDrift() (*OverviewConfigBlock, error) {
	rows, err := d.Query(`SELECT t.drift_status, COALESCE(i.name,''), COALESCE(h.name,''), t.updated_at, t.last_drift_check_at
	    FROM config_targets t
	    JOIN component_instances i ON i.id=t.instance_id
	    JOIN hosts h ON h.id=i.host_id
	    WHERE t.carrier='component_instance' AND t.retired_at IS NULL AND i.status<>? AND h.deleted_at IS NULL`, model.InstanceUndeployed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &OverviewConfigBlock{Drift: map[string]int{}}
	for rows.Next() {
		var drift, instName, hostName string
		var upd, chk sql.NullInt64
		if err := rows.Scan(&drift, &instName, &hostName, &upd, &chk); err != nil {
			return nil, err
		}
		if model.IsDemoLabel(instName) || model.IsDemoLabel(hostName) {
			out.Demo++
			continue
		}
		out.Total++
		out.Drift[drift]++
		out.DataTime = ovMax(ovMax(out.DataTime, upd), chk)
	}
	return out, rows.Err()
}

// ---- 最近部署 ----

// OverviewOrderItem 最近部署订单行。
type OverviewOrderItem struct {
	ID            int64    `json:"id"`
	TaskID        *int64   `json:"task_id"`
	OrderType     string   `json:"order_type"`
	Status        string   `json:"status"`
	HostIDs       []int64  `json:"host_ids"`
	HostNames     []string `json:"host_names"`
	ComponentKeys []string `json:"component_keys"`
	CreatedAt     int64    `json:"created_at"`
	StartedAt     *int64   `json:"started_at"`
	FinishedAt    *int64   `json:"finished_at"`
	Demo          bool     `json:"demo"`
}

// OverviewRecentOrders 最近 limit 条部署订单（created_at DESC, id DESC）。主机名查档案（含已退役主机，
// 名称如实；查不到的 id 不编名字）。
func (d *DB) OverviewRecentOrders(limit int) ([]OverviewOrderItem, int64, error) {
	if limit < 1 {
		limit = 10
	}
	rows, err := d.Query(`SELECT id, task_id, order_type, status, COALESCE(targets,''), created_at, started_at, finished_at
	    FROM deploy_orders ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, 0, err
	}
	out := []OverviewOrderItem{}
	var latest int64
	for rows.Next() {
		var it OverviewOrderItem
		var task, started, finished sql.NullInt64
		var targets string
		if err := rows.Scan(&it.ID, &task, &it.OrderType, &it.Status, &targets, &it.CreatedAt, &started, &finished); err != nil {
			rows.Close()
			return nil, 0, err
		}
		it.TaskID, it.StartedAt, it.FinishedAt = nullInt64Ptr(task), nullInt64Ptr(started), nullInt64Ptr(finished)
		it.HostIDs, it.HostNames, it.ComponentKeys = []int64{}, []string{}, []string{}
		if targets != "" {
			var tp struct {
				HostIDs       []int64  `json:"host_ids"`
				ComponentKeys []string `json:"component_keys"`
			}
			if json.Unmarshal([]byte(targets), &tp) == nil {
				if tp.HostIDs != nil {
					it.HostIDs = tp.HostIDs
				}
				if tp.ComponentKeys != nil {
					it.ComponentKeys = tp.ComponentKeys
				}
			}
		}
		if it.CreatedAt > latest {
			latest = it.CreatedAt
		}
		latest = ovMax(ovMax(latest, started), finished)
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, err
	}
	rows.Close()
	names := map[int64]string{}
	for i := range out {
		for _, hid := range out[i].HostIDs {
			name, ok := names[hid]
			if !ok {
				err := d.QueryRow(`SELECT name FROM hosts WHERE id=?`, hid).Scan(&name)
				if err == sql.ErrNoRows {
					name = ""
				} else if err != nil {
					return nil, 0, err
				}
				names[hid] = name
			}
			out[i].HostNames = append(out[i].HostNames, name)
			if model.IsDemoLabel(name) {
				out[i].Demo = true
			}
		}
	}
	return out, latest, nil
}

// ---- 最近异常 ----

// OverviewAnomaly 最近异常行（来源 event=事件中心 error/warn 级事件；task=失败/部分成功任务）。
type OverviewAnomaly struct {
	Source   string `json:"source"`
	ID       int64  `json:"id"`
	Severity string `json:"severity"` // error|warn
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	Detail   string `json:"detail,omitempty"`
	Origin   string `json:"origin,omitempty"` // 事件产生方模块 / 任务类型
	At       int64  `json:"at"`
	RefType  string `json:"ref_type,omitempty"`
	RefID    *int64 `json:"ref_id,omitempty"`
	TaskID   *int64 `json:"task_id,omitempty"` // 可跳任务详情（任务行本身 / 事件关联部署订单的任务）
}

// ovClip 按字符截断（详情只作摘要；全文在事件中心/任务详情）。
func ovClip(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// OverviewRecentEventAnomalies 事件中心最近 limit 条 error/warn 事件（created_at DESC, id DESC）。
func (d *DB) OverviewRecentEventAnomalies(limit int) ([]OverviewAnomaly, error) {
	if limit < 1 {
		limit = 10
	}
	rows, err := d.Query(`SELECT e.id, e.kind, e.severity, e.title, COALESCE(e.detail,''), COALESCE(e.source,''),
	      COALESCE(e.ref_type,''), e.ref_id, e.created_at,
	      CASE WHEN e.ref_type='deploy_order' THEN (SELECT o.task_id FROM deploy_orders o WHERE o.id=e.ref_id) END
	    FROM platform_events e WHERE e.severity IN ('error','warn')
	    ORDER BY e.created_at DESC, e.id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OverviewAnomaly{}
	for rows.Next() {
		a := OverviewAnomaly{Source: "event"}
		var refID, taskID sql.NullInt64
		if err := rows.Scan(&a.ID, &a.Kind, &a.Severity, &a.Title, &a.Detail, &a.Origin, &a.RefType, &refID, &a.At, &taskID); err != nil {
			return nil, err
		}
		a.Detail = ovClip(a.Detail, 160)
		a.RefID, a.TaskID = nullInt64Ptr(refID), nullInt64Ptr(taskID)
		out = append(out, a)
	}
	return out, rows.Err()
}

// OverviewRecentTaskAnomalies 最近 limit 条失败（error）/部分成功（warn）任务，时刻取 finished_at（未落取 created_at）。
func (d *DB) OverviewRecentTaskAnomalies(limit int) ([]OverviewAnomaly, error) {
	if limit < 1 {
		limit = 10
	}
	rows, err := d.Query(`SELECT id, kind, title, status, COALESCE(error_class,''), COALESCE(error_msg,''),
	      COALESCE(finished_at, created_at)
	    FROM tasks WHERE status IN (?,?,'partial_failed')
	    ORDER BY COALESCE(finished_at, created_at) DESC, id DESC LIMIT ?`,
		model.TaskStatusFailed, model.TaskStatusPartial, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OverviewAnomaly{}
	for rows.Next() {
		a := OverviewAnomaly{Source: "task"}
		var status, errClass, errMsg string
		if err := rows.Scan(&a.ID, &a.Origin, &a.Title, &status, &errClass, &errMsg, &a.At); err != nil {
			return nil, err
		}
		a.Severity = "warn"
		if status == model.TaskStatusFailed {
			a.Severity = "error"
		}
		a.Kind = "task_" + status
		detail := errMsg
		if errClass != "" {
			if detail != "" {
				detail = errClass + "：" + detail
			} else {
				detail = errClass
			}
		}
		a.Detail = ovClip(detail, 160)
		id := a.ID
		a.TaskID = &id
		a.RefType = "task"
		a.RefID = &id
		out = append(out, a)
	}
	return out, rows.Err()
}

// MergeOverviewAnomalies 两源合并：按时刻倒序（同刻 error 先于 warn，再按来源、id 倒序稳定），截断到 limit。
func MergeOverviewAnomalies(events, tasks []OverviewAnomaly, limit int) []OverviewAnomaly {
	all := make([]OverviewAnomaly, 0, len(events)+len(tasks))
	all = append(all, events...)
	all = append(all, tasks...)
	sevRank := func(s string) int {
		if s == "error" {
			return 0
		}
		return 1
	}
	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.At != b.At {
			return a.At > b.At
		}
		if sevRank(a.Severity) != sevRank(b.Severity) {
			return sevRank(a.Severity) < sevRank(b.Severity)
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.ID > b.ID
	})
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	return all
}
