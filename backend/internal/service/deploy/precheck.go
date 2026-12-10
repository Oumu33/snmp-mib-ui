// precheck.go —— 件6 部署前预检（2026-11-25，建单前执行；与执行期 preflight.go 分工）：
//
// 执行期预检（RunPreflight，runHost 内逐台）在订单已建、开跑之后才发现问题，只能把该台判失败；
// 本文件在建单之前跑一遍，不过即拦单（API 422 precheck_failed），逐项给人话原因。四项：
//
//	① port      端口：登记表（注册表端口 vs 同主机已部署实例端口、计划内组件互撞）+ 目标机实听
//	            （经 SSH `ss -ltnp; ss -lunp`）。实听拿不到（通道未装配/连不上/命令失败）=未知。
//	② disk      磁盘：部署根目录所在分区（目录未建则取最近的已存在上级）可用空间 vs 产物×2+最低余量，
//	            使用率 ≥90% 判失败（执行期红线同值）、≥80% 警告。拿不到=未知。
//	③ docker    Docker：docker 方式的组件要求主机 docker_state=installed；absent 拦截；
//	            unknown 拦截并提示先检测（沿用既有 DK-4 建单闸口径，见 dockerStateGate）。
//	④ duplicate 同名组件：同主机已有该组件实例（非卸载态）→ 拦截并提示走升级/先退役再装。
//
// 未知取舍（用户定版）：未知项给警告不拦单（执行期预检还会再实测一次）；确定冲突/不足才拦。
// Docker 未检测是例外（既有建单闸本就拦，保持一致）。
// 适用范围：install 四项全查；upgrade / 整单回滚只查磁盘（端口沿用自身、实例必在场）；
// uninstall 只对 docker 方式实例查 Docker（compose down 需要 Docker 在）。
package deploy

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// 预检结果状态与检查项（API 出参词表）。
const (
	PrecheckStatusPass    = "pass"
	PrecheckStatusWarn    = "warn"
	PrecheckStatusFail    = "fail"
	PrecheckStatusUnknown = "unknown"

	PrecheckItemPort      = "port"
	PrecheckItemDisk      = "disk"
	PrecheckItemDocker    = "docker"
	PrecheckItemDuplicate = "duplicate"

	// PrecheckMinFreeMB 部署根分区最低余量（产物落位之外留给数据/日志的保底空间，经验值）。
	PrecheckMinFreeMB = 512
	// precheckHostTimeout 单台目标机实测（ss/df）总超时。
	precheckHostTimeout = 20 * time.Second
	// PrecheckPolicy 未知项口径（随报告出参，README 第 12 节同文）。
	PrecheckPolicy = "未知项（通道未装配、连不上目标机、命令执行失败）只给警告不拦单，开跑时执行期预检还会再实测一次；" +
		"确定冲突或空间不足才拦单。Docker 未检测例外：沿用既有建单闸口径拦单，先检测再建单。"
)

// OrderPrecheckItem 单项结果。Blocking=true 的项令整单不放行（fail 恒拦；Docker 未检测也拦）。
type OrderPrecheckItem struct {
	Item         string `json:"item"`
	Status       string `json:"status"`
	Reason       string `json:"reason"`
	HostID       int64  `json:"host_id"`
	HostName     string `json:"host_name"`
	ComponentKey string `json:"component_key,omitempty"`
	Source       string `json:"source,omitempty"` // registry=登记表 live=目标机实测 db=平台库
	Blocking     bool   `json:"blocking"`
}

// OrderPrecheckReport 整单预检报告。
type OrderPrecheckReport struct {
	OrderType   string              `json:"order_type"`
	OK          bool                `json:"ok"`
	Items       []OrderPrecheckItem `json:"items"`
	Counts      map[string]int      `json:"counts"`
	FailReasons []string            `json:"fail_reasons"`
	Policy      string              `json:"policy"`
	CheckedAt   int64               `json:"checked_at"`
}

// PrecheckChannelOpener 预检用目标机通道（nil=未装配，实测项落未知）。
type PrecheckChannelOpener func(ctx context.Context, h model.Host) (sshx.Channel, func(), error)

// OrderPrecheckInput 预检输入（各建单入口按自己的计划解析结果组装）。
type OrderPrecheckInput struct {
	OrderType     string                     // install|upgrade|uninstall|rollback
	Requested     []string                   // 用户所选组件（install 同名检查只拦这些；自动补入依赖只警告）
	Keys          []string                   // 计划组件（install=含自动补入依赖的拓扑序）
	Components    map[string]model.Component // 注册表行
	Hosts         []model.Host
	ModeFor       func(key string) string // 组件部署方式（nil=全 systemd）
	ArtifactBytes int64                   // 本单产物合计字节（磁盘估算）
}

