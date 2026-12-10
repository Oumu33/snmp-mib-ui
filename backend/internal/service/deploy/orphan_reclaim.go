// orphan_reclaim.go —— 失败单孤儿容器回收（ZV392 包件三缺口3，2026-11-27）。
//
// 缺陷形态：docker 安装单判败（compose up 成功后健康步判败等）后容器留场，实例行只在成功
// 收口回写 → DB 无 instance 行；卸载单建单闸要求在册实例、版本回滚跳过 docker 项——孤儿
// 容器三面够不着（host-b 实证：mibui-victoria-metrics:8428 孤儿＋DB 无 instance 行）。
//
// 收口设计（按订单标签回收本单容器）：
//   1. 生成面：generateComposeFile 给服务打标签 mibui.order_id / mibui.component /
//      mibui.plan_hash——本单创建的容器逐台逐件可按标签定位（标签前时代的存量孤儿不在此链
//      覆盖内，如实登记不冒充）。
//   2. 回滚链：整单回滚解析对「失败台 × docker 项」出 RollbackActionReclaim 清理项
//      （Action=reclaim，非版本回滚语义、不冒充）；全败 docker 安装单不再被「无需整单回滚」
//      一刀拦死（回收项构成可执行内容）。
//   3. 执行面：回滚单步骤骨架对回收项挂 orphan_reclaim 段——docker ps -a 按标签列本单容器
//      （含停止态）→ docker rm -f 逐个回收；容器不在场=如实注记（不冒充清理动作）；无标签
//      容器=零动作注记（存量孤儿如实显形）。
//
// 纪律：只按「本单」标签回收（mibui.order_id=原失败单号），不碰他单容器——按订单标签回收
// 本单容器是边界，不是全场清扫；回收失败如实判败（现场保留，不掩盖）。
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// reclaimLabels 容器标签定版（compose 生成与回收查询共用常量，禁两处分叉）。
const (
	reclaimLabelOrderID = "mibui.order_id"
	reclaimLabelComp    = "mibui.component"
	reclaimLabelPlan    = "mibui.plan_hash"
)

// stepReclaimOrphans orphan_reclaim 段执行器：按订单标签回收本单容器（单项=一台主机一个组件）。
func (e *Engine) stepReclaimOrphans(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, hr *model.HostRun, s *model.OrderStep) (json.RawMessage, error) {
	// 回收目标单号：逐项登记优先（RollbackReclaimPin），缺省=本回滚单指向的原单
	//（未登记项挂在 RollbackOfOrder 上兜底——建单闸保证 RollbackOfOrder 必填）。
	reclaimOf := plan.RollbackOfOrder
	for _, rc := range plan.RollbackReclaims {
		if rc.HostID == hr.HostID && rc.ComponentKey == s.ComponentKey && rc.ReclaimOrderID > 0 {
			reclaimOf = rc.ReclaimOrderID
			break
	}
	}
	if reclaimOf <= 0 {
		return nil, fmt.Errorf("orphan_reclaim 无回收目标单号（RollbackReclaims 未登记且 RollbackOfOrder=0）——不盲扫")
	}
	// 列本单×本组件容器（含停止态；label 双键=订单+组件，不误伤他单/他组件）
	r, err := ch.Run(ctx, fmt.Sprintf(`/usr/bin/docker ps -a --filter "label=%s=%d" --filter "label=%s=%s" --format '{{.ID}} {{.Names}} {{.State}}'`,
		reclaimLabelOrderID, reclaimOf, reclaimLabelComp, s.ComponentKey), sshx.RunOpts{Timeout: 30 * time.Second})
	if err != nil && (r == nil || sshx.KindOf(err) != sshx.ErrKindExit) {
		return nil, fmt.Errorf("容器清单读取失败: %w", err)
	}
	if r != nil && r.ExitCode != 0 {
		return mustJSONRaw(map[string]string{"reclaim_order_id": fmt.Sprintf("%d", reclaimOf),
			"stderr": firstLineOf(r.Stderr)}),
			fmt.Errorf("docker ps（按订单标签）非零退出 %d: %s", r.ExitCode, firstLineOf(r.Stderr))
	}
	type reclaimedRec struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		State string `json:"state"`
	}
	containers := []reclaimedRec{}
	removed := 0
	failed := []string{}
	if r != nil {
		for _, ln := range strings.Split(r.Stdout, "\n") {
			ln = strings.TrimSpace(ln)
			if ln == "" {
				continue
			}
			fields := strings.Fields(ln)
			if len(fields) < 3 {
				continue
			}
			id, name, state := fields[0], fields[1], fields[2]
			containers = append(containers, reclaimedRec{ID: id, Name: name, State: state})
			rr, rerr := ch.Run(ctx, "/usr/bin/docker rm -f "+sshx.ShellQuote(id), sshx.RunOpts{Timeout: 60 * time.Second})
			if (rerr != nil && (rr == nil || sshx.KindOf(rerr) != sshx.ErrKindExit)) || (rr != nil && rr.ExitCode != 0) {
				detail := ""
				if rr != nil {
					detail = firstLineOf(rr.Stderr)
				}
				failed = append(failed, fmt.Sprintf("%s(%s): %s", name, id, detail))
				continue
			}
			removed++
		}
	}
	receipt := map[string]any{
		"reclaim_order_id": reclaimOf,
		"component":        s.ComponentKey,
		"containers":       containers,
		"removed":          removed,
		"note": "orphan_reclaim：按订单标签回收本单容器（mibui.order_id=" + fmt.Sprintf("%d", reclaimOf) +
			"；只回收本单标签容器，不碰他单；容器不在场=零动作如实注记）",
	}
	if len(failed) > 0 {
		receipt["failed"] = failed
		return mustJSONRaw(receipt), fmt.Errorf("容器回收未竟（%d/%d 失败：%s）——现场保留，不掩盖",
			len(failed), len(containers), strings.Join(failed, "；"))
	}
	if removed == 0 {
		if len(containers) == 0 {
			receipt["note"] = receipt["note"].(string) + "；本单标签容器不在场（本单未创建或已被清理/标签前时代存量孤儿如实显形）"
		}
	}
	return mustJSONRaw(receipt), nil
}
