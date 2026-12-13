# 占位清单（task-fix-placeholders 批次后重投影）

> 口径：未实现的接口一律返回 501（统一错误结构 `{code, message, details}`）并登记 placeholder_apis 表；
> 禁写壳返成功装实现（SPEC 13.4）。本文件由服务运行时 `GET /api/placeholders` 投影生成，与库内登记逐条一致。
> 契约定版见 DESIGN.md §4；每个占位条目的 `planned` 为实现归属工作包。
> WP-04 主链批次后 43 条 → WP-04 批次二（dispatch 点亮不减表）+ 并行 WP-03 MIB 批次点亮 11 条 → 32；
> B4 任务中心批次点亮 4 条（tasks 列表/详情/取消/SSE 事件流出表）→ 余 28；图回填批次点亮 2 条
> （topology/ingest 主路径 + snapshots 别名出表）→ 余 **26**；新增点亮（不进占位表）：
> POST /api/config-versions/:id/dispatch（三闸+闸四+五项校验+高危四类+8.2 三步终判链）、
> POST /api/configgen/alert-binding-scan（round12 14.1b 存量绑定回扫）、
> GET/POST /api/metric-dictionary（round12 14.1c 指标字典登记层）、
> POST /api/topology/ingest 与 POST /api/topology/snapshots（C5 拓扑唯一事实源：设备类图节点 +
> discovery 边落库 + 全量快照衰减；出处 内部台账）、
> GET /api/graph/edges/:id/series（边 primary 曲线 #10 点亮：服务端按边派生查询代理查 VM，
> 前端禁传查询语句，与 L1 下钻同口径；出处 内部台账）、
> WP-06 配置管理写侧批次点亮 8 条（drafts/PUT draft/validate/drift-check/adopt/adopt-confirm/rollback/
> versions——SPEC 9.3 编辑/收编/漂移/回滚链；出处 内部台账）→ 余 17；
> WP-05 Agent 上报面批次点亮 4 条（register/heartbeat/reports/events——监控面协议 DESIGN §13.3；
> 出处 内部台账）→ 余 13。新增点亮（不进占位表）：
> POST /api/hosts/:id/agent/registration-code（WP-05 一次性注册码发放，admin/operator + 审计）；
> task-fix-backups 批次点亮 3 条（POST /api/backups 创建 operator/admin、GET /api/backups 列表登录即可、
> POST /api/backups/:id/restore 恢复武装仅 admin——停服换文件口径，接口不在线覆盖库文件，
> 出处 内部台账）→ 余 10；
> task-fix-placeholders 批次点亮 2 条（GET /api/quality/silent-devices 采集质量查询——消费四源合成
> 最近一轮投影静默清单/新鲜度/缺失 series，B11「不另起判定」口径；POST /api/logs/search 原生日志检索
> **L1 范围**——平台自身日志+部署订单步骤日志+任务事件/终态，时间/级别/关键字/游标分页，
> 设备 syslog 月分库 FTS5 全链仍归 WP-08，出处 内部台账）→ 余 **8**；
> task-h1-search 点亮 1 条（GET /api/search 全局搜索一口，SPEC B14）→ 余 7；
> task-h3-events 点亮 1 条（GET /api/events 站内事件中心读侧，SPEC B17；事件表
> platform_events 随迁移 0017 落地，产生方接线归各产生方批次）→ 余 **6**。
> V-A 收回合并注记（2026-11-18，协调线）：evn 分支另有 wp10-a1 批次点亮执行面三条的
> 分支叙事，未随本次收回并入（WP-10 冻结口径维持，见正文 WP-05 节），本文件以 main
> 运行时登记为准，总数不变。
> wp10-a1 批次点亮 3 条（POST /api/agent/v1/orders/pull|receipts|logs——SPEC 11.7 执行面端点，
> 出处 内部台账）→ 余 **5**。
> 2026-11-21 三分支合并注记：wp10-a1 执行面三条已随 evn-main 合并收回并入 main（装配与路由面齐备），占位余 3（公开回滚 501 红线／通用取数口／graph/path）；点亮判定以合并后三闸＋活体复验为准。
> ZV172 批次新增点亮（不进占位表，总数不变）：GET /api/quality（GET /api/quality/silent-devices 的
> 同 schema 直查入口——同一四源合成投影管线同一响应（api/quality.go runQualityOverview 单一事实源）；
> 原直查 501 系 NoRoute 兜底非占位登记面，出处 内部台账）。
> 缺口批二 A6 点亮 1 条（GET /api/settings 平台设置事实投影——只读真实设置事实：seed_meta 键位/
> schema 版本/主密钥指纹/采集配置账计数/health_policies 阈值，无存储类目如实缺省＋原因禁编数据；
> B15 设置页契约未定版本口非其替代，无写侧；出处 内部台账）。
>  批次新增点亮（不进占位表，总数不变）：GET /api/logs（POST /api/logs/search 的 query 参数
> 直查入口——同一 L1 管线同一响应 schema（api/logs.go runLogsSearch 单一事实源）；原直查 501 系
> NoRoute 兜底非占位登记面，出处 内部台账）。

- 占位接口总数：**3**（WP-01 完结 68 → WP-02 完结 60 → WP-03 生成链批次 46 → WP-04 主链批次 43 → WP-03 MIB 批次 + WP-04 批次二后 32 → B4 任务中心批次后 28 → 图回填批次后 26 → 边 series 下钻点亮后 25 → WP-06 写侧批次后 17 → WP-05 Agent 上报面批次后 13 → task-fix-backups 批次后 10 → task-fix-placeholders 批次后 8 → task-h1-search 后 7 → task-h3-events 后 6 → 2026-11-21 三分支合并收回 wp10-a1 后 3）

