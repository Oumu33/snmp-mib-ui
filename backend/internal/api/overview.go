// overview.go —— 件3 平台总览 GET /api/overview（登录即可，三角色同读）。
// 口径（BRIEF 硬规则：不许假数据、未知灰）：
//   - 全部数字来自 repo/overview.go 真库聚合；每块独立查询，某块数据源不可读时该块
//     available=false + reason，data=null——禁补 0 冒充；
//   - 健康四态（主机/组件实例/设备）取健康合成最近一轮，健康索引不可读时只把 health 子块标
//     health_available=false，其余计数照出；无合成记录的节点记 unknown，不记 ok；
//   - 演示数据单列 demo 计数，不混入真实计数；
//   - data_time=各可用块底层数据最新时刻的最大值（无数据为 null），禁拿响应时刻冒充。
package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

const (
	overviewDefaultLimit = 10
	overviewMaxLimit     = 50
)

// overviewBlock 单块出参外壳：available=false 时 data=null + reason。
type overviewBlock struct {
	Available       bool   `json:"available"`
	Reason          string `json:"reason,omitempty"`
	HealthAvailable *bool  `json:"health_available,omitempty"`
	HealthReason    string `json:"health_reason,omitempty"`
	DataTime        *int64 `json:"data_time"`
	Data            any    `json:"data"`
}

type overviewSourceState struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

type overviewOrdersData struct {
	Limit int                      `json:"limit"`
	Items []repo.OverviewOrderItem `json:"items"`
}

type overviewAnomaliesData struct {
	Limit   int                            `json:"limit"`
	Partial bool                           `json:"partial"`
	Sources map[string]overviewSourceState `json:"sources"`
	Items   []repo.OverviewAnomaly         `json:"items"`
}

type overviewOut struct {
	DemoSeeded bool          `json:"demo_seeded"`
	Hosts      overviewBlock `json:"hosts"`
	Agents     overviewBlock `json:"agents"`
	Components overviewBlock `json:"components"`
	Devices    overviewBlock `json:"devices"`
	Config     overviewBlock `json:"config_drift"`
	Orders     overviewBlock `json:"recent_orders"`
	Anomalies  overviewBlock `json:"recent_anomalies"`
	dataTime   int64
}

// handleOverview GET /api/overview?limit=N（N 缺省 10，上限 50；非整数或 <1 → 400）。
func (s *Server) handleOverview(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	limit, err := parseOverviewLimit(c.Query("limit"))
	if err != "" {
		errBody(c, http.StatusBadRequest, "bad_request", err, nil)
		return
	}
	out := s.buildOverview(limit)
	c.JSON(http.StatusOK, gin.H{
		"data":         out,
		"generated_at": nowMs(),
		"data_time":    dataTimeOut(out.dataTime),
	})
}

func parseOverviewLimit(raw string) (int, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return overviewDefaultLimit, ""
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, "limit 须为 ≥1 的整数"
	}
	if n > overviewMaxLimit {
		n = overviewMaxLimit
	}
	return n, ""
}

func overviewFail(reason string) overviewBlock {
	return overviewBlock{Available: false, Reason: reason, Data: nil}
}

func overviewOK(data any, dataTime int64) overviewBlock {
	return overviewBlock{Available: true, Data: data, DataTime: dataTimeOut(dataTime)}
}

// withHealth 标注健康子块可用性（健康索引读失败时 health=null + 原因）。
func (b overviewBlock) withHealth(healthErr error) overviewBlock {
	ok := healthErr == nil
	b.HealthAvailable = &ok
	if !ok {
		b.HealthReason = "健康合成结果不可读：" + healthErr.Error()
	}
	return b
}

