// 请求中间件：request-ID（每请求可定位，前后端问题对账依据）。
package api

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/logsink"
)

// requestID 每请求携带 X-Request-ID：客户端传入（≤64 字符）则原样回显，缺省生成 64bit 随机十六进制。
// 响应头回传 + 注入 gin 上下文（request_id 键，访问日志带出）。
func requestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader("X-Request-ID")
		if id == "" || len(id) > 64 {
			id = newRequestID()
		}
		c.Set("request_id", id)
		c.Header("X-Request-ID", id)
		c.Next()
	}
}

func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		// 随机源不可用（几乎不发生）：退化为纳秒时间戳，保证请求仍可区分
		return fmt.Sprintf("%016x", time.Now().UTC().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// accessLogDB 平台自身日志（日志 L1，task-fix-placeholders）：HTTP 访问行落 platform_logs。
// 状态分级：5xx=error、4xx=warn、其余=info；通道未装配（Logs=nil）只降级不落库，不影响请求。
// 只透传事实（方法/路径/状态/耗时/请求 ID），响应体不落——禁把业务数据搬进日志面。
func (s *Server) accessLogDB() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		if s.Logs == nil {
			return
		}
		level := logsink.LevelInfo
		switch {
		case c.Writer.Status() >= 500:
			level = logsink.LevelError
		case c.Writer.Status() >= 400:
			level = logsink.LevelWarn
		}
		reqID, _ := c.Get("request_id")
		rid, _ := reqID.(string)
		s.Logs.Log(0, level, "http",
			fmt.Sprintf("HTTP %s %s → %d（%s）", c.Request.Method, c.Request.URL.Path, c.Writer.Status(), time.Since(start).Round(time.Millisecond)),
			rid)
	}
}
