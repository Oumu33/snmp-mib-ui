package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// edge_series.go —— 边指标曲线下钻（DESIGN §4.2 #10 点亮，WP-08 占位转正）。
// GET /api/graph/edges/:id/series：按边取源/目标组件与关系 → 服务端派生查询 → 代理查
// VictoriaMetrics。与 L1 下钻同一取数口径（DESIGN §4.2「后端代理，前端禁传原生查询语言」）：
// 入参只有边 id + 时间窗 + 采样步长，查询语句一律服务端拼装。
//
// 派生表按 DESIGN §4.6 边—指标来源表冻结口径，本版覆盖两类有核定信号边：
//   A1 snmp 采集边（一端为设备节点）：primary=up{device_id=N}——A1-1 复合口径的 vmagent 侧
//      显形（exporter 侧复合未实现、库内绑定 verified=0，注记如实随行）；
//      aux=scrape_samples_scraped（vmagent 侧）、snmp_scrape_duration_seconds /
//      snmp_scrape_pdus_returned（exporter 自暴露，待核 verified=0，只进下钻不做判定依据）。
//   A2 vmagent 抓取边（scrape 且两端组件实例）：信号键=A2-1 up（primary）/A2-2
//      scrape_samples_scraped / A2-3 scrape_duration_seconds；过滤谓词按 configgen 真实作业
//      语义选作业族标签（见 a2SeriesFilter——真实 relabel 后 instance 按作业族各自成形，
//      按「mgmt_ip+注册表端口」编 instance 必落诚实空态，capstone 实测发现 1）。
//   其余边类（remote_write/query/组件间 dispatch/config_ref 依赖）暂不派生——DESIGN §4.6 对
//   A3-2「来源标签未定型前边只许显未知」、A3-4/A4 待核、A5 非 MetricsQL（platform_db）——
//   显 422 edge_series_unsupported 如实拒绝，禁编曲线冒充。

// ---- 可预期错误（api 层按 Status/Code 透出，禁裸 500）----

type EdgeSeriesError struct {
	Status  int
	Code    string
	Message string
	Details any
}

func (e *EdgeSeriesError) Error() string { return e.Message }

