// nightingale_group.go —— 夜莺成组部署建单 API（ 第 29 组件线 2026-11-27）：
// MySQL＋Redis 与夜莺成组一单部署——同单下发（单 compose 工程三服务）、整组回滚（任一失败
// 整组回收，不留半成品）。本端点是夜莺 install 的唯一建单入口：组参数（新管理员口令凭据、
// MySQL 口令凭据、VM 数据源快照）在此落凭据库与计划规格，执行面复用既有 install 订单链
// （组 compose/镜像拉验/健康/改密/登记在 service/deploy/nightingale.go，禁第二套执行实现）。
//
// 凭据纪律：admin_password/mysql_password 只落凭据档案（credentials），计划规格只存凭据 ID
// 引用；审计/回执/日志禁口令材料（SPEC 10.4.2 同口径）。
package api

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

// nightingaleDefaultAdminPassword 引用部署侧定版常量（官方 v9.4.0 发布物 initsql 实物口径；
// 单一事实源在 service/deploy，禁两处漂移）。
var nightingaleDefaultAdminPassword = deploy.NightingaleDefaultAdminPassword

type nightingaleGroupRequest struct {
	Name           string `json:"name"`             // 组名（凭据命名与审计；可空=按主机名派生）
	HostID         int64  `json:"host_id"`          // 目标主机（成组单=一台一单）
	VersionID      int64  `json:"version_id"`       // 夜莺钉定版本（component_versions.id）
	AdminUsername  string `json:"admin_username"`   // 夜莺超管账号名（空=root）
	AdminPassword  string `json:"admin_password"`   // 新管理员口令（必填；禁与官方默认口令相同）
	MySQLPassword  string `json:"mysql_password"`   // 组 MySQL 口令（空=平台随机生成）
	VMDataSourceID int64  `json:"vm_datasource_id"` // 平台 VM 数据源（空=恰一个 victoriametrics 数据源时自动解析）
	ExecMode       string `json:"exec_mode"`        // dry_run|execute（缺省 dry_run）
	// DeployMode 部署模式（2026-12-11 用户令补）：空/docker=成组整组；systemd=官方
	// n9e 二进制 systemd 通道，外接已有 MySQL/Redis（下四项必填面见建单闸）。
	DeployMode    string `json:"deploy_mode"`
	MySQLAddr     string `json:"mysql_addr"`     // systemd 模式外接 MySQL host:port
	MySQLUser     string `json:"mysql_user"`     // systemd 模式 MySQL 账号（空=n9e）
	MySQLDB       string `json:"mysql_db"`       // systemd 模式库名（空=n9e）
	RedisAddr     string `json:"redis_addr"`     // systemd 模式外接 Redis host:port
	RedisPassword string `json:"redis_password"` // systemd 模式 Redis 口令（可空）
	Companion     *bool  `json:"companion"`      // systemd 模式隐藏伴生 MySQL/Redis（空/true=伴生关联部署；false=外接已有库）
}

