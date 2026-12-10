// events.go —— 站内事件中心读侧（SPEC.md:129 B17 定版点亮，task-h3-events）。
// 契约：平台事件（部署失败、备份失败、健康转红等）统一落 platform_events 表
// （迁移 0017），本口按 kind/severity/read/from/to 筛选 + page/page_size 分页，
// 排序 created_at DESC, id DESC（DESIGN §4 统一约定）。
// 口径：
//   - 与 B7 外发渠道分工：本口是站内事实源读侧，不做投递；
//   - 与 agent_events（Agent 增量补报）/task_events（任务 SSE 流）/SNMP Trap
//     （B42）严格分开、不混称——本口只读 platform_events 一张表；
//   - 产生方接线现状：部署引擎已接线（F-2 2026-11-16：部署订单真实失败终态
//     failed/partial_failed 落事件一行，见 deploy.Engine.emitDeployFailureEvent）；
//     备份/健康合成已接线（R7 低项收尾：backupsvc.Create 成功/失败各一行、
//     healthsynth.Engine 每轮完成一行）；未接产生方事件缺位如实，禁投影拼凑冒充；
//   - 标已读：read_at 列与 read 筛选先行；标已读写端点不在占位清单内，
//     本批次不自创端点。登录即可（viewer 起）。
package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// handleListEvents GET /api/events?kind=&severity=&read=&from=&to=&page=&page_size=
func (s *Server) handleListEvents(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	var f repo.PlatformEventFilter
	if v := strings.TrimSpace(c.Query("kind")); v != "" {
		if len(v) > 64 {
			errBody(c, http.StatusBadRequest, "bad_request", "kind 过长（上限 64 字符）", nil)
			return
		}
		f.Kind = v
	}
	if v := strings.TrimSpace(c.Query("severity")); v != "" {
		if !repo.PlatformEventSeverities[v] {
			errBody(c, http.StatusBadRequest, "bad_request", "severity 非法（可选 info/warn/error）", nil)
			return
		}
		f.Severity = v
	}
	if v := strings.TrimSpace(c.Query("read")); v != "" {
		switch v {
		case "true":
			t := true
			f.Read = &t
		case "false":
			t := false
			f.Read = &t
		default:
			errBody(c, http.StatusBadRequest, "bad_request", "read 非法（可选 true/false）", nil)
			return
		}
	}
	for _, p := range []struct {
		name string
		dst  *int64
	}{{"from", &f.From}, {"to", &f.To}} {
		if v := strings.TrimSpace(c.Query(p.name)); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 0 {
				errBody(c, http.StatusBadRequest, "bad_request", p.name+" 非法（ms epoch 非负整数）", nil)
				return
			}
			*p.dst = n
		}
	}
	if f.From > 0 && f.To > 0 && f.From > f.To {
		errBody(c, http.StatusBadRequest, "bad_request", "from 不得晚于 to", nil)
		return
	}
	page, size := parsePage(c)
	items, total, err := s.DB.ListPlatformEvents(f, page, size)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	unread, err := s.DB.CountUnreadPlatformEvents()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, err := s.DB.TableDataTime("platform_events")
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         items,
		"page":         page,
		"page_size":    size,
		"total":        total,
		"unread_total": unread,
		"generated_at": nowMs(),
		"data_time":    dataTimeOut(dataTime),
		"note": "站内事件中心（B17）读侧：只读 platform_events（部署/备份/健康等平台事件）；" +
			"与 Agent 补报（agent_events）、任务流（task_events）、SNMP Trap 严格分开。" +
			"产生方接线：部署引擎已接线（部署订单真实失败落事件一行）；备份（成功/失败各一行）与健康合成（每轮完成一行）已接线；标已读写端点不在占位清单内，未自创",
	})
}
