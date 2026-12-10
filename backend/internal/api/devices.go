// devices.go —— 设备档案 API 最小集（A10 部分；本批=生成链消费面：GET/POST/PUT。
// DELETE/CSV 导入导出/分组管理/页面归 T6 完整批次，维持 501）。
package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/devprobe"
)

type deviceWriteRequest struct {
	Name                string  `json:"name"`
	MgmtIP              string  `json:"mgmt_ip"`
	BusinessIP          *string `json:"business_ip"`
	Vendor              string  `json:"vendor"`
	Model               string  `json:"model"`
	Firmware            *string `json:"firmware"`
	DeviceType          string  `json:"device_type"`
	Site                string  `json:"site"`
	GroupID             *int64  `json:"group_id"`
	SnmpVersion         *string `json:"snmp_version"`
	CredentialID        *int64  `json:"credential_id"`
	Port                *int    `json:"port"`
	HostID              *int64  `json:"host_id"`
	CollectorInstanceID *int64  `json:"collector_instance_id"`
	DataMode            string  `json:"data_mode"`
	CollectTier         string  `json:"collect_tier"`
	CollectIntervalSec  *int    `json:"collect_interval_sec"`
	OfflineByDesign     *bool   `json:"offline_by_design"`
	OfflineCycleSec     *int    `json:"offline_cycle_sec"`
}

func (r *deviceWriteRequest) toParams() repo.DeviceWriteParams {
	p := repo.DeviceWriteParams{
		Name: r.Name, MgmtIP: r.MgmtIP, BusinessIP: r.BusinessIP, Vendor: r.Vendor, Model: r.Model,
		Firmware: r.Firmware, DeviceType: r.DeviceType, Site: r.Site, GroupID: r.GroupID,
		SnmpVersion: r.SnmpVersion, CredentialID: r.CredentialID,
		HostID: r.HostID, CollectorInstanceID: r.CollectorInstanceID,
		DataMode: r.DataMode, CollectTier: r.CollectTier, CollectIntervalSec: r.CollectIntervalSec,
		OfflineByDesign: r.OfflineByDesign, OfflineCycleSec: r.OfflineCycleSec,
	}
	if r.Port != nil {
		p.Port = *r.Port
	}
	return p
}

func (s *Server) deviceOut(dev *model.Device) gin.H {
	out := gin.H{
		"id": dev.ID, "name": dev.Name, "mgmt_ip": dev.MgmtIP, "business_ip": dev.BusinessIP,
		"sys_object_id": dev.SysObjectID, "sys_descr": dev.SysDescr, "vendor": dev.Vendor, "model": dev.Model,
		"firmware": dev.Firmware, "serial_number": dev.SerialNumber, "device_type": dev.DeviceType,
		"group_id": dev.GroupID, "group_ids": rawOrNull(dev.GroupIDs), "site": dev.Site,
		"snmp_version": dev.SnmpVersion, "credential_id": dev.CredentialID, "port": dev.Port,
		"host_id": dev.HostID, "collector_instance_id": dev.CollectorInstanceID,
		"data_mode": dev.DataMode, "collect_interval_sec": dev.CollectIntervalSec, "collect_tier": dev.CollectTier,
		"mib_match_status": dev.MibMatchStatus, "ifindex_persistent": dev.IfindexPersistent,
		"onboarding_status": dev.OnboardingStatus, "onboarding_missing_steps": rawOrNull(dev.OnboardingMissing),
		"status": dev.Status, "trap_target": dev.TrapTarget, "trap_enabled": dev.TrapEnabled,
		"offline_by_design": dev.OfflineByDesign, "offline_cycle_sec": dev.OfflineCycleSec,
		// F-D2 口径收尾：最近一次探活 ok 的时刻（与 status 回填同源——devprobe 每轮
		// ok 时推进 devices.last_seen_at；从未探活 ok=null，与探活失败严格区分）。
		"last_seen_at": dev.LastSeenAt,
		"created_at":   dev.CreatedAt, "updated_at": dev.UpdatedAt,
		"demo": model.IsDemoLabel(dev.Name),
	}
	// 最近探活证据（H15）：从未探活=nil（与探活失败严格区分）；探活按 F-D2 口径
	// 回填 status/last_seen_at（状态权威=探活回填＋健康合成双写，见 devprobe）。
	if ps, err := s.DB.GetDeviceProbeState(dev.ID); err == nil && ps != nil {
		out["probe"] = ps
	} else {
		out["probe"] = nil
	}
	// v3_verify_status 只由登记表推导（2.1 前置）：读侧推导、无直写通道
	if dev.SnmpVersion != nil && *dev.SnmpVersion == "v3" {
		st, err := s.DB.DeriveV3Status(dev)
		if err == nil {
			out["v3_verify_status"] = st
			if st == model.V3StatusPending {
				out["v3_pending_note"] = "该型号无 v3 实测登记：v3 配置只许以「待验证」状态生成并标红，禁默认下发（6.1.2.2）"
			}
		}
	} else {
		out["v3_verify_status"] = nil
	}
	return out
}

