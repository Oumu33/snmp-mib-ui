// device_ports.go —— 端口级视图 API（B12，WP-03 遗留补完线 devicepage）：
// GET /api/devices/:id/ports?status=all|up|down|testing|other&live=1
// 数据源两路，以实测可得为准，禁演示数据冒充端口行：
//
//	① snmp 直采（live=1 且设备已绑凭据）：walk ifTable + ifXTable、GET sysUpTime——
//	  ifLastChange 按 sysUpTime 换算真实时刻（DESIGN §3.3：禁显 TimeTicks 原值），快照 upsert device_ports；
//	  流量列=本次直采累计计数（ifHC 优先，缺列降级 32 位并如实标注可信度低——6.2.5）；
//	② 采集面 VM（尽力而为）：range 查询 ifHCIn/OutOctets{device_id="<id>"} 最近 10 分钟差分出速率；
//	  VM 不可达/无序列 → 速率如实空值并注记（采集面未跑/未纳管采集，不冒充有数）。
//
// live=0 或直采失败 → 回读 device_ports 存量快照（data_time=快照 updated_at；空库如实空态）。
package api

import (
	"context"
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
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/snmpx"
)

const (
	portsWalkRowCap  = 1024 // 单列 walk 变-bind 硬顶（≈512 接口×2 列余量；超出如实标截断）
	portsMaxIfaces   = 512  // 接口数硬顶（防超大表拖垮请求；超出标截断）
	portsVMRateWinMS = 10 * 60 * 1000
	// portsSnmpBudget 单设备直采总预算（修复记录 #3：原 1 笔 GET+11 列 walk 串行、每笔 3s×(1+1 重试)≈6s，
	// 失联设备累计 ≈72s 才返回）。口径：SPEC 3.0 ⑦「一切外部调用必须带 context 超时」+ 6.1.6 单设备超时
	// （按失败分类记账，不拖请求）。
	portsSnmpBudget  = 8 * time.Second
	portsMinOpWindow = 500 * time.Millisecond // 剩余预算不足一笔最小窗口即停发（防零碎超时空烧）
	// vmQueryBaseURLDefault 采集面 VM 查询基址缺省（本机共置口径，与 deploy/verify 终判证据源
	// 同缺省）。R-19b 票外残留修复：vmRangeDelta 原整串硬编码 http://127.0.0.1:8428/…（多机
	// 部署平台侧恒不可达→端口速率展示面恒 vm_unreachable），基址取值面改为可配化——
	// 环境变量 vmQueryBaseURLEnv 覆盖（upstream envBase 同惯例），未设=落此缺省，缺省口径不变。
	vmQueryBaseURLDefault = "http://127.0.0.1:8428"
	vmQueryBaseURLEnv     = "MIBUI_VM_QUERY_BASE_URL"
)

// ifOperStatusNames IF-MIB ifOperStatus 枚举（RFC 2863）。
var ifOperStatusNames = map[uint64]string{
	1: "up", 2: "down", 3: "testing", 4: "unknown", 5: "dormant", 6: "notPresent", 7: "lowerLayerDown",
}

var ifAdminStatusNames = map[uint64]string{1: "up", 2: "down", 3: "testing"}

type portOutRow struct {
	IfIndex      int64    `json:"if_index"`
	IfName       *string  `json:"if_name"`
	IfDescr      *string  `json:"if_descr"`
	OperStatus   *string  `json:"oper_status"`
	AdminStatus  *string  `json:"admin_status"`
	SpeedBPS     *int64   `json:"speed_bps"`
	LastChangeAt *int64   `json:"last_change_at"` // 换算后 Unix 毫秒；boot 前变更无从换算→null
	InOctets     *uint64  `json:"in_octets"`      // live 直采累计计数（快照回读时为 null）
	OutOctets    *uint64  `json:"out_octets"`
	Counter64    bool     `json:"counter64"`      // 流量计数是否 64 位口径
	VMRateInBPS  *float64 `json:"vm_rate_in_bps"` // 采集面 VM 差分速率（尽力而为）
	VMRateOutBPS *float64 `json:"vm_rate_out_bps"`
	UpdatedAt    int64    `json:"updated_at"`
}

