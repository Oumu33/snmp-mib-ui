// Package reconcile —— 件13 实例状态复探对账：实例状态不再只在部署时写回，定期拿真机
// （SSH systemctl / docker inspect，或 Agent 快照）对账平台登记，不一致即改标并落原因、审计与事件。
//
// 本文件：「一次性任务型组件」集中判定（全平台唯一口径；deploy 引擎改造后同引此处，禁第二套）。
package reconcile

import "mibui-fusion/backend/internal/model"

// 一次性任务型组件的实例状态（只许这三态 + 通道不可用时的 unknown；永不出现 running）。
const (
	StatusOneshotSucceeded = "oneshot_succeeded" // 最近一次运行退出码 0
	StatusOneshotFailed    = "oneshot_failed"    // 最近一次运行退出码非 0，或被当常驻服务拉起/重启循环
	StatusOneshotNeverRun  = "oneshot_never_run" // 无任何运行记录（灰）
)

// 实例形态。
const (
	KindService = "service" // 常驻服务
	KindOneshot = "oneshot" // 一次性任务型工具
)

// oneshotExplicit 显式名单：vmutils 包内三件（备份/恢复/迁移），注册表已登记 health_probe.type=none、
// ports=[]，并已实锤被当常驻服务重启循环。
var oneshotExplicit = map[string]bool{"vmbackup": true, "vmrestore": true, "vmctl": true}

// IsOneshot 一次性任务型组件判定 = 显式名单 ∪（注册表 health_probe.type=none 且无端口登记）。
//
// 取并集的理由：
//   - 显式名单兜底已实锤的三件——注册表行缺失/探活字段被改坏/种子再生成丢字段时，仍不会被按常驻服务建模；
//   - 注册表规则自动覆盖后续新登记的同类工具（无需改代码）；
//   - 规则要求「type=none 且 无端口」两条同时成立：只有 type=none 而登记了监听端口的组件，
//     更可能是「探活还没配」的常驻服务（例如 promtail 登记 ports=[] 但 type=http_endpoint，
//     不命中），不能因此被改成一次性模型而丢掉常驻探活。
func IsOneshot(componentKey string, probe model.HealthProbe, ports []model.PortEntry) bool {
	if oneshotExplicit[componentKey] {
		return true
	}
	return probe.Type == "none" && len(ports) == 0
}

// OneshotReason IsOneshot 命中依据（对账行 evidence / 汇报用，人读）。
func OneshotReason(componentKey string, probe model.HealthProbe, ports []model.PortEntry) string {
	byList := oneshotExplicit[componentKey]
	byRule := probe.Type == "none" && len(ports) == 0
	switch {
	case byList && byRule:
		return "显式名单 + 注册表（health_probe.type=none 且无端口）"
	case byList:
		return "显式名单（vmbackup/vmrestore/vmctl）"
	case byRule:
		return "注册表（health_probe.type=none 且无端口）"
	}
	return ""
}

// IsOneshotStatus 状态值是否属一次性三态。
func IsOneshotStatus(status string) bool {
	return status == StatusOneshotSucceeded || status == StatusOneshotFailed || status == StatusOneshotNeverRun
}
