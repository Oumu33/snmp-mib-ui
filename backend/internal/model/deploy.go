// Package model —— 部署域结构体与枚举（WP-04；DESIGN §3.4 deploy_orders 双状态机之一 +
// SPEC 10.2.3 订单—步骤状态机 / 10.2.4 并发退避 / 10.4.4 失败五分类映射）。
// 枚举集中定义禁散落字符串（SPEC 3.2/3.5）。
package model

import "encoding/json"

// ---- 订单级状态（deploy_orders.status；DESIGN §3.4 枚举为唯一权威）----

const (
	OrderDraft       = "draft"
	OrderQueued      = "queued"
	OrderRunning     = "running"
	OrderSucceeded   = "succeeded"
	OrderPartialFail = "partial_failed"
	OrderFailed      = "failed"
	OrderRolledBack  = "rolled_back" // 回滚单全成终态（下发链回滚单 / 件2 部署单整单回滚单）
	// 任务级 cancelled 记于 tasks（B4 未点亮，deploy_orders.task_id 本批不写）——SPEC 10.2.3
)

// 订单类型（deploy_orders.order_type）。rollback 为 SPEC 10.3 定版的显式回滚订单类型
// （版本单调唯一例外：指向目标历史版本；公开回滚端点未点亮，本类型仅由下发链内部自动回滚使用）。
const (
	OrderTypeInstall      = "install"
	OrderTypeUpgrade      = "upgrade" // B6 灰度链未点亮，枚举预留
	OrderTypeUninstall    = "uninstall"
	OrderTypeConfigUpdate = "config_update"
	OrderTypeRollback     = "rollback" // SPEC 10.3：回滚订单显式标 rollback，指向目标历史版本
)

// ---- 步骤级状态（SPEC 10.2.3：pending/running/succeeded/failed/skipped + 检查点）----

const (
	StepPending   = "pending"
	StepRunning   = "running"
	StepSucceeded = "succeeded"
	StepFailed    = "failed"
	StepSkipped   = "skipped"
)

// 主机执行行状态（orders steps JSON 内 per-host 聚合；词表与步骤级一致）。
const (
	HostRunPending   = "pending"
	HostRunRunning   = "running"
	HostRunSucceeded = "succeeded"
	HostRunFailed    = "failed"
	HostRunSkipped   = "skipped"
)

// ---- 失败五分类（SPEC 10.2.3：回执必须带类别，禁只报「失败」；10.4.4 SSH 侧失败一律映射此表）----

const (
	FailEnvPreflight = "env_preflight_failed"   // 环境预检失败=停该台待人工
	FailImageFetch   = "image_fetch_failed"     // 镜像/产物获取失败=可重试（5s→15s→45s）
	FailStart        = "container_start_failed" // 容器/服务启动失败=收集日志回执后停该台
	FailHealthCheck  = "health_check_failed"    // 健康检查失败=停该台并保留现场
	FailDataVerify   = "data_verify_failed"     // 数据验证失败=标黄待查，禁自动判成功
	FailInternal     = "internal_error"         // 平台内部错误（panic 隔离）=停该台待人工，禁拖垮进程
)

// ---- 执行阶段标记（SPEC 10.2.3「五阶段标记」原文列 6 阶段名；是 running 内进度，不是订单状态名）----

