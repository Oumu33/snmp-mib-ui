// configgen.go —— 配置生成 API（T13）：POST /api/configgen（四引擎生成+校验+diff，落 config_targets/config_versions
// drafts）；config-targets/versions 读侧按 §4.5 契约由本包点亮。版本后续动作均已实做：draft 编辑/校验/收编/
// 配置回滚在 configedit_api.go（回滚只走 config-versions 通道），dispatch 下发与 reverify 复验在本文件
// （handleConfigVersionDispatch/handleConfigVersionReverify，dispatch 含异步终判）。生成永远只产新 draft
// （status=generated），不直达 active——生效须经 dispatch 终判通过。维持 501 的只有部署单公开回滚端点
// POST /api/deploy-orders/:id/rollback（用户红线，与本包无关）。
package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configgen"
	"mibui-fusion/backend/internal/service/deploy"
	"mibui-fusion/backend/internal/service/dispatch"
)

// handleConfigGen POST /api/configgen。
func (s *Server) handleConfigGen(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req configgen.Request
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	svc := s.configgenService()
	res, err := svc.Generate(&req, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		writeGenError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": res, "generated_at": nowMs(),
		"note": "生成永远只产新 draft（status=generated），不直达 active；dispatch 归 WP-04"})
}

// handleConfigGenWriteDestMint POST /api/configgen/write-dest（派单④）：vmagent
// 写入指向旗标版本独立 mint——无设备/无组件 job 的 agent 改指时，Generate 的
// 零 job 闸会连旗标版本一并拦下，本入口只按现行 remote_write 关联出旗标版
// （幂等：同内容回既有版本）。下发仍走 POST /api/config-versions/:id/dispatch。
func (s *Server) handleConfigGenWriteDestMint(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req struct {
		InstanceID int64 `json:"instance_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.InstanceID <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: 需要 instance_id", nil)
		return
	}
	wd, err := s.configgenService().MintWriteDest(req.InstanceID, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		writeGenError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": wd, "generated_at": nowMs(),
		"note": "写入指向旗标版本（remote-write.flags）：生成只落 draft，下发走版本 dispatch"})
}

func writeGenError(c *gin.Context, err error) {
	if ve, ok := err.(*configgen.ValidationError); ok {
		errBody(c, http.StatusUnprocessableEntity, ve.Code, ve.Message, gin.H{"details": ve.Details})
		return
	}
	errBody(c, http.StatusInternalServerError, "generate_failed", err.Error(), nil)
}

func (s *Server) configgenService() *configgen.Service {
	svc := configgen.New(s.DB, model.BaselineExporterVersion, nil)
	svc.SetVMBaseURL(s.VerifyVMBaseURL)
	return svc
}

// handleIngestCheck POST /api/configgen/ingest-check（ 入库验证）：按设备回查
// VictoriaMetrics 业务样本，给 fresh/stale/absent/unknown 四态——四引擎实测的最后一环
// （生成→下发→采集→入库确认）。证据面，不进落选择集硬闸。
func (s *Server) handleIngestCheck(c *gin.Context) {
	var req struct {
		DeviceIDs []int64  `json:"device_ids"`
		Modules   []string `json:"modules"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "请求体非法: "+err.Error(), nil)
		return
	}
	res, err := s.configgenService().CheckIngestion(c.Request.Context(), req.DeviceIDs, req.Modules)
	if err != nil {
		writeGenError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": res, "generated_at": nowMs(),
		"note": "入库验证=回查 VM 业务样本的证据面（口径同部署终判步三）；不进落选择集硬闸——入库与否取决于部署/下发状态，与 OID 勾选正确性分开判定"})
}

// handleListConfigTargets GET /api/config-targets（§4.5 契约读侧；WP-03 生成链点亮）。
func (s *Server) handleListConfigTargets(c *gin.Context) {
	instanceID := c.Query("instance_id")
	targets, err := s.DB.ListConfigTargets()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, _ := s.DB.ConfigDomainDataTime()
	// 集群成组注解（方案 B）：实例目标按 (host_id, component_key) 命中集群组时标组号，
	// 前端据此成组呈现；成员同时仍是普通实例目标（可单独管）。
	membership, _ := s.DB.ClusterMembership()
	data := make([]model.ConfigTarget, 0, len(targets))
	for _, t := range targets {
		if instanceID != "" && (t.InstanceID == nil || strconv.FormatInt(*t.InstanceID, 10) != instanceID) {
			continue
		}
		if t.InstanceID != nil && t.HostID > 0 {
			if gid, ok := membership[strconv.FormatInt(t.HostID, 10)+"|"+t.ComponentKey]; ok {
				g := gid
				t.ClusterGroupID = &g
			}
		}
		data = append(data, t)
	}
	c.JSON(http.StatusOK, gin.H{"data": data, "total": len(data), "generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "carrier=external_generation_target 的目标无实例（categraf 等，0006 迁移差异上报口径）"})
}

// handleGetConfigTarget GET /api/config-targets/:id。
func (s *Server) handleGetConfigTarget(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "目标 ID 非法", nil)
		return
	}
	t, err := s.DB.GetConfigTarget(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if t == nil {
		errBody(c, http.StatusNotFound, "not_found", "配置目标不存在", nil)
		return
	}
	vers, err := s.DB.ListConfigVersionsOfTarget(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, _ := s.DB.ConfigDomainDataTime()
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"target": t, "versions": vers}, "generated_at": nowMs(), "data_time": dataTimeOut(dataTime)})
}

