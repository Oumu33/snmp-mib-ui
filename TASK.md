# TASK — 2026-11-01 晚：生产门第二批返工（修复优先）+ 收尾基线

> 依据：2026-11-01 07:2x 四席生产门复审（全文在 Hana 侧 reviews/mibui-fusion/prod-gate-20261101-{pm,snmp,dev,deploy}.md，项目内 /tmp/prod-gate/ 同名文件）一致裁决**不可上生产**；2026-11-01 08:40 流水线全量校验结论见 §0（本任务书的起点快照，不许用旧“校验通过”说法盖过）。
> 执行通道硬规矩：GLM 任务一律走 ZCode 桌面版 GUI 提交（Ubuntu 本地 Xvfb :99，scrot 截图 + xdotool 操作，composer 内 Ctrl+Enter 发送，模型 GLM-5.3-Flash、Full access）。CLI/tmux 通道计费认不到晚间额度，禁止用 CLI 或 tmux 复跑 GLM；账单从桌面日志 ~/.zcode/v2/logs/<日期>.log 的 billing/balance 响应核。
> 工作区：/root/zcode-run/projects/mibui-fusion（Ubuntu evan-VVP，经 ~/.ssh/ubuntu_ssh.sh root 登录）。不 push GitHub；不动 /root/me4-fc；不动 真机 multipath；不拉取/构建 SPEC 清单外 Docker 镜像；不购买、不充值、不改智谱账号设置。
> 额度口径：Ubuntu 账号 ubpxif29 周末票 ZCODE WEEKEND BUILD（GLM-5.3-Flash，总量 500,000,000，2026-11-02 09:00 到期）；2026-11-01 08:40 流水线核账快照：已用 393,596,690，剩余 106,403,310（落账滞后，仅作参考，开跑时以账单面为准，不以本文数字为准）。Flash 日票 5,000,000 已用尽，GLM-5.3 日票 3,000,000 未动（非本任务模型）。
> 总口径（用户 2026-10-31 09:23 澄清，优先于一切旧口径）：这里的部署 = 用平台把组件部署到 真机 并验证组件是否正常，不是把平台部署到 Rocky。平台本身的开发、文档、代码修补只在生产门返工范围内解冻；其余冻结项（WP-02 整包验收、WP-10 执行面、WP-04 的 B6/B7/B17 之外的新功能、categraf v3 下发活口）仍冻结，等用户另行发话。

## §0 开工对账（先读，不许跳过；2026-11-01 08:40 校验结论全文照录）