const (
	StagePreflight    = "preflight"
	StageImageFetch   = "image_fetch"   // 拉取/载入镜像（本机靶机=本地产物核验）
	StageRenderConfig = "render_config" // 渲染配置（含部署期配置落盘 0600）
	StageStartStop    = "start_stop"    // 起停容器/服务
	StageHealthCheck  = "health_check"
	StageDataVerify   = "data_verify" // 数据面验证（随下发/采集链点亮，本批 install 单如实 skipped）

	// 下发链（dispatch）专用阶段（批次二；复用 OrderStep/OrderSteps 载体——SPEC 10.3 共用同一
	// 订单/状态机/回执体系禁第二套，步骤词表按 11.6 order_schema 演进位扩充）
	StageGatePrecheck = "gate_precheck" // 闸三目标可达探测（建单后执行前复核；建单闸在 service 层）
	StageBackup       = "backup"        // 备份现文件（留最近 5 份——9.3/8.2 落地三步之一）
	StageWriteFile    = "write_file"    // 写临时文件 → cred:// 回填 → 0600 → 原子 rename（落地三步之二/三）
	StageEffect       = "effect"        // 生效矩阵动作（snmp-exporter 重启 / vmalert validate→SIGHUP）
	StageFinalVerdict = "final_verdict" // 三步终判标记步（状态只能由平台侧写——8.2 第 1 条）

	// 生命周期线（2026-11-01 返工书 4；升级/卸载执行段阶段——同一 order_schema 演进位扩充，
	// 复用同一订单/状态机/回执体系）。判败恢复不走独立步骤（引擎内恢复，回执并入失败步骤
	// detail + 事件流 + 审计）；upgrade 的三步终判=start_stop(进程在)/health_check(探活过)/
	// data_verify(数据面抽验)。
	StageBinaryBackup = "binary_backup" // upgrade：旧版二进制备份（恢复锚点，旧 sha256 留痕）
	StageServiceStop  = "service_stop"  // upgrade/uninstall：停旧版（is-active inactive 复核）
	StageBinarySwap   = "binary_swap"   // upgrade：投递新版二进制 + 远端哈希对账（停旧后进行）
	StageUnitRemove   = "unit_remove"   // uninstall：disable + 删 mibui-*.service 单元 + daemon-reload
	StageFileClean    = "file_clean"    // uninstall：删平台托管目录；数据目录按 purge_data 口径
	// ZV392 缺口3（2026-11-27）：失败单孤儿容器回收段（整单回滚单专用，只挂失败台 docker 项）。
	// 动作=reclaim_orphan_containers（docker rm -f 按 mibui.order_id+mibui.component 标签回收）。
	StageOrphanReclaim = "orphan_reclaim"
)

// ---- 执行模式与产物来源（本机靶机口径，TASK 定版点 3/4）----

const (
	ExecModeDryRun = "dry_run" // 真预检+只读通道动作+副作用步骤跳过（结果显式标注 dry_run）
	ExecModeExec   = "execute"

	ArtifactSourceLocalFile = "local_file" // 本地产物（sha256 对账）；镜像源 digest_pending 拦截
)

// ---- 审计（target_type 扩值 + action 扩值；DESIGN §3.1 注「如」非封闭枚举）----

const (
	AuditTargetDeployOrder = "deploy_order"

	AuditActionDeployOrderCreate = "deploy_order_create"
	AuditActionDeployOrderResume = "deploy_order_resume"

	// 件2/件5（2026-11-25）：整单回滚建单 / 回滚单收口 / 升级判败恢复未达成时的自动回滚。
	AuditActionDeployOrderRollback     = "deploy_order_rollback"
	AuditActionDeployOrderRollbackDone = "deploy_order_rollback_finished"
	AuditActionUpgradeAutoRollback     = "deploy_upgrade_auto_rollback"
)

// ---- 结构体 ----

// DeployOrder deploy_orders 行出参（targets/steps 为执行视图 JSON，见 OrderTargets/OrderSteps）。
// OrderProgress 单订单步骤进度（列表进度条数据面；由 steps 现算、不落库）。
type OrderProgress struct {
	StepsTotal int `json:"steps_total"`
	StepsDone  int `json:"steps_done"`
	FailedStep int `json:"failed_step"` // 展平后第一个 failed 步序号（0 起），无失败 -1
}

// OrderTargetSummary 订单目标摘要（列表「目标」列：主机名·组件键；由
// targets 计划现算，替代整份 targets JSON 进列表载荷）。
type OrderTargetSummary struct {
	HostNames     []string `json:"host_names"`
	ComponentKeys []string `json:"component_keys"`
}

