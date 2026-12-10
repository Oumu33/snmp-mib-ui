// cluster_deploy.go —— 集群部署组 API（M-03 缺口批；任务书 CLUSTER-TEMPLATE-PACKAGE ②③④）：
// 按组下发（模板集群档位 → 逐节点部署计划 → 整组原子建单 → 复用既有 install 订单链执行）、
// 组账查询、集群级终判触发（quorum/分片覆盖/副本三条件合成；任一节点状态未知整组不涂绿）。
// 红线：不新增部署通道（逐节点订单=既有 install 链）；扩容确认环节显式标注（scale_ack 闸——
// 未勾选确认 422 拦截，禁静默下发）；凭据零入组账（节点只挂 host_id）。
package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	neturl "net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/backupsvc"
	"mibui-fusion/backend/internal/service/deploy"
)

// clusterTierPresets 两档预置（①；参数预填形态，不另立档位实体——节点清单按实际主机选择）。
func clusterTierPresets() []gin.H {
	return []gin.H{
		{
			"key": "mixed_3n", "kind": model.ClusterTierMixed, "name": "3 节点混布",
			"shards": 3, "replication_factor": 2,
			"nodes_hint": "3 台主机，各承载 insert+select+storage 三角色（vminsert/vmselect/vmstorage 同机混布）",
			"note":       "rf=2 起步（副本落点=另两台 vmstorage）；分片数=storage 角色节点数（一一对应）；-replicationFactor 在 vminsert 侧定",
		},
		{
			"key": "tiered", "kind": model.ClusterTierTiered, "name": "分层专职",
			"shards": nil, "replication_factor": nil,
			"nodes_hint": "insert/select/storage 分离：vminsert×N、vmselect×M、vmstorage×K（K=分片数）",
			"note":       "分层专职档位参数按实际拓扑填写；rf ≤ 分片数（副本落点须有足够分片承载）",
		},
	}
}

// handleClusterTierPresets GET /api/cluster-tier-presets（前端档位选择预填源）。
func (s *Server) handleClusterTierPresets(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"data": clusterTierPresets(), "total": 2, "generated_at": nowMs(),
		"note": "集群档位两档预置（M-03 缺口批①）：参数预填形态；模板只存参数与拓扑（cluster_spec），凭据零入模板",
	})
}

type clusterGroupCreateRequest struct {
	TemplateID int64                        `json:"template_id"`
	ExecMode   string                       `json:"exec_mode"`
	Artifacts  map[string]model.ArtifactRef `json:"artifacts"`
	Versions   map[string]int64             `json:"versions"`
	// ④扩容确认（下发确认环节显式标注）：必须显式 true——未确认 422 拦截，禁静默下发。
	ScaleAck bool `json:"scale_ack"`
}

// handleCreateClusterGroup POST /api/cluster-deploy-groups（②按组生成→整组下发）。
// 流程：组账落行（planning）→ 逐节点计划展开（任一失败→整组不下发：组账 failed_planning +
// 事件中心 error 事件，零订单落库）→ 整组原子建单（同事务，禁半组落地）→ 组账绑定订单 →
// 逐单入既有执行队列（install 链，禁第二套下发实现）→ 事件中心 dispatched 事件。
func (s *Server) handleCreateClusterGroup(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req clusterGroupCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	if req.TemplateID <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "template_id 必填", nil)
		return
	}
	// ④扩容确认闸（下发确认环节显式标注）：未确认即拦——标注文本随 422 显形，禁静默下发。
	if !req.ScaleAck {
		errBody(c, http.StatusUnprocessableEntity, "scale_annotation_required",
			"扩容确认缺失："+model.ClusterScaleAnnotation+"（下发确认环节须显式确认 scale_ack=true）",
			gin.H{"scale_note": model.ClusterScaleAnnotation})
		return
	}
	if req.ExecMode == "" {
		req.ExecMode = model.ExecModeDryRun
	}
	if req.ExecMode != model.ExecModeDryRun && req.ExecMode != model.ExecModeExec {
		errBody(c, http.StatusBadRequest, "bad_request", "exec_mode 只许 dry_run|execute", nil)
		return
	}
	tpl, err := s.DB.GetDeployPlanTemplate(req.TemplateID)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if tpl == nil {
		errBody(c, http.StatusNotFound, "not_found", "部署方案模板不存在", nil)
		return
	}
	if tpl.ClusterSpec == nil || *tpl.ClusterSpec == "" {
		errBody(c, http.StatusUnprocessableEntity, "not_cluster_template",
			"模板无集群档位（cluster_spec 空）——非集群模板请走既有 deploy-orders 建单链", nil)
		return
	}
	if tpl.Enabled != 1 {
		errBody(c, http.StatusUnprocessableEntity, "template_disabled",
			fmt.Sprintf("模板 %s v%d 未启用（enabled=0）——集群档位模板须启用后按组下发", tpl.Name, tpl.Version), nil)
		return
	}
	actor := repo.AuditActor{ID: &u.ID, Name: u.Username}
	spec, err := model.ClusterSpecOf(tpl.ClusterSpec)
	if err != nil || spec == nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_template", "模板集群档位不可解析: "+err.Error(), nil)
		return
	}
	// 组账先落行（planning）——规划失败/建单失败都留可查账面（失败原因随组落账）。
	gid, err := s.DB.CreateClusterDeployGroup(repo.CreateClusterDeployGroupParams{
		TemplateID: tpl.ID, TemplateName: tpl.Name, TemplateVersion: tpl.Version, Tier: spec.Tier,
		SpecSnapshot: json.RawMessage(*tpl.ClusterSpec), ScaleNote: model.ClusterScaleAnnotation,
		CreatedBy: &u.ID, Actor: actor,
	})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	// 逐节点计划展开（②整组原子第一闸：任一节点失败→整组不下发）。
	// Deploy 引擎缺位（单测直构 Server）时产物根/部署根留空——规划器按缺省部署根渲染旗标，
	// execute 模式产物闸照常工作（缺产物引用先于根校验拦下）。
	artifactsRoot, deployRoot := "", ""
	if s.Deploy != nil {
		artifactsRoot = s.Deploy.ArtifactsRoot()
		deployRoot = s.Deploy.DeployRoot()
	}
	planner := &deploy.ClusterPlanner{DB: s.DB, ArtifactsRoot: artifactsRoot}
	plan, perr := planner.Plan(tpl, req.ExecMode, req.Artifacts, req.Versions, deployRoot, gid, s.clusterGroupBase(gid))
	if perr != nil {
		pe, ok := perr.(*deploy.ClusterPlanError)
		msg := perr.Error()
		if ok {
			msg = pe.Error()
		}
		_ = s.DB.MarkClusterGroupFailedPlanning(gid, msg, actor)
		s.emitClusterGroupEvent(gid, "cluster_group_plan_failed", "error",
			fmt.Sprintf("集群部署组 %d 规划失败（整组不下发，禁半组落地；模板 %s v%d）", gid, tpl.Name, tpl.Version), msg)
		errBody(c, http.StatusUnprocessableEntity, "cluster_group_plan_failed", msg,
			gin.H{"group_id": gid, "failures": planFailuresView(perr), "note": "组内任一节点计划生成失败=整组不下发；失败原因随组落账并进事件中心"})
		return
	}
	// 整组原子建单（同事务；任一失败全组回滚——禁半组落地）。
	params := s.clusterOrderParams(gid, tpl, plan, &u.ID, actor, 0, "")
	ids, replays, aerr := s.DB.CreateOrdersAtomic(params)
	if aerr != nil {
		_ = s.DB.MarkClusterGroupFailedPlanning(gid, "整组建单事务失败（全组回滚，零订单落库）: "+aerr.Error(), actor)
		s.emitClusterGroupEvent(gid, "cluster_group_plan_failed", "error",
			fmt.Sprintf("集群部署组 %d 整组建单失败（全组回滚）", gid), aerr.Error())
		errBody(c, http.StatusInternalServerError, "db_error", "整组建单事务失败（全组回滚）: "+aerr.Error(), nil)
		return
	}
	if err := s.DB.BindClusterGroupOrders(gid, ids, actor); err != nil {
		// 组绑定失败的边界形态：订单行已落（同事务产物），如实登记组账失败与订单号，禁冒充未发生。
		_ = s.DB.MarkClusterGroupFailedPlanning(gid, fmt.Sprintf("组绑定失败（订单 %v 已落库，人工对账）: %v", ids, err), actor)
		errBody(c, http.StatusInternalServerError, "db_error", "组绑定失败: "+err.Error(), gin.H{"order_ids": ids})
		return
	}
	for i, id := range ids {
		if !replays[i] && s.Deploy != nil {
			s.Deploy.Enqueue(id)
		}
	}
	g, _ := s.DB.GetClusterDeployGroup(gid)
	detail := fmt.Sprintf("模板 %s v%d（档位 %s，分片 %d，副本因子 %d）整组下发 %d 个逐节点订单：%s。%s",
		tpl.Name, tpl.Version, spec.Tier, spec.Shards, spec.ReplicationFactor, len(ids), joinInt64(ids, "、"),
		model.ClusterScaleAnnotation)
	s.emitClusterGroupEvent(gid, "cluster_group_dispatched", "info",
		fmt.Sprintf("集群部署组 %d 已整组下发（%d 节点）", gid, len(plan.Nodes)), detail)
	c.JSON(http.StatusCreated, gin.H{
		"data": g, "orders": ids, "idempotent_replays": nonNilFalse(replays),
		"plan":         plan,
		"generated_at": nowMs(),
		"note": "整组原子建单成功（禁半组落地）；逐节点订单复用既有 install 订单链异步执行，进度以 GET /api/deploy-orders/:id 轮询；" +
			"组内全部订单成功后 POST /api/cluster-deploy-groups/:id/verdict 做集群级终判",
	})
}

