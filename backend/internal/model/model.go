// Package model —— 表结构对应的结构体与枚举（枚举集中定义，禁散落字符串；SPEC 3.2/3.5）。
package model

import "encoding/json"

// ---- 组件注册表枚举 ----

const (
	OriginSeed              = "seed"
	OriginPlatformExtension = "platform_extension"

	TierCore      = "core"
	TierStandard  = "standard"
	TierOptional  = "optional"
	TierExtension = "extension"

	CategoryStorage    = "storage"
	CategoryScrape     = "scrape"
	CategorySNMP       = "snmp"
	CategoryAlert      = "alert"
	CategoryLog        = "log"
	CategoryTracing    = "tracing"
	CategoryProfile    = "profile"
	CategoryViz        = "viz"
	CategoryProbe      = "probe"
	CategoryTopology   = "topology"
	CategoryAgentProxy = "agent_proxy"

	EffectReload        = "reload"
	EffectRestart       = "restart"
	EffectPendingVerify = "pending_verify"

	DataModePull = "pull"
	DataModePush = "push"
	DataModeNA   = "na"
)

// ---- 实例/主机/设备状态（拿不到显 unknown，禁默认绿） ----

const (
	InstanceUnknown    = "unknown"
	InstanceDeploying  = "deploying"
	InstanceRunning    = "running"
	InstanceDegraded   = "degraded"
	InstanceDown       = "down"
	InstanceUndeployed = "undeployed"

	HostUnknown     = "unknown"
	HostReachable   = "reachable"
	HostUnreachable = "unreachable"

	DeviceUnknown    = "unknown"
	DeviceCollecting = "collecting"
	DeviceSilent     = "silent"
	DeviceAuthFailed = "auth_failed"
	DeviceUnreach    = "unreachable"

	AgentOnline       = "online"
	AgentLate         = "late" // 迟到（30–90s 窗口，仅注记；repo.AgentForHost 判定，仍在失联阈值内）
	AgentOffline      = "offline"
	AgentUnknown      = "unknown"
	AgentNotInstalled = "not_installed"

	HealthOK      = "ok"
	HealthWarn    = "warn"
	HealthDown    = "down"
	HealthUnknown = "unknown"
	HealthGrey    = "grey"

	EdgeOriginConfigRef = "config_ref"
	EdgeOriginDiscovery = "discovery"
	EdgeOriginDeploy    = "deploy"

	EdgeStateConfirmed  = "confirmed"
	EdgeStateUnilateral = "unilateral"
	EdgeStateStale      = "stale"
	EdgeStateExpired    = "expired"
	EdgeStateUnknown    = "unknown"

	RolePrimary = "primary"
	RoleAux     = "aux"
)

// ---- 账号/审计枚举（WP-02 B1/B2/B3；集中定义禁散写，DESIGN §3.0/§3.1）----

const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleViewer   = "viewer"

	UserStatusActive   = "active"
	UserStatusDisabled = "disabled"

	AuditResultSuccess = "success"
	AuditResultFailed  = "failed"
	AuditResultPartial = "partial"
)

// 审计 action 取值（埋点随功能逐步接入，SPEC B3；DESIGN §3.1 注为「如」非封闭枚举）。
const (
	AuditActionLogin             = "login"
	AuditActionLoginFailed       = "login_failed"
	AuditActionLoginLocked       = "login_locked"
	AuditActionLogout            = "logout"
	AuditActionDangerBlocked     = "danger_confirm_blocked" // ：免登录模式高危口被二次确认闸拦下
	AuditActionUserCreate        = "user_create"
	AuditActionUserUpdate        = "user_update"
	AuditActionUserDisable       = "user_disable"
	AuditActionHostCreate        = "host_create"
	AuditActionHostUpdate        = "host_update"
	AuditActionHostRetire        = "host_retire"
	AuditActionHostDockerDetect  = "host_docker_detect"  // Docker/系统信息检测回写（task-hostdocker DK-3：每次检测写 source 与时间并审计）
	AuditActionHostDockerInstall = "host_docker_install" // 可选安装 Docker（DK-5：操作者/主机/命令清单指纹/回验结论全程审计）
	AuditActionMasterKeyInit     = "master_key_init"
	AuditActionCredentialDecrypt = "credential_decrypt"      // SPEC 13.2：解密必进审计；钩子本包落，WP-03 凭据链消费
	AuditActionBackupCreate      = "platform_backup_create"  // B8 平台备份创建（task-fix-backups：文件名/sha256/大小入 detail）
	AuditActionBackupRestore     = "platform_backup_restore" // B8 恢复发起（待恢复状态武装；实际换文件由脚本停服执行）
	// SSH 一键启用设备 SNMP（2026-12-10 原项目功能补齐）：detect 只读、execute 高危写命令。
	AuditActionSSHSNMPDetect  = "device_ssh_snmp_detect"  // 品牌检测+SNMP 状态检查（只读）
	AuditActionSSHSNMPExecute = "device_ssh_snmp_execute" // 一键启用执行（命令哈希/逐条结果/GET 验证入 detail，凭据只记 ID）
)

// 平台备份 kind/status 取值（DESIGN §3.8 platform_backups 定版枚举；B8 最小闭环消费）。
const (
	BackupKindScheduled  = "scheduled"   // 计划任务生成（B19 定时备份；本期未做，留枚举）
	BackupKindManual     = "manual"      // API 手动创建
	BackupKindPreRestore = "pre_restore" // 恢复武装前自动预备份

	BackupStatusCreated  = "created"  // 文件已落盘、账已落行
	BackupStatusVerified = "verified" // sha256 已实算核过（创建即算，故 manual/pre_restore 落行即 verified）
	BackupStatusRestored = "restored" // 已发起恢复武装（换文件后随库回滚，恢复库内仍是 verified）
	BackupStatusFailed   = "failed"   // 计划任务失败态（本期未消费，留枚举）
)

// 审计 target_type 取值（DESIGN §3.1 注；014 补遗登记六项扩值随其消费包启用，本包只集中登记）。
const (
	AuditTargetUser     = "user"
	AuditTargetHost     = "host"
	AuditTargetPlatform = "platform" // 平台自身对象（主密钥等）

	// 变更 014 补遗（DESIGN §014.3）登记扩值：
	AuditTargetJobTemplate          = "job_template"
	AuditTargetVariableSet          = "variable_set"
	AuditTargetRack                 = "rack"
	AuditTargetIPAddress            = "ip_address"
	AuditTargetDeviceConfigTemplate = "device_config_template"
	AuditTargetDeviceConfigVersion  = "device_config_version"

	// WP-10 缺口 A-4 执行令牌仲裁面（SPEC 11.8 接管审计形态定版 target_type=exec_token）：
	AuditTargetExecToken = "exec_token"
)

// DemoLabelPrefix 演示数据显式打标前缀（后端与前端共同识别；演示数据不许冒充真实状态）。
const DemoLabelPrefix = "[演示] "

// IsDemoLabel 判定标签是否演示数据。
func IsDemoLabel(label string) bool {
	return len(label) >= len(DemoLabelPrefix) && label[:len(DemoLabelPrefix)] == DemoLabelPrefix
}

// ---- 组件（注册表） ----

// HealthProbe 探活口径（DESIGN §3.4：出参为结构化 JSON，snake_case 键名，禁字符串二次编码）。
// 注册表层：{type: http_endpoint|tcp_port|process|metrics_up|none, endpoint, verified, note}；
// 实例层：类型 http|tcp|process + 端点/端口。
type HealthProbe struct {
	Type     string `json:"type"`
	Endpoint string `json:"endpoint,omitempty"`
	Port     string `json:"port,omitempty"`
	Verified *bool  `json:"verified,omitempty"`
	Note     string `json:"note,omitempty"`
}

// PortEntry 端口登记（DESIGN §3.4：[{port, protocol, exposure, note}]）。
type PortEntry struct {
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
	Exposure string `json:"exposure"`
	Note     string `json:"note,omitempty"`
}

// ConfigFile 受管配置文件清单条目（[{name, format}]）。
type ConfigFile struct {
	Name   string `json:"name"`
	Format string `json:"format"`
}