func edgeSeriesErrf(status int, code, format string, args ...any) *EdgeSeriesError {
	return &EdgeSeriesError{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

// ---- 取数护栏（DESIGN §4.2 #9 同源口径）----

const (
	// MaxPointsPerQuery 单查点数上限（DESIGN §4.2 #9：单查点数上限 ≈11000）。
	MaxPointsPerQuery = 11000
	// vmQueryTimeout VM 查询熔断（DESIGN §4.2 #9：超时 30s）。
	vmQueryTimeout = 30 * time.Second
	// defaultSpanSec / defaultDivisions 缺省窗 1h、缺省步长=窗/300（≤300 点）。
	defaultSpanSec   = 3600
	defaultDivisions = 300
	maxStepSec       = 86400
)

// SeriesWindow 查询时间窗（unix 秒闭开区间 + 步长秒）。
type SeriesWindow struct {
	From int64
	To   int64
	Step int64
}

// Validate 窗口语义校验：from<to、步长 ∈[1,86400]、(to-from)/step 不超单查点数上限。
func (w SeriesWindow) Validate() *EdgeSeriesError {
	if w.From <= 0 || w.To <= 0 {
		return edgeSeriesErrf(400, "window_invalid", "from/to 必须为正的 unix 秒（实测 from=%d to=%d）", w.From, w.To)
	}
	if w.From >= w.To {
		return edgeSeriesErrf(400, "window_invalid", "时间窗非法：from(%d) 必须早于 to(%d)", w.From, w.To)
	}
	if w.Step < 1 || w.Step > maxStepSec {
		return edgeSeriesErrf(400, "window_invalid", "step 非法：须在 [1,%d] 秒（实测 %d）", maxStepSec, w.Step)
	}
	if (w.To-w.From)/w.Step > MaxPointsPerQuery {
		return edgeSeriesErrf(400, "window_invalid",
			"时间窗过宽：(to-from)/step = %d 点，超单查点数上限 %d（DESIGN §4.2 #9）；请加大 step 或收窄窗口",
			(w.To-w.From)/w.Step, MaxPointsPerQuery)
	}
	return nil
}

// NormalizeWindow 缺省值：to=now、from=to-1h、step=窗/300（≤300 点）。显式传 0/负值按非法处理
// （「未传」与「传 0」严格区分：0 不是合法步长，也不是自动档）。
func (s *EdgeSeriesService) NormalizeWindow(fromS, toS, stepS string) (SeriesWindow, *EdgeSeriesError) {
	now := s.now().Unix()
	parse := func(name, raw string, def int64) (int64, bool, *EdgeSeriesError) {
		if strings.TrimSpace(raw) == "" {
			return def, false, nil
		}
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return 0, false, edgeSeriesErrf(400, "window_invalid", "%s 非法：须为 unix 秒整数（实测 %q）", name, raw)
		}
		return v, true, nil
	}
	to, _, e := parse("to", toS, now)
	if e != nil {
		return SeriesWindow{}, e
	}
	from, _, e := parse("from", fromS, to-defaultSpanSec)
	if e != nil {
		return SeriesWindow{}, e
	}
	step, stepGiven, e := parse("step", stepS, 0)
	if e != nil {
		return SeriesWindow{}, e
	}
	if !stepGiven {
		step = (to - from) / defaultDivisions
		if step < 1 {
			step = 1
		}
	}
	w := SeriesWindow{From: from, To: to, Step: step}
	if e := w.Validate(); e != nil {
		return SeriesWindow{}, e
	}
	return w, nil
}

// ---- 派生表 ----

// SeriesSpec 一个派生信号：元数据 + 查询模板（占位 {{instance}}/{{device_id}} 服务端渲染）。
type SeriesSpec struct {
	Role        string
	MetricKey   string
	Unit        string
	SourceTable string
	Verified    int
	QueryTpl    string
	Note        string
}

// EdgeClass 边类（DESIGN §4.6 A1–A5 词表）。
const (
	ClassA1SnmpCollect = "a1_snmp_collect"
	ClassA2Scrape      = "a2_scrape"
)

// A2 过滤谓词的作业族标签（configgen vmagent.go 真实落位，非本服务自造）：
//
//	a2LblCollector 设备采集族——每个设备 job 固定落 collector_instance=<exporter 实例 ID>
//	  （6.3.2 契约标签，固定落位禁改名），一条谓词圈定该 exporter 名下全部设备 job；
//	a2LblComponent 组件输出族——R-5 组件输出抓取 job（telegraf/topology/blackbox-exporter 等）
//	  静态落 component=<组件 key>。
const (
	a2LblCollector = "collector_instance"
	a2LblComponent = "component"
)

var endpointSafeRe = regexp.MustCompile(`^[0-9A-Za-z._:-]+$`)

// specsForEdgeClass 按边类给派生信号组。返回 ok=false 表示该边类无已核定可下钻序列（422 如实）。
// A2 抓取边的信号组由 specsForA2 按作业族过滤标签构造（谓词先经 a2SeriesFilter 派生）。
func specsForEdgeClass(class string) (specs []SeriesSpec, ok bool) {
	switch class {
	case ClassA1SnmpCollect:
		return []SeriesSpec{
			{Role: model.RolePrimary, MetricKey: "a1-1.last_scrape_result", SourceTable: "vmagent", Verified: 0,
				QueryTpl: `up{device_id="{{device_id}}"}`,
				Note: "A1-1 最近一轮采集成功与否（primary）：此为复合口径的 vmagent 侧单路显形" +
					"（up{device_id}）；exporter 侧采集结果复合未实现，库内绑定 verified=0，判定链不引用"},
			{Role: model.RoleAux, MetricKey: "scrape_samples_scraped", Unit: "samples", SourceTable: "vmagent", Verified: 1,
				QueryTpl: `scrape_samples_scraped{device_id="{{device_id}}"}`,
				Note:     "A1-3 每轮样本数（aux）：vmagent 按设备目标维度"},
			{Role: model.RoleAux, MetricKey: "snmp_scrape_duration_seconds", Unit: "seconds", SourceTable: "exporter", Verified: 0,
				QueryTpl: `snmp_scrape_duration_seconds{device_id="{{device_id}}"}`,
				Note:     "A1-4 每轮采集耗时（aux，exporter 自暴露待核）：>0.8×周期判黄的口径待核定，只作下钻展示"},
			{Role: model.RoleAux, MetricKey: "snmp_scrape_pdus_returned", Unit: "pdus", SourceTable: "exporter", Verified: 0,
				QueryTpl: `snmp_scrape_pdus_returned{device_id="{{device_id}}"}`,
				Note:     "A1-2 每轮返回 PDU 数（aux，exporter 自暴露待核）：缺失时该项如实空"},
		}, true
	}
	return nil, false
}

// specsForA2 A2 抓取边派生信号组：过滤标签按作业族真实语义落位（a2SeriesFilter），
// 查询模板只吃 {{a2_value}} 占位（值过白名单渲染）；标签名来自固定常量，不进模板变量。
func specsForA2(filterLabel string) []SeriesSpec {
	match := func(metric string) string { return metric + "{" + filterLabel + `="{{a2_value}}"}` }
	family := "组件输出 job 族（configgen R-5：同主机共置 127.0.0.1 抓取目标，relabel 后 instance=探测/抓取目标；谓词按其静态标签 component 圈定该组件输出抓取 job）"
	if filterLabel == a2LblCollector {
		family = "设备采集 job 族（configgen：relabel __param_target→instance，真实 instance=设备地址；谓词按 6.3.2 契约标签 collector_instance 圈定该 exporter 名下全部设备 job，多设备天然并入）"
	}
	return []SeriesSpec{
		{Role: model.RolePrimary, MetricKey: "up", SourceTable: "vmagent", Verified: 1,
			QueryTpl: match("up"),
			Note:     "A2-1 抓取成功与否（primary）：vmagent 对该边的 up 序列——" + family},
		{Role: model.RoleAux, MetricKey: "scrape_samples_scraped", Unit: "samples", SourceTable: "vmagent", Verified: 1,
			QueryTpl: match("scrape_samples_scraped"),
			Note:     "A2-2 每轮样本数（aux）：边的「量」，语义=每轮样本数"},
		{Role: model.RoleAux, MetricKey: "scrape_duration_seconds", Unit: "seconds", SourceTable: "vmagent", Verified: 1,
			QueryTpl: match("scrape_duration_seconds"),
			Note:     "A2-3 端到端抓取耗时（aux，主口径）：逼近 scrape_timeout 判黄"},
	}
}

// a2SeriesFilter A2 抓取边的序列过滤谓词——按 configgen 真实作业语义选作业族标签。
// 真实 relabel 后 instance 按作业族各自成形：设备采集 job instance=设备地址（无端口）、
// 组件输出 job instance=同主机抓取目标（如探测目标 127.0.0.1:8428）——均非
// 「目标实例主机 mgmt_ip+注册表端口」，按端点编 instance 在真实部署下必落诚实空态
// （capstone 实测发现 1），故改按 configgen 落在序列上的作业族标签过滤：
//
//	snmp-exporter（设备采集载体）→ collector_instance=<exporter 实例 ID>；
//	其余组件输出载体 → component=<组件 key>（注册表无数据面口的 telegraf 亦可派生）。
func a2SeriesFilter(tgtInst *model.ComponentInstance) (string, string, *EdgeSeriesError) {
	if tgtInst == nil {
		return "", "", edgeSeriesErrf(422, "edge_series_unsupported",
			"抓取边目标端不是组件实例——A2 过滤谓词无从派生，如实拒绝")
	}
	label, value := a2LblComponent, tgtInst.ComponentKey
	if tgtInst.ComponentKey == "snmp-exporter" {
		label, value = a2LblCollector, strconv.FormatInt(tgtInst.ID, 10)
	}
	if !endpointSafeRe.MatchString(value) {
		return "", "", edgeSeriesErrf(422, "edge_series_unsupported",
			"A2 过滤值 %q 含查询面非白名单字符——禁拼注入查询，如实拒绝", value)
	}
	return label, value, nil
}

// classifyEdge 按端点节点种类 + 关系词定边类。
func classifyEdge(src, dst *model.GraphNode, relation string) (string, *EdgeSeriesError) {
	srcDev, dstDev := src.Kind == "device", dst.Kind == "device"
	srcInst, dstInst := src.Kind == "component_instance", dst.Kind == "component_instance"
	switch {
	case (srcDev && dstInst) || (srcInst && dstDev):
		// A1 SNMP 采集边：真实图方向 exporter→device（relation=dispatch），演示词表 device→exporter（scrape）
		switch relation {
		case "dispatch", "scrape", "snmp_collect", "collect":
			return ClassA1SnmpCollect, nil
		}
	case srcInst && dstInst:
		switch relation {
		case "scrape":
			return ClassA2Scrape, nil
		case "remote_write":
			return "a3_remote_write", nil
		case "query", "datasource":
			return "a4_query", nil
		case "dispatch", "notify", "notifies", "notifier":
			return "a4_dispatch", nil
		}
	}
	return "unclassified", nil
}

// unsupportedNote 边类不可下钻的如实注记（DESIGN §4.6 冻结口径引文）。
func unsupportedNote(class string) string {
	switch class {
	case "a3_remote_write":
		return "A3 remote write 边：primary=A3-2 VM 侧数据到达新鲜度，来源标签未定型前边只许显未知" +
			"（DESIGN §4.6）；A3-4 发送端失败计数各版本口径不一待核——暂无已核定可下钻序列，如实拒绝，不编曲线。"
	case "a4_query":
		return "A4 查询边：A4-4 规则评估状态/A4-5 耗时/A4-6 告警投递均为待核口径（DESIGN §4.6）——" +
			"暂无已核定可下钻序列，如实拒绝，不编曲线。"
	case "a4_dispatch":
		return "A4-6 告警产出与投递为待核口径（DESIGN §4.6）——暂无已核定可下钻序列，如实拒绝，不编曲线。"
	default:
		return "该边类（含 A5 平台下发边=平台库信号非 MetricsQL、config_ref 依赖边=无数据面信号）" +
			"无已核定可下钻序列（DESIGN §4.6）——如实拒绝，不编曲线。"
	}
}

// ---- 出参 ----

type SeriesPoint struct {
	TS int64   `json:"ts"`
	V  float64 `json:"v"`
}

type SeriesStream struct {
	Labels map[string]string `json:"labels"`
	Points []SeriesPoint     `json:"points"`
}

type SeriesOut struct {
	Role        string         `json:"role"`
	MetricKey   string         `json:"metric_key"`
	Unit        string         `json:"unit,omitempty"`
	SourceTable string         `json:"source_table,omitempty"`
	Verified    int            `json:"verified"`
	Query       string         `json:"query"`
	Note        string         `json:"note,omitempty"`
	Streams     []SeriesStream `json:"streams"`
}

type EndpointOut struct {
	NodeID       int64  `json:"node_id"`
	Kind         string `json:"kind"`
	Ref          string `json:"ref"`
	Label        string `json:"label"`
	ComponentKey string `json:"component_key,omitempty"`
	InstanceName string `json:"instance_name,omitempty"`
	Endpoint     string `json:"endpoint,omitempty"`
	DeviceID     int64  `json:"device_id,omitempty"`
	DeviceName   string `json:"device_name,omitempty"`
}

type EdgeSeriesOut struct {
	Edge        *model.GraphEdge `json:"edge"`
	EdgeClass   string           `json:"edge_class"`
	Relation    string           `json:"relation"`
	Src         EndpointOut      `json:"src"`
	Dst         EndpointOut      `json:"dst"`
	VMEndpoint  string           `json:"vm_endpoint"`
	Window      map[string]any   `json:"window"`
	Series      []SeriesOut      `json:"series"`
	SeriesCount int              `json:"series_count"`
	Note        string           `json:"note,omitempty"`
}

// ---- 服务 ----

// EdgeSeriesService 边曲线取数（#10）。与 L1 下钻同口径：后端代理查 VM，前端零查询语句。
type EdgeSeriesService struct {
	DB     *repo.DB
	VMBase string       // 非空=直用（测试注入）；空=按库内 victoria-metrics 实例解析
	HTTP   *http.Client // nil=默认（30s 熔断，DESIGN §4.2 #9）
	Now    func() time.Time
}

func (s *EdgeSeriesService) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *EdgeSeriesService) client() *http.Client {
	if s.HTTP != nil {
		return s.HTTP
	}
	return &http.Client{Timeout: vmQueryTimeout}
}

