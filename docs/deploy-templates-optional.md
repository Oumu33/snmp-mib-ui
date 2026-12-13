# 可选组件（含扩展条目）部署模板字段级定版（WP-02 T9）

> 性质：grafana / loki（在册 optional 两件）与 tempo / pyroscope（设计扩展条目两条）的部署模板**字段级定版底稿**。
> 纪律：每字段三选一出处——源仓库 compose 实物 / 官方文档 / **待核实**；核不实的一律标「待核实（保守口径：TCP 端口 + /metrics 可读双条件）」，禁写成已定。本文件不改种子口径（16 件不变、categraf 不立组件记录），不改 DESIGN §6 生效矩阵判定（四件生效方式维持 pending_verify、按重启处理），不改 §16 待核实判定口径——§16 的回填机制见文末「回填指引」。
> 版本基线参照 `内部台账`（2026-10-29 快照，部署前须重核）；镜像 digest 一律 `digest_pending`（SPEC 10.1.0：浮动 tag 不入版本库，部署时实测锁定）。
> 源参照（只读）：`/root/zcode-run/src/Monitoring-deployment/`。

## 通用定版（四件共用）

| 字段 | 定版 | 出处 |
|---|---|---|
| image 引用纪律 | 镜像名 + digest 锁定；浮动 `latest` 禁入版本库 | SPEC 10.1.0 + 源 compose 全浮动 tag 实况（WP-01 开工登记） |
| 凭据注入 | 模板/环境变量中的口令位一律平台引用注入，禁明文入模板正文与计划原文 | §10.4.2、014.1 变量集口径 |
| 生效方式 | **待核实（保守口径：按重启处理、下发锁定）**——四件全维持 DESIGN §6 pending_verify | DESIGN §6；源仓库无 reload/信号证据 |
| 部署预检 | 磁盘/端口/依赖预检 + 已知冲突对必查（alloy×syslog-ng 514、alloy×tempo OTLP 同机互斥） | DESIGN §10 |

## 1. grafana（在册 optional；category=viz）

| 字段 | 定版 | 出处 |
|---|---|---|
| display_name | Grafana | 注册表（seed components.yaml，与 SPEC 10.1 一致） |
| role | 可视化看板组件（部署选项）；平台默认看图为原生实现，平台功能完整性不依赖本组件 | 注册表 role 字段（两层规则，SPEC 1.4） |
| tier | optional | 注册表；源仓库无独立排除依据，按「部署选项」定 |
| image | `grafana/grafana`，digest_pending（基线版本 13.3.0 参照 version-baseline §〇.8） | **compose 实物** `docker-compose.yaml:81`（`grafana/grafana:latest`）；版本号=官方 release 实测（version-baseline） |
| ports | 3000/tcp http | **compose 实物** `docker-compose.yaml:86`（`"3000:3000"`） |
| depends_on | victoria-metrics | **compose 实物** `docker-compose.yaml:83-84`（`depends_on: victoriametrics`）+ provisioning 数据源指向 VM |
| health_probe | http_endpoint `/api/health` | 官方文档（Grafana HTTP API health 端点）；与注册表 health_probe.verified=true 一致（探活口径） |
| config_files | `provisioning/datasources/loki.yml`、`provisioning/dashboards/default.yml`、`dashboards/*.json`（logs-explorer/network-overview/network-topology/server-overview） | **config 实物** `config/grafana/`（compose 挂载 `./config/grafana/provisioning` 与 `./config/grafana/dashboards`，docker-compose.yaml:89-90） |
| data_dirs | `/var/lib/grafana`（init_action=create；dashboards 子路径为只读素材挂载，非数据目录） | **compose 实物** `grafana-data:/var/lib/grafana`（docker-compose.yaml:88）+ DESIGN §17 台账 |
| 环境变量 | GF_SECURITY_ADMIN_USER / GF_SECURITY_ADMIN_PASSWORD（部署时平台注入，禁明文入库）/ GF_INSTALL_PLUGINS=grafana-clock-panel | **compose 实物** `docker-compose.yaml:92-94`（`${GRAFANA_ADMIN_USER:-admin}` 等） |
| effect_mode | **待核实**（pending_verify、按重启处理） | DESIGN §6 矩阵 |

## 2. loki（在册 optional；category=log）

| 字段 | 定版 | 出处 |
|---|---|---|
| display_name | Loki | 注册表 |
| role | 日志存储与查询组件（部署选项）；平台原生日志功能不依赖它（两层规则，SPEC 1.4） | 注册表 role 字段 |
| tier | optional | 注册表 |
| image | `grafana/loki`，digest_pending（基线 v3.7.9 参照 version-baseline §〇.10） | **compose 实物** `docker-compose.yaml:205` / `docker-compose-logs.yml:6`；版本号=官方 release 实测 |
| ports | 3100/tcp http（查询与摄入 API）、9096/tcp gRPC | **compose 实物** `"3100:3100"`（docker-compose.yaml:208）；gRPC 9096=**config 实物** `config/loki/loki.yml` `grpc_listen_port: 9096` |
| depends_on | （空） | **compose 实物**：两处 compose 的 loki 服务均无 depends_on |
| health_probe | http_endpoint `/ready`（3100 端口） | 官方文档（Loki readiness）；注册表 verified=false 维持——部署实测通过后才回填 verified=1 |
| config_files | `loki.yml`（主 compose 挂 `/etc/loki/loki.yml:ro`；logs 变体挂 `/etc/loki/local-config.yaml`——同一实物两处挂载点，部署模板取主 compose 口径） | **compose 实物** `docker-compose.yaml:210` + `docker-compose-logs.yml:11`；config 实物 `config/loki/loki.yml`（auth_enabled=false、http_listen_port=3100） |
| data_dirs | `/loki`（init_action=create） | **compose 实物** `loki-data:/loki`（docker-compose.yaml:213）+ DESIGN §17 台账 |
| 附加挂载 | `/loki/rules:ro`（告警规则只读挂载；平台不消费） | **compose 实物** `docker-compose.yaml:211` |
| effect_mode | **待核实**（pending_verify、按重启处理） | DESIGN §6 矩阵 + 注册表 effect_note |

