// scheduler.go —— 复探周期调度（缺省 5 分钟一轮；与手动轮由 Service.runMu 串行）。
// 周期取值：环境变量 MIBUI_RECONCILE_INTERVAL（Go 时长写法，如 5m / 90s；off 或 0=关闭定期复探，
// 手动端点仍可用）；低于 30s 按 30s（防 SSH 风暴）。
package reconcile

import (
	"context"
	"log"
	"os"
	"strings"
	"time"
)

// EnvInterval 周期配置环境变量名。
const EnvInterval = "MIBUI_RECONCILE_INTERVAL"

const (
	minInterval         = 30 * time.Second
	defaultInitialDelay = 45 * time.Second
	roundTimeout        = 10 * time.Minute
)

// ParseInterval 周期配置解析：空=缺省 5 分钟；off/0=关闭（enabled=false）；非法=缺省并回注记。
func ParseInterval(raw string) (d time.Duration, enabled bool, note string) {
	v := strings.TrimSpace(strings.ToLower(raw))
	switch v {
	case "":
		return DefaultInterval, true, ""
	case "off", "0", "false", "disabled":
		return 0, false, "定期复探已关闭（" + EnvInterval + "=" + raw + "）"
	}
	p, err := time.ParseDuration(v)
	if err != nil || p <= 0 {
		return DefaultInterval, true, "周期配置 " + raw + " 无法解析，按缺省 5m"
	}
	if p < minInterval {
		return minInterval, true, "周期配置 " + raw + " 过短，按下限 30s"
	}
	return p, true, ""
}

// IntervalFromEnv 读环境变量取周期。
func IntervalFromEnv() (time.Duration, bool, string) {
	return ParseInterval(os.Getenv(EnvInterval))
}

// Runner 调度器对服务的最小依赖（Service 满足之；单测注入 fake）。
type Runner interface {
	Run(ctx context.Context, opt RunOptions) (*RunReport, error)
}

// Scheduler 周期触发器（单 goroutine，上一轮没跑完不叠加）。
type Scheduler struct {
	Runner       Runner
	Interval     time.Duration
	InitialDelay time.Duration
	Logf         func(format string, args ...any)
}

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
	return DefaultInterval
}

func (s *Scheduler) initialDelay() time.Duration {
	if s.InitialDelay > 0 {
		return s.InitialDelay
	}
	return defaultInitialDelay
}

// Run 阻塞式调度循环，随 ctx 取消退出。
func (s *Scheduler) Run(ctx context.Context) {
	iv := s.interval()
	s.logf("实例状态复探周期调度已启动（周期 %s，首轮 %s 后）", iv, s.initialDelay())
	timer := time.NewTimer(s.initialDelay())
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			s.logf("实例状态复探周期调度退出")
			return
		case <-timer.C:
		}
		s.RunOnce(ctx)
		timer.Reset(iv)
	}
}

// RunOnce 跑一轮并记账（失败只记日志、不退出调度）。
func (s *Scheduler) RunOnce(ctx context.Context) {
	rctx, cancel := context.WithTimeout(ctx, roundTimeout)
	defer cancel()
	rep, err := s.Runner.Run(rctx, RunOptions{Trigger: TriggerSchedule})
	if err != nil {
		s.logf("实例状态复探一轮失败（调度继续）: %v", err)
		return
	}
	s.logf("实例状态复探一轮完成：实例 %d，不一致 %d，改标 %d，未知 %d，跳过 %d",
		rep.Total, rep.Mismatched, rep.Flipped, rep.Unknown, rep.Skipped)
}