## WP-04（1 条）

| 方法 | 路径 | 功能 |
|---|---|---|
| POST | `/api/deploy-orders/:id/rollback` | 回滚（红线有意保留：用户冻结令；配置回滚另有 config-versions 通道已点亮） |

> 站内事件中心（`GET /api/events`，B17）已随 task-h3-events 点亮出表：platform_events
> 读侧（kind/severity/read/时间窗筛选 + 分页，事件表随迁移 0017 落地）；产生方
> （部署引擎/备份服务/健康合成）接线未到，表为空时如实空态；标已读写端点不在
> 占位清单内，未自创。

> 采集质量查询（`GET /api/quality/silent-devices`，B11）已随 task-fix-placeholders 点亮出表：
> 只读 health_observations 最近一轮四源合成投影（静默设备=源四新鲜度 down；静默实例=有部署且
> 源三数据面 down；数据新鲜度列表=源四逐行；缺失 series=合成取证 selector 零样本），
> 不另起判定、不编数据；无合成记录如实 available=false（出处 内部台账）。

## WP-05（0 条——Agent 上报面批次点亮出表；出处 内部台账）

> 监控面四条已全数点亮：POST /api/agent/v1/register（一次性注册码换 agent_id+token，注册码即焚）、
> /heartbeat（30s 心跳+自身状态）、/reports（全量快照 60s+启动即报）、/events（增量事件审计补报）。
> 鉴权分层：register 注册码；其余三口 Agent 令牌（平台只存哈希）+ machine-id 换绑拒绝并告警。
> 平台侧响应只读指令位 {server_time, acked_seq, want_full_report}；(agent_id,seq) 去重。
> 注册码发放：POST /api/hosts/:id/agent/registration-code（新增点亮，不进占位表）。
> 执行面三条（orders/pull、receipts、logs）维持 501 随 WP-10；回滚端点红线不受影响。

## WP-06（0 条——写侧批次点亮出表；出处 内部台账）

> 配置在线编辑 12 条已全数点亮：读侧四条随 WP-03 生成链批次、dispatch 随 WP-04 批次二、
> 写侧八条随 WP-06（建草稿/改草稿/校验/漂移对账/收编两步/公开配置回滚/版本列表）。
> 配置回滚只走 config-versions 通道；部署单回滚（deploy-orders/:id/rollback）维持 501（WP-04 红线）。

## WP-07（0 条——task-fix-backups 批次点亮出表；出处 内部台账）

> 平台备份三条已全数点亮：POST /api/backups 创建（operator/admin，VACUUM INTO 在线快照，
> 主密钥文件不打进备份——includes 注明 key_included=false）、GET /api/backups 列表（登录即可，
> 透出待恢复状态与恢复口径）、POST /api/backups/:id/restore 恢复武装（仅 admin：sha256 复核 +
> 自动 pre-restore 预备份 + 生成恢复脚本 + seed_meta 置待恢复状态）。
> 恢复走「停服换文件」：换文件与重启由脚本在停服状态完成，接口不在运行中覆盖当前库文件。
> 部署单回滚（deploy-orders/:id/rollback）维持 501 红线不受影响。

## WP-08（1 条）

| 方法 | 路径 | 功能 |
|---|---|---|
| POST | `/api/metrics/series` | 通用取数口（#9 护栏） |

> 原生日志检索（`POST /api/logs/search`，#11）已按 **L1 范围**点亮出表（task-fix-placeholders）：
> 数据源=platform_logs（平台自身日志：HTTP 访问+应用日志，logsink 异步落库）+ deploy_orders.steps
> 投影 + tasks/task_events 投影；时间窗/级别（info<warn<error 该级及以上）/关键字 AND/游标分页
> （(ts,key) 双键 keyset，DESIGN #11「禁 offset」沿守）。**L1 之外的设备 syslog 月分库
> （独立 SQLite + FTS5 + 摄入器 + syslog-ng 链，DESIGN §3.7/§11.1）仍归 WP-08 全链**，
> 接入后本口扩展 device_id/severity_max/facility/program（出处 内部台账）。

## WP-10（0 条）

> 执行面 orders 三条已随 WP-10 缺口清单 A-1 批次点亮出表（wp10-a1-①/②）：`POST /api/agent/v1/orders/pull`
> （拉单，一次至多 1 单、同单重复 pull 返回同包、execution_token 随包、revoked_token_ids 捎带、
> server_time 锚点）、`POST /api/agent/v1/orders/receipts`（回执批量落库+订单状态投影+令牌续租/收还）、
> `POST /api/agent/v1/orders/logs`（执行日志分片，单片 ≤64KB/每单 5MB 超限 413）——SPEC 11.7 端点表、
> DESIGN §13.4；实现 backend/internal/api/agent_orders.go + service/agentorders + 迁移 0017。
> 平台侧最小发单/查看口 POST/GET /api/agent-orders（admin/operator+审计，不进占位表）。
> **缺口账面不变**：响应体扩展位 pending_orders/min_proto_required（A-2）、订单封包签名完备面之外的
> 令牌吊销/仲裁（A-4 残余）、ledger 对账（A-5）、Agent 执行引擎 B 面全部、安全面 C 面全部仍按
> 内部台账 登记。

## WP-11（1 条）

| 方法 | 路径 | 功能 |
|---|---|---|
| GET | `/api/graph/path` | 路径查询契约骨架（#12；实现可占位 501） |

## 二期初段（0 条——全局搜索已随 task-h1-search 点亮出表）

> 全局搜索一口（`GET /api/search`，B14）已点亮：设备/OID/主机/组件四类分组返回，
> OID 组与 OID 树同一权威、扫描截断如实显形（见 api/search.go）。