type DeployOrder struct {
	ID             int64           `json:"id"`
	TaskID         *int64          `json:"task_id"` // B4 未点亮恒 null（DESIGN §3.4）
	OrderType      string          `json:"order_type"`
	PlanHash       string          `json:"plan_hash"`
	Status         string          `json:"status"`
	Targets        json.RawMessage `json:"targets"`
	Steps          json.RawMessage `json:"steps"`
	Reconciliation json.RawMessage `json:"reconciliation"` // 预留（B21 收尾对账）
	IdempotencyKey string          `json:"idempotency_key"`
	CreatedBy      *int64          `json:"created_by"`
	CreatedByName  string          `json:"created_by_name"`
	StartedAt      *int64          `json:"started_at"`
	FinishedAt     *int64          `json:"finished_at"`
	CreatedAt      int64           `json:"created_at"`
	// Progress/TargetSummary 列表接口现算透出（摘要投影专用，不落库）。
	Progress      *OrderProgress      `json:"progress,omitempty"`
	TargetSummary *OrderTargetSummary `json:"target_summary,omitempty"`
}

// ---- 部署通道模式（混合部署线 2026-11-01：systemd / docker 双通道，整单缺省 + 逐组件覆盖）----

const (
	DeployModeSystemd = "systemd" // 缺省通道：local_file 产物投递 + sudo 白名单 systemctl（WP-04 既有链，零回归基线）
	DeployModeDocker  = "docker"  // docker 通道：版本库锁定 OCI 摘要镜像 + docker compose（混合部署线）
)