// clusterGroupBase 组隔离基读取（；读不到按 0 存量口径）。
func (s *Server) clusterGroupBase(gid int64) int {
	g, err := s.DB.GetClusterDeployGroup(gid)
	if err != nil || g == nil {
		return 0
	}
	return g.IsolationBase
}

// applyClusterIsolation 计划端口按隔离基偏移：集群四组件的注册表
// 端口快照整体 +base×100——预检 PlannedPorts 与 compose 端口映射同源于此，
// 一处偏移两处生效；base=0 逐字节不变。
func applyClusterIsolation(tp *model.OrderTargetPlan, base int) {
	tp.ClusterBase = base
	if base <= 0 {
		return
	}
	for k, comp := range tp.Components {
		if !deploy.IsClusterComponentKey(k) {
			continue
		}
		ports := append([]model.PortEntry(nil), comp.Ports...)
		for i := range ports {
			ports[i].Port = deploy.ClusterPort(base, ports[i].Port)
		}
		comp.Ports = ports
		tp.Components[k] = comp
	}
}

// clusterOrderParams 整组建单参数（逐节点；targets/notes 携组语境与④扩容标注；steps=install 链骨架）。
// authCfgVersionID>0（方案 B 组合下单）时给含 vmauth 的节点单携 vmauth.yml 配置版本
// （CredentialBearing → 0600 落盘）；deployMode 非空时整组逐组件钉该通道。
func (s *Server) clusterOrderParams(gid int64, tpl *model.DeployPlanTemplate, plan *deploy.ClusterGroupPlan,
	createdBy *int64, actor repo.AuditActor, authCfgVersionID int64, deployMode string) []repo.CreateOrderParams {
	params := make([]repo.CreateOrderParams, 0, len(plan.Nodes))
	for i := range plan.Nodes {
		node := &plan.Nodes[i]
		h, err := s.DB.GetHost(node.HostID)
		if err != nil || h == nil {
			// 计划面已校验主机在管；此处兜底跳过（不该到达）。
			continue
		}
		notes := []string{
			fmt.Sprintf("集群部署组 %d（模板 %s v%d，档位 %s，分片 %d，副本因子 %d）：本单=组内节点 %d/%d（host_id=%d，角色 %s）的逐节点部署计划；组内任一节点计划失败=整组不下发。",
				gid, tpl.Name, tpl.Version, plan.Tier, plan.Spec.Shards, plan.Spec.ReplicationFactor,
				i+1, len(plan.Nodes), node.HostID, strings.Join(node.Roles, ",")),
			"集群拓扑旗标（模板档位渲染，随单落账）: " + flagsView(node.Flags),
			model.ClusterScaleAnnotation,
			"集群级终判：组内全部订单成功后 POST /api/cluster-deploy-groups/:id/verdict 合成（quorum 在线/分片覆盖/副本数三条件；任一节点状态未知整组不涂绿）。",
		}
		// 组件快照逐节点深拷贝：applyClusterIsolation 原地改 Ports——共享
		// plan.Components 会让偏移逐节点累加（ 活验实锤：双节点组第二
		// 节点端口被偏移两次、映射与进程监听错位、健康探针必败）。
		nodeComponents := make(map[string]model.Component, len(plan.Components))
		for k, comp := range plan.Components {
			ports := append([]model.PortEntry(nil), comp.Ports...)
			comp.Ports = ports
			nodeComponents[k] = comp
		}
		targetPlan := model.OrderTargetPlan{
			OrderType: model.OrderTypeInstall, ExecMode: plan.ExecMode,
			ComponentKeys: node.ComponentKeys, ResolvedKeys: node.ComponentKeys,
			AutoAdded: []string{}, HostIDs: []int64{node.HostID},
			Artifacts: plan.Artifacts, DeployModes: map[string]string{},
			Versions: plan.Versions, Components: nodeComponents, Notes: notes,
			ClusterSpec: &plan.Spec,
		}
		applyClusterIsolation(&targetPlan, s.clusterGroupBase(gid))
		if deployMode != "" {
			for _, k := range node.ComponentKeys {
				targetPlan.DeployModes[k] = deployMode
			}
		}
		if authCfgVersionID > 0 {
			for _, k := range node.ComponentKeys {
				if k == model.ClusterRoleComponent[model.ClusterRoleAuth] {
					deployRoot := "/opt/mibui-testbed"
					if s.Deploy != nil && s.Deploy.DeployRoot() != "" {
						deployRoot = s.Deploy.DeployRoot()
					}
					targetPlan.Configs = map[string]model.ConfigPayloadRef{
						"vmauth": {ConfigVersionID: authCfgVersionID, FilePath: deployRoot + "/etc/" + deploy.InstanceSlug(targetPlan.ClusterBase, "vmauth") + "/vmauth.yml", CredentialBearing: true},
					}
				}
			}
		}
		targets, _ := json.Marshal(targetPlan)
		steps, _ := json.Marshal(deploy.BuildOrderSteps(model.OrderTypeInstall, node.ComponentKeys, []model.Host{*h}, nil))
		params = append(params, repo.CreateOrderParams{
			OrderType: model.OrderTypeInstall, PlanHash: node.PlanHash,
			Targets: targets, Steps: steps, CreatedBy: createdBy, Actor: actor,
		})
	}
	return params
}

