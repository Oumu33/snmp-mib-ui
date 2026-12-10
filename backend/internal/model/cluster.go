// Package model —— 集群部署域（M-03 缺口批：集群部署模板层；任务书 CLUSTER-TEMPLATE-PACKAGE）。
// 口径锚定：
//   - ①模板集群档位：deploy_plan_templates.cluster_spec 只存参数与拓扑（节点清单/分片数/
//     副本因子/角色分配），凭据零入模板（节点只挂 host_id 引用）；
//   - ②按组生成：模板展开为逐节点部署计划，复用既有 install 订单链（禁第二套下发实现），
//     组内任一节点计划生成失败整组不下发（组原子建单）；
//   - ③集群级终判：quorum 在线 + 分片覆盖完整 + 副本数达标三者齐备才判整组可用；
//     任一节点状态未知整组不涂绿（承平台「状态未知不许涂绿」口径）；
//   - ④扩容标注：新增 storage 节点后旧数据不自动再平衡，扩容走人工窗口——模板与下发
//     确认环节显式标注。
//
// 枚举集中定义禁散落字符串（SPEC 3.2/3.5 同纪律）。
package model

import (
	"encoding/json"
	"fmt"
)

// ---- 集群角色与档位词表 ----

const (
	ClusterRoleInsert  = "insert"  // vminsert
	ClusterRoleSelect  = "select"  // vmselect
	ClusterRoleStorage = "storage" // vmstorage
	ClusterRoleAuth    = "auth"    // vmauth（方案 B 新增：集群统一入口，必带）
)

// AuditTargetClusterGroup 审计 target_type 扩值（DESIGN §3.1 注「如」非封闭枚举）：
// 集群部署组行（组创建/整组下发/规划失败/终判落账四类动作的审计载体）。
const AuditTargetClusterGroup = "cluster_deploy_group"

// ClusterRoles 角色合法集合（JSON 入参逐项校验）。auth 为方案 B（2026-11-25）新增角色：
// 存量模板无 auth 节点照常合法（Validate 不强制），「vmauth 必带」由方案 B 的
// 组合下单入口在构成层强制（见 api 层 direct 组合闸），不回溯卡死量模板。
var ClusterRoles = map[string]bool{ClusterRoleInsert: true, ClusterRoleSelect: true, ClusterRoleStorage: true, ClusterRoleAuth: true}

// 档位 kind（两档预置的 kind 维度；参数差异——节点数/分片数/副本因子——是档位配置内容，
// 不另立档位实体）。
const (
	ClusterTierMixed  = "mixed"  // 混布：同节点承载多角色（预置=3 节点混布 rf=2 起步）
	ClusterTierTiered = "tiered" // 分层专职：insert/select/storage 分离
)

// ClusterTierKinds 档位 kind 合法集合。
var ClusterTierKinds = map[string]bool{ClusterTierMixed: true, ClusterTierTiered: true}

// ClusterRoleComponent 角色 → 注册表组件键（VM 集群四件，注册表 25 件在册）。
var ClusterRoleComponent = map[string]string{
	ClusterRoleInsert:  "vminsert",
	ClusterRoleSelect:  "vmselect",
	ClusterRoleStorage: "vmstorage",
	ClusterRoleAuth:    "vmauth",
}

// ClusterScaleAnnotation ④扩容标注定版文本（模板与下发确认环节显式标注；禁自动再平衡）。
const ClusterScaleAnnotation = "扩容标注：新增 storage 节点后旧数据不自动再平衡（平台不做数据自动再平衡）；扩容走人工窗口——容量评估、人工窗口内逐节点加入、加入后复核分片覆盖与副本达标。"

// ---- 集群档位（模板 cluster_spec JSON 的解析形态）----

// ClusterNodeSpec 单节点角色分配（host_id 引用主机资产；一台可承载多角色=混布）。
type ClusterNodeSpec struct {
	HostID int64    `json:"host_id"`
	Roles  []string `json:"roles"`
}

