// verify.go —— 生效验证三步终判引擎（SPEC 8.2 定版；第三步是采集侧终判）：
//
//	变体路由注记（2026-11-26 第八轮复审活验补）：reload 变体（规则组可见性）只适用于
//	vmalert——其 artifact 无 devices/modules。vmagent 同为 reload 生效，但其抓取配置
//	产物带受影响设备/module 清单，终判走下方步二/步三标准口径（up 值+新样本对账）；
//	原实现按 EffectMode 一刀切进规则可见性变体，vmagent 内容按 vmalert 规则结构解析
//	必然失败、终判恒挂起（订单 128 实锤）。未适配的 reload 组件若无设备清单，D4 闸
//	如实挂起，不进规则变体冒充。
//	步一（进程级）：生效动作结果（dispatch_exec 的 effect 步）；
//	步二（抓取级）：生效后第一个完整采集周期内 vmagent 对受影响目标 up=1、无新增错误；
//	步三（数据级）：第二个完整周期结束前 VM 查到受影响设备/module 的新样本，
//	且样本数与期望对账（非预期突降 >30% 判败）——期望按设备基线实测标定（dispatch F3a
//	修复：基线=生效前紧邻窗×同受影响设备集的业务样本实测数，非 MIB 名义模型推算；
//	无基线首轮只建基线不判降幅），asset 档模块移出步三判定面（dispatch F3b 修复：平台
//	自生成轮询配置不采集 asset 档——期望与自家生成口径自相矛盾）。
//	纪律（8.2 配套）：终判状态只能由平台侧写；观察窗按受影响设备自己的采集周期档计
//	（60/120/300s；超 2 个完整周期无新样本判败，无周期信息兜底 180s）；
//	VM/vmagent 缺席 → 如实挂起（已落地未验活，不推进 active、不涂绿）——判败需要证据，缺证据不是判败。
//	新装组件变体（无基线）：首样本到达 + 必采 OID 集实测（8.2 第 3 条）。
//
// WP-07 终判精度对齐（P6/G-B2-5，三步终判粗判语义修复——expert-review-20261106 §6 P6）：
//
//	D1 步二值感知：受影响每台设备在生效后第一个完整采集周期内 up 样本值=1（判据是 up 的值，
//	   不是 up 行的存在）；up=0（抓取失败）与 up 样本缺席（无数据）两态分文案判败。
//	D2 步三业务样本口径：只认业务样本，up/scrape_* 合成系服务端（MetricsQL 负向名匹配）+
//	   客户端双向排除——失败标记行（up=0 自带 module 标签）不得自证「新样本到达」。
//	D3 时间界：查询窗下界=生效动作完成时刻（q.Since，runDispatchSlice 生效成功即记）；
//	   窗口上界口径不变（observationWindow=2 个完整周期，180s 兜底）。
//	D4 输入退化：ModuleNames/DeviceIDs 派生失败=证据不可得→如实挂起（与 VM 缺席同档）；
//	   deviceIDRegex 空入参不再落 ".*" 全设备 over-match。
//	D5 瞬态豁免：按 device_id 取窗内最新 up 值=1（last_over_time 语义），不得弱化为
//	   「任一 up=1 即过」（多系列并发下任一值=1 仍假绿）。
//	reload（vmalert）变体：步二=规则组可见性（FT-1 检查即 8.2 配套 5 的步二替代口径），
//	步三数据级不适用——本变体不再执行抓取级/数据级空判。
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/configgen"
)

// verdict 三步终判结论（suspended=证据不可得挂起；err=判败）。
type verdict struct {
	pass      bool
	suspended bool
	detail    json.RawMessage
	err       error
}

// verifyInput 终判输入（版本产物派生：受影响设备周期档 + module 清单 + 期望样本变化）。
// D4 契约（ 收敛后）：VerdictScope 为空=派生退化（版本不可读/ValidationResult 缺失/
// 不可解析/artifact 缺设备或 module 清单）——verifySlice 对非 reload 变体如实挂起（证据
// 不可得，禁空判/over-match 放行）。VerdictScope 非空时 DeviceIDs/ModuleNames 为受影响面
// 清单（incremental=增量面；fallback-full=全量面），面空属合法形态（纯删除/纯 poll 变化/
// 模块集全等）——空面注记跳过，不再是派生退化。
type verifyInput struct {
	DeviceIDs        []int64
	PollSecs         []int
	ModuleNames      []string
	RemovedDeviceIDs []int64   // 删除设备面（：仅 incremental 口径且新版本全量时非空——active 有、新版本无的设备；步二单列期望 miss；子集版无删除面）
	ExpectedDelta    string    // 期望样本变化 JSON（module→行差；纯参数变化≈0）
	Engine           string    // 版本引擎（categraf/telegraf=push 模式；snmp_yml/vmagent=pull 模式——步二判据形态适配 ）
	Since            time.Time // 生效动作完成时刻（D3 查询窗下界；runDispatchSlice 生效成功即记；零值=查询时刻兜底）
	// VerdictScope 受影响清单派生方式口径标（，事后审计面）：incremental=增量派生
	// （基准=目标现行 active 版本产物元数据差集）；fallback-full=回退全量清单口径（active
	// 侧不可用：首下发/active 版本不可读/元数据不可解析）；空=派生失败（D4 挂起）。
	VerdictScope string
	// ScopeNote 口径标文案（派生侧固化，终判 detail 逐字拼入——含派生方式/受影响设备数/
	// 增量构成，禁终判侧二次加工以免审计口径漂移）。
	ScopeNote string
	// ModulePollSecs 受影响模块在各受影响设备档位下的轮询周期集（/B.1：派生侧经
	// configgen.ModuleIntervalFor 折算——模块周期不在设备 poll_sec 内，health 档恒 300s、
	// neighbor 600s）。步三观察窗按 max(设备周期 ∪ 本集) ×2 折算（最慢模块 ≥2 周期）。
	ModulePollSecs []int
	// ModuleCycles 受影响模块→自身轮询周期秒（608 口径：派生侧按 configgen.ModuleIntervalFor
	// 逐模块逐设备档位折算取最大，与登记表无关——health 档恒 300s、neighbor 600s；
	// 登记表外/未折算=缺席）。步三零样本裁决据此按模块自身周期定观察窗（≥2 周期才
	// 可判回归；短窗记慢周期在途）。
	ModuleCycles map[string]int
	// ExemptDeviceIDs 设计下线豁免设备集（/B.10：devices.offline_by_design 登记为据，
	// 派生侧自设备档案读入——仅登记在册者入集，禁临场放水）。步二 up=0/缺席不判败、
	// 步三样本面剔除本集；值形态异常（up 非 0/1）不豁免。
	ExemptDeviceIDs []int64
	// ComponentJobs vmagent 组件型配置的 job 级证据面（artifact.component_jobs 的
	// job 名集——抓同主机组件输出、无设备/module 面时的合法终判面，激活回写链
	// 补齐 2026-12-05；见 dispatchVerifyInput 组件 job 分支）。
	ComponentJobs []string
}

// 终判受影响清单口径标（ 步二终判范围收敛——专线 2026-11-29，单 384/386/388/389
// 连环判败根因：终判受影响清单取新版本 artifact 全量设备集，任一台与变更无关设备在窗末
// 最新 up=0 即判败整单→版本 verify_failed+文件回滚，无关抖动绑架全单）。
const (
	// verifyScopeIncremental 增量派生：基准=目标现行 active 版本产物元数据，受影响面=新增
	// 设备 + poll_sec 变化设备 + 删除设备（步二单列）＋模块集对称差（删除侧不入步三到达面）＋新增设备涉及模块。
	verifyScopeIncremental = "incremental"
	// verifyScopeFallbackFull 回退全量：active 侧不可用（无 active=首下发/active 版本不可读/
	// 元数据不可解析/缺设备或模块清单）→ 回退现行全量清单口径（新版本 artifact 全量集）——
	// 不许收敛（ 回退纪律；清单口径与修复前逐字一致）。
	verifyScopeFallbackFull = "fallback-full"
	// verifyScopeComponentJobs 组件 job 口径：vmagent 组件型配置（artifact 无
	// devices/modules、有 component_jobs）——终判按 job 级活性证据裁决（步二
	// job 面），非派生失败（激活回写链补齐 2026-12-05：v279/280/282 曾因此永挂
	// verifying）。
	verifyScopeComponentJobs = "component-jobs"
)

// scopeTagOf 口径标文案（终判 detail 逐字拼入——注明受影响清单派生方式与设备数，事后审计
// 面； 工单 3）。派生侧固化（dispatchVerifyInput 写 ScopeNote），终判侧只拼不加工——
// 禁审计口径漂移。scope 空（派生失败/直构调用）=不拼（D4 文案自含口径）。
func scopeTagOf(in verifyInput) string {
	if in.ScopeNote == "" {
		return ""
	}
	return "；【口径标】" + in.ScopeNote
}

// firstCycleWait 受影响设备第一个完整采集周期的等待时长（8.2 步二「生效后第一个完整采集
// 周期内 up=1」、配套 2「观察窗从生效动作完成起算」——WP-07：不等满即判=拿生效前旧样本
// 充数（FT-3 现象 A 根）。取最慢受影响设备一个完整周期；无周期档=0（不等待，窗下界仍锚定
// 生效时刻，残余口径：无周期档形态第一周期未满即判，判败文案为「up 样本缺席」）。：
// 删除设备并入周期档集合（期待其一个完整周期的静默——删除面判据对称 8.2：生效后第一个
// 完整采集周期内无新 up 样本=删除生效）。
func (in verifyInput) firstCycleWait() time.Duration {
	maxPoll := 0
	for _, p := range in.PollSecs {
		if p > maxPoll {
			maxPoll = p
		}
	}
	if maxPoll <= 0 {
		return 0
	}
	return time.Duration(maxPoll) * time.Second
}

// EvidenceSource 步二/步三证据源（平台侧 VM 查询；单测注入 fake——终判状态只能由平台侧写）。
type EvidenceSource interface {
	// Step2 抓取级：受影响目标 up=1、抓取无新增错误（生效后第一个完整采集周期）。
	Step2(ctx context.Context, q ScrapeQuery) (ok bool, suspended bool, detail string)
	// Step3 数据级：窗口内新样本到达 + 样本数与期望对账（突降 >30% 判败——期望按设备基线
	// 实测标定，F3a；asset 档移出判定面，F3b）。
	Step3(ctx context.Context, q ScrapeQuery) (ok bool, suspended bool, detail string)
}

// ScrapeQuery 步二/步三查询载荷（按 6.3.2 标签契约圈定：device_id/module/instance）。
type ScrapeQuery struct {
	DeviceIDs     []int64
	ModuleNames   []string
	InstanceID    *int64
	WindowSec     int    // 观察窗（2 个完整周期；无周期信息 180s 兜底）
	ExpectedDelta string // 期望样本变化 JSON（F3a 修复后仅作注记留痕，不再作步三判据）
	Since         time.Time
	PollSecs      []int // 受影响设备周期档（观察窗折算在 verifySlice 侧；基线窗与生效后窗等长，无需轮数折算）
	// PushMode push 模式引擎（categraf/telegraf——产物经 agent remote write 直推 VM，
	// 无 vmagent 抓取链）：步二 up{device_id}  删除设备面同形态适配：push 链无 up 序列
	//（缺席=形态不适用，删除面跳过带注记；判败需要证据，形态不适用不是判败—— 同款）。
	PushMode bool
	// RemovedDeviceIDs 删除设备面：active 有、新版本无的设备——步二单列判定
	//（期望 miss=删除生效；窗内出现新鲜 up 样本=旧抓取链仍在产出=判败）。仅 incremental
	// 口径非空；fallback-full 口径恒空（全量口径无删除面，与修复前逐字一致）。
	RemovedDeviceIDs []int64
	// ExemptDeviceIDs 设计下线豁免集（/B.10，透传自 verifyInput）：步二对本集设备
	// 的 up=0/缺席只注记不判败；步三样本计数面剔除本集。空集=零回归（全员零容错）。
	ExemptDeviceIDs []int64
	// ComponentJobs 组件 job 面（透传自 verifyInput）：非空且设备面全空时步二改走
	// job 级判定（up{job} 生效后最新值全 1）——vmagent 组件型配置的终判面。
	ComponentJobs []string
	// ModuleCycles 受影响模块→自身轮询周期秒（透传自 verifyInput，608 口径）：
	// 步三零样本裁决按模块自身周期定观察窗；缺席=周期未知，沿用旧口径零产出判败。
	ModuleCycles map[string]int
}