// OrderPrecheck 引擎装配的预检入口（通道=单测注入的 chanOpen 或生产 SSH 通道）。
func (e *Engine) OrderPrecheck(ctx context.Context, in OrderPrecheckInput) (*OrderPrecheckReport, error) {
	return RunOrderPrecheck(ctx, e.db, e.precheckOpener(), e.cfg.DeployRoot, in)
}

// precheckOpener 引擎通道适配：单测 chanOpen 优先；连接池未装配=nil（实测项未知，不发起网络）。
func (e *Engine) precheckOpener() PrecheckChannelOpener {
	if e.chanOpen != nil {
		return func(ctx context.Context, h model.Host) (sshx.Channel, func(), error) {
			return e.chanOpen(ctx, &model.HostRun{HostID: h.ID, HostName: h.Name, MgmtIP: h.MgmtIP})
		}
	}
	if e.pool == nil {
		return nil
	}
	return func(ctx context.Context, h model.Host) (sshx.Channel, func(), error) {
		return e.channelForHost(ctx, &model.HostRun{HostID: h.ID, HostName: h.Name, MgmtIP: h.MgmtIP})
	}
}

type precheckPort struct {
	port  int
	proto string // tcp|udp（http 等一律按 tcp）
}

func (p precheckPort) String() string { return fmt.Sprintf("%d/%s", p.port, p.proto) }

func precheckPortsOf(comp model.Component) []precheckPort {
	out := []precheckPort{}
	seen := map[precheckPort]bool{}
	for _, pe := range comp.Ports {
		if pe.Port <= 0 {
			continue
		}
		pp := precheckPort{port: pe.Port, proto: "tcp"}
		if strings.EqualFold(pe.Protocol, "udp") {
			pp.proto = "udp"
		}
		if !seen[pp] {
			seen[pp] = true
			out = append(out, pp)
		}
	}
	return out
}