// handleCreateNightingaleGroup POST /api/nightingale-deploy-groups。
func (s *Server) handleCreateNightingaleGroup(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	if s.Deploy == nil {
		errBody(c, http.StatusServiceUnavailable, "engine_unavailable", "部署引擎未装配（夜莺成组建单不可用）", nil)
		return
	}
	var req nightingaleGroupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	if req.HostID <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "host_id 必填（夜莺成组单=一台一单）", nil)
		return
	}
	if req.VersionID <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "version_id 必填（夜莺版本须钉定）", nil)
		return
	}
	if req.ExecMode == "" {
		req.ExecMode = model.ExecModeDryRun
	}
	if req.ExecMode != model.ExecModeDryRun && req.ExecMode != model.ExecModeExec {
		errBody(c, http.StatusBadRequest, "bad_request", "exec_mode 只许 dry_run|execute", nil)
		return
	}
	actor := repo.AuditActor{ID: &u.ID, Name: u.Username}
	// 主机在管闸（未纳管/已退役不许进部署计划）。
	h, err := s.DB.GetHost(req.HostID)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if h == nil {
		errBody(c, http.StatusUnprocessableEntity, "host_not_managed",
			fmt.Sprintf("主机不在册（host_id=%d）——未纳管主机不许被部署计划引用", req.HostID), nil)
		return
	}
	mode := req.DeployMode
	if mode == "" {
		mode = model.DeployModeDocker
	}
	if mode != model.DeployModeDocker && mode != model.DeployModeSystemd {
		errBody(c, http.StatusUnprocessableEntity, "deploy_mode_invalid", "deploy_mode 只许 docker|systemd", nil)
		return
	}
	systemdMode := mode == model.DeployModeSystemd
	companion := systemdMode && (req.Companion == nil || *req.Companion)
	if companion {
		req.MySQLAddr = "127.0.0.1:3306"
		req.RedisAddr = "127.0.0.1:6379"
	}
	if systemdMode && !companion {
		if strings.TrimSpace(req.MySQLAddr) == "" || strings.TrimSpace(req.RedisAddr) == "" {
			errBody(c, http.StatusUnprocessableEntity, "external_db_required",
				"systemd 二进制模式外接已有 MySQL/Redis：mysql_addr 与 redis_addr 必填（host:port）", nil)
			return
		}
		if req.MySQLPassword == "" {
			errBody(c, http.StatusUnprocessableEntity, "external_db_required",
				"systemd 二进制模式须提供外接 MySQL 账号口令 mysql_password（走凭据库，不进计划原文）", nil)
			return
		}
	}
	// 通道闸：成组=docker 通道（组伴生 mysql/redis 以容器定版模板成组下发）；
	// systemd 二进制模式不经 docker，不查 docker 状态。
	if !systemdMode || companion {
		if blocked := s.dockerStateGate([]int64{req.HostID}, true); len(blocked) > 0 {
			errBody(c, http.StatusUnprocessableEntity, "docker_state_blocked",
				"目标主机 docker 状态不满足成组通道要求："+strings.Join(blocked, "；"), gin.H{"hosts": blocked})
			return
		}
	}
	// 组件在册闸（组件缺位=种子未同步，先于口令/数据源校验显形）。
	comp, err := s.DB.GetComponentByKey("nightingale")
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if comp == nil {
		errBody(c, http.StatusUnprocessableEntity, "component_missing", "组件 nightingale 不在注册表（种子未同步？）", nil)
		return
	}
	// 口令闸：新管理员口令必填、禁与官方默认口令相同、长度下限。
	newAdminPass := req.AdminPassword
	if len(newAdminPass) < 8 {
		errBody(c, http.StatusUnprocessableEntity, "weak_password",
			"新管理员口令长度须 ≥ 8（首次部署必须改掉官方默认口令，未改不算部署完成）", nil)
		return
	}
	if newAdminPass == nightingaleDefaultAdminPassword {
		errBody(c, http.StatusUnprocessableEntity, "default_password_rejected",
			"新管理员口令禁用官方默认口令（首次部署必须改掉默认口令）", nil)
		return
	}
	// 组名（默认 host-<id>；凭据档名据此派生——同主机同组名即同组，MySQL 凭据复用
	// 的锚点）。
	groupName := strings.TrimSpace(req.Name)
	if groupName == "" {
		groupName = "host-" + strconv.FormatInt(req.HostID, 10)
	}
	// 组 MySQL 口令：显式传值优先；空=平台随机生成——但同一主机已有存量夜莺组凭据
	// 时复用存量（F-B1：keep_data 重装新生成口令与存量 MySQL 数据旧口令对不上、
	// n9e 报 1045 崩溃循环；存量复用在数据被清时同样一致——新库按该口令建账号）。
	mysqlPass := req.MySQLPassword
	mysqlReused := false
	var mysqlCredID int64
	if mysqlPass == "" && (!systemdMode || companion) {
		if id, found := s.reuseNightingaleMySQLCredential("nightingale-mysql-" + groupName); found {
			mysqlCredID = id
			mysqlReused = true
		} else {
			mysqlPass, err = randomPassword(24)
			if err != nil {
				errBody(c, http.StatusInternalServerError, "internal", "随机口令生成失败: "+err.Error(), nil)
				return
			}
		}
	}
	// VM 数据源解析：显式 id 或恰一个 victoriametrics 数据源自动解析；URL 回环地址拒绝
	//（夜莺侧登记做真实连通性检查，回环地址必然失败——建单期就拦，不留到部署期才显形）。
	vm, err := s.resolveVMDataSource(req.VMDataSourceID)
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "vm_datasource_invalid", err.Error(), nil)
		return
	}
	// 组伴生镜像摘要锁定闸（mysql/redis，docker 成组专用）：digestfill 回填前整组拒绝。
	if !systemdMode || companion {
		if pending := deploy.NightingaleGroupImageLocksPending(); len(pending) > 0 {
			errBody(c, http.StatusUnprocessableEntity, "group_image_digest_pending",
				"夜莺成组伴生镜像摘要未锁定（"+strings.Join(pending, "、")+"）——digestfill 实拉回填前整组不许部署（SPEC 10.1.0）",
				gin.H{"pending": pending})
			return
		}
	}
	// 版本钉定闸：版本归属夜莺且已锁定（digest_pending=1 → docker 建单闸拒绝）。
	pin, err := s.DB.GetVersionByID(comp.ID, req.VersionID)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if pin == nil {
		errBody(c, http.StatusUnprocessableEntity, "version_not_found",
			fmt.Sprintf("夜莺版本不存在或不归属该组件（version_id=%d）", req.VersionID), nil)
		return
	}
	if pin.DigestPending != 0 {
		errBody(c, http.StatusUnprocessableEntity, "no_locked_image",
			fmt.Sprintf("夜莺版本 %s 尚未锁定镜像摘要（digest_pending）——digestfill 回填前无锁定镜像不许部署", pin.Version), nil)
		return
	}
	// 凭据落档（口令不进计划/审计/回执；计划规格只存 ID 引用）。
	adminCredID, err := s.DB.CreateCredential(s.MK.Encrypt, model.CredentialWriteParams{
		Name: "nightingale-admin-" + groupName, Kind: model.CredentialKindAPIToken, Secret: newAdminPass,
	}, actor)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", "管理员口令凭据建档失败: "+err.Error(), nil)
		return
	}
	if !mysqlReused {
		mysqlCredID, err = s.DB.CreateCredential(s.MK.Encrypt, model.CredentialWriteParams{
			Name: "nightingale-mysql-" + groupName, Kind: model.CredentialKindAPIToken, Secret: mysqlPass,
		}, actor)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", "MySQL 口令凭据建档失败: "+err.Error(), nil)
			return
		}
	}
	var redisCredID int64
	if systemdMode && req.RedisPassword != "" {
		redisCredID, err = s.DB.CreateCredential(s.MK.Encrypt, model.CredentialWriteParams{
			Name: "nightingale-redis-" + groupName, Kind: model.CredentialKindAPIToken, Secret: req.RedisPassword,
		}, actor)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", "Redis 口令凭据建档失败: "+err.Error(), nil)
			return
		}
	}
	// n9e 部署配置（cred:// 引用 MySQL 口令；首启自动建表口径写明；内嵌 TSDB 关闭）。
	// 载体文件名 nightingale-config.toml（deploy_plan 目标按文件名全局唯一定位；config.toml 已被
	// categraf 占用——prometheus/prometheus-server.yml 同先例）；目标机落盘路径仍是
	// etc/nightingale/config.toml（组 compose 挂载 /app/etc/config.toml）。
	configContent := nightingaleDeployConfig(mysqlCredID, groupName)
	if systemdMode {
		configContent = nightingaleSystemdConfig(mysqlCredID, redisCredID, groupName, req)
	}
	targetID, err := s.DB.EnsureConfigTarget(nil, "deploy_plan", "nightingale-config.toml", "toml")
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", "夜莺配置目标建档失败: "+err.Error(), nil)
		return
	}
	configVersionID, _, err := s.DB.CreateGeneratedVersion(targetID, configContent, "template_yaml", nil,
		json.RawMessage(`{"checks":[{"name":"nightingale_group_render","ok":true,"note":"平台按成组规格渲染（MySQL DSN cred:// 引用；首启自动建表；无人工 SQL 环节）"}]}`), &u.ID, actor)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", "夜莺配置版本落库失败: "+err.Error(), nil)
		return
	}
	// 计划解析（与 preview/建单共用同一解析器；通道校验、docker 建单闸同源不绕过）。
	resolved, err := (&deploy.PlanResolver{DB: s.DB}).ResolvePlan([]string{"nightingale"},
		map[string]int64{"nightingale": req.VersionID}, nil, []int64{req.HostID})
	if err != nil {
		s.renderUserError(c, err)
		return
	}
	planMode, planModes, merr := deploy.ValidateDeployModes(resolved, mode, nil)
	if merr != nil {
		s.renderUserError(c, merr)
		return
	}
	deployRoot := "/opt/mibui-testbed"
	if s.Deploy.DeployRoot() != "" {
		deployRoot = s.Deploy.DeployRoot()
	}
	spec := &model.NightingaleGroupSpec{
		AdminUsername:             strings.TrimSpace(req.AdminUsername),
		AdminPasswordCredentialID: adminCredID,
		MySQLCredentialID:         mysqlCredID,
		VMDataSourceID:            vm.ID,
		VMDataSourceName:          vm.Name,
		VMDataSourceURL:           vm.BaseURL,
		Mode:                      mode,
		Companion:                 companion,
		MySQLAddr:                 strings.TrimSpace(req.MySQLAddr),
		MySQLUser:                 strings.TrimSpace(req.MySQLUser),
		MySQLDB:                   strings.TrimSpace(req.MySQLDB),
		RedisAddr:                 strings.TrimSpace(req.RedisAddr),
		RedisPasswordCredentialID: redisCredID,
	}
	// 件6 建单前预检（端口登记表/磁盘/同名组件；不过即 422，逐项人话原因）。
	if !s.orderPrecheckGate(c, deploy.OrderPrecheckInput{
		OrderType: model.OrderTypeInstall, Requested: []string{"nightingale"}, Keys: resolved.OrderKeys,
		Components: resolved.Components, Hosts: resolved.Hosts,
		ModeFor: func(k string) string { return mode },
	}) {
		return
	}
	// 件7 大动作前自动备份（仅 execute；备份失败已写 503，动作拦截）。
	if req.ExecMode == model.ExecModeExec && !s.preActionBackupGate(c, "夜莺成组部署建单", actor) {
		return
	}
	notes := []string{
		"夜莺成组部署单（ 第 29 组件）：MySQL＋Redis 与夜莺成组一单部署——同单下发（单 compose 工程三服务）、整组回滚（任一失败整组回收，不留半成品）。",
		"首启自动建表：组内 MySQL 空库与专用账号经官方镜像环境变量位自动创建（无 init SQL、无人工 MySQL 环节），夜莺首启自动迁移建表。",
		"部署完成闸：默认管理员口令强制改（官方默认口令改掉前订单不完成）＋VictoriaMetrics 数据源自动登记（不许人工在夜莺界面里配）；任一环失败整组回滚。",
		fmt.Sprintf("VM 数据源快照（建单时点）：id=%d name=%s url=%s（夜莺侧登记做真实连通性检查，不可达即判败不涂绿）", vm.ID, vm.Name, vm.BaseURL),
		"凭据引用：管理员新口令凭据 #" + strconv.FormatInt(adminCredID, 10) + "、MySQL 口令凭据 #" + strconv.FormatInt(mysqlCredID, 10) + "（口令只入凭据档案，本单/审计/回执零口令材料）。",
	}
	if mysqlReused {
		notes = append(notes, fmt.Sprintf("MySQL 口令复用存量凭据 #%d（F-B1：同主机同组已有夜莺组凭据——keep_data 重装不新生成口令，与存量 MySQL 数据口令一致，不报 1045）", mysqlCredID))
	}
	if resolved.DigestPending {
		notes = append(notes, "计划内组件存在 digest_pending（真无锁定版本）：镜像源正式部署前必须补锁 digest（SPEC 10.1.0）。")
	}
	configs := map[string]model.ConfigPayloadRef{
		"nightingale": {ConfigVersionID: configVersionID, FilePath: deployRoot + "/etc/nightingale/config.toml", CredentialBearing: true},
	}
	modesView := deploy.DeployModesView(planMode, planModes)
	hashExtras := map[string]any{"configs": configVersionView(configs), "modes": modesView, "nightingale_group": spec}
	resolved, err = (&deploy.PlanResolver{DB: s.DB}).ResolvePlan([]string{"nightingale"},
		map[string]int64{"nightingale": req.VersionID}, nil, []int64{req.HostID}, hashExtras)
	if err != nil {
		s.renderUserError(c, err)
		return
	}
	versionPins := map[string]model.OrderVersionPin{
		"nightingale": {VersionID: pin.ID, Version: pin.Version, ImageDigest: pin.ImageDigest, ImageDigestOCI: pin.ImageDigestOCI},
	}
	artifacts := map[string]model.ArtifactRef{}
	if systemdMode {
		// systemd 二进制模式产物：官方 n9e 二进制须已登记在平台产物根
		// nightingale/component-binary（sha 与版本锁定 image_digest 对账）。
		artPath := s.Deploy.ArtifactsRoot() + "/nightingale/component-binary"
		art, verr := deploy.ValidateArtifact(s.Deploy.ArtifactsRoot(), "nightingale",
			model.ArtifactRef{Source: model.ArtifactSourceLocalFile, Path: artPath})
		if verr != nil {
			errBody(c, http.StatusUnprocessableEntity, "artifact_required",
				"systemd 二进制模式须先登记官方 n9e 二进制产物（"+artPath+"）："+verr.Error(), nil)
			return
		}
		if pin.ImageDigest != "" && art.SHA256 != pin.ImageDigest {
			errBody(c, http.StatusUnprocessableEntity, "version_artifact_mismatch",
				"n9e 二进制 sha256 与钉定版本锁定摘要不一致——所选版本必须等于实跑产物，禁错版上机", nil)
			return
		}
		artifacts["nightingale"] = art
	}
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeInstall, ExecMode: req.ExecMode,
		ComponentKeys: []string{"nightingale"}, ResolvedKeys: resolved.OrderKeys,
		AutoAdded: []string{}, HostIDs: []int64{req.HostID},
		Artifacts: artifacts, Configs: configs,
		DeployMode: planMode, DeployModes: planModes,
		Versions: versionPins, Components: resolved.Components, Notes: notes,
		NightingaleGroup: spec,
	}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(deploy.BuildOrderSteps(model.OrderTypeInstall, resolved.OrderKeys, resolved.Hosts,
		func(k string) string { return deploy.ChannelFor(&plan, k) }))
	orderID, replay, err := s.DB.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeInstall, PlanHash: resolved.PlanHash,
		Targets: targets, Steps: steps, CreatedBy: &u.ID, Actor: actor,
	})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if replay {
		existing, _ := s.DB.GetOrderByPlanHash(resolved.PlanHash)
		if existing != nil {
			c.JSON(http.StatusOK, gin.H{
				"data": gin.H{"order_id": existing.ID, "idempotent_replay": true}, "generated_at": nowMs(),
				"note": "同一计划重复提交只认同一订单（幂等回放，未产生第二行；组凭据引用不变）",
			})
			return
		}
	}
	if !replay {
		s.Deploy.Enqueue(orderID)
	}
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorID: &u.ID, ActorName: u.Username, Action: "nightingale_group_create",
		TargetType: model.AuditTargetDeployOrder, TargetID: strconv.FormatInt(orderID, 10),
		Detail: mustJSONGroup(map[string]any{
			"order_id": orderID, "host_id": req.HostID, "version_id": req.VersionID, "version": pin.Version,
			"admin_credential_id": adminCredID, "mysql_credential_id": mysqlCredID,
			"vm_datasource_id": vm.ID, "vm_datasource_name": vm.Name,
			"exec_mode": req.ExecMode, "deploy_mode": planMode,
			"note": "夜莺成组部署建单（一单三服务；整组回滚语义随单）",
		}),
	})
	c.JSON(http.StatusCreated, gin.H{
		"data": gin.H{
			"order_id": orderID, "host_id": req.HostID, "version": pin.Version,
			"admin_credential_id": adminCredID, "mysql_credential_id": mysqlCredID,
			"vm_datasource": gin.H{"id": vm.ID, "name": vm.Name, "base_url": vm.BaseURL},
			"deploy_mode":   planMode, "exec_mode": req.ExecMode,
		},
		"generated_at": nowMs(),
		"note":         "夜莺成组单已建（MySQL＋Redis＋夜莺一单三服务）：执行归引擎异步，进度以 GET /api/deploy-orders/:id 轮询；部署完成闸=默认口令已改＋VM 数据源已登记，任一失败整组回滚",
	})
}

