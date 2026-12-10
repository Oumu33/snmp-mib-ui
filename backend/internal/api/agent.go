// Package api —— Agent 上报面 handler（WP-05；DESIGN §13.3 监控面四接口）。
// 鉴权分层：register 一次性注册码换 agent_id+token（即焚）；其余三口 Agent 令牌
// （Authorization: Bearer，平台只存哈希）+ machine-id 一致性围栏；会话闸对 /api/agent/v1/*
// 豁免（auth.go），machine 侧自证。响应体只许只读指令位 {server_time, acked_seq, want_full_report}
// ——阶段一禁任何改变主机状态的指令。执行面 orders 三条已随 WP-10 缺口 A-1 批次点亮
// （api/agent_orders.go：pull/receipts/logs，鉴权同本文件 agentAuth 闸）。
package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/agentup"
	"mibui-fusion/backend/internal/service/hostinfo"
)

// applyAgentHostFacts agent 盘点事实落主机档案（task-hostdocker DK-3/HM-4：注册/快照顺带刷新）。
// 失败不拒报文——监控面上报与事实刷新解耦（错误留日志，下次快照再收敛）；每次落库写
// detected_at/source=agent 并审计（口径与 SSH 检测同源）。
func (s *Server) applyAgentHostFacts(hostID int64, f *model.AgentHostFacts) {
	if f == nil || s.HostInfo == nil || hostID <= 0 {
		return
	}
	var d *hostinfo.AgentDockerFacts
	if f.Docker != nil {
		d = &hostinfo.AgentDockerFacts{State: f.Docker.State, Version: f.Docker.Version, ComposeVersion: f.Docker.ComposeVersion}
	}
	var sys *hostinfo.AgentSysFacts
	if f.Sys != nil {
		sys = &hostinfo.AgentSysFacts{
			OSName: f.Sys.OSName, OSVersion: f.Sys.OSVersion, Kernel: f.Sys.Kernel, Arch: f.Sys.Arch,
			CPUCores: f.Sys.CPUCores, MemMB: f.Sys.MemMB, DiskGB: f.Sys.DiskGB,
		}
	}
	if err := s.HostInfo.ApplyAgentFacts(hostID, d, sys); err != nil {
		log.Printf("[agentup] 主机 %d 盘点事实落库失败（不拒报文）: %v", hostID, err)
	}
}

// agentMetaFromHeaders 通用头解析（agent_id/seq/sent_at/boot_id——DESIGN §13.3）。
// 缺失或非法 → 400 bad_request。
func agentMetaFromHeaders(c *gin.Context) (repo.AgentUplinkMeta, bool) {
	seq, err := strconv.ParseInt(c.GetHeader("X-Agent-Seq"), 10, 64)
	if err != nil || seq < 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "X-Agent-Seq 头缺失或非法（全通道单调递增整数）", nil)
		return repo.AgentUplinkMeta{}, false
	}
	sentAt, err := strconv.ParseInt(c.GetHeader("X-Agent-Sent-At"), 10, 64)
	if err != nil || sentAt <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "X-Agent-Sent-At 头缺失或非法（unix ms）", nil)
		return repo.AgentUplinkMeta{}, false
	}
	return repo.AgentUplinkMeta{
		Seq: seq, SentAt: sentAt,
		BootID: c.GetHeader("X-Agent-Boot-Id"), MachineID: c.GetHeader("X-Agent-Machine-Id"),
		TsRecv: nowMs(),
	}, true
}

// agentAuth Agent 令牌闸（心跳/快照/事件三口共用）：
// token 哈希常数时间比对 + machine-id 围栏（同 token 换 machine-id 拒绝并告警——DESIGN §3.2）。
func (s *Server) agentAuth(c *gin.Context) (*repo.AgentAuthState, bool) {
	id, err := strconv.ParseInt(c.GetHeader("X-Agent-Id"), 10, 64)
	if err != nil || id <= 0 {
		errBody(c, http.StatusUnauthorized, "unauthorized", "X-Agent-Id 头缺失或非法", nil)
		return nil, false
	}
	token := bearerToken(c)
	if token == "" {
		errBody(c, http.StatusUnauthorized, "unauthorized", "Bearer 令牌缺失", nil)
		return nil, false
	}
	a, err := s.DB.AgentAuth(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return nil, false
	}
	if a == nil || a.TokenHash == "" || a.MachineID == "" { // 未注册行/异常态一律按未知凭据拒绝
		errBody(c, http.StatusUnauthorized, "unauthorized", "未知 agent_id（或未完成注册）", nil)
		return nil, false
	}
	if subtle.ConstantTimeCompare([]byte(hashToken(token)), []byte(a.TokenHash)) != 1 {
		errBody(c, http.StatusUnauthorized, "unauthorized", "令牌校验不过（平台只存哈希）", nil)
		return nil, false
	}
	if claimed := c.GetHeader("X-Agent-Machine-Id"); claimed != "" && claimed != a.MachineID {
		_ = s.DB.RecordReboundEvent(a.ID, claimed, a.MachineID, nowMs())
		errBody(c, http.StatusForbidden, "agent_rebound",
			"同 token 换 machine-id：拒绝并告警（DESIGN §3.2）",
			gin.H{"claimed_machine_id": claimed})
		return nil, false
	}
	return a, true
}

