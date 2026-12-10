package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
)

func now() int64 { return time.Now().UTC().UnixMilli() }

// ---- JSON 列解码（DESIGN §3.4：health_probe/ports/depends_on/config_files/scan_evidence 等列
// 在 API 出参必须是结构化 JSON 对象/数组，禁字符串二次编码；空集一律空数组，禁 null） ----

// decodeJSONCol 把库中 JSON 文本列解码进结构化字段；空串跳过（列 COALESCE 保证最小 '{}'/'[]'）。
func decodeJSONCol(raw string, dst any) error {
	if raw == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(raw), dst); err != nil {
		return fmt.Errorf("JSON 列解码失败（%q）: %w", shortJSON(raw), err)
	}
	return nil
}

func shortJSON(s string) string {
	if len(s) > 64 {
		return s[:64] + "…"
	}
	return s
}

// nonNil 空集归一为空数组（JSON null 禁出现在列表出参）。
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func decodeComponentJSON(c *model.Component, probe, ports, deps, cfs, ev string) error {
	if err := decodeJSONCol(probe, &c.HealthProbe); err != nil {
		return err
	}
	if err := decodeJSONCol(ports, &c.Ports); err != nil {
		return err
	}
	if err := decodeJSONCol(deps, &c.DependsOn); err != nil {
		return err
	}
	if err := decodeJSONCol(cfs, &c.ConfigFiles); err != nil {
		return err
	}
	if err := decodeJSONCol(ev, &c.ScanEvidence); err != nil {
		return err
	}
	c.Ports = nonNil(c.Ports)
	c.DependsOn = nonNil(c.DependsOn)
	c.ConfigFiles = nonNil(c.ConfigFiles)
	c.ScanEvidence.Files = nonNil(c.ScanEvidence.Files)
	c.ScanEvidence.PrimaryRefs = nonNil(c.ScanEvidence.PrimaryRefs)
	c.ScanEvidence.CompanionRefs = nonNil(c.ScanEvidence.CompanionRefs)
	return nil
}

func decodeVersionJSON(v *model.ComponentVersion, ports, deps, tpl string) error {
	if err := decodeJSONCol(ports, &v.Ports); err != nil {
		return err
	}
	if err := decodeJSONCol(deps, &v.DependsOn); err != nil {
		return err
	}
	if err := decodeJSONCol(tpl, &v.ConfigTemplates); err != nil {
		return err
	}
	v.Ports = nonNil(v.Ports)
	v.DependsOn = nonNil(v.DependsOn)
	if len(v.ConfigTemplates) == 0 {
		v.ConfigTemplates = json.RawMessage("[]")
	}
	return nil
}

func decodeInstanceProbe(i *model.ComponentInstance, probe string) error {
	if err := decodeJSONCol(probe, &i.HealthProbe); err != nil {
		return err
	}
	return nil
}

// ---- components ----

