package configgen

// ingest_check.go —— 入库验证（，2026-12-04 用户亲点第 9 件）：四引擎实测此前只测
// 「采集端 SNMP GET 抓到值」，缺最后一环——数据有没有真进 VictoriaMetrics。本检查按
// 6.3.2 标签契约（device_id/module）回查 VM 业务样本（口径与部署终判步三一致：排除
// up/scrape_* 合成系），逐设备给四态结论：
//   fresh  窗内有样本且近新鲜窗内仍在产出（链路活着在入库）
//   stale  窗内有样本但新鲜窗零产出（入过库、现在断了——如实区分，不冒充活）
//   absent 窗内零业务样本（没入库：未部署/未下发/链路未通，按采集器状态注记归因）
//   unknown VM 不可达，证据不可得（如实挂起，不判未入库）
// 本检查是证据面，不进落选择集硬闸：入库与否取决于部署/下发状态（ 已部署闸的
// 领域），与 OID 勾选正确性是两回事，混闸会把「还没部署」误判成「选错 OID」。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
)

// defaultIngestVMBaseURL 与 deploy.defaultVMBaseURL 同值（本机共置口径）：两处证据源
// 必须查同一个 VM，禁各查各的得出两套结论。
const defaultIngestVMBaseURL = "http://127.0.0.1:8428"

const (
	ingestWindowSec = 900 // 总窗 15 分钟：覆盖最慢轮询档（300s）的 3 个周期
	ingestFreshSec  = 180 // 新鲜窗 3 分钟：窗内有产出=链路当前活着
)

// IngestModuleResult 单 module 窗内业务样本数。
type IngestModuleResult struct {
	Module  string `json:"module"`
	Samples int64  `json:"samples"`
}

// IngestDeviceResult 单设备入库验证结论。
type IngestDeviceResult struct {
	DeviceID    int64                `json:"device_id"`
	DeviceName  string               `json:"device_name"`
	Verdict     string               `json:"verdict"` // fresh|stale|absent|unknown
	WindowTotal int64                `json:"window_samples"`
	FreshTotal  int64                `json:"fresh_samples"`
	Modules     []IngestModuleResult `json:"modules"`
	// CollectorDeployed 采集归属实例是否已部署（nil=设备无采集归属）——absent 时的
	// 第一归因面：采集器都没部署，VM 里当然不会有数。
	CollectorDeployed *bool  `json:"collector_deployed"`
	CollectorStatus   string `json:"collector_status,omitempty"`
}

// IngestCheckResult 入库验证整单结果。
type IngestCheckResult struct {
	VMReachable bool                 `json:"vm_reachable"`
	VMEndpoint  string               `json:"vm_endpoint"`
	WindowSec   int                  `json:"window_sec"`
	FreshSec    int                  `json:"fresh_sec"`
	Devices     []IngestDeviceResult `json:"devices"`
	CheckedAt   int64                `json:"checked_at"` // unix ms
}

// ingestVMClient VM 查询面（与 deploy.vmEvidence 同形态：/health 探活、
// 集群形态回退最小查询；/api/v1/query 取数）。
type ingestVMClient struct {
	base   string
	client *http.Client
}

func newIngestVMClient(base string) *ingestVMClient {
	if strings.TrimSpace(base) == "" {
		base = defaultIngestVMBaseURL
	}
	return &ingestVMClient{base: strings.TrimRight(base, "/"), client: &http.Client{Timeout: 5 * time.Second}}
}

func (v *ingestVMClient) probe(ctx context.Context, u string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode == http.StatusOK
}

func (v *ingestVMClient) reachable(ctx context.Context) bool {
	if v.probe(ctx, v.base+"/health") {
		return true
	}
	return v.probe(ctx, v.base+"/api/v1/query?query=1")
}

type vmVectorRow struct {
	Metric map[string]string `json:"metric"`
	Value  []json.RawMessage `json:"value"`
}

