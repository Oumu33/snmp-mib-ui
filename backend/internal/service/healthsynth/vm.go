// Package healthsynth —— 四源健康合成引擎（SPEC 7.1/7.2、DESIGN §5 落地）。
// vm.go：VictoriaMetrics 数据面客户端（源三 up / 源四设备新鲜度的唯一查询通道）。
// 前端与判定链零直查 VM（SPEC 7.1）——只有本引擎按周期批量查询。
package healthsynth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"time"
)

// VMPoint 一条时序点（值一律按 float64 承载，up/timestamp 都够用）。
type VMPoint struct {
	TS  int64 // unix 秒
	Val float64
}

type vmResp struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Values [][]any           `json:"values"`
			Value  []any             `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

// VMClient VictoriaMetrics 查询客户端（2s 超时；错误一律显形不吞）。
type VMClient struct {
	Base string // http://host:port（合成引擎按库内 victoria-metrics 实例解析）
	HTTP *http.Client
}

func (v *VMClient) client() *http.Client {
	if v.HTTP != nil {
		return v.HTTP
	}
	return &http.Client{Timeout: 2 * time.Second}
}

// Health GET /health（官方端点）。
func (v *VMClient) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.Base+"/health", nil)
	if err != nil {
		return err
	}
	resp, err := v.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("vm /health http_code=%d", resp.StatusCode)
	}
	return nil
}

// queryRange /api/v1/query_range（step 秒步长）。
func (v *VMClient) queryRange(ctx context.Context, query string, start, end time.Time, stepSec int) (map[string][]VMPoint, error) {
	q := url.Values{}
	q.Set("query", query)
	q.Set("start", fmt.Sprintf("%d", start.Unix()))
	q.Set("end", fmt.Sprintf("%d", end.Unix()))
	q.Set("step", fmt.Sprintf("%ds", stepSec))
	return v.do(ctx, "/api/v1/query_range?"+q.Encode(), true)
}

// queryInstant /api/v1/query（即时求值；返回每序列最新点）。
func (v *VMClient) queryInstant(ctx context.Context, query string, at time.Time) (map[string][]VMPoint, error) {
	q := url.Values{}
	q.Set("query", query)
	if !at.IsZero() {
		q.Set("time", fmt.Sprintf("%d", at.Unix()))
	}
	return v.do(ctx, "/api/v1/query?"+q.Encode(), false)
}

func (v *VMClient) do(ctx context.Context, path string, ranged bool) (map[string][]VMPoint, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.Base+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := v.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vm query http_code=%d", resp.StatusCode)
	}
	var out vmResp
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.Status != "success" {
		return nil, fmt.Errorf("vm query status=%s", out.Status)
	}
	series := map[string][]VMPoint{}
	for _, r := range out.Data.Result {
		key := seriesKey(r.Metric)
		if ranged {
			for _, p := range r.Values {
				ts, val := toPoint(p)
				series[key] = append(series[key], VMPoint{TS: ts, Val: val})
			}
		} else if len(r.Value) == 2 {
			ts, val := toPoint(r.Value)
			series[key] = append(series[key], VMPoint{TS: ts, Val: val})
		}
	}
	for k := range series {
		ps := series[k]
		sort.Slice(ps, func(i, j int) bool { return ps[i].TS < ps[j].TS })
		series[k] = ps
	}
	return series, nil
}

func toPoint(p []any) (int64, float64) {
	var ts int64
	var val float64
	if len(p) > 0 {
		if f, ok := p[0].(float64); ok {
			ts = int64(f)
		} else if s, ok := p[0].(string); ok {
			fmt.Sscanf(s, "%d", &ts)
		}
	}
	if len(p) > 1 {
		if s, ok := p[1].(string); ok {
			fmt.Sscanf(s, "%g", &val)
		}
	}
	return ts, val
}

// seriesKey 序列标识（job+instance+device_id 拼接，够排障定位）。
func seriesKey(m map[string]string) string {
	return m["job"] + "|" + m["instance"] + "|" + m["device_id"] + "|" + m["module"]
}

// UpTrailingZeros up 序列的窗口尾段连续 0 周期数（连续 ≥downCycles 红、1–warnCycles 黄）。
// points 来自 step=采集周期的 query_range；序列在窗口尾端 up=1 则连续 0 数为 0。
func UpTrailingZeros(points []VMPoint) int {
	if len(points) == 0 {
		return -1 // 无样本
	}
	n := 0
	for i := len(points) - 1; i >= 0 && points[i].Val == 0; i-- {
		n++
	}
	return n
}

// UpAnyOn 窗口内是否有 up=1 样本（区分「一直在抓只是末尾失败」与「整窗无成功」）。
func UpAnyOn(points []VMPoint) bool {
	for _, p := range points {
		if p.Val == 1 {
			return true
		}
	}
	return false
}
