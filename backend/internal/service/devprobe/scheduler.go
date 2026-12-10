package devprobe

import (
	"context"
	"log"
	"time"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/repo"
)

// Scheduler 设备周期探活调度（H15）：每 Tick 扫一遍设备，按各自周期到期才探
// （设备 collect_interval_sec 优先、缺省全局 DefaultInterval），单轮串行、
// 单台超时由探法自身封顶（SNMP 2s×2 / ICMP 2s），200 台基线内一轮可控。
type Scheduler struct {
	DB              *repo.DB
	MK              *masterkey.Manager
	DefaultInterval time.Duration // 缺省 300s
	Tick            time.Duration // 缺省 30s
	InitialDelay    time.Duration // 缺省 20s（与健康合成 10s、凭据巡检 45s 错峰）
	Logf            func(format string, args ...any)
	// EchoFunc 透传给 Prober（测试注入用；缺省真实 ICMPEcho）。
	EchoFunc func(ip string, timeout time.Duration) (bool, error)
}

const (
	defaultProbeInterval     = 300 * time.Second
	defaultProbeTick         = 30 * time.Second
	defaultProbeInitialDelay = 20 * time.Second
	probeRoundTimeout        = 10 * time.Minute
)

func (s *Scheduler) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

func (s *Scheduler) prober() *Prober {
	return &Prober{DB: s.DB, MK: s.MK, EchoFunc: s.EchoFunc}
}

// Run 周期主循环（ctx 取消即退出）。
func (s *Scheduler) Run(ctx context.Context) {
	interval := s.DefaultInterval
	if interval <= 0 {
		interval = defaultProbeInterval
	}
	tick := s.Tick
	if tick <= 0 {
		tick = defaultProbeTick
	}
	delay := s.InitialDelay
	if delay <= 0 {
		delay = defaultProbeInitialDelay
	}
	s.logf("设备周期探活已启动（缺省周期 %s，扫描节拍 %s，首轮延迟 %s）", interval, tick, delay)
	t := time.NewTimer(delay)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		roundCtx, cancel := context.WithTimeout(ctx, probeRoundTimeout)
		probed := s.RunOnce(roundCtx)
		cancel()
		if probed > 0 {
			s.logf("设备探活一轮完成：本轮探 %d 台", probed)
		}
		t.Reset(tick)
	}
}

// RunOnce 扫描并探活所有到期设备，返回本轮探活台数。
func (s *Scheduler) RunOnce(ctx context.Context) int {
	devs, err := s.DB.ListDevicesFull()
	if err != nil {
		s.logf("设备探活：设备列表读取失败: %v", err)
		return 0
	}
	states, err := s.DB.ListDeviceProbeStates()
	if err != nil {
		s.logf("设备探活：探活状态读取失败: %v", err)
		return 0
	}
	def := s.DefaultInterval
	if def <= 0 {
		def = defaultProbeInterval
	}
	now := time.Now()
	probed := 0
	pb := s.prober()
	for i := range devs {
		if ctx.Err() != nil {
			break
		}
		dev := devs[i]
		interval := def
		if dev.CollectIntervalSec != nil && *dev.CollectIntervalSec > 0 {
			interval = time.Duration(*dev.CollectIntervalSec) * time.Second
		}
		if st, ok := states[dev.ID]; ok && now.Sub(time.UnixMilli(st.LastProbeAt)) < interval {
			continue // 未到期
		}
		if _, err := pb.ProbeOne(dev); err != nil {
			s.logf("设备探活：设备 %d 探活落库失败: %v", dev.ID, err)
			continue
		}
		probed++
	}
	return probed
}
