// Package repo —— 平台备份保留策略与元数据键清理（件7 平台自身备份）：
// 按类型列备份行（保留策略只删 scheduled/pre_action 超额旧份）、删备份行、删 seed_meta 键
// （备份触发原因键 backup_reason:<id> 随行清理；撤销恢复武装时清 pending_restore）。
// 文件删除/保留判定归 service/backupsvc（SPEC 3.2 SQL 单层）。
package repo

import (
	"database/sql"
	"fmt"
)

// ListBackupRowsByKind 指定类型备份行（新在前：created_at DESC, id DESC）。
func (d *DB) ListBackupRowsByKind(kind string) ([]PlatformBackup, error) {
	rows, err := d.Query(`SELECT id,kind,file_path,size_bytes,sha256,includes,status,created_by,created_at
	    FROM platform_backups WHERE kind=? ORDER BY created_at DESC, id DESC`, kind)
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

// DeleteBackupRow 删备份行（保留策略清理；文件须已由调用方先删）。不存在返回错误。
func (d *DB) DeleteBackupRow(id int64) error {
	return d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM platform_backups WHERE id=?`, id)
		if err != nil {
			return fmt.Errorf("备份行删除: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("备份 %d 不存在", id)
		}
		return nil
	})
}

// DeleteMetaKey 删 seed_meta 键（键不存在不报错）。
func (d *DB) DeleteMetaKey(key string) error {
	return d.Write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM seed_meta WHERE key=?`, key)
		return err
	})
}