// handleRunClusterVerdict POST /api/cluster-deploy-groups/:id/verdict（③集群级终判触发）。
// 逐节点逐角色探针（/health）→ 三条件合成（quorum 在线/分片覆盖完整/副本数达标；任一节点
// 状态未知整组不涂绿）→ 组账 verdict 落账 + 逐订单审计行（终判进部署订单，可查可追溯）+
// 事件中心事件。执行体为 runClusterVerdict—— 起手动与自动触发共用同一实现。
func (s *Server) handleRunClusterVerdict(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "集群组 ID 非法", nil)
		return
	}
	g, err := s.DB.GetClusterDeployGroup(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if g == nil {
		errBody(c, http.StatusNotFound, "not_found", "集群部署组不存在", nil)
		return
	}
	switch g.Status {
	case model.ClusterGroupDispatched, model.ClusterGroupVerdictGreen, model.ClusterGroupVerdictNongreen:
		// 可终判/可复判（终判结论随最新探针刷新，可查可追溯）
	case model.ClusterGroupPlanning, model.ClusterGroupFailedPlanning:
		errBody(c, http.StatusUnprocessableEntity, "group_not_dispatched",
			fmt.Sprintf("集群组 %d 状态 %s：未整组下发（或规划失败），无终判对象", id, g.Status), nil)
		return
	}
	verdict, verr := s.runClusterVerdict(c.Request.Context(), g, u, "manual")
	if verr != nil {
		if ce, ok := verr.(*clusterVerdictError); ok {
			errBody(c, ce.httpStatus, ce.code, ce.msg, nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", verr.Error(), nil)
		return
	}
	dataTime, _ := s.DB.TableDataTime("cluster_deploy_groups")
	c.JSON(http.StatusOK, gin.H{"data": verdict, "group": g, "generated_at": nowMs(),
		"data_time": dataTimeOut(dataTime),
		"note":      "集群级终判：quorum 在线+分片覆盖完整+副本数达标三者齐备才判整组可用；任一节点状态未知整组不涂绿；结论已进组账/逐订单审计/事件中心"})
}

// clusterVerdictError 终判执行体错误（带 HTTP 映射；自动触发只取 msg 显形）。
type clusterVerdictError struct {
	httpStatus int
	code       string
	msg        string
}

func (e *clusterVerdictError) Error() string { return e.msg }

// runClusterVerdict 终判同一实现（手动端点与  自动触发共用；判据逐字不动）：
// spec 解析 → 逐节点探针三条件合成 →（带凭据组）vmauth 真写/真查附加条件 →
// 组账落账 + 逐订单审计 + 事件。trigger 落进 verdict JSON（manual|auto_deploy|auto_rollback）。
func (s *Server) runClusterVerdict(ctx context.Context, g *model.ClusterDeployGroup, u *model.UserAuth, trigger string) (*model.ClusterVerdict, error) {
	id := g.ID
	spec, err := model.ClusterSpecOf(strPtr(g.SpecSnapshot))
	if err != nil || spec == nil {
		return nil, &clusterVerdictError{http.StatusUnprocessableEntity, "invalid_spec", "组档位快照不可解析: " + errStr(err)}
	}
	hosts := []model.Host{}
	for _, n := range spec.Nodes {
		h, herr := s.DB.GetHost(n.HostID)
		if herr == nil && h != nil {
			hosts = append(hosts, *h)
		}
	}
	verdict := deploy.EvaluateClusterVerdict(*spec, deploy.RunClusterProbes(ctx, *spec, hosts, s.ClusterProber, g.IsolationBase))
	verdict.Trigger = trigger
	// 方案 B 附加条件：组带 vmauth 入口凭据时，平台经 vmauth 真写一条、真查一次，
	// 过了才许整组绿（任一步失败→条件不成立、整组不涂绿，原因进条件明细）。
	if g.AuthCredentialID != nil {
		okWR, detailWR := s.clusterVMAuthWriteRead(ctx, g, spec, hosts, u)
		verdict.Conditions["vmauth_write_read"] = model.ClusterConditionResult{OK: okWR, Detail: detailWR}
		if !okWR {
			verdict.Overall = "nongreen"
			verdict.Note += " vmauth 真写/真查未过：" + detailWR
		}
	}
	vb, _ := json.Marshal(verdict)
	actor := repo.AuditActor{ID: &u.ID, Name: u.Username}
	if err := s.DB.SaveClusterGroupVerdict(id, vb, verdict.Overall == "green", actor); err != nil {
		return nil, err
	}
	// 终判结果进部署订单（逐订单审计行——可查可追溯；订单本体状态不回写，执行面事实为准）。
	condSummary := conditionSummary(&verdict)
	for _, oid := range g.OrderIDs {
		_ = s.DB.AppendAudit(repo.AuditEntry{
			ActorID: &u.ID, ActorName: u.Username, Action: "cluster_group_verdict",
			TargetType: model.AuditTargetDeployOrder, TargetID: strconv.FormatInt(oid, 10),
			Detail: mustJSONCluster(map[string]any{
				"group_id": id, "overall": verdict.Overall, "conditions": condSummary,
				"unknown_nodes": verdict.UnknownNodes, "note": "集群级终判结果随单落审计（三条件合成；未知不涂绿）",
			}),
		})
	}
	sev := "info"
	if verdict.Overall != "green" {
		sev = "warn"
	}
	s.emitClusterGroupEvent(id, "cluster_group_verdict", sev,
		fmt.Sprintf("集群部署组 %d 终判：%s（%s v%d）", id, verdictNoteShort(&verdict), g.TemplateName, g.TemplateVersion),
		condSummary+"\n"+verdict.Note)
	return &verdict, nil
}

func errStr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// ---- 方案 B 组合下单（2026-11-25 用户定版）：五步构成直接成组，不预建模板 ----

type clusterDirectRequest struct {
	Name              string                       `json:"name"`
	Tier              string                       `json:"tier"`
	Shards            int                          `json:"shards"`
	ReplicationFactor int                          `json:"replication_factor"`
	Version           string                       `json:"version"` // 整群锁一版（版本号；逐组件按原样/v 前缀两种形态对账）
	Nodes             []model.ClusterNodeSpec      `json:"nodes"`
	VMAuthUsername    string                       `json:"vmauth_username"`
	VMAuthPassword    string                       `json:"vmauth_password"`
	ExecMode          string                       `json:"exec_mode"`
	DeployMode        string                       `json:"deploy_mode"` // docker|systemd（整组同通道）
	Artifacts         map[string]model.ArtifactRef `json:"artifacts"`
	ScaleAck          bool                         `json:"scale_ack"`
}

// resolveClusterVersion 整群锁一版解析：版本号逐组件对账（各组件版本串形态不一——
// victoria-metrics 系无 v 前缀、vmauth 带 v 前缀——按原样→补 v→去 v 三形态依次试）。
func (s *Server) resolveClusterVersion(key, version string) (int64, string, error) {
	comp, err := s.DB.GetComponentByKey(key)
	if err != nil || comp == nil {
		return 0, "", fmt.Errorf("组件 %s 不在注册表", key)
	}
	versions, _, err := s.DB.ListVersions(comp.ID, 1, 500)
	if err != nil {
		return 0, "", err
	}
	cands := []string{version}
	if strings.HasPrefix(version, "v") {
		cands = append(cands, strings.TrimPrefix(version, "v"))
	} else {
		cands = append(cands, "v"+version)
	}
	for _, cand := range cands {
		for _, v := range versions {
			if v.Version == cand {
				return v.ID, v.Version, nil
			}
		}
	}
	return 0, "", fmt.Errorf("组件 %s 无版本 %s（整群锁一版要求四组件同版齐备）", key, version)
}

// handleCreateClusterGroupDirect POST /api/cluster-deploy-groups/direct（方案 B 五步成组）：
// 构成（角色成行含 vmauth 必带）→ 平台建组专用模板 + vmauth 凭据入凭据库 + vmauth.yml
// 按构成渲染成配置版本 → 复用既有规划/整组原子建单/install 执行链（禁第二套下发实现）。
func (s *Server) handleCreateClusterGroupDirect(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req clusterDirectRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "name 必填（集群名）", nil)
		return
	}
	if !req.ScaleAck {
		errBody(c, http.StatusUnprocessableEntity, "scale_annotation_required",
			"扩容确认缺失："+model.ClusterScaleAnnotation+"（下发确认环节须显式确认 scale_ack=true）",
			gin.H{"scale_note": model.ClusterScaleAnnotation})
		return
	}
	if req.ExecMode == "" {
		req.ExecMode = model.ExecModeDryRun
	}
	if req.ExecMode != model.ExecModeDryRun && req.ExecMode != model.ExecModeExec {
		errBody(c, http.StatusBadRequest, "bad_request", "exec_mode 只许 dry_run|execute", nil)
		return
	}
	if req.DeployMode == "" {
		req.DeployMode = model.DeployModeDocker
	}
	if req.DeployMode != model.DeployModeDocker && req.DeployMode != "systemd" {
		errBody(c, http.StatusBadRequest, "bad_request", "deploy_mode 只许 docker|systemd", nil)
		return
	}
	if req.Tier == "" {
		req.Tier = model.ClusterTierMixed
	}
	spec := model.ClusterSpec{Tier: req.Tier, Shards: req.Shards, ReplicationFactor: req.ReplicationFactor, Nodes: req.Nodes, ScaleNote: model.ClusterScaleAnnotation}
	if err := spec.Validate(); err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_cluster_spec", "集群构成不合法: "+err.Error(), nil)
		return
	}
	// 方案 B 构成闸：vmauth 必带（入口缺位不许成组）。
	authNodes := 0
	for _, n := range spec.Nodes {
		for _, r := range n.Roles {
			if r == model.ClusterRoleAuth {
				authNodes++
			}
		}
	}
	if authNodes == 0 {
		errBody(c, http.StatusUnprocessableEntity, "vmauth_required",
			"集群构成必须带 vmauth 入口：至少一个节点勾选 auth 角色（集群统一入口，部署完自动登记数据源）", nil)
		return
	}
	if strings.TrimSpace(req.VMAuthUsername) == "" || req.VMAuthPassword == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "vmauth 认证用户必填（vmauth_username/vmauth_password）——平台终判经此用户真写/真查", nil)
		return
	}
	// 整群锁一版：四组件版本逐个对账。
	versions := map[string]int64{}
	versionStrs := map[string]string{}
	for _, role := range []string{model.ClusterRoleStorage, model.ClusterRoleInsert, model.ClusterRoleSelect, model.ClusterRoleAuth} {
		key := model.ClusterRoleComponent[role]
		vid, vstr, err := s.resolveClusterVersion(key, req.Version)
		if err != nil {
			errBody(c, http.StatusUnprocessableEntity, "version_not_found", err.Error(), nil)
			return
		}
		versions[key] = vid
		versionStrs[key] = vstr
	}
	actor := repo.AuditActor{ID: &u.ID, Name: u.Username}
	// vmauth 凭据入凭据库（组账只记 credential_id；密码不进模板/组账/日志）。
	credID, err := s.DB.CreateCredential(s.MK.Encrypt, model.CredentialWriteParams{
		Name: "vmauth-" + req.Name, Kind: model.CredentialKindAPIToken, Secret: req.VMAuthUsername + ":" + req.VMAuthPassword,
	}, actor)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", "vmauth 凭据建档失败: "+err.Error(), nil)
		return
	}
	//  硬化④：只读凭据独立建档（用户名 <写用户>-ro、口令服务端随机生成；
	// vmauth.yml 里只给 /select 路由；组数据源挂此凭据供消费侧查询）。
	roRaw := make([]byte, 18)
	if _, rerr := rand.Read(roRaw); rerr != nil {
		errBody(c, http.StatusInternalServerError, "db_error", "只读凭据生成失败", nil)
		return
	}
	roUser, roPass := req.VMAuthUsername+"-ro", hex.EncodeToString(roRaw)
	readCredID, err := s.DB.CreateCredential(s.MK.Encrypt, model.CredentialWriteParams{
		Name: "vmauth-" + req.Name + "-ro", Kind: model.CredentialKindAPIToken, Secret: roUser + ":" + roPass,
	}, actor)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", "vmauth 只读凭据建档失败: "+err.Error(), nil)
		return
	}
	// 组专用模板（构成快照承载体；同名再建自动递增版本——与模板建档同口径）。
	specJSON, _ := json.Marshal(spec)
	specStr := string(specJSON)
	enabled := 1
	desc := "集群直选下单自动建档（" + req.Name + "；整群锁版本 " + req.Version + "）"
	tpl, err := s.DB.CreateDeployPlanTemplate(repo.DptWriteParams{
		Name: "集群-" + req.Name, ClusterSpec: &specStr, Enabled: &enabled, Description: &desc,
	}, actor)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", "组模板建档失败: "+err.Error(), nil)
		return
	}
	gid, err := s.DB.CreateClusterDeployGroup(repo.CreateClusterDeployGroupParams{
		TemplateID: tpl.ID, TemplateName: tpl.Name, TemplateVersion: tpl.Version, Tier: spec.Tier,
		SpecSnapshot: json.RawMessage(specStr), ScaleNote: model.ClusterScaleAnnotation,
		AuthCredentialID: &credID, AuthReadCredentialID: &readCredID, CreatedBy: &u.ID, Actor: actor,
	})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	artifactsRoot, deployRoot := "", "/opt/mibui-testbed"
	if s.Deploy != nil {
		artifactsRoot = s.Deploy.ArtifactsRoot()
		if s.Deploy.DeployRoot() != "" {
			deployRoot = s.Deploy.DeployRoot()
		}
	}
	// vmauth.yml 按构成渲染 → 配置版本（deploy_plan 载体；随 auth 节点单落盘，0600）。
	hosts := []model.Host{}
	for _, n := range spec.Nodes {
		if h, herr := s.DB.GetHost(n.HostID); herr == nil && h != nil {
			hosts = append(hosts, *h)
		}
	}
	authContent := deploy.RenderVMAuthConfigSplit(spec, hosts, req.VMAuthUsername, req.VMAuthPassword, roUser, roPass, s.clusterGroupBase(gid))
	targetID, err := s.DB.EnsureConfigTarget(nil, "deploy_plan", "vmauth.yml", "yaml")
	if err != nil {
		_ = s.DB.MarkClusterGroupFailedPlanning(gid, "vmauth 配置目标建档失败: "+err.Error(), actor)
		errBody(c, http.StatusInternalServerError, "db_error", "vmauth 配置目标建档失败: "+err.Error(), gin.H{"group_id": gid})
		return
	}
	authVersionID, _, err := s.DB.CreateGeneratedVersion(targetID, authContent, "template_yaml", nil,
		json.RawMessage(`{"checks":[{"name":"cluster_render","ok":true,"note":"平台按构成渲染（读写分流自动生成）"}]}`), &u.ID, actor)
	if err != nil {
		_ = s.DB.MarkClusterGroupFailedPlanning(gid, "vmauth 配置版本落库失败: "+err.Error(), actor)
		errBody(c, http.StatusInternalServerError, "db_error", "vmauth 配置版本落库失败: "+err.Error(), gin.H{"group_id": gid})
		return
	}
	planner := &deploy.ClusterPlanner{DB: s.DB, ArtifactsRoot: artifactsRoot}
	if req.DeployMode == model.DeployModeDocker {
		planner.DockerKeys = map[string]bool{}
		for k := range versions {
			planner.DockerKeys[k] = true
		}
	}
	plan, perr := planner.Plan(tpl, req.ExecMode, req.Artifacts, versions, deployRoot, gid, s.clusterGroupBase(gid))
	if perr != nil {
		_ = s.DB.MarkClusterGroupFailedPlanning(gid, perr.Error(), actor)
		s.emitClusterGroupEvent(gid, "cluster_group_plan_failed", "error",
			fmt.Sprintf("集群部署组 %d 规划失败（整组不下发；集群 %s）", gid, req.Name), perr.Error())
		errBody(c, http.StatusUnprocessableEntity, "cluster_group_plan_failed", perr.Error(),
			gin.H{"group_id": gid, "failures": planFailuresView(perr)})
		return
	}
	params := s.clusterOrderParams(gid, tpl, plan, &u.ID, actor, authVersionID, req.DeployMode)
	ids, replays, aerr := s.DB.CreateOrdersAtomic(params)
	if aerr != nil {
		_ = s.DB.MarkClusterGroupFailedPlanning(gid, "整组建单事务失败（全组回滚，零订单落库）: "+aerr.Error(), actor)
		errBody(c, http.StatusInternalServerError, "db_error", "整组建单事务失败（全组回滚）: "+aerr.Error(), nil)
		return
	}
	if err := s.DB.BindClusterGroupOrders(gid, ids, actor); err != nil {
		_ = s.DB.MarkClusterGroupFailedPlanning(gid, fmt.Sprintf("组绑定失败（订单 %v 已落库，人工对账）: %v", ids, err), actor)
		errBody(c, http.StatusInternalServerError, "db_error", "组绑定失败: "+err.Error(), gin.H{"order_ids": ids})
		return
	}
	for i, id := range ids {
		if !replays[i] && s.Deploy != nil {
			s.Deploy.Enqueue(id)
		}
	}
	g, _ := s.DB.GetClusterDeployGroup(gid)
	s.emitClusterGroupEvent(gid, "cluster_group_dispatched", "info",
		fmt.Sprintf("集群部署组 %d 已整组下发（集群：%s，%d 节点）", gid, req.Name, len(plan.Nodes)),
		fmt.Sprintf("构成 分片 %d / 数据存 %d 份 / 整群锁版本 %s（%s）/ 通道 %s；vmauth 入口凭据档案 #%d；逐节点订单：%s。%s",
			spec.Shards, spec.ReplicationFactor, req.Version, versionStrs, req.DeployMode, credID, joinInt64(ids, "、"), model.ClusterScaleAnnotation))
	c.JSON(http.StatusCreated, gin.H{
		"data": g, "orders": ids, "idempotent_replays": nonNilFalse(replays), "plan": plan,
		"generated_at": nowMs(),
		"note":         "整组下发：逐节点订单复用既有 install 链；全部成功后 POST /api/cluster-deploy-groups/:id/verdict 终判（含经 vmauth 真写/真查）；整群回滚 POST /api/cluster-deploy-groups/:id/rollback",
	})
}

