// Package repo —— 会话数据访问（B1；token 明文只在前端与响应体，库只存 SHA-256 哈希；
// 登出/改密/停用即吊销=删行，DESIGN §3.1）。
package repo

import (
	"database/sql"
	"errors"

	"mibui-fusion/backend/internal/model"
)

// SessionWithUser 会话校验联查结果（会话行 + 所属账号）。
type SessionWithUser struct {
	SessionID int64
	UserID    int64
	ExpiresAt int64
	User      model.UserAuth
}

// CreateSession 建会话（过期前可重复登录并存多会话，各自独立吊销）。
func (d *DB) CreateSession(userID int64, tokenHash string, expiresAt int64, ip, userAgent string) error {
	_, err := d.Exec(`INSERT INTO sessions(user_id,token_hash,expires_at,ip,user_agent,created_at)
	    VALUES(?,?,?,?,?,?)`, userID, tokenHash, expiresAt, ip, userAgent, now())
	return err
}

// SessionByTokenHash 按 token 哈希取有效会话（过期行视为不存在并顺手清理）。
func (d *DB) SessionByTokenHash(tokenHash string) (*SessionWithUser, error) {
	row := d.QueryRow(`SELECT s.id,s.user_id,s.expires_at,u.id,u.username,u.password_hash,u.role,
	      u.status,u.last_login_at,u.created_at,u.updated_at
	      FROM sessions s JOIN users u ON u.id=s.user_id
	      WHERE s.token_hash=?`, tokenHash)
	var sw SessionWithUser
	var last sql.NullInt64
	err := row.Scan(&sw.SessionID, &sw.UserID, &sw.ExpiresAt, &sw.User.ID, &sw.User.Username,
		&sw.User.PasswordHash, &sw.User.Role, &sw.User.Status, &last, &sw.User.CreatedAt, &sw.User.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if last.Valid {
		v := last.Int64
		sw.User.LastLoginAt = &v
	}
	if sw.ExpiresAt <= now() {
		_ = d.DeleteSession(tokenHash) // 过期清理（非审计对象）
		return nil, nil
	}
	return &sw, nil
}

// DeleteSession 吊销单会话（登出）。
func (d *DB) DeleteSession(tokenHash string) error {
	_, err := d.Exec(`DELETE FROM sessions WHERE token_hash=?`, tokenHash)
	return err
}

// DeleteExpiredSessions 清理过期会话（登录时顺手 GC）。
func (d *DB) DeleteExpiredSessions() error {
	_, err := d.Exec(`DELETE FROM sessions WHERE expires_at<=?`, now())
	return err
}
