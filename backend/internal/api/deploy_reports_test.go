// deploy_reports_test.go —— 件8③ 部署报告单测：字段逐项取自真实来源（订单计划快照/步骤回执/users/审计/
// 实例/配置版本/关联回滚单），缺失项一律为空不编造（未钉版不拿实例现登记冒充、未落盘配置 landed=false、
// 无发起人/无时间如实 nil 并列入 missing）；下发单（config_update）步骤无组件键归属到计划组件；
// handler 读库全链（404/403/200）。
package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func rpI64(v int64) *int64 { return &v }

func rpMustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBuildDeployReportFieldSources(t *testing.T) {
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		ResolvedKeys: []string{"comp-a", "comp-b"}, HostIDs: []int64{1},
		Versions:    map[string]model.OrderVersionPin{"comp-a": {VersionID: 11, Version: "1.10.0", ImageDigest: "d"}},
		DeployModes: map[string]string{"comp-b": model.DeployModeDocker},
		Configs:     map[string]model.ConfigPayloadRef{"comp-a": {ConfigVersionID: 7, FilePath: "/opt/t/etc/comp-a/config"}},
		Notes:       []string{"计划备注"},
	}
	steps := model.OrderSteps{Hosts: []model.HostRun{{
		HostID: 1, MgmtIP: "10.0.0.1", Status: model.HostRunFailed,
		FailureClass: model.FailImageFetch, FailureMsg: "镜像拉取失败",
		Steps: []model.OrderStep{
			{Seq: 1, Stage: model.StagePreflight, Status: model.StepSucceeded, StartedAt: rpI64(1000), FinishedAt: rpI64(1100)},
			{Seq: 2, ComponentKey: "comp-a", Stage: model.StageImageFetch, Status: model.StepSucceeded, StartedAt: rpI64(1100), FinishedAt: rpI64(1200)},
			{Seq: 3, ComponentKey: "comp-a", Stage: model.StageRenderConfig, Status: model.StepSucceeded, StartedAt: rpI64(1200), FinishedAt: rpI64(1300),
				Detail: json.RawMessage(`{"remote_path":"/opt/t/etc/comp-a/config","content_sha256":"c1","remote_sha256":"r1","config_version_id":7}`)},
			{Seq: 4, ComponentKey: "comp-a", Stage: model.StageStartStop, Status: model.StepSucceeded},
			{Seq: 5, ComponentKey: "comp-a", Stage: model.StageHealthCheck, Status: model.StepSucceeded},
			{Seq: 6, ComponentKey: "comp-a", Stage: model.StageDataVerify, Status: model.StepSkipped, FinishedAt: rpI64(1900)},
			{Seq: 7, ComponentKey: "comp-b", Stage: model.StageImageFetch, Status: model.StepFailed, Action: "image_pull_and_verify",
				ErrorClass: model.FailImageFetch, Error: "pull timeout", StartedAt: rpI64(2000), FinishedAt: rpI64(2500)},
			{Seq: 8, ComponentKey: "comp-b", Stage: model.StageRenderConfig, Status: model.StepPending},
		},
	}}}
	o := &model.DeployOrder{ID: 42, OrderType: model.OrderTypeInstall, PlanHash: "ph", Status: model.OrderFailed,
		Targets: rpMustJSON(t, plan), Steps: rpMustJSON(t, steps), CreatedBy: rpI64(3),
		StartedAt: rpI64(1000), FinishedAt: rpI64(2600), CreatedAt: 900}
	src := reportSources{
		UserName: func(id int64) (string, bool) { return "alice", id == 3 },
		HostName: func(id int64) (string, bool) { return "host-one", id == 1 },
		ConfigVersion: func(id int64) *model.ConfigVersion {
			if id == 7 {
				return &model.ConfigVersion{ID: 7, ContentHash: "p7"}
			}
			return nil
		},
		Instances: func(hostID int64) []model.ComponentInstance {
			return []model.ComponentInstance{{ID: 50, ComponentKey: "comp-a", HostID: hostID, Status: "running", ExpectedVersion: "1.10.0"}}
		},
		Orders: []model.DeployOrder{
			{ID: 43, OrderType: model.OrderTypeRollback, Status: model.OrderRolledBack, CreatedAt: 3000,
				Targets: json.RawMessage(`{"rollback_kind":"deploy_order","rollback_of_order":42,"rollback_trigger":"manual"}`)},
			{ID: 44, OrderType: model.OrderTypeInstall, Status: model.OrderSucceeded, Targets: json.RawMessage(`{}`)},
		},
	}
	r := buildDeployReport(o, src)
	if r.OrderID != 42 || !r.Final || r.ExecMode != model.ExecModeExec || r.PlanHash != "ph" {
		t.Fatalf("订单级字段: %+v", r)
	}
	if r.Initiator == nil || *r.Initiator != "alice" || r.InitiatorSource != "users" {
		t.Fatalf("发起人应取 users 表: %+v", r.Initiator)
	}
	if r.DurationMs == nil || *r.DurationMs != 1600 {
		t.Fatalf("耗时应 finished-started=1600: %v", r.DurationMs)
	}
	if len(r.RollbackOrders) != 1 || r.RollbackOrders[0].ID != 43 || r.RollbackOrders[0].Trigger != "manual" {
		t.Fatalf("关联回滚单应只含 #43: %+v", r.RollbackOrders)
	}
	if len(r.Missing) != 0 || len(r.Notes) != 1 {
		t.Fatalf("字段齐全时 missing 应空: %v notes=%v", r.Missing, r.Notes)
	}
	if len(r.Hosts) != 1 {
		t.Fatalf("应 1 台主机: %+v", r.Hosts)
	}
	h := r.Hosts[0]
	if h.HostName != "host-one" || h.FailureClass != model.FailImageFetch || h.DurationMs == nil || *h.DurationMs != 1500 {
		t.Fatalf("主机行（名称取主机档案、耗时取步骤跨度）: %+v", h)
	}
	if len(h.Components) != 2 || h.Components[0].ComponentKey != "comp-a" || h.Components[1].ComponentKey != "comp-b" {
		t.Fatalf("组件顺序应为步骤出现序: %+v", h.Components)
	}
	a, b := h.Components[0], h.Components[1]
	if a.Version == nil || *a.Version != "1.10.0" || a.VersionID == nil || *a.VersionID != 11 || a.DeployMode == nil || *a.DeployMode != model.DeployModeSystemd {
		t.Fatalf("comp-a 版本取计划钉定、模式取 ChannelFor: %+v", a)
	}
	if a.Status != model.StepSucceeded || a.Verdict.StartStop != model.StepSucceeded || a.Verdict.HealthCheck != model.StepSucceeded ||
		a.Verdict.DataVerify != model.StepSkipped || a.Verdict.FinalVerdict != "" {
		t.Fatalf("comp-a 三步终判取步骤状态原值: %+v", a.Verdict)
	}
	if len(a.ConfigFiles) != 1 || !a.ConfigFiles[0].Landed || *a.ConfigFiles[0].RemoteSHA256 != "r1" ||
		*a.ConfigFiles[0].ContentSHA256 != "c1" || a.ConfigFiles[0].PlatformHash == nil || *a.ConfigFiles[0].PlatformHash != "p7" {
		t.Fatalf("comp-a 落盘文件与哈希取回执+配置版本账面: %+v", a.ConfigFiles)
	}
	if a.InstanceVersion == nil || *a.InstanceVersion != "1.10.0" || a.InstanceID == nil || *a.InstanceID != 50 {
		t.Fatalf("comp-a 实例现况: %+v", a)
	}
	// comp-b：未钉版 → 版本为空（不拿任何现登记冒充）；无实例 → 实例字段空；无配置登记 → 无文件
	if b.Version != nil || b.VersionID != nil || b.InstanceVersion != nil || b.InstanceID != nil || len(b.ConfigFiles) != 0 {
		t.Fatalf("comp-b 缺失项应为空: %+v", b)
	}
	if b.DeployMode == nil || *b.DeployMode != model.DeployModeDocker || b.Status != model.StepFailed {
		t.Fatalf("comp-b 模式 docker、状态 failed: %+v", b)
	}
	if b.Failure == nil || b.Failure.Error != "pull timeout" || b.Failure.ErrorClass != model.FailImageFetch {
		t.Fatalf("comp-b 失败原因取失败步骤: %+v", b.Failure)
	}
	if b.Verdict.StartStop != "" || b.Verdict.HealthCheck != "" {
		t.Fatalf("comp-b 无终判步骤应为空: %+v", b.Verdict)
	}
	if r.Summary.Hosts != 1 || r.Summary.HostsFailed != 1 || r.Summary.Components != 2 || r.Summary.ComponentsFailed != 1 {
		t.Fatalf("汇总: %+v", r.Summary)
	}
}

