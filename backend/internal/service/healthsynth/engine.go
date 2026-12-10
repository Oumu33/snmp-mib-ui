// Package healthsynth —— 四源健康合成引擎（SPEC 7.1/7.2、DESIGN §5 落地实现）。
//
// 口径（全按 SPEC 第七章定版，逐条落点）：
//   - 源一部署记录 / 源二平台探活 → 组件节点；源三 up/scrape 数据面 → 组件+设备节点；
//     源四设备数据新鲜度 → 设备节点。节点颜色取适用源中最差一源。
//   - 任何适用源无数据该源记「未知」，禁默认绿；未知在合成序中压过 warn（不涂绿铁律）。
//   - 阈值一律周期制：连续 ≥3 周期异常判红、1–2 周期判黄；周期=该对象自己的采集间隔。
//   - VictoriaMetrics 不可达时数据面相关源整体「不可判定」，全图置灰标「健康数据不可用」。
//   - Agent 本地通道（probe_local）由 Agent 承载，未接入时源二退 probe_ext 单通道（注记显形），
//     禁代拟 agent_local 观测行。
//   - 状态一律由本引擎按周期批量计算落 health_observations，前端/图查询只读最近一次结果。
//
// 本包不判定边状态（边态归 edge_metric_bindings primary 口径，WP-08 取数口点亮后接线）。
package healthsynth

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// 源键名（与 SPEC 7.1 四源、既有下钻出参键一致）。
const (
	SrcDeployRecord = "deploy_record"
	SrcProbeExt     = "probe_ext"
	SrcProbeLocal   = "probe_local"
	SrcDataPlane    = "data_plane"
	SrcFreshness    = "freshness"
)

// srcOut 单源结论（health_observations.sources JSON 的行）。
type srcOut struct {
	State      string `json:"state"`      // ok|warn|down|unknown
	Applicable bool   `json:"applicable"` // 不适用源不参与最差源合成
	At         *int64 `json:"at"`         // 该源观测时刻（unix ms；null=无观测）
	Note       string `json:"note"`       // 结论注记（含证据口径）
	Detail     any    `json:"detail,omitempty"`
}

type basisOut struct {
	WorstSource string `json:"worst_source,omitempty"`
	Summary     string `json:"summary"`
	VMReachable bool   `json:"vm_reachable"`
	VMEndpoint  string `json:"vm_endpoint,omitempty"`
	GreyAll     bool   `json:"grey_all,omitempty"`
	Thresholds  struct {
		DownCycles int `json:"down_cycles"`
		WarnCycles int `json:"warn_cycles"`
	} `json:"thresholds"`
	Notes []string `json:"notes,omitempty"`
}

// NodeResult 单节点合成结果（报告用）。
type NodeResult struct {
	NodeID   int64  `json:"node_id"`
	Kind     string `json:"kind"`
	RefID    string `json:"ref_id"`
	Label    string `json:"label"`
	State    string `json:"state"`
	WorstSrc string `json:"worst_source,omitempty"`
}

// probeObs 源二平台侧原始观测（component_status_observations 落库载体；DESIGN §7.2 两路分开落表）。
type probeObs struct {
	HostID     int64
	InstanceID int64
	State      string
	AtMs       int64
}

// RunReport 一轮合成运行报告（API 出参）。
type RunReport struct {
	ComputedAt  int64          `json:"computed_at"`
	VMReachable bool           `json:"vm_reachable"`
	VMEndpoint  string         `json:"vm_endpoint,omitempty"`
	VMNote      string         `json:"vm_note,omitempty"`
	GreyAll     bool           `json:"grey_all"`
	Nodes       []NodeResult   `json:"nodes"`
	Counts      map[string]int `json:"counts"`
	Note        string         `json:"note,omitempty"`
}

// Engine 合成引擎。Prober 可注入（单测 fake）；Now 可注入（钉时刻）；Route 为测试床路由映射（默认空=直连）。
type Engine struct {
	DB     *repo.DB
	Prober Prober
	Route  RouteMap

	DownCycles      int // 缺省 3（health_policies.global 可覆盖，Engine 字段优先）
	WarnCycles      int // 缺省 2
	FreshnessSec    int // 设备新鲜度绝对阈值覆盖（0=按 2×周期）
	VMGreyOnUnreach bool
	vmGreySet       bool

	Now func() time.Time

	// runMu 串行化 Run：周期调度与手动触发（POST /api/health/synthesis/run）可并发
	// 到达，两轮同时写 health_observations 会互相覆盖计数周期——一律排队执行。
	runMu sync.Mutex
}

// SetVMGrey 显式置 VM 置灰开关（单测用；未设时以 health_policies 为准，缺省开）。
func (e *Engine) SetVMGrey(v bool) { e.VMGreyOnUnreach, e.vmGreySet = v, true }

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now().UTC()
}

// 抓取面知识：设备 job 名 snmp-dev-<deviceID>-<interval>s（configgen/vmagent.go 组装口径）。
var deviceJobRe = regexp.MustCompile(`snmp-dev-(\d+)-(\d+)s`)

// scrapeKnowledge 平台侧抓取面知识（源三适用性依据——禁编造：active 配置在库才适用）。
type scrapeKnowledge struct {
	compJobsByHost map[int64]map[string]string // hostID → 组件键 → job 名（artifact.component_jobs）
	devJobsByHost  map[int64]map[int64]int     // hostID → 设备 ID → 采集周期秒（device job 名解析）
}

