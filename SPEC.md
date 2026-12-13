# SNMP 监控融合平台二开总提示词（MASTER-SPEC）

> 本文件是本项目唯一的需求与设计总规格，由项目经理老方合并四方定版口径出具。执行者（GLM/ZCode）只拿本文件加两个源仓库即可开工：文中所有口径自带正文，不许假定存在其他参考文件；凡文中出现「评审定版」「裁决」字样处，即为已拍板口径，照做即可，不许自行改述、降级或留活口；凡标「待定（默认值 X）」者，按默认值执行并在产出中显式标注待定，不许写成已定事实；凡标「待核实/待核」者，按文中给定的保守口径处理并在产出中留标记，不许凭记忆填、不许写死进判定链与验收条件。

---

## 〇、执行者须知（先读完本节再动手）

1. **文档怎么读**：第〇、第一章是总纲与纪律，先读；第二章是功能全集（范围的唯一账本）；第三、四章是数据模型与 API 契约（施工图）；第五章是前端规格；第六、七、八章是 SNMP 域规格（设备、采集、健康判定、生效验证）；第九章是平台原生功能（日志、剖析、配置编辑）；第十章是组件注册表与部署引擎；第十一章是主机 Agent 全规格；第十二章是工作包编排——**实际施工按第十二章的工作包逐个做**，前十一章是每个工作包随时回查的口径总库。同一口径在全文只保留一处权威表述，其他章节引用时只写结论不重复展开；若发现两处口径互相矛盾，停下来在 PROGRESS.md 记录上报，不许自行改判。
2. **工作包怎么推进**：工作包按第十二章的依赖顺序逐个做，前置包未验收通过，后置包不许开工。每个工作包有目标、范围（含不做清单）、依赖、验收标准四件套；「不做清单」与「范围」同等效力——做了不做清单里的东西，算越界，验收打回。每个工作包开工前先读上一包的 PROGRESS.md 与 git 快照状态，上下文断了靠文档接力、不靠猜。
3. **进度怎么记**：每完成一个工作包，必须留 git 快照，并在项目根目录 `PROGRESS.md` 追加一行以上记录：本包完成项、验收自查结果（逐条对本包验收标准）、遗留问题、下一包前置是否齐备。没有快照与记录的工作包视为未完成。
4. **验收不过怎么办**：某包验收标准有任何一条不过，**先修该包、不许跳到下一包**；修不掉的写清卡点进 PROGRESS.md 并停在该包，不许用「先做后面的、回头再补」绕过去。
5. **源码在哪**：两个源仓库只读副本在目标机 `/root/zcode-run/src/` 下（`snmp-mib-ui/` 与 `Monitoring-deployment/`）。注意：目标机（Ubuntu）直连 github.com 不通，这两份源码是经 codeload 拉取的 tar 包解开的，**没有 .git 目录，属正常**，不要试图 git pull / git clone 更新它们。源码只作功能参照与素材（见 1.3），老代码不许拷进新工程目录。
6. **工作区纪律**：新项目在 `/root/zcode-run/projects/mibui-fusion/` 从空目录起步；工作区 `/root/zcode-run` 总量不设死限（用户 2026-10-28 放宽），以不塞满系统盘为准（盘可用约 19G），用量异常增长先清点上报、不许自行删减源副本或历史快照；**禁止拉取或构建任何 Docker 镜像**（组件镜像的获取与分发是部署环节的事，不在开发工作区做）；禁止 push 到任何远程仓库——成果先在本地，等用户验收；禁止改动工作区之外的系统配置与无关项目目录（尤其不动 `/root/me4-fc`）。
7. **三件套纪律**：DESIGN.md 定设计（第一个工作包产出，其内容以本文件第三、四章及各域规格为准）、TASK.md 定当期任务（目标/不做清单/验收条件三样缺一不开工）、PROGRESS.md 记进度真相；三者与本文件冲突时，以本文件为准并在 PROGRESS.md 记下冲突点上报。

---

## 一、项目定义与总纲

### 1.1 做什么

把开源项目 **snmp-mib-ui**（SNMP MIB Explorer Pro，Go(Gin) 后端 + React 18 前端，功能：MIB 厂商包管理、OID 树勾选、一键生成 snmp_exporter / Telegraf / Categraf / vmagent 四种采集配置、设备资产管理、SNMP GET 实时实测、OID 推荐与搜索、SSH 远程开启设备 SNMP）与 **Monitoring-deployment**（企业可观测性部署仓库，含 VictoriaMetrics、vmagent、vmalert、snmp_exporter、telegraf、telegraf-gnmi、Loki、Promtail、Syslog-NG、拓扑发现、Alertmanager、Grafana、Alloy、blackbox / ipmi / redfish exporter 等多组件的部署配置）**融合，重新开发为一个全新的 SNMP 监控平台**。

老平台的病根是链路断裂：snmp-mib-ui 只能「生成配置」，生成完就结束——配置要人肉拷到监控主机、组件要人肉部署、数据进了 VictoriaMetrics 之后平台自己看不见、组件死活没人管。新平台要把这条链补全为闭环：**在平台里选 MIB/OID 生成配置 → 选组件、选版本、选监控主机一键部署 → 配置同通道下发并验活 → 数据进 VictoriaMetrics → 平台内原生看曲线、看拓扑、看日志、做链路定位**。平台的核心页面是关系链路图：组件、设备、配置、数据流之间的关系由平台的真实部署与采集状态自动生成，不是手绘示意图。

### 1.2 平台定位（钉死，不许漂移）

**平台主要服务于 SNMP 类型产品的监控。** 第一公民是 SNMP 设备（交换机、路由器、存储、UPS、服务器带外管理口等）与 MIB/OID：设备纳管、OID 勾选、配置生成、采集质量、端口视图，全部围绕 SNMP 展开。多组件部署、关系链路图、日志、剖析等能力都为 SNMP 监控服务，是配角；任何设计若与 SNMP 主链争资源、争页面、争排期，一律让路。此定位是验收时的解释基准：拿不准一个功能做不做、做到多深，先问「它让 SNMP 设备监控更好了吗」。

SNMP 域三句总纲（第六、七、八章的解释基准）：①平台第一公民是 SNMP 设备与 MIB/OID，采什么、怎么采、采的代价由 SNMP 域规格说了算；②先保设备再保监控——任何采集行为与设备稳定性冲突，设备优先，宁可少采、慢采、停采；③没核过的 OID 不许进推荐集与默认集，拿不准标「待核」，不许把推断写成结论。

### 1.3 总纲：功能保留、实现重写

1. **老平台功能逐项保留对账，一项不许少。** 保留的是功能，不是代码：每项老功能在新平台必须有明确落点（见第二章对账基线），对不上的当作缺口上报，不许无声丢失。
2. **UI 与平台本体全部按新设计重新开发。** 后端、数据模型、API、部署引擎、前端 UI 均为新写；不在老代码上续改，不做代码搬运式迁移，不套壳。
3. **老代码与老仓库只作两种用途**：功能参照（对账时核对「老平台有这功能没」）与素材（MIB 样例、配置模板内容、组件服务定义口径）。Monitoring-deployment 的 compose 与 config 只作口径素材，新平台的编排与模板按新数据模型重写，不存在「改造复用老 compose 文件」这回事。文档与代码中凡出现「迁移」一词，一律理解为「功能对账保留 + 按新模型重新实现」。
4. 唯一例外是用户裁定项：用户本人明确裁定不保留的，以裁定为准并留痕（截至本文件定版，组件层无排除项，见 1.4；功能层不保留项只有第二章 Won't 两条与 1.4 的 span 口径）。

### 1.4 两层规则（组件与功能分开记账，全文定版）

**第一层 · 组件库层：可部署组件都可以留。**

- Monitoring-deployment 的 15 个组件配置目录（alertmanager、alloy、blackbox-exporter、grafana、ipmi-exporter、loki、promtail、redfish-exporter、snmp-exporter、syslog-ng、telegraf、telegraf-gnmi、topology、vmagent、vmalert）加 VictoriaMetrics 本体，共 16 个组件全数进平台组件库，在平台 UI 全部展示，一个不砍；每件标清版本、端口、依赖、来源。组件注册表全量（18 条含扩展条目）见第十章。
- Grafana、Loki 在册并标 `optional`：不进必需组件集、不进默认部署组合、没装不扣平台健康分。
- Tempo、Pyroscope 不在源仓库内，以「平台扩展组件」条目登记在册（`origin=platform_extension`、标 optional），仅表示「可经平台部署引擎部署」，平台不接入其数据、不开发其消费面。
- 组件库层的定位只有一句话：有人想部署就能部署，平台提供部署与纳管能力，仅此而已。

**第二层 · 平台功能层：平台自身依赖的功能必须原生实现。**

- 日志检索原生：设备 syslog 经 syslog-ng 接入、平台摄入器落自有存储（独立 SQLite 按月分库 + FTS5 全文索引）、平台原生检索页查询；不依赖 Loki 在场（实现规格见第九章 9.1）。
- 链路定位原生：由 LLDP 拓扑 + 路径追踪承担（顺拓扑逐跳看状态与指标），不依赖 Tempo；应用/平台侧 span（分布式追踪）不保留——不留接入位、不留数据模型字段，设备不产 span 是协议事实，不许把拓扑路径冒充 trace。
- 剖析原生：按需抓取目标进程 pprof + 开源火焰图渲染（speedscope），不依赖 Pyroscope；服务对象仅平台自身与被监控主机上的应用进程，对 SNMP 设备零用途（设备固件无剖析数据源）（见 9.2）。
- 看图原生为默认消费面：下钻曲线（L1）与预置监控盘（L2）由平台原生实现，后端代理查 VictoriaMetrics；Grafana 在场只是多一个看板工具，平台功能完整性与它无关。
- 指标存储为 VictoriaMetrics：平台自选的核心存储（非任何外部栈的原班成员），是必需组件、MVP 核心件。

**两层关系红线**：平台任何 Must 功能不得以「某可选组件已部署」为成立前提——可选组件一个没装，平台功能一个不少；文档与 UI 不许把可选组件的存在表述成平台功能（不许写「平台日志由 Loki 提供」之类）；可选组件在组件页与对账清单中统一带 optional 标记与「平台功能不依赖此组件」注记。对账分两本账：组件对账验「在册条目与源仓库实物逐项对得上」，功能对账验「第二章每项功能有新实现落点」，混账即打回。

### 1.5 平台核心形态（功能层骨架）

1. **关系链路图是首页级核心页面**，形态对标 SkyWalking 拓扑观感并与交换机 LLDP 拓扑同理：由真实状态自动生成、非手绘。节点 = 组件实例与被监控设备，按监控主机分组，带类型标识，颜色表健康；边带方向与流量/状态，且每条边对应一条真实配置关系（哪个配置文件的哪个参数把两端绑在一起，点开可见）；点节点/边下钻看配置与指标；部署新组件、新增设备后，图自动长出节点与边，不需人工维护图形。
2. **选择性部署**：在平台内选组件 → 选版本（版本锁定到 digest）→ 选目标监控主机 → 平台下达部署，依赖自动排序，逐台回报状态，部署结果回写链路图。部署通道分阶段：一期由平台经 SSH 执行（HostChannel 抽象），主机 Agent 先行只做监控（见第十一章与工作包 WP-05/WP-10）。
3. **配置同通道下发**：平台生成的配置（snmp.yml、vmagent 抓取配置、告警规则等）与组件走同一通道推送到监控主机并生效；变更可再下发；每次下发有版本、有 diff、有审计、验活不过自动回滚（口径见第八章与第十章）。
4. **已部署组件的配置可在平台直接修改**：平台是配置的唯一事实源，编辑永远在平台侧版本（draft）上进行，改完经校验链下发；主机上现存配置只读拉取、只作对账与收编素材，永不直接成为事实源。人工直改与重新生成相撞时：不锁定、不回写生成源、不许无声覆盖——新生成只产新 draft，与现行人工版本的差异强制显形，下发前逐项人工确认（闸四）。
5. **UI 全换**：抛弃老平台的 Bootstrap 观感，做现代深色运维控制台；链路图为首页核心，其余页面（组件库、设备、部署、配置、日志、任务、审计等）同一设计语言。

### 1.6 一期规模基线与运行前提（默认值，均标注待定可改）

- 规模基线 v1：监控主机 ≤ 5 台、被监控设备 ≤ 200 台；采样间隔 60s / 120s / 300s 三档；指标保留期默认 90 天；日志保留 ≥ 90 天且在线可查。超出此基线的需求不属一期。
- 工程待定项（按默认推进、全程标注，用户可改）：① **主密钥托管——待定（默认值：主密钥单独导出为密钥文件、与备份分开保管）**（另一选项为用户口令派生，口令丢失则凭据密文全废，不推荐），须在平台备份恢复演练前关闭；② **MVP 验收靶机——待定（默认值：先用一台普通 Ubuntu 主机兼任，含 net-snmp 靶机用途）**，用户若给出独立靶机则切换并留痕。
- Agent 分期口径以第十一章 11.1 的 PM 复核定版为准（分阶段 + 准入保留、排期性质调整），执行者不许自行提前实现未到工作包的阶段。

---

## 二、功能全集清单

本章是功能范围的唯一全集：2.1 是老平台对账基线（保留的出处），2.2 是补全清单 43 条，2.3 是用户变更单新增项（去重后单列，只计一次，交叉处注明出处，不许重复立账、也不许借交叉之名漏项）。各条的归属工作包以第十二章为准；本章中出现的晚次记号（N1 地基、N2 底座、N3 设备域、N4 部署下发、N4b 配置编辑、N5 MVP、N6 收口、P2 二期）仅作索引。

### 2.1 老平台功能对账基线（逐项保留，新平台必须有落点）

**snmp-mib-ui 侧（A 组）**

- A1 MIB 厂商包管理：MIB 包上传、解析、入库、按厂商组织与启用/停用。
- A2 OID 树浏览与勾选：按 MIB 树展开 OID、勾选要采集的 OID、按设备/分组保存勾选集。
- A3 多引擎配置生成：由勾选集一键生成 snmp_exporter（snmp.yml）、Telegraf、Categraf、vmagent 四种采集配置；新平台口径更正：vmagent 无原生 SNMP，抓取类只生成指向 exporter 的 scrape 配置；Telegraf/Categraf 为双模（可 remote write 直写 VM、也可被 vmagent 抓取，部署二选一，平台为每个采集实例记 `data_mode`）。
- A4 OID 智能推荐：按设备类型/厂商推荐常用 OID 集。
- A5 OID 全局搜索：跨 MIB 库按名称/OID 检索（定级见 B14）。
- A6 预设数据：内置常用厂商/设备预设 MIB 与 OID 集，开箱可用。
- A7 使用向导：面向新用户的上手引导内容与流程。
- A8 实时 SNMP 测试：对单台设备发起 SNMP GET 实测，当场看返回值（产品化落点见 B13）。
- A9 SSH 远程开启设备 SNMP：经 SSH 登录设备开启/配置其 SNMP 服务（升级落点见 B33）。
- A10 设备资产管理：设备档案增删改查、分组、凭据字段（含 SNMP v3 与 SSH 字段）。
- A11 设备批量导入导出：CSV 批量导入、导出设备清单——老资产保留项，随设备管理页按新模型重新实现，不是新增功能。
- A12 配置模板素材：老平台的配置模板内容作为新平台模板的素材与口径参照（功能保留、实现重写）。

**Monitoring-deployment 侧（C 组，组件与部署口径）**

- C1 组件库全集：16 个组件（见 1.4 名单）全部可部署、可纳管，组件的版本、端口、依赖、健康探活方式逐件登记（注册表全量见第十章）。
- C2 多组件成套部署口径：源仓库六套 compose 所表达的组件组合与参数口径作为部署方案模板的素材；新平台以自有部署引擎与数据模型重新实现，不搬运 compose 文件。
- C3 VictoriaMetrics 指标链：vmagent 抓取/直写 → VM 存储 → vmalert 规则告警 → Alertmanager 通知的完整指标链路。
- C4 日志链素材：syslog-ng 接入、promtail 文件采集、Loki 存储的部署口径在册（平台日志功能本身原生实现，见 1.4；promtail 的写入目标待原生日志功能定版时二选一关闭，关闭前不许在链路图把 promtail 画成在用，见 10.1 风险登记）。
- C5 拓扑发现：topology 组件做 LLDP/NDP/LNP 邻居发现，喂平台设备拓扑（喂入口径：独立采集、全量快照推平台导入 API 落库为唯一事实源，不走「写 VM 靠标签查」，见 7.5）。
- C6 专项采集器在册：blackbox（拨测）、ipmi / redfish（带外硬件）、telegraf-gnmi（gNMI 遥测）、alloy（采集代理）均可按需部署。
- C7 Grafana 在册（optional）：可部署，预置看板由平台以「看板即代码」方式供给时逐张验收；平台默认看图不依赖它（见 1.4）。

### 2.2 功能补全清单 43 条（Must 13 / Should 21 / Could 7 / Won't 2）

**Must（一期必做，13 条）**

- B1 登录与账号体系：平台必须有登录与账号管理；无账号访问任一写接口被拒，登录失败锁定生效。归属：设计先行，N2 实现。
- B2 角色与权限分级：至少管理员/只读两级（预留三级位）；只读账号调用写接口一律在 API 层 403，不许只靠前端藏按钮。归属：N2。
- B3 统一审计：部署、下发、回滚、恢复、凭据解密使用、备份查看/下载等事件一张统一审计表承载，只追加不修改，可按人/对象/时间查并可导出。归属：N2 起随功能接入，MVP 前有查询页。
- B4 统一任务中心：部署/下发/备份/实测/装机引导五类长任务同列表可见、可取消，取消后状态落 cancelled 且执行器真停。归属：N4。
- B5 主机资产纳管：监控主机建档纳管（架构、OS、Docker 版本、磁盘、分组、标签、纳管状态）；未纳管主机不许被部署计划引用；退役走「先卸后销账」且历史可查。归属：档案字段先行，N2 实现。
- B6 组件全生命周期：除首次安装外，升级（走同一状态机、灰度一台先行）与卸载（保留数据/清数据两档，清数据二次确认）必须可用。归属：N4。
- B7 告警通知通道：一期邮件 + Webhook 两渠道封顶，逐渠道测试发送验活留痕；平台自告警走独立最小通道，不依赖被监控的那套 Alertmanager（拔掉它平台告警邮件仍达）。机器人渠道（钉钉/企微/飞书）为 Should，占收口段。归属：N4（机器人 N6）。
- B8 平台备份与恢复验证：平台自身数据（库、配置版本、凭据密文、审计等）按三级分类备份（必备/应备/明确不备；VM 时序数据一期不备，必须明示），备份清单带条数/大小/SHA-256、副本必须离机；恢复须在隔离环境演练并过五项自动核对，没演练过的备份不算数。归属：MVP 验收前最小闭环 + 首次演练（细则见 10.6）。
- B9 纳管验收向导：设备纳管七步流水线（档案、凭据、连通、SNMP 验证、MIB 匹配、采集集绑定、首轮数据确认，步名以第六章 6.1.5 为准），缺任一步的设备只进「纳管未完成」清单，每步留原始证据。归属：N3。
- B10 凭据档案与凭据健康巡检：凭据以命名档案管理、设备引用档案不复制值，改一处全网生效；巡检结果按认证失败/超时不可达/视图无数据/正常分类入库，与采集质量共用同一失败分类枚举。归属：表结构先行，N3 实现。
- B11 采集质量中心（含静默设备清单）：静默超 2 个采集周期的设备自动上榜；每轮样本数突降 >30% 有记录且可查原因分类；含 sysUpTime 回退（设备重启）检测。健康判定逻辑归既定四源合成口径（第七章），本条是其消费面（名单与原因），不许另起判定逻辑。归属：枚举与字段先行，N4 实现。
- B12 端口级视图：任一设备可见全端口状态/速率/错包，状态变化时刻为真实时间（ifLastChange 结合 sysUpTime 换算，不许展示 TimeTicks 原值）；光功率（DOM）字段预留、逐厂商点亮，核一家亮一家，不许假装有。归属：N3。
- B13 设备级 OID 实测：单台设备点选 OID 当场 GET 出返回值或明确失败分类，全程留痕进审计；护栏：默认 GET 级采样、限并发、单设备超时，全量 walk 仅限单设备且受大表黑名单拦截。归属：N3（护栏细则见 6.1.6）。

**Should（一期应做，21 条）**

- B14 全局搜索：一口搜出设备/OID/主机/组件四类结果分组返回；接口契约先行，实现排二期初段（老资产 A5 的产品化）。
- B15 平台全局设置页：阈值/并发/保留期等配置项有 UI 可改，读写过审计，每项标注生效方式（即时/重启）；一期只留配置项清单入设计，实现二期。
- B16 平台自检与运行状态页：可见各后台执行器最近成功时间，心跳停摆超阈值标红；执行器心跳表先行，实现 MVP 前最小版。
- B17 站内事件中心：部署失败、备份失败、健康转红等平台事件统一落事件表，可筛选可标已读；与 B7 外发渠道分工，事件口径与 SNMP Trap 严格分开、不许混称。
- B18 首次启动向导：空库首启强制走完「设主密钥 + 建管理员」两步才进首页。
- B19 计划任务管理：平台全部定时行为登记在一张计划任务表，可查可启停；任何私设定时器视为违规产出打回；一期最小版为列表 + 启停。
- B20 数据导出与报表：资产、部署记录、审计三样可导 CSV 且与页面列表口径一致；其中审计导出随 B3 在 MVP 前先行，其余二期。
- B21 期望—实际状态对账：有人绕过平台手工改目标机后，对账标出漂移且只报不自动改；对账字段先行，实现二期初段（配置漂移的常态对账另见 D2，两者同源同口径）。
- B22 定时巡检与巡检报告：按清单定时巡检，报告含磁盘水位/重启计数/备份成败，可导出可推送；巡检项清单先行，实现二期。
- B23 部署方案模板版本化与整场复刻：部署组合存为带版本的方案模板，导出导入后新站点可按主机映射生成部署计划，模板不含凭据明文；模板版本字段先行，实现二期。
- B24 离线交付工具链：离线包打包器自检通过才出包，导入向导校验和对不上即拦截；一期只做设计，实现二期。
- B25 部署凭据生命周期：凭据带有效期与状态，到期有提醒清单，退役主机凭据一键吊销且进审计；与 B10 共用一套凭据机制；MVP 前基础版（到期提醒 + 吊销）。
- B26 设备配置备份主链：SSH 拉取设备运行+保存双份配置对账、完整性校验、版本留存、去噪 diff、漂移生成事件；一期上限为手动拉取，定时拉取排二期（细则见 10.7）。归属：N6 收口段。
- B27 网段自动发现：扫指定管理网段，设备只进候选池、留痕、不自动纳管；实现二期初段（一期以 CSV 导入顶着）。
- B28 管理面可达性矩阵：多采集主机 × 设备可达性三态矩阵，与巡检实测一致，可筛不可达清单导出；探针结果表预留采集主机维度，实现二期。
- B29 硬件部件视图：ENTITY-MIB 部件清单与序列号可见（板卡/电源/风扇），状态读数核一家亮一家；实现二期初段。
- B30 固件升级后采集复核：固件版本变更触发采集对象存在性抽查，失踪对象自动摘除留痕；实现二期初段（一期靠 B11 样本数突变人工兜底；判定口径见 7.7）。
- B31 采集错峰与负载视图：部署计划生成时设备轮询偏移均匀分布（错峰口径 MVP 前入部署计划生成规则），数据新鲜度判定按各设备自己的应到时间算；负载视图实现二期。
- B32 SNMP 安全基线巡检：对存量设备做默认社区串/写权限敞口巡检，命中出清单；全程只读（判写权限靠分析备份文本，不发 SET 试探）；依赖 B26 配置文本先落地，实现二期。
- B33 SSH 开通模板库与开通后自动验收：A9 的升级版——SSH 开 SNMP 的模板按厂商入库，任一模板标「可用」必须有真机或靶机验证记录，开通下发后自动 GET 验收留底；首批限基线第一梯队厂商，一期后段随 SSH 开通功能重写那一包（细则见 6.4.5）。
- B34 设备维护窗口标记：设备表带维护窗口字段（起止 + 事由），窗口内健康显「维护中」独立态、不计异常统计、采集不停、判定分离；字段先行，最小联动一期后段。

**Could（二期候选，7 条）**

- B35 API 访问令牌与 OpenAPI 文档：供外部系统将来对接，二期立项时再定验收。
- B36 标签体系与保存视图：跨对象的标签与个人保存视图，二期。
- B37 示例数据集一键载入/清除：培训演示用，必须等真实数据链路稳了才许做，二期。
- B38 变更窗口与部署静默：现场变更窗口内抑制部署类动作与告警，二期。
- B39 平台高可用与多站点：一期只留站点字段与「状态全在库」的设计余地，实现二期。
- B40 目标机残留清理与平台退场：试点退场时清净目标机残留，二期。
- B41 组件跨主机迁移：组件实例与主机是引用关系（不焊死）的前提写入设计，迁移功能本身二期。

**Won't（一期明确不做，2 条）**

- B42 Trap 事件中心：一期状态判定归轮询 + vmalert，Trap 不进判定链、不上图、不呈现事件标记；一期仅在设备档案留 trap 目标与开关字段、设计中写明二期口径与三条铁律（不进判定链、风暴抑制先于落库、与轮询对账），留口字段可见即算一期通过；二期是否升 Must 届时再议。与设备 syslog 日志严格分开：日志是证据面（见 9.1），Trap 是事件面，不许混淆。
- B43 设备配置恢复下发：把备份配置推回设备的高危动作，一期不做——先有经验证的下发灰度/回滚闭环，才有资格谈恢复下发，顺序不许反；一期出现实现即越界打回，二期单独评估。

### 2.3 用户变更单新增项（变更 001 / 002 / 012，去重后单列）

- D1 设备批量动作（变更 001 新增部分）：在设备列表批量做连通性校验、凭据校验、OID 实测、改分组、换凭据；定级 Should，顺序锁死在 B13 单点实测之后（先有单台、再有批量），随设备域工作包实现；批量动作登记为统一任务类型、全程留痕接 B3 审计；护栏同 B13（限并发、单设备超时、walk 限制，细则见 6.1.6）。注：变更 001 中的批量导入导出已在 A11 计为老资产保留，不在此重复立账。
- D2 已部署组件配置可在平台直接修改（变更 012 新增二）：平台唯一事实源 + draft 编辑模型（见 1.5 第 4 条）；编辑器为文本编辑 + 校验标红 + diff 双栏 + 版本列表封顶形态（一期不做字段表单化编辑器，实现规格见 9.3）；下发前过校验链：五项 P0 校验（目标版本试加载、module 引用闭合、内容完整性与删 OID 影响显形、OID 出处校验未核默认拦死且一期不开「知情强制下发」活口、walk 范围护栏，细则见 8.3）、按 module × 型号/固件组合抽验（每组合至少 1 台、只 GET 本次改动 OID、任一不过整单拦截）、高危四类门禁（凭据类全量预验 + 强制灰度、采样周期改动过开销账复核、大表开启默认拒绝只许低频专项、删/改 module 与 auth 须影响面清单 + 二次确认 + 强制灰度，细则见 8.4）；下发走三闸（校验针对当前 content_hash、expected_active_hash 乐观锁、目标可达才建单）+ 相撞时的闸四；漂移对账常态只比哈希、看差异才拉全文（算完即弃只留 diff 摘要），只标不自动覆盖，处置二选一（收编为平台 draft 经人确认生效，或一键按当前版本重下发收敛）。收编全链（拉全文 → 收编 draft → 定性）可后置，不挡编辑主链。
- D3 配置备份（变更 002）：分两层——次层「平台自身数据备份」即 B8（Must，细则 10.6）；主层「设备配置备份」即 B26（Should，N6，细则 10.7），恢复下发即 B43（Won't）。三者已在 43 条内计账，本条只作出处索引，不重复立项。
- D4 主机 Agent（变更 012 新增一 + 变更 013 深挖定版）：监控主机上部署平台 Agent，本地监控已部署组件状态并上报；执行化阶段兼任部署执行与配置落地主通道。分阶段与准入的 PM 复核定版、协议、本体工程、执行面全规格统一见第十一章，本条不重复立账。
- D5 生效验证统一口径（变更 012 连带定版，适用所有下发）：版本状态只用一套状态机 `dispatched → verifying → active`，失败进 `verify_failed`；三步终判全过才许推进 active（步一进程级、步二抓取级、步三数据级由采集侧终判，样本数与 diff 期望对账、非预期突降 >30% 判败）；观察窗按受影响设备自己的采集周期档各算各的，超 2 个完整周期无新样本判败；判败默认自动回滚一次，双败挂起叫人；需重启生效的组件逐实例滚动验活；回执三级信号（文件哈希落地 / 组件生效信号 / 三步全过）只作审计证据字段，不作状态名；vmalert 规则类下发为变体。全文定版见 8.2，本条只作出处索引。
- D6 健康合成与 Agent 的关系（变更 012 连带定版）：健康判定沿四源合成（源一部署记录、源二平台探活、源三数据面 up/scrape、源四设备数据新鲜度），不新增第五源；Agent 本地探活并入源二，与平台侧探活是同源双通道，源二内部先按双通道合成表合再进四源取最差；两路观测分开落原始观测表、冲突打标记留痕。两种冲突定版：Agent 说活但数据面没数 → 按数据面判红（注记「进程存活、数据面断流」）；Agent 失联但数据面正常 → 组件不许判红，源二退单通道，失联只处置 Agent 自己。Agent 在图上只作主机容器徽标，不成节点、不进着色、不画边。全文定版见 7.1/7.2，本条只作出处索引。

---

## 三、平台本体：技术栈、工程结构与数据模型（开发实现规格）

本章是给执行者的施工图：读完应能直接建表、定接口、写代码；凡写「定死」的，不许执行时自创；凡写「占位」的，按占位口径实现并登记占位清单。

**全局铁律（违反即返工）**：①状态必须真实——拿不到显「未知」置灰，不许默认值涂绿；②缺失值填 NULL，禁止填 0 冒充；③一切时间排序、判活、新鲜度以平台接收时间 `ts_recv` 为权威，设备/Agent 本地时间只作参考列；④前端永不传原生查询语言（MetricsQL/LogQL/FTS 原始语法一律后端模板拼装）；⑤长操作一律任务化，POST 只建任务返 ID，进度走 SSE，禁止 HTTP 同步等长活；⑥写库走单写通道串行化，事务短小；⑦所有外部调用（SSH/SNMP/HTTP）必须带 context 超时。

### 3.1 选型定版

| 层 | 选型 | 理由（一句） |
|---|---|---|
| 后端 | Go + Gin | 与老平台同栈、单二进制易离线部署，并发与超时控制成熟 |
| 平台存储 | SQLite（WAL 模式） | 一期规模（主机≤5、设备≤200）单文件足够，零运维；到顶线见 3.3 |
| 指标存储 | VictoriaMetrics（组件） | 平台自选核心存储，配置生成与取数口都对它编程，不引 Mimir |
| 日志存储 | SQLite 月分库 + FTS5 | 原生实现、二开可控，形态与验收口径见 3.8 与 9.1 |
| 前端 | React 18 + TypeScript + Vite | 类型从 API 契约长出，禁满屏 any；构建产物自包含，禁公网 CDN/在线字体 |
| 图渲染 | AntV G6（Canvas） | 数百节点走 Canvas；布局与状态解耦、坐标持久化（见第五章） |
| 曲线图 | uPlot | 轻、快，缺口断线等 V 规则可控（见 5.3） |
| 代码编辑 | CodeMirror 6 | 体积与离线打包友好；不上 Monaco |
| 火焰图 | speedscope（嵌入现成件） | 渲染零自研，只做数据适配（见 9.2） |

