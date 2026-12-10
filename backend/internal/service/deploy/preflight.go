// preflight.go —— 部署预检（SPEC 10.2.2 逐项，全部经 HostChannel 远端实测，禁平台侧猜测）：
//
//	① 主机可达与通道就绪 ② host key 指纹（通道建立路径强制，未登记即 fail）
//	③ 磁盘水位（80% 告警线 / 90% 红线停 + 预留 ≥ 计划估算）④ 端口占用（含已知冲突对）
//	⑤ 时钟偏差（≤5s 经验值告警 / >60s 停）⑥ 容器运行时就绪。
//
// 任一项 fail → 该台标预检失败，不进入执行（10.2.1 第 3 步：单台停、不拖垮整单）。
package deploy

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// 预检阈值（SPEC 10.2.2/10.8 数字写死）。
const (
	DiskWarnPercent = 80 // 告警线（进事件/巡检）
	DiskFailPercent = 90 // 红线（停新部署）
	ClockWarnSec    = 5  // 经验值
	ClockFailSec    = 60 // 停该台
	ReserveFloorMB  = 64 // 无数据目录证据组件的保守预留估算（经验值，标注待回填）
	HostStartGapSec = 1  // 主机间错峰梯度（10.2.4，执行器统一调度）
)

// hostStartGap 错峰梯度取值（var 仅为单测压测可归零；生产恒 HostStartGapSec）。
var hostStartGap = time.Duration(HostStartGapSec) * time.Second

// PreflightDeps 预检输入（计划侧聚合）。
type PreflightDeps struct {
	// 计划内各组件登记端口（conflict 检测输入）
	PlannedPorts []model.PortEntry
	// 本批组件间同机同端口冲突对（已知冲突对见 DESIGN §10：alloy×tempo OTLP 4317/4318；
	// alloy×syslog-ng 514 tcp+udp）——计划内多组件同端口互斥在 PortCheck 内并查
	ArtifactBytes int64 // 产物大小（磁盘预留估算输入）
	DataDirs      []string
	// ExpectedOccupied 预期占用端口（生命周期线 2026-11-01 返工书 4；承接 §8 #4 观察项的
	// upgrade 端口豁免归属）：升级/卸载单的目标组件旧版在计划端口上在场=预期态，占用判
	// pass 带注记（若实为第三方进程占用，起停步骤会如实判败——预检不冒充放行有理）。
	// nil/空=既有 install 口径逐位零回归。
	ExpectedOccupied map[int]string
	// RequireRuntime 计划含 docker 通道组件时置位（混合部署线）：⑥ runtime_ready 判定
	// 从「缺席放行（systemd 不依赖容器运行时）」切到「缺席即 fail（docker 通道跑不起来）」；
	// 纯 systemd 计划保持 false——既有口径逐位零回归。
	RequireRuntime bool
	// PlannedUnits 计划内（含自动补入依赖）组件的通道承载单元——④ 端口占用的归属豁免实据面
	//（真机 §24.4 F2 修复线 2026-11-21）：解析器把已运行依赖自动补进计划后，预检曾把该组件
	// 自有监听端口判为冲突，增量安装单必败。豁免判据=进程/容器归属实据（ss -p pid ↔
	// systemctl MainPID 匹配；docker ps 发布端口匹配），禁按端口号白名单；实据缺失（pid
	// 不可见/单元缺席/docker 不可用）不豁免，冲突如实点名维持。nil=既有口径逐位零回归。
	PlannedUnits []PlannedUnit
}

// PlannedUnit 计划内组件的通道承载单元（systemd=mibui-<key>.service 单元；docker=mibui-<key>
// 容器）。Unit 同时用作归属采集命令的探查对象（单元名/容器名与引擎 start_stop、实例回写同源）。
type PlannedUnit struct {
	Key     string
	Unit    string
	Channel string // systemd|docker（ChannelFor 口径）
}

// KnownPortConflicts 已知冲突对（端口→同机互斥组名；DESIGN §10 复审新增对随行）。
var KnownPortConflicts = map[int]string{
	4317: "alloy-otlp|tempo-otlp", // OTLP gRPC 只许一处占用
	4318: "alloy-otlp|tempo-otlp", // OTLP HTTP
	514:  "alloy|syslog-ng",       // syslog 接收口 tcp+udp 同机互斥
}