// ---- FT-1 修复（vmalert 下发假绿 P0，expert-review-20261104 §6 阻断级 5）----
//
// 假绿根因（fulltest-alert 订单 3 实锤 + journal 原文 ft1-vmalert-reload-error.txt）：
// vmalert 热重载被拒时进程不死、仍 active，而三步终判步二/步三只查 VM up/module 样本
// （vmalert 规则下发变体 artifact 无 devices/modules，步二/步三对本变体退化为在场空判——
// 该退化形态已随 WP-07 销账：reload 变体终判=规则组可见性，步二/步三不再执行），
// 无「规则组状态面可见」检查——假绿直达 active。
// 修复=reload 变体终判强制核验「版本规则组在实例规则状态面可见」：平台侧 GET 实例
// /api/v1/rules，版本规则集（组名+组内 alert/record 规则名）逐组核对——组缺失/组内规则名
// 不符=判败（有证据的真判败→回滚路径）；端点不可得/不可达/响应不可解析=如实挂起（缺证据
// 不是判败，8.2 第 8 条）。证据源不支持该能力=挂起，禁静默跳过（跳过即假绿口子）。
// 残余口径（如实登记）：同组名同规则名、不同 expr 的重载失败无法由本检查区分（组内 expr
// 对账随 cfgdeliv FT-3 终判细化同批），本检查为组名+组内规则名粒度。

// RuleVisibilitySource 规则组可见性证据源（FT-1 修复：vmalert 变体终判补充检查）。
// EvidenceSource 实现方可选实现；verifySlice 对 EffectMode=reload 变体强制要求该能力——
// 证据源不支持时如实挂起，不冒充通过（FT-1 假绿反面向：禁无证据放行）。
type RuleVisibilitySource interface {
	// RuleGroupsVisible 平台侧查询实例规则状态面（baseURL=实例 HTTP 基址），
	// 核对版本规则组是否真加载：版本规则组全部可见且组内规则名逐组相符=通过；
	// 组缺失/规则名不符=判败；不可达/不可解析=挂起。
	RuleGroupsVisible(ctx context.Context, baseURL string, expected []RuleGroupSpec) (ok bool, suspended bool, detail string)
}

// RuleGroupSpec 版本规则组期望（组名+组内 alert/record 规则名）。
type RuleGroupSpec struct {
	Name  string   `json:"name"`
	Rules []string `json:"rules"`
}

// defaultVMBaseURL 终判证据源 VM 基址缺省值（本机共置口径，全仓唯一硬编码落点）。R-19b/FT-4 修复：基址
// 可配化（EngineConfig.VerifyVMBaseURL ← server.yaml deploy.verify_vm_base_url /
// 环境变量 MIBUI_VERIFY_VM_BASE_URL），换部署环境按实际取值覆盖——真实多机拓扑下
// 127.0.0.1 恒不可达曾致终判恒挂起（fulltest-deploy 与 rocky-verify 双线互证）；缺省口径不变（VM 与平台同机共置形态零配置可用）。
const defaultVMBaseURL = "http://127.0.0.1:8428"

// vmEvidence 默认证据源：VictoriaMetrics 查询（最小实现——VM 不在场的靶机如实挂起）。
// WP-07 对齐后步二 up 值感知/步三业务样本口径已入判定链（D1/D2/D3/D5，见文件头）；
// 抓取错误面（scrape_samples_scraped 等）仍属 A2-1/A2-3 待核指标，未入判定链——
// 非待核不冒充（原「真实查询对齐随 WP-07」自注随本修复销账）。
type vmEvidence struct {
	BaseURL string // 缺省 defaultVMBaseURL（本机共置口径；多机部署经配置覆盖）
	client  *http.Client
}

func newVMEvidence(baseURL string) *vmEvidence {
	if baseURL == "" {
		baseURL = defaultVMBaseURL
	}
	return &vmEvidence{BaseURL: baseURL, client: &http.Client{Timeout: 5 * time.Second}}
}

// vmReachable VM 可达探测（不可达=证据不可得，如实挂起——不判败不冒充）。
// 先探 /health（单机 VM 形态）；集群形态下 /health 不在租户路径下提供（vmselect
// /select/<tenant>/prometheus/health 实测 400，2026-11-26 第八轮复审活验实锤），
// 单探 /health 会把可达的集群误判不可达、终判恒挂起——故 /health 不通时回退一条
// 最小查询探活（query=1，HTTP 200 即证查询面可用，终判本就靠查询取证）。
func (v *vmEvidence) vmReachable(ctx context.Context) bool {
	if v.probe(ctx, v.BaseURL+"/health") {
		return true
	}
	return v.probe(ctx, v.BaseURL+"/api/v1/query?query=1")
}

func (v *vmEvidence) probe(ctx context.Context, u string) bool {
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

// query 在场时的最小查询（last_over_time 上限窗口；窗口期以样本时间戳判定）。
func (v *vmEvidence) query(ctx context.Context, expr string) (string, error) {
	u := v.BaseURL + "/api/v1/query?query=" + url.QueryEscape(expr)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("VM 查询 HTTP %d", resp.StatusCode)
	}
	return string(b), nil
}

// step2ResampleDelay 步二复采等待（/B.4）：首采 up=0/缺席类瞬时失败后、复采前的
// 等待时长。包级变量供单测置 0。取值口径：firstCycleWait 已等满首个完整采集周期，复采
// 只需覆盖抓取调度抖动/目标重索引瞬时窗（补遗 C.3 同族），20s 足够且不显著拉长终判。
var step2ResampleDelay = 20 * time.Second