// resolveVMDataSource VM 数据源解析（建单期快照来源）：显式 id 须 kind=victoriametrics；
// 未指定时恰一个 victoriametrics 数据源才自动解析（多源歧义显式拒绝，不猜）；回环地址拒绝。
func (s *Server) resolveVMDataSource(id int64) (model.Datasource, error) {
	dss, err := s.DB.ListDatasources()
	if err != nil {
		return model.Datasource{}, fmt.Errorf("数据源清单读取失败: %w", err)
	}
	if id > 0 {
		for _, ds := range dss {
			if ds.ID == id {
				if ds.Kind != model.DatasourceKindVictoriaMetrics {
					return model.Datasource{}, fmt.Errorf("数据源 #%d kind=%s 非 VictoriaMetrics——夜莺登记目标须为 victoriametrics", id, ds.Kind)
				}
				return loopbackCheck(ds)
			}
		}
		return model.Datasource{}, fmt.Errorf("数据源 #%d 不存在", id)
	}
	vmRows := []model.Datasource{}
	for _, ds := range dss {
		if ds.Kind == model.DatasourceKindVictoriaMetrics {
			vmRows = append(vmRows, ds)
		}
	}
	if len(vmRows) == 0 {
		return model.Datasource{}, fmt.Errorf("平台无 VictoriaMetrics 数据源（datasources 清单为空）——夜莺登记目标缺失，请先登记 VM 数据源或显式指定 vm_datasource_id")
	}
	if len(vmRows) > 1 {
		names := []string{}
		for _, ds := range vmRows {
			names = append(names, fmt.Sprintf("#%d %s", ds.ID, ds.Name))
		}
		return model.Datasource{}, fmt.Errorf("平台有 %d 个 VictoriaMetrics 数据源（%s）——歧义，须显式指定 vm_datasource_id", len(vmRows), strings.Join(names, "、"))
	}
	return loopbackCheck(vmRows[0])
}