// agentUplinkBody 统一小报文读取护栏（超限 413）。
func agentUplinkBody(c *gin.Context, max int64) ([]byte, bool) {
	b, err := io.ReadAll(io.LimitReader(c.Request.Body, max+1))
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "请求体读取失败", nil)
		return nil, false
	}
	if int64(len(b)) > max {
		errBody(c, http.StatusRequestEntityTooLarge, "payload_too_large",
			"单报载荷超限（DESIGN §13.2：单报 ≤256KB）", gin.H{"max_bytes": max, "got_bytes": len(b)})
		return nil, false
	}
	return b, true
}

// uplinkResponse 上报面统一响应体：只读指令位 {server_time, acked_seq, want_full_report}（+extra）。
// heartbeat/reports 调用方经 extra 增补执行面扩展位 {pending_orders, min_proto_required}
// （WP-10 缺口 A-2，agentOrdersExtension；SPEC 11.7「响应体扩展」）；events 维持阶段一体不增补。
func (s *Server) uplinkResponse(c *gin.Context, hostID, ackedSeq int64, extra gin.H) {
	last, err := s.DB.LastAgentLocalObservationAt(hostID)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	out := gin.H{
		"server_time":      nowMs(),
		"acked_seq":        ackedSeq,
		"want_full_report": agentup.WantFullReport(last, nowMs()),
	}
	for k, v := range extra {
		out[k] = v
	}
	c.JSON(http.StatusOK, out)
}

// agentOrdersExtension 执行面响应体扩展位（WP-10 缺口 A-2；SPEC 11.7「响应体扩展」）：
// heartbeat/reports 响应增补 {pending_orders, min_proto_required}——pending_orders=该主机未过期
// 待交付订单计数（repo.AgentOrderPendingCount 同源；拉单触发位，消费归 B-1 executor，本包不发拉单），
// min_proto_required=平台最低协议次版本通告（SPEC 11.6：不是命令，Agent 不许据此自改行为、只许显形）。
// 计数失败不拒监控面上报：留日志、省略扩展位（Agent 侧字段缺席=零值=不拉单，安全向降级）；
// events 不接本扩展（11.7 只点名 heartbeat/reports，阶段一体维持）。
func (s *Server) agentOrdersExtension(hostID int64) gin.H {
	n, err := s.DB.AgentOrderPendingCount(hostID, nowMs())
	if err != nil {
		log.Printf("[agentup] 主机 %d pending_orders 计数失败（扩展位省略，不拒上报）: %v", hostID, err)
		return nil
	}
	return gin.H{"pending_orders": n, "min_proto_required": int64(model.AgentProtoMinorMin)}
}

// handleAgentRegister POST /api/agent/v1/register —— 一次性注册码换 agent_id+token，注册码即焚。
func (s *Server) handleAgentRegister(c *gin.Context) {
	b, ok := agentUplinkBody(c, model.AgentRegisterMaxBytes)
	if !ok {
		return
	}
	var req struct {
		Code         string                `json:"registration_code"`
		MachineID    string                `json:"machine_id"`
		Hostname     string                `json:"hostname"`
		OS           string                `json:"os"`
		Arch         string                `json:"arch"`
		AgentVersion string                `json:"agent_version"`
		BootID       string                `json:"boot_id"`
		ProtoMin     int                   `json:"proto_min"`
		ProtoMax     int                   `json:"proto_max"`
		HostFacts    *model.AgentHostFacts `json:"host_facts"` // 可选盘点对象（task-hostdocker；缺席=不刷新）
	}
	if err := json.Unmarshal(b, &req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	if req.Code == "" || req.MachineID == "" || len(req.MachineID) > 128 {
		errBody(c, http.StatusBadRequest, "bad_request", "registration_code 与 machine_id 必填（machine_id ≤128 字符）", nil)
		return
	}
	if req.ProtoMin < 0 || req.ProtoMax < req.ProtoMin {
		errBody(c, http.StatusBadRequest, "rejected_proto", "proto_min/proto_max 非法", nil)
		return
	}
	sum := sha256.Sum256([]byte(req.Code))
	token, tokenHash, err := newAgentToken()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	ts := nowMs()
	agentID, hostID, err := s.DB.AgentRegister(hex.EncodeToString(sum[:]), tokenHash,
		req.MachineID, req.AgentVersion, req.BootID, req.ProtoMin, req.ProtoMax, ts)
	switch {
	case err == nil:
	case errors.Is(err, repo.ErrRegCodeInvalid):
		errBody(c, http.StatusUnauthorized, "registration_code_invalid", "注册码不存在或已吊销（一次性，即焚）", nil)
		return
	case errors.Is(err, repo.ErrRegCodeUsed):
		errBody(c, http.StatusConflict, "registration_code_used", "注册码已被使用（一次性，即焚）", nil)
		return
	case errors.Is(err, repo.ErrRegCodeExpired):
		errBody(c, http.StatusGone, "registration_code_expired", "注册码已过期，请在平台重新发放", nil)
		return
	default:
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"agent_id":    agentID,
		"token":       token, // 明文只在本次响应出现一次；Agent 侧 0600 落盘
		"host_id":     hostID,
		"server_time": nowMs(),
		"note":        "令牌请以 0600 落盘；丢失须重新发放注册码轮换（DESIGN §13.3）",
	})
	// 注册顺带主机事实刷新（DK-3 触发面之一；失败不拒注册——落在响应之后）
	s.applyAgentHostFacts(hostID, req.HostFacts)
}