// waitStep2Resample 复采等待（ctx 取消即返回 err——调用方如实挂起，不冒充判败）。
func waitStep2Resample(ctx context.Context) error {
	if step2ResampleDelay <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(step2ResampleDelay)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// step2Judge 受影响面单次判定（/B.4 自 Step2 抽出供复采复用）：查窗内逐设备最新
// up 值并分列（D1/D5 值感知口径不变）。susp 非空=查询失败（调用方如实挂起）；fail 非空
// =响应不可解析（证据形态异常，调用方判败）。
func (v *vmEvidence) step2Judge(ctx context.Context, q ScrapeQuery, lookback int) (zero, miss, bad []string, susp, fail string) {
	expr := fmt.Sprintf(`last_over_time(up{device_id=~"%s"}[%ds])`, deviceIDRegex(q.DeviceIDs), lookback)
	out, err := v.query(ctx, expr)
	if err != nil {
		return nil, nil, nil, "步二查询失败（如实挂起不冒充）: " + err.Error(), ""
	}
	latest, perr := latestUpByDevice(out, q.Since)
	if perr != nil {
		return nil, nil, nil, "", "步二判败：VM 响应不可解析（证据形态异常）: " + perr.Error()
	}
	// D1：受影响设备逐台判定——最新 up 值=1 才过；两态分列（up=0=抓取失败 / 样本缺席=无数据）
	for _, id := range q.DeviceIDs {
		key := fmt.Sprint(id)
		s, ok := latest[key]
		if !ok {
			miss = append(miss, key)
			continue
		}
		switch s.Value {
		case 1:
			// 覆盖达标（D5：取最新值，非任一值）
		case 0:
			zero = append(zero, key)
		default:
			bad = append(bad, fmt.Sprintf("%s=%v", key, s.Value))
		}
	}
	return zero, miss, bad, "", ""
}

// step2ComponentJobs 组件 job 面判定（Step2 的 job 级分支）：逐 job 查窗内最新
// up 值分列；缺席/零值先复采一次（/B.4 同哲学：慢启动组件首采未到不判败）。
func (v *vmEvidence) step2ComponentJobs(ctx context.Context, q ScrapeQuery) (bool, bool, string) {
	if !v.vmReachable(ctx) {
		return false, true, "VM 不可达（/health 无应答）：组件 job 级证据不可得——如实挂起（8.2 步二；判败需要证据，缺证据不是判败）"
	}
	lookback := effectiveLookback(q)
	zero, miss, bad, susp, fail := v.stepJobsJudge(ctx, q, lookback)
	if susp != "" {
		return false, true, susp
	}
	if fail != "" {
		return false, false, fail
	}
	resampleNote := ""
	if len(zero)+len(miss) > 0 && len(bad) == 0 {
		if werr := waitStep2Resample(ctx); werr != nil {
			return false, true, "步二（组件 job 面）复采等待被取消（如实挂起）: " + werr.Error()
		}
		z2, m2, b2, susp2, fail2 := v.stepJobsJudge(ctx, q, lookback)
		if susp2 != "" {
			return false, true, susp2
		}
		if fail2 != "" {
			return false, false, fail2
		}
		zero, miss, bad = z2, m2, b2
		resampleNote = "（复采已执行）"
	}
	if len(bad) > 0 || len(zero) > 0 {
		return false, false, fmt.Sprintf(
			"步二判败（组件 job 面，生效后窗口 %ds）：up=0（组件端点不可达）job %v；up 值形态异常 %v——vmagent 未按新配置抓取组件输出（8.2 步二）%s",
			lookback, zero, bad, resampleNote)
	}
	if len(miss) > 0 {
		return false, true, fmt.Sprintf(
			"步二挂起（组件 job 面）：job %v 窗内无 up 样本——证据未到达（组件 job 尚未产出/VM 侧未见），如实挂起待复验（判败需要证据，缺证据不是判败）%s",
			miss, resampleNote)
	}
	return true, false, fmt.Sprintf(
		"步二通过（组件 job 面）：配置内组件 job %v 生效后最新 up 值全=1（窗口 %ds，窗下界锚定生效时刻）%s",
		q.ComponentJobs, lookback, resampleNote)
}

// stepJobsJudge 组件 job 面单次判定：查窗内逐 job 最新 up 值并分列（值感知口径
// 与 step2Judge 同款）。susp 非空=查询失败（挂起）；fail 非空=响应不可解析（判败）。
func (v *vmEvidence) stepJobsJudge(ctx context.Context, q ScrapeQuery, lookback int) (zero, miss, bad []string, susp, fail string) {
	expr := fmt.Sprintf(`last_over_time(up{job=~"%s"}[%ds])`, jobNameRegex(q.ComponentJobs), lookback)
	out, err := v.query(ctx, expr)
	if err != nil {
		return nil, nil, nil, "步二（组件 job 面）查询失败（如实挂起不冒充）: " + err.Error(), ""
	}
	latest, perr := latestUpByJob(out, q.Since)
	if perr != nil {
		return nil, nil, nil, "", "步二（组件 job 面）判败：VM 响应不可解析（证据形态异常）: " + perr.Error()
	}
	for _, job := range q.ComponentJobs {
		s, ok := latest[job]
		if !ok {
			miss = append(miss, job)
			continue
		}
		switch s.Value {
		case 1:
		case 0:
			zero = append(zero, job)
		default:
			bad = append(bad, fmt.Sprintf("%s=%v", job, s.Value))
		}
	}
	return zero, miss, bad, "", ""
}

// jobNameRegex job 名集 → 正则 alternation（逐名 QuoteMeta，禁裸拼防注入/误匹配）。
func jobNameRegex(jobs []string) string {
	parts := make([]string, 0, len(jobs))
	for _, j := range jobs {
		parts = append(parts, regexp.QuoteMeta(j))
	}
	return strings.Join(parts, "|")
}

// latestUpByJob 窗内逐 job 最新 up 样本（latestUpByDevice 的 job 标签版：
// 锚定 since、取每 job 最新值）。
func latestUpByJob(raw string, since time.Time) (map[string]vmSample, error) {
	samples, err := parseVectorSamples(raw)
	if err != nil {
		return nil, err
	}
	sinceSec := float64(since.Unix())
	out := map[string]vmSample{}
	for _, s := range samples {
		if s.Labels["__name__"] != "up" {
			continue
		}
		job := s.Labels["job"]
		if job == "" {
			continue
		}
		if s.TsSec < sinceSec {
			continue
		}
		if cur, ok := out[job]; !ok || s.TsSec >= cur.TsSec {
			out[job] = s
		}
	}
	return out, nil
}

// splitExemptIDs 设计下线豁免分列（/B.10）：清单（设备 ID 字符串）中属豁免集的
// 条目移入 ex 列（只注记不判败）；其余原样保留。豁免集为空时 keep=原清单、ex 空（零回归）。
func splitExemptIDs(list []string, exempt map[string]bool) (keep, ex []string) {
	for _, s := range list {
		if exempt[s] {
			ex = append(ex, s)
		} else {
			keep = append(keep, s)
		}
	}
	return keep, ex
}

// splitExemptDeviceIDs 豁免分列（[]int64 版，步三样本面剔除用——/B.10）。
func splitExemptDeviceIDs(ids, exempt []int64) (keep, dropped []int64) {
	set := map[int64]bool{}
	for _, id := range exempt {
		set[id] = true
	}
	for _, id := range ids {
		if set[id] {
			dropped = append(dropped, id)
		} else {
			keep = append(keep, id)
		}
	}
	return keep, dropped
}

// pushFormDeferralMarker 步二 push 形态挂起的文案标记：verifySlice 聚合侧据此
// 识别「形态不适用」递延（与 Step2 内文案同源同串——改文案须两处同改）。
const pushFormDeferralMarker = "push 模式证据形态不适用"

func (v *vmEvidence) Step2(ctx context.Context, q ScrapeQuery) (bool, bool, string) {
	// 组件 job 面（激活回写链补齐 2026-12-05）：vmagent 组件型配置无设备面，其
	// artifact.component_jobs 即受影响目标集——按 job 级活性判定（up{job} 生效后
	// 最新值全 1）。判据分档与设备面同哲学：查询失败/样本缺席=证据未到、如实
	// 挂起（复验可解）；up=0/形态异常=真负证据、复采一次仍败才判败。
	if len(q.ComponentJobs) > 0 && len(q.DeviceIDs) == 0 && len(q.RemovedDeviceIDs) == 0 {
		return v.step2ComponentJobs(ctx, q)
	}
	// D4：受影响设备面（增量面+删除面）全空=受影响目标不可圈定——证据不可得，如实挂起（与
	// VM 缺席同档；禁落 ".*" 全设备 over-match——无关健康设备的 up=1 不得充当受影响目标证据）。
	// ：清单空不再一律=派生退化——增量口径下 DeviceIDs 合法为空（纯删除/纯 poll 变化
	// 增量），调用侧按口径标路由；两清单全空入参（直构调用/派生退化）仍按 D4 挂起。
	if len(q.DeviceIDs) == 0 && len(q.RemovedDeviceIDs) == 0 {
		return false, true, "步二挂起：受影响设备清单为空（终判输入派生退化——D4）——证据不可得，如实挂起（禁空清单放行）"
	}
	if !v.vmReachable(ctx) {
		return false, true, "VM 不可达（/health 无应答）：抓取级证据不可得——如实挂起（8.2 步二；判败需要证据，缺证据不是判败）"
	}
	lookback := effectiveLookback(q)
	// —— 增量面（受影响设备）：up{device_id...} 逐设备取生效后最新样本值（D1/D5 值感知；
	// 窗下界锚定生效时刻）。 后仅当增量面非空才查询——fallback-full 口径=全量清单，
	// 增量口径=新增+poll_sec 变化设备（无关设备不再进判定面——单 384/386/388/389 根因收敛）。
	affectedText := ""
	if len(q.DeviceIDs) > 0 {
		exemptSet := map[string]bool{}
		for _, id := range q.ExemptDeviceIDs {
			exemptSet[fmt.Sprint(id)] = true
		}
		zeroList, missList, badList, susp, fail := v.step2Judge(ctx, q, lookback)
		if susp != "" {
			return false, true, susp
		}
		if fail != "" {
			return false, false, fail
		}
		// /B.10 豁免分列：设计下线登记设备（offline_by_design）的 up=0/缺席=设计内
		// 下线相位，只注记不判败（订单 327/328 活证：flap 靶窗内下线相位绑架整链终判）；
		// 值形态异常（up 非 0/1）是数据形态问题、不豁免，照旧入 badList。
		var exemptDown []string
		zeroList, exZero := splitExemptIDs(zeroList, exemptSet)
		missList, exMiss := splitExemptIDs(missList, exemptSet)
		exemptDown = append(exemptDown, exZero...)
		exemptDown = append(exemptDown, exMiss...)
		resampleNote := ""
		if len(zeroList)+len(missList)+len(badList) > 0 {
			//  push 模式形态适配：up{device_id} 是 vmagent 抓取链（pull）的活性证据——
			// push 链（categraf/telegraf remote write 直推）天然无 up 序列，缺席=判据形态
			// 不适用（非抓取失败证据），如实挂起不判败（判败需要证据——8.2；up=0/形态异常
			// 仍是真负证据，照旧判败）。数据级活性证据由步三业务样本对账承担（口径不变）。
			if q.PushMode && len(zeroList) == 0 && len(badList) == 0 {
				return false, true, fmt.Sprintf(
					"步二挂起（push 模式证据形态不适用——）：up{device_id} 为 pull 抓取链活性证据，push 链（remote write 直推）无此序列；设备 %v 窗内无 up 样本=形态缺席非抓取失败——如实挂起（判败需要证据，缺证据不是判败）；采集活性由步三业务样本对账承担（口径不变）",
					missList)
			}
			// /B.4 复采：判败对单台瞬时抓取失败不给复采（订单 257 dev28/259 dev17/
			// 263 dev23 均步二瞬时 up=0、事后全活）——up=0/缺席类失败等待后复采一次，
			// 复采全过才算过、复采仍败才真判败；形态异常（bad）非瞬时问题、不复采直接判败。
			if len(badList) == 0 {
				firstZero, firstMiss := zeroList, missList
				if werr := waitStep2Resample(ctx); werr != nil {
					return false, true, "步二复采等待被取消（如实挂起）: " + werr.Error()
				}
				z2, m2, b2, susp2, fail2 := v.step2Judge(ctx, q, lookback)
				if susp2 != "" {
					return false, true, susp2
				}
				if fail2 != "" {
					return false, false, fail2
				}
				z2, ez2 := splitExemptIDs(z2, exemptSet)
				m2, em2 := splitExemptIDs(m2, exemptSet)
				exemptDown = append(append([]string{}, ez2...), em2...)
				zeroList, missList, badList = z2, m2, b2
				if len(zeroList)+len(missList)+len(badList) == 0 {
					resampleNote = fmt.Sprintf("；步二复采通过（/B.4：首采瞬时失败——up=0 设备 %v、样本缺席设备 %v，等待 %s 后复采全数恢复）", firstZero, firstMiss, step2ResampleDelay)
				} else {
					resampleNote = fmt.Sprintf("（/B.4 复采已执行：首采 up=0 %v/缺席 %v，复采后仍未恢复）", firstZero, firstMiss)
				}
			}
		}
		if len(zeroList)+len(missList)+len(badList) > 0 {
			return false, false, fmt.Sprintf(
				"步二判败（生效后窗口 %ds，窗下界锚定生效时刻）：up=0（抓取失败）设备 %v；up 样本缺席（无数据）设备 %v；up 值形态异常 %v——vmagent 抓取链未按新配置工作（8.2 步二）%s",
				lookback, zeroList, missList, badList, resampleNote)
		}
		affectedText = fmt.Sprintf(
			"步二通过：受影响设备 %d 台生效后最新 up 值全=1（窗口 %ds，窗下界锚定生效时刻——取每设备最新值口径）",
			len(q.DeviceIDs), lookback)
		if len(exemptDown) > 0 {
			affectedText += fmt.Sprintf("；设计下线豁免（/B.10：设备 %v 已登记 offline_by_design，窗内 up=0/缺席为设计内下线相位，不判败）", exemptDown)
		}
		affectedText += resampleNote
	}
	// —— 删除面：active 有、新版本无的设备，步二单列——期望 miss（删除生效=该设备
	// 抓取链静默）；窗内出现新鲜 up 样本（生效时刻后）=旧抓取链仍在产出=判败（工单口径：
	// 「期望 miss、出现新鲜 up=1 反而异常」；新鲜 up=0 同为仍被抓取的证据，一并判败——
	// 删除未生效与删除生效但设备不可达分文案）。push 链无 up 序列=形态不适用（ 同款）
	// ——跳过带注记，删除生效性由配置内容+步一生效承载。
	removedText := ""
	if len(q.RemovedDeviceIDs) > 0 {
		if q.PushMode {
			removedText = fmt.Sprintf(
				"删除面跳过（push 模式证据形态不适用—— 同款）：设备 %v 为删除面，push 链无 up 序列；删除生效性由配置内容+步一生效承载",
				q.RemovedDeviceIDs)
		} else {
			exprR := fmt.Sprintf(`last_over_time(up{device_id=~"%s"}[%ds])`, deviceIDRegex(q.RemovedDeviceIDs), lookback)
			outR, errR := v.query(ctx, exprR)
			if errR != nil {
				return false, true, "步二删除面查询失败（如实挂起不冒充）: " + errR.Error()
			}
			latestR, perrR := latestUpByDevice(outR, q.Since)
			if perrR != nil {
				return false, false, "步二删除面判败：VM 响应不可解析（证据形态异常）: " + perrR.Error()
			}
			var stillList, chainList []string
			for _, id := range q.RemovedDeviceIDs {
				if s, ok := latestR[fmt.Sprint(id)]; ok {
					// 新鲜（生效时刻后）up 样本仍在——旧抓取链仍在产出：up=1=删除未生效（还在健康抓取）；
					// up=0=删除未生效且当前抓取失败。两态同证「删除未应用」，一并判败。
					if s.Value == 1 {
						stillList = append(stillList, fmt.Sprint(id))
					} else {
						chainList = append(chainList, fmt.Sprintf("%d=%v", id, s.Value))
					}
				}
			}
			if len(stillList)+len(chainList) > 0 {
				return false, false, fmt.Sprintf(
					"步二删除面判败（生效后窗口 %ds）：删除设备 %v 生效时刻后仍现新鲜 up 样本（up=1 仍被抓取 %v；up=0 抓取链仍在但抓取失败 %v）——新配置 reload 后旧抓取链未撤，删除未应用（ 步二删除面：期望 miss，新鲜 up 样本反而异常）",
					lookback, q.RemovedDeviceIDs, stillList, chainList)
			}
			removedText = fmt.Sprintf(
				"删除面通过：删除设备 %v 生效后窗内无新鲜 up 样本（期望 miss 符合预期——删除已应用；窗口 %ds）",
				q.RemovedDeviceIDs, lookback)
		}
	}
	// 面合成：增量面（非空才跑）+删除面（非空才跑）——两面全过才判 pass；文案逐面拼接。
	switch {
	case affectedText != "" && removedText != "":
		return true, false, affectedText + "；" + removedText
	case affectedText != "":
		return true, false, affectedText
	case removedText != "":
		return true, false, removedText
	}
	// 纵深防御兜底（不可达分支）：增量面为空且删除面被跳过（push 模式）才入此处——
	// 两清单全空已在闸口拦截，此处不应可达。
	return false, true, "步二挂起：受影响设备面全空（增量面+删除面，D4）——证据不可得，如实挂起（禁空清单放行）"
}

func (v *vmEvidence) Step3(ctx context.Context, q ScrapeQuery) (bool, bool, string) {
	// D4：受影响 module 清单为空=对账对象不可圈定——证据不可得，如实挂起（禁零循环空判放行）。
	if len(q.ModuleNames) == 0 {
		return false, true, "步三挂起：受影响 module 清单为空（终判输入派生退化——D4）——证据不可得，如实挂起（禁空清单放行）"
	}
	// F3b（真机 §24.4）：步三判定面=平台自生成轮询配置实际采集的档。asset 档模块不进轮询集
	// （configgen：asset 档周期=0，vmagent/telegraf 生成器按 IntervalSec≤0 跳过——纳管拉一次
	// +每日低频刷新），平台自生成配置对其恒零产出；要求其窗内业务样本=期望与自家生成口径
	// 自相矛盾（实锤：system_assets 窗口 301s 业务样本零产出判败）。asset 档移出步三判定面
	// ——显式注记留痕（非静默跳过）；登记表外名称不豁免（判定面不缩口，禁借道假绿）。
	// 全部为 asset 档时判定面对象为空=数据级无对象可判（抓取链活性由步二 up=1 承担）——
	// 通过带注记，不再要求 VM 在场（无数据级证据面可查）。
	polling, assetSkipped := splitAssetTierModules(q.ModuleNames)
	if len(polling) == 0 {
		return true, false, fmt.Sprintf(
			"步三通过（数据级判定面对象为空——F3b 修复注记）：受影响 module 全部为 asset 档 %v——平台自生成轮询配置不采集 asset 档（纳管拉取+每日低频刷新），步三数据级对其不适用；抓取链活性由步二 up=1 承担", assetSkipped)
	}
	// /B.10：设计下线登记设备剔除步三样本计数面（其样本按设计间歇产出，纳入计数
	// 会把设计内下线相位读成零产出/突降——订单 327/328 链路终判同根）。基线窗与实测窗
	// 同用剔除后设备集（对账口径一致）；剔除显式注记留痕，非静默缩口。判定面设备全为
	// 登记豁免者=数据级无对象可判（同 F3b 空面口径）——通过带注记，抓取级由步二承担。
	qCount := q
	exemptNote := ""
	if len(q.ExemptDeviceIDs) > 0 && len(q.DeviceIDs) > 0 {
		keep, dropped := splitExemptDeviceIDs(q.DeviceIDs, q.ExemptDeviceIDs)
		if len(dropped) > 0 {
			exemptNote = fmt.Sprintf("设计下线登记设备 %v 已剔除步三样本面（/B.10——按设计周期下线，样本间歇为设计内）", dropped)
			qCount.DeviceIDs = keep
			if len(keep) == 0 {
				return true, false, "步三通过（数据级判定面设备全为设计下线登记设备——/B.10）：" + exemptNote + "；样本到达性无对象可判，抓取链活性由步二承担"
			}
		}
	}
	if !v.vmReachable(ctx) {
		return false, true, "VM 不可达：数据级证据不可得——如实挂起（8.2 步三采集侧终判）"
	}
	lookback := effectiveLookback(q)
	offsetSecs := preWindowOffsetSecs(q)
	deltas := parseExpectedDelta(q.ExpectedDelta)
	reconciled, baselineBuilt, arrivalOnly := 0, 0, 0
	// 慢周期口径词统一（校验线 2026-12-07 文案项）：周期 ≥300s 的模块在本节注记尾
	// 统一带「慢周期在途」口径标——零样本分支注记本体已含该词，样本已到达/建基线
	// 分支同标口径来源，免终判文本标签不一（608 回放实测文本只见基线/到达性表述）。
	slowTag := func(m string) string {
		if c := q.ModuleCycles[m]; c >= 300 {
			return fmt.Sprintf("（慢周期在途口径：周期 %ds）", c)
		}
		return ""
	}
	modNotes := []string{}
	if len(assetSkipped) > 0 {
		modNotes = append(modNotes, fmt.Sprintf(
			"asset 档 %v 已移出判定面（F3b——平台自生成轮询配置不采集 asset 档，纳管拉取+每日低频刷新）", assetSkipped))
	}
	if exemptNote != "" {
		modNotes = append(modNotes, exemptNote)
	}
	for _, m := range polling {
		// D2：业务样本口径——服务端排除 up/scrape_* 合成系（MetricsQL 负向名匹配）；
		// up=0 场景=业务系零产出→空向量→判败（失败标记行不再自证「新样本到达」）。
		// device_id 圈定受影响设备集（基线/实测同口径对账——未受影响设备不分摊计数）。
		out, err := v.query(ctx, fmt.Sprintf(`sum(count_over_time({__name__!~"up|scrape_.*", module=~"%s", device_id=~"%s"}[%ds]))`,
			moduleLabelRegex(m), deviceIDRegex(qCount.DeviceIDs), lookback))
		if err != nil {
			return false, true, "步三查询失败（如实挂起不冒充）: " + err.Error()
		}
		cnt, ok, perr := businessSampleCount(out)
		if perr != nil {
			return false, false, "步三判败：VM 响应不可解析（证据形态异常）: " + perr.Error()
		}
		if !ok || cnt == 0 {
			// 608 终判口径（校验线定性 2026-12-07）：步三硬判败只认两类——
			// ①抓取本身失败（由步二 up=1 承担，本处不再重复判定）；
			// ②回归——变更前基线（≥2 周期）有样本、变更后 ≥2 倍自身周期
			// 观察窗内归零。artifact 血统带入的非变更模块一律走回归口径；
			// 慢周期模块短窗零样本记「慢周期在途」注记、不判败。
			// 周期未知（登记表外/未折算）沿用旧口径零产出判败（R5 锚点：
			// 无基线+零产出仍判败——8.2「无新样本判败」不豁免）。
			cycle := q.ModuleCycles[m]
			if cycle <= 0 {
				return false, false, fmt.Sprintf(
					"步三判败：module %s 生效后窗口 %ds 内业务样本零产出（up/scrape_* 合成系已排除——失败标记不自证样本到达；8.2：超 2 个完整周期无新样本判败）", m, lookback)
			}
			required := 2 * cycle
			elapsed := effectiveLookback(q)
			if elapsed < required {
				// 观察窗不足两周期：慢周期在途——查 2 周期 trailing 窗有无样本作旁证，
				// 零样本亦不判败（未到可判时点；后续 reverify 在足窗时裁决）。
				cnt2c, _, _ := v.businessSamplesInWindow(ctx, m, qCount, required)
				if cnt2c > 0 {
					modNotes = append(modNotes, fmt.Sprintf(
						"%s 慢周期在途（周期 %ds、生效后仅 %ds 未满 2 周期——2 周期窗内有样本 %.0f，模块仍在产出，不判败）", m, cycle, elapsed, cnt2c))
				} else {
					modNotes = append(modNotes, fmt.Sprintf(
						"%s 慢周期在途（周期 %ds、生效后仅 %ds 未满 2 周期——窗内零样本不判败，未到可判时点）", m, cycle, elapsed))
				}
				continue
			}
			// 窗已 ≥2 周期：回归判定——基线窗 [Since-2c, Since] 有样本且变更后
			// 2c 窗归零=回归判败；基线亦零样本=模块在 ≥2 周期内从未产出，判败
			// （与旧口径一致：无基线+零产出不豁免）。
			base, berr := v.baselineSampleCount(ctx, m, qCount, required, offsetSecs)
			if berr != nil {
				return false, true, "步三基线查询失败（如实挂起不冒充）: " + berr.Error()
			}
			if base > 0 {
				return false, false, fmt.Sprintf(
					"步三判败：module %s 回归（基线=生效前 %ds 窗实测 %.0f、变更后 %ds 窗内零产出——变更前有样本、变更后 ≥2 倍自身周期（%ds）观察窗内归零；608 口径）",
					m, required, base, required, cycle)
			}
			return false, false, fmt.Sprintf(
				"步三判败：module %s 生效后 %ds 窗（≥2 周期）内业务样本零产出且生效前基线亦零样本（模块在 ≥2 周期内从未产出；8.2 无新样本判败）", m, required)
		}
		// 期望对账（F3a——设备基线标定，真机 §24.4）：期望增量>0 的 module（新装/扩 OID）
		// 仍入对账面，但期望值改按设备基线实测标定——基线=生效前紧邻窗（与生效后窗等长、
		// 同受影响设备集）业务样本实测数，不再按 MIB 名义模型推算（名义 135 行/设备/轮 vs
		// 小设备实测 51 行——降幅 62.2%>30% 判败系期望与设备现实脱节，非真突降）；30% 突降
		// 阈值不变（实测<基线×70% 判败——真回落仍判败）。基线不可得（新装模块生效前零样本）
		// → 首轮只建基线不判降幅（本轮实测将作为后续轮基线——显式注记）。期望增量≤0（收缩/
		// 持平，含回滚单恢复旧版的设计收缩）不判突降——只做到达性判断（防把设计收缩洗成
		// 突降判败；与旧口径「无绝对基线不可对账」同域）。
		exp, inDelta := deltas[m]
		if !inDelta || exp <= 0 {
			arrivalOnly++
			modNotes = append(modNotes, fmt.Sprintf(
				"%s 期望增量≤0/不可得——设计收缩/持平不判突降（到达性已验；窗内实测 %.0f 留痕）%s", m, cnt, slowTag(m)))
			continue
		}
		nominal := fmt.Sprintf("；名义增量 %d 行/设备/轮（MIB 模型估算——F3a 修复后仅参考不作判据）", exp)
		base, berr := v.baselineSampleCount(ctx, m, qCount, lookback, offsetSecs)
		if berr != nil {
			return false, true, "步三基线查询失败（如实挂起不冒充）: " + berr.Error()
		}
		if base <= 0 {
			baselineBuilt++
			modNotes = append(modNotes, fmt.Sprintf(
				"%s 基线未建立（生效前窗零业务样本）——首轮只建基线不判降幅（本轮实测 %.0f 行将作为后续轮基线）%s%s", m, cnt, nominal, slowTag(m)))
			continue
		}
		reconciled++
		if cnt < 0.7*base {
			drop := (1 - cnt/base) * 100
			return false, false, fmt.Sprintf(
				"步三判败：module %s 期望样本对账突降（期望=生效前基线实测 %.0f、窗内实测 %.0f、降幅 %.1f%%>30%%——8.2 步三非预期突降判败；基线=生效前紧邻 %ds 窗×同受影响设备集实测，非名义模型%s）",
				m, base, cnt, drop, lookback, nominal)
		}
		modNotes = append(modNotes, fmt.Sprintf(
			"%s 已对账（基线实测 %.0f、窗内实测 %.0f、降幅 %.1f%%）%s", m, base, cnt, (1-cnt/base)*100, nominal))
	}
	summary := fmt.Sprintf("基线对账 %d 个/建基线 %d 个/到达性 %d 个", reconciled, baselineBuilt, arrivalOnly)
	notes := summary
	if len(modNotes) > 0 {
		notes = summary + "：" + strings.Join(modNotes, "；")
	}
	return true, false, fmt.Sprintf(
		"步三通过：受影响 module 业务样本到达 VM（窗口 %ds 内；up/scrape_* 合成系已排除；期望对账=设备基线标定口径——F3a：期望按生效前实测基线非名义模型；%s）",
		lookback, notes)
}

// splitAssetTierModules 受影响 module 清单按步三判定面拆分（F3b）：asset 档模块移出判定面
// （平台自生成轮询配置不采集 asset 档——configgen.IsAssetTierModule 同源口径），其余照常
// 判定。登记表外名称不豁免（仍入判定面——判定面不缩口，禁借道假绿）。
func splitAssetTierModules(names []string) (polling, asset []string) {
	for _, m := range names {
		if configgen.IsAssetTierModule(m) {
			asset = append(asset, m)
			continue
		}
		polling = append(polling, m)
	}
	return polling, asset
}

// preWindowOffsetSecs 生效前基线窗偏移秒数（now-Since）：≥1=基线窗可得；0=Since 缺席/
// 未过期——基线窗不可得（禁拿生效后窗冒充生效前基线——跨窗对账只在真有生效前窗时做）。
func preWindowOffsetSecs(q ScrapeQuery) int {
	if q.Since.IsZero() {
		return 0
	}
	o := int(time.Since(q.Since).Seconds())
	if o < 1 {
		return 0
	}
	return o
}

// baselineSampleCount 生效前基线窗业务样本实测数（F3a 设备基线标定的期望来源）：基线窗=
// 紧邻生效时刻之前、与生效后窗等长（PromQL offset 把求值时刻回拨到生效时刻——窗
// [Since-L, Since]）、同受影响设备集。err≠nil=查询失败/响应不可解析（调用方如实挂起——
// 基线是对账判据，禁按缺基线放行）；基线=0=生效前窗零业务样本（新装模块/首轮形态——
// 合法态，调用方走建基线路径不判降幅）。
func (v *vmEvidence) baselineSampleCount(ctx context.Context, m string, q ScrapeQuery, lookback, offsetSecs int) (float64, error) {
	if offsetSecs < 1 {
		return 0, nil
	}
	out, err := v.query(ctx, fmt.Sprintf(`sum(count_over_time({__name__!~"up|scrape_.*", module=~"%s", device_id=~"%s"}[%ds] offset %ds))`,
		moduleLabelRegex(m), deviceIDRegex(q.DeviceIDs), lookback, offsetSecs))
	if err != nil {
		return 0, err
	}
	base, _, perr := businessSampleCount(out)
	if perr != nil {
		return 0, perr
	}
	return base, nil
}

// moduleLabelRegex 步三 module 标签匹配（真机实测发现即修）：生成器按 6.3.2
// 「每设备每周期一个 scrape_config」把多模块合并进同一 job 的 module 标签（实值形如
// "if_mib,system_poll"）——精确等值匹配漏配致步三必判败；改为逗号边界子串正则。
// module 名来自版本产物登记表（[a-z_0-9-] 词表），无正则元字符，不做转义。
func moduleLabelRegex(m string) string {
	return "(^|.*,)" + m + "(,.*|$)"
}

func deviceIDRegex(ids []int64) string {
	// D4：空入参落 ""（不匹配任何系列）——禁落 ".*" 全设备 over-match（无关健康设备的
	// up=1 不得充当受影响目标证据）；调用方（Step2）对空清单先行挂起，此处为纵深防御。
	if len(ids) == 0 {
		return ""
	}
	s := ""
	for i, id := range ids {
		if i > 0 {
			s += "|"
		}
		s += fmt.Sprint(id)
	}
	return s
}

// ---- WP-07 值感知判定解析族（containsNonZeroUp 粗判退役——原「up 行存在即过、value 零解析」
// 是 G-B2-5 假绿主根：严格 JSON 解析随本修复落地，原自注销账）----

// vmSample VM 向量样本（metric 标签 + 样本值 + 样本时间戳秒——Prometheus exposition 形态）。
type vmSample struct {
	Labels map[string]string
	Value  float64
	TsSec  float64
}

// syntheticNameRe up/scrape_* 合成系（vmagent 对每 target 自带的抓取状态标记族）。
// D2：失败标记行（up=0 自带 device_id/module 标签）不得自证业务样本到达。
var syntheticNameRe = regexp.MustCompile(`^(?:up|scrape_.*)$`)

// parseVectorSamples 严格解析 /api/v1/query vector 响应（data.result[].metric/value）。
// value=[时间戳秒, "值字符串"]（Prometheus JSON exposition）；缺 value/形态异常的条目跳过
// （不冒充有效样本）；顶层 JSON 不可解析=err（调用方按证据形态异常判败——证据在场但损坏，
// 与「无证据挂起」分档）。
func parseVectorSamples(raw string) ([]vmSample, error) {
	var doc struct {
		Data struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  []json.Number     `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return nil, err
	}
	out := make([]vmSample, 0, len(doc.Data.Result))
	for _, r := range doc.Data.Result {
		if len(r.Value) < 2 {
			continue
		}
		ts, tsErr := r.Value[0].Float64()
		val, valErr := r.Value[1].Float64()
		if tsErr != nil || valErr != nil {
			continue
		}
		out = append(out, vmSample{Labels: r.Metric, Value: val, TsSec: ts})
	}
	return out, nil
}

// latestUpByDevice 解析 up 向量，按 device_id 取 since（生效时刻）后最新样本（D3：生效前
// 样本不充数——FT-3 现象 A 的差分面；D5：取最新值，多系列并发下「任一 up=1」不作为通过依据）。
// 非 up 指标与无 device_id 标签的系列不计。
func latestUpByDevice(raw string, since time.Time) (map[string]vmSample, error) {
	samples, err := parseVectorSamples(raw)
	if err != nil {
		return nil, err
	}
	sinceSec := float64(since.Unix())
	out := map[string]vmSample{}
	for _, s := range samples {
		if s.Labels["__name__"] != "up" {
			continue
		}
		dev := s.Labels["device_id"]
		if dev == "" {
			continue
		}
		if s.TsSec < sinceSec {
			continue
		}
		if cur, ok := out[dev]; !ok || s.TsSec >= cur.TsSec {
			out[dev] = s
		}
	}
	return out, nil
}

// businessSampleCount 解析步三样本计数响应（sum(count_over_time(...)) 单元素向量）；
// 客户端二次排除 up/scrape_* 合成系（服务端负向名匹配的纵深防御——降级/简化 VM 不执行
// 负向名匹配时，失败标记行仍不得自证样本到达）。返回（计数值, 向量非空, 解析错误）。
// businessSamplesInWindow 步三业务样本数查询（trailing 窗）：服务端排除 up/scrape_*
// 合成系（D2），客户端 businessSampleCount 再二次排除兜底；返回（样本数，结果在场，
// 查询/解析错误）。供 608 慢周期在途旁证查询复用（主查询仍走内联路径，错误映射逐字保留）。
func (v *vmEvidence) businessSamplesInWindow(ctx context.Context, m string, q ScrapeQuery, windowSec int) (float64, bool, error) {
	out, err := v.query(ctx, fmt.Sprintf(`sum(count_over_time({__name__!~"up|scrape_.*", module=~"%s", device_id=~"%s"}[%ds]))`,
		moduleLabelRegex(m), deviceIDRegex(q.DeviceIDs), windowSec))
	if err != nil {
		return 0, false, err
	}
	cnt, ok, perr := businessSampleCount(out)
	if perr != nil {
		return 0, false, perr
	}
	return cnt, ok, nil
}

func businessSampleCount(raw string) (float64, bool, error) {
	samples, err := parseVectorSamples(raw)
	if err != nil {
		return 0, false, err
	}
	if len(samples) == 0 {
		return 0, false, nil
	}
	total := 0.0
	for _, s := range samples {
		if syntheticNameRe.MatchString(s.Labels["__name__"]) {
			continue
		}
		total += s.Value
	}
	return total, true, nil
}

// parseExpectedDelta 期望样本变化 JSON（module→估算行差——configgen ModuleDiff.SampleDelta
// 随版本落库形态，plan.ExpectedSampleDelta 透传）。空/解析失败=nil。F3a 修复后步三期望改按
// 设备基线实测标定，名义增量不再作判据——本解析仅用于通过/判败文案注记留痕（供人工复盘
// 名义模型与实测基线的偏差）。
func parseExpectedDelta(raw string) map[string]int {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil
	}
	m := map[string]int{}
	if json.Unmarshal([]byte(raw), &m) != nil {
		return nil
	}
	return m
}

// effectiveLookback D3 时间界：查询窗下界锚定生效动作完成时刻（q.Since）——回看长度=生效后
// 经过秒数（+1s 容差），上界截到观察窗（q.WindowSec=observationWindow，口径不变）。
// Since 缺失（直构调用）=查询时刻回看观察窗（原口径；生产路径 runDispatchSlice 恒携 Since）。
func effectiveLookback(q ScrapeQuery) int {
	if q.Since.IsZero() {
		return q.WindowSec
	}
	el := int(time.Since(q.Since).Seconds()) + 1
	if el < 1 {
		el = 1
	}
	if el > q.WindowSec {
		return q.WindowSec
	}
	return el
}

// ---- FT-1 修复：规则组可见性检查实现 ----

// RuleGroupsVisible 实现 RuleVisibilitySource：平台侧 GET 实例 /api/v1/rules，版本规则集
// 逐组核对（组名+组内规则名）。判败=有证据（期望组缺失/组内规则名缺失）；挂起=证据不可得
// （请求构造失败/不可达/非 200/响应不可解析/期望集为空）。额外组如实记录不判败（多规则
// 文件实例的合法形态；同组名跨文件在 vmalert 载入期即被拒——必败样例语义）。
func (v *vmEvidence) RuleGroupsVisible(ctx context.Context, baseURL string, expected []RuleGroupSpec) (bool, bool, string) {
	if len(expected) == 0 {
		return false, true, "版本规则集解析为空组集——期望集不可得，如实挂起（禁空期望放行）"
	}
	u := strings.TrimRight(baseURL, "/") + "/api/v1/rules"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false, true, "规则状态面 URL 构造失败（挂起）: " + err.Error()
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return false, true, "规则状态面不可达（挂起）: " + err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, true, fmt.Sprintf("规则状态面查询 HTTP %d（挂起——证据不可得非判败）", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false, true, "规则状态面响应读取失败（挂起）: " + err.Error()
	}
	var doc struct {
		Status string `json:"status"`
		Data   struct {
			Groups []struct {
				Name  string `json:"name"`
				Rules []struct {
					Name string `json:"name"`
				} `json:"rules"`
			} `json:"groups"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return false, true, "规则状态面响应不可解析（挂起）: " + err.Error()
	}
	if doc.Status != "" && doc.Status != "success" {
		return false, true, fmt.Sprintf("规则状态面响应 status=%s（挂起——证据不可得非判败）", doc.Status)
	}
	// 载入组索引：组名 → 该名下全部组实例的规则名集合列表。vmalert v1.155.0 实测允许
	// 跨文件同名组并存（/api/v1/rules 同名组多实例、file 字段区分——50b-scenarioC-finding），
	// 禁按组名折叠成单集合（后组覆盖前组会造成双向误判）；核对语义=任一同名组实例含
	// 全部期望规则名即算可见。
	loaded := map[string][]map[string]bool{}
	loadedGroupCount := 0
	for _, g := range doc.Data.Groups {
		if g.Name == "" {
			continue
		}
		set := map[string]bool{}
		for _, r := range g.Rules {
			if r.Name != "" {
				set[r.Name] = true
			}
		}
		loaded[g.Name] = append(loaded[g.Name], set)
		loadedGroupCount++
	}
	// 逐期望组核对：组名不存在=判败；同名组实例均不含全部期望规则名=判败
	// （重载被拒仍现旧组内容的实锤形态）；重载成功但同名组多实例时任一实例匹配即过。
	missingGroups := []string{}
	mismatched := []string{}
	for _, g := range expected {
		sets, ok := loaded[g.Name]
		if !ok || len(sets) == 0 {
			missingGroups = append(missingGroups, g.Name)
			continue
		}
		matched := false
		for _, set := range sets {
			all := true
			for _, r := range g.Rules {
				if !set[r] {
					all = false
					break
				}
			}
			if all {
				matched = true
				break
			}
		}
		if !matched {
			mismatched = append(mismatched, g.Name)
		}
	}
	_ = loadedGroupCount
	if len(missingGroups) > 0 || len(mismatched) > 0 {
		return false, false, fmt.Sprintf("规则组可见性判败：版本规则组未在实例规则状态面如实可见（缺失组 %v；组内规则名缺失 %v）——8.2 vmalert 变体终判（FT-1 修复）", missingGroups, mismatched)
	}
	return true, false, fmt.Sprintf("规则组可见性通过：版本规则组 %d 个全部可见（任一同名组实例含全部期望规则名；实例载组实例 %d 个，同名组多实例=vmalert 跨文件合法形态）", len(expected), loadedGroupCount)
}

// parseRuleGroups vmalert 规则文件内容 → 终判期望组集（组名+组内 alert/record 规则名）。
// 与 configgen.parseVMAlertRuleDoc（绑定校验全量解析：labels/annotations/expr 模板校验）
// 分工不同：终判期望集派生只需组名+规则名，deploy 包内最小解析（跨包导出会把绑定校验
// 语义卷进终判路径）。解析失败=err，调用方按证据不可得挂起（本侧工具不确定不判败不冒充）。
func parseRuleGroups(content string) ([]RuleGroupSpec, error) {
	var doc struct {
		Groups []struct {
			Name  string `yaml:"name"`
			Rules []struct {
				Alert  string `yaml:"alert"`
				Record string `yaml:"record"`
			} `yaml:"rules"`
		} `yaml:"groups"`
	}
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, fmt.Errorf("规则内容 YAML 解析失败: %w", err)
	}
	if len(doc.Groups) == 0 {
		return nil, fmt.Errorf("顶层 groups 须为非空列表（vmalert 规则文件结构；解析为空=期望集不可得）")
	}
	out := make([]RuleGroupSpec, 0, len(doc.Groups))
	for gi, g := range doc.Groups {
		if strings.TrimSpace(g.Name) == "" {
			return nil, fmt.Errorf("第 %d 组缺少 name（vmalert 规则组必填）", gi+1)
		}
		spec := RuleGroupSpec{Name: g.Name}
		for ri, r := range g.Rules {
			switch {
			case r.Alert != "":
				spec.Rules = append(spec.Rules, r.Alert)
			case r.Record != "":
				spec.Rules = append(spec.Rules, r.Record)
			default:
				return nil, fmt.Errorf("规则组 %s 第 %d 条规则缺少 alert/record 名（期望集不可得）", g.Name, ri+1)
			}
		}
		if len(spec.Rules) == 0 {
			return nil, fmt.Errorf("规则组 %s 无有效规则名（期望集不可得）", g.Name)
		}
		out = append(out, spec)
	}
	return out, nil
}