// loopbackCheck 回环地址拒绝（夜莺登记目标必须夜莺侧可达；回环地址建单期即拦）。
// reuseNightingaleMySQLCredential 同组存量 MySQL 凭据复用（F-B1）：按档名
// nightingale-mysql-<组名> 找 active 凭据行——同主机同组名即同组；
// 显式传口令时调用方不走本口。查档失败按无存量处理（新生成口令走旧口径，
// 不把凭据清单读失败放大成建单失败）。
func (s *Server) reuseNightingaleMySQLCredential(name string) (int64, bool) {
	creds, err := s.DB.ListCredentials()
	if err != nil {
		return 0, false
	}
	for _, c := range creds {
		if c.Name == name && c.Status == "active" {
			return c.ID, true
		}
	}
	return 0, false
}

func loopbackCheck(ds model.Datasource) (model.Datasource, error) {
	u, err := url.Parse(ds.BaseURL)
	if err != nil || u.Host == "" {
		return model.Datasource{}, fmt.Errorf("数据源 #%d BaseURL 不可解析（%q）", ds.ID, ds.BaseURL)
	}
	host := u.Hostname()
	if host == "127.0.0.1" || host == "localhost" || host == "::1" {
		return model.Datasource{}, fmt.Errorf("数据源 #%d（%s）BaseURL 指向回环地址——夜莺（部署于目标主机）无法访问，须登记主机可达地址", ds.ID, ds.Name)
	}
	return ds, nil
}

