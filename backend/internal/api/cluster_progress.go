package api

// cluster_progress.go —— 组内订单步骤进度聚合（集群页实时进度条数据面）。
// 口径与订单详情页一致：steps 按 hosts[].steps[] 展平计数，succeeded/skipped
// 计完成，failed 记第一个失败步的展平序号。现算不落库，列表接口逐组透出。

import (
	"encoding/json"

	"mibui-fusion/backend/internal/model"
)

// countOrderSteps 订单 steps 展平计数（与订单详情页同口径）：
// succeeded/skipped 计完成，failed 记第一个失败步的展平序号（无失败 -1）。
func countOrderSteps(o *model.DeployOrder) (total, done, failedStep int) {
	failedStep = -1
	var steps model.OrderSteps
	if json.Unmarshal(o.Steps, &steps) != nil {
		return 0, 0, -1
	}
	idx := 0
	for _, h := range steps.Hosts {
		for _, st := range h.Steps {
			total++
			switch st.Status {
			case model.OrderSucceeded, "skipped":
				done++
			case model.OrderFailed:
				if failedStep < 0 {
					failedStep = idx
				}
			}
			idx++
		}
	}
	return total, done, failedStep
}

// clusterOrderProgress 单订单进度：steps 解不出（旧单/未跑）按 0 步处理，
// 状态以订单行为准，不猜。
func (s *Server) clusterOrderProgress(orderID int64, kind string) model.ClusterOrderProgress {
	op := model.ClusterOrderProgress{OrderID: orderID, Kind: kind, FailedStep: -1}
	o, err := s.DB.GetOrder(orderID)
	if err != nil || o == nil {
		op.Status = "unknown"
		return op
	}
	op.Status = o.Status
	op.StepsTotal, op.StepsDone, op.FailedStep = countOrderSteps(o)
	return op
}

// enrichOrderSummary 给摘要列表的订单挂进度＋目标摘要（全量行回读现算；
// 只透出小字段，保住摘要投影的载荷口径）。
func (s *Server) enrichOrderSummary(o *model.DeployOrder) {
	full, err := s.DB.GetOrder(o.ID)
	if err != nil || full == nil {
		return
	}
	total, done, failed := countOrderSteps(full)
	o.Progress = &model.OrderProgress{StepsTotal: total, StepsDone: done, FailedStep: failed}
	var plan model.OrderTargetPlan
	if json.Unmarshal(full.Targets, &plan) == nil {
		ts := &model.OrderTargetSummary{ComponentKeys: plan.ResolvedKeys}
		if len(ts.ComponentKeys) == 0 {
			ts.ComponentKeys = plan.ComponentKeys
		}
		for _, hid := range plan.HostIDs {
			if h, herr := s.DB.GetHost(hid); herr == nil && h != nil {
				ts.HostNames = append(ts.HostNames, h.Name)
			}
		}
		o.TargetSummary = ts
	}
}

// clusterGroupProgress 组级聚合：部署单＋回滚单＋升级单逐单分段。
// Active=任一单在途（draft/queued/running）；State 落定口径：
// 已回滚组优先 rolled_back，其次任一单失败/部分失败=failed，全成=succeeded。
func (s *Server) clusterGroupProgress(g *model.ClusterDeployGroup) *model.ClusterGroupProgress {
	p := &model.ClusterGroupProgress{Orders: []model.ClusterOrderProgress{}}
	add := func(ids []int64, kind string) {
		for _, oid := range ids {
			op := s.clusterOrderProgress(oid, kind)
			p.Orders = append(p.Orders, op)
			p.StepsTotal += op.StepsTotal
			p.StepsDone += op.StepsDone
			switch op.Status {
			case model.OrderDraft, model.OrderQueued, model.OrderRunning:
				p.Active = true
			}
		}
	}
	add(g.OrderIDs, "install")
	add(g.RollbackOrderIDs, "retire")
	var up struct {
		OrderIDs []int64 `json:"order_ids"`
	}
	if len(g.UpgradeState) > 0 {
		_ = json.Unmarshal(g.UpgradeState, &up)
		add(up.OrderIDs, "upgrade")
	}
	switch {
	case p.Active:
		p.State = "in_flight"
	case g.Status == model.ClusterGroupRolledBack:
		p.State = "rolled_back"
	default:
		failed, succeeded := false, len(p.Orders) > 0
		for _, op := range p.Orders {
			switch op.Status {
			case model.OrderSucceeded, model.OrderRolledBack:
			case model.OrderFailed, model.OrderPartialFail:
				failed = true
				succeeded = false
			default:
				succeeded = false
			}
		}
		switch {
		case failed:
			p.State = "failed"
		case succeeded:
			p.State = "succeeded"
		default:
			p.State = "other"
		}
	}
	return p
}

// attachClusterProgress 给组行挂进度（列表/详情共用）。
func (s *Server) attachClusterProgress(g *model.ClusterDeployGroup) {
	g.Progress = s.clusterGroupProgress(g)
}