// vmalertRulesEndpoint vmalert 变体终判的实例规则状态面端点派生（endpoints 线同款优先级：
// 指向覆盖 repo.OverrideForInstance 唯一入口优先；无覆盖=主机 mgmt_ip+实例/注册表探活口；
// 派生失败=err，调用方按证据不可得挂起——端点不可得≠判败，不冒充不涂绿）。
func (e *Engine) vmalertRulesEndpoint(sl *model.DispatchSlice) (string, string, error) {
	if sl.InstanceID == nil {
		return "", "", fmt.Errorf("分片无实例载体——规则状态面端点无从派生")
	}
	inst, err := e.db.GetInstanceByID(*sl.InstanceID)
	if err != nil || inst == nil {
		return "", "", fmt.Errorf("目标实例不可读（instance %d）: %v", *sl.InstanceID, err)
	}
	p, err := e.db.OverrideForInstance(inst.HostID, inst.ID, inst.ComponentKey)
	if err != nil {
		return "", "", fmt.Errorf("指向覆盖查询失败: %w", err)
	}
	if p != nil && strings.TrimSpace(p.Endpoint) != "" {
		return "http://" + strings.TrimSpace(p.Endpoint), "overridden", nil
	}
	host, err := e.db.GetHost(inst.HostID)
	if err != nil || host == nil {
		return "", "", fmt.Errorf("实例主机档案不可读（host %d）: %v", inst.HostID, err)
	}
	port := 0
	if inst.HealthProbe.Port != "" {
		if v, perr := strconv.Atoi(strings.TrimSpace(inst.HealthProbe.Port)); perr == nil && v > 0 {
			port = v
		}
	}
	if port == 0 {
		if comp, cerr := e.db.GetComponentByID(inst.ComponentID); cerr == nil && comp != nil {
			if v, perr := strconv.Atoi(strings.TrimSpace(comp.HealthProbe.Port)); perr == nil && v > 0 {
				port = v
			}
			if port == 0 {
				for _, pe := range comp.Ports {
					if pe.Port > 0 {
						port = pe.Port
						break
					}
				}
			}
		}
	}
	if port == 0 || strings.TrimSpace(host.MgmtIP) == "" {
		return "", "", fmt.Errorf("规则状态面端口/主机地址不可派生（实例探活口与注册表均无可用端口，或主机 mgmt_ip 空）")
	}
	return fmt.Sprintf("http://%s:%d", host.MgmtIP, port), "derived", nil
}

