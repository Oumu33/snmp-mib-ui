// Package api —— Gin 路由与 handler：只做参数校验与契约出入参（SPEC 3.2）。
// 未实现接口一律 501 并登记 placeholder_apis，禁写壳返成功（SPEC 4.0/13.4）。
package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/logsink"
	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service"
	"mibui-fusion/backend/internal/service/agentorders"
	"mibui-fusion/backend/internal/service/backupsvc"
	"mibui-fusion/backend/internal/service/deploy"
	"mibui-fusion/backend/internal/service/endpoints"
	"mibui-fusion/backend/internal/service/exectoken"
	"mibui-fusion/backend/internal/service/healthsynth"
	"mibui-fusion/backend/internal/service/hostinfo"
	"mibui-fusion/backend/internal/service/miblib"
	"mibui-fusion/backend/internal/service/mibsvc"
	"mibui-fusion/backend/internal/service/upstream"
	"mibui-fusion/backend/internal/service/versionwatch"
)

type Server struct {
	DB    *repo.DB
	Graph *service.GraphService
	Topo  *service.TopologyService // 拓扑快照导入（C5 唯一事实源；图回填批次点亮）
	// 边指标曲线下钻（DESIGN §4.2 #10 点亮；nil=handler 内按 DB 缺省装配）。
	EdgeSeries *service.EdgeSeriesService
	// 端点指向服务（endpoints 线；nil=handler 内按 DB 缺省装配）。
	EndpointSvc *endpoints.Service
	MK          *masterkey.Manager // 主密钥管理器（B18 首启向导；WP-03 凭据链复用）
	Deploy      *deploy.Engine     // 部署执行引擎（WP-04；异步执行订单）
	MIB         *mibsvc.Service    // MIB 编译校验与 OID 树（WP-03；预设种子+包目录工作集）
	MibsRoot    string             // MIB 包落盘根目录（data/mibs；pkg-<name> 子目录）
	// VerifyVMBaseURL 入库验证与部署终判共用的 VM 查询基址（main 装配：
	// cfg.Deploy.VerifyVMBaseURL；空=configgen 侧缺省本机共置 127.0.0.1:8428）。
	VerifyVMBaseURL string

	// 健康四源合成引擎（SPEC 7.1 落地；main 装配周期调度默认 60s 一轮，
	// POST /api/health/synthesis/run 为手动即时补跑）。nil=未装配（端点 503 如实）。
	HealthSynth *healthsynth.Engine

	// 主机事实检测与 Docker 可选安装（task-hostdocker；main 装配，检测/安装端点共用）。
	HostInfo *hostinfo.Service

	// 平台备份/恢复服务（task-fix-backups；main 装配：DB 路径 + data/backups 根目录）。
	Backups *backupsvc.Service

	// MIB 库域服务（change-017；main 装配：DB+mibsvc+磁盘三区 store）。
	MibLib *miblib.Service

	// 组件官方版本对照服务（VS-3；task-verstyle。main 装配，nil=handler 内按缺省直建）。
	Upstream *upstream.Service

	// 上游版本自动同步（GitHub release → pending_verify 版本行；main 装配后台周期任务）。
	VersionSync *versionwatch.Service

	// 种子文件路径（修复残留 (a)：校验和显式接受口读种子文件实算 sha256——不另设字段口径）。
	SeedYAML string

	// 平台自身日志通道（日志 L1，task-fix-placeholders；main 装配，nil=不落库只降级）。
	Logs *logsink.Sink

	// 集群级终判探针源（M-03 缺口批；nil=缺省 HTTP 探针 /health——单测注入 fake）。
	ClusterProber deploy.ClusterProber
	// 执行面订单服务（WP-10 缺口 A-1 点亮；main 装配：DB+签名密钥目录，nil=三端点 503 如实降级）。
	AgentOrders *agentorders.Service

	// 执行令牌仲裁服务（WP-10 缺口 A-4 点亮；nil=handler 内按 DB 缺省装配——EndpointSvc 同款）。
	ExecTokens *exectoken.Service

	// SSH host key 指纹探测接缝（LU7-02 辅助登记路径；nil=缺省 sshx.ProbeHostKey 实测——单测注入 fake）。
	HostKeyProber func(host string, port int) (fingerprint string, keyType string, err error)
}

// errBody 统一错误结构 {code, message, details}。
func errBody(c *gin.Context, status int, code, message string, details any) {
	c.JSON(status, gin.H{"code": code, "message": message, "details": details})
}

func nowMs() int64 { return time.Now().UTC().UnixMilli() }

// dataTimeOut 底层数据最新时刻出参（DESIGN §4.1：data_time=底层数据最新时刻，无数据为 null）。
// 禁拿响应生成时刻冒充数据时刻；与 graph 出参同口径。
func dataTimeOut(t int64) *int64 {
	if t <= 0 {
		return nil
	}
	return &t
}