func rawOrNull(r json.RawMessage) any {
	if len(r) == 0 || string(r) == "null" {
		return nil
	}
	return r
}

// handleListDevices GET /api/devices（设备列表最小集；分页随 T6 完整批次扩展为 page/page_size 口径）。
func (s *Server) handleListDevices(c *gin.Context) {
	devs, err := s.DB.ListDevicesFull()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, err := s.DB.DevicesDataTime()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	data := make([]gin.H, 0, len(devs))
	for i := range devs {
		data = append(data, s.deviceOut(&devs[i]))
	}
	c.JSON(http.StatusOK, gin.H{
		"data": data, "total": len(data),
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "设备列表最小集（WP-03 生成链批次）；分页/过滤/CSV 归 T6 完整批次",
	})
}

func (s *Server) handleGetDevice(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "设备 ID 非法", nil)
		return
	}
	dev, err := s.DB.GetDeviceFull(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if dev == nil {
		errBody(c, http.StatusNotFound, "not_found", "设备不存在", nil)
		return
	}
	dataTime, err := s.DB.DevicesDataTime()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	out := s.deviceOut(dev)
	sels, _ := s.DB.ListOIDSelections(id, "")
	out["oid_selections"] = sels
	c.JSON(http.StatusOK, gin.H{"data": out, "generated_at": nowMs(), "data_time": dataTimeOut(dataTime)})
}

// handleProbeDevice POST /api/devices/:id/probe —— 立即探活一次（H15）：
// 有 SNMP 凭据走 GET sysUpTime、否则 ICMP echo；结果落 device_probe_states 并回出。
// 探活按 F-D2 口径回填设备 status/last_seen_at（见 devprobe.ProbeOne）。
func (s *Server) handleProbeDevice(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator); !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "设备 ID 非法", nil)
		return
	}
	dev, err := s.DB.GetDeviceFull(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if dev == nil {
		errBody(c, http.StatusNotFound, "not_found", "设备不存在", nil)
		return
	}
	st, err := (&devprobe.Prober{DB: s.DB, MK: s.MK}).ProbeOne(*dev)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": st, "generated_at": nowMs(),
		"note": "探活=主动探测证据（SNMP sysUpTime / ICMP echo），不改变设备状态（状态由健康合成权威给出）"})
}

// handleCreateDevice POST /api/devices（建档最小集：一律纳管未完成 + 状态 unknown）。
func (s *Server) handleCreateDevice(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req deviceWriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	if req.Name == "" || req.MgmtIP == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "name 与 mgmt_ip 必填", nil)
		return
	}
	id, err := s.DB.CreateDeviceWithAudit(req.toParams(), repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_device", err.Error(), nil)
		return
	}
	dev, _ := s.DB.GetDeviceFull(id)
	c.JSON(http.StatusCreated, gin.H{"data": s.deviceOut(dev), "generated_at": nowMs()})
}

// handleUpdateDevice PUT /api/devices/:id（改档 + 采集归属编辑；归属校验在 repo 层：主机已纳管/实例采集类/凭据 kind 匹配）。
func (s *Server) handleUpdateDevice(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "设备 ID 非法", nil)
		return
	}
	var req deviceWriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	dev, err := s.DB.UpdateDeviceWithAudit(id, req.toParams(), repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_device", err.Error(), nil)
		return
	}
	if dev == nil {
		errBody(c, http.StatusNotFound, "not_found", "设备不存在", nil)
		return
	}
	dataTime, _ := s.DB.DevicesDataTime()
	c.JSON(http.StatusOK, gin.H{"data": s.deviceOut(dev), "generated_at": nowMs(), "data_time": dataTimeOut(dataTime)})
}