// verifyRuleGroupVisibility vmalert 变体规则组可见性检查编排（FT-1 修复）。
// 期望集=版本内容解析（parseRuleGroups）；端点=vmalertRulesEndpoint；执行=证据源可选能力
// （RuleVisibilitySource）——证据源不支持=如实挂起，禁静默跳过（跳过即假绿口子）。
func (e *Engine) verifyRuleGroupVisibility(ctx context.Context, src EvidenceSource, plan *model.DispatchTargetPlan, sl *model.DispatchSlice) verdict {
	ver, err := e.db.GetConfigVersion(plan.ConfigVersionID)
	if err != nil || ver == nil {
		return verdict{suspended: true, detail: mustJSON(map[string]any{
			"detail": "版本不可读——规则组期望集不可得，如实挂起（缺证据不是判败）"})}
	}
	groups, err := parseRuleGroups(ver.Content)
	if err != nil {
		return verdict{suspended: true, detail: mustJSON(map[string]any{
			"detail": "版本规则内容解析失败（挂起——缺证据不是判败）: " + err.Error()})}
	}
	endpoint, esrc, err := e.vmalertRulesEndpoint(sl)
	if err != nil {
		return verdict{suspended: true, detail: mustJSON(map[string]any{
			"detail": "规则状态面端点不可得（挂起）: " + err.Error()})}
	}
	rvs, hasCap := src.(RuleVisibilitySource)
	if !hasCap {
		return verdict{suspended: true, detail: mustJSON(map[string]any{
			"detail": "终判证据源不支持规则组可见性检查（未实现 RuleVisibilitySource）——如实挂起（FT-1 修复：禁无证据放行）"})}
	}
	ok, susp, d := rvs.RuleGroupsVisible(ctx, endpoint, groups)
	switch {
	case susp:
		return verdict{suspended: true, detail: mustJSON(map[string]any{
			"detail": d, "endpoint": endpoint, "endpoint_source": esrc})}
	case !ok:
		return verdict{err: fmt.Errorf("规则组可见性未过: %s", d), detail: mustJSON(map[string]any{
			"detail": d, "endpoint": endpoint, "endpoint_source": esrc})}
	}
	return verdict{pass: true, detail: mustJSON(map[string]any{
		"detail": d, "endpoint": endpoint, "endpoint_source": esrc})}
}

