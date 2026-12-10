// panel_builder_v2.go —— 面板构建器改版接口（第四包件一，2026-11-27）。
//
//   GET  /api/panel-builder/objects   对象清单：设备台账（名＋IP＋状态）＋已部署组件实例，两种模式统一勾选
//   POST /api/panel-builder/tree      指标三级树：组件（MIB 模块 / 组件 job）→ 功能面 → 指标；数据源实查
//   POST /api/panel-builder/compose   勾选即出图：判型（基数→性质）＋两行标题＋阈值＋预览数据一次返回
//
// 口径：PromQL 全部由平台按数据源实查到的真实指标名与标签现拼，不写死；MIB 解析直出为默认路径，
// panelgen 映射表与指标字典只做增强（中文名/图型/单位），未映射不挡出图；没数据如实标无数据，
// 下发闸（handleDispatchPanelBuild）照旧逐面板验数据、空图拦截。旧三个接口（catalog/assemble/
// preview）保持原样不删，向后兼容。
package api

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
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/mibsvc"
	"mibui-fusion/backend/internal/service/panelgen"
)

// ---------- 对象清单 ----------

type pbObject struct {
	Kind         string `json:"kind"` // device|instance
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	IP           string `json:"ip"`
	Status       string `json:"status"`
	ComponentKey string `json:"component_key,omitempty"`
	HostName     string `json:"host_name,omitempty"`
	Vendor       string `json:"vendor,omitempty"`
	Model        string `json:"model,omitempty"`
	DeviceType   string `json:"device_type,omitempty"` // 设备类型（对象类型图标分派，前端按此选图标）
	IntervalSec  int    `json:"-"`
}

func (s *Server) pbLoadObjects() ([]pbObject, []pbObject, error) {
	devs, err := s.DB.ListDevicesFull()
	if err != nil {
		return nil, nil, err
	}
	devOut := make([]pbObject, 0, len(devs))
	for _, d := range devs {
		iv := 0
		if d.CollectIntervalSec != nil {
			iv = *d.CollectIntervalSec
		}
		devOut = append(devOut, pbObject{Kind: "device", ID: d.ID, Name: d.Name, IP: d.MgmtIP, Status: d.Status,
			Vendor: d.Vendor, Model: d.Model, DeviceType: d.DeviceType, IntervalSec: iv})
	}
	insts, err := s.DB.ListInstances()
	if err != nil {
		return nil, nil, err
	}
	hostIP := map[int64]string{}
	instOut := make([]pbObject, 0, len(insts))
	for _, in := range insts {
		if in.Status == model.InstanceUndeployed {
			continue
		}
		ip, ok := hostIP[in.HostID]
		if !ok {
			if h, herr := s.DB.GetHost(in.HostID); herr == nil && h != nil {
				ip = h.MgmtIP
			}
			hostIP[in.HostID] = ip
		}
		instOut = append(instOut, pbObject{Kind: "instance", ID: in.ID, Name: in.ComponentKey + "@" + in.HostName,
			IP: ip, Status: in.Status, ComponentKey: in.ComponentKey, HostName: in.HostName})
	}
	sort.Slice(devOut, func(i, j int) bool { return devOut[i].Name < devOut[j].Name })
	sort.Slice(instOut, func(i, j int) bool { return instOut[i].Name < instOut[j].Name })
	return devOut, instOut, nil
}

// handlePanelBuilderObjects GET /api/panel-builder/objects
func (s *Server) handlePanelBuilderObjects(c *gin.Context) {
	devs, insts, err := s.pbLoadObjects()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"devices": devs, "instances": insts}})
}

type pbObjectRef struct {
	Kind string `json:"kind"`
	ID   int64  `json:"id"`
}

// pbResolve 选中对象 → 设备与实例两组（按清单原样，不存在的 id 丢弃）。
func (s *Server) pbResolve(refs []pbObjectRef) (devs, insts []pbObject, err error) {
	allD, allI, err := s.pbLoadObjects()
	if err != nil {
		return nil, nil, err
	}
	want := map[string]bool{}
	for _, r := range refs {
		want[fmt.Sprintf("%s:%d", r.Kind, r.ID)] = true
	}
	for _, d := range allD {
		if want["device:"+strconv.FormatInt(d.ID, 10)] {
			devs = append(devs, d)
		}
	}
	for _, i := range allI {
		if want["instance:"+strconv.FormatInt(i.ID, 10)] {
			insts = append(insts, i)
		}
	}
	return devs, insts, nil
}