- 起点：HEAD 0d1d128（backups 演练闭环）；工作树仅 M TASK.md（2026-11-01 00:10 状态快照，已过期，见下）与 ?? agent/bin/（归属待基线线判定）；在跑任务仅 fix-backups 一线（tasks-index status NULL，updated_at 08:39:39，新鲜非停滞），其余 2026-11-01 白天线均已 completed。
- 代码层（本轮对 HEAD 提交快照 git archive 隔离复核，钉版工具链 GOTOOLCHAIN=local GOPROXY=off、go1.26.0）：go build ./... exit 0、go vet ./... exit 0、go test ./internal/... exit 0（api/repo/seed/service/backupsvc/configgen/deploy 29.7s/dispatch/healthsynth/hostinfo/mibsvc 等全 ok）。
- 隔离冷启动（本轮 HEAD 快照，端口 18299/18300，全新库/新密钥，demo:false）：schema 12、种子校验和 5107ed78、冷启动日志“占位接口登记：10 条”；隔离库 components=17、component_versions=15、placeholder_apis=10。**交付真库 backend/data/platform.db 实测仍为 components=17、component_versions=15，但 placeholder_apis=13**——与代码注册表 10 条不一致，属交付库占位表未随备份线同步（见 R3 子项，不得视而不见）。
- 逐项结论（通过 = 本轮实测证据在案；不通过一律降级为未完成，不许称完工）：
  - fix-seedchain（返工书 1）：**通过（代码与交付数据层）**。真库 components 17（含 pyroscope）、component_versions 15（每锁版组件恰 1 条，redfish/topology 空集有登记原因）、seed_meta 5107ed78；报告 内部台账、证据 内部台账 在案；联测 internal/seed 全绿。生产门 P0-1（版本选择为空）**数据层已清零**，但注册表口径仍有一处未冻结（见 R6）：种子自述注册表为 17 件（15 实物 + VM 本体 + pyroscope 扩展），tempo 仅为 design_extension_entries 设计注记、**不在 components 表**；TASK 旧口径“18 件”与种子 17 件对不上，今晚必须冻结唯一口径，不得再以 18 件冒充全过。（已冻结 2026-11-03：注册表 17 件、tempo 为设计注记条目、categraf 为配置生成目标，见 内部台账）
  - fix-gosmi（返工书 2）：**通过**。telegraf 产物 [agent] 段 snmp_translator="gosmi" 已钉死测试；Rocky 可丢弃工作区四轮真机复验（对照轮去行判败 exit=1、带行轮零 E!、330s 常驻、t=308s 全量出数）；报告与 16 件证据在案。生产门 SNMP P0-2（telegraf 表格类部署必判败）**已清零**。
  - fix-backups（返工书 3）：**通过（隔离演练层）**。三接口已点亮（POST /api/backups、GET /api/backups、POST /api/backups/:id/restore，停服换文件口径）；隔离实例十步全链演练（冷启动→首启→备份 sha256→武装→脚本换文件重启→标记消失/时点数据一致/密钥逐位一致/恢复五项核对）证据 30 件在案；前端 /settings 已点亮（App.tsx settings ready:true、路由在）。生产门 P0-3（备份恢复）**演练层已清零**，真库 platform_backups=0 行属正常（演练用隔离库，真库未建备份，不许把演练备份数进真库账）。本轮登录后冒烟亦已补跑通过（纠正：首轮冒烟因校验侧把登录路径错写成 /api/login 而报 401，属校验写法错、非平台故障；正路 /api/auth/login 取 token 64 位后实测：components=17、vmagent versions 非空且 is_default=1 带 digest、GET /api/backups 空列表、POST /api/backups 建备份 id=1 verified 且 key_included=false、部署单回滚 501、静默设备接口 501）。
  - versions / verstyle：**恢复为通过（数据层）**。此前“校验通过”降级的原因（真库 0 行）已由 seedchain 消除；现真库 15 行、隔离库 15 行一致。verstyle 报告本身仍有两处历史注记（并行线收编、Rocky 足迹）不影响数据结论。
  - endpoints 数据面（部署席 P0-4）：**不通过（证据缺失，非代码判败）**。报告 内部台账:83 声称改指后 probe_success{instance="192.0.2.143:18428"}=1，但证据 内部台账:6 的 probe_query 为空串，dataplane-forwarder-proof.txt 只有 vmagent activeTargets 转储、无 probe_success 样本值；反方向（改回）证据是全的（dataplane-revert-proof.json 含 probe_success{instance="127.0.0.1:8428"}=1，时间戳 1793467845）。功能大概率真做对了，但按“没证据不算验过”口径，本条按未验处理，见 R1。
  - hostdocker（部署席 P1-1）：**不通过（证据与计数两处）**。① V3 真装终态两件证据缺失：内部台账 引用的 target-install-task-final.json、target-postinstall-verify.json 在 内部台账 中无实物（逐名对账确认；同目录 v3-verdict.json、target-install-response.json 在，但装后终态与回验三步原始件不在）。② 报告提交计数对不上：报告称 hostdocker: 前缀 13 笔，实测 git log --grep="^hostdocker:" 为 17 笔（报告 d5bf066 之后又落了 DK-3 合并收口 cd4b814 与 594801b 等，报告未更新）。见 R2。
  - 侧边导航：采集质量（App.tsx:97 ready:false，无 /quality 路由）、日志（:98 ready:false，无 /logs 路由）仍为**未实现占位**；设置已由备份线点亮，不许再把三项并称灰置。静默设备接口 GET /api/quality/silent-devices 仍为 501 占位。见 R3。
  - 未做清单（单独列账，不得混入完工，今晚除 R4/R5/R6 外不擅自解冻）：change-017 MIB 模块页细化（R5 本轮做）、WP-10 Agent 执行面（仍冻）、WP-04 的 B6/B7/B17（B6 见 R4；B7 通知、B17 事件中心仍冻，须经四席评审后排期）、categraf v3 配置生成（代码可生成 v2c/pull/push，v3 记法拦截未核实，不许宣称可用）、WP-02/WP-03 整包验收（仍缺四席整包评审文件，不得称整包通过）、健康合成生产库零运行（health_observations=0、component_status_observations=0，链路图全灰是“未知不涂绿”的正确行为，不是数据）、部署单公开回滚端点 501（用户红线，永不动）。
  - 真机 部署校验包（2026-10-31 批次；批次称谓「18 件」=当时口径 15 实物+VM 本体+tempo+pyroscope，按 2026-11-03 冻结口径注册表为 17 件、tempo 仅为设计注记条目不在 components 表——统一口径见 内部台账）：**批次结论不变**——15 件注册表件平台单部署通过、syslog-ng 健康步判败（探活语义错位，本体与数据面正常）、tempo/pyroscope 当时 422 仅手工验证、环境已按纪律清理回收。**今晚不重复全量 18 件重部署**（已闭环且已清理，重做只会重新污染校验机；「18 件」为该批次历史称谓，非注册表现行口径）；Rocky 今晚只作 R1/R4 两处必须真机的演练场，且演练后同样清理回收。