// handleAgentHeartbeat POST /api/agent/v1/heartbeat —— 心跳与自身状态（30s 周期）。
func (s *Server) handleAgentHeartbeat(c *gin.Context) {
	a, ok := s.agentAuth(c)
	if !ok {
		return
	}
	meta, ok := agentMetaFromHeaders(c)
	if !ok {
		return
	}
	meta.AgentID = a.ID
	if meta.MachineID == "" {
		meta.MachineID = a.MachineID // 围栏已在 agentAuth 过闸；头缺省回填行值
	}
	b, ok := agentUplinkBody(c, 64<<10)
	if !ok {
		return
	}
	var body struct {
		ProtoMinor   int      `json:"proto_minor"`
		AgentVersion *string  `json:"agent_version"`
		UptimeSec    *int64   `json:"uptime_sec"`
		SelfCPUPct   *float64 `json:"self_cpu_pct"`
		SelfMemBytes *int64   `json:"self_mem_bytes"`
		DroppedCount *int64   `json:"dropped_count"`
		TSAgent      *int64   `json:"ts_agent"`
	}
	if err := json.Unmarshal(b, &body); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	if !agentup.ProtoMinorOk(body.ProtoMinor) {
		errBody(c, http.StatusBadRequest, "rejected_proto", "proto_minor 超出兼容窗（平台同时接受当前与前一次）",
			gin.H{"proto_minor": body.ProtoMinor})
		return
	}
	meta.TSAgent = body.TSAgent
	dedup, acked, err := s.DB.AgentHeartbeat(meta, repo.AgentSelfStats{
		AgentVersion: body.AgentVersion, SelfCPUPct: body.SelfCPUPct,
		SelfMemBytes: body.SelfMemBytes, DroppedCount: body.DroppedCount,
	})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if skew := agentup.ClockSkewMs(meta.SentAt, meta.TsRecv); skew > model.AgentClockSkewWarnMs || skew < -model.AgentClockSkewWarnMs {
		_ = s.DB.RecordClockSkewEvent(a.ID, skew, nowMs()) // 告警事件失败不阻断心跳确认
	}
	extra := gin.H{}
	if dedup {
		extra["dedup"] = true
	}
	for k, v := range s.agentOrdersExtension(a.HostID) { // A-2 扩展位增补（SPEC 11.7）
		extra[k] = v
	}
	s.uplinkResponse(c, a.HostID, acked, extra)
}

