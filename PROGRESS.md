# PROGRESS — mibui-fusion 施工进度真相

> 口径：本文件只记状态真相——做了什么、验到什么证据、还剩什么、卡在哪。
> 工作包：WP-01 地基与设计（范围以 TASK.md / SPEC.md 第十二章 WP-01 为准）。

## WP-01 进度

### 2026-10-28 开工

- 已通读 SPEC.md 全文（1497 行）与 TASK.md 全文；确认两个源参照在位：
  - `/root/zcode-run/src/snmp-mib-ui`（老平台，功能对账参照，无 .git 属正常）
  - `/root/zcode-run/src/Monitoring-deployment`（组件实物来源，`config/` 下 15 个组件配置目录已清点）
- 环境事实：
  - Go 1.22.2 / Node 22.23.0 / npm 10.9.8；无 sqlite3 CLI（后端用纯 Go 驱动 modernc.org/sqlite，与老平台同款，无需 cgo）。
  - 网络事实：proxy.golang.org、github.com、sum.golang.org 均不可达；**registry.npmjs.org 与 goproxy.cn 可达** → Go 依赖走 `GOPROXY=https://goproxy.cn,direct`。
  - 源仓库 compose（docker-compose.yaml）镜像 tag 全部为浮动 `latest`，无任何可锁定 digest → 组件版本一律按 SPEC 10.1.0 登记 `digest_pending`，禁止写 latest。
- 疑点登记（按 SPEC §0.9 纪律记录，不自行改判）：
  - SPEC 3.13 表计数小结写「本章共定义 32 张表」，但按 3.6–3.13 逐节枚举实际为 **40 张**（5+4+5+4+4+9+6+3）。处置：DDL 按**逐节枚举的全量 40 张**落（宁多不少，符合「一项不许少」），并在 DESIGN.md 表计数处显式记录此差异，待用户/PM 裁决哪一方笔误。
  - SPEC 3.8 devices 表为 `group_id`（单组），6.1.3 分组口径为「单设备可入多组」。处置：3.8 自注「本表所列为最小集」、6.1.1 要求一次落全，故 devices 以 `group_id`（主组）+ `group_ids`（JSON 全量所属组，含主组）两字段并存的 DDL 落法吸收两处口径，不新增表以维持第三章表集稳定；已在 DESIGN.md 中显式注记。

### 实物 1 完成：种子脚本与组件/关系清单 ✅

- 产出：
  - `backend/cmd/seedgen/main.go` —— 种子生成器（Go，yaml.v3）。扫描源仓库 `config/` 15 个实物目录 + 8 个 compose 文件交叉取证；服务→组件按「显式指定 > 精确同名 > 最短派生名（非他组件 key、目录链接佐证）」三级判定，伴生服务（告警 webhook 适配器、topology-discovery 双目录链接）只记佐证不并入端口/依赖，防串扰；`docker-compose-multihost.yml` 实为散文素材文档、解析失败如实记入 `unparsed_compose_files` 台账。
  - `backend/seed/components.yaml` —— 生成的组件/关系清单（965 行，禁止手改）。
- 自验结果：
  - 对账块：`scanned_config_dirs: 15`、`registered_from_config_dirs: 15`、`seed_components_total: 16`、`match: true`（15 目录全数入册 + victoria-metrics 经 compose 在册）。
  - grafana/loki `optional: true`；tempo/pyroscope 只出现在 `design_extension_entries`（登记于 DESIGN）；categraf 只在 `config_generation_targets` 单列；16 件组件无任何「排除」表述（已 grep 验证）。
  - 版本口径：源 compose 镜像 tag 全为浮动 `latest` → `image.digest_pending: true`、`versions: []`，未写任何 latest 入版本库（SPEC 10.1.0）。
  - 确定性：重跑两次输出一致（服务名→主服务映射已去随机化，docker-compose.yaml 优先登记服务归属）。
- 提交：随本条一并入库（实物 1 提交，amend 并入）。

### 实物 2 完成：DDL 级 DESIGN.md ✅

- 产出：`DESIGN.md`（1093 行，17 章）。覆盖 TASK.md 第 10 条全部要求项：
  - 全量表结构 DDL（字段级 SQLite 方言）：40 张业务表（3.1–3.8 逐节）+ schema_migrations/seed_meta 基础表 + 2 张设计预留草案（mib_firmware_baselines、deploy_plan_templates）；
  - 双状态机（config_versions 九态 + deploy_orders 七态，partial_failed 在枚举）；审计完整字段（audit_log 只增不改 + diff_summary 硬要求）；health_observations/health_policies（无 probe_precedence 位，裁决注记落明）；graph_nodes kind 枚举落字（agent 只预留不启用）与 graph_edges（组件边/拓扑边同表 origin 分权 + 拓扑四态）；graph_layouts；agents/component_status_observations/exec_tokens 预留表；维护窗口/Trap 留口/站点/凭据有效期/对账等预留字段清单（§3.10）；
  - 设备档案按 6.1.1 身份/采集/留底三组一次落全（3.8 最小集 ∪ 6.1.1 完整口径；group_id+group_ids 并落吸收单组/多组两处口径，已注记）；
  - 日志四条 P0 落 DDL（双时间戳 ts_recv+ts_device、raw 禁重组、月库删除判据整月全超 90 天、log_drop_counters 按设备计数且检索显形）；
  - 指标字典 type/unit/wrap_bits/source_oid 四值 type 枚举（V12 落点）；
  - 三组只读 API 契约（#1–8 字段级出参，含数据时间与演示打标字段）、图下钻契约、通用取数口契约（护栏数字）、日志取数口契约（裁决注记：数据源=平台原生月分库非 Loki 代理、签名不变）、路径查询契约骨架（max_hops 16/32、path_state 五值、WP-01 占位 501）、DrillContext 契约、SSE 事件协议、写类 API 预留清单、边—指标来源表五类 23 条（primary/待核逐条标注）；
  - 生效矩阵首批：MVP 五件 + loki/grafana/tempo/pyroscope 四条（snmp-exporter snmp.yml 重启 verified=1 定版，其余 pending_verify 按重启下发锁定）；
  - 能力边界 8 条原文落字；《老平台功能对账清单》A 组 12 项 + C 组 7 项逐项落点 + 功能补全 43 条逐条落点（设计层吸收）；待定项两件按「待定（默认值 X）」格式 + 待核实汇总表；Agent 第十一章全量设计落点（分期准入、11.3 唯一口价表、监控面/执行面协议、五步事务、令牌仲裁、红线 20 条）；vmagent 无原生 SNMP 生成分两类、Telegraf/Categraf 双模 data_mode、拓扑唯一事实源=导入 API 落库等关键裁决全部落章。
- 自验：grep 无「排除」表述（仅规则引述一处）、无 latest 作锁定（仅规则注记）、待定项格式合规；章节数 17、表数 40 与 §3.9 小结一致。
- 差异上报（不自行改判）：SPEC 3.13「32 张表」小结与逐节枚举 40 张不一致——DESIGN §3.9 与本文件均已注记，按全量枚举落表待裁决。
- 提交：实物 2 提交。

### 实物 3 完成：后端地基 ✅

- 产出（backend/，Go + Gin + modernc.org/sqlite 纯 Go 驱动，与 SPEC 3.1/3.2 选型一致）：
  - `migrations/0001_init.sql`：全量 40 张表 + schema_migrations/seed_meta（与 DESIGN §3 逐字段一致）；
  - `internal/migrate`：编号迁移执行器（可重复执行不报错，schema_migrations 记账）；
  - `internal/repo`：数据访问层（所有 SQL 集中于此；写路径互斥锁串行化，WAL + foreign_keys + busy_timeout）；
  - `internal/model`：枚举集中定义（禁散落字符串）+ 演示打标常量 `[演示] `；
  - `internal/seed`：components.yaml → DB（按 key 幂等 upsert + sha256 校验和 seed_meta，不一致拒绝启动）；生效矩阵首批随种子入库（snmp-exporter snmp.yml 重启 verified=1 定版，其余 pending_verify 按重启锁定）；演示数据（MIBUI_SEED_DEMO=1 或 configs demo:true 显式开启）：1 演示主机 + MVP 五件实例 + 1 演示设备 + 7 图节点 + 5 图边（remote_write/scrape×2/query/dispatch，带 primary/aux 指标绑定与待核标记）+ 图布局坐标，全部 `[演示] ` 打标、状态一律 unknown；
  - `internal/api`：三组只读 API 8 条真实现（components 列表/详情/版本、hosts 列表/详情、graph 图/节点下钻/边下钻）+ /api/health + /api/placeholders；68 个未实现接口逐条 501 并登记 placeholder_apis（NoRoute 兜底也是 501）；
  - `cmd/server`：装配 + 启动校验（schema 版本/种子校验和不符拒绝启动）+ 优雅退出；
  - `configs/server.yaml`：平台自身配置样例（监听 127.0.0.1:18080，避开宿主 8080 既有服务）；
  - `docs/PLACEHOLDERS.md`：《占位清单》（68 条，按归属工作包分 10 组，由活接口 GET /api/placeholders 投影生成）。
- 自验结果（服务运行中实测，端口 18080）：
  - `go build ./...` 通过（Go 1.26 工具链经 goproxy.cn 拉取；gin v1.12 + modernc sqlite v1.61）；`go vet` 干净。
  - 迁移：重启重跑无报错；schema 版本 1。
  - 种子：16 条组件入库（15 目录实物 + victoria-metrics）；重复启动校验和一致不报错。
  - API 实测（各请求一次）：`GET /api/components?category=snmp` → total=1（snmp-exporter core）；`GET /api/components/snmp-exporter` → effect_matrix=[(snmp.yml, restart, verified=1)]、versions=[] 如实空集；`GET /api/components/vmagent/versions` → total=0+空集注记；`GET /api/hosts` → [演示] demo-host-01 status=unknown agent=not_installed demo=true；`GET /api/hosts/1` → 5 实例全 unknown；`GET /api/graph?view=component` → 7 节点/5 边、状态全 unknown、布局坐标齐、demo_seeded=true+演示注记；`GET /api/graph?view=topology` → available=false+空态原因（无 discovery 边）；`GET /api/graph/nodes/3` → 实例+组件+生效矩阵+四源依据全 unknown+关联配置空集；`GET /api/graph/edges/2` → 绑定指标（up=primary verified=1）、primary 判定依据、配置来源行如实为空；`POST /api/metrics/series`、`GET /api/graph/path` → 501 {code:not_implemented, details.planned}。
  - 占位：placeholder_apis 表 68 行；GET /api/placeholders 可查；《占位清单》文件在 docs/。
- 差异/环境注记：宿主机 8080 被无关 python http.server 占用 → 平台监听 18080（configs/server.yaml 记录）。
- 提交：实物 3 提交（本条 amend 并入）。

### 2026-10-29 设计复审批注：DESIGN.md 九项修订 ✅

- 产出：DESIGN.md 复审修订，九项逐项落点（只动 DESIGN.md + 本登记，其余文件未改）：
  1. **凭据 schema SNMPv3 参数组**（§3.2 credentials）：新增 v3_security_level / v3_auth_protocol / v3_auth_passphrase_ref / v3_priv_protocol / v3_priv_passphrase_ref / v3_username / v3_context 七列——口令只存引用（指向密文条目键位）禁存明文，仅 kind=snmp_v3 填写；新增 **v3_verifications 表**（model / firmware / exporter_version / tested_params / result / tested_at，per-model v3 实测登记，作为 devices.v3_verify_status 的事实来源）。
  2. **采集周期下移**：devices.collect_interval_sec 降为设备级默认值（注记改写），实际周期按四档（traffic / status / health / neighbor）落在勾选集与模块层，§9 轮询分档条目同步改写（6.3.4 档位数字不变，只改承载层级）。
  3. **oid_selections 增三列**：source（vendor_mib|rfc|measured，6.2.3 出处三选一硬门槛）/ source_ref（出处证据引用）/ verify_status（verified|pending，待核不进默认集）。
  4. **生效矩阵 vmalert 行复审定版**（§6）：effect_action=signal、effect_mode=reload、verified=1——规则先 validate 校验通过再发 SIGHUP 热重载，不再 pending_verify、不按重启；§16 待核实表「生效方式」行同步移除 vmalert 规则重载项。
  5. **拓扑导入 API 主路径**：POST /api/topology/ingest 定为主路径，/api/topology/snapshots 降为别名（§3.6 graph_edges 注记 + §4.5 运维条目两处改写，同一入口同一 schema 口径不变）。
  6. **日志设备时间列更名**：ts_device → ts_dev 全文改（§3.7 log_entries DDL + P0-1 注记，grep 零残留）。
  7. **metric_dictionary 登记 sysUpTime**（§3.6 首条登记注记）：source_oid=1.3.6.1.2.1.1.3、type=gauge（TimeTicks）、unit=10ms ticks、**wrap_bits=32**（约 497 天回绕），并落 **gauge-with-wrap 例外注记**（非计数器但 V2 回绕补偿同样生效；照 SPEC 6.2.5 示例格式）。
  8. **端口冲突对新增**（§10 部署预检「已知冲突对」登记）：alloy 与 syslog-ng 的 514 tcp+udp（syslog 接收口）同机互斥，预检必查。
  9. **components 注册表 data_dirs 结构化**（§3.4 DDL）：新增 data_dirs JSON 列 [{path 目标机绝对路径, owner "UID:GID", init_action create|adopt|none}]；16 件按 compose 卷挂载证据逐件回填、台账落 §17——有数据目录证据 6 件（victoria-metrics /storage、vmagent /vmagentdata、alertmanager /alertmanager、grafana /var/lib/grafana、loki /loki、topology /data/topology，init_action=create），其余 10 件 pending；owner 全部 pending（源仓库 8 个 compose 均无 user: 指令证据，已逐文件核实）。
- 连带一致性修订（复审新增项的必然落点，非九项外扩权）：§3.9 表计数 40→41（3.2 四张→五张），并注记复审新增列/表按 §3.0 迁移纪律不回改 0001、以 0002 编号迁移补齐（WP-03 开工前）；§16 待核实表随第 4 项移除 vmalert（原文残留在内即自相矛盾）。
- 自验：grep 确认 ts_device 零残留、topology/snapshots 仅以别名出现且 ingest 为主路径、§6 矩阵无 vmalert pending_verify 残留、data_dirs 台账 16 件齐全（15 config 目录实物 + victoria-metrics）。
- 提交：WP-01 设计复审批注提交。

### 实物 4 完成：链路图单页前端 ✅

- 产出（frontend/，React 18 + TypeScript + Vite + AntV G6 v5，与 SPEC 3.1/5.1 选型一致；构建产物自包含无公网 CDN）：
  - `src/pages/GraphPage.tsx` —— 链路图单页：数据只来自真 API（GET /api/graph?view=…）；组件层/设备拓扑层/叠加层三视图切换；节点按主机分组容器呈现（G6 combo，Agent 只作主机徽标文字「Agent未装/在线/失联」，不成节点）；状态色全平台一套语义（正常绿/警告黄/异常红/未知灰），**全部节点状态取自 API 的 state=unknown → 一律灰色，无任何涂绿**；演示数据双打标（后端 `[演示] ` 前缀 + demo 布尔 → 前端琥珀色描边 + 顶部演示横幅 + 下钻面板「演示数据」徽标）；布局坐标来自 API（graph_layouts 持久化，无坐标时按序平铺兜底）；规模护栏数字（280/800/150）随工具栏展示；数据时间显形（无数据显「—（无数据）」）。
  - DrillContext：URL query 承载（view / anchor_kind / anchor_id / window_preset / from / to），点节点/边/主机分组即写入 URL 并开下钻面板，刷新深链还原（已实测）；时间窗切换只换窗不丢 anchor。
  - `src/components/StateBadge.tsx` —— StateBadge（健康徽标唯一渲染处）/AgentBadgeChip/EmptyState（available/reason/数据时间三件套）。
  - `src/components/DrillPanel.tsx` —— 节点下钻（身份/实例/组件/tier/生效方式/健康四源依据五个来源/生效矩阵含 verified 标注/关联配置）与边下钻（origin/relation/last_seen/primary 判定依据/绑定指标含待核标注/配置文件来源行说明）；空值一律显「—」。
  - 其余导航项（设备/组件库/主机/配置/任务中心/采集质量/日志/审计/设置）如实标「未实现（501）」并注明占位清单出处，不做空壳页。
- 自验结果（vite preview :4173，/api 代理到后端 18080；浏览器实测）：
  - `npm run build`（tsc -b && vite build）通过；产物 dist/（1.57MB min / 462KB gzip，G6 内联）。
  - 页面打开：演示横幅、视图页签、时间窗选择器、节点 7/边 5（护栏 280/800）、数据时间、图例全部来自 API 渲染；G6 画布 6 节点+5 边+主机 combo 容器绘制成功（画布像素非空验证 + 截图留档）。
  - 节点状态全部灰色「未知」；橙描边=演示数据；无任何绿色。
  - 交互实测：点节点 → 下钻面板「[演示] snmp-exporter」（身份/四源依据全「未知」/生效矩阵 snmp.yml restart 已核实/关联配置空态说明）；点「设备拓扑层」→ 空态（无拓扑边数据原因 + 数据时间）；URL 深链（anchor_kind/anchor_id/window_preset=7d）刷新后面板与时间窗完整还原。
  - 测试钩子：window.__graph 暴露 G6 实例（注释注明测试/排障用途，非业务契约）。
- 修复记录：G6 v5 节点坐标必须落 datum.style（样式回调只管外观）——首版坐标写在样式回调导致节点堆在 (0,0)，已修并复验。
- 提交：实物 4 提交（git 首次快照含全部四件实物）。

### 2026-10-29 复审批注对齐（衔接 d14aacb 外部复审批注提交）✅

- 事实登记：本会话施工期间，工作树中出现一笔非本会话操作的复审批注提交（d14aacb，提交者署名同本项目 git 身份）：「Hana 按老方首批验收裁决 accept-20261029-pm 执行」，内容为 ①SPEC.md 表计数 32→40 更正（采纳了本文件开工登记中的差异上报）与 WP-01 范围同步修订；②DESIGN.md 九项复审修订（v3 参数组+v3_verifications 表、采集周期四档下移、oid_selections 出处三列、vmalert 生效方式 validate→SIGHUP 改判定版、topology ingest 主路径、ts_device→ts_dev、sysUpTime 指标字典首条、alloy×syslog-ng 514 冲突对、components.data_dirs 结构化+16 件回填）；③按「commit everything」一并收录了本会话当时在盘的未提交改动（graph.go Agent 徽标、frontend 起步文件、package-lock）；④新增 内部台账（本机 127.0.0.1:161 只读 snmpd 测试靶记录，涉系统配置变更已由复审方自行留痕）。本会话实物 4 提交（8a4bbd4）落在该提交之上，四件实物内容完整无损。
- 本会话对齐动作（使后端与复审后的 DESIGN 一致）：
  - 新增 `backend/migrations/0002_review_alignment.sql`（复审注记要求 WP-03 前补齐，本会话提前落）：credentials v3 参数组七列、v3_verifications 表、oid_selections 出处三列、components.data_dirs 列、metric_dictionary 首条 sysUpTime 登记（gauge-with-wrap=32 例外注记）。schema 版本 1→2。
  - `internal/seed`：生效矩阵 vmalert 行改判覆盖（signal/reload/verified=1，validate→SIGHUP），其余组件维持 components.yaml 的 pending_verify 缺省；snmp-exporter restart/verified=1 不变。
  - 占位登记：`/api/topology/ingest` 调为复审定版主路径、`/api/topology/snapshots` 为别名；`docs/PLACEHOLDERS.md` 重投影。
  - 注：主库无 ts_device 列（月分库 log_entries 由摄入器建库时创建，DDL 归 WP-08），ts_dev 更名无存量迁移负担。
- 自验：清库重启后 schema_version=2；effect_matrix 实测 vmalert=(告警规则, signal, reload, verified=1)、snmp-exporter=(snmp.yml, restart, restart, 1)、vmagent=(抓取配置, pending_verify, restart, 0)；sysUpTime 字典行在库；v3 列/表与 data_dirs 列在库；graph 仍 7 节点/5 边、演示打标在。
- 提交：对齐提交。

### 实物 5 / WP-01 收尾自验 ✅（2026-10-29）

按 TASK.md「收尾自验」清单逐项执行（证据均为实跑输出，见上文各节）：

| # | 自验项 | 结果 | 证据 |
|---|---|---|---|
| 1 | 种子清单 15=15 对账 | **PASS** | 重跑 seedgen：scanned=15 / fromDirs=15 / total=16 / match=true；与在库 components.yaml 逐项一致（除生成时刻）；optional=[grafana,loki]；tempo/pyroscope 仅 design_extension_entries；categraf 仅 config_generation_targets；全清单无「排除」表述（grep 验证） |
| 2 | go build 结果 | **PASS** | `go build ./...` 与 `go vet ./...` 通过（gin v1.12 / modernc sqlite v1.61 / Go 1.26 工具链）；前端 `npm run build`（tsc -b && vite build）通过 |
| 3 | 三只读 API 各请求一次 | **PASS** | components：total=16（15 目录实物 + victoria-metrics），effect_mode 逐件呈现；hosts：[演示] demo-host-01 status=unknown agent=not_installed；graph：7 节点/5 边、节点与边状态集合均为 {unknown}（无涂绿）、demo_seeded=true、数据时间显形；下钻 nodes/3（四源依据全 unknown、生效矩阵 1 条）与 edges/2（primary=up、绑定 3 条）正常 |
| 4 | 链路图页能打开且数据来自 API | **PASS** | vite preview :4173 浏览器实测：演示横幅、视图页签、护栏数字、图例、G6 画布（6 节点+5 边+主机 combo）全部来自 API 渲染；截图留档；点节点下钻、拓扑层空态、URL 深链刷新还原均实测通过 |
| 5 | 占位清单完整 | **PASS** | placeholder_apis 表 68 行 = docs/PLACEHOLDERS.md 68 条（投影生成）；抽验 4 个不同 WP 的占位接口（WP-04/05/08/11）均返 501 + 统一错误结构 {code,message,details.planned} |