// RunPreflight 逐台预检；返回逐项回执（pass/warn/fail）与总判定。
func RunPreflight(ctx context.Context, ch sshx.Channel, deps PreflightDeps) ([]model.PreflightItem, bool) {
	items := []model.PreflightItem{}
	ok := true
	fail := func(check, detail string) {
		items = append(items, model.PreflightItem{Check: check, Result: "fail", Detail: detail})
		ok = false
	}
	warn := func(check, detail string) {
		items = append(items, model.PreflightItem{Check: check, Result: "warn", Detail: detail})
	}
	pass := func(check, detail string) {
		items = append(items, model.PreflightItem{Check: check, Result: "pass", Detail: detail})
	}

	// ① 通道就绪 + ② 指纹（Get/Probe 路径强制比对；未登记指纹在 Get 即拒）
	if err := ch.Probe(ctx); err != nil {
		kind := sshx.KindOf(err)
		if kind == sshx.ErrKindFingerprint {
			fail("host_key_fingerprint", err.Error())
			fail("channel_ready", "指纹闸未过，通道未建立")
		} else {
			fail("channel_ready", fmt.Sprintf("通道就绪检查失败[%s]: %v", kind, err))
		}
		return items, false // 通道不通：后续检查无从执行，如实短路
	}
	pass("channel_ready", "SSH 通道建立且鉴权通过（会话回显自证）")
	pass("host_key_fingerprint", "host key 指纹与登记一致（连接建立路径强制比对，无放行路径）")

	// ③ 磁盘水位（df -Pm 部署根）
	needMB := int(deps.ArtifactBytes/1024/1024)*2 + ReserveFloorMB // 产物×2 + 保守数据预留（经验值）
	r, err := ch.Run(ctx, "/bin/df -Pm /opt", sshx.RunOpts{})
	if err != nil || r.ExitCode != 0 {
		fail("disk_space", "df 执行失败: "+errText(err, r))
	} else {
		usePct, availMB, perr := parseDF(r.Stdout)
		if perr != nil {
			fail("disk_space", "df 输出解析失败: "+perr.Error())
		} else {
			switch {
			case usePct >= DiskFailPercent:
				fail("disk_space", fmt.Sprintf("数据盘使用率 %d%% ≥ %d%% 红线（10.8 停新部署，先处置水位）", usePct, DiskFailPercent))
			case availMB < needMB:
				fail("disk_space", fmt.Sprintf("预留不足：可用 %dMB < 计划估算 %dMB（产物×2+%dMB 保守值）", availMB, needMB, ReserveFloorMB))
			case usePct >= DiskWarnPercent:
				warn("disk_space", fmt.Sprintf("数据盘使用率 %d%% ≥ %d%% 告警线（可继续，进事件）", usePct, DiskWarnPercent))
			default:
				pass("disk_space", fmt.Sprintf("使用率 %d%%，可用 %dMB ≥ 估算 %dMB", usePct, availMB, needMB))
			}
		}
	}

	// ④ 端口占用（ss 经远端缺省 PATH 解析——iproute2 的 ss 在发行版间落位不一；
	// 实测 Ubuntu 24.04 在 /usr/bin/ss 而非 /usr/sbin。-p 附带进程归属：pid 可见性与部署
	// 账户权限相关（同用户进程可见、跨用户只见端口不见 pid），归属判定只认实得 pid 实据。
	r, err = ch.Run(ctx, `/bin/sh -c "ss -ltnp; ss -lunp"`, sshx.RunOpts{})
	if err != nil || r.ExitCode != 0 {
		// ss 不在 PATH 时回退 netstat 形态（Ubuntu 皆备 ss；此处如实报失败不猜）
		fail("port_conflict", "ss 执行失败: "+errText(err, r))
	} else {
		listening := parseSSListen(r.Stdout)
		// 归属实据采集（F2 修复线）：只在确有计划端口在场时才采集——绿场（无任何占用）零新增
		// 往返，既有「无占用冲突」口径逐位零回归；采集失败/单元缺席落空集=豁免无从成立，
		// 冲突如实维持（不冒充归属）。
		var own *portOwnership
		takenPlanned := false
		for _, pe := range deps.PlannedPorts {
			if _, taken := listening[pe.Port]; taken {
				takenPlanned = true
				break
			}
		}
		if takenPlanned && len(deps.PlannedUnits) > 0 {
			own = collectPortOwnership(ctx, ch, deps.PlannedUnits)
		} else {
			own = newPortOwnership()
		}
		var conflicts []string
		var expected []string
		var exempt []string
		for _, pe := range deps.PlannedPorts {
			owners, taken := listening[pe.Port]
			if !taken {
				continue
			}
			if reason, ok := deps.ExpectedOccupied[pe.Port]; ok {
				expected = append(expected, fmt.Sprintf("端口 %d/%s（%s）", pe.Port, pe.Protocol, reason))
				continue
			}
			conflict, note := judgePlannedPort(pe, owners, own)
			if conflict != "" {
				conflicts = append(conflicts, conflict)
			} else if note != "" {
				exempt = append(exempt, note)
			}
		}
		// 已知冲突对在计划输入侧由 steps 构建保证（同批两互斥组件不同时进一台的计划，
		// 建单闸在 plan 层；此处对登记互斥端口给提示级检查）
		for _, pe := range deps.PlannedPorts {
			if grp, known := KnownPortConflicts[pe.Port]; known {
				warn("port_conflict", fmt.Sprintf("端口 %d 属已知互斥对（%s）——同批计划内已按建单闸互斥", pe.Port, grp))
				break
			}
		}
		if len(conflicts) > 0 {
			fail("port_conflict", strings.Join(conflicts, "；"))
		} else if len(expected) > 0 || len(exempt) > 0 {
			detail := ""
			if len(expected) > 0 {
				detail += "预期占用（占用来源=计划内组件自有态：升级/卸载单旧版在场 "+
					"service_stop 后释放、或检查点续装本单已启服务仍在场；若实为第三方进程占用，"+
					"起停/健康检查步骤将如实判败——预检不冒充无占用）：" + strings.Join(expected, "；")
			}
			if len(exempt) > 0 {
				if detail != "" {
					detail += "；"
				}
				detail += "归属豁免（占用来源=计划内组件自有承载，实据=进程/容器归属匹配，非端口号白名单）：" + strings.Join(exempt, "；")
			}
			pass("port_conflict", detail)
		} else if len(items) == 0 || items[len(items)-1].Check != "port_conflict" {
			pass("port_conflict", fmt.Sprintf("计划端口 %d 个无占用冲突", len(deps.PlannedPorts)))
		}
	}

	// ⑤ 时钟偏差（date +%s%3N 对平台时刻）
	r, err = ch.Run(ctx, "/bin/date +%s%3N", sshx.RunOpts{Timeout: 5 * time.Second})
	if err != nil || r.ExitCode != 0 {
		fail("clock_skew", "date 执行失败: "+errText(err, r))
	} else {
		remoteMs, perr := strconv.ParseInt(strings.TrimSpace(r.Stdout), 10, 64)
		if perr != nil {
			fail("clock_skew", "date 输出解析失败: "+perr.Error())
		} else {
			skew := remoteMs - time.Now().UnixMilli()
			if skew < 0 {
				skew = -skew
			}
			switch {
			case skew > ClockFailSec*1000:
				fail("clock_skew", fmt.Sprintf("时钟偏差 %dms > %ds（时间戳污染毒化判定，先修时钟再部署）", skew, ClockFailSec))
			case skew > ClockWarnSec*1000:
				warn("clock_skew", fmt.Sprintf("时钟偏差 %dms > %ds 告警线（可继续，记事件）", skew, ClockWarnSec))
			default:
				pass("clock_skew", fmt.Sprintf("偏差 %dms ≤ %ds", skew, ClockWarnSec))
			}
		}
	}

	// ⑥ 容器运行时就绪（docker version；版本号如实记录，支持矩阵一期空集不冒充已核）。
	// 模式感知（混合部署线）：计划含 docker 通道组件时缺席即 fail（docker 通道跑不起来）；
	// 纯 systemd 计划维持「缺席放行」既有口径（systemd 链不依赖容器运行时——零回归）。
	r, err = ch.Run(ctx, "/usr/bin/docker version --format '{{.Server.Version}}'", sshx.RunOpts{})
	passed, detail := runtimeReadyVerdict(r, err, deps.RequireRuntime)
	if passed {
		pass("runtime_ready", detail)
	} else {
		fail("runtime_ready", detail)
	}
	return items, ok
}

