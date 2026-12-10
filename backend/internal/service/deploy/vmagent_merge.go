// vmagent_merge.go —— vmagent 抓取配置合并落盘（用户 2026-12-04 硬性追加，必改项）：
// 现行行为是整份覆盖（专线已实测：用户手写 job 会被盖掉，只有事前备份兜底）——改为
// 合并：保留现场既有配置的全部原有 job，平台只增/更新自己管的那段 job（按 job_name
// 识别，口径对应 configgen/vmagent.go 的生成规则，单一事实源在那边，两处互相加注、
// 改一处要同步看另一处）。任一侧解不出预期结构＝拒绝合并、显式报错，不猜不兜底整份
// 覆盖（与本项目「不确定不编造」纪律一致）。
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// vmagentPlatformFixedJobNames 平台固定命名的组件输出补齐 job（R-5 补齐面，与
// configgen/vmagent.go 的 vmComponentScrapeSpecs 一一对应——改名单两处要同步改）。
var vmagentPlatformFixedJobNames = map[string]bool{
	"telegraf": true, "telegraf-gnmi": true, "topology": true,
	"blackbox-exporter": true, "node-exporter": true,
}

// vmagentProtectedJobPrefixes 受保护的既有 job 名前缀：这些 job 不是平台生成的，
// 是现场为特定数据源手工维护的抓取面——dcgm-sim-* 是 GPU 看板（H100/H200/B300）
// 的 DCGM 模拟源，其 metric_relabel_configs 承担指标改名对齐（追加 _gauge 后缀，
// 与看板表达式口径一致）。2026-12-05 事故实锤：该组 job 曾在配置整份再生时丢失、
// GPU 数据断粮 10 天且下游无任何报错。合并规则本就保留全部非平台 job；此名单把
// 保护显式化：受保护 job 在任何口径下（含整组再生 fullScope）原样保留，且生成
// 内容即使出现同名 job 也不得覆盖现场版本——防后续规则演进误伤，由回归测试钉住。
var vmagentProtectedJobPrefixes = []string{"dcgm-sim-"}