// Series 主流程：边 → 边类 → 派生查询 → VM 实查 → 曲线。错误一律 EdgeSeriesError 显形。
func (s *EdgeSeriesService) Series(ctx context.Context, edgeID int64, w SeriesWindow) (*EdgeSeriesOut, error) {
	e, err := s.DB.GetEdge(edgeID)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, edgeSeriesErrf(404, "not_found", "边不存在（id=%d）", edgeID)
	}
	src, dst, err := s.edgeEndpoints(e)
	if err != nil {
		return nil, err
	}

	class, clsErr := classifyEdge(src.Node, dst.Node, e.Relation)
	if clsErr != nil {
		return nil, clsErr
	}
	// 派生变量与信号组：A2 按作业族过滤标签（a2SeriesFilter）；A1 按设备 id。
	// 变量缺位=422（禁拼出全局无过滤查询）。
	var specs []SeriesSpec
	vars := map[string]string{}
	switch class {
	case ClassA2Scrape:
		// 被抓目标=非 vmagent 一侧（A2 语义 vmagent→exporter；两端均非/均是 vmagent 时按 dst 如实处理）。
		tgt := dst
		if dst.Inst != nil && dst.Inst.ComponentKey == "vmagent" &&
			!(src.Inst != nil && src.Inst.ComponentKey == "vmagent") {
			tgt = src
		}
		label, value, ferr := a2SeriesFilter(tgt.Inst)
		if ferr != nil {
			return nil, ferr
		}
		vars["a2_value"] = value
		specs = specsForA2(label)
	case ClassA1SnmpCollect:
		var ok bool
		if specs, ok = specsForEdgeClass(class); !ok {
			return nil, edgeSeriesErrf(422, "edge_series_unsupported",
				"边类 %s 无已核定可下钻序列：%s", class, unsupportedNote(class))
		}
		dev := src.Device
		id := int64(0)
		if dev != nil {
			id = dev.ID
		} else {
			id = dst.Device.ID
		}
		vars["device_id"] = strconv.FormatInt(id, 10)
	default:
		return nil, edgeSeriesErrf(422, "edge_series_unsupported",
			"边 id=%d（%s→%s，relation=%s，边类 %s）暂无可下钻序列：%s",
			edgeID, src.Node.Label, dst.Node.Label, e.Relation, class, unsupportedNote(class))
	}

	vmBase, err := s.vmBase()
	if err != nil {
		return nil, err
	}

	out := &EdgeSeriesOut{
		Edge:       e,
		EdgeClass:  class,
		Relation:   e.Relation,
		Src:        src.Out,
		Dst:        dst.Out,
		VMEndpoint: vmBase,
		Window: map[string]any{
			"from": w.From, "to": w.To, "step_sec": w.Step,
			"points_cap_per_query": MaxPointsPerQuery,
		},
		Series: []SeriesOut{},
	}
	totalStreams := 0
	for _, spec := range specs {
		query := renderTemplate(spec.QueryTpl, vars)
		if query == "" {
			return nil, edgeSeriesErrf(500, "derive_error", "查询模板渲染失败（模板=%q）", spec.QueryTpl)
		}
		streams, qerr := s.queryRange(ctx, vmBase, query, w)
		if qerr != nil {
			// VM 不可达/坏响应：诚实错误上抛，绝不以空序列冒充（任务红线）。
			return nil, qerr
		}
		so := SeriesOut{
			Role: spec.Role, MetricKey: spec.MetricKey, Unit: spec.Unit,
			SourceTable: spec.SourceTable, Verified: spec.Verified,
			Query: query, Note: spec.Note,
			Streams: streams,
		}
		if len(streams) == 0 {
			so.Note = strings.TrimSpace(spec.Note + "；窗口内无样本（真实空态：该指标可能未采集或待核口径未启用，非失败冒充）")
		}
		totalStreams += len(streams)
		out.Series = append(out.Series, so)
	}
	out.SeriesCount = totalStreams
	if totalStreams == 0 {
		out.Note = "VM 查询成功、窗口内零序列（如实空态，非失败冒充）：确认 VM 内确无该边信号或窗口选错"
	}
	return out, nil
}

