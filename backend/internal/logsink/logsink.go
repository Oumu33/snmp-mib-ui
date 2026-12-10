// Package logsink —— 平台自身日志落库通道（task-fix-placeholders 日志 L1 写入面）。
// 设计约束：
//   - 异步有界：Log() 只入 channel，落库由后台 goroutine 批量执行——请求路径零等待；
//     缓冲打满即丢弃并计数（丢弃数经 Dropped() 显形，禁静默膨胀）。
//   - 防递归：落库失败只走 stderr（fmt.Fprintln(os.Stderr)），绝不回灌自身通道；
//     全局 log 包输出不改道（显式调用方仅 HTTP 访问日志与 main 启动/退出日志）。
//   - 保留期：启动时顺手清理 30 天前旧行（DESIGN「平台侧观测历史 ≥30 天」口径）。
package logsink

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"mibui-fusion/backend/internal/repo"
)

// 级别枚举（与 repo 同值；本包只透传，不做词表扩权）。
const (
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelError = "error"
)

const (
	bufSize    = 1024
	flushEvery = 500 * time.Millisecond
)

type entry struct {
	ts      int64
	level   string
	source  string
	message string
	reqID   string
}

// Sink 平台日志写入通道。nil 指针安全：未装配时 Log 为 no-op（测试/最小装配口径）。
type Sink struct {
	db      *repo.DB
	ch      chan entry
	dropped atomic.Int64
	wg      sync.WaitGroup
	cancel  context.CancelFunc
}

// New 启动落库通道（后台 goroutine 批量写入；保留期清理顺手执行）。
func New(db *repo.DB) *Sink {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Sink{db: db, ch: make(chan entry, bufSize), cancel: cancel}
	s.wg.Add(1)
	go s.loop(ctx)
	return s
}

// Log 一条平台日志（异步；缓冲满即丢弃计数）。ts=0 取当前时刻。
func (s *Sink) Log(ts int64, level, source, message, reqID string) {
	if s == nil {
		return
	}
	if ts <= 0 {
		ts = time.Now().UTC().UnixMilli()
	}
	select {
	case s.ch <- entry{ts: ts, level: level, source: source, message: message, reqID: reqID}:
	default:
		s.dropped.Add(1)
	}
}

// Dropped 累计丢弃条数（显形用，禁静默）。
func (s *Sink) Dropped() int64 {
	if s == nil {
		return 0
	}
	return s.dropped.Load()
}

// Close 停止接收并排空缓冲（优雅退出路径调用；超时 2s 强制返回）。
func (s *Sink) Close() {
	if s == nil {
		return
	}
	s.cancel()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

func (s *Sink) loop(ctx context.Context) {
	defer s.wg.Done()
	batch := make([]entry, 0, 64)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := s.writeBatch(batch); err != nil {
			// 防递归红线：只落 stderr，不回灌通道（fmt 直写，不经 log 包钩子）。
			fmt.Fprintf(os.Stderr, "[logsink] 平台日志落库失败（丢 %d 条）: %v\n", len(batch), err)
		}
		batch = batch[:0]
	}
	tick := time.NewTicker(flushEvery)
	defer tick.Stop()
	for {
		select {
		case e := <-s.ch:
			batch = append(batch, e)
			if len(batch) >= 64 {
				flush()
			}
		case <-tick.C:
			flush()
		case <-ctx.Done():
			// 排空残余后退出（Close 语义：尽力而为，超时由外层兜底）。
			for {
				select {
				case e := <-s.ch:
					batch = append(batch, e)
				default:
					flush()
					return
				}
			}
		}
	}
}

func (s *Sink) writeBatch(batch []entry) error {
	elems := make([]repo.PlatformLogIn, 0, len(batch))
	for _, e := range batch {
		elems = append(elems, repo.PlatformLogIn{TS: e.ts, Level: e.level, Source: e.source, Message: e.message, RequestID: e.reqID})
	}
	return s.db.InsertPlatformLogsBatch(elems)
}

// PruneRetention 清理保留期前旧行（≥30 天口径；启动时顺手执行，失败不拦启动）。
func (s *Sink) PruneRetention(now time.Time) {
	if s == nil {
		return
	}
	cutoff := now.UTC().Add(-30 * 24 * time.Hour).UnixMilli()
	if _, err := s.db.Exec(`DELETE FROM platform_logs WHERE ts < ?`, cutoff); err != nil {
		fmt.Fprintf(os.Stderr, "[logsink] 日志保留期清理失败: %v\n", err)
	}
}
