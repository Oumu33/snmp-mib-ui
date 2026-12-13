// Package report —— runner 报告模型。
//
// 红线三（round12 2.4「模拟器验过 ≠ 真机验过」）的承载点：
// 报告顶层 evidence_class 恒为 "simulator"、simulated 恒为 true、disclaimer 显形；
// 每台设备结果同标 simulated=true；verdict 词表只有 sim_pass/sim_failed（不存在裸 pass——
// 与真机验收口径在词面上不可混淆）。New 构造器钉死这些字段，调用方无绕过口。
package report

import "mibui-fusion/testbed/simulator/internal/collection"

// Disclaimer 红线三显形文案（报告 JSON 与人读输出共用）。
const Disclaimer = "模拟器证据（SIMULATOR EVIDENCE）：本报告全部结果来自 walk 回放模拟器（testbed/simulator），" +
	"只验证协议语义与数据形状，不验证厂商固件的时序/性能/怪癖；不构成真机验收证据，" +
	"不得与真机证据混排，真机原始 walk 留底要求不因本报告存在而降低（round12 第二章 2.4 红线）。"

// Verdict 设备级判定词表（只有 sim 前缀值——红线三的词面隔离）。
const (
	VerdictSimPass   = "sim_pass"
	VerdictSimFailed = "sim_failed"
)

// CorpusEcho 报告回显的语料元数据（红线二的可视化：固件与采集日期随结果走）。
type CorpusEcho struct {
	ID             string `json:"id"`
	Firmware       string `json:"firmware"`
	CapturedAt     string `json:"captured_at"`
	Provenance     string `json:"provenance"`
	VendorSemantic string `json:"vendor_semantic"`
	Sanitized      bool   `json:"sanitized"`
	Varbinds       int    `json:"varbinds"`
	ShapeNote      string `json:"shape_note,omitempty"` // if_clone 等形状装置注记
}

// DeviceResult 一台模拟设备的采集轮结果（红线三：simulated 逐设备显形）。
type DeviceResult struct {
	Name      string                    `json:"name"`
	Address   string                    `json:"address"`
	Simulated bool                      `json:"simulated"`
	Corpus    CorpusEcho                `json:"corpus"`
	Modules   []collection.ModuleResult `json:"modules"`
	Verdict   string                    `json:"verdict"` // sim_pass | sim_failed
	Note      string                    `json:"note,omitempty"`
}

// Report 顶层报告。
type Report struct {
	ReportKind    string         `json:"report_kind"`
	EvidenceClass string         `json:"evidence_class"` // 恒 "simulator"
	Simulated     bool           `json:"simulated"`      // 恒 true
	Disclaimer    string         `json:"disclaimer"`
	GeneratedAt   string         `json:"generated_at"` // 报告生成时刻（审计字段；不影响引擎应答确定性）
	Params        map[string]any `json:"params"`
	CorpusGap     string         `json:"corpus_gap_note"` // 厂商语义缺口如实登记（随报告走）
	Devices       []DeviceResult `json:"devices"`
	Summary       Summary        `json:"summary"`
}

// Summary 汇总。
type Summary struct {
	DevicesTotal   int   `json:"devices_total"`
	SimPass        int   `json:"sim_pass"`
	SimFailed      int   `json:"sim_failed"`
	PDUsSent       int   `json:"pdus_sent"`
	InstancesTotal int   `json:"instances_total"`
	WallMS         int64 `json:"wall_ms"`
}

// NewReport 构造报告（红线三字段在此钉死）。
func NewReport(reportKind string, generatedAt string, params map[string]any, corpusGap string) *Report {
	return &Report{
		ReportKind:    reportKind,
		EvidenceClass: "simulator",
		Simulated:     true,
		Disclaimer:    Disclaimer,
		GeneratedAt:   generatedAt,
		Params:        params,
		CorpusGap:     corpusGap,
	}
}
