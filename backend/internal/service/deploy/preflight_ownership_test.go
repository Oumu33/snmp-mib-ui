// preflight_ownership_test.go —— 预检端口占用归属豁免（真机 §24.4 F2 修复线 2026-11-21）
// 的回归锚点：计划内组件（含 depends_on 自动补入的依赖）自有单元端口在场=归属豁免不判冲突；
// 计划外进程占用照旧判冲突并点名占用方；豁免判据=进程/容器归属实据（ss -p pid ↔ systemctl
// MainPID 匹配、docker ps 发布端口匹配），禁端口号白名单；实据缺失不豁免（占用方不可见如实
// 判败——预检不冒充放行）。
package deploy

import (
	"context"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// ownershipChannel 按命令形态回 canned 实据（ss -ltnp/-lunp 回执 + systemctl show MainPID
// 批查回执 + docker ps 回执）；其余命令回落 fakeChannel 预检 canned 值。
type ownershipChannel struct {
	fakeChannel
	ssOut         string
	unitPIDOut    string // collectUnitMainPids 的 sh -c 回执（UNIT= 标记形态）
	dockerPSOut   string
	dockerPSFail  bool // docker ps 非零退出（daemon 不可用形态）
	commands      []string
	unitQuerySeen bool // 采集是否真发出（绿场零新增往返断言用）
}

func (c *ownershipChannel) Probe(ctx context.Context) error { return nil }

func (c *ownershipChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	c.commands = append(c.commands, cmd)
	switch {
	case strings.HasPrefix(cmd, `/bin/sh -c "ss -ltnp`):
		return &sshx.RunResult{ExitCode: 0, Stdout: c.ssOut}, nil
	case strings.HasPrefix(cmd, `/bin/sh -c "echo UNIT=`):
		c.unitQuerySeen = true
		return &sshx.RunResult{ExitCode: 0, Stdout: c.unitPIDOut}, nil
	case strings.HasPrefix(cmd, "/usr/bin/docker ps"):
		if c.dockerPSFail {
			return &sshx.RunResult{ExitCode: 1, Stderr: "Cannot connect to the Docker daemon"}, nil
		}
		return &sshx.RunResult{ExitCode: 0, Stdout: c.dockerPSOut}, nil
	}
	return c.fakeChannel.Run(ctx, cmd, opts)
}

// plannedPortUnit 测试计划面：vm 组件（端口 8428）+ app 组件（端口 9090）。
func plannedPortUnit() PreflightDeps {
	return PreflightDeps{
		PlannedPorts: []model.PortEntry{
			{Port: 8428, Protocol: "tcp"},
			{Port: 9090, Protocol: "tcp"},
		},
		PlannedUnits: []PlannedUnit{
			{Key: "victoria-metrics", Unit: "mibui-victoria-metrics.service", Channel: model.DeployModeSystemd},
			{Key: "app", Unit: "mibui-app.service", Channel: model.DeployModeSystemd},
		},
	}
}

// runOwnershipPreflight 跑一遍预检并抽出 port_conflict 回执。
func runOwnershipPreflight(t *testing.T, ch *ownershipChannel, deps PreflightDeps) (model.PreflightItem, bool) {
	t.Helper()
	items, ok := RunPreflight(context.Background(), ch, deps)
	var pc *model.PreflightItem
	for i := range items {
		if items[i].Check == "port_conflict" {
			pc = &items[i]
		}
	}
	if pc == nil {
		t.Fatalf("port_conflict 回执缺失: %+v", items)
	}
	return *pc, ok
}

// 场景一（F2 主形态）：依赖自动补入后其自有端口已在场——ss -p pid 与计划内单元 MainPID
// 匹配 → 归属豁免 pass，不判冲突；采集命令真实发出（实据面在链路上）。
func TestPreflightOwnUnitPortExempt(t *testing.T) {
	ch := &ownershipChannel{
		ssOut: "LISTEN 0 128 0.0.0.0:8428 0.0.0.0:* users:((\"victoria-metrics\",pid=243232,fd=6))\n" +
			"LISTEN 0 128 0.0.0.0:22 0.0.0.0:*\n",
		unitPIDOut: "UNIT=mibui-victoria-metrics.service\n243232\nUNIT=mibui-app.service\n0\n",
	}
	pc, ok := runOwnershipPreflight(t, ch, plannedPortUnit())
	if !ok {
		t.Fatalf("预检应整体通过（计划内自有端口在场=归属豁免）: %+v", pc)
	}
	if pc.Result != "pass" {
		t.Fatalf("port_conflict 应 pass（归属豁免）: %+v", pc)
	}
	for _, kw := range []string{"归属豁免", "victoria-metrics", "mibui-victoria-metrics.service", "8428"} {
		if !strings.Contains(pc.Detail, kw) {
			t.Fatalf("豁免注记应显形 %q: %s", kw, pc.Detail)
		}
	}
	if !ch.unitQuerySeen {
		t.Fatalf("归属实据采集未发出（豁免必须有 systemctl MainPID 实据在链路上）")
	}
}

// 场景二：计划外进程占用计划端口 → 照旧判冲突，并点名占用方（进程名+pid，非端口号白名单口径）。
func TestPreflightForeignOccupierStillFails(t *testing.T) {
	ch := &ownershipChannel{
		ssOut: "LISTEN 0 128 0.0.0.0:8428 0.0.0.0:* users:((\"nginx\",pid=999,fd=12))\n",
		unitPIDOut: "UNIT=mibui-victoria-metrics.service\n0\nUNIT=mibui-app.service\n0\n",
	}
	pc, ok := runOwnershipPreflight(t, ch, plannedPortUnit())
	if ok {
		t.Fatalf("计划外进程占用应判败: %+v", pc)
	}
	if pc.Result != "fail" {
		t.Fatalf("port_conflict 应 fail: %+v", pc)
	}
	for _, kw := range []string{"8428", "nginx(pid=999)", "已被占用"} {
		if !strings.Contains(pc.Detail, kw) {
			t.Fatalf("冲突描述应点名占用方 %q: %s", kw, pc.Detail)
		}
	}
	if strings.Contains(pc.Detail, "归属豁免") {
		t.Fatalf("计划外占用不得出现豁免注记: %s", pc.Detail)
	}
	if !ch.unitQuerySeen {
		t.Fatalf("归属实据采集应发出（判败也要显形实据缺失归因）")
	}
}

// 场景三（引擎装配面）：计划解析器把已运行依赖自动补进 ResolvedKeys（AutoAdded 形态），
// preflightDeps 把其端口与承载单元一并登记 → 预检对该依赖自有端口归属豁免（真机 §24.4 F2
// 实测必败形态的闭环）。
func TestPreflightAutoAddedDependencyExempt(t *testing.T) {
	plan := &model.OrderTargetPlan{
		OrderType:    model.OrderTypeInstall,
		ComponentKeys: []string{"vmagent"},
		ResolvedKeys: []string{"victoria-metrics", "vmagent"}, // 依赖自动补入排前
		AutoAdded:    []string{"victoria-metrics"},
		Components: map[string]model.Component{
			"victoria-metrics": {Key: "victoria-metrics", Ports: []model.PortEntry{{Port: 8428, Protocol: "tcp"}}},
			"vmagent":          {Key: "vmagent", Ports: []model.PortEntry{{Port: 8429, Protocol: "tcp"}}},
		},
	}
	e := &Engine{}
	deps := e.preflightDeps(plan)
	if len(deps.PlannedUnits) != 2 {
		t.Fatalf("自动补入依赖应登记承载单元（含 2 个端口承载组件）: %+v", deps.PlannedUnits)
	}
	if deps.PlannedUnits[0].Key != "victoria-metrics" || deps.PlannedUnits[0].Unit != "mibui-victoria-metrics.service" {
		t.Fatalf("依赖承载单元登记不符: %+v", deps.PlannedUnits[0])
	}
	ch := &ownershipChannel{
		ssOut: "LISTEN 0 128 0.0.0.0:8428 0.0.0.0:* users:((\"victoria-metrics\",pid=243232,fd=6))\n" +
			"LISTEN 0 128 0.0.0.0:8429 0.0.0.0:* users:((\"vmagent\",pid=500,fd=6))\n",
		unitPIDOut: "UNIT=mibui-victoria-metrics.service\n243232\nUNIT=mibui-vmagent.service\n500\n",
	}
	pc, ok := runOwnershipPreflight(t, ch, deps)
	if !ok {
		t.Fatalf("依赖自动补入场景应通过（真机 §24.4 F2 必败形态闭环）: %+v", pc)
	}
	if pc.Result != "pass" {
		t.Fatalf("port_conflict 应 pass: %+v", pc)
	}
	if !strings.Contains(pc.Detail, "victoria-metrics") || !strings.Contains(pc.Detail, "vmagent") {
		t.Fatalf("豁免注记应覆盖两个组件: %s", pc.Detail)
	}
}

// 归属实据缺失形态：端口在场但 pid 不可见（跨用户权限）且无 docker 实据 → 不豁免、冲突
// 如实显形「占用方不可见」（预检不冒充放行）。
func TestPreflightInvisibleOccupierNoExempt(t *testing.T) {
	ch := &ownershipChannel{
		ssOut:      "LISTEN 0 128 0.0.0.0:8428 0.0.0.0:*\n",
		unitPIDOut: "UNIT=mibui-victoria-metrics.service\n0\nUNIT=mibui-app.service\n0\n",
	}
	pc, ok := runOwnershipPreflight(t, ch, plannedPortUnit())
	if ok {
		t.Fatalf("无归属实据不应豁免: %+v", pc)
	}
	if !strings.Contains(pc.Detail, "占用方进程不可见") || !strings.Contains(pc.Detail, "8428") {
		t.Fatalf("应如实显形占用方不可见: %s", pc.Detail)
	}
}

// docker 通道组件：发布端口命中计划内容器 → 豁免；docker daemon 不可用=无实据 → 冲突维持。
func TestPreflightDockerPublishedPortExempt(t *testing.T) {
	deps := PreflightDeps{
		PlannedPorts: []model.PortEntry{{Port: 8428, Protocol: "tcp"}},
		PlannedUnits: []PlannedUnit{{Key: "victoria-metrics", Unit: "mibui-victoria-metrics", Channel: model.DeployModeDocker}},
	}
	ch := &ownershipChannel{
		ssOut:       "LISTEN 0 128 0.0.0.0:8428 0.0.0.0:*\n", // docker-proxy root 持有、pid 不可见
		dockerPSOut: "mibui-victoria-metrics|0.0.0.0:8428->8428/tcp, [::]:8428->8428/tcp\n",
	}
	pc, ok := runOwnershipPreflight(t, ch, deps)
	if !ok {
		t.Fatalf("计划内容器发布端口应豁免: %+v", pc)
	}
	if !strings.Contains(pc.Detail, "自有容器") || !strings.Contains(pc.Detail, "8428") {
		t.Fatalf("豁免注记应显形容器归属: %s", pc.Detail)
	}
	// daemon 不可用 → 无 docker 实据 → 冲突如实维持
	ch2 := &ownershipChannel{ssOut: ch.ssOut, dockerPSFail: true}
	pc2, ok2 := runOwnershipPreflight(t, ch2, deps)
	if ok2 || pc2.Result != "fail" {
		t.Fatalf("docker 实据缺失应判败维持: %+v", pc2)
	}
}

// docker 通道组件 + docker-proxy pid 可见（root 通道实测形态，订单 107）：ss -p 明示
// docker-proxy 持有发布端口——该进程即计划内自有容器的端口前端，同 docker ps 实据
// 双证豁免；此前 judge 把可见 docker-proxy 一律当外来占用、增量装 grafana 必败。
func TestPreflightDockerProxyVisibleExempt(t *testing.T) {
	deps := PreflightDeps{
		PlannedPorts: []model.PortEntry{{Port: 8428, Protocol: "tcp"}},
		PlannedUnits: []PlannedUnit{{Key: "victoria-metrics", Unit: "mibui-victoria-metrics", Channel: model.DeployModeDocker}},
	}
	ch := &ownershipChannel{
		ssOut:       "LISTEN 0 4096 0.0.0.0:8428 0.0.0.0:* users:((\"docker-proxy\",pid=1723478,fd=7))\nLISTEN 0 4096 [::]:8428 [::]:* users:((\"docker-proxy\",pid=1723486,fd=7))\n",
		dockerPSOut: "mibui-victoria-metrics|0.0.0.0:8428->8428/tcp, [::]:8428->8428/tcp\n",
	}
	pc, ok := runOwnershipPreflight(t, ch, deps)
	if !ok {
		t.Fatalf("自有容器 docker-proxy 可见应豁免: %+v", pc)
	}
	if !strings.Contains(pc.Detail, "自有容器") || !strings.Contains(pc.Detail, "8428") {
		t.Fatalf("豁免注记应显形容器归属: %s", pc.Detail)
	}
}

// 绿场零新增往返：无任何计划端口在场 → 不发归属采集命令（既有口径零回归护栏）。
func TestPreflightNoTakenPortSkipsOwnershipProbe(t *testing.T) {
	ch := &ownershipChannel{ssOut: "LISTEN 0 128 0.0.0.0:22 0.0.0.0:*\n"}
	pc, ok := runOwnershipPreflight(t, ch, plannedPortUnit())
	if !ok {
		t.Fatalf("绿场应通过: %+v", pc)
	}
	if ch.unitQuerySeen {
		t.Fatalf("无占用时不应发归属实据采集命令（绿场零新增往返）")
	}
	if !strings.Contains(pc.Detail, "无占用冲突") {
		t.Fatalf("既有无占用口径维持: %s", pc.Detail)
	}
}

// 既有豁免优先级：ExpectedOccupied（升级/卸载单+检查点续装）先于归属豁免判定，行为零回归。
func TestPreflightExpectedOccupiedPrecedence(t *testing.T) {
	deps := plannedPortUnit()
	deps.ExpectedOccupied = map[int]string{8428: "检查点续装：本单启动的服务仍在场"}
	ch := &ownershipChannel{
		ssOut:      "LISTEN 0 128 0.0.0.0:8428 0.0.0.0:*\n",
		unitPIDOut: "UNIT=mibui-victoria-metrics.service\n0\nUNIT=mibui-app.service\n0\n",
	}
	pc, ok := runOwnershipPreflight(t, ch, deps)
	if !ok {
		t.Fatalf("预期占用口径应维持通过: %+v", pc)
	}
	if !strings.Contains(pc.Detail, "预期占用") || strings.Contains(pc.Detail, "归属豁免") {
		t.Fatalf("ExpectedOccupied 优先级应维持（既有注记形态）: %s", pc.Detail)
	}
}

// SO_REUSEPORT 多进程同端口：一个自有 pid + 一个外来 pid → 冲突优先（豁免不冒充）。
func TestPreflightMixedOwnersConflict(t *testing.T) {
	ch := &ownershipChannel{
		ssOut: "LISTEN 0 128 0.0.0.0:8428 0.0.0.0:* users:((\"victoria-metrics\",pid=243232,fd=6),(\"nginx\",pid=999,fd=7))\n",
		unitPIDOut: "UNIT=mibui-victoria-metrics.service\n243232\nUNIT=mibui-app.service\n0\n",
	}
	pc, ok := runOwnershipPreflight(t, ch, plannedPortUnit())
	if ok || pc.Result != "fail" {
		t.Fatalf("混合归属应冲突优先: %+v", pc)
	}
	if !strings.Contains(pc.Detail, "nginx(pid=999)") {
		t.Fatalf("应点名外来占用方: %s", pc.Detail)
	}
}

// ---- 解析与判定锚点（纯函数） ----

func TestParseSSListen(t *testing.T) {
	out := "State Recv-Q Send-Q Local Address:Port Peer Address:Port Process\n" +
		"LISTEN 0 128 0.0.0.0:8428 0.0.0.0:* users:((\"victoria-metrics\",pid=243232,fd=6))\n" +
		"LISTEN 0 128 [::]:8428 [::]:* users:((\"victoria-metrics\",pid=243232,fd=7))\n" +
		"LISTEN 0 128 0.0.0.0:22 0.0.0.0:*\n" +
		"LISTEN 0 128 127.0.0.1:9116 0.0.0.0:* users:((\"root-owned\",pid=1,fd=3))\n" +
		"UNCONN 0 0 0.0.0.0:514 0.0.0.0:* users:((\"syslog-ng\",pid=77,fd=9))\n"
	m := parseSSListen(out)
	if _, ok := m[8428]; !ok {
		t.Fatalf("8428 应在场")
	}
	if len(m[8428]) != 2 {
		t.Fatalf("双栈两 socket 的归属应合并: %+v", m[8428])
	}
	if m[8428][0].Name != "victoria-metrics" || m[8428][0].PID != 243232 {
		t.Fatalf("归属解析不符: %+v", m[8428][0])
	}
	if _, ok := m[22]; !ok {
		t.Fatalf("22 应在场（pid 不可见=键在、owner 空）")
	}
	if len(m[22]) != 0 {
		t.Fatalf("pid 不可见时 owner 应为空: %+v", m[22])
	}
	if len(m[514]) != 1 || m[514][0].Name != "syslog-ng" {
		t.Fatalf("UNCONN（UDP）形态应解析: %+v", m[514])
	}
}

func TestParseUnitMainPids(t *testing.T) {
	unitToKey := map[string]string{
		"mibui-victoria-metrics.service": "victoria-metrics",
		"mibui-app.service":              "app",
	}
	out := "UNIT=mibui-victoria-metrics.service\n243232\nUNIT=mibui-app.service\n0\n"
	pids := parseUnitMainPids(out, unitToKey)
	if len(pids) != 1 || pids[243232] != "victoria-metrics" {
		t.Fatalf("缺席单元（MainPID=0）不进归属集: %+v", pids)
	}
	// 单元不存在（新装目标机常态）：systemctl show --value 输出 0 → 无豁免
	out2 := "UNIT=mibui-nosuch.service\n0\nUNIT=mibui-app.service\n500\n"
	pids2 := parseUnitMainPids(out2, map[string]string{"mibui-nosuch.service": "nosuch", "mibui-app.service": "app"})
	if len(pids2) != 1 || pids2[500] != "app" {
		t.Fatalf("缺席单元无豁免: %+v", pids2)
	}
}

func TestParseDockerPorts(t *testing.T) {
	out := "mibui-victoria-metrics|0.0.0.0:8428->8428/tcp, [::]:8428->8428/tcp\n" +
		"mibui-stranger|0.0.0.0:9090->9090/tcp\n" +
		"mibui-hostnet|\n"
	ports := parseDockerPorts(out, map[string]string{"mibui-victoria-metrics": "victoria-metrics", "mibui-hostnet": "hostnet"})
	if len(ports) != 1 || ports[8428] != "victoria-metrics" {
		t.Fatalf("计划内容器发布端口应收录、计划外/host 网络形态不收: %+v", ports)
	}
}

func TestJudgePlannedPort(t *testing.T) {
	pe := model.PortEntry{Port: 8428, Protocol: "tcp"}
	own := newPortOwnership()
	own.unitPids[243232] = "victoria-metrics"
	own.unitNames["victoria-metrics"] = "mibui-victoria-metrics.service"
	// 自有 pid → 豁免
	conflict, exempt := judgePlannedPort(pe, []socketOwner{{PID: 243232, Name: "victoria-metrics"}}, own)
	if conflict != "" || exempt == "" {
		t.Fatalf("自有 pid 应豁免: conflict=%q exempt=%q", conflict, exempt)
	}
	// 外来 pid → 冲突点名
	conflict, exempt = judgePlannedPort(pe, []socketOwner{{PID: 999, Name: "nginx"}}, own)
	if conflict == "" || exempt != "" || !strings.Contains(conflict, "nginx(pid=999)") {
		t.Fatalf("外来 pid 应冲突点名: %q / %q", conflict, exempt)
	}
	// pid 不可见 → 冲突如实显形
	conflict, _ = judgePlannedPort(pe, nil, own)
	if !strings.Contains(conflict, "占用方进程不可见") {
		t.Fatalf("pid 不可见应如实判败: %q", conflict)
	}
	// docker 自有承载 + docker-proxy 可见（root 通道实测形态，订单 107）：端口已由
	// docker ps 实据归属计划内组件自有容器 → docker-proxy 持有者即容器端口前端，豁免。
	ownD := newPortOwnership()
	ownD.dockerPorts[8428] = "victoria-metrics"
	conflict, exempt = judgePlannedPort(pe, []socketOwner{{PID: 1723478, Name: "docker-proxy"}, {PID: 1723486, Name: "docker-proxy"}}, ownD)
	if conflict != "" || exempt == "" || !strings.Contains(exempt, "自有容器") {
		t.Fatalf("自有容器 docker-proxy 可见应豁免: conflict=%q exempt=%q", conflict, exempt)
	}
	// docker-proxy 可见但端口未归属计划内容器（他人容器）→ 冲突点名维持。
	conflict, exempt = judgePlannedPort(pe, []socketOwner{{PID: 1723478, Name: "docker-proxy"}}, own)
	if conflict == "" || exempt != "" || !strings.Contains(conflict, "docker-proxy(pid=1723478)") {
		t.Fatalf("他人容器 docker-proxy 应冲突点名: %q / %q", conflict, exempt)
	}
	// 自有容器端口 + 同口另有具名外来进程 → 冲突点名维持（不因 docker 归属整体放行）。
	conflict, exempt = judgePlannedPort(pe, []socketOwner{{PID: 1723478, Name: "docker-proxy"}, {PID: 999, Name: "nginx"}}, ownD)
	if conflict == "" || exempt != "" || !strings.Contains(conflict, "nginx(pid=999)") {
		t.Fatalf("混杂外来进程应冲突点名: %q / %q", conflict, exempt)
	}
}

// 集成形态（引擎装配 + scripted 断言）：记录实际发出的命令，核对归属采集命令形态
//（echo UNIT= 标记 + systemctl show --value；docker ps --format）。
func TestPreflightOwnershipCommandShape(t *testing.T) {
	ch := &ownershipChannel{
		ssOut:      "LISTEN 0 128 0.0.0.0:8428 0.0.0.0:* users:((\"victoria-metrics\",pid=243232,fd=6))\n",
		unitPIDOut: "UNIT=mibui-victoria-metrics.service\n243232\nUNIT=mibui-app.service\n0\n",
	}
	if _, ok := runOwnershipPreflight(t, ch, plannedPortUnit()); !ok {
		t.Fatalf("预检应通过")
	}
	var ssCmd, unitCmd string
	for _, cmd := range ch.commands {
		if strings.HasPrefix(cmd, `/bin/sh -c "ss -ltnp`) {
			ssCmd = cmd
		}
		if strings.HasPrefix(cmd, `/bin/sh -c "echo UNIT=`) {
			unitCmd = cmd
		}
	}
	if ssCmd == "" || !strings.Contains(ssCmd, "ss -ltnp") || !strings.Contains(ssCmd, "ss -lunp") {
		t.Fatalf("ss 采集命令形态（-p 归属位）不符: %q", ssCmd)
	}
	wantUnit := `/bin/sh -c "echo UNIT=mibui-victoria-metrics.service; /usr/bin/systemctl show mibui-victoria-metrics.service -p MainPID --value; echo UNIT=mibui-app.service; /usr/bin/systemctl show mibui-app.service -p MainPID --value"`
	if unitCmd != wantUnit {
		t.Fatalf("单元 MainPID 批查命令形态不符:\n got %q\nwant %q", unitCmd, wantUnit)
	}
}
