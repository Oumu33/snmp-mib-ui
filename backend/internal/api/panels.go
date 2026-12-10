// panels.go —— MIB 面板包 API（H4）：映射表查询 / 平台内预览 / Grafana 下发。
//
// 预览硬口径（MIB-PANEL-PACKAGE.md「Bug 解法」1/5）：
//   - 生成前先探目标设备在 VM 里的真实序列：无序列 → 422 点名报错，绝不返回空图；
//   - rate() 窗口按实测采样间隔推导（调用方显式给间隔时从其值）；
//   - 状态面板在服务端把枚举值翻成登记名，未登记值显「未知」，不涂绿。
//
// 下发硬口径（解法 2）：先探 Grafana 版本选 schema → 按 UID 验数据源存在 →
// 同 UID 下发（overwrite）→ 回读校验面板数与数据源绑定，不一致判失败。
package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/panelgen"
)

// vmBase 采集面 VM 基址（与 device_ports 同 env/缺省口径）。
func vmBase() string {
	base := strings.TrimRight(os.Getenv(vmQueryBaseURLEnv), "/")
	if base == "" {
		base = vmQueryBaseURLDefault
	}
	return base
}

// handleListPanelMappings GET /api/mib/panel-mappings —— 可选映射表（隐藏项不列）。
func (s *Server) handleListPanelMappings(c *gin.Context) {
	out := make([]gin.H, 0, len(panelgen.Mappings))
	for _, m := range panelgen.Mappings {
		if m.Hidden {
			continue
		}
		out = append(out, gin.H{
			"symbol": m.Symbol, "oid": m.OID, "mib": m.MIB, "syntax": m.Syntax,
			"kind": m.Kind, "title": m.Title, "unit": m.Unit, "index_label": m.IndexLabel,
			"verified": m.Verified, "note": m.Note,
		})
	}
	c.JSON(http.StatusOK, gin.H{"data": out})
}

type previewReq struct {
	DeviceID              int64    `json:"device_id"`
	Symbols               []string `json:"symbols"`
	RangeMinutes          int      `json:"range_minutes"`
	ScrapeIntervalSeconds int      `json:"scrape_interval_seconds"`
}

type vmSeriesResp struct {
	Status string              `json:"status"`
	Data   []map[string]string `json:"data"`
}