// NewRouter 装配路由。
func NewRouter(s *Server) *gin.Engine {
	r := gin.New()
	r.Use(requestID(), s.accessLogDB(), gin.LoggerWithFormatter(func(p gin.LogFormatterParams) string {
		return fmt.Sprintf("[GIN] %s | %3d | %13v | request_id=%s | %-7s %s\n",
			p.TimeStamp.Format("2006/01/02 - 15:04:05"), p.StatusCode, p.Latency,
			p.Keys["request_id"], p.Method, p.Path)
	}), gin.Recovery())

	// 访问控制链（顺序即语义）：① 首启闸（B18：两步未完 403 setup_required，两步完 setup 端点关闭）
	// → ② 认证闸（B1：401 前置，含 501 占位路由——501 判定在会话之后）→ ③ 角色闸（B2：viewer 写 403）。
	r.Use(s.setupGate(), s.accessControl())

	// 件2：配置下发单整单回滚经 config-versions 回滚链建单（deploy 包不反向依赖 configedit，此处注入）。
	if s.Deploy != nil {
		s.Deploy.SetConfigRestorer(func(versionID, rollbackOfOrder int64, actor repo.AuditActor) (int64, bool, error) {
			res, err := s.configEditService().RollbackLinked(versionID, rollbackOfOrder, actor)
			if err != nil {
				return 0, false, err
			}
			return res.OrderID, res.Replay, nil
		})
	}

	r.GET("/api/health", s.handleHealth)

	// ===== 健康四源合成（SPEC 7.1 落地：手动触发一轮 + 最近结果查询；周期调度归后续批次）=====
	r.POST("/api/health/synthesis/run", s.handleHealthSynthesisRun)
	r.GET("/api/health/synthesis/last", s.handleHealthSynthesisLast)
	r.POST("/api/reconcile/run", s.handleReconcileRun)
	r.GET("/api/reconcile/last", s.handleReconcileLast)

	// ===== 认证与账号（B1/B2，WP-02 T4 点亮）=====
	r.POST("/api/auth/login", s.handleLogin)
	r.POST("/api/auth/logout", s.handleLogout)
	r.GET("/api/auth/me", s.handleMe)
	r.GET("/api/users", s.handleListUsers)
	r.POST("/api/users", s.handleCreateUser)
	r.PUT("/api/users/:id", s.handleUpdateUser)
	r.DELETE("/api/users/:id", s.handleDisableUser)

	// ===== 首启向导（B18，WP-02 T5 点亮；两步完成后闸门整体 403 关闭）=====
	r.GET("/api/setup/status", s.handleSetupStatus)
	r.POST("/api/setup/master-key", s.handleSetupMasterKey)
	r.POST("/api/setup/admin", s.handleSetupAdmin)

	// ===== 部署计划预览（WP-02 T8 点亮；与 WP-04 建单共用同一计划解析器）=====
	r.POST("/api/deploy-plans/preview", s.handleDeployPlanPreview)
	// 向导配置步预览（wizardcfg 线：选完组件与主机展示将要下发的配置文件全文，同源=config_versions 行）
	r.POST("/api/deploy-plans/config-preview", s.handleDeployPlanConfigPreview)
	r.POST("/api/deploy-plans/config-fields", s.handleDeployPlanConfigFieldsParse)
	r.POST("/api/deploy-plans/config-apply-field", s.handleDeployPlanConfigApplyField)
	// ===== 组件一键关联（2026-11-25 立项：nexthop 字段从已部署组件勾选对端）=====
	r.GET("/api/component-links/options", s.handleComponentLinkOptions)
	r.GET("/api/component-links", s.handleComponentLinksList)
	r.POST("/api/component-links/apply", s.handleComponentLinkApply)
	r.POST("/api/component-links/unbind", s.handleComponentLinkUnbind)
	// ===== 数据源统一（0027：数据源一等实体，三处选择器统一数据源）=====
	r.GET("/api/datasources", s.handleDatasourcesList)
	r.POST("/api/datasources", s.handleDatasourceCreate)
	r.PUT("/api/datasources/:id", s.handleDatasourceUpdate)
	r.DELETE("/api/datasources/:id", s.handleDatasourceDelete)
	r.POST("/api/datasources/:id/probe", s.handleDatasourceProbe)
	r.POST("/api/datasource-sync", s.handleDatasourcesSync) // 独立段避 gin 通配冲突
	// ===== 部署订单（WP-04 点亮：建单幂等/列表/详情含步骤/检查点续装；件2 整单回滚点亮）=====
	r.POST("/api/deploy-orders", s.handleCreateOrder)
	r.GET("/api/deploy-orders", s.handleListOrders)
	r.GET("/api/deploy-orders/:id", s.handleGetOrder)
	r.POST("/api/deploy-orders/:id/resume", s.handleResumeOrder)
	// 件2 整单回滚（2026-11-25）：预览（二次确认面板数据）+ 建回滚单（order_type=rollback，走同一引擎）
	r.GET("/api/deploy-orders/:id/rollback-preview", s.handleOrderRollbackPreview)
	r.POST("/api/deploy-orders/:id/rollback", s.handleOrderRollback)
	// 件5 升级换版：配置带过去预览（新版模板重渲染＋人工改动三方比对）
	r.POST("/api/deploy-plans/upgrade-preview", s.handleUpgradePreview)
	// 件6 部署前预检（端口登记表+实听/磁盘/Docker/同名组件；建单入口同一函数，这里单独先跑）
	r.POST("/api/deploy-plans/precheck", s.handleOrderPrecheck)
	// 件4 卸载下线：一键退役预览（二次确认面板）+ 发起退役（= uninstall 订单走现有引擎）
	r.GET("/api/deploy-plans/retire-preview", s.handleRetirePreview)
	r.POST("/api/deploy-orders/retire", s.handleRetireOrder)
	r.POST("/api/component-instances/batch-retire", s.handleBatchRetireInstances)

	// ===== 统一任务中心（B4 点亮：列表/详情/取消 + SSE 进度流——DESIGN §4.4）=====
	// 订单型任务由部署引擎入队装配（deploy|config_dispatch；存量子订单不回填）；取消=执行器真停。
	r.GET("/api/tasks", s.handleListTasks)
	r.GET("/api/tasks/:id", s.handleGetTask)
	r.POST("/api/tasks/:id/cancel", s.handleCancelTask)
	r.GET("/api/tasks/:id/events", s.handleTaskEvents)

	// ===== 三组只读 API（首批必实现，SPEC 4.1）=====
	r.GET("/api/components", s.handleListComponents)
	r.GET("/api/components/:key", s.handleGetComponent)
	r.GET("/api/components/:key/versions", s.handleListVersions)
	// ===== 组件版本选择统一口径（VS-2/3/4；task-verstyle）：可选项唯一接口=versions；
	// 官方对照独立接口不混可选项；改默认/入库走写侧（operator/admin+审计）=====
	r.GET("/api/components/:key/versions/upstream", s.handleVersionsUpstream)
	r.POST("/api/components/:key/versions/sync", s.handleSyncComponentVersions)
	r.PUT("/api/components/:key/versions/default", s.handleSetComponentDefaultVersion)
	r.POST("/api/components/:key/versions/import", s.handleImportComponentVersion)
	r.POST("/api/components/:key/versions/lock-digest", s.handleLockVersionDigest)
	// 种子器校验和显式接受口（修复残留 (a)；admin 单口）：老库升级新种子先落库校验和再启动，
	// 不静默跳过 SPEC 3.4 守卫。
	r.POST("/api/system/seed-checksum/accept", s.handleAcceptSeedChecksum)
	r.GET("/api/hosts", s.handleListHosts)
	r.GET("/api/hosts/:id", s.handleGetHost)
	// ===== 主机纳管写路径（B5，WP-02 T6 点亮；角色闸 operator/admin，退役=软删+审计）=====
	r.POST("/api/hosts", s.handleCreateHost)
	r.PUT("/api/hosts/:id", s.handleUpdateHost)
	r.DELETE("/api/hosts/:id", s.handleRetireHost)
	r.POST("/api/hosts/batch-retire", s.handleBatchRetireHosts)
	// 主机 docker 能力探测（混合部署线：SSH 实测回写 hosts.docker_version；向导模式步与部署预检同源）
	r.POST("/api/hosts/:id/probe-docker", s.handleProbeHostDocker)
	// SSH host key 指纹辅助登记（LU7-02：探测回显→人工确认登记；登记须与实测值一致才落库）
	r.POST("/api/hosts/:id/fingerprint/probe", s.handleProbeHostFingerprint)
	r.POST("/api/hosts/:id/fingerprint", s.handleRegisterHostFingerprint)
	// 主机事实统一检测（task-hostdocker DK-3：docker 三态+系统信息一次实测，hostinfo 唯一实现）
	r.POST("/api/hosts/:id/detect", s.handleDetectHost)
	// 可选安装 Docker（task-hostdocker DK-5：仅 admin；多选批量逐台独立；任务化 host-docker-install）
	r.POST("/api/hosts/docker-install", s.handleDockerInstallBatch)
	r.GET("/api/graph", s.handleGraph)
	r.GET("/api/graph/nodes/:id", s.handleGraphNode)
	r.GET("/api/graph/edges/:id", s.handleGraphEdge)
	// 边指标曲线下钻（DESIGN §4.2 #10 点亮：服务端按边派生查询代理查 VM，前端禁传查询语句；
	// 与 L1 下钻同口径。出处 内部台账）
	r.GET("/api/graph/edges/:id/series", s.handleGraphEdgeSeries)
	// ===== 拓扑快照导入（C5 唯一事实源点亮：设备类图节点 + discovery 边落库，全量快照语义；
	// 图回填批次转正，出处 内部台账）=====
	r.POST("/api/topology/ingest", s.handleTopologyIngest)
	r.POST("/api/topology/snapshots", s.handleTopologyIngest) // 同一入口同一 schema 别名（禁两套实现）
	// ===== 端点指向（endpoints 线点亮：平台侧可编辑的部署后地址指向——解析视图/设指向/
	// 清指向/编辑前预检；写路径 operator/admin，预检不过不落值；与部署单整单回滚互不影响）=====
	r.GET("/api/endpoints", s.handleListEndpoints)
	r.PUT("/api/endpoints", s.handleSetEndpoint)
	r.POST("/api/endpoints/precheck", s.handleEndpointPrecheck)
	r.DELETE("/api/endpoints/:id", s.handleClearEndpoint)

	// ===== Agent 上报面（WP-05 点亮：注册/心跳/快照/事件四接口；鉴权分层见 agent.go——
	// register 一次性注册码，其余三口 Agent 令牌）=====
	r.POST("/api/agent/v1/register", s.handleAgentRegister)
	r.POST("/api/agent/v1/heartbeat", s.handleAgentHeartbeat)
	r.POST("/api/agent/v1/reports", s.handleAgentReports)
	r.POST("/api/agent/v1/events", s.handleAgentEvents)
	// ===== Agent 执行面 orders 三端点（WP-10 缺口清单 A-1 点亮：pull 拉单/receipts 回执落库与
	// 订单状态投影/logs 日志分片接收；SPEC 11.7 端点表、DESIGN §13.4——鉴权同监控面 agentAuth，
	// 一次至多 1 单、同单重复 pull 返回同包、execution_token 交付即发放、日志双闸 64KB/5MB）=====
	r.POST("/api/agent/v1/orders/pull", s.handleAgentOrdersPull)
	r.POST("/api/agent/v1/orders/receipts", s.handleAgentOrdersReceipts)
	r.POST("/api/agent/v1/orders/logs", s.handleAgentOrdersLogs)
	// 执行面订单平台侧最小发单/查看口（admin/operator；A-1 验证与运维观察面——
	// 完整发单链归 WP-10 后续批次；出占位表口径：新增点亮路由不进占位表）
	r.POST("/api/agent-orders", s.handleCreateAgentOrder)
	r.GET("/api/agent-orders", s.handleListAgentOrders)
	r.GET("/api/agent-orders/:uid", s.handleGetAgentOrder)
	// ===== 执行令牌仲裁面（WP-10 缺口 A-4 点亮：任务中心确认视图/人工强制接管/改道发牌——
	// SPEC 11.8 接管审计形态与 Agent 离线改道条款；写路径 admin/operator+审计
	// （target_type=exec_token）；入口只在平台任务中心；出占位表口径：新增点亮路由不进占位表）=====
	r.GET("/api/exec-tokens/:hostId", s.handleExecTokenView)
	r.POST("/api/exec-tokens/:hostId/takeover", s.handleExecTokenTakeover)
	r.POST("/api/exec-tokens/:hostId/grant-ssh", s.handleExecTokenGrantSSH)
	// 注册码发放（平台侧操作面：admin/operator 角色闸 + 审计；一次性+限时即焚）
	r.POST("/api/hosts/:id/agent/registration-code", s.handleIssueAgentRegistrationCode)

	// ===== 占位登记查询（透明化：占位清单本身可查）=====
	r.GET("/api/placeholders", s.handleListPlaceholders)

	// ===== 全局搜索一口（SPEC B14 点亮，task-h1-search：一口搜设备/OID/主机/组件四类
	// 分组返回；OID 组与 OID 树同一权威，扫描截断如实显形——见 api/search.go）=====
	r.GET("/api/search", s.handleSearch)

	// ===== 站内事件中心读侧（SPEC B17 点亮，task-h3-events：platform_events 表
	// kind/severity/read/时间窗筛选+分页；产生方接线归各产生方批次，表空如实
	// 空态；标已读写端点不在占位清单内未自创——见 api/events.go）=====
	r.GET("/api/events", s.handleListEvents)
	// 平台总览（件3）：主机/组件/设备/Agent/漂移/最近部署与异常，全部实查，不可读块 available=false
	r.GET("/api/overview", s.handleOverview)

	// ===== 平台设置事实投影（缺口批二 A6 点亮：只读真实设置事实——seed_meta 键位/schema 版本/
	// 主密钥指纹/采集配置账计数/health_policies 阈值；无存储类目如实缺省＋原因，无写侧）=====
	r.GET("/api/settings", s.handleGetSettings)

	// ===== 统一审计底座（B3，WP-02 T3 点亮；角色闸在 handler 内：admin/operator 可查、导出仅 admin）=====
	r.GET("/api/audit-log", s.handleListAudit)
	r.GET("/api/audit-log/export", s.handleExportAudit)
	// GET /api/audit 直查入口（R7 低项收尾：与 GET /api/audit-log 同一 handler、同一响应
	// schema，消除双口径——原 /api/audit 未路由、直查落 NoRoute 501 兜底，与 audit-log
	// 可用并存造成「一个可用一个 501」；不进占位表——原直查 501 系 NoRoute 兜底非占位登记面，
	// 同 /api/quality、/api/logs 直查入口先例）=====
	r.GET("/api/audit", s.handleListAudit)

	// ===== 采集质量查询（B11 点亮，task-fix-placeholders：消费四源合成最近一轮投影——
	// 静默设备/静默实例/数据新鲜度/缺失 series；不另起判定，登录即可）=====
	r.GET("/api/quality/silent-devices", s.handleQualitySilentDevices)
	// GET /api/quality 直查入口（ZV172 首件：与 GET /api/quality/silent-devices 同一四源投影管线
	// 同一响应 schema，见 api/quality.go runQualityOverview；不进占位表——原直查 501 系 NoRoute 兜底非占位登记面）=====
	r.GET("/api/quality", s.handleQualityOverview)

	// ===== 原生日志检索 L1（返工书 6 点亮，task-fix-placeholders：平台自身日志+部署/任务日志
	// 时间/级别/关键字/游标分页；设备 syslog 月分库全链仍归 WP-08）=====
	// GET /api/logs 直查入口（ 首件：query 参数同 schema 同管线，见 api/logs.go runLogsSearch；
	// 不进占位表——原直查 501 系 NoRoute 兜底，非占位登记面）=====
	r.POST("/api/logs/search", s.handleLogsSearch)
	r.GET("/api/logs", s.handleLogsQuery)

	// ===== 平台备份/恢复（B8 点亮，task-fix-backups：创建 operator/admin、列表登录即可、
	// 恢复武装仅 admin——停服换文件口径，接口不在线覆盖库文件；换文件与重启由生成脚本完成）=====
	r.POST("/api/backups", s.handleCreateBackup)
	r.GET("/api/backups", s.handleListBackups)
	r.POST("/api/backups/:id/restore", s.handleRestoreBackup)
	r.GET("/api/backup-schedule", s.handleGetBackupSchedule)
	r.PUT("/api/backup-schedule", s.handlePutBackupSchedule)
	r.GET("/api/settings/registry-mirror", s.handleGetRegistryMirror)
	r.PUT("/api/settings/registry-mirror", s.handlePutRegistryMirror)
	r.POST("/api/backups/:id/restore-on-boot", s.handleRestoreOnBoot)
	r.DELETE("/api/backup-restore/pending", s.handleDisarmRestore)

	// ===== 设备域最小集（WP-03 生成链批次点亮：A10 建档/查询/采集归属改档 + B10 凭据 + 2.1 v3 登记 + A2 勾选集）=====
	r.GET("/api/devices", s.handleListDevices)
	r.GET("/api/devices/:id", s.handleGetDevice)
	r.POST("/api/devices", s.handleCreateDevice)
	r.PUT("/api/devices/:id", s.handleUpdateDevice)
	r.GET("/api/credentials", s.handleListCredentials)
	r.POST("/api/credentials", s.handleCreateCredential)
	r.PUT("/api/credentials/:id", s.handleUpdateCredential)
	r.POST("/api/credentials/:id/check", s.handleCheckCredential)
	// 凭据状态化轮换（SPEC 6.1.2 第 4 条；0022）：发起/清单挂档案下，推进/回退/删旧挂轮换单下
	r.POST("/api/credentials/:id/rotations", s.handleStartRotation)
	r.GET("/api/credentials/:id/rotations", s.handleListRotations)
	r.GET("/api/credential-rotations/:rid", s.handleGetRotation)
	r.POST("/api/credential-rotations/:rid/test", s.handleTestRotation)
	r.POST("/api/credential-rotations/:rid/switch", s.handleSwitchRotation)
	r.POST("/api/credential-rotations/:rid/rollback", s.handleRollbackRotation)
	r.POST("/api/credential-rotations/:rid/complete", s.handleCompleteRotation)
	r.POST("/api/credential-rotations/:rid/cancel", s.handleCancelRotation)
	r.GET("/api/v3-verifications", s.handleListV3Verifications)
	r.POST("/api/v3-verifications", s.handleCreateV3Verification)
	r.GET("/api/oid-selections", s.handleListOIDSelections)
	r.POST("/api/oid-selections", s.handleSaveOIDSelections)

	// ===== 设备域扩展（WP-03 设备批次点亮：A10 删设备 + 6.1.3 分组 + A11 CSV 导入导出）=====
	r.DELETE("/api/devices/:id", s.handleDeleteDevice)
	r.GET("/api/device-groups", s.handleListDeviceGroups)
	r.POST("/api/device-groups", s.handleCreateDeviceGroup)
	r.PUT("/api/device-groups/:id", s.handleUpdateDeviceGroup)
	r.POST("/api/devices/import", s.handleImportDevices)
	r.GET("/api/devices/export", s.handleExportDevices)

	// ===== 配置生成主链（WP-03 T13 点亮读侧；dispatch 已随 WP-04 批次二点亮——R1/G1/G2 前置闸全关后交割兑现）=====
	r.POST("/api/configgen", s.handleConfigGen)
	r.POST("/api/configgen/nl", s.handleConfigGenNL)
	r.GET("/api/settings/ai-model", s.handleGetAIModel)
	r.PUT("/api/settings/ai-model", s.handlePutAIModel)
	r.GET("/api/settings/ai-profiles", s.handleGetAIProfiles)
	r.PUT("/api/settings/ai-profiles", s.handlePutAIProfiles)
	r.POST("/api/configgen/ingest-check", s.handleIngestCheck)
	r.POST("/api/configgen/linked-dispatch", s.handleLinkedDispatch)
	r.GET("/api/configgen/linked-dispatch/:id", s.handleGetLinkedDispatch)
	r.GET("/api/config-targets", s.handleListConfigTargets)
	r.GET("/api/config-targets/:id", s.handleGetConfigTarget)
	r.GET("/api/config-versions/:id", s.handleGetConfigVersion)
	r.GET("/api/config-versions/:id/diff", s.handleConfigVersionDiff)
	r.POST("/api/config-versions/:id/dispatch", s.handleConfigVersionDispatch)
	r.POST("/api/configgen/dispatch-group", s.handleConfigVersionDispatchGroup)
	r.POST("/api/configgen/write-dest", s.handleConfigGenWriteDestMint)
	// verifying 挂起版本复验入口（真机 §24.4 F4 修复：证据重跑+合法迁移出口；同版本单飞守卫）
	r.POST("/api/config-versions/:id/reverify", s.handleConfigVersionReverify)
	// ===== 配置管理写侧（WP-06 点亮：§4.5 契约剩余八条——建草稿/改草稿/校验/漂移对账/收编两步/公开回滚/版本列表）=====
	r.GET("/api/config-targets/:id/versions", s.handleConfigTargetVersions)
	r.POST("/api/config-targets/:id/drafts", s.handleConfigTargetDraftCreate)
	r.PUT("/api/config-versions/:id", s.handleConfigVersionDraftUpdate)
	r.POST("/api/config-versions/:id/validate", s.handleConfigVersionValidate)
	r.POST("/api/config-targets/:id/drift-check", s.handleConfigTargetDriftCheck)
	r.POST("/api/config-targets/:id/adopt", s.handleConfigTargetAdopt)
	r.POST("/api/config-versions/:id/adopt-confirm", s.handleConfigVersionAdoptConfirm)
	r.POST("/api/config-versions/:id/rollback", s.handleConfigVersionRollback)
	// ===== 独立配置管理（件1：首屏全量清单 + 手动补纳管；单组件管理复用上方 config-targets/versions 链）=====
	r.GET("/api/config-management", s.handleConfigManagement)
	r.POST("/api/config-management/backfill", s.handleConfigManagementBackfill)
	// 告警规则绑定存量回扫（round12 手册 14.1.2 第 3 项：全量回扫已落库 vmalert 规则产物，
	// 断链清单显形成台账——新校验不许只管新产物）
	r.POST("/api/configgen/alert-binding-scan", s.handleAlertBindingScan)
	// 指标字典登记路径（round12 手册 14.1.4：平台外指标先登记后引用——登记流程即出处审查）
	r.GET("/api/metric-dictionary", s.handleListMetricDictionary)
	r.POST("/api/metric-dictionary", s.handleRegisterMetricDictionary)

	// ===== 设备配置模板资产（WP-03 T15 点亮，变更 014.2/014.3；新增点亮路由不进占位表）=====
	// 模板只登记不渲染（014.2 禁令）：kind 五类封顶、engine 单值、版本单调递增；渲染管线随 WP-11。
	r.GET("/api/device-config-templates", s.handleListTemplates)
	r.POST("/api/device-config-templates", s.handleCreateTemplate)
	r.PUT("/api/device-config-templates/:id", s.handleUpdateTemplate)
	r.DELETE("/api/device-config-templates/:id", s.handleDeleteTemplate)
	r.GET("/api/template-variables", s.handleListVariables)
	r.POST("/api/template-variables", s.handleCreateVariable)
	r.PUT("/api/template-variables/:id", s.handleUpdateVariable)
	r.DELETE("/api/template-variables/:id", s.handleDeleteVariable)

	// ===== 集群部署模板层（M-03 缺口批，0019 迁移转正：档位预置 + 按组下发 + 集群级终判）=====
	r.GET("/api/cluster-tier-presets", s.handleClusterTierPresets)
	r.POST("/api/cluster-deploy-groups", s.handleCreateClusterGroup)
	r.POST("/api/cluster-deploy-groups/direct", s.handleCreateClusterGroupDirect)
	r.POST("/api/cluster-deploy-groups/:id/rollback", s.handleRollbackClusterGroup)
	r.POST("/api/cluster-deploy-groups/:id/upgrade", s.handleStartClusterUpgrade)
	r.POST("/api/cluster-deploy-groups/:id/upgrade-rollback", s.handleRollbackClusterUpgrade)
	r.GET("/api/cluster-deploy-groups", s.handleListClusterGroups)
	r.GET("/api/cluster-deploy-groups/:id", s.handleGetClusterGroup)
	r.POST("/api/cluster-deploy-groups/:id/verdict", s.handleRunClusterVerdict)

	// ===== 夜莺成组部署（ 第 29 组件：MySQL＋Redis 与夜莺一单三服务，整组回滚）=====
	r.POST("/api/nightingale-deploy-groups", s.handleCreateNightingaleGroup)

	// ===== 部署方案模板登记（A3 点亮，0018 迁移转正：deploy_plan_templates 引用启用＋变量账 job_template 联动）=====
	// B23 版本字段先行 + 014.1 作业模板扩展（禁另立 job_templates 新表族）；计划生成/骨架展开随 WP-02/WP-04，本线不实现。
	r.GET("/api/deploy-plan-templates", s.handleListDeployPlanTemplates)
	r.POST("/api/deploy-plan-templates", s.handleCreateDeployPlanTemplate)
	r.PUT("/api/deploy-plan-templates/:id", s.handleUpdateDeployPlanTemplate)
	r.DELETE("/api/deploy-plan-templates/:id", s.handleDeleteDeployPlanTemplate)

	// ===== 单设备 OID 实测（WP-03 T10 点亮：B13 单点先行；黑名单护栏与生成引擎同闸）=====
	r.POST("/api/devices/:id/oid-test", s.handleOIDTest)
	r.GET("/api/devices/:id/oid-tests", s.handleListOIDTests)
	r.POST("/api/devices/:id/probe", s.handleProbeDevice)
	// SSH 一键启用设备 SNMP（2026-12-10 原项目功能补齐）：detect 只读/plan 预览/
	// execute 高危（确认码闸 isDangerPath 统一拦截）/ssh-binding 绑定面。
	r.GET("/api/ssh-snmp/brands", s.handleSSHSNMPBrands)
	r.POST("/api/devices/:id/ssh-snmp/detect", s.handleSSHSNMPDetect)
	r.POST("/api/devices/:id/ssh-snmp/plan", s.handleSSHSNMPPlan)
	r.POST("/api/devices/:id/ssh-snmp/execute", s.handleSSHSNMPExecute)
	r.PUT("/api/devices/:id/ssh-binding", s.handleDeviceSSHBinding)
	// ZV392 包件三（2026-11-27）：设备 gNMI 订阅档案编辑面（configgen telegraf 引擎
	// inputs.gnmi 生成依据；全量覆盖/整档案清除语义，见 devices_gnmi.go）
	r.PUT("/api/devices/:id/gnmi", s.handleDeviceGnmiSet)
	// ===== 设备批量动作（WP-03 T12 点亮：D1 五护栏；T10 验收通过后开工——SPEC 硬序）=====
	r.POST("/api/devices/batch", s.handleBatchDevices)
	r.GET("/api/devices/:id/ports", s.handleListDevicePorts)
	r.POST("/api/devices/:id/onboard-inspect", s.handleOnboardInspect)
	r.POST("/api/devices/:id/onboard-commit", s.handleOnboardCommit)

	// ===== MIB 包管理与 OID 树（WP-03 点亮：A1 三项编译校验 + A2 编译结果建树）=====
	r.GET("/api/mib-packages", s.handleListMibPackages)
	r.POST("/api/mib-packages", s.handleUploadMibPackage)
	r.GET("/api/oid-tree", s.handleOIDTree)
	// ===== MIB 库域（change-017 点亮：品牌树/包详情/启停/zip 导入/扫描根登记制/扫描任务化两段式入库）=====
	r.GET("/api/mib/brands", s.handleListMibBrands)
	r.GET("/api/mib/scan-roots", s.handleListMibScanRoots)
	r.POST("/api/mib/scan-roots", s.handleCreateMibScanRoot)
	r.POST("/api/mib-scans", s.handleRunMibScan)
	r.POST("/api/mib-scans/confirm", s.handleConfirmMibScan)
	r.GET("/api/mib-packages/:id", s.handleGetMibPackage)
	r.PATCH("/api/mib-packages/:id", s.handlePatchMibPackage)
	// change-017 P1（change017-leftover-20261104）：包删除带引用检查 409；OID 树懒加载单层子节点
	r.DELETE("/api/mib-packages/:id", s.handleDeleteMibPackage)
	r.GET("/api/oid-tree/children", s.handleOIDTreeChildren)
	r.POST("/api/mib-packages/import", s.handleImportMibZip)
	// ===== MIB 面板包（H4）：OID→PromQL 映射表 / 真数据预览 / Grafana 下发 =====
	// ===== MIB/OID 深挖五项（2026-12-11）：覆盖显形/索引解析/漂移diff/代价预估/trap读侧 =====
	r.GET("/api/mib/semantic-coverage", s.handleMibSemanticCoverage)
	r.POST("/api/mib/resolve-index", s.handleMibResolveIndex)
	r.POST("/api/mib/drift-diff", s.handleMibDriftDiff)
	r.POST("/api/mib/selection-cost", s.handleMibSelectionCost)
	r.GET("/api/mib/traps", s.handleMibTraps)
	r.POST("/api/mib/identify-vendor", s.handleMibIdentifyVendor)
	r.POST("/api/mib/compile-check", s.handleMibCompileCheck)
	r.POST("/api/mib/baseline-compare", s.handleMibBaselineCompare)
	r.GET("/api/mib/panel-mappings", s.handleListPanelMappings)
	r.POST("/api/mib/panels/preview", s.handlePreviewPanels)
	r.POST("/api/mib/panels/dispatch", s.handleDispatchPanels)

	// ===== 面板构建器（优先2）：目录/组装/预览/构建 CRUD/Grafana 下发 =====
	r.GET("/api/panel-builder/catalog", s.handlePanelBuilderCatalog)
	r.POST("/api/panel-builder/assemble", s.handlePanelBuilderAssemble)
	r.POST("/api/panel-builder/nl", s.handlePanelNL)
	r.POST("/api/panel-builder/preview", s.handlePanelBuilderPreview)
	r.GET("/api/panel-builder/grafana-datasources", s.handlePanelBuilderGrafanaDatasources)
	r.GET("/api/panel-builds", s.handleListPanelBuilds)
	r.POST("/api/panel-builds", s.handleCreatePanelBuild)
	r.PUT("/api/panel-builds/:id", s.handleUpdatePanelBuild)
	r.DELETE("/api/panel-builds/:id", s.handleDeletePanelBuild)
	r.POST("/api/panel-builds/:id/dispatch", s.handleDispatchPanelBuild)
	// 第四包件一（2026-11-27）构建器改版：对象清单 / 指标三级树 / 勾选即出图
	r.GET("/api/panel-builder/objects", s.handlePanelBuilderObjects)
	r.POST("/api/panel-builder/tree", s.handlePanelBuilderTree)
	r.POST("/api/panel-builder/compose", s.handlePanelBuilderCompose)
	// 全站中英切换：用户级语言偏好
	r.GET("/api/me/preferences", s.handleGetMyPreferences)
	r.PUT("/api/me/preferences", s.handlePutMyPreferences)

	// ===== 未实现接口：逐条 501 + placeholder_apis 登记 =====
	for _, p := range PlaceholderRegistry() {
		p := p
		h := func(c *gin.Context) {
			errBody(c, http.StatusNotImplemented, "not_implemented",
				"接口未实现（WP-01 范围外）：契约已定版于 DESIGN.md，实现归属 "+p.Planned,
				gin.H{"method": p.Method, "path": p.Path, "planned": p.Planned})
		}
		switch p.Method {
		case "GET":
			r.GET(p.Path, h)
		case "POST":
			r.POST(p.Path, h)
		case "PUT":
			r.PUT(p.Path, h)
		case "DELETE":
			r.DELETE(p.Path, h)
		}
	}

	// 其余一切 /api 路径：501 兜底（禁 404 混入未实现语义）
	r.NoRoute(func(c *gin.Context) {
		if serveWebStatic(c) {
			return
		}
		if len(c.Request.URL.Path) >= 4 && c.Request.URL.Path[:4] == "/api" {
			errBody(c, http.StatusNotImplemented, "not_implemented",
				"接口未实现（WP-01 范围外）", gin.H{"path": c.Request.URL.Path})
			return
		}
		errBody(c, http.StatusNotFound, "not_found", "路径不存在", nil)
	})
	return r
}

