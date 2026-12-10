// Package repo —— 数据访问层：所有 SQL 只许出现在这里（SPEC 3.2）。
package repo

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	_ "modernc.org/sqlite"
)

// DB 平台主库句柄（SQLite WAL）。写路径经 mu 串行化（全局铁律⑥：单写通道）。
type DB struct {
	*sql.DB
	mu sync.Mutex
}

func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("创建数据目录: %w", err)
	}
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate"
	// _txlock=immediate（G1 压测发现即修）：写事务一律 BEGIN IMMEDIATE 先取写锁——
	// deferred 事务「先读后升级写」在 WAL 下与并发写（如 saveSteps 整单写）相撞时以
	// SQLITE_BUSY 立即失败且 busy_timeout 不生效（SQLite 语义：读事务启动后的写冲突不进 busy handler）。
	// 立即事务让 busy_timeout 正常兜底；与铁律⑥单写通道（mu 串行化）叠加，写路径无双写窗口。
	sdb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开 sqlite: %w", err)
	}
	// 单文件库，单连接写足够；多连接读由 WAL 支持
	sdb.SetMaxOpenConns(4)
	if err := sdb.Ping(); err != nil {
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	return &DB{DB: sdb}, nil
}

// Write 在串行写通道内执行事务。
func (d *DB) Write(fn func(tx *sql.Tx) error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
