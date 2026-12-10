// group.go —— 分组下发建单（缺口① C 案，2026-12-05）：配对版本（exporter snmp.yml
// + vmagent 抓取配置 + remote-write.flags）合成一张订单——全部分片落地后才做
// 联合终判，消除「新模块配对版本互为前置、两单各 61 秒窗死锁」（订单 550/554/
// 555/560/562 实证）。成员前置与单发逐字一致：逐个走 buildMemberPlan（同一条
// 闸/校验链，禁第二套）；分组只多三条组级约束：一期同主机、≤3 版本、target 与
// 落盘路径不重复。执行归引擎 group 路径（deploy/dispatch_exec.go）。
package dispatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// GroupMemberRequest 分组成员入参：版本 + 该版本自己的闸参数（与单发同形）。
type GroupMemberRequest struct {
	VersionID int64 `json:"version_id"`
	DispatchRequest
}

// GroupPlanRequest 分组下发入参。
type GroupPlanRequest struct {
	ExecMode string               `json:"exec_mode"`
	Members  []GroupMemberRequest `json:"members"`
}

// GroupPlan 分组建单：逐成员全闸全校验 → 组级约束 → 合成组计划 → 一单落库
// （建单+全部成员 dispatched 同事务，FT-3 口径）。
func (s *Service) GroupPlan(runCtx context.Context, req *GroupPlanRequest, actor repo.AuditActor) (int64, bool, *DispatchCheckReport, error) {
	report := &DispatchCheckReport{Checks: []CheckResult{}}
	if req == nil || len(req.Members) < 2 || len(req.Members) > 3 {
		return 0, false, report, &GateError{Code: "group_size", HTTP: 422,
			Message: "分组下发成员数须为 2–3（一期约束：配对/三件套同单，见缺口① C 案）"}
	}
	// 形状预检（全员先行——一组里任一成员形状非法整组拒绝，不许先跑一半成员的
	// 全闸校验再发现第二个成员根本不合格）。
	seenVer := map[int64]bool{}
	for _, m := range req.Members {
		if m.VersionID <= 0 || seenVer[m.VersionID] {
			return 0, false, report, &GateError{Code: "group_member_dup", HTTP: 422,
				Message: fmt.Sprintf("分组成员版本 %d 非法或重复", m.VersionID)}
		}
		seenVer[m.VersionID] = true
		if len(m.ExtraSlices) > 0 {
			return 0, false, report, &GateError{Code: "group_extra_slices", HTTP: 422,
				Message: "分组下发不许带扩展分片（组内每成员恰一分片——灰度滚动与联合终判分开走）"}
		}
	}
	mbs := make([]*memberBuild, 0, len(req.Members))
	for _, m := range req.Members {
		mreq := m.DispatchRequest
		mreq.ExecMode = req.ExecMode
		mb, err := s.buildMemberPlan(runCtx, m.VersionID, &mreq, actor)
		if mb != nil {
			for _, c := range mb.report.Checks {
				report.append(CheckResult{Code: c.Code, Result: c.Result,
					Detail: fmt.Sprintf("版本 %d：%s", m.VersionID, c.Detail)})
			}
			if mb.report.Version != nil && report.Version == nil {
				report.Version = mb.report.Version
			}
		}
		if err != nil {
			return 0, false, report, err
		}
		if mb.replayID > 0 {
			return 0, false, report, &GateError{Code: "group_member_replay", HTTP: 409,
				Message: fmt.Sprintf("版本 %d 已有在途/已成订单 %d——分组下发要求全员新建，先处置该版本既有订单", m.VersionID, mb.replayID)}
		}
		if len(mb.plan.Slices) != 1 {
			return 0, false, report, &GateError{Code: "group_member_slices", HTTP: 422,
				Message: fmt.Sprintf("版本 %d 计划分片数 %d≠1——分组一期只收单分片成员", m.VersionID, len(mb.plan.Slices))}
		}
		mbs = append(mbs, mb)
	}

	// ---- 组级约束（一期）：同主机、target 不重复、落盘路径不重复 ----
	hostID := mbs[0].plan.Slices[0].HostID
	seenTarget := map[int64]int64{}
	seenPath := map[string]int64{}
	for _, mb := range mbs {
		sl := mb.plan.Slices[0]
		if sl.HostID != hostID {
			return 0, false, report, &GateError{Code: "group_cross_host", HTTP: 422,
				Message: fmt.Sprintf("分组一期只许同主机：版本 %d 落在主机 %d、组主机为 %d（跨主机配对走单发序）", mb.ver.ID, sl.HostID, hostID)}
		}
		if prev, dup := seenTarget[mb.plan.TargetID]; dup {
			return 0, false, report, &GateError{Code: "group_target_dup", HTTP: 422,
				Message: fmt.Sprintf("版本 %d 与版本 %d 同 target %d——同文件两版本无组单语义，拦截", mb.ver.ID, prev, mb.plan.TargetID)}
		}
		seenTarget[mb.plan.TargetID] = mb.ver.ID
		if prev, dup := seenPath[sl.FilePath]; dup {
			return 0, false, report, &GateError{Code: "group_path_dup", HTTP: 422,
				Message: fmt.Sprintf("版本 %d 与版本 %d 落盘路径同为 %s——同文件两版本无组单语义，拦截", mb.ver.ID, prev, sl.FilePath)}
		}
		seenPath[sl.FilePath] = mb.ver.ID
	}

	// ---- 合成组计划：plan 级字段=首成员（载体兼容），真绑定落各分片 ----
	gp := *mbs[0].plan
	gp.GroupMode = true
	gp.Slices = make([]model.DispatchSlice, 0, len(mbs))
	for _, mb := range mbs {
		sl := mb.plan.Slices[0]
		sl.ConfigVersionID = mb.plan.ConfigVersionID
		sl.TargetID = mb.plan.TargetID
		sl.ContentHash = mb.plan.ContentHash
		sl.CredentialBearing = mb.plan.CredentialBearing
		eff := mb.plan.Effect
		sl.Effect = &eff
		sl.RollbackBaseVersionID = mb.plan.RollbackBaseVersionID
		sl.ExpectedSampleDelta = mb.plan.ExpectedSampleDelta
		gp.Slices = append(gp.Slices, sl)
	}
	gp.Notes = append(gp.Notes, fmt.Sprintf("分组下发（缺口① C 案）：%d 个版本同单落地、全落地后联合终判、任一判败整组回滚", len(mbs)))
	steps := BuildGroupDispatchSteps(&gp)
	planJSON, _ := json.Marshal(&gp)
	report.PlanPreview = planJSON
	sum := sha256.Sum256(planJSON)
	regs := make([]repo.GroupVersionReg, 0, len(mbs))
	for _, mb := range mbs {
		regs = append(regs, repo.GroupVersionReg{VersionID: mb.ver.ID, DiffSummary: mb.diffJSON, ExpectedDelta: mb.deltaJSON})
	}
	orderID, replay, err := s.db.CreateOrderAndDispatchGroup(regs, repo.CreateOrderParams{
		OrderType: model.OrderTypeConfigUpdate, PlanHash: hex.EncodeToString(sum[:]),
		Targets: planJSON, Steps: steps, CreatedBy: actor.ID, Actor: actor,
	}, actor)
	if err != nil {
		var vse *repo.VersionStateError
		if errors.As(err, &vse) {
			return 0, false, report, &GateError{Code: "version_state_rejected", HTTP: 409, Message: vse.Error()}
		}
		return 0, false, report, err
	}
	if !replay {
		report.append(CheckResult{Code: "order_created", Result: "pass",
			Detail: fmt.Sprintf("分组下发订单 %d（成员 %d 个版本同单；建单+全员 dispatched 同事务落库）", orderID, len(mbs))})
	} else {
		report.append(CheckResult{Code: "order_replay", Result: "pass",
			Detail: fmt.Sprintf("同组计划哈希幂等回放既有订单 %d", orderID)})
	}
	return orderID, replay, report, nil
}