type edgeEndpoint struct {
	Node         *model.GraphNode
	Out          EndpointOut
	Inst         *model.ComponentInstance
	InstEndpoint string
	Device       *model.Device
}

// edgeEndpoints 解析边两端节点及其实体（组件实例端点 / 设备档案）。
func (s *EdgeSeriesService) edgeEndpoints(e *model.GraphEdge) (src, dst *edgeEndpoint, err error) {
	src, err = s.endpoint(e.SrcNodeID)
	if err != nil {
		return nil, nil, err
	}
	dst, err = s.endpoint(e.DstNodeID)
	if err != nil {
		return nil, nil, err
	}
	return src, dst, nil
}

func (s *EdgeSeriesService) endpoint(nodeID int64) (*edgeEndpoint, error) {
	n, err := s.DB.GetNode(nodeID)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, edgeSeriesErrf(404, "not_found", "边端点节点缺失（node_id=%d，图数据不完整）", nodeID)
	}
	ep := &edgeEndpoint{Node: n, Out: EndpointOut{NodeID: n.ID, Kind: n.Kind, Ref: n.RefID, Label: n.Label}}
	switch n.Kind {
	case "component_instance":
		refID := strings.TrimPrefix(n.RefID, "component_instance:")
		id, perr := strconv.ParseInt(refID, 10, 64)
		if perr != nil {
			return nil, edgeSeriesErrf(500, "ref_invalid", "实例节点 ref 非法（%q）", n.RefID)
		}
		inst, ierr := s.DB.GetInstanceByID(id)
		if ierr != nil {
			return nil, ierr
		}
		if inst == nil {
			return nil, edgeSeriesErrf(404, "not_found", "边端点实例不在库（ref=%q，图数据不完整）", n.RefID)
		}
		ep.Inst = inst
		ep.Out.ComponentKey = inst.ComponentKey
		ep.Out.InstanceName = inst.Name
		h, herr := s.DB.GetHost(inst.HostID)
		if herr != nil {
			return nil, herr
		}
		if h == nil {
			return nil, edgeSeriesErrf(404, "not_found", "实例主机档案不在库（host_id=%d，图数据不完整）", inst.HostID)
		}
		// 端点指向覆盖优先（endpoints 线：repo.OverrideForInstance 唯一入口）；无覆盖=现口径
		// 派生（mgmt_ip+注册表数据面首口）。
		if p, oerr := s.DB.OverrideForInstance(inst.HostID, inst.ID, inst.ComponentKey); oerr != nil {
			return nil, oerr
		} else if p != nil {
			ep.InstEndpoint = p.Endpoint
			ep.Out.Endpoint = p.Endpoint
			return ep, nil
		}
		port, perr := s.componentPort(inst.ComponentKey)
		if perr != nil {
			return nil, perr
		}
		if h.MgmtIP == "" || port == 0 {
			return ep, nil // 端点缺位如实留空；派生处按边类决定是否致命
		}
		ep.InstEndpoint = fmt.Sprintf("%s:%d", h.MgmtIP, port)
		ep.Out.Endpoint = ep.InstEndpoint
	case "device":
		refID := strings.TrimPrefix(n.RefID, "device:")
		id, perr := strconv.ParseInt(refID, 10, 64)
		if perr != nil {
			return nil, edgeSeriesErrf(500, "ref_invalid", "设备节点 ref 非法（%q）", n.RefID)
		}
		dev, derr := s.DB.GetDeviceByID(id)
		if derr != nil {
			return nil, derr
		}
		if dev == nil {
			return nil, edgeSeriesErrf(404, "not_found", "边端点设备不在库（ref=%q，图数据不完整）", n.RefID)
		}
		ep.Device = dev
		ep.Out.DeviceID = dev.ID
		ep.Out.DeviceName = dev.Name
	}
	return ep, nil
}

