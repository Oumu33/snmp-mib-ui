// hostfacts_test.go —— 主机盘点解析钉死口径（task-hostdocker DK-3 agent 通道）：
// docker 版本/compose 版本解析、缺席口径、os-release 双键回落。
package collect

import "testing"

func TestParseDockerVersionOut(t *testing.T) {
	cases := map[string]string{
		"Docker version 27.3.1, build 1220dc3": "27.3.1",
		"Docker version 29.1.3":                "29.1.3",
	}
	for in, want := range cases {
		if got := parseDockerVersionOut(in); got != want {
			t.Fatalf("parse %q: got %q want %q", in, got, want)
		}
	}
	if got := parseDockerVersionOut("command not found"); got != "" {
		t.Fatalf("缺席输出应空: %q", got)
	}
}

func TestParseComposeVersionOut(t *testing.T) {
	if got := parseComposeVersionOut("Docker Compose version v2.39.0"); got != "v2.39.0" {
		t.Fatalf("compose v 前缀: %q", got)
	}
	if got := parseComposeVersionOut("Docker Compose version 2.39.0"); got != "2.39.0" {
		t.Fatalf("compose 无前缀: %q", got)
	}
	if got := parseComposeVersionOut("garbage"); got != "" {
		t.Fatalf("垃圾输出应空: %q", got)
	}
}

func TestOsReleaseNameFallback(t *testing.T) {
	// 文件缺席如实双 nil（不编造）
	name, ver := osReleaseName()
	_ = name
	_ = ver
	// 仅断言函数可调用且不 panic；具体值依赖宿主环境（/etc/os-release 存在性）
}

func TestCollectHostFactsSmoke(t *testing.T) {
	// 冒烟：真实宿主上盘点不 panic、state 三态词表内、资源字段或空或正
	f := CollectHostFacts()
	if f.Docker == nil {
		t.Fatal("docker 对象必返（缺席也是对象）")
	}
	switch f.Docker.State {
	case "installed", "absent", "unknown":
	default:
		t.Fatalf("state 超词表: %q", f.Docker.State)
	}
	if f.Sys != nil {
		if f.Sys.CPUCores != nil && *f.Sys.CPUCores <= 0 {
			t.Fatalf("cpu_cores 禁 0: %d", *f.Sys.CPUCores)
		}
		if f.Sys.MemMB != nil && *f.Sys.MemMB <= 0 {
			t.Fatalf("mem_mb 禁 0: %d", *f.Sys.MemMB)
		}
	}
}
