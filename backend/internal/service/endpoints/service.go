// Package endpoints —— 端点指向服务（endpoints 线；用户 2026-10-31 亲定需求）：
// 平台侧可编辑的部署后地址指向（按主机/按部署粒度），默认值=各消费面既有派生口径，
// 改值有校验（格式+可达性预检）与审计；四处消费面（configgen 生成、健康探活、边 series
// 取数、图关系）统一读 repo.OverrideForInstance 一份覆盖数据。
// 预检语义：格式必过才受理；可达性预检（TCP 拨测 + HTTP GET /health→/ 探测）不过=422 拒绝
// 且结构化原因显形（校验不过不许落值，与 WP-06 配置闭环同纪律）；无 force 活口。
package endpoints

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// precheckTimeout 预检拨测时限（3s——显著低于探活 2s 的两倍余量，编辑期动作非运行时路径）。
const precheckTimeout = 3 * time.Second

// Service 端点指向服务。
type Service struct {
	DB     *repo.DB
	HTTP   *http.Client // nil=默认（预检 HTTP 探测）
	Now    func() time.Time
	Prober func(ctx context.Context, addr string) PrecheckResult // 注入点（单测 fake；nil=真实拨测）
}

// PrecheckResult 一次可达性预检回执（结构化，随指向行留痕）。
type PrecheckResult struct {
	Reachable bool   `json:"reachable"`
	HTTPCode  int    `json:"http_code,omitempty"`
	ErrKind   string `json:"err_kind,omitempty"` // timeout|refused|other
	ErrMsg    string `json:"err_msg,omitempty"`  // 脱敏
	At        int64  `json:"at,omitempty"`       // unix ms
}

// ServiceError 可预期失败（api 层按 Status/Code 透出，禁裸 500）。
type ServiceError struct {
	Status  int
	Code    string
	Message string
	Details any
}

func (e *ServiceError) Error() string { return e.Message }