### 3.2 工程结构（目录定死）

```text
backend/
  cmd/server/main.go            入口：装配、优雅退出
  internal/
    api/                        Gin 路由与 handler，只做参数校验与契约出入参
    service/                    业务服务：graph/health/deploy/configgen/configedit/logs/pathsvc/profile
    repo/                       数据访问层，所有 SQL 只许出现在这里
    model/                      表结构对应的结构体与枚举（枚举集中定义，禁散落字符串）
    migrate/                    编号 SQL 迁移文件 + schema_migrations 版本表，只进不改
    seed/                       组件种子脚本产物加载（components.yaml → DB）
    worker/                     后台任务：健康合成、拓扑导入、日志摄入、对账、清理
    sshx/                       HostChannel 抽象（SSH 实现 + Agent 实现预留）
    vmclient/                   VM 查询代理（模板化 MetricsQL，护栏在此层强制）
  configs/                      平台自身配置样例
frontend/
  src/api/                      按契约生成的 TS 类型与请求函数
  src/components/               全平台唯一实现：TimeRangePicker/SeriesChart/LogStreamList/ObjectHeader/StateBadge/EvidenceChip/EmptyState
  src/pages/                    graph/devices/components/hosts/logs/config/tasks/audit/settings
  src/store/                    Zustand：仅镜像 DrillContext 与会话态，禁大一统全局 store
deploy/                         平台自身 compose/安装脚本（与被纳管组件的部署模板分开存放）
```

### 3.3 平台存储到顶线（触发即立项迁移）

SQLite 撑不住的量化线：并发写持续排队 >200ms、平台库 >10GB、或出现跨机高可用需求——任一触发，存储层迁移另行立项；在此之前不许提前引入外部数据库增加部署面。日志库独立月分库，不占平台主库配额。

### 3.4 迁移与种子纪律

迁移文件编号递增、只进不改，已执行迁移禁回头编辑；种子脚本扫描源仓库 `config/` 生成 components 数据，**禁止手敲组件清单**；每次启动校验 schema 版本与种子版本，不一致拒绝启动并报错显形。

### 3.5 数据模型通用约定

主键 `id INTEGER PRIMARY KEY`（自增）；时间一律存 UTC 毫秒整数 `*_at INTEGER` 或 `ts_* INTEGER`，展示层才转时区；布尔存 INTEGER 0/1；枚举以 TEXT 存、取值在 model 层集中定义，禁在业务代码里散写字面量；所有表带 `created_at`，业务表带 `updated_at`；凡「删除」默认软删 `deleted_at`，仅日志原始观测类按保留期硬清。各表只列关键字段，全字段照表内清单建。

### 3.6 账号、会话、审计、任务

**users**：`id, username TEXT UNIQUE, password_hash TEXT, role TEXT(admin|operator|viewer), status TEXT(active|disabled), last_login_at, created_at, updated_at`。密码只存哈希（bcrypt/argon2），禁明文与可逆加密。索引：`username`。

**sessions**：`id, user_id FK, token_hash TEXT UNIQUE, expires_at, ip TEXT, user_agent TEXT, created_at`。登出与改密即吊销。

**audit_log**（只增不改，禁 UPDATE/DELETE 业务路径）：`id, actor_id, actor_name TEXT, action TEXT, target_type TEXT(component|component_instance|host|device|credential|deploy_order|config_target|config_version|agent|backup|user), target_id TEXT, config_version_from INTEGER, config_version_to INTEGER, diff_summary TEXT, result TEXT(success|failed|partial), error_class TEXT, task_id INTEGER, detail JSON, created_at`。索引：`(target_type,target_id)`、`(created_at)`、`(actor_id)`。下发当时必须生成 diff_summary 落库，事后补不回历史——此为硬要求。

**tasks**（统一任务中心，一切长操作入此表）：`id, kind TEXT(deploy|config_dispatch|snmp_test|oid_batch_test|backup|restore|profile_capture|topology_import|health_check), title TEXT, status TEXT(queued|running|succeeded|failed|partial_failed|cancelled), progress INTEGER(0-100), idempotency_key TEXT UNIQUE, payload JSON, result JSON, error_class TEXT, error_msg TEXT, created_by, started_at, finished_at, heartbeat_at, created_at`。执行器以 `heartbeat_at` 自证存活；超阈值无心跳的 running 任务由巡检置 failed（终态兜底，禁永久「执行中」）。索引：`(status)`、`(kind,created_at)`。

**task_events**（SSE 事件源，带序号可补拉）：`id, task_id FK, seq INTEGER, type TEXT(progress|log|state|done), payload JSON, created_at`；唯一约束 `(task_id, seq)`。SSE 断线重连按 last_seq 补拉，禁前端轮询全量。

### 3.7 主机、Agent、凭据

**hosts**（监控主机资产）：`id, name TEXT, mgmt_ip TEXT, ssh_port INTEGER, ssh_user TEXT, credential_id FK, os TEXT, arch TEXT, agent_expected INTEGER(0/1), status TEXT(unknown|reachable|unreachable), last_probe_at, remark TEXT, created_at, updated_at, deleted_at`。`agent_expected=1` 而无在线 Agent 时主机档案必须显形「应装未装」。

**agents**：`id, host_id FK UNIQUE, agent_version TEXT, token_hash TEXT, status TEXT(online|offline|unknown|not_installed), boot_id TEXT, last_seq INTEGER, last_seen_at INTEGER(ts_recv), capabilities JSON, self_cpu_pct REAL NULL, self_mem_bytes INTEGER NULL, registered_at, created_at, updated_at`。平台只存 token 哈希；同 token 换 machine-id 出现即拒绝并告警。执行化阶段在本表 capabilities JSON 内承接协议协商结果（`proto_min/proto_max` 两键，见 11.5），不另加列。

**credentials**（凭据档案）：`id, name TEXT, kind TEXT(snmp_v2c|snmp_v3|ssh_key|ssh_password|device_config_ssh), secret_enc BLOB, secret_fingerprint TEXT, owner_scope TEXT, last_check_at, last_check_result TEXT(ok|auth_failed|unreachable|unknown), created_at, updated_at`。密文以平台主密钥加密，主密钥只驻内存/独立密钥文件，禁与库同处一文件；凭据明文永不回显前端，只回指纹与掩码。

**exec_tokens**（阶段二执行令牌，WP-10 建表启用，结构在 WP-01 设计中预留）：`host_id INTEGER PRIMARY KEY, holder TEXT(agent|ssh_fallback), epoch INTEGER（单调递增、永不复用）, order_id INTEGER NULL, issued_at, expires_at, granted_by TEXT, status TEXT(active|revoked), revoked_by TEXT NULL, revoked_at INTEGER NULL, revoke_reason TEXT NULL`。令牌只由平台一处发放（行级锁/唯一约束），设计见 11.8。

### 3.8 设备域表

**device_groups**：`id, name TEXT UNIQUE, remark TEXT, created_at`。

**devices**：`id, name TEXT, ip TEXT, port INTEGER(默认161), credential_id FK, group_id FK, vendor TEXT, model TEXT, sys_object_id TEXT, firmware TEXT, host_id FK(归属采集主机,一台设备唯一归属), collect_interval_sec INTEGER(60|120|300), data_mode TEXT(pull|push，Telegraf/Categraf 类采集器实例必填、设备侧可空), syslog_transport TEXT(tcp|udp|none), syslog_configured INTEGER, last_log_received_at INTEGER NULL, status TEXT(unknown|collecting|silent|auth_failed|unreachable), first_seen_at, last_seen_at, created_at, updated_at, deleted_at`。索引：`(host_id)`、`(group_id)`、`(status)`。「静默设备」= status=silent 或 last_seen_at 超阈值，由采集质量中心出清单。设备档案的完整字段口径（身份组/采集组/留底组）见 6.1.1，建表时须一次落全，本表所列为最小集，缺字段后补即返工。

**device_ports**（端口级视图）：`id, device_id FK, if_index INTEGER, if_name TEXT(归一化后), if_descr TEXT, oper_status TEXT, admin_status TEXT, speed_bps INTEGER NULL, last_change_at, updated_at`；唯一 `(device_id,if_index)`；if_name 归一化在平台导入侧执行，失败留痕不许静默改名。

**mib_packages**（MIB 资产）：`id, vendor TEXT, name TEXT, version TEXT, file_path TEXT, compile_status TEXT(ok|failed|partial), compile_error TEXT, oid_count INTEGER, uploaded_by, created_at`。编译失败必须显形，禁残缺 MIB 静默放行（校验口径见 6.2.2）。

**oid_selections**（勾选集）：`id, device_id FK, module TEXT, oid TEXT, oid_name TEXT, metric_key TEXT, enabled INTEGER, created_at`；唯一 `(device_id,module,oid)`。

### 3.9 组件与实例表

**components**（注册表，种子生成）：`id, key TEXT UNIQUE, name TEXT, origin TEXT(seed|platform_extension), optional INTEGER, category TEXT(storage|scrape|snmp|alert|log|tracing|profile|viz|probe|topology|agent_proxy), description TEXT, created_at`。Grafana/Loki 标 optional=1；Tempo/Pyroscope 为 origin=platform_extension 且 optional=1，仅表示可部署。注册表全量条目与字段口径见第十章。

**component_versions**：`id, component_id FK, version TEXT, image_digest TEXT(锁 digest，禁只记 tag), ports JSON, depends_on JSON, config_templates JSON, effect_mode TEXT(reload|restart|unknown，未核实=unknown 且按 restart 处理), min_agent_version TEXT NULL, created_at`；唯一 `(component_id,version)`。

**component_instances**：`id, component_id FK, version_id FK, host_id FK, name TEXT, data_mode TEXT(pull|push|na), expected_version TEXT, agent_managed INTEGER, unit_name TEXT NULL, container_name TEXT NULL, health_probe JSON(类型 http|tcp|process + 端点/端口), status TEXT(unknown|deploying|running|degraded|down|undeployed), created_at, updated_at`。索引：`(host_id)`、`(component_id)`。

**deploy_orders**：`id, task_id FK, order_type TEXT(install|upgrade|uninstall|config_update), plan_hash TEXT, status TEXT(draft|queued|running|succeeded|partial_failed|failed|rolled_back), targets JSON, steps JSON, idempotency_key TEXT UNIQUE, created_by, started_at, finished_at, created_at`。失败策略定版：单台停、余机续、整单记 partial_failed，不自动回滚已成功主机，失败台从检查点续装（部署引擎全规格见第十章；裁决注记：部署篇曾用的 pending/prechecking/executing 状态名不作订单状态枚举——预检是 running 内的阶段标记，订单状态以本表枚举为唯一权威）。

### 3.10 配置域表

**config_targets**：`id, instance_id FK, file_path TEXT, format TEXT(yaml|toml|ini|conf|text), active_version_id INTEGER NULL, drift_status TEXT(in_sync|drifted|host_unreachable|never_dispatched), last_drift_check_at, created_at, updated_at`；每目标至多一条 active。

**config_versions**：`id, target_id FK, version_no INTEGER, origin TEXT(generated|edited|imported_from_host|rollback), base_version_id INTEGER NULL, content TEXT, content_hash TEXT, diff_summary TEXT, validation_result JSON NULL, validated_at INTEGER NULL, status TEXT(draft|generated|dispatched|verifying|active|dispatch_failed|verify_failed|superseded|rolled_back), deploy_order_id INTEGER NULL, created_by, created_at`；唯一 `(target_id,version_no)`、`(target_id,content_hash)`。状态机：draft→generated→dispatched→verifying→active；edited/imported 来源跳过 generated；verifying 的超时判败以 8.2 的周期制为准（超 2 个完整周期无新样本判败），180s 只作无周期信息时的兜底值；active 推进只许验活通过或收编采纳特例（仅 imported 来源、全程审计）。

**config_drift_checks**：`id, target_id FK, checked_at INTEGER, check_via TEXT(agent_hash|ssh_fetch), platform_active_hash TEXT, host_observed_hash TEXT, result TEXT(in_sync|drifted|host_unreachable|never_dispatched), diff_summary TEXT, triggered_by TEXT, created_at`。

**effect_matrix**（生效矩阵，数据落表不写死代码）：`id, component_id FK, config_kind TEXT, effect_mode TEXT(reload|restart), verified INTEGER(0/1，未核实 0 且下发锁定), note TEXT, updated_at`。MVP 五件（VM/vmagent/snmp_exporter/vmalert/Alertmanager）首批条目必须入库，其余逐件核实后解锁（矩阵条目全表见 8.5）。

### 3.11 关系图与健康表

**graph_nodes**：`id, kind TEXT(component_instance|host|device|device_port|agent(预留未启用)), ref_id TEXT, label TEXT, layer TEXT(collect|ingest|store|present), host_id INTEGER NULL, created_at, updated_at`；唯一 `(kind,ref_id)`。节点身份字段与 6.3.2 标签契约、审计 target_id 同一 ID 体系。`agent` 取值只预留不启用：Agent 不成图节点（见 7.2）。

**graph_edges**：`id, src_node_id FK, dst_node_id FK, origin TEXT(config_ref|discovery|deploy), relation TEXT(scrape|remote_write|query|dispatch|lldp|ndp|lnp|depends), primary_binding_id INTEGER NULL, last_seen_at INTEGER NULL, expires_at INTEGER NULL, state TEXT(confirmed|unilateral|stale|expired), created_at, updated_at`。两类边分权分命：config_ref/deploy 边由平台配置与部署记录决定；discovery 边由拓扑快照决定，带 last_seen/expires 衰减。拓扑边四态定版：单边待确认=虚线 unilateral；缺失 1 轮=stale；连续缺失 2 轮移出图面保留记录=expired；来源断供 >3 轮整体置灰。缺失数据一律显未知，禁显 0。

**edge_metric_bindings**：`id, edge_id FK, metric_key TEXT, promql_template TEXT, role TEXT(primary|aux), unit TEXT, created_at`。边的状态只由唯一 primary 绑定决定；待核实指标名（exporter/vmalert 的 /metrics 未对齐前）禁入判定链，只许作 aux 展示（边指标全表见 7.3）。

**metric_dictionary**（指标字典，V12）：`id, metric_key TEXT UNIQUE, name TEXT, type TEXT(gauge|counter), unit TEXT, wrap_bits INTEGER(32|64), source_component TEXT, description TEXT, created_at`。可视化与根因取数前必须先查字典，无字典条目不许上图（字典字段口径以 6.2.5 为准，含 enum/discrete-count 类型在字典登记时的扩展说明）。

**health_observations**（合成结果历史，保留 ≥30 天）：`id, node_kind TEXT, node_id TEXT, state TEXT(ok|warn|down|unknown|grey), sources JSON(四源各自结论与时间), probe_conflict INTEGER, basis JSON(探活来源/时刻留痕), computed_at INTEGER, created_at`。索引：`(node_kind,node_id,computed_at)`。

**health_policies**（合成口径落表）：`id, scope TEXT(global|component|device), scope_key TEXT, down_cycles INTEGER(默认3), warn_cycles INTEGER(默认1-2), freshness_sec INTEGER, vm_unreachable_grey INTEGER(默认1), updated_at`。合成规则定版：四源=部署记录+平台探活（含 Agent 本地一路，见 7.2）+up/scrape 数据面+设备新鲜度；数据面 ≥3 周期缺失判红、1–2 判黄；VM 不可达全场置灰；Agent 说活但数据面没数按数据面判红；Agent 失联但数据面正常不判红。**裁决注记：本表不设 probe_precedence（探活优先级）取值位——双通道合成采确定性合成表（7.2），优先级机制已驳回，不许实现。**

**graph_layouts**：`id, view TEXT(component|topology|overlay), node_id TEXT, x REAL, y REAL, collapsed INTEGER, updated_at`；唯一 `(view,node_id)`。布局只在结构变化时重算，状态刷新禁重排。

**component_status_observations**（双路原始探活，保留 7 天滚动清）：`id, host_id, instance_id INTEGER NULL, source TEXT(agent_local|platform_probe), process_state TEXT, port_state TEXT, health_state TEXT, version_observed TEXT NULL, started_at INTEGER NULL, restart_count INTEGER NULL, cpu_pct REAL NULL, mem_bytes INTEGER NULL, config_hashes JSON, ts_agent INTEGER, ts_recv INTEGER, seq INTEGER, created_at`。两路分开存、永不互覆；映射不上 instance 的进待认领，不静默丢。

**topology_snapshots**：`id, host_id, batch_id TEXT, received_at INTEGER(ts_recv), payload JSON, edge_count INTEGER, status TEXT(applied|rejected), created_at`。拓扑唯一事实源=平台落库快照，禁「写 VM 靠标签查拓扑」。

### 3.12 日志存储表（月分库，与主库分离）

每文件 `logs-YYYYMM.db`，按 `ts_recv` 的月份切分，文件内两表：

**log_entries**：`id INTEGER PRIMARY KEY, ts_recv INTEGER NOT NULL, ts_dev INTEGER NULL, ts_ingest INTEGER, device_id INTEGER NULL, raw_host TEXT, facility INTEGER, severity INTEGER(0-7 原始整数), program TEXT, raw TEXT NOT NULL, parse_state TEXT(parsed|unstructured), idem_key TEXT UNIQUE`。索引：`(device_id,ts_recv)`、`(ts_recv)`。`raw` 必须取自 syslog-ng 落盘的未加工原始报文段，禁字段重组；`idem_key`=（来源主机+落盘文件标识+字节偏移）哈希，冲突跳过并计入对账。虚拟表 `log_entries_fts USING fts5(raw, program)` 与主表同步。

**log_meta**（库内自描述）：`key TEXT PRIMARY KEY, value TEXT`，存 schema 版本与本库起止 ts_recv。

主库侧登记表：**log_shards**（`id, month TEXT UNIQUE, file_path TEXT, min_ts_recv, max_ts_recv, row_count, status TEXT(active|sealed), created_at`）、**log_ingest_offsets**（`id, host_id, file_id TEXT, byte_offset INTEGER, updated_at`，写成功才推进偏移）、**log_drop_counters**（`id, device_key TEXT, window_start INTEGER, dropped_count INTEGER, created_at`，限速丢弃按设备计数，检索结果必须显形本窗丢弃数）、**log_recon_daily**（`id, day TEXT, device_key TEXT, filed_count INTEGER, ingested_count INTEGER, dropped_count INTEGER, diff INTEGER, created_at`，三方对账：落盘=入库+丢弃，diff≠0 进采集质量中心）。

### 3.13 其余登记表

**platform_backups**：`id, kind TEXT(scheduled|manual|pre_restore), file_path TEXT, size_bytes INTEGER, sha256 TEXT, includes TEXT(平台库/配置/密钥文件分开标注), status TEXT(created|verified|restored|failed), created_by, created_at`。密钥文件单独导出、分开保管，备份记录里只记有无不记内容。

**evidence_refs**（根因/下钻统一引用结构）：`id, type TEXT(metric|log|graph|audit|version), ref TEXT, from_at INTEGER, to_at INTEGER, summary TEXT, created_at`。五类证据共用此结构，禁百分比置信，档位只许：已证实/强嫌疑/仅时间相关。

**placeholder_apis**（占位登记）：`id, method TEXT, path TEXT, reason TEXT, planned TEXT, created_at`。所有未实现接口返回 501 并在此登记，清单页可查，禁空接口返成功装实现。

表计数小结：本章共定义 46 张表（含日志月分库内 2 张逻辑表、主库登记 4 张、exec_tokens 预留表 1 张；表数口径 2026-10-31 副线A 对齐 DESIGN 定版数——§3.9 记 41 张、§014.4 变更 014 新增五张台账表后为 46，见文末修订留痕）。

---

## 四、API 契约全量

统一约定：前缀 `/api`，版本前缀不偷改字段语义；统一错误结构 `{code, message, details}`；列表接口统一 `page/page_size`（或游标，日志走游标）+ 明确排序；写操作进 audit_log；未实现一律 501 + 进 placeholder_apis 登记，禁写壳返成功。

### 4.1 三组只读 API（首批必实现）

| # | 方法与路径 | 入参 | 出参要点 |
|---|---|---|---|
| 1 | `GET /api/components` | category/optional 过滤、分页 | 组件注册表行：key/name/origin/optional/版本数 |
| 2 | `GET /api/components/:key` | — | 组件详情 + 版本列表 + 生效矩阵条目 |
| 3 | `GET /api/components/:key/versions` | 分页 | version/digest/ports/depends_on/effect_mode |
| 4 | `GET /api/hosts` | status 过滤、分页 | 主机行 + agent 三态呈现（未装/在线/失联） |
| 5 | `GET /api/hosts/:id` | — | 主机详情 + 实例清单 + Agent 状态 |
| 6 | `GET /api/graph` | view=component\|topology\|overlay | nodes[]+edges[]：含 state、host 分组、布局坐标、数据时间；规模护栏见 5.1 |
| 7 | `GET /api/graph/nodes/:id` | — | 节点下钻：关联配置（哪个文件的哪个参数）、实例状态与四源依据 |
| 8 | `GET /api/graph/edges/:id` | — | 边详情：绑定指标、primary 判定依据、配置文件来源行 |

### 4.2 取数口（后端代理，前端禁传原生查询语言）

| # | 方法与路径 | 入参 | 出参/护栏 |
|---|---|---|---|
| 9 | `POST /api/metrics/series` | 指标目录 key 或边绑定 id、anchor、from/to、step 档位 | 序列点集；护栏：单查点数上限 ≈11000、单用户并发 ≤4/全局 ≤16、超时 30s 熔断、超 500 序列强制聚合；计数器后端差分出速率 |
| 10 | `GET /api/graph/edges/:id/series` | from/to | 该边 primary 指标曲线（走同一取数内核） |
| 11 | `POST /api/logs/search` | device_id 或 group_id、from/to（按 ts_recv）、keywords[]（AND，后端转 FTS5 短语查询）、severity_max、facility/program、cursor | 倒序结果 + 原文高亮片段 + 本窗限速丢弃数 + 空态四态（未配置/已配置零到达/摄入积压/真无数据）；游标分页禁 offset。**裁决注记：本口数据源为平台原生日志月分库（3.12），不是 Loki 代理——早期「后端代理查 Loki」口径已被原生化定版取代，接口签名不变。** |
| 12 | `GET /api/graph/path` | from_kind/from_id/to_kind/to_id、max_hops（默认 16、硬上限 32、超限 400）、include_unconfirmed（默认 false） | `path_state: found\|broken\|no_path\|endpoint_unmanaged\|trial`、hops[]（进出端口 ifName、edge_state、source_proto、evidence_grade、last_seen_at）、path_freshness_at（沿途最小值）、weakest_grade、degraded{at_seq,kind,last_seen_at}、固定 note「拓扑连通路径，非流量转发路径」；只许标断不许拼假路（分级与呈现红线见 7.6） |

### 4.3 DrillContext 契约

```text
DrillContext（URL query 可承载，前端 store 只做镜像）：
  anchor_kind : component_instance | host | device | port | edge | alert | topology_node
  anchor_id   : 与 graph/审计同一 ID 体系
  from / to   : UTC 时间窗；window_preset: 1h|6h|24h|7d|custom
  via_evidence: 可选 evidence_id
```

规则：任何视图必须可由 DrillContext 深链打开（刷新不丢）；互跳只换 anchor 与视图、永不丢时间窗；目标视图无数据返回 `available:false + reason` 空态，禁白屏、禁拿别的对象垫数据。

### 4.4 写类 API（预留清单，契约先行、按工作包点亮，未点亮返 501）

认证与账号：`POST /api/auth/login|logout`、`GET /api/auth/me`、用户管理 CRUD（admin）。
设备域：设备 CRUD、分组 CRUD、CSV 批量导入/导出、批量动作（连通/凭据校验/OID 实测/改分组，全部任务化）、`POST /api/devices/:id/oid-test`（单 OID GET 实测，任务化回结果，大表黑名单拦截全量 walk）。
采集配置：勾选集保存、配置生成（四引擎：snmp.yml/telegraf/categraf/vmagent scrape）、生成前校验、diff 预览——走 config_versions 状态机。
MIB 库域（change-017 定版 8，2026-11-04 回写）：P0 六条已点亮——`GET /api/mib-packages/:id`（包详情：逐文件解析状态/manifest_state/content_hash/origin）、`PATCH /api/mib-packages/:id`（启停）、`GET/POST /api/mib/scan-roots`（扫描根登记：绝对路径只读仅 admin，软链逃逸 400 拒）、`POST /api/mib-scans`（任务化扫描 diff 预览）、`POST /api/mib-scans/confirm`（人确认入库，only 白名单空=全部）、`POST /api/mib-packages/import`（zip 导入五形态）；品牌树 `GET /api/mib/brands` 同批点亮。P1 三条（2026-11-04 mibmodule 遗留线补齐）：`GET /api/oid-tree/children`（懒加载，见 6.2.8）、`DELETE /api/mib-packages/:id`（带引用检查，被引用返 409，见 6.2.8）、勾选集 group_id 维度（oid_selections 行级 device_id XOR group_id 恰一维度，见 6.2.9）。读侧 `GET /api/oid-tree`（6.2.3）同批在位。生成侧不新增端点。
部署：`POST /api/deploy-orders`（带 idempotency_key）、`GET /api/deploy-orders/:id`、回滚、SSE `GET /api/tasks/:id/events`。
配置在线编辑 12 条：见 9.3 的 API 表，逐条照录。
Agent 监控面 4 条 + 执行面 3 条：见 11.4 与 11.6。
运维：平台备份/恢复、凭据巡检、拓扑快照导入 `POST /api/topology/snapshots`（全量快照、origin=discovery 落 graph_edges；路径别名 `/api/topology/ingest` 同一入口同一 schema，不许两套实现）、采集质量查询（静默清单/对账差额/未归属日志）。
写类 API 逐条以契约条目进 DESIGN，未实现者 501 登记。

---

## 五、前端规格

### 5.1 信息架构与链路图单页

整站导航（深色运维控制台）：**链路图（首页）/ 设备 / 组件库 / 主机 / 配置 / 任务中心 / 采集质量 / 日志 / 审计 / 设置**。链路图单页规格：

- 数据只来自真 API（`GET /api/graph` 等），演示数据必须在界面与代码中双打标，且节点状态全显「未知」，不许涂绿充数。
- 同图双层：组件层与设备拓扑层共用画布与坐标，默认单层显示，叠加全显上限 ≤150 节点、组件层+拓扑合计护栏为节点 ≈280/边 <800，超限走聚合折叠（同主机同类实例折叠为组节点）。
- 布局与状态解耦：布局只在结构变化时计算，坐标落 graph_layouts 持久化；SSE 只推状态补丁（节点/边 state 与徽标）与结构事件（新增/删除节点边），状态刷新禁重跑布局、禁节点跳位。
- 交互：节点按主机分组容器呈现；Agent 只作主机徽标不独立成着色节点；点节点/边下钻走 DrillContext；边状态色与节点健康色全平台一套语义（正常/警告/异常/未知灰），未知必带数据时间标注。

### 5.2 共用组件（全平台只许一份实现）

`TimeRangePicker`（预置档+自定义+step 回显+数据时间标注）、`SeriesChart`（uPlot，多序列、缺口断线、禁补 0）、`LogStreamList`（虚拟列表、倒序、高亮、原文展开）、`ObjectHeader`+`StateBadge`（健康徽标唯一渲染处）、`EvidenceChip/EvidenceList`（五类证据引用统一渲染，点击按 DrillContext 直达定位）、`EmptyState`（available/reason/数据时间三件套）。各做各的只许三样：路径高亮渲染（复用图画布加高亮模式）、日志查询表单、L2 预置盘渲染器（声明式定义吃图元）。

### 5.3 V1–V12 绘图规则（可视化硬约束，逐条有落点才算实现）

| 规则 | 落点 |
|---|---|
| V1 计数器必须差分出速率、禁原值上图 | 取数口后端差分，前端只画速率 |
| V2 计数器回绕/清零处理 | 后端按 wrap_bits 处理回绕，清零点打断 |
| V3 重启标记叠加 | uptime/started_at 变化点以 annotation 叠加 |
| V4 无数据与 0 异形 | 缺口留空，0 是真值照画，禁混淆 |
| V5 禁补零跨缺口连线 | SeriesChart 断线渲染，红线级 |
| V6 粒度不细于采集周期 | step 下限=实例采样周期，Picker 联动 |
| V7 字节/比特禁混，利用率分母用 ifHighSpeed | 字典 unit 驱动换算，模板定死 |
| V8 状态画带不画线 | 状态类序列用 band 图元 |
| V9 超线速/负速率标异常 | 后端异常点标记，前端异色 |
| V10 翻动标记叠加 | 端口/链路状态翻动事件 annotation |
| V11 离散计数阶梯线 | 字典 type 驱动插值方式 |
| V12 指标字典带 type/unit/回绕位数且先行 | metric_dictionary 先于可视化开工 |

V2/V4/V5 为红线级验收项，L1 下钻曲线与 L2 预置盘 5 张（平台总览/组件运行/设备总览/端口流量/采集质量）逐张按本表验。SNMP 域侧的字典与数据口径责任见 6.2.5 与 6.5。

### 5.4 前端纪律

服务端状态走 React Query、跨页上下文只镜像 DrillContext；OID 树必须虚拟树+子节点懒加载，勾选状态用 Set 建模、父子联动写纯函数可单测；首屏 JS 有体积预算，图表与编辑器按路由懒加载；所有静态资源自包含打包。

---

## 六、SNMP 域规格（设备、MIB、采集与配置生成）

本章是 SNMP 域的实施唯一口径。凡写「定版」「不许」「必须」的，都是已经过评审裁决的口径，不许在实现时自行改述、降级或留活口；凡标「待核」的，是证据未齐的项，按标注的关闭条件办。

### 6.1 设备域

#### 6.1.1 设备档案字段（数据模型定版，字段后补即返工，须一次落全）

每台纳管设备一条档案，字段分组如下：

**身份组**：设备 ID（平台生成、全局唯一、永不复用）；管理 IP（SNMP 实际走的管理面地址，不是业务口 IP，两者不同时两个都记、管理 IP 为采集依据）；sysObjectID（纳管实测回填，企业号段据此定厂商）；sysDescr 原文（实测回填）；厂商（据企业号段 + sysDescr 判定：2011 华为、25506 华三、9 思科、2636 Juniper、30065 Arista、674 Dell、11 HP、6876 VMware，其余按号段登记后扩展）；型号（实测/档案确认）；固件版本（实测回填，变更要留历史——固件版本字段的变化时刻是漂移检测与根因定位的触发证据）；序列号（entPhysicalSerialNum 实测回填，兼资产台账）；设备类型枚举（交换机 / 路由器 / 防火墙 / 存储 / 服务器 BMC / UPS / 无线控制器 / 其他）；所属分组（见 6.1.3）；所在站点/机房（文本，可空）。