// OrderTargetPlan 建单入参的计划载体（targets JSON 的事实源；组件×主机矩阵 + 执行模式 + 产物/配置引用）。
type OrderTargetPlan struct {
	OrderType     string                      `json:"order_type"`
	ExecMode      string                      `json:"exec_mode"`      // dry_run|execute
	ComponentKeys []string                    `json:"component_keys"` // 用户勾选（解析前）
	ResolvedKeys  []string                    `json:"resolved_keys"`  // 拓扑序（depends_on 补齐后）
	AutoAdded     []string                    `json:"auto_added"`
	HostIDs       []int64                     `json:"host_ids"`
	Artifacts     map[string]ArtifactRef      `json:"artifacts"`         // component_key → 产物引用（local_file）
	Configs       map[string]ConfigPayloadRef `json:"configs,omitempty"` // component_key → 部署期配置引用
	// PluginConfigs 插件配置随单送达（，2026-11-29）：configgen 生成的 external 载体版本
	// （categraf input.snmp/snmp.toml）随 docker 安装单与主配置同单落盘挂载。按（主机×组件）
	// 登记——版本锚定生成入参的 collector 实例（artifact.anchor_instance_id），多主机单各取
	// 自己实例锚定的版本；无已生成版本=空集，既有单零变化。
	PluginConfigs []PluginConfigCarry `json:"plugin_configs,omitempty"`
	// 部署通道模式（混合部署线）：DeployMode=整单缺省（空=systemd）；DeployModes=逐组件覆盖
	// （component_key → systemd|docker）。模式是计划内容的一部分（进计划哈希——同组件同主机
	// 不同模式=不同计划，幂等回放不串单）。docker 模式组件必须钉定版本库锁定版本且
	// image_digest_oci 非空（无锁定镜像不许部署）。
	DeployMode  string            `json:"deploy_mode,omitempty"`
	DeployModes map[string]string `json:"deploy_modes,omitempty"`
	// 版本钉定（建单时点固化：component_key → 所选 component_versions 行快照）；
	// 有据锁定版本落单时钉 version_id，digest_pending 只在真无锁定版本的组件上出现。
	Versions map[string]OrderVersionPin `json:"versions,omitempty"`
	// 卸载单数据目录口径（2026-11-01 返工书 4）：默认保留（false，单内明示）；true=建单请求
	// 显式勾选「连数据一并清」（前端二次确认后携入），执行面才删 <deploy_root>/{data,var}/<key>。
	PurgeData bool `json:"purge_data,omitempty"`
	// 组件注册表快照（解析结果随单固化：健康探针/端口/双模口径以建单时点为准）
	Components map[string]Component `json:"components,omitempty"`
	// BinaryVersion 建单时运行中平台服务的构建版本（git 短 SHA；F-C1b：失败单在
	// 二进制版本变更后允许真建新单的判定依据——空=建单于版本记录功能上线之前）。
	BinaryVersion string   `json:"binary_version,omitempty"`
	Notes         []string `json:"notes,omitempty"`

	// ClusterSpec 集群组逐节点单的拓扑快照（方案 B）：docker 渲染时 vminsert/vmselect
	// 的 -storageNode 全集来源（关联缺位时按拓扑取全部 storage 节点主机地址，
	// 禁退化为仅本机——多机集群数据面必须见全集）。非集群单为空。
	ClusterSpec *ClusterSpec `json:"cluster_spec,omitempty"`

	// ClusterBase  集群组隔离基（随组单固化）：0=存量口径（端口/落位
	// 原样）；>0 时集群四组件端口按 基×100 偏移、落位 slug 带 -g<基> 后缀。
	// 非集群单恒 0。建单时由 api 层按组行 isolation_base 写入。
	ClusterBase int `json:"cluster_base,omitempty"`

	// ClusterGroupID 整群回滚成员退役单的组归属（>0=集群组整群回滚逐成员
	// 退役单）：组回滚由组流程统一协调拆除次序（只对已下发组开放、先解
	// 析在场化身行才建单），同实例在途互斥对这类单豁免——互斥防的是独立
	// 退役与在途 install 的无协调竞态，不是组内拆除。非组回滚单恒 0。
	ClusterGroupID int64 `json:"cluster_group_id,omitempty"`

	// NightingaleGroupSpec 夜莺成组部署规格（ 第 29 组件线 2026-11-27）：MySQL＋Redis 与夜莺
	// 成组一单部署——同单下发、整组回滚（任一失败整组回滚，不留半成品）。含夜莺的 install 单建单
	// 闸强制要求携带（建单闸在 api 层）；空=非夜莺组单，对既有单零影响。组参数随单固化：
	// 新管理员口令只存凭据档案引用（禁口令材料入计划），VM 数据源快照供部署后自动登记。
	NightingaleGroup *NightingaleGroupSpec `json:"nightingale_group,omitempty"`

	// 件2 部署单整单回滚（2026-11-25）：RollbackKind=deploy_order 标记本单为部署单整单回滚
	// （deploy_orders.order_type=rollback；plan.OrderType=upgrade——执行段=以上一版为目标的
	// 反向升级，同一升级步骤链/同一判败恢复/同一三步终判）。逐主机×组件目标见 RollbackItems。
	RollbackKind    string            `json:"rollback_kind,omitempty"`
	RollbackOfOrder int64             `json:"rollback_of_order,omitempty"` // 被回滚的原订单号
	RollbackTrigger string            `json:"rollback_trigger,omitempty"`  // manual|auto_upgrade_failed
	RollbackItems   []RollbackItemPin `json:"rollback_items,omitempty"`

	// ZV392 缺口3（2026-11-27）：失败单孤儿容器回收项（docker 通道）。失败台×docker 组件
	// 无实例行、卸载单与版本回滚都够不着——按订单标签回收本单容器是唯一收口。
	RollbackReclaims []RollbackReclaimPin `json:"rollback_reclaims,omitempty"`

	// 件5 升级带配置（2026-11-25）：逐主机×组件「配置带过去」登记（新版模板重渲染＋人工改动
	// 确认后落成的配置版本；执行段在换二进制后、起新版前落盘，判败随旧版二进制一并恢复）。
	UpgradeConfigs []UpgradeConfigCarry `json:"upgrade_configs,omitempty"`
}

// RollbackKindDeployOrder 部署单整单回滚标记（OrderTargetPlan.RollbackKind）。
const RollbackKindDeployOrder = "deploy_order"

// 整单回滚触发来源（OrderTargetPlan.RollbackTrigger）。
const (
	RollbackTriggerManual        = "manual"
	RollbackTriggerUpgradeFailed = "auto_upgrade_failed"
)

