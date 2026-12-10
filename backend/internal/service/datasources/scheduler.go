package datasources

// scheduler.go —— 数据源同步+探活周期调度（缺省 2 分钟一轮）。
// 环境变量 MIBUI_DATASOURCE_INTERVAL（Go 时长；off/0=关闭），下限 30s。

import (
	"context"
	"log"
	"os"
	"strings"
	"time"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/repo"
)

const EnvInterval = "MIBUI_DATASOURCE_INTERVAL"

const defaultInterval = 2 * time.Minute

func intervalFromEnv() (time.Duration, bool) {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(EnvInterval)))
	switch v {
	case "":
		return defaultInterval, true
	case "off", "0", "false", "disabled":
		return 0, false
	}
	p, err := time.ParseDuration(v)
	if err != nil || p <= 0 {
		return defaultInterval, true
	}
	if p < 30*time.Second {
		p = 30 * time.Second
	}
	return p, true
}

// Scheduler 单 goroutine 周期触发（上一轮没跑完不叠加）。
type Scheduler struct {
	DB *repo.DB
	// MK ：数据源带凭据探活的解密通道（nil=探活不带凭据、注记如实）。
	MK *masterkey.Manager
}

func (s *Scheduler) Run(ctx context.Context) {
	interval, enabled := intervalFromEnv()
	if !enabled {
		log.Printf("datasources: 周期同步+探活已关闭（%s=off）", EnvInterval)
		return
	}
	run := func() {
		rctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		if err := ProbeAll(rctx, s.DB, s.MK, time.Now().UnixMilli()); err != nil {
			log.Printf("datasources: 同步+探活一轮失败：%v", err)
		}
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(20 * time.Second):
	}
	run()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}