**采集组**：SNMP 版本（v1 / v2c / v3，逐台记）；凭据档案引用（只存引用 ID，不存凭据值本体，见 6.1.2）；采集归属（负责采它的监控主机 + 采集器实例，含 data_mode，见 6.3；一台设备只许有一个采集归属，归属变更走流程留痕，防双采）；采集档次（核心 / 汇聚 / 接入，决定轮询分档，见 6.3.4）；MIB 匹配状态（已匹配 / 未匹配标红 / 待复核——按型号+固件查 MIB—固件基线登记表得出）；v3 验证状态（已实测登记 / 待验证，见 6.1.2）；ifIndex 持久化标记（已开 / 未开 / 未确认，未开与未确认的设备采集侧一律走 ifName 关联，见 6.3.6）；维护窗口标记（当前是否在维护窗口内，见 6.1.6 附注）；Trap 目标与通知开关（预留字段，一期只存不消费，见 7.6）；syslog 接入方式标记（TCP / UDP-可能丢弃——本章只登记字段，日志功能本体规格在 9.1）；纳管状态（纳管完成 / 纳管未完成 + 缺步清单，见 6.1.5）。

**留底组**：纳管基线快照引用（第七步留底的关键子树抽查结果，存引用不存正文）；最近一次原始 snmpwalk 留底引用（排障与对账底账）；配置备份关联引用（设备配置备份主链的产物引用，见 10.7）。

#### 6.1.2 凭据模型（命名档案制 + v3 逐型号登记，定版）

1. **命名档案**：凭据不许逐台散存。平台建凭据档案（如「核心网-v3-SHA-AES」「接入-v2c-只读」），设备档案只引用档案 ID；批量轮换只改档案一处。档案字段：档案名、SNMP 版本、只读标记（**全平台只读，写社区/写权限一律不许建档**）、v2c 社区串（密文存）、v3 参数组（下条）、适用范围注记、创建/轮换审计引用。
2. **v3 参数登记（逐厂商逐型号，P0 级）**：v3 档案必须登记：安全级别（noAuthNoPriv / authNoPriv / authPriv）、认证协议（MD5 / SHA / SHA-224 / SHA-256 / SHA-384 / SHA-512）、加密协议（DES / AES-128 / AES-192 / AES-256）、用户名。**同一套 v3 参数跨厂商跨型号不通用是常态**（华为 privacy-mode 命名、AES-192/256 的 Blumenthal 密钥扩展各家实现不一致）：每条 v3 档案必须挂「已实测登记表」——哪个型号、哪个固件、配哪个 exporter 基准版本实测通过，逐条登记；**没有实测登记的型号，v3 配置只许以「待验证」状态生成并在界面标红，不许默认下发**。生成引擎按设备档案的登记出 auth 配置，不许共用全局 v3 模板。
3. **存储与呈现**：凭据值加密存储（主密钥口径见 13.2）；界面默认掩码，查看/编辑明文要独立权限且全程审计；凭据值不进日志、不进配置备份明文、不进任何导出文件；巡检与实测记录只记档案名与结果分类，永不记值。
4. **轮换顺序写死**：v3/社区串轮换必须走流程——先在设备侧加新凭据 → 平台用新凭据实测通过 → 再删设备侧旧凭据 → 更新档案。单边先改必断采，不许做成一个「保存即生效」的裸表单。
5. **凭据健康巡检**：平台定期对每台设备以其引用档案做一次轻量 GET（只取 sysUpTime.0，一个报文），结果按失败分类入库：**认证失败 / 超时不可达 / 视图无数据 / 正常**四类枚举全平台共用（巡检、采集失败分类、根因定位分岔共用同一套枚举，不许各做各的）。巡检须错峰，不许与整点轮询高峰撞车。巡检分类突变（正常→认证失败等）要生成事件——这是凭据被改的第一手证据。

#### 6.1.3 分组

设备分组支持按站点、厂商、类型、用途自定义分组（单设备可入多组）；分组是批量动作、默认集下发、维护窗口、日志检索的共同作用域单位，引用分组即引用其当前成员。分组变更留审计。

#### 6.1.4 批量导入导出（老资产，口径钉死防重复造）

批量导入导出是老平台既有资产，**不是新增功能**，按迁移规格实现：CSV 导入导出，字段含设备基本字段 + SNMP 版本与 v3 参数字段 + SSH 字段 + 分组；提供导出模板下载；导入逐行校验（IP 合法、凭据档案引用存在、分组存在），错误行单独出报告不许整批静默失败；导入的设备一律进「纳管未完成」状态，必须走 6.1.5 向导补齐，不许导入即算纳管完成。

#### 6.1.5 纳管验收向导（七步流水线，步步留证据，定版）

设备进平台必须过七步，七步全过才算纳管完成；缺步设备进「纳管未完成」清单，不许混进正常设备列表：

1. **管理面可达验证**：从该设备**实际采集主机**出发验 UDP 161 可达 + 源地址是否被设备侧 ACL/绑定放行。禁止用平台服务器 ping 业务口代替——管理面绑在管理 VRF/带外网段是常态，业务口通不等于 161 通。
2. **凭据实测**：以档案凭据 GET sysUpTime.0，**原始回包留底**（请求、响应原文、耗时）。失败按 6.1.2 第 5 条四分类记因，不许只记「失败」。
3. **身份识别**：GET sysObjectID + sysDescr，定厂商/型号/固件，回填设备档案身份组。
4. **MIB 自动匹配**：按型号+固件查 MIB—固件基线登记表（见 6.2.4），匹配上记 MIB 包版本；匹配不上明确标红并阻断后续默认集生成（可继续走完其余步，但状态为未完成）。
5. **ifIndex 持久化确认**：确认设备是否开启 ifIndex 持久化，回填标记；未开的登记在案，采集关联键走 ifName（见 6.3.6）。
6. **v3 参数处置**：该型号有实测登记者按登记出参数；无登记者只许生成「待验证」配置并标红，**不许下发**。
7. **基线 walk 留底**：对关键子树做抽查式 walk 留底快照（默认集涉及的子树），**严禁整树 walk**。留底是日后漂移复核与对账的底账，不是全量对象清单，界面与文档不许把它说成全量。

#### 6.1.6 设备级 OID 实测与批量动作（护栏定版）

**OID 实测（单设备）**：在设备列表/详情点开设备，对指定 OID 发起实测，立即返回：是否返回数据、返回值原文、类型、耗时。口径：默认只做 GET（标量取 `.0` 实例；表对象由界面拼索引或取首行）；结果留痕（谁、何时、哪台设备、哪个 OID、结果分类与原值），实测记录可被根因定位的验证动作引用回填。实测走平台 SNMP 客户端直连设备，凭据用设备引用档案，不许让用户手填凭据。

**批量动作（D1）**：批量测连通性、批量验凭据、批量 OID 实测、批量改分组、批量换凭据档案。护栏五条，缺一不许上线：

1. **限并发**：批量任务并发上限可配且有硬顶（初始定版：并发 ≤10 台，单台串行），不许无上限齐射设备网段。
2. **单设备超时**：每台每次实测有独立超时（默认 5s、上限可配），超时按失败分类记账，不拖整批。
3. **默认 GET 级采样**：批量实测默认只 GET 指定 OID；**全量 walk 只许单设备发起、且受大表黑名单拦截**（黑名单见 6.3.4：路由表、ARP 表、FDB 表及整树 walk），命中黑名单的批量请求直接拒绝并说明原因。
4. **错峰**：批量任务避开整点轮询高峰（与巡检同口径），大批量（>50 台）自动分片排队。
5. **全程留痕**：批量任务进任务中心：发起人、范围（设备清单快照）、每台结果分类、汇总计数，事后可查。

**附注（维护窗口）**：设备/分组可设维护窗口（起止+事由）；窗口内采集不停（停的是判定不是数据），健康显「维护中」独立态、不计异常统计；窗口结束要用窗口内数据验设备恢复（与重启时间线对账）。

### 6.2 MIB 与 OID 规格

#### 6.2.1 MIB 包管理

MIB 包是老平台品牌包资产的延续，管理口径：按厂商建包，包内含 MIB 文本文件集；每份 MIB 入库强制登记：厂商、MIB 版本、来源（厂商发布渠道/随固件版本）、适用型号范围、适用固件范围（见 6.2.4 基线登记）。MIB 之间的 IMPORTS 依赖链由平台解析并显形：缺文件、依赖断裂时报错必须精确到「缺哪个文件、哪条 IMPORTS 断了」，不许笼统报「解析失败」。私有 Textual Convention 解析不了的，标出具体 TC 与所属 MIB，不许静默跳过。

#### 6.2.2 编译校验口径（残缺 MIB 不许静默放行）

1. MIB 包入库必须过编译校验：语法、IMPORTS 完整性、对象定义可解析，三项全过才许状态置「可用」。
2. 校验失败的包置「校验未过」状态并列出失败明细（文件、行、原因），**不许带病入库供 OID 树与生成引擎使用**——拿残缺 MIB 解析新固件，OID 树看着对、语义已漂移，采回来全是错位数还不报错。
3. 包升级/替换生成新版本，旧版本保留可查；引用了该包的默认集与生成配置要在包变更时触发复核提示。

#### 6.2.3 OID 树与推荐

1. OID 树由 MIB 编译结果构建：标量与表对象区分呈现，表对象必须展示其 INDEX 定义（多段复合索引逐段列明，含 IMPLIED 变长段）；标量实例后缀恒为 `.0`，界面与生成引擎拼实例时不许丢。
2. **OID 出处是硬门槛**：任何 OID 进推荐集/默认集/配置模板，必须标注来源三选一——厂商 MIB 文件名与版本、RFC 编号、实测设备型号与固件版本。没核过的标「待核」，「待核」OID 不许进默认集，只许进可选集并在界面明示状态。
3. 推荐集宁缺毋滥：厂商私有指标进推荐集的门槛比标准 MIB 高一档——须双型号或双固件版本核过；单点核过的只进可选集。
4. OID 搜索与勾选页必须带开销预估：用户勾选时当场算出「这批勾选每轮约多少报文、预计新增多少时间线」展示给他（算法见 6.3.4），超基数预算要提示并二次确认。账要在勾的那一刻算，不是事后补。

#### 6.2.4 MIB—固件基线登记

建登记表：厂商 × 型号 × 固件范围 × MIB 包版本 × 来源。覆盖梯队：第一梯队华为 VRP（V200R 主线）、H3C Comware V7、思科 IOS / IOS XE、Juniper Junos、Arista EOS；第二梯队 Dell OS10、四家 BMC（Dell iDRAC / HPE iLO / 联想 XCC / 华为 iBMC）、Dell ME 存储——第二梯队只登记 SNMP 健康面，配置面归 Redfish，不拿 SNMP 硬凑。登记内容分两列记账：**文档核对列**（依据厂商发布的 MIB 版本说明，逐条标来源）与**实测列**（真机 walk 留底回填）——实测列没核过的留空并标「待真机回填」，不许拿文档列冒充实测列。设备固件升级触发对应关系复核提醒。

#### 6.2.5 指标字典（可视化与判定口径，定版）

平台每个指标在字典中登记：指标名、来源 OID、**type**（counter / gauge / enum / discrete-count）、**unit**、counter 的**回绕位数**（32 / 64）、所属采集档、语义注记。新指标缺 type 不许上图、不许进判定模板。字典是 5.3 中 V12 的落点，字段一次落全，后补即返工（数据表见 3.11 的 metric_dictionary，其 type 枚举在字典登记层扩展为本节四值）。示例（照此格式登记）：

| 指标 | 来源 OID | type | unit | 回绕位数 | 注记 |
|---|---|---|---|---|---|
| ifHCInOctets / ifHCOutOctets | 1.3.6.1.2.1.31.1.1.1.6 / .10 | counter | octets | 64 | 流量唯一合法口径，只许差分出速率上图 |
| ifInOctets / ifOutOctets | 1.3.6.1.2.1.2.2.1.10 / .16 | counter | octets | 32 | 仅在设备无 ifXTable 时按 6.3.6 降级口径出现，必须标注可信度低 |
| ifInErrors / ifOutErrors / ifInDiscards / ifOutDiscards | IF-MIB ifTable | counter | packets | 32 | 速率低、回绕风险小，但清零兜底同规（见 6.3.6） |
| ifOperStatus / ifAdminStatus | 1.3.6.1.2.1.2.2.1.8 / .7 | enum | — | — | 画状态带不画折线；admin 与 oper 必须可对照 |
| ifHighSpeed | 1.3.6.1.2.1.31.1.1.1.15 | gauge | Mbps | — | 利用率唯一合法分母，禁用 ifSpeed 做分母 |
| sysUpTime | 1.3.6.1.2.1.1.3 | gauge（TimeTicks） | 10ms ticks | 32（约 497 天回绕） | 重启判定依据：回退=重启/清零事件，须与真实重启区分回绕 |

#### 6.2.6 编译命名空间与冲突处置（定版，change-017 定版 6 前半）

- **按包隔离命名空间**：每包独立命名空间编译。跨品牌同名 MIB 模块冲突一律显形（skipped_conflict），**禁覆盖、禁自动合并**，由人裁决（可用 versionOverrides 指定版本后重试）。同键（brand_key+name+version）幂等：同键同内容重导不重复入库（skipped_unchanged 指回原包），内容变更出新版本行。
- 包内文件自成闭包编译（zip 包内两遍扫描）；包目录须登记进 mibsvc 工作集（AddPackageDir）方可参与后续解析与 OID 树投影。

#### 6.2.7 IMPORTS 搜索范围（二选一定死：**全库受控**，2026-11-04 老米 SNMP 席定案）

- IMPORTS 跨包搜索范围二选一（包内优先 / 全库受控），**定案=全库受控**（口径出处：四席专家复审 2026-11-04 §2.2 SNMP 席对 change-017 P0 实现的核销，`内部台账`；执行记录：`内部台账` §2）。定案后不再开讨论，后续实现一律按本节执行。
- **工作集构成**（两类路径，口径一致）：
  - 扫描/确认入库路径：全部 staging 候选目录**预纳入工作集**（跨候选 IMPORTS 解析，IF-MIB→IANAifType-MIB 类跨包引用不断链）+ 两遍扫描跨模块符号表（全局符号表=本轮全部候选文件并集，品牌裁决不断链）；
  - 运行态（OID 树/生成校验）：预设种子 seed_dir + DB verified+enabled 包目录（mibsvc 工作集）。
- **残缺禁静默放行**：断链 IMPORTS → 422 整包隔离 quarantine，失败明细精确到文件/行/符号/来源模块；带病包（failed/停用）对 OID 树不可见（树只投影 verified+enabled 包 + 预设种子）。
- **未来影响约束**：任何新增包目录必须走工作集登记；跨品牌同名冲突必须显形人裁决；**禁把搜索范围收窄到包内优先**（定案排除项）。

#### 6.2.8 OID 树懒加载与包删除契约（change-017 P1，2026-11-04 补）

- **`GET /api/oid-tree/children?module=X&oid=Y`**：单层子节点懒加载（返回 Y 的直接子节点数组，节点结构与 /api/oid-tree 节点同构）；oid=Y 省略时返回该模块根节点列表。模块闸门与 /api/oid-tree 同口径（只投影 verified+enabled 包 + 预设种子；失败/停用包 404）。现行整树返回端点保留（既有前端消费），十万级模块改用懒加载端点按层取数。
- **`DELETE /api/mib-packages/:id`**：包删除（hard delete 行+受管库版本目录删档）。带引用检查：被 mib_firmware_baselines 引用、或目录树/生成校验在用其模块（oid_selections 行 source_ref 指向该包文件）时返 **409**（明细带引用方），禁硬删被引用包；未引用包 200 删除（审计 mib_package_delete 落账）。

#### 6.2.9 勾选集 group_id 维度（change-017 P1，2026-11-04 补）

- oid_selections 行级补 group_id 维度：**device_id XOR group_id 恰一维度非空**（行属于某设备或某设备组，禁双空）；分组勾选集（A2）行 device_id 为空、group_id 指向 device_groups 行。
- 保存口径：按「维度+module」整组替换（device 路径维持原样；group 路径按 group+module 替换）；出处三列与 6.2.3.2 硬门槛同规（pending 不进默认集）。生成侧对分组行的展开消费（组员展开聚合）不在本契约内（A2 生成侧扩展另立项），现行生成链只消费 device 维度行（行为不变）。

### 6.3 采集规格

#### 6.3.1 合法数据路径（只有两条 + 双模口径，定版）

先钉死一条事实：**vmagent 没有原生 SNMP 采集能力**，其配置体系里不存在 SNMP input。全平台合法数据路径只有：

- **路径甲（pull）**：采集器以 SNMP 采设备 → 暴露指标端点 → vmagent 以 HTTP scrape 抓取 → VictoriaMetrics。snmp_exporter **恒为 pull**（其 prober 模式被 vmagent 抓取）。
- **路径乙（push）**：采集器以 SNMP 采设备 → remote write 直推 VictoriaMetrics（或经 vmagent 转发）。

Telegraf、Categraf 为**双模**：既可走路径乙（remote write 直写），也可走路径甲（Telegraf 的 prometheus 输出端点〔outputs.prometheus_client，缺省 :9273——待核实、以部署模板定版为准，部署前按实际部署回填；与第十章注册表行及生成引擎注记同口径，2026-10-31 副线A 补注〕、Categraf 的 /metrics 端点被 vmagent 抓取）。**每个采集实例必须在平台记录 data_mode（pull / push），部署时二选一并写入采集实例表；模式变更走配置版本管理，不许运行时无痕切换。** 配置生成、边指标选取（见 7.3）、健康判定全部以 data_mode 为准选口径。谁生成第三条路径（如 vmagent scrape 配置里塞 SNMP 参数、或把 exporter 当 push 用），当场打回。

#### 6.3.2 标签契约（pull / push 分别定死，无活口）

边表全部 MetricsQL 模板以本契约为前提，契约变更必须同步修订边表，不许写「以实际 relabel 为准」：

- **pull 模式**：每设备一个抓取 target；设备标识写入固定标签 `device_id`（值=设备档案 ID）；module 名进标签 `module`；采集实例标识进标签（实例 ID）。up / scrape_* 以 device_id 映射回设备与设备边。
- **push 模式**：采集器侧 tag/label 透传 `device_id` 与 `module`，键名与 pull 侧一致；VM 侧以来源标签（实例标识 + device_id）圈定该实例的数据范围，新鲜度与到达速率指标以此为前提。push 模式来源标签未定型落库前，对应 remote write 边只许显未知。

#### 6.3.3 采集归属与防双采

一台设备只许归属一个采集实例（归属记录在设备档案采集组）；部署计划生成时按归属拦截重复采集——同一台设备被两个采集器同时采，既浪费设备体力又污染样本对账。单 exporter 实例承载设备数一期上限 200 台（经验值，未压测，标注待 MVP 后复核），实例间按设备数均衡。

#### 6.3.4 默认采集集与分档（构成原则 + 开销账，P0 级）

**构成原则**：默认采集集只放核过、出处齐、开销算过的对象；单设备默认集对象**定义数上限 60 个**（标量+表列定义合计，不含实例展开）；厂商私有指标每家首批 ≤15 个定义且必须过基线登记（6.2.4），无登记的只进「可选集（待验证）」。

**轮询分档定版**（任何对象不许快于 60s）：

| 对象类别 | 核心 | 汇聚 | 接入/长尾 |
|---|---|---|---|
| 接口流量计数器 | 60s | 120s | 300s |
| 接口状态 | 120s | 120s | 300s |
| 设备健康（CPU/内存/温度/风扇/电源） | 300s | 300s | 300s |
| 资产与描述类 | 不进轮询集，纳管拉一次 + 每日低频刷新 | 同左 | 同左 |
| LLDP/NDP/LNP 邻居表 | 600s（拓扑专项，见 7.5） | 600s | 600s |

**GETBULK 参数分档**（禁止一味拉满）：max-repetitions 按设备档次给值——核心档约 50、接入档约 25（文档级默认值，后续按实测修订并留痕）；timeout 必须显著小于采集周期（scrape 耗时 >0.8×周期即判黄，timeout ≥ 周期等于每轮必拖尾）；retries 与周期、并发配合给值并在配置模板中注明依据。

**大表黑名单（禁入默认集与常规轮询集）**：路由表、ARP 表、FDB 表（含 dot1dTpFdbTable / dot1qTpFdbTable）、整树 walk、DESCRIPTION 类大文本对象的轮询化。此类对象只许：拓扑专项低频（邻居表 600s）、按需诊断定点查（L2 追踪的定点 GET，见 7.6）、纳管/资产刷新低频拉取。大表开启另有高危门禁（见 8.4）。

**开销账模型（每个默认集与每次批量勾选必须交账）**：每轮报文数 ≈ 实例总数 ÷ max-repetitions；全网时间线 ≈ Σ 各设备实例数。一期设计假设：网络设备约 500 条时间线/台（48 口算例：接口 13 列 × 48 口 ≈ 480 实例 + 标量 ≈ 490 个值/轮，接入档 max-rep 25 约 20 个响应报文/轮、300s 一轮，设备毫无压力），其他 SNMP 设备约 150 条/台。设计假设须标注，真机纳管后按档案回填真数。

**错峰**：设备按哈希/分组在轮询周期内均匀错峰，偏移量进部署计划；一切新鲜度判定按各设备错峰后的**应到时间**算，不许拿统一时钟误判慢设备。

#### 6.3.5 必采 OID 集 v1（标准 MIB 骨架，定版清单，共 41 个对象定义）

通用必采 35 个（A 系统 7 + B 接口 13 + C 健康/实体 9 + D 拓扑源表 6，后者仅拓扑专项 600s 采、不进常规轮询集，单列计数）+ 条件必采 6 个（E UPS 类，仅 UPS 设备）。全部出自标准 MIB（IF-MIB extensions 出自 RFC 2863，SNMPv2-MIB 出自 RFC 3418，ENTITY-MIB 出自 RFC 4133，ENTITY-SENSOR-MIB 出自 RFC 3433，HOST-RESOURCES-MIB 出自 RFC 2790，UPS-MIB 出自 RFC 1628，LLDP-MIB 出自 IEEE 802.1AB）。

**A. 系统标量（7）**：sysDescr `1.3.6.1.2.1.1.1`（资产类，低频）；sysObjectID `.1.2`（纳管识别 + 低频）；sysUpTime `.1.3`（**每轮必采**，重启判定与清零兜底的依据）；sysContact `.1.4`、sysName `.1.5`、sysLocation `.1.6`、sysServices `.1.7`（资产类，低频）。

**B. 接口（13，实例按 ifIndex 展开、关联键 ifName）**：ifName `1.3.6.1.2.1.31.1.1.1.1`（关联键，必采）；ifHCInOctets `31.1.1.1.6`、ifHCOutOctets `31.1.1.1.10`、ifHCInUcastPkts `31.1.1.1.7`、ifHCOutUcastPkts `31.1.1.1.11`（64 位计数器，流量档）；ifInDiscards `1.3.6.1.2.1.2.2.1.13`、ifInErrors `.2.2.1.14`、ifOutDiscards `.2.2.1.19`、ifOutErrors `.2.2.1.20`（错误/丢弃计数，流量档）；ifAdminStatus `.2.2.1.7`、ifOperStatus `.2.2.1.8`、ifLastChange `.2.2.1.9`（状态档；ifLastChange 须结合 sysUpTime 换算真实时刻，不许直接显示 TimeTicks 原始值）；ifHighSpeed `31.1.1.1.15`（利用率分母，状态档低频可）。

**C. 健康/实体（9，健康档 300s，实体类低频）**：entPhysicalDescr `1.3.6.1.2.1.47.1.1.1.1.2`、entPhysicalContainedIn `.47.1.1.1.1.4`（层级）、entPhysicalClass `.47.1.1.1.1.5`、entPhysicalName `.47.1.1.1.1.7`、entPhysicalSerialNum `.47.1.1.1.1.11`（部件清单与资产，低频）；entPhySensorType `1.3.6.1.2.1.99.1.1.1.1`、entPhySensorValue `.99.1.1.1.4`、entPhySensorOperStatus `.99.1.1.1.5`（温度/风扇/电源等传感器读数，健康档；设备无 ENTITY-SENSOR 时按厂商私有健康对象逐家核后补，不许硬套）；hrProcessorLoad `1.3.6.1.2.1.25.3.3.1.2`（主机/BMC 类 CPU，健康档；网络设备 CPU 多为厂商私有，按基线登记逐家补）。

**D. 拓扑源表（6，600s 拓扑专项，见 7.5）**：LLDP-MIB 的 lldpRemTable 在 `1.0.8802.1.1.2.1.4.1` 下，取六列：lldpRemChassisIdSubtype `1.0.8802.1.1.2.1.4.1.1.4`、lldpRemChassisId `.1.5`、lldpRemPortIdSubtype `.1.6`、lldpRemPortId `.1.7`、lldpRemSysName `.1.9`、lldpRemSysDesc `.1.10`（后缀均相对 lldpRemEntry `1.0.8802.1.1.2.1.4.1.1`）。华为 NDP、华三 LNP 私有源表的 OID 段以厂商 MIB 文档核对为准（文档核对级），**未核段标「待核」，不许写进采集配置**。

**E. UPS 条件必采（6，仅 UPS 类设备，健康档）**：upsBatteryStatus `1.3.6.1.2.1.33.1.2.1`、upsSecondsOnBattery `33.1.2.2`、upsEstimatedMinutesRemaining `33.1.2.3`、upsEstimatedChargeRemaining `33.1.2.4`、upsOutputSource `33.1.4.1`、upsAlarmsPresent `33.1.6.1`。

#### 6.3.6 计数器与数据口径（定版）

1. **64 位强制**：流量类默认只用 ifXTable 的 64 位 ifHC* 计数器。32 位 ifInOctets 在 10G 口满速约 3.4 秒回绕一圈，采出的速率全是假数。设备确实不支持 ifXTable 时，降级三选一并在设备档案标注：降频采、标注数据不可信、弃采该指标——**不许静默用 32 位冒充**。
2. **清零/回绕处理归属**：rate 计算必须结合 sysUpTime 做重启判定与清零兜底（回退=重启事件并落库），此事归平台侧（采集/查询层）负责，不许默认「时序库自己会处理」；回绕按计数器模补偿（位数查指标字典）。
3. **关联键**：接口一律以 ifName 为关联键，ifIndex 只作属性；纳管时确认 ifIndex 持久化状态（见 6.1.5 第 5 步）。
4. **轮询集纯度**：轮询集只放数值型与状态型对象；文本类（DESCRIPTION、版本字符串）只许纳管/资产刷新低频拉取。
5. **索引拼接**：生成引擎拼表索引必须按 MIB 的 INDEX 定义实现（多段复合索引逐段编码），并为多段索引表留自检样例（FDB、地址表类）供终审抽查——索引拼错不报错、采回错位数，是最阴险的坑，引擎实现按模板字符串凑数的不许过审。

### 6.4 配置生成规格

#### 6.4.1 生成引擎总则

平台有四个生成目标，分清语义，不许混称：**snmp_exporter、Telegraf、Categraf 三个是原生采集引擎**（各自生成各自的采集配置）；**vmagent 只生成 scrape 配置**（目标指向已选 exporter 实例、带 module/auth 参数，缺 exporter 实例时校验拦截，不许生成悬空配置）。生成引擎的语义规格（生成什么、OID 怎么映射、索引怎么拼、auth 怎么落）以本章为准；生成结果（配置样例）须过 SNMP 侧终审才许下发真机。

#### 6.4.2 snmp.yml 生成（module 粒度）

1. **版本与 diff 粒度到 module，下发与回滚粒度到整份文件**（定版）：snmp_exporter 只加载整份 snmp.yml，下发单位只能是整文件，文件头带整文件版本号 + 内容哈希；平台内部按 module 切分管理——每个 module（按厂商/类型划分，如 huawei-if、cisco-health）独立生成、独立校验、独立留版本；下发时按目标 exporter 实例把其承载的全部 module 片段组装成整份文件再推；回滚 = 回退某 module 片段版本 → 重新组装 → 整文件下发 → 按 8.2 验活。
2. module 结构按 exporter 的 generator 语义：walk / get 划分（表对象走 walk 段、标量走 get 段）、lookups 跨表关联（以 ifName 补标签为典型）、regex_extracts 与 overrides 按 MIB 语义使用，不许滥用 overrides 掩盖 MIB 解析错误。
3. auth 段按设备档案的凭据登记生成（见 6.1.2）：v3 参数逐型号取登记值；基准 exporter 版本未定版前，生成引擎只许落规则层与表结构，**不许先按假定版本写生成代码**（版本一错，auth 组合支持全错，返工比等待贵）。基准版本从源仓库组件清点读出的实际锁定版本定版，定版后补该版本的 auth 组合支持矩阵（v2c/v3 各级别 × 认证 × 加密，逐格标支持/不支持/待核，依据该版本官方文档，文档核对级）。
4. **版本联动校验**：exporter 选版/换版时，平台自动复核现存 snmp.yml 的 module/auth 组合在新版本下是否受支持，不支持当场拦截并说明原因。选版本是用户点的，兼容性不许让用户背。

#### 6.4.3 抓取配置生成（vmagent scrape）

按 6.3.2 标签契约生成：每设备一个 target、job/instance 组织方式固定、`device_id` 与 `module` 标签在 relabel 中写死落位；scrape_interval 按设备档次（6.3.4 分档）逐 target 落值并错峰；目标地址指向 exporter 的 prober 端点并带 module/auth 参数。Telegraf/Categraf 在 pull 模式下被抓取的端点配置同理（其自身指标端点的 job 命名与标签透传按 6.3.2）。

#### 6.4.4 生成文件与直改的关系（事实源定版，防无声互冲）

generator 产出的配置（snmp.yml、抓取配置）与平台直改（见 9.3）的关系钉死：**生成永远只产出新 draft、不直达 active；含人工直改的现行版本常驻徽标；基于非现行 active 的生成 draft 下发前强制 diff 显形、逐项确认差异才许下发（闸四）；不锁定、不回写、不许任何一路无声覆盖另一路。** 直改的留痕二选一：改动回写生成源（勾选集/生成参数），文件仍是纯产物；或文件被显式标记「手工维护」，生成入口对它告警。无标记并存判 P0。

#### 6.4.5 SSH 远程开通 SNMP（老资产 A9/B33，安全基线随迁）

开通模板库按厂商 × 型号 × 固件大版本登记，每条模板标来源（厂商配置指南原文 / 实测设备），未在真机或靶机验过的不许标「可用」，首批只覆盖基线第一梯队五家。安全基线五条缺一不许上线：①下发前先备份设备当前配置并留档；②默认只读、写社区一律禁用，社区串/v3 必须配 ACL 只放行采集源地址、只许管理网内使用；③防自锁（会话保活、回滚计时或分步确认）；④改完留痕（谁、何时、哪台、改了什么）并回报用户核对；⑤**开通后自动验收**：平台立即从目标采集主机跑验收 GET（sysUpTime + 默认集抽查 3–5 个对象），原始回包留底，不过自动标红并提示按备份回滚——下发成功不等于开通成功。

---

## 七、健康与判定口径（全量定版）

### 7.1 四源健康合成（总口径）

节点分**组件**与**设备**两类，颜色取其适用源中的最差一源；任何适用源无数据，该源记「未知」，**不许默认绿**；VictoriaMetrics 不可达时数据面相关源整体「不可判定」，全图置灰并标「健康数据不可用」，不许拿旧数据续命。判定阈值一律周期制：对应信号连续 ≥3 个周期异常判红、1–2 个周期判黄；「周期」指该对象自己的采集间隔，按错峰后的应到时间算。边与节点状态一律由后端健康任务按周期批量计算并落库（health_observations），前端只读平台库最近一次合成结果，零直查 VM（下钻单点查询为例外且限频）。