func (e *Engine) loadScrapeKnowledge() *scrapeKnowledge {
	k := &scrapeKnowledge{
		compJobsByHost: map[int64]map[string]string{},
		devJobsByHost:  map[int64]map[int64]int{},
	}
	targets, err := e.DB.ListConfigTargets()
	if err != nil {
		return k
	}
	instHost := map[int64]int64{}
	if insts, err := e.DB.ListInstances(); err == nil {
		for _, in := range insts {
			instHost[in.ID] = in.HostID
		}
	}
	for _, t := range targets {
		if t.ComponentKey != "vmagent" || t.ActiveVersionID == nil || t.InstanceID == nil {
			continue
		}
		hostID, ok := instHost[*t.InstanceID]
		if !ok {
			continue
		}
		v, err := e.DB.GetConfigVersion(*t.ActiveVersionID)
		if err != nil || v == nil {
			continue
		}
		// 组件输出抓取面：artifact.component_jobs（["job:port", …]，R-5 口径）
		var vr struct {
			Artifact struct {
				ComponentJobs []string `json:"component_jobs"`
			} `json:"artifact"`
		}
		if json.Unmarshal(v.ValidationResult, &vr) == nil {
			for _, cj := range vr.Artifact.ComponentJobs {
				name := strings.SplitN(cj, ":", 2)[0]
				if name != "" {
					if k.compJobsByHost[hostID] == nil {
						k.compJobsByHost[hostID] = map[string]string{}
					}
					k.compJobsByHost[hostID][name] = name
				}
			}
		}
		// 设备抓取面：config 原文 device job 名解析（job_name: snmp-dev-<id>-<iv>s）
		for _, m := range deviceJobRe.FindAllStringSubmatch(v.Content, -1) {
			devID, e1 := strconv.ParseInt(m[1], 10, 64)
			iv, e2 := strconv.Atoi(m[2])
			if e1 == nil && e2 == nil && iv > 0 {
				if k.devJobsByHost[hostID] == nil {
					k.devJobsByHost[hostID] = map[int64]int{}
				}
				k.devJobsByHost[hostID][devID] = iv
			}
		}
	}
	return k
}

// Run 执行一轮四源合成：逐节点算四源 → 最差源 → 落 health_observations（历史追加）。
func (e *Engine) Run(ctx context.Context) (*RunReport, error) {
	e.runMu.Lock()
	defer e.runMu.Unlock()
	now := e.now()
	computedAt := now.UnixMilli()

	pDown, pWarn, pFresh, pGrey, err := e.DB.HealthPolicyGlobal()
	if err != nil {
		return nil, err
	}
	downCycles, warnCycles, freshnessSec := pDown, pWarn, pFresh
	if e.DownCycles > 0 {
		downCycles = e.DownCycles
	}
	if e.WarnCycles > 0 {
		warnCycles = e.WarnCycles
	}
	if e.FreshnessSec > 0 {
		freshnessSec = e.FreshnessSec
	}
	vmGrey := pGrey
	if e.vmGreySet {
		vmGrey = e.VMGreyOnUnreach
	}

	nodes, err := e.DB.ListNodes(nil)
	if err != nil {
		return nil, err
	}
	if len(nodes) == 0 {
		report := &RunReport{ComputedAt: computedAt, Counts: map[string]int{}, Note: "关系图无节点，无检查对象"}
		e.emitRoundEvent(report)
		return report, nil
	}

	insts, err := e.DB.ListInstances()
	if err != nil {
		return nil, err
	}
	instByRef := map[int64]*model.ComponentInstance{}
	for i := range insts {
		instByRef[insts[i].ID] = &insts[i]
	}
	hosts, _, err := e.DB.ListHosts("", 1, 500)
	if err != nil {
		return nil, err
	}
	hostByID := map[int64]*model.Host{}
	for i := range hosts {
		hostByID[hosts[i].ID] = &hosts[i]
	}
	devs, err := e.DB.ListDevicesFull()
	if err != nil {
		return nil, err
	}
	devByID := map[int64]*model.Device{}
	for i := range devs {
		devByID[devs[i].ID] = &devs[i]
	}
	compCache := map[string]*model.Component{}
	compOf := func(key string) *model.Component {
		if c, ok := compCache[key]; ok {
			return c
		}
		c, err := e.DB.GetComponentByKey(key)
		if err != nil {
			c = nil
		}
		compCache[key] = c
		return c
	}

	// ---- VM 数据面可达性（全场置灰闸的依据）----
	knowledge := e.loadScrapeKnowledge()
	vmEndpoint, vmNote := e.resolveVMEndpoint(insts, hostByID, compOf)
	vm := &VMClient{Base: vmEndpoint}
	vmReachable := false
	if vmEndpoint != "" {
		if err := vm.Health(ctx); err == nil {
			vmReachable = true
		} else {
			vmNote = "VM /health 不可达：" + sanitizeErr(err)
		}
	}
	greyAll := vmGrey && !vmReachable

	report := &RunReport{
		ComputedAt:  computedAt,
		VMReachable: vmReachable,
		VMEndpoint:  vmEndpoint,
		VMNote:      vmNote,
		GreyAll:     greyAll,
		Counts:      map[string]int{},
	}

	stateByRef := map[string]string{} // ref_id → 本轮终态（host 聚合消费）
	type synthedNode struct {
		node    model.GraphNode
		sources map[string]srcOut
		state   string
		worst   string
		pobs    []probeObs
	}
	var first, hostNodes []synthedNode

	synth := func(n model.GraphNode) (map[string]srcOut, string, string, []probeObs) {
		switch n.Kind {
		case "component_instance":
			inst := instByRef[refNumeric(n.RefID, "component_instance")]
			return e.synthInstance(ctx, inst, hostByID, compOf, vm, vmReachable, knowledge, downCycles, warnCycles)
		case "device":
			dev := devByID[refNumeric(n.RefID, "device")]
			sources, state, worst := e.synthDevice(ctx, dev, vm, vmReachable, knowledge, downCycles, warnCycles, freshnessSec, now)
			return sources, state, worst, nil
		case "host":
			sources, state, worst := e.synthHost(n, insts, stateByRef)
			return sources, state, worst, nil
		default:
			return nil, "", "", nil
		}
	}
	absorb := func(dst *[]synthedNode, n model.GraphNode) bool {
		sources, state, worst, pobs := synth(n)
		if sources == nil {
			return false // device_port 等本轮范围外 kind：如实不落（禁编造）
		}
		*dst = append(*dst, synthedNode{node: n, sources: sources, state: state, worst: worst, pobs: pobs})
		return true
	}

	// 两轮：先组件/设备（host 聚合消费其终态），后 host 容器节点。
	for _, n := range nodes {
		if n.Kind == "host" {
			continue
		}
		absorb(&first, n)
	}
	for _, sn := range first {
		stateByRef[sn.node.RefID] = sn.state
	}
	for _, n := range nodes {
		if n.Kind != "host" {
			continue
		}
		absorb(&hostNodes, n)
	}

	// VM 不可达全场置灰：在落库前覆盖终态（grey），证据（逐源结论）保留不抹。
	all := append(append([]synthedNode{}, first...), hostNodes...)
	if greyAll {
		for i := range all {
			all[i].state = model.HealthGrey
			all[i].worst = ""
		}
	}

	var obsRows []repo.HealthObsWrite
	var probeRows []probeObs
	var nodeResults []NodeResult
	for _, sn := range all {
		obsRows = append(obsRows, e.obsRow(sn.node, sn.state, sn.sources, sn.worst, greyAll, vmEndpoint, vmReachable, int64(downCycles), int64(warnCycles), computedAt))
		if inst := instByRef[refNumeric(sn.node.RefID, "component_instance")]; inst != nil && sn.pobs != nil {
			for i := range sn.pobs {
				sn.pobs[i].InstanceID = inst.ID
				probeRows = append(probeRows, sn.pobs[i])
			}
		}
		nodeResults = append(nodeResults, NodeResult{NodeID: sn.node.ID, Kind: sn.node.Kind, RefID: sn.node.RefID, Label: sn.node.Label, State: sn.state, WorstSrc: sn.worst})
	}

	if err := e.DB.WriteHealthObservations(obsRows); err != nil {
		return nil, err
	}
	// 源二原始观测逐条落 component_status_observations（source=platform_probe；DESIGN §7.2）。
	for _, p := range probeRows {
		instID := p.InstanceID
		if err := e.DB.AppendPlatformProbeObservation(p.HostID, &instID, p.State, "", p.AtMs); err != nil {
			return nil, fmt.Errorf("探活观测落库失败: %w", err)
		}
	}

	report.Nodes = nodeResults
	for _, nr := range nodeResults {
		report.Counts[nr.State]++
	}
	e.emitRoundEvent(report)
	return report, nil
}