// RunOrderPrecheck 建单前预检（四项；逐台逐项出结果）。db 读失败返回 error（调用方 500，不冒充通过）。
func RunOrderPrecheck(ctx context.Context, db *repo.DB, open PrecheckChannelOpener, deployRoot string, in OrderPrecheckInput) (*OrderPrecheckReport, error) {
	if deployRoot == "" {
		deployRoot = "/opt/mibui-testbed"
	}
	rep := &OrderPrecheckReport{OrderType: in.OrderType, Items: []OrderPrecheckItem{}, Counts: map[string]int{},
		FailReasons: []string{}, Policy: PrecheckPolicy, CheckedAt: time.Now().UTC().UnixMilli()}
	modeOf := func(key string) string {
		if in.ModeFor != nil && in.ModeFor(key) == model.DeployModeDocker {
			return model.DeployModeDocker
		}
		return model.DeployModeSystemd
	}
	requested := map[string]bool{}
	for _, k := range in.Requested {
		requested[k] = true
	}
	compCache := map[string]*model.Component{}
	compOf := func(key string) (*model.Component, error) {
		if c, ok := in.Components[key]; ok {
			cc := c
			return &cc, nil
		}
		if c, ok := compCache[key]; ok {
			return c, nil
		}
		c, err := db.GetComponentByKey(key)
		if err != nil {
			return nil, err
		}
		compCache[key] = c
		return c, nil
	}
	for _, h := range in.Hosts {
		add := func(it OrderPrecheckItem) {
			it.HostID, it.HostName = h.ID, h.Name
			if it.Status == PrecheckStatusFail {
				it.Blocking = true
			}
			rep.Items = append(rep.Items, it)
		}
		insts, err := db.InstancesForHost(h.ID)
		if err != nil {
			return nil, err
		}
		live := map[string]model.ComponentInstance{}
		for _, inst := range insts {
			if inst.Status != model.InstanceUndeployed {
				live[inst.ComponentKey] = inst
			}
		}
		needDisk := false
		var livePorts map[precheckPort]string // 需要实听核对的端口 → 组件键
		dockerKeys := []string{}
		switch in.OrderType {
		case model.OrderTypeInstall:
			needDisk = true
			// ④ 同名组件
			for _, key := range in.Keys {
				inst, present := live[key]
				if !present {
					if requested[key] {
						add(OrderPrecheckItem{Item: PrecheckItemDuplicate, Status: PrecheckStatusPass, ComponentKey: key, Source: "db",
							Reason: "该主机上还没有这个组件"})
					}
					continue
				}
				ver := inst.ExpectedVersion
				if ver == "" {
					ver = "版本未登记"
				}
				if requested[key] {
					add(OrderPrecheckItem{Item: PrecheckItemDuplicate, Status: PrecheckStatusFail, ComponentKey: key, Source: "db",
						Reason: fmt.Sprintf("该主机上已部署 %s（实例 #%d，状态 %s，%s）——要换版本请走升级，要重装请先退役再装", key, inst.ID, inst.Status, ver)})
				} else {
					add(OrderPrecheckItem{Item: PrecheckItemDuplicate, Status: PrecheckStatusWarn, ComponentKey: key, Source: "db",
						Reason: fmt.Sprintf("依赖组件 %s 已在该主机部署（实例 #%d），本单会按计划重跑它的安装步骤；它自己占用的端口不算冲突", key, inst.ID)})
				}
			}
			// ① 端口（登记表）：已在场实例的组件端口归它自己，不查；其余与同机已部署实例/计划内互撞比对
			owner := map[precheckPort]string{} // 同机已部署实例（非本单在场组件）的登记端口 → 组件键
			for key := range live {
				c, err := compOf(key)
				if err != nil {
					return nil, err
				}
				if c == nil {
					continue
				}
				for _, pp := range precheckPortsOf(*c) {
					if _, dup := owner[pp]; !dup {
						owner[pp] = key
					}
				}
			}
			planned := map[precheckPort]string{}
			livePorts = map[precheckPort]string{}
			for _, key := range in.Keys {
				if _, present := live[key]; present {
					continue
				}
				comp, ok := in.Components[key]
				if !ok {
					continue
				}
				pps := precheckPortsOf(comp)
				if len(pps) == 0 {
					continue
				}
				var bad []string
				for _, pp := range pps {
					if other, hit := owner[pp]; hit && other != key {
						inst := live[other]
						bad = append(bad, fmt.Sprintf("端口 %s 已登记给本机已部署的 %s（实例 #%d）", pp, other, inst.ID))
						continue
					}
					if other, hit := planned[pp]; hit && other != key {
						bad = append(bad, fmt.Sprintf("端口 %s 与本单的 %s 相同，同一台机器只能有一个占用", pp, other))
						continue
					}
					planned[pp] = key
					livePorts[pp] = key
				}
				if len(bad) > 0 {
					add(OrderPrecheckItem{Item: PrecheckItemPort, Status: PrecheckStatusFail, ComponentKey: key, Source: "registry",
						Reason: strings.Join(bad, "；")})
				} else {
					strs := make([]string, 0, len(pps))
					for _, pp := range pps {
						strs = append(strs, pp.String())
					}
					add(OrderPrecheckItem{Item: PrecheckItemPort, Status: PrecheckStatusPass, ComponentKey: key, Source: "registry",
						Reason: "登记表无冲突（" + strings.Join(strs, "、") + "）"})
				}
			}
			for _, key := range in.Keys {
				if modeOf(key) == model.DeployModeDocker {
					dockerKeys = append(dockerKeys, key)
				}
			}
		case model.OrderTypeUpgrade, model.OrderTypeRollback:
			needDisk = true
		case model.OrderTypeUninstall:
			for _, key := range in.Keys {
				if modeOf(key) == model.DeployModeDocker {
					dockerKeys = append(dockerKeys, key)
				}
			}
		}
		// ③ Docker（平台库登记的 docker_state）
		if len(dockerKeys) > 0 {
			ks := strings.Join(dockerKeys, "、")
			switch h.DockerState {
			case model.DockerStateInstalled:
				ver := ""
				if h.DockerVersion != nil && *h.DockerVersion != "" {
					ver = "（" + *h.DockerVersion + "）"
				}
				add(OrderPrecheckItem{Item: PrecheckItemDocker, Status: PrecheckStatusPass, ComponentKey: ks, Source: "db",
					Reason: "主机已安装 Docker" + ver})
			case model.DockerStateAbsent:
				add(OrderPrecheckItem{Item: PrecheckItemDocker, Status: PrecheckStatusFail, ComponentKey: ks, Source: "db",
					Reason: "主机没有安装 Docker，" + ks + " 用 docker 方式跑不起来——先在主机页安装 Docker，或改用 systemd 方式"})
			default:
				it := OrderPrecheckItem{Item: PrecheckItemDocker, Status: PrecheckStatusUnknown, ComponentKey: ks, Source: "db",
					Reason: "主机 Docker 状态未检测——先在主机详情页点「检测 Docker」再建单"}
				if in.OrderType == model.OrderTypeInstall {
					it.Blocking = true // 沿用 DK-4 建单闸：未检测不许选 docker 方式
				} else {
					it.Reason = "主机 Docker 状态未检测——卸载执行时会实测，Docker 不可用则该台停在预检"
				}
				add(it)
			}
		}
		if !needDisk && len(livePorts) == 0 {
			continue
		}
		// 目标机实测（① 实听 + ② 磁盘）
		unknownAll := func(reason string) {
			if len(livePorts) > 0 {
				add(OrderPrecheckItem{Item: PrecheckItemPort, Status: PrecheckStatusUnknown, Source: "live",
					Reason: reason + "——目标机端口实听结果未知（只按登记表判断，开跑时执行期预检会再查）"})
			}
			if needDisk {
				add(OrderPrecheckItem{Item: PrecheckItemDisk, Status: PrecheckStatusUnknown, Source: "live",
					Reason: reason + "——磁盘空间未知（开跑时执行期预检会再查）"})
			}
		}
		if open == nil {
			unknownAll("平台到目标机的 SSH 通道未装配")
			continue
		}
		hctx, cancel := context.WithTimeout(ctx, precheckHostTimeout)
		ch, closeCh, err := open(hctx, h)
		if err != nil {
			cancel()
			unknownAll("连不上目标机（" + firstLineOf(err.Error()) + "）")
			continue
		}
		if len(livePorts) > 0 {
			add(precheckLivePorts(hctx, ch, livePorts))
		}
		if needDisk {
			add(precheckDisk(hctx, ch, deployRoot, in.ArtifactBytes, len(dockerKeys) > 0))
		}
		if closeCh != nil {
			closeCh()
		}
		cancel()
	}
	for _, it := range rep.Items {
		rep.Counts[it.Status]++
		if it.Blocking {
			who := it.HostName
			if it.ComponentKey != "" {
				who += " / " + it.ComponentKey
			}
			rep.FailReasons = append(rep.FailReasons, who+"："+it.Reason)
		}
	}
	rep.OK = len(rep.FailReasons) == 0
	return rep, nil
}

