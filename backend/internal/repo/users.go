// Package repo —— 用户账号数据访问（B1/B2；口令哈希只进不出，出参模型 model.User 不带哈希列）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// CountUsers 用户总数（首启向导触发条件之一：users 表空）。
func (d *DB) CountUsers() (int, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// GetUserByUsername 登录用（含口令哈希；哈希禁出 API 出参）。
func (d *DB) GetUserByUsername(username string) (*model.UserAuth, error) {
	row := d.QueryRow(`SELECT id,username,password_hash,role,status,last_login_at,created_at,updated_at
	      FROM users WHERE username=?`, username)
	return scanUserAuth(row)
}

// GetUserAuthByID 会话校验用（含哈希与会话侧联查配套；内部用）。
func (d *DB) GetUserAuthByID(id int64) (*model.UserAuth, error) {
	row := d.QueryRow(`SELECT id,username,password_hash,role,status,last_login_at,created_at,updated_at
	      FROM users WHERE id=?`, id)
	return scanUserAuth(row)
}

func scanUserAuth(row *sql.Row) (*model.UserAuth, error) {
	var u model.UserAuth
	var last sql.NullInt64
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.Status, &last, &u.CreatedAt, &u.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if last.Valid {
		v := last.Int64
		u.LastLoginAt = &v
	}
	return &u, nil
}

// ListUsers 用户清单（admin 管理页；出参不含哈希）。
func (d *DB) ListUsers(page, pageSize int) ([]model.User, int, error) {
	var total int
	if err := d.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&total); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 200 {
		pageSize = 50
	}
	rows, err := d.Query(`SELECT id,username,role,status,last_login_at,created_at,updated_at
	      FROM users ORDER BY id LIMIT ? OFFSET ?`, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.User{}
	for rows.Next() {
		var u model.User
		var last sql.NullInt64
		if err := rows.Scan(&u.ID, &u.Username, &u.Role, &u.Status, &last, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return nil, 0, err
		}
		if last.Valid {
			v := last.Int64
			u.LastLoginAt = &v
		}
		out = append(out, u)
	}
	return out, total, rows.Err()
}

// UserCreateParams 建号参数（哈希由调用方 bcrypt 生成，repo 不碰口令明文）。
type UserCreateParams struct {
	Username     string
	PasswordHash string
	Role         string
}

// CreateUserWithAudit 建号 + 审计（同事务）。
func (d *DB) CreateUserWithAudit(p UserCreateParams, actor AuditActor) (int64, error) {
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		ts := now()
		res, err := tx.Exec(`INSERT INTO users(username,password_hash,role,status,last_login_at,created_at,updated_at)
		    VALUES(?,?,?,?,NULL,?,?)`, p.Username, p.PasswordHash, p.Role, model.UserStatusActive, ts, ts)
		if err != nil {
			return fmt.Errorf("建用户 %s: %w", p.Username, err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"username": p.Username, "role": p.Role})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionUserCreate,
			TargetType: model.AuditTargetUser, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	return id, err
}

// AuditActor 审计操作者（业务写路径共用）。
type AuditActor struct {
	ID   *int64
	Name string
}

// UpdateUserRoleWithAudit 改角色 + 审计（diff_summary 落 from/to）。
func (d *DB) UpdateUserRoleWithAudit(id int64, role string, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		var old string
		if err := tx.QueryRow(`SELECT role FROM users WHERE id=?`, id).Scan(&old); err != nil {
			return fmt.Errorf("用户不存在: %w", err)
		}
		if _, err := tx.Exec(`UPDATE users SET role=?, updated_at=? WHERE id=?`, role, now(), id); err != nil {
			return err
		}
		diff, _ := json.Marshal(map[string]any{"role": map[string]string{"from": old, "to": role}})
		detail, _ := json.Marshal(map[string]any{"username_id": id})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionUserUpdate,
			TargetType: model.AuditTargetUser, TargetID: fmt.Sprintf("%d", id), DiffSummary: diff, Detail: detail,
		})
	})
}

// UpdateUserPasswordWithAudit 改密 + 审计 + 吊销该用户全部会话（改密即吊销，DESIGN §3.1；同事务）。
// 审计不落任何口令材料，只记事件。
func (d *DB) UpdateUserPasswordWithAudit(id int64, hash string, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE users SET password_hash=?, updated_at=? WHERE id=?`, hash, now(), id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id=?`, id); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"revoked_sessions": "all"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionUserUpdate,
			TargetType: model.AuditTargetUser, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
}

// SetUserStatusWithAudit 停用/启用 + 审计 + 吊销会话（停用即吊销该用户全部会话，同事务）。
func (d *DB) SetUserStatusWithAudit(id int64, status string, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		var old string
		if err := tx.QueryRow(`SELECT status FROM users WHERE id=?`, id).Scan(&old); err != nil {
			return fmt.Errorf("用户不存在: %w", err)
		}
		if _, err := tx.Exec(`UPDATE users SET status=?, updated_at=? WHERE id=?`, status, now(), id); err != nil {
			return err
		}
		revoked := 0
		if status == model.UserStatusDisabled {
			res, err := tx.Exec(`DELETE FROM sessions WHERE user_id=?`, id)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err == nil {
				revoked = int(n)
			}
		}
		diff, _ := json.Marshal(map[string]any{"status": map[string]string{"from": old, "to": status}})
		detail, _ := json.Marshal(map[string]any{"revoked_sessions": revoked})
		action := model.AuditActionUserUpdate
		if status == model.UserStatusDisabled {
			action = model.AuditActionUserDisable
		}
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: action,
			TargetType: model.AuditTargetUser, TargetID: fmt.Sprintf("%d", id), DiffSummary: diff, Detail: detail,
		})
	})
}

// TouchLastLogin 登录成功落 last_login_at。
func (d *DB) TouchLastLogin(id int64) error {
	_, err := d.Exec(`UPDATE users SET last_login_at=?, updated_at=? WHERE id=?`, now(), now(), id)
	return err
}
