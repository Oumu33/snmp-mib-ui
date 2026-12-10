// cluster_auto_verdict.go ——  集群部署后自动终判落标。
// 触发：组部署批次全部成员订单终态成功（status=dispatched 且从未落终判）→
// 自动跑一次终判；整群回滚批次退役单全部终态成功（status=rolled_back）→
// 改跑回滚验空检查（runClusterRollbackCheck：判净空不判健康，合并落账
// 不覆盖部署终判——2026-12-09 组 27 误判实锤后分工）。终判执行体与手动
// 端点共用 runClusterVerdict（判据逐字不动）。
// 幂等：批次键（deploy:<订单集>|rollback:<退役单集>）落组行 auto_verdict_key，
// 同批只触发一次；新部署/新回滚产生新批次键才再触发。
// 时机口径：20s 一轮扫描（进程内单工）——订单终态后最迟一轮内触发，天然留出
// 数据面就绪窗；首次终判如实落绿/非绿，不重试到绿。
// 失败显形：终判未跑成（spec 不可解析/落账失败等）→ 原因落组行
// auto_verdict_error + 事件，组保持未评估，不许静默吞、不许伪装结果态。
package api

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// StartClusterAutoVerdictWorker 自动终判扫描（20s 一轮；与联动时序机同形态）。
func (s *Server) StartClusterAutoVerdictWorker(ctx context.Context) {
	go func() {
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.scanClusterAutoVerdict(ctx)
			}
		}
	}()
}

func autoVerdictBatchKey(kind string, ids []int64) string {
	cp := append([]int64(nil), ids...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	parts := make([]string, len(cp))
	for i, id := range cp {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return kind + ":" + strings.Join(parts, ",")
}

func (s *Server) scanClusterAutoVerdict(ctx context.Context) {
	groups, err := s.DB.ListClusterDeployGroups(0)
	if err != nil {
		return
	}
	for i := range groups {
		s.maybeAutoVerdict(ctx, &groups[i])
	}
}

func (s *Server) maybeAutoVerdict(ctx context.Context, g *model.ClusterDeployGroup) {
	var kind, trigger string
	var ids []int64
	switch {
	case g.Status == model.ClusterGroupDispatched && len(g.OrderIDs) > 0:
		kind, trigger, ids = "deploy", "auto_deploy", g.OrderIDs
	case g.Status == model.ClusterGroupRolledBack && len(g.RollbackOrderIDs) > 0:
		kind, trigger, ids = "rollback", "auto_rollback", g.RollbackOrderIDs
	default:
		return
	}
	key := autoVerdictBatchKey(kind, ids)
	if kind == "rollback" {
		// 回滚批次走验空检查（判净空、不判健康），批次键升版 rollback2：
		// 存量组在旧口径下已落过键，升版后按新口径重跑一次（合并落账＋
		// 误判 verdict 据事件恢复），之后同批不再触发。
		key = "rollback2:" + strings.TrimPrefix(key, "rollback:")
	}
	if g.AutoVerdictKey == key {
		return
	}
	// 批次全单终态成功才触发；任一未终态/非成功 → 本轮跳过（不落键）。
	for _, oid := range ids {
		o, err := s.DB.GetOrder(oid)
		if err != nil || o == nil || o.Status != model.OrderSucceeded {
			return
		}
	}
	actor := repo.AuditActor{Name: "system:auto-verdict"}
	su := &model.UserAuth{User: model.User{Username: "system:auto-verdict"}}
	now := time.Now().UTC().UnixMilli()
	if kind == "rollback" {
		if verr := s.runClusterRollbackCheck(ctx, g, trigger); verr != nil {
			msg := verr.Error()
			if len(msg) > 300 {
				msg = msg[:300]
			}
			_ = s.DB.SaveClusterAutoVerdictMark(g.ID, key, now, msg, actor)
			s.emitClusterGroupEvent(g.ID, "cluster_group_auto_verdict_failed", "warn",
				fmt.Sprintf("集群部署组 %d 回滚验空未跑成（批次 %s）", g.ID, kind), msg)
			return
		}
		_ = s.DB.SaveClusterAutoVerdictMark(g.ID, key, now, "", actor)
		return
	}
	if _, verr := s.runClusterVerdict(ctx, g, su, trigger); verr != nil {
		msg := verr.Error()
		if len(msg) > 300 {
			msg = msg[:300]
		}
		_ = s.DB.SaveClusterAutoVerdictMark(g.ID, key, now, msg, actor)
		s.emitClusterGroupEvent(g.ID, "cluster_group_auto_verdict_failed", "warn",
			fmt.Sprintf("集群部署组 %d 自动终判未跑成（批次 %s）", g.ID, kind), msg)
		return
	}
	_ = s.DB.SaveClusterAutoVerdictMark(g.ID, key, now, "", actor)
}