## 修复优先（排在一切新功能之前；三线并发，硬边界）

### R1 endpoints 转发方向实查取证（部署席 P0-4，证据线，不动生产代码除非取证中发现真缺陷）
- 动作：按 endpoint-config-report.md Stage F 路径重走一次改指方向：VM 指向改到转发地址 → 一个采集周期后 VM 原文查询 probe_success{instance="转发地址"} 落盘（含样本值与时间戳，文件进 内部台账，不得只贴 activeTargets）→ 订正 stage-f-result.json 的 probe_query 为实查原文（空串不许留）→ 报告中所有“实测值”逐条与证据文件复核一遍，无据的改注“未取证”。
- 验收：转发方向 probe_success 实样本在案（值=1、instance=转发地址、时间戳可核）；stage-f-result.json probe_query 非空；报告与证据逐条对得上。取证中若发现功能真缺陷，登记为新修复条目、不在本线顺带改代码。

### R2 hostdocker 证据与计数补齐（部署席 P1-1，证据线）
- 动作：二选一并留痕——①补齐两件终态证据（target-install-task-final.json、target-postinstall-verify.json）且与 V3 真装过程可对应；②重跑一次 V3（可丢弃容器靶路线不变）并全程留件。同步订正 host-docker-report.md 的提交计数：以开工时 git log --grep="^hostdocker:" 实测数为准（本任务书起草时为 17 笔），报告中“13 笔”表述与文件清单逐项更新；DK-3 合并收口后的最终状态（DetectViaChannel 唯一实现）写进报告收尾段。
- 验收：两件终态证据在库可核；报告计数与 git 实测一致；V3 结论（installed/manual-install/回验三步）有原始件支撑。另注记：生产第一台主机装 Docker 仍走灰度（先一台、装后三步回验人工确认后再放量），本线只补证据、不替生产放量背书。

### R3 占位落地（返工书 6，代码线；设置页已由备份线点亮，本线不重做）
- 动作：①采集质量页 /quality 点亮：静默设备清单（GET /api/quality/silent-devices 从占位出表，取数只许来自平台已有表与探活结果，不许造假数据）、数据新鲜度列表、缺失 series 提示；导航 App.tsx quality 改 ready:true 并补路由。②日志页 /logs 点亮：原生日志检索 L1 最小可用（平台自身日志与部署/任务日志按时间、级别、关键字检索，分页与时间范围选择）。③占位表同步缺陷修复：交付真库 placeholder_apis=13 与代码注册表 10 条不一致——查清占位表同步机制（冷启动是否只对新库登记），修为启动时与注册表对账同步（已点亮的清账、未点亮的保留），修后真库与隔离库占位计数一致且与 docs/PLACEHOLDERS.md 头计数一致；部署单回滚端点那一条保持 501 不动。④占位全表逐条销账进 内部台账（路由→已点亮/保留 501 及理由→证据），确属二期的保留并注明归属。
- 验收：/quality、/logs 两页可访问且有真数据（空态显“未知/暂无数据”，不涂绿、不造数）；占位计数三处一致（代码注册表 = 真库 = 文档）；回滚端点仍 501；钉版 build/vet/test 全绿、前端 npm run build 绿。