func (d *DB) ListComponents(category string, optional *bool, page, pageSize int) ([]model.Component, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if category != "" {
		where = append(where, "category=?")
		args = append(args, category)
	}
	if optional != nil {
		where = append(where, "optional=?")
		if *optional {
			args = append(args, 1)
		} else {
			args = append(args, 0)
		}
	}
	w := strings.Join(where, " AND ")
	var total int
	if err := d.QueryRow("SELECT COUNT(*) FROM components WHERE "+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 50
	}
	q := `SELECT id,key,name,COALESCE(display_name,''),COALESCE(role,''),origin,optional,tier,category,
	      COALESCE(description,''),COALESCE(image_ref,''),COALESCE(image_source_tag,''),digest_pending,
	      data_mode_applies,COALESCE(health_probe,'{}'),COALESCE(ports,'[]'),COALESCE(depends_on,'[]'),
	      COALESCE(config_files,'[]'),effect_mode,COALESCE(scan_evidence,'{}'),created_at
	      FROM components WHERE ` + w + ` ORDER BY key LIMIT ? OFFSET ?`
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []model.Component
	for rows.Next() {
		var c model.Component
		var probe, ports, deps, cfs, ev string
		if err := rows.Scan(&c.ID, &c.Key, &c.Name, &c.DisplayName, &c.Role, &c.Origin, &c.Optional,
			&c.Tier, &c.Category, &c.Description, &c.ImageRef, &c.ImageSourceTag, &c.DigestPending,
			&c.DataModeApplies, &probe, &ports, &deps, &cfs, &c.EffectMode,
			&ev, &c.CreatedAt); err != nil {
			return nil, 0, err
		}
		if err := decodeComponentJSON(&c, probe, ports, deps, cfs, ev); err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

func (d *DB) GetComponentByKey(key string) (*model.Component, error) {
	row := d.QueryRow(`SELECT id,key,name,COALESCE(display_name,''),COALESCE(role,''),origin,optional,tier,category,
	      COALESCE(description,''),COALESCE(image_ref,''),COALESCE(image_source_tag,''),digest_pending,
	      data_mode_applies,COALESCE(health_probe,'{}'),COALESCE(ports,'[]'),COALESCE(depends_on,'[]'),
	      COALESCE(config_files,'[]'),effect_mode,COALESCE(scan_evidence,'{}'),created_at
	      FROM components WHERE key=?`, key)
	var c model.Component
	var probe, ports, deps, cfs, ev string
	err := row.Scan(&c.ID, &c.Key, &c.Name, &c.DisplayName, &c.Role, &c.Origin, &c.Optional,
		&c.Tier, &c.Category, &c.Description, &c.ImageRef, &c.ImageSourceTag, &c.DigestPending,
		&c.DataModeApplies, &probe, &ports, &deps, &cfs, &c.EffectMode,
		&ev, &c.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := decodeComponentJSON(&c, probe, ports, deps, cfs, ev); err != nil {
		return nil, err
	}
	return &c, nil
}

func (d *DB) CountVersions(componentID int64) (int, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM component_versions WHERE component_id=?`, componentID).Scan(&n)
	return n, err
}

func (d *DB) ListVersions(componentID int64, page, pageSize int) ([]model.ComponentVersion, int, error) {
	var total int
	if err := d.QueryRow(`SELECT COUNT(*) FROM component_versions WHERE component_id=?`, componentID).Scan(&total); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 50
	}
	// 排序口径（H16）：版本号序 CompareVersions 降序（最新在最上）——SQL 文本
	// 字典序会把 1.9.0 排到 1.10.0 上面、v1.99 压过 v1.156，故全量取数后 Go 侧
	// 排序再分页切片（单组件版本数百量级，成本可忽略）；同版本号序等值时以
	// ID 降序定序（后入库者在上），保证分页稳定。
	rows, err := d.Query(`SELECT id,component_id,version,COALESCE(image_digest,''),COALESCE(image_digest_oci,''),digest_pending,
	      COALESCE(ports,'[]'),COALESCE(depends_on,'[]'),COALESCE(config_templates,'[]'),effect_mode,
	      COALESCE(min_agent_version,''),is_default,COALESCE(verify_status,'pending_verify'),created_at
	      FROM component_versions WHERE component_id=?`,
		componentID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var all []model.ComponentVersion
	for rows.Next() {
		var v model.ComponentVersion
		var ports, deps, tpl string
		if err := rows.Scan(&v.ID, &v.ComponentID, &v.Version, &v.ImageDigest, &v.ImageDigestOCI, &v.DigestPending,
			&ports, &deps, &tpl, &v.EffectMode, &v.MinAgentVersion, &v.IsDefault, &v.VerifyStatus, &v.CreatedAt); err != nil {
			return nil, 0, err
		}
		if err := decodeVersionJSON(&v, ports, deps, tpl); err != nil {
			return nil, 0, err
		}
		all = append(all, v)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	sort.SliceStable(all, func(i, j int) bool {
		if c := CompareVersions(all[i].Version, all[j].Version); c != 0 {
			return c > 0
		}
		return all[i].ID > all[j].ID
	})
	start := (page - 1) * pageSize
	if start > len(all) {
		start = len(all)
	}
	end := start + pageSize
	if end > len(all) {
		end = len(all)
	}
	return all[start:end], total, nil
}

// GetVersionByID 按 ID 取组件版本（建单钉版校验用：版本必须存在且归属该组件）。
func (d *DB) GetVersionByID(componentID, versionID int64) (*model.ComponentVersion, error) {
	var v model.ComponentVersion
	var ports, deps, tpl string
	err := d.QueryRow(`SELECT id,component_id,version,COALESCE(image_digest,''),COALESCE(image_digest_oci,''),digest_pending,
	      COALESCE(ports,'[]'),COALESCE(depends_on,'[]'),COALESCE(config_templates,'[]'),effect_mode,
	      COALESCE(min_agent_version,''),is_default,COALESCE(verify_status,'pending_verify'),created_at
	      FROM component_versions WHERE id=? AND component_id=?`, versionID, componentID).
		Scan(&v.ID, &v.ComponentID, &v.Version, &v.ImageDigest, &v.ImageDigestOCI, &v.DigestPending,
			&ports, &deps, &tpl, &v.EffectMode, &v.MinAgentVersion, &v.IsDefault, &v.VerifyStatus, &v.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := decodeVersionJSON(&v, ports, deps, tpl); err != nil {
		return nil, err
	}
	return &v, nil
}

func (d *DB) EffectMatrixFor(componentID int64) ([]model.EffectMatrixRow, error) {
	rows, err := d.Query(`SELECT e.id,e.component_id,c.key,e.config_kind,e.effect_action,e.effect_mode,
	      COALESCE(e.effect_signal,''),e.verified,COALESCE(e.note,''),e.updated_at
	      FROM effect_matrix e JOIN components c ON c.id=e.component_id WHERE e.component_id=?`, componentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.EffectMatrixRow
	for rows.Next() {
		var r model.EffectMatrixRow
		if err := rows.Scan(&r.ID, &r.ComponentID, &r.ComponentKey, &r.ConfigKind, &r.EffectAction,
			&r.EffectMode, &r.EffectSignal, &r.Verified, &r.Note, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- hosts ----

// hostColumns hosts 出参列清单（0011 补列 docker_state/系统信息；与 scanHostRow 一一对应，禁两处漂移）。
const hostColumns = `id,name,COALESCE(mgmt_ip,''),COALESCE(ssh_port,22),COALESCE(ssh_user,''),credential_id,
	      COALESCE(os,''),COALESCE(arch,''),COALESCE(site,''),agent_expected,status,last_probe_at,
	      COALESCE(remark,''),docker_version,disk_summary,labels,COALESCE(group_name,''),host_key_fingerprint,
	      COALESCE(docker_state,'unknown'),compose_version,docker_detected_at,COALESCE(docker_detect_source,''),
	      os_name,os_version,kernel,cpu_cores,mem_mb,disk_gb,sys_detected_at,COALESCE(sys_detect_source,''),
	      created_at,updated_at`

// HostFilter 主机列表筛选（HM-2：分组/Docker 状态/Agent 状态 + 名称/IP 搜索；空值=不筛）。
type HostFilter struct {
	Status      string
	Group       string
	DockerState string // installed|absent|unknown
	AgentStatus string // online|offline|late|not_installed
	Search      string // 名称 / 管理 IP 子串
}

func (d *DB) ListHosts(status string, page, pageSize int) ([]model.Host, int, error) {
	return d.ListHostsFiltered(HostFilter{Status: status}, page, pageSize)
}

// ListHostsFiltered 主机列表（HM-2 筛选口径；agent 状态筛选用 EXISTS 半连接——
// not_installed=无 agents 行，其余=agents.status 权威翻转位）。
func (d *DB) ListHostsFiltered(f HostFilter, page, pageSize int) ([]model.Host, int, error) {
	where := "deleted_at IS NULL"
	args := []any{}
	// ：status 筛选改派生口径。hosts.status 落库值无写者恒 'unknown'，按列筛会与同响应的
	// 派生 status 呈现自相矛盾；改按 agent 心跳派生判定（cutoff=now-AgentOfflineAfterMs，与
	// HostStatusFromAgent/AgentForHost 同源）。EXISTS 半连接天然「任一 agent 行满足即可」→
	// 多 agent 时即 max(last_seen) 定版语义。三段互斥完备：
	// reachable=存在 online 且心跳新鲜（>cutoff）行；unreachable=存在 last_seen 非空且（offline 或心跳 ≤cutoff）行；
	// unknown=不存在 last_seen 非空行（无 agent 或在册从未心跳——状态未知禁涂绿）。
	switch f.Status {
	case model.HostReachable:
		where += " AND EXISTS(SELECT 1 FROM agents a WHERE a.host_id=hosts.id AND a.status='online' AND a.last_seen_at IS NOT NULL AND a.last_seen_at > ?)"
		args = append(args, now()-model.AgentOfflineAfterMs)
	case model.HostUnreachable:
		where += " AND EXISTS(SELECT 1 FROM agents a WHERE a.host_id=hosts.id AND a.last_seen_at IS NOT NULL AND (a.status='offline' OR a.last_seen_at <= ?))"
		args = append(args, now()-model.AgentOfflineAfterMs)
	case model.HostUnknown:
		where += " AND NOT EXISTS(SELECT 1 FROM agents a WHERE a.host_id=hosts.id AND a.last_seen_at IS NOT NULL)"
	case "":
	default:
		return nil, 0, fmt.Errorf("status 只许 unknown|reachable|unreachable: %s", f.Status)
	}
	if f.Group != "" {
		where += " AND group_name=?"
		args = append(args, f.Group)
	}
	if f.DockerState != "" {
		where += " AND docker_state=?"
		args = append(args, f.DockerState)
	}
	switch f.AgentStatus {
	case "not_installed":
		where += " AND NOT EXISTS(SELECT 1 FROM agents a WHERE a.host_id=hosts.id)"
	case "online", "offline", "late":
		where += " AND EXISTS(SELECT 1 FROM agents a WHERE a.host_id=hosts.id AND a.status=?)"
		args = append(args, f.AgentStatus)
	case "":
	default:
		return nil, 0, fmt.Errorf("agent_status 只许 online|offline|late|not_installed: %s", f.AgentStatus)
	}
	if f.Search != "" {
		where += " AND (name LIKE ? OR mgmt_ip LIKE ?)"
		like := "%" + f.Search + "%"
		args = append(args, like, like)
	}
	var total int
	if err := d.QueryRow("SELECT COUNT(*) FROM hosts WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 50
	}
	q := `SELECT ` + hostColumns + ` FROM hosts WHERE ` + where + ` ORDER BY id LIMIT ? OFFSET ?`
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []model.Host
	for rows.Next() {
		var h model.Host
		if err := scanHostRow(rows, &h); err != nil {
			return nil, 0, err
		}
		out = append(out, h)
	}
	return out, total, rows.Err()
}

// scanHostRow hosts 行扫描（含 0003 补列 docker_version/disk_summary/labels/group_name、
// 0007 补列 host_key_fingerprint 与 0011 补列 docker_state/系统信息；列序=hostColumns）。
func scanHostRow(row interface{ Scan(...any) error }, h *model.Host) error {
	var cred, last, detectedAt, sysAt sql.NullInt64
	var docker, disk, labels, fingerprint, compose, detectSource, osName, osVersion, kernel sql.NullString
	var cores, mem, diskGB sql.NullInt64
	var sysSource sql.NullString
	if err := row.Scan(&h.ID, &h.Name, &h.MgmtIP, &h.SSHPort, &h.SSHUser, &cred,
		&h.OS, &h.Arch, &h.Site, &h.AgentExpected, &h.Status, &last,
		&h.Remark, &docker, &disk, &labels, &h.GroupName, &fingerprint,
		&h.DockerState, &compose, &detectedAt, &detectSource,
		&osName, &osVersion, &kernel, &cores, &mem, &diskGB, &sysAt, &sysSource,
		&h.CreatedAt, &h.UpdatedAt); err != nil {
		return err
	}
	if cred.Valid {
		v := cred.Int64
		h.CredentialID = &v
	}
	if last.Valid {
		v := last.Int64
		h.LastProbeAt = &v
	}
	if docker.Valid {
		v := docker.String
		h.DockerVersion = &v
	}
	if disk.Valid {
		v := disk.String
		h.DiskSummary = &v
	}
	if labels.Valid && labels.String != "" {
		h.Labels = json.RawMessage(labels.String)
	}
	if fingerprint.Valid && fingerprint.String != "" {
		v := fingerprint.String
		h.HostKeyFingerprint = &v
	}
	if compose.Valid {
		v := compose.String
		h.ComposeVersion = &v
	}
	if detectedAt.Valid {
		v := detectedAt.Int64
		h.DockerDetectedAt = &v
	}
	h.DockerDetectSource = detectSource.String
	if osName.Valid {
		v := osName.String
		h.OSName = &v
	}
	if osVersion.Valid {
		v := osVersion.String
		h.OSVersion = &v
	}
	if kernel.Valid {
		v := kernel.String
		h.Kernel = &v
	}
	if cores.Valid {
		v := int(cores.Int64)
		h.CPUCores = &v
	}
	if mem.Valid {
		v := int(mem.Int64)
		h.MemMB = &v
	}
	if diskGB.Valid {
		v := int(diskGB.Int64)
		h.DiskGB = &v
	}
	if sysAt.Valid {
		v := sysAt.Int64
		h.SysDetectedAt = &v
	}
	h.SysDetectSource = sysSource.String
	return nil
}

func (d *DB) GetHost(id int64) (*model.Host, error) {
	row := d.QueryRow(`SELECT `+hostColumns+` FROM hosts WHERE id=? AND deleted_at IS NULL`, id)
	var h model.Host
	if err := scanHostRow(row, &h); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &h, nil
}

// HostInstanceCounts 主机在装组件数投影（HM-2 列表列；component_instances 无软删，按 host 聚合）。
//  口径对齐：「在装」= status<>undeployed——已下线实例是历史行、不算在装
// （此前全行计数使主机列表/详情与配置管理页（在装口径）互相打架：全下线后列表
// 仍报 52 件在装、配置管理报 0）。
func (d *DB) HostInstanceCounts(hostIDs []int64) (map[int64]int, error) {
	out := map[int64]int{}
	if len(hostIDs) == 0 {
		return out, nil
	}
	q, args := "SELECT host_id,COUNT(*) FROM component_instances WHERE status<>'undeployed' AND host_id IN (", []any{}
	for i, id := range hostIDs {
		if i > 0 {
			q += ","
		}
		q += "?"
		args = append(args, id)
	}
	q += ") GROUP BY host_id"
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var hid int64
		var n int
		if err := rows.Scan(&hid, &n); err != nil {
			return nil, err
		}
		out[hid] = n
	}
	return out, rows.Err()
}

// ComponentInstanceCounts 组件在册实例数投影（向导方块第二行真值；口径与
// HostInstanceCounts 对齐：「在册」= status<>undeployed，按 component 聚合）。
func (d *DB) ComponentInstanceCounts(compIDs []int64) (map[int64]int, error) {
	out := map[int64]int{}
	if len(compIDs) == 0 {
		return out, nil
	}
	q, args := "SELECT component_id,COUNT(*) FROM component_instances WHERE status<>'undeployed' AND component_id IN (", []any{}
	for i, id := range compIDs {
		if i > 0 {
			q += ","
		}
		q += "?"
		args = append(args, id)
	}
	q += ") GROUP BY component_id"
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int64
		var n int
		if err := rows.Scan(&cid, &n); err != nil {
			return nil, err
		}
		out[cid] = n
	}
	return out, rows.Err()
}

// HostInstalledComponents 主机已装组件键投影（向导选主机行标签；口径与
// HostInstanceCounts 对齐：「已装」= status<>undeployed 的实例所属组件键，
// 去重、按组件键排序）。
func (d *DB) HostInstalledComponents(hostIDs []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	if len(hostIDs) == 0 {
		return out, nil
	}
	q, args := "SELECT DISTINCT i.host_id, c.key FROM component_instances i JOIN components c ON c.id = i.component_id WHERE i.status<>'undeployed' AND i.host_id IN (", []any{}
	for i, id := range hostIDs {
		if i > 0 {
			q += ","
		}
		q += "?"
		args = append(args, id)
	}
	q += ") ORDER BY i.host_id, c.key"
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var hid int64
		var key string
		if err := rows.Scan(&hid, &key); err != nil {
			return nil, err
		}
		out[hid] = append(out[hid], key)
	}
	return out, rows.Err()
}

// HostOrderRef 主机最近部署投影（HM-2「最近部署结果」列 / HM-3 区5 部署历史）。
type HostOrderRef struct {
	OrderID       int64    `json:"order_id"`
	TaskID        *int64   `json:"task_id,omitempty"`
	OrderType     string   `json:"order_type"`
	Status        string   `json:"status"`
	ComponentKeys []string `json:"component_keys,omitempty"` // targets.$.component_keys（区5 组件列）
	Operator      string   `json:"operator,omitempty"`       // created_by → users.username（区5 操作者列）
	CreatedAt     int64    `json:"created_at"`
}

// hostIDsJSONCond deploy_orders.targets（OrderTargetPlan JSON：$.host_ids 数组）含主机的匹配条件。
const hostIDsJSONCond = `EXISTS(SELECT 1 FROM json_each(COALESCE(json_extract(targets,'$.host_ids'),'[]')) je WHERE je.value = %d)`

// hostOrderScan deploy_orders 投影行扫描（含组件键与操作者名；找不到操作者如实空）。
func hostOrderScan(row interface{ Scan(...any) error }, r *HostOrderRef) error {
	var task sql.NullInt64
	var comps, operator sql.NullString
	if err := row.Scan(&r.OrderID, &task, &r.OrderType, &r.Status, &comps, &operator, &r.CreatedAt); err != nil {
		return err
	}
	if task.Valid {
		v := task.Int64
		r.TaskID = &v
	}
	if comps.Valid && comps.String != "" {
		_ = json.Unmarshal([]byte(comps.String), &r.ComponentKeys)
	}
	r.Operator = operator.String
	return nil
}

const hostOrderSelect = `SELECT o.id,o.task_id,o.order_type,o.status,COALESCE(json_extract(o.targets,'$.component_keys'),''),COALESCE(u.username,''),o.created_at
      FROM deploy_orders o LEFT JOIN users u ON u.id=o.created_by`

// HostLatestOrders 每主机最近一条部署单（列表「最近部署结果」列；一次查询覆盖整页）。
func (d *DB) HostLatestOrders(hostIDs []int64) (map[int64]HostOrderRef, error) {
	out := map[int64]HostOrderRef{}
	if len(hostIDs) == 0 {
		return out, nil
	}
	for _, hid := range hostIDs {
		var r HostOrderRef
		q := hostOrderSelect + ` WHERE ` + fmt.Sprintf(hostIDsJSONCond, hid) + ` ORDER BY o.id DESC LIMIT 1`
		err := hostOrderScan(row0(d, q), &r)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[hid] = r
	}
	return out, nil
}

// row0 单行查询适配（QueryRow 一行包装，供 hostOrderScan 复用 scan 接口形态）。
func row0(d *DB, q string) interface{ Scan(...any) error } { return d.QueryRow(q) }

// HostDeployHistory 主机部署历史（详情区5；时间倒序 limit 条，含全部订单类型）。
func (d *DB) HostDeployHistory(hostID int64, limit int) ([]HostOrderRef, error) {
	if limit < 1 || limit > 100 {
		limit = 10
	}
	q := hostOrderSelect + ` WHERE ` + fmt.Sprintf(hostIDsJSONCond, hostID) + ` ORDER BY o.id DESC LIMIT ?`
	rows, err := d.Query(q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HostOrderRef
	for rows.Next() {
		var r HostOrderRef
		if err := hostOrderScan(rows, &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AgentForHost 返回主机 Agent 呈现态（未装/在线/迟到/失联——DESIGN §7.2 徽标四态）。
// 判定：无记录=not_installed；DB 行 status 为权威翻转位（失联清扫作业落字）；
// online 但 last_seen_at 超 1 个心跳周期（30s）未满 3 周期（90s）=late（迟到：徽标变黄、仅注记，
// 翻转由清扫作业落库）；超 3 周期=offline（含清扫未及的呈现兜底）。
func (d *DB) AgentForHost(hostID int64) (*model.AgentState, error) {
	row := d.QueryRow(`SELECT COALESCE(agent_version,''),status,last_seen_at FROM agents WHERE host_id=?`, hostID)
	var st, ver string
	var last sql.NullInt64
	err := row.Scan(&ver, &st, &last)
	if err == sql.ErrNoRows {
		return &model.AgentState{Status: model.AgentNotInstalled, Note: "主机未安装 Agent"}, nil
	}
	if err != nil {
		return nil, err
	}
	out := &model.AgentState{Status: st, AgentVersion: ver}
	if last.Valid {
		t := last.Int64
		out.LastSeenAt = &t
		age := now() - t
		if st == model.AgentOnline && age > model.AgentOfflineAfterMs {
			out.Status = model.AgentOffline
			out.Note = "超过 3 个心跳周期（90s 设计值）未上报，判失联"
		} else if st == model.AgentOnline && age > model.AgentLateAfterMs {
			out.Status = model.AgentLate
			out.Note = "心跳迟到（1–2 个周期未达，只作注记；连续 ≥3 周期判失联）"
		}
	}
	return out, nil
}

func (d *DB) InstancesForHost(hostID int64) ([]model.ComponentInstance, error) {
	rows, err := d.Query(`SELECT i.id,i.component_id,c.key,i.version_id,i.host_id,COALESCE(h.name,''),
	      COALESCE(i.name,''),COALESCE(i.data_mode,'na'),COALESCE(i.expected_version,''),i.agent_managed,
	      COALESCE(i.unit_name,''),COALESCE(i.container_name,''),COALESCE(i.health_probe,'{}'),i.status,
	      i.created_at,i.updated_at
	      FROM component_instances i
	      JOIN components c ON c.id=i.component_id
	      JOIN hosts h ON h.id=i.host_id
	      WHERE i.host_id=? ORDER BY i.id`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanInstances(rows)
}

// ---- graph ----

func scanInstances(rows *sql.Rows) ([]model.ComponentInstance, error) {
	var out []model.ComponentInstance
	for rows.Next() {
		var i model.ComponentInstance
		var vid sql.NullInt64
		var probe string
		if err := rows.Scan(&i.ID, &i.ComponentID, &i.ComponentKey, &vid, &i.HostID, &i.HostName,
			&i.Name, &i.DataMode, &i.ExpectedVersion, &i.AgentManaged,
			&i.UnitName, &i.ContainerName, &probe, &i.Status, &i.CreatedAt, &i.UpdatedAt); err != nil {
			return nil, err
		}
		if err := decodeInstanceProbe(&i, probe); err != nil {
			return nil, err
		}
		if vid.Valid {
			i.VersionID = &vid.Int64
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (d *DB) ListInstances() ([]model.ComponentInstance, error) {
	rows, err := d.Query(`SELECT i.id,i.component_id,c.key,i.version_id,i.host_id,COALESCE(h.name,''),
	      COALESCE(i.name,''),COALESCE(i.data_mode,'na'),COALESCE(i.expected_version,''),i.agent_managed,
	      COALESCE(i.unit_name,''),COALESCE(i.container_name,''),COALESCE(i.health_probe,'{}'),i.status,
	      i.created_at,i.updated_at
	      FROM component_instances i
	      JOIN components c ON c.id=i.component_id
	      JOIN hosts h ON h.id=i.host_id
	      ORDER BY i.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanInstances(rows)
}

// ListDevicesLite 设备清单（图服务用；WP-03 起为 6.1.1 全列出参）。
func (d *DB) ListDevicesLite() ([]model.Device, error) {
	return d.ListDevicesFull()
}

// ListNodes 图节点清单。件4（2026-11-25）：已卸载实例（status=undeployed）的组件实例节点一律不出——
// 卸载回写已删投影节点与出入边，此处兜底防其它写入面（拓扑导入/关联边）把已退役实例节点带回图上；
// 端点不在节点集的边由图服务装配时丢弃（链路图同步消失）。
func (d *DB) ListNodes(kinds []string) ([]model.GraphNode, error) {
	q := `SELECT id,kind,ref_id,label,COALESCE(layer,''),host_id,created_at,updated_at FROM graph_nodes
	      WHERE NOT (kind='component_instance' AND EXISTS (SELECT 1 FROM component_instances ci
	          WHERE 'component_instance:' || ci.id = graph_nodes.ref_id AND ci.status=?))`
	args := []any{model.InstanceUndeployed}
	if len(kinds) > 0 {
		ph := make([]string, len(kinds))
		for i, k := range kinds {
			ph[i] = "?"
			args = append(args, k)
		}
		q += " AND kind IN (" + strings.Join(ph, ",") + ")"
	}
	q += " ORDER BY id"
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.GraphNode
	for rows.Next() {
		var n model.GraphNode
		var hid sql.NullInt64
		if err := rows.Scan(&n.ID, &n.Kind, &n.RefID, &n.Label, &n.Layer, &hid, &n.CreatedAt, &n.UpdatedAt); err != nil {
			return nil, err
		}
		if hid.Valid {
			v := hid.Int64
			n.HostID = &v
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (d *DB) GetNode(id int64) (*model.GraphNode, error) {
	row := d.QueryRow(`SELECT id,kind,ref_id,label,COALESCE(layer,''),host_id,created_at,updated_at FROM graph_nodes WHERE id=?`, id)
	var n model.GraphNode
	var hid sql.NullInt64
	err := row.Scan(&n.ID, &n.Kind, &n.RefID, &n.Label, &n.Layer, &hid, &n.CreatedAt, &n.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if hid.Valid {
		v := hid.Int64
		n.HostID = &v
	}
	return &n, nil
}

func (d *DB) ListEdges(srcKindsOnly bool) ([]model.GraphEdge, error) {
	q := `SELECT e.id,e.src_node_id,e.dst_node_id,e.origin,e.relation,e.primary_binding_id,
	      e.last_seen_at,e.expires_at,e.state,e.created_at,e.updated_at
	      FROM graph_edges e`
	if srcKindsOnly {
		// topology 视图：只取 discovery 边
		q += ` WHERE e.origin='discovery'`
	}
	q += " ORDER BY e.id"
	rows, err := d.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.GraphEdge
	for rows.Next() {
		var e model.GraphEdge
		var pb, ls, ex sql.NullInt64
		if err := rows.Scan(&e.ID, &e.SrcNodeID, &e.DstNodeID, &e.Origin, &e.Relation, &pb,
			&ls, &ex, &e.State, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		if pb.Valid {
			v := pb.Int64
			e.PrimaryBindingID = &v
		}
		if ls.Valid {
			v := ls.Int64
			e.LastSeenAt = &v
		}
		if ex.Valid {
			v := ex.Int64
			e.ExpiresAt = &v
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (d *DB) GetEdge(id int64) (*model.GraphEdge, error) {
	row := d.QueryRow(`SELECT e.id,e.src_node_id,e.dst_node_id,e.origin,e.relation,e.primary_binding_id,
	      e.last_seen_at,e.expires_at,e.state,e.created_at,e.updated_at
	      FROM graph_edges e WHERE e.id=?`, id)
	var e model.GraphEdge
	var pb, ls, ex sql.NullInt64
	err := row.Scan(&e.ID, &e.SrcNodeID, &e.DstNodeID, &e.Origin, &e.Relation, &pb, &ls, &ex, &e.State, &e.CreatedAt, &e.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if pb.Valid {
		v := pb.Int64
		e.PrimaryBindingID = &v
	}
	if ls.Valid {
		v := ls.Int64
		e.LastSeenAt = &v
	}
	if ex.Valid {
		v := ex.Int64
		e.ExpiresAt = &v
	}
	return &e, nil
}

func (d *DB) BindingsForEdge(edgeID int64) ([]model.EdgeMetricBinding, error) {
	rows, err := d.Query(`SELECT id,edge_id,metric_key,COALESCE(promql_template,''),role,COALESCE(unit,''),
	      COALESCE(source_table,''),COALESCE(derived_formula,''),verified,created_at
	      FROM edge_metric_bindings WHERE edge_id=? ORDER BY CASE role WHEN 'primary' THEN 0 ELSE 1 END, id`, edgeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.EdgeMetricBinding
	for rows.Next() {
		var b model.EdgeMetricBinding
		if err := rows.Scan(&b.ID, &b.EdgeID, &b.MetricKey, &b.PromqlTemplate, &b.Role, &b.Unit,
			&b.SourceTable, &b.DerivedFormula, &b.Verified, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// LatestHealth 读指定节点最近一次健康合成结果；无记录返回 nil（调用方显 unknown，禁默认绿）。
func (d *DB) LatestHealth(nodeKind, refID string) (*model.HealthObservation, error) {
	row := d.QueryRow(`SELECT id,node_kind,node_id,state,COALESCE(sources,''),probe_conflict,
	      COALESCE(basis,''),computed_at,created_at
	      FROM health_observations WHERE node_kind=? AND node_id=? ORDER BY computed_at DESC LIMIT 1`, nodeKind, refID)
	var o model.HealthObservation
	err := row.Scan(&o.ID, &o.NodeKind, &o.NodeID, &o.State, &o.Sources, &o.ProbeConflict, &o.Basis, &o.ComputedAt, &o.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

func (d *DB) LayoutsFor(view string) (map[string]model.GraphLayout, error) {
	rows, err := d.Query(`SELECT view,node_id,x,y,collapsed,updated_at FROM graph_layouts WHERE view=?`, view)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]model.GraphLayout{}
	for rows.Next() {
		var l model.GraphLayout
		if err := rows.Scan(&l.View, &l.NodeID, &l.X, &l.Y, &l.Collapsed, &l.UpdatedAt); err != nil {
			return nil, err
		}
		out[l.NodeID] = l
	}
	return out, rows.Err()
}

// ---- system（placeholder_apis / seed_meta / 版本） ----

type PlaceholderAPI struct {
	Method  string `json:"method"`
	Path    string `json:"path"`
	Reason  string `json:"reason"`
	Planned string `json:"planned"`
}

// SyncPlaceholders 启动对账：库内占位登记全量重建为注册表现状（返工书 6 定版语义——
// 已点亮接口清账、未点亮接口保留；每次启动都对账，非冷启动专属；占位清单是代码内
// 注册表的事实投影）。返回 (before, after)：对账前后行数，供启动日志显形差异。
func (d *DB) SyncPlaceholders(list []PlaceholderAPI) (before, after int, err error) {
	if err := d.QueryRow(`SELECT COUNT(*) FROM placeholder_apis`).Scan(&before); err != nil {
		return 0, 0, err
	}
	err = d.Write(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM placeholder_apis`); err != nil {
			return err
		}
		ts := now()
		for _, p := range list {
			if _, err := tx.Exec(`INSERT INTO placeholder_apis(method,path,reason,planned,created_at) VALUES(?,?,?,?,?)`,
				p.Method, p.Path, p.Reason, p.Planned, ts); err != nil {
				return fmt.Errorf("登记占位 %s %s: %w", p.Method, p.Path, err)
			}
		}
		return nil
	})
	if err != nil {
		return before, 0, err
	}
	if err := d.QueryRow(`SELECT COUNT(*) FROM placeholder_apis`).Scan(&after); err != nil {
		return before, 0, err
	}
	return before, after, nil
}

func (d *DB) ListPlaceholders() ([]PlaceholderAPI, error) {
	rows, err := d.Query(`SELECT method,path,reason,planned FROM placeholder_apis ORDER BY planned,method,path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PlaceholderAPI
	for rows.Next() {
		var p PlaceholderAPI
		if err := rows.Scan(&p.Method, &p.Path, &p.Reason, &p.Planned); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (d *DB) GetMeta(key string) (string, bool, error) {
	var v string
	err := d.QueryRow(`SELECT value FROM seed_meta WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// SetMeta 在写事务内 upsert 种子元数据（包级函数，供 seed 包复用）。
func SetMeta(tx *sql.Tx, key, value string) error {
	_, err := tx.Exec(`INSERT INTO seed_meta(key,value) VALUES(?,?)
	    ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// DataTime 返回图域最新数据时刻（nodes/edges 的 max(updated_at)）；无数据返回 0。
func (d *DB) GraphDataTime() (int64, error) {
	var t1, t2 sql.NullInt64
	if err := d.QueryRow(`SELECT MAX(updated_at) FROM graph_nodes`).Scan(&t1); err != nil {
		return 0, err
	}
	if err := d.QueryRow(`SELECT MAX(updated_at) FROM graph_edges`).Scan(&t2); err != nil {
		return 0, err
	}
	return maxNonNull(t1, t2), nil
}

// RegistryDataTime 返回组件域最新数据时刻：components / component_versions / effect_matrix
// 三表最新写入（组件三组只读 API 的出参全部来自这三表）；无数据返回 0。
func (d *DB) RegistryDataTime() (int64, error) {
	var t1, t2, t3 sql.NullInt64
	if err := d.QueryRow(`SELECT MAX(created_at) FROM components`).Scan(&t1); err != nil {
		return 0, err
	}
	if err := d.QueryRow(`SELECT MAX(created_at) FROM component_versions`).Scan(&t2); err != nil {
		return 0, err
	}
	if err := d.QueryRow(`SELECT MAX(updated_at) FROM effect_matrix`).Scan(&t3); err != nil {
		return 0, err
	}
	return maxNonNull(t1, t2, t3), nil
}

// HostsDataTime 返回主机域最新数据时刻：hosts / agents / component_instances
// 三表最新写入（主机两组只读 API 的出参来自这三表）；无数据返回 0。
func (d *DB) HostsDataTime() (int64, error) {
	var t1, t2, t3 sql.NullInt64
	if err := d.QueryRow(`SELECT MAX(updated_at) FROM hosts`).Scan(&t1); err != nil {
		return 0, err
	}
	if err := d.QueryRow(`SELECT MAX(last_seen_at) FROM agents`).Scan(&t2); err != nil {
		return 0, err
	}
	if err := d.QueryRow(`SELECT MAX(updated_at) FROM component_instances`).Scan(&t3); err != nil {
		return 0, err
	}
	return maxNonNull(t1, t2, t3), nil
}

func maxNonNull(ts ...sql.NullInt64) int64 {
	var latest int64
	for _, t := range ts {
		if t.Valid && t.Int64 > latest {
			latest = t.Int64
		}
	}
	return latest
}

// SetMetaKey 独立写平台元数据（非种子加载路径：首启向导主密钥标记等）。
func (d *DB) SetMetaKey(key, value string) error {
	return d.Write(func(tx *sql.Tx) error {
		return SetMeta(tx, key, value)
	})
}

// AcceptSeedChecksum 种子校验和显式接受（修复残留 (a)）：有组件数据的库存校验和更新只经
// 本显式步骤落库——seed_meta upsert + 审计 action=seed_checksum_accept（与业务写同事务原子）。
// 调用方须先经 seed.AcceptChecksum 以文件实算值对账——不许造假摘要、不许静默跳过启动守卫。
// 语义：本函数只负责「把库内校验和更新为待启动值」；守卫本身（seed.Load 装入时判
// has && stored != 文件实算 && 有旧组件数据 → 拒绝）不受影响。
func (d *DB) AcceptSeedChecksum(checksum string, actor AuditActor) (old string, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		var stored string
		qerr := tx.QueryRow(`SELECT value FROM seed_meta WHERE key='components_yaml_sha256'`).Scan(&stored)
		if qerr != nil && qerr != sql.ErrNoRows {
			return fmt.Errorf("读旧校验和失败: %w", qerr)
		}
		old = ""
		if qerr == nil {
			old = stored
		}
		if _, err := tx.Exec(`INSERT INTO seed_meta(key,value) VALUES('components_yaml_sha256',?)
		    ON CONFLICT(key) DO UPDATE SET value=excluded.value`, checksum); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"old_checksum":      old,
			"accepted_checksum": checksum,
			"guard":             "SPEC 3.4 启动校验（Load 装入前须与本值一致）",
		})
		return appendAuditTx(tx, AuditEntry{ActorID: actor.ID, ActorName: actor.Name,
			Action: "seed_checksum_accept", TargetType: "seed_meta",
			TargetID: "components_yaml_sha256", DiffSummary: detail, Detail: detail})
	})
	if err != nil {
		return "", err
	}
	return old, nil
}