// ScanEvidence 源仓库扫描实物证据（config 目录、文件清单、compose 主/伴生服务引用）。
type ScanEvidence struct {
	ConfigDir     string   `json:"config_dir"`
	Files         []string `json:"files"`
	PrimaryRefs   []string `json:"primary_compose_refs"`
	CompanionRefs []string `json:"companion_compose_refs"`
}

type Component struct {
	ID              int64        `json:"id"`
	Key             string       `json:"key"`
	Name            string       `json:"name"`
	DisplayName     string       `json:"display_name"`
	Role            string       `json:"role"`
	Origin          string       `json:"origin"`
	Optional        int          `json:"optional"`
	Tier            string       `json:"tier"`
	Category        string       `json:"category"`
	Description     string       `json:"description"`
	ImageRef        string       `json:"image_ref"`
	ImageSourceTag  string       `json:"image_source_tag"`
	DigestPending   int          `json:"digest_pending"`
	DataModeApplies int          `json:"data_mode_applies"`
	HealthProbe     HealthProbe  `json:"health_probe"`
	Ports           []PortEntry  `json:"ports"`
	DependsOn       []string     `json:"depends_on"`
	ConfigFiles     []ConfigFile `json:"config_files"`
	EffectMode      string       `json:"effect_mode"`
	ScanEvidence    ScanEvidence `json:"scan_evidence"`
	CreatedAt       int64        `json:"created_at"`
}

// OptionalNote 两层规则红线：可选组件必须带注记（SPEC 1.4）。
func (c *Component) OptionalNote() string {
	if c.Optional == 1 {
		return "平台功能不依赖此组件（optional：不进必需组件集、不进默认部署组合、没装不扣平台健康分）"
	}
	return ""
}

type ComponentVersion struct {
	ID          int64  `json:"id"`
	ComponentID int64  `json:"component_id"`
	Version     string `json:"version"`
	ImageDigest string `json:"image_digest"`
	// ImageDigestOCI 镜像 manifest 摘要锁定（0009 列；docker 通道按此引用 `ref@sha256:<oci>`；
	// 空=未锁定镜像摘要——docker 通道不许部署该版本，不编造）。
	ImageDigestOCI  string          `json:"image_digest_oci"`
	DigestPending   int             `json:"digest_pending"`
	Ports           []PortEntry     `json:"ports"`
	DependsOn       []string        `json:"depends_on"`
	ConfigTemplates json.RawMessage `json:"config_templates"`
	EffectMode      string          `json:"effect_mode"`
	MinAgentVersion string          `json:"min_agent_version"`
	// IsDefault 该组件默认版（0012 列；VS-4：每组件恰一——部分唯一索引钉死；
	// 新锁版入库不自动抢默认，改默认走组件管理页接口且入审计）。
	IsDefault int `json:"is_default"`
	// VerifyStatus 版本行三方验态（0015 列；返工书 12）：verified=版本号与 upstream release tag
	// 存在性、资产文件名、落库 sha256 与官方资产实算值三对证据一致；pending_verify=未验或验不过
	// （原因逐行注记，禁整表批量翻转）。
	VerifyStatus string `json:"verify_status"`
	CreatedAt    int64  `json:"created_at"`
}

// ---- 主机与 Agent ----

type Host struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	MgmtIP        string `json:"mgmt_ip"`
	SSHPort       int    `json:"ssh_port"`
	SSHUser       string `json:"ssh_user"`
	CredentialID  *int64 `json:"credential_id"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	Site          string `json:"site"`
	AgentExpected int    `json:"agent_expected"`
	Status        string `json:"status"`
	LastProbeAt   *int64 `json:"last_probe_at"`
	Remark        string `json:"remark"`
	// B5 档案补列（0003 迁移；TASK 定版点 1）：一期无探测通道，docker_version/disk_summary
	// 未登记为 null（界面显「未探测」）；labels 为 JSON 键值对对象；group_name 一期单组文本。
	DockerVersion *string         `json:"docker_version"`
	DiskSummary   *string         `json:"disk_summary"`
	Labels        json.RawMessage `json:"labels"`
	GroupName     string          `json:"group_name"`
	// SSH host key 指纹（0007 迁移；SPEC 10.4.2：纳管时登记、每连强制比对、禁一键信任）。
	// 形态 OpenSSH `SHA256:<base64>`；未登记 null → 部署预检 fail（不许静默信任新指纹）。
	HostKeyFingerprint *string `json:"host_key_fingerprint"`
	// Docker 三态事实源（0011 迁移；task-hostdocker DK-1）：state 唯一权威，
	// docker_version 老字段回写兼容（installed→版本串 / absent→'absent' / unknown→NULL），
	// 并存时以 docker_state 为准。absent/unknown 时版本字段为空。
	DockerState        string  `json:"docker_state"`
	ComposeVersion     *string `json:"compose_version"`
	DockerDetectedAt   *int64  `json:"docker_detected_at"`
	DockerDetectSource string  `json:"docker_detect_source"`
	// 系统信息采集落库（0011 迁移；HM-4：agent 盘点为正道、SSH 兜底；详情区2 只读这份）。
	// arch 复用上方既有 Arch 列回写。
	OSName          *string `json:"os_name"`
	OSVersion       *string `json:"os_version"`
	Kernel          *string `json:"kernel"`
	CPUCores        *int    `json:"cpu_cores"`
	MemMB           *int    `json:"mem_mb"`
	DiskGB          *int    `json:"disk_gb"`
	SysDetectedAt   *int64  `json:"sys_detected_at"`
	SysDetectSource string  `json:"sys_detect_source"`
	CreatedAt       int64   `json:"created_at"`
	UpdatedAt       int64   `json:"updated_at"`
}

// Docker 三态（DK-1 词表，枚举集中禁散落字符串）。
const (
	DockerStateInstalled = "installed" // 实测 docker --version 有值
	DockerStateAbsent    = "absent"    // 实测命令缺席（exit 127）
	DockerStateUnknown   = "unknown"   // 未检测（默认；禁在任何一处渲染成「无 Docker」）
)

// 检测来源（docker_detect_source / sys_detect_source 词表）。
const (
	DetectSourceAgent         = "agent"          // agent 注册/快照盘点（正道）
	DetectSourceSSH           = "ssh"            // 平台经绑定凭据 SSH 实测（兜底）
	DetectSourceManualInstall = "manual-install" // 平台「安装 Docker」回验全过后回写
)

type AgentState struct {
	Status       string `json:"status"` // online|offline|unknown|not_installed
	AgentVersion string `json:"agent_version,omitempty"`
	LastSeenAt   *int64 `json:"last_seen_at,omitempty"`
	Note         string `json:"note,omitempty"`
}

type ComponentInstance struct {
	ID              int64       `json:"id"`
	ComponentID     int64       `json:"component_id"`
	ComponentKey    string      `json:"component_key"`
	VersionID       *int64      `json:"version_id"`
	HostID          int64       `json:"host_id"`
	HostName        string      `json:"host_name"`
	Name            string      `json:"name"`
	DataMode        string      `json:"data_mode"`
	ExpectedVersion string      `json:"expected_version"`
	AgentManaged    int         `json:"agent_managed"`
	UnitName        string      `json:"unit_name"`
	ContainerName   string      `json:"container_name"`
	HealthProbe     HealthProbe `json:"health_probe"`
	Status          string      `json:"status"`
	CreatedAt       int64       `json:"created_at"`
	UpdatedAt       int64       `json:"updated_at"`
}

// ---- 端点指向（endpoints 线：平台侧可编辑的部署后地址指向，0008 迁移）----

// EndpointPointing 一条端点指向覆盖：某主机上某组件数据面地址（host:port）的平台侧登记值。
// 粒度两级：主机级（InstanceID=nil）/ 部署级（InstanceID 非空，压过主机级）。
// 无覆盖行时各消费面维持既有派生口径（mgmt_ip+注册表端口）——覆盖为纯增量。
type EndpointPointing struct {
	ID             int64           `json:"id"`
	HostID         int64           `json:"host_id"`
	InstanceID     *int64          `json:"instance_id"`
	ComponentKey   string          `json:"component_key"`
	Endpoint       string          `json:"endpoint"`
	PrecheckResult json.RawMessage `json:"precheck_result"`
	Note           string          `json:"note"`
	CreatedBy      *int64          `json:"created_by"`
	CreatedAt      int64           `json:"created_at"`
	UpdatedAt      int64           `json:"updated_at"`
}

// 指向的解析来源（resolved.source 出参；口径显形禁冒充）。
const (
	EndpointSourceDerived     = "derived"           // 派生默认：主机 mgmt_ip + 注册表端口（现口径）
	EndpointSourceOverridden  = "overridden"        // 主机级覆盖
	EndpointSourceOverriddenI = "overridden_deploy" // 部署级覆盖（单实例）
)

// ---- 图 ----

type GraphNode struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	RefID     string `json:"ref_id"`
	Label     string `json:"label"`
	Layer     string `json:"layer"`
	HostID    *int64 `json:"host_id"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