// NightingaleGroupSpec 夜莺成组部署规格（ 第 29 组件线 2026-11-27）：
// MySQL＋Redis 与夜莺（n9e）成组一单部署——同单下发、整组回滚（任一失败整组回滚，不留半成品）。
// 组参数随单固化（与 ClusterSpec 同构的计划扩展位）：新管理员口令只存凭据档案引用（禁口令材料
// 入计划/审计/回执——SPEC 10.4.2 同口径）；VM 数据源快照供部署后自动登记进夜莺（不许人工在
// 夜莺界面里配）。执行面实现在 service/deploy/nightingale.go（运行侧唯一口径）。
type NightingaleGroupSpec struct {
	// AdminUsername 夜莺超管账号名（官方默认 root；改密作用对象）。
	AdminUsername string `json:"admin_username"`
	// AdminPasswordCredentialID 首次部署强制改密的新口令凭据档案（credentials.id 引用）。
	// 引擎执行时经 masterkey.DecryptWithAudit 解密、只驻内存；=0 非法（未设新口令不许出组单）。
	AdminPasswordCredentialID int64 `json:"admin_password_credential_id"`
	// MySQLCredentialID 组内 MySQL 专用账号（n9e@n9e 库）口令凭据档案（credentials.id 引用）：
	// n9e DSN 与 mysql 服务 env_file 同源（引擎渲染步解密生成 0600 环境文件，不进计划原文）。
	MySQLCredentialID int64 `json:"mysql_password_credential_id"`
	// VMDataSourceID/Name/URL VictoriaMetrics 数据源快照（平台 datasources 行，kind=victoriametrics）。
	// URL 为建单时点解析值；夜莺侧登记时会做真实连通性检查，不可达即部署判败（不涂绿）。
	VMDataSourceID   int64  `json:"vm_datasource_id"`
	VMDataSourceName string `json:"vm_datasource_name"`
	VMDataSourceURL  string `json:"vm_datasource_url"`
	// Mode 部署模式（2026-12-11 用户令补 systemd 二进制模式）：空/docker=成组整组
	// （MySQL+Redis 伴生容器）；systemd=官方 n9e 二进制 systemd 通道，外接已有
	// MySQL/Redis（连接参数下四字段，口令仍只存凭据引用）。
	Mode string `json:"mode,omitempty"`
	// Companion systemd 模式隐藏伴生库（2026-12-11 用户亲令）：MySQL/Redis 不单独
	// 显现为组件，随夜莺一单关联部署（伴生容器、回环端口、口令凭据库）；false=外接已有库。
	Companion bool `json:"companion,omitempty"`
	// MySQLAddr/User/DB systemd 模式外接 MySQL 连接参数（host:port/账号/库名）。
	MySQLAddr string `json:"mysql_addr,omitempty"`
	MySQLUser string `json:"mysql_user,omitempty"`
	MySQLDB   string `json:"mysql_db,omitempty"`
	// RedisAddr systemd 模式外接 Redis 地址（host:port）；RedisPasswordCredentialID
	// 可空（无口令 Redis）。
	RedisAddr                 string `json:"redis_addr,omitempty"`
	RedisPasswordCredentialID int64  `json:"redis_password_credential_id,omitempty"`
}

// RollbackItemPin 整单回滚的单项目标（一台主机上的一个组件回到原订单之前的状态）。
type RollbackItemPin struct {
	HostID       int64             `json:"host_id"`
	ComponentKey string            `json:"component_key"`
	FromVersion  string            `json:"from_version,omitempty"` // 回滚前登记版本（显示用）
	To           OrderVersionPin   `json:"to"`                     // 回到的版本（上一个成功订单的钉定版本）
	Artifact     ArtifactRef       `json:"artifact"`               // 上一版二进制产物（建单时复核 sha256）
	PrevOrderID  int64             `json:"prev_order_id"`          // 上一版来源订单
	Config       *ConfigRestorePin `json:"config,omitempty"`       // 配置回写（nil=本项不动配置）
}

// RollbackReclaimPin 失败单孤儿容器回收项（ZV392 缺口3）：一台主机上一个 docker 组件的
// 「按订单标签回收本单容器」目标（mibui.order_id=<ReclaimOrderID> + mibui.component=<key>）。
type RollbackReclaimPin struct {
	HostID         int64  `json:"host_id"`
	ComponentKey   string `json:"component_key"`
	ReclaimOrderID int64  `json:"reclaim_order_id"` // 被回收容器所属的失败原单号
	Reason         string `json:"reason,omitempty"` // 建单时点的人话原因（预览与审计同源）
}

