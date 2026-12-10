// Package repo —— 主机纳管写路径（B5；写操作与审计同事务；退役=软删 deleted_at，历史可查）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// HostWriteParams 建档/改档参数（字段=现 DDL + 0003 补列 + 0007 补列；status 一律默认 unknown 不涂绿）。
type HostWriteParams struct {
	Name          string
	MgmtIP        string
	SSHPort       int
	SSHUser       string
	CredentialID  *int64
	OS            string
	Arch          string
	Site          string
	AgentExpected int
	Remark        string
	DockerVersion *string // 一期无探测通道：未登记 null（界面显「未探测」）
	DiskSummary   *string
	Labels        json.RawMessage // JSON 键值对对象；未登记 null
	GroupName     string
	// SSH host key 指纹（0007；SPEC 10.4.2 纳管时登记）。形态 `SHA256:<base64>`；
	// 登记与改判都走本参数（显式动作+审计），禁引擎侧「本次信任」。
	HostKeyFingerprint *string
}

// CreateHostWithAudit 建档 + 审计（同事务）。
func (d *DB) CreateHostWithAudit(p HostWriteParams, actor AuditActor) (int64, error) {
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		ts := now()
		var cred any
		if p.CredentialID != nil {
			// credential_id 只存引用（凭据档案管理归 WP-03）；引用目标不存在即拒（外键兜底+显式校验）
			var n int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM credentials WHERE id=?`, *p.CredentialID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return fmt.Errorf("credential_id=%d 不存在（凭据档案管理归 WP-03，本包只存引用）", *p.CredentialID)
			}
			cred = *p.CredentialID
		}
		var labels any
		if len(p.Labels) > 0 {
			labels = string(p.Labels)
		}
		var fingerprint any
		if p.HostKeyFingerprint != nil {
			fingerprint = *p.HostKeyFingerprint
		}
		res, err := tx.Exec(`INSERT INTO hosts(name,mgmt_ip,ssh_port,ssh_user,credential_id,os,arch,site,
		    agent_expected,status,last_probe_at,remark,docker_version,disk_summary,labels,group_name,host_key_fingerprint,created_at,updated_at)
		    VALUES(?,?,?,?,?,?,?,?,?,?,NULL,?,?,?,?,?,?,?,?)`,
			p.Name, p.MgmtIP, p.SSHPort, p.SSHUser, cred, p.OS, p.Arch, p.Site,
			p.AgentExpected, model.HostUnknown, p.Remark, p.DockerVersion, p.DiskSummary, labels, p.GroupName, fingerprint, ts, ts)
		if err != nil {
			return fmt.Errorf("建主机 %s: %w", p.Name, err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"name": p.Name, "mgmt_ip": p.MgmtIP, "status": model.HostUnknown})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionHostCreate,
			TargetType: model.AuditTargetHost, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	return id, err
}

// HostFieldDiff 改档 diff（审计 diff_summary 硬要求：下发当时生成落库）。
func hostDiff(oldH *model.Host, p HostWriteParams) (map[string]any, bool) {
	diff := map[string]any{}
	add := func(k string, from, to any) {
		if fmt.Sprintf("%v", from) != fmt.Sprintf("%v", to) {
			diff[k] = map[string]any{"from": from, "to": to}
		}
	}
	add("name", oldH.Name, p.Name)
	add("mgmt_ip", oldH.MgmtIP, p.MgmtIP)
	add("ssh_port", oldH.SSHPort, p.SSHPort)
	add("ssh_user", oldH.SSHUser, p.SSHUser)
	add("os", oldH.OS, p.OS)
	add("arch", oldH.Arch, p.Arch)
	add("site", oldH.Site, p.Site)
	add("agent_expected", oldH.AgentExpected, p.AgentExpected)
	add("remark", oldH.Remark, p.Remark)
	add("group_name", oldH.GroupName, p.GroupName)
	oldCred := ""
	if oldH.CredentialID != nil {
		oldCred = fmt.Sprintf("%d", *oldH.CredentialID)
	}
	newCred := ""
	if p.CredentialID != nil {
		newCred = fmt.Sprintf("%d", *p.CredentialID)
	}
	add("credential_id", oldCred, newCred)
	oldDocker := ""
	if oldH.DockerVersion != nil {
		oldDocker = *oldH.DockerVersion
	}
	newDocker := ""
	if p.DockerVersion != nil {
		newDocker = *p.DockerVersion
	}
	add("docker_version", oldDocker, newDocker)
	oldDisk := ""
	if oldH.DiskSummary != nil {
		oldDisk = *oldH.DiskSummary
	}
	newDisk := ""
	if p.DiskSummary != nil {
		newDisk = *p.DiskSummary
	}
	add("disk_summary", oldDisk, newDisk)
	add("labels", string(oldH.Labels), string(p.Labels))
	oldFP := ""
	if oldH.HostKeyFingerprint != nil {
		oldFP = *oldH.HostKeyFingerprint
	}
	newFP := ""
	if p.HostKeyFingerprint != nil {
		newFP = *p.HostKeyFingerprint
	}
	add("host_key_fingerprint", oldFP, newFP)
	return diff, len(diff) > 0
}

// UpdateHostWithAudit 改档 + 审计（diff_summary 记字段级 from/to；status 不在此改——探活/状态归探活链路）。
func (d *DB) UpdateHostWithAudit(id int64, p HostWriteParams, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		oldH, err := getHostTx(tx, id)
		if err != nil {
			return err
		}
		if oldH == nil {
			return fmt.Errorf("主机 %d 不存在", id)
		}
		var cred any
		if p.CredentialID != nil {
			var n int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM credentials WHERE id=?`, *p.CredentialID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return fmt.Errorf("credential_id=%d 不存在（凭据档案管理归 WP-03，本包只存引用）", *p.CredentialID)
			}
			cred = *p.CredentialID
		}
		var labels any
		if len(p.Labels) > 0 {
			labels = string(p.Labels)
		}
		var fingerprint any
		if p.HostKeyFingerprint != nil {
			fingerprint = *p.HostKeyFingerprint
		}
		if _, err := tx.Exec(`UPDATE hosts SET name=?,mgmt_ip=?,ssh_port=?,ssh_user=?,credential_id=?,
		    os=?,arch=?,site=?,agent_expected=?,remark=?,docker_version=?,disk_summary=?,labels=?,group_name=?,host_key_fingerprint=?,updated_at=?
		    WHERE id=? AND deleted_at IS NULL`,
			p.Name, p.MgmtIP, p.SSHPort, p.SSHUser, cred, p.OS, p.Arch, p.Site,
			p.AgentExpected, p.Remark, p.DockerVersion, p.DiskSummary, labels, p.GroupName, fingerprint, now(), id); err != nil {
			return err
		}
		diff, changed := hostDiff(oldH, p)
		var diffJSON json.RawMessage
		if changed {
			diffJSON, _ = json.Marshal(diff)
		}
		detail, _ := json.Marshal(map[string]any{"changed_fields": len(diff)})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionHostUpdate,
			TargetType: model.AuditTargetHost, TargetID: fmt.Sprintf("%d", id), DiffSummary: diffJSON, Detail: detail,
		})
	})
}