// emitRoundEvent 健康检查一轮完成落站内事件一行（R7 低项收尾，事件产生方接线；
// 口径同 deploy 产生方 repo.InsertPlatformEvent：kind=health_synthesis_round、
// source=healthsynth、ref_type=health_synthesis_run、ref_id=本轮 computed_at）。
// severity 按终判升级：有 down→error；全场置灰或有 warn/unknown/grey→warn；全 ok→info。
// 事件落库失败只记日志——事件面故障不改写本轮合成结果（观测事实为准）。
func (e *Engine) emitRoundEvent(report *RunReport) {
	sev := "info"
	switch {
	case report.Counts[model.HealthDown] > 0:
		sev = "error"
	case report.GreyAll || report.Counts[model.HealthWarn] > 0 ||
		report.Counts[model.HealthUnknown] > 0 || report.Counts[model.HealthGrey] > 0:
		sev = "warn"
	}
	title := fmt.Sprintf("健康检查一轮完成：节点 %d 个（ok %d / warn %d / down %d / unknown %d / grey %d）",
		len(report.Nodes), report.Counts[model.HealthOK], report.Counts[model.HealthWarn],
		report.Counts[model.HealthDown], report.Counts[model.HealthUnknown], report.Counts[model.HealthGrey])
	var b strings.Builder
	fmt.Fprintf(&b, "VM 数据面可达=%v", report.VMReachable)
	if report.GreyAll {
		b.WriteString("；全场置灰（健康数据不可用）")
	}
	if report.VMNote != "" {
		b.WriteString("；" + report.VMNote)
	}
	if report.Note != "" {
		b.WriteString("；" + report.Note)
	}
	nonGreen := make([]string, 0, len(report.Nodes))
	for _, n := range report.Nodes {
		if n.State != model.HealthOK {
			nonGreen = append(nonGreen, fmt.Sprintf("%s=%s", n.Label, n.State))
		}
	}
	if len(nonGreen) > 0 {
		if len(nonGreen) > 20 {
			nonGreen = append(nonGreen[:20], fmt.Sprintf("…等共 %d 个非绿节点", len(nonGreen)))
		}
		b.WriteString("\n非绿节点：" + strings.Join(nonGreen, "、"))
	}
	detail := b.String()
	//  去重收敛：与上一条同 kind 事件签名（severity+title+detail）全同且距今
	// <60 分钟 → 本轮不刷条。健康合成每分钟一轮、状态不变时逐分钟落同一警告曾把
	// 事件中心淹没（实测未读 12845 条同文）；状态变化（签名变）立即落行，持续不变
	// 每小时至多补一行存续提醒。去重判定失败不阻断落行（宁多落不漏报）。
	if last, lerr := e.DB.LatestPlatformEventByKind("health_synthesis_round"); lerr == nil && last != nil &&
		last.Severity == sev && last.Title == title && last.Detail == detail &&
		report.ComputedAt-last.CreatedAt < 60*60*1000 {
		return
	}
	if _, err := e.DB.InsertPlatformEvent(repo.PlatformEvent{
		Kind:     "health_synthesis_round",
		Severity: sev,
		Title:    title,
		Detail:   detail,
		Source:   "healthsynth",
		RefType:  "health_synthesis_run",
		RefID:    &report.ComputedAt,
	}); err != nil {
		log.Printf("[healthsynth] 轮次事件落库失败: %v", err)
	}
}