| 源 | 回答的问题 | 数据来源与口径 | 适用 |
|---|---|---|---|
| 源一 部署记录 | 装没装、装的哪版 | 平台部署记录与组件版本登记；无部署记录即不存在，不许凭探活推断「应该装了」 | 组件节点 |
| 源二 平台探活 | 活没活 | 平台主动探活（进程/端口/健康端点）；含双通道合成（见 7.2） | 组件节点 |
| 源三 数据面 | 数通不通 | pull：vmagent 抓取目标 up、抓取成败与耗时；push：VM 侧到达新鲜度与到达速率双侧对账（见 7.3）。设备维度看采集链路：exporter 对该设备最近一轮成败与耗时 | 组件节点 + 设备节点 |
| 源四 设备数据新鲜度 | 设备数新不新 | 当前时间 − 该设备关键计数器（ifHCInOctets 任一实例）最近样本时间戳；>2 个该设备轮询周期无新点判数据断 | 设备节点 |

组件自报指标的归类：组件 /metrics 端点「取不取得到」归源二，**取到的数值内容一律归源三**，不许把本地读数加工成独立健康结论塞进合成。拓扑边新鲜度不并入四源（见 7.5），图上着色来源只有四源合成一处，事件类数据禁止参与着色。着色白名单补注：**Agent 状态不参与任何节点着色**。

### 7.2 源二双通道合成（Agent 在场时，定版）

Agent 本地检查（进程存在性以进程/服务单元状态为准、端口监听须核对监听进程归属、健康端点走 loopback）是源二的第二个执行通道 `probe_local`，与平台侧 `probe_ext` 同属一源、先在源内合成、再进四源取最差——**不新增第五源、不替换平台探活**（同一问题的两个答案拆成两源等于存活一票变两票，判定语义被搅乱；且 Agent 失联时只有平台侧视图能兜底）。

**裁决注记：探活合成采本节确定性合成表；早期「探活优先级（probe_precedence）」机制已驳回作废，两路谁新谁说了算的逻辑不许实现（freshest 会翻案本地判死的硬证据）。两路原始观测分开落 component_status_observations、冲突打 probe_conflict 标记留痕（3.11），此数据约束保留。**

| probe_local | probe_ext | 源二结果 |
|---|---|---|
| 判死（进程不存在/服务单元 failed） | 任意 | **异常**——本地死亡是硬证据，平台侧不许翻案（端口被别的进程抢占时平台看端口是通的，那是假活） |
| 判活 | 通 | 正常 |
| 判活 | 不通 | **异常**，强制注记「本地存活、外部不可达」——呈现与「进程死亡」可区分（注记字段不同），不许引导值班的去重启活着的进程 |
| 未知（Agent 失联/无结果） | 通/不通 | 按 probe_ext 单通道结果，节点注记「Agent 失联、本地视图缺失」 |
| 判活/判死 | 无结果 | 按 probe_local 结果，注记「平台探活缺失」 |

数字口径：Agent 心跳/状态上报 30s；迟到 1–2 周期（30–90s）只作注记与 Agent 徽标变黄；连续 ≥3 周期（≥90s）未到判 Agent 失联——probe_local 强制置未知、源二切单通道、失联事件进站内事件中心；失联 >30 分钟走平台自运维告警，**不进任何组件的链路图颜色**。Agent 本地结果超 2 个心跳周期未更新即降为未知参与合成，不许拿旧「活」续命。Agent 在图上只作监控主机容器上的状态徽标（在线/迟到/失联 + 最近心跳时刻），不作组件节点、不参与着色、不画边。

**两种冲突的终判（写死）**：①Agent 说活、数据面没数（源三 ≥3 周期无新点/抓取失败）→ 按源三判红，Agent 的「活」不许给数据面降级（进程活着但抓不到数 = 监控功能已断，此格本身是定位证据，指向配置或目标侧）。②Agent 失联、数据面正常 → 组件不许判红，其余源照常合成，失联只让「本地视图」显未知并进事件中心。

### 7.3 边指标清单（五类 23 条，冻结全量）

**总则**：每类边必须同时具备「状态、量、耗时/时延」三类信号，缺一类该边只能显未知；边态四种——正常 / 异常 / **未知**（无样本或样本龄 <2 周期）/ **不可判定**（VM 不可达，全图置灰）；判定窗口用周期数不用绝对秒数，按错峰后应到时间算；边的「量」语义是「每轮样本数」（每轮搬运的监控数据量），图面与字段名统一为「每轮样本数」，**禁止拿物理链路带宽冒充，禁止缺失轮次记 0**；每条边在绑定表（edge_metric_bindings）中至多一条 primary（唯一决定边状态），auxiliary 永不参与判定；无 primary 的边不渲染状态色、恒显未知；待核指标（标「待核」者）在基准版本 /metrics 原文对齐冻结前，只许进下钻详情可选展示，**禁止被健康判定、边状态合成与任何验收条件引用**。按模式分行：snmp_exporter 恒 pull 走 A1+A2；Telegraf/Categraf 的 pull 实例走 A2、push 实例走 A3。

**A1. SNMP 采集边（设备 → snmp_exporter），5 条**

| # | 指标 | 来源与口径 | 缺失时边态 |
|---|---|---|---|
| A1-1 | 最近一轮采集成功与否 | vmagent 侧该设备抓取目标 up 与 exporter 侧采集结果复合判定，单看任何一侧不许定色（primary） | 两侧皆无样本 → 未知 |
| A1-2 | 每轮返回 PDU 数 `snmp_scrape_pdus_returned` | exporter 自暴露指标，以基准版本 /metrics 原文为准（待核） | 无 → 该项显「—」，量由 A1-3 撑，不许编造 |
| A1-3 | 每轮样本数 `scrape_samples_scraped` | vmagent 抓取该 exporter 目标的每轮样本数（按设备目标维度） | 无样本 → 未知 |
| A1-4 | 每轮采集耗时 `snmp_scrape_duration_seconds` | exporter 自暴露指标（待核）；>0.8×该设备轮询周期判黄、未完成/超时判红 | 无 → 耗时位未知，不许拿抓取耗时顶替 |
| A1-5 | 设备数据新鲜度 | 当前时间 − 该设备 ifHCInOctets 任一实例最近样本时间戳；>2 周期无新点判数据层断、边红 | 从未出过样本 → 未知（新设备不许一上来判死） |

注：exporter 进程整体不在时，组件节点判红、此边随源置灰并注记「源组件不可用」，不许单独显绿或单独判红。

**A2. 抓取边（vmagent → 各 exporter），4 条**

| # | 指标 | 来源与口径 | 缺失时边态 |
|---|---|---|---|
| A2-1 | `up` | vmagent 抓取目标存活；≥3 周期为 0 判红、1–2 判黄（primary） | 未配置/无样本 → 未知 |
| A2-2 | `scrape_samples_scraped` | 每轮实际抓回样本数 | 无 → 未知 |
| A2-3 | `scrape_duration_seconds` | 每轮抓取耗时（端到端，主口径）；逼近 scrape_timeout 判黄 | 无 → 耗时位未知 |
| A2-4 | 样本数突变率（派生，须标 derived+公式） | 相邻两轮样本数相对变化，>30% 边黄并挂事件（固件删对象、视图被收的先兆，与采集质量中心同源同阈值） | 不足两轮 → 不判，显「积累中」 |

注：两个耗时分列——A2-3 是 vmagent 侧端到端抓取耗时（主），A1-4 是 exporter 侧内部采集耗时（辅），不许混用。

**A3. Remote write 边（Telegraf / Categraf → VictoriaMetrics，push 模式），4 条**

双侧对账：发送端活着 + VM 侧真有新数据到，缺一不可。

| # | 指标 | 来源与口径 | 缺失时边态 |
|---|---|---|---|
| A3-1 | 发送端存活 | 平台探活层（进程/端口），归源二 | 无结果 → 未知 |
| A3-2 | VM 侧数据到达新鲜度 | 按 6.3.2 来源标签圈定的最近样本时间戳差；>2 个推送周期无新点 → 边红（primary） | 来源标签未定型前边只许显未知 |
| A3-3 | 样本到达速率（派生，须标 derived+公式） | 该来源单位时间新增样本数；突降按 A2-4 口径挂事件 | 同上 |
| A3-4 | 发送端写入失败计数 | Telegraf/Categraf 自暴露的输出失败/丢弃类指标，各版本口径不一，以部署版本实测原文为准 | 核不到 → 该项不设，不许用 A3-2 反推冒充 |

**A4. 查询边（VictoriaMetrics → Grafana / vmalert），6 条（两子向各 3）**

VM → Grafana 子向：

| # | 指标 | 来源与口径 | 缺失时边态 |
|---|---|---|---|
| A4-1 | Grafana 存活与数据源健康 | 平台探活 + Grafana 自身健康接口（部署形态定后核，待核） | 无 → 未知 |
| A4-2 | 查询请求速率 | VM 查询接口请求计数类自暴露指标，按路径区分，以 VM 基准版本 /metrics 原文为准（待核） | 无 → 量位未知，不许拿「面板能打开」冒充边有流量 |
| A4-3 | 查询耗时分位 | VM 查询耗时 histogram 类自暴露指标取 p95（待核）；慢查询先黄此边 | 无 → 耗时位未知 |

VM → vmalert 子向：

| # | 指标 | 来源与口径 | 缺失时边态 |
|---|---|---|---|
| A4-4 | 规则评估状态 | vmalert 规则组最近评估成败与评估错误计数类自暴露指标（待核）；vmalert 没在评估 = 此边实质已断，不许显绿 | 无 → 未知 |
| A4-5 | 规则评估耗时 | vmalert 自暴露评估耗时类指标（待核）；逼近评估间隔 → 黄 | 无 → 耗时位未知 |
| A4-6 | 告警产出与投递 | vmalert 向 Alertmanager 发送成功/失败计数类自暴露指标（待核）；发送失败 → 边红并进站内事件中心 | 无 → 量位未知 |

**A5. 平台下发边（平台 → 监控主机；平台 → 设备配置通道），4 条**

此边在 VM 里没有任何现成指标，**来源是平台库（订单与版本状态机），不是 MetricsQL**，来源表中必须明标，不许编造 VM 指标充数。

| # | 指标 | 来源与口径 | 缺失时边态 |
|---|---|---|---|
| A5-1 | 最近一次下发终态 + 生效验证结果 | 部署/下发订单状态机 + 配置版本状态机；SNMP 链生效以 8.2 三步终判通过为准，没验活不许标成功 | 从未下发 → 「未下发」中性态（不绿不红）；已下发未验活 → 黄，标「未验活」 |
| A5-2 | 近 24h 下发次数与成功率 | 平台库聚合；成功率以验活通过计，不以文件送达计 | 无记录 → 显「无下发记录」 |
| A5-3 | 最近一次端到端时延 | 下发发起 → 生效验证完成的时间戳差（平台库）；含回滚的以回滚验活完成计时 | 未验活 → 时延位显「未闭环」 |
| A5-4 | 版本差（期望 vs 生效） | 平台期望版本 vs 目标侧当前生效版本，接期望—实际对账的漂移状态位 | 对账未跑 → 显「未对账」，不许默认「无漂移」 |

### 7.4 静默设备判定与采集质量口径

**静默设备是头号盲区，先立论**：没数据就不会触发任何基于数据的告警——设备死了、凭据被改了、视图被收了，表现全是「安静」，安静最易被当成正常。所以静默必须有独立判定与名单，不许只靠图上颜色。

1. **判定**：设备超过 2 个其自身轮询周期（按错峰后应到时间算）无新样本到达 → 判静默，自动进**静默设备清单**（采集质量中心第一块，平台打开应第一眼可见）。静默不等于判死：清单条目必须带分岔证据——凭据巡检最新分类（认证失败 / 超时不可达 / 视图无数据 / 正常）、最近一轮 scrape 结果分类、是否在维护窗口内、sysUpTime 重启事件有无。四格分岔：认证失败=凭据侧；视图无数据=设备活着、凭据对、视图收了子树；超时不可达=管理面路径或设备本体（此格内部断电/拔线/ACL 三者从 SNMP 侧不可再分，老实标「不可再分，需现场或网络侧核查」）；巡检正常但轮询无点=采集器侧调度/归属问题，转查采集链。
2. **失败原因分类榜**：采集失败按 timeout / noSuchObject / 认证失败 / 视图拦截 / tooBig / 计数器异常分类，聚合到设备与采集器两维，与凭据巡检共用枚举。
3. **样本数突变检测**：某设备每轮样本数突降 >30% 自动出事件（先兆：固件升级删对象、视图被改、默认集刚被改），联动固件漂移复核（见 7.7）。
4. **采集耗时拖尾榜**：每台设备最近轮 scrape 耗时排名，最慢者是拖垮整轮调度的元凶；处置先于定位——先降频/缩集保设备与整轮调度，原因后查。

### 7.5 拓扑喂入与拓扑边口径（定版）

1. **采集归属**：邻居表由 topology 组件独立采集，部署在监控主机侧，按「设备 → 采集主机」归属分片（与采集归属同源），单台设备邻居表只有一个采集来源；平台本体不内置邻居采集。
2. **周期与源表**：600s 一轮，LLDP / NDP / LNP 三源**按设备实际支持只采其支持的源**（有 LLDP 不采 NDP/LNP），三源同轮同采、归属内错峰、单设备失败记采集失败事件且不阻塞整轮快照发布。拓扑采集开销账随本节交付：单台每轮邻居采集报文量估算 + 600s 下全网（≤200 台）合计，账不过不许上线。
3. **喂入**：组件按轮产出**全量邻居快照 JSON**，主动推送平台导入 API（POST /api/topology/snapshots，带 batch_id、有回执），落 graph_edges（origin=discovery）为**唯一事实源**；文件导入为同 schema 的离线兜底；**禁止以 VM 标签为拓扑事实源**（标签只作可选消费增强），禁止组件直写平台 DB。快照以（采集主机，轮开始时间戳）标识，平台按来源整轮替换其 discovery 边集，同批次重投幂等；推送失败组件本地暂存最近 3 轮，恢复后只补推最新一轮。快照头含采集主机、轮起止时间戳、schema 版本；每条记录含本端管理地址与接口、对端 chassis ID / sysName / 管理地址 / 对端接口（原样上报）、来源协议枚举（lldp/ndp/lnp）；无 last_seen 或无批次来源的记录不许入库；原始快照整包留档（最近一轮常驻 + 冲突轮次留存）。
4. **合并归平台**：组件只报三套源表原始结果；合并在平台侧执行——以（本端设备，本端接口）为键，**接口键必须 ifName**，组件输出为 ifIndex 时在平台导入侧经设备档案接口表归一化映射；LLDP 优先、NDP/LNP 只补 LLDP 盲区，冲突留痕不静默覆盖；映射失败或对端匹配不上设备库的进待认领清单，不自动建设备档案、不画正式边（可画「未知邻居」占位并标注未认领），身份对齐以管理 IP 为主、sysName 为辅。
5. **拓扑边四态**（独立口径，不套数据边阈值）：

| 态 | 判据 | 呈现 |
|---|---|---|
| confirmed | 双向都有记录 | 实线 |
| unilateral | 只有单边记录 | 虚线 + 「待确认」，**不进任何断链判定与告警输入** |
| stale | 缺失 1 轮 | 灰虚线 |
| expired | 连续缺失 2 轮 | 移出图面，保留记录与 last_seen |

来源断供 >1 轮未到标「数据过期」警示、>3 轮未到该来源整体置灰。边详情必含 last_seen、来源协议、确认状态、连续缺失轮数。**拓扑边新鲜度不并入组件/设备节点的四源合成，拓扑陈旧不许染红设备节点与采集边**。呈现为同图双层（组件层/设备层共用图模型，默认单层、跨层关联下钻，叠加全显上限 ≤150 节点）。

### 7.6 路径追踪分级与呈现红线（T 位功能，定版）

先切一刀：设备侧只有**邻居图上的路径重建**，不是 APM 的 trace。对外文案统一叫「路径追踪（基于拓扑的逐跳路径重建）」，**禁止出现 trace / 链路追踪字样**；算出的是拓扑连通路径，不是流量转发路径（转发由路由表/FDB/生成树决定，邻居连通 ≠ 流量走这条边），呈现必须带此标注。接口契约见 4.2 第 12 条。

| 级 | 内容 | 条件 |
|---|---|---|
| A 级（一期图模型直接能做） | 设备级路径重建（仅 confirmed 边）；沿途逐跳叠加节点/边健康；断链点显形定位到跳；路径新鲜度 = 沿途各边 last_seen 的最小值 | 邻居图与四态已定版，不用补采集 |
| B 级（补数据/补能力才做） | 端口级路径（等 ifName 归一化在全量拓扑数据上落地）；L2 MAC 追踪（按需诊断工具，二期）；聚合组平行链路区分（需 LACP 成员关系，现无口径） | 见下条 L2 口径 |
| C 级（做不到、不许吹） | 流量实际转发路径的确定性结论；历史路径回放；请求级/秒级 trace 语义；跨未纳管透传设备的连续路径 | 转发面数据、时间戳、埋点数据源在 SNMP 域不存在，不是排期问题 |

**L2 MAC 追踪口径**：给一个 MAC，逐台查转发表（dot1qTpFdbTable `1.3.6.1.2.1.17.7.1.2.2`，Q-BRIDGE-MIB / RFC 4363，INDEX=VLAN+MAC 六段；经典 dot1dTpFdbTable `1.3.6.1.2.1.17.4.3`，BRIDGE-MIB / RFC 4188；桥端口经 dot1dBasePortIfIndex `1.3.6.1.2.1.17.1.4.1.2` 映射再 ifName 归一化；IP→MAC 入口查三层设备 ipNetToMediaTable `1.3.6.1.2.1.4.22`，IP-MIB / RFC 4293）。**FDB 是大表，永不进周期轮询集**（全量拉 FDB 约每台每轮 200 个响应报文量级、全网一轮 4 万报文量级，会压垮低端设备）；唯一合规形态是按需诊断：沿路径逐台定点 GET（一行一次），留索引自检样例。厂商 FDB 实现差异大（per-VLAN 读法等），逐型号登记后才许进追踪实现，未登记标「待核」。结论只能是「执行时刻现查的现行路径」：FDB 条目不带学到时间戳、老化约 300s，查无此 MAC ≠ 设备不存在，两者都要在结果中显形。

**呈现红线（四种断法分开标，禁止一条灰线糊过去）**：①边 stale/expired——路径中断，标「拓扑数据过期，最后所见 T+轮次」，只呈现到断点；②边 unilateral——标「单向可见、未确认」，允许虚线试算全程但整条路径降级标注「含未确认跳」，且不许进定位定论证据；③对端未纳管/待认领——标「未纳管设备，路径到此为止」，画未知邻居占位，不替它补后半程；④中间透传不可见——标「中间设备不可见，路径跳跃」，只标跳跃，不许补一条不存在的边。**路径上每一跳带自己的证据等级，整条路径的等级 = 最弱一跳的等级。**

**Trap/Syslog 一期边界（附带钉死）**：Trap 一期不进数据面、不上图、不参与任何判定与着色，只在设备档案留 trap 目标与开关字段；分工铁律——状态类告警一律轮询 + vmalert 判定，Trap 在任何期只许做事件加速与佐证，不许当唯一告警依据。设备 syslog 的证据面口径（保留 ≥90 天在线可查、原始报文全文落库、双时间戳以平台接收时间排序检索、可检索且「设备未转发进来」须在页面显形）是日志功能的验收线（见 9.1），本节只登记其为根因证据源之一。

### 7.7 固件漂移复核（判定口径附则）

触发源两个：设备档案固件版本字段变化、或样本数突变事件（7.4 第 3 条）。复核动作 = 对该设备默认集做一轮**存在性抽查**（逐条 GET/GETNEXT 验在不在、类型对不对），不是全量重采；结果落设备档案：失踪对象自动从该设备轮询集摘除并留痕（继续采不存在的对象，每轮都是白报文还污染失败统计），并生成待办挂设备页，人处理（换 MIB 包/改采集集）才关闭。

---

## 八、生效验证与下发护栏（SNMP 链与配置下发共用口径）

### 8.1 生效矩阵衔接口径

配置生效方式按生效矩阵（8.5）逐组件执行；未核实组件一律标「待核实、按重启处理」，对应下发功能在核实关闭前锁定。SNMP 链已定版项：snmp_exporter **按重启处理**；vmalert 规则走校验 + SIGHUP 重载。生效动作怎么做归部署侧（第十章），**算不算生效归本章 8.2 终判**——文件送达、进程起来，都不单独算生效。

### 8.2 生效验证三步终判（定版，第三步是采集侧终判）

版本状态从 dispatched 推进到 active，必须三步全过。状态名只用 config_versions 状态机一套（`dispatched → verifying → active`，失败进 `verify_failed`）；回执三级信号（landed / component_ack / verified）只作审计证据字段，不作状态名。

| 步 | 验什么 | 过的标准 | 归属 |
|---|---|---|---|
| 一、进程级 | 组件按生效矩阵生效成功 | 重启的进程起来且探活通 / reload 返回成功（Agent 执行形态下证据为 Agent 本地回执：进程起来、端点通、文件哈希对） | 部署侧 / 源二口径 |
| 二、抓取级 | 抓取链按新配置工作 | 生效后**第一个完整采集周期**内：vmagent 对受影响目标 up=1、抓取无新增错误；改的是抓取配置本身，则新 target 出现且 up 正常 | 数据面 / 源三口径 |
| 三、数据级 | 新数真的到了、且量对 | 生效后**第二个完整周期结束前**：VM 查到受影响设备/module 的新样本；每轮样本数与**期望值**对账——下发前由 diff 算出期望变化（增 OID 应涨多少、删 OID 应跌多少、纯改参数应基本不变）并随版本单落库；实测偏离期望或非预期突降 >30% 判失败 | **采集侧终判** |

配套口径钉死：

1. **终判状态只能由平台侧写**：第二、三步的证据（样本进没进 VM、样本数对不对账）只有查 VM 才知道，Agent 站在主机上看不见——Agent 永远只许报到 component_ack（本地生效完成），不许自签 verified（见 11.11 红线）。
2. **观察窗按周期数计**：从生效动作完成起算，按受影响设备自己的采集周期档（60/120/300s）计，不许用统一秒数一刀切；**超时判败**：dispatched 后超 2 个完整周期仍无新样本 → 自动判生效失败。无周期信息时兜底值 180s。
3. **新装组件变体**（无下发前基线）：终判改用「首样本到达 + 必采 OID 集实测」——2 个周期内 VM 出现该目标首批样本，且平台用 prober 对必采 OID 集抽验真返回，两样都过才算 verified。进程活着但一组数都采不到（凭据没配对、module 悬空）是新装最常见的死法，不许拿进程级通过冒充部署成功。
4. **多实例滚动**：snmp.yml 生效要重启 exporter，多实例/分片**不许同时重启**，逐实例滚动——上一片三步终判过（verified）才许动下一片；上一片判败则全单停滚，已成功片保留、未动片不动，整单记 partial_failed。全场 exporter 同时重启 = 人为制造全网全盲窗口，不许。
5. **告警规则（vmalert）变体**：第一步换为规则文件过 vmalert 侧校验 + 重载成功；第二步看规则组在 vmalert 状态面可见（其自暴露指标/接口名**待核**，按目标版本原文复核前不许写死进验收条件）；第三步对规则不适用——阈值与表达式的语义错误平台验不出来，规则的阈值/表达式改动列入 8.4 高危，靠 diff 人工确认兜底，不许用「验证通过」给语义错误背书。
6. **判败处置**：三步任一步失败或超时 → 默认**自动回滚一次**（恢复上一版本 → 按生效矩阵重新生效 → 仍走三步终判验活），整单记 dispatch_failed 并留痕；回滚后验活仍败（双败）→ 停止一切自动动作，整单挂起、走站内事件 + 通知通道叫人，不许在两个版本间横跳（横跳会冲掉排障分岔证据）。一次下发只许自动回滚一次，此后全归人工。
7. **灰度不许跳**：先一台监控主机/一个实例分片，跑满三步终判 + 至少 2 个完整周期观察窗，再推其余；8.4 高危类连灰度顺序都不许压缩。
8. **状态呈现**：三步未全过前，下发边在链路图上显「已落地未验活」黄态；全过才许绿、才许 active 指针推进。

### 8.3 下发前校验链（五项 P0 + 抽验，缺一拦截）

直改（在平台直接编辑已部署组件配置）只是换了编辑入口，不许绕过生成侧任何纪律——版本状态机、diff 与审计、生效矩阵、灰度与回滚，全部照旧。在此之上补采集侧五项校验，下发前全过才许进 dispatched：

1. **语法与加载校验**：文件可解析是底线；snmp.yml 改完必须以**目标机上实际运行的 exporter 版本**做一次试加载，加载不过不许下发（版本不同，配置字段与 auth 组合支持不同，拿平台内置任意版本代验无效）。试加载只许解析与加载校验，**不许真抓取任何设备**（校验进程不带真实抓取目标，与在岗 exporter 双采同一批设备会污染数据级对账）。
2. **module 引用闭合**：抓取配置引用的每个 module 名必须在同一目标机生效的 snmp.yml 中存在，悬空引用拦截；反向删 module 前必须查引用，无引用才许删，有引用先解绑或连带改抓取配置、一并走同一版本单。
3. **module 内容完整性**：walk/get 的 OID 集合不许为空集；auth 引用必须指向存在的 auth 定义；**删减 OID 必须在下发前 diff 中显形为「将停止采集的 OID 清单 + 受影响设备数」**——删 OID 语法合法、效果是自造样本数突变，不显形的删除不许下发。
4. **新增 OID 出处校验**：手填 OID 同样过出处问（见 6.2.3）——必须能在平台 MIB 库中解析出对象定义（对象名、语法类型、表对象 INDEX 结构）；解析不到的标「未核 OID」**默认拦截下发**，一期不开「知情强制下发」活口。
5. **walk 范围护栏**：把采集方式从 get 改成 walk、或新增 walk 子树，必须给出子树规模提示；命中大表黑名单（6.3.4）的直接拦截，例外走 8.4 高危门禁。

**下发前抽验（P0）**：静态校验只证明「写得对」，不证明「设备认」。本次改动涉及的每个 module × 每种受影响的设备型号/固件组合，至少抽 1 台，用平台 OID 实测（6.1.6）或 exporter prober 按**改后配置**实测改动涉及的 OID：新增 OID 必须真返回且类型对得上，改了 auth 的必须能通过认证拿到数。只 GET 改动涉及的 OID（标量 `.0`、表对象首行或索引抽点），**不许借抽验全量 walk**。任一组合抽验不过，整单拦截，分清是配置写错、MIB 与固件不匹配、还是该型号根本不支持，再改再验。不许「先下发了看数据再说」——下发后没数和设备静默长一个样，等发现已是一段盲区。

**三闸（下发建单前硬拦，与 8.3 五项并行生效）**：闸一校验须针对当前 content_hash、改一字即失效重验；闸二乐观锁 expected_active_hash，不符拒绝并提示重新 diff；闸三建单前探目标可达，不可达不建单。**闸四（生成覆盖确认）**：新生成 draft 的 base 不是现行 active 时（见 6.4.4），下发前人工逐项确认差异清单（将停采的 OID、将变更的 auth、受影响设备数）才许建单。

### 8.4 高危改动四类门禁（定版）

| 高危类 | 额外门禁 | 理由 |
|---|---|---|
| **凭据类**（社区串、v3 用户/auth/priv 参数、auth 定义增删改） | ①界面默认掩码，明文查看/编辑独立权限 + 全程审计；②下发前抽验升级为**全量预验**：对受影响的每一台设备用新凭据实测一个必有对象（sysUpTime / sysObjectID 级），全过才许下发（开销账：≤200 台 × 1 个 GET，可忽略）；③强制灰度（先一台监控主机所辖设备）；④设备侧凭据需同步变更的，走设备配置变更流程，不许在本通道顺手改设备 | 凭据改错 = 整片认证失败静默；v3 参数逐型号不一致是常态，这类改动没有资格抽样 |
| **采样周期改动** | ①改短（提频）必须先过**开销账复核**（按设备档次重算每轮请求/报文与全网基数），账不过直接拦截，分级底线：核心 60s、汇聚 120s、接入与长尾 300s 起步，低端设备再往下提频不许批；②周期与 timeout 配比校验（timeout 须显著小于周期）；③改长必须联动重算健康口径的应到时间/新鲜度窗口 | 提频把设备采挂是 P0 级事故；周期与新鲜度脱钩会制造成片假红 |
| **大表开关**（路由/ARP/FDB/邻居全表等 walk 采集开启） | ①默认拒绝，开启须逐项审批并登记设备范围清单；②必须同时定死低频上限（只许拓扑级低频专项、600s 量级，不许进 60/120/300s 常规轮询集）并附单设备每轮报文量估算；③开启后首轮起在采集质量中心挂观察标记（拖尾/耗时与成功率突变重点盯；注：平台看不到设备 CPU，耗时与成功率只是代理信号，不许写成「设备 CPU 已监控」） | 大表全量拉取是常规集几十倍量级，低端设备管理口 CPU 打满、SNMP 被拥塞保护丢弃，是「监控把设备搞坏」的头号形态 |
| **删 module / 改 module 名 / 删 auth** | 与凭据类同级：影响面清单（引用设备数、将消失的指标清单）逐项确认 + 二次确认 + 强制灰度 | 效果等同一批指标静默消失且不报错，是最难发现的自造故障 |

### 8.5 生效矩阵（结构 + 已知条目 + 未核实按重启）

生效矩阵是配置下发的门禁表（数据落 effect_matrix 表，见 3.10）：每个组件登记其配置变更后的生效方式。**未逐项核实的条目一律按「重启生效」处理，对应下发功能在该条目关闭（核实回填）前锁定**——宁可慢，不许假装热加载。

结构字段：`component` / `config_kind`（配置类别）/ `effect_action`（`reload_endpoint` / `signal` / `restart` / `pending_verify`）/ `effect_signal`（生效成功的证据信号）/ `verify_note`。

已知条目（首批；标「待核实」的在 MVP 阶段以官方文档与实测原文对齐回填）：

| 组件 | 配置类别 | 生效方式 | 备注 |
|---|---|---|---|
| victoria-metrics | 自身参数 | 重启（pending_verify） | 参数类变更默认重启，不许假定热加载 |
| vmagent | 抓取配置 | 待核实：以官方重载行为原文为准；未回填前按重启 | 抓取配置频繁变更，核实优先级最高，但未核实前不许写「热重载」进验收 |
| snmp-exporter | `snmp.yml` | **重启**（定版） | 生成与版本 diff 以 module 为粒度，**下发与回滚以整文件为粒度**（粒度口径写死，两处不许混） |
| vmalert | 告警规则 | 待核实：重载行为与规则状态面接口以实测对齐为准 | 规则改动的验证走 8.2 的 vmalert 变体 |
| alertmanager | 路由配置 | 待核实：按重启处理至回填 | — |
| loki / grafana / tempo / pyroscope | 各自配置 | 各登记一条：待核实、按重启处理、下发锁定 | 四条在设计期即登记入矩阵，关闭随通用下发批次 |

---

## 九、平台原生功能实现规格（日志、剖析、配置在线编辑）

### 9.1 日志（原生，L 位功能层）