func TestBuildDeployReportMissingStaysEmpty(t *testing.T) {
	// 无发起人、未开始、无计划与步骤：一律空并列入 missing，不补任何值
	o := &model.DeployOrder{ID: 5, OrderType: model.OrderTypeInstall, Status: model.OrderQueued, CreatedAt: 1}
	r := buildDeployReport(o, reportSources{})
	if r.Initiator != nil || r.InitiatorID != nil || r.StartedAt != nil || r.DurationMs != nil || r.DeployMode != nil || r.Final {
		t.Fatalf("缺失项应为空: %+v", r)
	}
	want := map[string]bool{"targets": true, "steps": true, "initiator": true, "started_at": true, "finished_at": true}
	for _, m := range r.Missing {
		delete(want, m)
	}
	if len(want) != 0 || len(r.Hosts) != 0 {
		t.Fatalf("missing 应列全缺失项: %v 余 %v", r.Missing, want)
	}
	// users 查不到 → 退到建单审计 actor_name
	o.CreatedBy = rpI64(9)
	r = buildDeployReport(o, reportSources{
		UserName: func(int64) (string, bool) { return "", false },
		Audit: []model.AuditLog{{Action: model.AuditActionDeployOrderCreate, ActorName: "bob", CreatedAt: 2},
			{Action: "other", ActorName: "x", CreatedAt: 1}},
	})
	if r.Initiator == nil || *r.Initiator != "bob" || r.InitiatorSource != "audit" || r.InitiatorID == nil {
		t.Fatalf("发起人应退到建单审计: %+v", r.Initiator)
	}
	if len(r.Audit) != 2 || r.Audit[0].CreatedAt != 1 {
		t.Fatalf("审计应时间正序: %+v", r.Audit)
	}
}