// ClusterSpec 集群档位（模板只存参数与拓扑，零凭据）。
type ClusterSpec struct {
	Tier              string            `json:"tier"`               // mixed|tiered
	Shards            int               `json:"shards"`             // 分片数（=storage 角色节点数，逐位一致）
	ReplicationFactor int               `json:"replication_factor"` // 副本因子（-replicationFactor 在 vminsert 侧定）
	Nodes             []ClusterNodeSpec `json:"nodes"`              // 节点清单与角色分配
	ScaleNote         string            `json:"scale_note"`         // ④扩容标注（建档时落定版文本）
}

// Validate 集群档位结构校验（repo 登记闸与组生成闸共用同一实现——防两处口径漂移）：
//   - 档位 kind ∈ {mixed, tiered}；shards ≥ 1 且 == storage 角色节点数（分片与 vmstorage 一一对应）；
//   - rf ≥ 1 且 ≤ shards（副本落点须有足够分片承载）；rf=1 时逐节点如实标注（副本因子 1 无冗余）；
//   - 节点 ≥ 1、host_id 逐位唯一且 > 0、每节点角色 ⊆ {insert,select,storage} 且非空；
//   - insert/select/storage 三角色各至少 1 节点（写读存三面缺一不可）。
func (s ClusterSpec) Validate() error {
	if !ClusterTierKinds[s.Tier] {
		return errCluster("档位 tier 只许 mixed|tiered: %s", s.Tier)
	}
	if s.Shards < 1 {
		return errCluster("分片数 shards 须 ≥ 1")
	}
	if s.ReplicationFactor < 1 {
		return errCluster("副本因子 replication_factor 须 ≥ 1")
	}
	if len(s.Nodes) < 1 {
		return errCluster("节点清单不可为空")
	}
	seenHost := map[int64]bool{}
	roleCount := map[string]int{}
	storageNodes := 0
	for i, n := range s.Nodes {
		if n.HostID <= 0 {
			return errCluster("节点清单第 %d 项 host_id 非法（须为已纳管主机 ID）", i+1)
		}
		if seenHost[n.HostID] {
			return errCluster("节点清单 host_id=%d 重复（一台主机只许出现一次；混布用 roles 表达多角色）", n.HostID)
		}
		seenHost[n.HostID] = true
		if len(n.Roles) == 0 {
			return errCluster("节点清单第 %d 项（host_id=%d）未分配任何角色", i+1, n.HostID)
		}
		seenRole := map[string]bool{}
		for _, r := range n.Roles {
			if !ClusterRoles[r] {
				return errCluster("节点清单第 %d 项角色 %q 越界：只许 insert|select|storage", i+1, r)
			}
			if seenRole[r] {
				return errCluster("节点清单第 %d 项（host_id=%d）角色 %q 重复", i+1, n.HostID, r)
			}
			seenRole[r] = true
			roleCount[r]++
		}
		if seenRole[ClusterRoleStorage] {
			storageNodes++
		}
	}
	if storageNodes != s.Shards {
		return errCluster("分片数 shards=%d 与 storage 角色节点数 %d 不一致（分片与 vmstorage 节点一一对应）", s.Shards, storageNodes)
	}
	if s.ReplicationFactor > s.Shards {
		return errCluster("副本因子 replication_factor=%d 超过分片数 %d（副本落点须有足够分片承载）", s.ReplicationFactor, s.Shards)
	}
	for _, r := range []string{ClusterRoleInsert, ClusterRoleSelect, ClusterRoleStorage} {
		if roleCount[r] == 0 {
			return errCluster("角色分配缺 %s（写读存三面缺一不可）", ClusterRoleComponent[r])
		}
	}
	return nil
}

type clusterError struct{ msg string }

func (e *clusterError) Error() string { return e.msg }

func errCluster(format string, args ...any) error {
	return &clusterError{msg: fmt.Sprintf(format, args...)}
}