// PlaceholderRegistry 占位登记表（《占位清单》与 placeholder_apis 表的共同事实源）。
// planned = 归属工作包（DESIGN §4.5）。
func PlaceholderRegistry() []repo.PlaceholderAPI {
	type ph = repo.PlaceholderAPI
	return []ph{
		// 认证与账号 8 条已随 WP-02 T3/T4 点亮（audit-log、auth login/logout/me、users CRUD×4）
		// 设备域（WP-03）——devices GET/POST/GET:id/PUT:id、credentials GET/POST/PUT:id、oid-selections POST、
		// configgen POST 已随 WP-03 生成链批次点亮（新增点亮：credentials/:id/check 巡检、v3-verifications CRUD、
		// oid-selections GET、config-targets/versions 读侧三条、diff 预览）；
		// WP-06 12 条已全数点亮出占位表：读侧四条随 WP-03 生成链批次、dispatch 随 WP-04 批次二、
		// 写侧八条（drafts/PUT draft/validate/drift-check/adopt/adopt-confirm/rollback/versions）随 WP-06。
		// 配置回滚只走 config-versions 通道；部署单整单回滚（deploy-orders/:id/rollback）已随件2 点亮。
		// 设备域 8 条（DELETE 设备/device-groups×3/CSV 导入导出/oid-test/batch）已随 WP-03 设备批次点亮
		// （新增分组 PUT 不进占位表）；MIB 包×2 与 oid-tree 已随 WP-03 MIB 批次点亮——WP-03 名下占位清零。
		// 部署与任务（WP-04）——deploy-orders 建单/列表/详情/续装已随 WP-04 主链批次点亮
		// （新增点亮 resume 路由不进占位表）；rollback 已随件2（2026-11-25）点亮出占位表。
		// 统一任务中心（B4）4 条——tasks 列表/详情/取消 + SSE 进度流已随 B4 批次点亮
		// （新增点亮路由不进占位表；引擎入队装配任务行，取消=执行器真停）。
		// 拓扑快照导入 2 条（topology/ingest 主路径 + snapshots 别名）已随图回填批次点亮
		// （C5 唯一事实源：设备类节点 + discovery 边落库 + 全量快照衰减——不进占位表）。
		// 采集质量查询 GET /api/quality/silent-devices 已随返工书 6 点亮出表（task-fix-placeholders：
		// 消费四源合成最近一轮投影，B11「不另起判定」口径；见 api/quality.go）。
		// 站内事件中心 GET /api/events 已按 SPEC B17 点亮出表（task-h3-events：
		// platform_events 读侧筛选/分页，迁移 0017；产生方接线归各产生方批次——
		// api/events.go）。
		// 取数口（WP-08）——#10 边 primary 曲线已点亮（服务端派生查询代理查 VM；
		// 见 内部台账），出占位表
		{Method: "POST", Path: "/api/metrics/series", Reason: "通用取数口（#9 护栏）", Planned: "WP-08"},
		// 原生日志检索 POST /api/logs/search 已按 L1 范围点亮出表（task-fix-placeholders：
		// 平台自身日志+部署/任务日志，时间/级别/关键字/游标分页——api/logs.go；
		// 设备 syslog 月分库 FTS5 全链仍归 WP-08，接入后扩展 device_id/severity/facility/program）。
		// 配置在线编辑 12 条（WP-06）已全数点亮，出占位表（见上注记）
		// Agent 监控面 4 条已随 WP-05 点亮出占位表（register/heartbeat/reports/events）；
		// 执行面 orders 三条已随 WP-10 缺口 A-1 批次点亮出占位表（pull/receipts/logs——
		// api/agent_orders.go；heartbeat/reports 响应体扩展位 pending_orders/min_proto_required
		// 仍归缺口 A-2 未点亮，缺口账面以 内部台账 为准）
		// 路径与根因（WP-11/二期）
		{Method: "GET", Path: "/api/graph/path", Reason: "路径查询契约骨架（#12；实现可占位 501）", Planned: "WP-11"},
		// 全局搜索 GET /api/search 已按 SPEC B14 点亮出表（task-h1-search：四类分组——
		// 设备/OID/主机/组件；OID 组与 OID 树同一权威、扫描截断如实显形——api/search.go；
		// 前端消费随后线跟进）。
		// 运维（WP-07/09）——平台备份三条（创建/列表/恢复）已随 task-fix-backups 点亮出占位表
		// （停服换文件口径见 api/backups.go 头注；部署单整单回滚 deploy-orders/:id/rollback 已随件2 点亮）
	}
}