// ConfigRestorePin 整单回滚的配置回写目标（写回上一版配置版本的内容；曾生效的版本收口推回 active）。
type ConfigRestorePin struct {
	TargetID          int64  `json:"target_id,omitempty"`
	FilePath          string `json:"file_path"`                   // 目标机绝对路径
	RestoreVersionID  int64  `json:"restore_version_id"`          // 写回内容来源版本
	PromoteActive     bool   `json:"promote_active"`              // 恢复版本曾生效：收口推回 active（回滚恢复特例）
	FailedVersionID   int64  `json:"failed_version_id,omitempty"` // 被回滚的配置版本（状态机收尾）
	CredentialBearing bool   `json:"credential_bearing"`
}

// UpgradeConfigCarry 升级单「配置带过去」登记（一台主机上一个组件的一个受管配置文件）。
type UpgradeConfigCarry struct {
	HostID            int64  `json:"host_id"`
	ComponentKey      string `json:"component_key"`
	TargetID          int64  `json:"target_id"`
	FilePath          string `json:"file_path"`       // 目标机绝对路径（归一化后）
	VersionID         int64  `json:"version_id"`      // 带过去的新配置版本（新版模板重渲染＋确认的人工改动）
	BaseVersionID     int64  `json:"base_version_id"` // 升级前的当前配置版本（0=平台无记录）
	BaseIsActive      bool   `json:"base_is_active"`  // 升级前当前配置是否为平台生效版本
	CredentialBearing bool   `json:"credential_bearing"`
}

// OrderVersionPin 落单钉定的版本快照（version_id+版本串+制品摘要；产物对账以 ImageDigest 为准）。
// ImageDigestOCI=镜像 manifest 摘要锁定（0009 列；docker 通道 compose 按此引用，空=未锁定镜像）。
type OrderVersionPin struct {
	VersionID      int64  `json:"version_id"`
	Version        string `json:"version"`
	ImageDigest    string `json:"image_digest"`
	ImageDigestOCI string `json:"image_digest_oci,omitempty"`
}

// ConfigPayloadRef 部署期配置引用（config_versions 内 draft/generate 产物；cred:// 由通道层回填）。
type ConfigPayloadRef struct {
	ConfigVersionID   int64  `json:"config_version_id"`
	FilePath          string `json:"file_path,omitempty"` // 目标机绝对路径；空=引擎缺省 <deploy_root>/etc/<key>/config
	CredentialBearing bool   `json:"credential_bearing"`  // → 0600 落盘判定依据（§18.1）
}

// PluginConfigCarry 插件配置随单引用：external 载体生成版本 → 部署期落盘 +
// compose 目录挂载。HostPath=主机侧落盘路径（<deploy_root>/etc/categraf/input.snmp/snmp.toml，
// 与 config.toml 落盘同根 etc/categraf/）；ContainerDir=容器侧挂载目录（/etc/categraf/conf/
// input.snmp——目录挂载：落盘走临时文件+原子改名，单文件挂载会因 inode 脱钩看不到新文件，
// 目录挂载同目录内改名即时可见，重启后由 local 提供方加载——与 categraf 加载口径一致）。
type PluginConfigCarry struct {
	HostID            int64  `json:"host_id"`
	ComponentKey      string `json:"component_key"`
	ConfigVersionID   int64  `json:"config_version_id"`
	HostPath          string `json:"host_path"`
	ContainerDir      string `json:"container_dir"`
	CredentialBearing bool   `json:"credential_bearing"`
}

// EffectActionPlan 下发订单的生效动作快照（建单时点 effect_matrix 行固化——矩阵回填不追溯改单）。
type EffectActionPlan struct {
	ConfigKind   string `json:"config_kind"`
	EffectAction string `json:"effect_action"` // restart|signal|pending_verify（pending_verify 建单前已被锁定闸拦截）
	EffectMode   string `json:"effect_mode"`   // restart|reload
	EffectSignal string `json:"effect_signal,omitempty"`
	Verified     int    `json:"verified"`
}