type GraphEdge struct {
	ID               int64  `json:"id"`
	SrcNodeID        int64  `json:"src_node_id"`
	DstNodeID        int64  `json:"dst_node_id"`
	Origin           string `json:"origin"`
	Relation         string `json:"relation"`
	PrimaryBindingID *int64 `json:"primary_binding_id"`
	LastSeenAt       *int64 `json:"last_seen_at"`
	ExpiresAt        *int64 `json:"expires_at"`
	State            string `json:"state"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
}

type EdgeMetricBinding struct {
	ID             int64  `json:"id"`
	EdgeID         int64  `json:"edge_id"`
	MetricKey      string `json:"metric_key"`
	PromqlTemplate string `json:"promql_template"`
	Role           string `json:"role"`
	Unit           string `json:"unit"`
	SourceTable    string `json:"source_table"`
	DerivedFormula string `json:"derived_formula"`
	Verified       int    `json:"verified"`
	CreatedAt      int64  `json:"created_at"`
}

type HealthObservation struct {
	ID            int64  `json:"id"`
	NodeKind      string `json:"node_kind"`
	NodeID        string `json:"node_id"`
	State         string `json:"state"`
	Sources       string `json:"sources"`
	ProbeConflict int    `json:"probe_conflict"`
	Basis         string `json:"basis"`
	ComputedAt    int64  `json:"computed_at"`
	CreatedAt     int64  `json:"created_at"`
}

type GraphLayout struct {
	View      string  `json:"view"`
	NodeID    string  `json:"node_id"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	Collapsed int     `json:"collapsed"`
	UpdatedAt int64   `json:"updated_at"`
}

// ---- 生效矩阵 ----

type EffectMatrixRow struct {
	ID           int64  `json:"id"`
	ComponentID  int64  `json:"component_id"`
	ComponentKey string `json:"component_key"`
	ConfigKind   string `json:"config_kind"`
	EffectAction string `json:"effect_action"`
	EffectMode   string `json:"effect_mode"`
	EffectSignal string `json:"effect_signal"`
	Verified     int    `json:"verified"`
	Note         string `json:"note"`
	UpdatedAt    int64  `json:"updated_at"`
}

// ---- 设备（6.1.1 档案字段一次落全：身份组 ∪ 采集组 ∪ 留底组；DESIGN §3.3 全列）----

type Device struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// 身份组
	MgmtIP       string          `json:"mgmt_ip"`
	BusinessIP   *string         `json:"business_ip"`
	SysObjectID  *string         `json:"sys_object_id"`
	SysDescr     *string         `json:"sys_descr"`
	Vendor       string          `json:"vendor"`
	Model        string          `json:"model"`
	Firmware     *string         `json:"firmware"`
	SerialNumber *string         `json:"serial_number"`
	DeviceType   string          `json:"device_type"`
	GroupID      *int64          `json:"group_id"`
	GroupIDs     json.RawMessage `json:"group_ids"`
	Site         string          `json:"site"`
	// 采集组（6.1.1；采集归属唯一：host_id+collector_instance_id+data_mode）
	SnmpVersion         *string `json:"snmp_version"`
	CredentialID        *int64  `json:"credential_id"`
	HostID              *int64  `json:"host_id"`
	CollectorInstanceID *int64  `json:"collector_instance_id"`
	DataMode            string  `json:"data_mode"`
	CollectIntervalSec  *int    `json:"collect_interval_sec"`
	CollectTier         string  `json:"collect_tier"`
	MibMatchStatus      *string `json:"mib_match_status"`
	V3VerifyStatus      *string `json:"v3_verify_status"`
	IfindexPersistent   *string `json:"ifindex_persistent"`
	MaintenanceStartAt  *int64  `json:"maintenance_start_at"`
	MaintenanceEndAt    *int64  `json:"maintenance_end_at"`
	MaintenanceReason   *string `json:"maintenance_reason"`
	OfflineByDesign     bool    `json:"offline_by_design"` // （B.10）：设计下线登记——终判豁免的唯一依据（0037）
	OfflineCycleSec     int     `json:"offline_cycle_sec"` // 设计下线周期秒（登记留痕；0=未登记）
	// SSH 一键启用 SNMP 绑定（0038；2026-12-10 原项目功能补齐）
	SSHCredentialID       *int64          `json:"ssh_credential_id,omitempty"`    // 绑定的 SSH 凭据档案（device_config_ssh/ssh_password）
	SSHPort               int             `json:"ssh_port"`                       // SSH 端口（默认 22）
	SSHHostFingerprint    *string         `json:"ssh_host_fingerprint,omitempty"` // 首次连接登记指纹（TOFU；非空强制比对）
	TrapTarget            *string         `json:"trap_target"`
	TrapEnabled           int             `json:"trap_enabled"`
	SyslogTransport       *string         `json:"syslog_transport"`
	SyslogConfigured      int             `json:"syslog_configured"`
	LastLogReceivedAt     *int64          `json:"last_log_received_at"`
	OnboardingStatus      string          `json:"onboarding_status"`
	OnboardingMissing     json.RawMessage `json:"onboarding_missing_steps"`
	OnboardingBaselineRef *string         `json:"onboarding_baseline_ref"`
	LastWalkRef           *string         `json:"last_walk_ref"`
	ConfigBackupRef       *string         `json:"config_backup_ref"`
	// ZV392 包件三（0032 迁移，原 0030 撞号改号）：设备级 gNMI 订阅档案（configgen telegraf 引擎 inputs.gnmi
	// 生成依据）。三列全可空：任一空=无 gNMI 订阅，SNMP 生成链与既有设备读写链零回归。
	// 写面=PUT /api/devices/:id/gnmi（设备域权限闸内专用编辑端点）。
	GnmiAddress       *string         `json:"gnmi_address,omitempty"`
	GnmiEncoding      *string         `json:"gnmi_encoding,omitempty"`
	GnmiSubscriptions json.RawMessage `json:"gnmi_subscriptions,omitempty"`
	Port              int             `json:"port"`
	Status            string          `json:"status"`
	FirstSeenAt       *int64          `json:"first_seen_at"`
	LastSeenAt        *int64          `json:"last_seen_at"`
	CreatedAt         int64           `json:"created_at"`
	UpdatedAt         int64           `json:"updated_at"`
}

// ---- 凭据（B10 命名档案制；SPEC 6.1.2 / 13.2）----

type Credential struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"` // snmp_v2c|snmp_v3|device_config_ssh（枚举集中定义 CredentialKind*）
	// secret_enc/secret_fingerprint 禁出参：掩码经 secret_masked 出，明文永不回显（13.2）
	SecretMasked    string  `json:"secret_masked"`
	OwnerScope      *string `json:"owner_scope"`
	ValidUntil      *int64  `json:"valid_until"`
	Status          string  `json:"status"`
	RevokedAt       *int64  `json:"revoked_at"`
	LastCheckAt     *int64  `json:"last_check_at"`
	LastCheckResult *string `json:"last_check_result"`
	// v3 参数组七列（0002 迁移；仅 kind=snmp_v3 填写；口令只存槽位引用禁存明文）
	V3SecurityLevel     *string `json:"v3_security_level"`
	V3AuthProtocol      *string `json:"v3_auth_protocol"`
	V3AuthPassphraseRef *string `json:"v3_auth_passphrase_ref"`
	V3PrivProtocol      *string `json:"v3_priv_protocol"`
	V3PrivPassphraseRef *string `json:"v3_priv_passphrase_ref"`
	SSHUser             *string `json:"ssh_user,omitempty"` // 仅 ssh_password：登录用户（档案自带，契约 §1）
	V3Username          *string `json:"v3_username"`
	V3Context           *string `json:"v3_context"`
	CreatedAt           int64   `json:"created_at"`
	UpdatedAt           int64   `json:"updated_at"`
}