// RegisterHostFingerprintWithAudit 指纹辅助登记落库（LU7-02）：只改 host_key_fingerprint 一列，
// 与审计同事务；diff_summary 记字段级 from/to（与改档审计同形态），detail 记密钥类型与登记路径。
// 调用方（api 层）须已完成「实测探测==提交确认值」比对，本函数不做网络探测。
func (d *DB) RegisterHostFingerprintWithAudit(id int64, fingerprint, keyType string, actor AuditActor) (oldFingerprint string, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		oldH, err := getHostTx(tx, id)
		if err != nil {
			return err
		}
		if oldH == nil {
			return fmt.Errorf("主机 %d 不存在", id)
		}
		if oldH.HostKeyFingerprint != nil {
			oldFingerprint = *oldH.HostKeyFingerprint
		}
		if _, err := tx.Exec(`UPDATE hosts SET host_key_fingerprint=?, updated_at=? WHERE id=? AND deleted_at IS NULL`,
			fingerprint, now(), id); err != nil {
			return err
		}
		diff, _ := json.Marshal(map[string]any{
			"host_key_fingerprint": map[string]any{"from": oldFingerprint, "to": fingerprint},
		})
		detail, _ := json.Marshal(map[string]any{
			"key_type": keyType, "via": "probe_confirm",
			"note": "指纹经平台实测探测回显、人工确认后登记（LU7-02 辅助登记路径）",
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "host_fingerprint_register",
			TargetType: model.AuditTargetHost, TargetID: fmt.Sprintf("%d", id),
			DiffSummary: diff, Detail: detail,
		})
	})
	return oldFingerprint, err
}

// RetireResult 退役结果（含在库实例警告——销账时若仍有在库实例须显警告，TASK T6 要点）。
type RetireResult struct {
	Instances int    `json:"instances"`
	Warning   string `json:"warning,omitempty"`
}

