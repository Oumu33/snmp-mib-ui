// Package api —— B4 统一任务中心 API：任务列表/详情/取消（写入闸在中间件：viewer 403）
// + SSE 进度流（DESIGN §4.4：事件源=task_events 表，Last-Event-ID/last_seq 重连补拉，
// 30s 无事件发 `: ping` 注释行；禁前端轮询全量）。SSE 经 fetch 流式读取承载 Bearer 认证
// （EventSource 不支持自定义请求头——与全站令牌注入方式一致，禁令牌入 URL）。
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// ssePollInterval 事件续推轮询间隔（SQLite 单机库：500ms 轮询 = 进度延迟上限，事件不丢——
// seq 升序续推保证断线补拉与在线续推同一口径）。
const ssePollInterval = 500 * time.Millisecond

// ssePingEvery 无事件心跳间隔（DESIGN §4.4：服务端 30s 无事件发 ping）。
const ssePingEvery = 30 * time.Second

// handleListTasks GET /api/tasks?status=&kind=&page=&page_size=（任务中心列表；部署/下发/批量同表）。
func (s *Server) handleListTasks(c *gin.Context) {
	page, size := parsePage(c)
	kind := c.Query("kind")
	status := c.Query("status")
	tasks, total, err := s.DB.ListTasks(kind, status, page, size)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, err := s.DB.TasksDataTime()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data": tasks, "page": page, "page_size": size, "total": total,
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "统一任务中心（B4）：部署(config=deploy)/配置下发(config_dispatch)/设备批量动作(device_batch) 同列表可见；" +
			"订单型任务由引擎入队装配（存量子订单不回填，续装时起入表）；进度直播走 GET /api/tasks/:id/events（SSE），禁轮询全量",
	})
}

// handleGetTask GET /api/tasks/:id（任务详情 + last_seq 供 SSE 续推锚点）。
func (s *Server) handleGetTask(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "任务 ID 非法", nil)
		return
	}
	t, err := s.DB.GetTask(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if t == nil {
		errBody(c, http.StatusNotFound, "not_found", "任务不存在", nil)
		return
	}
	lastSeq, err := s.DB.TaskMaxSeq(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	evCount, err := s.DB.TaskEventCount(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         gin.H{"task": t, "last_seq": lastSeq, "event_count": evCount},
		"generated_at": nowMs(),
		"note":         "事件流经 GET /api/tasks/:id/events（SSE；从 last_seq 起补拉续推）",
	})
}

// handleCancelTask POST /api/tasks/:id/cancel（B4：取消后状态落 cancelled 且执行器真停）。
// 顺序：先撤执行上下文（真停指令）→ CAS 任务行（仅 queued/running 可取消；终态 409）。
// 取消不触发自动回滚（8.2.6 只对判败生效）；订单按自身词表收口，取消语境在任务行/事件流/审计。
func (s *Server) handleCancelTask(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "任务 ID 非法", nil)
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if raw, err := c.GetRawData(); err == nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
			return
		}
	}
	t, err := s.DB.GetTask(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if t == nil {
		errBody(c, http.StatusNotFound, "not_found", "任务不存在", nil)
		return
	}
	switch t.Status {
	case model.TaskStatusQueued, model.TaskStatusRunning:
		// 可取消
	default:
		errBody(c, http.StatusConflict, "task_already_terminal",
			fmt.Sprintf("任务已终态（%s），取消拒绝", t.Status), gin.H{"status": t.Status})
		return
	}
	// 订单型任务：先发执行器真停指令（在途通道操作随取消上下文中止）
	executorActive := false
	var p model.TaskOrderPayload
	_ = json.Unmarshal(t.Payload, &p)
	if p.OrderID > 0 {
		executorActive = s.Deploy.CancelOrder(p.OrderID)
	}
	actor := repo.AuditActor{ID: &u.ID, Name: u.Username}
	cancelled, err := s.DB.CancelTask(id, actor, req.Reason, executorActive)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if !cancelled {
		errBody(c, http.StatusConflict, "task_already_terminal",
			"任务已终态（取消 CAS 未命中——另一路径先行收口）", gin.H{"status_seen": t.Status})
		return
	}
	out, _ := s.DB.GetTask(id)
	c.JSON(http.StatusAccepted, gin.H{
		"data": out, "generated_at": nowMs(),
		"note": fmt.Sprintf("取消已受理（执行器在场=%v）：任务行已落 cancelled（终态胜出，引擎终态同步不覆盖）；"+
			"订单按自身词表收口，取消语境见事件流与审计", executorActive),
	})
}