// handleAgentReports POST /api/agent/v1/reports —— 实例状态全量快照（60s + 启动即报）。
func (s *Server) handleAgentReports(c *gin.Context) {
	a, ok := s.agentAuth(c)
	if !ok {
		return
	}
	meta, ok := agentMetaFromHeaders(c)
	if !ok {
		return
	}
	meta.AgentID = a.ID
	if meta.MachineID == "" {
		meta.MachineID = a.MachineID
	}
	b, ok := agentUplinkBody(c, model.AgentPayloadMaxBytes)
	if !ok {
		return
	}
	var body struct {
		ProtoMinor int                           `json:"proto_minor"`
		Instances  []model.AgentSnapshotInstance `json:"instances"`
		TSAgent    *int64                        `json:"ts_agent"`
		HostFacts  *model.AgentHostFacts         `json:"host_facts"` // 可选盘点对象（task-hostdocker；缺席=不刷新）
	}
	if err := json.Unmarshal(b, &body); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	if !agentup.ProtoMinorOk(body.ProtoMinor) {
		errBody(c, http.StatusBadRequest, "rejected_proto", "proto_minor 超出兼容窗", gin.H{"proto_minor": body.ProtoMinor})
		return
	}
	insts, err := agentup.ValidSnapshotIn(body.Instances)
	if err != nil {
		serviceErrBody(c, err)
		return
	}
	meta.TSAgent = body.TSAgent
	dedup, acked, err := s.DB.AgentRecordReports(meta, insts)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	extra := gin.H{"accepted": len(insts)}
	if dedup {
		extra["dedup"] = true
	}
	for k, v := range s.agentOrdersExtension(a.HostID) { // A-2 扩展位增补（SPEC 11.7）
		extra[k] = v
	}
	s.uplinkResponse(c, a.HostID, acked, extra)
	// 快照顺带主机事实刷新（DK-3 触发面：agent 每次快照顺带；失败不拒快照）
	s.applyAgentHostFacts(a.HostID, body.HostFacts)
}

// handleAgentEvents POST /api/agent/v1/events —— 状态变化增量（审计语义；环形缓冲按时序补报）。
func (s *Server) handleAgentEvents(c *gin.Context) {
	a, ok := s.agentAuth(c)
	if !ok {
		return
	}
	meta, ok := agentMetaFromHeaders(c)
	if !ok {
		return
	}
	meta.AgentID = a.ID
	if meta.MachineID == "" {
		meta.MachineID = a.MachineID
	}
	b, ok := agentUplinkBody(c, model.AgentPayloadMaxBytes)
	if !ok {
		return
	}
	var body struct {
		ProtoMinor int                    `json:"proto_minor"`
		Events     []model.AgentEventItem `json:"events"`
		TSAgent    *int64                 `json:"ts_agent"`
	}
	if err := json.Unmarshal(b, &body); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	if !agentup.ProtoMinorOk(body.ProtoMinor) {
		errBody(c, http.StatusBadRequest, "rejected_proto", "proto_minor 超出兼容窗", gin.H{"proto_minor": body.ProtoMinor})
		return
	}
	evs, err := agentup.ValidEventsIn(body.Events)
	if err != nil {
		serviceErrBody(c, err)
		return
	}
	meta.TSAgent = body.TSAgent
	dedup, inserted, acked, err := s.DB.AgentRecordEvents(meta, evs)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	extra := gin.H{"inserted": inserted, "duplicates": len(evs) - inserted}
	if dedup {
		extra["dedup"] = true
	}
	s.uplinkResponse(c, a.HostID, acked, extra)
}

// handleIssueAgentRegistrationCode POST /api/hosts/:id/agent/registration-code
// —— 平台侧发放一次性注册码（admin/operator；明文只在响应出现一次；发放动作入审计）。
func (s *Server) handleIssueAgentRegistrationCode(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "主机 ID 非法", nil)
		return
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		errBody(c, http.StatusInternalServerError, "internal", "注册码生成失败: "+err.Error(), nil)
		return
	}
	code := hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(code))
	expires, err := s.DB.IssueAgentRegistrationCode(id, hex.EncodeToString(sum[:]), u.Username, model.AgentRegCodeTTL)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", err.Error(), nil)
		return
	}
	if err := s.DB.AppendAudit(repo.AuditEntry{
		ActorID: &u.ID, ActorName: u.Username, Action: "agent_registration_code_issue",
		TargetType: "host", TargetID: strconv.FormatInt(id, 10),
		Detail: json.RawMessage(`{"one_time":true,"ttl_hours":24}`),
	}); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", "审计写入失败: "+err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"code":       code, // 明文只在本次响应出现一次；即焚语义见 DESIGN §13.3
			"host_id":    id,
			"expires_at": expires,
			"ttl_hours":  model.AgentRegCodeTTL / 3_600_000,
		},
		"generated_at": nowMs(),
		"note":         "一次性注册码：注册成功即焚；过期（24h 设计值）须重发；重发=令牌轮换（旧 token 失效）",
	})
}

// serviceErrBody ServiceError → 统一错误结构（禁裸 500）。
func serviceErrBody(c *gin.Context, err error) {
	se, ok := err.(*agentup.ServiceError)
	if !ok {
		errBody(c, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	errBody(c, se.Status, se.Code, se.Message, se.Details)
}

// newAgentToken Agent 令牌生成（32 字节随机 → hex 64；明文只出现一次，库内只存哈希）。
func newAgentToken() (token, tokenHash string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", err
	}
	token = hex.EncodeToString(b)
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:]), nil
}