// CredentialWriteParams 建档/改档入参（secret 为明文入参，仅服务层内存持有，加密后落 secret_enc）。
type CredentialWriteParams struct {
	Name            string
	Kind            string
	ReadOnly        bool   // 只读标记：true（SNMP 凭据全平台只读，写社区/写权限禁建档——6.1.2.1）
	Secret          string // v2c=community 串；v3=JSON 槽位载荷 {"auth":"...","priv":"..."}（服务层组装，禁日志）
	OwnerScope      *string
	ValidUntil      *int64
	V3SecurityLevel *string
	V3AuthProtocol  *string
	V3PrivProtocol  *string
	V3Username      *string
	SSHUser         *string // 仅 ssh_password
	V3Context       *string
	// 口令槽位引用（只记键位如 secret_enc#auth；明文禁入）——v3 档案建档时服务层组装
	V3AuthPassphraseRef *string
	V3PrivPassphraseRef *string
}

// V3Verification v3 逐型号实测登记行（2.1 前置：仅 result=verified 许生成 v3 下发配置；证据引用必填）。
type V3Verification struct {
	ID              int64           `json:"id"`
	Model           string          `json:"model"`
	Firmware        string          `json:"firmware"`
	ExporterVersion string          `json:"exporter_version"`
	TestedParams    json.RawMessage `json:"tested_params"`
	Result          string          `json:"result"` // verified|failed
	TestedAt        int64           `json:"tested_at"`
	EvidenceRef     string          `json:"evidence_ref"` // 实测证据引用（原始回包/留底文件），禁空证据登记
	CreatedAt       int64           `json:"created_at"`
}

// OIDSelection 勾选集行（A2；出处三列为硬门槛——pending 不进默认集，6.2.3.2）。
// 维度：device_id XOR group_id 恰一非空（2026-11-04 change-017 P1 group_id 维度补齐，0016 迁移）；
// 分组勾选集行 device_id 为空、group_id 指向 device_groups 行（SPEC 6.2.9）。
type OIDSelection struct {
	ID           int64   `json:"id"`
	DeviceID     *int64  `json:"device_id"`
	GroupID      *int64  `json:"group_id"`
	Module       string  `json:"module"`
	OID          string  `json:"oid"`
	OIDName      *string `json:"oid_name"`
	MetricKey    *string `json:"metric_key"`
	Enabled      int     `json:"enabled"`
	Source       *string `json:"source"`        // vendor_mib|rfc|measured（0002 三列）
	SourceRef    *string `json:"source_ref"`    // RFC 编号 / 厂商 MIB 文件与版本 / 实测设备型号+固件
	VerifyStatus *string `json:"verify_status"` // verified|pending
	CreatedAt    int64   `json:"created_at"`
}

// MibFirmwareBaseline MIB—固件基线登记行（6.2.4 两列记账；0005 迁移）。
type MibFirmwareBaseline struct {
	ID               int64   `json:"id"`
	Vendor           string  `json:"vendor"`
	Model            string  `json:"model"`
	FirmwareRange    *string `json:"firmware_range"`
	MibPackageID     *int64  `json:"mib_package_id"`
	SourceLevel      string  `json:"source_level"` // doc|measured
	DocEvidence      *string `json:"doc_evidence"`
	MeasuredEvidence *string `json:"measured_evidence"`
	MeasuredFilled   int     `json:"measured_filled"`
	CreatedAt        int64   `json:"created_at"`
}

// MibPackage MIB 包登记行（A1；compile_status=verified 且 enabled=1 才对 OID 树与生成引擎可见——禁带病入库）。
// change-017 定版 5 增补五列：enabled 启停 / origin 来源 / brand_key 归一品牌键 / folder_path 受管库版本目录 /
// content_hash 整包哈希。
type MibPackage struct {
	ID                 int64           `json:"id"`
	Vendor             string          `json:"vendor"`
	Name               string          `json:"name"`
	Version            *string         `json:"version"`
	FilePath           *string         `json:"file_path"`
	CompileStatus      string          `json:"compile_status"` // verified|failed
	CompileError       json.RawMessage `json:"compile_error"`  // 失败明细（文件/行/缺哪个 IMPORTS/哪个 TC）；成功为 null
	OIDCount           *int64          `json:"oid_count"`
	Source             *string         `json:"source"`
	ApplicableModels   *string         `json:"applicable_models"`
	ApplicableFirmware *string         `json:"applicable_firmware"`
	UploadedBy         *int64          `json:"uploaded_by"`
	CreatedAt          int64           `json:"created_at"`
	Enabled            int             `json:"enabled"`      // 1=启用（默认）；0=停用（PATCH 启停只改登记状态）
	Origin             string          `json:"origin"`       // upload|scan|preset（zip 上传归 upload）
	BrandKey           string          `json:"brand_key"`    // 受控字典归一键（standard/unclassified 兜底；归属以企业号段核验为准）
	FolderPath         *string         `json:"folder_path"`  // 受管库版本目录（library/<品牌slug>/<包名>@<版本>；入库即冻结）
	ContentHash        *string         `json:"content_hash"` // 整包 SHA-256（与 manifest.json package_sha256 同口径）
}

// MIB 包编译状态（三项全过才 verified——语法/IMPORTS 完整性/对象定义可解析，6.2.2）。
const (
	MibCompileVerified = "verified"
	MibCompileFailed   = "failed"
)

// MIB 包来源（change-017 定版 5：origin 三值封顶；zip 上传归 upload）。
const (
	MibOriginUpload = "upload"
	MibOriginScan   = "scan"
	MibOriginPreset = "preset"
)

// MibScanRoot 扫描根登记行（change-017 定版 3：白名单登记制，仅 admin 可登记；登记后只读扫描）。
type MibScanRoot struct {
	ID           int64  `json:"id"`
	Path         string `json:"path"`          // 规范化绝对路径（Abs+EvalSymlinks）
	Label        string `json:"label"`         // 人类可读登记名
	Enabled      int    `json:"enabled"`       // 1=启用
	RegisteredBy *int64 `json:"registered_by"` // 登记人
	LastScanAt   *int64 `json:"last_scan_at"`  // 最近一次扫描任务完成时刻（毫秒）
	CreatedAt    int64  `json:"created_at"`
}

// MibFile MIB 文件行（change-017 定版 5：包下逐文件 L3 层；sha256 与 manifest 逐文件对账）。
type MibFile struct {
	ID          int64           `json:"id"`
	PackageID   int64           `json:"package_id"`
	FileName    string          `json:"file_name"`
	ModuleName  *string         `json:"module_name"` // 语法解析出的模块名（语法未过 NULL）
	Sha256      string          `json:"sha256"`
	SizeBytes   int64           `json:"size_bytes"`
	ParseStatus string          `json:"parse_status"` // verified|failed
	ErrorDetail json.RawMessage `json:"error_detail"` // 失败明细 JSON（CompileError[]）
	OriginPath  *string         `json:"origin_path"`  // 来源登记（扫描根内原路径 / zip 名+条目）
	CreatedAt   int64           `json:"created_at"`
}

// MIB 文件解析状态（与包编译状态同词表：verified|failed）。
const (
	MibParseVerified = "verified"
	MibParseFailed   = "failed"
)

// MIB 品牌兜底键（change-017 定版 2：受控字典两兜底类；字典本体在 miblib.branddict）。
const (
	MibBrandStandard     = "standard"     // 标准 MIB（RFC/IANA/SMI；无企业号段归属）
	MibBrandUnclassified = "unclassified" // 未归类（号段与线索都归一不了，显形不藏）
)

