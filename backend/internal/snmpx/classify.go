// classify.go —— 失败分类（全平台共用一表，禁各做各的）：
//
//	巡检四类（6.1.2.5）：认证失败/超时不可达/视图无数据/正常；
//	采集侧六分类（7.4 静默分岔证据）：timeout/noSuchObject/认证失败/视图拦截/tooBig/计数器异常。
//
// 定版点 4：v2c 错 community 表现为超时（agent 静默丢弃，testbed §3.6 实测）——如实分类为超时并注记
// 「v2c 静默丢弃，与不可达不可区分」；「认证失败」分类仅来自 v3 USM 层报错。禁编造区分逻辑。
package snmpx

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/gosnmp/gosnmp"
)

// CheckClass 巡检四类（6.1.2.5 枚举全平台共用）。
type CheckClass string

const (
	CheckOK             CheckClass = "ok"
	CheckAuthFailed     CheckClass = "auth_failed"         // 仅 v3 USM 层报错
	CheckTimeoutUnreach CheckClass = "timeout_unreachable" // 含 v2c 静默丢弃（不可区分，如实并注记）
	CheckViewNoData     CheckClass = "view_no_data"        // noSuchObject/noSuchInstance/EndOfMibView
)

// CollectFail 采集侧失败分类（7.4 枚举全平台共用）。
type CollectFail string

const (
	FailTimeout      CollectFail = "timeout"
	FailNoSuchObject CollectFail = "noSuchObject"
	FailAuth         CollectFail = "auth_failed"
	FailViewBlocked  CollectFail = "view_blocked"
	FailTooBig       CollectFail = "tooBig"
	FailCounter      CollectFail = "counter_abnormal"
)

// V2CSilentDropNote v2c 静默丢弃注记（testbed §3.6 实测事实；随超时类一并返回）。
const V2CSilentDropNote = "v2c 错 community 被 agent 静默丢弃，表现为超时；「认证失败」与「不可达」在 v2c 下不可区分（定版点 4），本类为超时并注记"

// ClassifyCheck 巡检四类判定（err=nil → ok）。
func ClassifyCheck(err error, pdus []PDU) CheckClass {
	if err == nil {
		for _, p := range pdus {
			if p.Type == "NoSuchObject" || p.Type == "NoSuchInstance" {
				return CheckViewNoData
			}
		}
		return CheckOK
	}
	switch {
	case errors.Is(err, gosnmp.ErrUnknownUsername), errors.Is(err, gosnmp.ErrWrongDigest),
		errors.Is(err, gosnmp.ErrDecryption), errors.Is(err, gosnmp.ErrUnknownEngineID),
		errors.Is(err, gosnmp.ErrNotInTimeWindow), errors.Is(err, gosnmp.ErrUnknownSecurityLevel):
		return CheckAuthFailed // v3 USM 层报错——「认证失败」唯一来源
	}
	if isTimeout(err) {
		return CheckTimeoutUnreach
	}
	return CheckTimeoutUnreach // 未知传输层失败按超时不可达如实归类（禁编造第三态）
}

// ClassifyCollect 采集侧失败分类（err=nil 时按 varbind 类型位判 noSuchObject）。
func ClassifyCollect(err error, pdus []PDU) CollectFail {
	if err == nil {
		for _, p := range pdus {
			if p.Type == "NoSuchObject" || p.Type == "NoSuchInstance" {
				return FailNoSuchObject
			}
		}
		return ""
	}
	switch {
	case errors.Is(err, gosnmp.ErrUnknownUsername), errors.Is(err, gosnmp.ErrWrongDigest),
		errors.Is(err, gosnmp.ErrDecryption), errors.Is(err, gosnmp.ErrUnknownEngineID),
		errors.Is(err, gosnmp.ErrNotInTimeWindow):
		return FailAuth
	}
	if isTimeout(err) {
		return FailTimeout
	}
	return FailTimeout
}

// IsTooBig 响应级 tooBig（GETBULK 应答超 PDU 上限）。
func IsTooBig(errStatus int) bool { return errStatus == 1 } // SNMPv2 error-status: 1=tooBig

// isTimeout 超时判定（gosnmp v1.47 无 ErrTimeout 常量：读超时以 net.Error.Timeout() /
// os.ErrDeadlineExceeded 冒泡；gosnmp 自身也以错误串含 "timeout" 兜底——marshal.go 同款判定）。
func isTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gosnmp.ErrMaxRetriesExceeded) {
		return true
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		return true
	}
	return strings.Contains(err.Error(), "timeout")
}

// CheckNote 分类随行注记（呈现层如实透出；禁把超时冒充认证失败）。
func CheckNote(c CheckClass) string {
	switch c {
	case CheckAuthFailed:
		return "v3 USM 层认证失败（用户名/摘要/解密/引擎 ID/时间窗）"
	case CheckTimeoutUnreach:
		return "超时或不可达；" + V2CSilentDropNote
	case CheckViewNoData:
		return "agent 应答但对象不在视图/不存在（noSuchObject/noSuchInstance）"
	default:
		return ""
	}
}

// SafeError 错误串脱敏兜底（snmpx 层错误不含凭据；此函数供调用方组装对外错误时防拼接凭据）。
func SafeError(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprintf("%T: snmp 会话失败（细节按分类呈现，原文不外溢）", err)
}