// nightingaleDeployConfig 夜莺成组部署配置渲染（toml）：MySQL DSN（cred:// 引用，通道层回填）、
// Redis 指向组伴生服务、内嵌 TSDB 关闭（指标统一走平台 VM 数据源）；首启自动建表口径随文写明。
func nightingaleDeployConfig(mysqlCredID int64, groupName string) string {
	return "# etc/nightingale/config.toml —— mibui-fusion 夜莺成组部署配置（；引擎渲染，cred:// 通道层回填后 0600 落盘）\n" +
		"# 组名：" + groupName + "；MySQL 空库/专用账号由组内 mysql 服务官方镜像环境变量位自动创建——首启自动建表（n9e 自动迁移），无人工 SQL 环节。\n" +
		`[Global]
RunMode = "release"

[Log]
Dir = "logs"
Level = "INFO"
Output = "stdout"

[HTTP]
Host = "0.0.0.0"
Port = 17000
ExposeMetrics = true
PProf = false

[HTTP.JWTAuth]
# unit: min（缺此段 AccessExpired=0，token 即发即过期、前端登录死循环——官方模板口径）
AccessExpired = 1500
RefreshExpired = 10080
RedisKeyPrefix = "/jwt/"

[DB]
DBType = "mysql"
DSN = "n9e:cred://` + fmt.Sprintf("%d", mysqlCredID) + `@tcp(mibui-nightingale-mysql:3306)/n9e?charset=utf8mb4&collation=utf8mb4_general_ci&parseTime=True&loc=Local"
Debug = false

[Redis]
Address = "mibui-nightingale-redis:6379"
RedisType = "standalone"

[Alert.Heartbeat]
Interval = 1000
EngineName = "default"

[Center]
MetricsYamlFile = "./etc/metrics.yaml"

[Center.AnonymousAccess]
PromQuerier = false
AlertDetail = false

[Pushgw]
LabelRewrite = true
ForceUseServerTS = true

[EmbeddedTSDB]
# 平台口径关闭内嵌 TSDB：指标存储统一走平台 VictoriaMetrics（部署完成后自动登记为夜莺数据源）
Enable = false

[Ibex]
Enable = true
RPCListen = "0.0.0.0:20090"
`
}