### R4 部署生命周期点亮（返工书 4，代码线；生产门 P0-2/P0-1 部署侧）
- 动作：点亮 upgrade 建单与执行（选已有实例→选目标锁版，未落库时建单拦截并注明原因→停旧版→换二进制→起新版→三步终判；判败自动恢复旧版二进制并留痕，走引擎内恢复，不经回滚端点）、uninstall 建单与执行（停服务→disable 并删 mibui-*.service 单元→删二进制与平台托管目录；数据目录默认保留并在单内明示，勾选“连数据一并清”才删并二次确认；执行后实例状态回写、链路图节点同步消失/置态）、config_update 建单（复用既有 dispatch 配置下发链，不许另起第二套下发实现）。真机演练必做：Rocky 上对一个非核心组件（如 blackbox-exporter）完整走一遍 升级→配置更新→卸载→重装，每步留部署单号与终态，演练后按 内部台账 台账清理回收（Rocky 只测不装 Docker 本体，组件演练走 systemd/文件通道）。
- 验收：三种单型均可建单执行且终态正确；判败恢复旧版留痕在案；Rocky 演练单号与终态齐全且清理对账全绿；回滚端点仍 501；钉版 build/vet/test 全绿。

### R5 change-017 MIB 模块页落地（返工书 5，代码线；规格来源为项目内 /tmp/prod-gate/change-017-mib-module.md 冻结稿，Hana 侧已同步）
- 动作：按冻结稿逐条执行——数据层新增 mib_scan_roots、mib_files 两表，磁盘三区 library/quarantine/staging + manifest.json（SHA-256），品牌受控字典四层（品牌→版本包→文件→OID，归属以企业号段核验为准，不许自由文本厂商名）；扫描入库两段式（先 staging 登记、核验后受控拷贝入 library），平台自带 net-snmp MIB 与 真机 69 份 MIB 文本各跑一遍入库计数与 manifest 对账；seed 补 IANA-ENTITY-MIB 并修复 ENTITY 家族解析断链（mibsvc documentedGaps 相应条目销账或更新）；zip 品牌包导入（quarantine→逐文件核验→入 library，坏包整包拒绝留痕）；MIB 模块独立一级页面（品牌→版本包→文件→OID 树浏览、搜索、解析状态与缺口），导航点亮。
- 验收：报告 内部台账 逐条对 change-017 条款销账（条款号→实现文件→证据），未做到的明写不许藏；MIB 本体永不下发监控主机；钉版 build/vet/test 全绿、前端 npm run build 绿。

### R6 可复现生产基线（返工书 7，收尾线；当前三线全部收口后才开工，不许与代码线并行改同一批文件）
- 动作：①干净安装演练：全新目录（如 /tmp/prod-baseline-<日期>/）从最终 HEAD 构建产物开始，空库冷启动→种子落库→服务起来→admin 登录→核心冒烟链（组件库有版本可选、建一台主机、看链路图页、任务中心可用、登录后占位/备份接口复核，补 §0 中本轮未完成的登录后冒烟）逐步走通，每步命令与输出存 内部台账。②注册表口径冻结：以种子自述为准冻结唯一口径（注册表 17 件；tempo 为设计注记条目，不在 components 表；categraf 为配置生成目标，不在注册表），TASK.md 与 DESIGN.md 中“18 件”表述一次性订正并留痕，不得再出现四个数字各说各话；若四席认为 tempo 应升为正式组件行，另立条目、不在本线顺带加表。③交付形态收口：单一交付物清单（二进制、configs、migrations、种子、启动方式、数据目录、密钥文件位置与权限）写进 内部台账；开发库/演示库/生产库三分法与各自初始化命令写清，杜绝再拿演示旧库当交付库。④工作树收口：agent/bin/ 判定归属（产物目录则进 .gitignore 并说明，无用则清）；TASK.md 与 tsbuildinfo 未提交改动逐项判定（该提交的提交、该还原的还原），收尾时 git status 干净或每项留痕说明。
- 验收：干净安装演练全过且可复现（命令序列写进报告，他人按序可重跑）；注册表口径四处一致（种子、运行库、TASK.md、DESIGN.md）；工作树收尾状态在案；报告 内部台账 齐全。

