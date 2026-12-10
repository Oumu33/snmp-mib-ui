// quality.go —— 采集质量查询 L1（返工书 6 采集质量页点亮，task-fix-placeholders）。
// 口径（DESIGN B11 定版「消费四源合成不另起判定」）：本口只读 health_observations
// 最近一轮四源合成结果做投影，不重算、不新起判定、不编数据：
//   - 静默设备=设备节点「源四数据新鲜度」down（超 2 周期无样本/超绝对阈值——四源口径的静默；
//     该源只在设备有采集预期（登记周期或抓取面在库）时适用，即「有目标」前提内建）；
//   - 静默组件实例=实例节点「源一部署记录」适用（有部署）且「源三数据面」down（up=0 连续超阈值周期）；
//   - 数据新鲜度列表=设备节点源四逐行（state/最近样本时刻/证据注记）；
//   - 缺失 series=源三/源四 Detail.selector 且 samples==0（合成时已取证的选择器，零样本即缺失）。
//
// 无合成记录时如实 available=false 并给引导（先运行 POST /api/health/synthesis/run），禁编空清单冒充。
package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/healthsynth"
)

// handleQualitySilentDevices GET /api/quality/silent-devices（登录即可）。
func (s *Server) handleQualitySilentDevices(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	s.runQualityOverview(c)
}

// handleQualityOverview GET /api/quality（直查入口，ZV172 首件：与 GET /api/quality/silent-devices
// 同一四源投影管线同一响应 schema——不引第二套实现；真实数据优先，无合成记录时
// available=false + unavailable_reason 如实显形（不编数据、不涂绿，DESIGN B11 口径）。
// 本口无查询参数，无参直查）。
func (s *Server) handleQualityOverview(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	s.runQualityOverview(c)
}

