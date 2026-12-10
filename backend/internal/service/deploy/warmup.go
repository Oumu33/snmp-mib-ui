package deploy

// 下单预热（2026-12-10 用户拍板·拉取加速第二层）：execute 部署单创建后，
// 引擎并行把各目标机要用的 docker 镜像按锁定摘要提前拉好（与正式步同一
// pullDigestImage：镜像前缀→摘要核验→回退官方）。正式 image_fetch 步本地
// 命中即零拉取。预热只做 docker pull/inspect，不落配置、不建实例、不改
// 订单状态；失败只留痕（日志＋任务事件），正式步会自己再拉。dry_run 单
// 绝不预热（预检零副作用口径）。

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	"mibui-fusion/backend/internal/model"
)

// warmupSem 预热全局并发闸（与执行主机信号量分开：预热抢带宽但不占执行槽）。
var warmupSem = make(chan struct{}, 2)

// warmupTargets 计划里要预热的镜像清单（docker 通道＋摘要已锁定）。
func warmupTargets(plan *model.OrderTargetPlan) []struct{ Key, Ref, OCI string } {
	var out []struct{ Key, Ref, OCI string }
	for _, key := range plan.ResolvedKeys {
		if ChannelFor(plan, key) != model.DeployModeDocker {
			continue
		}
		pin, ok := plan.Versions[key]
		comp, cok := plan.Components[key]
		if !ok || !cok || pin.ImageDigestOCI == "" || comp.ImageRef == "" {
			continue
		}
		out = append(out, struct{ Key, Ref, OCI string }{key, comp.ImageRef, pin.ImageDigestOCI})
		if key == "nightingale" && plan.NightingaleGroup != nil {
			for _, name := range []string{"mysql", "redis"} {
				img := nightingaleGroupImages[name]
				if img.DigestOCI != "" {
					out = append(out, struct{ Key, Ref, OCI string }{"nightingale/" + name, img.Ref, img.DigestOCI})
				}
			}
		}
	}
	return out
}

// startWarmup Enqueue 时挂载：符合条件的单开一条预热线（不阻塞执行线）。
func (e *Engine) startWarmup(ctx context.Context, o *model.DeployOrder) {
	if o == nil || o.OrderType != model.OrderTypeInstall && o.OrderType != model.OrderTypeUpgrade {
		return
	}
	var plan model.OrderTargetPlan
	if json.Unmarshal(o.Targets, &plan) != nil || plan.ExecMode != model.ExecModeExec {
		return
	}
	targets := warmupTargets(&plan)
	if len(targets) == 0 {
		return
	}
	var steps model.OrderSteps
	if json.Unmarshal(o.Steps, &steps) != nil || len(steps.Hosts) == 0 {
		return
	}
	go e.runWarmup(ctx, o, &plan, &steps, targets)
}

func (e *Engine) runWarmup(ctx context.Context, o *model.DeployOrder, plan *model.OrderTargetPlan,
	steps *model.OrderSteps, targets []struct{ Key, Ref, OCI string }) {
	wctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	open := e.chanOpen
	if open == nil {
		open = e.channelForHost
	}
	var mu sync.Mutex
	warmed, failed := 0, 0
	var wg sync.WaitGroup
	for i := range steps.Hosts {
		hr := &steps.Hosts[i]
		wg.Add(1)
		go func(hr *model.HostRun) {
			defer wg.Done()
			select {
			case warmupSem <- struct{}{}:
				defer func() { <-warmupSem }()
			case <-wctx.Done():
				return
			}
			ch, closeCh, err := open(wctx, hr)
			if err != nil {
				mu.Lock()
				failed += len(targets)
				mu.Unlock()
				log.Printf("[deploy] 订单 %d 主机 %d 预热通道开启失败（不拦单）: %v", o.ID, hr.HostID, err)
				return
			}
			defer closeCh()
			for _, tg := range targets {
				s := &model.OrderStep{Seq: 0, ComponentKey: tg.Key}
				if _, err := e.pullDigestImage(wctx, ch, o, hr, s, tg.Ref, tg.OCI); err != nil {
					mu.Lock()
					failed++
					mu.Unlock()
					log.Printf("[deploy] 订单 %d 主机 %d 预热 %s 失败（不拦单，正式步再拉）: %v", o.ID, hr.HostID, tg.Key, err)
					continue
				}
				mu.Lock()
				warmed++
				mu.Unlock()
			}
		}(hr)
	}
	wg.Wait()
	if warmed+failed > 0 {
		e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
			"kind": "image_warmup", "warmed": warmed, "failed": failed,
			"note": "下单预热：镜像已按锁定摘要预拉到目标机（正式部署步本地命中免拉取）；预热失败不拦单",
		})
		log.Printf("[deploy] 订单 %d 下单预热完成：成功 %d、失败 %d（失败不拦单）", o.ID, warmed, failed)
	}
}
