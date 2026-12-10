package deploy

import "testing"

// docker 数据目录 chown 白名单：模板登记 user×部署根 data/var 前缀放行；
// 越出部署根、未登记 user、少参数形态一律拒绝（平台侧第一道闸）。
func TestDockerChownWhitelistScope(t *testing.T) {
	wl := dockerChownWhitelist(DefaultWhitelist(), "/opt/mibui-testbed")
	pass := []string{
		"/bin/chown -R 65534:65534 /opt/mibui-testbed/data/prometheus /opt/mibui-testbed/var/prometheus",
		"/bin/chown -R 1000:1000 /opt/mibui-testbed/data/victoria-metrics /opt/mibui-testbed/var/victoria-metrics",
	}
	for _, cmd := range pass {
		if _, err := wl.Check(cmd); err != nil {
			t.Errorf("应放行却被拒: %s (%v)", cmd, err)
		}
	}
	reject := []string{
		"/bin/chown -R 65534:65534 /etc/passwd /opt/mibui-testbed/var/prometheus",                     // 越出部署根
		"/bin/chown -R 0:0 /opt/mibui-testbed/data/prometheus /opt/mibui-testbed/var/prometheus",      // 未登记 user
		"/bin/chown 65534:65534 /opt/mibui-testbed/data/prometheus /opt/mibui-testbed/var/prometheus", // 缺 -R
	}
	for _, cmd := range reject {
		if _, err := wl.Check(cmd); err == nil {
			t.Errorf("应拒绝却放行: %s", cmd)
		}
	}
}