// runtimeReadyVerdict 容器运行时探测判定（测试锚点）。
// 真机校验实测发现即修（TASK 2026-10-30 主线）：docker 命令缺席（exit 127）不再判败——
// 引擎执行面为 local_file 产物投递 + sudo 白名单 systemctl（全程不依赖容器运行时，grep 全包仅本预检引用 docker），
// 缺席如实注记；命令在而 daemon 不可用/其他失败仍判败（T7 口径维持，不许把 daemon 故障洗成缺席）。
// 混合部署线（2026-11-01）：requireRuntime=true（计划含 docker 通道组件）时缺席不再放行——
// docker 通道必须依赖容器运行时，缺席如实判 fail 并显形原因。
func runtimeReadyVerdict(r *sshx.RunResult, err error, requireRuntime bool) (passed bool, detail string) {
	if err == nil && r.ExitCode == 0 {
		return true, "容器运行时可用（server " + strings.TrimSpace(r.Stdout) + "；支持矩阵待核，不进判定链）"
	}
	if r != nil && r.ExitCode == 127 {
		if requireRuntime {
			return false, "docker 模式部署要求容器运行时，主机 docker 命令缺席（exit 127）——docker 通道无法执行，先装 docker 或改用 systemd 模式"
		}
		return true, "容器运行时缺席（docker 命令不存在；本单产物形态 local_file+systemd 执行不依赖容器运行时；支持矩阵空集如实注记，不冒充已核）"
	}
	return false, "容器运行时不可用: " + errText(err, r)
}

