// panel_builder.go —— Grafana 面板构建器 API（0028，优先2 重点件）。
//
// 流程：选已登记数据源 → 勾数据（组件指标按 job 分组从数据源实查；SNMP 走
// panelgen 映射表按设备+OID）→ 平台底层拼 PromQL（assemble）→ 平台内预览
// （对数据源 query_range，无数据/探不到逐面板明写原因）→ 存构建 → 下发
// 目标 Grafana（先逐面板即时查询验数据，无数据的面板点名拦截，不许空图
// 下发；按稳定 uid 覆盖，幂等）。panelgen（设备面板生成器）保持原样复用：
// SNMP 面板组装、仪表盘 JSON、Grafana 客户端都用它。
package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/panelgen"
)

// ---------- 数据源查询小客户端（预览/目录/数据检查共用； 起数据源
// 带 basic 凭据时经 ctx 带 Basic Auth 查询；端点要求认证而无凭据时如实
// 报错，不假装有数据） ----------

var dsHTTP = &http.Client{Timeout: 15 * time.Second}

// dsAuth ：数据源 Basic 凭据（消费侧）——经 ctx 传递给 dsGet 族，
// handler 在装载数据源后注入一次（withDSAuth），循环查询不重复解密。
type dsAuth struct{ user, pass string }

type dsAuthCtxKey struct{}

func withDSAuth(ctx context.Context, a dsAuth) context.Context {
	return context.WithValue(ctx, dsAuthCtxKey{}, a)
}

// dsAuthFor 数据源带 basic 凭据时解密出凭据对（解密只在后端进程内；
// auth_type 非 basic、无凭据或解密失败均返回 false——查询退回未带凭据口径）。
func (s *Server) dsAuthFor(ds *model.Datasource) (dsAuth, bool) {
	if ds == nil || ds.AuthType != "basic" || ds.CredentialID == nil || s.MK == nil {
		return dsAuth{}, false
	}
	full, err := s.DB.GetCredentialFullByID(*ds.CredentialID)
	if err != nil || full == nil {
		return dsAuth{}, false
	}
	plain, err := s.MK.DecryptWithAudit(s.DB, nil, "panel-builder",
		model.AuditTargetCredential, fmt.Sprintf("%d", *ds.CredentialID), full.SecretEnc)
	if err != nil {
		return dsAuth{}, false
	}
	u, p, ok := strings.Cut(string(plain), ":")
	if !ok {
		return dsAuth{}, false
	}
	return dsAuth{user: u, pass: p}, true
}

// dsCtx handler 便捷口：请求 ctx + 数据源凭据注入。
func (s *Server) dsCtx(c *gin.Context, ds *model.Datasource) context.Context {
	ctx := c.Request.Context()
	if a, ok := s.dsAuthFor(ds); ok {
		ctx = withDSAuth(ctx, a)
	}
	return ctx
}

func dsGet(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	authed := false
	if a, ok := ctx.Value(dsAuthCtxKey{}).(dsAuth); ok {
		req.SetBasicAuth(a.user, a.pass)
		authed = true
	}
	resp, err := dsHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		if authed {
			return nil, fmt.Errorf("数据源返回 %d：平台已带数据源凭据仍被拒（凭据可能已轮换/失效）", resp.StatusCode)
		}
		return nil, fmt.Errorf("数据源返回 %d：端点要求认证，平台查询未带凭据", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("数据源返回 http %d：%s", resp.StatusCode, strings.TrimSpace(string(body))[:min(200, len(body))])
	}
	return body, nil
}