func (e *Engine) obsRow(n model.GraphNode, state string, sources map[string]srcOut, worst string, greyAll bool, vmEndpoint string, vmReachable bool, downCycles, warnCycles, computedAt int64) repo.HealthObsWrite {
	srcJSON, _ := json.Marshal(sources)
	basis := basisOut{WorstSource: worst, VMReachable: vmReachable, VMEndpoint: vmEndpoint, GreyAll: greyAll}
	basis.Thresholds.DownCycles = int(downCycles)
	basis.Thresholds.WarnCycles = int(warnCycles)
	if greyAll {
		basis.Summary = "指标库不可达，健康状态无法判定——全图显示未知（不拿旧数据冒充）"
	} else if worst == "" {
		basis.Summary = "没有适用的检查项——状态维持未知"
	} else {
		s := sources[worst]
		basis.Summary = "最差源=" + worst + "(" + s.State + ")：" + s.Note
	}
	bJSON, _ := json.Marshal(basis)
	return repo.HealthObsWrite{
		NodeKind: "graph_node", NodeID: n.RefID, State: state,
		Sources: string(srcJSON), ProbeConflict: 0, Basis: string(bJSON), ComputedAt: computedAt,
	}
}

// synthInstance 组件实例节点：源一部署记录 + 源二平台探活（+源三当且仅当该组件有在库抓取面）。
func (e *Engine) synthInstance(ctx context.Context, inst *model.ComponentInstance,
	hostByID map[int64]*model.Host, compOf func(string) *model.Component,
	vm *VMClient, vmReachable bool, k *scrapeKnowledge, downCycles, warnCycles int) (map[string]srcOut, string, string, []probeObs) {

	sources := map[string]srcOut{
		SrcProbeLocal: {State: model.HealthUnknown, Applicable: false,
			Note: "Agent 本地通道未接入，改用平台直连探活"},
		SrcFreshness: {State: model.HealthUnknown, Applicable: false, Note: "设备数据新鲜度只用于设备节点，组件节点不适用"},
	}

	if inst == nil {
		// 图节点在而实例行缺：禁编造，两源如实记未知
		sources[SrcDeployRecord] = srcOut{State: model.HealthUnknown, Applicable: true, Note: "部署记录：实例不在库（关系图节点已无对应实例）"}
		sources[SrcProbeExt] = srcOut{State: model.HealthUnknown, Applicable: true, Note: "平台探活：实例不在库，无从确定探活目标"}
		sources[SrcDataPlane] = srcOut{State: model.HealthUnknown, Applicable: false, Note: vmUnavailNote(vmReachable, "采集数据")}
		s, st, w := finalize(sources)
		return s, st, w, nil
	}

	// 源一 部署记录
	switch inst.Status {
	case model.InstanceRunning:
		sources[SrcDeployRecord] = srcOut{State: model.HealthOK, Applicable: true, At: atMs(inst.UpdatedAt),
			Note: "部署记录：运行中（按部署结果）"}
	case model.InstanceDegraded:
		sources[SrcDeployRecord] = srcOut{State: model.HealthWarn, Applicable: true, At: atMs(inst.UpdatedAt),
			Note: "部署记录：降级"}
	case model.InstanceDown:
		sources[SrcDeployRecord] = srcOut{State: model.HealthDown, Applicable: true, At: atMs(inst.UpdatedAt),
			Note: "部署记录：异常"}
	default:
		sources[SrcDeployRecord] = srcOut{State: model.HealthUnknown, Applicable: true, At: atMs(inst.UpdatedAt),
			Note: "部署记录：" + inst.Status + "（非运行终态，按未知处理）"}
	}

	// 源二 平台探活（probe_ext；目标=实例主机 mgmt_ip + 注册表探活口）
	host := hostByID[inst.HostID]
	comp := compOf(inst.ComponentKey)
	probeSrc, rawProbe := e.probeSource(ctx, inst, comp, host)
	sources[SrcProbeExt] = probeSrc
	var pobs []probeObs
	if rawProbe != nil {
		pobs = append(pobs, probeObs{HostID: inst.HostID, State: probeSrc.State, AtMs: rawProbe.At.UnixMilli()})
	}

	// 源三 数据面：平台在库抓取面（artifact.component_jobs）命中该组件才适用——禁凭空查询编造
	switch {
	case host != nil && vmReachable && comp != nil && k.compJobsByHost[inst.HostID][inst.ComponentKey] != "":
		sources[SrcDataPlane] = e.componentUpSource(ctx, vm, k.compJobsByHost[inst.HostID][inst.ComponentKey])
	case host != nil && vmReachable:
		sources[SrcDataPlane] = srcOut{State: model.HealthUnknown, Applicable: false,
			Note: "采集数据：平台没有该组件的采集任务登记——不适用"}
	default:
		sources[SrcDataPlane] = srcOut{State: model.HealthUnknown, Applicable: false, Note: vmUnavailNote(vmReachable, "采集数据")}
	}

	s, st, w := finalize(sources)
	return s, st, w, pobs
}