// handleRollbackClusterGroup POST /api/cluster-deploy-groups/:id/rollback（集群：整群一个动作）。
// 逐成员（组订单 targets 的主机×组件）按既有一键退役同链建 uninstall 单（数据默认保留）。
//  落账口径（化身解析三面统一）：逐对先以行集聚合判本组化身在场性——
//   - 化身行已全部不在场 → 该对已覆盖（already_gone），不记失败、不必建单；
//   - 化身行在场且建单成功 → 已覆盖；
//   - 化身行在场但未建出单 → 残留（residual）：逐对点名，组账落 rollback_incomplete、
//     不许落 rolled_back，处置后可再次整群回滚收尾；
//   - 全部成员对已覆盖（含全对 already_gone 的零新单情形）→ 组账迁 rolled_back。
func (s *Server) handleRollbackClusterGroup(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	if s.Deploy == nil {
		errBody(c, http.StatusServiceUnavailable, "engine_unavailable", "部署引擎未装配，无法整群回滚", nil)
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "集群组 ID 非法", nil)
		return
	}
	g, err := s.DB.GetClusterDeployGroup(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if g == nil {
		errBody(c, http.StatusNotFound, "not_found", "集群部署组不存在", nil)
		return
	}
	switch g.Status {
	case model.ClusterGroupDispatched, model.ClusterGroupVerdictGreen, model.ClusterGroupVerdictNongreen, model.ClusterGroupRollbackIncomplete:
	default:
		errBody(c, http.StatusUnprocessableEntity, "group_not_rollbackable",
			fmt.Sprintf("集群组 %d 状态 %s：未整组下发或已回滚，无可回滚对象", id, g.Status), nil)
		return
	}
	// 大动作前自动备份（与生命周期大动作同闸：真失败即拦整群回滚；
	// 已按设置关闭=跳过不拦——2026-12-05 缺省关口径下不许把回滚堵死）。
	if s.Backups != nil {
		if _, berr := s.Backups.PreActionBackup(fmt.Sprintf("集群组 %d 整群回滚", id), repo.AuditActor{ID: &u.ID, Name: u.Username}); berr != nil && !errors.Is(berr, backupsvc.ErrPreActionDisabled) {
			errBody(c, http.StatusServiceUnavailable, "pre_action_backup_failed", "整群回滚前自动备份失败，动作已拦截："+berr.Error(), nil)
			return
		}
	}
	// 成员枚举：组内逐节点订单 targets 的（主机 × 组件）集合（去重、定序）。
	type member struct {
		HostID int64
		Key    string
	}
	seen := map[member]bool{}
	members := []member{}
	for _, oid := range g.OrderIDs {
		o, oerr := s.DB.GetOrder(oid)
		if oerr != nil || o == nil {
			continue
		}
		var plan model.OrderTargetPlan
		if json.Unmarshal(o.Targets, &plan) != nil {
			continue
		}
		for _, hid := range plan.HostIDs {
			for _, k := range plan.ResolvedKeys {
				m := member{HostID: hid, Key: k}
				if !seen[m] {
					seen[m] = true
					members = append(members, m)
				}
			}
		}
	}
	sort.Slice(members, func(i, j int) bool {
		if members[i].HostID != members[j].HostID {
			return members[i].HostID < members[j].HostID
		}
		return members[i].Key < members[j].Key
	})
	groupBase := g.IsolationBase
	retireIDs := []int64{}
	residuals := []model.ClusterRollbackResidual{}
	alreadyGone := []gin.H{}
	for _, m := range members {
		comp, cerr := s.DB.GetComponentByKey(m.Key)
		if cerr != nil || comp == nil {
			residuals = append(residuals, model.ClusterRollbackResidual{HostID: m.HostID, ComponentKey: m.Key,
				Reason: fmt.Sprintf("组件 %s 不在注册表，无法解析化身行", m.Key)})
			continue
		}
		rows, rerr := deploy.ResolvePairRows(s.DB, m.HostID, comp.ID)
		if rerr != nil {
			residuals = append(residuals, model.ClusterRollbackResidual{HostID: m.HostID, ComponentKey: m.Key,
				Reason: "实例行集读取失败：" + rerr.Error()})
			continue
		}
		incLive, _, _ := rows.Incarnation(m.Key, groupBase)
		if len(incLive) == 0 {
			// 本组化身行已全部不在场（先行退役/先行回滚）——该对已覆盖，
			// 不记失败、不冒充新执行（他组落位行/基础行不归本组处置）。
			alreadyGone = append(alreadyGone, gin.H{"host_id": m.HostID, "component_key": m.Key})
			continue
		}
		rid, rerr2 := s.createClusterMemberRetire(u, id, m.HostID, m.Key)
		if rerr2 != nil {
			residuals = append(residuals, model.ClusterRollbackResidual{HostID: m.HostID, ComponentKey: m.Key,
				InstanceIDs: deploy.InstanceIDsOf(incLive), Reason: rerr2.Error()})
			continue
		}
		retireIDs = append(retireIDs, rid)
	}
	actor := repo.AuditActor{ID: &u.ID, Name: u.Username}
	failures := make([]gin.H, 0, len(residuals))
	for _, r := range residuals {
		failures = append(failures, gin.H{"host_id": r.HostID, "component_key": r.ComponentKey, "reason": r.Reason})
	}
	if len(residuals) > 0 {
		if err := s.DB.MarkClusterGroupRollbackIncomplete(id, retireIDs, residuals, actor); err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", "回滚单已建但组账迁移失败（人工对账）: "+err.Error(),
				gin.H{"retire_order_ids": retireIDs, "residuals": residuals})
			return
		}
		s.emitClusterGroupEvent(id, "cluster_group_rollback", "warn",
			fmt.Sprintf("集群部署组 %d 整群回滚未竟（%d 张退役单，%d 对残留）", id, len(retireIDs), len(residuals)),
			fmt.Sprintf("残留成员对的本组化身行仍在场且未建出退役单，逐对点名见回执 residuals；组账落 rollback_incomplete、未落 rolled_back"))
		c.JSON(http.StatusAccepted, gin.H{
			"data":         gin.H{"group_id": id, "retire_order_ids": retireIDs, "residuals": residuals, "failures": failures, "already_gone": alreadyGone},
			"generated_at": nowMs(),
			"note":         "整群回滚未竟：残留成员对已逐对点名（residuals），组账落 rollback_incomplete、未落 rolled_back；已建退役单照常入队执行，处置残留后可再次整群回滚收尾",
		})
		return
	}
	if err := s.DB.MarkClusterGroupRolledBack(id, retireIDs, actor); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", "回滚单已建但组账迁移失败（人工对账）: "+err.Error(),
			gin.H{"retire_order_ids": retireIDs, "failures": failures})
		return
	}
	note := "整群回滚=逐成员退役单整批入队（停服→删单元/容器→实例销账，数据保留）；进度逐单查 deploy-orders"
	if len(retireIDs) == 0 {
		note = "成员实例已全部不在场（本组化身行均已退役），无新退役单——组账落 rolled_back，不冒充新执行"
	}
	s.emitClusterGroupEvent(id, "cluster_group_rollback", "warn",
		fmt.Sprintf("集群部署组 %d 整群回滚已下单（%d 张退役单）", id, len(retireIDs)),
		fmt.Sprintf("退役单：%s；数据默认保留（purge_data=false）；成员已不在场对：%v", joinInt64(retireIDs, "、"), alreadyGone))
	c.JSON(http.StatusAccepted, gin.H{
		"data":         gin.H{"group_id": id, "retire_order_ids": retireIDs, "failures": failures, "already_gone": alreadyGone},
		"generated_at": nowMs(),
		"note":         note,
	})
}