func TestBuildDeployReportDryRunConfigNotLanded(t *testing.T) {
	plan := model.OrderTargetPlan{OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeDryRun,
		Configs: map[string]model.ConfigPayloadRef{"comp-a": {ConfigVersionID: 7, FilePath: "/etc/a.yml"}}}
	steps := model.OrderSteps{Hosts: []model.HostRun{{HostID: 1, HostName: "h", Status: model.HostRunSucceeded, Steps: []model.OrderStep{
		{ComponentKey: "comp-a", Stage: model.StageRenderConfig, Status: model.StepSkipped,
			Detail: json.RawMessage(`{"note":"dry-run：不落盘"}`)},
	}}}}
	o := &model.DeployOrder{ID: 6, OrderType: model.OrderTypeInstall, Status: model.OrderSucceeded,
		Targets: rpMustJSON(t, plan), Steps: rpMustJSON(t, steps)}
	r := buildDeployReport(o, reportSources{})
	files := r.Hosts[0].Components[0].ConfigFiles
	if len(files) != 1 || files[0].Landed || files[0].Path != "/etc/a.yml" || files[0].RemoteSHA256 != nil ||
		files[0].StepStatus != model.StepSkipped || files[0].ConfigVersionID == nil || files[0].PlatformHash != nil {
		t.Fatalf("dry-run 计划配置应 landed=false、无哈希（配置版本账面不可得=空）: %+v", files)
	}
	if r.Hosts[0].Components[0].Version != nil {
		t.Fatalf("未钉版应为空")
	}
}