// synthDevice 设备节点：源三 up（采集链路）+ 源四设备数据新鲜度。
func (e *Engine) synthDevice(ctx context.Context, dev *model.Device,
	vm *VMClient, vmReachable bool, k *scrapeKnowledge,
	downCycles, warnCycles, freshnessSec int, now time.Time) (map[string]srcOut, string, string) {

	sources := map[string]srcOut{
		SrcDeployRecord: {State: model.HealthUnknown, Applicable: false, Note: "部署记录只用于组件节点，设备节点不适用（设备不入部署计划）"},
		SrcProbeExt:     {State: model.HealthUnknown, Applicable: false, Note: "平台探活只用于组件节点（设备侧凭据巡检为按需动作，不参与判定）"},
		SrcProbeLocal:   {State: model.HealthUnknown, Applicable: false, Note: "Agent 本地通道未接入"},
	}

	if dev == nil {
		sources[SrcDataPlane] = srcOut{State: model.HealthUnknown, Applicable: true, Note: "设备档案不在库，无从取数"}
		sources[SrcFreshness] = srcOut{State: model.HealthUnknown, Applicable: true, Note: "设备档案不在库，无从取数"}
		return finalize(sources)
	}

	cycle := 300
	if dev.CollectIntervalSec != nil && *dev.CollectIntervalSec > 0 {
		cycle = *dev.CollectIntervalSec
	}
	scrapeKnown := deviceScrapeKnown(k, dev)
	window := time.Duration(6*cycle) * time.Second

	// 源三 up：适用=在库抓取面（device job）或 VM 内已有该设备 up 序列（证据在场）
	if vmReachable {
		selector := fmt.Sprintf(`up{device_id=%q}`, strconv.FormatInt(dev.ID, 10))
		if scrapeKnown {
			sources[SrcDataPlane] = e.deviceUpSource(ctx, vm, selector, cycle, downCycles, warnCycles, window, now)
		} else {
			series, err := vm.queryInstant(ctx, selector, now)
			if err == nil && len(series) > 0 {
				sources[SrcDataPlane] = e.deviceUpSource(ctx, vm, selector, cycle, downCycles, warnCycles, window, now)
			} else {
				note := "采集数据：没有该设备的采集任务登记，指标库内也没有该设备的 up 序列——不适用"
				if err != nil {
					note = "采集数据：指标库查询失败（" + sanitizeErr(err) + "）——按未知处理"
				}
				sources[SrcDataPlane] = srcOut{State: model.HealthUnknown, Applicable: false, Note: note}
			}
		}
	} else {
		sources[SrcDataPlane] = srcOut{State: model.HealthUnknown, Applicable: false, Note: vmUnavailNote(false, "采集数据")}
	}

	// 源四 设备数据新鲜度：适用=VM 可达且（登记采集周期或抓取面在库）——有采集预期才谈「断」。
	// 取证=query_range(timestamp(ifHCInOctets{device_id=N})) 的最大样本时刻（MetricsQL 即时求值
	// 对 timestamp 的 range 聚合组合不成立——实测 2026-10-31，故走 range 逐点）。
	// Detail 带 selector/samples：采集质量页「缺失 series」消费同一取证（禁二次判定）。
	expectation := (dev.CollectIntervalSec != nil && *dev.CollectIntervalSec > 0) || scrapeKnown
	if vmReachable && expectation {
		q := fmt.Sprintf(`timestamp(ifHCInOctets{device_id=%q})`, strconv.FormatInt(dev.ID, 10))
		series, err := vm.queryRange(ctx, q, now.Add(-window), now, cycle)
		if err != nil {
			sources[SrcFreshness] = srcOut{State: model.HealthUnknown, Applicable: true,
				Note: "设备新鲜度：指标库查询失败（" + sanitizeErr(err) + "）——按未知处理"}
		} else {
			lastTS := int64(0)
			for _, ps := range series {
				for _, p := range ps {
					// timestamp() 的每个点 Val=样本时刻（unix 秒）；Ts 为查询网格时刻
					if int64(p.Val) > lastTS {
						lastTS = int64(p.Val)
					}
				}
			}
			if lastTS == 0 {
				sources[SrcFreshness] = srcOut{State: model.HealthDown, Applicable: true,
					Note:   fmt.Sprintf("设备新鲜度：窗口 %s 内无新样本——数据已断（周期=%ds）", durStr(window), cycle),
					Detail: map[string]any{"selector": q, "samples": 0}}
			} else {
				src := freshnessSource(int(now.Unix()-lastTS), cycle, freshnessSec)
				src.At = atSec(lastTS)
				sources[SrcFreshness] = src
			}
		}
	} else {
		note := vmUnavailNote(vmReachable, "设备新鲜度")
		if vmReachable {
			note = "设备新鲜度：无采集预期（未登记采集周期且无采集任务）——不适用"
		}
		sources[SrcFreshness] = srcOut{State: model.HealthUnknown, Applicable: false, Note: note}
	}

	return finalize(sources)
}

// deviceScrapeKnown 设备抓取面在库判定：设备绑定的采集主机上 device job 命中；未绑定主机时任一主机命中即算（注记显形）。
func deviceScrapeKnown(k *scrapeKnowledge, dev *model.Device) bool {
	if dev.HostID != nil {
		_, ok := k.devJobsByHost[*dev.HostID][dev.ID]
		return ok
	}
	for _, jobs := range k.devJobsByHost {
		if _, ok := jobs[dev.ID]; ok {
			return true
		}
	}
	return false
}