// handleGetConfigVersion GET /api/config-versions/:id（含 content——引用记法，无凭据明文）。
func (s *Server) handleGetConfigVersion(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "版本 ID 非法", nil)
		return
	}
	v, err := s.DB.GetConfigVersion(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// 假 id 归 404：GetConfigVersion 对缺行返回 ErrNoRows 而非 (nil,nil)，下方 v==nil 分支
			// 因此不可达——R5 复核同族缺陷，读侧同步归位（R5 注记在 PROGRESS）。
			errBody(c, http.StatusNotFound, "not_found", "配置版本不存在", nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if v == nil {
		errBody(c, http.StatusNotFound, "not_found", "配置版本不存在", nil)
		return
	}
	dataTime, _ := s.DB.ConfigDomainDataTime()
	c.JSON(http.StatusOK, gin.H{"data": v, "generated_at": nowMs(), "data_time": dataTimeOut(dataTime)})
}

// handleConfigVersionDiff GET /api/config-versions/:id/diff?against=active（§4.5 契约；module 粒度 + expected_sample_delta）。
func (s *Server) handleConfigVersionDiff(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "版本 ID 非法", nil)
		return
	}
	if against := c.Query("against"); against != "" && against != "active" {
		errBody(c, http.StatusBadRequest, "bad_request", "against 只许 active（§4.5 契约）", nil)
		return
	}
	d, err := s.configgenService().DiffForVersion(id)
	if err != nil {
		if err.Error() == "版本不存在" || err.Error() == "sql: no rows in result set" {
			errBody(c, http.StatusNotFound, "not_found", err.Error(), nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "diff_failed", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": d, "generated_at": nowMs(),
		"note": "diff 预览 module 粒度 + expected_sample_delta（8.2 步三对账依据，WP-04 消费）；闸四确认归 WP-04"})
}

// handleConfigVersionDispatch POST /api/config-versions/:id/dispatch（WP-04 批次二点亮，接替
// handleDispatchNotImplemented 501 交割——点亮以 R1/G1/G2 前置闸全关为前提，PROGRESS T1 承诺在案）。
// 入参：content_hash（闸一）/expected_active_hash（闸二乐观锁）/gate4_confirm（闸四）/
// deletion_confirm（高危删 module/auth 二次确认）/extra_slices（灰度扩展分片）/exec_mode。
// 三闸+闸四+五项 P0+高危四类在 dispatch.Service.Plan 建单前硬拦（422/409 + 差异清单回显）；
// 建单幂等=计划哈希；执行归引擎异步（逐片滚动+三步终判——SPEC 10.3 同一订单体系）。
func (s *Server) handleConfigVersionDispatch(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "版本 ID 非法", nil)
		return
	}
	var req dispatch.DispatchRequest
	body, _ := c.GetRawData()
	if len(body) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
			return
		}
	}
	orderID, replay, report, err := s.dispatchService().PlanContext(c.Request.Context(), id, &req, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		if ge, ok := err.(*dispatch.GateError); ok {
			details := gin.H{"report": report}
			if len(ge.Details) > 0 {
				details["details"] = ge.Details
			}
			errBody(c, ge.HTTP, ge.Code, ge.Message, details)
			return
		}
		errBody(c, http.StatusInternalServerError, "dispatch_failed", err.Error(), nil)
		return
	}
	// 建单成功（含幂等回放）→ 引擎异步执行（逐片滚动 + 三步终判；dry-run 单同样入队）
	if !replay {
		s.Deploy.Enqueue(orderID)
	}
	c.JSON(http.StatusAccepted, gin.H{
		"data": gin.H{
			"order_id": orderID, "replay": replay, "report": report,
			"version": report.Version, "note": "下发单已建（幂等键=计划哈希）；执行归引擎异步：逐片滚动（上一片 verified 才动下一片）+ 三步终判（终判状态只能由平台侧写）",
		},
		"generated_at": nowMs(),
		"note":         "闸一/闸二/闸四/五项校验/高危四类已全部通过建单前硬拦；重放同计划返回同一订单",
	})
}