// isVMAgentProtectedJobName 命中受保护名单（见 vmagentProtectedJobPrefixes）。
func isVMAgentProtectedJobName(name string) bool {
	for _, p := range vmagentProtectedJobPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// isVMAgentPlatformJobName 识别"这个 job 是不是平台自己管的"：snmp-dev-<device_id>-<interval>s
// 前缀（configgen/vmagent.go assembleVMAgent 的设备 job 命名口径）或固定名单命中。
// 不命中＝视为用户手写，任何情况下都不清除、不覆盖。
func isVMAgentPlatformJobName(name string) bool {
	if strings.HasPrefix(name, "snmp-dev-") {
		return true
	}
	return vmagentPlatformFixedJobNames[name]
}

// vmagentScrapeEntry 一个 scrape_configs 列表条目：job_name 用于身份识别匹配，lines 为
// 其紧邻注释行＋自身起始行＋到下一条目前的全部内容行（整块原样搬运，不逐字段重组）。
type vmagentScrapeEntry struct {
	jobName string
	lines   []string
}

// splitVMAgentScrapeConfigs 从整份 vmagent 抓取配置文本拆出（顶层 scrape_configs: 及其
// 之前的前导内容, 条目列表, 是否成功解出）。条目边界＝两空格缩进的 `- job_name:` 行；
// 紧邻其上的同缩进 `#` 注释行随之归入该条目（随条目一起替换/清除/保留，不留孤注释）。
// 解不出（scrape_configs: 缺席，或段内出现认不出的结构）＝ok=false，调用方须拒绝合并
// 而非猜测着继续——现场文件结构超出本解析器预期时，宁可显式报错换人工核实。
func splitVMAgentScrapeConfigs(content string) (preamble string, entries []vmagentScrapeEntry, ok bool) {
	lines := strings.Split(content, "\n")
	anchorIdx := -1
	for i, ln := range lines {
		if ln == "scrape_configs:" {
			anchorIdx = i
			break
		}
	}
	if anchorIdx < 0 {
		return "", nil, false
	}
	preamble = strings.Join(lines[:anchorIdx+1], "\n")
	body := lines[anchorIdx+1:]

	var pendingComments []string
	var cur *vmagentScrapeEntry
	flush := func() {
		if cur == nil {
			return
		}
		for len(cur.lines) > 0 && strings.TrimSpace(cur.lines[len(cur.lines)-1]) == "" {
			cur.lines = cur.lines[:len(cur.lines)-1]
		}
		entries = append(entries, *cur)
		cur = nil
	}
	for _, ln := range body {
		trimmed := strings.TrimLeft(ln, " ")
		indent := len(ln) - len(trimmed)
		switch {
		case indent == 2 && strings.HasPrefix(trimmed, "- job_name:"):
			flush()
			name := strings.TrimSpace(strings.TrimPrefix(trimmed, "- job_name:"))
			name = strings.Trim(name, `"'`)
			cur = &vmagentScrapeEntry{jobName: name, lines: append([]string{}, pendingComments...)}
			cur.lines = append(cur.lines, ln)
			pendingComments = nil
		case indent == 2 && strings.HasPrefix(trimmed, "#"):
			flush() // 该注释属于下一条目，不挂在当前条目尾部
			pendingComments = append(pendingComments, ln)
		case cur != nil:
			cur.lines = append(cur.lines, ln)
		case strings.TrimSpace(ln) == "":
			// 条目之外的空行（段首/段尾留白）：忽略，不计入任何条目
		default:
			// 认不出的结构（如顶层 scrape_configs 之后还有其他顶层键，或缩进/格式超出
			// 本解析器预期）——不猜，直接判失败
			return "", nil, false
		}
	}
	flush()
	return preamble, entries, true
}

// mergeVMAgentScrapeConfigs 把本轮生成内容的平台 job 合入现场既有文件：
//   - 现场非平台 job（用户手写）原样保留，顺序不变，绝不触碰；其中命中
//     vmagentProtectedJobPrefixes 的受保护 job（如 dcgm-sim-*）即使生成内容
//     出现同名 job 也以现场版本为准，任何口径下不覆盖、不清除；
//   - 现场平台 job 本轮仍生成＝原位替换为新内容（同名覆盖、位置不变）；
//   - 现场平台 job 本轮未生成：fullScope=true（整组再生）＝设备/模块已撤，清除，
//     不留悬空抓取目标；fullScope=false（子集生成，如单设备 API 生成）＝他设备
//     未覆盖，保留——缺口①活验：订单 576/577 先后落地单设备版本，旧规则（不分口
//     径一律清除）把对方设备的 job 互删，设备 15 的 job 被 577 清掉、数据断流；
//   - 本轮新生成但现场没有的平台 job＝追加到列表末尾；
//   - global: 等前导内容沿用现场文件（不强推平台默认值，尊重现场既有调整）。
//
// 任一侧解不出顶层 scrape_configs: 结构＝返回错误、拒绝合并（调用方据此判失败，不整份
// 覆盖兜底——与本项目「不确定不编造」纪律一致）。existing 为空（现场无此文件，首次
// 下发）直接用生成内容，没有可合并的旧文件。
func mergeVMAgentScrapeConfigs(existing, generated string, fullScope bool) (string, error) {
	if strings.TrimSpace(existing) == "" {
		return generated, nil
	}
	_, genEntries, genOK := splitVMAgentScrapeConfigs(generated)
	if !genOK {
		return "", fmt.Errorf("本次生成内容未探得顶层 scrape_configs:（配置生成器产物异常，非现场问题，请先核实生成结果）")
	}
	exPreamble, exEntries, exOK := splitVMAgentScrapeConfigs(existing)
	if !exOK {
		return "", fmt.Errorf("现场既有配置未探得顶层 scrape_configs: 或含本合并器认不出的结构——拒绝合并下发，请人工核实现场文件后重试（防止盲目合并把现场配置弄坏）")
	}
	genByName := make(map[string][]string, len(genEntries))
	genOrder := make([]string, 0, len(genEntries))
	for _, e := range genEntries {
		genByName[e.jobName] = e.lines
		genOrder = append(genOrder, e.jobName)
	}
	seen := make(map[string]bool, len(genEntries))
	merged := make([]vmagentScrapeEntry, 0, len(exEntries)+len(genEntries))
	for _, e := range exEntries {
		if newLines, hit := genByName[e.jobName]; hit {
			if isVMAgentProtectedJobName(e.jobName) {
				// 受保护 job：生成内容同名也不覆盖，现场版本为准（见名单注释）。
				merged = append(merged, e)
				seen[e.jobName] = true
				continue
			}
			merged = append(merged, vmagentScrapeEntry{jobName: e.jobName, lines: newLines})
			seen[e.jobName] = true
			continue
		}
		if isVMAgentPlatformJobName(e.jobName) && fullScope {
			continue // 整组再生且本轮未生成＝设备/模块已撤，清除
		}
		merged = append(merged, e) // 用户手写 job 与子集生成未覆盖的他设备平台 job：原样保留
	}
	for _, name := range genOrder {
		if !seen[name] {
			merged = append(merged, vmagentScrapeEntry{jobName: name, lines: genByName[name]})
		}
	}
	var b strings.Builder
	b.WriteString(exPreamble)
	for _, e := range merged {
		b.WriteString("\n")
		b.WriteString(strings.Join(e.lines, "\n"))
	}
	b.WriteString("\n")
	return b.String(), nil
}

// isVMAgentScrapeFile 本次下发目标是否为 vmagent 的抓取配置正文（而非 .flags 旗标类
// 目标——remote_write 等旗标不落配置文本，不适用本合并逻辑，见 component_links.go 注释）。
func isVMAgentScrapeFile(plan *model.DispatchTargetPlan, sl *model.DispatchSlice) bool {
	return plan.ComponentKey == "vmagent" && !strings.HasSuffix(sl.FilePath, ".flags")
}

// mergeVMAgentOntoRemote 下发前读目标机现有抓取配置、与本次生成内容合并（见
// mergeVMAgentScrapeConfigs）。现场无此文件（首次下发）直接返回生成内容，没有可合并
// 的旧文件。
func (e *Engine) mergeVMAgentOntoRemote(ctx context.Context, ch sshx.Channel, sl *model.DispatchSlice, generated string) (string, error) {
	ex, err := ch.Run(ctx, "/usr/bin/test -f "+sl.FilePath, sshx.RunOpts{Timeout: 5 * time.Second})
	if err != nil && (ex == nil || ex.ExitCode == 0) {
		return "", fmt.Errorf("合并前现场文件存在性探测失败: %w", err)
	}
	if ex == nil || ex.ExitCode != 0 {
		return generated, nil // 首次下发，无旧文件可合并
	}
	existing, ferr := ch.FetchFile(ctx, sl.FilePath, 4<<20)
	if ferr != nil {
		return "", fmt.Errorf("合并前现场配置拉取失败: %w", ferr)
	}
	// 全量口径取自下发版本的产物 full_scope（validation_result.artifact 内层；
	// 读不到/草稿沿用旧产物时保守按 false＝保留口径，误删比多留旧 job 更伤）。
	fullScope := false
	if ver, err := e.db.GetConfigVersion(sl.ConfigVersionID); err == nil && ver != nil {
		var env struct {
			Artifact struct {
				FullScope bool `json:"full_scope"`
			} `json:"artifact"`
		}
		if json.Unmarshal(ver.ValidationResult, &env) == nil {
			fullScope = env.Artifact.FullScope
		}
	}
	merged, merr := mergeVMAgentScrapeConfigs(string(existing), generated, fullScope)
	if merr != nil {
		return "", merr
	}
	return merged, nil
}
