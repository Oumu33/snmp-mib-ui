package healthsynth

// 周期调度（SPEC 7.1「状态一律由本引擎按周期批量计算」的触发面）：此前引擎只有
// POST /api/health/synthesis/run 手动触发，无人点就没有新一轮观测落库，图上状态
// 永远停在上一次手动轮——本文件补上周期触发，手动端点保留作即时补跑。
//
// 口径：
//   - 周期缺省 60s：阈值是周期制（连续 ≥3 周期异常判红），最快采集档为 60s，
//     合成周期取 60s 使最快档对象每周期恰好评估一次；更慢档（120/300s）对象
//     一轮内重复评估为幂等重算，无副作用。
//   - 单 goroutine 顺序执行：上一轮没跑完，ticker 的后续拍自动丢弃，永不重叠；
//     与手动轮的并发由 Engine.runMu 串行化。
//   - 每轮超时 120s（与手动端点同口径）；失败只记日志、不退出调度——VM 不可达
//     等情形引擎自身会落「全图置灰」轮次，调度器宕了反而连置灰都没有。

import (
	"context"
	"log"
	"time"
)

// Runner 是调度器对引擎的最小依赖（Engine 满足之；单测注入 fake）。
type Runner interface {
	Run(ctx context.Context) (*RunReport, error)
}

// Scheduler 周期触发器。Interval<=0 取缺省 60s；InitialDelay<=0 取 10s
// （避开启动瞬间与种子/迁移抢资源，又不让重启后状态长时间停在旧轮）。
type Scheduler struct {
	Runner       Runner
	Interval     time.Duration
	InitialDelay time.Duration
	Logf         func(format string, args ...any) // 缺省 log.Printf
}

const (
	defaultSynthInterval     = 60 * time.Second
	defaultSynthInitialDelay = 10 * time.Second
	synthRoundTimeout        = 120 * time.Second
)

func (s *Scheduler) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

func (s *Scheduler) interval() time.Duration {
	if s.Interval > 0 {
		return s.Interval
	}
	return defaultSynthInterval
}

func (s *Scheduler) initialDelay() time.Duration {
	if s.InitialDelay > 0 {
		return s.InitialDelay
	}
	return defaultSynthInitialDelay
}

// Run 阻塞式调度循环，随 ctx 取消退出（main 在优雅退出时 cancel）。
func (s *Scheduler) Run(ctx context.Context) {
	interval := s.interval()
	s.logf("健康合成周期调度已启动（周期 %s，首轮 %s 后）", interval, s.initialDelay())
	timer := time.NewTimer(s.initialDelay())
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			s.logf("健康合成周期调度退出")
			return
		case <-timer.C:
		}
		s.runOnce(ctx)
		timer.Reset(interval)
	}
}

// runOnce 跑一轮并记账：节点数/各状态计数/VM 可达性进日志，失败如实记因。
func (s *Scheduler) runOnce(ctx context.Context) {
	rctx, cancel := context.WithTimeout(ctx, synthRoundTimeout)
	defer cancel()
	rep, err := s.Runner.Run(rctx)
	if err != nil {
		s.logf("健康合成一轮失败（调度继续）: %v", err)
		return
	}
	s.logf("健康合成一轮完成：节点 %d，计数 %v，VM 可达=%v，全灰=%v",
		len(rep.Nodes), rep.Counts, rep.VMReachable, rep.GreyAll)
}
