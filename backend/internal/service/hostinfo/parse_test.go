// parse_test.go —— 检测脚本输出解析钉死口径（task-hostdocker DK-1/DK-3）：
// 三态判定（installed/absent/unknown）、compose 版本解析、系统信息段、缺段如实空、
// unknown 禁冒充 absent（解析异常一律 unknown）。
package hostinfo

import "testing"

func detectOutInstalled() string {
	return `###OS
Ubuntu 24.04.1 LTS
###OSVER
24.04
###KERNEL
6.8.0-49-generic
###ARCH
x86_64
###CPU
8
###MEM
15942
###DISK
78
###DOCKER
Docker version 27.3.1, build 1220dc3
RC=0
###COMPOSE
Docker Compose version v2.39.0
RC=0
`
}

func detectOutAbsent() string {
	return `###OS
Rocky Linux 9.5 (Blue Onyx)
###OSVER
9.5
###KERNEL
5.14.0-503.el9.x86_64
###ARCH
x86_64
###CPU
4
###MEM
3920
###DISK
40
###DOCKER
/bin/sh: line 1: docker: command not found
RC=127
###COMPOSE
/bin/sh: line 1: docker: command not found
RC=127
`
}

func TestParseDetectInstalled(t *testing.T) {
	o := ParseDetectOutput(detectOutInstalled())
	if o.OSName != "Ubuntu 24.04.1 LTS" || o.OSVersion != "24.04" || o.Kernel != "6.8.0-49-generic" || o.Arch != "x86_64" {
		t.Fatalf("系统信息段解析错: %+v", o)
	}
	if o.CPUCores == nil || *o.CPUCores != 8 || o.MemMB == nil || *o.MemMB != 15942 || o.DiskGB == nil || *o.DiskGB != 78 {
		t.Fatalf("资源段解析错: cores=%v mem=%v disk=%v", o.CPUCores, o.MemMB, o.DiskGB)
	}
	if o.DockerState != "installed" || o.DockerVersion != "27.3.1" {
		t.Fatalf("docker 三态错: state=%s version=%q", o.DockerState, o.DockerVersion)
	}
	if o.ComposeVersion != "v2.39.0" {
		t.Fatalf("compose 版本错: %q", o.ComposeVersion)
	}
}

func TestParseDetectAbsent(t *testing.T) {
	o := ParseDetectOutput(detectOutAbsent())
	if o.DockerState != "absent" {
		t.Fatalf("127 应判 absent，实得 %s", o.DockerState)
	}
	if o.DockerVersion != "" || o.ComposeVersion != "" {
		t.Fatalf("absent 时版本字段必须空: %q / %q", o.DockerVersion, o.ComposeVersion)
	}
	if o.OSName == "" || o.Arch == "" {
		t.Fatalf("absent 不影响系统信息段: %+v", o)
	}
}

func TestParseDetectUnknownNotAbsent(t *testing.T) {
	// docker 段非零退出（非 127）与段缺失都必须落 unknown（禁渲染成「无 Docker」）
	cases := map[string]string{
		"非零退出": `###DOCKER
some garbage
RC=1
`,
		"段缺失": `###OS
Ubuntu
`,
		"无退出码行": `###DOCKER
Docker version 27.3.1, build x
`,
	}
	for name, out := range cases {
		o := ParseDetectOutput(out)
		if o.DockerState != "unknown" {
			t.Fatalf("%s: 应判 unknown，实得 %s", name, o.DockerState)
		}
	}
}

func TestParseDetectEmptyScriptOutput(t *testing.T) {
	// 全空输出（通道截断等）→ 一律 unknown，不 panic
	o := ParseDetectOutput("")
	if o.DockerState != "unknown" || o.OSName != "" {
		t.Fatalf("空输出应全 unknown/空: %+v", o)
	}
}

func TestParseStandaloneVerifiers(t *testing.T) {
	if v, ok := ParseDockerVersionOutput("Docker version 27.5.1, build abc\n"); !ok || v != "27.5.1" {
		t.Fatalf("docker 版本回验解析错: %q %v", v, ok)
	}
	if _, ok := ParseDockerVersionOutput("bash: docker: command not found"); ok {
		t.Fatal("缺席输出不应解析出版本")
	}
	if v, ok := ParseComposeVersionOutput("Docker Compose version v2.39.1\n"); !ok || v != "v2.39.1" {
		t.Fatalf("compose 版本回验解析错: %q %v", v, ok)
	}
	if v, ok := ParseComposeVersionOutput("Docker Compose version 2.39.1\n"); !ok || v != "2.39.1" {
		t.Fatalf("compose 无 v 前缀解析错: %q %v", v, ok)
	}
}
