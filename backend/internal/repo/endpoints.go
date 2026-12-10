// endpoints.go —— 端点指向数据访问（endpoints 线；0008 迁移）。
// 语义：指向 = 某主机上某组件数据面地址（host:port）的平台侧覆盖值，两级粒度——
//
//	主机级（instance_id NULL）/ 部署级（instance_id 非空，压过主机级）。
//
// 读侧唯一入口 OverrideForInstance：四处消费面（configgen 生成、健康探活、边 series 取数、
// 图关系）一律经它取覆盖，禁止各查各的表；无覆盖行时各面维持既有派生口径（覆盖为纯增量，
// 派生逻辑留在各面原地不动——默认行为逐字节不变的保证）。
package repo

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// OverrideForInstance 查某作用域的生效指向（部署级优先，主机级兜底；软删行不参与）。
// 返回 nil = 无覆盖（各消费面走既有派生口径）。
func (d *DB) OverrideForInstance(hostID, instanceID int64, componentKey string) (*model.EndpointPointing, error) {
	if hostID <= 0 || componentKey == "" {
		return nil, nil
	}
	// 部署级优先
	if instanceID > 0 {
		p, err := d.pointingByScope(hostID, &instanceID, componentKey)
		if err != nil {
			return nil, err
		}
		if p != nil {
			return p, nil
		}
	}
	return d.pointingByScope(hostID, nil, componentKey)
}

func (d *DB) pointingByScope(hostID int64, instanceID *int64, componentKey string) (*model.EndpointPointing, error) {
	q := `SELECT id,host_id,instance_id,component_key,endpoint,precheck_result,COALESCE(note,''),created_by,created_at,updated_at
	    FROM endpoint_pointings WHERE host_id=? AND component_key=? AND deleted_at IS NULL AND instance_id `
	var args []any
	if instanceID != nil {
		q += `=?`
		args = append(args, hostID, componentKey, *instanceID)
	} else {
		q += `IS NULL`
		args = append(args, hostID, componentKey)
	}
	row := d.QueryRow(q, args...)
	return scanPointing(row.Scan)
}

