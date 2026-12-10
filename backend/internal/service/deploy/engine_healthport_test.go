package deploy

import (
	"testing"

	"mibui-fusion/backend/internal/model"
)

// 真机校验实测锚点：健康探活取口优先 protocol=http 注册端口（alloy 514tcp+12345http
// 原取 514 错位判败）；无 http 标签端口维持首 TCP 端口口径（syslog-ng 判败如实显形）。
func TestSelectHealthProbePort(t *testing.T) {
	cases := []struct {
		name  string
		ports []model.PortEntry
		want  int
	}{
		{
			name:  "alloy：http 端口优先于排前的 syslog tcp 口",
			ports: []model.PortEntry{{Port: 514, Protocol: "tcp"}, {Port: 514, Protocol: "udp"}, {Port: 12345, Protocol: "http"}},
			want:  12345,
		},
		{
			name:  "syslog-ng：无 http 标签端口 → 首 TCP 端口（原口径）",
			ports: []model.PortEntry{{Port: 514, Protocol: "udp"}, {Port: 514, Protocol: "tcp"}, {Port: 6514, Protocol: "udp"}},
			want:  514,
		},
		{
			name:  "snmp-exporter：单 http 端口",
			ports: []model.PortEntry{{Port: 9116, Protocol: "http"}},
			want:  9116,
		},
		{
			name:  "无端口登记 → 0（健康步如实跳过）",
			ports: nil,
			want:  0,
		},
		{
			name:  "仅 udp → 0",
			ports: []model.PortEntry{{Port: 514, Protocol: "udp"}},
			want:  0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := selectHealthProbePort(tc.ports); got != tc.want {
				t.Fatalf("selectHealthProbePort=%d want %d", got, tc.want)
			}
		})
	}
}
