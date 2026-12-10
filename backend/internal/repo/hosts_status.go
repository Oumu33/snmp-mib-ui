// hosts_status.go —— hosts.status / last_probe_at 心跳派生。
//
// 根因：hosts 表的 status/last_probe_at 落库列全仓无写者——建档写死 HostUnknown，之后恒 'unknown'/null；
// 真实在线事实一直在 agents.last_seen_at（注册/心跳/快照三路径持续回写）。本件按定版口径补派生一环：
// 读时派生（查询/序列化时按心跳年龄现算，不落库），阈值与现行 agent 失联判定同源
// (repo.AgentForHost + model.AgentOfflineAfterMs=90_000ms，即 30s 设计心跳 ×3；repo/queries.go:571)。
//
// 词表用 hosts.status 设计词表 unknown|reachable|unreachable（DESIGN §6.2 hosts 建表注释、
// 0001_init.sql、SPEC §6.1 hosts 表、前端状态分布卡同源）。不新起探测调度器，不改心跳协议。
//
// 多 agent 边界：agents.host_id UNIQUE（0001_init.sql:128）保证每主机 ≤1 行 agent，
// 「任一 agent 最近心跳取最大」退化为该唯一行；ListHostsFiltered 的 status 筛选走 EXISTS 半连接，
// SQL 形态天然是「存在任一行满足」→ 多行时即 max(last_seen) 语义，口径不依赖该 UNIQUE 约束。
package repo

import "mibui-fusion/backend/internal/model"

// HostStatusFromAgent 主机状态心跳派生（ 口径；入参取 AgentForHost 呈现态——
// 同一请求同一判定，硬条件一「永不矛盾」由此成立）：
//   - 无 agent（not_installed）或 agent 在册但从未心跳（LastSeenAt 空）→ unknown（状态未知不许涂绿）；
//   - 心跳年龄 ≤ 失联阈值（AgentOfflineAfterMs=90s；late 属 30–90s 窗口仍在阈值内）→ reachable；
//   - 超 90s 无心跳（AgentForHost 呈现兜底翻转 offline），或 agents.status 已被失联清扫作业
//     （AgentSweepOffline）落为 offline → unreachable（不许停留旧在线假绿）。
func HostStatusFromAgent(a *model.AgentState) string {
	if a == nil || a.Status == model.AgentNotInstalled || a.LastSeenAt == nil {
		return model.HostUnknown
	}
	switch a.Status {
	case model.AgentOnline, model.AgentLate:
		return model.HostReachable
	case model.AgentOffline:
		return model.HostUnreachable
	default:
		return model.HostUnknown
	}
}