// randomPassword 平台随机口令（crypto/rand；字母+数字，无符号位——MySQL 口令兼容）。
func randomPassword(n int) (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	out := make([]byte, n)
	max := big.NewInt(int64(len(alphabet)))
	for i := range out {
		k, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = alphabet[k.Int64()]
	}
	return string(out), nil
}

// mustJSONGroup 审计 Detail 组装（marshal 失败兜底空对象）。
func mustJSONGroup(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return b
}

// nightingaleSystemdConfig systemd 二进制模式配置渲染：外接已有 MySQL/Redis
// （连接参数明文、口令 cred:// 引用通道层回填 0600 落盘）；内嵌 TSDB 关闭。
func nightingaleSystemdConfig(mysqlCredID, redisCredID int64, groupName string, req nightingaleGroupRequest) string {
	user := strings.TrimSpace(req.MySQLUser)
	if user == "" {
		user = "n9e"
	}
	db := strings.TrimSpace(req.MySQLDB)
	if db == "" {
		db = "n9e"
	}
	redisPass := ""
	if redisCredID > 0 {
		redisPass = "\nPassword = \"cred://" + fmt.Sprintf("%d", redisCredID) + "\""
	}
	return "# etc/nightingale/config.toml —— mibui-fusion 夜莺 systemd 二进制模式配置（引擎渲染，cred:// 通道层回填后 0600 落盘）\n" +
		"# 组名：" + groupName + "；外接已有 MySQL/Redis（库须预先建好，n9e 首启自动迁移建表）。\n" +
		`[Global]
RunMode = "release"

[Log]
Dir = "logs"
Level = "INFO"
Output = "stdout"

[HTTP]
Host = "0.0.0.0"
Port = 17000
ExposeMetrics = true
PProf = false

[HTTP.JWTAuth]
# unit: min（缺此段 AccessExpired=0，token 即发即过期、前端登录死循环——官方模板口径）
AccessExpired = 1500
RefreshExpired = 10080
RedisKeyPrefix = "/jwt/"

[DB]
DBType = "mysql"
DSN = "` + user + `:cred://` + fmt.Sprintf("%d", mysqlCredID) + `@tcp(` + strings.TrimSpace(req.MySQLAddr) + `)/` + db + `?charset=utf8mb4&collation=utf8mb4_general_ci&parseTime=True&loc=Local"
Debug = false

[Redis]
Address = "` + strings.TrimSpace(req.RedisAddr) + `"
RedisType = "standalone"` + redisPass + `

[Alert.Heartbeat]
Interval = 1000
EngineName = "default"

[Center]
MetricsYamlFile = "./etc/metrics.yaml"

[Center.AnonymousAccess]
PromQuerier = false
AlertDetail = false

[Pushgw]
LabelRewrite = true
ForceUseServerTS = true

[EmbeddedTSDB]
Enable = false

[Ibex]
Enable = true
RPCListen = "0.0.0.0:20090"
`
}