// freshnessSource 按样本龄定级：≤1 周期 ok；≤2 周期 warn；>2 周期 down（数据断）。
// freshnessSec>0 时为绝对阈值覆盖（超阈即 down）。
func freshnessSource(ageSec, cycle, freshnessSec int) srcOut {
	age := time.Duration(ageSec) * time.Second
	base := srcOut{Applicable: true} // At 由调用方按最近样本时刻落（取证=样本时刻而非求值时刻）
	switch {
	case freshnessSec > 0 && ageSec > freshnessSec:
		base.State = model.HealthDown
		base.Note = fmt.Sprintf("设备新鲜度：样本龄 %s 超绝对阈值 %ds——数据已断", durStr(age), freshnessSec)
	case ageSec <= cycle:
		base.State = model.HealthOK
		base.Note = fmt.Sprintf("设备新鲜度：样本龄 %s ≤ 1 周期（%ds）", durStr(age), cycle)
	case ageSec <= 2*cycle:
		base.State = model.HealthWarn
		base.Note = fmt.Sprintf("设备新鲜度：样本龄 %s 在 1–2 周期内（%ds）——警告", durStr(age), cycle)
	default:
		base.State = model.HealthDown
		base.Note = fmt.Sprintf("设备新鲜度：样本龄 %s >2 周期（%ds）无新样本——数据已断", durStr(age), cycle)
	}
	return base
}

// deviceUpSource 源三 up 评估（设备采集链路：连续 ≥3 周期失败红、1–2 黄；无样本=缺失源）。
// Detail 带 selector/samples：采集质量页「缺失 series」消费同一取证（禁二次判定）。
func (e *Engine) deviceUpSource(ctx context.Context, vm *VMClient, selector string, cycle, downCycles, warnCycles int, window time.Duration, now time.Time) srcOut {
	start := now.Add(-window)
	series, err := vm.queryRange(ctx, selector, start, now, cycle)
	if err != nil {
		return srcOut{State: model.HealthUnknown, Applicable: true, Note: "采集数据：指标库查询失败（" + sanitizeErr(err) + "）——按未知处理"}
	}
	points := mergeMax(series)
	detail := map[string]any{"selector": selector, "samples": len(points), "window": durStr(window), "cycle_sec": cycle}
	if len(points) == 0 {
		return srcOut{State: model.HealthUnknown, Applicable: true,
			Note:   fmt.Sprintf("采集数据：窗口 %s 内无 up 样本（已登记采集但暂无数据）", durStr(window)),
			Detail: detail}
	}
	tz := UpTrailingZeros(points)
	last := points[len(points)-1]
	detail["trailing_zero_cycles"] = tz
	switch {
	case tz < 0:
		return srcOut{State: model.HealthUnknown, Applicable: true, Note: "采集数据：无样本", Detail: detail}
	case tz == 0 && last.Val == 1:
		return srcOut{State: model.HealthOK, Applicable: true, At: atSec(last.TS),
			Note:   fmt.Sprintf("采集数据：up=1（最近样本龄 %s；窗口内采集在跑；周期=%ds）", durStr(time.Duration(now.Unix()-last.TS)*time.Second), cycle),
			Detail: detail}
	case tz >= downCycles:
		return srcOut{State: model.HealthDown, Applicable: true, At: atSec(last.TS),
			Note:   fmt.Sprintf("采集数据：up=0 连续 %d 周期（≥%d 判异常；周期=%ds）", tz, downCycles, cycle),
			Detail: detail}
	default:
		return srcOut{State: model.HealthWarn, Applicable: true, At: atSec(last.TS),
			Note:   fmt.Sprintf("采集数据：up=0 连续 %d 周期（1–%d 判警告；周期=%ds）", tz, warnCycles, cycle),
			Detail: detail}
	}
}

// componentUpSource 源三 up 评估（组件输出抓取面 job；缺省周期 300s 显形注记）。
// Detail 带 selector/samples：采集质量页「缺失 series」消费同一取证（禁二次判定）。
func (e *Engine) componentUpSource(ctx context.Context, vm *VMClient, jobName string) srcOut {
	const cycle = 300
	window := 6 * time.Minute
	selector := fmt.Sprintf(`up{job=%q}`, jobName)
	series, err := vm.queryRange(ctx, selector, time.Now().Add(-window), time.Now(), cycle)
	if err != nil {
		return srcOut{State: model.HealthUnknown, Applicable: true, Note: "采集数据：指标库查询失败（" + sanitizeErr(err) + "）——按未知处理"}
	}
	points := mergeMax(series)
	detail := map[string]any{"selector": selector, "samples": len(points)}
	if len(points) == 0 {
		return srcOut{State: model.HealthUnknown, Applicable: true,
			Note:   fmt.Sprintf("采集数据：采集任务 %q 已登记但窗口 %s 内无 up 样本——暂无数据", jobName, durStr(window)),
			Detail: detail}
	}
	tz := UpTrailingZeros(points)
	last := points[len(points)-1]
	switch {
	case tz == 0 && last.Val == 1:
		return srcOut{State: model.HealthOK, Applicable: true, At: atSec(last.TS),
			Note:   fmt.Sprintf("采集数据：up=1（采集任务 %q；缺省周期 %ds）", jobName, cycle),
			Detail: detail}
	case tz >= 3:
		return srcOut{State: model.HealthDown, Applicable: true, At: atSec(last.TS),
			Note:   fmt.Sprintf("采集数据：up=0 连续 %d 周期（采集任务 %q；≥3 判异常）", tz, jobName),
			Detail: detail}
	default:
		return srcOut{State: model.HealthWarn, Applicable: true, At: atSec(last.TS),
			Note:   fmt.Sprintf("采集数据：up=0 连续 %d 周期（采集任务 %q；1–2 判警告）", tz, jobName),
			Detail: detail}
	}
}