// runQualityOverview 四源投影共享管线（GET /api/quality 与 GET /api/quality/silent-devices
// 两入口同一实现——禁两套实现；schema 与 B11「不另起判定」口径以本函数为唯一事实源）。
func (s *Server) runQualityOverview(c *gin.Context) {
	rows, err := s.DB.LatestHealthAll()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	out := qualityProjection(rows)
	// 名册补齐（查得到的补名字与档案周期；查不到如实留空——悬空节点也是事实）。
	if devs, err := s.DB.ListDevicesFull(); err == nil {
		byID := map[int64]model.Device{}
		for _, d := range devs {
			byID[d.ID] = d
		}
		for i := range out.Freshness {
			if d, ok := byID[out.Freshness[i].DeviceID]; ok {
				out.Freshness[i].DeviceName = d.Name
				if d.CollectIntervalSec != nil && *d.CollectIntervalSec > 0 {
					v := int64(*d.CollectIntervalSec)
					out.Freshness[i].CollectCycle = &v
				}
			}
		}
		for i := range out.SilentDevices {
			if d, ok := byID[out.SilentDevices[i].DeviceID]; ok {
				out.SilentDevices[i].DeviceName = d.Name
				if d.CollectIntervalSec != nil && *d.CollectIntervalSec > 0 {
					v := int64(*d.CollectIntervalSec)
					out.SilentDevices[i].CollectCycle = &v
				}
			}
		}
	}
	if insts, err := s.DB.ListInstances(); err == nil {
		byID := map[int64]model.ComponentInstance{}
		for _, in := range insts {
			byID[in.ID] = in
		}
		for i := range out.SilentInstances {
			if in, ok := byID[out.SilentInstances[i].InstanceID]; ok {
				out.SilentInstances[i].ComponentKey = in.ComponentKey
				out.SilentInstances[i].HostID = in.HostID
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         out,
		"generated_at": nowMs(),
		"data_time":    dataTimeOut(valOrZero(out.ComputedAt)),
		"note":         "数据来自最近一轮健康检查（不在本页另行判定）；清单为空不等于没有静默，无检查记录时请先运行一次健康检查",
	})
}

// ---- 投影结构 ----

type qualityDeviceRow struct {
	DeviceID     int64  `json:"device_id"`
	DeviceName   string `json:"device_name,omitempty"`
	NodeID       int64  `json:"node_id"`
	State        string `json:"state"`
	CollectCycle *int64 `json:"collect_cycle_sec,omitempty"`
	LastSampleAt *int64 `json:"last_sample_at,omitempty"`
	Evidence     string `json:"evidence"`
}

type qualityInstanceRow struct {
	InstanceID   int64  `json:"instance_id"`
	ComponentKey string `json:"component_key,omitempty"`
	HostID       int64  `json:"host_id,omitempty"`
	State        string `json:"state"`
	LastSampleAt *int64 `json:"last_sample_at,omitempty"`
	Evidence     string `json:"evidence"`
}

type qualityMissingSeries struct {
	NodeRef  string `json:"node_ref"`
	Selector string `json:"selector"`
	Reason   string `json:"reason"`
}

type qualityOut struct {
	Available         bool                   `json:"available"` // false=无合成记录（禁拿空清单冒充无静默）
	UnavailableReason string                 `json:"unavailable_reason,omitempty"`
	ComputedAt        *int64                 `json:"computed_at,omitempty"`
	VMReachable       *bool                  `json:"vm_reachable,omitempty"`
	GreyAll           bool                   `json:"grey_all"`
	SilentDevices     []qualityDeviceRow     `json:"silent_devices"`
	SilentInstances   []qualityInstanceRow   `json:"silent_instances"`
	Freshness         []qualityDeviceRow     `json:"freshness"`
	MissingSeries     []qualityMissingSeries `json:"missing_series"`
	Counts            map[string]int         `json:"counts"`
}

// 四源 sources JSON 的解析形态（healthsynth.srcOut 的读取侧镜像）。
type qualitySource struct {
	State      string         `json:"state"`
	Applicable bool           `json:"applicable"`
	At         *int64         `json:"at"`
	Note       string         `json:"note"`
	Detail     map[string]any `json:"detail"`
}

func qualityProjection(rows []model.HealthObservation) *qualityOut {
	out := &qualityOut{
		Available:       len(rows) > 0,
		SilentDevices:   []qualityDeviceRow{},
		SilentInstances: []qualityInstanceRow{},
		Freshness:       []qualityDeviceRow{},
		MissingSeries:   []qualityMissingSeries{},
		Counts:          map[string]int{},
	}
	if !out.Available {
		out.UnavailableReason = "尚无健康检查记录——请先运行一次健康检查；没有检查结果时本页不显示清单"
		return out
	}
	for i := range rows {
		o := rows[i]
		if o.ComputedAt > valOrZero(out.ComputedAt) {
			v := o.ComputedAt
			out.ComputedAt = &v
		}
		// VM 可达性/置灰为全轮口径：任一行 basis 携带即透出（同轮一致）。
		if out.VMReachable == nil {
			var basis struct {
				VMReachable bool `json:"vm_reachable"`
				GreyAll     bool `json:"grey_all"`
			}
			if json.Unmarshal([]byte(o.Basis), &basis) == nil && o.Basis != "" {
				out.VMReachable = &basis.VMReachable
				out.GreyAll = basis.GreyAll
			}
		}
		out.Counts["nodes"]++
		out.Counts["state_"+o.State]++

		var sources map[string]qualitySource
		if json.Unmarshal([]byte(o.Sources), &sources) != nil || sources == nil {
			continue
		}
		switch {
		case strings.HasPrefix(o.NodeID, "device:"):
			devID := nodeNumeric(o.NodeID)
			fresh, hasFresh := sources[healthsynth.SrcFreshness]
			if hasFresh && fresh.Applicable {
				row := qualityDeviceRow{
					DeviceID: devID, NodeID: devID, State: fresh.State,
					LastSampleAt: fresh.At, Evidence: fresh.Note,
					CollectCycle: cycleFromNote(fresh.Note),
				}
				out.Freshness = append(out.Freshness, row)
				if fresh.State == model.HealthDown {
					out.SilentDevices = append(out.SilentDevices, row)
				}
			}
			// 缺失 series：数据面/新鲜度零样本取证（合成时已记录 selector，禁二次查询）。
			collectMissing(o.NodeID, out, sources[healthsynth.SrcDataPlane])
			collectMissing(o.NodeID, out, sources[healthsynth.SrcFreshness])
		case strings.HasPrefix(o.NodeID, "component_instance:"):
			deploySrc, hasDeploy := sources[healthsynth.SrcDeployRecord]
			dpSrc, hasDP := sources[healthsynth.SrcDataPlane]
			if hasDeploy && deploySrc.Applicable && hasDP && dpSrc.Applicable && dpSrc.State == model.HealthDown {
				out.SilentInstances = append(out.SilentInstances, qualityInstanceRow{
					InstanceID: nodeNumeric(o.NodeID), State: dpSrc.State,
					LastSampleAt: dpSrc.At, Evidence: dpSrc.Note,
				})
			}
			collectMissing(o.NodeID, out, dpSrc)
		}
	}
	return out
}

// collectMissing 源 Detail.selector 且 samples==0 → 缺失 series 提示（复用合成取证）。
func collectMissing(nodeRef string, out *qualityOut, src qualitySource) {
	if !src.Applicable || src.Detail == nil {
		return
	}
	sel, _ := src.Detail["selector"].(string)
	if sel == "" {
		return
	}
	samples, _ := src.Detail["samples"].(float64)
	if samples != 0 {
		return
	}
	out.MissingSeries = append(out.MissingSeries, qualityMissingSeries{
		NodeRef: nodeRef, Selector: sel, Reason: src.Note,
	})
}

// nodeNumeric "device:7"/"component_instance:3" → 数值段（无段=0）。
func nodeNumeric(ref string) int64 {
	i := strings.IndexByte(ref, ':')
	if i < 0 {
		return 0
	}
	v, _ := strconv.ParseInt(ref[i+1:], 10, 64)
	return v
}

// cycleFromNote 四源注记携带的采集周期（引擎注记「周期=%ds」定版词；档案补齐优先，此处兜底）。
func cycleFromNote(note string) *int64 {
	i := strings.Index(note, "周期=")
	if i < 0 {
		return nil
	}
	rest := note[i+len("周期="):]
	j := 0
	for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
		j++
	}
	if j == 0 {
		return nil
	}
	v, err := strconv.ParseInt(rest[:j], 10, 64)
	if err != nil || v <= 0 {
		return nil
	}
	return &v
}

func valOrZero(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
