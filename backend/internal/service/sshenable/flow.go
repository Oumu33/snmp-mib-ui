package sshenable

import (
	"fmt"
	"strings"
	"time"

	"mibui-fusion/backend/internal/snmpx"
)

// DetectResult 品牌检测+SNMP 状态检查结果（只读）。
type DetectResult struct {
	Brand       string `json:"brand"`        // 检测到的品牌键；空=未识别
	BrandName   string `json:"brand_name"`   // 展示名
	Verified    bool   `json:"verified"`     // 该品牌命令集是否真机验证过（false=待生产校准）
	Fingerprint string `json:"fingerprint"`  // 实测主机指纹
	SNMPEnabled *bool  `json:"snmp_enabled"` // nil=状态未知（如实呈现，不涂绿）
	StatusRaw   string `json:"status_raw"`   // 查状态原始回显（截断后）
	DetectRaw   string `json:"detect_raw"`   // 命中探针的原始回显（截断后）
}

// Detect 只读检测：连接 → 品牌探针 → （识别后）关分页+查 SNMP 状态。
func Detect(t DialTarget) (*DetectResult, error) {
	sess, err := Dial(t)
	if err != nil {
		return nil, err
	}
	defer sess.Close()
	res := &DetectResult{Fingerprint: sess.Fingerprint()}
	var prof *Profile
	for _, probe := range DetectProbe() {
		// 跳过未登记品牌的探针组（二期品牌未注册时 profiles 为 nil）
		has := false
		for _, p := range probe.Profiles {
			if p != nil {
				has = true
			}
		}
		if !has {
			continue
		}
		out, rerr := sess.Run(probe.Cmd, 10*time.Second)
		if rerr != nil {
			continue
		}
		for _, p := range probe.Profiles {
			if p != nil && p.MatchBrand(out) {
				prof = p
				res.DetectRaw = out
				break
			}
		}
		if prof != nil {
			break
		}
	}
	if prof == nil {
		return res, nil // 未识别：Brand 空，调用方让用户手选品牌
	}
	res.Brand, res.BrandName, res.Verified = prof.Key, prof.NameCN, prof.Verified
	for _, c := range prof.PagerOffCmds {
		_, _ = sess.Run(c, 5*time.Second)
	}
	if prof.StatusCmd != "" {
		out, rerr := sess.Run(prof.StatusCmd, 10*time.Second)
		if rerr == nil {
			res.StatusRaw = out
			if enabled, known := prof.SNMPEnabledByOutput(out); known {
				res.SNMPEnabled = &enabled
			}
		}
	}
	return res, nil
}

// StepResult 逐条命令执行结果（命令文本含用户自填参数，只回操作者本人；
// 审计只记哈希与成败，不记命令文本）。
type StepResult struct {
	Seq     int    `json:"seq"`
	Command string `json:"command"`
	Output  string `json:"output"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
}

// ExecuteResult 一键启用执行结果。
type ExecuteResult struct {
	Brand        string       `json:"brand"`
	Verified     bool         `json:"verified"`
	Fingerprint  string       `json:"fingerprint"`
	Steps        []StepResult `json:"steps"`
	VerifyOK     bool         `json:"verify_ok"`     // SNMP GET sysDescr 实测通
	VerifyDetail string       `json:"verify_detail"` // 验证回显/失败原因（如实）
	SysDescr     string       `json:"sys_descr,omitempty"`
}

// Execute 执行启用计划：连接（指纹强制比对已登记值）→ 关分页 → 逐条执行
// （报错即停、不自动重试）→ SNMP GET 回读验证。
// plan 必须与参数重算一致（调用方已核哈希，此处再核一遍防绕过）。
func Execute(t DialTarget, brand string, p Params, planHash string, snmpPort int) (*ExecuteResult, error) {
	plan, err := BuildPlan(brand, p)
	if err != nil {
		return nil, err
	}
	if plan.Hash != planHash {
		return nil, fmt.Errorf("计划哈希不一致：参数已变更，请重新预览命令全文后再执行")
	}
	prof, _ := ProfileOf(brand)
	sess, err := Dial(t)
	if err != nil {
		return nil, err
	}
	defer sess.Close()
	res := &ExecuteResult{Brand: prof.Key, Verified: prof.Verified, Fingerprint: sess.Fingerprint()}
	for _, c := range prof.PagerOffCmds {
		_, _ = sess.Run(c, 5*time.Second)
	}
	for i, cmd := range plan.Commands {
		var out string
		var rerr error
		if prof.ExitCodeMarker {
			var rc int
			out, rc, rerr = sess.RunMarked(cmd, prof.StepTimeout)
			if rerr == nil && rc != 0 {
				rerr = fmt.Errorf("退出码 %d", rc)
			}
		} else {
			out, rerr = sess.Run(cmd, prof.StepTimeout)
		}
		step := StepResult{Seq: i + 1, Command: cmd, Output: out, OK: rerr == nil}
		if rerr != nil {
			step.Error = rerr.Error()
			res.Steps = append(res.Steps, step)
			res.VerifyDetail = fmt.Sprintf("第 %d 条命令失败，已停步（写命令不自动重试）", i+1)
			return res, nil
		}
		if prof.HasError(out) {
			step.OK = false
			step.Error = "设备回显含报错特征，已停步"
			res.Steps = append(res.Steps, step)
			res.VerifyDetail = fmt.Sprintf("第 %d 条命令设备报错，已停步（写命令不自动重试）", i+1)
			return res, nil
		}
		res.Steps = append(res.Steps, step)
	}
	// 回读验证：以新参数实测 SNMP GET sysDescr.0（通了才算启用成功）。
	// 设备 agent 生效可能滞后数秒：最多 3 次、间隔 2s（只读验证可重试，
	// 写命令不重试口径不受影响）。
	var auth *snmpx.Auth
	if p.Version == "v2c" {
		auth = snmpx.NewV2C(p.Community)
	} else {
		level := "noAuthNoPriv"
		if p.V3PrivPass != "" {
			level = "authPriv"
		} else if p.V3AuthPass != "" {
			level = "authNoPriv"
		}
		privProto := map[string]string{"DES": "DES", "AES": "AES-128", "AES192": "AES-192", "AES256": "AES-256"}[strings.ToUpper(p.V3PrivProto)]
		auth = snmpx.NewV3(p.V3User, level, p.V3AuthProto, p.V3AuthPass, privProto, p.V3PrivPass, "")
	}
	if snmpPort <= 0 {
		snmpPort = 161
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(2 * time.Second)
		}
		pdus, gerr := snmpx.Get(snmpx.Target{Address: t.Host, Port: snmpPort}, snmpx.Params{Timeout: 3 * time.Second, Retries: 1}, auth, []string{"1.3.6.1.2.1.1.1.0"})
		if gerr == nil && len(pdus) > 0 {
			if s, ok := pdus[0].PrintableString(); ok && s != "" {
				res.VerifyOK = true
				res.SysDescr = s
				res.VerifyDetail = "SNMP GET sysDescr 实测通"
				return res, nil
			}
			lastErr = fmt.Errorf("GET 返回空值")
			continue
		}
		lastErr = gerr
	}
	res.VerifyDetail = "命令已下发但 SNMP GET 验证未通：" + snmpx.SafeError(lastErr)
	return res, nil
}