// createClusterMemberRetire 集群成员退役建单（与一键退役同一链：ResolveRetirePreview →
// 计划解析 → UninstallChannelModes → uninstall 订单；禁第二套卸载实现）。
func (s *Server) createClusterMemberRetire(u *model.UserAuth, groupID, hostID int64, key string) (int64, error) {
	pv, err := s.Deploy.ResolveRetirePreviewForPlan(hostID, key,
		&model.OrderTargetPlan{ClusterBase: s.clusterGroupBase(groupID)})
	if err != nil {
		return 0, err
	}
	if pv.Blocked != "" {
		return 0, fmt.Errorf("%s", pv.Blocked)
	}
	resolved, err := (&deploy.PlanResolver{DB: s.DB}).ResolvePlan([]string{key}, nil, nil, []int64{hostID})
	if err != nil {
		return 0, err
	}
	keys := deploy.LifecycleOrderKeys(resolved, []string{key})
	if len(keys) == 0 {
		return 0, fmt.Errorf("计划解析后无请求组件")
	}
	modes, err := deploy.UninstallChannelModes(s.DB, keys, resolved.Hosts, resolved)
	if err != nil {
		return 0, err
	}
	// ：隔离组的通道以 scoped 预览为准——UninstallChannelModes 的无序单查
	// 会取到同主机存量行（通道可能不同），退役通道错了执行链全错。
	if s.clusterGroupBase(groupID) > 0 && deploy.IsClusterComponentKey(key) {
		if pv.Channel == model.DeployModeDocker {
			modes[key] = model.DeployModeDocker
		} else {
			delete(modes, key)
		}
	}
	notes := []string{
		fmt.Sprintf("集群部署组 %d 整群回滚成员退役（整群一个动作，逐成员一单）：停服务→删单元/容器→清平台托管文件；数据目录默认保留（purge_data=false）。", groupID),
		"执行成功实例置 undeployed、链路图节点同步移除、配置目标退出纳管（历史版本与审计保留）。",
	}
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeUninstall, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{key}, ResolvedKeys: keys, AutoAdded: []string{},
		HostIDs: []int64{hostID}, Components: resolved.Components, Notes: notes,
		ClusterBase: s.clusterGroupBase(groupID), ClusterGroupID: groupID,
	}
	if len(modes) > 0 {
		plan.DeployModes = modes
	}
	// ：隔离组退役 plan_hash 必须带隔离基——同主机同组件的两组退役计划
	// 内容同构，哈希不分会撞幂等回放（活验实锤：后回滚一组被先回滚一组的
	// 终态退役单挡回）。退役对象是本组落位，哈希按落位区分才是同义反复。
	planHash := resolved.PlanHash
	if plan.ClusterBase > 0 {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s|cluster-base:%d", resolved.PlanHash, plan.ClusterBase)))
		planHash = hex.EncodeToString(sum[:])
	}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(deploy.BuildOrderSteps(model.OrderTypeUninstall, keys, resolved.Hosts, func(k string) string { return deploy.ChannelFor(&plan, k) }))
	orderID, replay, err := s.DB.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeUninstall, PlanHash: planHash,
		Targets: targets, Steps: steps, CreatedBy: &u.ID,
		Actor: repo.AuditActor{ID: &u.ID, Name: u.Username},
	})
	if err != nil {
		return 0, err
	}
	if replay {
		//  引擎回放面：组回滚不得拿历史退役单 id 冒充执行——按实机账面裁决。
		// 呈现面守卫（ResolveRetirePreview Blocked）不动；此处只修回放消费面：
		//   在途单（queued/running）→ 幂等语义不变，返回既有单（已在执行）；
		//   终态单 + 成员实机在场 → 真建新单（幂等键=plan_hash#实机纪元）并入队真执行；
		//   终态单 + 成员账面已不在场 → 如实报错（无物可退役，进 failures，不冒充）。
		// 同实机纪元键命中且已终态 → 如实报错（须先处置既有单——续装或人工——不重复建单冒充）。
		existing, _ := s.DB.GetLatestOrderByPlanHash(planHash)
		if existing == nil {
			return 0, fmt.Errorf("幂等回放命中但订单不可读（plan_hash=%.16s…）——如实报错，不冒充执行", planHash)
		}
		if existing.Status == model.OrderQueued || existing.Status == model.OrderRunning {
			return existing.ID, nil
		}
		gate, gerr := deploy.RetireReplayGate(s.DB, &plan)
		if gerr != nil {
			return 0, gerr
		}
		if gate.Replay {
			return 0, fmt.Errorf("成员实机账面已不在场（与历史退役单 #%d 效果一致）——无物可退役，如实报错不冒充", existing.ID)
		}
		gOrderID, gReplay, gerr := s.DB.CreateOrder(repo.CreateOrderParams{
			OrderType: model.OrderTypeUninstall, PlanHash: planHash,
			IdempotencyKey: deploy.GatedIdempotencyKey(planHash, gate.Epoch, gate.BoundInstanceIDs),
			Targets:        targets, Steps: steps, CreatedBy: &u.ID,
			Actor: repo.AuditActor{ID: &u.ID, Name: u.Username},
		})
		if gerr != nil {
			return 0, gerr
		}
		orderID = gOrderID
		if gReplay {
			// 同实机纪元已有单：在途（并发抢建，由抢建方入队）→ 认此单；已终态（既有失败单等）
			// → 如实报错要求先处置，不拿终态单 id 冒充「已下单」。
			gExisting, _ := s.DB.GetOrder(gOrderID)
			if gExisting == nil {
				return 0, fmt.Errorf("同实机纪元订单 #%d 不可读——如实报错，不冒充执行", gOrderID)
			}
			if gExisting.Status != model.OrderQueued && gExisting.Status != model.OrderRunning {
				return 0, fmt.Errorf("同实机纪元已有终态退役单 #%d（状态 %s）——须先处置该单（续装或人工）再整群回滚，不重复建单冒充", gOrderID, gExisting.Status)
			}
			return gOrderID, nil
		}
		if s.Deploy != nil {
			s.Deploy.Enqueue(orderID)
		}
		return orderID, nil
	}
	if !replay && s.Deploy != nil {
		s.Deploy.Enqueue(orderID)
	}
	return orderID, nil
}