var dfLine = regexp.MustCompile(`\s(\d+)%\s+/`)

// parseDF 解析 df -Pm 目标挂载行（use% 与 avail MB）。
func parseDF(out string) (int, int, error) {
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "/") {
			continue
		}
		m := dfLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		use, err1 := strconv.Atoi(m[1])
		fields := strings.Fields(line)
		// df -Pm: Filesystem 1024-blocks Used Available Capacity Mounted
		if len(fields) < 5 || err1 != nil {
			continue
		}
		avail, err2 := strconv.Atoi(fields[3])
		if err2 != nil {
			continue
		}
		return use, avail, nil
	}
	return 0, 0, fmt.Errorf("无挂载行")
}

// parseSSPorts 解析 ss -ltn/-lun 输出的监听端口集合。
func parseSSPorts(out string) map[int]struct{} {
	ports := map[int]struct{}{}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || (fields[0] != "LISTEN" && fields[0] != "UNCONN") {
			continue
		}
		local := fields[3] // 如 0.0.0.0:22 或 [::]:22 或 127.0.0.1:9116
		if i := strings.LastIndex(local, ":"); i >= 0 {
			if p, err := strconv.Atoi(local[i+1:]); err == nil {
				ports[p] = struct{}{}
			}
		}
	}
	return ports
}

// socketOwner 监听 socket 的进程归属（ss -p 输出解析；部署账户权限外的进程 pid 不可见——
// 只记实得 pid，禁猜）。
type socketOwner struct {
	PID  int
	Name string
}

// ssEntryRE users:(("name",pid=123,fd=6)) 逐条目配对（同 socket 多进程/SO_REUSEPORT 多条目）。
var ssEntryRE = regexp.MustCompile(`\(\s*"([^"]*)"\s*,pid=(\d+)`)

// parseSSListen 解析 ss -ltnp/-lunp 输出：端口 → 在场 socket 的进程归属列表。端口在场但
// pid 不可见（跨用户权限）=键存在、owner 空——判定侧如实按「占用方不可见」处理，不豁免。
func parseSSListen(out string) map[int][]socketOwner {
	listening := map[int][]socketOwner{}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || (fields[0] != "LISTEN" && fields[0] != "UNCONN") {
			continue
		}
		local := fields[3]
		if i := strings.LastIndex(local, ":"); i >= 0 {
			if p, err := strconv.Atoi(local[i+1:]); err == nil && p > 0 {
				owners := listening[p]
				if ui := strings.Index(line, "users:("); ui >= 0 {
					for _, m := range ssEntryRE.FindAllStringSubmatch(line[ui:], -1) {
						pid, perr := strconv.Atoi(m[2])
						if perr != nil || pid <= 0 {
							continue // 只认实得 pid 实据（禁猜）
						}
						owners = append(owners, socketOwner{PID: pid, Name: m[1]})
					}
				}
				listening[p] = owners // 键存在=端口在场（owner 可空=pid 不可见）
			}
		}
	}
	return listening
}

// portOwnership 计划内自有承载的归属实据（预检④现场采集；F2 修复线核心——豁免只认实据，
// 非端口号白名单）：systemd 单元 MainPID 集 + docker 容器发布端口集。
type portOwnership struct {
	unitPids    map[int]string    // pid → 组件键（systemctl show -p MainPID 匹配）
	unitNames   map[string]string // 组件键 → systemd 单元名（豁免注记显形用）
	dockerPorts map[int]string    // 发布端口 → 组件键（docker ps 发布端口匹配）
}