// ClusterSpecOf 解析模板 cluster_spec 列（空=非集群档位模板，nil+无错）。
func ClusterSpecOf(raw *string) (*ClusterSpec, error) {
	if raw == nil || *raw == "" {
		return nil, nil
	}
	var s ClusterSpec
	if err := json.Unmarshal([]byte(*raw), &s); err != nil {
		return nil, errCluster("cluster_spec 须为合法 JSON: %v", err)
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

// ---- 集群部署组（cluster_deploy_groups 行出参）----

// 集群组状态词表（0019 迁移 status 列）。
const (
	ClusterGroupPlanning        = "planning"
	ClusterGroupFailedPlanning  = "failed_planning"
	ClusterGroupDispatched      = "dispatched"
	ClusterGroupVerdictGreen    = "verdict_green"
	ClusterGroupVerdictNongreen = "verdict_nongreen"
	ClusterGroupRolledBack      = "rolled_back" // 方案 B：整群回滚已下单（逐成员 retire 单入队后落此态）
	// ClusterGroupRollbackIncomplete  回滚未竟：整群回滚时仍有成员对的本组
	// 化身行在场且未建出退役单——组账不许落 rolled_back，如实落此态并点名残留，
	// 处置后可再次整群回滚（回滚可达状态之一）。
	ClusterGroupRollbackIncomplete = "rollback_incomplete"
)

// ClusterRollbackResidual 整群回滚残留点名：某成员（主机×组件）的本组
// 化身行仍在场、但本轮未建出退役单——随回滚响应与组账审计一并显形。
type ClusterRollbackResidual struct {
	HostID       int64   `json:"host_id"`
	ComponentKey string  `json:"component_key"`
	InstanceIDs  []int64 `json:"instance_ids"` // 未覆盖的在场化身行 id 集
	Reason       string  `json:"reason"`
}

// ClusterDeployGroup 集群部署组行（组账；verdict/failure_detail 为 JSON/文本证据位）。
type ClusterDeployGroup struct {
	ID              int64           `json:"id"`
	TemplateID      int64           `json:"template_id"`
	TemplateName    string          `json:"template_name"`
	TemplateVersion int64           `json:"template_version"`
	Tier            string          `json:"tier"`
	SpecSnapshot    json.RawMessage `json:"spec_snapshot"`
	OrderIDs        []int64         `json:"order_ids"` // 空集一律空数组禁 null（SPEC 13.4 口径）
	Status          string          `json:"status"`
	FailureDetail   string          `json:"failure_detail,omitempty"`
	Verdict         json.RawMessage `json:"verdict,omitempty"`
	ScaleNote       string          `json:"scale_note,omitempty"`
	// AuthCredentialID 方案 B：vmauth 入口凭据在凭据库的档案 id（凭据本体不进组账）。
	//  起语义收紧为写入（/insert）凭据；只读（/select）凭据见 AuthReadCredentialID。
	AuthCredentialID *int64 `json:"auth_credential_id,omitempty"`
	// AuthReadCredentialID  读写分用户：只读凭据档案 id（可空；空=读写同凭据，旧组口径）。
	AuthReadCredentialID *int64 `json:"auth_read_credential_id,omitempty"`
	// IsolationBase  集群按组隔离基（0035）：0=存量口径零迁移；
	// 新组建组时自动领 MAX+1。端口偏移=基×100，落位 slug 带 -g<基>。
	IsolationBase int `json:"isolation_base"`
	// UpgradeState  整群滚动升级状态（0036，JSON 原样透传；结构见 api.ClusterUpgradeState）。
	UpgradeState json.RawMessage `json:"upgrade_state,omitempty"`
	//  自动终判记账（0034）：批次键内部去重用不外发；at/error 组行可见
	// （自动触发时间＋自动失败原因显形，未评估不许伪装结果态）。
	AutoVerdictKey   string  `json:"-"`
	AutoVerdictAt    *int64  `json:"auto_verdict_at,omitempty"`
	AutoVerdictError string  `json:"auto_verdict_error,omitempty"`
	RollbackOrderIDs []int64 `json:"rollback_order_ids,omitempty"`
	// Progress 组内订单步骤进度聚合（列表/详情接口现算透出，不落库）。
	Progress  *ClusterGroupProgress `json:"progress,omitempty"`
	CreatedBy *int64                `json:"created_by"`
	CreatedAt int64                 `json:"created_at"`
	UpdatedAt int64                 `json:"updated_at"`
}

// ---- 集群级终判（③；verdict JSON 的解析形态）----

// 终判三条件词表（逐项命名，禁只报非绿）。
const (
	ClusterCondQuorum     = "quorum_online"  // 条件A：quorum 在线（各角色在线节点 ≥ 多数派）
	ClusterCondShardCover = "shard_coverage" // 条件B：分片覆盖完整（每个登记分片至少一台在线 vmstorage）
	ClusterCondReplicaOK  = "replica_ok"     // 条件C：副本数达标（在线 storage 节点 ≥ 副本因子）
)

// 探针三态（up=健康；down=可判不健康；unknown=不可判定——未知不涂绿）。
const (
	ClusterProbeUp      = "up"
	ClusterProbeDown    = "down"
	ClusterProbeUnknown = "unknown"
)

// ClusterEndpointProbe 单端点探针回执。
type ClusterEndpointProbe struct {
	NodeIndex  int    `json:"node_index"`
	HostID     int64  `json:"host_id"`
	Role       string `json:"role"`
	Component  string `json:"component"`
	URL        string `json:"url"`
	State      string `json:"state"` // up|down|unknown
	HTTPStatus int    `json:"http_status,omitempty"`
	Err        string `json:"err,omitempty"`
	ElapsedMS  int64  `json:"elapsed_ms"`
}

// ClusterConditionResult 终判单条件结果（逐项命名）。
type ClusterConditionResult struct {
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// ClusterVerdict 集群级终判结论（进组账 verdict 列与事件中心，可查可追溯）。
type ClusterVerdict struct {
	Overall      string                            `json:"overall"` // green|nongreen
	Conditions   map[string]ClusterConditionResult `json:"conditions"`
	UnknownNodes []int64                           `json:"unknown_nodes"` // 状态未知节点（host_id；非空即整组不涂绿）
	Probes       []ClusterEndpointProbe            `json:"probes"`
	EvaluatedAt  int64                             `json:"evaluated_at"`
	Note         string                            `json:"note"`
	// Trigger ：终判触发来源——manual（手动端点）|auto_deploy（部署批次
	// 全成功后自动）|auto_rollback（整群回滚批次全成功后自动）；旧终判无此字段。
	Trigger string `json:"trigger,omitempty"`
	// RollbackCheck 整群回滚后的验空结论（与部署终判分开记账）：回滚批次的
	// 判据是「退役单全成＋组内实例无残留运行」，不是部署健康——2026-12-09
	// 组 27 实锤：回滚批次复用部署判据对已拆空组误判未过、且覆盖了部署终判
	// 原记录。回滚检查只往 verdict 里合并本字段，永不覆盖部署终判本体。
	RollbackCheck *ClusterRollbackCheck `json:"rollback_check,omitempty"`
}

// ClusterRollbackCheck 回滚验空结论（clean=验停验空通过；not_clean=有残留）。
type ClusterRollbackCheck struct {
	Overall     string `json:"overall"` // clean|not_clean
	Detail      string `json:"detail"`
	EvaluatedAt int64  `json:"evaluated_at"`
	Trigger     string `json:"trigger,omitempty"`
}

// ClusterOrderProgress 组内单订单的步骤进度（组列表实时进度条的数据面；
// 由订单 steps 现算、不落库）。FailedStep 为全单展平后第一个 failed 步的
// 序号（0 起），无失败为 -1。
type ClusterOrderProgress struct {
	OrderID    int64  `json:"order_id"`
	Kind       string `json:"kind"` // install|retire|upgrade
	Status     string `json:"status"`
	StepsTotal int    `json:"steps_total"`
	StepsDone  int    `json:"steps_done"`
	FailedStep int    `json:"failed_step"`
}

// ClusterGroupProgress 组级进度聚合（进度条主元素）：逐单分段＋总步数。
// State：in_flight（有在途单）|succeeded|failed|rolled_back|other。
type ClusterGroupProgress struct {
	Orders     []ClusterOrderProgress `json:"orders"`
	StepsTotal int                    `json:"steps_total"`
	StepsDone  int                    `json:"steps_done"`
	Active     bool                   `json:"active"`
	State      string                 `json:"state"`
}