// clusterVMAuthWriteRead 经组内 vmauth 入口真写/真查（终判附加条件的执行体）：
// 写 POST /insert/0/prometheus/api/v1/import/prometheus 一条探针指标 →
// 查 GET /select/0/prometheus/api/v1/query 同指标 → 查到值才算过。
// 全程带组凭据 Basic 认证（凭据经 DecryptWithAudit 解密、只驻内存）。
func (s *Server) clusterVMAuthWriteRead(ctx context.Context, g *model.ClusterDeployGroup, spec *model.ClusterSpec, hosts []model.Host, u *model.UserAuth) (bool, string) {
	hi := map[int64]model.Host{}
	for _, h := range hosts {
		hi[h.ID] = h
	}
	authIP := ""
	for _, n := range spec.Nodes {
		for _, r := range n.Roles {
			if r == model.ClusterRoleAuth {
				if h, ok := hi[n.HostID]; ok {
					authIP = h.MgmtIP
				}
			}
		}
	}
	if authIP == "" {
		return false, "组内无可达的 vmauth 节点主机（auth 角色节点主机档案缺失）"
	}
	decryptPair := func(credID int64) (string, string, string) {
		full, err := s.DB.GetCredentialFullByID(credID)
		if err != nil || full == nil {
			return "", "", "vmauth 入口凭据档案不可读"
		}
		plain, err := s.MK.DecryptWithAudit(s.DB, &u.ID, u.Username, model.AuditTargetCredential,
			strconv.FormatInt(credID, 10), full.SecretEnc)
		if err != nil {
			return "", "", "vmauth 入口凭据解密失败"
		}
		usr, pwd, found := strings.Cut(string(plain), ":")
		if !found {
			return "", "", "vmauth 入口凭据形态异常（应为 user:pass）"
		}
		return usr, pwd, ""
	}
	user, pass, derr := decryptPair(*g.AuthCredentialID)
	if derr != "" {
		return false, derr
	}
	// ：查询腿优先用组只读凭据（写/查分用户）；旧组无分用户时沿用组凭据。
	readUser, readPass := user, pass
	if g.AuthReadCredentialID != nil {
		if ru, rp, rerr := decryptPair(*g.AuthReadCredentialID); rerr == "" {
			readUser, readPass = ru, rp
		}
	}
	base := fmt.Sprintf("http://%s:%d", authIP, deploy.ClusterPort(g.IsolationBase, 8427))
	client := &http.Client{Timeout: 12 * time.Second}
	metric := fmt.Sprintf("mibui_cluster_probe{group=\"%d\"}", g.ID)
	tsMs := time.Now().UnixMilli()
	writeBody := fmt.Sprintf("%s 1 %d\n", metric, tsMs)
	wreq, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/insert/0/prometheus/api/v1/import/prometheus", strings.NewReader(writeBody))
	wreq.SetBasicAuth(user, pass)
	wresp, err := client.Do(wreq)
	if err != nil {
		return false, "经 vmauth 写入请求失败: " + err.Error()
	}
	_, _ = io.Copy(io.Discard, wresp.Body)
	_ = wresp.Body.Close()
	if wresp.StatusCode/100 != 2 {
		return false, fmt.Sprintf("经 vmauth 写入被拒（HTTP %d）——认证或后端写入面异常", wresp.StatusCode)
	}
	// 查回用 query_range 锚定写入时刻的窗口轮询（上限约 40 秒）：活体实证
	// （2026-11-25 组 5）即时查询会漏读——样本时间戳由接收端主机时钟打，
	// 与平台时钟有数秒偏差，且写入到可查有秒级可见延迟；即时查询的 5 分钟
	// 回看窗口与短重试都曾把已落库的探针判成未见。窗口两端放宽只容忍时钟
	// 偏差与可见延迟，判过仍以真查回该组探针值为准，不放宽事实标准。
	startSec := tsMs/1000 - 120
	deadline := time.Now().Add(40 * time.Second)
	for {
		q := neturl.Values{
			"query": {metric},
			"start": {strconv.FormatInt(startSec, 10)},
			"end":   {strconv.FormatInt(time.Now().Unix()+180, 10)},
			"step":  {"30"},
		}
		rreq, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/select/0/prometheus/api/v1/query_range?"+q.Encode(), nil)
		rreq.SetBasicAuth(readUser, readPass)
		rresp, err := client.Do(rreq)
		if err != nil {
			return false, "经 vmauth 查询请求失败: " + err.Error()
		}
		body, _ := io.ReadAll(io.LimitReader(rresp.Body, 1<<20))
		_ = rresp.Body.Close()
		if rresp.StatusCode/100 != 2 {
			return false, fmt.Sprintf("经 vmauth 查询被拒（HTTP %d）", rresp.StatusCode)
		}
		var out struct {
			Status string `json:"status"`
			Data   struct {
				Result []struct {
					Values [][2]any `json:"values"`
				} `json:"result"`
			} `json:"data"`
		}
		if json.Unmarshal(body, &out) == nil && out.Status == "success" {
			for _, r := range out.Data.Result {
				if len(r.Values) > 0 {
					return true, fmt.Sprintf("经 vmauth（%s:%d）真写探针指标并查回（group=%d）", authIP, deploy.ClusterPort(g.IsolationBase, 8427), g.ID)
				}
			}
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(3 * time.Second)
	}
	return false, "经 vmauth 写入成功但 40 秒内查询未见探针指标（数据未通或落库延迟超限）"
}

// handleListClusterGroups GET /api/cluster-deploy-groups?template_id=
func (s *Server) handleListClusterGroups(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	tid, _ := strconv.ParseInt(c.Query("template_id"), 10, 64)
	groups, err := s.DB.ListClusterDeployGroups(tid)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	for i := range groups {
		s.attachClusterProgress(&groups[i])
	}
	dataTime, _ := s.DB.TableDataTime("cluster_deploy_groups")
	c.JSON(http.StatusOK, gin.H{"data": groups, "total": len(groups),
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "集群部署组账（②按组下发/③集群级终判结论可查可追溯；verdict 含三条件逐项+逐节点探针回执）"})
}

// handleGetClusterGroup GET /api/cluster-deploy-groups/:id
func (s *Server) handleGetClusterGroup(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "集群组 ID 非法", nil)
		return
	}
	g, err := s.DB.GetClusterDeployGroup(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if g == nil {
		errBody(c, http.StatusNotFound, "not_found", "集群部署组不存在", nil)
		return
	}
	s.attachClusterProgress(g)
	dataTime, _ := s.DB.TableDataTime("cluster_deploy_groups")
	c.JSON(http.StatusOK, gin.H{"data": g, "generated_at": nowMs(), "data_time": dataTimeOut(dataTime)})
}