func dsLabelValues(ctx context.Context, base, label, match string) ([]string, error) {
	u := fmt.Sprintf("%s/api/v1/label/%s/values", strings.TrimRight(base, "/"), label)
	if match != "" {
		u += "?match[]=" + url.QueryEscape(match)
	}
	body, err := dsGet(ctx, u)
	if err != nil {
		return nil, err
	}
	var r struct {
		Status string   `json:"status"`
		Data   []string `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("数据源标签响应解析失败：%w", err)
	}
	if r.Status != "success" {
		return nil, fmt.Errorf("数据源标签查询 status=%s", r.Status)
	}
	return r.Data, nil
}

type dsSeries struct {
	Metric map[string]string `json:"metric"`
	Values [][]any           `json:"values,omitempty"`
	Value  []any             `json:"value,omitempty"`
}

type dsQueryResp struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string     `json:"resultType"`
		Result     []dsSeries `json:"result"`
	} `json:"data"`
	Error string `json:"error,omitempty"`
}

func dsRange(ctx context.Context, base, query string, start, end, step int64) ([]dsSeries, error) {
	u := fmt.Sprintf("%s/api/v1/query_range?query=%s&start=%d&end=%d&step=%d",
		strings.TrimRight(base, "/"), url.QueryEscape(query), start, end, step)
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

func dsInstantCount(ctx context.Context, base, query string) (int, error) {
	u := fmt.Sprintf("%s/api/v1/query?query=%s", strings.TrimRight(base, "/"), url.QueryEscape(query))
	body, err := dsGet(ctx, u)
	if err != nil {
		return 0, err
	}
	var r dsQueryResp
	if err := json.Unmarshal(body, &r); err != nil {
		return 0, fmt.Errorf("数据源查询响应解析失败：%w", err)
	}
	if r.Status != "success" {
		return 0, fmt.Errorf("数据源查询失败：%s", r.Error)
	}
	return len(r.Data.Result), nil
}

// dsLabelSamples 取某标签的若干真实取值（模板面板探活时替换 $device 用）。
func dsLabelSamples(ctx context.Context, base, label string, max int) []string {
	u := fmt.Sprintf("%s/api/v1/label/%s/values", strings.TrimRight(base, "/"), url.PathEscape(label))
	body, err := dsGet(ctx, u)
	if err != nil {
		return nil
	}
	var r struct {
		Status string   `json:"status"`
		Data   []string `json:"data"`
	}
	if err := json.Unmarshal(body, &r); err != nil || r.Status != "success" {
		return nil
	}
	if len(r.Data) > max {
		return r.Data[:max]
	}
	return r.Data
}

func (s *Server) builderDatasource(c *gin.Context, id int64) *model.Datasource {
	ds, err := s.DB.GetDatasource(id)
	if err != nil || ds == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "数据源不存在"})
		return nil
	}
	if !model.IsMetricsKind(ds.Kind) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "该数据源是日志类，没有指标查询面，不能建面板"})
		return nil
	}
	if ds.BaseURL == "" {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "该数据源无查询面地址（如纯写入面 vminsert），不能建面板"})
		return nil
	}
	return ds
}

// ---------- 目录：组件指标（按 job 分组实查） ----------

// handlePanelBuilderCatalog GET /api/panel-builder/catalog?datasource_id=
func (s *Server) handlePanelBuilderCatalog(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Query("datasource_id"), 10, 64)
	if id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "datasource_id 必填"})
		return
	}
	ds := s.builderDatasource(c, id)
	if ds == nil {
		return
	}
	ctx := c.Request.Context()
	if a, ok := s.dsAuthFor(ds); ok {
		ctx = withDSAuth(ctx, a)
	}
	jobs, err := dsLabelValues(ctx, ds.BaseURL, "job", "")
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "数据源不可达：" + err.Error()})
		return
	}
	sort.Strings(jobs)
	hasSNMP := false
	groups := make([]gin.H, 0, len(jobs))
	for _, job := range jobs {
		if len(groups) >= 50 {
			break
		}
		names, err := dsLabelValues(ctx, ds.BaseURL, "__name__", fmt.Sprintf(`{job="%s"}`, job))
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "数据源不可达：" + err.Error()})
			return
		}
		sort.Strings(names)
		for _, n := range names {
			if n == "ifHCInOctets" {
				hasSNMP = true
			}
		}
		truncated := false
		if len(names) > 300 {
			names, truncated = names[:300], true
		}
		// 语义（自动配图）：底料实查在册才提供，逐条带方言配方核对结果。
		semList := make([]gin.H, 0)
		for _, a := range panelgen.AvailableSemantics(names) {
			semList = append(semList, gin.H{
				"id": a.Semantic.ID, "name_cn": a.Semantic.NameCN, "name_en": a.Semantic.NameEN,
				"nature": string(a.Semantic.Nature), "grouped": a.Query.GroupLabel != "",
			})
		}
		groups = append(groups, gin.H{"job": job, "metrics": names, "truncated": truncated, "semantics": semList})
	}
	data := gin.H{"datasource_id": ds.ID, "groups": groups}
	if hasSNMP {
		// 跨设备组图配方＋单机页模板素材（数据源里有 SNMP 序列才提供）
		devs := make([]gin.H, 0)
		if all, derr := s.DB.ListDevicesFull(); derr == nil {
			for _, d := range all {
				devs = append(devs, gin.H{"id": d.ID, "name": d.Name})
			}
		}
		data["snmp_group"] = gin.H{"recipes": panelgen.GroupRecipes, "devices": devs}
		data["snmp_symbols"] = panelgen.CatalogSymbols()
	}
	data["gnmi_symbols"] = panelgen.CatalogGNMISymbols()
	c.JSON(http.StatusOK, gin.H{"data": data})
}

// ---------- 组装：勾选 → PromQL 面板 ----------

type assembleItem struct {
	Source    string  `json:"source"` // component|snmp|snmp-group
	Job       string  `json:"job"`
	Metric    string  `json:"metric"`
	DeviceID  int64   `json:"device_id"`
	Symbol    string  `json:"symbol"`
	Semantic  string  `json:"semantic"` // 语义 ID（非空=走自动配图规则层）
	View      string  `json:"view"`     // current|trend|topn（空=按性质自动）
	Group     string  `json:"group"`    // snmp-group 配方 id
	SourceIP  string  `json:"source_ip"` // gnmi 项：采集目标地址（source 标签值）
	DeviceIDs []int64 `json:"device_ids"`
	Template  bool    `json:"template"` // snmp 单机页模板：设备靠 $device 变量切换
	ScrapeSec int     `json:"-"`        // 服务端按设备档位填充（rate 窗口推导用），不接受外部入参
}

func toModelThresholds(in []panelgen.ThresholdStep) []model.ThresholdStep {
	if len(in) == 0 {
		return nil
	}
	out := make([]model.ThresholdStep, 0, len(in))
	for _, t := range in {
		out = append(out, model.ThresholdStep{Value: t.Value, Color: t.Color})
	}
	return out
}

func toPanelgenThresholds(in []model.ThresholdStep) []panelgen.ThresholdStep {
	if len(in) == 0 {
		return nil
	}
	out := make([]panelgen.ThresholdStep, 0, len(in))
	for _, t := range in {
		out = append(out, panelgen.ThresholdStep{Value: t.Value, Color: t.Color})
	}
	return out
}

// finishToDef 把规则层 finishing 落进 PanelDef。
func finishToDef(pd *model.PanelDef, f panelgen.Finish) {
	pd.Kind = string(f.Kind)
	if f.Unit != "" {
		pd.Unit = f.Unit
	}
	pd.Decimals = f.Decimals
	pd.ColorMode = f.ColorMode
	pd.GraphMode = f.GraphMode
	pd.ThresholdSteps = toModelThresholds(f.Thresholds)
	pd.LegendCalcs = f.LegendCalcs
	pd.W, pd.H = f.W, f.H
}

// assemblePanelDef 平台拼 PromQL 的唯一入口（存构建与临时预览共用）。
func assemblePanelDef(it assembleItem) (*model.PanelDef, error) {
	switch it.Source {
	case "component":
		if it.Job == "" || it.Metric == "" {
			return nil, fmt.Errorf("组件指标项缺 job 或 metric")
		}
		q := fmt.Sprintf(`%s{job="%s"}`, it.Metric, it.Job)
		unit := ""
		nature := panelgen.ClassifyMetric(it.Metric)
		if strings.HasSuffix(it.Metric, "_total") || strings.HasSuffix(it.Metric, "_count") ||
			strings.Contains(it.Metric, "_total_") {
			// 计数器统一 rate（窗口按 60s 抓取间隔推导，与 panelgen 同口径）
			q = fmt.Sprintf("rate(%s[%s])", q, promDurForRate(panelgen.RateWindow(60)))
			if strings.Contains(it.Metric, "bytes") {
				unit = "Bps"
			}
		} else if strings.Contains(it.Metric, "bytes") {
			unit = "bytes"
		}
		pd := &model.PanelDef{
			Title: it.Metric, Source: "component", PromQL: q,
			Unit: unit, Metric: it.Metric, Job: it.Job,
		}
		// 自动配图：使用率/状态→当前值形态，其余默认走势；view 可显式覆盖。
		eff := nature
		if nature == panelgen.NatureCounter && strings.Contains(it.Metric, "bytes") {
			eff = panelgen.NatureRate
		}
		view := it.View
		if view == "" {
			if nature == panelgen.NaturePercent || nature == panelgen.NatureStatus {
				view = "current"
			} else {
				view = "trend"
			}
		}
		finishToDef(pd, panelgen.DecideFinish(eff, view))
		if unit != "" {
			pd.Unit = unit
		}
		return pd, nil
	case "snmp":
		if it.Symbol == "" || (!it.Template && it.DeviceID <= 0) {
			return nil, fmt.Errorf("SNMP 项缺 device_id 或 symbol")
		}
		var spec *panelgen.PanelSpec
		var err error
		// rate 窗口按采集档位推导：模板页要对任意被选设备成立，按最慢档（300s）；
		// 定版页按该设备档位（handler 已填充 ScrapeSec，缺省 300 兜底）。
		scrapeSec := it.ScrapeSec
		if scrapeSec <= 0 {
			scrapeSec = 300
		}
		if it.Template {
			spec, err = panelgen.BuildPanelForMatcher(it.Symbol, `{device_name="$device"}`, scrapeSec)
			if err == nil && spec.IndexLabel == "entPhysicalName" && strings.HasPrefix(it.Symbol, "hwEntityOptical") {
				//  #3 变量链：仅光模块面跟随 $index（设备→对象逐级联动）。
				// $index 的值域由锚点指标（光发送功率）的 entPhysicalName 定义
				// ＝光口实体名；同标签的风扇/板卡温度实体不在该值域内，跟随
				// 只会恒空，故不跟随；接口面 ifName 亦为另一命名空间。
				spec, err = panelgen.BuildPanelForMatcher(it.Symbol, `{device_name="$device",entPhysicalName=~"$index"}`, scrapeSec)
			}
		} else {
			spec, err = panelgen.BuildPanel(it.Symbol, it.DeviceID, scrapeSec)
		}
		if err != nil {
			return nil, err
		}
		pd := &model.PanelDef{
			Title: spec.Title, Source: "snmp", PromQL: spec.PromQL,
			Unit: spec.Unit, Kind: string(spec.Kind), DeviceID: it.DeviceID,
			Symbol: spec.Symbol, OID: spec.OID, Template: it.Template,
			StateSet: spec.StateSet, StringTable: spec.StringTable, IndexLabel: spec.IndexLabel, Enum: spec.Enum,
			// finishing 必须随定义落库，否则下发时 ColorMode 为空、stat 卡丢强调色
			// 只剩 Grafana 默认色（运行时长被渲染成报警红，2026-11-26 活验实证）。
			ColorMode: spec.ColorMode, GraphMode: spec.GraphMode,
			ThresholdSteps: toModelThresholds(spec.Thresholds),
			LegendCalcs: spec.LegendCalcs,
		}
		pd.W, pd.H = spec.W, spec.H
		return pd, nil
	case "gnmi":
		if it.Symbol == "" {
			return nil, fmt.Errorf("gNMI 项缺 symbol")
		}
		sel := `source="$device"`
		if !it.Template {
			if it.SourceIP == "" {
				return nil, fmt.Errorf("gNMI 定版项缺 source_ip")
			}
			sel = fmt.Sprintf(`source="%s"`, it.SourceIP)
		}
		spec, err := panelgen.BuildGNMIPanel(it.Symbol, sel)
		if err != nil {
			return nil, err
		}
		pd := &model.PanelDef{
			Title: spec.Title, Source: "gnmi", PromQL: spec.PromQL,
			Unit: spec.Unit, Kind: string(spec.Kind), Symbol: spec.Symbol,
			Template: it.Template, Legend: spec.Legend,
			ExtraExpr: spec.ExtraExpr, ExtraLegend: spec.ExtraLegend,
			LegendCalcs: spec.LegendCalcs,
		}
		pd.W, pd.H = spec.W, spec.H
		return pd, nil
	case "snmp-group":
		spec, err := panelgen.BuildGroupPanel(it.Group, it.DeviceIDs)
		if err != nil {
			return nil, err
		}
		pd := &model.PanelDef{
			Title: spec.Title, Source: "snmp-group", PromQL: spec.PromQL,
			Unit: spec.Unit, Kind: string(spec.Kind), Group: true,
			Legend: spec.Legend, IndexLabel: spec.IndexLabel, MergeTable: spec.MergeTable,
			LinkField: spec.LinkField, LinkURL: spec.LinkURL,
			ExtraExpr: spec.ExtraExpr, ExtraLegend: spec.ExtraLegend,
			ColorMode: spec.ColorMode, GraphMode: spec.GraphMode,
			ThresholdSteps: toModelThresholds(spec.Thresholds),
			LegendCalcs: spec.LegendCalcs,
		}
		pd.W, pd.H = spec.W, spec.H
		return pd, nil
	}
	return nil, fmt.Errorf("未知 source：%s", it.Source)
}

func promDurForRate(sec int) string {
	if sec%60 == 0 {
		return fmt.Sprintf("%dm", sec/60)
	}
	return fmt.Sprintf("%ds", sec)
}

// dsInstantSeries 即时查询取序列（组装期数分组/对象名用）。
func dsInstantSeries(ctx context.Context, base, query string) ([]dsSeries, error) {
	u := base + "/api/v1/query?query=" + url.QueryEscape(query)
	b, err := dsGet(ctx, u)
	if err != nil {
		return nil, err
	}
	var r dsQueryResp
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	return r.Data.Result, nil
}

// assembleSemanticPanel 语义项组装：方言配方×实查底料现拼语句，规则层配图，
// 标题按「对象名＋语义名」占位规则生成（可改）。底料缺失/无配方点名报错。
func (s *Server) assembleSemanticPanel(ctx context.Context, ds *model.Datasource, it assembleItem, jobNames []string) (*model.PanelDef, error) {
	if a, ok := s.dsAuthFor(ds); ok {
		ctx = withDSAuth(ctx, a)
	}
	sem, ok := panelgen.LookupSemantic(it.Semantic)
	if !ok {
		return nil, fmt.Errorf("未知语义：%s", it.Semantic)
	}
	dialect := panelgen.DetectDialect(jobNames)
	q, ok := sem.Queries[dialect]
	if !ok {
		return nil, fmt.Errorf("语义「%s」在当前数据源（方言 %q）无配方", sem.NameCN, dialect)
	}
	set := make(map[string]bool, len(jobNames))
	for _, n := range jobNames {
		set[n] = true
	}
	for _, r := range q.Requires {
		if !set[r] {
			return nil, fmt.Errorf("语义「%s」底料指标 %s 在数据源中不存在，拒绝生成", sem.NameCN, r)
		}
	}
	expr := strings.ReplaceAll(q.Expr, "{job}", it.Job)
	expr = strings.ReplaceAll(expr, "{rate}", promDurForRate(panelgen.RateWindow(60)))

	view := it.View
	finish := sem.FinishFor(view)
	indexLabel := ""
	if q.GroupLabel != "" && view != "trend" {
		// 分组语义：实查分组数，>3 或显式 topn → TopN 渐变条（查询侧截断）。
		series, err := dsInstantSeries(ctx, ds.BaseURL, expr)
		if err != nil {
			return nil, fmt.Errorf("语义「%s」分组实查失败：%w", sem.NameCN, err)
		}
		distinct := make(map[string]bool)
		for _, sr := range series {
			distinct[sr.Metric[q.GroupLabel]] = true
		}
		indexLabel = q.GroupLabel
		if view == "topn" || (view == "" && len(distinct) > 3) {
			expr = fmt.Sprintf("topk(5, %s)", expr)
			finish = panelgen.Finish{Kind: panelgen.KindBarGauge, Unit: finish.Unit,
				Decimals: finish.Decimals, W: 12, H: 8}
		}
	}

	// 标题：对象名（instance 标签实查首值，去端口，取不到退 job 名）＋语义名。
	object := it.Job
	if insts, err := dsLabelValues(ctx, ds.BaseURL, "instance", fmt.Sprintf(`{job="%s"}`, it.Job)); err == nil && len(insts) > 0 {
		object = insts[0]
		if h, _, cut := strings.Cut(object, ":"); cut && !strings.Contains(object, "[") {
			object = h
		}
	}
	// 标题口径（2026-11-26 用户拍板）：窄卡要两行展示——对象名一行、语义名一行，
	// 一眼能认。Grafana 面板头只单行不换行（实测 \n 与 <br> 均不生效），按图型分工：
	//   stat 卡：头只放对象名，语义名进卡内系列名行（textMode=value_and_name 显示于值上方）；
	//   gauge 卡：单系列仪表不渲染系列名，头=对象名＋语义中文名（去英文后缀防截断）；
	//   trend/bargauge 宽面板：维持对象名＋中英双名（放得下）。
	title := object + " " + sem.NameCN
	switch finish.Kind {
	case panelgen.KindStat:
		title = object
	case panelgen.KindGaugePct, panelgen.KindGaugeScalar:
		// 只中文名，不加英文后缀
	default:
		if sem.NameEN != "" {
			title += " · " + sem.NameEN
		}
	}
	pd := &model.PanelDef{
		Title: title, Source: "component", PromQL: expr,
		Metric: sem.ID, Job: it.Job, Semantic: sem.ID, IndexLabel: indexLabel,
	}
	if view == "trend" || finish.Kind == panelgen.KindStat {
		pd.Legend = sem.NameCN
	}
	finishToDef(pd, finish)
	if sem.ID == "host_status" {
		pd.Enum = map[int64]string{1: "up", 0: "down"}
	}
	return pd, nil
}

// handlePanelBuilderAssemble POST /api/panel-builder/assemble {items, datasource_id?}
func (s *Server) handlePanelBuilderAssemble(c *gin.Context) {
	var req struct {
		Items        []assembleItem `json:"items"`
		DatasourceID int64          `json:"datasource_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Items) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "items 必填"})
		return
	}
	var ds *model.Datasource
	namesByJob := make(map[string][]string)
	panels := make([]model.PanelDef, 0, len(req.Items))
	for _, it := range req.Items {
		if it.Semantic != "" {
			if req.DatasourceID <= 0 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "语义组装需带 datasource_id（底料须实查）"})
				return
			}
			if ds == nil {
				ds = s.builderDatasource(c, req.DatasourceID)
				if ds == nil {
					return
				}
			}
			names, ok := namesByJob[it.Job]
			if !ok {
				var err error
				names, err = dsLabelValues(s.dsCtx(c, ds), ds.BaseURL, "__name__", fmt.Sprintf(`{job="%s"}`, it.Job))
				if err != nil {
					c.JSON(http.StatusBadGateway, gin.H{"error": "数据源不可达：" + err.Error()})
					return
				}
				namesByJob[it.Job] = names
			}
			pd, err := s.assembleSemanticPanel(c.Request.Context(), ds, it, names)
			if err != nil {
				c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
				return
			}
			panels = append(panels, *pd)
			continue
		}
		if it.Source == "snmp" && !it.Template && it.DeviceID > 0 {
			// 定版单机页：按该设备采集档位定 rate 窗口（模板页在 assemblePanelDef 内按最慢档兜底）。
			it.ScrapeSec = 300
			if dev, derr := s.DB.GetDeviceFull(it.DeviceID); derr == nil && dev != nil {
				switch dev.CollectTier {
				case model.CollectTierCore:
					it.ScrapeSec = 60
				case model.CollectTierAgg:
					it.ScrapeSec = 120
				}
			}
		}
		pd, err := assemblePanelDef(it)
		if err != nil {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
			return
		}
		if it.Source == "snmp" {
			// 标题两行制（2026-11-26 定版）：对象名＋语义名。
			// 小卡（标量）=标题只放对象名、语义名进卡内图例行；其余=标题「对象名 语义名」。
			obj := "$device"
			if !it.Template {
				obj = fmt.Sprintf("设备 %d", it.DeviceID)
				if dev, derr := s.DB.GetDeviceFull(it.DeviceID); derr == nil && dev != nil && dev.Name != "" {
					obj = dev.Name
				}
			}
			if panelgen.Kind(pd.Kind) == panelgen.KindGaugeScalar {
				pd.Legend = pd.Title
				pd.Title = obj
			} else {
				pd.Title = obj + " " + pd.Title
			}
		}
		if it.Source == "gnmi" {
			// 标题两行制同口径：对象＝采集目标地址（模板时为 $device 变量）。
			obj := "$device"
			if !it.Template {
				obj = it.SourceIP
			}
			pd.Title = obj + " " + pd.Title
		}
		panels = append(panels, *pd)
	}
	// 版式分组（规格表一节）：卡片行→仪表行→渐变卡→条形榜→趋势图，
	// 同类内保持勾选顺序（稳定排序），避免网格高低参差。
	rank := func(p model.PanelDef) int {
		switch panelgen.Kind(p.Kind) {
		case panelgen.KindStat:
			if p.ColorMode == "background" && p.GraphMode == "area" {
				return 2 // 渐变走势卡
			}
			return 0 // 大数字/状态卡
		case panelgen.KindGaugePct, panelgen.KindGaugeScalar:
			return 1
		case panelgen.KindBarGauge:
			return 3
		case panelgen.KindTable:
			return 4
		case panelgen.KindTrend, panelgen.KindGaugeSeries, panelgen.KindRatioPct, panelgen.KindRatioSumPct, panelgen.KindDiffRatioPct, panelgen.KindDecimalPair:
			return 5
		}
		return 6
	}
	sort.SliceStable(panels, func(i, j int) bool { return rank(panels[i]) < rank(panels[j]) })
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"panels": panels}})
}