// synthHost 主机容器聚合色（SPEC 7.1 分类外呈现，聚合推导显形注记）。
func (e *Engine) synthHost(n model.GraphNode, insts []model.ComponentInstance, stateByRef map[string]string) (map[string]srcOut, string, string) {
	sources := map[string]srcOut{
		SrcDeployRecord: {State: model.HealthUnknown, Applicable: false, Note: "主机为容器呈现：不单独检查（状态取其上实例的最差值）"},
		SrcProbeExt:     {State: model.HealthUnknown, Applicable: false, Note: "主机为容器呈现：不单独检查"},
		SrcProbeLocal:   {State: model.HealthUnknown, Applicable: false, Note: "Agent 徽标不参与状态判定"},
		SrcDataPlane:    {State: model.HealthUnknown, Applicable: false, Note: "主机为容器呈现：不单独检查"},
		SrcFreshness:    {State: model.HealthUnknown, Applicable: false, Note: "主机为容器呈现：不单独检查"},
	}
	hostID := refNumeric(n.RefID, "host")
	child := 0
	var states []string
	for _, in := range insts {
		if in.HostID != hostID {
			continue
		}
		child++
		if st, ok := stateByRef["component_instance:"+strconv.FormatInt(in.ID, 10)]; ok {
			states = append(states, st)
		}
	}
	if len(states) == 0 {
		sources[SrcDeployRecord] = srcOut{State: model.HealthUnknown, Applicable: true,
			Note: fmt.Sprintf("主机汇总：其上 %d 个实例均无本轮检查记录——按未知", child)}
		return finalize(sources)
	}
	worstState, worstRank := "", 0
	for _, st := range states {
		if r := stateRank(st); r > worstRank {
			worstRank, worstState = r, st
		}
	}
	sources[SrcDeployRecord] = srcOut{State: worstState, Applicable: true,
		Note: fmt.Sprintf("主机聚合：子实例 %d 个，状态集合 %s——聚合色=%s", child, strings.Join(dedupe(states), ","), worstState)}
	return finalize(sources)
}

// probeSource 源二探活执行（按注册表探活口径；process 类平台无远程通道——如实未知）。
// 探活目标解析（endpoints 线）：实例指向覆盖（repo.OverrideForInstance 唯一入口）优先——
// 只换 host:port、探活路径按注册表口径不变；无覆盖=现口径派生（mgmt_ip+探活口）。
// Route 测试床路由垫片在覆盖值上仍生效（作用序=指向解析→垫片改写；并存语义见 probe.go）。
// 返回原始 ProbeResult 供 component_status_observations 落库（nil=未实际执行探活）。
func (e *Engine) probeSource(ctx context.Context, inst *model.ComponentInstance, comp *model.Component, host *model.Host) (srcOut, *ProbeResult) {
	if comp == nil {
		return srcOut{State: model.HealthUnknown, Applicable: true, Note: "平台探活：组件登记不在库，无从确定探活方式"}, nil
	}
	if host == nil {
		return srcOut{State: model.HealthUnknown, Applicable: true, Note: "平台探活：实例主机档案不在库，无从确定探活目标"}, nil
	}
	var override *model.EndpointPointing
	if inst != nil {
		p, err := e.DB.OverrideForInstance(inst.HostID, inst.ID, inst.ComponentKey)
		if err != nil {
			return srcOut{State: model.HealthUnknown, Applicable: true,
				Note: "平台探活：指向覆盖查询失败（" + sanitizeErr(err) + "）——该项暂无结果"}, nil
		}
		override = p
	}
	hp := comp.HealthProbe
	var port int
	switch hp.Type {
	case "http_endpoint", "metrics_up", "tcp_port":
		port = parsePort(hp.Port)
		if port == 0 {
			port = healthPort(comp.Ports)
		}
		if port == 0 && override == nil {
			return srcOut{State: model.HealthUnknown, Applicable: true,
				Note: "平台探活：注册表探活类型 " + hp.Type + " 但无可用端口登记——该项暂无结果"}, nil
		}
		path := hp.Endpoint
		if hp.Type == "metrics_up" && path == "" {
			path = "/metrics"
		}
		if path == "" {
			path = "/"
		}
		var target string
		src := "derived"
		if override != nil {
			target = e.Route.RewriteURL("http://" + override.Endpoint + path)
			src = "overridden"
		} else {
			target = e.Route.RewriteURL(fmt.Sprintf("http://%s:%d%s", host.MgmtIP, port, path))
		}
		prober := e.Prober
		if prober == nil {
			prober = &HTTPProber{}
		}
		res := prober.Probe(ctx, target)
		out := srcOut{Applicable: true, At: atMs(res.At.UnixMilli()),
			Detail: map[string]any{"url": target, "probe_type": hp.Type, "endpoint_source": src}}
		if res.OK {
			out.State = model.HealthOK
			out.Note = fmt.Sprintf("平台探活：HTTP GET %s → %d（通）", target, res.HTTPCode)
		} else {
			out.State = model.HealthDown
			out.Note = fmt.Sprintf("平台探活：HTTP GET %s → 不通（%s）", target, res.ErrMsg)
		}
		return out, &res
	case "process":
		return srcOut{State: model.HealthUnknown, Applicable: true,
			Note: "平台探活：进程存活类检查需要主机上的 Agent 通道（未接入）——暂无结果"}, nil
	default:
		return srcOut{State: model.HealthUnknown, Applicable: true,
			Note: "平台探活：该组件未登记探活方式（type=" + hp.Type + "）——暂无结果"}, nil
	}
}