**链路**：设备 syslog → 监控主机 syslog-ng（接收+按模板落盘，模板必须并列输出未加工原始报文段与结构化字段、带出接收时间）→ 平台摄入器（按 log_ingest_offsets 续读、写成功才推进偏移）→ SQLite 月分库/FTS5 → 原生检索页 + 取数口（4.2 第 11 条）。

**验收线四条（缺一不许在功能对账打勾）**：①保留 ≥90 天且在线可查；②原始报文全文落库、解析字段只作索引、解析失败整条入 unstructured 不许丢；③双时间戳、以 ts_recv 排序检索与对齐一切外部时间线；④按设备/时间窗/关键字 AND/severity 可检索，且「设备未转发进来」必须显形（空态四态）。

**P0 口径（逐条落实现）**：

- P0-1：DDL 双时间戳已在 3.12 定死——`ts_recv`（syslog-ng 模板带出，为分片键/排序/索引键）、`ts_dev`（可空、只展示并标注「设备时间」）、`ts_ingest`（仅排障）；索引 `(device_id,ts_recv)`；月分库按 ts_recv 切，禁按设备时间切。
- P0-2：原文保真链——落盘交接格式含原始报文段，`raw` 取自该段禁字段重组；syslog-ng 接收长度上限写进部署口径，长报文截断须可察。
- P0-3：月库删除判据——整月条目 ts_recv 全部超 90 天才可删文件；在线窗实际 90–120 天，文档写明，禁「只留最近 3 个整月文件」的写法（月初会无声缩到约 60 天）。
- P0-4：限速丢弃按设备计数落 log_drop_counters，检索结果显形「本窗 N 条因限速未入库」；护栏参考值每设备 200 条/秒，超限采样丢弃但可数可查。
- P1 随实现补：跨月 k 路归并（按 (ts_recv,id)）+游标分页；关键字统一转 FTS5 短语查询并带六类样例验收（接口名/IP/OID/MAC/mnemonic/中文短语）；按设备 `last_log_received_at` 判零到达；三方对账进采集质量中心；主机侧落盘文件保留 ≥7 天、摄入器检出轮转/截断报红留痕；未归属日志（device_id NULL+raw_host）设入口并可事后补归属。

规模基线：200 台 × 约 2000 条/天 ≈ 40 万条/天，90 天预留 20 GB；量级为推导值，接真设备后复核。日志只作根因取证，不进健康判定、不上图；不做日志告警、日志聚合图/报表、LogQL 式自由查询语言、日志编辑删除。

**裁决注记（日志 P0 门禁）**：上述四条 P0 不清零，日志功能不许在功能对账打勾、根因证据面日志类不许点亮。

### 9.2 剖析（原生，P 位功能层）

只做**按需剖析**，不做连续剖析：对象页（平台自身服务/主机应用进程）点「抓取剖析」→ 建 tasks（kind=profile_capture）→ 经回环/SSH 隧道拉目标 Go 进程 pprof（端点严禁暴露业务网）→ 产物落盘并以 speedscope 嵌入渲染火焰图，支持两次采样对比。前端只留标签位与渲染容器，渲染器用现成件、自研量为零。明确放弃：连续剖析、剖析时序回溯、非 Go 进程剖析、span 级剖析关联——四项写入能力边界（13.5），不许暗示可做。对 SNMP 设备零用途（设备固件无 profile 数据源），不进任何 SNMP 验收。

### 9.3 配置在线编辑

**事实源**：平台为唯一事实源，编辑对象永远是平台侧 config_versions 的 draft（origin=edited）；主机现存只读拉取对账。生成与直改相撞的定版处置：不锁定、不回写、强制 diff 显形 + 闸四逐项确认，非基于现行 active 的生成 draft 下发必须过闸四（语义全文见 6.4.4 与 8.3）。

**编辑器**：CodeMirror 6 文本编辑（行号、语法高亮、校验错误按行标红、diff 双栏）；一期只做文本编辑+校验+diff，不做字段表单化。编辑页必显：当前 active 版本号与 hash、编辑 base、漂移红条（drifted 时顶部提示先对账再编辑）。

**三闸（后端硬拦）**：闸一校验须针对当前 content_hash、改一字即失效重验；闸二乐观锁 expected_active_hash，不符拒绝并提示重新 diff；闸三建单前探目标可达，不可达不建单。校验内容：回读解析+字段断言+（SNMP 类）下发前五项校验与高危门禁（见 8.3/8.4）。

**生效验证**：走 8.2 三步终判（与状态机 verifying 对应）；三步全过才置 active；判败默认自动回滚一次，双败挂起叫人。下发执行写文件定死三步：备份现文件（留最近 5 份）→ 写临时文件 → 原子 rename。

**收编**：SSH 拉全文建 origin=imported_from_host 的 draft，与 active 出 diff，人确认后走 adopt 特例直置 active 并记审计（action=adopt）；仅 imported 来源可用。

**API（12 条，契约级）**：`GET /api/config-targets?instance_id=`、`GET /api/config-targets/:id`、`GET /api/config-targets/:id/versions`、`GET /api/config-versions/:id`、`POST /api/config-targets/:id/drafts`（base_version_id+content）、`PUT /api/config-versions/:id`（仅 draft 可改，非 draft 返 409）、`POST /api/config-versions/:id/validate`（结构化 errors 行号/字段/原因）、`GET /api/config-versions/:id/diff?against=active`、`POST /api/config-versions/:id/dispatch`（expected_active_hash，过三闸建单）、`POST /api/config-targets/:id/drift-check`、`POST /api/config-targets/:id/adopt` + `POST /api/config-versions/:id/adopt-confirm`、`POST /api/config-versions/:id/rollback`。

---

## 十、组件注册表与部署引擎

本章数字凡标「待核实」者，执行者**不许自行猜测补齐**，按文中给定的保守默认处理并在产出中留 `TODO-VERIFY` 标记。

### 10.1 组件注册表全量（18 条 + 生成目标 1 条）

#### 10.1.0 注册表通用字段口径（每条组件都必须有，缺字段不许入库）

每条组件记录（数据模型 `components` 表与种子文件 `components.yaml` 同构）至少包含以下字段，建表与种子生成时逐字段落实（注册表数据表结构见 3.9，本节定条目与字段口径）：

| 字段 | 含义 | 口径 |
|---|---|---|
| `name` | 组件名（与源仓库 `config/` 目录名或下表定名一致，小写连字符） | 种子来源组件与源目录同名，不许自创别名 |
| `display_name` | 中文展示名 | UI 展示用 |
| `role` | 角色一句话（见各行） | 写功能不写营销词 |
| `origin` | 来源：`seed`（源仓库实物）/ `platform_extension`（平台扩展条目） | 两值枚举，不许第三值 |
| `tier` | 属性：`core` / `standard` / `optional` / `extension` | 见各行；`core` 为必需组件集成员 |
| `image` | 镜像名 | 正式部署清单中**必须锁定 digest**（`image@sha256:...`）；种子阶段 digest 未知时字段留空并标注 `digest_pending`，**禁止写 `latest`**，禁止用浮动 tag 充当锁定 |
| `version` | 平台登记的组件版本（与镜像 tag 对应的人类可读版本） | 部署时版本必须在平台版本库中选定，不许主机侧自由填 |
| `ports` | 监听端口清单（端口号 + 协议 + 方向说明） | 见各行；两组件同机同端口冲突的，部署预检必须拦截（已知冲突对见 10.2.2） |
| `depends_on` | 依赖的其他组件名清单 | 部署排序按依赖拓扑自动排序；依赖未部署时该组件部署单必须显式提示并阻断或连带勾选，不许静默跳过 |
| `health_probe` | 健康探活方式（见各行） | 枚举：`http_endpoint`（写明路径）/ `tcp_port` / `process` / `metrics_up`（以 VM 中 up 类指标为准）/ `none`（无探活，须注明原因） |
| `config_files` | 受管配置文件清单（相对名，落地为目标机绝对路径） | 供配置下发与漂移检测引用；路径在渲染下发前必须归一化为**目标机绝对路径**并校验存在（相对路径在目标机 compose 工程目录下解析会错位，这是已知的坑，不许重犯） |
| `effect_mode` | 配置生效方式登记位 | 取值 `reload` / `restart` / `pending_verify`；**未逐项核实的组件一律登记 `pending_verify` 并按重启处理**（生效矩阵门禁，见 8.5） |
| `data_mode_applies` | 是否适用采集数据面双模口径 | 仅采集类组件（telegraf、telegraf-gnmi、categraf 目标）为真，见 10.1.5 |

版本锁定总则（硬标准，不许打折）：正式部署时镜像必须锁 digest 实现可复现；同一批主机部署完版本必须一致且可按清单对账；种子脚本生成阶段拿不到 digest 的，如实留空 + 标注，**不许编造 digest 值**。

#### 10.1.1 核心组件（core，必需组件集，5 条）

| # | 组件名 | 角色 | 镜像与版本口径 | 端口 | 依赖 | 健康探活 |
|---|---|---|---|---|---|---|
| 1 | `victoria-metrics` | 平台指标存储与查询底座（时序数据全部落此） | VictoriaMetrics 官方镜像；版本随种子清点登记，部署锁 digest | 8428（HTTP API/查询） | 无（底座，先行部署） | `http_endpoint`：`GET /health` 返回 `OK`（组件官方端点） |
| 2 | `vmagent` | 指标抓取与 remote write 转发：按平台下发的抓取配置周期性抓取各 exporter 与组件端点，写入 VictoriaMetrics | 官方镜像；锁 digest | 8429（自身指标与状态页；被抓取面） | `victoria-metrics`（写入目标必须先在） | `metrics_up` + HTTP 存活：其自身 `/metrics` 可达且抓取目标的 up 状态由 VM 侧核对 |
| 3 | `snmp-exporter` | SNMP 采集执行者：加载平台按 MIB/OID 生成的 `snmp.yml`，以 GET/WALK 方式采设备，被 vmagent 抓取（**仅 pull 模式**） | 官方 snmp_exporter 镜像；锁 digest | 9116（指标端点 `/metrics`，采集探询端点 `/snmp`） | `vmagent`（抓取方）、平台生成的 `snmp.yml` 配置文件 | `http_endpoint`：`GET /-/healthy`（待核实：以 MVP 阶段抓 `/metrics` 与官方文档原文对齐为准，未对齐前探活先用 TCP 9116 + `/metrics` 可读双条件） |
| 4 | `vmalert` | 告警规则评估：读平台下发的规则文件周期评估，向 alertmanager 发告警 | 官方镜像；锁 digest | 8880（状态面/规则组可见性，**待核实**：其规则状态面自暴露的具体接口与指标名在 MVP 阶段以实测抓取原文对齐，未对齐前不许写死进验收条件） | `victoria-metrics`（查询源）、`alertmanager`（发送目标）、平台下发的规则文件 | `http_endpoint`：`/-/healthy`（待核实，同上注记纪律） |
| 5 | `alertmanager` | 告警通知路由与发送（邮件/Webhook 为一期渠道封顶） | 官方镜像；锁 digest | 9093（API 与通知状态） | 无强依赖（可独立先行）；路由配置由平台下发 | `http_endpoint`：`GET /-/healthy` |

核心五件即 MVP 验收的五件套：真部署到一台真主机 + 配置真下发，分两段验收，必须走通「在设备上勾 OID → 平台生成配置 → 下发 → 采到数 → 链路图上有数」全链路，并附 snmpwalk 原始留底（见 WP-07）。

#### 10.1.2 在册标准组件（standard / optional，种子 11 条）

| # | 组件名 | 角色 | 属性 | 镜像与版本口径 | 端口 | 依赖 | 健康探活 |
|---|---|---|---|---|---|---|---|
| 6 | `telegraf` | 通用采集器（SNMP 等多协议输入插件），平台为其生成采集配置 | standard | 官方镜像；锁 digest | 9273（其 Prometheus 输出端点，pull 模式时启用；**待核实**端口以部署模板定版为准） | `victoria-metrics` 或 `vmagent`（按 data_mode 二选一，见 10.1.5） | `metrics_up`：其输出端点被 vmagent 抓取的 up，或 remote write 成功面 |
| 7 | `telegraf-gnmi` | gNMI 遥测采集（网络设备流式遥测），与 telegraf 同系、独立部署单元 | standard | 官方镜像；锁 digest | 同 telegraf 口径（9273，待核实） | 同 telegraf | 同 telegraf |
| 8 | `alloy` | Grafana Alloy 采集/转发管道（OTLP 等协议接收入口之一） | standard | 官方镜像；锁 digest | 4317（OTLP gRPC）、4318（OTLP HTTP）、12345（自身 UI/指标，待核实） | 无强依赖 | `http_endpoint`：`/-/ready`（待核实） |
| 9 | `blackbox-exporter` | 主动拨测：HTTP/TCP/ICMP 探活目标可达性 | standard | 官方镜像；锁 digest | 9115 | `vmagent`（抓取方） | `http_endpoint`：`/-/healthy`（待核实） |
| 10 | `ipmi-exporter` | 服务器 IPMI 带外采集（电源/温度/风扇等硬件遥测） | standard | 官方镜像；锁 digest | 9290（待核实） | `vmagent` | `metrics_up` |
| 11 | `redfish-exporter` | 服务器 Redfish 带外采集（与 ipmi 同域、新接口） | standard | 官方镜像；锁 digest | 9610（待核实） | `vmagent` | `metrics_up` |
| 12 | `topology` | 拓扑发现：LLDP/NDP/LNP 三源采集设备邻居关系，全量快照推送平台 | standard | 源仓库自有服务定义（口径素材），新平台按新模型重写其部署定义；版本随种子登记 | 无对外监听（主动出站推送；如实现侧有监听端口，登记时补录并标注来源） | 监控主机侧 SNMP 可达被发现设备；推送目标为平台导入 API | `process` + 快照新鲜度：以平台侧收到快照的批次时间判活（喂入口径见 7.5） |
| 13 | `syslog-ng` | 日志接入主通道：接收设备 syslog、结构化落盘交接给平台摄入器 | standard | 官方镜像；锁 digest | 514（UDP/TCP，syslog 接入）、601（TCP，可选） | 平台摄入器（同主机交接目录） | `process` + 平台摄入器偏移推进可证 |
| 14 | `promtail` | 文件日志采集转发（原定位：推 Loki） | standard（**悬空风险，见 10.1.4**） | 官方镜像；锁 digest | 9080（自身状态，待核实） | 原依赖 `loki`（已降为 optional，见 10.1.4） | `http_endpoint`：`/ready`（待核实） |
| 15 | `grafana` | 可视化看板组件（部署选项） | **optional**（不进必需组件集、不进默认部署组合、不作平台默认出图面） | 官方镜像；锁 digest | 3000 | 数据源经 provisioning 声明式下发指向 `victoria-metrics`（Prometheus 兼容 API）；凭据走引用注入不许明文 | `http_endpoint`：`GET /api/health` |
| 16 | `loki` | 日志存储与查询组件（部署选项） | **optional**（不进必需集、不作默认组合） | 官方镜像；锁 digest | 3100 | 无强依赖；平台日志功能**不依赖它** | `http_endpoint`：`GET /ready` |

说明（不许删改语义）：
- optional 的含义只有三条：不进必需组件集、不进默认部署组合、不影响平台功能完整性（没装不扣任何功能与健康分）。想部署的人经部署引擎正常部署，在册、锁版本、状态回写链路图，与其他组件同等待遇。
- Grafana 的平台预置看板口径：预置盘以「仪表盘即代码」随平台版本管理，经 provisioning 同通道下发，带版本哈希对账，预置盘只读（`allowUiUpdates=false`）；用户自建盘放独立目录、独立 provider，与预置盘隔离，下发永不触碰。平台只对随平台下发的预置盘负责，用户自建盘不背书。
- `categraf` 不在本注册表 18 条内，它是**配置生成目标**：见 10.1.3。

#### 10.1.2b 平台扩展条目（extension，2 条，注册表第 17–18 条）

以下两条不是源仓库实物，以 `origin=platform_extension` 登记在册，属性同为 optional 口径（不进必需集、不进默认组合）；在册**仅表示「可经平台部署引擎部署」**，平台不接入其数据、不开发其消费面（两层规则，见 1.4。设计期只登记名称、服务位、origin、optional 分级四项，版本/端口/依赖字段随可选组件模板同批定版；下表端口为已知公开口径、标待核实，定版前不许写死进预检之外的验收条件）：

| # | 组件名 | 角色（服务位） | 属性 | 镜像与版本口径 | 端口 | 依赖 | 健康探活 |
|---|---|---|---|---|---|---|---|
| 17 | `tempo` | 分布式追踪后端（LGTMP 的 T 位，部署选项） | extension / optional | 官方镜像；锁 digest | 3200（HTTP）、4317（OTLP gRPC）、4318（OTLP HTTP）（均待核实） | 无强依赖；**与 alloy 的 OTLP 接收同机互斥**（4317/4318 只能一处占用，部署预检必查，见 10.2.2） | `http_endpoint`：`/ready`（待核实） |
| 18 | `pyroscope` | 持续剖析后端（LGTMP 的 P 位，部署选项） | extension / optional | 官方镜像；锁 digest | 4040（待核实） | 无强依赖（其剖析采集搭配由部署者自理，平台不预置成对模板） | `http_endpoint`：`/status`（待核实） |

功能层归属重申（防执行者读歪）：平台的链路定位功能由拓扑+路径追踪原生承担（T 位功能层与 tempo 组件无关）；平台剖析功能由按需 pprof 原生实现（P 位功能层与 pyroscope 组件无关）。这两条组件部署与否，对平台功能完整性零影响。

#### 10.1.3 配置生成目标：Categraf（不在注册表内，单列说明）

老平台的配置生成引擎可产出四类目标配置：snmp_exporter 的 `snmp.yml`、Telegraf 配置、Categraf 配置、vmagent 抓取配置。此功能按总纲「功能保留、实现重写」在新平台全量保留重写。其中 Categraf 本身**不是**源仓库 `config/` 的实物组件，不进种子清单、不进本注册表 18 条，仅作为「平台生成配置可输出的采集器目标」存在：平台能按设备与 OID 生成 Categraf 采集配置并同通道下发，部署 Categraf 本体不在平台组件库职责内（部署者自备或后续变更再议，不许在种子脚本里给它编造一条组件记录）。其数据面双模口径与 telegraf 相同，见 10.1.5。

#### 10.1.4 风险登记：promtail 写入目标悬空（关闭条件写死）

事件：Loki 已按两层规则降为 optional 后，promtail 原「采集文件日志 → 推 Loki」的定位失去默认目标，文件日志采集链悬空。口径：
- promtail 组件条目状态标「定位已修订、写入目标待定」，本条关闭前**不许在链路图或任何产出里把 promtail 画成在用状态**，不许把它算进任何「在用组件」统计。
- 关闭条件（二选一，在原生日志功能设计落地时同批定版）：①平台原生日志接收口为其留兼容摄入口，promtail 改挂该接收口；②明确 promtail 仅服务「部署了 Loki 的用户」的文件采集场景，其 `depends_on` 改为显式依赖 loki 且部署预检在无 loki 时拦截。
- 在关闭前，部署引擎对 promtail 的部署单必须显式提示该悬空状态（警告级，不阻断），不许静默放行。

同理提示：`syslog-ng` 是平台原生日志功能的接入主通道（设备 syslog 走它），与 promtail 的文件采集定位不同，两者不许混写。

#### 10.1.5 采集数据面双模口径（部署与配置生成的共同前提，写死）

- `snmp-exporter`：**仅 pull**——它自身不写库，只能被 vmagent 抓取。任何把 snmp-exporter 写成 push 的设计或配置生成路径都是错的。
- `telegraf`、`telegraf-gnmi`、Categraf（生成目标）：**双模**——同一实例二选一：push 模式经 remote write 直写 VictoriaMetrics；pull 模式经自身指标端点被 vmagent 抓取。平台必须为每个采集实例记录 `data_mode` 字段（`push` / `pull`），配置生成、边指标绑定、健康判定全部按该实例实际模式取数，不许按组件类型一刀切。
- `vmagent`：**无原生 SNMP**。它只生成并执行指向各 exporter 的抓取（scrape）配置，不许在任何文档或代码中写「vmagent 采集 SNMP」——生成给 vmagent 的永远是 scrape 配置，生成给采集器的才是采集配置，两类生成路径在代码与数据模型上分开。

### 10.2 部署引擎规格

#### 10.2.1 部署流程：选组件 → 选版本 → 选主机

1. **选组件**：从组件库勾选要部署的组件（可多选）。系统按 `depends_on` 自动补齐依赖并展示补齐结果；依赖缺失且用户拒绝连带勾选时，该组件不许进入下一步。
2. **选版本**：每个组件从平台版本库选定一个已登记版本（对应锁定 digest 的镜像）。版本库中没有的版本不许手填；digest 未回填（`digest_pending`）的版本在正式部署时必须拦截并提示先补锁，不许拿浮动 tag 部署。
3. **选主机**：从已纳管监控主机中选目标（可多台）。未纳管主机不许被部署计划引用；每台目标主机先过**部署预检**（见 10.2.2），任一台预检不过，该台单独标失败、不拖垮整单。
4. **生成部署计划（订单）**：计划内容 = 组件×版本×主机矩阵 + 每台的执行步骤序列 + 配置包（见 10.3）+ 计划哈希。计划一经确认生成**幂等键**（计划哈希），同一计划重复提交只认同一订单，不许生成两份。
5. **执行与回报**：按 10.2.3 状态机执行，逐台、逐步骤回报状态（前端经 SSE 订阅进度）；执行结果**回写关系链路图**：部署成功的组件实例在图上长出节点与边，失败的如实标失败态，不许只报成功数。
6. **收尾对账**：整单结束后逐台对账——实际部署版本、实际文件哈希、探活结果与计划逐项比对，对不上账的台目标记并进事件中心，不许整单「报喜不报忧」。

#### 10.2.2 部署预检（一期必备，逐项过，任一不过该台停）

| 预检项 | 判据 | 不过的处置 |
|---|---|---|
| 主机可达与通道就绪 | 一期 SSH 通道可达且凭据有效；阶段二主机另查 Agent 在线 | 该台标预检失败，不进入执行 |
| host key 指纹 | 与平台登记指纹一致（见 10.4.2） | 立即停、最高级告警，不许「信任新指纹」一键放行 |
| 磁盘水位 | 目标主机数据盘使用率 < 80%（告警线；红线 90%，见 10.8）且预留空间 ≥ 本计划镜像与数据估算 | 停该台，提示先清盘 |
| 端口占用 | 本计划各组件 `ports` 与主机已占用端口、及同批组件之间无冲突（含已知冲突对：alloy 的 OTLP 4317/4318 与 tempo 扩展条目的 OTLP 接收同机互斥，二选一部署，预检必查） | 停该台并指出冲突端口与占用方 |
| 时钟偏差 | 主机时钟与平台偏差 ≤ 5s（经验值，NTP/chrony 状态可查） | 偏差超限先告警并记事件；偏差 > 60s 停该台（时间戳污染会毒化全部判定，先修时钟再部署） |
| 运行时就绪 | 目标机容器运行时可用、版本在平台支持矩阵内 | 停该台 |

#### 10.2.3 部署状态机（订单—步骤两级）

- 订单级状态：以 3.9 的 deploy_orders 枚举为唯一权威（`draft / queued / running / succeeded / partial_failed / failed / rolled_back`），另有任务级 `cancelled`（人工取消，须记取消人进审计）。执行过程的五阶段标记（预检 → 拉取/载入镜像 → 渲染配置 → 起停容器 → 健康检查 → 数据验证）是 running 内的阶段进度，不是订单状态名。
- 步骤级状态：每台主机每组件的执行步骤各自有 `pending / running / succeeded / failed / skipped`，步骤带检查点标记。
- **失败分类五类**（回执必须带类别，不许只报「失败」）：环境预检失败、镜像获取失败、容器启动失败、健康检查失败、数据验证失败。每类有既定处置路径（预检失败=停该台待人工；镜像获取失败=可重试，退避见 10.2.4；容器启动失败=收集日志回执后停该台；健康检查失败=停该台并保留现场；数据验证失败=标黄待查，不许自动判成功）。
- **单台停、余机续**：批量部署中一台失败只停该台，其余主机继续执行；整单终态按结果记：全成 = `succeeded`，部分成 = `partial_failed`，全败 = `failed`。**不许因一台失败回滚已成功的主机**。
- **检查点续装**：失败台修复原因后，从该台订单的最后一个成功检查点**续装同一订单**（不新建订单、不重跑已成功步骤）；续装入口与首次执行共用同一状态机。幂等要求：同一计划在同一主机重复执行，结果一致，不许把环境越跑越乱。
- **部署失败的回退**：全新部署失败的台，处置是「停 + 保留现场 + 报错」，不自动清理已落地文件（现场是排障证据）；是否清理走人工的卸载动作（10.2.5），不许引擎自作主张删现场。

#### 10.2.4 并发与退避（数字写死）

- 主机级并发：同时执行的部署目标主机数初始上限 **3**，硬上限 **5**（防把目标机 sshd 与镜像分发打爆）；SSH 连接复用连接池，不许每步新建连接。
- 步骤内重试：可重试失败（镜像获取、临时网络错误）按 **5s → 15s → 45s** 三档退避重试，三档用尽判该步失败；不可重试失败（预检、校验、版本冲突）不重试、直接停。
- 主机间启动梯度：批量执行时各台错峰启动（避免同相位冲击），错峰间隔由执行器统一调度，不许所有主机同一秒齐发。

#### 10.2.5 组件升级与卸载（与部署共用同一状态机）

- **升级**：选新版本（同样锁 digest）→ 生成升级订单 → **灰度一台先行**：先升一台，健康检查与数据验证过、且观察 ≥ 2 个完整采集周期无异常，再推其余；升级失败的回退 = 按旧版本与旧配置整单回滚（回滚动作本身同样走状态机并验证）。不许全场同时升级核心组件（自造全盲窗口）。
- **重装修复**：同版本重装按部署流程走，幂等续装语义；用于配置损坏、文件丢失类修复。
- **卸载分两档**：①仅停用卸载程序与容器、保留数据与配置（默认档）；②连数据一并清除（**二次确认**，确认文案须写明清除范围，动作进审计）。卸载后链路图节点移除、部署记录保留可查（历史不删）。

### 10.3 配置下发总则（与部署同通道）

- 平台管理的全部配置——`snmp.yml`、vmagent 抓取配置、Telegraf/Categraf 采集配置、vmalert 告警规则、Alertmanager 路由、组件自身的部署期配置——**与组件部署共用同一条下发通道**（一期为 SSH HostChannel，阶段二切 Agent 执行，见第十一章与 10.4），共用同一订单/状态机/回执体系，不许另开第二套下发机制。
- 平台是配置的**唯一事实源**：一切配置以平台侧版本库（`config_versions`）为准，主机现存只许只读拉取作对账与收编素材，永不直接回填覆盖事实源（收编流程见 9.3）。
- 版本纪律：每次下发自带递增版本号与内容哈希（content_hash）；平台留全量版本历史；全场每台主机的每个配置对象当前版本可按清单核查。版本号单调递增，旧版本不许覆盖新版本——唯一的例外是**回滚订单**（类型显式标 rollback，指向目标历史版本）。
- 下发流程的权威口径分布：版本状态机与三闸/闸四见 9.3 与 8.3；下发前五项 P0 校验链与抽验见 8.3；生效矩阵见 8.5；生效验证三步终判、判败回滚与灰度纪律见 8.2；高危四类门禁见 8.4；配置直改、漂移与收编见 9.3。本节不重复展开，执行者按下发顺序逐节对照执行：生成/编辑出 draft → 五项校验 → diff 预览（含删除显形列）→ 抽验 → 三闸（+闸四）建单 → 灰度先行 → 通道落地 → 三步终判 → active 推进。

### 10.4 SSH 通道规格（HostChannel）

#### 10.4.1 通道抽象（接口定版，实现可换、上层零改）

部署与下发的执行层抽象为 `HostChannel` 接口，上层（订单、状态机、任务中心、回执体系）只依赖接口，不依赖具体通道。一期实现 = SSH；阶段二增加 Agent 实现（第十一章），两实现并存、按主机与阶段选用，上层零改动。接口能力面至少包含：连通性探测、文件投递（临时文件 + 原子改名语义）、命令执行（带超时与输出上限）、文件拉取（只读，用于对账/收编/漂移全文）、远端哈希计算。任何新通道实现必须全量实现该能力面才许接入，不许半实现先上。

#### 10.4.2 凭据与连接纪律

- **专用部署账户**：目标主机上使用专用低权账户（非 root 直登），提权走 **sudo 命令级白名单**（白名单按部署动作逐项列命令，不许 `ALL=(ALL) ALL`）；SSH 与 Agent 两通道**共用同一份白名单定义**，不许任一通道另开更宽的。
- **host key 指纹比对**：每台纳管主机在纳管时登记其 SSH host key 指纹；每次连接强制比对，指纹不一致立即断开、停该主机一切订单、最高级告警。**不许**提供「本次信任新指纹」的一键放行；指纹变更只能走纳管流程人工复核后更新登记（主机重装等正当变更在复核中留痕）。
- **凭据托管**：SSH 密钥/口令经平台凭据体系加密存储（主密钥只驻内存、口令解密使用进统一审计的强制事件类型）；凭据**不进日志、不进下发脚本明文、不出现在任何回执与产出文件里**。部署脚本与配置包中需要引用凭据的，一律走引用注入（运行时由通道层代填），不许把明文写进包体——包体是要留全量历史的，明文进包等于明文进档案。
- **连接管理**：连接池复用（同一主机同一批次复用连接，不许每步新建）；连接与命令超时显式设值并登记；批量执行的并发与退避沿 10.2.4（主机并发初始 3 / 上限 5、退避 5s→15s→45s）；sshd 侧 `MaxStartups` 是已知天花板，平台侧并发爬坡不许把目标机 sshd 打到拒连。

#### 10.4.3 与 Agent 的分工（阶段表）

| 时期 | 执行主通道 | SSH 的角色 |
|---|---|---|
| 一期 | **SSH**（部署、下发、Agent 首装之外的全部执行） | 主通道 + Agent bootstrap 通道 |
| 阶段二（过 11.2 准入后） | **Agent**（稳态执行） | bootstrap（装/修 Agent 本人）+ 兜底（Agent 离线时人工授权改道，令牌重发、留痕）+ 只读核查（令牌未过期时只许读不许写，见 11.8） |

分工红线：双通道并存期间，同一主机同一时刻单执行者（11.8 令牌仲裁统管两通道，不许 SSH 与 Agent 各写各的）；SSH 兜底是**永久保留**项，不许在执行化后删除 SSH 实现或其测试覆盖。

#### 10.4.4 通道层失败口径

SSH 侧失败（连接失败、鉴权失败、指纹不符、命令超时、远端非零退出）一律映射到 10.2.3 的失败五分类回执，不许通道层自创错误文案绕过分类；逐步远程执行的配置下发在 SSH 期按步设检查点，会话中断后按最后成功检查点对账（查目标文件哈希判定实际落地状态，不许靠猜续跑）——此口径是一期现实，阶段二由本地事务（11.7）取代该步进不确定性，但 SSH 兜底改道时仍按本条对账。

### 10.6 平台自身数据备份（次层，Must：最小闭环 + 恢复验证）

平台数据是全部纳管关系的总账，备份口径定版：

