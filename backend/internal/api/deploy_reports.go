// deploy_reports.go —— 件8③ 部署报告（2026-11-25）：
//
//	GET /api/deploy-orders/:id/report
//
// 「按需生成」：不改部署引擎、不另落快照表——每次请求实时读订单行（targets 计划快照 + steps 执行回执）、
// 主机档案、实例现况、配置版本账面、订单审计与关联回滚单汇总成一份清单。字段来源逐项：
//   - 订单号/类型/状态/计划哈希/建档·开始·结束时间：deploy_orders 行原值；耗时=finished_at-started_at（缺一即空）；
//   - 发起人：deploy_orders.created_by → users.username；无则取该单 deploy_order_create 审计 actor_name；都无=空；
//   - 逐主机逐组件版本：计划快照 versions 钉定（整单回滚单取 rollback_items.to）；未钉定=空，不拿实例现登记冒充；
//     实例现登记版本另列（instance_version，现况而非下单时点）；
//   - 部署模式：deploy.ChannelFor（引擎执行同一函数）；配置下发单无通道语义=空；
//   - 落盘配置文件与哈希：render_config / write_file 步骤回执（remote_path/remote_sha256/content_sha256）；
//     计划携配置但未落盘（dry-run/失败/未执行）如实 landed=false；平台账面哈希=config_versions.content_hash；
//   - 三步终判：start_stop / health_check / data_verify（下发单另有 final_verdict）步骤状态原值；无此步=空；
//   - 失败原因：主机行 failure_class/failure_msg + 首个失败步骤 error_class/error；
//   - 关联回滚单：全部订单中 targets.rollback_of_order 指向本单者（整单回滚单与下发链自动回滚单同字段）。
//
// 缺失项一律空（JSON null / 空串），前端显示「—」；missing 字段列出订单级缺失项，便于核对。
package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

type reportConfigFile struct {
	Path            string  `json:"path"`
	Landed          bool    `json:"landed"`
	RemoteSHA256    *string `json:"remote_sha256"`
	ContentSHA256   *string `json:"content_sha256"`
	ConfigVersionID *int64  `json:"config_version_id"`
	PlatformHash    *string `json:"platform_content_hash"`
	Stage           string  `json:"stage"`
	StepStatus      string  `json:"step_status"`
}

type reportVerdict struct {
	StartStop    string `json:"start_stop"`
	HealthCheck  string `json:"health_check"`
	DataVerify   string `json:"data_verify"`
	FinalVerdict string `json:"final_verdict"`
}

type reportFailure struct {
	Stage      string `json:"stage"`
	Action     string `json:"action"`
	ErrorClass string `json:"error_class"`
	Error      string `json:"error"`
}

type reportComponent struct {
	ComponentKey    string             `json:"component_key"`
	Version         *string            `json:"version"`
	VersionID       *int64             `json:"version_id"`
	FromVersion     *string            `json:"from_version"`
	DeployMode      *string            `json:"deploy_mode"`
	Status          string             `json:"status"`
	StartedAt       *int64             `json:"started_at"`
	FinishedAt      *int64             `json:"finished_at"`
	DurationMs      *int64             `json:"duration_ms"`
	Verdict         reportVerdict      `json:"verdict"`
	ConfigFiles     []reportConfigFile `json:"config_files"`
	Failure         *reportFailure     `json:"failure"`
	InstanceID      *int64             `json:"instance_id"`
	InstanceStatus  *string            `json:"instance_status"`
	InstanceVersion *string            `json:"instance_version"`
}

type reportHost struct {
	HostID       int64                 `json:"host_id"`
	HostName     string                `json:"host_name"`
	MgmtIP       string                `json:"mgmt_ip"`
	Status       string                `json:"status"`
	FailureClass string                `json:"failure_class"`
	FailureMsg   string                `json:"failure_msg"`
	StartedAt    *int64                `json:"started_at"`
	FinishedAt   *int64                `json:"finished_at"`
	DurationMs   *int64                `json:"duration_ms"`
	Preflight    []model.PreflightItem `json:"preflight"`
	HostFailure  *reportFailure        `json:"host_failure"`
	Components   []reportComponent     `json:"components"`
}