// verifySlice 三步终判编排（步一=effect 结果已在 dispatch_exec；此处步二→步三，窗口按周期档）。
// WP-07 对齐：q.Since=生效动作完成时刻（runDispatchSlice 生效成功即记——D3 窗下界）；
// reload（vmalert）变体终判=规则组可见性（8.2 配套 5 步二替代口径，步三不适用）；
// 非 reload 变体先过 D4 输入退化闸（空清单=证据不可得→挂起）。
func (e *Engine) verifySlice(ctx context.Context, plan *model.DispatchTargetPlan, sl *model.DispatchSlice, o *model.DeployOrder, in verifyInput) verdict {
	src := e.evidence
	if src == nil {
		// 兜底创建只发生在绕过 NewEngine 直构 Engine 的路径（部分单测）；基址按配置
		// 现值取（R-19b/FT-4：禁写死，多机形态经 cfg 覆盖），空值由 newVMEvidence 归一缺省。
		src = newVMEvidence(e.cfg.VerifyVMBaseURL)
	}
	window := observationWindow(in.PollSecs, in.ModulePollSecs)
	since := in.Since
	if since.IsZero() {
		since = time.Now()
	}
	q := ScrapeQuery{
		DeviceIDs:        in.DeviceIDs,
		ModuleNames:      in.ModuleNames,
		InstanceID:       sl.InstanceID,
		WindowSec:        window,
		ExpectedDelta:    in.ExpectedDelta,
		Since:            since,
		PollSecs:         in.PollSecs,
		PushMode:         in.Engine == model.GenEngineCategraf || in.Engine == model.GenEngineTelegraf,
		RemovedDeviceIDs: in.RemovedDeviceIDs, // ：删除设备面透传（步二单列判定）
		ExemptDeviceIDs:  in.ExemptDeviceIDs,  // /B.10：设计下线豁免集透传（步二/步三）
		ComponentJobs:    in.ComponentJobs,    // 组件 job 面透传（vmagent 组件型配置终判）
		ModuleCycles:     in.ModuleCycles,     // 608 口径：模块自身周期透传（步三零样本裁决定窗）
	}
	// reload（vmalert）变体：8.2 配套 5——步二换为规则组在 vmalert 状态面可见（FT-1 检查即
	// 步二替代口径），步三数据级不适用（规则阈值/表达式语义错误平台验不出——8.4 高危 diff
	// 人工兜底）。本变体 artifact 无 devices/modules，抓取级/数据级查询无证据面——原「在场
	// 空判」退化随 WP-07 销账（旧自注），本变体不再执行步二/步三空判。
	if plan.Effect.EffectMode == model.EffectReload && plan.ComponentKey == "vmalert" {
		gv := e.verifyRuleGroupVisibility(ctx, src, plan, sl)
		if gv.pass {
			log.Printf("[dispatch] 订单 %d 分片主机 %d 终判全过（reload 变体：步一生效+规则组可见性——8.2 配套 5；步三不适用）", o.ID, sl.HostID)
			return verdict{pass: true, detail: mustJSON(map[string]any{
				"pass": true, "variant": "reload", "window_sec": window,
				"detail": "终判全过（reload 变体）：步一生效成功+规则组可见性通过（8.2 配套 5 步二替代口径）；步三数据级不适用（规则语义错误平台验不出——8.4 高危 diff 人工兜底）",
			})}
		}
		if gv.suspended {
			return verdict{suspended: true, detail: mustJSON(map[string]any{
				"step": "rules_visibility", "suspended": true, "detail": gv.detail,
				"note": "已落地未验活（版本 verifying 持续；不推进 active、不涂绿——8.2 第 8 条）"})}
		}
		return verdict{err: gv.err, detail: mustJSON(map[string]any{
			"step": "rules_visibility", "detail": gv.detail})}
	}
	//  输入闸（非 reload 变体）——派生退化与合法空面分流（工单回退纪律）：
	//   - 派生失败（VerdictScope 空 + 受影响清单空：版本不可读/ValidationResult 缺失/不可解析/
	//     artifact 缺设备或 module 清单）→ D4 如实挂起（文案不变；禁空清单放行）。
	//   - 直构调用（VerdictScope 空 + 清单非空——单测/注入形态）→ 视同 fallback-full 全量面直跑
	//     （维持既有单测直构形态；口径标缺省不拼——直构无派生语境，无审计口径可标）。
	//   - incremental/fallback-full 口径：面空=合法形态（纯删除/纯 poll 变化/模块集全等增量），
	//     空面注记跳过，不再触发 D4——与派生失败严格区分（工单 2）。
	if in.VerdictScope == "" && ((len(in.DeviceIDs) == 0 && len(in.RemovedDeviceIDs) == 0) || len(in.ModuleNames) == 0) {
		return verdict{suspended: true, detail: mustJSON(map[string]any{
			"step": "input", "suspended": true,
			"detail": fmt.Sprintf("终判输入派生失败：artifact 缺设备/module 清单（DeviceIDs=%d/ModuleNames=%d）——证据不可得，如实挂起（WP-07 D4；禁空清单放行）",
				len(in.DeviceIDs), len(in.ModuleNames)),
			"note": "已落地未验活（版本 verifying 持续；不推进 active、不涂绿——8.2 第 8 条）",
		})}
	}
	//  等价变更（增量空集）：设备面（增量面+删除面）与模块面全空=两侧设备与模块全等
	//（device_id+poll_sec 与模块名两侧全等——无新增/无删除/无 poll 变化/无模块集变化）——
	// 步二/步三无判定面，通过带「增量为空、等价变更」明示（工单 2：与派生失败严格区分；
	// 步一生效已成功——调用侧闸；派生失败走 D4 挂起，等价变更走明示通过）。
	if in.VerdictScope == verifyScopeIncremental && len(in.DeviceIDs) == 0 && len(in.RemovedDeviceIDs) == 0 && len(in.ModuleNames) == 0 {
		return verdict{pass: true, detail: mustJSON(map[string]any{
			"pass": true, "verdict_scope": in.VerdictScope, "scope_note": in.ScopeNote, "window_sec": window,
			"detail": "终判通过（增量为空、等价变更）：两侧设备与模块集全等（device_id+poll_sec 与模块名全等）——步二/步三无判定面（增量为空、无证据面可查；与派生失败严格区分——派生失败走 D4 挂起，等价变更走明示通过）；步一生效已成功（调用侧闸）" + scopeTagOf(in),
		})}
	}
	// 步二（抓取级）——设备面或组件 job 面非空才跑（增量面 DeviceIDs、删除面
	// RemovedDeviceIDs、组件面 ComponentJobs 任一非空）；全空（纯模块面增量）时
	// 注记跳过——无设备级判定对象≠派生退化（与 D4 严格区分）。
	var ok2, susp2 bool
	d2 := ""
	if len(q.DeviceIDs) == 0 && len(q.RemovedDeviceIDs) == 0 && len(q.ComponentJobs) == 0 {
		d2 = "步二跳过（设备面空——无新增/无 poll_sec 变化/无删除设备，无抓取级判定对象；模块面变更由步三承担）"
	} else {
		ok2, susp2, d2 = src.Step2(ctx, q)
		if susp2 && q.PushMode && strings.Contains(d2, pushFormDeferralMarker) && len(q.ModuleNames) > 0 {
			// push 形态递延（激活回写链补齐 2026-12-05）：步二 push 分支的挂起是
			// 「判据形态不适用、活性由步三承担」的递延（其 detail 原文口径），不是
			// 证据缺席——旧聚合在步二即返回挂起、步三永不执行，telegraf/categraf
			// 版本永挂 verifying（v283 实锤：步三业务样本实为 fresh）。步三有判定
			// 面时递延至步三裁决：步三过=全过、步三挂起/判败=从步三。步三无面
			// （ModuleNames 空）时维持步二挂起（无任何数据面可裁，不放宽）。
			d2 += "（步二递延：push 形态不适用已注记，采集活性递延步三业务样本对账裁决）"
			ok2, susp2 = true, false
		}
		if susp2 {
			return verdict{suspended: true, detail: mustJSON(map[string]any{
				"step": "two", "suspended": true, "detail": d2, "window_sec": window,
				"verdict_scope": in.VerdictScope, "scope_note": in.ScopeNote,
				"note": "已落地未验活（版本 verifying 持续；不推进 active、不涂绿——8.2 第 8 条）",
			})}
		}
		if !ok2 {
			return verdict{err: fmt.Errorf("步二抓取级未过: %s", d2), detail: mustJSON(map[string]any{
				"step": "two", "detail": d2, "verdict_scope": in.VerdictScope, "scope_note": in.ScopeNote})}
		}
	}
	// 步三（数据级——采集侧终判）——模块面非空才跑；空面注记跳过（纯删除增量删除侧模块不入
	// 到达面/纯 poll 变化无模块变更，均非派生退化——与 D4 严格区分）。
	var ok3, susp3 bool
	d3 := ""
	if len(q.ModuleNames) == 0 {
		d3 = "步三跳过（模块面空——无新增模块且无新增设备涉及模块，删除侧模块不入到达面；数据级无到达对象可判，非派生退化；设备面变更由步二承担）"
	} else {
		ok3, susp3, d3 = src.Step3(ctx, q)
		if susp3 {
			return verdict{suspended: true, detail: mustJSON(map[string]any{
				"step": "three", "suspended": true, "detail": d3, "window_sec": window,
				"verdict_scope": in.VerdictScope, "scope_note": in.ScopeNote,
				"note": "已落地未验活（版本 verifying 持续；不推进 active、不涂绿——8.2 第 8 条）",
			})}
		}
		if !ok3 {
			return verdict{err: fmt.Errorf("步三数据级判败: %s", d3), detail: mustJSON(map[string]any{
				"step": "three", "detail": d3, "verdict_scope": in.VerdictScope, "scope_note": in.ScopeNote})}
		}
	}
	// 终判全过（ 口径标拼入 detail 文案尾——incremental/fallback-full + 设备数，事后审计面）
	log.Printf("[dispatch] 订单 %d 分片主机 %d 终判全过（步一进程级+步二抓取级+步三数据级，窗口 %ds，口径标=%s）", o.ID, sl.HostID, window, scopeTagOf(in))
	return verdict{pass: true, detail: mustJSON(map[string]any{
		"pass": true, "detail": d2 + "；" + d3 + scopeTagOf(in), "window_sec": window,
		"verdict_scope": in.VerdictScope, "scope_note": in.ScopeNote,
		"note": "三步终判全过（WP-07 口径：up 值感知+合成系排除+生效时刻窗下界+期望对账；active 推进随整单收口）",
	})}
}