// componentPort 组件数据面端口：注册表 ports 首条（与探活口同源的 http 口）。
func (s *EdgeSeriesService) componentPort(key string) (int, error) {
	comp, err := s.DB.GetComponentByKey(key)
	if err != nil {
		return 0, err
	}
	if comp == nil {
		return 0, edgeSeriesErrf(404, "not_found", "组件注册表缺 %q（图端点无从解析数据面端口）", key)
	}
	for _, p := range comp.Ports {
		if p.Port > 0 {
			return p.Port, nil
		}
	}
	return 0, nil
}

// vmBase 数据面端点：显式注入优先；否则按库内 victoria-metrics 实例（running 优先）→
// 指向覆盖（endpoints 线：repo.OverrideForInstance 唯一入口）优先，无覆盖=主机 mgmt_ip +
// 注册表端口（缺位兜底官方缺省 8428）——与合成引擎同口径。
func (s *EdgeSeriesService) vmBase() (string, error) {
	if s.VMBase != "" {
		return s.VMBase, nil
	}
	insts, err := s.DB.ListInstances()
	if err != nil {
		return "", err
	}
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
		return "", edgeSeriesErrf(502, "vm_unreachable",
			"VM 不可达：库内无 victoria-metrics 实例（数据面后端未登记）——无法查曲线，如实拒绝，不编序列")
	}
	h, err := s.DB.GetHost(pick.HostID)
	if err != nil {
		return "", err
	}
	if h == nil {
		return "", edgeSeriesErrf(502, "vm_unreachable",
			"VM 不可达：victoria-metrics 实例主机档案不在库，端点无从解析——如实拒绝，不编序列")
	}
	// 端点指向覆盖优先（endpoints 线）。
	if p, oerr := s.DB.OverrideForInstance(pick.HostID, pick.ID, "victoria-metrics"); oerr != nil {
		return "", oerr
	} else if p != nil {
		return "http://" + p.Endpoint, nil
	}
	port, err := s.componentPort("victoria-metrics")
	if err != nil {
		return "", err
	}
	if port == 0 {
		port = 8428
	}
	if h.MgmtIP == "" {
		return "", edgeSeriesErrf(502, "vm_unreachable",
			"VM 不可达：主机 mgmt_ip 缺位，端点无从解析——如实拒绝，不编序列")
	}
	return fmt.Sprintf("http://%s:%d", h.MgmtIP, port), nil
}