// promStrEsc PromQL 双引号串内转义（反斜杠与引号）。
func promStrEsc(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`)
}

// deviceSelector 设备选择器（device_id 为采集面 6.3.2 契约标签）。
func deviceSelector(devs []pbObject) string {
	if len(devs) == 1 {
		return fmt.Sprintf(`device_id="%d"`, devs[0].ID)
	}
	ids := make([]string, 0, len(devs))
	for _, d := range devs {
		ids = append(ids, strconv.FormatInt(d.ID, 10))
	}
	return fmt.Sprintf(`device_id=~"%s"`, strings.Join(ids, "|"))
}

// instanceSelector 组件实例选择器：instance 标签按主机 IP 匹配（端口任意）。
func instanceSelector(insts []pbObject) string {
	seen := map[string]bool{}
	ips := []string{}
	for _, in := range insts {
		if in.IP == "" || seen[in.IP] {
			continue
		}
		seen[in.IP] = true
		ips = append(ips, regexp.QuoteMeta(in.IP))
	}
	if len(ips) == 0 {
		return ""
	}
	return fmt.Sprintf(`instance=~"%s"`, promStrEsc("("+strings.Join(ips, "|")+")(:[0-9]+)?"))
}

// ---------- MIB 对象索引（名 → 解析事实；缓存按包集合签名失效） ----------

type mibFact struct {
	Module string
	Node   mibsvc.TreeNode
	Table  string
}

var (
	mibIdxMu  sync.Mutex
	mibIdxSig string
	mibIdx    map[string]mibFact
	mibIdxMod map[string][]mibFact
)

func (s *Server) mibObjectIndex() (map[string]mibFact, map[string][]mibFact) {
	if s.MIB == nil {
		return map[string]mibFact{}, map[string][]mibFact{}
	}
	pkgs, err := s.DB.ListMibPackages(model.MibCompileVerified, "", "")
	if err != nil {
		return map[string]mibFact{}, map[string][]mibFact{}
	}
	type modSrc struct{ name, dir string }
	mods := []modSrc{}
	sigParts := []string{}
	for _, p := range pkgs {
		if p.FilePath == nil || p.Enabled == 0 {
			continue
		}
		names, perr := s.MIB.PackageModules(*p.FilePath)
		if perr != nil {
			continue
		}
		sigParts = append(sigParts, fmt.Sprintf("%d", p.ID))
		for _, n := range names {
			mods = append(mods, modSrc{n, *p.FilePath})
		}
	}
	presets, _ := s.MIB.PresetModules()
	for _, n := range presets {
		mods = append(mods, modSrc{n, s.MIB.SeedDir})
	}
	sort.Strings(sigParts)
	sig := strings.Join(sigParts, ",") + fmt.Sprintf("|%d", len(mods))
	mibIdxMu.Lock()
	defer mibIdxMu.Unlock()
	if mibIdx != nil && sig == mibIdxSig {
		return mibIdx, mibIdxMod
	}
	idx := map[string]mibFact{}
	byMod := map[string][]mibFact{}
	for _, m := range mods {
		nodes, ok, berr := s.MIB.BuildModuleTree(m.name, nil)
		if berr != nil || !ok {
			continue
		}
		byOID := make(map[string]mibsvc.TreeNode, len(nodes))
		for _, n := range nodes {
			byOID[n.OID] = n
		}
		for _, n := range nodes {
			if n.Kind != "scalar" && n.Kind != "column" {
				continue
			}
			table := ""
			if n.Kind == "column" {
				if row, ok := byOID[parentOID(n.OID)]; ok {
					if tb, ok := byOID[parentOID(row.OID)]; ok {
						table = tb.Name
					}
				}
			}
			f := mibFact{Module: m.name, Node: n, Table: table}
			if _, dup := idx[n.Name]; !dup {
				idx[n.Name] = f
			}
			byMod[m.name] = append(byMod[m.name], f)
		}
	}
	mibIdx, mibIdxMod, mibIdxSig = idx, byMod, sig
	return idx, byMod
}

func parentOID(oid string) string {
	if i := strings.LastIndex(oid, "."); i > 0 {
		return oid[:i]
	}
	return ""
}

// plottableSyntax 可出图的 MIB 类型（数值/计数/枚举/时间）；字符串、地址、OID 类不出图。
func plottableSyntax(syntax string, enum map[int64]string) bool {
	if len(enum) > 0 {
		return true
	}
	l := strings.ToLower(syntax)
	for _, bad := range []string{"string", "octet", "address", "object identifier", "objectidentifier", "physaddress", "macaddress", "bits", "dateandtime", "inetaddress"} {
		if strings.Contains(l, bad) {
			return false
		}
	}
	for _, good := range []string{"integer", "counter", "gauge", "unsigned", "timeticks", "truthvalue", "float"} {
		if strings.Contains(l, good) {
			return true
		}
	}
	return false
}

// ---------- 语义增强：panelgen 映射表 ＋ 指标字典 ＋ 组件常用指标 ----------

var componentSemantic = map[string][2]string{
	"up":                            {"在线", "Up"},
	"process_cpu_seconds_total":     {"进程 CPU 占用", "Process CPU"},
	"process_resident_memory_bytes": {"常驻内存", "Resident memory"},
	"process_open_fds":              {"打开文件数", "Open file descriptors"},
	"go_goroutines":                 {"协程数", "Goroutines"},
	"go_memstats_heap_inuse_bytes":  {"堆内存占用", "Heap in use"},
	"vm_rows_inserted_total":        {"写入行数", "Rows inserted"},
	"vm_data_size_bytes":            {"存储占用", "Data size"},
	"vm_http_requests_total":        {"HTTP 请求数", "HTTP requests"},
	"vmagent_remotewrite_requests_total": {"remote_write 请求", "Remote write requests"},
	"vm_promscrape_targets":         {"抓取目标数", "Scrape targets"},
	"vmalert_alerts_sent_total":     {"告警发送数", "Alerts sent"},
	"prometheus_tsdb_head_series":   {"头部序列数", "Head series"},
	"scrape_duration_seconds":       {"抓取耗时", "Scrape duration"},
	"scrape_samples_scraped":        {"抓取样本数", "Samples scraped"},
	"snmp_scrape_duration_seconds":  {"SNMP 采集耗时", "SNMP scrape duration"},
	"snmp_scrape_pdus_returned":     {"SNMP 返回 PDU 数", "SNMP PDUs returned"},
}

type pbEnhance struct {
	zh, en string
	mapped bool
	m      *panelgen.Mapping
}

func (s *Server) pbEnhancer() func(name string) pbEnhance {
	dict := map[string]string{}
	if rows, err := s.DB.ListMetricDictionary(); err == nil {
		for _, r := range rows {
			if r.Name != "" {
				dict[r.MetricKey] = r.Name
			}
		}
	}
	return func(name string) pbEnhance {
		e := pbEnhance{}
		if m, ok := panelgen.Lookup(name); ok {
			e.zh, e.mapped, e.m = m.Title, true, m
		} else if v, ok := componentSemantic[name]; ok {
			e.zh, e.en, e.mapped = v[0], v[1], true
		} else if v, ok := dict[name]; ok && v != name {
			e.zh, e.mapped = v, true
		}
		return e
	}
}

// ---------- 指标三级树 ----------

type pbTreeMetric struct {
	Source      string `json:"source"` // snmp|component
	Metric      string `json:"metric"`
	Job         string `json:"job,omitempty"`
	Module      string `json:"module,omitempty"`
	NameZh      string `json:"name_zh"`
	NameEn      string `json:"name_en"`
	Syntax      string `json:"syntax,omitempty"`
	Unit        string `json:"unit,omitempty"`
	Description string `json:"description,omitempty"`
	Mapped      bool   `json:"mapped"`
	HasData     bool   `json:"has_data"`
	Viz         string `json:"viz"`    // 单机形态图型标记（勾选后按真实基数再判）
	Nature      string `json:"nature"` // percent|counter|capacity|status|gauge
}

type pbTreeFacet struct {
	Key     string         `json:"key"`
	NameZh  string         `json:"name_zh"`
	NameEn  string         `json:"name_en"`
	Metrics []pbTreeMetric `json:"metrics"`
}

type pbTreeComponent struct {
	Key    string        `json:"key"`
	Source string        `json:"source"`
	NameZh string        `json:"name_zh"`
	NameEn string        `json:"name_en"`
	Facets []pbTreeFacet `json:"facets"`
}

func vizHint(c panelgen.Classified, enum map[int64]string) string {
	parts := panelgen.Parts(panelgen.LayoutSingle, c, "x", enum)
	if len(parts) == 0 {
		return string(panelgen.VizTimeseries)
	}
	return string(parts[0].Viz)
}

var scrapeInternal = regexp.MustCompile(`^(up|scrape_.*|snmp_scrape_.*|snmp_packet.*|snmp_request.*|snmp_unexpected.*)$`)

// handlePanelBuilderTree POST /api/panel-builder/tree {datasource_id, objects, include_uncollected}
func (s *Server) handlePanelBuilderTree(c *gin.Context) {
	var req struct {
		DatasourceID       int64         `json:"datasource_id"`
		Objects            []pbObjectRef `json:"objects"`
		IncludeUncollected bool          `json:"include_uncollected"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.DatasourceID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "datasource_id 必填"})
		return
	}
	ds := s.builderDatasource(c, req.DatasourceID)
	if ds == nil {
		return
	}
	devs, insts, err := s.pbResolve(req.Objects)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	if a, ok := s.dsAuthFor(ds); ok {
		ctx = withDSAuth(ctx, a)
	}
	enh := s.pbEnhancer()
	comps := []pbTreeComponent{}
	notes := []string{}

	// SNMP 设备：组件=MIB 模块
	if len(devs) > 0 {
		names, err := dsLabelValues(ctx, ds.BaseURL, "__name__", "{"+deviceSelector(devs)+"}")
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "数据源不可达：" + err.Error()})
			return
		}
		idx, byMod := s.mibObjectIndex()
		modules := map[string]map[string][]pbTreeMetric{}
		have := map[string]bool{}
		add := func(mod, facet string, m pbTreeMetric) {
			if modules[mod] == nil {
				modules[mod] = map[string][]pbTreeMetric{}
			}
			modules[mod][facet] = append(modules[mod][facet], m)
		}
		for _, n := range names {
			have[n] = true
			e := enh(n)
			info := panelgen.MetricInfo{Name: n, SemanticZh: e.zh, SemanticEn: e.en}
			mod, table := "", ""
			if f, ok := idx[n]; ok {
				info.Syntax, info.MIBUnit, info.Enum, info.Description = f.Node.Syntax, f.Node.Unit, f.Node.Enum, f.Node.Description
				mod, table = f.Module, f.Table
			}
			if e.m != nil {
				if len(info.Enum) == 0 && len(e.m.Enum) > 0 {
					info.Enum = e.m.Enum
				}
				if info.Syntax == "" {
					info.Syntax = e.m.Syntax // 映射表登记的 SYNTAX（MIB 未导入时的增强）
				}
			}
			if mod == "" {
				if scrapeInternal.MatchString(n) {
					mod = "_scrape"
				} else {
					mod = "_unparsed"
				}
			}
			cl := panelgen.Classify(info)
			add(mod, panelgen.FacetOf(n, table), pbTreeMetric{
				Source: "snmp", Metric: n, Module: mod, NameZh: panelgen.SemanticName(info, "zh"), NameEn: panelgen.SemanticName(info, "en"),
				Syntax: info.Syntax, Unit: info.MIBUnit, Description: info.Description, Mapped: e.mapped, HasData: true,
				Viz: vizHint(cl, info.Enum), Nature: string(cl.Nature),
			})
		}
		if req.IncludeUncollected {
			for mod := range modules {
				for _, f := range byMod[mod] {
					if have[f.Node.Name] || !plottableSyntax(f.Node.Syntax, f.Node.Enum) || f.Node.Access == "not-accessible" {
						continue
					}
					e := enh(f.Node.Name)
					info := panelgen.MetricInfo{Name: f.Node.Name, Syntax: f.Node.Syntax, MIBUnit: f.Node.Unit, Enum: f.Node.Enum,
						Description: f.Node.Description, SemanticZh: e.zh, SemanticEn: e.en}
					cl := panelgen.Classify(info)
					add(mod, panelgen.FacetOf(f.Node.Name, f.Table), pbTreeMetric{
						Source: "snmp", Metric: f.Node.Name, Module: mod, NameZh: panelgen.SemanticName(info, "zh"),
						NameEn: panelgen.SemanticName(info, "en"), Syntax: info.Syntax, Unit: info.MIBUnit,
						Description: info.Description, Mapped: e.mapped, HasData: false, Viz: vizHint(cl, info.Enum), Nature: string(cl.Nature),
					})
				}
			}
		}
		modKeys := make([]string, 0, len(modules))
		for k := range modules {
			modKeys = append(modKeys, k)
		}
		sort.Slice(modKeys, func(i, j int) bool {
			ri, rj := strings.HasPrefix(modKeys[i], "_"), strings.HasPrefix(modKeys[j], "_")
			if ri != rj {
				return !ri
			}
			return modKeys[i] < modKeys[j]
		})
		for _, mk := range modKeys {
			zh, en := mk, mk
			switch mk {
			case "_scrape":
				zh, en = "采集状态", "Scrape status"
			case "_unparsed":
				zh, en = "未匹配到已导入 MIB", "Not in imported MIBs"
			}
			comps = append(comps, pbTreeComponent{Key: "snmp:" + mk, Source: "snmp", NameZh: zh, NameEn: en, Facets: buildFacets(modules[mk])})
		}
		if len(names) == 0 {
			notes = append(notes, "所选设备在该数据源中没有任何序列（device_id 标签无匹配）：设备未采集或数据未写入该数据源")
		}
	}

	// 组件实例：组件=job
	if len(insts) > 0 {
		sel := instanceSelector(insts)
		if sel == "" {
			notes = append(notes, "所选组件实例的主机无管理 IP，无法按 instance 标签匹配")
		} else {
			jobs, err := dsLabelValues(ctx, ds.BaseURL, "job", "{"+sel+"}")
			if err != nil {
				c.JSON(http.StatusBadGateway, gin.H{"error": "数据源不可达：" + err.Error()})
				return
			}
			sort.Strings(jobs)
			for _, job := range jobs {
				if strings.HasPrefix(job, "snmp-dev-") {
					continue // SNMP 设备抓取任务归设备侧，不在组件侧重复列
				}
				names, err := dsLabelValues(ctx, ds.BaseURL, "__name__", fmt.Sprintf(`{job="%s",%s}`, promStrEsc(job), sel))
				if err != nil {
					c.JSON(http.StatusBadGateway, gin.H{"error": "数据源不可达：" + err.Error()})
					return
				}
				facets := map[string][]pbTreeMetric{}
				for _, n := range foldHistograms(names) {
					base, hist := strings.TrimSuffix(n, "_bucket"), strings.HasSuffix(n, "_bucket")
					e := enh(base)
					info := panelgen.MetricInfo{Name: base, Histogram: hist, SemanticZh: e.zh, SemanticEn: e.en}
					cl := panelgen.Classify(info)
					fk := panelgen.FacetOf(base, "")
					if fk == "other" {
						if i := strings.Index(base, "_"); i > 0 {
							fk = "prefix:" + base[:i]
						}
					}
					zh, en := panelgen.SemanticName(info, "zh"), panelgen.SemanticName(info, "en")
					if hist {
						zh, en = zh+"（分布 p95）", en+" (p95)"
					}
					facets[fk] = append(facets[fk], pbTreeMetric{Source: "component", Metric: n, Job: job, NameZh: zh, NameEn: en,
						Mapped: e.mapped, HasData: true, Viz: vizHint(cl, nil), Nature: string(cl.Nature)})
				}
				comps = append(comps, pbTreeComponent{Key: "job:" + job, Source: "component", NameZh: job, NameEn: job, Facets: buildFacets(facets)})
			}
			if len(jobs) == 0 {
				notes = append(notes, "所选组件实例在该数据源中没有序列（instance 标签按主机 IP 无匹配）：组件自身 /metrics 未被抓取进该数据源")
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"components": comps, "notes": notes}})
}

