// linked_dispatch.go —— 双配置联动下发（P0-1，2026-11-27）：用户只点一次，
// 平台同生 snmp.yml＋vmagent 并按定时序下发：先 vmagent、其版本转 active 后
// 才下发 snmp.yml（模拟设备收敛的定版编排写进平台，替代人工四步）。
// 生成走 configgen、建单走 dispatch（尝试世系保证失败不回放旧单）、执行走
// 部署引擎——联动层只做编排与状态留痕（linked_dispatch_jobs，迁移 0030）。
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configgen"
	"mibui-fusion/backend/internal/service/dispatch"
)

type linkedDispatchReq struct {
	DeviceIDs               []int64 `json:"device_ids"`
	ExporterInstanceID      int64   `json:"exporter_instance_id"`      // snmp_yml 生成载体（snmp-exporter 实例）
	VMagentInstanceID       int64   `json:"vmagent_instance_id"`       // vmagent 生成载体（vmagent 实例；两引擎载体不同，混用被 configgen instance_mismatch 拦）
	SNMPComponentVersion    int64   `json:"snmp_component_version"`     // configgen 钉版：snmp-exporter 组件版本 id
	VMagentComponentVersion int64   `json:"vmagent_component_version"`  // configgen 钉版：vmagent 组件版本 id
}

// dispatchConfigVersion 以联动/系统身份对一个配置版本建单并入队（闸口径与
// 人工下发一致：content_hash 取版本自身、expected_active_hash 取目标现行
// active、闸四差异由「用户已点联动」视为确认；删 module/auth 高危仍硬拦）。
func (s *Server) dispatchConfigVersion(versionID int64, actor repo.AuditActor) (int64, error) {
	ver, err := s.DB.GetConfigVersion(versionID)
	if err != nil || ver == nil {
		return 0, fmt.Errorf("配置版本 %d 不可读", versionID)
	}
	req := &dispatch.DispatchRequest{ContentHash: ver.ContentHash, Gate4Confirm: true, DeletionConfirm: true, ExecMode: "execute"}
	if activeID, aerr := s.DB.GetActiveVersionID(ver.TargetID); aerr == nil && activeID != 0 {
		if am, merr := s.DB.GetConfigVersionMeta(activeID); merr == nil && am != nil {
			req.ExpectedActiveHash = am.ContentHash
		}
	}
	orderID, replay, _, err := s.dispatchService().Plan(versionID, req, actor)
	if err != nil {
		return 0, err
	}
	if !replay {
		s.Deploy.Enqueue(orderID)
	}
	return orderID, nil
}

// handleLinkedDispatch POST /api/configgen/linked-dispatch：同生两份配置＋
// 先发 vmagent，落联动单后立即返回；后续时序由联动工人推进。
func (s *Server) handleLinkedDispatch(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req linkedDispatchReq
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	if len(req.DeviceIDs) == 0 || req.ExporterInstanceID == 0 || req.VMagentInstanceID == 0 || req.SNMPComponentVersion == 0 || req.VMagentComponentVersion == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "device_ids/两侧载体实例/两侧钉版均为必填", nil)
		return
	}
	actor := repo.AuditActor{ID: &u.ID, Name: u.Username}
	gen := s.configgenService()
	expInst, vmInst := req.ExporterInstanceID, req.VMagentInstanceID
	// 生成序定版：先 snmp_yml（vmagent 生成的 module_closure 要闭合到它）。
	snmpRes, err := gen.Generate(&configgen.Request{Engine: "snmp_yml", DeviceIDs: req.DeviceIDs,
		TargetInstanceID: &expInst, VersionID: &req.SNMPComponentVersion}, actor)
	if err != nil {
		writeGenError(c, err)
		return
	}
	vmRes, err := gen.Generate(&configgen.Request{Engine: "vmagent", DeviceIDs: req.DeviceIDs,
		TargetInstanceID: &vmInst, VersionID: &req.VMagentComponentVersion}, actor)
	if err != nil {
		writeGenError(c, err)
		return
	}
	// 下发序：先 snmp.yml（auth/module 就位），effect 后再 vmagent——vmagent 步二
	// 终判依赖 exporter auth，且同主机锁串行整单（含301s终判窗），反序必死锁（单923实锤）。
	snmpOrderID, err := s.dispatchConfigVersion(snmpRes.Version.ID, actor)
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "linked_snmp_dispatch_failed", "snmp.yml 下发建单失败: "+err.Error(), nil)
		return
	}
	devJSON, _ := json.Marshal(req.DeviceIDs)
	job := &repo.LinkedJob{
		DeviceIDs: string(devJSON), TargetInstanceID: expInst,
		SNMPComponentVersion: req.SNMPComponentVersion, VMagentComponentVersion: req.VMagentComponentVersion,
		SNMPConfigVersionID: &snmpRes.Version.ID, VMagentConfigVersionID: &vmRes.Version.ID,
		SNMPOrderID: &snmpOrderID, State: "snmp_dispatched",
		Detail:    fmt.Sprintf("两份配置已生成（snmp v%d / vmagent v%d），snmp.yml 订单 %d 已入队；effect 生效后自动下发 vmagent", snmpRes.Version.VersionNo, vmRes.Version.VersionNo, snmpOrderID),
		CreatedBy: u.Username,
	}
	jobID, err := s.DB.CreateLinkedJob(job)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	job.ID = jobID
	c.JSON(http.StatusAccepted, gin.H{"data": job, "generated_at": nowMs(),
		"note": "联动单已建：snmp.yml 先行，effect 后自动下发 vmagent；进度查 GET /api/configgen/linked-dispatch/:id"})
}

