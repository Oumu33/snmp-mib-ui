// probe.go：源二平台探活执行器（probe_ext 通道）。
// HTTP GET 注册端点/输出端点；超时 2s（显著低于最低采集档 60s）；错误分类脱敏（timeout/refused/other）。
// RouteMap 仅供隔离测试床承载 SSH 隧道通路（如防火墙收口后经本机转发探活）——默认空=直连，
// 生产路径零影响；键支持 "host:port" 与 "host"（后者仅改主机保留端口）。
package healthsynth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"time"
)

// ProbeResult 一次探活的原始结果。
type ProbeResult struct {
	OK       bool
	HTTPCode int
	ErrKind  string // timeout|refused|other|""（OK 时空）
	ErrMsg   string // 脱敏错误描述
	At       time.Time
}

// Prober 探活接口（单测注入 fake）。
type Prober interface {
	Probe(ctx context.Context, rawURL string) ProbeResult
}

// RouteMap 测试床路由映射：目标 host[:port] → 实际 host[:port]。nil/空=直连。
type RouteMap map[string]string

// Rewrite 探活/VM 查询目标改写（先精确 host:port，再仅 host）。
func (m RouteMap) Rewrite(hostport string) string {
	if len(m) == 0 {
		return hostport
	}
	if v, ok := m[hostport]; ok {
		return v
	}
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return hostport
	}
	if v, ok := m[host]; ok {
		return net.JoinHostPort(v, port)
	}
	return hostport
}

// RewriteURL 对 URL 的 host:port 施加路由映射。
func (m RouteMap) RewriteURL(raw string) string {
	if len(m) == 0 {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Host = m.Rewrite(u.Host)
	return u.String()
}

// HTTPProber 默认探活执行器。
type HTTPProber struct {
	Client *http.Client
}

func (p *HTTPProber) client() *http.Client {
	if p.Client != nil {
		return p.Client
	}
	return &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse // 不跟随重定向：探活以首跳应答为准
	}}
}

// Probe GET 一次；2xx/3xx=通。
func (p *HTTPProber) Probe(ctx context.Context, rawURL string) ProbeResult {
	res := ProbeResult{At: time.Now().UTC()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		res.ErrKind, res.ErrMsg = "other", "url_invalid"
		return res
	}
	resp, err := p.client().Do(req)
	if err != nil {
		res.ErrKind, res.ErrMsg = classifyErr(err)
		return res
	}
	defer resp.Body.Close()
	res.HTTPCode = resp.StatusCode
	res.OK = resp.StatusCode >= 200 && resp.StatusCode < 400
	if !res.OK {
		res.ErrKind = "http_status"
		res.ErrMsg = fmt.Sprintf("http_code=%d", resp.StatusCode)
	}
	return res
}

func classifyErr(err error) (string, string) {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout", "探活超时（2s）"
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return "refused", "连接拒绝（端口无监听）"
	}
	var oe *net.OpError
	if errors.As(err, &oe) {
		if errors.Is(oe.Err, syscall.ECONNREFUSED) {
			return "refused", "连接拒绝（端口无监听）"
		}
		if oe.Timeout() {
			return "timeout", "探活超时（2s）"
		}
	}
	msg := err.Error()
	if len(msg) > 120 {
		msg = msg[:120]
	}
	return "other", msg
}