func newPortOwnership() *portOwnership {
	return &portOwnership{
		unitPids: map[int]string{}, unitNames: map[string]string{}, dockerPorts: map[int]string{},
	}
}

// collectPortOwnership 归属实据采集（预检④现场）：systemd 单元一条 sh -c 批查 MainPID
//（echo 标记定界、缺席单元=0 无豁免）；docker 容器一条 docker ps 采集发布端口（命令缺席/
// daemon 不可用=无 docker 实据，冲突如实维持）。调用前提=确有计划端口在场（绿场零新增往返）。
func collectPortOwnership(ctx context.Context, ch sshx.Channel, units []PlannedUnit) *portOwnership {
	own := newPortOwnership()
	var sysUnits, dockerUnits []PlannedUnit
	for _, u := range units {
		if u.Channel == model.DeployModeDocker {
			dockerUnits = append(dockerUnits, u)
		} else {
			sysUnits = append(sysUnits, u)
		}
	}
	if len(sysUnits) > 0 {
		own.unitPids = collectUnitMainPids(ctx, ch, sysUnits)
		for _, u := range sysUnits {
			own.unitNames[u.Key] = u.Unit // 组件键 → 单元名（豁免注记显形用）
		}
	}
	if len(dockerUnits) > 0 {
		own.dockerPorts = collectDockerPublishedPorts(ctx, ch, dockerUnits)
	}
	return own
}

// collectUnitMainPids 一条 sh -c 批查计划内 systemd 单元 MainPID（echo UNIT= 标记定界；
// 缺席单元 systemctl show --value 输出 0=无豁免）。回执解析只认标记后整行数字；采集失败
// 落空集（豁免无从成立，冲突如实维持）。
func collectUnitMainPids(ctx context.Context, ch sshx.Channel, units []PlannedUnit) map[int]string {
	unitToKey := map[string]string{}
	var parts []string
	for _, u := range units {
		unitToKey[u.Unit] = u.Key
		parts = append(parts, fmt.Sprintf("echo UNIT=%s; /usr/bin/systemctl show %s -p MainPID --value", u.Unit, u.Unit))
	}
	cmd := `/bin/sh -c "` + strings.Join(parts, "; ") + `"`
	r, err := ch.Run(ctx, cmd, sshx.RunOpts{Timeout: 15 * time.Second})
	if err != nil || r == nil {
		return map[int]string{}
	}
	return parseUnitMainPids(r.Stdout, unitToKey)
}

// parseUnitMainPids 解析 collectUnitMainPids 回执（UNIT= 标记 + MainPID 值行；测试锚点）。
func parseUnitMainPids(out string, unitToKey map[string]string) map[int]string {
	pids := map[int]string{}
	pending := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "UNIT=") {
			pending = strings.TrimPrefix(line, "UNIT=")
			continue
		}
		if pending == "" {
			continue
		}
		if pid, err := strconv.Atoi(line); err == nil && pid > 0 {
			if key, ok := unitToKey[pending]; ok {
				pids[pid] = key
			}
		}
		pending = "" // 每个标记只认紧跟的一个值行
	}
	return pids
}

// collectDockerPublishedPorts 一条 docker ps 采集计划内容器发布端口（host 侧端口 → 组件键）。
// docker 命令缺席/daemon 不可用落空集=无 docker 实据（host 网络模式容器无发布端口段，
// 同样无实据——冲突如实维持，不猜容器内端口映射）。
func collectDockerPublishedPorts(ctx context.Context, ch sshx.Channel, units []PlannedUnit) map[int]string {
	nameToKey := map[string]string{}
	for _, u := range units {
		nameToKey[u.Unit] = u.Key
	}
	r, err := ch.Run(ctx, `/usr/bin/docker ps --format '{{.Names}}|{{.Ports}}'`, sshx.RunOpts{Timeout: 15 * time.Second})
	if err != nil || r == nil || r.ExitCode != 0 {
		return map[int]string{}
	}
	return parseDockerPorts(r.Stdout, nameToKey)
}