## 并行三线与硬边界（R1/R2 证据线合并为一线，三线并发；各线独立提交，互不碰对方文件）
- **线 A（R4 生命周期）**：只动 backend/internal/service/deploy/、dispatch 相关生产代码与单测、内部台账*；Rocky 演练台账写 内部台账 新增节（不改旧节原文，追加）。
- **线 B（R5 MIB 模块页）**：只动 mibsvc/seed/migrations 与 MIB 相关后端、frontend/src/pages/Mib* 与 App.tsx 的 MIB 导航段（标记注释段内）、内部台账*；不碰 quality/logs 路由段。
- **线 C（R1+R2 证据 + R3 占位）**：R1/R2 只动 内部台账* 与 内部台账*（证据与报告订正，不碰生产代码）；R3 只动 quality/logs 相关后端与前端页面、App.tsx 的 quality/logs 导航段、占位同步代码与 docs/PLACEHOLDERS.md、内部台账*。R3 的占位同步改动若触及 router.go 注册表，只改同步逻辑、不改各线路由定义。
- **主线收尾（R6）**：拥有 TASK.md、PROGRESS.md 最终收尾写权；各线结论由收尾线汇总，不许各线直接改 PROGRESS.md 主文件（各线只写自家 prep 报告）。
- 每线每 subtask 一提交、提交前先 git status 确认未动对方文件；不许 git add -A；不许向在跑任务线程塞指令。

## 真机 隔离纪律（R1/R4 演练适用，TASK.md 必须写死）
- 独立目录/端口/专用账号，与 me4-fc 完全隔离——不动 /root/me4-fc、不动 真机 的 multipath 配置；系统级变更（账号、sudoers、systemd 单元、firewalld 规则）逐项留痕至 内部台账 且可回滚，清理后逐项核对恢复原状；二进制优先用本机已有/从 Ubuntu 侧分发，不为下载新包卡死；演练后卸载全部演练组件、删除演练目录与数据，清理结果逐项留痕核对；multipath 与 /root/me4-fc 零改动复核（改动即上报，不掩盖）。

## 验收总闸（缺一不算今晚完结，完工一词只用于四席复审改判之后）
1. R1–R5 全部闭合（证据在案、报告齐全），R6 干净安装演练全过。
2. 钉版 build/vet/test 全绿、前端 npm run build 绿；占位计数三处一致；回滚端点仍 501；凭据明文 grep 零命中；审计只增不改。
3. TASK.md 现状与 HEAD 一致、PROGRESS 有本包开工行与收尾行、工作树收尾状态在案。
4. 终判仍由四席专家复审给出（本任务书不预设改判）：复审前只用三档说法——校验通过、代码写完但校验没过、根本没做。

## 不做（越界即打回）
- 公开回滚端点点亮（POST /api/deploy-orders/:id/rollback、POST /api/config-versions/:id/rollback 维持 501）、B17 事件中心、B7 通知、WP-10 Agent 执行面、categraf v3 下发活口、WP-02/WP-03 整包验收冒充。
- 对 真机 以外真实网络设备的部署/下发；对 真机 multipath 与 /root/me4-fc 的任何改动；清单外 Docker 镜像拉取/构建；未核 OID 的强制下发活口；把 Agent 自签当 verified。
- 不动已验收产出（WP-04 dispatch 链、WP-03 生成链已验部分只复核不改逻辑，改动须另立修复条目并留痕）。

## 剩余工作包清单（本包之后，按 SPEC 依赖顺序）
1. 四席生产门第二轮复审（R1–R6 闭合后，逐 P0 复核改判）。
2. B7 通知双渠道、B17 事件中心（须经四席评审后排期，不许随本包顺带点亮）。
3. WP-07 备份段深化（若 R6 演练中发现备份口径缺口）与 WP-08 看图/日志/剖析原生消费面深化（L1 下钻、L2 预置盘、pprof 剖析）。
4. WP-10/WP-11 与二期初段（按占位表归属）；WP-03 整包遗留开发（B9 向导、B12 端口等，副线文档已备）。
5. 健康合成生产库运行（health_observations 落库、链路图真状态着色）——当前全灰为正确未知态，数据链跑通后方谈着色验收。

## 纪律（SPEC 13）
- 每 subtask 一提交、PROGRESS（收尾线）逐项记账；不 push GitHub；不动 /root/me4-fc 与系统配置（Rocky 隔离区内的可逆变更按 内部台账 留痕除外）；不拉取/构建 SPEC 清单外 Docker 镜像；凭据只走 cred:// 引用与 DecryptWithAudit，日志/订单 JSON 禁明文；host key 只认登记值；状态未知不涂绿；VM 不可达全场置灰；演示数据显式打标。
- 开工与收尾各报一次 du -sh /root/zcode-run 与 df -h /；用量异常先清点上报。

