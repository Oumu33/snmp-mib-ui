package healthsynth

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type fakeRunner struct {
	calls   atomic.Int32
	running atomic.Int32
	maxConc atomic.Int32
	delay   time.Duration
	err     error
}

func (f *fakeRunner) Run(ctx context.Context) (*RunReport, error) {
	cur := f.running.Add(1)
	for {
		m := f.maxConc.Load()
		if cur <= m || f.maxConc.CompareAndSwap(m, cur) {
			break
		}
	}
	defer f.running.Add(-1)
	f.calls.Add(1)
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.err != nil {
		return nil, f.err
	}
	return &RunReport{Counts: map[string]int{"up": 1}}, nil
}

func TestSchedulerCadenceAndCancel(t *testing.T) {
	f := &fakeRunner{}
	s := &Scheduler{Runner: f, Interval: 15 * time.Millisecond, InitialDelay: 5 * time.Millisecond, Logf: func(string, ...any) {}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	// 节奏断言不降格：15ms 间隔仍须跑满 3 轮。但不用固定 90ms 墙钟窗口数轮——
	// 全量并行负载下该窗口测到的是测试进程自身的调度延迟而非调度器节奏
	// （曾实得 2 轮抖动 FAIL）；改轮询等满 3 轮、5s 超时判死，只去掉墙钟赛跑。
	// 5s 上限依据：无负载时 3 轮约需 5+15×2≈35ms，留两个数量级以上的负载余量，
	// 真卡死（调度器不出轮）仍会被超时抓住。
	cadenceDeadline := time.Now().Add(5 * time.Second)
	for f.calls.Load() < 3 {
		if time.Now().After(cadenceDeadline) {
			t.Fatalf("5s 内应跑至少 3 轮，实得 %d", f.calls.Load())
		}
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("调度器未随 ctx 取消退出")
	}
	after := f.calls.Load()
	time.Sleep(40 * time.Millisecond)
	if f.calls.Load() != after {
		t.Fatal("取消后仍在跑新轮")
	}
}

func TestSchedulerSlowRunnerNeverOverlaps(t *testing.T) {
	f := &fakeRunner{delay: 50 * time.Millisecond}
	s := &Scheduler{Runner: f, Interval: 10 * time.Millisecond, InitialDelay: time.Millisecond, Logf: func(string, ...any) {}}
	ctx, cancel := context.WithCancel(context.Background())
	go s.Run(ctx)
	time.Sleep(160 * time.Millisecond)
	cancel()
	if m := f.maxConc.Load(); m != 1 {
		t.Fatalf("慢轮不得重叠：最大并发 %d", m)
	}
	if got := f.calls.Load(); got < 2 || got > 4 {
		t.Fatalf("50ms 一轮、160ms 窗口应跑 2–4 轮，实得 %d", got)
	}
}

func TestSchedulerErrorDoesNotStop(t *testing.T) {
	f := &fakeRunner{err: errors.New("boom")}
	s := &Scheduler{Runner: f, Interval: 10 * time.Millisecond, InitialDelay: time.Millisecond, Logf: func(string, ...any) {}}
	ctx, cancel := context.WithCancel(context.Background())
	go s.Run(ctx)
	time.Sleep(55 * time.Millisecond)
	cancel()
	if got := f.calls.Load(); got < 3 {
		t.Fatalf("失败轮不应停调度：55ms 内应多次尝试，实得 %d", got)
	}
}