// ---- 设备配置模板资产（变更 014.2/014.3；T15：只落表结构+CRUD，禁渲染/推送）----

// DeviceConfigTemplate 设备配置片段模板（kind 五类封顶：snmp_enable|trap_target|syslog|ntp|mgmt_network；
// engine 一期只许 go_text_template；版本单调递增；正文禁渲染——014.2 禁令）。
type DeviceConfigTemplate struct {
	ID               int64   `json:"id"`
	Name             string  `json:"name"`
	Kind             string  `json:"kind"`
	Vendor           *string `json:"vendor"` // 空=通用；厂商组合按登记（014.2，登记表随 WP-11 渲染管线启用）
	ApplicableModels *string `json:"applicable_models"`
	Body             string  `json:"body"`
	Engine           string  `json:"engine"`
	Version          int64   `json:"version"` // 同名模板版本单调递增（name+version 唯一）
	Enabled          int     `json:"enabled"` // 默认 0；enabled 只改登记状态不触发任何渲染
	Description      *string `json:"description"`
	CreatedBy        *int64  `json:"created_by"`
	CreatedAt        int64   `json:"created_at"`
	UpdatedAt        int64   `json:"updated_at"`
}

// TemplateVariable 模板变量（014.1 变量集 + 014.2 四级作用域共用一本账；
// var_value=明文业务值——凭据值禁入本列（凭据一律 credential_id 引用，通道层回填）；
// is_secret=1 的键渲染输出/日志/审计一律掩码）。
type TemplateVariable struct {
	ID           int64   `json:"id"`
	Scope        string  `json:"scope"` // global|group|host|device|target（host/device 同层两值）
	RefKind      *string `json:"ref_kind"`
	RefID        int64   `json:"ref_id"` // 0=无引用（global）；SQLite UNIQUE 对 NULL 不去重故用 0 哨兵
	VarKey       string  `json:"var_key"`
	VarValue     *string `json:"var_value"`
	CredentialID *int64  `json:"credential_id"` // 凭据只按引用；真实值仅下发通道层注入（§10.4.2）
	IsSecret     int     `json:"is_secret"`
	Description  *string `json:"description"`
	CreatedBy    *int64  `json:"created_by"`
	CreatedAt    int64   `json:"created_at"`
	UpdatedAt    int64   `json:"updated_at"`
}

// DeployPlanTemplate 部署方案模板（B23 版本字段先行 + DESIGN 014.1 作业模板扩展字段；
// 0018 迁移转正启用——§3.9 草案纪律；变量账 scope=target/ref_kind=job_template 软引用本表）。
type DeployPlanTemplate struct {
	ID           int64   `json:"id"`
	Name         string  `json:"name"`
	PlanSkeleton *string `json:"plan_skeleton"` // 计划骨架 JSON（组件×版本×目标选择器；展开归计划生成面，本层只验 JSON 形）
	StepManifest *string `json:"step_manifest"` // 步骤编排 JSON（action 六值结构化字段，禁自由 shell 文本——§13.4 同纪律）
	Version      int64   `json:"version"`       // B23 版本字段先行：同名版本单调递增（name+version 唯一）
	Enabled      int     `json:"enabled"`       // 默认 0；登记状态位，本位零运行时行为挂载
	Description  *string `json:"description"`
	CreatedBy    *int64  `json:"created_by"`
	CreatedAt    int64   `json:"created_at"`
	UpdatedAt    int64   `json:"updated_at"`
	// 集群档位（M-03 缺口批，0019 迁移转正）：只存参数与拓扑（节点/分片/副本/角色），凭据零入模板；
	// 空=非集群档位模板（既有单机口径逐位零回归）。展开归集群组生成面（service/deploy/cluster.go）。
	ClusterSpec *string `json:"cluster_spec,omitempty"`
}

// ---- 配置域（config_versions 状态机；DESIGN §3.5）----