// DispatchSlice 下发分片（多实例逐片滚动——SPEC 8.2.4：上一片三步终判过才许动下一片）。
// 一片=一个目标机上的一个组件实例；主分片为下发的 config_version 所属 target，
// 其余分片为同组件同内容的扩展下发目标（其 config_targets.active_version_id 指针推进
// 留 WP-06 对账/收编批次——单机局限注记见 PROGRESS T2）。
type DispatchSlice struct {
	HostID       int64  `json:"host_id"`
	HostName     string `json:"host_name,omitempty"`
	MgmtIP       string `json:"mgmt_ip,omitempty"`
	InstanceID   *int64 `json:"instance_id,omitempty"` // external_generation_target 载体经  归属解析后非空
	InstanceName string `json:"instance_name,omitempty"`
	FilePath     string `json:"file_path"` // 目标机绝对路径（归一化后；T2 归一化规则见 service/dispatch）
	UnitName     string `json:"unit_name"` // 生效动作对象（systemd=mibui-<key>.service；docker=compose 项目名 mibui-<key>）
	// ContainerName docker 通道实例的容器名（mibui-<key>；非空=生效动作用容器重启——
	// ：docker 通道实例无 systemd unit，生效矩阵 restart 对其走 docker restart）。
	ContainerName string `json:"container_name,omitempty"`
	BackupOf      string `json:"backup_of,omitempty"` // 回滚依据：下发前备份文件路径（通道侧 <file>.platform-backups/）
	// 分组下发分片级绑定（缺口① C 案，2026-12-05）：GroupMode 订单里每片绑自己的
	// 版本/target/生效矩阵/回滚基线；零值=沿用 plan 级字段（旧单计划 JSON 逐字兼容）。
	ConfigVersionID       int64             `json:"config_version_id,omitempty"`
	TargetID              int64             `json:"target_id,omitempty"`
	ContentHash           string            `json:"content_hash,omitempty"`
	CredentialBearing     bool              `json:"credential_bearing,omitempty"`
	Effect                *EffectActionPlan `json:"effect,omitempty"`
	RollbackBaseVersionID int64             `json:"rollback_base_version_id,omitempty"`
	ExpectedSampleDelta   json.RawMessage   `json:"expected_sample_delta,omitempty"`
}

// DispatchTargetPlan 下发订单 targets JSON 载体（order_type=config_update|rollback）。
type DispatchTargetPlan struct {
	OrderType             string           `json:"order_type"`
	ExecMode              string           `json:"exec_mode"`                   // dry_run|execute（与部署链同一口径）
	ConfigVersionID       int64            `json:"config_version_id"`           // 下发版本（rollback 单=被恢复的历史版本）
	FailedVersionID       int64            `json:"failed_version_id,omitempty"` // rollback 单：被判败回滚的版本
	RollbackOfOrder       int64            `json:"rollback_of_order,omitempty"` // 回滚单指向的原下发单
	TargetID              int64            `json:"target_id"`                   // 主分片所属 config_target
	ComponentKey          string           `json:"component_key"`
	ComponentID           int64            `json:"component_id"`
	Carrier               string           `json:"carrier"`                       // component_instance|external_generation_target
	CredentialBearing     bool             `json:"credential_bearing"`            // → 0600 落盘（§18.1）
	ContentHash           string           `json:"content_hash"`                  // 下发内容整文件 sha256（投递对账键）
	Effect                EffectActionPlan `json:"effect"`                        // 生效矩阵行快照（建单时点）
	RollbackBaseVersionID int64            `json:"rollback_base_version_id"`      // 建单时点主 target 的现行 active 版本（判败自动回滚目标）
	RestoreFromBackup     bool             `json:"restore_from_backup,omitempty"` // 无平台基线版本时从主机备份恢复（首次下发判败的回滚源=host 侧 pre-dispatch 备份）
	// 下发尝试世系（P0-1 双配置联动治本，2026-11-27）：首发缺省（0/空）→计划哈希
	// 与旧版逐字一致、幂等口径不变；失败单之后的新尝试 Attempt≥2 且
	// SupersedesOrderID 指向被取代的终态失败单——哈希随之不同，不再回放旧失败单。
	Attempt           int   `json:"attempt,omitempty"`
	SupersedesOrderID int64 `json:"supersedes_order_id,omitempty"`
	// PromoteRestored 公开配置回滚特例（WP-06）：restore 落地后把被恢复版本推回 active
	//（SPEC 3.10 active 推进特例=收编采纳/回滚订单显式指向历史版本；自动回滚单不置位——
	// 其恢复目标本就是建单时点 active，指针不动）。
	PromoteRestored bool `json:"promote_restored,omitempty"`
	// GroupMode 分组下发（缺口① C 案）：多版本同单落地、全落地后联合终判、
	// 任一判败整组回滚。plan 级 ConfigVersionID 等字段=首成员（载体兼容），
	// 真绑定在各分片上。一期约束：同主机、≤3 版本、target/file 不重复。
	GroupMode           bool            `json:"group_mode,omitempty"`
	ExpectedSampleDelta json.RawMessage `json:"expected_sample_delta,omitempty"` // 8.2 步三对账依据（随版本落库）
	DiffSummary         json.RawMessage `json:"diff_summary,omitempty"`
	Slices              []DispatchSlice `json:"slices"`
	Notes               []string        `json:"notes,omitempty"`
}