// handleConfigVersionDispatchGroup POST /api/config-versions/dispatch-group（缺口① C 案）：
// 配对/三件套版本同单下发——成员逐个过与单发相同的全闸全校验（dispatch.GroupPlan），
// 合成一单：全员落地后联合终判、任一判败整组回滚。入参 {exec_mode, members:
// [{version_id, content_hash, expected_active_hash, gate4_confirm, deletion_confirm}]}。
func (s *Server) handleConfigVersionDispatchGroup(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req dispatch.GroupPlanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	orderID, replay, report, err := s.dispatchService().GroupPlan(c.Request.Context(), &req, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		if ge, ok := err.(*dispatch.GateError); ok {
			details := gin.H{"report": report}
			if len(ge.Details) > 0 {
				details["details"] = ge.Details
			}
			errBody(c, ge.HTTP, ge.Code, ge.Message, details)
			return
		}
		errBody(c, http.StatusInternalServerError, "dispatch_failed", err.Error(), nil)
		return
	}
	if !replay {
		s.Deploy.Enqueue(orderID)
	}
	c.JSON(http.StatusAccepted, gin.H{
		"data": gin.H{
			"order_id": orderID, "replay": replay, "report": report,
			"note": "分组下发单已建（幂等键=组计划哈希）；执行归引擎异步：全员落地 → 联合终判 → 判败整组回滚",
		},
		"generated_at": nowMs(),
		"note":         "成员闸一/闸二/闸四/五项校验/高危四类已逐个通过建单前硬拦；组级约束（同主机/≤3/target 与路径不重复）已核",
	})
}

// handleConfigVersionReverify POST /api/config-versions/:id/reverify（真机 §24.4 F4 修复——
// verifying 挂起版本复验入口）：鉴权与 dispatch 同口径（admin/operator），触发落审计
// （config_reverify 触发/结论两条）+订单任务事件+版本记录 reverify_history 三面留痕。
// 复验=全部已落地分片沿用原三步终判逻辑重跑步二/步三证据（含原 verified 分片整体重证），
// 出口走合法迁移：全过且无未动分片→active；判败→verify_failed；证据仍不可得/有未动分片→
// 保持 verifying 不涂绿。同版本同时只许一个复验在跑（409 reverify_in_flight 回当前状态）；
// 非 verifying 态触发 409 拒绝。同步执行（证据查询有界；不等待采集周期、不重放生效动作）。
func (s *Server) handleConfigVersionReverify(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	if s.Deploy == nil {
		errBody(c, http.StatusServiceUnavailable, "engine_unavailable", "部署引擎未装配（复验入口不可用）", nil)
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "版本 ID 非法", nil)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	res, err := s.Deploy.ReverifyVersion(ctx, id, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		var rife *deploy.ReverifyInFlightError
		if errors.As(err, &rife) {
			errBody(c, http.StatusConflict, "reverify_in_flight", rife.Error(), gin.H{
				"version_id": rife.VersionID, "version_status": rife.Status,
				"note": "重复触发已拒绝（同版本同时只许一个复验在跑）——当前状态如上；本轮复验结论随审计/订单事件/版本记录留痕",
			})
			return
		}
		s.renderUserError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         res,
		"generated_at": nowMs(),
		"note":         "复验收口（同步）：证据重跑走原三步终判逻辑，出口走合法迁移；留痕三面=audit_log(config_reverify)+订单任务事件+validation_result.reverify_history",
	})
}

// handleAlertBindingScan POST /api/configgen/alert-binding-scan（round12 手册 14.1.2 第 3 项）：
// 存量告警规则绑定回扫——已落库全部 vmalert 规则版本按当前事实源全量复验，断链清单显形成台账
// （报告+审计留痕）；断链未清零前报告 stock_cleared=false 即「存量断链未清」口径。只读动作+审计写。
func (s *Server) handleAlertBindingScan(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	rep, err := s.configgenService().BackscanAlertRuleBindings(repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "backscan_failed", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rep, "generated_at": nowMs(),
		"note": "存量回扫口径=生成链拦截器同一实现同一事实源（扫描时点快照）；处置=修订重走生成或确认废弃留痕，未清零前存量断链未清（14.1.3）"})
}

// dispatchService 下发校验与建单服务（通道材料与部署引擎同源——hostSem 全局约束对两链生效）。
func (s *Server) dispatchService() *dispatch.Service {
	return dispatch.NewService(dispatch.Deps{
		DB: s.DB, MK: s.MK, Pool: s.Deploy.Pool(), Whitelist: s.Deploy.Whitelist(),
		DeployRoot: s.Deploy.DeployRoot(),
	})
}

var _ = json.Marshal