// emitClusterGroupEvent 集群组事件落事件中心（platform_events；ref_type=cluster_deploy_group）。
// 落库失败只记日志——事件面故障不改写组账事实。
func (s *Server) emitClusterGroupEvent(groupID int64, kind, severity, title, detail string) {
	if _, err := s.DB.InsertPlatformEvent(repo.PlatformEvent{
		Kind: kind, Severity: severity, Title: title, Detail: detail,
		Source: "deploy", RefType: "cluster_deploy_group", RefID: &groupID,
	}); err != nil {
		log.Printf("[cluster] 组 %d 事件 %s 落库失败: %v", groupID, kind, err)
	}
}

// ---- 小工具 ----

func planFailuresView(err error) []gin.H {
	pe, ok := err.(*deploy.ClusterPlanError)
	out := []gin.H{}
	if !ok {
		return append(out, gin.H{"node_index": -1, "host_id": 0, "reason": err.Error()})
	}
	for _, f := range pe.Failures {
		out = append(out, gin.H{"node_index": f.NodeIndex, "host_id": f.HostID, "reason": f.Reason})
	}
	return out
}

func flagsView(flags map[string]string) string {
	if len(flags) == 0 {
		return "{}"
	}
	keys := make([]string, 0, len(flags))
	for k := range flags {
		keys = append(keys, k)
	}
	// 定序输出（回执可读、稳定）
	sortStrings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+flags[k])
	}
	return strings.Join(parts, " ")
}