// resolveVMEndpoint 数据面后端端点：库内 victoria-metrics 实例（running 优先）→ 指向覆盖
// （endpoints 线：repo.OverrideForInstance 唯一入口）优先，无覆盖=主机 mgmt_ip+注册表探活口
// （现口径）。Route 测试床垫片在覆盖值上仍生效（作用序=指向解析→垫片改写）。
func (e *Engine) resolveVMEndpoint(insts []model.ComponentInstance, hostByID map[int64]*model.Host, compOf func(string) *model.Component) (string, string) {
	var pick *model.ComponentInstance
	for i := range insts {
		if insts[i].ComponentKey != "victoria-metrics" {
			continue
		}
		if insts[i].Status == model.InstanceRunning {
			pick = &insts[i]
			break
		}
		if pick == nil {
			pick = &insts[i]
		}
	}
	if pick == nil {
		return "", "库内无 victoria-metrics 实例（数据面后端未登记）——数据面源整体不可判定"
	}
	host := hostByID[pick.HostID]
	if host == nil {
		return "", "victoria-metrics 实例主机档案不在库，VM 端点无从解析"
	}
	if p, err := e.DB.OverrideForInstance(pick.HostID, pick.ID, "victoria-metrics"); err != nil {
		return "", "VM 指向覆盖查询失败：" + sanitizeErr(err)
	} else if p != nil {
		// Rewrite 一律作用于 host:port（路由映射键口径）；scheme 在外层拼装。
		return "http://" + e.Route.Rewrite(p.Endpoint), ""
	}
	port := 0
	if comp := compOf("victoria-metrics"); comp != nil {
		port = parsePort(comp.HealthProbe.Port)
		if port == 0 {
			port = healthPort(comp.Ports)
		}
	}
	if port == 0 {
		port = 8428 // 注册表缺位兜底（官方缺省口）
	}
	// Rewrite 一律作用于 host:port（路由映射键口径）；scheme 在外层拼装。
	rewritten := e.Route.Rewrite(fmt.Sprintf("%s:%d", host.MgmtIP, port))
	return "http://" + rewritten, ""
}

// ---- 合成序与工具 ----

// finalize 最差源判定：down(4) > unknown(3) > warn(2) > ok(1)，不适用源不参评；
// 全不适用 → 节点未知（禁默认绿）。
func finalize(sources map[string]srcOut) (map[string]srcOut, string, string) {
	worstState, worstSrc := "", ""
	worstRank := 0
	for _, key := range []string{SrcDeployRecord, SrcProbeExt, SrcDataPlane, SrcFreshness} {
		s, ok := sources[key]
		if !ok || !s.Applicable {
			continue
		}
		if r := stateRank(s.State); r > worstRank {
			worstRank, worstState, worstSrc = r, s.State, key
		}
	}
	if worstRank == 0 {
		return sources, model.HealthUnknown, ""
	}
	return sources, worstState, worstSrc
}

func stateRank(s string) int {
	switch s {
	case model.HealthDown:
		return 4
	case model.HealthUnknown:
		return 3
	case model.HealthWarn:
		return 2
	case model.HealthOK:
		return 1
	}
	return 0
}

// mergeMax 多序列按时间桶取最大值（多 job 同目标时 up=1 优先）。
func mergeMax(series map[string][]VMPoint) []VMPoint {
	if len(series) == 0 {
		return nil
	}
	m := map[int64]float64{}
	for _, ps := range series {
		for _, p := range ps {
			if v, ok := m[p.TS]; !ok || p.Val > v {
				m[p.TS] = p.Val
			}
		}
	}
	out := make([]VMPoint, 0, len(m))
	for ts, v := range m {
		out = append(out, VMPoint{TS: ts, Val: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out
}

// healthPort 探活取口：优先 protocol=http，无则首个 TCP——与 deploy 引擎 selectHealthProbePort
// 同语义（engine.go:753；alloy 514 错位案的定版口径，此处独立实现免跨包耦合，漂移须两处同批改）。
func healthPort(ports []model.PortEntry) int {
	firstTCP, httpPort := 0, 0
	for _, pe := range ports {
		if pe.Protocol == "udp" || pe.Port <= 0 {
			continue
		}
		if firstTCP == 0 {
			firstTCP = pe.Port
		}
		if pe.Protocol == "http" && httpPort == 0 {
			httpPort = pe.Port
		}
	}
	if httpPort > 0 {
		return httpPort
	}
	return firstTCP
}

func parsePort(s string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(s))
	return v
}

func refNumeric(ref, kind string) int64 {
	i := strings.IndexByte(ref, ':')
	if i < 0 || ref[:i] != kind {
		return 0
	}
	v, _ := strconv.ParseInt(ref[i+1:], 10, 64)
	return v
}

func atMs(ms int64) *int64 { return &ms }

func atSec(sec int64) *int64 {
	ms := sec * 1000
	return &ms
}

func durStr(d time.Duration) string {
	d = d.Round(time.Second)
	if d < 0 {
		d = 0
	}
	return d.String()
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// sanitizeErr 错误串截断（探活/VM 错误原文入库前限长）。
func sanitizeErr(err error) string {
	msg := err.Error()
	if len(msg) > 160 {
		msg = msg[:160]
	}
	return msg
}

func vmUnavailNote(vmReachable bool, what string) string {
	if vmReachable {
		return what + "：本节点无适用依据——不适用"
	}
	return what + "：指标库不可达，该项不可判定"
}
