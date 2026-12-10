package deploy

import "testing"

func TestStripRefTag(t *testing.T) {
	for in, want := range map[string]string{
		"mysql:8":                     "mysql",
		"redis:6.2":                   "redis",
		"flashcatcloud/nightingale":   "flashcatcloud/nightingale",
		"library/mysql:8.0":           "library/mysql",
		"host:5000/img:tag":           "host:5000/img",
		"host:5000/img":               "host:5000/img",
		"victoriametrics/vm:v1.155.0": "victoriametrics/vm",
	} {
		if got := stripRefTag(in); got != want {
			t.Errorf("stripRefTag(%q) = %q, want %q", in, got, want)
		}
	}
}