- **备份对象三级清单**：①平台数据库全量（组件注册表、设备/主机档案、部署与下发记录、配置版本全量历史、审计、凭据密文库）；②平台侧文件资产（生成的配置包历史、预置看板包、模板库）；③**主密钥单独成项**：主密钥的备份以「密钥文件单独导出、分开保管」为默认口径——密文备份与密钥备份**不许同介质同位置存放**，丢了主密钥等于全部密文作废，此为已知取舍，须在备份说明中明示。**主密钥托管方式本身仍是待定项（默认值见 1.6），须在恢复演练前关闭。**
- **最小闭环（MVP 前完成）**：自动备份任务可跑通产出备份包 + 平台内有恢复入口 + **至少完成一次隔离环境恢复演练**并留演练记录进审计。没演练过的备份等于没备份，此为验收硬条目。
- **恢复后自动核对五项**（演练与真实恢复同走）：管理员可登录、组件注册表条数与备份点对账一致、配置版本历史可查最新版本、任选一台主机档案与部署记录可查、凭据密文随行可解一条抽验。五项全过才许报「恢复成功」。**第六项（MIB 项，change-017 定版 9，2026-11-04 增补）：MIB 包条数对账＋任选一包 OID 树可由受管库文件重建**——恢复核对清单从五项扩为六项，MIB 项不过不许报恢复成功。
- **MIB 受管库全树随行备份（change-017 定版 9，2026-11-04 增补）**：库快照之外，备份同产 MIB 受管库全树归档（data/mibs 三区：library/quarantine/staging，tar 归档带 sha256 与文件计数），includes 增 MIB 类（`mib_lib`）；扫描根配置在库内（mib_scan_roots 表）随库快照覆盖；MIB 本体零主机下发红线不变。
- 备份任务进统一任务中心与计划任务管理（成败落站内事件，失败走通知渠道）；备份包留校验和，恢复前先验包完整性，校验和对不上即拦截。

### 10.7 设备配置备份（主层，Should，排部署/下发闭环之后）

对象是被监控的 **SNMP 设备的自身配置**（交换机/路由器等的 running 与 startup 配置），与 10.6 的平台数据备份是两回事，不许混写：

- **一期上限**：手动触发拉取 + 版本留存 + 去噪 diff + 完整性校验。拉取经 SSH 读设备配置（running 与 startup **双份都拉、双份对账**，两份不一致必须在版本页标出——设备改了没保存是最常见的现场状态，不许只拉一份装一致）。
- **完整性纪律**：半截配置（拉取中断、内容截断特征）不许标成功版本；每版带内容哈希与拉取时间、来源设备、操作者。
- **去噪 diff**：版本间 diff 默认过滤易变噪声行（如时间戳、运行时长类行），去噪规则按厂商可配，原始全文永存（去噪只作用于 diff 展示，不许改原文）。
- **漂移联动**：定时或手动拉取发现与上一版不一致，生成漂移事件（这是「设备被人手改了」的证据面），只报不自动处置。
- **明确不在一期**：定时自动拉取（二期）、**配置恢复下发到设备**（Won't：一期出现实现即越界打回——先有经验证的下发灰度/回滚闭环，才有资格把配置往生产设备上推，顺序不许反）。

### 10.8 容量与保留期口径（账要算给人看）

- **一期规模基线 v1（定版）**：监控主机 ≤ 5 台、被监控设备 ≤ 200 台、采样间隔三档 60/120/300s、指标保留期默认 **90 天**。一切容量估算以这组输入变量推导，规模基线变更时重算，不许拿另一套数字混用。
- **VictoriaMetrics 磁盘估算方法**（给方法不给死数）：日增量 ≈ 活跃时间序列数 ×（86400 ÷ 采样间隔）× 每样本压缩字节数（VM 压缩后经验区间，以靶机实测回填为准，不许拿未压缩口径吓人也不许拿理想值糊弄）；保留期总占用 = 日增量 × 90。估算表进部署计划的预检输入（10.2.2 磁盘项引用它）。
- **数据盘红线（写死）**：数据盘使用率 **80% 告警线**（进站内事件 + 巡检报告）、**90% 红线**（停新部署与新下发，先处置水位）；日志类数据（原生日志存储、组件日志）必须各自设上限，不许任何一类数据把监控主机数据盘吃光——日志保留与指标保留分开计账。
- **平台侧观测历史保留**：平台自身的健康观测、审计、下发与部署记录保留 **≥ 30 天**在线可查（审计的长期归档口径随统一审计条目，不在本章缩减）；原生日志的证据级保留 ≥ 90 天在线可查（与指标保留对齐，口径在 9.1，此处只登记下限不许低于）。
- **Agent 侧容量**：Agent 工作目录 200MB 硬顶计入所在监控主机的容量账（与 vmagent remote write 缓冲上限并列记账，见 11.3），不许各算各的账面好看。
- **单机承载上限提示**：上述基线内为单机版 VictoriaMetrics 形态；设备数、序列数或采样密度显著越基线（如设备 > 500 或采样全量 60s 以下）时，必须先重评单机/集群形态再扩容部署，不许在单机上硬堆到爆盘再议——判定线随容量回填实测后在 DESIGN 中落具体数值，本章只立「先评估后扩容」的纪律。

---

## 十一、主机 Agent 全规格

### 11.1 分期定版（PM 复核裁决，本章最高口径）

| 阶段 | Agent 职责 | 部署/下发执行通道 | 落点 |
|---|---|---|---|
| 阶段一（一期） | **只监控**：本地三路探活（进程/端口/健康端点，只报原始事实、不许自合成健康结论）、心跳与状态上报、资源占用采集、受管配置文件哈希清单上报（供漂移对账）、版本漂移比对上报。**不执行部署、不执行下发、不接任何改变主机状态的指令** | SSH HostChannel（第十章）；协议层预留执行能力位 | WP-05 |
| 阶段二（执行化） | **兼任执行**：部署执行与配置落地切为稳态主通道（11.7 五步本地事务 + 11.8 令牌仲裁），SSH 退为首装引导与兜底、**永久保留**；同一主机同一时刻单执行者 | Agent 主、SSH 兜底 | WP-10，过 11.2 准入才许开工 |

**PM 复核裁决（变更 013 深挖后复核，留痕）**：深挖三方的全形态设计（执行面、本体工程、采集侧护栏）已全量并入本章作为阶段二的定版形态，设计层面一步到位、不再留白；但**分期与准入不取消**——执行化四项前置（监控线先稳定跑过、令牌仲裁落本章定版、靶机实测回填资源账与生效信号清单、失败注入演练过堂）一条没完成之前把执行权交给一个没验过的常驻件，是拿生产主机赌，赌注不对等，用户「额度连续开发、不中断」的运作模式改变的是排期密度，不是工程顺序。故定版为：**工作包顺序与四条准入全数保留（WP-05 只监控 → WP-10 执行化），变的只有排期性质——WP-10 不再是「缓冲段预占、段位不足顺延二期」，而是 WP-05 验收通过且 11.2 准入全过后紧接执行的固定队列项，中间不许插入无关工作包、不许无限期悬置**。执行者不许以任何理由提前实现 WP-10 的执行面代码（协议预留位除外），也不许以「设计已定版」为由跳过准入演练。

连带裁决两条：①自升级双槽（11.12）随阶段二（WP-10）同批落地，阶段一的 Agent 升级走平台 SSH 推送、与普通组件同路，不许阶段一先做一半——因分期保留，存量 Agent 均有 SSH 推送升级路径，不存在协议断裂，此裁决与全形态首发情形的区别在此记明；②协议兼容的「上一主版本只监控」条款降为预留（见 11.5）：一期无存量包袱，WP-05 的 Agent 与平台同主版本演进，WP-10 落地时不存在跨主版本存量；次版本向后兼容规则全数保留生效。

立论口径（写进 DESIGN 的说明文字，不许改）：Agent 的价值是**执行与状态的归属在主机本地**——本地状态为事实源（进程/文件/端点在机器上活没活，本地视角是第一手证据）、配置落地的本地事务（校验—原子替换—生效—验活—失败自动恢复上一版，一串动作在本机内闭环，中间状态只存本地 journal 一个对账源）、漂移检测需本地常驻（周期哈希比对要有常驻执行者）、平台零入站（Agent 只主动出站，平台不开向主机的入站连接）。**不许以「SSH 不可靠」为 Agent 立论**——局域网内 SSH 是稳定通道，SSH 在一期就是执行主通道、阶段二仍是永久兜底，是同级备选不是被淘汰者；此错误理由不许出现在任何产出（文档、代码注释、日志）中。

健康口径衔接（一句定死）：Agent 本地探活是健康四源合成中「平台探活」源的**本地观察点**（与平台侧探活双通道同源合成，合成规则以 7.2 双通道合成表为准），**不新增第五源**；Agent 在链路图上只作主机容器**状态徽标**（在线/迟到/失联三态 + 最近心跳时刻），不作成组件节点、不进着色、不画边（见 7.1/7.2）。

### 11.2 阶段二准入条件（四条全过才许开工，缺一不开 WP-10）

1. Agent 监控线已上线并通过验收（WP-05），且**失联降级演练**过堂：拔掉 Agent，链路图该绿还绿、该红还红，只降探活证据等级（Agent 失联不给任何组件判红）。
2. 执行令牌仲裁（11.8）与双通道对账规则（11.9）已落本章定版，并通过部署安全评审（任务签名验签、专用账户 + sudo 白名单、host key 指纹，同批关闭；含凭据类订单「双人复核标记」的复核密钥分离保管细则，见 11.10）。
3. **靶机实测回填**：Agent 资源账（11.3 的设计上限值）以实测值替换转定版；各组件生效动作的成功信号清单逐组件实测确认回填生效矩阵（8.5）。
4. 五步本地事务**失败注入演练**在靶机通过：事务中断在原子替换前可恢复上一版、回执 rolled_back 正确、现场不留半截文件。

准入核查清单（与四条准入配套逐项关闭，演练类产出须留「现场文件实况 + journal + 回执」三件套存档）：①靶机以满载组件集跑等效加速轮次，实测 RSS 峰值/均值、状态目录实际占用、句柄峰值回填 11.3；②五步失败矩阵逐行注入（杀进程于步 2/3/4、磁盘满于步 2、生效信号超时于步 4、哈希污染于步 5），结果与 11.7 定版处置逐项对上，对不上改设计或改实现，不许改验收口径；③令牌仲裁三场演练（SSH 与 Agent 抢令牌断言同一时刻仅一持有者落库、断连期令牌过期重发后旧持有者恢复写被 epoch 围栏拒、人工强制接管全程审计链完整旧痕不灭）；④断连语义四场景逐个注入（见 11.9），重点验「执行中段断连不被平台误判失败」与「过期订单恢复后被拒」；⑤签名与重放四类攻击样本（伪造签名、篡改载荷单字段、重放历史合法订单、旧 epoch 订单）全数被拒且安全事件齐全；⑥无复核标记的凭据类订单被 Agent 拒的用例通过；⑦双写演练（SSH 与 Agent 同目标并发下发）只有一条通道拿到执行权、另一条明确被拒且审计留痕，目标文件终态哈希等于胜出通道期望哈希；⑧断连对账三情形各造一次并按 11.9 处置走完（执行中断网、平台有单 Agent 无单、Agent 终态平台未收）。

### 11.3 轻量硬指标（PM 统一一口价，全文唯一权威表）

**裁决注记：Agent 轻量数字曾有三套口径并存（本体工程侧、部署侧、采集侧各一份），本表为 PM 合并后的唯一一口价，分目标值/硬顶两列执行；各分册中与本表不一致的数字一律以本表为准。** Agent 是常驻在别人监控主机上的客人，胖了就是事故。硬顶由 systemd 单元参数强制（MemoryMax / CPUQuota / LimitNOFILE），超顶由系统处置、不许靠 Agent 自觉；**实测超硬顶即不合格，不许反过来调高指标迁就实现**；本表设计值挂靶机实测回填（准入 3），回填后以实测值替换转定版。

| 指标 | 目标值 | 硬顶（超即不合格） | 验收方法 |
|---|---|---|---|
| 形态 | 单个 Go 二进制，`CGO_ENABLED=0` 静态编译，`linux/amd64` 与 `linux/arm64` 双架构产物各自达标 | 零动态依赖（`ldd` 显示 not a dynamic executable）；零重型依赖：禁消息队列客户端全家桶、禁独立 KV/锁服务、禁脚本解释器与运行时依赖、禁另起任何常驻子进程 | 交付物清单核查：目标机上只多一个二进制 + 一个 systemd 单元 + 一个工作目录 |
| 第三方依赖 | go.mod 依赖数 = 0（纯标准库，仅在册签名库为例外且须另立变更说明） | 0（例外走变更） | `go list -m all` 只剩主模块一行 |
| 二进制体积 | ≤12MB（`-ldflags="-s -w" -trimpath`） | 15MB | `ls -l` 原始输出 |
| 常驻内存 RSS（空闲） | ≤30MB | 50MB | 稳态运行 10 分钟后 `systemctl show -p MemoryCurrent` / `ps` 原始输出 |
| 常驻内存 RSS（执行峰值） | ≤80MB | 128MB（systemd `MemoryMax=128M` 强制封顶；触发 OOM 杀后 systemd 拉起 + journal 自恢复；自报值连续 3 个心跳周期 >硬顶 80% 即告警） | 演练订单期间采样 |
| CPU（空闲，无检查轮） | ≤0.1%（5 分钟均值） | 0.5% | `top -b` 两次采样间隔 5 分钟原始输出 |
| CPU（稳态，含探活/哈希巡检轮） | ≤2% 单核均值 | 检查轮峰值 <5% 单核、秒级回落（systemd `CPUQuota` 限幅；检查轮次错峰，不许与采集组件抢同一秒） | 同上 |
| CPU（执行峰值） | ≤50% 单核（`CPUQuota=50%` 强制），单次大动作持续 ≤60s，且同时只许一个大动作（见 11.11 串行纪律） | 50% 单核 / 60s | 演练订单期间采样 |
| 状态目录（spool+journal+快照+元数据，不含受管文件备份） | ≤50MB | 100MB | `du -sh` 原始输出 |
| 工作目录总量（状态目录 + 事件缓冲 + 暂存 + 配置备份/回滚槽） | ≤150MB | **200MB 总账**，内含子配额：journal ≤80MB（按日轮转、留 14 天，取证窗口）、待发事件缓冲 ≤40MB、受管文件备份最近 5 份 ≤30MB（回滚槽含在内，回滚槽是保命件——删减顺序先删日志、永不动回滚槽）、暂存包 ≤30MB、快照/epoch 等元数据 ≤20MB；任一子配额到顶先告警后轮转，不许漫出总账；逼近硬顶先丢最旧**状态**缓冲（状态可丢）、保事件，仍超顶则停收新单并告警 | 目录清单核查 + 水位自检记录 |
| 文件句柄 | — | ≤1024（`LimitNOFILE` 软硬同值封顶） | unit 参数核查 |
| 进程形态 | 单进程、单二进制；常驻线程数 ≤ 探活并发上限 + 2 | 不许拆多进程/多二进制分发（每多一个 Go 运行时基线内存翻倍） | 部署清单核查 |
| 本地状态存储 | 只用文件：追加式 journal + 状态快照文件，原子改名落盘 | 不上任何嵌入式数据库服务端进程；不嵌 SQLite（省 cgo 依赖与体积/页缓存内存，订单量级下 JSONL + 原子 rename 足够） | 目录清单核查 |
| 网络 | 只出站 HTTPS 连平台一个目的地；单报载荷 ≤256KB（快照分片另议、不许单包无界）；单报体积 KB 级 | 对外零监听、零入站端口；本地检查并发同一时刻 ≤4 路端点调用（防 Agent 自己成为压垮组件健康端点的负载源） | 协议核查 |
| IO/优先级 | Agent 进程 nice 与 IO 优先级低于全部采集组件（ionice idle 级）；批量写合并成批，不许高频小写 | — | unit 参数核查 |

令牌仲裁的最轻实现（与本节总则呼应，详见 11.8）：**不设独立锁服务**——令牌就是平台既有数据库里的一行记录 + 单调递增纪元号（fencing epoch），正确性靠「单一发放方 + 纪元围栏」，平台只有一个、本来就不需要分布式共识。

### 11.4 本体工程（实现定版）

**选型**：Go（与平台后端同语言同工具链）；纯标准库逐项核过：上报/拉单走 `net/http` + `crypto/tls`；订单验签 `crypto/ed25519`（标准库）；哈希 `crypto/sha256`；报文 `encoding/json`；原子写 `os.Rename` + `Sync`；探活 `net.DialTimeout` / `net/http`；资源采集直读 `/proc` 与 cgroup v2 文件——全表无一项需要第三方包。**YAML 解析不进 Agent**：配置内容校验是平台下发前的职责（8.3 校验链），Agent 只做哈希比对与「调目标组件自身校验命令」——这条同时是安全边界：Agent 不理解配置内容，就不可能被配置内容攻击解析器。运行形态：systemd unit 托管（`Restart=on-failure`、`WatchdogSec` 配合进程内健康自检喂狗）；不做 daemon 自我双 fork。分发形态：一个二进制 + 一个 unit 文件 + 一份 config（JSON，Agent 自身配置：平台地址、token 路径、manifest 缓存路径、心跳周期覆盖项——只许运维项，不许业务项）。离线分发，不依赖目标机包管理器与运行时。备选 Rust 静态体积更小但团队与执行者无此栈，**驳回**留痕：轻量不只看产物字节，还看实现与维护的重量。差分/增量升级方案同样**驳回**留痕（解包库与复杂度都重，全量包在局域网分发无压力）。

**模块划分（单进程六包，包间只经接口交互，不许跨包摸全局状态）**：

| 包 | 职责 | 边界（不许做的事） | 主要状态 |
|---|---|---|---|
| `probe` 监控面 | 三路探活（进程/端口/健康端点）、资源采集（直读 `/proc/<pid>/stat`、cgroup v2 `memory.current/cpu.stat`；unit 状态以 /proc 进程存在性为主、`systemctl show` 子进程仅作兜底校验）、受管文件哈希清单计算 | 不合成健康结论（只报原始事实）；不写任何文件（哈希只读） | 无持久状态 |
| `reporter` 上报面 | seq 分配、上报队列（心跳/快照/事件/回执/日志分片共用一条出站管线）、失败 spool 落盘与补报、dropped_count 显形 | 不理解报文业务语义（只管可靠投递）；不直接读 probe 内存结构，经内部事件通道取 | spool 文件 |
| `executor` 执行面（WP-10 启用） | 拉单、验签验令牌验 manifest、订单状态机驱动、断连续执、恢复对账摘要生成 | 不直接碰文件系统（一切落盘动作经 `filetx`）；不直接拼 shell 命令（服务动作经白名单枚举，见下） | journal |
| `filetx` 文件事务（WP-10 启用） | 五步本地事务原语：备份→临时写→fsync→原子 rename→哈希回执；回滚（恢复上一版+触发重新生效动作回调）；受管路径规范化校验 | 只被 `executor` 调用；不知道订单概念，只认「目标路径+内容+期望哈希」 | 备份目录（每目标最近 5 份） |
| `upgrader` 升级面 | 双槽自升级（11.12）：以子命令模式运行（`agent upgrade-apply <pkg>`），不常驻 | 不参与订单执行面状态机；升级订单只由它消费 | 槽位状态文件 |
| `guard` 自监控 | RSS/CPU 自采样（读自身 /proc/self）、超限降级（先停日志大分片回传、再停事件增量，全量快照与心跳最后停——保命顺序写死）、看门狗喂狗、store 损坏计数汇总 | 不做业务决策，只做自保护与显形 | 计数器随心跳上报 |

模块边界的工程理由一条：执行面是最重模块，必须与监控面**故障隔离**——executor panic 或死循环不得拖死 probe/reporter（进程内以 goroutine + recover + guard 监督重启子任务实现；进程级崩溃由 systemd 拉起，拉起后 executor 依 journal 恢复、监控面无状态直接续跑）。

**本地状态存储（零数据库，文件形态逐项定死；目录 `/var/lib/platform-agent/`，0700，属主为 Agent 运行用户）**：

| 存储 | 形态 | 内容 | 上限与保留 | 损坏自愈 |
|---|---|---|---|---|
| 上报 spool | `spool.jsonl`，一行一报（JSON），行尾带该行 sha256 前 8 字节作廉价校验 | 未 ack 的心跳/快照/事件/回执/日志分片 | 环形上限 1000 条且 ≤5MB，先到为准；超限丢最旧并计 dropped_count 显形 | 启动时逐行校验：坏行丢弃并计 `store_corrupt_count`（随心跳上报），不许一行坏数据堵死整队 |
| 订单 journal（WP-10） | 每订单一目录 `orders/<order_id>/`：`order.json`（平台签名订单包原文，只读保存）、`state.json`（当前状态+当前步+步证据，临时文件+rename 原子更新）、`steps.log`（追加式步骤流水） | 执行中与终态订单全量 | 终态订单保留 7 天后清理目录；台账摘要 `ledger.jsonl` 常驻（一行一订单终态，对账用） | 启动自检：state 为执行中 → 按已完成步恢复续跑或标 `interrupted` 待平台对账裁决，不许凭空消失；state.json 损坏 → 以 steps.log 末行重建状态，两者皆坏 → 标该单 `journal_corrupt` 回执平台、人裁，不自作主张重跑 |
| manifest 缓存 | `manifest.json`（原子更新）+ `manifest.sig` | 平台下发的受管文件清单（版本、路径白名单、允许动作），平台签名 | 只存当前版 + 上一版（回滚对账用） | 校验签名不过 → 拒用新版、沿用上一版并上报；两版皆无 → 执行面关闭（只监控），显形不许裸奔执行 |
| 基线哈希表 | `hashes.json`（原子更新） | 受管文件当前哈希基线（漂移检测比对用） | 随 manifest 版本 | 损坏 → 全量重算受管文件哈希重建（只读操作、安全），重建期间漂移状态显「未知」不许涂绿 |
| 升级状态 | `upgrade.json`（原子更新） | 当前槽/待确认槽/自检截止时刻 | 常驻 | 损坏 → 以槽位软链实况为准重建（软链是事实源，状态文件只是缓存） |
| epoch 文件（WP-10） | 独立小文件，fsync 落盘 | 已见最大令牌纪元号（11.8） | 常驻 | 同 journal 纪律，损坏按最大值未知处理：执行面关闭待对账，不许猜 |

明确不存：受管配置文件的**内容副本**不进状态目录（备份归 filetx 的备份目录、在受管目录内就近存放，沿「留最近 5 份」）；平台 token 只存于独立凭据文件（0600），不进任何 JSON 状态文件。

**受管文件清单（manifest）与权限模型（代码层落地）**：
- manifest 结构（平台侧由 config_targets 派生、下发时平台签名，Agent 验签后才生效）：`{manifest_version, host_id, issued_at, files: [{path, actions: [read_hash, write, backup], service_units: [unit 名]}]}`。Agent 侧一切文件与服务动作先查 manifest：路径不在清单内 → 拒绝执行、回执 `rejected_out_of_manifest`；服务动作的 unit 不在该文件的 service_units 内 → 同样拒绝。
- **路径规范化（防逃逸，代码层写死）**：每个目标路径先 `filepath.EvalSymlinks` 解析（含父目录逐级），再与 manifest 中的规范化路径做**全等比对**（不做前缀匹配——前缀匹配会被 `/etc/app/../` 与软链跳出绕过）；临时文件只许建在目标文件同目录（保 rename 原子性）且文件名带订单号后缀；备份目录固定为目标同目录的 `.platform-backups/`，不许订单参数指定备份路径。
- **命令执行白名单**：服务动作只允许枚举 `start / stop / restart / reload` × manifest 内 unit，`exec.Command` 参数数组直调 systemctl，**全 Agent 代码禁止出现 shell 拼接执行**（不许 `sh -c`，以代码审查 grep 为验收项）；组件自身的校验/试加载命令若需调用，命令模板随 manifest 下发并签名，参数只许来自订单的枚举字段，不许自由文本。
- **运行身份**：专用用户 `platform-agent`（无登录 shell、无 root 常驻）；受管配置目录以目录 ACL/属组给该用户写权限（安装侧口径归部署模板，代码层只依赖「写得进或写不进」这一事实、写不进即回执权限错误显形）；确需特权的服务动作走 sudoers 精确条目（`systemctl <action> <unit>` 逐条枚举，与 SSH 通道共用同一份白名单定义，见 10.4.2），Agent 代码以普通用户身份调用 sudo 并回收 exit code；确需 root 的生效动作逐组件立例外清单进 manifest（`requires_root: true` 逐文件标注），不许整体提权。systemd 单元加固：`NoNewPrivileges`、状态目录外文件系统只读视角（`ProtectSystem=strict` + 状态目录与受管路径白名单可写）。
- **凭据**：token 文件 0600；平台签订单用 Ed25519，Agent 内置平台公钥（随二进制发布，换钥走 Agent 升级通道，不许配置文件热换公钥——防降级攻击面）。

### 11.5 监控面协议（阶段一只监控，定版）

**形态**：Go 单二进制、轻量（硬指标见 11.3）；HTTPS 主动 POST 上报，平台零入站连接；不上 gRPC/长连接。端点前缀 `/api/agent/v1`：

| 方法与路径 | 用途 | 频率 |
|---|---|---|
| `POST /api/agent/v1/register` | 一次性注册码换 agent_id+token，注册码即焚 | 首装一次 |
| `POST /api/agent/v1/heartbeat` | 心跳与自身状态 | 30s |
| `POST /api/agent/v1/reports` | 实例状态全量快照 | 60s + 启动即报 |
| `POST /api/agent/v1/events` | 状态变化增量（合并 5s 窗） | 事件触发 |

**上报字段（定死）**：通用头 `agent_id, seq（全通道单调递增）, sent_at（参考）, boot_id`；心跳含 `agent_version, uptime_sec, self_cpu_pct, self_mem_bytes, dropped_count`（本地积压丢弃必须报数显形，队列落盘小环上限 1000 条）；快照每实例含 `instance_key（unit/容器名）, component_key, process_state(up|down|absent|unknown), port_state, health_state（附 http 状态码/耗时/错误分类）, version_observed, pid, started_at, restart_count, cpu_pct, mem_bytes, config_files[{path,sha256}]`。资源取不到填 null 禁 0；三路探活分开报原始事实，Agent 不许自合成健康结论。每条上报带 Agent 本地时间（`ts_agent`，只作事件排序辅助）与平台接收时间（`ts_recv`）；平台一律以 **`ts_recv` 为权威时间戳**；心跳附带本地时钟偏差值，**偏差 > 5s（经验值）触发时钟告警**——时钟漂移污染一切判定，Agent 是离主机最近的哨兵。

**上报内容分两类、纪律相反**：**状态**是快照语义——只报最新，断连恢复后先报当前全量快照收敛平台合成，**历史状态点不补报**（补旧点会制造假绿）；**事件**是审计语义——启停/漂移/执行结果进本地环形缓冲，断连恢复后按时序**补报不许丢**。配置漂移哈希比对 **300s** 一轮；状态变化（组件启停、漂移检出、执行回执）**即时增量上报**，不等周期。

**平台侧处理**：以 `(agent_id,seq)` 去重、响应回 `acked_seq`；响应体只许只读指令位 `{server_time, acked_seq, want_full_report}`，阶段一禁任何改变主机状态的指令。落库先拆行进 component_status_observations（source=agent_local，与 platform_probe 分开存），健康任务合成时作探活源的本地一路读入，**不新增第五源**；双通道合成采 7.2 定版表。失联判定：last_seen_at 超 3 个心跳周期（90s）置 offline，其观测按缺失处理、余源照常出降级状态——Agent 永不是任何状态的唯一来源。凭据：平台只存 token_hash，Agent 侧 token 落盘 0600；同 token 换 machine-id 出现即拒绝并告警。

### 11.6 协议版本兼容策略

- **版本号分三层，各管一段**：传输协议 `/api/agent/v1`（主版本，只在不兼容变更时进位）；报文次版本 `proto.minor`（每次新增可选字段/新枚举值 +1，向后兼容）；订单结构 `order_schema`（独立进位，步骤 action 枚举扩充走它）。三层分开是为防「改个日志字段就逼全网 Agent 升级」。
- **兼容规则（双向写死）**：平台**必须**同时接受当前与前一个**次版本**的 Agent 上报与拉单；未知字段一律忽略（JSON 前向兼容铁律，双向都守）；**未知枚举值不许猜**——订单包里出现不认识的 order_type 或 action，整单回执 `rejected_proto`；回执里不出现 Agent 造的新枚举；新字段一律可选 + 给默认语义，任何「必填化」变更 = 主版本进位。
- **裁决注记（主版本 N-1 降为预留）**：早期口径要求平台长期同时接受当前与前一个**主版本**（N 与 N-1）的 Agent——PM 裁决降为预留：WP-05 首发时无存量 Agent，WP-10 落地时存量均为同主版本，养双主版本收报分发是为不存在的包袱付账；DESIGN 中显式记「主版本 N-1 兼容降为预留」，日后真出现跨主版本存量再以变更启用，不许默默删、也不许现在就实现。
- **协商**：注册与每次 pull 时 Agent 上报 `proto:{min,max}` 与 `agent_version`，平台按交集选报文次版本落库于 agents 表 capabilities JSON（3.7），不存在运行时反复试探。每报信封带 `proto: {min, max}` 与 `agent_version`；执行面响应体带 `min_proto_required`（平台最低协议要求通告，不是命令，Agent 不许据此自改行为、只许显形上报）；低于下限的 Agent 只许监控上报、不下发执行单，降级在主机档案显形。
- **升级顺序铁律**：先升平台（兼容旧 Agent）→ 再滚动升 Agent（一台验稳再下一台）；**不许先升 Agent 再升平台**。Agent 自升级包由平台按目标 Agent 的当前协议版本封包，版本错位时升级包走 SSH 兜底通道，不新开通道。

### 11.7 执行面协议与五步本地事务（阶段二，WP-10 启用）

**通道形态定死**：订单不由平台「推」给 Agent——Agent 不监听入站。**Agent 在既有出站通道上主动拉取待执行订单**，拉取与心跳同周期合并不单开连接；指令到达延迟 = 一个上报周期内（心跳 30s），部署/下发是分钟级任务，此延迟可接受，不许拿「实时性」借口引长连接。拉到订单先落本地 journal 再回 ACK，平台以 ACK 为「已交付」分界。订单是一份**自包含工单**（做什么、目标版本、期望哈希、生效方式、回滚指向），执行全程不需要平台在线——这是执行面与 SSH 逐步远程执行的本质区别。

**执行面端点（在 11.5 四端点之外新增 3 条，Agent API 合计 7 条）**：

| 方法与路径 | 用途 | 触发 |
|---|---|---|
| `POST /api/agent/v1/orders/pull` | 拉取待执行订单（一次至多 1 单：单写者既定） | 心跳/reports 响应 `pending_orders > 0` 时；或 Agent 空闲且本地无执行中订单时随全量快照捎带试探 |
| `POST /api/agent/v1/orders/receipts` | 执行回执批量上报（状态迁移与步证据） | 每次状态迁移即发（经 reporter 管线，断连进 spool） |
| `POST /api/agent/v1/orders/logs` | 执行日志分片回传（命令 stdout/stderr、步骤流水） | 执行期间增量；分片 ≤64KB，每单日志总量上限 5MB，超限后只保留尾部并在后续分片置 truncated 显形（单行 ≤4KB 先在本地按行截断）；回传优先级低于回执与心跳 |