// queryModuleCounts 按 module 分组查窗内业务样本数（device_id 圈定单设备）。
func (v *ingestVMClient) queryModuleCounts(ctx context.Context, deviceID int64, modules []string, windowSec int) (map[string]int64, error) {
	filter := fmt.Sprintf(`{__name__!~"up|scrape_.*", device_id="%d"`, deviceID)
	if len(modules) > 0 {
		quoted := make([]string, 0, len(modules))
		for _, m := range modules {
			quoted = append(quoted, regexp.QuoteMeta(m))
		}
		// module 标签可能是逗号合并串（同批 module 合并抓取）——按成员匹配：
		// (^|,)成员(,|$)，两侧 .* 吃掉串的其余成员（PromQL 正则全锚定）。
		filter += fmt.Sprintf(`, module=~".*(^|,)(%s)(,|$).*"`, strings.Join(quoted, "|"))
	}
	// 注：筛选串不带闭合 }——由下方 expr 模板的 %s} 统一收口（改一处漏一处会双闭合）。
	expr := fmt.Sprintf(`sum by (module) (count_over_time(%s}[%ds]))`, filter, windowSec)
	u := v.base + "/api/v1/query?query=" + url.QueryEscape(expr)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("VM 查询 HTTP %d", resp.StatusCode)
	}
	var out struct {
		Data struct {
			Result []vmVectorRow `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("VM 响应不可解析: %w", err)
	}
	counts := map[string]int64{}
	for _, row := range out.Data.Result {
		if len(row.Value) != 2 {
			continue
		}
		var raw string
		if err := json.Unmarshal(row.Value[1], &raw); err != nil {
			continue
		}
		n, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			continue
		}
		counts[row.Metric["module"]] += int64(n)
	}
	return counts, nil
}

// moduleSamples 单 module 样本数：平台生成的抓取任务把同批 module 合并进一个
// job，样本 module 标签是逗号合并串（如 "if_mib,system_poll"）——按成员归属
// 计数（原始标签与所问 module 全等，或其逗号成员集含所问 module）。
func moduleSamples(counts map[string]int64, module string) int64 {
	var total int64
	for raw, n := range counts {
		if raw == module {
			total += n
			continue
		}
		for _, part := range strings.Split(raw, ",") {
			if strings.TrimSpace(part) == module {
				total += n
				break
			}
		}
	}
	return total
}

// CheckIngestion 逐设备入库验证。modules 空=该设备全部 module（不加 module 过滤）。
func (s *Service) CheckIngestion(ctx context.Context, deviceIDs []int64, modules []string) (*IngestCheckResult, error) {
	if len(deviceIDs) == 0 {
		return nil, &ValidationError{Code: "bad_request", Message: "device_ids 必填（入库验证按设备回查 VM）"}
	}
	vm := newIngestVMClient(s.VMBaseURL)
	res := &IngestCheckResult{
		VMEndpoint: vm.base,
		WindowSec:  ingestWindowSec,
		FreshSec:   ingestFreshSec,
		CheckedAt:  time.Now().UnixMilli(),
		Devices:    make([]IngestDeviceResult, 0, len(deviceIDs)),
	}
	res.VMReachable = vm.reachable(ctx)
	for _, id := range deviceIDs {
		dr := IngestDeviceResult{DeviceID: id, Verdict: "unknown", Modules: []IngestModuleResult{}}
		dev, err := s.DB.GetDeviceFull(id)
		if err != nil {
			return nil, err
		}
		if dev == nil {
			return nil, &ValidationError{Code: "invalid_reference", Message: fmt.Sprintf("设备 %d 不存在", id)}
		}
		dr.DeviceName = dev.Name
		if dev.CollectorInstanceID != nil {
			if inst, ierr := s.DB.GetInstanceByID(*dev.CollectorInstanceID); ierr == nil && inst != nil {
				deployed := inst.Status != model.InstanceUndeployed
				dr.CollectorDeployed = &deployed
				dr.CollectorStatus = inst.Status
			}
		}
		if res.VMReachable {
			win, werr := vm.queryModuleCounts(ctx, id, modules, ingestWindowSec)
			if werr != nil {
				return nil, werr
			}
			fresh, ferr := vm.queryModuleCounts(ctx, id, modules, ingestFreshSec)
			if ferr != nil {
				return nil, ferr
			}
			// module 明细以请求清单为准（空=VM 实际返回面）；样本数按窗聚合。
			mods := modules
			if len(mods) == 0 {
				for m := range win {
					mods = append(mods, m)
				}
			}
			for _, m := range mods {
				dr.Modules = append(dr.Modules, IngestModuleResult{Module: m, Samples: moduleSamples(win, m)})
			}
			// 窗内总量按原始标签组各计一次（合并标签组不按成员重复计）。
			for _, n := range win {
				dr.WindowTotal += n
			}
			for _, n := range fresh {
				dr.FreshTotal += n
			}
			switch {
			case dr.WindowTotal == 0:
				dr.Verdict = "absent"
			case dr.FreshTotal == 0:
				dr.Verdict = "stale"
			default:
				dr.Verdict = "fresh"
			}
		}
		res.Devices = append(res.Devices, dr)
	}
	return res, nil
}