// foldHistograms 直方图族折叠：有 X_bucket 时 X_sum/X_count 不再单列（同指标多条重复的根因之一）。
func foldHistograms(names []string) []string {
	set := map[string]bool{}
	for _, n := range names {
		set[n] = true
	}
	out := []string{}
	for _, n := range names {
		if strings.HasSuffix(n, "_sum") && set[strings.TrimSuffix(n, "_sum")+"_bucket"] {
			continue
		}
		if strings.HasSuffix(n, "_count") && set[strings.TrimSuffix(n, "_count")+"_bucket"] {
			continue
		}
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func buildFacets(m map[string][]pbTreeMetric) []pbTreeFacet {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		oi, oj := panelgen.FacetOrder(keys[i]), panelgen.FacetOrder(keys[j])
		if oi != oj {
			return oi < oj
		}
		return keys[i] < keys[j]
	})
	out := make([]pbTreeFacet, 0, len(keys))
	for _, k := range keys {
		ms := m[k]
		sort.Slice(ms, func(i, j int) bool {
			if ms[i].HasData != ms[j].HasData {
				return ms[i].HasData
			}
			return ms[i].Metric < ms[j].Metric
		})
		zh, en := panelgen.FacetName(k, "zh"), panelgen.FacetName(k, "en")
		if strings.HasPrefix(k, "prefix:") {
			zh, en = strings.TrimPrefix(k, "prefix:"), strings.TrimPrefix(k, "prefix:")
		}
		out = append(out, pbTreeFacet{Key: k, NameZh: zh, NameEn: en, Metrics: ms})
	}
	return out
}