// ---------- 预览：逐面板 query_range，无数据明写原因 ----------

type previewPanelIn struct {
	Title  string `json:"title"`
	PromQL string `json:"promql"`
}

// handlePanelBuilderPreview POST /api/panel-builder/preview {datasource_id, panels, range_minutes}
func (s *Server) handlePanelBuilderPreview(c *gin.Context) {
	var req struct {
		DatasourceID int64            `json:"datasource_id"`
		Panels       []previewPanelIn `json:"panels"`
		RangeMinutes int              `json:"range_minutes"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.DatasourceID <= 0 || len(req.Panels) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "datasource_id 与 panels 必填"})
		return
	}
	ds := s.builderDatasource(c, req.DatasourceID)
	if ds == nil {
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
	out := make([]gin.H, 0, len(req.Panels))
	for _, p := range req.Panels {
		row := gin.H{"title": p.Title, "promql": p.PromQL}
		series, err := dsRange(ctx, ds.BaseURL, p.PromQL, start, end, step)
		switch {
		case err != nil:
			row["status"] = "error"
			row["reason"] = err.Error()
		case len(series) == 0:
			row["status"] = "no_data"
			row["reason"] = "该时间窗内无序列：指标未被采集、或选择器无匹配"
		default:
			row["status"] = "ok"
			ss := series
			if len(ss) > 10 {
				ss = ss[:10]
			}
			row["series"] = ss
			row["series_total"] = len(series)
		}
		out = append(out, row)
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"panels": out, "start": start, "end": end, "step": step}})
}

// ---------- 构建 CRUD ----------

type panelBuildIn struct {
	Name         string           `json:"name"`
	UID          string           `json:"uid,omitempty"` // 固定 UID（如单机页模板 mibui-snmp-device，下钻链接锚点）；缺省 mibui-build-<id>
	DatasourceID int64            `json:"datasource_id"`
	Panels       []model.PanelDef `json:"panels"`
}

func (s *Server) handleListPanelBuilds(c *gin.Context) {
	rows, err := s.DB.ListPanelBuilds()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rows})
}

func (s *Server) handleCreatePanelBuild(c *gin.Context) {
	var in panelBuildIn
	if err := c.ShouldBindJSON(&in); err != nil || strings.TrimSpace(in.Name) == "" || in.DatasourceID <= 0 || len(in.Panels) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name、datasource_id、panels 必填"})
		return
	}
	if ds := s.builderDatasource(c, in.DatasourceID); ds == nil {
		return
	}
	def, _ := json.Marshal(model.PanelBuildDef{Panels: in.Panels})
	u := currentUser(c)
	createdBy := ""
	if u != nil {
		createdBy = u.Username
	}
	now := nowMs()
	b := &model.PanelBuild{
		Name: strings.TrimSpace(in.Name), UID: strings.TrimSpace(in.UID), DatasourceID: in.DatasourceID,
		Definition: string(def), CreatedBy: createdBy, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.DB.CreatePanelBuild(b); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			c.JSON(http.StatusConflict, gin.H{"error": "构建名已存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": b})
}

func (s *Server) handleUpdatePanelBuild(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	b, err := s.DB.GetPanelBuild(id)
	if err != nil || b == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "构建不存在"})
		return
	}
	var in panelBuildIn
	if err := c.ShouldBindJSON(&in); err != nil || strings.TrimSpace(in.Name) == "" || in.DatasourceID <= 0 || len(in.Panels) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name、datasource_id、panels 必填"})
		return
	}
	if ds := s.builderDatasource(c, in.DatasourceID); ds == nil {
		return
	}
	def, _ := json.Marshal(model.PanelBuildDef{Panels: in.Panels})
	b.Name, b.DatasourceID, b.Definition, b.UpdatedAt = strings.TrimSpace(in.Name), in.DatasourceID, string(def), nowMs()
	if err := s.DB.UpdatePanelBuild(b); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			c.JSON(http.StatusConflict, gin.H{"error": "构建名已存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": b})
}

func (s *Server) handleDeletePanelBuild(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	if err := s.DB.DeletePanelBuild(id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"deleted": id}})
}

// ---------- 目标 Grafana：实例端点 + 数据源清单 + 下发 ----------

func (s *Server) grafanaBaseForInstance(instanceID int64) (string, error) {
	insts, err := s.DB.ListInstances()
	if err != nil {
		return "", err
	}
	var inst *model.ComponentInstance
	for i := range insts {
		if insts[i].ID == instanceID {
			inst = &insts[i]
			break
		}
	}
	if inst == nil {
		return "", fmt.Errorf("实例不存在")
	}
	if inst.ComponentKey != "grafana" {
		return "", fmt.Errorf("实例 %d 不是 grafana", instanceID)
	}
	host, err := s.DB.GetHost(inst.HostID)
	if err != nil || host == nil {
		return "", fmt.Errorf("实例所在主机不存在")
	}
	comp, err := s.DB.GetComponentByKey("grafana")
	if err != nil || comp == nil {
		return "", fmt.Errorf("grafana 不在组件注册表")
	}
	port := 0
	for _, pe := range comp.Ports {
		if pe.Port > 0 {
			port = pe.Port
			break
		}
	}
	if host.MgmtIP == "" || port == 0 {
		return "", fmt.Errorf("grafana 端点缺位（主机 mgmt_ip 或注册表端口缺失）")
	}
	return fmt.Sprintf("http://%s:%d", host.MgmtIP, port), nil
}

func (s *Server) grafanaClientFor(c *gin.Context, instanceID, credentialID int64) (*panelgen.GrafanaClient, error) {
	base, err := s.grafanaBaseForInstance(instanceID)
	if err != nil {
		return nil, err
	}
	cred, err := s.DB.GetCredentialFullByID(credentialID)
	if err != nil || cred == nil {
		return nil, fmt.Errorf("grafana 凭据不存在")
	}
	u := currentUser(c)
	if u == nil {
		u = &model.UserAuth{}
	}
	plain, err := s.MK.DecryptWithAudit(s.DB, &u.ID, u.Username, model.AuditTargetCredential,
		strconv.FormatInt(credentialID, 10), cred.SecretEnc)
	if err != nil {
		return nil, fmt.Errorf("grafana 凭据解密失败")
	}
	secret := strings.TrimSpace(string(plain))
	auth := "Bearer " + secret
	if strings.Contains(secret, ":") {
		auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(secret))
	}
	return &panelgen.GrafanaClient{Base: base, Auth: auth}, nil
}

// handlePanelBuilderGrafanaDatasources GET /api/panel-builder/grafana-datasources?instance_id=&credential_id=
func (s *Server) handlePanelBuilderGrafanaDatasources(c *gin.Context) {
	instID, _ := strconv.ParseInt(c.Query("instance_id"), 10, 64)
	credID, _ := strconv.ParseInt(c.Query("credential_id"), 10, 64)
	if instID <= 0 || credID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "instance_id 与 credential_id 必填"})
		return
	}
	g, err := s.grafanaClientFor(c, instID, credID)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	code, body, err := g.ListDatasources(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	if code != http.StatusOK {
		c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("grafana 数据源清单 http %d", code)})
		return
	}
	var rows []struct {
		UID  string `json:"uid"`
		Name string `json:"name"`
		Type string `json:"type"`
		URL  string `json:"url"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "grafana 数据源清单解析失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rows})
}

// handleDispatchPanelBuild POST /api/panel-builds/:id/dispatch
// {grafana_instance_id, grafana_credential_id, grafana_datasource_uid}
func (s *Server) handleDispatchPanelBuild(c *gin.Context) {
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)
	b, err := s.DB.GetPanelBuild(id)
	if err != nil || b == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "构建不存在"})
		return
	}
	var req struct {
		GrafanaInstanceID    int64  `json:"grafana_instance_id"`
		GrafanaCredentialID  int64  `json:"grafana_credential_id"`
		GrafanaDatasourceUID string `json:"grafana_datasource_uid"`
		Lang                 string `json:"lang"` // 第四包件一：面板标题语言（zh|en；缺省 zh）
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.GrafanaInstanceID <= 0 || req.GrafanaCredentialID <= 0 || req.GrafanaDatasourceUID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "grafana_instance_id、grafana_credential_id、grafana_datasource_uid 必填"})
		return
	}
	var def model.PanelBuildDef
	if err := json.Unmarshal([]byte(b.Definition), &def); err != nil || len(def.Panels) == 0 {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "构建定义为空或损坏"})
		return
	}
	ds := s.builderDatasource(c, b.DatasourceID)
	if ds == nil {
		return
	}
	ctx := c.Request.Context()
	if a, ok := s.dsAuthFor(ds); ok {
		ctx = withDSAuth(ctx, a)
	}
	// 下发前数据检查：逐面板即时查询，无序列的面板点名拦截（不许空图下发）。
	// 模板面板含 $device 变量：探活时以真实 device_name 逐个替换试探，任一样本
	// 有序列即算有数据（看板本体保留变量，下钻切换不受影响）——单一样本会误杀：
	// 慢档设备在 rate 窗口内样本不足、或该设备此指标恒零时都查不到（2026-11-26
	// 活验实证：首样本 SIM-ACC-01 的错误率面板被误判空图）。取不到样本则按原句探。
	var empty []string
	var samples []string
	samplesTried := false
	var gnmiSamples []string
	gnmiSamplesTried := false
	for _, p := range def.Panels {
		probeQLs := []string{p.PromQL}
		if strings.Contains(p.PromQL, "$device") {
			if p.Source == "gnmi" {
				// gNMI 模板的 $device 取 source 标签（采集目标地址），与 SNMP 的
				// device_name 不是一回事，样本必须分开取。
				if !gnmiSamplesTried {
					gnmiSamples = dsLabelSamples(ctx, ds.BaseURL, "source", 6)
					gnmiSamplesTried = true
				}
				if len(gnmiSamples) > 0 {
					probeQLs = probeQLs[:0]
					for _, sv := range gnmiSamples {
						probeQLs = append(probeQLs, strings.ReplaceAll(p.PromQL, "$device", sv))
					}
				}
				n := 0
				var perr error
				for _, q := range probeQLs {
					n, perr = dsInstantCount(ctx, ds.BaseURL, q)
					if perr != nil || n > 0 {
						break
					}
				}
				if perr != nil {
					_ = s.DB.UpdatePanelBuildDispatch(b.ID, req.GrafanaInstanceID, req.GrafanaDatasourceUID, nowMs(), "数据检查失败："+perr.Error())
					c.JSON(http.StatusBadGateway, gin.H{"error": "数据检查失败（数据源不可达）：" + perr.Error()})
					return
				}
				if n == 0 {
					empty = append(empty, p.Title)
				}
				continue
			}
			if !samplesTried {
				samples = dsLabelSamples(ctx, ds.BaseURL, "device_name", 6)
				samplesTried = true
			}
			// 锚点设备优先（2026-11-26 华为品牌包实证）：品牌包/单机页模板锚定
			// 某一台设备，指标可能只在该设备上有数据（如厂商私有 MIB 指标）；
			// 通用样本前 6 个不含锚点时会整单误杀。面板带 DeviceID 时先探锚点名。
			probeNames := samples
			if p.DeviceID > 0 {
				if dev, derr := s.DB.GetDeviceByID(p.DeviceID); derr == nil && dev != nil && dev.Name != "" {
					probeNames = append([]string{dev.Name}, samples...)
				}
			}
			if len(probeNames) > 0 {
				probeQLs = probeQLs[:0]
				for _, sv := range probeNames {
					probeQLs = append(probeQLs, strings.ReplaceAll(p.PromQL, "$device", sv))
				}
			}
		}
		n := 0
		var err error
		for _, q := range probeQLs {
			// $index 是看板变量（ #3）：探活时放开为任意对象，只验序列存在。
			q = strings.ReplaceAll(q, "$index", ".*")
			n, err = dsInstantCount(ctx, ds.BaseURL, q)
			if err != nil || n > 0 {
				break
			}
		}
		if err != nil {
			_ = s.DB.UpdatePanelBuildDispatch(b.ID, req.GrafanaInstanceID, req.GrafanaDatasourceUID, nowMs(), "数据检查失败："+err.Error())
			c.JSON(http.StatusBadGateway, gin.H{"error": "数据检查失败（数据源不可达）：" + err.Error()})
			return
		}
		if n == 0 {
			empty = append(empty, p.Title)
		}
	}
	if len(empty) > 0 {
		msg := "以下面板在数据源中无数据，拒绝下发空图：" + strings.Join(empty, "、")
		_ = s.DB.UpdatePanelBuildDispatch(b.ID, req.GrafanaInstanceID, req.GrafanaDatasourceUID, nowMs(), msg)
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": msg})
		return
	}
	g, err := s.grafanaClientFor(c, req.GrafanaInstanceID, req.GrafanaCredentialID)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	version, err := g.Version(ctx)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	if err := g.DatasourceExists(ctx, req.GrafanaDatasourceUID); err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		return
	}
	// 第四包件一：改版构建（面板带 viz/gridPos）走新看板生成——gridPos 原样下发、editable 打开、
	// 标题按所选语言；件一·8 裁决③看板标题/说明带所选对象清单。旧构建保持原生成路径不变。
	if isBuilderV2(def.Panels) {
		bps := builderPanelsForDispatch(def.Panels, req.Lang)
		dashTitle, dashDesc := s.builderDashboardTitles(b.Name, def.Panels, req.Lang)
		dash := panelgen.BuildBuilderDashboard(dashTitle, dashDesc, b.UID, req.GrafanaDatasourceUID, panelgen.SchemaForVersion(version), bps)
		gotUID, uerr := g.UpsertAndVerify(ctx, dash, len(bps), req.GrafanaDatasourceUID)
		if uerr != nil {
			_ = s.DB.UpdatePanelBuildDispatch(b.ID, req.GrafanaInstanceID, req.GrafanaDatasourceUID, nowMs(), uerr.Error())
			c.JSON(http.StatusBadGateway, gin.H{"error": uerr.Error()})
			return
		}
		_ = s.DB.UpdatePanelBuildDispatch(b.ID, req.GrafanaInstanceID, req.GrafanaDatasourceUID, nowMs(), "")
		c.JSON(http.StatusOK, gin.H{"data": gin.H{
			"dashboard_uid": gotUID, "grafana_base": g.Base, "grafana_version": version,
			"schema_version": panelgen.SchemaForVersion(version), "panels": len(bps),
			"build_id": b.ID, "editable": true,
		}})
		return
	}
	specs := make([]*panelgen.PanelSpec, 0, len(def.Panels))
	for _, p := range def.Panels {
		kind := panelgen.KindGaugeSeries
		if p.Kind != "" {
			kind = panelgen.Kind(p.Kind)
		}
		specs = append(specs, &panelgen.PanelSpec{
			Symbol: p.Metric, OID: p.OID, Title: p.Title, PromQL: p.PromQL,
			Unit: p.Unit, Kind: kind,
			Decimals: p.Decimals, ColorMode: p.ColorMode, GraphMode: p.GraphMode,
			Thresholds: toPanelgenThresholds(p.ThresholdSteps), LegendCalcs: p.LegendCalcs,
			Legend: p.Legend, IndexLabel: p.IndexLabel, Enum: p.Enum, W: p.W, H: p.H,
			StateSet: p.StateSet, StringTable: p.StringTable, MergeTable: p.MergeTable, Group: p.Group,
			LinkField: p.LinkField, LinkURL: p.LinkURL,
			ExtraExpr: p.ExtraExpr, ExtraLegend: p.ExtraLegend,
		})
	}
	templated := false
	for _, p := range def.Panels {
		if p.Template {
			templated = true
		}
	}
	// 默认窗分档：单机模板短窗 15m、总览长窗 3h。
	panelgen.SetDashboardWindow(templated)
	dash := panelgen.BuildDashboard(b.Name, b.UID, req.GrafanaDatasourceUID, panelgen.SchemaForVersion(version), specs)
	if templated {
		// 单机页模板：设备变量（值=device_name 标签全集），面板靠 $device 切换设备。
		// 纯 gNMI 构建的变量取 source 标签（采集目标地址集），查询锚点换 gNMI 指标。
		varQuery := "label_values(ifHCInOctets, device_name)"
		hasGNMI, hasSNMP := false, false
		for _, p := range def.Panels {
			if p.Source == "gnmi" {
				hasGNMI = true
			}
			if p.Source == "snmp" {
				hasSNMP = true
			}
		}
		if hasGNMI && !hasSNMP {
			varQuery = "label_values(roce_state_buffer_ingress_utilization, source)"
		}
		vars := panelgen.DefaultVarChain()
		if hasGNMI && !hasSNMP {
			vars = []panelgen.TemplateVar{{Name: "device", Label: "设备", Query: varQuery}}
		}
		//  #3 变量链：任一面板查询带 $index → 追加对象变量，与设备
		// 变量成链（对象集查询嵌 $device，逐级联动）；锚点指标取首个带
		// $index 面板的符号（实体面指标），索引标签 entPhysicalName。
		for _, p := range def.Panels {
			if strings.Contains(p.PromQL, "$index") {
				anchor := p.Symbol
				if anchor == "" {
					anchor = "hwEntityOpticalTxPower"
				}
				vars = append(vars, panelgen.TemplateVar{
					Name: "index", Label: "对象", Multi: true, IncludeAll: true,
					Query: `label_values(` + anchor + `{device_name="$device"}, entPhysicalName)`,
				})
				break
			}
		}
		panelgen.ApplyTemplating(dash, req.GrafanaDatasourceUID, vars)
	}
	gotUID, err := g.UpsertAndVerify(ctx, dash, len(specs), req.GrafanaDatasourceUID)
	if err != nil {
		_ = s.DB.UpdatePanelBuildDispatch(b.ID, req.GrafanaInstanceID, req.GrafanaDatasourceUID, nowMs(), err.Error())
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	_ = s.DB.UpdatePanelBuildDispatch(b.ID, req.GrafanaInstanceID, req.GrafanaDatasourceUID, nowMs(), "")
	c.JSON(http.StatusOK, gin.H{"data": gin.H{
		"dashboard_uid": gotUID, "grafana_base": g.Base, "grafana_version": version,
		"schema_version": panelgen.SchemaForVersion(version), "panels": len(specs),
		"build_id": b.ID,
	}})
}