## 3. tempo（设计扩展条目；origin=platform_extension——不进种子清单、平台不接入其数据）

| 字段 | 定版 | 出处 |
|---|---|---|
| display_name | Tempo（设计扩展条目） | DESIGN §2/§3.4 + seed design_extension_entries |
| role | 分布式追踪后端（LGTMP 的 T 位）；**平台不接入其数据、不开发其消费面**，在册仅表示可经部署引擎部署 | seed design_extension_entries 注记（SPEC 10.1 同口径） |
| tier | extension（optional） | DESIGN 登记 |
| image | `grafana/tempo`，digest_pending（基线 v3.1.1 参照 version-baseline 附注） | 官方文档 / Docker Hub（版本号官方 release 实测）；**源仓库无 tempo compose 实物**——镜像名以官方发布物为据 |
| ports | 3200/tcp（HTTP API 与内部端点）；OTLP 4317 gRPC / 4318 HTTP（接收口，与 alloy 同机互斥——部署预检必查，DESIGN §10 冲突对） | **官方文档**（Tempo HTTP API 3200；注意 2.8 版起默认自 80 改 3200，模板须显式设 `http_listen_port: 3200`）；4317/4318=官方 OTLP 接收口径，**部署模板定版（WP-04）时逐项复核** |
| depends_on | **待核实**（无 compose 实物；正式部署形态定版时按模板落，禁凭「通常连 VM」推断写定） | 无源证据——按本文件纪律标待核实 |
| health_probe | http_endpoint `/ready`（3200）——**判定口径维持待核实（保守口径：TCP 3200 + /metrics 可读双条件）**，部署实测后按 §16 机制回填 | 官方文档 `/ready` 端点存在；DESIGN §16 探活行维持待核（本文件不改判定口径） |
| config_files | **待核实**（源仓库无 tempo 配置目录；正式部署模板按官方最小配置落，落时逐文件登记） | 无源证据 |
| data_dirs | **待核实**（DESIGN §17 台账 tempo=pending） | DESIGN §17 台账 |
| effect_mode | **待核实**（pending_verify、按重启处理） | DESIGN §6 矩阵 |

## 4. pyroscope（设计扩展条目；origin=platform_extension——平台剖析功能由按需 pprof 原生实现，与此组件无关）

| 字段 | 定版 | 出处 |
|---|---|---|
| display_name | Pyroscope（设计扩展条目） | DESIGN §2/§3.4 + seed design_extension_entries |
| role | 持续剖析后端（LGTMP 的 P 位）；平台不接入其数据；平台剖析=按需 pprof（WP-11 原生实现，与部署此组件无关） | seed design_extension_entries 注记 |
| tier | extension（optional） | DESIGN 登记 |
| image | `grafana/pyroscope`，digest_pending（基线 v2.4.2 参照 version-baseline 附注） | 官方文档 / Docker Hub；**源仓库无 pyroscope compose 实物** |
| ports | 4040/tcp（`server.http_listen_port` 默认） | **官方文档**（Pyroscope configuration parameters：默认 4040） |
| depends_on | **待核实**（同 tempo：无源证据，禁推断写定） | 无源证据 |
| health_probe | **待核实（保守口径：TCP 4040 + /metrics 可读双条件）**——DESIGN §16 登记 `/status` 为候选探活位，部署实测后回填 | DESIGN §16 探活行（pyroscope /status）；官方 /ready 未见专门文档页，按 §16 保守口径维持待核 |
| config_files | **待核实**（无源证据） | 无源证据 |
| data_dirs | **待核实**（DESIGN §17 台账 pyroscope=pending） | DESIGN §17 台账 |
| effect_mode | **待核实**（pending_verify、按重启处理） | DESIGN §6 矩阵 |

## 与 DESIGN §16 的关系及回填指引（只登记指引，不改判定口径）

- 本文件是 §16「探活端点 / 端口」两行中 tempo、pyroscope 条目的**定版素材暂存地**：出处为官方文档的值（tempo 3200、pyroscope 4040）在部署实测（基线版本 /metrics 原文对齐）通过前**不进入判定链**（§16 总则），只作部署模板与预检输入。
- 回填动作（WP-04 部署模板定版时执行）：①按本文件「待核实」行逐项部署实测；②实测通过后将值回填注册表（components.yaml 由 seedgen 重生成链路）并把 §16 对应行收敛为已核实——回填时须在 PROGRESS.md 留实测原始输出；③生效方式四件维持 pending_verify 直至 §6 逐组件关闭（SPEC 10.2.1 digest 补锁在前）。
- 本文件禁改注册表种子口径：grafana/loki 的在库字段值以 `backend/seed/components.yaml`（seedgen 产物）为唯一事实源，本文件与其不一致时以种子为准并在此登记差异。