func TestBuildDeployReportDispatchOrder(t *testing.T) {
	dplan := model.DispatchTargetPlan{OrderType: model.OrderTypeConfigUpdate, ExecMode: model.ExecModeExec,
		ConfigVersionID: 11, ComponentKey: "vmalert", ContentHash: "ch",
		Slices: []model.DispatchSlice{{HostID: 2, HostName: "alert-host", FilePath: "/etc/vmalert/rules.yml"}}}
	steps := model.OrderSteps{Hosts: []model.HostRun{{HostID: 2, Status: model.HostRunSucceeded, Steps: []model.OrderStep{
		{Stage: model.StageGatePrecheck, Status: model.StepSucceeded},
		{Stage: model.StageWriteFile, Status: model.StepSucceeded, Detail: json.RawMessage(`{"remote_path":"/etc/vmalert/rules.yml","remote_sha256":"rr"}`)},
		{Stage: model.StageFinalVerdict, Status: model.StepSucceeded},
	}}}}
	o := &model.DeployOrder{ID: 7, OrderType: model.OrderTypeConfigUpdate, Status: model.OrderSucceeded,
		Targets: rpMustJSON(t, dplan), Steps: rpMustJSON(t, steps)}
	r := buildDeployReport(o, reportSources{ConfigVersion: func(id int64) *model.ConfigVersion {
		return &model.ConfigVersion{ID: id, ContentHash: "ch"}
	}})
	if r.ConfigVersionID == nil || *r.ConfigVersionID != 11 || r.DeployMode != nil {
		t.Fatalf("下发单：配置版本号取计划、无通道语义: %+v", r)
	}
	h := r.Hosts[0]
	if h.HostName != "alert-host" || len(h.Components) != 1 || h.Components[0].ComponentKey != "vmalert" {
		t.Fatalf("下发步骤应归属计划组件、主机名取分片: %+v", h)
	}
	c := h.Components[0]
	if c.DeployMode != nil || c.Version != nil || c.Verdict.FinalVerdict != model.StepSucceeded {
		t.Fatalf("下发单组件行: %+v", c)
	}
	if len(c.ConfigFiles) != 1 || c.ConfigFiles[0].ConfigVersionID == nil || *c.ConfigFiles[0].ConfigVersionID != 11 ||
		*c.ConfigFiles[0].RemoteSHA256 != "rr" || *c.ConfigFiles[0].PlatformHash != "ch" {
		t.Fatalf("下发落盘文件: %+v", c.ConfigFiles)
	}
}

func TestHandleDeployOrderReport(t *testing.T) {
	s := auditTestServer(t)
	steps := model.OrderSteps{Hosts: []model.HostRun{{HostID: 1, HostName: "h1", Status: model.HostRunPending, Steps: []model.OrderStep{}}}}
	oid, _, err := s.DB.CreateOrder(repo.CreateOrderParams{OrderType: model.OrderTypeInstall, PlanHash: "rep-1",
		Targets: rpMustJSON(t, model.OrderTargetPlan{OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeDryRun}),
		Steps:   rpMustJSON(t, steps), Actor: repo.AuditActor{Name: "carol"}})
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(oid, 10)
	if w := callEndpointParams(t, s, s.handleDeployOrderReport, model.RoleViewer, "GET", "/api/deploy-orders/"+id+"/report", "",
		gin.Params{{Key: "id", Value: id}}); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 应 403（与订单详情同口径）: %d", w.Code)
	}
	if w := callEndpointParams(t, s, s.handleDeployOrderReport, model.RoleOperator, "GET", "/api/deploy-orders/999/report", "",
		gin.Params{{Key: "id", Value: "999"}}); w.Code != http.StatusNotFound {
		t.Fatalf("不存在应 404: %d %s", w.Code, w.Body.String())
	}
	w := callEndpointParams(t, s, s.handleDeployOrderReport, model.RoleOperator, "GET", "/api/deploy-orders/"+id+"/report", "",
		gin.Params{{Key: "id", Value: id}})
	if w.Code != http.StatusOK {
		t.Fatalf("应 200: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data deployReportOut `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	r := resp.Data
	if r.OrderID != oid || r.Final || r.Initiator == nil || *r.Initiator != "carol" || r.InitiatorSource != "audit" {
		t.Fatalf("报告应取订单行+建单审计发起人: %+v", r)
	}
	if r.StartedAt != nil || len(r.Hosts) != 1 || r.Hosts[0].HostName != "h1" || len(r.RollbackOrders) != 0 {
		t.Fatalf("未开始订单：开始时间空、主机行在: %+v", r)
	}
}