// ---------- compose：勾选即出图 ----------

type pbPick struct {
	Source string `json:"source"`
	Metric string `json:"metric"`
	Job    string `json:"job"`
	Module string `json:"module"`
}

func dsInstant(ctx context.Context, base, query string) ([]dsSeries, error) {
	u := fmt.Sprintf("%s/api/v1/query?query=%s", strings.TrimRight(base, "/"), url.QueryEscape(query))
	body, err := dsGet(ctx, u)
	if err != nil {
		return nil, err
	}
	var r dsQueryResp
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("数据源查询响应解析失败：%w", err)
	}
	if r.Status != "success" {
		return nil, fmt.Errorf("数据源查询失败：%s", r.Error)
	}
	return r.Data.Result, nil
}

var standardLabels = map[string]bool{"__name__": true, "device_id": true, "module": true, "collector_instance": true,
	"job": true, "instance": true, "device": true, "obj": true}

// indexLabels 样本序列上除标准标签外的索引标签（if_name / hrStorageIndex …），按出现排序。
func indexLabels(series []dsSeries) []string {
	set := map[string]bool{}
	for _, s := range series {
		for k := range s.Metric {
			if !standardLabels[k] {
				set[k] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	if len(out) > 2 {
		out = out[:2]
	}
	return out
}

// withObjectLabel 给表达式加 obj 标签（设备名 / 实例名），图例与表格按对象名显示——
// 序列上只有 device_id 数字，名字由平台按台账补（label_replace，语句不外露）。
func withObjectLabel(expr string, objs []pbObject, srcLabel string) string {
	if len(objs) == 0 || len(objs) > 64 {
		return expr
	}
	out := expr
	for _, o := range objs {
		match := strconv.FormatInt(o.ID, 10)
		if srcLabel == "instance" {
			match = promStrEsc(regexp.QuoteMeta(o.IP) + "(:[0-9]+)?")
		}
		out = fmt.Sprintf(`label_replace(%s, "obj", "%s", "%s", "%s")`, out, promStrEsc(o.Name), srcLabel, match)
	}
	return out
}

type pbComposed struct {
	model.PanelDef
	Status      string                    `json:"status"` // ok|no_data|error
	Reason      string                    `json:"reason,omitempty"`
	Series      []dsSeries                `json:"series,omitempty"`
	SeriesTotal int                       `json:"series_total,omitempty"`
	Rows        []map[string]any          `json:"rows,omitempty"` // 即时值（状态色块/清单表格/大数字）
}

// handlePanelBuilderCompose POST /api/panel-builder/compose
// {datasource_id, objects, picks:[{source,metric,job,module}], range_minutes}
func (s *Server) handlePanelBuilderCompose(c *gin.Context) {
	var req struct {
		DatasourceID int64         `json:"datasource_id"`
		Objects      []pbObjectRef `json:"objects"`
		Picks        []pbPick      `json:"picks"`
		RangeMinutes int           `json:"range_minutes"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.DatasourceID <= 0 || len(req.Picks) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "datasource_id 与 picks 必填"})
		return
	}
	if len(req.Picks) > 60 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "一次最多 60 个指标"})
		return
	}
	ds := s.builderDatasource(c, req.DatasourceID)
	if ds == nil {
		return
	}
	devs, insts, err := s.pbResolve(req.Objects)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if req.RangeMinutes <= 0 || req.RangeMinutes > 24*60 {
		req.RangeMinutes = 60
	}
	end := time.Now().Unix()
	start := end - int64(req.RangeMinutes)*60
	step := int64(req.RangeMinutes) * 60 / 120
	if step < 15 {
		step = 15
	}
	ctx := c.Request.Context()
	if a, ok := s.dsAuthFor(ds); ok {
		ctx = withDSAuth(ctx, a)
	}
	idx, _ := s.mibObjectIndex()
	enh := s.pbEnhancer()
	out := []pbComposed{}
	for _, pk := range req.Picks {
		parts, perr := s.composePick(ctx, ds.BaseURL, pk, devs, insts, idx, enh)
		if perr != nil {
			out = append(out, pbComposed{PanelDef: model.PanelDef{Title: pk.Metric, Source: pk.Source, Metric: pk.Metric, GroupKey: pickKey(pk)},
				Status: "error", Reason: perr.Error()})
			continue
		}
		for _, p := range parts {
			cp := pbComposed{PanelDef: p}
			if p.Instant || p.Viz == string(panelgen.VizStat) || p.Viz == string(panelgen.VizGauge) {
				series, qerr := dsInstant(ctx, ds.BaseURL, p.PromQL)
				fillInstant(&cp, series, qerr)
			}
			if !p.Instant {
				series, qerr := dsRange(ctx, ds.BaseURL, p.PromQL, start, end, step)
				switch {
				case qerr != nil:
					cp.Status, cp.Reason = "error", qerr.Error()
				case len(series) == 0:
					cp.Status, cp.Reason = "no_data", "该时间窗内无序列：指标未被采集、或所选对象无匹配"
				default:
					if cp.Status == "" || cp.Status == "ok" {
						cp.Status = "ok"
					}
					cp.SeriesTotal = len(series)
					if len(series) > 10 {
						series = series[:10]
					}
					cp.Series = series
				}
			}
			out = append(out, cp)
		}
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"panels": out, "start": start, "end": end, "step": step}})
}

func fillInstant(cp *pbComposed, series []dsSeries, err error) {
	switch {
	case err != nil:
		cp.Status, cp.Reason = "error", err.Error()
	case len(series) == 0:
		cp.Status, cp.Reason = "no_data", "当前无数据：指标未被采集、或所选对象无匹配"
	default:
		cp.Status = "ok"
		rows := make([]map[string]any, 0, len(series))
		for i, s := range series {
			if i >= 50 {
				break
			}
			v := ""
			if len(s.Value) == 2 {
				v, _ = s.Value[1].(string)
			}
			rows = append(rows, map[string]any{"labels": s.Metric, "value": v})
		}
		cp.Rows = rows
		cp.SeriesTotal = len(series)
	}
}

func pickKey(pk pbPick) string {
	return pk.Source + "|" + pk.Job + "|" + pk.Module + "|" + pk.Metric
}

func maxInterval(devs []pbObject) int {
	m := 0
	for _, d := range devs {
		if d.IntervalSec > m {
			m = d.IntervalSec
		}
	}
	if m == 0 {
		m = 60
	}
	return m
}

// composePick 一个勾选指标 → 判型后的面板组（基数先于性质）。
func (s *Server) composePick(ctx context.Context, base string, pk pbPick, devs, insts []pbObject,
	idx map[string]mibFact, enh func(string) pbEnhance) ([]model.PanelDef, error) {
	var objs []pbObject
	var sel, objLabel, unitZh string
	metric := pk.Metric
	info := panelgen.MetricInfo{Name: metric}
	window := panelgen.RateWindow(60)
	switch pk.Source {
	case "snmp":
		if len(devs) == 0 {
			return nil, fmt.Errorf("SNMP 指标须先勾选设备")
		}
		objs, sel, objLabel, unitZh = devs, deviceSelector(devs), "device_id", "台设备"
		window = panelgen.RateWindow(maxInterval(devs))
		if f, ok := idx[metric]; ok {
			info.Syntax, info.MIBUnit, info.Enum, info.Description = f.Node.Syntax, f.Node.Unit, f.Node.Enum, f.Node.Description
			info.Module, info.Table = f.Module, f.Table
		}
	case "component":
		if len(insts) == 0 {
			return nil, fmt.Errorf("组件指标须先勾选组件实例")
		}
		is := instanceSelector(insts)
		if is == "" {
			return nil, fmt.Errorf("所选组件实例的主机无管理 IP")
		}
		objs, objLabel, unitZh = insts, "instance", "个实例"
		sel = is
		if pk.Job != "" {
			sel = fmt.Sprintf(`job="%s",%s`, promStrEsc(pk.Job), is)
		}
		if strings.HasSuffix(metric, "_bucket") {
			info.Name, info.Histogram = strings.TrimSuffix(metric, "_bucket"), true
		}
	default:
		return nil, fmt.Errorf("未知 source：%s", pk.Source)
	}
	e := enh(info.Name)
	info.SemanticZh, info.SemanticEn = e.zh, e.en
	if e.m != nil {
		if len(info.Enum) == 0 && len(e.m.Enum) > 0 {
			info.Enum = e.m.Enum
		}
		if info.Syntax == "" {
			info.Syntax = e.m.Syntax
		}
	}
	cl := panelgen.Classify(info)
	if e.m != nil && e.m.ScaleDiv > 1 && cl.ScaleDiv <= 1 {
		// 映射表已验真条目的量纲换算（如光功率 dBm×100）从 MIB 单位串推不出，须从映射继承，
		// 与生成层 BuildPanel 同口径——否则构建器出图数值放大 ScaleDiv 倍（2026-11-28 下发实证）。
		cl.ScaleDiv = e.m.ScaleDiv
	}
	//  状态集标记：panelgen 映射登记了 StateSet（snmp_exporter EnumAsStateSet——
	// 状态名在同名标签里、当前状态行值=1）→ 传播进 PanelDef（零值=普通枚举旧形态），
	// builder 链按状态集口径出片（panelgen.StateSetParts ＋ 按名着色/清单口径）。
	stateSet := e.m != nil && e.m.StateSet && e.m.Kind == panelgen.KindStatus
	// 状态集清单的索引列（e.m.IndexLabel 权威口径，如 hh3cDevMFanStatus 的 hh3cDevMFanNum）；
	// 零值=不置首（无索引列的标量状态集如 hh3cStackTopology）。
	ssIdx := ""
	if stateSet {
		ssIdx = e.m.IndexLabel
	}
	win := promDurForRate(window)

	// 单序列表达式（选择器＋rate/换算）；映射表已验真条目的特殊口径（ratio）走映射表
	var expr string
	switch {
	case info.Histogram:
		expr = fmt.Sprintf(`histogram_quantile(0.95, sum by (le, %s) (rate(%s{%s}[%s])))`, objLabel, metric, sel, win)
	case e.m != nil && e.m.Verified && e.m.Kind == panelgen.KindRatioPct:
		f := ""
		if e.m.RatioFilter != "" {
			f = "," + e.m.RatioFilter
		}
		// 与 panelgen 生成层同口径（含  除零保护）。
		expr = fmt.Sprintf(`(%s{%s%s} / %s{%s%s} * 100) and (%s{%s%s} > 0)`, e.m.Symbol, sel, f, e.m.RatioPeer, sel, f, e.m.RatioPeer, sel, f)
		cl.Nature, cl.Unit, cl.Counter = panelgen.NaturePercent, "percent", false
		cl.Thresholds = []panelgen.Threshold{{Value: 85, Color: "red"}}
	case e.m != nil && e.m.Verified && e.m.Kind == panelgen.KindRatioSumPct:
		den := fmt.Sprintf(`%s{%s}`, e.m.RatioNumerator, sel)
		for _, p := range e.m.RatioPeers {
			den += fmt.Sprintf(` + %s{%s}`, p, sel)
		}
		expr = fmt.Sprintf(`(%s{%s} / (%s) * 100) and ((%s) > 0)`, e.m.RatioNumerator, sel, den, den)
		cl.Nature, cl.Unit, cl.Counter = panelgen.NaturePercent, "percent", false
		cl.Thresholds = []panelgen.Threshold{{Value: 85, Color: "red"}}
	case e.m != nil && e.m.Verified && e.m.Kind == panelgen.KindDiffRatioPct:
		f := ""
		if e.m.RatioFilter != "" {
			f = "," + e.m.RatioFilter
		}
		expr = fmt.Sprintf(`((%s{%s%s} - %s{%s%s}) / %s{%s%s} * 100) and (%s{%s%s} > 0)`,
			e.m.RatioNumerator, sel, f, e.m.RatioPeer, sel, f, e.m.RatioNumerator, sel, f, e.m.RatioNumerator, sel, f)
		cl.Nature, cl.Unit, cl.Counter = panelgen.NaturePercent, "percent", false
		cl.Thresholds = []panelgen.Threshold{{Value: 85, Color: "red"}}
	case cl.Counter:
		expr = fmt.Sprintf(`rate(%s{%s}[%s])`, metric, sel, win)
		if cl.Bits {
			expr += " * 8"
		}
	default:
		expr = fmt.Sprintf(`%s{%s}`, metric, sel)
		if cl.ScaleDiv > 1 {
			expr += fmt.Sprintf(" / %v", cl.ScaleDiv)
		}
	}
	if e.m != nil && e.m.Unit != "" && cl.Nature != panelgen.NatureStatus {
		cl.Unit = e.m.Unit
	}

	// 基数：即时查询序列数（对象×索引）。状态集不预过滤——基数仍按指示序列全集判形
	// （4 风扇×4 状态=16 条原始序列 >8 → 聚合三件套：异常数＋墙＋清单， 期实证口径；
	// ==1 过滤只进面板表达式，墙/清单只呈现当前状态行）。
	sample, err := dsInstant(ctx, base, expr)
	if err != nil {
		return nil, err
	}
	n := len(sample)
	layout := panelgen.LayoutFor(n)
	exprObj := withObjectLabel(expr, objs, objLabel)
	//  状态集（panelgen.go:53 口径）：清单表达式只取当前状态行（值=1）——==1 拼在
	// 对象补名之后（语义等价）。基数判定仍用未过滤的 expr（上）。
	if stateSet {
		exprObj += " == 1"
	}
	//  状态墙/状态色块表达式：按登记枚举把 ==1 指示序列折算成枚举值（数值可区分
	// 状态，defaults 层值映射才有数可按值给名色），折算项自带 ==1 过滤与状态名精确匹配，
	// 对象补名按同一 withObjectLabel 包装（图例 {{obj}} 依赖补名标签）。未登记状态名
	// 无折算项 → 墙上不生成序列；「未知」口径由清单面承担（清单仍用 exprObj 全量行）。
	exprWall := ""
	if stateSet {
		exprWall = withObjectLabel(panelgen.StateSetWallExpr(metric, sel, info.Enum), objs, objLabel)
	}
	idxLbls := indexLabels(sample)
	legendParts := []string{}
	if len(objs) > 1 {
		legendParts = append(legendParts, "{{obj}}")
	}
	for _, l := range idxLbls {
		legendParts = append(legendParts, "{{"+l+"}}")
	}
	if stateSet {
		//  状态集：图例钉上状态名标签且收尾——下发行名（legend 展开）尾词=状态名，
		// 图例据此显示「对象＋状态名」。indexLabels 按字典序截前两个，状态名可能被挤掉
		// （ifOperStatus 的 ifIndex/ifName 在前）或排中间（ciscoEnvMonFanState 排在同表
		// Descr 前）——统一：先剔除状态名标签、再收尾补钉（去重）。（：着色已改由
		// defaults 层按枚举值承载，行名尾词不再承担 override 匹配依据，仅作显示锚。）
		stLbl := "{{" + metric + "}}"
		kept := legendParts[:0]
		for _, lp := range legendParts {
			if lp != stLbl {
				kept = append(kept, lp)
			}
		}
		legendParts = append(kept, stLbl)
	}
	legend := strings.Join(legendParts, " ")
	if legend == "" {
		legend = "{{obj}}"
	}

	names := make([]string, 0, len(objs))
	for _, o := range objs {
		names = append(names, o.Name)
	}
	refs := make([]model.PanelObjectRef, 0, len(objs))
	for _, o := range objs {
		refs = append(refs, model.PanelObjectRef{Kind: o.Kind, ID: o.ID})
	}
	ths := make([]model.PanelThreshold, 0, len(cl.Thresholds))
	for _, t := range cl.Thresholds {
		ths = append(ths, model.PanelThreshold{Value: t.Value, Color: t.Color})
	}
	agg := panelgen.AggregateFunc(cl.Nature)
	if cl.Nature == panelgen.NatureStatus {
		agg = "count"
	}
	group := pickKey(pk)
	out := []model.PanelDef{}
	var parts []panelgen.PanelPart
	if stateSet {
		//  状态集分片：异常数按「当前状态≠正常态对象数」现拼；清单逐字沿用 ==1
		// 全量行表达式（活验口径不许动）；墙/状态色块用折算枚举值表达式（着色由 defaults
		// 承载，语义见 panelgen.StateSetParts / StateSetWallExpr）。
		parts = panelgen.StateSetParts(layout, exprObj, exprWall, metric, sel, info.Enum)
	} else {
		parts = panelgen.Parts(layout, cl, exprObj, info.Enum)
	}
	for _, part := range parts {
		w, h := panelgen.DefaultSize(part.Viz)
		semZh := panelgen.SemanticName(info, "zh") + panelgen.PartSuffix(part.Part, "zh", agg)
		semEn := panelgen.SemanticName(info, "en") + panelgen.PartSuffix(part.Part, "en", agg)
		if info.Histogram {
			semZh, semEn = semZh+"（p95）", semEn+" (p95)"
		}
		pl := legend
		if part.Part == "agg" {
			pl = ""
		}
			out = append(out, model.PanelDef{
				Title: semZh, Source: pk.Source, PromQL: part.Expr, Unit: cl.Unit, Metric: metric, Job: pk.Job,
				Symbol: metric, Viz: string(part.Viz), Layout: string(layout), Part: part.Part, GroupKey: group,
				Nature: string(cl.Nature), Instant: part.Instant, Legend: pl, Enum: info.Enum, Thresholds: ths,
				GridPos:  &model.PanelGridPos{W: w, H: h},
				ObjectZh: panelgen.ObjectLine(names, "zh", unitZh), ObjectEn: panelgen.ObjectLine(names, "en", ""),
				SemanticZh: semZh, SemanticEn: semEn, Module: info.Module, Facet: panelgen.FacetOf(info.Name, info.Table),
				Objects: refs, SeriesCount: n,
			StateSet: stateSet, IndexLabel: ssIdx,
			})
	}
	return out, nil
}

// statusArrayOrder  #4 首行状态卡阵列的编排序：单对象看板时把状态
// 色块面板（NatureStatus＋VizState）稳定提到最前成首行阵列，其余保持原序；
// 多对象看板不重排（组图口径另行）。返回原下标的排列。
func statusArrayOrder(def []model.PanelDef) []int {
	order := make([]int, len(def))
	for i := range def {
		order[i] = i
	}
	if len(def) == 0 {
		return order
	}
	for _, p := range def {
		if len(p.Objects) != 1 {
			return order // 非单对象：不重排
		}
	}
	var head, tail []int
	for i, p := range def {
		if p.Nature == string(panelgen.NatureStatus) && p.Viz == string(panelgen.VizState) {
			head = append(head, i)
		} else {
			tail = append(tail, i)
		}
	}
	return append(head, tail...)
}

// builderPanelsForDispatch 改版构建 → 下发输入（按语言取两行标题；缺 gridPos 的顺排补位）。
func builderPanelsForDispatch(def []model.PanelDef, lang string) []panelgen.BuilderPanel {
	order := statusArrayOrder(def)
	sizes := make([]panelgen.GridPos, len(def))
	origSize := make([]panelgen.GridPos, len(def))
	for i, p := range def {
		if p.GridPos != nil {
			origSize[i] = panelgen.GridPos{X: p.GridPos.X, Y: p.GridPos.Y, W: p.GridPos.W, H: p.GridPos.H}
		} else {
			w, h := panelgen.DefaultSize(panelgen.Viz(p.Viz))
			origSize[i] = panelgen.GridPos{W: w, H: h}
		}
	}
	// 按编排序取尺寸：阵列内的状态卡未拖动时收紧为 6 宽（24 列一行 4 张）。
	for pos, i := range order {
		sz := origSize[i]
		isStatusCard := def[i].Nature == string(panelgen.NatureStatus) && def[i].Viz == string(panelgen.VizState)
		if isStatusCard && (def[i].GridPos == nil || def[i].GridPos.W <= 0) {
			sz = panelgen.GridPos{W: 6, H: 7}
		}
		sizes[pos] = sz
	}
	placedSeq := panelgen.AutoPlace(sizes)
	placed := make([]panelgen.GridPos, len(def))
	for pos, i := range order {
		placed[i] = placedSeq[pos]
	}
	out := make([]panelgen.BuilderPanel, 0, len(def))
	for i, p := range def {
		gp := placed[i]
		if p.GridPos != nil && p.GridPos.W > 0 && p.GridPos.H > 0 {
			gp = origSize[i] // 用户拖过的位置原样下发
		}
		title, obj := p.SemanticZh, p.ObjectZh
		if lang == "en" {
			title, obj = p.SemanticEn, p.ObjectEn
		}
		if title == "" {
			title = p.Title
		}
		// 件一·8 裁决①②：多对象标题=语义名裸放（对象名归图例与说明）；单对象拼「语义名 · 对象名」，
		// 超长先吃对象名尾、语义名永不截断。单对象按所选对象数判（len(Objects)==1），
		// 与基数形态（序列数）分轨——一台设备的 12 条接口序列仍是单对象面板。预览两行制不受影响（裁决④）。
		title = panelgen.DispatchTitle(title, obj, len(p.Objects) == 1)
		ths := make([]panelgen.Threshold, 0, len(p.Thresholds))
		for _, t := range p.Thresholds {
			ths = append(ths, panelgen.Threshold{Value: t.Value, Color: t.Color})
		}
		viz := panelgen.Viz(p.Viz)
		if viz == "" {
			viz = panelgen.VizTimeseries
		}
		out = append(out, panelgen.BuilderPanel{
			Title: title, ObjectLine: obj, Viz: viz, PromQL: p.PromQL, Unit: p.Unit, Legend: p.Legend,
			Instant: p.Instant, Enum: p.Enum, Thresholds: ths, GridPos: gp, GraphMode: p.GraphMode,
			//  状态集三件随定义下发（零值=普通枚举旧形态，旧构建零回归）。
			StateSet: p.StateSet, Symbol: p.Symbol, IndexLabel: p.IndexLabel,
		})
	}
	return out
}

// isBuilderV2 构建定义是否为改版形态（任一面板带 viz）。
func isBuilderV2(def []model.PanelDef) bool {
	for _, p := range def {
		if p.Viz != "" {
			return true
		}
	}
	return false
}

// builderDashboardTitles 件一·8 裁决③：看板标题/说明带所选对象清单。
// 对象名以台账现名为准（pbResolve 按台账过滤，台账已删的对象不进清单）；
// 解析失败降级为裸构建名＋空说明，不拦下发（标题装饰不许卡发布主路）。
func (s *Server) builderDashboardTitles(name string, panels []model.PanelDef, lang string) (string, string) {
	seen := map[string]bool{}
	refs := make([]model.PanelObjectRef, 0, len(panels))
	for _, p := range panels {
		for _, r := range p.Objects {
			k := r.Kind + ":" + strconv.FormatInt(r.ID, 10)
			if seen[k] {
				continue
			}
			seen[k] = true
			refs = append(refs, r)
		}
	}
	if len(refs) == 0 {
		return name, ""
	}
	pbRefs := make([]pbObjectRef, 0, len(refs))
	for _, r := range refs {
		pbRefs = append(pbRefs, pbObjectRef{Kind: r.Kind, ID: r.ID})
	}
	devs, insts, err := s.pbResolve(pbRefs)
	if err != nil {
		return name, ""
	}
	names := make([]string, 0, len(devs)+len(insts))
	nDev, nInst := 0, 0
	for _, d := range devs {
		names = append(names, d.Name)
		nDev++
	}
	for _, i := range insts {
		names = append(names, i.Name)
		nInst++
	}
	unitZh := "个对象"
	switch {
	case nDev > 0 && nInst == 0:
		unitZh = "台设备"
	case nInst > 0 && nDev == 0:
		unitZh = "个实例"
	}
	return panelgen.DashboardTitle(name, names, lang, unitZh), panelgen.DashboardObjectDesc(names, lang)
}

// ---------- 语言偏好（全站中英切换的用户级持久化） ----------

func prefKey(uid int64) string { return fmt.Sprintf("ui_pref:%d", uid) }

// handleGetMyPreferences GET /api/me/preferences
func (s *Server) handleGetMyPreferences(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"lang": ""}, "persisted": false})
		return
	}
	prefs := map[string]any{"lang": ""}
	if v, ok, err := s.DB.GetMeta(prefKey(u.ID)); err == nil && ok {
		_ = json.Unmarshal([]byte(v), &prefs)
	}
	c.JSON(http.StatusOK, gin.H{"data": prefs, "persisted": true})
}

// handlePutMyPreferences PUT /api/me/preferences {lang: zh|en}
func (s *Server) handlePutMyPreferences(c *gin.Context) {
	var in struct {
		Lang string `json:"lang"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || (in.Lang != "zh" && in.Lang != "en") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "lang 只许 zh 或 en"})
		return
	}
	u := currentUser(c)
	if u == nil {
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"lang": in.Lang}, "persisted": false})
		return
	}
	prefs := map[string]any{}
	if v, ok, err := s.DB.GetMeta(prefKey(u.ID)); err == nil && ok {
		_ = json.Unmarshal([]byte(v), &prefs)
	}
	prefs["lang"] = in.Lang
	b, _ := json.Marshal(prefs)
	if err := s.DB.SetMetaKey(prefKey(u.ID), string(b)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": prefs, "persisted": true})
}