// buildOverview 逐块真查库；每块错误只影响该块。
func (s *Server) buildOverview(limit int) *overviewOut {
	out := &overviewOut{}
	bump := func(t int64) {
		if t > out.dataTime {
			out.dataTime = t
		}
	}
	if v, _, err := s.DB.GetMeta("demo_seeded"); err == nil {
		out.DemoSeeded = v == "1"
	}

	health, healthErr := s.DB.OverviewHealthIndex()
	if healthErr != nil {
		health = nil
	}

	// 主机 + Agent（Agent 块依赖主机名册）
	hosts, err := s.DB.OverviewHosts(health)
	if err != nil {
		out.Hosts = overviewFail("主机表不可读：" + err.Error())
		out.Agents = overviewFail("主机名册不可读，Agent 分布无法判定：" + err.Error())
	} else {
		out.Hosts = overviewOK(hosts, hosts.DataTime).withHealth(healthErr)
		bump(hosts.DataTime)
		agents, aerr := s.DB.OverviewAgents(hosts.HostIDs, hosts.DemoHostIDs)
		if aerr != nil {
			out.Agents = overviewFail("Agent 注册表不可读：" + aerr.Error())
		} else {
			out.Agents = overviewOK(agents, agents.DataTime)
			bump(agents.DataTime)
		}
	}

	if comps, err := s.DB.OverviewComponents(health); err != nil {
		out.Components = overviewFail("组件注册表/实例表不可读：" + err.Error())
	} else {
		out.Components = overviewOK(comps, comps.DataTime).withHealth(healthErr)
		bump(comps.DataTime)
	}

	if devs, err := s.DB.OverviewDevices(health); err != nil {
		out.Devices = overviewFail("设备表/探活记录不可读：" + err.Error())
	} else {
		out.Devices = overviewOK(devs, devs.DataTime).withHealth(healthErr)
		bump(devs.DataTime)
	}

	if cfg, err := s.DB.OverviewConfigDrift(); err != nil {
		out.Config = overviewFail("配置纳管目标不可读：" + err.Error())
	} else {
		out.Config = overviewOK(cfg, cfg.DataTime)
		bump(cfg.DataTime)
	}

	if orders, latest, err := s.DB.OverviewRecentOrders(limit); err != nil {
		out.Orders = overviewFail("部署订单表不可读：" + err.Error())
	} else {
		out.Orders = overviewOK(overviewOrdersData{Limit: limit, Items: orders}, latest)
		bump(latest)
	}

	out.Anomalies = buildOverviewAnomalies(s.DB, limit)
	if out.Anomalies.DataTime != nil {
		bump(*out.Anomalies.DataTime)
	}
	return out
}

// buildOverviewAnomalies 事件中心 + 任务中心两源合并；单源不可读时 partial=true 并给原因，两源都不可读
// 才整块 available=false。
func buildOverviewAnomalies(db *repo.DB, limit int) overviewBlock {
	sources := map[string]overviewSourceState{}
	var reasons []string
	events, eerr := db.OverviewRecentEventAnomalies(limit)
	if eerr != nil {
		sources["events"] = overviewSourceState{Available: false, Reason: "事件中心不可读：" + eerr.Error()}
		reasons = append(reasons, sources["events"].Reason)
		events = nil
	} else {
		sources["events"] = overviewSourceState{Available: true}
	}
	tasks, terr := db.OverviewRecentTaskAnomalies(limit)
	if terr != nil {
		sources["tasks"] = overviewSourceState{Available: false, Reason: "任务中心不可读：" + terr.Error()}
		reasons = append(reasons, sources["tasks"].Reason)
		tasks = nil
	} else {
		sources["tasks"] = overviewSourceState{Available: true}
	}
	if eerr != nil && terr != nil {
		return overviewFail(strings.Join(reasons, "；"))
	}
	items := repo.MergeOverviewAnomalies(events, tasks, limit)
	var latest int64
	for _, it := range items {
		if it.At > latest {
			latest = it.At
		}
	}
	b := overviewOK(overviewAnomaliesData{Limit: limit, Partial: len(reasons) > 0, Sources: sources, Items: items}, latest)
	if len(reasons) > 0 {
		b.Reason = strings.Join(reasons, "；")
	}
	return b
}