// parseDockerPorts 解析 docker ps --format '{{.Names}}|{{.Ports}}' 回执（测试锚点）：
// 发布段形态 0.0.0.0:8428->8428/tcp（取 -> 前 host 侧端口；host 网络模式无发布段不记）。
func parseDockerPorts(out string, nameToKey map[string]string) map[int]string {
	ports := map[int]string{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "|", 2)
		if len(parts) != 2 {
			continue
		}
		key, ok := nameToKey[parts[0]]
		if !ok {
			continue // 非计划内容器不进归属集
		}
		for _, seg := range strings.Split(parts[1], ", ") {
			a := strings.Index(seg, "->")
			if a <= 0 {
				continue
			}
			if ci := strings.LastIndex(seg[:a], ":"); ci >= 0 {
				if p, err := strconv.Atoi(seg[:a][ci+1:]); err == nil && p > 0 {
					ports[p] = key
				}
			}
		}
	}
	return ports
}

// judgePlannedPort 单个计划端口的占用判定（F2 归属豁免核心，测试锚点）。返回恰一非空：
// conflict=判败描述（点名占用方或如实显形 pid 不可见）；exempt=归属豁免注记。
// 口径：可见 pid 全部命中计划内 systemd 单元 MainPID（或端口命中计划内容器发布端口）→
// 豁免；端口已归属计划内容器时，其 docker-proxy 持有者视为该容器自有承载（不算可见
// 外来 pid）；任一可见 pid 非自有归属 → 冲突点名；pid 全不可见且无 docker 实据 → 冲突
// （归属豁免无从成立，不冒充放行）。
func judgePlannedPort(pe model.PortEntry, owners []socketOwner, own *portOwnership) (conflict, exempt string) {
	if own == nil {
		own = newPortOwnership()
	}
	var foreign []string
	var ownKeys []string
	seen := map[string]bool{}
	for _, o := range owners {
		if key, ok := own.unitPids[o.PID]; ok && o.PID > 0 {
			if !seen[key] {
				seen[key] = true
				ownKeys = append(ownKeys, key)
			}
			continue
		}
		// docker 自有承载的 ss 形态：发布端口在 ss -p 下的持有者恒为 docker-proxy 进程
		// （root 通道 pid 可见时即此形态，订单 107 实测）——端口已由 docker ps 实据归属
		// 计划内组件自有容器时，docker-proxy 即该容器的端口前端、不是外来占用；
		// 端口未归属计划内容器时 docker-proxy 仍是外来占用（他人容器），照常点名。
		if _, ownPort := own.dockerPorts[pe.Port]; ownPort && o.Name == "docker-proxy" {
			continue
		}
		desc := "占用方进程不可见（部署账户权限内无 pid 实据）"
		if o.PID > 0 {
			if o.Name != "" {
				desc = o.Name + "(pid=" + strconv.Itoa(o.PID) + ")"
			} else {
				desc = "pid=" + strconv.Itoa(o.PID)
			}
		}
		foreign = append(foreign, desc)
	}
	if key, ok := own.dockerPorts[pe.Port]; ok && !seen[key] {
		seen[key] = true
		ownKeys = append(ownKeys, key)
	}
	if len(foreign) > 0 {
		return fmt.Sprintf("端口 %d/%s 已被占用（占用方=%s——非计划内组件自有承载）",
			pe.Port, pe.Protocol, strings.Join(foreign, "、")), ""
	}
	if len(ownKeys) > 0 {
		var ev []string
		for _, k := range ownKeys {
			if u, ok := own.unitNames[k]; ok {
				ev = append(ev, fmt.Sprintf("组件 %s 自有单元 %s（systemctl MainPID ↔ ss -p pid 匹配）", k, u))
			} else {
				ev = append(ev, fmt.Sprintf("组件 %s 自有容器（docker ps 发布端口匹配）", k))
			}
		}
		return "", fmt.Sprintf("端口 %d/%s 由计划内组件自有承载持有（%s）——增量安装依赖自动补入场景的预期占用，不判冲突",
			pe.Port, pe.Protocol, strings.Join(ev, "；"))
	}
	return fmt.Sprintf("端口 %d/%s 已被占用（占用方进程不可见——部署账户权限内无 pid 实据，归属豁免无从成立）", pe.Port, pe.Protocol), ""
}

func errText(err error, r *sshx.RunResult) string {
	if err != nil {
		return err.Error()
	}
	if r != nil && r.Stderr != "" {
		return "exit=" + strconv.Itoa(r.ExitCode) + " " + firstLineOf(r.Stderr)
	}
	return fmt.Sprintf("exit=%d", r.ExitCode)
}

func firstLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