// renderTemplate 服务端模板渲染：{{instance}}/{{device_id}} 替换；值须过白名单（防注入进查询面）。
func renderTemplate(tpl string, vars map[string]string) string {
	out := tpl
	for k, v := range vars {
		if !endpointSafeRe.MatchString(v) {
			return ""
		}
		out = strings.ReplaceAll(out, "{{"+k+"}}", v)
	}
	if strings.Contains(out, "{{") {
		return "" // 未解析占位残留=模板与边类不匹配，禁带病出查
	}
	return out
}

// ---- VM 客户端（/api/v1/query_range；最小面，错误一律显形）----

type vmRangeResp struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Values [][]any           `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

func (s *EdgeSeriesService) queryRange(ctx context.Context, base, query string, w SeriesWindow) ([]SeriesStream, error) {
	q := url.Values{}
	q.Set("query", query)
	q.Set("start", strconv.FormatInt(w.From, 10))
	q.Set("end", strconv.FormatInt(w.To, 10))
	q.Set("step", strconv.FormatInt(w.Step, 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/query_range?"+q.Encode(), nil)
	if err != nil {
		return nil, edgeSeriesErrf(502, "vm_unreachable", "VM 查询构造失败：%v", err)
	}
	resp, err := s.client().Do(req)
	if err != nil {
		return nil, edgeSeriesErrf(502, "vm_unreachable",
			"VM 不可达（%s/api/v1/query_range：%v）——诚实失败，不编空序列冒充", base, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, edgeSeriesErrf(502, "vm_unreachable",
			"VM 查询失败：http_code=%d（%s/api/v1/query_range）——诚实失败，不编空序列冒充",
			resp.StatusCode, base)
	}
	var out vmRangeResp
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, edgeSeriesErrf(502, "vm_unreachable",
			"VM 响应解析失败：%v——诚实失败，不编空序列冒充", err)
	}
	if out.Status != "success" {
		return nil, edgeSeriesErrf(502, "vm_unreachable",
			"VM 查询返回 status=%s——诚实失败，不编空序列冒充", out.Status)
	}
	streams := make([]SeriesStream, 0, len(out.Data.Result))
	for _, r := range out.Data.Result {
		st := SeriesStream{Labels: r.Metric, Points: make([]SeriesPoint, 0, len(r.Values))}
		for _, p := range r.Values {
			ts, val := vmPoint(p)
			st.Points = append(st.Points, SeriesPoint{TS: ts, V: val})
		}
		sort.Slice(st.Points, func(i, j int) bool { return st.Points[i].TS < st.Points[j].TS })
		streams = append(streams, st)
	}
	return streams, nil
}

func vmPoint(p []any) (int64, float64) {
	var ts int64
	var val float64
	if len(p) > 0 {
		if f, ok := p[0].(float64); ok {
			ts = int64(f)
		} else if str, ok := p[0].(string); ok {
			ts, _ = strconv.ParseInt(str, 10, 64)
		}
	}
	if len(p) > 1 {
		if str, ok := p[1].(string); ok {
			val, _ = strconv.ParseFloat(str, 64)
		} else if f, ok := p[1].(float64); ok {
			val = f
		}
	}
	return ts, val
}