type ConfigTarget struct {
	ID               int64  `json:"id"`
	InstanceID       *int64 `json:"instance_id"` // 既有形态载体实例；external_generation_target 必空（0006 迁移）
	Carrier          string `json:"carrier"`     // component_instance|external_generation_target
	ComponentKey     string `json:"component_key"`
	InstanceName     string `json:"instance_name"`
	FilePath         string `json:"file_path"`
	Format           string `json:"format"`
	ActiveVersionID  *int64 `json:"active_version_id"`
	DriftStatus      string `json:"drift_status"`
	LastDriftCheckAt *int64 `json:"last_drift_check_at"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
	// 读侧注解（不落库）：实例所在主机 + 所属集群部署组（方案 B 成组呈现；
	// 由列表接口按组订单 targets 反推填充，单目标详情不填）。
	HostID         int64  `json:"host_id,omitempty"`
	ClusterGroupID *int64 `json:"cluster_group_id,omitempty"`
}

type ConfigVersion struct {
	ID                  int64           `json:"id"`
	TargetID            int64           `json:"target_id"`
	VersionNo           int64           `json:"version_no"`
	Origin              string          `json:"origin"`
	BaseVersionID       *int64          `json:"base_version_id"`
	Content             string          `json:"content"`
	ContentHash         string          `json:"content_hash"`
	DiffSummary         json.RawMessage `json:"diff_summary"`
	ValidationResult    json.RawMessage `json:"validation_result"`
	ValidatedAt         *int64          `json:"validated_at"`
	Status              string          `json:"status"`
	DeployOrderID       *int64          `json:"deploy_order_id"`
	ExpectedSampleDelta json.RawMessage `json:"expected_sample_delta"`
	CreatedBy           *int64          `json:"created_by"`
	CreatedAt           int64           `json:"created_at"`
}

// ---- 账号与审计（WP-02 B1/B2/B3；DESIGN §3.1）----

// User 账号出参模型。password_hash 禁进本结构（出参永不回显口令哈希，DESIGN §3.1）。
type User struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Role        string `json:"role"`
	Status      string `json:"status"`
	LastLoginAt *int64 `json:"last_login_at"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

// UserAuth 登录/会话校验内用模型（含口令哈希；禁出 API 层出参）。
type UserAuth struct {
	User
	PasswordHash string `json:"-"`
}

// AuditLog 审计行出参（只增不改表；detail/diff_summary 结构化 JSON，空为 null）。
type AuditLog struct {
	ID                int64           `json:"id"`
	ActorID           *int64          `json:"actor_id"`
	ActorName         string          `json:"actor_name"`
	Action            string          `json:"action"`
	TargetType        string          `json:"target_type"`
	TargetID          string          `json:"target_id"`
	ConfigVersionFrom *int64          `json:"config_version_from"`
	ConfigVersionTo   *int64          `json:"config_version_to"`
	DiffSummary       json.RawMessage `json:"diff_summary"`
	Result            string          `json:"result"`
	ErrorClass        string          `json:"error_class"`
	TaskID            *int64          `json:"task_id"`
	Detail            json.RawMessage `json:"detail"`
	CreatedAt         int64           `json:"created_at"`
}

// ---- WP-03 设备域与采集枚举（集中定义禁散写；SPEC 6.1/6.3/6.4）----

// 凭据 kind（credentials.kind；device_config_ssh 为 014.2 预留枚举值）。
const (
	CredentialKindSNMPv2c     = "snmp_v2c"
	CredentialKindSNMPv3      = "snmp_v3"
	CredentialKindDeviceSSH   = "device_config_ssh"
	CredentialKindSSHPassword = "ssh_password" // SSH 密码登录（临时方案，契约 §1；终态改私钥 device_config_ssh）
	CredentialKindAPIToken    = "api_token"    // 通用 API 令牌（如 Grafana API key / user:pass），H4 面板下发用
)

// IsSSHCredentialKind SSH 通道类凭据（私钥 / 口令）：主机绑定、通道建连与 SSH 巡检共用同一判定。
func IsSSHCredentialKind(kind string) bool {
	return kind == CredentialKindDeviceSSH || kind == CredentialKindSSHPassword
}

// 凭据状态。
const (
	CredentialStatusActive  = "active"
	CredentialStatusRevoked = "revoked"
)

// ---- 凭据轮换单（SPEC 6.1.2 第 4 条轮换顺序状态化；0022 迁移）----
//
// 四步写死：发起（新值草稿）→ 实测通过 → 切换生效（旧值 retiring 留回退窗口）→
// 确认删旧。状态机硬门在 repo 层：非 tested 不许切换、窗口外不许回退。

// 轮换单状态枚举。
const (
	RotationStatusPendingTest = "pending_test" // 新值草稿已生成，待实测
	RotationStatusTestFailed  = "test_failed"  // 实测未通过（可重测/取消；不许切换）
	RotationStatusTested      = "tested"       // 实测通过，待切换
	RotationStatusSwitched    = "switched"     // 已切换生效，旧值 retiring、回退窗口内
	RotationStatusCompleted   = "completed"    // 已确认，旧值已删（终态）
	RotationStatusRolledBack  = "rolled_back"  // 已回退旧值（终态）
	RotationStatusCancelled   = "cancelled"    // 已取消（终态）
)

// RotationTerminal 终态判定（completed/rolled_back/cancelled 不再推进）。
func RotationTerminal(status string) bool {
	switch status {
	case RotationStatusCompleted, RotationStatusRolledBack, RotationStatusCancelled:
		return true
	}
	return false
}

// RotationRollbackWindowMS 切换后回退窗口设计值（24h；与 Agent 令牌双令牌重叠窗口同量级）。
const RotationRollbackWindowMS int64 = 24 * 3600 * 1000

// CredentialRotation 轮换单出参形态（secret 只出掩码，密文永不出参——6.1.2.3）。
type CredentialRotation struct {
	ID               int64   `json:"id"`
	CredentialID     int64   `json:"credential_id"`
	Status           string  `json:"status"`
	NewSecretMasked  string  `json:"new_secret_masked"`
	OldSecretMasked  string  `json:"old_secret_masked"` // 切换前为空串
	TestResult       *string `json:"test_result"`
	TestedAt         *int64  `json:"tested_at"`
	SwitchedAt       *int64  `json:"switched_at"`
	RollbackDeadline *int64  `json:"rollback_deadline"`
	CompletedAt      *int64  `json:"completed_at"`
	CreatedBy        string  `json:"created_by"`
	CreatedAt        int64   `json:"created_at"`
	UpdatedAt        int64   `json:"updated_at"`
}

// RotationV3Params 轮换单的 v3 参数覆盖（nil 字段=沿用档案现值；口令槽位载荷走 secret）。
type RotationV3Params struct {
	SecurityLevel     *string `json:"v3_security_level,omitempty"`
	AuthProtocol      *string `json:"v3_auth_protocol,omitempty"`
	AuthPassphraseRef *string `json:"v3_auth_passphrase_ref,omitempty"`
	PrivProtocol      *string `json:"v3_priv_protocol,omitempty"`
	PrivPassphraseRef *string `json:"v3_priv_passphrase_ref,omitempty"`
	Username          *string `json:"v3_username,omitempty"`
	Context           *string `json:"v3_context,omitempty"`
}

// v3 参数组枚举（6.1.2.2；登记口径逐型号为准，001 修订后认证协议枚举含 SHA-224/256/384/512）。
const (
	V3SecLevelNoAuthNoPriv = "noAuthNoPriv"
	V3SecLevelAuthNoPriv   = "authNoPriv"
	V3SecLevelAuthPriv     = "authPriv"

	V3AuthMD5    = "MD5"
	V3AuthSHA    = "SHA"
	V3AuthSHA224 = "SHA-224"
	V3AuthSHA256 = "SHA-256"
	V3AuthSHA384 = "SHA-384"
	V3AuthSHA512 = "SHA-512"

	V3PrivDES    = "DES"
	V3PrivAES128 = "AES-128"
	V3PrivAES192 = "AES-192"
	V3PrivAES256 = "AES-256"
)

// 巡检四类失败枚举（6.1.2.5：认证失败/超时不可达/视图无数据/正常，全平台共用一表）。
const (
	CheckOK             = "ok"
	CheckAuthFailed     = "auth_failed"
	CheckTimeoutUnreach = "timeout_unreachable"
	CheckViewNoData     = "view_no_data"
	// ProbeUnsupported 设备探活补充值（H15）：探法不可用（如进程无 ICMP 权限、
	// 设备无管理 IP）——如实标注，不冒充失败也不冒充正常。
	ProbeUnsupported = "unsupported"
)

// DeviceProbeState 设备最近探活证据（H15；0021 表出参形态）。
// 探活是证据线不是状态：设备状态仍由健康合成权威给出，本结构只呈现
// 「平台最近一次主动探活在何时、以何法、结果如何」。
type DeviceProbeState struct {
	DeviceID            int64  `json:"device_id"`
	Method              string `json:"method"` // snmp|icmp
	LastProbeAt         int64  `json:"last_probe_at"`
	LastResult          string `json:"last_result"` // Check* 四类 | ProbeUnsupported
	LastNote            string `json:"last_note"`
	SysUpTimeTicks      *int64 `json:"sys_uptime_ticks,omitempty"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
	UpdatedAt           int64  `json:"updated_at"`
}

// 采集侧失败分类枚举（7.4 静默设备分岔证据共用：timeout/noSuchObject/认证失败/视图拦截/tooBig/计数器异常）。
const (
	CollectFailTimeout      = "timeout"
	CollectFailNoSuchObject = "noSuchObject"
	CollectFailAuth         = "auth_failed"
	CollectFailViewBlocked  = "view_blocked"
	CollectFailTooBig       = "tooBig"
	CollectFailCounter      = "counter_abnormal"
)

// OID 出处三选一（6.2.3.2 硬门槛）与核验状态。
const (
	OIDSourceVendorMib = "vendor_mib"
	OIDSourceRFC       = "rfc"
	OIDSourceMeasured  = "measured"

	OIDVerifyVerified = "verified"
	OIDVerifyPending  = "pending"
)

// v3 实测登记结论（2.1：仅 verified 型号许生成 v3 下发配置）。
const (
	V3ResultVerified = "verified"
	V3ResultFailed   = "failed"
)

// 设备 v3 验证状态（devices.v3_verify_status：只由 v3_verifications 推导，人工改值打回）。
const (
	V3StatusVerified = "verified"
	V3StatusPending  = "pending"
)

// MIB 匹配状态（6.1.1 采集组）。
const (
	MibMatchMatched   = "matched"
	MibMatchUnmatched = "unmatched"
	MibMatchRecheck   = "recheck_pending"
)

// 纳管状态。
const (
	OnboardingComplete   = "complete"
	OnboardingIncomplete = "incomplete"
)

// config_versions 九态与 origin（DESIGN §3.5）。
const (
	CVStatusDraft          = "draft"
	CVStatusGenerated      = "generated"
	CVStatusDispatched     = "dispatched"
	CVStatusVerifying      = "verifying"
	CVStatusActive         = "active"
	CVStatusDispatchFailed = "dispatch_failed"
	CVStatusVerifyFailed   = "verify_failed"
	CVStatusSuperseded     = "superseded"
	CVStatusRolledBack     = "rolled_back"

	CVOriginGenerated        = "generated"
	CVOriginEdited           = "edited"
	CVOriginImportedFromHost = "imported_from_host"
	CVOriginRollback         = "rollback"
)

// config_targets 漂移状态。
const (
	DriftInSync          = "in_sync"
	DriftDrifted         = "drifted"
	DriftHostUnreachable = "host_unreachable"
	DriftNeverDispatched = "never_dispatched"
)

// LegalConfigVersionTransition 配置版本状态机守卫（DESIGN §3.5；SPEC 8.2/10.3）：
// draft→generated→dispatched→verifying→active；失败进 dispatch_failed（落地/生效失败，未进验证）
// 或 verify_failed（三步终判判败）；两失败态经自动回滚收尾（主机已恢复上一版）进 rolled_back；
// active 让位于新版本时进 superseded。edited/imported 来源跳过 generated（直入 dispatched 前校验链同链）。
// 重试边（缺陷 35，2026-11-29 补）：rolled_back/verify_failed 可经 dispatch 受控重试复活 generated——
// 唯一入口是 dispatch.Plan 的世系分支（前提：版本最新订单已终态失败），复活走审计、其后仍走新尝试
// 全闸下发；superseded 仍为终态不复用（再下发=新订单走新版本，禁横跳——8.2 第 6 条）。
func LegalConfigVersionTransition(from, to string) bool {
	switch from {
	case CVStatusDraft:
		return to == CVStatusGenerated || to == CVStatusDispatched || to == CVStatusSuperseded
	case CVStatusGenerated:
		return to == CVStatusDispatched || to == CVStatusSuperseded
	case CVStatusDispatched:
		return to == CVStatusVerifying || to == CVStatusDispatchFailed || to == CVStatusGenerated // 最新单终态失败受控复活（dispatch.Plan 世系分支）
	case CVStatusVerifying:
		// →superseded（2026-12-05 用户裁定）：同 target 更新版本已 active 时，
		// 更旧的 verifying 草稿被世系取代自动收口（ActivateConfigVersion 同事务
		// 扫尾）——不是验活失败，禁与 verify_failed 混。
		return to == CVStatusActive || to == CVStatusVerifyFailed || to == CVStatusSuperseded
	case CVStatusActive:
		return to == CVStatusSuperseded
	case CVStatusDispatchFailed:
		return to == CVStatusRolledBack // 自动回滚一次收尾（主机已恢复上一版）
	case CVStatusVerifyFailed:
		return to == CVStatusRolledBack || to == CVStatusGenerated // 回滚收尾，或受控重试复活（缺陷 35）
	case CVStatusRolledBack:
		return to == CVStatusGenerated // 受控重试复活（缺陷 35；唯一入口 dispatch.Plan 世系分支＋审计）
	}
	return false // superseded 终态不复用
}

// 配置域审计 target_type 扩值（WP-03 生成链埋点）。
const (
	AuditTargetCredential    = "credential"
	AuditTargetDevice        = "device"
	AuditTargetDeviceGroup   = "device_group"
	AuditTargetV3Verify      = "v3_verification"
	AuditTargetConfigTarget  = "config_target"
	AuditTargetConfigVersion = "config_version"
	AuditTargetOIDSelection  = "oid_selection"
	AuditTargetMibPackage    = "mib_package"   // A1 MIB 包登记（WP-03 T7 消费面）
	AuditTargetMibScanRoot   = "mib_scan_root" // change-017：扫描根登记（白名单制，仅 admin）
	AuditTargetMibFile       = "mib_file"      // change-017：MIB 文件行（随包登记留痕）
)

// 审计 action 扩值（WP-03）。
const (
	AuditActionCredentialCreate           = "credential_create"
	AuditActionCredentialUpdate           = "credential_update"
	AuditActionCredentialRotationStart    = "credential_rotation_start"    // 轮换发起（新值草稿落库）
	AuditActionCredentialRotationTest     = "credential_rotation_test"     // 轮换实测（分类入库）
	AuditActionCredentialRotationSwitch   = "credential_rotation_switch"   // 轮换切换生效（旧值转 retiring）
	AuditActionCredentialRotationRollback = "credential_rotation_rollback" // 轮换回退旧值（窗口内）
	AuditActionCredentialRotationComplete = "credential_rotation_complete" // 轮换确认删旧（终态）
	AuditActionCredentialRotationCancel   = "credential_rotation_cancel"   // 轮换取消（终态）
	AuditActionDeviceUpdate               = "device_update"
	AuditActionV3VerifyCreate             = "v3_verification_create"
	AuditActionOIDSelectionSave           = "oid_selection_save"
	AuditActionConfigGenerate             = "config_generate"
	AuditActionFirmwareChange             = "firmware_change"             // 固件变更留历史（DESIGN §3.3/§3.10）
	AuditActionDeviceOIDTest              = "device_oid_test"             // 单设备 OID 实测留痕（B13：谁/何时/哪台/OID/分类/原值）
	AuditActionBatchAction                = "device_batch"                // 批量动作留痕（D1：范围快照+逐台分类+汇总计数）
	AuditActionMibPackageCreate           = "mib_package_create"          // A1 MIB 包登记（含编译结果状态）
	AuditActionMibPackageToggle           = "mib_package_toggle"          // change-017：MIB 包启停（只改登记状态）
	AuditActionMibScanRootReg             = "mib_scan_root_register"      // change-017：扫描根登记（绝对路径+规范化留痕）
	AuditActionMibScanRun                 = "mib_scan_run"                // change-017：扫描任务（候选+diff 预览，人不入库）
	AuditActionMibIngest                  = "mib_ingest"                  // change-017：确认入库（staging→library 受控拷贝/隔离区留痕）
	AuditActionMibPackageDelete           = "mib_package_delete"          // change-017 P1：包删除（带引用检查，被引用 409；change017-leftover-20261104）
	AuditActionMibPackageDeleteDirFail    = "mib_package_delete_dir_fail" // HOST-R3-2 缺口24：删档未竟留痕（护栏拦截/删档失败/MibsRoot 未配置——目录残留显形给运维）

	// round12 手册 14.1（告警规则—指标绑定校验）：字典登记与存量回扫审计
	AuditActionMetricRegister   = "metric_dictionary_register" // 字典登记（出处审查动作——先登记后引用）
	AuditActionAlertBindingScan = "alert_binding_backscan"     // 存量规则绑定回扫（台账留痕：范围+结论+断链数）
	AuditTargetMetricDict       = "metric_dictionary"          // 指标字典条目

	// WP-04 批次二（dispatch 链埋点；同事务落库——repo/dispatch.go）
	AuditActionConfigDispatch  = "config_dispatch"   // 版本建单下发（generated→dispatched）
	AuditActionConfigStateMove = "config_state_move" // 版本状态机迁移（verifying/失败态/rolled_back/superseded）
	AuditActionConfigActivate  = "config_activate"   // 三步终判全过 active 指针推进（含旧 active superseded）

	// F4 复验入口（真机 §24.4 挂起无复验修复；触发/结论两条——service/deploy/reverify.go）
	AuditActionConfigReverify = "config_reverify" // verifying 挂起版本复验（触发+结论；证据重跑不直接改状态放行）

	// WP-06 配置管理写侧（SPEC 9.3 编辑/收编/漂移/回滚链埋点；同事务落库——repo/configedit.go）
	AuditActionConfigDraftCreate = "config_draft_create" // 建 edited draft（origin=edited）
	AuditActionConfigDraftEdit   = "config_draft_edit"   // 改 draft（仅 draft 可改，非 draft 409）
	AuditActionConfigDriftCheck  = "config_drift_check"  // 漂移对账（哈希比账+结果落库）
	AuditActionConfigAdopt       = "config_adopt"        // 收编拉全文建 imported draft
	AuditActionAdoptConfirm      = "adopt"               // 收编确认（SPEC 9.3：action=adopt——特例直置 active）
	AuditActionConfigRollback    = "config_rollback"     // 公开配置回滚建单（rollback 订单显式指向历史版本）
	AuditActionConfigValidate    = "config_validate"     // 版本校验端点（只读动作留痕——结果落 validation_result.validate）

	// 拓扑快照导入（C5 唯一事实源点亮；同事务落库——repo/graph_topology.go）
	AuditActionTopologyIngest = "topology_ingest"   // 快照导入留痕（设备类节点+discovery 边落图、衰减计数）
	AuditTargetTopologySnap   = "topology_snapshot" // topology_snapshots 行

	// 健康四源合成（SPEC 7.1；engine 一轮运行留痕——api/healthsynth.go）
	AuditActionHealthSynthRun = "health_synthesis_run" // 四源合成运行留痕（范围+VM 可达性+状态计数）
	AuditTargetHealthSynth    = "health_observations"

	// 端点指向平台可配（endpoints 线，2026-10-31 用户亲定需求）：指向只许经平台 API 改
	//（格式校验+可达性预检+审计）——平台唯一事实源，不留主机侧手改后门。
	AuditActionEndpointSet   = "endpoint_set"   // 设指向（新增/改值，diff=旧指向→新指向）
	AuditActionEndpointClear = "endpoint_clear" // 清指向（恢复派生默认，diff=被清指向→派生默认）
	AuditTargetEndpointPoint = "endpoint_pointing"

	// tasks 表状态枚举（B4 任务中心共用；批量动作 D1 本包先行落码）
	TaskStatusQueued    = "queued"
	TaskStatusRunning   = "running"
	TaskStatusSucceeded = "succeeded"
	TaskStatusPartial   = "partial"
	TaskStatusFailed    = "failed"
	TaskStatusCancelled = "cancelled"

	// T15 模板资产（014.2：全库写操作进 audit_log，target_type 扩值 device_config_template/variable_set）
	AuditActionTemplateCreate = "device_config_template_create"
	AuditActionTemplateUpdate = "device_config_template_update"
	AuditActionTemplateDelete = "device_config_template_delete"
	AuditActionVariableCreate = "template_variable_create"
	AuditActionVariableUpdate = "template_variable_update"
	AuditActionVariableDelete = "template_variable_delete"

	// A3 点亮（0018 迁移）：deploy_plan_templates 登记链（target_type=job_template，§014.3 登记扩值位）
	AuditActionJobTemplateCreate = "job_template_create"
	AuditActionJobTemplateUpdate = "job_template_update"
	AuditActionJobTemplateDelete = "job_template_delete"
)

// 模板 kind 枚举（014.2 片段级封顶五类，禁整配置生成/替换/回灌——超封顶诉求一律打回）。
const (
	TplKindSNMPEnable  = "snmp_enable" // A9/B33 SSH 开通模板库统一落此（渲染/推送禁实现，A9 时点留 PM 裁决）
	TplKindTrapTarget  = "trap_target" // 只涉 devices.trap_target 字段生成口径；Trap 事件接收/判定/呈现一行不许有（B42 Won't）
	TplKindSyslog      = "syslog"      // 对应 syslog_transport/syslog_configured 设备侧落地口径（日志本体归 WP-08）
	TplKindNTP         = "ntp"
	TplKindMgmtNetwork = "mgmt_network" // 与 ip_addresses 及 device_ports.mgmt_only 联动
)

// TplKinds 模板 kind 封顶集合（越界 400）。
var TplKinds = []string{TplKindSNMPEnable, TplKindTrapTarget, TplKindSyslog, TplKindNTP, TplKindMgmtNetwork}

// 模板引擎枚举（一期只许 go_text_template 单值，禁自由脚本引擎）。
const TplEngineGoTextTemplate = "go_text_template"

// 模板变量四级作用域（014.2：解析优先级 target > host/device > group > global——只落数据校验与文档，渲染引擎禁实现）。
const (
	TplScopeGlobal = "global"
	TplScopeGroup  = "group"
	TplScopeHost   = "host"
	TplScopeDevice = "device"
	TplScopeTarget = "target"
)

// TplScopes 变量作用域封顶集合（越界 400）。
var TplScopes = []string{TplScopeGlobal, TplScopeGroup, TplScopeHost, TplScopeDevice, TplScopeTarget}

// 生成引擎目标（6.4.1 四目标，分两类语义禁混；round12 手册 14.1 增补第五引擎 vmalert——
// 告警规则产物装配通道：产物=作者原文逐字落版本，生成链只校验与留痕，不代写不代改）。
const (
	GenEngineSnmpYml  = "snmp_yml" // 原生采集类：snmp.yml → snmp_exporter
	GenEngineTelegraf = "telegraf" // 原生采集类：采集配置 → telegraf
	GenEngineCategraf = "categraf" // 原生采集类：采集配置 → categraf
	GenEngineVMAgent  = "vmagent"  // 抓取类：只产 scrape 配置（vmagent 无原生 SNMP）
	GenEngineVMAlert  = "vmalert"  // 告警规则类（round12 14.1）：规则原文 → config_versions（绑定校验硬闸，无放行口）
	// Prometheus 本体配置（prometheus-server.yml）：与 vmagent 的 prometheus.yml（promscrape
	// 口径）严格分开——本体顶层字段（global/rule_files/alerting/storage 等）按本体结构校验。
	GenEnginePrometheusServer = "prometheus_server"
)

// 向导模板引擎（H9，2026-11-23）：部署向导配置步为无 configgen 引擎的组件按平台模板
// 生成默认版时，版本 validation_result.engine 记此组值——回读校验走格式级通用解析
// （configgen.ValidateArtifactParse 的 template_* 分支），不冒充五引擎装配语义。
const (
	GenEngineTemplateYAML  = "template_yaml"
	GenEngineTemplateTOML  = "template_toml"
	GenEngineTemplateINI   = "template_ini"
	GenEngineTemplateConf  = "template_conf"
	GenEngineTemplateAlloy = "template_alloy"
	GenEngineTemplateFlags = "template_flags"
)

// ConfigTargetCarrierExternal 外部生成载体（0006 迁移差异上报口径）：categraf 等按设备产出、
// 不挂实例行的目标（instance_id 必空，按 carrier+file_path 全局定位）。下发归属解析：
// external 载体版本的 dispatch 目的地=生成时落库的 artifact.anchor_instance_id（生成入参的
// collector 实例）——归属事实源在生成侧产物元数据，运行时不按设备反查、不猜测。
const ConfigTargetCarrierExternal = "external_generation_target"

// ConfigTargetCarrierDeployPlan 配置目标载体第三值（H9）：部署向导计划级目标
// （instance_id 为空，按 carrier+file_path 定位）——向导模板版与向导内编辑草稿挂此载体，
// 建单按 config_version_id 钉定、引擎对单内每台主机逐字落盘，与实例目标同源同闸。
const ConfigTargetCarrierDeployPlan = "deploy_plan"

// ConfigTargetCarrierWizardTemplate 配置目标载体第四值（H13）：部署向导模板模式
// （未绑主机）专用目标——与 deploy_plan 载体分开，未绑主机渲染的模板版只落此载体，
// 不进绑主机向导的钉定候选池；产物 validation_result 带 unbound 标记显形。
const ConfigTargetCarrierWizardTemplate = "wizard_template"

// 件1 独立配置管理（2026-11-25）：部署完成自动纳管 config-target 与存量补纳管的审计 action
// （target_type=config_target）及纳管来源口径。三通道（向导 systemd / Docker / 集群逐节点单）
// 部署成功收口共用 deploy.Engine.autoManageAfterDeploy → repo.AutoManageConfigTargets 同一函数。
const (
	AuditActionConfigTargetAutoManage = "config_target_auto_manage" // 自动纳管新建目标（逐目标一行；detail 记来源/触发/通道/订单）
	AuditActionConfigTargetBackfill   = "config_target_backfill"    // 存量补纳管一轮汇总（启动幂等执行有新建才记；手动触发必记）

	ConfigManagedSourceDeployLanded = "deploy_landed"     // 订单 configs 携配置版本、部署期真落盘的文件（平台亲手写入）
	ConfigManagedSourceRegistry     = "registry_declared" // 组件注册表受管配置文件清单（平台未写入，内容以漂移对账/收编为准）
)

// 生成基准版本（定版点 1：snmp-exporter v0.31.0，内部台账）。
const (
	BaselineExporterVersion = "v0.31.0"
	BaselineVMAgentVersion  = "v1.155.0"
	BaselineTelegrafVersion = "v1.40.2"
	BaselineCategrafVersion = "v0.5.19"
)

// 采集档次（6.1.1/6.3.4）。
const (
	CollectTierCore   = "core"
	CollectTierAgg    = "aggregation"
	CollectTierAccess = "access"
)

// 轮询四档（DESIGN §9：traffic/status/health/neighbor；任何对象不许快于 60s）。
const (
	PollTierTraffic  = "traffic"
	PollTierStatus   = "status"
	PollTierHealth   = "health"
	PollTierNeighbor = "neighbor"
	PollTierAsset    = "asset" // 资产描述类不进轮询集：纳管拉一次 + 每日低频刷新
)