// ---- handlers ----

func (s *Server) handleHealth(c *gin.Context) {
	schema, _ := repo2Current(s.DB)
	seedSum, has, _ := s.DB.GetMeta("components_yaml_sha256")
	demo, _, _ := s.DB.GetMeta("demo_seeded")
	c.JSON(http.StatusOK, gin.H{
		"status":         "ok",
		"schema_version": schema,
		"seed_checksum":  seedSum,
		"seed_loaded":    has,
		"demo_seeded":    demo == "1",
		"generated_at":   nowMs(),
		"data_time":      nowMs(),
	})
}

func repo2Current(db *repo.DB) (int, error) {
	rows, err := db.Query(`SELECT COALESCE(MAX(version),0) FROM schema_migrations`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var v int
	if rows.Next() {
		_ = rows.Scan(&v)
	}
	return v, nil
}

func parsePage(c *gin.Context) (int, int) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("page_size", "50"))
	return page, size
}

func (s *Server) handleListComponents(c *gin.Context) {
	page, size := parsePage(c)
	category := c.Query("category")
	var optional *bool
	if v := c.Query("optional"); v != "" {
		b := v == "true" || v == "1"
		optional = &b
	}
	comps, total, err := s.DB.ListComponents(category, optional, page, size)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, err := s.DB.RegistryDataTime()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	type row struct {
		model.Component
		VersionCount int    `json:"version_count"`
		OptionalNote string `json:"optional_note"`
		// DockerChannelCovered docker 通道容器模板是否覆盖（混合部署线；向导模式步置灰依据之一，
		// 镜像摘要锁定另随所选版本 image_digest_oci 判定）
		DockerChannelCovered bool `json:"docker_channel_covered"`
		// DefaultVersion/LatestVersion 列表直示（2026-12-09 呈现瘦身）：默认版=
		// is_default 行的版本号；最新版=版本号最大者（CompareVersions）。无版本行为空串。
		DefaultVersion string `json:"default_version"`
		LatestVersion  string `json:"latest_version"`
		// DeployBlocked 部署封锁（四席复判口径，见 deploy_blocked.go）：在册但产物
		// 未登记、从未真部署，前端呈现「未登记 · 不可部署」、建单口拒单。
		DeployBlocked     bool   `json:"deploy_blocked"`
		DeployBlockReason string `json:"deploy_block_reason,omitempty"`
		// InstancesCount 在册实例数（status<>undeployed；向导方块第二行真值）
		InstancesCount int `json:"instances_count"`
	}
	compIDs := make([]int64, 0, len(comps))
	for _, comp := range comps {
		compIDs = append(compIDs, comp.ID)
	}
	instCounts, _ := s.DB.ComponentInstanceCounts(compIDs)
	data := make([]row, 0, len(comps))
	for _, comp := range comps {
		vc, _ := s.DB.CountVersions(comp.ID)
		r := row{Component: comp, VersionCount: vc, OptionalNote: comp.OptionalNote(),
			DockerChannelCovered: deploy.DockerChannelCovered(comp.Key), InstancesCount: instCounts[comp.ID]}
		if reason := s.deployBlockedReason(comp.Key); reason != "" {
			r.DeployBlocked = true
			r.DeployBlockReason = reason
		}
		if vc > 0 {
			if vs, _, verr := s.DB.ListVersions(comp.ID, 1, 500); verr == nil {
				for _, v := range vs {
					if v.IsDefault == 1 {
						r.DefaultVersion = v.Version
					}
					// 最新版按版本号大小取（repo.CompareVersions），不按登记时间：
					// 补登记旧版行时 created_at 会把旧版顶成「最新」，误导运维。
					if r.LatestVersion == "" || repo.CompareVersions(v.Version, r.LatestVersion) > 0 {
						r.LatestVersion = v.Version
					}
				}
			}
		}
		data = append(data, r)
	}
	c.JSON(http.StatusOK, gin.H{
		"data": data, "page": page, "page_size": size, "total": total,
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "版本数=0 为如实呈现：源仓库镜像 tag 全为浮动 latest，不入版本库（digest_pending）",
	})
}

