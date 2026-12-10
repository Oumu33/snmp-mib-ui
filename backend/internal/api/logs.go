// logs.go —— 原生日志检索 L1（返工书 6 日志页点亮，task-fix-placeholders）。
// 范围（L1 定版，DESIGN §4.2 #11 的设备 syslog 全链仍归 WP-08 月分库）：
//   - source=platform：平台自身日志（platform_logs 表——logsink 运行时写入的 HTTP 访问与应用日志）；
//   - source=deploy：部署订单步骤日志（deploy_orders.steps 投影，不复制不双账）；
//   - source=task：任务事件与任务终态（tasks/task_events 投影，同上）。
//
// 检索：时间窗（ts，UTC 毫秒）+ 级别（该级及以上 info<warn<error）+ 关键字（多词 AND 子串）
// + 游标分页（(ts,key) 双键 keyset，倒序；DESIGN #11「禁 offset」纪律沿守）。
package api

import (
	"encoding/base64"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// 检索扫描护栏（L1 最小可用口径；触顶以 scan_truncated 如实显形，不静默截断）。
const (
	logScanPlatformCap = 20000 // platform_logs 行扫描上限
	logScanOrderCap    = 2000  // 部署订单投影上限
	logScanEventCap    = 20000 // 任务事件投影上限
	logPageSizeMax     = 500
	logWindowMaxMs     = int64(90 * 24 * time.Hour / time.Millisecond) // 平台侧观测历史保留 30 天 + 余量
)

type logSearchIn struct {
	From     int64    `json:"from"`      // UTC ms（0=now-24h）
	To       int64    `json:"to"`        // UTC ms（0=now）
	Level    string   `json:"level"`     // info|warn|error：该级及以上（空=全部）
	Keywords []string `json:"keywords"`  // 多词 AND 子串
	Sources  []string `json:"sources"`   // platform|deploy|task 子集（空=全部）
	Cursor   string   `json:"cursor"`    // 上页 next_cursor 原样回传
	PageSize int      `json:"page_size"` // 缺省 100，上限 500
}

// handleLogsSearch POST /api/logs/search（登录即可——排障读面；写侧无）。
func (s *Server) handleLogsSearch(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	var in logSearchIn
	if err := c.ShouldBindJSON(&in); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "请求体非法: "+err.Error(), nil)
		return
	}
	s.runLogsSearch(c, in)
}

// handleLogsQuery GET /api/logs（直查入口， 首件：与 POST /api/logs/search 同一 L1 管线
// 同一响应 schema——query 参数直查，不引第二套实现。参数名一一对应：
// from/to（UTC 毫秒整数）/level（info|warn|error）/keyword（可重复，多词 AND）/
// source（可重复，platform|deploy|task）/cursor/page_size；缺参缺省语义与 POST 完全一致）。
func (s *Server) handleLogsQuery(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	q := c.Request.URL.Query()
	var in logSearchIn
	if v := q.Get("from"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			errBody(c, http.StatusBadRequest, "bad_request", "from 非法（UTC 毫秒整数）: "+err.Error(), nil)
			return
		}
		in.From = n
	}
	if v := q.Get("to"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			errBody(c, http.StatusBadRequest, "bad_request", "to 非法（UTC 毫秒整数）: "+err.Error(), nil)
			return
		}
		in.To = n
	}
	in.Level = q.Get("level")
	in.Keywords = q["keyword"] // 可重复：?keyword=a&keyword=b
	in.Sources = q["source"]   // 可重复：?source=platform&source=task
	in.Cursor = q.Get("cursor")
	if v := q.Get("page_size"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			errBody(c, http.StatusBadRequest, "bad_request", "page_size 非法（正整数）: "+err.Error(), nil)
			return
		}
		in.PageSize = n
	}
	s.runLogsSearch(c, in)
}