## 巡检收尾（2026-11-01 10:18 CST 轮，job zcode-ubuntuwatch-20261101：周末票耗尽，本巡检使命结束）
- 账单（/root/.zcode/v2/logs/2026-11-01.log 最后一条 balanceCount，快照 2026-11-01 10:15:21，非实时，分开报不合并）：周末票 GLM-5.3-Flash total 500000000、used 500000000、remaining 0（2026-11-02 09:00 到期未到，但票已提前烧满）；Flash 日桶 5000000 已用完 remaining 0；GLM-5.3 日票 3000000 未用（按任务体不用，服务端繁忙）。上一快照 09:26:59 余量为 101695757，本轮三线在 09:27 至 10:15 间将其烧满。
- 第二批三线同批真失败（tasks-index，查于 10:20）：lifecycle（建 08:59:42、error 于 10:15:15）、placeholders（建 09:26:58、error 于 10:15:19）、mibmodule（建 09:09:15、error 于 10:15:30）；10:13 轮三线仍在跑（updated 10:14），非连续两轮停滞，系额度耗尽同批致败；10:15:47 日志 bots.runningTasks=0，在跑归零。按任务体不擅自重发、不往任务输入框塞内容。
- 各线结论（均未完工、均未校验，不许称完工）：
  - lifecycle：已提交 C1 至 C4（b27cd87、3fd33cd、220d4b4），内部台账 有 真机 演练件至 d7（10:15），但 fix-lifecycle-report.md 未出，升级/卸载/配置更新真机演练单号与终态未经验收。
  - placeholders：已提交后端 423a810 与前端 b64de49（占位注册表代码内 10 至 8、/quality 与 /logs 路由点亮），但 fix-placeholders-report.md 未出，占位全表逐条销账与占位计数三处一致未经验收；工作树另有 0013 至 0014 迁移改名等未提交改动，归属待后续线判定。
  - mibmodule：无新增提交，内部台账 仅有 真机 MIB 源文件目录（10:05），fix-mibmodule-report.md 未出，change-017 条款逐条销账与入库计数未经验收。
- 项目 HEAD 仍为 b64de49；completed 仍为 9 线（最新 backups 08:41:43，已校验通过）；第二批余 baseline、第三批 endpoints-evidence 与 hostdocker-evidence 均未发车，待新额度或主线另行发话后才可续排，本巡检不再补发。
- 本轮未复核部署单回滚端点（任务未完工、无报告），红线仍以既往 501 结论为准，不擅自改口；未 push、未碰 Windows 侧、Visio、/root/me4-fc 与 真机 multipath；生产门第二轮复审仍待主线组织，复审前只用三档说法。

## 收尾记录（2026-11-01 12:10 CST，Windows 票耗尽）

- 第二批返工四线已收：fix-seedchain、fix-gosmi、fix-backups（Ubuntu 侧 08:43 前校验通过）与 fix-placeholders（Windows 续跑 11:15 完工：钉版 build/vet/test 与 npm build 全绿、真库 placeholder_apis=8 三处一致、回滚端点 live 实测 501 红线未动）均已校验通过、报告在案。
- lifecycle 与 mibmodule 两线中途停在断点：lifecycle 提交至 e8462df（C1–C4 加 L1/L2 修复），Rocky 演练证据实际落至 d15 清理组（11:33，晚于 10:18 巡检节所见 d7），断点＝报告未出、演练单号与终态未验收、testbed.md 台账节未写、工作树 gofmt 批 31 件留置；mibmodule 主线零提交，但其 worktree 分支 task-fix-mibmodule 有 7 笔提交（09:50–10:08）未并回，报告未出、change-017 未销账。
- fix-baseline（R6）与第三批 endpoints 取证、hostdocker 补证均未发车；四席第二轮复审未组织。
- 完整四档清单、工作树逐项归属与票据终账（Ubuntu ubpxif29 周末票 10:15:21 用尽、Windows Evan 周末票 11:36 用尽，各 500,000,000）见 内部台账；后续有新额度按该记录断点续跑，复审改判前仍只用三档说法。