func (s *Server) handleGetComponent(c *gin.Context) {
	key := c.Param("key")
	comp, err := s.DB.GetComponentByKey(key)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if comp == nil {
		errBody(c, http.StatusNotFound, "not_found", "组件不存在: "+key, nil)
		return
	}
	versions, _, err := s.DB.ListVersions(comp.ID, 1, 100)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	effects, err := s.DB.EffectMatrixFor(comp.ID)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if versions == nil {
		versions = []model.ComponentVersion{}
	}
	if effects == nil {
		effects = []model.EffectMatrixRow{}
	}
	dataTime, err := s.DB.RegistryDataTime()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"component":     comp,
			"versions":      versions,
			"effect_matrix": effects,
			"optional_note": comp.OptionalNote(),
		},
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
	})
}

func (s *Server) handleListVersions(c *gin.Context) {
	key := c.Param("key")
	comp, err := s.DB.GetComponentByKey(key)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if comp == nil {
		errBody(c, http.StatusNotFound, "not_found", "组件不存在: "+key, nil)
		return
	}
	page, size := parsePage(c)
	versions, total, err := s.DB.ListVersions(comp.ID, page, size)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	// Docker 部署推荐版（H17）：全量口径（不随分页）——已锁定镜像的最新版；
	// 无锁定版=nil 如实呈现，前端据此给推荐/切换入口或 systemd 提示，禁编造。
	allVersions, _, err := s.DB.ListVersions(comp.ID, 1, 200)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	var dockerRecommended any
	if rec := repo.PickDockerRecommended(allVersions); rec != nil {
		dockerRecommended = gin.H{"id": rec.ID, "version": rec.Version}
	}
	if versions == nil {
		versions = []model.ComponentVersion{} // 空集一律空数组，禁 null（SPEC 10.1.0 空集如实呈现）
	}
	// VS-2 字段口径：每行带 source_url（官方来源推导）+ sha256 短指纹 + is_default（model 扩列随行）
	rows := make([]gin.H, 0, len(versions))
	for _, v := range versions {
		rows = append(rows, versionRowWithRef(comp.Key, comp.ImageRef, v))
	}
	dataTime, err := s.DB.RegistryDataTime()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data": rows, "page": page, "page_size": size, "total": total,
		"docker_recommended": dockerRecommended,
		"generated_at":       nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "可选项唯一口径（VS-2）：全部已锁版按版本号倒序；source_url=官方来源推导；sha256_short=锁定摘要短指纹。空集为如实呈现：种子阶段无可锁定版本（浮动 tag 不入版本库，SPEC 10.1.0）",
	})
}

