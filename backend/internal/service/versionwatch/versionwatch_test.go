package versionwatch

import "testing"

func TestNormalizeReleaseTag(t *testing.T) {
	cases := []struct {
		key, tag, want string
		ok             bool
	}{
		{"grafana", "v13.4.0", "13.4.0", true},
		{"snmp-exporter", "0.32.0", "0.32.0", true},
		{"syslog-ng", "syslog-ng-4.14.0", "4.14.0", true},
		{"promtail", "v3.6.20", "3.6.20", true},
		{"promtail", "v3.7.0", "", false},
		{"grafana", "v13.4.0-rc.1", "", false},
		{"alloy", "helm-chart/1.2.0", "", false},
		{"telegraf", "weekly-20261101", "", false},
	}
	for _, tc := range cases {
		got, ok := NormalizeReleaseTag(tc.key, tc.tag)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("NormalizeReleaseTag(%q,%q)=(%q,%v), want (%q,%v)", tc.key, tc.tag, got, ok, tc.want, tc.ok)
		}
	}
}