## fix-baseline 收尾（R6，返工书 7；2026-11-03）

- **干净安装演练全链路过**（/tmp/prod-baseline-20261103，HEAD=12ab16d 归档构建，生产姿态 demo:false）：空库冷启动（迁移 1..14/种子 17 条/占位 8 条）→ 首启闸 403 → setup 两步 → admin 登录 → 核心冒烟链（版本可选 17/17、建主机 201、链路图页空态如实、任务中心可用、占位/备份复核、回滚端点 501）→ GUI 三页实测截图 → 二次冷启动四硬指标逐位一致；真库 sha256 前后逐位一致零触碰。报告 内部台账（含逐步结论/基线清单/三分法/遗留项）、证据 内部台账 15 件在案。
- **注册表口径冻结**：注册表 17 件（tempo 设计注记不在 components 表、categraf 配置生成目标不在注册表）；种子/运行库/UI/报告四处一致实测；TASK.md 3 处、DESIGN.md 5 处一次性订正并留痕（94f1368）。
- **交付形态收口**：生产基线清单（二进制/configs/migrations/种子/启动方式/数据目录/密钥位置与权限/体检位）、运行库三分法与生产初始化命令序列、写死路径与隐含依赖 D1–D6 登记（configs 模板注记已补，1ed68b4）；**现库 backend/data/platform.db 定性演示形态（demo_seeded=1），禁当交付库，生产交付按报告 §3 序列重建**。
- **工作树收口（并行 guard）**：agent/bin/ 判产物目录进 .gitignore（磁盘保留）；tsconfig.tsbuildinfo M 判 mibmodule 并回后构建残留——只登记不提交不还原；gofmt 批判属 lifecycle（该线 8761235 起自行收口中）——零触碰；versionrows 线在跑改动（0015_component_version_verify_status 迁移+seedgen/model/repo/seed 6 件+证据目录）——零触碰；migcheck（mibmodule 临时件）、三线证据目录、TASK.md.bak-20261101-0840（唯一历史快照，登记保留）逐项留痕。deploy 包两件负载敏感偶发（同代码随负载 9.2→4.5 由败转过）如实登记非本线引入。详见报告 §6/§7。
## 巡检终结记录（2026-11-02 09:10 CST，job zcode-ubuntuwatch-20261101：周末票到期，本巡检使命结束）

- 本段仅记录到期时点核验，不改动 2026-11-01 10:18 与 12:10 两节结论。2026-11-02 09:03 轮实查：tasks-index 总数 70（None 9 条皆为空标题旧占位行、completed 48、error 13），具名在跑 0 线；2026-11-01 10:15 之后无新建任务、无新完工；sqlite 本体 mtime 仍冻结在 2026-11-01 10:15。
- 账单（快照非实时，分开报不合并；2026-11-02 当日日志 balanceCount 0 条，最后快照仍为 2026-11-01 10:15:21）：周末票 GLM-5.3-Flash total 500000000、used 500000000、remaining 0，票面到期 2026-11-02 09:00 已过，票已提前烧满；Flash 日桶 5000000 余 0；GLM-5.3 日票 3000000 按任务体不用。
- 各线终态（复审前只用三档说法）：校验通过——第一批 seedchain/gosmi/backups（Ubuntu 08:43 前）与 placeholders（Windows 续跑 11:15 完工并通过独立校验）；代码写完但校验没过——本轮无新完工线需新判；既往证据缺口仍在（endpoints 转发方向 probe_success 实样本、hostdocker V3 终态证据与报告计数，见 2026-11-02 08:40 流水线核验）；根本没做/未完工未校验——lifecycle、mibmodule（Ubuntu 侧 10:15 同批 error，额度耗尽致败；mibmodule worktree 分支 task-fix-mibmodule 尖端 5a22ca2，7 笔未并回 main）、baseline、第三批 endpoints-evidence 与 hostdocker-evidence 均未发车；回滚端点维持 501。
- 项目 HEAD 仍为 669bd0f，无新提交；prep/ 中 fix-lifecycle-report.md、fix-mibmodule-report.md、fix-baseline-report.md、fix-endpoints-evidence-report.md、fix-hostdocker-evidence-report.md 均未出。后续待新额度或主线另行发话，按 内部台账 断点续跑；四席生产门第二轮复审仍待主线组织，不在本巡检职责内。本段未提交、未 push。