// handleTaskEvents GET /api/tasks/:id/events —— SSE 进度流（DESIGN §4.4）：
//   - 连接建立即回放 seq > last_seq（Last-Event-ID 头优先，兼容 ?last_seq= 查询参数）；
//   - 每事件三行：id:<seq> / event:<type> / data:<json>；data 恒为完整事件对象；
//   - 30s 无事件发 `: ping` 注释行维持连接；客户端断开即收（请求上下文取消）。
func (s *Server) handleTaskEvents(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "任务 ID 非法", nil)
		return
	}
	t, err := s.DB.GetTask(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if t == nil {
		errBody(c, http.StatusNotFound, "not_found", "任务不存在", nil)
		return
	}
	lastSeq := int64(0)
	if v := c.GetHeader("Last-Event-ID"); v != "" {
		if n, perr := strconv.ParseInt(v, 10, 64); perr == nil && n > 0 {
			lastSeq = n
		}
	}
	if lastSeq == 0 {
		if v := c.Query("last_seq"); v != "" {
			if n, perr := strconv.ParseInt(v, 10, 64); perr == nil && n > 0 {
				lastSeq = n
			}
		}
	}

	w := c.Writer
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, canFlush := w.(http.Flusher)
	if !canFlush {
		errBody(c, http.StatusInternalServerError, "sse_unsupported", "连接不支持流式刷新", nil)
		return
	}
	fmt.Fprint(w, "retry: 3000\n\n")
	flusher.Flush()

	send := func(e model.TaskEvent) bool {
		payload := "{}"
		if len(e.Payload) > 0 {
			payload = string(e.Payload)
		}
		_, werr := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: {\"seq\":%d,\"type\":%q,\"payload\":%s,\"created_at\":%d}\n\n",
			e.Seq, e.Type, e.Seq, e.Type, payload, e.CreatedAt)
		if werr != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	ctx := c.Request.Context()
	// 补拉回放（seq > last_seq；分批直到排干——重连安全：客户端以收到的最大 seq 续传）
	for {
		evs, qerr := s.DB.TaskEventsAfter(id, lastSeq, 200)
		if qerr != nil {
			fmt.Fprintf(w, "event: error\ndata: {\"error\":%q}\n\n", qerr.Error())
			flusher.Flush()
			return
		}
		for _, e := range evs {
			if !send(e) {
				return
			}
			lastSeq = e.Seq
		}
		if len(evs) < 200 {
			break
		}
	}

	// 在线续推：500ms 轮询 task_events（seq 升序，不丢不重）；30s 无事件发 ping
	ticker := time.NewTicker(ssePollInterval)
	defer ticker.Stop()
	nextPing := time.Now().Add(ssePingEvery)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			evs, qerr := s.DB.TaskEventsAfter(id, lastSeq, 200)
			if qerr != nil {
				fmt.Fprintf(w, "event: error\ndata: {\"error\":%q}\n\n", qerr.Error())
				flusher.Flush()
				return
			}
			for _, e := range evs {
				if !send(e) {
					return
				}
				lastSeq = e.Seq
			}
			if len(evs) > 0 {
				nextPing = time.Now().Add(ssePingEvery)
			} else if time.Now().After(nextPing) {
				if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
					return
				}
				flusher.Flush()
				nextPing = time.Now().Add(ssePingEvery)
			}
		}
	}
}