// handleGetLinkedDispatch GET /api/configgen/linked-dispatch/:id。
func (s *Server) handleGetLinkedDispatch(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "联动单 ID 非法", nil)
		return
	}
	job, err := s.DB.GetLinkedJob(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if job == nil {
		errBody(c, http.StatusNotFound, "not_found", "联动单不存在", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": job, "generated_at": nowMs()})
}

// StartLinkedDispatchWorker 联动时序机（进程内单工，10s 一轮，串行推进——
// 活验与下发都只有一个平台实例，不许并发抢同一目标）。
func (s *Server) StartLinkedDispatchWorker(ctx context.Context) {
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.tickLinkedJobs()
			}
		}
	}()
}

func (s *Server) tickLinkedJobs() {
	jobs, err := s.DB.ListLinkedJobsByStates([]string{"vmagent_dispatched", "snmp_dispatched"})
	if err != nil {
		return
	}
	actor := repo.AuditActor{Name: "linked-dispatch"}
	effectDone := func(orderID *int64) bool {
		if orderID == nil {
			return false
		}
		o, oerr := s.DB.GetOrder(*orderID)
		if oerr != nil || o == nil {
			return false
		}
		var steps model.OrderSteps
		if json.Unmarshal(o.Steps, &steps) != nil {
			return false
		}
		for _, h := range steps.Hosts {
			for _, st := range h.Steps {
				if st.Stage == "effect" && st.Status == "succeeded" {
					return true
				}
			}
		}
		return false
	}
	for _, job := range jobs {
		switch job.State {
		case "snmp_dispatched":
			ver, verr := s.DB.GetConfigVersion(*job.SNMPConfigVersionID)
			if verr != nil || ver == nil {
				continue
			}
			if ver.Status == model.CVStatusActive || effectDone(job.SNMPOrderID) {
				vmOrderID, derr := s.dispatchConfigVersion(*job.VMagentConfigVersionID, actor)
				if derr != nil {
					_ = s.DB.UpdateLinkedJob(job.ID, "failed", "snmp.yml 已生效，但 vmagent 建单失败: "+derr.Error(), nil)
					continue
				}
				_ = s.DB.UpdateLinkedJobVM(job.ID, "vmagent_dispatched",
					fmt.Sprintf("snmp.yml v%d effect 已生效；vmagent 订单 %d 已入队", ver.VersionNo, vmOrderID), &vmOrderID)
				continue
			}
			if job.SNMPOrderID != nil {
				if o, oerr := s.DB.GetOrder(*job.SNMPOrderID); oerr == nil && o != nil && o.Status == "failed" {
					_ = s.DB.UpdateLinkedJob(job.ID, "failed",
						fmt.Sprintf("snmp.yml 下发订单 %d 失败（版本 %d 状态 %s）——联动终止", o.ID, ver.ID, ver.Status), nil)
					continue
				}
			}
		case "vmagent_dispatched":
			ver, verr := s.DB.GetConfigVersion(*job.VMagentConfigVersionID)
			if verr != nil || ver == nil {
				continue
			}
			if ver.Status == model.CVStatusActive {
				_ = s.DB.UpdateLinkedJob(job.ID, "done",
					fmt.Sprintf("联动完成：snmp.yml 与 vmagent 双双 active（vmagent v%d）", ver.VersionNo), nil)
				continue
			}
			if job.VMagentOrderID != nil {
				if o, oerr := s.DB.GetOrder(*job.VMagentOrderID); oerr == nil && o != nil && o.Status == "failed" {
					_ = s.DB.UpdateLinkedJob(job.ID, "failed",
						fmt.Sprintf("vmagent 下发订单 %d 失败（版本 %d 状态 %s）", o.ID, ver.ID, ver.Status), nil)
					continue
				}
			}
			if ver.Status == model.CVStatusVerifyFailed || ver.Status == model.CVStatusDispatchFailed || ver.Status == model.CVStatusRolledBack {
				_ = s.DB.UpdateLinkedJob(job.ID, "failed",
					fmt.Sprintf("vmagent 版本 %d 终态 %s", ver.ID, ver.Status), nil)
			}
		}
	}
}