func hostOut(h model.Host, agent *model.AgentState, s *Server) gin.H {
	var labels any = h.Labels // 未登记 null（B5 补列口径：对象或 null，禁空串）
	if len(h.Labels) == 0 {
		labels = nil
	}
	// ：hosts.status/last_probe_at 读时派生（不落库）。入参 agent 来自 AgentForHost，
	// 与 Agent 徽标同一请求同一判定 → 列表/详情 status 与 agent 在线态永不矛盾（硬条件一）；
	// 心超阈值无心跳由判定函数的呈现兜底自动翻离线（硬条件二）；无 agent/在册未心跳保持 unknown（硬条件三）。
	// last_probe_at=最近一次 agent 心跳时刻（=agent.last_seen_at）；无 agent 主机保持落库 null。
	status, lastProbe := h.Status, h.LastProbeAt
	if agent != nil && agent.Status != model.AgentNotInstalled {
		status = repo.HostStatusFromAgent(agent)
		lastProbe = agent.LastSeenAt
	}
	out := gin.H{
		"id": h.ID, "name": h.Name, "mgmt_ip": h.MgmtIP, "ssh_port": h.SSHPort,
		"ssh_user": h.SSHUser, "os": h.OS, "arch": h.Arch, "site": h.Site,
		"agent_expected": h.AgentExpected, "status": status, "last_probe_at": lastProbe,
		"remark": h.Remark, "created_at": h.CreatedAt, "updated_at": h.UpdatedAt,
		"docker_version": h.DockerVersion, "disk_summary": h.DiskSummary,
		"labels": labels, "group_name": h.GroupName,
		"host_key_fingerprint": h.HostKeyFingerprint,
		// 纳管完整性显形（LU7-02）：指纹未登记=true 部署预检必红，列表/详情直接可判，不等试加载晚失败
		"fingerprint_registered": h.HostKeyFingerprint != nil && *h.HostKeyFingerprint != "",
		"demo":                   model.IsDemoLabel(h.Name),
		// Docker 三态事实源与系统信息（0011 补列；task-hostdocker DK-1/HM-4 出参全量显形——
		// unknown 禁在任何消费面渲染成「无 Docker」）
		"docker_state":         h.DockerState,
		"compose_version":      h.ComposeVersion,
		"docker_detected_at":   h.DockerDetectedAt,
		"docker_detect_source": h.DockerDetectSource,
		"os_name":              h.OSName,
		"os_version":           h.OSVersion,
		"kernel":               h.Kernel,
		"cpu_cores":            h.CPUCores,
		"mem_mb":               h.MemMB,
		"disk_gb":              h.DiskGB,
		"sys_detected_at":      h.SysDetectedAt,
		"sys_detect_source":    h.SysDetectSource,
	}
	if agent != nil {
		out["agent"] = agent
		if h.AgentExpected == 1 && agent.Status == model.AgentNotInstalled {
			out["agent_expected_note"] = "应装未装（agent_expected=1 且无在线 Agent，档案必须显形）"
		}
	}
	return out
}