// RetireHostWithAudit 退役（软删 deleted_at + 审计；历史可查，列表不再显）。
func (d *DB) RetireHostWithAudit(id int64, actor AuditActor) (*RetireResult, error) {
	var rr *RetireResult
	err := d.Write(func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM hosts WHERE id=? AND deleted_at IS NULL`, id).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("主机 %d 不存在或已退役", id)
		}
		if _, err := tx.Exec(`UPDATE hosts SET deleted_at=?, updated_at=? WHERE id=?`, now(), now(), id); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM component_instances WHERE host_id=?`, id).Scan(&n); err != nil {
			return err
		}
		rr = &RetireResult{Instances: n}
		if n > 0 {
			rr.Warning = fmt.Sprintf("该主机仍有 %d 条在库组件实例记录（「先卸后销账」的卸载侧归 WP-04，本包只销账）；实例记录未删除，历史可查", n)
		}
		detail, _ := json.Marshal(map[string]any{"instances": n})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionHostRetire,
			TargetType: model.AuditTargetHost, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	return rr, err
}

// HostExistsAny 主机是否存在（含已退役区分；部署计划 preview 的 422 依据）。
func (d *DB) HostExistsAny(id int64) (exists bool, retired bool, err error) {
	var deleted sql.NullInt64
	row := d.QueryRow(`SELECT deleted_at FROM hosts WHERE id=?`, id)
	if err = row.Scan(&deleted); err == sql.ErrNoRows {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return true, deleted.Valid, nil
}

// UpdateHostDockerVersion docker 能力探测回写（混合部署线 2026-11-01）：经 SSH 实测 docker
// 存在与版本后定向回写 hosts.docker_version。语义：nil=未探测（保持既有口径）；"absent"=
// docker 命令缺席；"unavailable"=命令在而 daemon 不可用；其余=版本串（如 "29.1.3"）。
// 探测回写不是用户编辑（不走 HostWriteParams 全量更新）；动作与探测结果进审计留痕。
func (d *DB) UpdateHostDockerVersion(id int64, version *string, actor AuditActor, probeNote string) error {
	return d.Write(func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM hosts WHERE id=? AND deleted_at IS NULL`, id).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("主机 %d 不存在或已退役", id)
		}
		if _, err := tx.Exec(`UPDATE hosts SET docker_version=?, updated_at=? WHERE id=?`, version, now(), id); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"docker_version": version, "probe": probeNote,
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "host_docker_probe",
			TargetType: model.AuditTargetHost, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
}

// CountInstancesForHost 主机在库实例数。
func (d *DB) CountInstancesForHost(hostID int64) (int, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM component_instances WHERE host_id=?`, hostID).Scan(&n)
	return n, err
}

// HostDockerDetection Docker 检测回写载体（DK-3：双通道一落库口径；detect 结果不可得时字段 nil）。
type HostDockerDetection struct {
	State          string  // model.DockerStateInstalled|Absent|Unknown
	Version        *string // installed 时非空
	ComposeVersion *string
	Source         string // model.DetectSourceAgent|SSH|ManualInstall
	Note           string // 检测注记（页面详情区3 呈现；不含凭据材料）
}

// UpdateHostDockerDetection docker_state 权威回写 + 老字段回写兼容（DK-1/DK-3；检测回写不是
// 用户编辑）。映射：installed→docker_version=版本串；absent→'absent'；unknown→NULL。
// 每次检测写 docker_detected_at/source 并入审计（host_docker_detect）；result 随 ok 落账。
func (d *DB) UpdateHostDockerDetection(id int64, det HostDockerDetection, actor AuditActor, ok bool, errMsg string) error {
	legacy := any(nil) // unknown → NULL
	switch det.State {
	case model.DockerStateInstalled:
		legacy = det.Version
	case model.DockerStateAbsent:
		v := "absent"
		legacy = &v
	}
	var compose any
	if det.ComposeVersion != nil && *det.ComposeVersion != "" {
		compose = *det.ComposeVersion
	}
	return d.Write(func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM hosts WHERE id=? AND deleted_at IS NULL`, id).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("主机 %d 不存在或已退役", id)
		}
		if _, err := tx.Exec(`UPDATE hosts SET docker_state=?, docker_version=?, compose_version=?,
		      docker_detected_at=?, docker_detect_source=?, updated_at=? WHERE id=?`,
			det.State, legacy, compose, now(), det.Source, now(), id); err != nil {
			return err
		}
		result := "success"
		if !ok {
			result = "failed"
		}
		detail, _ := json.Marshal(map[string]any{
			"docker_state": det.State, "docker_version": det.Version,
			"compose_version": det.ComposeVersion, "source": det.Source, "note": det.Note,
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionHostDockerDetect,
			TargetType: model.AuditTargetHost, TargetID: fmt.Sprintf("%d", id),
			Result: result, ErrorClass: errMsg, Detail: detail,
		})
	})
}

// HostSysInfo 系统信息采集落库载体（HM-4；arch 回写既有 hosts.arch 列）。
type HostSysInfo struct {
	OSName    *string
	OSVersion *string
	Kernel    *string
	Arch      *string
	CPUCores  *int
	MemMB     *int
	DiskGB    *int
	Source    string // model.DetectSourceAgent|SSH
	Note      string
}

// UpdateHostSysInfo 系统信息回写 + 审计（与 docker 检测同动作 host_docker_detect，detail.kind=sys 区分）。
func (d *DB) UpdateHostSysInfo(id int64, si HostSysInfo, actor AuditActor, ok bool, errMsg string) error {
	var arch any
	if si.Arch != nil && *si.Arch != "" {
		arch = *si.Arch
	}
	return d.Write(func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM hosts WHERE id=? AND deleted_at IS NULL`, id).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("主机 %d 不存在或已退役", id)
		}
		if _, err := tx.Exec(`UPDATE hosts SET os_name=?, os_version=?, kernel=?, arch=?,
		      cpu_cores=?, mem_mb=?, disk_gb=?, sys_detected_at=?, sys_detect_source=?, updated_at=? WHERE id=?`,
			si.OSName, si.OSVersion, si.Kernel, arch, si.CPUCores, si.MemMB, si.DiskGB,
			now(), si.Source, now(), id); err != nil {
			return err
		}
		result := "success"
		if !ok {
			result = "failed"
		}
		detail, _ := json.Marshal(map[string]any{
			"kind": "sys", "os_name": si.OSName, "os_version": si.OSVersion, "kernel": si.Kernel,
			"arch": si.Arch, "cpu_cores": si.CPUCores, "mem_mb": si.MemMB, "disk_gb": si.DiskGB,
			"source": si.Source, "note": si.Note,
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionHostDockerDetect,
			TargetType: model.AuditTargetHost, TargetID: fmt.Sprintf("%d", id),
			Result: result, ErrorClass: errMsg, Detail: detail,
		})
	})
}