type reportOrderRef struct {
	ID        int64  `json:"id"`
	OrderType string `json:"order_type"`
	Status    string `json:"status"`
	Trigger   string `json:"trigger"`
	CreatedAt int64  `json:"created_at"`
}

type reportAudit struct {
	Action     string `json:"action"`
	ActorName  string `json:"actor_name"`
	Result     string `json:"result"`
	ErrorClass string `json:"error_class"`
	CreatedAt  int64  `json:"created_at"`
}

type reportSummary struct {
	Hosts            int `json:"hosts"`
	HostsSucceeded   int `json:"hosts_succeeded"`
	HostsFailed      int `json:"hosts_failed"`
	HostsOther       int `json:"hosts_other"`
	Components       int `json:"components"`
	ComponentsFailed int `json:"components_failed"`
}

type deployReportOut struct {
	OrderID         int64            `json:"order_id"`
	OrderType       string           `json:"order_type"`
	Status          string           `json:"status"`
	Final           bool             `json:"final"`
	ExecMode        string           `json:"exec_mode"`
	PlanHash        string           `json:"plan_hash"`
	InitiatorID     *int64           `json:"initiator_id"`
	Initiator       *string          `json:"initiator"`
	InitiatorSource string           `json:"initiator_source"`
	CreatedAt       int64            `json:"created_at"`
	StartedAt       *int64           `json:"started_at"`
	FinishedAt      *int64           `json:"finished_at"`
	DurationMs      *int64           `json:"duration_ms"`
	DeployMode      *string          `json:"deploy_mode"`
	ConfigVersionID *int64           `json:"config_version_id"`
	RollbackOf      *int64           `json:"rollback_of"`
	RollbackTrigger string           `json:"rollback_trigger"`
	RollbackOrders  []reportOrderRef `json:"rollback_orders"`
	Hosts           []reportHost     `json:"hosts"`
	Summary         reportSummary    `json:"summary"`
	Notes           []string         `json:"notes"`
	Audit           []reportAudit    `json:"audit"`
	Missing         []string         `json:"missing"`
}

// reportSources 报告取数接缝（handler 由库装配；单测注入内存值——nil 函数=该来源不可得，对应字段留空）。
type reportSources struct {
	UserName      func(id int64) (string, bool)
	HostName      func(id int64) (string, bool)
	ConfigVersion func(id int64) *model.ConfigVersion
	Instances     func(hostID int64) []model.ComponentInstance
	Orders        []model.DeployOrder
	Audit         []model.AuditLog // 本单审计（target_type=deploy_order, target_id=本单号）
}

// reportRollbackHead 订单 targets 的回滚指向（部署单整单回滚与下发链回滚单同名字段）。
func reportRollbackHead(o *model.DeployOrder) (int64, string) {
	var head struct {
		RollbackOfOrder int64  `json:"rollback_of_order"`
		RollbackTrigger string `json:"rollback_trigger"`
	}
	if len(o.Targets) == 0 || json.Unmarshal(o.Targets, &head) != nil {
		return 0, ""
	}
	return head.RollbackOfOrder, head.RollbackTrigger
}

func reportTerminal(status string) bool {
	switch status {
	case model.OrderSucceeded, model.OrderPartialFail, model.OrderFailed, model.OrderRolledBack:
		return true
	}
	return false
}

func reportSpanMs(start, end *int64) *int64 {
	if start == nil || end == nil || *end < *start {
		return nil
	}
	d := *end - *start
	return &d
}

// reportStepSpan 步骤时间跨度（最早开始 / 最晚结束；无记录=nil）。
func reportStepSpan(steps []model.OrderStep) (*int64, *int64) {
	var start, end *int64
	for _, st := range steps {
		if st.StartedAt != nil && (start == nil || *st.StartedAt < *start) {
			v := *st.StartedAt
			start = &v
		}
		if st.FinishedAt != nil && (end == nil || *st.FinishedAt > *end) {
			v := *st.FinishedAt
			end = &v
		}
	}
	return start, end
}