type vmRangeResp struct {
	Status string `json:"status"`
	Data   struct {
		Result []struct {
			Metric map[string]string `json:"metric"`
			Values [][]any           `json:"values"`
			Value  []any             `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

func vmGet(ctx context.Context, url string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("vm http %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// probeMapping 按条目的探活符号全集逐个探（复合条目探操作数，P1-7）；
// 返回首个无序列的符号名（空串=全在）。
func probeMapping(ctx context.Context, m *panelgen.Mapping, deviceID int64) (string, error) {
	for _, ps := range m.ProbeSymbols() {
		n, err := probeSeries(ctx, ps, deviceID)
		if err != nil {
			return "", err
		}
		if n == 0 {
			return ps, nil
		}
	}
	return "", nil
}

// probeSeries 查某指标在该设备下是否有真实序列；返回序列数。
func probeSeries(ctx context.Context, metric string, deviceID int64) (int, error) {
	now := time.Now()
	q := fmt.Sprintf("%s/api/v1/series?match[]=%s&start=%d&end=%d",
		vmBase(), queryEscape(fmt.Sprintf(`%s{device_id="%d"}`, metric, deviceID)),
		now.Add(-time.Hour).Unix(), now.Unix())
	var r vmSeriesResp
	if err := vmGet(ctx, q, &r); err != nil {
		return 0, err
	}
	if r.Status != "success" {
		return 0, fmt.Errorf("vm series status=%s", r.Status)
	}
	return len(r.Data), nil
}

// detectIntervalSec 测采样间隔：raw 指标近 15 分钟 range（step 15s 请求，VM 按存量
// 采样返回），取首序列相邻样本时间差的中位数。测不到返回 0（调用方落缺省口径）。
func detectIntervalSec(ctx context.Context, metric string, deviceID int64) int {
	now := time.Now()
	start := now.Add(-15 * time.Minute)
	url := fmt.Sprintf("%s/api/v1/query_range?query=%s&start=%d&end=%d&step=15",
		vmBase(), queryEscape(fmt.Sprintf(`%s{device_id="%d"}`, metric, deviceID)), start.Unix(), now.Unix())
	var r vmRangeResp
	if err := vmGet(ctx, url, &r); err != nil || len(r.Data.Result) == 0 {
		return 0
	}
	vals := r.Data.Result[0].Values
	if len(vals) < 3 {
		return 0
	}
	diffs := []int{}
	prev := int64(0)
	for _, v := range vals {
		ts, ok := v[0].(float64)
		if !ok {
			continue
		}
		cur := int64(ts)
		if prev > 0 && cur > prev {
			diffs = append(diffs, int(cur-prev))
		}
		prev = cur
	}
	if len(diffs) == 0 {
		return 0
	}
	sort.Ints(diffs)
	return diffs[len(diffs)/2]
}

// handlePreviewPanels POST /api/mib/panels/preview —— 真数据预览（无数据报错，不空图）。
func (s *Server) handlePreviewPanels(c *gin.Context) {
	var req previewReq
	if err := c.ShouldBindJSON(&req); err != nil || req.DeviceID <= 0 || len(req.Symbols) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "device_id 与 symbols 必填"})
		return
	}
	if _, err := s.DB.GetDeviceByID(req.DeviceID); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "设备不存在"})
		return
	}
	if req.RangeMinutes <= 0 {
		req.RangeMinutes = 60
	}
	ctx := c.Request.Context()

	// 1) 映射校验＋序列探活（任一无序列 → 整单报错点名，不出半成品预览）
	firstMetric := ""
	for _, sym := range req.Symbols {
		m, ok := panelgen.Lookup(sym)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("OID %s 不在面板映射表中", sym)})
			return
		}
		if m.Hidden {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("OID %s 仅作计算依赖，不单独生成面板", sym)})
			return
		}
		if !m.Verified {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": fmt.Sprintf("OID %s 尚未过真机 walk 验真，拒绝生成", sym)})
			return
		}
		missing, err := probeMapping(ctx, m, req.DeviceID)
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("采集面 VM 查询失败：%v", err)})
			return
		}
		if missing != "" {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": fmt.Sprintf("设备 %d 在采集面无 %s 序列，无数据可预览（不生成空图）", req.DeviceID, missing)})
			return
		}
		if firstMetric == "" {
			firstMetric = m.ProbeSymbols()[0]
		}
	}

	// 2) 采样间隔：显式 > 实测 > 缺省（panelgen.RateWindow 内落缺省）
	interval := req.ScrapeIntervalSeconds
	if interval <= 0 {
		interval = detectIntervalSec(ctx, firstMetric, req.DeviceID)
	}

	// 3) 逐面板查数
	end := time.Now()
	start := end.Add(-time.Duration(req.RangeMinutes) * time.Minute)
	step := interval
	if step <= 0 {
		step = 120
	}
	if minStep := req.RangeMinutes * 60 / 200; step < minStep {
		step = minStep
	}
	panels := make([]gin.H, 0, len(req.Symbols))
	for _, sym := range req.Symbols {
		built, err := panelgen.BuildPanel(sym, req.DeviceID, interval)
		if err != nil {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
			return
		}
		// 基数分流（ #5，与下发同口径）：GaugeSeries 超阈拆聚合/TopN/清单。
		parts := []*panelgen.PanelSpec{built}
		if built.Kind == panelgen.KindGaugeSeries {
			if n, perr := probeSeries(ctx, built.Symbol, req.DeviceID); perr == nil {
				parts = panelgen.SplitByCardinality(built, n)
			}
		}
		for _, spec := range parts {
			panel := gin.H{"spec": spec}
			if spec.Kind == panelgen.KindTable {
				// 字符串表走瞬时查询：值恒为 1、真内容在同名标签（字符串原文）
				// 与关联键标签（名称列）里，整行标签一并回给前端成表。
				url := fmt.Sprintf("%s/api/v1/query?query=%s&time=%d", vmBase(), queryEscape(spec.PromQL), end.Unix())
				var r vmRangeResp
				if err := vmGet(ctx, url, &r); err != nil {
					c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("VM 查询失败：%v", err)})
					return
				}
				rows := make([]gin.H, 0, len(r.Data.Result))
				for _, sr := range r.Data.Result {
					// 字符串表：值在同名标签；数值清单（ #5 分流）：同名标签
					// 不存在，值在样本本身——回退取样本值，不许整列空白。
					val := sr.Metric[spec.Symbol]
					if val == "" && len(sr.Value) >= 2 {
						if s, ok := sr.Value[1].(string); ok {
							val = s
						}
					}
					rows = append(rows, gin.H{
						"index":  sr.Metric[spec.IndexLabel],
						"value":  val,
						"labels": sr.Metric,
					})
				}
				panel["rows"] = rows
			} else if spec.Kind == panelgen.KindStatus {
				// 状态面板走瞬时查询，服务端翻枚举名（未登记值显「未知」）
				url := fmt.Sprintf("%s/api/v1/query?query=%s&time=%d", vmBase(), queryEscape(spec.PromQL), end.Unix())
				var r vmRangeResp
				if err := vmGet(ctx, url, &r); err != nil {
					c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("VM 查询失败：%v", err)})
					return
				}
				m, _ := panelgen.Lookup(sym)
				rows := make([]gin.H, 0, len(r.Data.Result))
				for _, sr := range r.Data.Result {
					if len(sr.Value) < 2 {
						continue
					}
					raw, _ := sr.Value[1].(string)
					fv, _ := strconv.ParseFloat(raw, 64)
					status := m.EnumName(int64(fv))
					if spec.StateSet {
						// 状态集形态：值恒为 1、真状态在同名标签里（旧实现按值翻枚举
						// 会把 down 也报成 up——P0-3 实证修复）；标签值须是登记枚举名，
						// 未登记一律「未知」灰态。
						name := sr.Metric[spec.Symbol]
						status = "未知"
						for _, en := range m.Enum {
							if en == name {
								status = name
								break
							}
						}
					}
					rows = append(rows, gin.H{
						"index": sr.Metric[spec.IndexLabel], "value": fv,
						"status": status,
					})
				}
				panel["rows"] = rows
			} else {
				url := fmt.Sprintf("%s/api/v1/query_range?query=%s&start=%d&end=%d&step=%d",
					vmBase(), queryEscape(spec.PromQL), start.Unix(), end.Unix(), step)
				var r vmRangeResp
				if err := vmGet(ctx, url, &r); err != nil {
					c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("VM 查询失败：%v", err)})
					return
				}
				series := make([]gin.H, 0, len(r.Data.Result))
				for _, sr := range r.Data.Result {
					pts := make([][]any, 0, len(sr.Values))
					for _, v := range sr.Values {
						if len(v) == 2 {
							pts = append(pts, v)
						}
					}
					series = append(series, gin.H{"labels": sr.Metric, "points": pts})
				}
				panel["series"] = series
			}
			panels = append(panels, panel)
		}
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{
		"device_id": req.DeviceID, "vm_base": vmBase(),
		"scrape_interval_seconds": interval, "panels": panels,
	}})
}

type dispatchReq struct {
	DeviceID              int64    `json:"device_id"`
	Symbols               []string `json:"symbols"`
	GrafanaBaseURL        string   `json:"grafana_base_url"`
	GrafanaCredentialID   int64    `json:"grafana_credential_id"`
	DatasourceUID         string   `json:"datasource_uid"`
	ScrapeIntervalSeconds int      `json:"scrape_interval_seconds"`
}

// handleDispatchPanels POST /api/mib/panels/dispatch —— 下发 Grafana 并回读校验。
func (s *Server) handleDispatchPanels(c *gin.Context) {
	var req dispatchReq
	if err := c.ShouldBindJSON(&req); err != nil || req.DeviceID <= 0 || len(req.Symbols) == 0 ||
		req.GrafanaBaseURL == "" || req.GrafanaCredentialID <= 0 || req.DatasourceUID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "device_id、symbols、grafana_base_url、grafana_credential_id、datasource_uid 必填"})
		return
	}
	dev, err := s.DB.GetDeviceByID(req.DeviceID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "设备不存在"})
		return
	}
	// 面板先全量生成（任一拒绝 → 整单不下发）
	specs := make([]*panelgen.PanelSpec, 0, len(req.Symbols))
	for _, sym := range req.Symbols {
		spec, err := panelgen.BuildPanel(sym, req.DeviceID, req.ScrapeIntervalSeconds)
		if err != nil {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
			return
		}
		// 基数分流（ #5）：GaugeSeries 实查序列超阈 → 聚合＋TopN＋清单，
		// 不许全实例糊一张时序图；清单下钻链接在此按设备名补全。
		if spec.Kind == panelgen.KindGaugeSeries {
			if n, perr := probeSeries(c.Request.Context(), spec.Symbol, req.DeviceID); perr == nil {
				parts := panelgen.SplitByCardinality(spec, n)
				for _, ps := range parts {
					if ps.LinkField != "" {
						ps.LinkURL = fmt.Sprintf("/d/mibui-snmp-device?var-device=%s&var-index=${__value}", url.QueryEscape(dev.Name))
					}
				}
				specs = append(specs, parts...)
				continue
			}
		}
		specs = append(specs, spec)
	}
	// 序列探活（与预览同守卫：任一符号在采集面无序列 → 整单拒绝，不下发空图；
	// 复合符号探其操作数，P1-7）
	for _, sym := range req.Symbols {
		m, _ := panelgen.Lookup(sym)
		missing, err := probeMapping(c.Request.Context(), m, req.DeviceID)
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": fmt.Sprintf("采集面 VM 查询失败：%v", err)})
			return
		}
		if missing != "" {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": fmt.Sprintf("设备 %d 在采集面无 %s 序列，无数据不下发（不生成空图）", req.DeviceID, missing)})
			return
		}
	}
	// 凭据解密（审计口径同 credentials.go：明文只驻内存）
	cred, err := s.DB.GetCredentialFullByID(req.GrafanaCredentialID)
	if err != nil || cred == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "grafana 凭据不存在"})
		return
	}
	u := currentUser(c)
	plain, err := s.MK.DecryptWithAudit(s.DB, &u.ID, u.Username, model.AuditTargetCredential,
		strconv.FormatInt(req.GrafanaCredentialID, 10), cred.SecretEnc)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "grafana 凭据解密失败"})
		return
	}
	secret := strings.TrimSpace(string(plain))
	auth := "Bearer " + secret
	if strings.Contains(secret, ":") {
		auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(secret))
	}
	g := &panelgen.GrafanaClient{Base: req.GrafanaBaseURL, Auth: auth}
	ctx := c.Request.Context()
	version, err := g.Version(ctx)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	if err := g.DatasourceExists(ctx, req.DatasourceUID); err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
		return
	}
	uid := fmt.Sprintf("mibui-dev-%d-panels", req.DeviceID)
	title := fmt.Sprintf("SNMP 设备 %s MIB 面板", dev.Name)
	dash := panelgen.BuildDashboard(title, uid, req.DatasourceUID, panelgen.SchemaForVersion(version), specs)
	gotUID, err := g.UpsertAndVerify(ctx, dash, len(specs), req.DatasourceUID)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{
		"dashboard_uid": gotUID, "grafana_version": version,
		"schema_version": panelgen.SchemaForVersion(version), "panels": len(specs),
		"device_id": req.DeviceID,
	}})
}