// runLogsSearch 检索共享管线（POST /api/logs/search 与 GET /api/logs 两入口同一实现——
// 禁两套实现；schema 与护栏常量以本函数为唯一事实源）。
func (s *Server) runLogsSearch(c *gin.Context, in logSearchIn) {
	now := nowMs()
	if in.To <= 0 {
		in.To = now
	}
	if in.From <= 0 {
		in.From = in.To - 24*3600*1000
	}
	if in.From > in.To {
		errBody(c, http.StatusBadRequest, "bad_request", "时间窗非法：from 晚于 to", nil)
		return
	}
	if in.To-in.From > logWindowMaxMs {
		errBody(c, http.StatusBadRequest, "bad_request", "时间窗超上限（≤90 天）——收窄窗口后再查", gin.H{"from": in.From, "to": in.To, "max_ms": logWindowMaxMs})
		return
	}
	if in.PageSize <= 0 {
		in.PageSize = 100
	}
	if in.PageSize > logPageSizeMax {
		in.PageSize = logPageSizeMax
	}
	minRank := 0
	switch in.Level {
	case "", repo.LogLevelInfo:
		minRank = 0
	case repo.LogLevelWarn:
		minRank = 1
	case repo.LogLevelError:
		minRank = 2
	default:
		errBody(c, http.StatusBadRequest, "bad_request", "level 只许 info|warn|error（空=全部）", nil)
		return
	}
	// 关键字清洗：去空白、去空词（禁全空格词假命中）。
	kws := make([]string, 0, len(in.Keywords))
	for _, kw := range in.Keywords {
		if kw = strings.TrimSpace(kw); kw != "" {
			kws = append(kws, kw)
		}
	}
	srcSet := map[string]bool{}
	for _, src := range in.Sources {
		switch src {
		case "platform", "deploy", "task":
			srcSet[src] = true
		default:
			errBody(c, http.StatusBadRequest, "bad_request", "sources 只许 platform|deploy|task", nil)
			return
		}
	}
	if len(srcSet) == 0 {
		srcSet["platform"], srcSet["deploy"], srcSet["task"] = true, true, true
	}
	// 游标解析（keyset：严格 (ts,key) 双键小于；禁 offset——DESIGN #11 纪律）。
	var curTS int64
	var curKey string
	if in.Cursor != "" {
		ts, key, ok := decodeLogCursor(in.Cursor)
		if !ok {
			errBody(c, http.StatusBadRequest, "bad_request", "cursor 非法——只许使用本接口返回的 next_cursor", nil)
			return
		}
		curTS, curKey = ts, key
	}

	var all []repo.LogRow
	scanTruncated := false
	matched := map[string]int{"platform": 0, "deploy": 0, "task": 0}
	// 源一 平台自身日志（SQL 侧完成窗口/级别/关键字过滤）。
	if srcSet["platform"] {
		rows, err := s.DB.SearchPlatformLogs(in.From, in.To, minRank, kws, logScanPlatformCap)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		rows = filterLogLevel(rows, minRank)
		matched["platform"] = len(rows)
		all = append(all, rows...)
	}
	// 源二 部署订单步骤日志（投影后 Go 侧过滤——级别/关键字口径与 SQL 侧一致）。
	if srcSet["deploy"] {
		rows, truncated, err := s.DB.DeployLogRows(in.From, in.To, logScanOrderCap)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		scanTruncated = scanTruncated || truncated
		rows = filterLogLevel(rows, minRank)
		rows = filterKeywords(rows, kws)
		matched["deploy"] = len(rows)
		all = append(all, rows...)
	}
	// 源三 任务事件与终态。
	if srcSet["task"] {
		rows, truncated, err := s.DB.TaskLogRows(in.From, in.To, logScanEventCap)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		scanTruncated = scanTruncated || truncated
		rows = filterLogLevel(rows, minRank)
		rows = filterKeywords(rows, kws)
		matched["task"] = len(rows)
		all = append(all, rows...)
	}

	// 倒序全序：ts DESC，同刻按 key 字典序 DESC（keyset 双键；禁 offset）。
	sort.Slice(all, func(i, j int) bool {
		if all[i].TS != all[j].TS {
			return all[i].TS > all[j].TS
		}
		return all[i].Key() > all[j].Key()
	})
	page := make([]repo.LogRow, 0, in.PageSize)
	for _, r := range all {
		if curTS > 0 || curKey != "" {
			// 游标后取：严格小于上一页末行（(ts,key) 双键）。
			if r.TS > curTS || (r.TS == curTS && r.Key() >= curKey) {
				continue
			}
		}
		page = append(page, r)
		if len(page) > in.PageSize {
			break
		}
	}
	hasMore := false
	if len(page) > in.PageSize {
		page = page[:in.PageSize]
		hasMore = true
	}
	var nextCursor string
	if hasMore && len(page) > 0 {
		last := page[len(page)-1]
		nextCursor = encodeLogCursor(last.TS, last.Key())
	}
	dataTime := int64(0)
	for _, r := range page {
		if r.TS > dataTime {
			dataTime = r.TS
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"data":           page,
		"next_cursor":    nextCursor, // 空=无更多
		"has_more":       hasMore,
		"matched":        matched,
		"scan_truncated": scanTruncated,
		"from":           in.From,
		"to":             in.To,
		"generated_at":   now,
		"data_time":      dataTimeOut(dataTime),
		"note":           "L1 范围=平台自身日志(platform)+部署订单步骤日志(deploy)+任务事件/终态(task)；设备 syslog 月分库（FTS5）随 WP-08 全链接入，接入后本口扩展 device_id/severity_max/facility/program",
	})
}

// filterLogLevel 该级及以上（repo.LogRank 同序）。
func filterLogLevel(rows []repo.LogRow, minRank int) []repo.LogRow {
	if minRank <= 0 {
		return rows
	}
	out := rows[:0:0]
	for _, r := range rows {
		if repo.LogRank(r.Level) >= minRank {
			out = append(out, r)
		}
	}
	return out
}

// filterKeywords 多词 AND 子串（大小写不敏感；与 SQLite LIKE 口径一致）。
func filterKeywords(rows []repo.LogRow, kws []string) []repo.LogRow {
	if len(kws) == 0 {
		return rows
	}
	lower := make([]string, len(kws))
	for i, kw := range kws {
		lower[i] = strings.ToLower(kw)
	}
	out := rows[:0:0]
	for _, r := range rows {
		msg := strings.ToLower(r.Message)
		ok := true
		for _, kw := range lower {
			if !strings.Contains(msg, kw) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, r)
		}
	}
	return out
}

// logCursor 游标载体："<ts>-<urlbase64(key)>"。禁 offset，见 DESIGN #11。
func encodeLogCursor(ts int64, key string) string {
	return strconv.FormatInt(ts, 10) + "-" + base64.RawURLEncoding.EncodeToString([]byte(key))
}

func decodeLogCursor(cur string) (int64, string, bool) {
	i := strings.IndexByte(cur, '-')
	if i <= 0 {
		return 0, "", false
	}
	ts, err := strconv.ParseInt(cur[:i], 10, 64)
	if err != nil || ts < 0 {
		return 0, "", false
	}
	key, err := base64.RawURLEncoding.DecodeString(cur[i+1:])
	if err != nil {
		return 0, "", false
	}
	return ts, string(key), true
}