func reportStatusRank(st string) int {
	switch st {
	case model.StepFailed:
		return 5
	case model.StepRunning:
		return 4
	case model.StepPending:
		return 3
	case model.StepSucceeded:
		return 2
	case model.StepSkipped:
		return 1
	}
	return 0
}

// reportWorseStatus 同阶段多步取「更差」者（failed > running > pending > succeeded > skipped）。
func reportWorseStatus(a, b string) string {
	if reportStatusRank(b) > reportStatusRank(a) {
		return b
	}
	return a
}

// reportAggregateStatus 组件执行段总状态（由步骤状态汇总，不推断）。
func reportAggregateStatus(steps []model.OrderStep) string {
	agg := ""
	for _, st := range steps {
		agg = reportWorseStatus(agg, st.Status)
	}
	return agg
}

func reportFirstString(d map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := d[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

// reportConfigFromStep 从配置落盘步骤回执取文件路径与哈希（回执无路径=未落盘，返回 false）。
func reportConfigFromStep(st model.OrderStep, src reportSources) (reportConfigFile, bool) {
	if len(st.Detail) == 0 {
		return reportConfigFile{}, false
	}
	var d map[string]any
	if json.Unmarshal(st.Detail, &d) != nil {
		return reportConfigFile{}, false
	}
	// 件5 升级带配置回执：落盘明细嵌在 landed 子对象（外层 file_path 为目标路径）
	if landed, ok := d["landed"].(map[string]any); ok {
		for k, v := range landed {
			if _, has := d[k]; !has {
				d[k] = v
			}
		}
	}
	path := reportFirstString(d, "remote_path", "file_path")
	if path == "" {
		return reportConfigFile{}, false
	}
	f := reportConfigFile{Path: path, Landed: st.Status == model.StepSucceeded, Stage: st.Stage, StepStatus: st.Status}
	if v := reportFirstString(d, "remote_sha256"); v != "" {
		f.RemoteSHA256 = &v
	}
	if v := reportFirstString(d, "content_sha256", "sha256"); v != "" {
		f.ContentSHA256 = &v
	}
	if n, ok := d["config_version_id"].(float64); ok && n > 0 {
		id := int64(n)
		f.ConfigVersionID = &id
	}
	reportAttachPlatformHash(&f, src)
	return f, true
}

func reportAttachPlatformHash(f *reportConfigFile, src reportSources) {
	if f.ConfigVersionID == nil || src.ConfigVersion == nil {
		return
	}
	if cv := src.ConfigVersion(*f.ConfigVersionID); cv != nil && cv.ContentHash != "" {
		h := cv.ContentHash
		f.PlatformHash = &h
	}
}

// buildReportComponent 一台主机上一个组件的报告行。
func buildReportComponent(hostID int64, key string, steps []model.OrderStep, plan *model.OrderTargetPlan,
	dplan *model.DispatchTargetPlan, isDispatch, deployRollback bool, instances []model.ComponentInstance, src reportSources) reportComponent {
	rc := reportComponent{ComponentKey: key, ConfigFiles: []reportConfigFile{}}
	if !isDispatch {
		if deployRollback {
			for _, it := range plan.RollbackItems {
				if it.HostID != hostID || it.ComponentKey != key {
					continue
				}
				if it.To.Version != "" {
					v := it.To.Version
					rc.Version = &v
				}
				if it.To.VersionID != 0 {
					id := it.To.VersionID
					rc.VersionID = &id
				}
				if it.FromVersion != "" {
					fv := it.FromVersion
					rc.FromVersion = &fv
				}
				break
			}
		} else if pin, ok := plan.Versions[key]; ok {
			if pin.Version != "" {
				v := pin.Version
				rc.Version = &v
			}
			if pin.VersionID != 0 {
				id := pin.VersionID
				rc.VersionID = &id
			}
		}
		m := deploy.ChannelFor(plan, key)
		rc.DeployMode = &m
	}
	var chosen *model.ComponentInstance
	for i := range instances {
		if instances[i].ComponentKey != key {
			continue
		}
		if chosen == nil || (chosen.Status == model.InstanceUndeployed && instances[i].Status != model.InstanceUndeployed) {
			chosen = &instances[i]
		}
	}
	if chosen != nil {
		id, st := chosen.ID, chosen.Status
		rc.InstanceID, rc.InstanceStatus = &id, &st
		if chosen.ExpectedVersion != "" {
			v := chosen.ExpectedVersion
			rc.InstanceVersion = &v
		}
	}
	rc.Status = reportAggregateStatus(steps)
	rc.StartedAt, rc.FinishedAt = reportStepSpan(steps)
	rc.DurationMs = reportSpanMs(rc.StartedAt, rc.FinishedAt)
	renderStatus := ""
	for _, st := range steps {
		switch st.Stage {
		case model.StageStartStop:
			rc.Verdict.StartStop = reportWorseStatus(rc.Verdict.StartStop, st.Status)
		case model.StageHealthCheck:
			rc.Verdict.HealthCheck = reportWorseStatus(rc.Verdict.HealthCheck, st.Status)
		case model.StageDataVerify:
			rc.Verdict.DataVerify = reportWorseStatus(rc.Verdict.DataVerify, st.Status)
		case model.StageFinalVerdict:
			rc.Verdict.FinalVerdict = reportWorseStatus(rc.Verdict.FinalVerdict, st.Status)
		case model.StageRenderConfig, model.StageWriteFile:
			renderStatus = reportWorseStatus(renderStatus, st.Status)
			if f, ok := reportConfigFromStep(st, src); ok {
				if f.ConfigVersionID == nil && isDispatch && dplan.ConfigVersionID != 0 {
					id := dplan.ConfigVersionID
					f.ConfigVersionID = &id
					reportAttachPlatformHash(&f, src)
				}
				rc.ConfigFiles = append(rc.ConfigFiles, f)
			}
		}
		if st.Status == model.StepFailed && rc.Failure == nil {
			rc.Failure = &reportFailure{Stage: st.Stage, Action: st.Action, ErrorClass: st.ErrorClass, Error: st.Error}
		}
	}
	// 计划携配置但回执无落盘路径：如实列出 landed=false（路径以计划登记为准，计划未登记路径=空）
	if len(rc.ConfigFiles) == 0 {
		var cvid int64
		path := ""
		switch {
		case isDispatch:
			cvid = dplan.ConfigVersionID
			for _, sl := range dplan.Slices {
				if sl.HostID == hostID {
					path = sl.FilePath
					break
				}
			}
		default:
			if ref, ok := plan.Configs[key]; ok {
				cvid, path = ref.ConfigVersionID, ref.FilePath
			}
			for _, cc := range plan.UpgradeConfigs {
				if cc.HostID == hostID && cc.ComponentKey == key {
					cvid, path = cc.VersionID, cc.FilePath
				}
			}
			for _, it := range plan.RollbackItems {
				if it.HostID == hostID && it.ComponentKey == key && it.Config != nil {
					cvid, path = it.Config.RestoreVersionID, it.Config.FilePath
				}
			}
		}
		if cvid != 0 || path != "" {
			f := reportConfigFile{Path: path, Landed: false, StepStatus: renderStatus}
			if cvid != 0 {
				id := cvid
				f.ConfigVersionID = &id
				reportAttachPlatformHash(&f, src)
			}
			rc.ConfigFiles = append(rc.ConfigFiles, f)
		}
	}
	return rc
}

// buildReportHost 一台主机的报告行（组件顺序=步骤出现序；无组件键的步骤为主机级——预检等）。
func buildReportHost(h model.HostRun, plan *model.OrderTargetPlan, dplan *model.DispatchTargetPlan,
	isDispatch, deployRollback bool, src reportSources) reportHost {
	rh := reportHost{HostID: h.HostID, HostName: h.HostName, MgmtIP: h.MgmtIP, Status: h.Status,
		FailureClass: h.FailureClass, FailureMsg: h.FailureMsg, Preflight: h.Preflight, Components: []reportComponent{}}
	if rh.Preflight == nil {
		rh.Preflight = []model.PreflightItem{}
	}
	if rh.HostName == "" && isDispatch {
		for _, sl := range dplan.Slices {
			if sl.HostID == h.HostID && sl.HostName != "" {
				rh.HostName = sl.HostName
				break
			}
		}
	}
	if rh.HostName == "" && src.HostName != nil {
		if n, ok := src.HostName(h.HostID); ok {
			rh.HostName = n
		}
	}
	rh.StartedAt, rh.FinishedAt = reportStepSpan(h.Steps)
	rh.DurationMs = reportSpanMs(rh.StartedAt, rh.FinishedAt)
	var instances []model.ComponentInstance
	if src.Instances != nil {
		instances = src.Instances(h.HostID)
	}
	order := []string{}
	byKey := map[string][]model.OrderStep{}
	for _, st := range h.Steps {
		key := st.ComponentKey
		if key == "" && isDispatch {
			key = dplan.ComponentKey
		}
		if key == "" {
			if st.Status == model.StepFailed && rh.HostFailure == nil {
				rh.HostFailure = &reportFailure{Stage: st.Stage, Action: st.Action, ErrorClass: st.ErrorClass, Error: st.Error}
			}
			continue
		}
		if _, ok := byKey[key]; !ok {
			order = append(order, key)
		}
		byKey[key] = append(byKey[key], st)
	}
	for _, key := range order {
		rh.Components = append(rh.Components,
			buildReportComponent(h.HostID, key, byKey[key], plan, dplan, isDispatch, deployRollback, instances, src))
	}
	return rh
}

// buildDeployReport 纯汇总（无 IO；单测直驱）。
func buildDeployReport(o *model.DeployOrder, src reportSources) deployReportOut {
	out := deployReportOut{
		OrderID: o.ID, OrderType: o.OrderType, Status: o.Status, Final: reportTerminal(o.Status),
		PlanHash: o.PlanHash, CreatedAt: o.CreatedAt, StartedAt: o.StartedAt, FinishedAt: o.FinishedAt,
		RollbackOrders: []reportOrderRef{}, Hosts: []reportHost{}, Notes: []string{},
		Audit: []reportAudit{}, Missing: []string{},
	}
	out.DurationMs = reportSpanMs(o.StartedAt, o.FinishedAt)
	var plan model.OrderTargetPlan
	var dplan model.DispatchTargetPlan
	if len(o.Targets) > 0 {
		_ = json.Unmarshal(o.Targets, &plan)
		_ = json.Unmarshal(o.Targets, &dplan)
	} else {
		out.Missing = append(out.Missing, "targets")
	}
	deployRollback := deploy.IsDeployRollbackOrder(o)
	isDispatch := !deployRollback && dplan.ConfigVersionID != 0 && dplan.ComponentKey != ""
	out.ExecMode = plan.ExecMode
	if isDispatch {
		id := dplan.ConfigVersionID
		out.ConfigVersionID = &id
		out.Notes = append(out.Notes, dplan.Notes...)
	} else {
		if plan.DeployMode != "" {
			m := plan.DeployMode
			out.DeployMode = &m
		}
		out.Notes = append(out.Notes, plan.Notes...)
	}

	// 发起人：users 表 → 建单审计 actor_name → 空
	if o.CreatedBy != nil {
		id := *o.CreatedBy
		out.InitiatorID = &id
		if src.UserName != nil {
			if n, ok := src.UserName(id); ok && n != "" {
				out.Initiator = &n
				out.InitiatorSource = "users"
			}
		}
	}
	for _, a := range src.Audit {
		if out.Initiator == nil && a.Action == model.AuditActionDeployOrderCreate && a.ActorName != "" {
			n := a.ActorName
			out.Initiator = &n
			out.InitiatorSource = "audit"
		}
	}
	// 审计时间正序（ListAuditAll 为倒序）
	for i := len(src.Audit) - 1; i >= 0; i-- {
		a := src.Audit[i]
		out.Audit = append(out.Audit, reportAudit{Action: a.Action, ActorName: a.ActorName, Result: a.Result,
			ErrorClass: a.ErrorClass, CreatedAt: a.CreatedAt})
	}

	// 回滚关联：本单回滚自哪张单；哪些单回滚了本单
	if rof, trig := reportRollbackHead(o); rof != 0 {
		out.RollbackOf = &rof
		out.RollbackTrigger = trig
	}
	for i := range src.Orders {
		r := &src.Orders[i]
		if r.ID == o.ID {
			continue
		}
		if rof, trig := reportRollbackHead(r); rof == o.ID {
			out.RollbackOrders = append(out.RollbackOrders, reportOrderRef{ID: r.ID, OrderType: r.OrderType,
				Status: r.Status, Trigger: trig, CreatedAt: r.CreatedAt})
		}
	}
	sort.Slice(out.RollbackOrders, func(i, j int) bool { return out.RollbackOrders[i].ID < out.RollbackOrders[j].ID })

	var steps model.OrderSteps
	if len(o.Steps) == 0 || json.Unmarshal(o.Steps, &steps) != nil {
		out.Missing = append(out.Missing, "steps")
	}
	for _, h := range steps.Hosts {
		rh := buildReportHost(h, &plan, &dplan, isDispatch, deployRollback, src)
		out.Summary.Hosts++
		switch rh.Status {
		case model.HostRunSucceeded:
			out.Summary.HostsSucceeded++
		case model.HostRunFailed:
			out.Summary.HostsFailed++
		default:
			out.Summary.HostsOther++
		}
		for _, rc := range rh.Components {
			out.Summary.Components++
			if rc.Status == model.StepFailed {
				out.Summary.ComponentsFailed++
			}
		}
		out.Hosts = append(out.Hosts, rh)
	}
	if out.Initiator == nil {
		out.Missing = append(out.Missing, "initiator")
	}
	if out.StartedAt == nil {
		out.Missing = append(out.Missing, "started_at")
	}
	if out.FinishedAt == nil {
		out.Missing = append(out.Missing, "finished_at")
	}
	return out
}

// reportSourcesFor 由库装配报告取数接缝（读失败的来源按不可得处理，对应字段留空）。
func (s *Server) reportSourcesFor(o *model.DeployOrder) (reportSources, error) {
	src := reportSources{
		UserName: func(id int64) (string, bool) {
			u, err := s.DB.GetUserAuthByID(id)
			if err != nil || u == nil {
				return "", false
			}
			return u.Username, true
		},
		HostName: func(id int64) (string, bool) {
			h, err := s.DB.GetHost(id)
			if err != nil || h == nil {
				return "", false
			}
			return h.Name, true
		},
		ConfigVersion: func(id int64) *model.ConfigVersion {
			cv, err := s.DB.GetConfigVersion(id)
			if err != nil {
				return nil
			}
			return cv
		},
	}
	instCache := map[int64][]model.ComponentInstance{}
	src.Instances = func(hostID int64) []model.ComponentInstance {
		if v, ok := instCache[hostID]; ok {
			return v
		}
		v, err := s.DB.InstancesForHost(hostID)
		if err != nil {
			v = nil
		}
		instCache[hostID] = v
		return v
	}
	for page := 1; ; page++ {
		orders, total, err := s.DB.ListOrders("", page, 200)
		if err != nil {
			return src, err
		}
		src.Orders = append(src.Orders, orders...)
		if len(orders) == 0 || page*200 >= total {
			break
		}
	}
	audit, err := s.DB.ListAuditAll(repo.AuditFilter{TargetType: model.AuditTargetDeployOrder, TargetID: strconv.FormatInt(o.ID, 10)})
	if err != nil {
		return src, err
	}
	src.Audit = audit
	return src, nil
}

// handleDeployOrderReport GET /api/deploy-orders/:id/report（角色口径同订单详情：admin/operator）。
func (s *Server) handleDeployOrderReport(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator); !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "订单 ID 非法", nil)
		return
	}
	o, err := s.DB.GetOrder(id)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && o == nil) {
		errBody(c, http.StatusNotFound, "not_found", "订单不存在", nil)
		return
	}
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	src, err := s.reportSourcesFor(o)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	rep := buildDeployReport(o, src)
	dataTime, _ := s.DB.OrdersDataTime()
	c.JSON(http.StatusOK, gin.H{"data": rep, "generated_at": nowMs(), "data_time": dataTimeOut(dataTime)})
}
