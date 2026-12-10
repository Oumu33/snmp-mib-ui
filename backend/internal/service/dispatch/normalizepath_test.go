package dispatch

import "testing"

// 真机实测锚点：相对登记名须保留基名落位（vmalert rules.yml 原被折叠为不存在的
// etc/vmalert/config，备份步即判败）；绝对路径原值；空/异常名回落旧约定；基名防穿越。
func TestNormalizePathKeepsRegisteredBasename(t *testing.T) {
	s := &Service{}
	s.cfg.DeployRoot = "/opt/mibui-testbed"
	cases := []struct {
		in, key, want string
	}{
		{"rules.yml", "vmalert", "/opt/mibui-testbed/etc/vmalert/rules.yml"},
		{"snmp.yml", "snmp-exporter", "/opt/mibui-testbed/etc/snmp-exporter/snmp.yml"},
		{"prometheus.yml", "vmagent", "/opt/mibui-testbed/etc/vmagent/prometheus.yml"},
		{"/abs/path/rules.yml", "vmalert", "/abs/path/rules.yml"},
		{"", "snmp-exporter", "/opt/mibui-testbed/etc/snmp-exporter/config"},
		{"../evil.yml", "vmalert", "/opt/mibui-testbed/etc/vmalert/evil.yml"},
	}
	for _, tc := range cases {
		if got := s.normalizePath(tc.in, tc.key); got != tc.want {
			t.Fatalf("normalizePath(%q,%q)=%q want %q", tc.in, tc.key, got, tc.want)
		}
	}
}