func errf(status int, code, format string, args ...any) *ServiceError {
	return &ServiceError{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

// Precheck 对候选端点做格式+可达性预检（不落库；编辑前预检口）。
func (s *Service) Precheck(endpoint string) (map[string]any, error) {
	if err := repo.ValidateEndpointFormat(endpoint); err != nil {
		return map[string]any{"format_ok": false, "reachable": false, "error": err.Error()},
			errf(422, "endpoint_format_invalid", "%s", err.Error())
	}
	res := s.probe(endpoint)
	out := map[string]any{"format_ok": true, "endpoint": endpoint, "reachable": res.Reachable}
	if res.HTTPCode > 0 {
		out["http_code"] = res.HTTPCode
	}
	if res.ErrKind != "" {
		out["err_kind"] = res.ErrKind
		out["error"] = res.ErrMsg
	}
	return out, nil
}

// SetRequest 设指向入参。
type SetRequest struct {
	HostID       int64  `json:"host_id"`
	InstanceID   *int64 `json:"instance_id"`
	ComponentKey string `json:"component_key"`
	Endpoint     string `json:"endpoint"`
	Note         string `json:"note"`
}

// SetOutcome 设指向回执：指向行 + 设值前解析值（审计对账）+ 影响面提示。
type SetOutcome struct {
	Pointing *model.EndpointPointing `json:"pointing"`
	Created  bool                    `json:"created"`
	Precheck PrecheckResult          `json:"precheck"`
	Affected []AffectedTarget        `json:"affected"`
	Note     string                  `json:"note"`
}

// AffectedTarget 指向变更的影响面行（提示口径：需重新生成并下发的 configgen 产物 +
// 即时生效面注记）。
type AffectedTarget struct {
	ConfigTargetID int64  `json:"config_target_id"`
	ComponentKey   string `json:"component_key"`
	FilePath       string `json:"file_path"`
	InstanceID     *int64 `json:"instance_id,omitempty"`
	Reason         string `json:"reason"`
}

// Set 设指向主流程：作用域实体校验 → 格式校验 → 可达性预检（不过=422 拒绝）→ 落库+审计
// → 影响面推导。
func (s *Service) Set(req *SetRequest, actor repo.AuditActor) (*SetOutcome, error) {
	if req.HostID <= 0 {
		return nil, errf(422, "invalid_scope", "host_id 必填")
	}
	h, err := s.DB.GetHost(req.HostID)
	if err != nil {
		return nil, err
	}
	if h == nil {
		return nil, errf(404, "host_not_found", "主机 %d 不存在", req.HostID)
	}
	comp, err := s.DB.GetComponentByKey(req.ComponentKey)
	if err != nil {
		return nil, err
	}
	if comp == nil {
		return nil, errf(422, "component_unknown", "组件 %q 不在注册表——指向只对在册组件开放（禁编造端点）", req.ComponentKey)
	}
	if req.InstanceID != nil && *req.InstanceID > 0 {
		inst, err := s.DB.GetInstanceByID(*req.InstanceID)
		if err != nil {
			return nil, err
		}
		if inst == nil {
			return nil, errf(404, "instance_not_found", "实例 %d 不存在", *req.InstanceID)
		}
		if inst.HostID != req.HostID || inst.ComponentKey != req.ComponentKey {
			return nil, errf(422, "scope_mismatch",
				"实例 %d（主机 %d/%s）与指向作用域（主机 %d/%s）不符——部署级指向须与实例归属一致",
				*req.InstanceID, inst.HostID, inst.ComponentKey, req.HostID, req.ComponentKey)
		}
	}
	if err := repo.ValidateEndpointFormat(req.Endpoint); err != nil {
		return nil, errf(422, "endpoint_format_invalid", "%s", err.Error())
	}
	res := s.probe(req.Endpoint)
	if !res.Reachable {
		return nil, &ServiceError{Status: 422, Code: "endpoint_unreachable",
			Message: fmt.Sprintf("可达性预检未过（%s）——校验不过不许落值；请确认转发器/服务在位后重试", precheckErrText(res)),
			Details: map[string]any{"endpoint": req.Endpoint, "precheck": res}}
	}
	row, created, err := s.DB.SetEndpointPointing(repo.SetEndpointPointingParams{
		HostID: req.HostID, InstanceID: req.InstanceID, ComponentKey: req.ComponentKey,
		Endpoint: req.Endpoint, Precheck: mustJSON(res), Note: req.Note, Actor: actor,
	})
	if err != nil {
		return nil, err
	}
	affected, err := s.affectedTargets(req.HostID, req.ComponentKey)
	if err != nil {
		return nil, err
	}
	return &SetOutcome{
		Pointing: row, Created: created, Precheck: res, Affected: affected,
		Note: "指向已生效于四处消费面的读路径；受影响 configgen 产物须重新生成并经既有下发通道（config-versions/:id/dispatch）落盘方对主机侧生效",
	}, nil
}

// Clear 清指向（恢复派生默认）。
func (s *Service) Clear(id int64, actor repo.AuditActor) (*model.EndpointPointing, error) {
	row, err := s.DB.ClearEndpointPointing(id, actor)
	if err != nil {
		if err.Error() == fmt.Sprintf("指向 %d 不存在", id) || err.Error() == fmt.Sprintf("指向 %d 不存在或已清除", id) {
			return nil, errf(404, "not_found", "%s", err.Error())
		}
		return nil, err
	}
	return row, nil
}

// ResolvedRow 解析视图行（GET /api/endpoints 出参——四处消费面所见的同一份解析结果）。
type ResolvedRow struct {
	HostID       int64                   `json:"host_id"`
	HostName     string                  `json:"host_name"`
	ComponentKey string                  `json:"component_key"`
	InstanceID   *int64                  `json:"instance_id,omitempty"`
	InstanceName string                  `json:"instance_name,omitempty"`
	Endpoint     string                  `json:"endpoint"`           // 解析结果（覆盖值或派生值）
	Source       string                  `json:"source"`             // derived|overridden|overridden_deploy
	Override     *model.EndpointPointing `json:"override,omitempty"` // 覆盖行明细（derived 时缺省）
	Note         string                  `json:"note,omitempty"`
}

// ResolveView 全量解析视图：每台主机 × 其上组件实例（部署级粒度）逐行解析；
// VM（victoria-metrics）即其中一行——平台侧取数/探活与组件侧推送/探测都吃它的解析值。
func (s *Service) ResolveView() ([]ResolvedRow, error) {
	hosts, _, err := s.DB.ListHosts("", 1, 500)
	if err != nil {
		return nil, err
	}
	insts, err := s.DB.ListInstances()
	if err != nil {
		return nil, err
	}
	byHost := map[int64][]model.ComponentInstance{}
	for _, in := range insts {
		byHost[in.HostID] = append(byHost[in.HostID], in)
	}
	out := []ResolvedRow{}
	for i := range hosts {
		h := &hosts[i]
		for ii := range byHost[h.ID] {
			in := &byHost[h.ID][ii]
			r, err := s.resolveInstance(in, h)
			if err != nil {
				return nil, err
			}
			out = append(out, *r)
		}
	}
	return out, nil
}

// resolveInstance 单实例解析（覆盖优先级与消费面读路径同源——repo.OverrideForInstance）。
// 派生口径=该实例主机 mgmt_ip + 注册表数据面端口（ports 首条正值；与 edge series/生成引擎
// 数据面派生同口径；探活面 http 优先的派生差异见 healthsynth probeSource 注记——覆盖后两
// 面统一吃覆盖值）。
func (s *Service) resolveInstance(in *model.ComponentInstance, h *model.Host) (*ResolvedRow, error) {
	p, err := s.DB.OverrideForInstance(in.HostID, in.ID, in.ComponentKey)
	if err != nil {
		return nil, err
	}
	row := &ResolvedRow{HostID: in.HostID, HostName: h.Name, ComponentKey: in.ComponentKey,
		InstanceID: &in.ID, InstanceName: in.Name}
	switch {
	case p != nil && p.InstanceID != nil:
		row.Endpoint, row.Source, row.Override = p.Endpoint, model.EndpointSourceOverriddenI, p
	case p != nil:
		row.Endpoint, row.Source, row.Override = p.Endpoint, model.EndpointSourceOverridden, p
	default:
		derived, note := s.derivedEndpoint(in, h)
		row.Endpoint, row.Source, row.Note = derived, model.EndpointSourceDerived, note
	}
	return row, nil
}

// derivedEndpoint 派生默认（现口径）：mgmt_ip + 注册表 ports 首条正值；注册表无口=端点缺位
// 如实显形（禁编造端口）。
func (s *Service) derivedEndpoint(in *model.ComponentInstance, h *model.Host) (string, string) {
	comp, err := s.DB.GetComponentByKey(in.ComponentKey)
	if err != nil || comp == nil {
		return "", "组件不在注册表，端点无从解析（如实缺位）"
	}
	port := 0
	for _, pe := range comp.Ports {
		if pe.Port > 0 {
			port = pe.Port
			break
		}
	}
	if h.MgmtIP == "" || port == 0 {
		return "", "注册表无端口或主机 mgmt_ip 缺位——端点缺位（禁编造）"
	}
	return fmt.Sprintf("%s:%d", h.MgmtIP, port), ""
}

// affectedTargets 影响面推导（提示口径，如实边界）：
//
//	victoria-metrics 指向变更 → 同主机 vmagent（blackbox 探测目标）与 telegraf/telegraf-gnmi
//	  （push 模式 outputs.http url）的 configgen 产物受影响；
//	snmp-exporter 指向变更 → 以其为采集归属的 vmagent 产物（设备 job relabel replacement）受影响；
//	其余组件 → 无 configgen 产物影响（探活/取数/图呈现三面即时生效），如实空清单。
func (s *Service) affectedTargets(hostID int64, componentKey string) ([]AffectedTarget, error) {
	out := []AffectedTarget{}
	insts, err := s.DB.ListInstances()
	if err != nil {
		return nil, err
	}
	var carrierKeys []string
	reason := ""
	switch componentKey {
	case "victoria-metrics":
		carrierKeys = []string{"vmagent", "telegraf", "telegraf-gnmi"}
		reason = "产物内嵌 VM 指向（vmagent blackbox 探测目标／telegraf push outputs.http url）——改指后须重新生成并下发"
	case "snmp-exporter":
		carrierKeys = []string{"vmagent"}
		reason = "设备 job relabel replacement=exporter 指向——改指后须重新生成并下发"
	default:
		return out, nil
	}
	for _, in := range insts {
		if in.HostID != hostID {
			continue
		}
		hit := false
		for _, k := range carrierKeys {
			if in.ComponentKey == k {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		targets, err := s.DB.ConfigTargetsForInstance(in.ID)
		if err != nil {
			return nil, err
		}
		for _, t := range targets {
			out = append(out, AffectedTarget{ConfigTargetID: t.ID, ComponentKey: in.ComponentKey,
				FilePath: t.FilePath, InstanceID: &in.ID, Reason: reason})
		}
	}
	return out, nil
}

// probe 可达性预检（真实拨测；Prober 注入优先——单测 fake）。
func (s *Service) probe(endpoint string) PrecheckResult {
	if s.Prober != nil {
		return s.Prober(context.Background(), endpoint)
	}
	res := PrecheckResult{At: s.now().UnixMilli()}
	// TCP 拨测
	d := net.Dialer{Timeout: precheckTimeout}
	conn, err := d.DialContext(context.Background(), "tcp", endpoint)
	if err != nil {
		res.ErrKind, res.ErrMsg = classifyDialErr(err)
		return res
	}
	_ = conn.Close()
	// HTTP 探测：GET /health → 非 2xx/3xx 再 GET /（服务可能只挂 /metrics 等根路径外口——
	// 预检只判「地址活着」，不判具体探活口径，那归健康探活面）
	code := httpGet(s.http(), "http://"+endpoint+"/health")
	if code < 200 || code >= 400 {
		code2 := httpGet(s.http(), "http://"+endpoint+"/")
		if code2 >= 200 && code2 < 400 {
			code = code2
		}
	}
	if code >= 200 && code < 400 {
		res.Reachable, res.HTTPCode = true, code
		return res
	}
	// TCP 通即算可达（TCP-only 服务如 syslog 类无 HTTP 面；HTTP 码如实随行）
	res.Reachable = true
	res.HTTPCode = code
	if code > 0 {
		res.ErrMsg = fmt.Sprintf("tcp 可达；http 探测 %d（非 2xx/3xx——TCP-only 服务属正常）", code)
	}
	return res
}

func (s *Service) http() *http.Client {
	if s.HTTP != nil {
		return s.HTTP
	}
	return &http.Client{Timeout: precheckTimeout}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}

func httpGet(c *http.Client, url string) int {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return 0
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func classifyDialErr(err error) (string, string) {
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		return "timeout", "预检拨测超时（3s）"
	}
	var oe *net.OpError
	if ok := asOpError(err, &oe); ok {
		msg := oe.Err.Error()
		if len(msg) > 120 {
			msg = msg[:120]
		}
		return "other", msg
	}
	msg := err.Error()
	if len(msg) > 120 {
		msg = msg[:120]
	}
	return "other", msg
}

func asOpError(err error, target **net.OpError) bool {
	for err != nil {
		if oe, ok := err.(*net.OpError); ok {
			*target = oe
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func precheckErrText(r PrecheckResult) string {
	if r.ErrMsg != "" {
		return r.ErrKind + "：" + r.ErrMsg
	}
	return r.ErrKind
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