// precheckLivePorts 目标机实听（ss -ltnp/-lunp；与执行期预检同命令同解析）。
func precheckLivePorts(ctx context.Context, ch sshx.Channel, ports map[precheckPort]string) OrderPrecheckItem {
	r, err := ch.Run(ctx, `/bin/sh -c "ss -ltnp; ss -lunp"`, sshx.RunOpts{Timeout: 15 * time.Second})
	if r == nil || r.ExitCode != 0 {
		return OrderPrecheckItem{Item: PrecheckItemPort, Status: PrecheckStatusUnknown, Source: "live",
			Reason: "目标机 ss 执行失败（" + precheckErrText(err, r) + "）——端口实听结果未知（只按登记表判断）"}
	}
	listening := parseSSListen(r.Stdout)
	keys := make([]precheckPort, 0, len(ports))
	for pp := range ports {
		keys = append(keys, pp)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].port != keys[j].port {
			return keys[i].port < keys[j].port
		}
		return keys[i].proto < keys[j].proto
	})
	var bad []string
	for _, pp := range keys {
		owners, taken := listening[pp.port]
		if !taken {
			continue
		}
		who := "占用进程看不到（部署账户权限内无 pid）"
		if len(owners) > 0 {
			names := []string{}
			for _, o := range owners {
				n := "pid=" + strconv.Itoa(o.PID)
				if o.Name != "" {
					n = o.Name + "(pid=" + strconv.Itoa(o.PID) + ")"
				}
				names = append(names, n)
			}
			who = "被 " + strings.Join(names, "、") + " 占用"
		}
		bad = append(bad, fmt.Sprintf("端口 %d 已在监听，%s——%s 装上去会起不来", pp.port, who, ports[pp]))
	}
	if len(bad) > 0 {
		return OrderPrecheckItem{Item: PrecheckItemPort, Status: PrecheckStatusFail, Source: "live", Reason: strings.Join(bad, "；")}
	}
	return OrderPrecheckItem{Item: PrecheckItemPort, Status: PrecheckStatusPass, Source: "live",
		Reason: fmt.Sprintf("目标机实测：计划的 %d 个端口都没人监听", len(ports))}
}