func joinInt64(ids []int64, sep string) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	return strings.Join(parts, sep)
}

func sortStrings(ss []string) {
	for i := 1; i < len(ss); i++ {
		for j := i; j > 0 && ss[j] < ss[j-1]; j-- {
			ss[j], ss[j-1] = ss[j-1], ss[j]
		}
	}
}

func nonNilFalse(replays []bool) []bool {
	out := make([]bool, len(replays))
	copy(out, replays)
	return out
}

func strPtr(raw json.RawMessage) *string {
	if len(raw) == 0 {
		return nil
	}
	s := string(raw)
	return &s
}

func mustJSONCluster(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func conditionSummary(v *model.ClusterVerdict) string {
	parts := make([]string, 0, len(v.Conditions))
	for _, key := range []string{model.ClusterCondQuorum, model.ClusterCondShardCover, model.ClusterCondReplicaOK} {
		if cond, ok := v.Conditions[key]; ok {
			mark := "✗"
			if cond.OK {
				mark = "✓"
			}
			parts = append(parts, key+"="+mark+"（"+cond.Detail+"）")
		}
	}
	return strings.Join(parts, "；")
}

func verdictNoteShort(v *model.ClusterVerdict) string {
	if v.Overall == "green" {
		return "整组可用"
	}
	return "不涂绿"
}