**响应体扩展**（heartbeat / reports 响应增补）：`{server_time, acked_seq, want_full_report, pending_orders: int, min_proto_required: int}`。

**pull 请求**：`{agent_id, seq, sent_at, running_order_id (string|null), proto: {min, max}, agent_version, ledger_digest}`——`ledger_digest` = 本地 ledger.jsonl 的滚动哈希（订单 id + 终态拼接哈希），平台据此低成本发现台账分叉（摘要一致不深查、不一致才走对账全量，见 11.9）。

**订单包（pull 响应，平台签名，Agent 验签不过整单拒绝）**：

| 字段 | 类型 | 说明 |
|---|---|---|
| order_schema | int | 订单结构版本（与协议版本独立，见 11.6） |
| order_id / order_type | string / enum | order_type 定版四值：`deploy`（组件部署/卸载/启停）、`config_update`（配置落地）、`agent_upgrade`（只许 upgrader 消费）、`probe_only`（只读核查单：拉现存文件哈希与实况、不许写——对账与漂移定性用） |
| plan_hash | string | 平台计划哈希幂等：同 order_id 同 plan_hash 重复 pull 返回同包；同 order_id 不同 plan_hash = 平台侧事故，Agent 拒绝并回执 `plan_conflict` |
| issued_at / expires_at | RFC3339（平台时间） | 过期单不许执行：Agent 以「pull 响应里的 server_time 锚点 + 本地单调时钟推算」判过期（本地墙钟不可信），过期回执 `expired_not_executed`，平台需重签新单 |
| execution_token | `{token_id, epoch}` | 单写者令牌（11.8）：平台侧订单锁签发，Agent 校验令牌 epoch 与本地已见最大 epoch 的围栏关系，且 token 未被平台吊销（吊销名单随 pull 响应捎带 `revoked_token_ids[]`）；SSH 通道执行时平台不签发 Agent 令牌（双写从签发源头杜绝） |
| manifest_version | int | 本单依据的受管清单版本；与 Agent 本地 manifest 不符 → 先同步 manifest（随单捎带签名 manifest）再执行，同步失败整单拒绝 |
| steps[] | array | 步骤序列，每步 `{step_id, action, ...}`，action 枚举定版六值：`write_file`（经 filetx；content 以 `content_b64` 给全量，一期不做 content_ref 引用优化）、`service_action`（unit + start/stop/restart/reload，unit 必须落在该文件 manifest 的 service_units 内）、`run_validate`（manifest 签名的校验命令模板 + 期望 exit code）、`http_probe`（本地端点 + 期望状态码）、`sleep`（生效等待，上限 300s，防无界等待）、`capture_hash`（对指定受管文件回哈希作证据）。步骤参数只许结构化字段，**不许出现自由 shell 文本** |
| signature | string | Ed25519 签名，覆盖除 signature 外全包的 canonical JSON（字段排序与编码规则在 DESIGN 定死，执行者不许自由发挥序列化）；签名载荷须含 `order_id ‖ host_id ‖ epoch ‖ 目标版本 ‖ 内容哈希 ‖ expires_at` 全量字段——改任何一字段签名即失效，不许只签哈希留其余字段裸奔 |

**Agent 侧订单状态流转（定版）**：每张订单在 Agent 侧只有一个状态字段：

```text
FETCHED（已拉取落盘）
  → VERIFIED（验签 ✓ / 版本单调 ✓ / 令牌纪元 ✓ / 未过期 ✓ / manifest 一致 ✓）
      [→ REJECTED：任一验不过，不执行、零落盘、回执拒因，平台侧订单标 failed_precheck；验签失败另发安全事件]
  → STAGED（执行五步事务，步进逐条记 journal，见下表）
      [→ ROLLED_BACK：事务内失败且自动恢复上一版成功]
      [→ STUCK：自动恢复也失败，停一切自动动作、等人工，回执最高优先级]
  → LANDED（五步走完：文件哈希 ✓ + 组件认账信号 ✓，回执带三级证据字段）
  → VERIFYING（等平台三步终判，判据与超时归 8.2，Agent 只供本地证据与等待，不冒充终判）
      [→ VERIFY_FAILED：平台判败下发回滚单 → 走同一状态机执行回滚订单]
  → DONE（平台确认三步全过、active 指针推进后，Agent 标单关闭）
```

名称纪律：平台侧版本状态只用 3.10 的一套（`dispatched → verifying → active / verify_failed`），Agent 侧状态是订单执行细节，**不许冒充版本状态**。映射：FETCHED/VERIFIED/STAGED ↔ 平台 dispatched（步骤回执驱动前端进度）；REJECTED ↔ 订单 failed_precheck（未动主机，平台可改单重发）；ROLLED_BACK ↔ 订单 dispatch_failed + 留痕（主机已回到上一版，不许标「部分变更」）；STUCK ↔ 订单挂起（最高级事件 + 通知叫人，图上如实呈现，沿双败挂起口径）；LANDED ↔ 仍 dispatched、回执证据 landed/component_ack 已置位，前端显「已落地未验活」黄态；VERIFYING ↔ verifying；DONE ↔ active。

**回执报文**（receipts，一条 = 一次状态迁移）：`{order_id, state, step_id (可空), ts_agent, evidence: {landed_hash (可空), ack_signal (可空，字符串：来自 service_action/run_validate 的原始 exit code 与关键输出摘要，截断 512B), local_probe (可空，http_probe 结果)}, error_class (失败时必填，枚举与采集质量中心共用), error_detail (截断 1024B)}`。回执执行原文前须做凭据模式擦除，擦不干净宁可截断原文。**Agent 的本地完成只表示「本地事务完成 + 本地证据齐」，对应回执证据的 landed + component_ack 两级；平台侧的 verified（8.2 第三步数据级终判）由平台健康任务在 VM 数据面裁决，Agent 无权报 verified。**

**五步本地事务与失败矩阵（配置下发；部署订单同构）**：部署订单走同一台状态机，STAGED 内换成等价序列：预检 → 按 digest 拉/载镜像 → 渲染 compose 落盘（绝对路径归一化）→ 起容器 → 健康检查；每步幂等、每步记检查点、失败同走 ROLLED_BACK / STUCK 出口。不许为两类订单写两台状态机。

| 步 | 动作 | 失败处置（写死） |
|---|---|---|
| 1 验包 | 验签、验版本单调、验期望哈希与包内文件清单自洽、验令牌纪元、验未过期 | 任一不过 → 不落盘、`REJECTED` 回执，**零副作用**（一个字节都不许写）；验签失败另发安全事件（11.10） |
| 2 暂存校验 | 写临时文件，按组件校验语法/可解析性（哈希比对、组件自身校验命令/试加载手段——试加载只许解析校验、**不许真抓取任何设备**）；校验器缺失的组件显式标「未校验」进回执证据，不许假装校过 | 语法错/校验失败/现文件读不到/备份写失败/磁盘满 → 删临时文件、订单终止，主机零改动（此时未动现行文件，不算回滚），回执标 validation_failed / failed(step=backup\|stage) |
| 3 原子替换 | 备份现行文件（留最近 5 份）→ 临时文件原子 rename 覆盖 | 备份失败在替换前 → 中止、零改动；rename 同目录设计使其必同设备、是原子操作，不存在「换了一半」，失败即原文件完好；此步异常视为环境事故时以备份 rename 回并验哈希 → `rolled_back` 或 `rollback_failed` |
| 4 生效动作 | 按生效矩阵（8.5）执行重载/SIGHUP/重启，取组件认账信号 | 动作报错或信号超时 → 自动恢复上一版文件并重做生效动作（回滚子事务）：恢复成功 → `ROLLED_BACK`；恢复信号也取不到 → `STUCK`；按生效矩阵允许重试一次（reload→restart 升级路径以矩阵为准）仍败才走恢复 |
| 5 落地自查 | 正式文件哈希 vs 期望哈希；更新漂移比对基线 | 哈希对不上任何已知版本（被并发改动污染——意味着有人绕过令牌在写）→ 按重大漂移事件上报 + 自动恢复上一版 + 置该主机「执行面冻结」标记，平台查明前不接新单（令牌失守的烟雾报警，见 11.8） |

**幂等与断点续行**：同一订单重复交付（网络重试、Agent 重启后重拉）以 `order_id + 目标版本 + 期望哈希` 三元组判重，journal 已有同单终态的直接回放回执、不重复执行。Agent 进程在事务任一步被杀（OOM/断电/主机重启），启动后先读 journal 自恢复：停在步 2 的清临时文件重走；停在步 3 后步 5 前的，**先查正式文件哈希再决定**——等于期望值视为替换已成、从步 4 续；等于上一版视为未替换、从步 3 续；未替换前标 `interrupted` 待对账；已替换未验活 → 先做本地验活，过了补报、不过走步 5 回滚链；两者都不等 → STUCK 等人工，不许猜。一次订单只许自动回滚一次；`rollback_failed` 后 Agent 停止对该目标的一切自动动作、保留现场（备份、journal、临时文件全不清），监控面照常。回滚走**同一套本地五步事务**，不许发明「快速回滚通道」绕开校验。

**回滚与断连的衔接（采集侧口径）**：平台回滚令、或订单内预授权的自动回滚令牌在手时，Agent 可凭令先行回滚、事后补报对账——回滚是本地安全动作，不许设计成「等平台批准」；**没有预授权令牌，断连期间不许自行回滚、也不许自行继续下发**，保持现状等令。Agent 本地必须留**回滚槽**：上一版受管文件的完整副本与哈希（配额见 11.3，删减顺序先删日志、永不动回滚槽）。回滚的终判仍是平台侧三步（8.2）：回滚后验活过，整单才记 rolled_back 成功；回滚没验活就报「已回滚」，和没回滚没区别。

### 11.8 单写者令牌仲裁全设计（最轻实现）

- **铁律**：同一主机同一时刻只许一个执行者（Agent 或 SSH 通道）持有执行令牌；**双写一次，版本对账全废**，此为本章最不许破的纪律。
- **粒度**：整台主机一枚，不按组件拆。理由：同机组件共享底座（docker 守护进程、compose 工程、端口空间、磁盘水位），一个订单改 A 组件可能重启共享依赖，按组件发令牌等于假装互不干扰；一期主机 ≤5、单机订单本来串行，整机令牌不损失吞吐；粒度越细防双写的证明越复杂。令牌行预留 scope 字段（默认 `host`），不许现在就为假想需求上细粒度。
- **令牌结构与租约**：令牌 = 平台库 `exec_tokens` 一行（表结构见 3.7）：`holder`（agent / ssh_fallback）、`epoch`（单调递增整数，每次发放 +1，永不复用）、`order_id`、`issued_at / expires_at`、`granted_by`。租约与订单绑定发放：初始租约 = 订单预计执行上限（设计值 30 分钟，部署类订单可在发单时按计划标注延长），执行方以步进回执/心跳**续租**，回执即续租、不单开续租协议。expires_at 过后令牌自动失效、平台可重新发放（epoch +1）；但失效不等于现场干净——重发前平台必须先拿到该主机最新快照确认无未决订单（与 11.9 对账联动），不许令牌一过期就把新执行者放进去。
- **Agent 侧围栏**：Agent 把已见最大 epoch 持久化在 epoch 文件里（每次变更 fsync 落盘）；订单签名载荷含 epoch，**epoch 小于已见最大值 → 直接 REJECTED**（防重放与防旧通道复活的同一道闸）；epoch 大于当前持有值且租约已切换 → Agent 承认新持有者，自己若有未完事务，按 11.9「走完当前原子步即停」交棒并回执说明。
- **防双写的证明骨架**（逐个堵死知情来源）：①单一发放方——令牌只由平台一处发放（库一行 + 行级锁/唯一约束），不存在分布式共识问题，这是整机令牌能做轻的根本原因；②SSH 通道无旁路——SSH 执行实现动手前同样查令牌行，非本通道持有或 epoch 不符直接拒单（运维绕开平台直接 ssh 上机属于主机侧人工操作，靠漂移检测兜底显形，本设计不假装能防人肉登录）；③纪元围栏专治「僵尸持有者」（断连期间令牌被收回重发，旧持有者恢复后继续写——其后续写动作必撞 epoch 已变而自停；SSH 兜底每次执行前回查令牌行 epoch）；④落地哈希是最后一道烟雾报警——万一全数失守发生双写，11.7 步 5 的哈希自查必然撞见「既不等于本单期望、也不等于上一版」，触发 STUCK + 执行面冻结。防线可以被突破，但不许无声突破。
- **Agent 离线时的订单处置**：订单不自动改道 SSH 并发执行；平台提示「Agent 离线」，由人决定等恢复，或**人工授权改道** SSH 兜底执行（走同一订单、同一版本号、令牌重新发放给 SSH 通道、留痕改道原因进审计）。
- **人工强制接管（审计形态定版）**：入口只在平台任务中心，**必填接管原因**（自由文本不许空）、二次确认显示当前持有者与未决订单清单；执行：epoch +1、旧令牌行不删、置 `revoked` 并记 `revoked_by / revoked_at / reason`，生成独立审计事件（进统一审计表，target_type=exec_token），与订单审计互链；被接管方下一次接触平台时收到 epoch 变更通知，未完事务按交棒规则停手回执，**接管不许抹掉旧持有者的执行痕迹**；接管后 SSH 救场仍走同一订单或人工新单、版本口径不变，救场结束令牌按正常流程释放，不许 SSH 通道长期占牌。未过期前，另一通道（SSH 兜底）只许做**只读**核查，不许执行写操作。

### 11.9 断连语义与恢复对账（定版）

总原则一句：**断连不改变已接订单的命运，只冻结新订单的进入。** 理由：订单是自包含工单，执行不依赖平台在线；半途暂停一条本地事务，比让它走完或回滚干净更危险——暂停点落在替换与生效之间就是半新半旧。定性是**可用性解耦**：订单执行与状态上报不依赖一条长-lived 会话存续，平台重启、Agent 重启、网络抖动都只是补报时序问题，不是执行正确性问题（此表述不暗示「断连常见」）。

| 场景 | 语义 | 细则 |
|---|---|---|
| 订单还没被 Agent 拉走，断连发生 | **平台侧持有** | 订单停在 dispatched 未交付分界前；平台不许假定已送达，更不许改走 SSH 并发同一订单（令牌纪律）；恢复后正常交付 |
| Agent 已接单、事务执行中，断连发生 | **继续走完** | 五步事务一气走完或自动回滚，绝不中途暂停；回执进本地事件缓冲，恢复后按序补报。平台侧在此期间只显「执行中、回执未达」，**不许标失败、不许超时判死**——执行超时判定以 Agent journal 的步进时间戳为准，断连时长不计入执行超时 |
| 订单已 LANDED、处 VERIFYING，断连发生 | **就地等判** | 三步终判在平台侧（查 VM），断连不影响判据本身（数据面走 vmagent→VM，不经 Agent 通道）；判败的回滚单等恢复后交付，窗口内主机保持新版本运行并在图上显「未验活」黄态，不许 Agent 自行揣测回滚 |
| 断连超过阈值（30 分钟，与失联运维升级同线） | **冻结新单 + 运维事件** | Agent 侧继续监控面与漂移比对（本地职责不停）；交付时已过 expires_at 的排队订单，恢复后一律 REJECTED 回「过期未执行」，由平台决定是否重发（防断连三天后一串陈年订单涌进来连环改现场） |
| Agent 进程重启/主机重启（断连的极端形态） | **按 journal 自恢复** | 见 11.7 幂等口径；恢复后第一件事不是接新单，是先报全量快照 + 未决订单清单（见下） |

**回滚单的优先级**：恢复连接后若平台同时有回滚单与新订单排队，回滚单先行交付——先把现场收回已知状态，再谈新变更。

**恢复后对账五步（顺序不许换）**：①Agent 报当前全量快照（组件状态、受管文件哈希清单、Agent 版本），平台先收敛合成；②Agent 报未决订单清单（order_id、Agent 侧状态、目标版本、落地哈希）；③平台逐单对账，以 Agent 的 journal 事实为准修正平台记录（改账本身留审计痕，不许静默改账）；④断连期事件流水按序补报（带断连标记；状态点不补）；⑤全清后才恢复向该主机交付新订单；有 STUCK 单的主机保持冻结、先人工处置。

**对账三情形（与五步配套，连接恢复后首报带 ledger_digest 比对）**：①摘要一致 → 只补报断连期回执与日志，完事；②平台有单、Agent 台账无此单 → 以「从未拉取成功」论，平台可重签新单（旧单作废留痕），不许平台假定它执行过；③Agent 有终态、平台未收 → Agent 补报终态回执 + 关键证据（landed_hash 与现存文件哈希实况），平台据实况哈希裁记，**文件实况是最终事实源**；④Agent 标 `interrupted` 的单 → 平台下发 `probe_only` 单核查现存文件与服务实况后，由人裁「续跑/回滚/作废」，Agent 不许自选。断连超过订单 expires_at 的未执行单，恢复后直接回执过期、不许补执行——宁可重签，不许拿旧令牌在新局势下动手。验活窗口在断连期间照走不误：平台侧数据面信号（VM 样本）不依赖 Agent 在线，11.11 的 H1/H2 照常判；断连只影响回执到达时间，不影响判定本身。

### 11.10 安全规格（签名、防重放、最小权限、防线实话）

- **指令签名**：平台持 Ed25519 私钥（只驻平台侧凭据托管，沿主密钥口径、不落盘明文）；Agent 内置/首装时注入平台**公钥**（公钥不是秘密，可随安装包走，但安装包本身的 SHA-256 须经 SSH bootstrap 通道带外校验，防公钥被掉包）。一切改变主机状态的内容（阶段二的订单包、阶段一的注册应答）带平台签名，Agent 验签才受理。
- **验签之外四验**（任一不过 REJECTED）：版本单调（旧版本不许盖新版本，回滚单以订单类型显式豁免且指向明确历史版本）、纪元围栏（11.8）、订单未过期（expires_at）、内容哈希自洽（包内文件清单与期望哈希对得上）。
- **防重放四件套**：①order_id 全局唯一，Agent journal 记已执行 order_id 集，重复交付只回放回执不重复执行；②epoch 单调围栏；③expires_at 过期即 REJECTED，重放一张三天前的合法订单也进不来；④内容哈希与版本单调校验。网络层重放一份旧订单，得到的只是同一份旧回执。
- **验签失败的处置**：REJECTED + 最高优先级安全事件上报（计数、来源、载荷摘要——不记完整载荷防日志泄敏）；同主机验签失败连续 ≥3 次，Agent 自动冻结执行面并只报不执，等人工核查。
- **Agent 自身凭据**：只有一样——每台主机独立的 Agent 身份令牌（出站通道向平台证明身份），与订单签名公钥是两回事。令牌首装时由 SSH bootstrap 一次性注入，存 Agent 状态目录、文件权限 **0600**、属主为 Agent 专用账户；不进日志、不进回执、不随快照上报（快照里只报令牌指纹后 8 位供平台对账）。**轮换**：双令牌重叠窗口——平台生成新令牌、经已认证通道下发，新旧并存接受（窗口设计值 24h），新令牌首次成功使用后旧令牌由平台作废，轮换全程不中断。令牌疑似泄漏：平台侧一键吊销该主机令牌，Agent 出站即被拒，处置走 SSH 重注入，吊销进审计。
- **业务凭据不经 Agent 留存**：Agent **不持有**任何被管组件的业务凭据（SNMP community、v3 凭据等归平台生成配置时注入目标文件，Agent 只搬运签过名的配置包，不解析、不留存凭据明文副本；配置包在 Agent 侧落盘即在状态目录 0600 暂存，订单关闭后清除暂存正文，只留哈希与 journal 记录）。凭据不进 Agent 的 journal、回执、上报与日志（与平台侧同一纪律）。
- **最小权限**：见 11.4 权限模型（专用低权账户 + sudo 命令级白名单与 SSH 通道共用同一份定义 + 受管路径白名单）。受管路径之外不写，受管进程之外不管；**哪怕订单签名合法，清单外路径一律拒绝并在回执标 refused_out_of_scope**——防的是平台侧发错单与下条的攻破场景，不是防签名。
- **平台被攻破时的防线（实话，不许吹）**：**若平台签名私钥失守，Agent 在密码学上分不清真订单与伪造订单——签名只能证明「令是平台发的」，证明不了「平台没被攻破」。任何声称「平台被攻破 Agent 还能全身而退」的设计都是吹牛，本设计不吹。** 此情形下剩下的实际防线只有：①Agent 权限最小化封顶伤害面（伪造订单也只能在受管路径内、按受管组件的操作集动作，拿不到任意命令执行、拿不到主机上其他系统与数据的写权）；②高危动作的额外闸——涉及凭据轮换的订单在 Agent 侧额外要求「双人复核标记」字段随签名载荷下发，复核标记由平台侧**第二把密钥（复核密钥，与订单签名密钥分离保管）**签发，单私钥伪造一张单缺复核标记即被 REJECTED（复核密钥分离保管细则归凭据安全评审关闭，挂准入 2）；其余高危类（删 module、全场重启类）在平台侧的人工确认闸，被攻破时同样靠不住，如实标注为弱防线；③速率与幅度熔断（Agent 本地硬限：单位时间订单数、单日全场重启类动作数超阈值自动冻结执行面并告警，阈值设计值随靶机期定版、先留机制）；④双份留痕不可抹（journal 追加式落盘 + 随回执实时上报平台审计，攻破平台的人能删平台侧账，删不了已散到各主机 journal 里的执行流水，事后对账能拼回「哪台机器在什么时候被谁的签名动过」，journal 保留窗口即取证窗口）。结论写死：**Agent 不是平台失守的保险丝，平台侧的账号、权限与主密钥保护才是主防线**；任何产出不许宣称「有 Agent 签名所以平台被攻破也安全」。恢复路径：确认私钥泄漏后，平台换新密钥对 → 经 SSH bootstrap 通道逐台带外换公钥（公钥注入不走已被攻破的签名通道）→ 旧签名的一切订单全场作废，此流程写进 DESIGN 的安全事件处置，不许临场现编。

### 11.11 验活钩子、资源干扰边界与故障隔离（采集侧护栏）

#### 11.11.1 验活钩子（嵌进执行状态机，不另起一套判定）

先分清两套状态机：Agent 侧订单执行状态机（11.7）管「文件落没落地、组件认没认账」，证据在 Agent 侧；8.2 三步终判管「数到没到、量对不对」，其第二步（抓取级）与第三步（数据级）的证据只在平台侧。衔接点只有三处钩子：

| 钩子 | 位置 | 等什么信号 | 等不到怎么判 |
|---|---|---|---|
| H1 生效后验活门 | 本地事务步 4（按生效矩阵生效）完成、回执 component_ack 之后，订单**不许关单**，挂 verifying | 平台侧终判第二步：生效后第一个完整采集周期内，受影响目标 up=1、抓取无新增错误 | 1 个完整周期未过 → 订单标黄（验活中异常），继续等第三步窗口；不许提前判败——300s 档设备一个周期就是 5 分钟，手快就是误杀 |
| H2 数据级终判门 | H1 过后 | 第三步：第二个完整周期结束前 VM 查到新样本，且样本数与下发前 diff 算出的期望对账（非预期突降 >30% 判败，与 8.2 同源同阈值） | 超 2 个完整周期无新样本、或样本数对账判败 → 整单判败，触发回滚路径（11.7） |
| H3 滚动下一片门 | 多实例/多分片滚动下发时，上一片 H2 没过，**下一片不许动** | 上一片 verified | 上一片判败 → 全单停滚，已成功片保留、未动片不动，整单记 partial_failed（沿部署失败策略定版） |

补充两处特殊形态：**新装组件（无基线）**终判改用 8.2 第 3 条的「首样本到达 + 必采 OID 集实测」。**Agent 自升级**时它是执行者又是被验对象，**自验一律无效**——升级后验活只认平台侧信号：新版本心跳恢复（带新版本号与双槽回滚状态）+ 升级后首个部署/下发订单的 H1–H3 全链走通，或至少一次只读巡检任务回执正常；Agent 报「我升级成功了」只算 component_ack 的一半，平台侧没确认前旧槽位不许删。

超时口径：全部验活窗口**按受影响设备自己的采集周期数计**（60/120/300s 分档各算各的），从生效动作完成时刻起算；Agent 本地只许记「生效完成时刻 + 受影响目标的周期档」，不许在本地用固定秒数倒计时判败——判败权在平台，Agent 只报事实。

#### 11.11.2 执行大动作对采集的影响与错峰口径

监控主机上真正干活的是采集组件（vmagent、snmp_exporter、Telegraf/Categraf、topology），Agent 是管家，**管家的开销不许让干活的让路**。三类大动作的纪律：

1. **装包/换二进制（部署与升级）**：解包与校验吃 CPU/IO 峰值；同一主机**同一时刻只许一个大动作在跑**（部署、升级、下发、回滚全算，串行排队）；新装采集组件首启必须错开整点与各采集周期的对齐时刻起跑（stagger 随机延迟 0–30s，同机多组件不许同秒首轮），防一屋子采集器同时开工把对端设备打个齐射。
2. **重启/重载组件（配置生效）**：该组件所辖设备在重启窗口内断采一轮上下，属预期内断档，图面按缺失口径显形、不许补零不许连线（V4/V5 红线口径）；沿滚动口径多实例逐个滚、H3 过了才滚下一个；**同一台设备不许在同一时间窗被两个变更同时影响**（如 exporter 重启与 vmagent 抓取配置变更不许同单并发，串行做、各自验活），否则断数了分不清是谁的锅，定位分岔证据当场作废。
3. **试加载校验（下发前）**：临时 exporter 进程解析大 snmp.yml 的 CPU/内存峰值是执行峰值大头（开销约等于一个 exporter 实例的启动解析，随 module 数增长；试加载峰值随 snmp.yml 规模的实测曲线待核，靶机按 MVP 五件的真实配置规模实测回填）；试加载只许解析与加载校验，**不许真抓取任何设备**（校验进程不带真实抓取目标，或目标只指向本机 dummy）——校验若顺手真采一轮，等于无账多打一轮设备，且与在岗 exporter 双采同一批设备，样本翻倍进 VM，数据级对账当场被污染。此条同时进 11.13 红线。

**错峰总则**：重活（装包、试加载、批量哈希）避开采集整周期对齐点前后 5s 的窗口排队执行；Agent 的维护类自检（全量文件哈希巡检）放在 300s 漂移轮询的同一低频节奏上，不许另设高频全盘扫描。主机 ≤5 台、组件是台级粒度，这个排队成本可忽略，没有借口并发抢跑。Agent 资源自报字段口径归上报协议落字段（11.5），本节只定「必须自报 + 阈值告警」的要求（阈值见 11.3 执行峰值行）。

#### 11.11.3 Agent 自身故障对采集数据面的隔离要求

一句总纲：**Agent 与采集组件之间只许有「管理关系」，不许有「数据依赖」和「资源共生」**——它管它们，但它们活下去不靠它，它出事也烧不到它们。约束的配置权在平台部署模板，Agent 自己无权改（见 11.13 红线）。

| Agent 故障形态 | 对采集数据面的隔离要求 |
|---|---|
| 死循环/跑飞（CPU 打满） | cgroup CPUQuota 先行封顶（11.3），采集组件的 CPU 份额结构上不受影响；注意心跳还活着不等于没跑飞——Agent 上报须带自身资源用量，平台对自报值设阈值告警 |
| 内存泄漏（常驻持续涨） | MemoryMax 硬顶，超限 Agent 被 OOM 杀死、systemd 自动拉起，拉起后先报全量快照再续；**不许 Agent 与采集组件共用内存池/共享内存段** |
| 磁盘写满（日志/状态失控） | Agent 落盘独立目录配额（11.3），写满只满自己；且 Agent 执行任何写文件动作前必须查剩余空间，**可用空间低于受管组件工作所需下限（建议值 <500MB，靶机按主机规格回填）时拒绝执行并上报** |
| 进程死亡/反复崩溃 | 数据面零依赖：样本路径是采集组件 → vmagent → VM，**从设计上不许经过 Agent**；Agent 死透，采集照走、平台探活单通道兜底（7.2）。崩溃重启次数设熔断（建议值：10 分钟内 ≥5 次停拉起、挂起叫人，靶机回填），防崩溃-拉起风暴把主机搅乱 |
| 执行到一半死掉（订单悬空） | 本地事务每一步落盘留痕，复活后第一件事是对账自检（11.7 断点续行口径）：一致则续、矛盾则整单标「状态未知」上报平台裁决，**不许自行猜测补步或回滚** |

Agent 故障对同机采集数据面必须隔离是验收硬条目：**Agent 全灭时采集链（exporter→vmagent→VM）照常工作**；自检发现自身失控时主动退出并留痕，**宁可失联显未知，不许拖死同机采集组件**。

### 11.12 首装与自升级

- **首装（SSH bootstrap）**：平台经 SSH 推送安装：校验目标机环境 → 传二进制（锁定版本 + SHA-256 校验和，平台留安装回执进部署记录）→ 落 systemd 单元（带 11.3 的资源封顶参数）→ 注册（一次性注册码换令牌，见 11.5）→ 首轮自检（能连平台、能跑完一轮本地检查）通过才标「已纳管」。**首装失败不阻塞该主机用 SSH 通道正常部署**（降级显式写进订单结果），修好再补装。
- **自升级（双槽，阶段二起随 WP-10 落地；阶段一升级走 SSH 推送与普通组件同路）**：Agent 把自己当作平台自有组件管理（组件库登记 origin=`platform` 的平台自有条目，随阶段二登记）。槽位布局：`/opt/platform-agent/releases/<version>/agent`（不可变槽）+ `current` 软链指向当前槽；systemd unit 的 ExecStart 指向 `current/agent`；状态事实源是软链本身。升级六步（任一步失败停在该步且旧版继续运行）：①新版二进制送达 `releases/<newver>/` 暂存路径（阶段二走升级订单 + pull 同管线）；②`upgrader` 子命令验包：sha256 与平台签名双验（签名覆盖版本与哈希）；③新版以 `--selfcheck` 模式试运行（只读自检：配置可读、状态目录可写、平台可达、协议版本在兼容矩阵内——不写任何状态），不过不许切槽；④原子切软链 → systemd restart；⑤**确认窗**：新版启动后须在 120s（建议值）内完成首报并收到平台 ack，`upgrade.json` 记 pending_confirm；⑥确认窗内未达标（起不来、报不上、自检失败）→ 看门狗钩子（unit 的 ExecStartPre 检查或独立 on-failure 钩子）切回旧槽软链并重启，旧版首报时带 `upgrade_rolled_back` 事件与失败原因。防变砖：切槽前校验旧槽二进制仍在且可执行；同时只许一个 pending 升级；升级期间执行面关闭（不接新单，执行中订单先跑完或按断连语义挂起——升级与执行不许并发）；与被管组件升级互斥（同一令牌）；连续失败 2 次停升告警等人。双槽磁盘成本 = 两份二进制 ≈ ≤30MB，已计入 11.3 磁盘账。

### 11.13 Agent 红线清单（禁令节，逐条进 DESIGN，违反即打回）

以下每条都是「永远不许」，不设例外口；确需例外的，走变更流程改本清单，不许执行者临场开口子。验收时逐条可验，其中第 2、5、8、12 条须配负面测试用例。