func scanPointing(scan func(...any) error) (*model.EndpointPointing, error) {
	var p model.EndpointPointing
	var inst, createdBy sql.NullInt64
	var precheck sql.NullString
	err := scan(&p.ID, &p.HostID, &inst, &p.ComponentKey, &p.Endpoint, &precheck, &p.Note, &createdBy, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if inst.Valid {
		v := inst.Int64
		p.InstanceID = &v
	}
	if precheck.Valid && precheck.String != "" {
		p.PrecheckResult = json.RawMessage(precheck.String)
	}
	if createdBy.Valid {
		v := createdBy.Int64
		p.CreatedBy = &v
	}
	return &p, nil
}

// GetEndpointPointing 指向行详情（含软删行——clear 对账用）。
func (d *DB) GetEndpointPointing(id int64) (*model.EndpointPointing, error) {
	row := d.QueryRow(`SELECT id,host_id,instance_id,component_key,endpoint,precheck_result,COALESCE(note,''),created_by,created_at,updated_at
	    FROM endpoint_pointings WHERE id=?`, id)
	return scanPointing(row.Scan)
}

// ListEndpointPointings 生效指向清单（软删行不出）。
func (d *DB) ListEndpointPointings() ([]model.EndpointPointing, error) {
	rows, err := d.Query(`SELECT id,host_id,instance_id,component_key,endpoint,precheck_result,COALESCE(note,''),created_by,created_at,updated_at
	    FROM endpoint_pointings WHERE deleted_at IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.EndpointPointing{}
	for rows.Next() {
		p, err := scanPointing(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// SetEndpointPointingParams 设指向入参（Upsert：同作用域已有生效行则改值，否则新建）。
type SetEndpointPointingParams struct {
	HostID       int64
	InstanceID   *int64
	ComponentKey string
	Endpoint     string
	Precheck     json.RawMessage // 预检回执（结构化，随行留痕）
	Note         string
	Actor        AuditActor
}

// SetEndpointPointing 设指向（同事务落审计 endpoint_set，diff=旧指向→新指向；返回指向行与是否新建）。
func (d *DB) SetEndpointPointing(p SetEndpointPointingParams) (row *model.EndpointPointing, created bool, err error) {
	precheck := "{}"
	if len(p.Precheck) > 0 {
		precheck = string(p.Precheck)
	}
	err = d.Write(func(tx *sql.Tx) error {
		// 同作用域生效行定位（IS NULL 归一与 0008 部分唯一索引同口径）
		var existingID int64
		q := `SELECT id FROM endpoint_pointings WHERE host_id=? AND component_key=? AND deleted_at IS NULL AND instance_id `
		var args []any
		if p.InstanceID != nil {
			q += `=?`
			args = append(args, p.HostID, p.ComponentKey, *p.InstanceID)
		} else {
			q += `IS NULL`
			args = append(args, p.HostID, p.ComponentKey)
		}
		e := tx.QueryRow(q, args...).Scan(&existingID)
		ts := now()
		var old *model.EndpointPointing
		if e == nil {
			r, gerr := d.GetEndpointPointing(existingID)
			if gerr != nil {
				return gerr
			}
			old = r
			if _, uerr := tx.Exec(`UPDATE endpoint_pointings SET endpoint=?,precheck_result=?,note=?,updated_at=? WHERE id=?`,
				p.Endpoint, precheck, p.Note, ts, existingID); uerr != nil {
				return uerr
			}
			created = false
		} else if errors.Is(e, sql.ErrNoRows) {
			res, ierr := tx.Exec(`INSERT INTO endpoint_pointings(host_id,instance_id,component_key,endpoint,precheck_result,note,created_by,created_at,updated_at)
			    VALUES(?,?,?,?,?,?,?,?,?)`,
				p.HostID, p.InstanceID, p.ComponentKey, p.Endpoint, precheck, p.Note, p.Actor.ID, ts, ts)
			if ierr != nil {
				return ierr
			}
			if existingID, err = res.LastInsertId(); err != nil {
				return err
			}
			created = true
		} else {
			return e
		}
		detail, _ := json.Marshal(map[string]any{
			"host_id": p.HostID, "instance_id": p.InstanceID, "component_key": p.ComponentKey,
			"endpoint_old": pointingEndpointOrDerived(old), "endpoint_new": p.Endpoint,
			"created": created, "precheck": json.RawMessage(precheck),
			"note": "指向只许经平台 API 改（格式校验+可达性预检+审计）——平台唯一事实源，无主机侧手改后门",
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: p.Actor.ID, ActorName: p.Actor.Name, Action: model.AuditActionEndpointSet,
			TargetType: model.AuditTargetEndpointPoint, TargetID: fmt.Sprintf("%d", existingID), Detail: detail,
		})
	})
	if err != nil {
		return nil, false, err
	}
	// 事务已提交：按作用域重查生效行返回
	row, rerr := d.pointingByScope(p.HostID, p.InstanceID, p.ComponentKey)
	return row, created, rerr
}

// pointingEndpointOrDerived 审计 diff 的旧值段（无旧指向=派生默认，空串由 created 注记显形）。
func pointingEndpointOrDerived(p *model.EndpointPointing) string {
	if p == nil {
		return ""
	}
	return p.Endpoint
}

// ClearEndpointPointing 清指向（软删；同事务落审计 endpoint_clear）。返回被清行。
func (d *DB) ClearEndpointPointing(id int64, actor AuditActor) (*model.EndpointPointing, error) {
	var cleared *model.EndpointPointing
	err := d.Write(func(tx *sql.Tx) error {
		r, gerr := d.GetEndpointPointing(id)
		if gerr != nil {
			return gerr
		}
		if r == nil {
			return fmt.Errorf("指向 %d 不存在", id)
		}
		var live sql.NullInt64
		if err := tx.QueryRow(`SELECT 1 FROM endpoint_pointings WHERE id=? AND deleted_at IS NULL`, id).Scan(&live); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("指向 %d 不存在或已清除", id)
			}
			return err
		}
		ts := now()
		if _, uerr := tx.Exec(`UPDATE endpoint_pointings SET deleted_at=? WHERE id=?`, ts, id); uerr != nil {
			return uerr
		}
		detail, _ := json.Marshal(map[string]any{
			"cleared": map[string]any{"id": r.ID, "host_id": r.HostID, "instance_id": r.InstanceID,
				"component_key": r.ComponentKey, "endpoint": r.Endpoint},
			"note": "清除指向=恢复派生默认（各消费面现口径）",
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionEndpointClear,
			TargetType: model.AuditTargetEndpointPoint, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	if err != nil {
		return nil, err
	}
	cleared, gerr := d.GetEndpointPointing(id)
	return cleared, gerr
}

// ValidateEndpointFormat 指向格式校验：host:port——host 部分限 [0-9A-Za-z._-]（IP/主机名），
// 端口 1-65535。与边 series 查询面白名单 endpointSafeRe 同族口径（覆盖值会进生成产物与查询展示）。
func ValidateEndpointFormat(endpoint string) error {
	host, port, ok := strings.Cut(endpoint, ":")
	if !ok || host == "" || port == "" {
		return fmt.Errorf("端点格式非法: %q（须为 host:port）", endpoint)
	}
	if len(host) > 253 {
		return fmt.Errorf("端点主机段过长: %q", endpoint)
	}
	for _, r := range host {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '.' || r == '_' || r == '-') {
			return fmt.Errorf("端点主机段含非法字符 %q（只许 [0-9A-Za-z._-]）", string(r))
		}
	}
	p := 0
	for _, r := range port {
		if r < '0' || r > '9' {
			return fmt.Errorf("端点端口段含非数字字符: %q", port)
		}
		p = p*10 + int(r-'0')
		if p > 65535 {
			return fmt.Errorf("端点端口越界: %s（1-65535）", port)
		}
	}
	if p < 1 {
		return fmt.Errorf("端点端口须为 1-65535（实测 %s）", port)
	}
	return nil
}