func (s *Server) handleListHosts(c *gin.Context) {
	page, size := parsePage(c)
	// HM-2 筛选：分组/Docker 状态/Agent 状态 + 名称/IP 搜索（空值=不筛）
	f := repo.HostFilter{
		Status:      c.Query("status"),
		Group:       c.Query("group"),
		DockerState: c.Query("docker_state"),
		AgentStatus: c.Query("agent_status"),
		Search:      c.Query("search"),
	}
	hosts, total, err := s.DB.ListHostsFiltered(f, page, size)
	if err != nil {
		if strings.Contains(err.Error(), "只许") {
			errBody(c, http.StatusBadRequest, "bad_request", err.Error(), nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, err := s.DB.HostsDataTime()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	// 列表投影（HM-2 列）：在装组件数 + 最近部署结果（整页两查聚合，禁逐台 N+1）
	ids := make([]int64, 0, len(hosts))
	for _, h := range hosts {
		ids = append(ids, h.ID)
	}
	instCounts, err := s.DB.HostInstanceCounts(ids)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	installedComps, err := s.DB.HostInstalledComponents(ids)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	latestOrders, err := s.DB.HostLatestOrders(ids)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	data := make([]gin.H, 0, len(hosts))
	for _, h := range hosts {
		agent, err := s.DB.AgentForHost(h.ID)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		out := hostOut(h, agent, s)
		out["instances_count"] = instCounts[h.ID]
		if ic := installedComps[h.ID]; len(ic) > 0 {
			out["installed_components"] = ic
		} else {
			out["installed_components"] = []string{}
		}
		if lo, ok := latestOrders[h.ID]; ok {
			out["last_order"] = lo
		}
		data = append(data, out)
	}
	c.JSON(http.StatusOK, gin.H{
		"data": data, "page": page, "page_size": size, "total": total,
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "筛选 status|group|docker_state|agent_status|search；docker_state=unknown 禁渲染成「无 Docker」（DK-2）",
	})
}

func (s *Server) handleGetHost(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "主机 ID 非法", nil)
		return
	}
	h, err := s.DB.GetHost(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if h == nil {
		errBody(c, http.StatusNotFound, "not_found", "主机不存在", nil)
		return
	}
	agent, err := s.DB.AgentForHost(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	insts, err := s.DB.InstancesForHost(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if insts == nil {
		insts = []model.ComponentInstance{} // 空集一律空数组，禁 null
	}
	dataTime, err := s.DB.HostsDataTime()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	out := hostOut(*h, agent, s)
	out["instances"] = insts
	// HM-3 区5 部署历史 + 区3 最近一次检测留痕（失败提示读取口）
	history, err := s.DB.HostDeployHistory(id, 10)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if history == nil {
		history = []repo.HostOrderRef{}
	}
	out["deploy_history"] = history
	detectAudit, err := s.DB.LatestHostDetectAudit(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	out["last_detect_audit"] = detectAudit
	// HM-3 区1 凭据绑定呈现（只出名与类别，明文/掩码不出参）
	if h.CredentialID != nil {
		if cname, ckind, cerr := s.DB.CredentialNameByID(*h.CredentialID); cerr == nil && cname != "" {
			out["credential"] = gin.H{"id": *h.CredentialID, "name": cname, "kind": ckind}
		}
	}
	c.JSON(http.StatusOK, gin.H{"data": out, "generated_at": nowMs(), "data_time": dataTimeOut(dataTime)})
}

func (s *Server) handleGraph(c *gin.Context) {
	view := c.DefaultQuery("view", "component")
	if view != "component" && view != "topology" && view != "overlay" {
		errBody(c, http.StatusBadRequest, "bad_request", "view 只许 component|topology|overlay", nil)
		return
	}
	g, err := s.Graph.Build(view)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, g)
}

func (s *Server) handleGraphNode(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "节点 ID 非法", nil)
		return
	}
	detail, err := s.Graph.NodeDetail(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if detail == nil {
		errBody(c, http.StatusNotFound, "not_found", "节点不存在", nil)
		return
	}
	c.JSON(http.StatusOK, detail)
}

func (s *Server) handleGraphEdge(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "边 ID 非法", nil)
		return
	}
	detail, err := s.Graph.EdgeDetail(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if detail == nil {
		errBody(c, http.StatusNotFound, "not_found", "边不存在", nil)
		return
	}
	c.JSON(http.StatusOK, detail)
}

func (s *Server) handleListPlaceholders(c *gin.Context) {
	list, err := s.DB.ListPlaceholders()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": list, "total": len(list), "generated_at": nowMs(), "data_time": nowMs()})
}