// RecordHostDetectFailure 检测失败留痕（DK-3：docker_state 保持原值不乱改，失败原因进审计；
// 详情区3 据最近一条 failed 审计呈现「最近一次检测失败提示」）。
func (d *DB) RecordHostDetectFailure(id int64, source, errMsg string, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		detail, _ := json.Marshal(map[string]any{"source": source, "note": "检测失败，docker_state 保持原值不乱改"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionHostDockerDetect,
			TargetType: model.AuditTargetHost, TargetID: fmt.Sprintf("%d", id),
			Result: "failed", ErrorClass: errMsg, Detail: detail,
		})
	})
}

// HostDetectAuditOut 主机最近一条检测审计的呈现形态（详情区3 失败提示读取口；不含凭据材料）。
type HostDetectAuditOut struct {
	CreatedAt  int64           `json:"created_at"`
	ActorName  string          `json:"actor_name"`
	Result     string          `json:"result"`
	ErrorClass string          `json:"error_class,omitempty"`
	Detail     json.RawMessage `json:"detail,omitempty"`
}

// LatestHostDetectAudit 主机最近一条 host_docker_detect 审计（详情区3 失败提示与检测留痕读取口）。
func (d *DB) LatestHostDetectAudit(hostID int64) (*HostDetectAuditOut, error) {
	row := d.QueryRow(`SELECT created_at,actor_name,result,error_class,detail
	      FROM audit_log WHERE action=? AND target_type=? AND target_id=? ORDER BY id DESC LIMIT 1`,
		model.AuditActionHostDockerDetect, model.AuditTargetHost, fmt.Sprintf("%d", hostID))
	var e HostDetectAuditOut
	var detail sql.NullString
	err := row.Scan(&e.CreatedAt, &e.ActorName, &e.Result, &e.ErrorClass, &detail)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if detail.Valid {
		e.Detail = json.RawMessage(detail.String)
	}
	return &e, nil
}

// getHostTx 事务内取主机（全补列；软删的取不到）。列清单与扫描复用 hostColumns/scanHostRow（禁两处漂移）。
func getHostTx(tx *sql.Tx, id int64) (*model.Host, error) {
	row := tx.QueryRow(`SELECT `+hostColumns+` FROM hosts WHERE id=? AND deleted_at IS NULL`, id)
	var h model.Host
	if err := scanHostRow(row, &h); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &h, nil
}