// ArtifactRef 本地产物引用（digest_pending 口径下的本机靶机形态；镜像源禁编造 digest）。
type ArtifactRef struct {
	Source    string `json:"source"` // local_file
	Path      string `json:"path"`   // 平台侧文件路径（引擎只读；sha256 对账后经通道投递）
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	Note      string `json:"note,omitempty"`
}

// OrderStep 单个执行步骤（orders steps JSON 内；检查点标记=checkpoint）。
type OrderStep struct {
	Seq          int64           `json:"seq"`
	ComponentKey string          `json:"component_key"` // 预检步骤为空串
	Stage        string          `json:"stage"`         // 六阶段标记（SPEC 10.2.3）
	Action       string          `json:"action"`
	Status       string          `json:"status"`
	Checkpoint   bool            `json:"checkpoint"` // 检查点：续装从此之后的失败步重跑，已检查点步骤不重跑
	StartedAt    *int64          `json:"started_at,omitempty"`
	FinishedAt   *int64          `json:"finished_at,omitempty"`
	ErrorClass   string          `json:"error_class,omitempty"` // 失败五分类（SPEC 10.2.3：禁只报失败）
	Error        string          `json:"error,omitempty"`
	Detail       json.RawMessage `json:"detail,omitempty"` // 步骤回执（命令输出摘要/哈希/探活证据；禁凭据材料）
}

// PreflightItem 预检单项回执（SPEC 10.2.2 六项逐项）。
type PreflightItem struct {
	Check  string `json:"check"`  // channel_ready|host_key_fingerprint|disk_space|port_conflict|clock_skew|runtime_ready
	Result string `json:"result"` // pass|warn|fail
	Detail string `json:"detail"`
}

// HostRun 每台主机的执行视图（orders steps JSON 数组元素）。
type HostRun struct {
	HostID int64 `json:"host_id"`
	// SliceIndex 分片序号（缺口① C 案跟进修）：同主机多分片时 saveSteps 按
	// (HostID, SliceIndex) 定位本条，旧 JSON 无此字段时解为 0、单分片订单不受影响。
	SliceIndex   int             `json:"slice_index,omitempty"`
	HostName     string          `json:"host_name"`
	MgmtIP       string          `json:"mgmt_ip"`
	Status       string          `json:"status"`
	FailureClass string          `json:"failure_class,omitempty"`
	FailureMsg   string          `json:"failure_msg,omitempty"`
	Preflight    []PreflightItem `json:"preflight,omitempty"`
	Steps        []OrderStep     `json:"steps"`
}

// OrderSteps orders.steps JSON 的解析形态。
type OrderSteps struct {
	Hosts []HostRun `json:"hosts"`
}

// LegalOrderTransition 订单级合法迁移表（状态机守卫；draft 仅供编辑期，建单即 queued）。
func LegalOrderTransition(from, to string) bool {
	switch from {
	case OrderQueued:
		return to == OrderRunning || to == OrderFailed // 全台预检秒败可直落终态
	case OrderRunning:
		return to == OrderSucceeded || to == OrderPartialFail || to == OrderFailed || to == OrderRolledBack // rolled_back=回滚单验活成功收尾（SPEC 10.3/11.7）
	case OrderSucceeded, OrderPartialFail, OrderFailed:
		return to == OrderRunning // 检查点续装：终态复归 running（同订单，10.2.3 续装共用状态机）
	case OrderDraft, OrderRolledBack:
		return false
	}
	return false
}
