// Package model —— 任务中心域结构体与枚举（B4；DESIGN §3.1 tasks/task_events 表）。
// 枚举集中定义禁散落字符串（SPEC 3.2/3.5）。任务行由订单执行引擎（deploy/config_dispatch）
// 与批量动作（device_batch，repo/batch.go 先行落码）共用；本文件只承载订单型任务出参。
package model

import "encoding/json"

// ---- 任务 kind（tasks.kind；SPEC 3.6 词表：deploy|config_dispatch|snmp_test|oid_batch_test|backup|restore|profile_capture|topology_import|health_check）----

const (
	TaskKindDeploy            = "deploy"              // 部署订单（install/upgrade/uninstall）
	TaskKindConfigDispatch    = "config_dispatch"     // 配置下发订单（config_update/rollback）
	TaskKindHostDockerInstall = "host-docker-install" // 主机安装 Docker（task-hostdocker DK-5；非订单型独立任务，payload 携主机清单）
	TaskKindMibScan           = "mib-scan"            // MIB 扫描/确认入库任务（change-017 定版 8：POST /api/mib-scans 任务化；非订单型，payload 携 phase/scan_root_id）
)

// ---- task_events.type（DESIGN §3.1：progress|log|state|done）----

const (
	TaskEventProgress = "progress"
	TaskEventLog      = "log"
	TaskEventState    = "state"
	TaskEventDone     = "done"
)

// ---- 审计扩值（target_type/action「如」非封闭枚举；DESIGN §3.1）----

const (
	AuditTargetTask   = "task"        // 任务行（取消等任务级动作）
	AuditActionCancel = "task_cancel" // 任务取消（谁/何时/是否执行器在场）
)

// Task tasks 行出参（payload 为任务域 JSON：订单型任务携 order_id/order_type/exec_mode/
// 主机与组件清单——详情页据此关联订单；禁凭据材料入 payload）。
type Task struct {
	ID             int64           `json:"id"`
	Kind           string          `json:"kind"`
	Title          string          `json:"title"`
	Status         string          `json:"status"`
	Progress       int             `json:"progress"`
	IdempotencyKey string          `json:"idempotency_key"`
	Payload        json.RawMessage `json:"payload"`
	Result         json.RawMessage `json:"result"`
	ErrorClass     string          `json:"error_class,omitempty"`
	ErrorMsg       string          `json:"error_msg,omitempty"`
	CreatedBy      *int64          `json:"created_by"`
	CreatedByName  string          `json:"created_by_name"`
	StartedAt      *int64          `json:"started_at"`
	FinishedAt     *int64          `json:"finished_at"`
	HeartbeatAt    *int64          `json:"heartbeat_at"`
	CreatedAt      int64           `json:"created_at"`
}

// TaskEvent task_events 行出参（seq 单任务内单调递增，唯一约束 (task_id, seq)；
// payload 结构按事件 kind 约定——见 service/deploy/taskfeed.go 注释）。
type TaskEvent struct {
	ID        int64           `json:"id"`
	TaskID    int64           `json:"task_id"`
	Seq       int64           `json:"seq"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt int64           `json:"created_at"`
}

// TaskOrderPayload 订单型任务 payload 的解析形态（OrderTaskPayload 键位契约）。
type TaskOrderPayload struct {
	OrderID         int64         `json:"order_id"`
	OrderType       string        `json:"order_type"`
	ExecMode        string        `json:"exec_mode"`
	PlanHash        string        `json:"plan_hash"`
	ConfigVersionID int64         `json:"config_version_id,omitempty"` // 下发/回滚单携带
	ComponentKeys   []string      `json:"component_keys"`
	Hosts           []TaskHostRef `json:"hosts"`
	Slices          int           `json:"slices,omitempty"` // 下发分片数
}

// TaskHostRef payload 内主机引用（详情页主机名显示；禁只给裸 ID）。
type TaskHostRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// OrderTaskStatus 订单状态 → 任务状态映射（deploy_orders 词表 → tasks 词表）：
// 直映 queued/running/succeeded/partial_failed/failed；rolled_back 在 tasks 词表无对应——
// 回滚单成功收口即任务成功（result 携 order_final=rolled_back 注记，不丢真值）。
func OrderTaskStatus(orderStatus string) (string, bool) {
	switch orderStatus {
	case OrderQueued, OrderRunning, OrderSucceeded, OrderPartialFail, OrderFailed:
		return orderStatus, true
	case OrderRolledBack:
		return TaskStatusSucceeded, true
	}
	return "", false
}
