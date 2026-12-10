package main

// server systemd 单元契约测试（线U25续 subtask③，2026-11-07）。
// 对象=内部台账（未做清单 TASK.md:74／11-04 #18 交付模板）。
// 目的=把守护单元关键字段纳入 go test 防误改；「% 全文零字符」断言防 unit 说明符转义坑
// （内部验证 §1.2-08 实抓 bug 家族：% 字符在 unit 值行须 %% 转义，本模板刻意不用任何说明符）。

import (
	"os"
	"strings"
	"testing"
)

const unitRelPath = "../../../内部台账"

func loadUnitContract(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(unitRelPath)
	if err != nil {
		t.Fatalf("读交付单元模板失败（CWD 应=backend/cmd/server，相对路径退三级到仓根）: %v", err)
	}
	if len(b) == 0 {
		t.Fatal("交付单元模板为空")
	}
	return string(b)
}

// mustContainLine 断言存在以 prefix 开头的非注释行（值行），返回该行。
func mustContainLine(t *testing.T, content, prefix string) string {
	t.Helper()
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, prefix) {
			return trimmed
		}
	}
	t.Fatalf("交付单元缺少必需字段行: %s", prefix)
	return ""
}

func TestServerUnitContract(t *testing.T) {
	c := loadUnitContract(t)

	// §A 专用账户（11-04 修复方向①）
	mustContainLine(t, c, "User=mibui-server")
	mustContainLine(t, c, "Group=mibui-server")

	// §B 运行约定（CWD 相对路径族，fix-baseline §4-D1）
	mustContainLine(t, c, "WorkingDirectory=/opt/mibui-server")
	if line := mustContainLine(t, c, "ExecStart="); !strings.Contains(line, "bin/mibui-server -config configs/server.yaml") {
		t.Fatalf("ExecStart 形态不符（须 bin/mibui-server -config configs/server.yaml）: %s", line)
	}
	mustContainLine(t, c, "Environment=GIN_MODE=release")

	// §C 失败重启语义（11-04 修复方向②）
	mustContainLine(t, c, "Restart=on-failure")
	mustContainLine(t, c, "RestartSec=5")
	mustContainLine(t, c, "StartLimitIntervalSec=60")
	mustContainLine(t, c, "StartLimitBurst=5")

	// §D 数据属主对齐（11-04 修复方向③：四目录 0750 ＋ master.key 0600 校正行）
	for _, d := range []string{"data", "data/backups", "data/deploy-artifacts", "data/mibs"} {
		if line := mustContainLine(t, c, "ExecStartPre=+/usr/bin/install -d -o mibui-server -g mibui-server -m 0750 /opt/mibui-server/"+d); line == "" {
			t.Fatalf("缺属主对齐行: %s", d)
		}
	}
	mk := mustContainLine(t, c, "ExecStartPre=+/bin/sh -c")
	if !(strings.Contains(mk, "chown mibui-server:mibui-server") && strings.Contains(mk, "chmod 0600") && strings.Contains(mk, "if [ -f")) {
		t.Fatalf("master.key 校正行形态不符（chown+chmod 0600+if -f 保护）: %s", mk)
	}

	// §E 前置检查拒启（三道 test）
	mustContainLine(t, c, "ExecStartPre=/usr/bin/test -x /opt/mibui-server/bin/mibui-server")
	mustContainLine(t, c, "ExecStartPre=/usr/bin/test -f /opt/mibui-server/configs/server.yaml")
	mustContainLine(t, c, "ExecStartPre=/usr/bin/test -f /opt/mibui-server/seed/components.yaml")

	// §F 加固与写面收敛
	mustContainLine(t, c, "NoNewPrivileges=true")
	mustContainLine(t, c, "ProtectSystem=strict")
	mustContainLine(t, c, "ReadWritePaths=/opt/mibui-server/data")
	mustContainLine(t, c, "ProtectHome=true")
	mustContainLine(t, c, "PrivateTmp=true")

	// §G 安装面
	mustContainLine(t, c, "WantedBy=multi-user.target")

	// §H 说明符转义防线：全文（含注释）零 % 字符——模板刻意不用任何 unit 说明符；
	// 未来若需 %，值行必须写成 %%（systemd 转义），届时同步改本断言并留登记。
	if i := strings.IndexByte(c, '%'); i >= 0 {
		lineNo := strings.Count(c[:i], "\n") + 1
		t.Fatalf("交付单元含 %% 字符（unit 说明符转义风险，见 README §6/核验件 08 件 bug 家族），行 %d", lineNo)
	}
}