1. **不许改受管文件清单之外的任何文件。** Agent 能写的只有订单内列明的受管文件（含其临时文件与回滚槽）；采集组件的其他文件、系统文件、别人的配置，一律只读。手伸出清单外一步，即视为越权执行。
2. **不许自签 verified。** Agent 只许报本地事实与 component_ack；抓取级、数据级终判与 verified 状态只许平台侧写（11.11.1）。本地回执里出现「部署成功」字样而平台终判未过的，算虚报。
3. **不许动设备侧任何东西。** Agent 的作用域是监控主机本机；网络设备、存储、UPS 等被监控设备上的任何配置、任何 SNMP 写操作、任何会话登录，都不归 Agent——设备侧开通与变更走平台既定的设备配置流程，与 Agent 通道物理隔离。Agent 的手只要伸过主机这条界，事故等级就变了。
4. **不许持有超出订单所需的凭据，不许凭据落日志、落回执、落本地状态库。** 凭据用时解密、用完清内存；Agent 本地只许存平台令牌（0600，见 11.10）。
5. **不许无令动作。** 一切写操作必须有平台订单（含订单号、版本、目标文件哈希、预授权范围）；没有有效订单，Agent 只许只读巡检与上报。本地人工登录主机后直接命令 Agent 改配置的旁门，不许留。
6. **不许超授权回滚，不许双败续试。** 自动回滚仅限订单预授权的那一次（且必须走同一套本地事务与三步终判）；双败立即停手挂起，不许自行再换版本、不许在新旧两版之间横跳。
7. **不许对悬空订单自行裁决。** 执行中断后状态对不齐的订单，只许标「状态未知」上报平台；不许自行补完、不许自行回滚、不许删本地订单日志掩盖痕迹。
8. **不许试加载时真抓取。** 校验进程不许对任何真实设备发起 SNMP 请求（11.11.2 第 3 条）；校验流量与生产采集流量必须结构上分开，不许共用目标清单。
9. **不许双采与代采。** Agent 不许以任何名义代替采集组件向设备发采集请求，不许缓存、转发、加工样本数据——数据面路径里没有 Agent 的位置（采集组件 → vmagent → VM）。数据面里混进一个加工环节，全平台的数就都没账可对了。
10. **不许伪造、删改回执与审计。** 哈希回执必须对应文件落盘后的真实哈希；本地订单日志只许追加不许改写；上报时刻用平台接收时间定权威（双时间戳口径），Agent 不许回填、补报过期状态点冒充实时（沿断连补报纪律）。
11. **不许改自身约束。** Agent 的 cgroup 资源上限、受管文件清单、漂移巡检范围由平台模板下发，Agent 无权修改；自升级只许装平台签名且版本号在订单/升级单内的包，不许从其他任何来源更新自己。
12. **不许屏蔽漂移。** 检出的文件漂移只许上报与等待人工裁决（收编或重下发回滚，二选一归人）；不许 Agent 自动把漂移文件覆盖回平台版本，也不许把漂移内容自动收编为平台事实——两个方向的自动动作都等于替人做主，其中覆盖方向还会销毁手改现场的证据。
13. **不许跨主机横向动作。** Agent 只管本机；不许接受非所属平台实例的指令，不许与其他主机的 Agent 互发指令组网——多主机协同只走平台编排，Agent 之间无横向通道。
14. **不许在验活观察窗内并发第二个变更。** 同一组件（及其所辖设备范围）处于 verifying 期间，新订单对它只许排队；不许两个未终判的变更叠在同一批设备上（证据污染，见 11.11.2）。
15. **不许降低校验强度赶进度。** 试加载、哈希比对、五项 P0 校验、抽验，任何一步不许因「订单超时」「用户催促」跳过或抽样打折；校验环境坏了就停单报错，不许「先下发再说」。
16. **不许动 VM 与历史数据。** Agent 无权写 VM、无权删改任何已入库样本与平台侧记录；它的写权限止于本机受管文件与自身状态区。

**补充红线（部署侧口径并入，与上 16 条同等效力）**：

17. **不许监听任何业务入站端口；不许接受任何未经平台签名的内容作为指令。** Agent 被扫到也无门可入（平台零入站口径）。
18. **不许无限重试。** 自升级连续失败 2 次停升告警；订单执行失败按状态机出口停，不许私自重跑整单。
19. **不许超资源硬顶硬撑。** 磁盘逼近 200MB 硬顶先丢状态缓冲保事件，仍超顶则停收新单并告警；进程异常吃资源由看门狗与 systemd 硬顶处置，自检发现自身失控时主动退出并留痕——宁可失联显未知，不许拖死同机采集组件（11.11.3）。
20. **不许贬损兜底通道。** 不许以「SSH 不可靠」为由在代码注释、日志、文档中贬损兜底通道——SSH 是永久兜底，Agent 全灭时全靠它（立论口径见 11.1）。

---

## 十二、工作包划分与依赖顺序

切分原则：每个工作包是一个可独立验收的增量——有明确目标、范围（含不做清单）、前置依赖与验收标准；前置没完成，后置不许开工；每包完成必须留 git 快照与进度记录（见 13.3）。交付节奏按滚动队列连续推进：上一包验收通过，下一包任务书随即生成下发，不留空窗、不许中断。MVP 完成线在 WP-07，是全盘的关键路径终点。

### WP-01 地基与设计（N1）

- 目标：新平台的设计定版与可运行地基，为后续所有包提供数据模型与接口契约。
- 范围：① 种子脚本扫描源仓库 `config/` 实物生成组件/关系清单（components.yaml，含版本/端口/依赖字段；对账口径：扫出 15 件全入册、grafana/loki 带 optional 标记，Tempo/Pyroscope 只在设计中以 platform_extension 扩展条目登记、不进种子清单；组件注册表全量口径见第十章）；② DDL 级 DESIGN.md：全量表结构（第三章 46 张表〔2026-10-31 副线A 对齐 DESIGN 定版数，见文末修订留痕〕，含 exec_tokens 预留结构、日志月分库口径、Agent 与配置直改的预留表与字段组、维护窗口字段、Trap 留口字段、对账/模板/凭据有效期/站点等预留字段），双状态机（配置版本、部署订单，含 partial_failed 终态），SSE 事件协议，边—指标来源表（7.3），配置生效矩阵框架与 MVP 五件首批条目（未核实一律标「待核实、按重启处理」，见 8.5），容量模型框架（仅框架 + 基线数），三组只读 API 契约表（4.1），graph_nodes kind 枚举（agent 取值只预留不启用），通用取数口与日志取数口契约（4.2），路径查询契约骨架（4.2 第 12 条 + 7.6），DrillContext 契约（4.3），两层规则定版段（1.4），《老平台功能对账清单》章节（逐项点名 A/C 组并标注落点），主密钥托管口径（待定标注，默认值见 1.6），原生功能条目组（日志/剖析/路径的功能条目），能力边界声明节（见 13.5），Agent 章节设计落点（第十一章全量：分期与准入、11.3 轻量指标表、监控面协议、执行面协议与订单包/回执字段表、manifest 结构表、Agent 状态目录表、令牌仲裁、红线清单）；③ 后端地基全新代码：建表迁移可执行、种子入库、components/graph/hosts 三个只读 API 真实现，其余接口一律占位返回 501 并落占位清单；④ 链路图单页新 UI：接真 API 渲染节点与边，演示数据在界面与代码中显式打标，节点状态全显「未知」；⑤ git 首次快照。
- 不做：其余任何页面、真实部署与下发、默认采集集内容、Agent 本体、配置编辑器。
- 依赖：无（起点包）。
- 验收标准要点：组件清单与源仓库实物逐项对得上（15 全入册口径，grafana 缺失或出现任何「排除」表述即打回）；DESIGN 达 DDL 级且全部待定项显式标注、无把默认值写成已定事实；后端可构建可启动、迁移与种子有据可查、三 API 可用且占位清单齐全；链路图可构建可打开、数据来自 API、演示打标、状态默认未知不涂绿；快照在盘、进度记录完整。

### WP-02 平台底座（N2）

- 目标：账号、权限、审计、主机纳管落地，平台从「地基」变「可登录可管理」的系统。
- 范围：B1 登录与账号体系、B2 角色权限（API 层拦截）、B18 首启向导（设主密钥 + 建管理员两步强制）、B3 统一审计底座接入（埋点随功能逐步接入）、B5 主机资产纳管实现、组件库页与部署向导页接真 API（向导只到计划生成，执行在 WP-04）、可选组件（含扩展条目）的部署模板与字段级定版。
- 不做：部署执行、设备域页面、配置编辑。
- 依赖：WP-01（表结构与契约）。
- 验收标准要点：无账号访问写接口被拒、只读账号写接口 403 有实测证据；空库首启强制两步走完才进首页；未纳管主机无法被部署计划引用；审计事件可按人/对象/时间查到。

### WP-03 设备域与采集（N3）

- 目标：SNMP 主链的设备侧全部落地——设备进得来、凭据管得住、采集配得出、数采得到。
- 范围：设备管理页（A10/A11 按新模型重写，含 CSV 批量导入导出）、B10 凭据档案与巡检、B9 纳管验收向导七步（6.1.5）、默认采集集与采集开销账（6.3.4/6.3.5，大表黑名单、逐型号 v3 参数登记口径）、B13 设备级 OID 实测（单点先行）、B12 端口级视图、D1 批量动作（在 B13 之后）、A1/A2/A4/A6 的 MIB 包管理与 OID 树与推荐在新 UI 落地、采集归属唯一性校验（同一设备同一 OID 集只许一个采集实例负责，防双采双写）、生成配置在监控主机落盘权限口径（含凭据的生成文件一律 0600）。
- 不做：部署执行（采集配置的下发通道在 WP-04，本包只到生成与实测）、Trap 相关任何实现。
- 依赖：WP-02（主机与凭据档案）。
- 验收标准要点：七步缺步设备只进未完成清单且每步有原始证据；改凭据档案一处全网生效；单台设备点选 OID 当场出值或明确失败分类且留痕；端口表状态/速率/错包可见且时间为真实时间；批量动作排在单点实测验收之后才开工。

### WP-04 部署与下发闭环（N4 主包）

- 目标：平台能把组件真部署到监控主机、把配置真下发生效，并全程可视可回滚——平台从「看板」变「执行者」。
- 范围：部署引擎（异步执行、五阶段标记、计划哈希幂等、并发上限、订单—步骤状态机、SSE 进度推送；失败策略定版：单台停、余机续、整单记 partial_failed，不自动回滚已成功主机，失败台修因后从检查点续装同订单，见第十章）、SSH 执行通道（HostChannel 抽象、专用部署账户 + sudo 白名单、host key 指纹比对、主密钥只驻内存）、配置同通道下发（生成/版本 diff 以 module 为粒度、下发与回滚以整文件为粒度）、配置生效矩阵逐组件关闭（未关闭的组件其下发功能锁定）、B6 组件升级/卸载、B4 统一任务中心、B11 采集质量中心（与四源健康合成同批验收）、B17 站内事件中心、B7 通知通道（邮件 + Webhook）、凭据与 SSH 安全评审在本包开工前关闭（既定门禁）。
- 不做：Agent 执行化（通道只走 SSH）、配置在线编辑（WP-06）、机器人渠道。
- 依赖：WP-02（主机纳管）、WP-03（采集配置生成）。
- 验收标准要点：五类任务在任务中心同列表可见且取消真停；部署失败单台不拖垮整单、续装走同订单检查点；下发后按 8.2 三步终判验活、判败自动回滚一次有实证；静默超 2 周期设备自动上榜；拔掉 Alertmanager 平台自告警邮件仍达。

### WP-05 主机 Agent 监控线（阶段一）

- 目标：监控主机上装上平台 Agent，组件状态从「平台远程猜」变「本地实报」，喂入健康合成。
- 范围：第十一章阶段一全量——Agent 本体（Go 单二进制、纯标准库零依赖；轻量硬指标以 11.3 统一表为准：体积目标 ≤12MB/硬顶 15MB、空闲 RSS 目标 ≤30MB/硬顶 50MB、工作目录总量硬顶 200MB 含子配额、零重型依赖、无数据库；超限自限看门狗 guard 包）、本体工程形态（11.4 六包结构中监控面部分：probe/reporter/guard；状态存储文件形态：spool/manifest 缓存/基线哈希表；manifest 与权限模型代码层落地）、监控面协议四端点（11.5：register/heartbeat/reports/events）、平台收报后端（注册走一次性注册码换 token、平台只存 token 哈希、Agent 侧凭据 0600 落盘；接收心跳/快照/增量三类上报、原始观测落库、失联判定）、合成接入（源二双通道合成表落码、两路观测分开存、冲突标记，见 7.2）、呈现（主机容器徽标三态、主机档案页 Agent 状态、版本漂移徽标：observed 与 expected 不符只显形不自动纠正）、Agent 首装走 SSH 推送（阶段一不做自升级，升级与普通组件同路）、协议次版本协商落库（11.6，主版本 N-1 兼容只留预留标注不实现）。
- 不做：Agent 执行任何部署/下发（协议只预留 capability 与只读指令位、订单包/manifest 执行字段只进 DESIGN 不进代码）、Agent 上图成节点、双槽自升级（随 WP-10）。
- 依赖：WP-04（部署通道装它、健康合成在它同批）。
- 验收标准要点：心跳/上报/合成接入实测通过；拔 Agent 降级演练过堂——拔掉后图上该绿还绿、该红还红，只降探活证据等级；Agent 说活但数据面没数按数据面判红、Agent 失联但数据面正常组件不判红，两格各有实测；Agent 资源占用按 11.3 表逐项实测（原始输出存档）并回填容量账（经验值不许直接入账）；Agent 全灭时同机采集链照常工作的隔离实测（11.11.3）。

### WP-06 配置直改与漂移对账（N4b）

- 目标：已部署组件的配置能在平台内直接改、改得动、验得实、漂移看得见（D2 全量主链）。
- 范围：配置编辑后端（draft 编辑、校验链五项 P0 校验 + 抽验编排 + 高危四类门禁、三闸 + 闸四、verifying 状态迁移、哈希级漂移对账，见 9.3 与第八章）、配置编辑前端（CodeMirror 文本编辑页、校验标红、diff 双栏、漂移红条、版本列表与「含人工改动」常驻徽标）、8.2 生效验证在编辑链路落码。
- 不做：收编全链（后置至 WP-10 同批或二期）、字段表单化编辑器。
- 依赖：WP-04（下发与验活骨架）、WP-05（哈希清单供漂移比对；无 Agent 的主机走平台侧拉取比对降级）。
- 验收标准要点：改一份 snmp.yml 走通编辑→校验→diff→下发→三步验活全链且留痕；未核 OID 拦截有实测（拦死、无强制下发入口）；删 OID 的影响清单在下发前显形；主机上手改一份受管配置，平台在下一轮哈希比对标出漂移且不自动覆盖；在人工版本上重新生成，差异提示与闸四确认实际拦住一次未确认下发。

### WP-07 平台备份与 MVP 验收（N5，关键路径终点）

- 目标：一期 MVP 完成线——核心五件真部署真下发全链走通，且平台自身数据有演练过的备份兜底。
- 范围：先行段：B8 平台备份最小闭环 + 首次恢复演练（隔离环境恢复后五项自动核对全过、演练记录进审计，见 10.6；主密钥托管待定项在本段开始前关闭）。主体段：五件核心组件（VictoriaMetrics、vmagent、snmp_exporter、vmalert、Alertmanager）真部署到一台真监控主机 + 配置真下发，分两段验收；B25 凭据生命周期基础版（到期提醒 + 吊销）同包交付；验收靶机：**待定（默认值：先用 Ubuntu 本机兼任 net-snmp 靶机；有真设备优先，用户给出独立靶机则切换并留痕）**，全链须走通「在平台勾 OID → 生成配置 → 下发 → 采到数 → 链路图上有数」并附 snmpwalk 原始输出留底；待核指标（exporter/vmalert 的自暴露指标名）本包抓 /metrics 原文对齐后回填设计。
- 不做：五件之外的组件真部署验收（随各自批次）、设备配置备份（WP-09）。
- 依赖：WP-04、WP-05、WP-06 全部通过（备份段可与 WP-06 并行准备，演练须在 MVP 主体验收开始前完成）。
- 验收标准要点：两段验收逐段签字式留痕；全链五步各有原始证据（勾选集、生成配置、下发回执、VM 查询结果、图上截图只作附件、证据以数据为准）；恢复演练五项核对全过；靶机 snmpwalk 留底在盘。

### WP-08 一期收口增项（原生可视化 L2 + 原生日志功能）

- 目标：平台功能层的看图与日志两项原生能力补齐到定版形态。
- 范围：① L2 预置盘 5 张（平台总览、组件运行、设备总览、端口流量、采集质量），数据走后端代理取数口 + 查询护栏（单查返回点数上限约 11000、单用户并发 ≤4 / 全局 ≤16、单查超时 30s 熔断降级、超 500 序列强制聚合；前端永不直传 MetricsQL 原文）；绘图硬规矩 V1–V12 全量执行（清单见 5.3）。② 原生日志功能全链（规格见 9.1）：syslog-ng 接入并结构化落盘 → 平台摄入器（带偏移续读、每设备速率闸、丢弃按设备计数落库并在检索结果显形）→ 自有存储（SQLite 按月分库、整月数据全超 90 天才许删库、原始报文全文落库且解析字段只作索引、解析失败标「未解析」不丢弃、双时间戳且检索排序以平台接收时间为准）→ 原生检索页（设备/组 + 时间窗 + 关键字 AND + severity + 来源维度，倒序列表 + 原文高亮；未接入/未转发设备在页面显形——含「已配置但零到达」一态）；日志只作根因取证，不进健康判定、不上图；promtail 写入目标悬空（10.1.4）在本包随原生日志设计落地同批二选一关闭。
- 不做：日志告警、日志聚合图/报表、LogQL 式自由查询语言、日志编辑删除。
- 依赖：WP-07（在已验收的数据链上做消费面）。
- 验收标准要点：预置盘逐张按 V1–V12 清单验收签字；日志四条证据线逐条过：≥90 天在线可查、原文全文可查、接收时间排序正确、未转发设备显形；摄入器故障与限速丢弃均有显形证据；日志 P0 四条（9.1）清零，未清零不许在功能对账打勾。

### WP-09 一期收口缓冲（N6 前段）

- 目标：收口 Should 项与前面各包的打回返工，冻结一期范围。
- 范围：B26 设备配置备份主链（手动拉取上限：双份对账、完整性校验、版本留存、去噪 diff、漂移事件，见 10.7）、B7 机器人渠道适配、B16 自检页最小版与 B19 计划任务最小版收尾、B25 后续项；Tempo/Pyroscope 可选组件的部署冒烟（各验一条：真部署成功 + 数据经其自身 API 可查）；N1–N5 验收遗留 P1 的清零。
- 不做：新增 Must（本包起冻结）、B43 恢复下发、Trap 实现。
- 依赖：WP-07。
- 验收标准要点：拉一份核心交换机配置，双份不一致被标出、半截配置不标成功、diff 默认去噪；机器人渠道逐个测试发送留痕；遗留 P1 清单归零或逐条转二期立项。

### WP-10 Agent 执行化（阶段二，WP-05 之后固定队列项）

- 目标：Agent 兼任部署执行与配置落地主通道（第十一章阶段二形态），SSH 退为首装与兜底。
- 范围：平台指令面（订单封包与 Ed25519 签名、执行令牌签发/吊销、pull/receipts/logs 三端点、回执落库与订单状态投影、ledger 对账服务——摘要比对 + 11.9 对账情形处置、过期单作废）；Agent 执行引擎（executor 包：拉单循环、验签/令牌/manifest/过期四验、11.7 订单状态机、journal 落步与重启恢复、断连续执、回执与日志分片发送）；filetx 包 + manifest 校验与路径规范化 + 服务动作白名单执行 + 凭据与公钥管理；五步本地事务与失败矩阵落码（11.7）；令牌仲裁与人工接管落码（11.8）；断连语义与恢复对账五步落码（11.9）；双槽自升级（11.12）；D2 收编全链（可随本包）；安全面全量（11.10，含凭据类订单双人复核标记）。
- 不做：改动上层订单/状态机/任务中心语义（切换只换 HostChannel 实现）；协议主版本 N-1 兼容（降为预留，见 11.6）。
- 依赖：WP-05 验收通过 + 11.2 准入四条全过且准入核查清单八项逐项关闭（准入不过，本包不许开工，只顺延并在 PROGRESS.md 记录阻塞，不许跳过准入直接写执行代码）。
- 验收标准要点：11.2 准入核查清单八项演练逐项复验留档（失败注入三件套、令牌三场、断连四场景、签名重放四样本、双写演练、断连对账三情形）；同主机双通道并发下发被令牌仲裁拦住一次实证；拔 Agent 时 SSH 兜底通道接管一单成功；Agent 轻量指标按 11.3 表复测全过（执行峰值行在此包首次实测）。

### WP-11 二期（立项清单，本文件只登记不排细则）

- 根因定位实现（二期第一项）：证据面五类（图关系、部署/下发审计、配置版本、采集质量、设备日志）汇成嫌疑清单，每条带可执行验证动作与证据链；置信只许三档（已证实/强嫌疑/仅时间相关），禁百分比、禁「自动根因分析/智能诊断」命名，输出零定论句式；验收取三场景（停采集器、下发错误 OID 配置、改错设备凭据）各跑两遍，第一位命中 + 证据链齐全才算过；不可定位场景（业务面坏但管理面正常、光功率劣化）必须显式输出「超出 SNMP 证据范围」，不许用「未发现异常」搪塞。证据引用结构见 3.13 的 evidence_refs；日志类证据点亮以 9.1 的 P0 清零为前提。
- 路径追踪实现：随根因同批；设备级路径（A 级） + 端口级/MAC 追踪补采集（B 级，FDB 只许按需点查、禁进轮询集，口径见 7.6）；呈现只许标「拓扑连通路径」，断链如实标断、不许拼假通路。
- 按需剖析实现：pprof 抓取 + speedscope 渲染 + 两次采样对比（规格见 9.2），约半包体量，随根因之后。
- 其余二期项：B14/B15/B20–B24/B27–B30/B32 等 Should 的实现部分、B35–B41 Could、Trap 二期评估（B42）、恢复下发二期评估（B43）。

### 依赖顺序总览（关键路径）

WP-01 → WP-02 → WP-03 → WP-04 →（WP-05、WP-06）→ WP-07（MVP）→ WP-08 → WP-09；WP-10 在 WP-05 验收通过且准入全过后紧接执行（固定队列项，可与 WP-08/WP-09 并行推进但不许挤占其验收资源）；WP-11 全部在 WP-07 之后。关键路径是 WP-01→02→03→04→06→07：配置生成（WP-03）与下发验活（WP-04/06）是 MVP 的前置，任何包不许跳过前置直接做后置的界面空壳。

---

## 十三、全局纪律与验收总则

### 13.1 工作区与资源纪律

- 工作区固定：源仓库只读副本放 `src/`（只读参照，老代码不许拷进新工程目录），新项目放 `projects/mibui-fusion/` 从空目录起步，日志放 `logs/`；工作区总量不设死限（用户 2026-10-28 放宽），以不塞满系统盘为准，用量异常增长先清点上报、不许自行删减源副本或历史快照。
- 禁止拉取或构建任何 Docker 镜像（组件镜像的获取与分发是部署环节的事，不在开发工作区做）；禁止改动工作区之外的系统配置与无关项目目录；禁止 push 到任何远程仓库——成果先在本地，等用户验收。

### 13.2 凭据与安全纪律

- 凭据（SNMP community/auth、SSH、设备与平台账号）一律密文存储、命名档案管理；主密钥只驻内存、不落盘明文；凭据解密使用必进审计。
- 配置文件含凭据者在监控主机落盘权限 0600；平台生成的配置、导出的方案模板、备份包一律不含凭据明文。
- 部署用专用账户 + sudo 白名单；SSH 连接必须做 host key 指纹比对，指纹不符即停。
- Agent 凭据：注册码一次性、token 平台只存哈希、Agent 侧 0600；Agent 对外只走主动出站 HTTPS，平台不对 Agent 开入站执行口（阶段一）；阶段二的指令面安全口径见 11.10。
- 本项目不涉及任何内容加密的破解（无此需求、无此功能）；平台自身的凭据加密保护按上述口径执行，是硬要求不是可选项。

### 13.3 产出与快照纪律

- **每个工作包完成必须留 git 快照**（init/提交或等价快照目录）并在进度记录（PROGRESS.md）追加：本包完成项、验收自查结果、遗留问题、下一包前置是否齐备。没有快照与记录的包视为未完成。
- 三件套纪律：DESIGN.md 定设计、TASK.md 定当期任务（目标/不做清单/验收条件三样缺一不开工）、PROGRESS.md 记进度真相；三者冲突以最新落盘且经评审的为准（与本文件冲突时以本文件为准，见第〇节第 7 条）；口头共识不落盘不生效。
- 每包开工前先读上一包的 PROGRESS.md 与快照状态，上下文断了靠文档接力、不靠猜。

### 13.4 质量线（每包验收通用）

- 后端 `go build` 必须实际执行通过；前端必须可构建；迁移可执行、种子可入库，均要有可复查的证据（命令输出、库内行数、接口返回），不许只报「完成了」。
- 未实现的接口一律返回 501 并登记在占位清单（含路径、所属工作包）；不许用假数据冒充真实现：演示/示例数据必须在界面与代码中显式打标。
- 状态未知就显「未知」：健康、探活、采集状态拿不到一律显未知/置灰，不许涂绿、不许拿 0 冒充缺失、不许把单边信息画成已确认关系。
- 待定项全程显式标注（「待定（默认值 X）」格式），默认值不许在任何文档、界面或验收结论里写成已定事实；待核实的指标名、生效信号等，未经原文/实测核实不许写死进判定链。
- 汇报口径：只报状态——做了什么、验到什么证据、还剩什么、卡在哪；不报工作量账、不把计划写成完成时态。

### 13.5 能力边界（明示做不到，共 8 条，写入产品口径不许吹）

1. 流量的实际转发路径不可得（SNMP 域无转发面数据），平台只能给拓扑连通路径。
2. 历史路径回放不可得（无历史拓扑快照回放口径之外的数据）。
3. 请求级/秒级 trace 语义不可得；应用 span 不保留（见 1.4）。
4. 跨未纳管透传设备的连续路径不可得，路径到未纳管处如实断开。
5. 火焰图剖析对 SNMP 设备零用途（无数据源），只服务平台与主机应用进程。
6. 指标存储与 Mimir 有两项不兼容：规则引擎（ruler）无对应物（由 vmalert 承担）、多租户模型不同，不许按 Mimir 的预期套用；且查询语义有真差异，从别处搬来的查询与阈值必须在 VM 上逐条复验。
7. 设备业务面损坏但管理面正常时，SNMP 无证据——根因定位只能输出「超出 SNMP 证据范围」。
8. 光功率（DOM）劣化在一期未点亮的厂商上不可判，不许拿错包曲线反推光功率结论。

### 13.6 红线汇总（违反任一即打回）

不砍组件、不漏老功能、不搬老代码、不许可选组件冒充平台功能、不许假数据冒充真实状态、不许未知涂绿、不许未核实口径写成已定、不许绕过校验链与灰度强行下发、不许一期实现 Trap 判定与配置恢复下发、不许 push、不许拉/建镜像、不许动工作区外目录。

### 13.7 执行者自检清单（每包收尾照此自验）

1. 建表：3.6–3.13 各表全部有迁移文件，`go build ./...` 过、迁移可重复执行不报错。
2. 契约：4.1 八条只读 API 可用且出参含数据时间；取数四口护栏生效（超限请求被拒并返统一错误结构）；未点亮接口全部 501 且在 placeholder_apis 有行。
3. 前端：`npm run build` 过；链路图打开数据来自 API、演示打标在、状态默认未知；改时间窗互跳不丢窗；状态刷新节点不跳位。
4. 功能：日志四条验收线逐条可验（双时间戳列在表里、raw 为原文段、月库删除判据写在清理任务里、丢弃数在检索结果显形）；配置编辑三闸逐闸可复现拦截；Agent 端点 curl 可复现一报、断 Agent 后平台状态降级不失明。
5. 部署面：注册表 18 条与种子脚本产出逐项对得上（名称、origin、tier 无自创值），Categraf 无组件记录、只有生成目标说明；任一正式部署清单中无 `latest`、无未锁 digest 的镜像（`digest_pending` 必须在部署前被拦截）；部署状态机终态含 `partial_failed`，单台失败不回滚他台，失败单可从检查点续装同单；配置下发全程（五项校验链、三道硬闸 + 闸四、三步终判、判败自动回滚一次 + 双败挂起）任一缺失即打回；生效矩阵中未核实条目一律 `pending_verify` 按重启且下发锁定；SSH 指纹不符必停必告警、无一键信任入口，凭据不出现在任一日志、回执、脚本与配置包明文中；平台备份最小闭环三件（能备、有恢复入口、有一次演练记录）缺一打回；设备配置备份无任何恢复下发实现（一期越界项）。
6. Agent 面：阶段一构建产物中 Agent 无任何执行类指令处理代码路径；11.3 轻量指标逐项可测且原始输出存档；11.13 红线清单在 DESIGN 与代码评审清单中可逐条指认（第 2、5、8、12 条有负面测试用例）；阶段二各项以 11.2 准入核查清单的演练产出为准。

——老方（MASTER-SPEC 总合并）·全文完

---
修订留痕（2026-10-29 00:20，Hana 按老方首批验收裁决 accept-20261029-pm 执行）：第 3.13 表计数小结与第十二章 WP-01 范围两处「32 张表」更正为「40 张表」——逐节枚举实数 3.6–3.13 为 5+4+5+4+4+9+6+3=40，「32」系早期表数未随增补同步的编辑笔误；表集本身未变，不构成范围变更、不新增 Must。后续工作包表计数一律以 40 为据。

修订留痕（2026-10-31，副线A 文档对账线执行，依据见 内部台账）：①第 3.13 表计数小结与第十二章 WP-01 范围两处「40 张表」对齐为「46 张表」——表数以 DESIGN 为权威：DESIGN §3.9 记 41 张（3.1 五 + 3.2 五〔含复审新增 v3_verifications〕 + 3.3 五 + 3.4 四 + 3.5 四 + 3.6 九 + 3.7 六〔月分库 2 逻辑表 + 主库登记 4〕 + 3.8 三），DESIGN §014.4 变更 014 新增五张台账表（ip_addresses/racks/template_variables/device_config_templates/device_config_versions）后定版 46；SPEC 40 系未随上述两次增补同步。表集本身未变，不构成范围变更、不新增 Must，后续工作包表计数一律以 46 为据（0005 迁移将 DESIGN §3.3 末草案 mib_firmware_baselines 转正式、按 DESIGN §3.9「启用时以编号迁移另加」同口径实为 47 张，DESIGN 计数行未随 0005 更新——差异登记 内部台账 待 PM/用户裁决，本小结暂按 DESIGN 现行定版 46 记）。②第 3.12 log_entries DDL 行与 9.1 P0-1 的 `ts_device` 对齐 DESIGN 复审批注更名 `ts_dev`（DESIGN 侧已零残留，SPEC 侧系漏改）。③第 6.3.1 双模段补 Telegraf pull 输出端点缺省 :9273 注记（与 10.1 注册表行、DESIGN §9/§16 及生成引擎注记同口径）。本笔修订使 SPEC.md sha256 相对任务书登记值 20da3b20…37f5 漂移，用户侧 MASTER-SPEC 需同步后再作开工对账门禁。
