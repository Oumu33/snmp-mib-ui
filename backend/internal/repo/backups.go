// Package repo —— 平台备份账（B8；DESIGN §3.8 platform_backups）：
// 只做行出入参，文件生成/sha256 实算/恢复脚本归 service/backupsvc（SPEC 3.2 SQL 单层）。
package repo

import (
	"database/sql"
	"fmt"
)

// PlatformBackup platform_backups 行（DESIGN §3.8 定版枚举见 model.BackupKind*/BackupStatus*）。
// includes=平台库/配置/密钥文件分开标注的 JSON；密钥文件只记有无不记内容（DESIGN §3.8）。
type PlatformBackup struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	FilePath  string `json:"file_path"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
	Includes  string `json:"includes"`
	Status    string `json:"status"`
	CreatedBy *int64 `json:"-"`
	CreatedAt int64  `json:"created_at"`
}

// CreateBackupRow 备份落行（文件须已生成并核过 sha256 再入账；status 由调用方定）。
func (d *DB) CreateBackupRow(kind, filePath string, sizeBytes int64, sha256, includes, status string, createdBy *int64, ts int64) (int64, error) {
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		var actor any
		if createdBy != nil {
			actor = *createdBy
		}
		res, err := tx.Exec(`INSERT INTO platform_backups(kind,file_path,size_bytes,sha256,includes,status,created_by,created_at)
		    VALUES(?,?,?,?,?,?,?,?)`,
			kind, filePath, sizeBytes, sha256, includes, status, actor, ts)
		if err != nil {
			return fmt.Errorf("备份落行: %w", err)
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// ListBackupRows 备份列表（新在前）。
func (d *DB) ListBackupRows() ([]PlatformBackup, error) {
	rows, err := d.Query(`SELECT id,kind,file_path,size_bytes,sha256,includes,status,created_by,created_at
	    FROM platform_backups ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PlatformBackup
	for rows.Next() {
		var b PlatformBackup
		if err := rows.Scan(&b.ID, &b.Kind, &b.FilePath, &b.SizeBytes, &b.SHA256, &b.Includes, &b.Status, &b.CreatedBy, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// GetBackupRow 单行；不存在返回 (nil, nil)。
func (d *DB) GetBackupRow(id int64) (*PlatformBackup, error) {
	var b PlatformBackup
	var actor sql.NullInt64
	err := d.QueryRow(`SELECT id,kind,file_path,size_bytes,sha256,includes,status,created_by,created_at
	    FROM platform_backups WHERE id=?`, id).
		Scan(&b.ID, &b.Kind, &b.FilePath, &b.SizeBytes, &b.SHA256, &b.Includes, &b.Status, &actor, &b.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if actor.Valid {
		v := actor.Int64
		b.CreatedBy = &v
	}
	return &b, nil
}

// SetBackupRowStatus 状态翻转（恢复武装时置 restored；换文件后随库回滚，恢复库内仍是 verified）。
func (d *DB) SetBackupRowStatus(id int64, status string) error {
	return d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE platform_backups SET status=? WHERE id=?`, status, id)
		if err != nil {
			return fmt.Errorf("备份状态翻转: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("备份 %d 不存在", id)
		}
		return nil
	})
}