// observationWindow 观察窗（秒）：max(受影响设备采集周期 ∪ 受影响模块轮询周期) ×2；
// 周期信息缺失兜底 180s（8.2 配套 2）。（B.1）：模块周期并入折算——旧口径只按设备
// poll_sec 折算（301s 窗 vs health 档 300s 周期：每模块仅约 1 个样本机会、任一轮 NaN 即
// 判败，订单 229 活证）；模块周期经派生侧 configgen.ModuleIntervalFor 折算入
// ModulePollSecs（health 300s/neighbor 600s 与设备档位无关，设备 poll_sec 覆盖不到）。
func observationWindow(pollSecs []int, modulePollSecs []int) int {
	maxPoll := 0
	for _, p := range pollSecs {
		if p > maxPoll {
			maxPoll = p
		}
	}
	for _, p := range modulePollSecs {
		if p > maxPoll {
			maxPoll = p
		}
	}
	if maxPoll <= 0 {
		return 180
	}
	return maxPoll * 2
}

// dispatchVerifyInput 从版本产物派生终判输入（：受影响清单改增量派生——工单 1）。
//
// 派生矩阵（回退纪律，工单 2）：
//
//	① 新版本侧（受影响清单的载体）不可读/ValidationResult 缺失/不可解析/artifact 缺设备
//	   或 module 清单 → scope 空（派生失败）→ verifySlice D4 如实挂起。新版本侧缺失无
//	   「全量清单」可回退——全量清单本身就是新版本产物元数据，回退无源，D4 是唯一诚实出口。
//	② active 侧不可用（无 active=首下发/active 指针不可读/active 版本记录不可读/元数据
//	   不可解析/缺设备或 module 清单）→ 回退现行全量清单口径（fallback-full）——不许收敛，
//	   清单口径与修复前逐字一致（新版本 artifact 全量集，删除面恒空）。
//	③ 两侧元数据全可读 → 增量派生（incremental）：
//	   设备面：新增（active 无新版本有）＋ poll_sec 变化（两侧同在但 poll_sec 不同）入增量面
//	   （步二 up=1 硬判据不变）；删除（active 有新版本无）入删除面（步二单列期望 miss）。
//	   模块面：对称差的「新增侧」（新版本有 active 无）＋新增设备涉及模块入到达面；删除侧
//	   模块不入到达面（到达判据「零产出判败」对删除倒挂——删除生效=样本停止=零产出，入面
//	   必假败；裁决与理由见 内部台账）。
//	   删除设备周期档并入 PollSecs（等待其一个完整周期静默——8.2 对称语义）。
func (e *Engine) dispatchVerifyInput(plan *model.DispatchTargetPlan) verifyInput {
	in := verifyInput{ExpectedDelta: string(plan.ExpectedSampleDelta)}
	// ① 新版本侧：不可读/不可解析 → scope 空（派生失败 → D4，与修复前逐字一致）
	ver, err := e.db.GetConfigVersion(plan.ConfigVersionID)
	if err != nil || ver == nil {
		return in
	}
	var vr struct {
		Engine   string `json:"engine"`
		Artifact struct {
			Engine  string `json:"engine"`
			Modules []struct {
				Name string `json:"name"`
			} `json:"modules"`
			Devices []struct {
				DeviceID int64    `json:"device_id"`
				PollSec  int      `json:"poll_sec"`
				Modules  []string `json:"modules"`
			} `json:"devices"`
			// FullScope 全量口径（configgen artifact 承载）：本次生成覆盖该 exporter
			// 名下全部在册设备。删除面派生只认全量版——子集版里 active 有、新版本无
			// 的设备只是不在本次覆盖范围，不是不再采集（见下删除面派生处）。
			FullScope bool `json:"full_scope"`
			// ComponentJobs vmagent 组件型配置的组件输出 job 集（"job:port"——
			// 无设备面形态的终判证据面，激活回写链补齐 2026-12-05）。
			ComponentJobs []string `json:"component_jobs"`
		} `json:"artifact"`
	}
	if len(ver.ValidationResult) != 0 && json.Unmarshal(ver.ValidationResult, &vr) == nil {
		in.Engine = vr.Engine
		if in.Engine == "" {
			in.Engine = vr.Artifact.Engine
		}
		for _, m := range vr.Artifact.Modules {
			in.ModuleNames = append(in.ModuleNames, m.Name)
		}
		for _, d := range vr.Artifact.Devices {
			in.DeviceIDs = append(in.DeviceIDs, d.DeviceID)
			in.PollSecs = append(in.PollSecs, d.PollSec)
		}
	}
	// F-D1 内容派生：artifact 设备/module 清单为空且引擎为 vmagent 时，改从配置
	// 内容本身派生（parseVMAgentContentDevices：scrape job 的 device_id/module
	// 标签）。派生成功则合成 vr.Artifact 清单并重填终判输入，下游（D4 闸/
	// devModules/增量/全量）一律按合成清单走；派生失败维持既有 D4 口径。
	// 引擎判定：artifact 引擎为空时退到计划 ComponentKey（收编/imported 来源的
	// validation_result 常无 engine 字段）。
	derivedNote := ""
	if (len(in.DeviceIDs) == 0 || len(in.ModuleNames) == 0) &&
		(in.Engine == model.GenEngineVMAgent || in.Engine == "" && plan.ComponentKey == "vmagent") {
		if devs, mods, ok := parseVMAgentContentDevices(ver.Content); ok {
			vr.Artifact.Modules = vr.Artifact.Modules[:0]
			for _, m := range mods {
				vr.Artifact.Modules = append(vr.Artifact.Modules, struct {
					Name string `json:"name"`
				}{Name: m})
			}
			vr.Artifact.Devices = vr.Artifact.Devices[:0]
			for _, d := range devs {
				vr.Artifact.Devices = append(vr.Artifact.Devices, struct {
					DeviceID int64    `json:"device_id"`
					PollSec  int      `json:"poll_sec"`
					Modules  []string `json:"modules"`
				}{DeviceID: d.DeviceID, PollSec: d.PollSec, Modules: d.Modules})
			}
			in.ModuleNames, in.DeviceIDs, in.PollSecs = nil, nil, nil
			for _, m := range vr.Artifact.Modules {
				in.ModuleNames = append(in.ModuleNames, m.Name)
			}
			for _, d := range vr.Artifact.Devices {
				in.DeviceIDs = append(in.DeviceIDs, d.DeviceID)
				in.PollSecs = append(in.PollSecs, d.PollSec)
			}
			if in.Engine == "" {
				in.Engine = model.GenEngineVMAgent
			}
			derivedNote = "（内容派生 F-D1：artifact 无设备/module 清单，按配置内容 device_id/module 标签合成）"
		}
	}
	// 新版本侧清单完整性闸（D4 语义不变）：设备或模块清单任一缺失=artifact 不完整=派生
	// 失败（scope 空 → D4）——与修复前「清单任一为空即挂起」逐字同档。
	if len(in.DeviceIDs) == 0 || len(in.ModuleNames) == 0 {
		// 组件 job 面分流（激活回写链补齐 2026-12-05）：vmagent 组件型配置（抓同
		// 主机组件输出、无设备面）artifact 恒无 devices/modules，但 component_jobs
		// 承载其证据面——旧派生一律按 D4 挂起、版本永挂 verifying（v279/280/282
		// 实锤）。有 component_jobs 时改走 job 级终判口径（scope=component-jobs），
		// 不再派生失败；无此面仍按 D4 原样返回。
		if vr.Artifact.Engine == model.GenEngineVMAgent {
			for _, cj := range vr.Artifact.ComponentJobs {
				name, _, _ := strings.Cut(cj, ":")
				if name != "" {
					in.ComponentJobs = append(in.ComponentJobs, name)
				}
			}
			if len(in.ComponentJobs) > 0 {
				in.VerdictScope = verifyScopeComponentJobs
				in.ScopeNote = fmt.Sprintf("component-jobs——vmagent 组件型配置无设备/module 面，终判按 artifact.component_jobs 的 job 级活性证据裁决（jobs=%v）", in.ComponentJobs)
				return in
			}
		}
		return in
	}
	//  派生补强索引：新版本 artifact 的设备→模块映射（B.1 模块周期折算的设备侧入参）。
	devModules := map[int64][]string{}
	for _, d := range vr.Artifact.Devices {
		devModules[d.DeviceID] = d.Modules
	}
	// ② active 侧（diff 基准）不可用 → fallback-full（工单回退纪律：不许收敛）
	activeID, aerr := e.db.GetActiveVersionID(plan.TargetID)
	if aerr != nil || activeID == 0 || plan.TargetID <= 0 {
		in.VerdictScope = verifyScopeFallbackFull
		in.ScopeNote = fmt.Sprintf("fallback-full——active 侧不可用（无 active=首下发/active 指针不可读；active_id=%d err=%v），回退全量清单口径不许收敛（设备 %d 台、模块 %d 个）",
			activeID, aerr, len(in.DeviceIDs), len(in.ModuleNames)) + derivedNote
		e.attachVerdictDeviceFacts(&in, devModules)
		return in
	}
	activeVer, aerr := e.db.GetConfigVersion(activeID)
	if aerr != nil || activeVer == nil {
		in.VerdictScope = verifyScopeFallbackFull
		in.ScopeNote = fmt.Sprintf("fallback-full——active 版本 %d 记录不可读（%v），回退全量清单口径不许收敛（设备 %d 台、模块 %d 个）",
			activeID, aerr, len(in.DeviceIDs), len(in.ModuleNames)) + derivedNote
		e.attachVerdictDeviceFacts(&in, devModules)
		return in
	}
	// active 侧元数据（diff 基准）：设备集 device_id→poll_sec + 模块名集。不可解析/缺清单 →
	// fallback-full（工单回退纪律：任一侧不可用不许收敛——active 侧缺失有全量清单可回退）。
	var avr struct {
		Artifact struct {
			Modules []struct {
				Name string `json:"name"`
			} `json:"modules"`
			Devices []struct {
				DeviceID int64 `json:"device_id"`
				PollSec  int   `json:"poll_sec"`
			} `json:"devices"`
		} `json:"artifact"`
	}
	if len(activeVer.ValidationResult) == 0 || json.Unmarshal(activeVer.ValidationResult, &avr) != nil ||
		len(avr.Artifact.Devices) == 0 || len(avr.Artifact.Modules) == 0 {
		in.VerdictScope = verifyScopeFallbackFull
		in.ScopeNote = fmt.Sprintf("fallback-full——active 版本 %d 元数据不可解析/缺设备或模块清单，回退全量清单口径不许收敛（设备 %d 台、模块 %d 个）",
			activeID, len(in.DeviceIDs), len(in.ModuleNames)) + derivedNote
		e.attachVerdictDeviceFacts(&in, devModules)
		return in
	}
	// ③ 增量派生（两侧元数据全可读——incremental 口径）：
	//    设备面：新增（active 无新版本有）+ poll_sec 变化 → 增量面（步二 up=1 硬判据不变）；
	//            删除（active 有新版本无）→ 删除面（步二单列期望 miss——工单删除设备口径），
	//            仅新版本全量（artifact full_scope）时派生；子集版无删除面（见下）。
	//    模块面：对称差「新增侧」+ 新增设备涉及模块 → 到达面（步三零产出判败对删除倒挂，
	//            删除侧模块不入到达面——裁决见 内部台账）。
	//    周期档：增量面设备 + 删除面设备（删除面等其一个完整周期静默——8.2 对称语义）。
	actDevices := map[int64]int{}
	for _, d := range avr.Artifact.Devices {
		actDevices[d.DeviceID] = d.PollSec
	}
	actModules := map[string]bool{}
	for _, m := range avr.Artifact.Modules {
		actModules[m.Name] = true
	}
	// 新版本侧设备索引（删除面派生依据：active 有、新版本无 → 删除面）。
	newDevSet := map[int64]bool{}
	for _, d := range vr.Artifact.Devices {
		newDevSet[d.DeviceID] = true
	}
	// 设备面派生：逐台比对 poll_sec。新增=active 无；poll 变化=两侧同在但 poll_sec 不同。
	in.DeviceIDs = nil
	in.PollSecs = nil
	addedN, changedN := 0, 0
	for _, d := range vr.Artifact.Devices {
		actPoll, inAct := actDevices[d.DeviceID]
		if !inAct {
			in.DeviceIDs = append(in.DeviceIDs, d.DeviceID)
			in.PollSecs = append(in.PollSecs, d.PollSec)
			addedN++
			continue
		}
		if actPoll != d.PollSec {
			in.DeviceIDs = append(in.DeviceIDs, d.DeviceID)
			in.PollSecs = append(in.PollSecs, d.PollSec)
			changedN++
			// poll 变化设备按工单不进模块面（ModuleNames=对称差新增侧+新增设备涉及模块）。
		}
	}
	// 删除面派生：仅全量口径版本才有删除语义。子集生成（新版本只覆盖部分设备）
	// 时 active 有、新版本无的设备只是不在本次覆盖范围——落盘合并会保留其定
	// 义与抓取链，数据照常在流；把它算进删除面会误判（订单 582 实锤：v274 只
	// 覆盖设备 15，设备 12 被算删除、但其 up=1 照常在采，步二删除面判败）。
	// 全量版（向导整组再生）才按 active−新版本派生删除面。旧版本无 full_scope
	// 字段时按 false（子集口径）——安全侧：删不掉比误删好，真正删除走全量再生。
	in.RemovedDeviceIDs = nil
	removedN := 0
	if vr.Artifact.FullScope {
		for id, poll := range actDevices {
			if !newDevSet[id] {
				in.RemovedDeviceIDs = append(in.RemovedDeviceIDs, id)
				in.PollSecs = append(in.PollSecs, poll)
				removedN++
			}
		}
	}
	// 模块面派生：对称差「新增侧」（新版本有、active 无）+ 新增设备涉及模块。
	in.ModuleNames = nil
	seenModule := map[string]bool{}
	addedModuleN, devModuleN := 0, 0
	for _, m := range vr.Artifact.Modules {
		if !actModules[m.Name] && !seenModule[m.Name] {
			in.ModuleNames = append(in.ModuleNames, m.Name)
			seenModule[m.Name] = true
			addedModuleN++
		}
	}
	for _, d := range vr.Artifact.Devices {
		if _, inAct := actDevices[d.DeviceID]; !inAct {
			for _, mn := range d.Modules {
				if !seenModule[mn] {
					in.ModuleNames = append(in.ModuleNames, mn)
					devModuleN++
				}
				seenModule[mn] = true
			}
		}
	}
	// 口径标文案（派生侧固化，终判 detail 逐字拼入； 工单 3——派生方式+设备数）。
	in.VerdictScope = verifyScopeIncremental
	in.ScopeNote = fmt.Sprintf("incremental——基准=active 版本 %d：新增 %d/poll_sec 变化 %d/删除 %d（受影响设备面 %d 台=新增面 %d+删除面 %d；模块面 %d 个=新增模块 %d+新增设备涉及模块 %d）",
		activeID, addedN, changedN, removedN, len(in.DeviceIDs)+len(in.RemovedDeviceIDs), len(in.DeviceIDs), len(in.RemovedDeviceIDs), len(in.ModuleNames), addedModuleN, devModuleN) + derivedNote
	e.attachVerdictDeviceFacts(&in, devModules)
	return in
}