// precheckErrText 命令失败原因（r/err 任一可空；不 panic）。
func precheckErrText(err error, r *sshx.RunResult) string {
	if err != nil {
		return firstLineOf(err.Error())
	}
	if r == nil {
		return "无回执"
	}
	if r.Stderr != "" {
		return "exit=" + strconv.Itoa(r.ExitCode) + " " + firstLineOf(r.Stderr)
	}
	return "exit=" + strconv.Itoa(r.ExitCode)
}

// precheckDiskCmd 部署根目录所在分区（目录未建时向上取最近的已存在目录）。
func precheckDiskCmd(deployRoot string) string {
	return `/bin/sh -c 'p=` + deployRoot + `; while [ ! -e "$p" ]; do p=$(dirname "$p"); done; /bin/df -Pm "$p"'`
}

// parseDFMount 解析 df -Pm 输出最后一个数据行：使用率%、可用 MB、挂载点（文件系统名不限 / 开头）。
func parseDFMount(out string) (usePct, availMB int, mount string, err error) {
	found := false
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || !strings.HasSuffix(f[4], "%") {
			continue
		}
		u, e1 := strconv.Atoi(strings.TrimSuffix(f[4], "%"))
		a, e2 := strconv.Atoi(f[3])
		if e1 != nil || e2 != nil {
			continue
		}
		usePct, availMB, mount, found = u, a, strings.Join(f[5:], " "), true
	}
	if !found {
		return 0, 0, "", fmt.Errorf("df 输出无数据行")
	}
	return usePct, availMB, mount, nil
}

// precheckDisk 磁盘：可用 ≥ 产物×2（传输临时件+落位）+ 最低余量；使用率红线/告警线同执行期预检。
func precheckDisk(ctx context.Context, ch sshx.Channel, deployRoot string, artifactBytes int64, hasDocker bool) OrderPrecheckItem {
	const mb = 1024 * 1024
	artMB := int((artifactBytes + mb - 1) / mb)
	need := artMB*2 + PrecheckMinFreeMB
	basis := fmt.Sprintf("产物 %dMB×2 + 最低余量 %dMB = 需 %dMB", artMB, PrecheckMinFreeMB, need)
	if hasDocker {
		basis += "（docker 镜像大小平台不掌握，未计入）"
	}
	r, err := ch.Run(ctx, precheckDiskCmd(deployRoot), sshx.RunOpts{Timeout: 10 * time.Second})
	if r == nil || r.ExitCode != 0 {
		return OrderPrecheckItem{Item: PrecheckItemDisk, Status: PrecheckStatusUnknown, Source: "live",
			Reason: "目标机 df 执行失败（" + precheckErrText(err, r) + "）——磁盘空间未知"}
	}
	use, avail, mount, perr := parseDFMount(r.Stdout)
	if perr != nil {
		return OrderPrecheckItem{Item: PrecheckItemDisk, Status: PrecheckStatusUnknown, Source: "live",
			Reason: "目标机 df 输出看不懂（" + perr.Error() + "）——磁盘空间未知"}
	}
	where := fmt.Sprintf("部署根目录 %s 所在分区（挂载点 %s）", deployRoot, mount)
	switch {
	case use >= DiskFailPercent:
		return OrderPrecheckItem{Item: PrecheckItemDisk, Status: PrecheckStatusFail, Source: "live",
			Reason: fmt.Sprintf("%s已用 %d%%，到了 %d%% 红线——先清理磁盘再部署", where, use, DiskFailPercent)}
	case avail < need:
		return OrderPrecheckItem{Item: PrecheckItemDisk, Status: PrecheckStatusFail, Source: "live",
			Reason: fmt.Sprintf("%s只剩 %dMB，不够：%s", where, avail, basis)}
	case use >= DiskWarnPercent:
		return OrderPrecheckItem{Item: PrecheckItemDisk, Status: PrecheckStatusWarn, Source: "live",
			Reason: fmt.Sprintf("%s已用 %d%%（超过 %d%% 告警线），剩 %dMB 够本单用（%s）", where, use, DiskWarnPercent, avail, basis)}
	}
	return OrderPrecheckItem{Item: PrecheckItemDisk, Status: PrecheckStatusPass, Source: "live",
		Reason: fmt.Sprintf("%s剩 %dMB，够用（%s）", where, avail, basis)}
}
