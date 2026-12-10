package deploy

import (
	"errors"
	"testing"
)

// 数据源登记有界重试的瞬时错误分类：401/不可解析/传输类可重试；
// 业务拒绝与无 id 类确定性失败不重试；nil 不重试。
func TestN9ETransientErrClassifier(t *testing.T) {
	transient := []string{
		"数据源登记应答不可解析（HTTP 401）",
		"数据源清单应答不可解析（HTTP 500）",
		"Post \"http://x/api\": dial tcp: connection refused",
		"Get \"http://x\": context deadline exceeded (Client.Timeout)",
		"read: connection reset by peer",
		"EOF",
	}
	for _, m := range transient {
		if !n9eTransientErr(errors.New(m)) {
			t.Errorf("应判瞬时: %s", m)
		}
	}
	terminal := []string{
		"数据源登记被拒（datasource name duplicated）",
		"登录被拒（username or password invalid）",
		"数据源登记应答无 id（HTTP 200）",
	}
	for _, m := range terminal {
		if n9eTransientErr(errors.New(m)) {
			t.Errorf("不应判瞬时: %s", m)
		}
	}
	if n9eTransientErr(nil) {
		t.Errorf("nil 不应判瞬时")
	}
}
