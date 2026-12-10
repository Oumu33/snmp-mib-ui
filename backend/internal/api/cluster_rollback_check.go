package api

// cluster_rollback_check.go —— 整群回滚后的「验停验空」检查（回滚批次终判）。
//
// 背景（2026-12-09 组 27 实锤）：自动终判的回滚批次曾复用部署终判判据
// （quorum/分片/副本/vmauth 真写查）跑 runClusterVerdict——组已拆空，探针
// 必然全灭，判「未过」且 SaveClusterGroupVerdict 覆盖了部署终判原记录
// （13:03 通过 → 13:07 未过），与校验实测对不上。回滚批次的正确判据是
// 验停验空：退役单全成＋组内实例无残留运行。本检查只把 rollback_check
// 合并进 verdict JSON，永不覆盖部署终判本体、永不动组 status。
//
// 存量误判组自愈：既有 verdict 的 trigger=auto_rollback（误判产物）时，
// 据该组更早的终判事件恢复部署终判的结论与时点（条件明细留事件里），
// 再合并本次验空结论。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// clusterComponentKeys 集群构成组件键（验空扫描面）。
var clusterComponentKeys = map[string]bool{
	"vminsert": true, "vmselect": true, "vmstorage": true,
	"vmauth": true, "victoria-metrics": true,
}

// evaluateRollbackCleanliness 验空事实面：退役单全成（调用方已核）＋组节点
// 主机上无本组集群实例残留运行。残留判定：组件属集群构成、状态 running，
// 且（隔离基>0 时 unit/container 名带 -g<基> 后缀；=0 时实例建于组存续期）。
func (s *Server) evaluateRollbackCleanliness(g *model.ClusterDeployGroup) (bool, string) {
	spec, err := model.ClusterSpecOf(strPtr(g.SpecSnapshot))
	if err != nil || spec == nil {
		return false, "组档位快照不可解析，验空无据"
	}
	var residue []string
	seenHost := map[int64]bool{}
	for _, n := range spec.Nodes {
		if seenHost[n.HostID] {
			continue
		}
		seenHost[n.HostID] = true
		insts, ierr := s.DB.ListInstancesOfHost(n.HostID)
		if ierr != nil {
			return false, fmt.Sprintf("主机 %d 实例回读失败: %v", n.HostID, ierr)
		}
		for _, in := range insts {
			if !clusterComponentKeys[in.ComponentKey] || in.Status != model.InstanceRunning {
				continue
			}
			if g.IsolationBase > 0 {
				slug := fmt.Sprintf("-g%d", g.IsolationBase)
				if !strings.Contains(in.UnitName, slug) && !strings.Contains(in.ContainerName, slug) {
					continue
				}
			} else if in.CreatedAt < g.CreatedAt {
				continue // 存量口径：组建成前就有的实例不算本组残留
			}
			residue = append(residue, fmt.Sprintf("%s@主机%d(实例%d)", in.ComponentKey, n.HostID, in.ID))
		}
	}
	if len(residue) > 0 {
		return false, "仍有集群实例在运行：" + strings.Join(residue, "、")
	}
	return true, "退役单全成，组节点主机上无本组集群实例残留运行"
}

// runClusterRollbackCheck 执行验空并合并落账（自动回滚批次专用；与
// runClusterVerdict 分工：部署终判判健康、回滚检查判净空，互不覆盖）。
func (s *Server) runClusterRollbackCheck(ctx context.Context, g *model.ClusterDeployGroup, trigger string) error {
	// 触发前提复核：退役单须全成，否则不落结论（保持未评估）。
	for _, oid := range g.RollbackOrderIDs {
		o, err := s.DB.GetOrder(oid)
		if err != nil || o == nil || o.Status != model.OrderSucceeded {
			return fmt.Errorf("退役单 %d 未终态成功，验空不落结论", oid)
		}
	}
	clean, detail := s.evaluateRollbackCleanliness(g)
	check := &model.ClusterRollbackCheck{
		Overall:     "not_clean",
		Detail:      detail,
		EvaluatedAt: time.Now().UTC().UnixMilli(),
		Trigger:     trigger,
	}
	if clean {
		check.Overall = "clean"
	}

	// 合并进既有 verdict：部署终判本体原样保留；误判产物先据事件恢复。
	var verdict model.ClusterVerdict
	restored := false
	if len(g.Verdict) > 0 {
		_ = json.Unmarshal(g.Verdict, &verdict)
	}
	if verdict.Trigger == "auto_rollback" {
		if ev, err := s.DB.LatestGroupVerdictEventBefore(g.ID, verdict.EvaluatedAt); err == nil && ev != nil {
			overall := ""
			switch {
			case strings.Contains(ev.Title, "终判：整组可用"):
				overall = "green"
			case strings.Contains(ev.Title, "终判：不涂绿"):
				overall = "nongreen"
			}
			if overall != "" {
				verdict = model.ClusterVerdict{
					Overall:     overall,
					EvaluatedAt: ev.CreatedAt,
					Trigger:     "auto_deploy",
					Note:        fmt.Sprintf("部署终判原记录曾被回滚批次误判覆盖，本条据终判事件 #%d 恢复结论与时点（条件明细见该事件）", ev.ID),
				}
				restored = true
			}
		}
		if !restored {
			// 无更早终判事件可据：误判产物整条作废，只留验空结论。
			verdict = model.ClusterVerdict{
				Note: "原 verdict 为回滚批次误判产物（部署判据误用），已作废；本组以验空结论为准",
			}
		}
	}
	verdict.RollbackCheck = check
	vb, err := json.Marshal(verdict)
	if err != nil {
		return err
	}
	actor := repo.AuditActor{Name: "system:auto-verdict"}
	if err := s.DB.SaveClusterGroupVerdictJSON(g.ID, vb, actor); err != nil {
		return err
	}
	sev := "info"
	result := "验停验空通过"
	if !clean {
		sev = "warn"
		result = "验空未净"
	}
	s.emitClusterGroupEvent(g.ID, "cluster_group_rollback_check", sev,
		fmt.Sprintf("集群部署组 %d 回滚验空：%s", g.ID, result), detail)
	return nil
}