WP-01 验收标准要点逐条对照（SPEC 12）：
- 组件清单与源仓库实物逐项对得上（15 全入册、grafana 在册、无「排除」表述）：PASS。
- DESIGN 达 DDL 级、待定项显式标注（主密钥托管/MVP 靶机按「待定（默认值 X）」格式）、无把默认值写成已定事实：PASS（待核项集中 §16）。
- 后端可构建可启动、迁移与种子有据可查（schema v2、种子校验和 seed_meta 在库）、三 API 可用、占位清单齐全：PASS。
- 链路图可构建可打开、数据来自 API、演示打标（界面横幅+琥珀描边+面板徽标 / 代码 [演示] 前缀常量双打标）、状态默认未知不涂绿：PASS。
- 快照在盘、进度记录完整：PASS（本地 git 7 个提交、无远程、每件实物一提交）。

遗留与交接（下一包 WP-02 前置齐备）：
- 复审批注（d14aacb）九项已对齐入库（0002 迁移提前落，vmalert SIGHUP 生效矩阵、ingest 主路径、ts_dev 更名无迁移负担）。
- 版本库全空（浮动 tag 不入库）为如实状态；正式部署前须按 SPEC 10.1.0 补锁 digest 并拦截 digest_pending。
- 健康四源合成、取数口、拓扑导入等均按计划占位 501，归属 WP-04/05/08/11，契约已定版于 DESIGN §4。
- 后端运行入口：`cd backend && ./bin/server -config configs/server.yaml`（监听 127.0.0.1:18080，demo 种子配置见 configs/server.yaml）；前端预览：`cd frontend && npm run preview`（:4173，/api 代理）。

**WP-01 完结。** 下一包 WP-02（平台底座）依赖 WP-01 表结构与契约——齐备。

### 2026-10-29 验收复审修复（后端八项）✅

WP-01 验收复审对后端提出八项发现，本轮逐项修复。改动范围仅 `backend/`（DESIGN.md、SPEC.md、frontend/ 未动）；种子库为可再生工件（未入库），按修复后代码重建（`data/platform.db*` 删除重种，schema v2 + 演示数据随 configs/server.yaml demo=true 自动就位）。

1. **JSON 列出参结构化**（复审发现：health_probe/ports 等以 JSON 字符串二次编码出参，且库内键名为 PascalCase，违背 DESIGN §3.4 snake_case 契约）：
   - `model.Component/ComponentVersion/ComponentInstance` 的 health_probe/ports/depends_on/config_files/scan_evidence（及 config_templates）由 string 改为结构化类型（`HealthProbe`/`[]PortEntry`/`[]string`/`[]ConfigFile`/`ScanEvidence`/`json.RawMessage`），repo 层新增 `decodeJSONCol`/`nonNil` 解码（空集一律空数组，禁 null）。
   - 种子侧 `seed.go` yaml 结构体补 json 标签，入库键名即契约键名（type/endpoint/verified/note、port/protocol/exposure、config_dir/files/primary_compose_refs/companion_compose_refs、name/format）。
   - 影响面：/api/components、/api/components/:key（组件+版本+生效矩阵）、/api/hosts/:id（实例）、图下钻（nodes/:id 实例与组件对象）——全部同源修复。
   - 观察项（不在本轮范围）：components.data_dirs 列（0002 迁移）尚未进 API 出参，复审未列，WP-03 部署预检需要时随其出参。
2. **go.mod 与本机工具链**（复审发现：go.mod 声明 go 1.26.0 与本机 `go version`（PATH 默认 1.22.2）不符，且禁网络下载工具链后构建失败）：
   - 实测本机：PATH 的 `/usr/bin/go → /usr/lib/go-1.22` 为 go1.22.2；`/usr/lib/go` 亦为 go-1.22 符号链接。go.mod 降到 1.22.2 **不可行**：gin v1.12.0 要求 go ≥ 1.25.0、modernc.org/sqlite v1.61.0 要求 go ≥ 1.26.0，且本机模块缓存仅有这两个版本（网络不可达，无降级空间）。
   - 本机另有 WP-01 期间已落盘的 go1.26.0 / go1.26.10 工具链发行版（GOMODCACHE `golang.org/toolchain@v0.0.1-go1.26.{0,10}.linux-amd64`，零下载）。**裁决：go.mod 维持 `go 1.26.0`（= 本机在盘工具链版本，无 toolchain 行），以在盘工具链本地构建**：
     `cd backend && GOTOOLCHAIN=local GOPROXY=off /root/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.26.0.linux-amd64/bin/go build ./...`
   - 实测通过：`go build ./...` 与 `go vet ./...` 均 OK（GOTOOLCHAIN=local、GOPROXY=off，无任何网络与工具链下载）；`GOTOOLCHAIN=local ./bin/server` 启动正常。注意：PATH 默认 `go`（1.22.2）在本目录下会触发 GOTOOLCHAIN=auto 换用缓存内 go1.26.0（同样零下载），但 GOTOOLCHAIN=local 下必须直接调用在盘 1.26 工具链——已在此登记，避免后包踩坑。
3. **data_time 语义**（复审发现：components/hosts 出参 data_time 用响应生成时刻冒充底层数据时刻）：新增 `repo.RegistryDataTime()`（components/component_versions/effect_matrix 三表最新写入，组件域三组 API 共用）与 `repo.HostsDataTime()`（hosts/agents/component_instances 三表最新写入，主机域两组 API 共用），与 graph 端点 `GraphDataTime()` 同口径；无数据时 null。实测 data_time=种子时刻 ≠ generated_at=响应时刻。
4. **空集出参**（复审发现：/api/components/:key/versions 空集返 null）：`handleListVersions` 空集改返 `[]`（`handleGetHost` 实例清单同口径），实测 `"data":[]`（type=array）。
5. **victoria-metrics 生效矩阵漂移**（复审发现：DESIGN §6 定版 effect_action=restart，在库为 pending_verify）：**DESIGN 为权威**（本轮禁改 DESIGN.md），在 `seed.go` 生效矩阵覆盖表（effectOverrideByComponent）补 victoria-metrics 条目：restart/restart/「进程重启后 GET /health 返回 OK（官方端点）」/verified=0（§6 备注「参数类变更默认重启，不许假定热加载」与 components.yaml effect_note 一致，信号原文与 §6 一致）。重建库后实测：(自身参数, restart, restart, verified=0) —— 与 §6 首行逐列一致。
6. **alloy 端口 514 协议标签**（复审发现：514 被标 http；DESIGN §10 冲突对口径为「514 tcp+udp syslog 接收口」）：`seed/components.yaml` alloy 首条 514 协议 http→tcp（udp 条目不变，12345 等其余端口未动）；根因同修——`cmd/seedgen/main.go parsePort` 对 compose 裸端口映射的缺省协议由 http 改为 tcp（compose 规范语义：无 /proto 后缀即 TCP）。注：components.yaml 为 seedgen 生成物，本轮按修复后生成器产物手工同步该标签；下次重扫生成时其余裸映射端口将随新缺省 relabel 为 tcp（当前在库值复审未列，不动）。
7. **request-ID 中间件**（复审要求可定位请求）：新增 `api/middleware.go`——每请求 X-Request-ID（客户端传入 ≤64 字符则回显，缺省 crypto/rand 64bit 十六进制），响应头回传 + 注入 gin 上下文；访问日志改为带 request_id 的自定义 formatter。实测：传入 `review-fix-echo-123` 原样回显；缺省生成 16 位 hex；日志行含 request_id。
8. **组件清单 N+1 计数**（复审要求登记并裁决）：现状 `handleListComponents` 逐行 `CountVersions`（另 `handleListHosts` 逐行 `AgentForHost`），每行一条附加 SQL。**裁决：暂缓（defer）不修**——WP-01 在册 16 件、分页上限 200（默认 50）、SQLite 本地文件，实测整链路毫秒级（406µs~1.1ms），N+1 在可预见规模内不构成瓶颈；改写为 `LEFT JOIN (SELECT component_id, COUNT(*) … GROUP BY component_id)` / hosts 同理属 WP-03 组件库分页与设备清单开工时的顺手项，届时随对应 API 一并收敛，避免本轮混入无关重构。

自验（全部实跑，2026-10-29）：清库重启 schema_version=2、种子 16 件入册；`/api/components`（total=16，五字段结构化 snake_case 实样见 alertmanager 条）、`/api/components/victoria-metrics`（生效矩阵 restart/verified=0）、`/api/components/alloy`（514 tcp+udp）、`/api/components/vmagent/versions`（data=[]）、`/api/hosts`（data_time≠generated_at、agent 三态）、`/api/hosts/1`（实例 health_probe={type,port}）、`/api/graph`（7 节点/5 边、状态集合 {unknown}、demo_seeded=true）、图下钻 nodes/3 正常、占位 501 与统一错误结构不变；`go build ./...`、`go vet ./...` 离线通过（GOTOOLCHAIN=local、GOPROXY=off）。

提交：验收复审八项修复提交。

### 2026-10-29 变更 014 设计补遗（automation trio 重实现）✅

- 事实：按变更指令在 DESIGN.md **末尾追加**一节「014 automation trio reimplementation supplement（变更 014 设计补遗）」（014.0 对照表 + 014.1–014.4 四小节）；既有 §1–§17 一字未改（含目录未加条目，按「不许改任何其他小节」指令执行）；SPEC.md、backend/、frontend/ 全部未触碰（git diff 已验证仅追加行）。
- 补遗四要点落位：
  1. **Semaphore 式部署控制台**＝既有部署引擎（§10）的操作面组合，禁第二执行器：作业模板在 deploy_plan_templates 族上扩展（禁新表族）；变量集落 template_variables（凭据只按引用，解析结果参与 plan_hash，凭据值永不入哈希原文）；定时触发只经既有计划任务表（B19）到点生成订单、与人工单同链过全部检查零豁免、禁另设调度器；禁任意脚本/自由 shell 作业类型。
  2. **Nornir 式设备配置自动化**：备份/版本/diff 仍归变更 002（B26/§10.7 口径不变，B43 恢复下发禁做不变）；模板引擎 WP-03 设计预留（Go text/template + 白名单 FuncMap 纯标准库、四级作用域 global/group/host 或 device/target 就近覆盖、凭据按引用通道层回填）；生成+推送主体登记二期 WP-11（一期只落表结构与模板 CRUD，禁提前实现渲染/推送）；片段级封顶五类（snmp_enable/trap_target/syslog/ntp/mgmt_network）+ 厂商组合按登记（型号×固件×模板登记后才可渲染）。
  3. **NetBox 式单一资产台账**：五张新表 DDL 定版（ip_addresses/racks/template_variables/device_config_templates/device_config_versions，全为挂既有主档的卫星表，禁第二资产账）；hosts/devices 补 rack_id/rack_unit、device_ports 补 mgmt_only；连接期望账复用 graph_edges（origin 扩值 manual + relation 扩值 connected），只作「期望 vs 实测」对照、永不覆盖 discovery 事实、判定链与三视图禁读。
  4. **迁移 0003**：内容＝五表+补列（0003_change014_inventory.sql 命名沿 0002 先例），纪律同 §3.0（编号递增、只进不改、schema_migrations 记账、启动校验）。**本轮按指令只定设计不落 backend/（本轮禁改），0003 文件未创建——如实状态，随首个消费工作包开工前落库。**
- 连带登记（均以补遗内注记承载，未改既有小节）：业务表计数 41（§3.9）→ 46；audit_log.target_type 扩值六项（job_template/variable_set/rack/ip_address/device_config_template/device_config_version）；SPEC §12 WP-11 清单的「生成+推送」登记留待下一轮 SPEC 修订并入。
- 自验：git diff 确认 DESIGN.md 仅末尾追加（既有行零改动、其他文件未触碰）；四要点逐项在补遗节内可检索；origin/relation 扩值、五类片段枚举、四级作用域取值与既有 §3.6/§3.2 枚举无冲突（均为扩值非改值）。

## WP-02 进度（平台底座）

### 2026-10-29 开工登记（T1）✅

- 前置核实：T0 修复批三项（结构化 JSON 出参 / data_time 语义 / 工具链钉版）已随上一批提交在盘；钉版构建实测可用（go1.26.0，GOTOOLCHAIN=local、GOPROXY=off）；golang.org/x/crypto v0.48.0（bcrypt）在模块缓存，转直接依赖零下载；registry.npmjs.org 可达（react-router-dom 可装）。
- **变更 014 补遗（提交 3416c8c，本会话开工时在盘的外部追加）已读并定位**：三件套实现归属均不在 WP-02（014.0 明示部署向导页 WP-02 仍「只到计划生成」，执行面 WP-04；五张台账卫星表归其首个消费工作包落库）；audit_log.target_type 扩值六项为 model 层登记项（WP-02 顺手落常量、不实现功能）。唯一交集＝迁移编号：014.4 预留 `0003_change014_inventory.sql` 且明示「本轮不落 backend/、随首个消费工作包开工前落库」，而 WP-02 T2 需落 B5 补列迁移——按 §3.0「编号递增、先落先得」裁决：**WP-02 取 0003_wp02_base.sql（仅 B5 四列）；014 五表落库时改号 0004_change014_inventory.sql（内容不变，本条即编号让位注记，待 014 消费包对齐其设计文档行）**。
- 「014 补充节」之外再查证：项目内无其他 014 号文件（prep/ 下仅 feature-inventory / oid-mib-inventory / testbed / version-baseline / wp02-plan）。
- TASK.md 已重写为 WP-02 任务书（目标/不做/验收三样齐），六个开工定版点逐条落结论（详见 TASK.md 定版点表）：
  1. B5 档案字段对账：**0003_wp02_base.sql 补列** docker_version / disk_summary / labels(JSON) / group_name（差异按 §0.9 上报：DESIGN §3.2 hosts DDL 无 B5 所列四字段；DESIGN.md 本包不动 §3.2——计划未授权，以迁移为 schema 事实源，差异注记留本文件待 DESIGN 对齐）；
  2. 认证覆盖面：除 health/login/setup 外全部 401 前置（含 501 占位路由，501 判定在会话之后），写方法过角色闸；
  3. 失败锁定：进程内计数（用户名维度，15 分钟窗 5 次失败触发、锁 15 分钟，**经验值标注**）+ 锁定进审计；会话 24h（设计值标注）；改密/停用吊销全部会话；
  4. 部署计划只预览不落单（preview 返回依赖补齐 + 矩阵 + 计划哈希；未纳管/已退役主机 422；建单与幂等键归 WP-04）；
  5. 审计 admin/operator 可查、viewer 403；CSV 导出仅 admin（B20 审计导出随 B3 MVP 前先行）；
  6. 前端引入 react-router-dom（DrillContext 仍走 URL query，深链刷新不丢）。
- demo 种子与向导共存口径：演示数据照常入种子（与 users/主密钥无关）；首启门槛只看 users 表空且主密钥未初始化，两步未完时演示数据随业务 API 一并被 403 挡住、走完即见。
- 提交：T1 开工登记提交。

### T2 数据层补齐 ✅（2026-10-29）

- 产出：`migrations/0003_wp02_base.sql`（B5 hosts 补列四字段：docker_version/disk_summary/labels(JSON)/group_name；文件头注记 014 编号让位）；`internal/model`：User/UserAuth/AuditLog 结构体（password_hash 禁出参、detail/diff_summary 结构化 JSON 空出 null）、role/status/action/target_type 枚举集中定义（含 014 补遗登记的六项 target_type 扩值常量，仅登记不实现）；Host 结构体补四列映射；`internal/repo`：users.go（CRUD+审计同事务、改密/停用同事务吊销全部会话）、sessions.go（token 哈希查取、过期顺手清理）、audit.go（AppendAudit/appendAuditTx 只追加写入器、AuditFilter 三维度+action 过滤、ListAuditAll 导出同口径、AuditDataTime）、hosts_write.go（建档/改档/退役软删全走「业务写+审计同事务」，退役带在库实例警告，diff_summary 字段级 from/to）。
- 自验：`go build ./...` 与 `go vet` 过（钉版工具链）；迁移实跑 schema 1→**3**（0003 应用）；重放启动无报错无重复应用；grep 全库无 `UPDATE audit_log`/`DELETE FROM audit_log` 代码路径；`/api/hosts` 出参新增四字段（演示主机 null/"" 如实）。
- 提交：T2 数据层提交。

### T3 统一审计底座 ✅（2026-10-29）

- 产出：`internal/api/audit.go`（`GET /api/audit-log`：actor / target_type+target_id / 时间窗（+action）过滤 + 分页 + data_time；`GET /api/audit-log/export`：与列表同口径 CSV（RFC4180），仅 admin——TASK 定版点 5）；`requireRole` 统一角色闸 helper（401/403 统一错误结构，T4 会话中间件就位后生效）；占位登记 WP-02 名下减 1（audit-log 查询点亮，68→**67**；export 为新增点亮路由，未进占位表）；`frontend/src/pages/AuditPage.tsx`（三维度过滤 + 分页 + admin 导出按钮）+ client.ts 审计契约类型 + styles.css 通用页面骨架（WP-02 各页共用）。
- 时序注记：App.tsx 审计导航翻位与审计页路由接线随 T4 路由重构一并落（本包引入 react-router-dom 后单页壳变多页，拆两次翻位无意义）；审计三过滤 curl 实测素材依赖 T4/T5/T6 的登录与业务埋点落库，T10 收尾汇总留证——计划依赖序（T4 依赖 T3）本身如此。
- 自验：`go build`/`go vet` 过；`npm run build` 过；服务实测 `GET /api/audit-log` 返回 401（未登录，不再 501；角色闸在 T4 中间件就位后完整生效）；`GET /api/placeholders` total=67。
- 提交：T3 审计底座提交。

### T4 登录与账号（B1）+ 角色权限（B2）✅（2026-10-29，行为实测随 T5 首账号建立后补齐）

- 产出（后端）：`internal/api/auth.go`（POST /api/auth/login、logout、GET me；`accessControl` 中间件=认证闸+角色闸两级；进程内失败锁定 loginGuard：用户名维度 15 分钟窗 5 次失败锁 15 分钟，**经验值**，重启清零、不落库；锁定/失败/成功均进审计；token=crypto/rand 32B hex、库只存 SHA-256；用户不存在与口令错误同文案同耗时——哑 bcrypt 哈希对齐）；`internal/api/users.go`（GET/POST /api/users、PUT /api/users/:id（role/password/status 可组合，改密/停用即吊销全部会话）、DELETE 语义=停用；全部仅 admin；防自锁：不许降级/停用自己）；`internal/repo` 相应写路径已在 T2 就位；go.mod x/crypto 转直接依赖（go mod tidy，零下载）。
- 产出（前端）：react-router-dom@7.18.5 引入（TASK 定版点 6）；App.tsx 重构为 BrowserRouter 多页壳（审计导航翻位 ready；未实现项维持 501 注记不空壳）；`pages/LoginPage.tsx`（登录、锁定提示、?next= 深链回跳、setup_required 预跳向导位）；client.ts（token 存取注入、401 全局事件→跳登录并保留深链、login/logout/me/users 契约函数）；登录页与导航用户态样式。
- 自验（本提交状态：库中无用户、首启向导未落地，属中间态）：无 token `GET/POST /api/users` → **401**；无 token 501 占位路由（/api/devices）→ **401**（501 判定在会话之后，定版点 2）；不存在用户登录 → 401「用户名或口令错误」；`go build`/`go vet`、`npm run build` 过。
- **验收实测时序注记**：首账号只能经首启向导建立（B18 设计使然），故「viewer token 写 403 / viewer 读 200 / 失败锁定阈值审计行 / 停用吊销旧 token」四项行为实测在 T5 向导落地后立即执行，T10 汇总留证；占位计数 67→**61**（auth×3+users×4 点亮减 6）。
- 提交：T4 认证与账号提交。

### T5 首启向导与主密钥（B18）✅（2026-10-29，清库首启全链实测）