// attachVerdictDeviceFacts  派生补强（终判输入组装的收尾步，fallback-full 与
// incremental 两口径共用）：
//   - B.1 模块周期集：逐受影响设备（增量面+删除面），以其在新版本 artifact 中的模块
//     ∩ 受影响模块集，按设备采集档位经 configgen.ModuleIntervalFor 折算轮询周期——
//     步三观察窗据此按最慢模块 ≥2 周期折算（health 300s/neighbor 600s 不在设备
//     poll_sec 内，旧口径窗与之相位冲突，订单 229 活证）。
//   - B.10 豁免集：设备档案 offline_by_design 登记者入 ExemptDeviceIDs——豁免以登记为
//     唯一依据；档案不可读/设备不存在按未登记处理（豁免不凭空产生、周期不臆造折算）。
func (e *Engine) attachVerdictDeviceFacts(in *verifyInput, devModules map[int64][]string) {
	modSet := map[string]bool{}
	for _, m := range in.ModuleNames {
		modSet[m] = true
	}
	seen := map[int64]bool{}
	ids := append(append([]int64{}, in.DeviceIDs...), in.RemovedDeviceIDs...)
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		dev, err := e.db.GetDeviceByID(id)
		if err != nil || dev == nil {
			continue
		}
		if dev.OfflineByDesign {
			in.ExemptDeviceIDs = append(in.ExemptDeviceIDs, id)
		}
		for _, mn := range devModules[id] {
			if !modSet[mn] {
				continue
			}
			if iv := configgen.ModuleIntervalFor(mn, dev.CollectTier); iv > 0 {
				in.ModulePollSecs = append(in.ModulePollSecs, iv)
			}
		}
		// 608 口径：逐模块自身周期（与 artifact 设备模块清单无关——注册表
		// ModuleIntervalFor 按模块名×设备档位折算；health 档恒 300s、
		// neighbor 600s）。artifact 设备清单偏窄（如 608：active v273 只
		// 载设备 15，设备 12 的 entity_health 不在清单内）时仍能折算出
		// 300s——步三据此定观察窗，不再拿 121s 短窗判 300s 模块零产出。
		if in.ModuleCycles == nil {
			in.ModuleCycles = map[string]int{}
		}
		for mn := range modSet {
			if iv := configgen.ModuleIntervalFor(mn, dev.CollectTier); iv > 0 && iv > in.ModuleCycles[mn] {
				in.ModuleCycles[mn] = iv
			}
		}
	}
}
