// Package migrate —— 编号 SQL 迁移执行器（SPEC 3.4：只进不改，schema_migrations 记账）。
package migrate

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Run 执行 dir 下所有未应用的 NN_name.sql；可重复执行不报错。
func Run(db *sql.DB, dir string) (applied []int, err error) {
	if _, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("迁移目录不存在 %s: %w", dir, err)
	}
	if err := db.Ping(); err != nil {
		return nil, err
	}
	entries, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		return nil, err
	}
	sort.Strings(entries)

	for _, p := range entries {
		base := filepath.Base(p)
		var version int
		if _, err := fmt.Sscanf(base, "%d", &version); err != nil {
			return nil, fmt.Errorf("迁移文件名须以编号开头: %s", base)
		}
		var done int
		err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'`).Scan(&done)
		if err != nil {
			return nil, err
		}
		if done == 0 {
			// 首次：直接建迁移账本（0001 迁移自身也包含该表，用 IF NOT EXISTS 双保险）
			if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
				return nil, err
			}
		}
		var already int
		if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version=?`, version).Scan(&already); err != nil {
			return nil, err
		}
		if already > 0 {
			continue
		}
		sqlBytes, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("读取迁移 %s: %w", base, err)
		}
		tx, err := db.Begin()
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(string(sqlBytes)); err != nil {
			_ = tx.Rollback()
			return nil, fmt.Errorf("执行迁移 %s: %w", base, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES(?,?)`, version, time.Now().UTC().UnixMilli()); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		applied = append(applied, version)
	}
	return applied, nil
}

// Current 返回已应用的最大迁移版本（空库返回 0）。
func Current(db *sql.DB) (int, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'`).Scan(&n)
	if err != nil || n == 0 {
		return 0, err
	}
	var v sql.NullInt64
	err = db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&v)
	if err != nil {
		return 0, err
	}
	return int(v.Int64), nil
}