type portsResult struct {
	Rows         []portOutRow `json:"rows"`
	Total        int          `json:"total"`
	Source       string       `json:"source"` // snmp_direct|stored
	InspectedAt  int64        `json:"inspected_at,omitempty"`
	Truncated    bool         `json:"truncated,omitempty"`
	Notes        []string     `json:"notes,omitempty"`
	VMFlowStatus string       `json:"vm_flow_status,omitempty"` // vm_rate_ok|vm_unreachable|no_series|skipped
}

func (s *Server) handleListDevicePorts(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "设备 ID 非法", nil)
		return
	}
	status := c.DefaultQuery("status", "all")
	switch status {
	case "all", "up", "down", "testing", "other":
	default:
		errBody(c, http.StatusBadRequest, "bad_request", "status 只许 all|up|down|testing|other", gin.H{"got": status})
		return
	}
	dev, err := s.DB.GetDeviceFull(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if dev == nil {
		errBody(c, http.StatusNotFound, "not_found", "设备不存在", nil)
		return
	}
	live := c.DefaultQuery("live", "1") == "1"

	res := portsResult{Rows: []portOutRow{}}
	if live && dev.CredentialID != nil {
		r, perr := s.sniffDevicePorts(c.Request.Context(), dev, u)
		if r != nil && len(r.Notes) > 0 {
			// 直采内部逐项证据（列级失败等）失败也显形——不吞过程证据
			res.Notes = append(res.Notes, r.Notes...)
		}
		if perr == nil {
			res = *r
			res.Notes = append(res.Notes, r.Notes...)
			// 采集面 VM 流量速率（尽力而为；失败/无序列如实注记）
			res.vmFlow(c.Request.Context(), id)
		} else {
			res.Notes = append(res.Notes, "snmp 直采失败："+perr.Error()+"——回读存量快照（如实呈现，不冒充现值）")
		}
	} else if live && dev.CredentialID == nil {
		res.Notes = append(res.Notes, "设备未绑定凭据，无法 snmp 直采——展示存量快照（无快照则空态）")
	}

	if len(res.Rows) == 0 {
		stored, err := s.DB.ListDevicePorts(id, status)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		out := make([]portOutRow, 0, len(stored))
		var latest int64
		for _, p := range stored {
			if p.UpdatedAt > latest {
				latest = p.UpdatedAt
			}
			out = append(out, portOutRow{
				IfIndex: p.IfIndex, IfName: p.IfName, IfDescr: p.IfDescr, OperStatus: p.OperStatus,
				AdminStatus: p.AdminStatus, SpeedBPS: p.SpeedBPS, LastChangeAt: p.LastChangeAt, UpdatedAt: p.UpdatedAt,
			})
		}
		if res.Source == "" {
			res.Source = "stored"
			res.Rows = out
			res.Total = len(out)
			if latest > 0 {
				res.InspectedAt = latest
			}
			if res.VMFlowStatus == "" {
				res.VMFlowStatus = "skipped"
			}
		}
	}
	// 状态过滤（snmp_direct 已过滤；stored 兜底路径在 ListDevicePorts 已过滤；此处防御性再滤）
	if status != "all" && status != "" {
		filtered := make([]portOutRow, 0, len(res.Rows))
		for _, r := range res.Rows {
			if matchStatus(r.OperStatus, status) {
				filtered = append(filtered, r)
			}
		}
		res.Rows = filtered
	}
	res.Total = len(res.Rows)
	dataTime, _ := s.DB.DevicesDataTime()
	c.JSON(http.StatusOK, gin.H{"data": res, "generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "端口行只来自 snmp 直采或采集面 VM（B12）；无数据如实空态，禁演示数据冒充；ifLastChange 已按 sysUpTime 换算真实时刻，不显 TimeTicks 原值"})
}

func matchStatus(oper *string, status string) bool {
	if oper == nil {
		return status == "other"
	}
	if status == "other" {
		return *oper != "up" && *oper != "down" && *oper != "testing"
	}
	return *oper == status
}

// vmFlow 采集面 VM 流量速率（尽力而为）：range 查询 ifHCIn/OutOctets{device_id} 最近 10 分钟，
// 首&lt;末单调才计速率（回绕/重置不计，不编数）；VM 不可达/无序列/未配置 → 如实空值。
func (r *portsResult) vmFlow(ctx context.Context, deviceID int64) {
	r.VMFlowStatus = "skipped"
	ins, err := vmRangeDelta(ctx, fmt.Sprintf(`ifHCInOctets{device_id="%d"}`, deviceID))
	if err != nil {
		r.VMFlowStatus = "vm_unreachable"
		r.Notes = append(r.Notes, "采集面 VM 不可达（流量速率列空——不冒充有数）："+err.Error())
		return
	}
	outs, err := vmRangeDelta(ctx, fmt.Sprintf(`ifHCOutOctets{device_id="%d"}`, deviceID))
	if err != nil {
		r.VMFlowStatus = "no_series"
		return
	}
	if len(ins) == 0 && len(outs) == 0 {
		r.VMFlowStatus = "no_series"
		r.Notes = append(r.Notes, "采集面 VM 无该设备流量序列（未纳管采集/采集未运行）——速率列如实空值")
		return
	}
	r.VMFlowStatus = "vm_rate_ok"
	for i := range r.Rows {
		name := ""
		if r.Rows[i].IfName != nil {
			name = *r.Rows[i].IfName
		}
		if v, ok := ins[name]; ok {
			r.Rows[i].VMRateInBPS = &v
		}
		if v, ok := outs[name]; ok {
			r.Rows[i].VMRateOutBPS = &v
		}
	}
}

// vmRangeDelta VM /api/v1/query-range 最近 10 分钟、step 60s，按 if_name 标签差分出字节速率
// （首点&lt;末点单调才计；64 位计数器回绕/清零重置不计速率——6.3.6 清零兜底同规）。
// VM 基址取值面见 vmQueryURL（R-19b 票外残留修复：原此处整串硬编码 127.0.0.1:8428）；
// 两秒超时，失败即放弃不阻塞主链。
func vmRangeDelta(ctx context.Context, query string) (map[string]float64, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	end := time.Now()
	start := end.Add(-portsVMRateWinMS)
	url := vmQueryURL(query, start.UnixMilli()/1000, end.UnixMilli()/1000)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vm http %d", resp.StatusCode)
	}
	var body struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Values [][]any           `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	if body.Status != "success" {
		return nil, fmt.Errorf("vm status=%s", body.Status)
	}
	out := map[string]float64{}
	for _, series := range body.Data.Result {
		name := series.Metric["if_name"]
		if name == "" {
			continue
		}
		if len(series.Values) < 2 {
			continue
		}
		first, ok1 := series.Values[0][1].(string)
		last, ok2 := series.Values[len(series.Values)-1][1].(string)
		t0, ok3 := series.Values[0][0].(float64)
		t1, ok4 := series.Values[len(series.Values)-1][0].(float64)
		if !ok1 || !ok2 || !ok3 || !ok4 {
			continue
		}
		v0, err0 := strconv.ParseFloat(first, 64)
		v1, err1 := strconv.ParseFloat(last, 64)
		if err0 != nil || err1 != nil || v1 < v0 || t1 <= t0 {
			continue // 回绕/重置/时间倒挂——不计速率
		}
		out[name] = (v1 - v0) / (t1 - t0) // octets/s → ×8 = bit/s（前端换算展示）
	}
	return out, nil
}

// vmQueryURL 采集面 VM 查询 URL 拼装（R-19b 票外残留修复：基址取值唯一落点，禁在调用侧
// 散写连接串）——环境变量 MIBUI_VM_QUERY_BASE_URL 覆盖生效（尾斜杠容错，upstream envBase
// 同惯例；多机部署按平台本机可达的 VictoriaMetrics 实际取值），未设=vmQueryBaseURLDefault
// 本机共置缺省（与 deploy/verify 终判证据源缺省口径一致）。
func vmQueryURL(query string, start, end int64) string {
	base := strings.TrimRight(os.Getenv(vmQueryBaseURLEnv), "/")
	if base == "" {
		base = vmQueryBaseURLDefault
	}
	return fmt.Sprintf("%s/api/v1/query_range?query=%s&start=%d&end=%d&step=60",
		base, queryEscape(query), start, end)
}

func queryEscape(s string) string {
	// 必须用标准 QueryEscape：手写替换表漏了 '+'，复合 PromQL（P1-7 的
	// A + B 形态）里的 '+' 被服务端解成空格、语句打碎回 400（实证）。
	return url.QueryEscape(s)
}

// sniffDevicePorts snmp 直采：walk ifTable + ifXTable + GET sysUpTime；快照 upsert device_ports。
// 单设备总预算 portsSnmpBudget：gosnmp v1.47 无原生 context 方法，预算按 ctx 截止时间换算进逐笔
// params（每笔 ≤ 剩余预算/(重试+1)，余量不足一笔即停发）；首笔传输层失败即判失联、短路后续列——
// 禁逐列各烧一遍超时（原 12 笔串行各 ≈6s 的 72s 成因，修复记录 #3）。
func (s *Server) sniffDevicePorts(ctx context.Context, dev *model.Device, u *model.UserAuth) (*portsResult, error) {
	res := &portsResult{Source: "snmp_direct", Rows: []portOutRow{}, InspectedAt: nowMs()}
	full, err := s.DB.GetCredentialFullByID(*dev.CredentialID)
	if err != nil || full == nil {
		return res, fmt.Errorf("凭据档案不可用")
	}
	if u == nil {
		u = &model.UserAuth{User: model.User{ID: 0, Username: "system"}} // 无会话上下文回落（解密审计仍留痕）
	}
	plain, err := s.MK.DecryptWithAudit(s.DB, &u.ID, u.Username, model.AuditTargetCredential,
		fmt.Sprintf("%d", full.Credential.ID), full.SecretEnc)
	if err != nil {
		return res, fmt.Errorf("凭据解密失败（审计已留痕）")
	}
	auth, err := s.buildAuth(full.Credential, plain)
	if err != nil {
		return nil, err
	}
	target := snmpx.Target{Address: dev.MgmtIP, Port: dev.Port}
	params := snmpx.Params{Timeout: 3 * time.Second, Retries: 1, MaxRepetitions: 25}

	// 单设备预算：上游 ctx 自带更紧截止则取更紧者；每笔窗口=剩余预算/(重试+1)，余量不足一笔即停发。
	deadline := time.Now().Add(portsSnmpBudget)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	perOp := func() (snmpx.Params, bool) {
		if ctx.Err() != nil {
			return snmpx.Params{}, false
		}
		remaining := time.Until(deadline)
		if remaining < portsMinOpWindow {
			return snmpx.Params{}, false
		}
		p := params
		if win := remaining / time.Duration(p.Retries+1); p.Timeout > win {
			p.Timeout = win
		}
		return p, true
	}
	// failNote 传输层失败按共用一表分类（6.1.2.5）——禁编第三态，禁把超时冒充认证失败。
	failNote := func(err error) string {
		cls := snmpx.ClassifyCheck(err, nil)
		return fmt.Sprintf("分类 %s：%s", cls, snmpx.CheckNote(cls))
	}

	// sysUpTime（last_change 换算基准；兼首笔探活——传输层失败即短路，修复记录 #3）
	var uptime uint64
	haveUptime := false
	p0, ok := perOp()
	if !ok {
		return res, fmt.Errorf("单设备直采预算 %s 已不足（未发出首笔采集）——回读存量快照", portsSnmpBudget)
	}
	if pdus, err := snmpx.Get(target, p0, auth, []string{"1.3.6.1.2.1.1.3.0"}); err == nil && len(pdus) > 0 &&
		snmpx.ClassifyCheck(nil, pdus) == snmpx.CheckOK {
		uptime = pdus[0].Uint
		haveUptime = true
	} else if err != nil {
		return res, fmt.Errorf("设备不可达（首笔 sysUpTime，%s）——短路后续列 walk，不再逐列重复超时（单设备预算 %s）",
			failNote(err), portsSnmpBudget)
	} else {
		res.Notes = append(res.Notes, "sysUpTime 未取得：ifLastChange 无法换算真实时刻（last_change_at 如实空值）")
	}

	// walk：列 → ifIndex → 值（ifTable=1.3.6.1.2.1.2.2.1.col；ifXTable=1.3.6.1.2.1.31.1.1.1.col）
	type iface struct {
		descr, name, oper, admin *string
		speed                    *int64
		lastChange               *uint64
		inOct, outOct            *uint64
		c64                      bool
	}
	ifaces := map[int64]*iface{}
	grab := func(pdus []snmpx.PDU, base string, fn func(ii *iface, v snmpx.PDU)) {
		for _, p := range pdus {
			rest, ok := strings.CutPrefix(p.OID, base+".") // varbind OID=列根.ifIndex（余段须纯 ifIndex 数字）
			if !ok {
				continue
			}
			if rest == "" || strings.Contains(rest, ".") {
				continue // 列 walk 只挂 ifIndex 一段；深层实例不属于本列
			}
			idx, err := strconv.ParseInt(rest, 10, 64)
			if err != nil || idx < 0 {
				continue
			}
			ii, ok := ifaces[idx]
			if !ok {
				if len(ifaces) >= portsMaxIfaces {
					res.Truncated = true
					continue
				}
				ii = &iface{}
				ifaces[idx] = ii
			}
			fn(ii, p)
		}
	}
	val64 := func(p snmpx.PDU) (uint64, bool) {
		if p.Type == "NoSuchObject" || p.Type == "NoSuchInstance" || p.Type == "Null" {
			return 0, false
		}
		return p.Uint, true
	}
	strVal := func(p snmpx.PDU) *string {
		if sv, ok := p.PrintableString(); ok && sv != "" {
			return &sv
		}
		return nil
	}
	for _, col := range []struct {
		oid  string
		kind string
	}{{"1.3.6.1.2.1.2.2.1.2", "descr"}, {"1.3.6.1.2.1.2.2.1.5", "speed"}, {"1.3.6.1.2.1.2.2.1.7", "admin"},
		{"1.3.6.1.2.1.2.2.1.8", "oper"}, {"1.3.6.1.2.1.2.2.1.9", "lastchange"},
		{"1.3.6.1.2.1.31.1.1.1.1", "name"}, {"1.3.6.1.2.1.31.1.1.1.6", "in64"},
		{"1.3.6.1.2.1.31.1.1.1.10", "out64"}, {"1.3.6.1.2.1.31.1.1.1.15", "highspeed"},
		{"1.3.6.1.2.1.2.2.1.10", "in32"}, {"1.3.6.1.2.1.2.2.1.16", "out32"}} {
		p, ok := perOp()
		if !ok {
			res.Notes = append(res.Notes, fmt.Sprintf("列 %s 未采集：单设备直采预算已用尽——短路后续列（已得 %d 实例照常返回）", col.kind, len(ifaces)))
			break
		}
		pdus, err := snmpx.Walk(target, p, auth, col.oid)
		if err != nil && len(pdus) == 0 {
			if len(ifaces) == 0 {
				// 首列即失败且无任何实例：整设备判失败、回存量快照（修复记录 #3：首列超时即短路）
				return res, fmt.Errorf("设备不可达（列 %s walk，%s）——短路后续列，不再逐列重复超时（单设备预算 %s）",
					col.kind, failNote(err), portsSnmpBudget)
			}
			res.Notes = append(res.Notes, fmt.Sprintf("列 %s walk 失败（%s）——短路后续列，已得 %d 实例照常返回",
				col.kind, failNote(err), len(ifaces)))
			break
		}
		if len(pdus) > portsWalkRowCap {
			pdus = pdus[:portsWalkRowCap]
			res.Truncated = true
		}
		grab(pdus, col.oid, func(ii *iface, p snmpx.PDU) {
			switch col.kind {
			case "descr":
				ii.descr = strVal(p)
			case "name":
				ii.name = strVal(p)
			case "oper":
				if v, ok := val64(p); ok {
					if n, ok2 := ifOperStatusNames[v]; ok2 {
						ii.oper = &n
					}
				}
			case "admin":
				if v, ok := val64(p); ok {
					if n, ok2 := ifAdminStatusNames[v]; ok2 {
						ii.admin = &n
					}
				}
			case "speed":
				if v, ok := val64(p); ok && v > 0 && v != 0xFFFFFFFF {
					bps := int64(v)
					ii.speed = &bps
				}
			case "highspeed":
				if v, ok := val64(p); ok && v > 0 {
					bps := int64(v) * 1_000_000
					ii.speed = &bps // ifHighSpeed（Mbps）为利用率唯一合法分母口径，优先于 ifSpeed
				}
			case "lastchange":
				if v, ok := val64(p); ok {
					vv := v
					ii.lastChange = &vv
				}
			case "in64":
				if v, ok := val64(p); ok {
					vv := v
					ii.inOct, ii.c64 = &vv, true
				}
			case "out64":
				if v, ok := val64(p); ok {
					vv := v
					ii.outOct, ii.c64 = &vv, true
				}
			case "in32":
				if _, ok := val64(p); ok && ii.inOct == nil {
					vv := p.Uint
					ii.inOct, ii.c64 = &vv, false // 32 位降级口径：仅设备无 ifXTable 时出现，可信度低（6.2.5）
				}
			case "out32":
				if _, ok := val64(p); ok && ii.outOct == nil {
					vv := p.Uint
					ii.outOct, ii.c64 = &vv, false
				}
			}
		})
	}
	if len(ifaces) == 0 {
		return res, fmt.Errorf("接口表无实例返回（设备不支持 ifTable 或视图拦截）")
	}

	// 组行 + ifName 归一化（归一化失败留痕不许静默改名——DESIGN §3.3）
	idxs := make([]int64, 0, len(ifaces))
	for i := range ifaces {
		idxs = append(idxs, i)
	}
	sort.Slice(idxs, func(a, b int) bool { return idxs[a] < idxs[b] })
	rows := make([]repo.DevicePortRow, 0, len(idxs))
	normalizeFail := 0
	for _, i := range idxs {
		ii := ifaces[i]
		row := repo.DevicePortRow{DeviceID: dev.ID, IfIndex: i, IfDescr: ii.descr, OperStatus: ii.oper, AdminStatus: ii.admin}
		if ii.name != nil {
			row.IfName = ii.name // ifName 本身即归一化名（IF-MIB）
		} else if ii.descr != nil && !strings.ContainsAny(*ii.descr, " \t") && len(*ii.descr) <= 32 {
			n := strings.TrimSpace(*ii.descr)
			row.IfName = &n
		} else {
			normalizeFail++ // 无 ifName 且 ifDescr 不可靠——留 nil 并计数留痕，不静默改名
		}
		if ii.speed != nil {
			row.SpeedBPS = ii.speed
		}
		if haveUptime && ii.lastChange != nil {
			if *ii.lastChange == 0 {
				// boot 前变更无从换算真实时刻——null（禁编造时间）
			} else {
				ms := nowMs() - int64(uptime-*ii.lastChange)*10
				if ms >= 0 {
					row.LastChangeAt = &ms
				}
			}
		}
		row.UpdatedAt = res.InspectedAt
		rows = append(rows, row)
		outRow := portOutRow{
			IfIndex: i, IfName: row.IfName, IfDescr: ii.descr, OperStatus: ii.oper, AdminStatus: ii.admin,
			SpeedBPS: row.SpeedBPS, LastChangeAt: row.LastChangeAt, InOctets: ii.inOct, OutOctets: ii.outOct,
			Counter64: ii.c64, UpdatedAt: res.InspectedAt,
		}
		if !ii.c64 && (ii.inOct != nil || ii.outOct != nil) {
			res.Notes = append(res.Notes, fmt.Sprintf("ifIndex %d 流量为 32 位计数器（无 ifXTable，可信度低——6.2.5）", i))
		}
		res.Rows = append(res.Rows, outRow)
	}
	if normalizeFail > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d 个接口 ifName 归一化失败（无 ifName 且 ifDescr 不可靠）——名称留空并留痕，未静默改名", normalizeFail))
	}
	if res.Truncated {
		res.Notes = append(res.Notes, fmt.Sprintf("接口数超 %d 上限，超出部分未采集（截断如实标注）", portsMaxIfaces))
	}
	if _, err := s.DB.UpsertDevicePorts(dev.ID, rows); err != nil {
		res.Notes = append(res.Notes, "端口快照落库失败（直采结果照常返回）："+err.Error())
	}
	return res, nil
}