- 产出：`internal/masterkey/masterkey.go`（密钥文件 0600 读写、AES-256-GCM、指纹 sha256 前 16 hex 掩码、`DecryptWithAudit` 强制审计钩子——SPEC 13.2，WP-03 凭据链唯一消费入口；密钥只驻内存）；`internal/api/setup.go`（setupGate 首启闸前置中间件链第一位 + GET /api/setup/status + POST /api/setup/master-key（generate/import）+ POST /api/setup/admin）；`configs/server.yaml` master_key_path（默认 data/master.key）；main.go 装配注入；`pages/FirstRunWizardPage.tsx`（两步向导：生成→明文一次性展示+已保存勾选→建管理员→跳登录）+ App 首启闸（setup_required 强制 /setup）。
- **缺陷修正（实测中发现即修）**：首版 setupRequired 误用「users 空且密钥未初始化」字面条件——第一步完成后闸门提前失效，setup/admin 被 403 关闭、平台锁死。改为「两步（主密钥 && 管理员）任一未完成即 true」，闸门保持到两步全过；plan 原文「触发条件=users 表空且主密钥未初始化」按字面实现会锁死两步流程，本修正是 B18「两步强制」语义的正确落法（TASK 定版点随记）。
- 自验（清库重跑：platform.db 与 master.key 删除重启，schema 3、demo 种子照常）：
  - 两步未完：业务 API（components/audit-log/graph）、501 占位路由（devices）全部 **403 setup_required**；setup status 可查（setup_required=true）。
  - 跳步建管理员 → **409 master_key_required**（两步顺序强制）；平台生成主密钥 → fingerprint+plaintext_b64 一次性返回；密钥文件 **-rw-------**（ls -l 留证）；密钥已设管理员未建时业务 API **仍 403**（闸门不提前失效）。
  - 建管理员 → **201**；事后 setup 三端点（status/admin/master-key）全部 **403 setup_completed**（永久关闭）；业务 API 转认证闸 401。
  - 红线（SPEC 13.2）：密钥明文 grep 平台库/服务日志/审计出参 **零命中**；审计含 master_key_init(platform#master_key)、user_create(user#1)、login 三行埋点。
  - 登录链（T4 行为实测补齐）：admin 建号 op1/viewer → viewer 读 200、**写 403**（API 层拦截）、viewer 审计查询 403；operator 审计查询 200、**CSV 导出 403**（仅 admin，定版点 5）；view1 连续 5 次错口令 → 第 6 次 **429 login_locked**（retry_after_sec≈899），login_locked 审计行在；停用 view1（DELETE）→ 旧 token 立即 **401**，user_disable 审计在。
  - `go build`/`go vet`、`npm run build` 过；setup×3 为新增点亮路由（注册-点亮同提交，未进占位表）。
- 提交：T5 首启向导与主密钥提交。
### T6 主机资产纳管（B5）✅（2026-10-29，全链 curl 实测）

- 产出：`internal/api/hosts_write.go`（POST/PUT/DELETE /api/hosts：建档/改档/退役；入参校验 name 必填、ssh_port 1-65535 缺省 22、agent_expected 0/1、labels 须 JSON 对象空对象按未登记；credential_id 只存引用、引用不存在 422；status 不提供手改入口一律 unknown）；`pages/HostsPage.tsx`（列表+建档/改档表单+退役确认；演示 [演示] 徽标、状态 StateBadge 灰「未知」、Docker/磁盘 null 显「未探测（一期无探测通道）」、应装未装显形、viewer 只读注记）+ App /hosts 路由与导航翻位；client.ts 主机契约类型。
- 自验（全链 curl，实测输出存档）：viewer 建档 → **403**（API 层拦截）；建档 → **201** status=unknown、labels/group_name 出参结构化、docker/disk null；credential_id=999 → **422 invalid_reference**（WP-03 边界注记在文案）；改档 → 200 且审计 diff_summary 字段级 from/to（mgmt_ip/ssh_port/labels/remark 四项实变）；退役演示主机（含 5 在库实例）→ 200 + **显警告**（卸载侧归 WP-04）；退役后列表不显（total 1）、GET/再退役 → 404（软删历史可查）；主机埋点审计 host_create/host_update/host_retire 三行齐；列表 agent_expected_note「应装未装」显形。
- `go build`/`go vet`、`npm run build` 过；hosts 写三条为新增点亮路由（注册-点亮同提交，未进占位表）。
- 提交：T6 主机纳管提交。
### T7 组件库页 ✅（2026-10-29）

- 产出：`pages/ComponentsPage.tsx`（全走 WP-01 三条组件只读 API，零新增后端；类别过滤；16 件在库条目逐项渲染 key/category/tier/optional/effect_mode/端口/依赖/版本数/digest_pending；版本数 0 显「空集如实」、digest_pending 显形；optional 件带「平台功能不依赖此组件」注记；tempo/pyroscope 两条设计扩展条目静态呈现并显式标注「设计扩展条目（不进种子清单、平台不接入，部署模板 WP-04 定版）」——与 API 行视觉区隔禁冒充在库；页头注明只呈现不部署、执行入口 501 归 WP-04）+ App /components 路由与导航翻位 + client.ts 组件契约类型（结构化 snake_case 对齐 T0 修复批口径）。
- 自验：`npm run build` 过；16+2 条与 `/api/components`（total=16）对账随 T10 页面复验留证（页面数据即 API 投影，无自创值）。
- 提交：T7 组件库页提交。
### T8 部署向导页（只到计划生成）✅（2026-10-29，preview 全链 curl 实测）

- 产出：`internal/api/deploy_plan.go`（POST /api/deploy-plans/preview：① depends_on 拓扑闭包+拓扑序（环 422、未知组件 422）与 auto_added 展示；② 版本计划如实 available=false（浮动 tag 不入库 + digest_pending 拦截提示按 SPEC 10.2.1 第 2 步）；③ 主机校验未纳管/已退役/不存在 → **422 host_not_managed**；④ 主机×组件矩阵步骤序列骨架（预检→传输→落盘→生效→验活，按 effect_mode 分支，非可执行产物）+ 计划哈希（sha256，输入=拓扑序组件键+排序主机 ID+空版本计划，同入参稳定）；落单口径=只预览不落单（TASK 定版点 4），notes 显式声明 deploy-orders 仍 501）；`pages/DeployWizardPage.tsx`（四步向导：勾选连带依赖展示、拒绝连带缺依赖客户端提示+服务端 422 拦、版本空集知情页、仅纳管主机可选、预览矩阵+哈希；无任何执行/建单入口；viewer 整页拒绝）+ /deploy-wizard 路由与导航翻位。
- 自验（curl 实测留档）：勾 vmagent → resolved=[victoria-metrics, vmagent]（种子 depends_on 实况补齐，auto_added 有据）；同入参两次 preview → plan_hash 完全一致；host_ids=[999]（不存在）→ **422**「主机未纳管」；host_ids=[1]（演示主机，已退役）→ **422**「主机已退役」（WP-02 验收点 4 实测素材）；`POST /api/deploy-orders` → **501** 如实（执行归 WP-04）；viewer preview → 403。`go build`/`go vet`、`npm run build` 过；preview 为新增点亮路由（注册-点亮同提交，未进占位表）。
- 提交：T8 部署向导提交。
### T9 可选组件部署模板字段级定版 ✅（2026-10-29，纯文档）

- 产出：`docs/deploy-templates-optional.md`（grafana/loki/tempo/pyroscope 四件，按 SPEC §10.1.0 必有字段逐字段表：display_name/role/tier/image/ports/depends_on/health_probe/config_files/data_dirs/effect_mode/环境变量；每字段出处三选一——compose 实物（带文件行号）/官方文档（tempo 3200、pyroscope 4040、grafana /api/health、loki /ready）/待核实（tempo+pyroscope 的 depends_on、config_files、data_dirs 与探活判定口径，禁写成已定）；与 DESIGN §16 关系及回填指引节）。
- DESIGN §16 追加回填指引段（计划 T9 明确授权的唯一 DESIGN 触点；追加式、既有判定口径零改动，git diff 可验）：tempo/pyroscope 端口官方文档值在部署实测前不进判定链，回填随 WP-04 部署模板定版执行。
- 种子口径零改动（16 件、categraf 单列不变）；version-baseline.md（外部 prep 产物）作版本基线参照引用。
- 素材出处实指：grafana/loki=源仓库 compose（docker-compose.yaml:81-97 / :204-213、docker-compose-logs.yml:5-17）+ config/grafana、config/loki 实物目录；tempo/pyroscope=官方文档（grafana.com docs，本包开工环境可查证）。
- 提交：T9 模板定版文档提交。
### T10 收尾自验与快照 ✅（2026-10-29，全部实跑留证）

- **浏览器全页复验**（vite preview :4173，/api 代理 18080；登录 admin）：登录页（401 前置+锁定提示文案）→ 链路图（登录态导航+登出按钮、演示横幅、节点 7/边 5 全「未知」置灰、数据时间显形）→ 组件库（**16 在库 + 2 设计扩展条目逐 key 核对全中**、扩展行显式标注与在库行区隔）→ 主机（mon-host-01 应装未装、未探测、标签、建档按钮；viewer 只读提示逻辑在）→ 部署向导四步全流程（勾 vmagent 连带 victoria-metrics → 版本空集知情页 → 选 mon-host-01 → 预览矩阵+计划哈希 `e08576c97020fc0c…`（与 curl 实测同参同哈希）+ digest_pending 拦截提示 + 无执行/建单入口）→ 审计（登录/用户/主机埋点行、diff_summary、admin 导出按钮）。
- **前端缺陷修正（复验中发现即修）**：App.tsx useAuth 会话校验只在挂载时跑一次——登录成功 navigate 后 Shell 守卫仍用旧 user=null 把用户弹回 /login。改为校验随导航路径重跑（`useEffect [check, location.pathname]`），复验通过。
- **SPEC 12 WP-02 验收五条汇总复测**（curl 原始输出留档，§逐条明细见 T4/T5/T6/T8 各节）：
  1. 无账号访问写接口被拒：无 token `POST /api/users`、`POST /api/hosts`、501 占位 `/api/devices`、`GET /api/audit-log` → 全部 **401** ✓
  2. 只读账号写接口 403：viewer 读 `/api/components` **200**、写 `POST /api/hosts` **403**、审计查询 **403** ✓（定版点 5 viewer 403 亦验）
  3. 空库首启强制两步：T5 清库实测全链（业务/审计/占位全 403 setup_required → 跳步 409 → 生成密钥 0600 → 管理员 201 → setup 三端点事后 403）✓；事后复验 setup/status=403 setup_completed
  4. 未纳管主机无法被部署计划引用：preview host=999（不存在）**422**、host=1（已退役）**422**、`POST /api/deploy-orders` **501** ✓
  5. 审计按人/对象/时间查到：actor=admin total=10；target_type=host&target_id=2 → [host_update, host_create]；时间窗过滤命中 6 行；CSV 导出行数 10 = 列表 total（同口径）✓
- **通用质量线**：`go build ./...` 与 `go vet ./...` 过（钉版工具链 GOTOOLCHAIN=local GOPROXY=off）；`npm run build`（tsc -b && vite build）过；data_time 语义回归复验四组 API 全部 data_time < generated_at（audit 域新增数据时刻同口径）；`/api/components/vmagent/versions` 空集 `[]`（禁 null 维持）；种子校验和 5c5ccc8d170e 未破坏、schema v3、demo_seeded=true（demo 与向导共存口径实况：演示数据照常入库、业务 API 曾被向导闸 403、走完即见）；演示打标与状态全「未知」延续；DESIGN.md 改动仅 T9 §16 追加段（git diff 可验）。
- **docs/PLACEHOLDERS.md 重生成**（与 GET /api/placeholders 投影一致）：总数 **60**（WP-01 完结 68 → WP-02 名下 8 条全部点亮；更正 T4 登记笔误：auth×3+users×4+audit×1 共 8 条减而非 67→61 的算术，实际 68→60）；按包分布 WP-03 20/WP-04 12/WP-05 4/WP-06 13/WP-07 3/WP-08 3/WP-10 3/WP-11 1/二期 1；本包新增点亮 9 条（audit export、setup×3、hosts 写×3、deploy-plans/preview）已注记于文件头。
- **审计表只增不改终验**：全库 grep 无 `UPDATE audit_log`/`DELETE FROM audit_log` 代码路径；API 面无审计写路由（触达 NoRoute 501 兜底）。
- 提交：T10 收尾自验与快照提交（WP-02 完结）。

**WP-02 完结。** 遗留与交接（下一包 WP-03 前置）：
- 0003 号已由 `0003_wp02_base.sql` 占用（B5 补列四字段）；**014 补遗五表落库时改号 0004_change014_inventory.sql**（T1 注记，待 014 消费包对齐其设计文档行）。
- masterkey 包（AES-GCM + DecryptWithAudit）与凭据引用校验已就位，WP-03 credentials.secret_enc 直接消费；credential_id 引用完整性校验在 hosts 写路径（422）。
- 计划哈希输入含「空版本计划」位——WP-04 落单时版本库补锁 digest 后哈希输入自然扩展，幂等键设计不受影响。
- 登录失败锁定为进程内计数（重启清零，经验值口径已标注）；若后续要求跨重启锁定，需 DESIGN §3.1 增字段后落 0004+ 迁移。
- 内部台账 为外部会话在盘产物（WP-02 未触碰、未纳入提交）。

## WP-03 进度（设备域与采集，含配置生成主链）

### 2026-10-29 开工登记（T1）✅

- 前置核实：WP-02 完结（T1–T10 收尾自验齐全，交接段已读：0003 编号让位结论、masterkey/凭据引用校验就位、deploy-plans/preview 只到计划生成）；钉版构建实测可用（go1.26.0，GOTOOLCHAIN=local、GOPROXY=off）。
- 执行批次登记：本批按配置生成主链推进 **T1→T2→T3→配置生成链前置最小集（T4/T5/T6/T8 各自的生成引擎消费面）→T13→T14→T16**；T4–T12 的完整功能面（设备/凭据/MIB/OID 树/向导/端口/批量各页与 CSV、任务化）与 T15 留后续批次（TASK.md「执行批次登记」节如实登记，验收不代收）。
- TASK.md 已重写为 WP-03 任务书（目标/不做/验收三样齐），八个开工定版点逐条落结论（详见 TASK.md 定版点表）：
  1. 生成引擎基准版本＝**snmp-exporter v0.31.0**（内部台账）；auth 组合支持矩阵随 T14 源码构建实测核对落盘；
  2. MIB 解析器：本批生成链按定版点 2 回退路径**最小范围**启用内置「MIB 语义登记表」（必采 41 对象 + 生成涉及表 INDEX/type，逐条标 RFC 出处）；gosmi 拉取实测与三项编译校验归 T7；
  3. 标准 RFC MIB 文本复制入 `backend/seed/mibs/`（来源=RFC 编号逐包登记）；
  4. v2c 错 community＝超时类（静默丢弃注记），「认证失败」仅来自 v3 USM 层报错；
  5. `GET /api/tasks/:id` 本批维持 501（无任务化长操作落码）；
  6. 错峰偏移按设备 ID 哈希在周期内计算，参数名按 vmagent v1.155.0 文档核对（核不上标待核）；
  7. 生成产物凭据引用记法定版 `cred://<credentials_id>[#<keyslot>]`，credential_bearing 元数据随行，DESIGN 末尾追加接缝注记；
  8. A9 按最保守处理（模板登记位随 T15、渲染/推送一行不写，时点留 PM 裁决）。
- 开工事实（2.1 前置）：本机 snmpd 靶机只配 v2c 只读 community（内部台账），v3_verifications 空集为合法开工状态；未批准扩展靶机 v3 用户前不虚构任何 v3 实测行。
- 提交：T1 开工登记提交。

### T2 数据层补齐 ✅（2026-10-29，0004–0006 三迁移实跑验证）

- 产出（backend/）：
  - `migrations/0004_change014_inventory.sql`——变更 014 五表（ip_addresses/racks/template_variables/device_config_templates/device_config_versions）+ hosts/devices 机架补列 + device_ports.mgmt_only，**内容=DESIGN §014.3 DDL 原文**；文件头注记编号让位（014.4 预留 0003 已被 WP-02 占用，改号 0004）。
  - `migrations/0005_mib_firmware_baselines.sql`——MIB—固件基线登记表（§3.3 草案转正式；doc_evidence/measured_evidence 两列记账 + measured_filled 待回填标记）。
  - `migrations/0006_wp03_configgen_target.sql`——**差异上报（§0.9，WP-02 0003 先例：以迁移为 schema 事实源+差异注记待 DESIGN 对齐）**：config_targets 重建为 instance_id 可空 + carrier 两值（component_instance | external_generation_target）。缺口成因：变更 014 定版 categraf「只生成、本体不在组件注册表」（components.yaml config_generation_targets），而 DESIGN §3.5 config_targets 以 component_instances.id 为唯一载体 → categraf 生成产物无合法 instance 可挂。config_versions 状态机不受影响。
  - `internal/model`——Device 扩展为 6.1.1 全列结构体（身份/采集/留底三组）；新增 Credential（掩码出参，secret_enc 禁出参）/CredentialWriteParams、V3Verification、OIDSelection、MibFirmwareBaseline、ConfigTarget（carrier 两值）/ConfigVersion；枚举集中定义：凭据 kind、v3 安全级别/认证/加密协议、巡检四类、采集失败六分类、OID 出处三选一、v3 结果、config_versions 九态与 origin、漂移四态、生成引擎四目标、轮询四档、基准版本常量、审计 target_type/action 扩值。
  - `internal/repo`——devices_read.go（6.1.1 全列扫描 + GetDeviceFull/ListDevicesFull，旧 GetDeviceByID/ListDevicesLite 委托同源）；credentials.go（加密写/掩码/改档/巡检结果落库+突变审计/引用查询；EncryptFn 注入避免 masterkey import 环）；devices_write.go（建档一律纳管未完成+unknown、改档字段级 diff、归属编辑三校验【主机已纳管/实例采集类/凭据 kind 匹配】、固件变更另落 firmware_change 审计）；v3verify.go（登记 CRUD 证据必填 + DeriveV3Status 只由登记表推导，无直写通道）；oidselections.go（device+module 整组替换 + 出处三列）；configgen.go（EnsureConfigTarget 载体两形态、CreateGeneratedVersion 幂等【同哈希返回既有版本】、版本单调递增、审计同事务）。
  - `backend/seed/mibs/`——标准 RFC MIB 文本 12 份复制入库（定版点 3：RFC1213/IF-MIB/SNMPv2-MIB/ENTITY-MIB/ENTITY-SENSOR-MIB/ENTITY-STATE-MIB+TC/HOST-RESOURCES-MIB/UPS-MIB/HCNUM-TC/SNMPv2-TC/SNMP-FRAMEWORK-MIB/BRIDGE-MIB，README 逐包登记 RFC 出处与 41 对象对应关系）；**LLDP-MIB 缺口如实登记**（本机 snmp-mibs-downloader 未含、镜像源实测 404/000 不可达），lldpRemTable 六列 OID 以 SPEC 6.3.5 原文照录为出处，文本缺口留 T7 补齐。
- 自验：`go build ./...` 与 `go vet` 过（钉版工具链）；迁移实跑 schema 3→**6**（0004/0005/0006 应用）、重放无报错无重复应用；实查五表+基线表在库、config_targets.instance_id notnull=0 且 carrier notnull=1；种子校验和 5c5ccc8d170e 未破坏；v3_verifications=0 行、mib_firmware_baselines=0 行——空集为合法状态。
- 提交：T2 数据层提交。

### T3 SNMP 客户端底座 internal/snmpx ✅（2026-10-29，靶机集成用例实跑全过）

- **新依赖变更说明（计划 §3.3 纪律）**：`github.com/gosnmp/gosnmp v1.47.0`（SNMP 客户端库，老平台同款先例）经 goproxy.cn 拉取实测成功（`GOPROXY=https://goproxy.cn,direct go get` → v1.47.0 + testify/yaml 测试依赖随 tidy 入缓存）；其后构建一律回 `GOPROXY=off` 离线通过。MIB 解析库（gosmi 等）本批未引入——按定版点 2，生成链消费内置 MIB 语义登记表，gosmi 拉取实测归 T7。
- 产出（backend/internal/snmpx/）：
  - `client.go`——GET/GETNEXT/Walk（BulkWalk）统一入口；Params{timeout/retries/max_repetitions/max_oids} 可配（缺省 timeout=2s 显著小于 60s 最低轮询档）；`ParamsForTier` GETBULK 分档默认值（核心≈50/其余≈25，文档级标注）；PDU 统一出参（OID 无前导点规范、类型按 gosnmp v1.47 真实解码类型归一 uint32/uint64/[]byte/string，禁盲断言）。
  - `auth.go`——凭据→会话参数注入：v2c community / v3 USM 全参数组；`WithModelCorrection` 逐型号登记修正（6.1.2.2 两级取值：档案基准 + 登记行 tested_params 非空键覆盖）；AES-192/256 的 Blumenthal/Reeder 变体差异注记（登记行记实测可用变体——正是逐型号登记存在的理由）；凭据值只驻内存、结构禁 fmt 打印（无 String 重载保护+SafeError 兜底）。
  - `classify.go`——巡检四类（ok/auth_failed/timeout_unreachable/view_no_data）+ 采集六分类（timeout/noSuchObject/auth_failed/view_blocked/tooBig/counter_abnormal）全平台共用一表；定版点 4 落实：「认证失败」仅来自 v3 USM 层报错（gosnmp ErrUnknownUsername/ErrWrongDigest/ErrDecryption/ErrUnknownEngineID/ErrNotInTimeWindow），v2c 错 community 如实归超时并附静默丢弃注记（V2CSilentDropNote）；isTimeout 判定=ErrMaxRetriesExceeded + os.ErrDeadlineExceeded + net.Error.Timeout() + 错误串含 "timeout"（gosnmp v1.47 无 ErrTimeout 常量，marshal.go 同款判定）。
  - `snmpx_test.go`——靶机集成用例（MIBUI_TESTBED=1 门禁，凭据从环境变量读入内存禁写死）。
- 靶机实测（原始输出留档，MIBUI_TESTBED=1 MIBUI_TESTBED_COMMUNITY=…**值不入档**）：
  - `GET sysUpTime.0` → `oid=1.3.6.1.2.1.1.3.0 type=TimeTicks int=1352228`（出值且类型正确，原始回包留底）；
  - `GET ifHCInOctets.2` → `type=Counter64 uint=1013772018`（64 位计数器在）；
  - 错 community → **timeout_unreachable**（1.0s，注记「v2c 静默丢弃，与不可达不可区分」；错误串脱敏验证无凭据）；
  - 非监听端口 → timeout_unreachable（testbed §3.6 行为一致）；
  - walk ifName 单列 → 6 行（lo/ens33/ens37/docker0/br-ea939ba0494a/tailscale0，与 testbed §3.4 完全一致；子树 walk 非整树）。
- `go build ./...`、`go vet ./...` 过（钉版工具链）。
- 提交：T3 SNMP 底座提交。

### 配置生成链前置最小集（T4/T5/T6/T8 各自生成引擎消费面）✅（2026-10-29，全链 curl 实测）

- 范围声明（TASK「执行批次登记」兑现）：本节只落生成引擎消费所需的最小后端面，T4–T6/T8 完整功能面（各页面/CSV/向导/任务化）留后续批次，验收不代收。
- 产出（backend/internal/api/）：devices.go（GET/GET:id/POST/PUT:id 最小集：建档一律纳管未完成+unknown、v3_verify_status 读侧推导+待验证注记、重复 mgmt_ip 422）；credentials.go（GET/POST/PUT:id 掩码出参 + POST /api/credentials/:id/check 巡检【单 GET sysUpTime.0、四类分类入库、突变落 credential_check_flap 审计、错峰注记、只记分类不记值】）；v3verify.go（GET/POST /api/v3-verifications，证据引用必填）；oidselections.go（GET/POST /api/oid-selections，出处三列随行）。
- 路由翻位：占位 60→**46**（devices×4、credentials×3、oid-selections POST、configgen POST 共 9 条点亮；新增点亮路由 8 条——check 巡检、v3-verifications×2、oid-selections GET、config-targets/versions 读侧三条+diff 预览【§4.5 同契约，WP-06 12 条的读侧由 T13 提前点亮、draft 编辑/dispatch/收编/回滚仍 501】）。
- 种子：SeedDemo 增 [演示] telegraf 实例（pull 侧，:9273 缺省口径）——wp03-plan §3.2.5「演示实例在库可作采集归属合法引用对象」口径，状态 unknown。
- 实测留证（/tmp/wp03-evidence/）：viewer 写 credentials/configgen **403**；建档→cred 掩码 `mi●●●o(len=8)`+read_only=true；v3 档案口令槽位 `secret_enc#auth/#priv`（明文即刻丢弃）；重复 mgmt_ip **422**；引用不存在凭据 **422**；归属非采集类实例（vmalert）**422**「category=alert 不可作采集归属」；巡检 `classification=ok, uptime_ticks=1531114`（真实出值，走 DecryptWithAudit）。
- 自验：`go build`/`go vet` 过。

### T13 配置生成引擎（四目标 + 生成前校验 + diff 预览 + config_versions 对接）✅（2026-10-29，四引擎全链 curl 实测）

- 产出（backend/internal/service/configgen/ 新包）：
  - `mibsem.go`——内置 MIB 语义登记表（定版点 2 回退路径最小范围）：必采 41 对象模块化组织（system_poll/system_assets/if_mib〔ifXTable+ifTable 双表 INDEX=ifIndex〕/entity_health/entity_assets/lldp_neighbor〔多段复合索引〕/ups），逐条标 RFC/标准出处（lldp 按 SPEC 6.3.5 照录+文本缺口注记）；大表黑名单表定义（ipRoute/ipNetToMedia/ipAddr/dot1dTpFdb/dot1qTpFdb，兼多段索引自检数据源）；6.3.4 四档×设备档次周期映射。
  - `index.go`——索引拼接按 MIB INDEX 定义逐段编码（整型/变长 OctetString 长度前缀/定长无前缀/IpAddress 四字节逐段/缺段硬失败——6.3.6.5「按模板字符串凑数不许过审」）。
  - `collectdefaults.go`——默认集与开销账（6.3.4 算法：报文数≈实例总数÷max-rep；定义数上限 60/单实例 200 台预算提示；设计假设显式标注）+ 设备哈希错峰偏移。
  - `plan.go`——设备计划构建：勾选集∪默认集聚合、**④pending OID 拦死**（点名+无活口）、**⑤黑名单护栏**（大表/整树 walk/文本轮询化，登记表外勾选逐条显形——黑名单 OID 点名拦截、未知 OID 拒绝禁编造语义）、v3 逐型号登记修正（tested_params 键位覆盖）、凭据引用记法计划（**无任何明文**）。
  - `engine.go`——四引擎编排与目标解析（载体两形态：component_instance 逐引擎匹配组件 key / external_generation_target〔categraf，0006 差异口径〕）；validation_result={checks:[五项 P0 可做项], artifact:{模块清单/auths/设备偏移/credential_bearing/tag_contract}}；生成永远 status=generated 新 draft。
  - `snmpyml.go`——snmp.yml 组装（表 walk 段/标量 get 段/metrics 含 indexes+enum_values+lookups 内嵌〔ifName 补标签 drop_source_indexes〕）；auths 按凭据档案生成（v2c community=cred://N；v3 security_level/username/auth_protocol/password=cred://N#auth/priv_password=cred://N#priv/context_name）；**协议记法映射**（平台 SHA-256→导出器 SHA256、AES-128→AES，v0.31.0 config.go 源码实测核对）；**auth 组合支持矩阵+换版联动复核规则层**（CheckVersionCompat：矩阵内组合逐格核对、未登记版本拦截提示重定版——6.4.2.4）。
  - `vmagent.go`——scrape only（无任何 SNMP 参数混入）：每设备每周期组一个 scrape_config；**标签契约 6.3.2 固定落位**（device_id/module/collector_instance）；scrape_interval 按四档+**scrape_offset 错峰**（定版点 6：参数名经 docs.victoriametrics.com/vmagent 官方文档核对）；snmp_exporter prober relabel 链（__param_target/instance/__address__=exporter 端点〔实例宿主+组件登记端口〕）。
  - `telegraf.go`/`categraf.go`——双模 data_mode 两型（pull=prometheus_client :9273 缺省注记/push=outputs.http prometheusremotewrite + **push 来源标签未定型显式注记**〔DESIGN §9，tag_contract=pending_verification〕）；结构照老平台 F23/F24 口径参照、实现重写；v3 记法映射；categraf 载体=external_generation_target。
  - `diff.go`——module 粒度 diff（added/removed/changed 模块+逐 OID 增删）+ **③删 OID 显形**（将停止采集清单+受影响设备数）+ expected_sample_delta（勾选感知估算，8.2 步三对账依据）。
- 产出（backend/internal/api/configgen.go）：POST /api/configgen；config-targets/versions 读侧三条+diff 预览（§4.5 同契约）；dispatch=显式 501（与 WP-04 交割凭据，路由与占位登记去重）。
- 单测（configgen_test.go，8 项全过）：多段复合索引自检样例（FDB「3.0.26.43.60.77.94」定长无前缀/ARP「2.192.168.1.10」IpAddress 逐段/变长段长度前缀/缺段硬失败）、黑名单拦截、auth 记法映射与矩阵外拦截、登记表 ≥41 核验、开销账 6.3.4 算法、偏移确定性。
- 全链 curl 实测（原始输出 /tmp/wp03-evidence/，四产物全文在档）：
  - **四引擎各出一份对 testbed 设备的产物**：snmp.yml（v1，5 模块 18 定义，auths.cred_1=cred://1）、vmagent scrape（job snmp-dev-2-300s，labels 三标签+scrape_offset 47s）、telegraf.conf（pull 型）、categraf snmp.toml（external 载体 conf/input.snmp/snmp.toml）——全部落 config_versions **status=generated 新 draft**（同内容幂等返回既有版本）。
  - **拦截实测**：pending OID **422**（点名 1.3.6.1.4.1.9999.1.1）；FDB 黑名单勾选 **422**（点名 dot1dTpFdbTable+6.3.4 依据）；vmagent 缺实例（999）**422**；非采集类实例归属 **422**。
  - **diff 预览**：勾选加 ifAdminStatus 重生成 → changed_modules=[(if_mib, added=[1.3.6.1.2.1.2.2.1.7])]（module 粒度+逐 OID）。
  - **v3 无登记链（2.1 验收形态）**：v3 设备推导 v3_verify_status=**pending**（读侧推导+待验证注记）；生成产物 auths[0].v3_status=pending、content 含「[待验证标红]…禁默认下发」注释、口令全为 cred://2#auth/#priv 引用记法（grep 零明文）。
  - **凭据明文 grep 零命中**：四产物+platform.db+server.log 全部未命中（凭据值只存在于建档请求一次性内存）。
  - **dispatch 恒 501**：`POST /api/config-versions/1/dispatch` → 501 {planned: WP-04}（交割凭据留证）。
  - credential_bearing=true 全部产物正确标注（0600 落盘判定依据随行）。
- 提交：前置最小集 + T13 生成引擎提交。

### T14 生成产物测试靶机验证链 ✅（2026-10-29，snmp-exporter v0.31.0 真实试加载+抓取通过）

- **executer**：`backend/cmd/selfcheck`（读库生成 draft → masterkey DecryptWithAudit 内存回填 → 物化 0600 临时文件 → snmpx 逐 OID 干跑 → v0.31.0 真实试加载抓取 → 负向用例 → 索引实测 → 开销账回填 → 证据 JSON）；物化文件用后即删（-keep 仅供结构校验复用）。
- **exporter v0.31.0 构建**（T14 best-effort 实测达成）：goproxy.cn 拉取模块源码 `github.com/prometheus/snmp_exporter@v0.31.0` → `go build`（禁 Docker 镜像）→ 真实试加载生成产物 + 对靶机抓取 HTTP 200。
- 验证结果（docs/CONFIGGEN-TESTBED.md 逐项原始输出）：
  1. **干跑**：5/5 模块 walk/get OID 集对靶机 100% 执行完成——ifTable 132 行/ifXTable 108 行（与 testbed §3.4 完全一致）、sysUpTime=TimeTicks、ifHC*=Counter64、枚举值域核对；entity/health 三表 0 行=靶机未实现该 MIB 域（空子树如实注记，非遗漏）。
  2. **真实试加载+抓取**：`GET /snmp?module=if_mib&auth=cred_1&target=127.0.0.1` → 样本行 35、`snmp_scrape_pdus_returned=240`；`ifHCInOctets{ifIndex="2",ifName="ens33"} 1.055450359e+09`（量级与 testbed §3.5 文档时点一致）；ifName 关联键以 DisplayString 标签呈现；EnumAsStateSet 状态带形态（`ifAdminStatus{ifAdminStatus="down",ifIndex="1"} 0`）。
  3. **负向 4/4**：错 community→timeout_unreachable（静默丢弃注记）、停 snmpd→超时、重启恢复→ok（testbed §4 授权工作流已还原）、无监听端口→超时不可达。
  4. **索引自检**：ifTable 单段实测（walk 首行实例后缀=1）+ 多段复合索引单测（FDB `3.0.26.43.60.77.94` 定长无前缀 / ARP `2.192.168.1.10` IpAddress 逐段）。
  5. **开销账回填**：testbed 6 接口每轮 35 样本行 vs 设计假设 500/台——差异注记落档，真机纳管后按档案回填。
- **结构校验发现即修（在途三处 v0.31.0 格式差异，均复验通过）**：① help 行引号外缀 OID 为非法 YAML；② lookups 误用 generator 输入语法（source_indexes/lookup 被导出器静默丢弃）→ 改导出器最终格式（labels=源索引列表/labelname/oid，collector.go 实测语义）；③ 平台字典 enum 类型导出侧无此类型 → 映射 EnumAsStateSet（状态带语义）+ OctetString 关联键 lookup 标 DisplayString（否则渲染 0x 十六进制）；连带「关联键必采」修正（表有勾选列即强制纳入 ifName 作 lookup——6.3.5 B 组口径）。
- 结构校验器：/tmp/yamlcheck（独立模块引 snmp_exporter v0.31.0 config 包，UnmarshalStrict 复核生成产物——不入平台依赖）。
- 缺口如实登记：v3 全链未在本靶机验证（无 v3 用户，2.1 禁虚构实测）；vmagent/telegraf/categraf 结构校验+同源 OID 干跑兜底（本体试跑随 WP-04）；exporter 源码构建版本号串为空（无 git 元数据），部署期 digest 锁定不豁免。
- 提交：T14 靶机验证链提交（含 selfcheck 执行器与 docs/CONFIGGEN-TESTBED.md）。

### T13 前端 ConfigGenPage ✅（2026-10-29，浏览器实测全链）

- 产出（frontend/）：`src/pages/ConfigGenPage.tsx`（引擎/设备/目标实例三选择 + 生成（draft）按钮 + 凭据巡检按钮；结果区呈现 8.3 校验行/模块清单〔定义数+周期〕/凭据引用与 credential_bearing/错峰偏移/开销账〔超预算 ⚠〕/diff module 粒度〔新增+移除 OID 显形〕/产物全文折叠视图〔cred:// 引用记法〕/引擎随行注记；config_targets 只读表〔external_generation_target 载体如实标注〕；viewer 只读横幅；**无任何下发入口**）；client.ts 契约类型（GenEngine/GenRequest/GenResult/GenArtifact/GenDiff/ConfigTargetOut/checkCredential 等，对齐后端出参）；App.tsx 导航「配置」翻位 ready + 路由 /config；页头与未实现提示文案更新为 WP-03 口径。
- **浏览器实测发现即修（后端两处出参缺陷）**：① devices 全列出参对 NULL data_mode/site 扫描报错 → deviceFullCols 补 COALESCE（演示设备早期行为 NULL）；② dataTimeOf 对无 updated_at/created_at 列的表（oid_selections/device_ports）报错 → 逐表 PRAGMA 列探测（缺失列跳过）。
- 浏览器全页复验（vite preview :4173，登录 admin）：/config 页渲染（引擎四选项/设备三台/目标实例四载体）、选 testbed-snmpd 点生成 → **新 draft 已落版本**（版本 #11，id=14，checks 五项 pass、模块清单、cred_1 凭据引用、offset=47s、开销账 29 定义≈106 实例在预算内）+ 产物全文 cred:// 记法呈现；`npm run build` 过。
- 提交：T13 前端提交（含浏览器验证发现的后端出参修复）。

### T16 收尾自验与快照（本批次=配置生成主链）✅（2026-10-29）

- **docs/PLACEHOLDERS.md 重投影**：与 `GET /api/placeholders` 投影逐条一致（脚本核验 api 46 = doc 46，(method,path) 集合相等）；总数 60→**46**（本批次点亮 14：devices×4、credentials×3、oid-selections POST、configgen POST、WP-06 读侧四条提前点亮；新增点亮 8 条路由不在占位表：check 巡检、v3-verifications×2、oid-selections GET、diff 预览）；按包分布 WP-03 11/WP-04 12/WP-05 4/WP-06 8/WP-07 3/WP-08 3/WP-10 3/WP-11 1/二期 1；dispatch 由显式 501 路由承接（WP-04 点亮权，交割凭据 curl 在档）。
- **DESIGN.md 追加 §18 接缝注记**（追加式，git diff 仅 +33 行零删改）：18.1 凭据引用记法 `cred://<id>[#<keyslot>]` 与 credential_bearing→0600 口径（定版点 7 落 DESIGN 义务兑现）；18.2 0006 载体形态差异上报（interim 口径待 PM 对齐）；18.3 导出器记法映射（enum→EnumAsStateSet 等，T14 实测核对）。
- **通用质量线实跑**：
  - `go build ./...` 与 `go vet ./...` 过（钉版工具链 GOTOOLCHAIN=local GOPROXY=off）；`npm run build` 过（tsc -b && vite build）。
  - 迁移可重复执行：本批次内多次清库/重启重放（0001–0006 全链，schema 3→6 稳定）；种子校验和 5c5ccc8d170e 未破坏、demo_seeded=true。
  - 未点亮接口 501 抽验 6 条（DELETE devices / oid-tree / oid-test / config drafts / deploy-orders / tasks:id）全 501 + 统一错误结构。
  - data_time 语义回归：components/hosts/devices 出参 data_time（底层数据时刻）≠ generated_at（响应时刻）。
  - 演示打标延续：设备清单 [演示] demo-switch-01 demo=true，状态集合 {unknown}（未知不涂绿）。
  - **014.2 禁令 grep 证据**：全库 `text/template` 0 命中、`template.New/.Execute` 0 命中（模板只登记不渲染——本批连 T15 CRUD 都未落，五表结构经 0004 迁移就位）。
  - audit 只增不改：`UPDATE/DELETE FROM audit_log` 0 命中。
- **SPEC 12 WP-03 验收对照（本批次覆盖范围如实声明）**：本批次只覆盖配置生成主链（范围第 11 项 = T13/T14 + 其消费面最小集）；第 1–9 项（设备管理页/凭据页/向导七步/OID 树页/实测/端口/批量）与第 12 项（T15 模板 CRUD）**未完成**，整包验收条件（七步缺步清单/改档案全网生效/单点 OID 实测/端口真实时间/批量护栏）留后续批次——TASK.md「执行批次登记」与上文各节已逐项登记。
- 遗留与交接（WP-03 后续批次 / WP-04 前置）：
  1. **T4–T12/T15 完整功能面**：凭据巡检页与轮换四步状态化、设备页+CSV、MIB 包管理（gosmi 拉取实测+三项编译校验）、OID 树/推荐/勾选页、七步向导、OID 实测、端口视图、批量动作（须在 T10 验收后开工）、模板资产 CRUD。
  2. **0006 差异上报待裁决**：config_targets 载体两值形态（DESIGN §18.2 interim），PM 裁决后对齐 §3.5 或回改。
  3. **WP-04 交割**：生成产物=cred:// 引用记法 drafts（config_versions status=generated）；通道层注入真实值+0600 落盘+diff 闸四+8.2 三步终判；dispatch 端点点亮权在 WP-04（501 证据在档）。
  4. **v3 全链**：v3_verifications 空集合法；扩展靶机 v3 用户须用户明示批准（未批准不虚构实测行）；登记链 API 已就位（证据引用必填）。
  5. LLDP-MIB 文本缺口（seed/mibs/README.md 登记留 T7 补齐）；vmagent/telegraf/categraf 本体真跑随 WP-04。
- 提交：T16 收尾快照提交。

### 2026-10-29 前端页面批次二（设备页 / 主机详情页 / 部署中心骨架）✅（2026-10-29，preview 浏览器逐页实测）

- 范围与口径：按指令落三页——设备管理页（A10 消费面）、主机详情页、部署中心页骨架；UI 契约权威=**SPEC §五（前端规格）** 5.1/5.2/5.4 + 既有 WP-02 页面约定（指令原文写「DESIGN.md section 5」，DESIGN §5 实为健康判定口径落库章，前端规格在 SPEC §五——按 SPEC §五执行，此处如实注记差异）。**backend/ 与 SPEC.md 零改动**（本批次提交只动 frontend/，收尾条动本文件）。
- 产出（frontend/，全走真 API，无硬编码节点/边/清单；演示数据 [演示] chip 双打标；状态一律按 API 原样灰显不涂绿；空态 available/reason/数据时间三件套）：
  - `pages/DevicesPage.tsx` + `api/client.ts` 设备域契约扩展：列表（全档案 6.1.1 列）+ 详情展开（GET /api/devices/:id 懒加载：sysObjectID/sysDescr/序列号/分组/Trap/MIB 匹配/纳管缺失步骤/v3 验证状态+待验证注记/OID 勾选集表，空集如实注记）+ 建档/改档表单（name/mgmt_ip 必填客户端预检；凭据/主机/采集器实例三引用下拉——实例选项按 6.3.3 判定口径前端过滤〔category=snmp ∨ data_mode_applies=1〕、与后端 422 权威一致；引用字段置空不改现值的最小集语义显形）+ 客户端过滤 + 501 如实注记（DELETE 设备/分组管理/CSV 导入导出/OID 实测/批量动作不做假入口）。
  - `pages/HostDetailPage.tsx`（/hosts/:id）：身份档案/探测与可达性（Docker/磁盘一期无探测显「未探测」）/Agent 徽标与应装未装/在库实例表（探活、容器、状态原样）；404 诚实态+返回链接；「在链路图中打开」= DrillContext 深链（?anchor_kind=host&anchor_id=N）；「改档」= /hosts?edit=N 深链回填列表页表单（表单实现仍只一份）；口令类凭据不出参注记。
  - `pages/DeployCenterPage.tsx`（/deploy-center，骨架）：①部署订单区=真调 GET /api/deploy-orders，**501 如实呈现**（EmptyState 载 code=not_implemented + planned=WP-04 + 「不伪造订单数据」；接口点亮后同路径渲染真订单，DeployOrderOut 类型按 DESIGN §3.4 DDL 先行——WP-04 T2 已落 deploy repo 层，点亮即用）；②计划预览区=「preview 不落库故无历史计划可查」如实说明 + 部署向导入口（本页无任何执行/建单入口）；③配置产物与下发位=GET /api/config-targets 读侧投影（active_version_id「尚无 active」/drift_status「从未下发」如实；dispatch 501 归 WP-04 注记；生成入口链接）。
  - `App.tsx`：导航「设备」翻位 ready、新增「部署中心」项、三路由接线（/devices、/hosts/:id、/deploy-center）、品牌注记 WP-02→WP-03；`HostsPage.tsx` 增 ?edit= 深链回填；`styles.css` 增 `.empty-state-box`（EmptyState 为 absolute 定位、原只服务图画布容器，文档流页面需 relative 父盒——共用组件实现仍只一份，浏览器实测发现即修）。
- 自验（每页 `npm run build` 过 + vite preview :4173 浏览器实测，admin 登录态）：
  - 设备页：演示设备行（[演示] chip、状态「未知」灰、纳管未完成黄、接入·300s）；详情展开六组档案字段与 OID 勾选集空态如实；建档表单三引用下拉真实数据（采集类实例过滤结果=snmp-exporter/telegraf 两项）；**重复 mgmt_ip 提交 → 表单内诚实呈现后端 422 原文**（UNIQUE constraint failed: devices.mgmt_ip——用负向用例验证写链路，未向库中造设备）；501 注记齐全。
  - 主机详情页：/hosts/1 全档案+Agent 未装+6 实例全「未知」；/hosts/999 → 「主机不存在」+返回；?edit=1 → 列表页表单回填且 URL 清参。
  - 部署中心页：订单区 501 诚实态（实测响应原文呈现）；计划区入口与说明；config_targets 空态（数据时间「—（无数据）」）；empty-state 定位缺陷修复后截图复验布局正常。
  - 回归：链路图/主机/组件库/部署向导/配置生成/审计导航与页头全部正常（8 页面 marker 逐一核对）。
- 环境事实（如实登记）：本批次中途平台库被并行 WP-04 会话重建（schema 6→7、master.key 再生成、旧会话全部失效——浏览器令牌随之换用 /tmp/wp04-token；/tmp/apitest 另有并行测试实例）；设备/凭据等旧实测数据随旧库消失，本页一切出参以当前 API 实测为准。**注册表观察项（非本页缺陷）**：当前 components 登记 vmagent data_mode_applies=0 → 按后端 422 规则（category=snmp ∨ dma=1）vmagent 实例不可作采集归属，前端选项列表与该权威一致；若注册表后续改判 vmagent 双模位，选项自动随之，登记待注册表归属方对齐。
- 遗留与交接：①部署中心两处表格渲染分支（订单表/config-targets 表）当前只有 501/空态两条路径浏览器实测，数据路径为 tsc 静态覆盖，待 WP-04/WP-06 点亮后随其复验；②T4–T12/T15 完整功能面（凭据页/CSV/七步向导/OID 树/实测/端口/批量/模板 CRUD）范围不变，见 T16 遗留清单；③v3 设备行渲染路径（v3_verify_status+待验证注记）已按 deviceOut 契约实现，当前库无 v3 设备（空集合法），未浏览器实测该行。
- 提交：6c8031d（设备页+契约）/ ee760b7（主机详情页+?edit）/ 99475c9（部署中心+路由+empty-state-box）/ 本条（PROGRESS 登记）。

## WP-04 进度（部署与下发闭环——本批：部署引擎主链）

### 2026-10-29 开工登记（T1）✅

- 前置核实：WP-02/WP-03 完结；钉版构建可用（go1.26.0，GOTOOLCHAIN=local、GOPROXY=off）；x/crypto v0.48.0 已是直接依赖（ssh 包在模块缓存，零新下载）；T14 源码构建的 snmp_exporter v0.31.0 二进制在盘（/tmp/snmp_exporter-0.31.0/，sha256 2158a94d…003 在案）——作为本机真实部署的产物（本机 Docker daemon 29.1.3 在跑但按 SPEC 13.1 禁拉/禁建镜像，且沙箱不可达 Docker Hub，digest 锁定不可为）。
- TASK.md 已重写为 WP-04 任务书（目标/不做/验收三样齐），八个开工定版点逐条落结论（详见 TASK.md 定版点表）。两处 SPEC 文面差异如实登记（不自行改判）：
  1. SPEC 10.2.2「部署预检」表实为 **6 行**（用户口径「五项预检」；按 6 项全落，SPEC 为准）；
  2. SPEC 10.2.3「五阶段标记」后列 **6 个阶段名**（预检→拉取/载入镜像→渲染配置→起停容器→健康检查→数据验证）；步骤 stage 按 6 阶段名全落。
- 本批范围裁剪（按指令）：部署订单写 API + 订单—步骤状态机（partial_failed 终态 + 检查点续装）+ SSH HostChannel（localhost 执行）+ 计划哈希幂等 + 并发上限 3 + 部署预检 + 本机 dry-run/真实部署验证。**禁向真实网络设备部署**。WP-04 其余项（dispatch 三闸链/B4 任务中心/B11/B17/B7/B6 升级卸载/回滚端点/SSE/前端控制台）维持 501 或后续批次，逐项登记不代收。
- 提交：T1 开工登记提交。

### T2 数据层 ✅（2026-10-29，迁移 6→7 实跑）

- 产出：`migrations/0007_wp04_deploy.sql`（hosts.host_key_fingerprint 补列；**差异上报（§0.9，0003 先例）**：DESIGN §3.2 hosts DDL 无指纹列，SPEC 10.4.2 为最高口径，以迁移为 schema 事实源、DESIGN 对齐待复审）；`model/deploy.go`（订单七态/步骤五态/主机行状态/失败五分类/六阶段标记/LegalOrderTransition 合法迁移表/OrderTargetPlan+ArtifactRef+ConfigPayloadRef+HostRun+PreflightItem）；`repo/deploy.go`（CreateOrder 幂等键=计划哈希含并发竞态兜底/TransitionOrder 状态机守卫/ResumeReset 检查点续装复位/ListOrders/OrdersDataTime/UpsertInstanceForDeploy）；凭据 kind=device_config_ssh 放开（SSH 私钥档案，secret=OpenSSH PEM）；主机写路径指纹登记（HostKeyFingerprint 参数+diff 审计+出参）。
- 自验：build/vet 过；清库重启迁移 1–7 全链 schema 7；`/api/hosts` 出参指纹字段在（未登记 null）；PUT 指纹登记 200+审计 diff。
- 提交：T2 数据层提交。
- 并行会话注记：本批次与 WP-03 前端批次并行在盘——其 PROGRESS 登记「平台库被并行 WP-04 会话重建（schema 6→7）」即本会话 T2 清库重启；其 DeployCenterPage 骨架按「501 如实呈现、点亮即用」设计，与本批 deploy-orders 点亮天然衔接。

### T3 HostChannel（internal/sshx）✅（2026-10-29，白名单单测先行、靶机用例随 T6）

- 产出：`channel.go`（HostChannel 接口五能力定版：Probe/Run[超时+输出上限+sudo 白名单闸]/PutFile[远端临时文件+原子改名]/FetchFile[只读限长]/RemoteHash[sha256sum 对账]；DialConfig 凭据只驻内存+ErrorKind 七类失败分类映射 10.4.4）；`ssh.go`（x/crypto/ssh 实现：指纹强制比对——未登记拒连、不符立即断开、无「本次信任」路径；连接池复用+keepalive；shellQuote 防注入；错误文案脱敏）；`sudo_whitelist.go`（命令级白名单，绝对路径+参数前缀匹配，禁 ALL——10.4.2 两通道共用一份定义的平台侧落点）；`sshx_test.go`（MIBUI_SSH_TESTBED 门禁集成用例+白名单单测）。
- 依赖说明：x/crypto v0.48.0 已在依赖（WP-02 bcrypt 引入），ssh 包零新下载。
- 提交：T3 HostChannel 提交。

### T4/T5 部署服务层与 API 点亮 ✅（2026-10-29，占位 46→43）

- 产出（`internal/service/deploy/`）：`plan.go`（PlanResolver 自 WP-02 preview handler 抽取共用——依赖闭包拓扑序/主机校验 422/计划哈希；**哈希输入按 WP-02 交接注记自然扩展**：计划含产物/配置包时 {artifacts:{key:sha256},configs:{key:version_id}} 进哈希原文，preview 无产物逐字节兼容 WP-02 基线[实测 order4 同计划幂等回放=哈希未漂移]；ValidateArtifact 产物根目录护栏[Clean 归一化防穿越]+sha256 实算）；`preflight.go`（SPEC 10.2.2 六项全经通道远端实测：通道+指纹/df 磁盘 80 告警 90 停+预留估算/ss 端口[已知冲突对登记]/date 时钟 5s 告警 60s 停/docker 运行时[支持矩阵待核不进判定链]）；`steps.go`（预检+每组件五步骨架，stage 六阶段；步骤→失败五分类映射[渲染配置失败折叠进 container_start_failed 的解释性映射已登记]）；`engine.go`（执行引擎：订单—步骤状态机迁移守卫/检查点续装 Resume 同订单/单台停余机续/整单 succeeded|partial_failed|failed 聚合/并发信号量 3 硬顶 5/主机错峰 1s/可重试失败 5s→15s→45s 三档/启动对账 ReconcileInterrupted[重启遗留单如实判失败+检查点保留]/实例回写 execute 成功台/finish 审计）；`creds.go`（cred:// 通道层回填——DecryptWithAudit 强制审计、残留即拒、计数出参无值）。
- 产出（api）：deploy-orders 四条点亮（POST 建单幂等/GET 列表/GET 详情含步骤摘要与预检回执/POST resume）；占位登记 46→**43**（rollback 维持 501；dispatch 维持 501）；preview 出参形状不变（共用解析器）。
- 自验（curl 实测）：幂等回放 200 同单不产生第二行；同计划异执行模式 409（含产物计划实测）；未纳管主机 422；upgrade 422 未点亮；resume 202 终态复归 running；dispatch/rollback 501 维持；预检失败链（demo 主机不可达→env_preflight_failed→整单 failed）步骤级回执齐全。
- 提交：T4/T5 提交。

### T6 本机靶机准备 + dry-run 全链 ✅（2026-10-29，系统侧变更逐条留痕）

- 系统侧（工作区外最小变更，全部可逆，详见 **内部台账**）：mibdeploy 专用部署账户（docker 组）；`/etc/sudoers.d/mibui-testbed` 命令级白名单（仅 systemctl start/stop/restart mibui-*，与 sshx.DefaultWhitelist 同源）；部署根 /opt/mibui-testbed（mibdeploy 属主）；部署密钥对（公钥入 authorized_keys，私钥经 API 注册凭据档案 id=1 密文 + 0600 测试副本供门禁用例）；主机 local-testbed-01（id=2）指纹登记 `SHA256:fODCM/jkc9+cFKEisTV/36k3/g49AUa7xL1VsMpXAIs`。
- **实测发现即修四处**：① x/crypto 默认主机密钥算法偏好 ecdsa，与 `ssh-keyscan -t ed25519` 登记指纹错位（多 host key 主机上比对必偏）→ DialConfig 默认限定 ssh-ed25519；② ResumeReset 原只复位 failed/running——失败级联 skipped 步骤不重跑导致「假成功」→ 复位（设计性 data_verify 跳过除外，重跑再推导）；③ 预检 ss 落位发行版差异（Ubuntu 24.04 在 /usr/bin）→ 远端 PATH 解析；④ SSH 凭据出参误标 read_only=true → kind 区分。
- sshx 靶机用例 4/4 过：探测+命令执行（回显/非零分类/超时分类/输出上限截断）、投递+0600 权限实测+远端哈希+拉取对账、指纹纪律（未登记拒连/错指纹立即断开）、sudo 白名单闸。
- dry-run 全链（host2）：预检 6/6 真值 pass（disk 78% 如实回显/时钟 0ms/docker 29.1.3）；预检步骤 succeeded+检查点，副作用步骤设计性 skipped（不冒充成功）；依赖连带（telegraf→auto victoria-metrics 拓扑序）；审计 create/resume/finish 埋点齐。
- 提交：T6 提交（含 内部台账）。

### T7 localhost 真实部署全链 ✅（2026-10-29，平台首次真部署落地本机靶机）

- 前置链：SNMP 凭据 local-snmpd-ro（id=3，mibui-ro）→ 设备 local-snmpd-target（id=2，127.0.0.1:161）→ 采集归属 PUT（host1+实例3 载体，WP-03 三校验路径）→ OID 勾选集三模块（source=rfc/verified）→ `POST /api/configgen` snmp_yml → **config_versions v1（id=1，cred://3 引用 2 处，credential_bearing）**——WP-03 生成链与 WP-04 通道层接缝首次实跑。产物入库 `data/deploy-artifacts/snmp-exporter-v0.31.0`（sha256 2158a94d…003 与 T14 构建一致）；`/etc/systemd/system/mibui-snmp-exporter.service` 管理员一次性预置（服务启停走 mibdeploy sudo 白名单，内部台账 §1.5 留痕）。
- **双主机 partial_failed→修复→检查点续装实测**：注入主机 host3（端口 2222 关闭态）+host2 dry-run 订单 → host2 succeeded（检查点落）、host3 预检 connect_failed → **整单 partial_failed（单台停、余机续、已成功主机不回滚）**；PUT 修复 host3 端口 22 → resume 同订单 202 → host3 重跑 succeeded → **整单 succeeded；host2 步骤时间戳逐位一致=未重跑（检查点证据 /tmp/wp04-host2-*.txt）**。
- **真实部署单（order 8，execute）**：预检 6/6 真值 → 产物投递（远端哈希对账通过，/opt/mibui-testbed/bin/snmp-exporter/component-binary 0755）→ 配置落盘（cred:// 回填 cred_refs_replaced=1，`-rw-------` 0600 实测，content_sha256 在案）→ `sudo -n systemctl start mibui-snmp-exporter.service`（白名单内）+ is-active 复核 → 健康检查（**basis=health_probe verified=false → 已登记 fallback：TCP+GET /metrics 200，内部台账 #9 口径**，http_code=200）→ data_verify 如实 skipped。独立复核（引擎自证之外）：`ss` 9116 LISTEN、journal 启动日志、0600 属主 mibdeploy、配置内 community 真实值在且 cred:// 残留仅头注记行。
- 采集面抽查（非闸、留证）：`/snmp?module=if_mib&auth=cred_3&target=127.0.0.1` → **ifHCInOctets 6 行真值**（部署的 exporter 以回填后 community 对本机 snmpd 采到数）；实例回写 host2 snmp-exporter status=running（**实测发现即修**：UpsertInstanceForDeploy INSERT 12 列 9 占位符错位——modernc 驱动 NumInput=-1 不校验参数数、静默错绑致 created_at='running' 坏行；修正 SQL+修复坏行后复核通过）；execute 同计划幂等回放复核（不重复部署）。
- **上游偏差上报（WP-03 生成链，禁下游掩盖）**：生成 snmp.yml 标量段 `get: 1.3.6.1.2.1.1.3` 缺实例后缀 `.0`——snmp_exporter v0.31.0 源码实证 GET 按 OID 原文逐字发送（collector.go:149 `snmp.Get(getOids)` 无后缀拼补），对象级 GET 返回 noSuchInstance → `snmp_scrape_pdus_returned{module="system_poll"} 0`（if_mib walk 段正常 6 行）。修复归 WP-03 批次（生成器标量 GET 补 .0 并按 T14 链复验），本包如实登记不私改。
- 提交：T7 提交。
### T8 收尾自验与快照 ✅（2026-10-29，全部实跑留证）

- **docs/PLACEHOLDERS.md 重投影**：与 `GET /api/placeholders` 逐条一致（脚本核验 total=43；分组 WP-03 11/WP-04 9/WP-05 4/WP-06 8/WP-07 3/WP-08 3/WP-10 3/WP-11 1/二期初段 1）；WP-04 12→9（deploy-orders×3 点亮）+resume 新增点亮不进表。
- **通用质量线实跑**：
  - `go build ./...` 与 `go vet ./...` 过、`go test`（sshx/configgen 包）过——以 **T7 提交点隔离 worktree 复验**（收尾时工作树含并行会话对 configgen 的在途修改，按 13.3 纪律不动他人未提交产物，提交树自证）。前端本批零触碰（并行 WP-03 前端批次负责其构建线）。
  - 迁移可重复执行：多轮重启重放（0001–0007 全链，schema 7 稳定，无重复应用报错）；启动对账空转如实（在库 8 单全终态）。
  - 占位 501 抽验 6 条（rollback/tasks/topology ingest/events/dispatch/quality）全 501 + 统一错误结构。
  - 凭据明文 grep 零命中：server.log（SSH 私钥头/community 0 命中）、platform.db（audit_log detail 明文 0 命中；credentials secret_enc 全行在）。
  - audit 只增不改：全库 `UPDATE/DELETE FROM audit_log` 0 命中。
  - data_time 语义延续（订单列表 data_time<generated_at）；演示打标与「未知」不涂绿延续（deploy 域未触碰演示数据）。
- **SPEC 12 WP-04 验收对照（本批次覆盖范围如实声明）**：本批覆盖「部署引擎主链 + SSH 执行通道」——五类任务任务中心/B4、下发三闸链+8.2 三步终判+判败回滚、B11 静默设备、B17 事件中心、B7 通知、B6 升级卸载、SSE、前端控制台**未完成**（维持 501 或后续批次，逐项登记于 T1 范围裁剪行）。已实测覆盖：部署订单幂等建单/订单—步骤状态机全迁移/partial_failed 终态与单台停余机续/检查点续装同订单（时间戳证据）/SSH HostChannel 五能力+指纹纪律+sudo 白名单/预检六项真值/并发 3 信号量与错峰（代码闸，单机靶机下以双主机订单+信号量落码）/计划哈希幂等与产物·配置包扩展。
- 遗留与交接：
  1. **WP-04 后续批次**：dispatch 点亮（三闸+闸四+抽验+8.2 三步终判+自动回滚，交割凭据 501 在档）、B4 任务中心+SSE（task_id 关联位已留）、B17 事件中心（预检失败/指纹不符等事件源清单在 preflight 回执中已结构化）、B7 通知、B6 升级/卸载/回滚端点、部署控制台前端（并行批次的 DeployCenterPage 骨架按「点亮即用」等待）。
  2. **上游偏差（T7 上报）**：WP-03 生成器标量 GET 缺 `.0` 实例后缀（v0.31.0 源码实证），修复后须按 T14 链复验。
  3. **DESIGN 对齐**：0007 hosts.host_key_fingerprint 差异上报待复审（0003 先例口径）。
  4. 本机靶机footprint清理指引：内部台账 §1 逐条（mibdeploy/sudoers/部署根/authorized_keys/systemd 单元）；`backend/data/deploy_ed25519` 测试副本可在通道验证收口后删除。
- 提交：T8 收尾快照提交。

**WP-04 本批（部署引擎主链）完结。** 下一批前置：dispatch 链依赖的三闸/闸四契约在 DESIGN §8/§9 已定版；任务中心（B4）依赖本批订单执行循环（engine.Enqueue/Resume 已是任务化落点）。


---

## WP-04 批次二：配置下发 dispatch 链（TASK.md 2026-10-29 09:02 版）

### T1 开工登记与定版 ✅（2026-10-29 23:1x，开工对账三步全部实跑）

- **起点对账**：TASK.md/SPEC.md 全文已读；`git log` 起点确认 WP-04 主链批次 T1–T8 完结于 54a9e56（PROGRESS「WP-04 本批（部署引擎主链）完结」行在档），无后续他人提交。
- **R0 处置（§0.2 选项二，留痕）**：并行会话 configgen 在途改动（engine.go 回读解析闸 + parsevalidate.go + golden_test.go + testdata/golden×7 + go.mod go-toml/v2 indirect 转直接）文件静止于 07:15–07:21 落盘（与本会话开工相隔约 16h，mtime 不再变化）。按纪律先实跑后收敛：configgen 全包 `go test` ok（金样/负向/存储闸/全链落库全过）+ 全树 `go build`/`go vet` 过（钉版工具链）→ 独立提交 **0dff623**（提交信息注明并行会话成果、未改其逻辑一行）；收敛完成后方叠加本批改动。
- **SPEC 校验（§0 前置）**：项目内 SPEC.md sha256 与任务书登记值 20da3b20…37f5 一致（sha256sum 实测 20da3b20f2cddb00e1366719788815dbff0ee4c6aa94809cfe6c822682f637f5），无需同步。
- **磁盘基线**：开工 `du -sh /root/zcode-run` = **328M**、`df -h /` 根盘可用 **16G/79%**——与 08:40 基线一致，无异常增长。
- **开工定版点逐条落结论**（TASK.md 定版点表 7 条全收，无改判）：
  1. dispatch 归属：执行链归本批（SPEC §12 WP-04「配置同通道下发」+ router.go:120 handleDispatchNotImplemented 501 交割凭据 + placeholder planned=WP-04 在档）；DESIGN §4 编辑契约 12 条把 dispatch 列 WP-06 属编辑器侧归类，与执行链归属不冲突——差异按任务书口径上报待复审、不阻塞。
  2. 生效矩阵锁定口径：只有 snmp-exporter（verified=1，重启）与 vmalert（validate→SIGHUP）可下发；其余组件 pending_verify 一律按重启+下发锁定，核实关闭前不写「热重载」。
  3. 粒度：生成与版本 diff 以 module 为粒度，下发与回滚以整文件为粒度。
  4. 三步终判证据归属：步二/步三证据只能由平台侧查 VM 写出；Agent/通道侧只报到 component_ack；回执三级信号只作审计证据字段。
  5. 本批验证边界：本机 docker ps 为空（实测复核）——步二/步三全过无法本机闭合，验收以「终判引擎落码 + 步一真值 + VM 缺席时正确挂起/判败」为准，步二/步三全过留 WP-07（VM 在场）复验，不以 exporter /metrics 或 snmp 采数冒充步三。
  6. 版本与订单：版本单调递增；唯一例外=order_type 显式标 rollback 的回滚订单指向历史版本；公开回滚端点维持 501。
  7. 凭据：cred:// 记法不变；通道层回填必走 DecryptWithAudit；回执/日志/订单 JSON 禁凭据材料；下发包体禁明文。
- **闸门排序承诺**：R1 → G1 → G2 三闸全关之前 dispatch 保持 501 不点亮（TASK 补充门禁口径；本 T1 时点实测 `POST /api/config-versions/:id/dispatch` 仍 501）。
- 提交：R0 收敛提交 0dff623（先行）+ T1 开工登记提交（本条）。

### 2026-10-29 拓扑采集审计（SPEC 7.5.2 开销账交付）✅

- 内部台账：600s 采集轮开销账过账（200 台 ≈2,400–2,700 请求/轮、正常态 <30s 余量 ≥20×/故障态 ≈150s 余量 4×，六条护栏作签字前提）+ NDP/LNP 私有 OID 出处核（LLDP 六列本地 LLDP-MIB 核 verified 即签；上游「华为 NDP」段证伪=撞 HUAWEI-IF-EXT-MIB hwIfIpTable、上游「华三 LNP」段 unverifiable=撞公开注册 hh3cUser，均禁用；华为 NDP 真实段定位 HGMP hwNDPPortNbTable 1.3.6.1.4.1.2011.6.7.5.6 MIB 源级 verified、进配置三前置；LNP 维持待核一期禁采、H3C 邻居按 LLDP 收口）——SNMP 评审决策件，五项签收建议在档，只读未改代码/SPEC/DESIGN/TASK。

### R1 修复：生成器标量 GET 补实例后缀 `.0`（修复优先于新功能）✅（2026-10-29，T14 链复验过）

- **修复**：`snmpyml.go` 新增 `scalarInstanceOID`——get 段发射时对象 OID 补 `.0`（已带 `.0` 不重复补），只动标量 GET 段；walk/metrics 段与 artifact 元数据（module hash/diff 对账键/get_oids 按对象 OID）不动；`mibsem.go` ScalarDef 实例化规则注记同步更正（旧「由导出器/实测层补」假设经 v0.31.0 源码实证作废）。DESIGN §18.4 追加修复注记（追加式，既有 §1–§18.3 零改动）。
- **金样回写与评审**：GOLDEN_UPDATE=1 回写 snmp_yml_v2c/v3 两份金样；`diff -r` 评审=仅 get 段 7 行补 `.0`（system_assets 6 + system_poll sysUpTime 1），其余逐字节不变；回归单测 `TestScalarGetCarriesInstanceSuffix` 落 configgen_test.go（get 带 .0 / metrics 保持对象 OID / 不重复补三断言）。
- **复验（T14 链，执行器 `backend/cmd/wp04r1verify` 提交在案，证据 /tmp/wp04-r1-evidence.json + 内部台账）**：修复后生成版本落库（config_versions id=3，version_no=2，hash fea2205d9ad23106…，载体=snmp-exporter 实例 7）→ cred:// 通道层解析器回填（复用 deploy.ResolveCredRefs 同一实现，DecryptWithAudit 审计在案）→ 0600 物化用后即删 → v0.31.0 源码构建产物试加载 → 真实抓取本机 snmpd：**system_poll `snmp_scrape_pdus_returned=1`（修复前 0，sysUpTime 真值 6.76e6 在）+ if_mib pdus=108/17 样本行仍正常 → r1_pass=true**。
- **顺带对账（采集归属实况对齐，device_update 审计 2 行）**：device 2（local-snmpd-target）collector_instance_id 3→7、host_id 1→2——归属随 T7 部署实况迁移到靶机 exporter 实例；生成/下发链的载体（实例 7→主机 2）自此与 6.3.3 归属一致。
- configgen 全包 test ok、全树 build/vet 过（钉版工具链）。**R1 关闭。**
- 提交：R1 提交（本条）。

### G1+G2 关闭（dispatch 激活前置闸，老鲁 P1-1/P1-2）✅（2026-10-29，-race 全绿×6 压测稳定）

- **G1（并发信号量 Engine 级共享）**：信号量原建在 runOrder 内（两单各 3 台可同时跑 6 台，超 SPEC 10.2.4 全局硬顶语义）→ 提为 `Engine.hostSem`（进程内单例共享，NewEngine 按 MaxHostConcurrency 初始化，跨订单共享同一上限）。**3+3 并发压测**（fake 通道注入点 chanOpen，并发探针驻留信号量保护段内）：双订单 × 3 台同时 Enqueue，跨订单并发峰值=3（≤初始上限 3；≥2 证明并行真实发生），`-count=6` 稳定。
- **G2（saveSteps 引擎级互斥）**：同单多台 goroutine 整单 steps JSON 读-改-写原无锁（可丢一台进度、续装可能重跑已成功步骤）→ `Engine.stepsMu` 引擎级单锁覆盖「读库→替换本台→写回」全序列。**多主机交错单测**：同单 2 台 × 40 次迭代交错保存（错峰 sleep 制造写覆盖窗口），终态逐台断言全步骤 succeeded+checkpoint（无锁时后写基于旧读必丢一台进度）。`-race` 过。
- **压测发现即修（真实缺陷，非测试问题）**：`-count≥2` 复跑必现一单 stuck——`TransitionOrder` deferred 事务「先读后升级写」在 WAL 下与并发 saveSteps 写相撞以 SQLITE_BUSY 立即失败（busy_timeout 对读事务升级写冲突不生效，SQLite 语义）→ 整单异常中止停留 queued。修复：repo DSN 增 `_txlock=immediate`（写事务 BEGIN IMMEDIATE 先取写锁，busy_timeout 正常兜底；与铁律⑥单写通道叠加无双写窗口）。修复后 count=6 全绿、全 internal 包 test+vet 过。
- **顺带（G3 起步，后续批次门禁预清偿）**：service/deploy 首个单测文件 engine_test.go——订单状态机守卫 8 合法/6 非法迁移、整单终态聚合 5 例、G1 压测、G2 交错（G3 其余项〔ResumeReset/失败分类〕列入后续批次门禁逐项清零，不在本批扩张）。
- 提交：G1+G2 提交（本条）。

## WP-03 进度（设备域与采集——设备域完整面批次）

### 2026-10-29/30 设备域完整面批次（T15 + T4–T6/T7/T8/T10/T12 完整功能面 + 凭据/MIB/OID/模板页）✅（全程 curl/浏览器/靶机实测，每子任务一提交）

- 执行口径：按指令「T15 模板资产 CRUD（APIs+前端接线）+ 仍占位的 WP-03 设备/凭据/MIB/OID/生成检视面真实现」推进；与 WP-04 下发批次并行在同一工作树（其 TASK.md/后端在途改动一律不碰不代收，路由叠行按当前内容顺延）。
- 测试通道：会话私有实例 127.0.0.1:18081（/tmp/wp03b 独立库/主密钥/配置），前端 vite preview :4175 代理该实例；靶机=本机 snmpd（127.0.0.1:161，mibui-ro）不变。原始 curl 输出存 /tmp/wp03b-evidence/。

**T15 设备配置模板资产 CRUD（014.2/014.3，禁渲染）**：
- 后端 `repo/devcfg.go`+`api/devcfg_templates.go`：device_config_templates CRUD（kind 五类封顶越界 400/engine 单值 go_text_template/版本单调递增【改版=落新版本行，旧行保留可回查】/enabled 默认 0/软删）+ template_variables CRUD（四级作用域 scope↔ref_kind 配对校验/global 键唯一显式闸【实测发现即修：0004 部分唯一索引对 NULL ref_kind 不去重——SQLite UNIQUE 将 NULL 视为互异，DDL 为 014.3 原文禁改，repo 层显式强制，UNIQUE 索引作非空作用域兜底】/credential_id 只存引用且与 var_value 互斥【凭据值禁入 var_value】/is_secret 键出参+审计一律掩码●●●●(len=N)）+ 审计同事务（target_type=device_config_template|variable_set）；单测 kind/engine 越界/版本单调/软删/同键唯一/掩码审计/引用 422 全过。
- 前端 `/templates`（导航「模板资产」）：模板账（同名多版本共存/改版落新版本/软删确认）+变量账（scope 表单联动 ref_kind/引用对象选择器/is_secret 掩码呈现/凭据引用下拉）；**渲染入口零存在**（014.2：全库 text/template 代码路径 0 命中，渲染管线随 WP-11）。
- API 实测：kind 400/viewer 写 403 读 200/同键 422/引用不存在 422/凭据+明文互斥 422/掩码出参与审计。
- **实测发现即修（前端）**：App.tsx 登录闸竞态——登录成功 navigate 后 getMe 在途窗口内守卫用 user=null 弹回 /login（check() 置 checking 让守卫等待）。

**设备域扩展（A10 删设备 + 6.1.3 分组 + A11 CSV）**：
- 后端 `repo/devices_ext.go`+`api/devices_ext.go`：DELETE 设备（软删+mgmt_ip 部分唯一索引随删释放+审计）；分组 GET/POST/PUT（member_count=group_ids 多组口径 json_each 计数+member_main_count 主组口径/改名单向生效）；CSV 导入（multipart/表头名匹配/逐行校验[IP/port/version/分组凭据按名解析]/错误行单独报告禁整批静默失败/整批全错 422/导入一律纳管未完成/汇总审计）；CSV 导出（与导入模板同构列序+?template=1 模板下载+导出审计）；单测软删 IP 释放/分组计数。
- 前端设备页接线：每行删除（确认+软删语义）/分组管理面板（双计数真数据）/CSV 导入报告面板/导出模板下载（blob 带 token）/建档表单分组下拉。
- 实测：dup-group 422/group-missing 404/坏行逐条（非法 IP/组名/凭据名）/软删后 get 404+同 IP 重建 201/viewer 403/审计行齐。

**T10 单设备 OID 实测（B13）**：
- `api/oidtest.go`：POST /api/devices/:id/oid-test（GET/walk 子树；走设备档案凭据禁手填；DecryptWithAudit；立即回出值+类型+耗时；采集六分类；留痕 audit_log 谁+何时+哪台+OID+分类+原值[截断 256]）。
- **黑名单护栏三层**（零复制 configgen 数据）：①树级闸（≤mib-2 六段一律拦——实测发现即修：configgen 前缀清单不含 mib-2 本身而实测面手传任意根必须段数判定；mibsem「≤7 段」注记与 ifTable 7 段合法 walk 矛盾，按 mib-2 边界取 ≤6）②前缀闸（黑名单表 OID 含子列——configgen 表级 walk 集恒为表根无需前缀，实测面需要）③预言机闸（configgen.ValidateBlacklist 同一实现复核）+ 副本⊆登记表对账单测。
- 靶机实测全过：sysUpTime.0=TimeTicks 6896699/ifHCInOctets.2=Counter64 1.22e9（testbed §5 量级一致）/错 OID=noSuchObject/walk ifName=6 口与 §3.4 完全一致/FDB 表根+子列 422/mib-2 整树 422（修复后）/无凭据 422/留痕回查。

**T12 设备批量动作（D1，五护栏；T10 验收通过后开工——SPEC 硬序）**：
- `api/batch.go`+`repo/batch.go`：POST /api/devices/batch（connect/check_credential/oid_test[GET 级]/set_group/set_credential）+五护栏：①并发 ≤10 信号量 ②单台超时 5s ③批量面禁 walk（黑名单同闸）+范围快照入 tasks payload ④错峰启动 100ms+>50 台 50/片顺序推进+单批 ≤200 台 422 ⑤tasks 任务行（queued→running→succeeded|partial|failed+result 汇总）+device_batch 审计+逐台分类汇总计数；凭据按档案去重解密（每档案一次 DecryptWithAudit）。
- 实测：connect 混合 2 台分类如实/no_credential 如显/oid_test GET TimeTicks/walk 黑名单 422/set_group+set_credential succeeded/kind 错配逐台 error 整单 failed/201 台 422/60 台分片 31.8s（50/10×5s+错峰吻合）/错 action 400。

**MIB 包管理与 OID 树（A1/A2，新依赖 gosmi）**：
- **新依赖变更说明**：`github.com/sleepinggenius2/gosmi v0.4.4`（+participle v0.4.1）经 goproxy.cn 拉取实测成功（wp03-plan 定版点 2 优先项=纯 Go SMI 解析库；老平台同源语义）；其后构建一律 GOPROXY=off 离线通过。
- `service/mibsvc`：三项编译校验（①语法到文件/行【participle 位置提取】②IMPORTS 完整性【按名加载工作集+SMI 语言宏白名单 RFC2578/1212】③对象定义可解析【**实测发现即修**：gosmi 对坏 TC 模块 GetNodes 静默空集——改为 AST↔登记表逐名对账点名】）；POST /api/mib-packages（multipart 落盘 data/mibs/pkg-<name>/→编译→verified/failed 随登记落库，失败 422+逐条明细，**失败包对 OID 树不可见**，文件名 discipline <MODULE>.txt 改名）；GET /api/oid-tree（只投影 verified 包+预设种子；?module= 展开节点树【INDEX 逐段含 IMPLIED——gosmi 表级 INDEX 列清单未在公开 API 暴露，从 AST 提取】/枚举值域/量纲；黑名单标记经 configgen 预言机；?device_id= 叠加勾选出处三列）。
- **种子基础模块补齐 6 份**（SNMPv2-SMI/TC/CONF+RFC1155-SMI+UUID-TC-MIB+IANAifType-MIB，seed/mibs/README.md 逐包登记）：实测发现预设集缺 SMI 基础模块致 12 份预设全部 import 断链。**缺口如实登记**：RFC-1212、IANA-ENTITY-MIB 外网不可达（rfc-editor 超时）+gosmi 解析器局限 2 符号（NetworkAddress [APPLICATION 0] 标签类型/ObjectSyntax CHOICE）——白名单随单测，新符号出现即测试失败逼登记。
- 实测：正常包 verified（5 对象，树可展开含 row INDEX）/残缺包 422 点名 NoSuchSymbol@SNMPv2-TC 到行/失败包对树不可见/IF-MIB 树 91 节点（ifEntry INDEX=[ifIndex]、ifAdminStatus 枚举 3 值）/FDB 表黑名单标记/勾选叠加 rfc+verified。

**前端页（MIB/OID + 凭据）**：
- `/mib`（导航「MIB / OID」）：MIB 包登记账（verified/未过区分+失败明细折叠表）+上传表单（编译中态+最近报告）+OID 树浏览（模块下拉[预设/包来源]/实测设备选择[凭据已引用设备]/标量表行列区分/INDEX/枚举/黑名单+已勾选标记/**树面单点实测**[表列 walk/标量 GET，分类+耗时+取值呈现]）；浏览器实测：树面 walk ifHCInOctets 对本机靶机出真值（6 口 Counter64）。
- `/credentials`（导航「凭据」）：清单（kind 标签/掩码 mi●●●o/只读徽标/v3 参数摘要/最近巡检）+巡检（逐设备分类徽标+uptime+耗时）+建档/改档（v2c community/v3 七参数/SSH PEM 三形表单；改档 secret 留空不改变语义）；红线注记（写社区禁建档/明文一次性内存/轮换四步状态化如实注记归后续批次——本页不做假流程）；浏览器实测：巡检 local-only-ro → worst=ok+uptime 7268552 ticks 渲染。
- **实测观察项（如实登记）**：credential check 对引用 200+ 台设备的档案为逐台串行探测（13m28s 实测）——错峰注记在端点、并发化/分片优化留后续批次（批量动作 D1 已有并发面）。

**收尾自验（全部实跑）**：
- `go build ./...`+`go vet ./...`+`go test ./...` 全树过（含并行 WP-04 会话的 dispatch 包——其 T2 提交 998bd86 后编译恢复；本批次中途其 dispatch 包在途未编译通过时按包范围收窄验证，收尾时全树自证）。
- 迁移重放：多轮重启 schema 7 稳定无重复应用；种子校验和 5c5ccc8d170e 未破坏；demo_seeded=true。
- `docs/PLACEHOLDERS.md` 重投影：与 GET /api/placeholders 逐条一致（脚本核验 32=32）；**WP-03 名下占位清零**（43→32：设备域 6+oid-test+batch+mib×2+oid-tree 共 11 条点亮）；新增点亮路由 12 条不进占位表（模板×4+变量×4+分组 PUT+oid-selections 已有等）；注记更正：T10/T12/mib 三条提交信息内占位计数笔误（实际 37→36→35→32，本文件为准）。
- 501 抽验 8 条（dispatch/tasks×2/topology/events/metrics/graph-path/drafts）全 501+统一错误结构；**dispatch 保持 501 交割凭据**（本批次零触碰 dispatch 实现）。
- 红线 grep：text/template 代码路径 0 命中（014.2 禁令；命中行均为「禁令注记」注释本身）/UPDATE·DELETE audit_log 0 命中/凭据明文（DB+server.log）0 命中。
- data_time 语义回归：devices data_time < generated_at ✓；演示打标延续（[演示] demo-switch-01 demo=true，状态集合 {unknown} 不涂绿）。
- SPEC 12 WP-03 验收对照（本批次覆盖范围如实声明）：第 1 项设备管理页（A10/A11）+第 2 项凭据页（B10 页面面）+第 8 项 MIB 包管理与 OID 树（A1/A2）+第 11 项生成链检视面（T13 前批已交付+本批树面实测入口）+第 12 项 T15 模板 CRUD=已完成；第 3 项七步向导（B9）、第 4 项默认采集集页面化（6.3.4/6.3.5 页面消费已有 ConfigGenPage 开销账呈现，独立勾选页含于 OID 树勾选叠加）、第 5 项 B12 端口级视图、第 6 项巡检轮换四步状态化、第 7 项 D1 批量（已点亮后端 API+留痕，前端批量入口未做）——逐项遗留见下。
- 遗留与交接：
  1. **B9 纳管七步向导**（T9）：snmpx/凭据/勾选集/实测面全部就位，向导编排与逐步证据落库未做（独立批次）。
  2. **B12 端口级视图**（T11）：依赖向导产出的纳管完成设备；snmpx 实测能力就位。
  3. **凭据轮换四步状态化**：档案侧终点（改档全网生效）已就位，四步流程状态机未做。
  4. **巡检/实测并发化**：check 串行探测 200+ 台规模 13m28s——复用 batch 的信号量模式即可（后续顺手项）。
  5. **MIB 文本缺口**：RFC-1212/IANA-ENTITY-MIB/LLDP-MIB（seed/mibs/README.md 登记，影响 RFC1213-MIB/ENTITY-MIB 预设对树不可见）；gosmi 解析器局限 2 符号（同 README）。
  6. **is_secret 变量值密文化**：现按 DDL 原文明文列+出参/审计掩码；通道层回填口径与 WP-11 渲染管线启用时对齐。
- 提交：T15 后端/T15 前端（含登录闸修复）/设备后端+单测/设备前端/T10/T12/MIB 后端/MIB 前端/凭据前端/本条（PROGRESS+PLACEHOLDERS）。

### T3 校验与门禁层：internal/service/dispatch 新包 ✅（2026-10-30，单测 11 例全绿）

- **新包落位**（TASK T3 指定 `internal/service/dispatch`）：`service.go`（Plan 建单主链编排+GateError 422/409 拦截语义+报告出参）、`gates.go`（三闸+闸四+高危四类）、`validate.go`（五项 P0+抽验，Sampler 注入口）、`meta.go`（产物元数据解析+planCtx）、`channel.go`（通道开启+目标机试加载+module 闭合）、`plan.go`（分片解析+路径归一化+步骤骨架）、`dispatch_test.go`（11 例）。
- **三闸硬拦（负向各有单测）**：闸一 content_hash（缺=422/不符=409「重新 diff」）；闸二 expected_active_hash（缺=422/不符=409；无 active 空场通过）；闸三建单前通道 Probe（执行前复核在引擎 gate_precheck 步）；闸四 base≠现行 active 时无 `gate4_confirm` 不建单并回差异清单三件套（将停采 OID 清单/将变更 auth/受影响设备数+期望样本变化）。
- **五项 P0（全过才建单）**：①回读解析复用 configgen.ValidateArtifactParse 同一实现+目标机实际 exporter 试加载（通道投递 0600 候选→`timeout 8 <bin> --config.file` 短跑，exit 124=严格 schema 加载通过；命令无任何采集目标=禁真抓取；二进制缺失 fail-closed 禁降级——11.13.15）；②module 引用闭合（同主机 vmagent 抓取配置引用 module 全部存在）；③内容完整性（OID 集非空+删 OID 显形清单随 diff）；④新增 OID 出处（configgen.ResolveOIDInRegistry 解析不到=未核 OID 拦截，无活口）；⑤walk 黑名单（configgen.BlacklistedWalkRoot 全量复核）。
- **抽验（P0）**：每 module×受影响设备组合至少 1 台、只 GET 改动 OID（标量 `.0`/表列首行抽点）、经 snmpx；凭据类改动升级全量预验（每台 sysUpTime.0——8.4①）；Sampler 接口注入（单测 fake；生产 snmpx 直连+解密必审计）。
- **高危四类门禁**：凭据类（auth 增删改检测→全量预验+强制灰度+无登记 v3 禁默认下发）；采样周期（<60s 底线拦+提频不在分档离散集 {60,120,300,600} 拦）；大表开关（新增 walk 根命中黑名单默认拒绝）；删 module/删 auth（影响面清单+`deletion_confirm` 二次确认+强制灰度）。**生效矩阵锁定闸**：verified=0 或无行 → 422 下发锁定（pending_verify 组件锁定实测=单测）；config_kind 按组件键派生（snmp.yml/抓取配置/告警规则）。
- **建单**：复用 deploy_orders（order_type=config_update，幂等=计划哈希，同计划回放同单——单测断言）；步骤骨架每分片 5 步（gate_precheck/backup/write_file/effect/final_verdict，复用 OrderSteps 载体）；MarkVersionDispatched 同事务落 diff_summary+expected_sample_delta（SPEC 3.1 事后补不回历史）。
- **顺带**：configgen 增两个导出查询口（ResolveOIDInRegistry/BlacklistedWalkRoot——下发闸消费，不改生成逻辑）；repo 增 ListInstancesOfHost/GetConfigVersionMeta。
- 全包 test 11/11 过、全树 build/vet 过；`-race` 全 internal 套件过。
- 提交：T3 提交（本条）。

### T4 下发执行层：逐片滚动 + 三步终判 + 判败自动回滚 ✅（2026-10-30，执行链单测 5 例全绿 -race）

- **引擎接入（同一订单体系）**：`Engine.runOrder` 按 order_type 分派——config_update/rollback 走 `runDispatchOrder`（复用部署引擎 hostSem 全局并发闸/hostLock 单写者/saveSteps stepsMu 互斥/TransitionOrder 守卫/aggregateStatus 终态/审计，禁第二套执行器——SPEC 10.3）。
- **逐片滚动（8.2.4/8.2.7）**：分片顺序=灰度序，**上一片 verified 才动下一片**；每片五步：闸三执行前复核（通道 Probe）→ 备份（`.platform-backups/` 滚动留最近 5 份，现文件不存在如实 skipped 不冒充备份）→ 落盘（deploy.ResolveCredRefs 通道层同一实现回填 → credential_bearing 0600 → PutFile 临时文件+原子 rename → 远端哈希按回填后内容对账）→ 生效矩阵动作（restart=白名单 systemctl restart+is-active；reload=validate 短跑通过+白名单 `systemctl kill --signal=HUP`——白名单扩项留痕 内部台账 §1.6）→ final_verdict（三步终判标记步）。
- **三步终判引擎（verify.go）**：步一=effect 步结果；步二/步三=平台侧证据源接口 EvidenceSource（默认 vmEvidence：VM /health 可达探测→MetricsQL last_over_time/count_over_time 最小查询）；**观察窗按受影响设备采集周期档 ×2（60/120/300s），无周期信息兜底 180s**；**VM 缺席=如实挂起（final_verdict=skipped「已落地未验活」，版本持续 verifying、不推进 active、不涂绿）——判败需要证据，缺证据不是判败**；判败=步二/步三注入失败或步一生效失败。
- **首片落地 → 版本 dispatched→verifying**（同事务审计）；**全片 verified（整单 succeeded）→ ActivateConfigVersion**（active 指针推进+旧 active superseded，8.2 第 8 条「全过才许推进」单测断言）。
- **判败自动回滚一次（dispatch_rollback.go）**：判败版本 dispatched→dispatch_failed / verifying→verify_failed → 建 rollback 单（order_type=rollback，指向 RollbackBaseVersionID=建单时点 active——SPEC 10.3 版本单调唯一例外）走同一状态机恢复+重新生效+仍走三步终判；**回滚单验活挂起不停滚**（恢复已知安全态是安全动作——11.7）；restore 达成（无生效失败）→ 被回滚版本 rolled_back+回滚单终态 rolled_back。
- **双败挂起（8.2.6）**：回滚单判败/落地失败 → `dispatch_double_fail_hang` 审计留痕、停止一切自动动作、禁两版本间横跳（版本停失败态单测断言）；事件中心未建，不冒充已通知。
- **单测（fake 通道+fake 证据源，零真实网络）5 例**：全片 verified→active+旧 active 让位；判败停滚（第二片 pending）+自动回滚单 rolled_back+active 保持基线；VM 缺席挂起（已落地未验活+不推进）；双败挂起（禁横跳+审计在案）；双主机 dry-run（真预检+副作用 skipped+不冒充落地）。执行中发现即修：挂起分片主机行状态如实落 succeeded（执行成功与验活挂起分离，步骤级承载真相）。
- 提交：T4 提交（本条）。

### T5 API 点亮：POST /api/config-versions/:id/dispatch ✅（2026-10-30，501 交割兑现）

- **点亮前置核实**：R1（标量 .0 修复+T14 复验过）、G1（Engine 级信号量+3+3 压测）、G2（saveSteps 互斥+交错单测）三闸已全关（PROGRESS 前序行），dispatch 由 501 点亮为可用——TASK 补充门禁口径兑现。
- **handler**（api/configgen.go `handleConfigVersionDispatch` 接替 handleDispatchNotImplemented）：admin/operator 角色闸；入参 content_hash（闸一）/expected_active_hash（闸二）/gate4_confirm（闸四）/deletion_confirm（高危二次确认）/extra_slices（灰度扩展分片）/exec_mode（dry_run|execute）；拦截语义按 GateError 映射——422（缺确认/校验不过/锁定/无实例）与 409（闸一/闸二不符），报告与差异清单随 details 回显；建单成功 202 {order_id, replay, report, version} + 引擎异步执行（同计划幂等回放不重复入队）。
- **占位口径如实注记（TASK 预期 43→42 的差异）**：dispatch 的 501 原由 handleDispatchNotImplemented 显式承接，**不在 placeholder_apis 表（43 行）内**——故点亮后表内计数维持 43 不变，实际 501 端点总数 44→43；《占位清单》重投影随 T8 收尾一并执行（PLACEHOLDERS.md「dispatch 由显式 501 承接」注记改「已点亮」）。
- router.go 路由行接 handler（交割注释更新：R1/G1/G2 全关后交割兑现）；Engine 增 Pool/Whitelist/DeployRoot/SetEvidence 装配访问器（下发链与部署链同源通道材料）。
- API 层实测留证：T6 本机靶机全链 curl（下一节）。
- 提交：T5 提交（本条）。

### T6 本机靶机 dispatch 全链实测 ✅（2026-10-30，真值全链+判败回滚+双败挂起，内部台账 留证）

- **正向全链（订单 9，版本 4）**：三闸+闸四+五项 P0+抽验全过（**目标机试加载=真实 SSH 跑靶机 v0.31.0 二进制 exit 124；抽验实测 5 项含凭据类全量预验**）→ 引擎执行：gate_precheck（SSH+指纹）→ backup（滚动留档+sha256）→ write_file（**cred:// 回填 1 处+0600+临时文件+原子 rename+远端哈希对账**）→ effect（**sudo 白名单 systemctl restart + is-active，component_ack**）→ final_verdict **skipped=VM 不可达如实挂起「已落地未验活」**；版本 4 dispatched→verifying（不推进 active 不涂绿）；生效复核：`snmp_scrape_pdus_returned{system_poll}=1` + if_mib 12 行真值 + 落盘 0600。
- **抽验真实拦截（负向）**：默认全集版本（含 entity_health）对真实 snmpd 抽验——entPhySensor 三列无返回 → **sampling_failed 422 整单拦截**（与 T14 空子树结论一致；按 8.3「再改再验」生成支持子集版本后过闸）；闸一错哈希 409 实测。
- **判败自动回滚一次（订单 24→回滚单 25）**：dummy 占 9116 注入 bind 失败 → effect 判败 → 回滚单 25（order_type=rollback，无平台基线→**restore_from_backup=主机 pre-dispatch 备份**）异步执行 restore+restart ✓ → **订单 rolled_back + 版本 rolled_back** + exporter 恢复 active。
- **双败挂起（订单 27→回滚单 28）**：故障持续 → 回滚 restart 亦败 → 订单 failed、版本 15 停 verify_failed、**dispatch_double_fail_hang 审计留痕**（不冒充已通知）。
- **实测发现即修 6 项**（详见 内部台账 §5）：试加载 exit124 语义误读、**is-active 竞态（Type=simple 晚死进程假阳性，改两读落定复核）**、is-active exit3 误判、**备份滚动排序两连错（cp -p 保留源 mtime → sort -r 文件名序修正，restore 源曾被误删）**、autoRollbackOnce 陈旧 steps、单分片挂起误推 active（allVerified 守卫）。全部当场修复并复验。
- 靶机恢复：exporter active + system_poll pdus=1；SNMP 靶机 snmpd 零改动；sudoers 白名单零扩项（restart/start/stop mibui-* 已覆盖；SIGHUP 扩项留 prep 注记未启用——vmalert 本机未部署）。
- 提交：T6 提交（本条）。

### T7 降级与边界实测 ✅（2026-10-30，边界五项各有着落）

- **VM/vmagent 缺席挂起路径（真值）**：Run 1（订单 9）——VM /health 无应答 → 步二/步三证据不可得 → final_verdict=skipped「已落地未验活」、版本持续 verifying、不推进 active、不涂绿；单测同证（TestDispatchSuspendsWhenVMAbsent：挂起回执显形+版本停 verifying）。步二/步三全过复验明确留 WP-07（VM 在场），vmEvidence 在场分支的最小查询实现已落码（up/count_over_time；期望对账细化随 WP-07 实测对齐——不以 exporter /metrics 或 snmp 采数冒充步三）。
- **pending_verify 组件下发锁定**：单测 TestPendingVerifyLocked（矩阵行 verified=0 → 422 effect_matrix_locked）；无矩阵行同锁（effect_matrix_missing）。本机实况对照：effect_matrix 表 16 行中 15 行 pending_verify 全部锁定、仅 snmp-exporter×snmp.yml 与 vmalert×告警规则 verified=1 可走。
- **无实例目标拦截**：单测 TestNoInstanceTargetBlocked（external_generation_target 载体无实例 → 422 no_instance_target）；Plan 主链同闸（target.ComponentKey 空）。
- **多片滚动**：单测两例——全片 verified→active+旧 active superseded+H3 放行第二片；首片判败停滚（第二片 pending 未动）+整单 partial_failed+自动回滚（fake 通道+fake 证据源，-race）。
- **双主机 dry-run 订单实测（真值）**：订单 29（exec_mode=dry_run + extra_slices host 3）——两台分片 gate_precheck 真实通道复核（host 2/host 3 各一次 SSH+指纹）、副作用步骤全部显式 skipped（不冒充已落地）、版本 16 停 dispatched（dry-run 不推进状态机——注记：该版本重发需新版本，与生成链幂等兼容）；**单机局限如实声明**：本机两台目标为同一宿主的不同账户视图，第二分片 host 3 的 snmp-exporter 实例为 unknown 计划实例（非真部署，status=unknown 不涂绿）——真多机灰度序留 WP-07 靶机在场后复验。
- 提交：随 T8 快照一并入库（本条与 T8 同批提交）。

### T8 收尾自验与快照 ✅（2026-10-30）

- **通用质量线实跑（钉版工具链 GOTOOLCHAIN=local GOPROXY=off）**：`go build ./...` 过、`go vet ./...` 过、`go test ./internal/...` 全过（含 -race 复跑：deploy/dispatch/repo/configgen 全绿）；未点亮接口 501 维持（抽验 deploy-orders rollback/config-versions rollback/tasks/events 全 501）。
- **占位重投影**：docs/PLACEHOLDERS.md 与 `GET /api/placeholders` 逐条一致（total=32；WP-04 9/WP-05 4/WP-06 8/WP-07 3/WP-08 3/WP-10 3/WP-11 1/二期初段 1）；**dispatch 点亮不减表**（其 501 原为显式 handler 不在表内——TASK「43→42」口径差异如实注记，501 端点总数 44→43）；并行 WP-03 MIB 批次点亮 11 条（WP-03 组清零，投影同步）。
- **凭据明文 grep 零命中**：server 日志（BEGIN PRIVATE KEY/community）、库内 audit_log.detail、deploy_orders.steps/targets、config_versions.diff_summary 全 0；审计只增不改（代码 grep UPDATE/DELETE audit_log 零命中）；迁移 schema 7 稳定（服务多轮重启重放无报错）。
- **磁盘收尾**：/root/zcode-run 353M（开工 328M，+25M 为构建产物与临时库；无异常）；根盘 15G 可用。
- **闸门兑现核对**：R1（84d224b 修复+T14 链复验 system_poll pdus=1）、G1（1d53004 Engine 级信号量+3+3 压测 count=6 稳定）、G2（同提交 saveSteps 互斥+交错单测）三闸全关后 dispatch 方由 501 点亮（6870d74）——TASK 补充门禁口径兑现。
- **本批覆盖范围如实声明**（SPEC 12 WP-04「配置同通道下发」）：✅ dispatch 建单链（三闸/闸四/五项 P0/抽验/高危四类/矩阵锁定闸）、✅ 通道落地（备份 5 份/cred:// 回填 0600/原子 rename/远端哈希对账）、✅ 生效矩阵执行（restart 真值；reload[SIGHUP] 代码在案 vmalert 本机未部署未实测）、✅ 8.2 三步终判引擎（步一真值+步二/步三平台侧证据源落码+VM 缺席挂起语义）、✅ 判败自动回滚一次+双败挂起（真值）、✅ 逐片滚动 H3（单测+双主机 dry-run）、✅ 版本状态机与 active 推进守卫、✅ R0/R1/G1/G2。**未完成（后续批次）**：步二/步三全过复验（WP-07 VM 在场）、B4 任务中心+SSE、B17 事件中心（双败挂起等事件源已结构化留审计位）、B7 通知、B6 升级/卸载、公开回滚端点（501 维持——本批自动回滚走内部 rollback 订单类型不经公开端点）、部署控制台前端（WP-06 编辑链同批）、G3 其余单测（ResumeReset/失败分类——后续批次门禁清零）。
- **遗留交接**：①步二/步三全过复验归 WP-07（vmEvidence 在场分支查询与期望对账细化）；②扩展分片（extra_slices）的 config_targets.active_version_id 指针推进与版本行落库归 WP-06 对账/收编批次（主 target 全链已闭环）；③dispatch 前端控制台与 B4+SSE 进度推送后续批次；④vmalert reload 路径的 sudo 白名单扩项（systemctl kill --signal=HUP）在 内部台账 §1.6 留注记，部署 vmalert 后启用。
- 提交：T7/T8 收尾快照提交（本条）。

**WP-04 批次二（配置下发 dispatch 链）完结。** 下一批前置：B4 任务中心依赖本批订单执行循环与 task_events 表（DDL 在库）；步二/步三真值终判依赖 WP-07 的 VM/vmagent 部署。

## 2026-10-30 晚批次：修复优先（R1–R5）+ 真机部署校验包（TASK.md 2026-10-30 版）

### 开工登记 ✅（2026-10-30 晚）

- 对账：SPEC.md sha256 = 20da3b20…37f5 与任务书登记一致；HEAD 4ad5c4a；未提交项与 §0 快照一致（router.go 注释整理、frontend/tsconfig.tsbuildinfo 构建产物、testbed/simulator 四处未入库、两份 snmp-platform-*.md 另一线产物原样留痕不代收）。
- 磁盘基线：`du -sh /root/zcode-run` = **358M**、根盘可用 **15G（80%）**——与任务书基线一致，无异常。
- tsbuildinfo 处置：构建产物不入库，`git checkout -- frontend/tsconfig.tsbuildinfo` 丢弃工作树 diff（不冒充代码改动）。
- 钉版工具链实况：默认 PATH `go` 为 1.22.2；钉版链取模块缓存内 `/root/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.26.0.linux-amd64/bin/go`，全程 `GOTOOLCHAIN=local GOPROXY=off`。

### R1 模拟器第 4 步编译修复 + 入库 ✅（2026-10-30 晚，钉版全绿 + 双冒烟真跑）

- **逐行号修复（任务书三处，全按 gosnmp v1.47.0 真实 API，未动依赖版本）**：
  1. `internal/collection/collection.go:271`：`GetBulk` 第三参 `uint8(p.MaxRepetitions)` → `uint32`（v1.47.0 签名 `GetBulk(oids []string, nonRepeaters uint8, maxRepetitions uint32)`，源码 marshaller.go:528 实证）。
  2. `internal/collection/collection.go:276-277`：`resp.ErrorStatus` 字段在 v1.47.0 `*SnmpPacket` 上不存在（全包 grep 零命中实证）→ 真实字段为 `resp.Error`（类型 `SNMPError`，marshal.go:52），改 `resp.Error != gosnmp.NoError` + `resp.Error.String()`。
  3. `internal/report/report.go:20`：import 悬在 const 块之后 → 移回文件头。
- **连带缺陷两处（修编译时暴露，实测发现即修）**：
  4. `cmd/runner/main.go:83-84`：`collectDevice` 返回 `*report.DeviceResult`，`sumPDUs/sumInstances` 收值类型 → 两函数改收指针。
  5. **运行期缺陷（编译修复后冒烟暴露）**：`runCollect` 只设 `MaxRepetitions`，`Timeout/Retries/MaxOids` 零值直传 gosnmp 客户端 → 6 台设备全部 `request timeout (after 0 retries)`（墙钟 351ms 证 Timeout≈0；`CollectModule` 内部 `withDefaults` 兜底不到客户端装配侧）。修复：collection 导出 `Params.WithDefaults()`，runCollect 装配补齐并将 `Retries: 1` 与报告声明/snmpx 语义（2s/1/16）对齐。
- **验收实跑（钉版 GOTOOLCHAIN=local GOPROXY=off go1.26.0）**：`go build ./...` 过、`go vet ./...` 过、`go test ./...` 全过（agent/ber/corpus/walkfmt ok）。
- **双冒烟真跑（不是只编译）**：collect 模式对 demo6 六台自宿 agent 全跑——修复前 6/6 全败（超时），修复后 **6/6 sim_pass、实例 2388、PDU 238、墙钟 351ms**（报告 /tmp/smoke-report.json，evidence_class=simulator、simulated=true、verdict 词表 sim_*）；parity 模式 2 份语料逐项一致 all_pass=true（/tmp/smoke-parity.json）。
- 未入库件处置：`testbed/simulator/probe` 为 3.5MB ELF 构建产物，不入库原样留盘；第 5 步 parity 代码（internal/collection/parity.go + runner parity 模式）与第 4 步同文件不可拆，随本提交一并入库，第 5 步交付证据归副线 A 线文档。
- 提交：R1 提交（本条）。

### R2 B4 任务中心收尾 ✅（2026-10-30 晚，代码已在三提交〔bd8cecb/72fd1d4/4ad5c4a〕，本批交割）

- **PROGRESS 回填（三提交逐项记账）**：
  - bd8cecb（B4 子任务 a 后端）：统一任务中心——订单型任务行装配（`repo/tasks.go` EnsureOrderTask 幂等键 `deploy-order:<id>`，kind 按 order_type 映射 deploy|config_dispatch）+ task_events 事件流（seq 单调递增）+ 任务列表/详情/取消 API；终态经 SyncOrderTask 同步（cancelled 终态胜出）。
  - 72fd1d4（B4 子任务 b SSE）：GET /api/tasks/:id/events——DESIGN §4.4 全照录：连接建立即回放 seq>last_seq（Last-Event-ID 头优先、?last_seq= 兼容）、每事件三行 id/event/data、500ms 轮询续推、30s 无事件 `: ping`；fetch 流式读承载 Bearer（EventSource 不支持自定义头，禁令牌入 URL）。
  - 4ad5c4a（B4 子任务 c 前端）：任务中心列表+详情+SSE 直播页（fetch 流式读取）。
  - **语义边界（如实写清）**：①存量子订单不回填——任务行由引擎入队时装配（EnsureOrderTask 在 Enqueue 路径），B4 上线前已终态的历史订单不补建任务行；②续装时起入表——resume 重新入队的订单按同幂等键装配任务行（或回放既有行），事件流自此起 seq 递增；③取消=执行器真停——先撤执行上下文（Deploy.CancelOrder 真停指令，在途通道操作随取消上下文中止）再 CAS 任务行（仅 queued/running 可取消，终态 409 task_already_terminal），取消不触发自动回滚（8.2.6 只对判败生效）。
- **占位重投影 28=28**：实测 `GET /api/placeholders`（隔离实例 18083）=28 条（WP-04 5/WP-05 4/WP-06 8/WP-07 3/WP-08 3/WP-10 3/WP-11 1/二期初段 1）；`docs/PLACEHOLDERS.md` 重投影（WP-04 组 9→5，tasks 4 条出表）+ 文件头计数 32→28 与批次演进链补记；脚本核验：API 28=文档行 28、双向差集为空、头计数一致、分组一致——**逐条一致**。
- **router.go 注释整理入库**：缩进/措辞整理（B4 4 条注记、WP-06 表行缩进归位），零路由逻辑改动（diff 12 行全为注释行）。
- **SSE 真订单流实测（隔离实例 127.0.0.1:18083，独立库/主密钥，验后即弃）**：
  - 真实订单：POST /api/deploy-orders（install + dry_run，snmp-exporter → 本机靶机 r2b4-local-testbed〔127.0.0.1，mibdeploy，指纹 SHA256:fODCM/jkc9+cFKEisTV/36k3/g49AUa7xL1VsMpXAIs 登记值〕）→ 订单 1 / 任务行 1，引擎真执行（gate_precheck 真 SSH 通道+指纹比对通过）→ 预检 port_conflict 如实判败（9116 被 T6 遗留本机 exporter 占用——护栏真实生效）→ 任务终态 failed，事件流完整 14 事件。
  - **原始事件流证据**（/tmp/r2b4-evidence/sse-full.txt，prep/ 留档 sse-full.txt）：SSE 客户端（curl -N）接 `GET /api/tasks/1/events`，`retry: 3000` + id/event/data 三行帧，seq 1（任务行建立 queued）→ seq 2（running）→ seq 3（host running）→ seq 5（env_preflight_failed 判败显形）→ seq 7-12（六步骨架 pending 显形）→ seq 13（订单终态同步失败）→ seq 14（done，order_final=failed）。
  - **last_seq 续推锚点一例**（prep/ 留档 sse-anchor.txt）：`GET /api/tasks/1/events?last_seq=2` 重连——流自 **seq 3** 起（不从 1 重放），锚点语义实证。
  - 假 id 404 边界（非证据，留痕）：GET /api/tasks/999/events → 404 not_found；终态任务取消 → 409 task_already_terminal。
- tsbuildinfo：构建产物，工作树 diff 已 checkout 丢弃，不入库。
- 提交：R2 提交（本条）。

### R3 14.1 告警规则—指标绑定校验收尾 ✅（2026-10-30 晚，代码已在三提交〔552cf06/477b586/b43fe11〕，本批逐条实测留证；证据 /tmp/r14-evidence/）

- **14.1a 绑定校验拦截器（隔离实例 18083，vmalert 载体=演示实例 4，钉版单测 12 例在库）**：
  - 未声明指标拦截精确到组/规则/指标：固定回归样本 `ifInErrrorss` → 422 `alert_binding_violations`，明细「组 interface_health 规则 InterfaceErrorsHigh：未声明指标引用「ifInErrrorss」（expr 选择器）…」，响应 message 显形红线「只拦截不代修、无放行口」。
  - 契约外标签拦截：`rack="A1"` → 422，明细「契约外标签引用「rack」（expr 选择器 {ifInErrors}）生成侧标签契约（6.3.2+产物附着）…契约外标签永远不会被打上，条件永远不成立」。
  - **生成物零落库实测**：拦截前 config_versions=0 → 两例拦截后仍=0（仅合法样本落行）；合法样本（record+alert 引用 ifInErrors/device_id）→ 200 落版本 id=1（status=generated，零误拦）。
- **14.1b 存量回扫（POST /api/configgen/alert-binding-scan）**：
  - 回扫#1（3 合法版本）：versions=3 pass=3 **stock_cleared=true**，事实源规模计数显形（mibsem 48/字典 2/标签契约 22）。
  - 存量断链态：直接 DB 注入 14.1 前历史形态版本（id=4，夹具如实注记）→ 回扫#2：versions=4 violation_versions=1 **stock_cleared=false** +「存量断链未清（14.1.3）」注记，断链显形到组/规则/引用（group=interface_health / rule=LegacyStaleRule / kind=undeclared_metric / ref=ifInErrrorss / where=expr 选择器）。
  - 审计留痕：`alert_binding_backscan` 审计行 ×2（id=14/15，actor=admin，target=config_versions，append-only；动作常量 AuditActionAlertBindingScan 实名 alert_binding_backscan）。
- **14.1c 指标字典登记路径（POST /api/metric-dictionary）**：
  - 登记前引用 → 422，处置提示精确指向登记流程（「先在指标字典登记来源（14.1.4）…再重走生成」）；登记 `ups_battery_charge_percent`（type=gauge/unit=%/source_component=snmp-exporter/description 承载出处）→ created=true（id=2）；同键同内容幂等 → created=false 不重复登记；同键异内容 → 422 `metric_registered_conflict`「字典登记不许无声覆盖（出处纪律）；口径变更走变更流程留痕后修订」；登记后同一规则 → 200 落版本 id=2；字典清单可见（sysUpTime 种子+新登记）。
  - **标签校验降级跳过注记显形**：行为对比实证——平台声明指标 ifInErrors+契约外标签 rack → 422 拦截；外部登记指标 ups_battery_charge_percent+同标签 rack → 200 放行（登记流程即出处审查），回扫报告 Notes 显形「metric_dictionary 外部登记指标 1 个：其标签键不可枚举（字典 schema 无标签列），引用该类指标的表达式内标签校验降级跳过（登记流程即出处审查——14.1.4）」。
- 提交：R3 提交（本条）。

### R5 小项复核：dispatch 假 id 语义 ✅（2026-10-30 晚，实测为缺陷非既定语义→修为 404+单测）

- **实测（修复前，隔离实例 18083）**：`POST /api/config-versions/999/dispatch` → **500** `dispatch_failed "sql: no rows in result set"`（对照：真 id 假哈希 → 409 gate1_content_hash_mismatch 正常闸语义）；`GET /api/config-versions/999` → **500** `db_error`（同族）。
- **定性：非既定语义**。dispatch/service.go Plan 原文已有 `ver==nil → 404 not_found GateError` 分支，但 `GetConfigVersion` 对缺行返回 `sql.ErrNoRows` 而非 (nil,nil)——nil 分支不可达，裸驱动错误漏成 500；api 层 handleGetConfigVersion 的 `v==nil → 404` 死分支同因。两处都是作者已写 404 意图、repo 层契约（ErrNoRows 不映射）使其失活。
- **修复（最小口径，不动 repo 层契约——GetConfigVersion 另有 8+ 调用方依赖 err 语义〔引擎/回滚/回扫等部署关键路径〕，改契约波及面大且改失败模式）**：①dispatch.Plan 版本读取 error 路径加 `errors.Is(err, sql.ErrNoRows) → 404 not_found GateError`；②handleGetConfigVersion 同型归位（激活既有 404 意图分支）。单测 TestPlanFakeVersionIDNotFound（假 id → 404 not_found GateError 断言）随包全绿；全 internal 套件过。
- **修复后实测（隔离实例重编译重启复验）**：POST dispatch 假 id → **404 not_found**；GET 版本假 id → **404 not_found**。
- 注记：本条为 R5 指令内修复（「否则修为 404 并补单测」），拦截语义变更 loud 在案——非无声改动。
- 提交：R5 提交（本条）。

### R4 WP-03 整包遗留登记 + WP-02 评审前置登记 ✅（2026-10-30 晚，只登记+排期，不冒充完成）

- **WP-03 整包遗留（逐项，归 §5 剩余清单第 6 项，后续批次不做本包清偿）**：
  1. **B9 纳管七步向导**（T9）：snmpx/凭据/勾选集/实测面全就位，向导编排与逐步证据落库未做（独立批次）。
  2. **B12 端口级视图**（T11）：依赖向导产出的纳管完成设备；snmpx 实测能力就位。
  3. **凭据轮换四步状态化**：档案侧终点（改档全网生效）就位，四步流程状态机未做。
  4. **巡检/实测并发化**：check 对 200+ 台规模逐台串行 13m28s 实测在案——复用 batch 信号量模式即可。
  5. **批量前端入口**：D1 批量后端 API 已点亮+留痕，前端批量入口未做。
  6. **默认采集集页面化独立勾选页**：ConfigGenPage 开销账呈现已有，独立勾选页未做。
  7. **MIB 文本缺口**：RFC-1212、IANA-ENTITY-MIB、LLDP-MIB（seed/mibs/README.md 登记在案，外网不可达+gosmi 解析器局限 2 符号）。
- **WP-02 四席整包评审缺失（记为后续包前置）**：WP-02 代码层本轮 build/vet/test/smoke 全过，但无四席整包评审文件在案——下一轮 WP-02 整包验收须补四席评审文件，否则 WP-02 不得称整包通过。
- 纪律声明：R1-R3 未闭合期间不动 真机 包（本文件时序即证：R1/R2/R3/R5 先行闭合于本批次前段，Rocky 包后开工）。
- 提交：R4 提交（本条）。

### 副线 A/B 汇总（主线收尾记账；副线结论由并行会话产出，主线验证后收录）✅（2026-10-30 晚）

- **副线 A（模拟器第 5 步）已收口，主线验证收录**：b36e089（collection/report 回归用例集——41 对象逐条 OID 钉死、MaxRepetitionsForTier 分档锚点、Params.WithDefaults 零值补齐防回归、标量 .0 纪律真 UDP 断言、GETBULK 分段与越列即停、IsEmptyModule 口径、report 红线三钉住）+ 7dbbbaf（内部台账 证据文档）。主线复验：simulator 六包 `go test -count=1` 全绿（钉版）；其文档与主线 R1 冒烟互证（6/6 sim_pass、parity SIM-PASS×2）。第 4/5 步就此全闭合。
- **副线 B（G3 + 链图单测）已收口，主线验证收录**：1d5ab67（g3_gate_test.go 八例——ResumeGuards/ReconcileInterrupted/ResumeResetSemantics/ResumeEngineCycleReruns/AggregateStatusTruthTable/RetryableChannelClassification/FailureClassMapping/RetryBackoffLadder）+ 84904c5（router_graph_test.go 四例 + service/graph_test.go——空集 []、演示打标、node/edge 404 与状态合成）。主线复验：deploy+api 两包 -run 全 PASS。**TASK 验收条件 7 的「链路图后端单测已补齐且全绿」就此满足；G3 门禁四项（状态机守卫/ResumeReset/终态聚合/重试分类）全部清偿，§5 剩余清单第 8 项 G3/R5 的 G3 部分销账（R5 已于本批次闭合）**。
- 边界复核：两线提交均只动各自领地（testbed/simulator 测试+线文档；backend 测试文件零生产代码改动），与本线提交交错不冲突；三线共用工作树，各提交均按文件点名 add（无 git add -A）。

### 真机部署校验包：开工 + 前置门禁（**卡在登录通道，待用户提供凭据**）（2026-10-30 晚）

- **开工行**：R1-R5 闭合后按 TASK 进入 真机 主线；内部台账 已建（首次提交随本条）。
- **已完成实测**：网络可达（ping 2/2，RTT 0.375ms）；SSH 开放（三算法 host key 全取，指纹登记入 prep §2——ED25519 `SHA256:LVNONVO3…ntMqc`）；机器身份反查（MAC 00:0c:29:24:21:47 VMware VM；/root/me4-fc 真机对接报告〔只读〕证实为 真机 10.1 root 机器、SELinux Enforcing、NVMe 根盘、multipath 套件为其测试所装且保留——隔离纪律关联面已登记）。
- **登录通道全量排查未通过（阻塞点，细节 内部台账 §3）**：本机无私钥（authorized_keys 两把公钥私钥均在用户 Hana/freebuff 侧）；packer 构建凭据、Nebula 平台登记口令全拒；MAAS 库（5433 只读）与 Nebula 9200/9300 两库（只读）全文检索 MAC/IP 零命中——该 VM 不在实验室任何装机系统登记内。**root@192.0.2.120 口令/私钥只在用户侧。**
- **阻塞声明（按 TASK 门禁「纳管失败先停在纳管步」）**：无登录凭据则纳管/部署/下发/演练/清理全部无法开工；本包不冒充推进。待用户提供 ①root 口令或 ②授权注入部署公钥（推荐，与 mibdeploy 本机形态一致）后，按 内部台账 §4/§5 登记并执行。
- 提交：本条 + 内部台账。

## 副线 B：链路图真数据核对（只读，2026-10-31 09:31–09:41）

- **结论**：`/api/graph` 两视图均 0 节点 0 边、available=false，而主线 真机 实例库内主机 1 台/15 实例全 running/设备 1 台俱在、真机 18 件 mibui-* 服务全 active、VM 数据面 58 条真实 SNMP 序列（up{device_id="1"}=1）——**图没吃真实数据的根因是全后端唯一 graph_nodes/graph_edges 写入方=演示种子（seed.go:343/371），部署回写落图与拓扑快照导入两条通道在代码中不存在**；非主线未跑，是写路径缺失。证据与逐项核对入档 **内部台账**（供与主线 graph-reality-check 对账）。
- 逐项：图节点/图边=图错（回写通道缺失）；syslog-ng 真机在跑无实例行=数据错（单 17 health_probe 判败未回写，与主线在途 selectHealthProbePort 修复同案）；组件视图空态 reason「尚无主机/实例/设备档案入库」与库事实不符=接口错；四源合成未落地/边 series 501/拓扑导入 501=设计内占位如实登记；演示零冒充（demo:false 实例）与假 id 404 诚实=通过。
- 真实关系五条已取证供回填对账：vmagent→VM(remoteWrite 8428)、vmagent→snmp-exporter(prometheus.yml 9116)、snmp-exporter→设备1(cred_2→snmpd 161)、vmalert→VM(datasource 8428)、vmalert→alertmanager(notifier 9093)；telegraf 配置文件为空、无配置级关系证据如实无边。
- 纪律：全程零写（API 只 GET、SSH 只读命令、库 mode=ro；8428 隧道系主线所建未动）；不碰主线在途文件（TASK.md、deploy/dispatch 七文件与五测试）；主线未完成项出 §4 补测清单（图回填后节点/边/健康色/下钻/前端五组回填点）待其结果回填，不代收。

### 真机部署校验包：执行与收尾 ✅（2026-10-31，凭据到位后全程实跑；细节台账 内部台账 §4-§12）

- **开工对账**：SPEC sha256=20da3b20…37f5 与任务书一致；磁盘基线 du 360M/可用 15G（收尾 359M/15G，无异常）；R1-R5/副线 A/B/模拟器第 4/5 步沿用既有闭合结论未重做。
- **凭据解锁（用户侧）**：Hana 生成专用密钥 `/root/.ssh/id_mibui_rocky`（指纹 SHA256:cULYeSAKGL6EinInJbMp5sAf3lPfpRPhNva6EvaBTIs 实测一致）注入 .120 root authorized_keys；host key 三算法指纹与 prep §2 登记值逐位一致（ED25519 用于平台通道，禁"本次信任"路径贯穿全部订单）。
- **Rocky 侧系统准备（逐项留痕可回滚，prep §4 台账）**：mibdeploy 专用账号（口令锁定+journal 组）、sudoers 命令级白名单（start/stop/restart mibui-*；vmalert 在场后按 testbed-ssh.md §1.6 预登记启用 kill --signal=HUP，平台 DefaultWhitelist 同批扩项）、/opt/mibui-testbed 部署根、firewalld 富规则 22 条（源限 192.0.2.143）、net-snmp 靶机（v2c mibui-ro）+ syslog-ng/freeipmi/unzip 包、17 份 mibui-* 单元管理员预置（T7 同类：syslog-ng 带 CAP_NET_BIND_SERVICE；慢绑定组件 ExecStartPost 宽限）。
- **制品链**：18 件全部官方 release/源码构建（版本全按 内部台账 钉版），官方 checksums 可核件全过、无校验发布物件如实 pending_verify（redfish/telegraf tar/syslog-ng-distro/topology 自研）；github 间歇拒连以 --resolve 可达 IP 绕行。sha256 台账 内部台账。
- **纳管**：平台隔离实例 127.0.0.1:18084（独立库/主密钥/demo:false）+ 凭据档案（device_config_ssh，掩码出参）+ 主机档案（指纹=登记值、status=unknown）→ dry-run 探活单：**预检 6/6 真值 pass**（channel_ready/fingerprint/disk 20%/port/clock 13ms/runtime 缺席注记）+ 副作用步骤设计性 skipped。
- **步骤 3 部署校验（18 件逐件有结论，跳过为零；订单 1-19，台账 prep §6）**：核心 5+alloy/blackbox/ipmi/promtail/redfish/telegraf/telegraf-gnmi/topology/grafana/loki 共 15 注册表件平台单部署**通过**（产物投递+远端哈希对账+白名单 systemctl+健康探活 200；无注册端口件健康步如实跳过）；syslog-ng 部署步✓/健康步**判败**（引擎 HTTP-only 语义 vs 注册探活类型=process，exit 28=TCP 已连 514 等 HTTP 超时；服务本体与数据面实测正常——UDP 514 实发落盘核对）；tempo/pyroscope 平台单 **422 unknown_component**（注册表无条目）+ 手工部署可运行性验证 ✓（platform_extension 不接入）。数据面复核：**17 组件端点从平台侧全 200** + syslog 落盘 + SNMP 直采真值（dataplane-sweep.txt）。categraf=生成目标条目不计部署（19=18+1 账对上）。
- **步骤 4 dispatch 真下发（VM 在场分支全链真值；订单 20-29+版本 1-8，台账 prep §7）**：采集链引导单携 configgen 产物上机（snmp.yml v1 0600 cred://2 回填+vmagent 抓取配置 v2）→ up{device_id="1"}=1 进 VM。**snmp-exporter v1（单 20）+v5（单 23）两轮真下发：三闸+闸四+五项 P0+抽验全过→备份滚动→0600 物化→白名单 restart→三步终判全过→active 推进**；**vmalert v8（单 29）全链通过：validate 短跑+白名单 SIGHUP+进程存活→三步终判全过→active**（T6 注记未实测的 reload 路径就此真机闭合）。vmagent/telegraf/telegraf-gnmi=有生成面**无下发面（生效矩阵锁定 422 effect_matrix_locked）**——既定安全闸（仅 snmp-exporter×snmp.yml 与 vmalert×告警规则 verified=1），不越权改矩阵，矩阵回填归核实表扩展批次；其余 11 件无配置生成面逐件注明。
- **步骤 5 判败回滚真演练（订单 30-40+版本 9-14，台账 prep §9）**：9116 占位注入→dispatch 判败停滚→**自动回滚单完整走通一次（单 39/40：判败 failed→回滚单 rolled_back→基线 v9 active 保持→服务 /metrics 200 自动恢复）**；前四演的注入清理竞态真实触发**双败挂起语义 ×4**（audit dispatch_double_fail_hang：停自动动作/禁横跳/人工处置留痕不冒充已通知）+人工恢复路径实测；版本单调守卫拒 active 重复下发、演练注入零残留。
- **实测发现 14 处，全部当批修复+单测（prep §8 逐条）**：①preflight docker 缺席判败→runtimeReadyVerdict（127=缺席注记 pass，daemon 故障仍判败）；②健康探活取口优先 protocol=http（alloy 514 错位）；③慢绑定竞态→单元宽限；④预检端口占用 vs 在场组件重部署→观察项（upgrade 豁免归 B6）；⑤syslog-ng 目录属主；⑥engineOf 回落 artifact.engine；⑦试加载按引擎分派旗标（vmagent dryRun/telegraf 常驻/vmalert 全旗标）；⑧normalizePath 保留登记基名（vmalert rules.yml）；⑨预效段失败版本收口缺位（登记）；⑩reload 校验命令补 -datasource/-notifier/-remoteWrite；⑪effectReload exit-124 成功形态被误杀→按 RunResult 判；⑫步三 module 合并标签→子串正则；⑬无 module 语义产物 OID 面检查不适用门控；⑭**部署回写图投影补齐**（graph_nodes/edges 原仅 demo 种子写入→repo.UpsertGraphProjectionForDeploy+引擎接线+单测+存量同构回填）。观察项：deploy 包满载下 cancel 事件流用例偶发窗口超时（单跑 3/3 过，非本批改动面）。
- **链路图真数据核对（验收 7；prep §10）**：API 节点 16（host testbed-host+15 组件实例，真实键名，**[演示] 前缀零命中**）+边 9（remote_write/query/scrape/depends_on，origin=config_ref）+data_time 显形；节点下钻组件/实例/生效矩阵真值；**前端页**（/tmp 副本代理 18084，仓库零改动）登录渲染「节点 16/边 9（护栏 280/800）」+ 主机分组+依赖边画布（截图留档）+全灰未知+无演示横幅；VM 停机一例：全场保持「未知」置灰无绿色（graph.go 明示四源合成本体未实现〔WP-01 契约〕——方向与验收一致，本体归后续包，如实登记）。
- **步骤 6 收尾清理（五列对账+系统级恢复，全部完成；prep §11）**：18 组件进程×端口×目录×数据×单元五列全清（平台侧回验全 000）；sudoers/账号/防火墙 22 条/snmpd 原配置/包（rpm 467=基线 467，无残留；unzip/zip 预装连带多卸已装回）/单元 17 份//tmp 与 /root 台账全清；**multipath 关联面（multipathd inactive、无 /etc/multipath.conf）与 /root/me4-fc 零改动（首尾两次实测一致）**；用户侧工件（mibui-*.pub、prompt-rocky2.txt、root authorized_keys 注入键）原样保留。Ubuntu 侧实例/隧道/preview 停止，含主密钥明文与 SSH PEM 的工作区整目录删除不保留，无敏感材料证据入库 内部台账（13 件）。
- **验收条件对照**：1✓（R1-R3 沿用闭合+本包开工/收尾行+HEAD 一致）；2✓（prep §4 台账）；3✓（18 件逐件结论，跳过零）；4✓（snmp-exporter×2+vmalert 三步终判证据在案，锁定/无面件逐件注明）；5✓（判败→回滚单 40 rolled_back→基线 active，另双败挂起实战）；6✓（清理对账+multipath 零改动+构建/vet/test 全过+占位 28=28 未动+凭据明文零入档+审计只增+501 维持）；7✓（API+前端真数据 16 节点 9 边 0 演示标+下钻+VM 停机置灰+图投影单测全绿）。通用质量线：本批 backend 改动 vet/test 全绿（dispatch/deploy/repo 包），前端零改动。
- **遗留交接**：生效矩阵 verified 回填流程（三件解锁前置）、预效段失败版本收口、upgrade 端口豁免、健康四源合成本体（WP-08/后续包）；promtail EOL/redfish 与 telegraf 校验 pending_verify 口径不变。
- 提交：本条 + 内部台账 执行台账 + 内部台账 + backend 修复批（另行提交）。

## fix-gosmi 批次：telegraf 生成器补 snmp_translator="gosmi"（返工书 2，2026-11-01）

- **解冻面收口**：`assembleTelegraf` 产物固定输出 `[agent] snmp_translator = "gosmi"`（telegraf.go:45-52，
  生产门 P0——netsnmp 通道表列解析在 net-snmp 5.9.4 全判败，真机实证 内部台账 F1-F3）；
  只影响 telegraf 引擎产物，vmagent/snmp_exporter/categraf 生成路径零改动。golden 两份回写各+3 行（逐字评审），
  新钉死测试 `TestGoldenTelegrafGosmiTranslator`（该行必须在 [agent] 段内+其他三引擎产物零命中）。
  钉版工具链 build/vet/test 全绿。提交 956a60c。
- **真机复验（可丢弃工作区路线，只测不装）**：平台正规 HTTP 链（一次性实例 18145，schema v12、
  种子校验和 5107ed78）生成 telegraf 产物（version 1 draft，2763B）→ 真机 telegraf 1.40.2 真跑：
  对照轮（去该行）= entPhySensorTable 判败 exit=1（P0 复现）；带行轮=零 E!、--test 直出 ifXTable/ifTable
  ×3 接口+hrProcessorLoad+sysUpTime、330s 常驻全程存活且 t=308s（首个 300s 周期后）:9273 全量出数。
  清理对账全绿（rpm 476 守恒、endpoints 线足迹与 snmpd 他线靶机原样、multipath/me4-fc 红线零触碰），
  内部台账 §20 登记。
- 证据 13 件 内部台账（零 community 明文核验过）；报告 内部台账
  （改动行号/golden diff/真机四轮/清理对账/遗留三项登记）。
