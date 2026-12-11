# mibui-fusion —— SNMP 监控平台

**简体中文** | [English](README.en.md) | [繁體中文](README.zh-TW.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Español](README.es.md) | [Français](README.fr.md) | [Deutsch](README.de.md) | [Português](README.pt.md) | [Русский](README.ru.md) | [العربية](README.ar.md) | [हिन्दी](README.hi.md) | [Bahasa Indonesia](README.id.md) | [Tiếng Việt](README.vi.md) | [ไทย](README.th.md)

**以 MIB/OID 为第一公民的 SNMP 监控平台。**

设备纳管与采集、监控组件的双通道（systemd / Docker）部署与配置下发、集群部署、关系链路图与健康合成——从导入一份厂商 MIB 到在 Grafana 里看到图，全程不用手写一行采集配置。组件共 29 个在册、全部可部署（其中 Topology Exporter 与 Redfish Exporter 走 systemd 通道，登记状态为待生产校准）；其中 topology 与 redfish-exporter 走 systemd 通道（官方产物登记＋真部署验证，docker 通道无官方镜像、按政策关账）。

[![GitHub stars](https://img.shields.io/github/stars/Oumu33/snmp-mib-ui?style=flat-square&logo=github)](https://github.com/Oumu33/snmp-mib-ui)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)
![组件](https://img.shields.io/badge/组件-29-7c3aed?style=flat-square)
![配置引擎](https://img.shields.io/badge/配置引擎-3-059669?style=flat-square)

![关系链路图](docs/images/graph.png)

*关系链路图（核心页）：平台按真实部署、关联与采集状态自动生成的组件关系图。谁在采集谁、谁写入哪套存储、哪条链路状态未知——一眼看清，未知绝不涂绿。*

## 工作原理

![架构图](docs/images/architecture.svg)

1. **纳管与选型**：登记设备与凭据、导入厂商 MIB。OID 选型默认走 MIB 解析直出，语义映射只做增强、不作门槛。
2. **先实测、再生成**：配置向导逐个 OID 向真设备实测，有值才入选；带病 OID 显式保留或剔除，测不过不生成。
3. **生成配置**：三引擎按选型与关联成对生成 snmp.yml 与 vmagent 抓取配置；写入指向直接写进配置，不藏在部署旗标里。
4. **合并下发与部署**：配置只合并、不覆盖既有内容；29 个在册组件经 systemd / Docker 双通道部署，主机上的 Agent 只按单落盘、重载、回报。
5. **出图与合成**：面板构建按语义自动配图并下发 Grafana；平台持续实查组件与数据源状态，合成总览与关系链路图。

## 界面一览

### 平台总览

![平台总览](docs/images/overview.png)

*全局计数、健康面板与最近部署/异常同屏，全部来自实查合成，数据时刻就标在页首。*

### 关系链路图

![关系链路图](docs/images/graph.png)

*组件层 / 设备拓扑层 / 叠加层三层可切；每条边都对应一条真实关联或采集关系。*

### 部署向导

![部署向导](docs/images/deploy-wizard.png)

*选组件、选版本、选主机、定模式，最后在渲染版编辑器里确认配置文件再下单。*

### 配置生成向导

![配置生成向导](docs/images/config-gen.png)

*八步走到生成：摘要、校验结果与 snmp.yml 全文预览同屏，落版本后才谈下发。*

### 集群部署

![集群部署](docs/images/cluster.png)

*一屏选主机、定角色、下单；组状态只认实查终判，回滚须真机验停验空才落标。*

### 面板构建

![面板构建](docs/images/panel-builder.png)

*选数据源与设备、勾几个指标，合计 / 前 10 / 清单 / 状态墙当场出真图，确认后下发 Grafana。*

> 界面减负口径：功能用法一律写在本 README，界面只留操作本身，
> 不平铺说明文案；页面内仅保留字段标签、步骤标题与 ⓘ 点开式提示。

## 部署

### 方式一：Docker（推荐）

单容器同出 UI 与 API，端口 3001，数据落在命名卷 `mibui-data`。

镜像已发布到阿里云容器镜像服务（国内拉取友好）。按你的机器架构选一条命令
直接拉起（不用 clone 仓库）：

**x86_64（amd64，普通 PC / 服务器）：**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui:latest-amd64
```

**ARM64（树莓派 / ARM 服务器 / Apple Silicon）：**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui:latest-arm64
```

国际用户可用 Docker Hub 镜像（`evans743/snmp-mib-ui`），x86_64 / ARM64：

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-amd64
```

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-arm64
```


备注：`latest` / `v3.0.0` 是多架构清单，Docker 也会自动按本机架构拉取；
版本版分架构标签同理：`v3.0.0-amd64`、`v3.0.0-arm64`。

或用 compose（把下面存为 `docker-compose.yml` 后 `docker compose up -d`）：

```yaml
services:
  snmp-mib-ui:
    image: registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui:latest
    container_name: snmp-mib-ui
    restart: unless-stopped
    ports:
      - "3001:3001"
    volumes:
      - mibui-data:/app/data
    environment:
      TZ: Asia/Shanghai
volumes:
  mibui-data:
```

想本地构建：clone 本仓库，把仓库里 `docker-compose.yml` 的 `image:` 行
注释掉、取消 `build: .` 的注释后 `docker compose up -d --build`。

打开 `http://<主机>:3001`，首次启动走两步向导：设主密钥 → 建管理员账号，
完成后登录使用。数据持久化在卷 `mibui-data`（容器内 `/app/data`，含
`platform.db`、主密钥 `master.key`、备份与部署产物目录），重启/升级容器
数据不丢；`docker compose down` 不删卷，`docker compose down -v` 才会清数据。

可选环境变量（写在 `docker-compose.yml` 的 `environment` 里）：

- `MIBUI_VERIFY_VM_BASE_URL`：VictoriaMetrics 基址（部署终判证据源），
  缺省 `http://127.0.0.1:8428`；VM 在宿主机上时填
  `http://host.docker.internal:8428`。
- `TZ`：时区，缺省随镜像，compose 示例为 `Asia/Shanghai`。

改端口：改 `docker-compose.yml` 的 `ports` 左侧（如 `"8080:3001"`）。

### 方式二：源码构建

需要 Go 1.26 与 Node 22。

```bash
cd frontend && npm ci && npm run build && cd ..
cd backend && go build -o server ./cmd/server && cd ..
mkdir -p run && cp backend/server run/ && cp -r backend/migrations backend/seed run/
mkdir -p run/configs && cp deploy/server.docker.yaml run/configs/server.yaml
cp -r frontend/dist run/web
cd run && MIBUI_WEB_ROOT=$PWD/web ./server
```

同样打开 `http://<主机>:3001` 走首次启动两步。数据落在运行目录的
`data/`（`platform.db`、主密钥、备份、产物），备份时整目录带走。
监听地址、数据路径等在 `configs/server.yaml` 里改。

## 功能文档

<details>
<summary><b>功能文档（点开查看全部功能节）</b></summary>

### 功能目录

- [链路图（/）](#sec-graph)
- [部署向导（/deploy-wizard）](#sec-deploy-wizard)
- [组件一键关联（部署向导配置步）](#sec-links)
- [配置管理（/config-management）](#sec-config-management)
- [配置生成向导（/config）——三引擎统一八步](#sec-config-gen)
- [平台总览（/overview）](#sec-overview)
- [部署中心（/deploy-center）](#sec-deploy-center)
- [集群部署（/cluster-deploy）](#sec-cluster)
- [Nightingale 成组部署（组件 key：nightingale）](#sec-nightingale)
- [主机与主机详情（/hosts）](#sec-hosts)
- [设备（/devices）](#sec-devices)
- [组件与版本登记（部署向导第 2 步）](#sec-components)
- [Prometheus（组件 key：prometheus）](#sec-prometheus)
- [Categraf（组件 key：categraf）](#sec-categraf)
- [grafana 平台组件面板包（部署 grafana 时自动下发）](#sec-grafana-pack)
- [凭据（/credentials）](#sec-credentials)
- [MIB 库与 OID 树（/mib-library、/mib-oid）](#sec-mib)
- [模板资产（已下线）](#sec-templates)
- [采集质量（/quality）](#sec-quality)
- [日志（/logs）](#sec-logs)
- [事件中心（/events）](#sec-events)
- [审计（/audit）](#sec-audit)
- [任务中心与任务详情（/tasks）](#sec-tasks)
- [首次启动（/setup）](#sec-setup)
- [设置（/settings）](#sec-settings)
- [备份与恢复（设置页）](#sec-backup)
- [版本摘要回填工具（运维命令）](#sec-version-tool)
- [数据源（运维组「数据源」页）](#sec-datasources)
- [面板构建（运维组「面板构建」页）](#sec-panel-builder)
- [状态四色](#sec-states)

每节默认折叠，点开看全文。

<a id="sec-graph"></a>
<details>
<summary><b>链路图（/）</b></summary>



- 点节点 / 边 / 主机分组查看详情；灰色 = 状态未知，状态未知不涂绿。
- 关系边来自真实登记：实例部署关系与「组件一键关联」落库的关联边自动成图；
  对端被卸载或地址变更后，对应边与关联会标 stale 并注明原因，不静默保留。

</details>

<a id="sec-deploy-wizard"></a>
<details>
<summary><b>部署向导（/deploy-wizard）</b></summary>



- 六步走：选组件 → 选版本 → 选主机 → 部署模式 → 配置文件 → 预览建单。部署执行已开放。
- 版本步用全平台唯一的 VersionPicker，下拉选定、禁止手填版本号；可选项＝版本库中
  有据锁定的版本（版本号＋官方来源＋sha256，与 prep 台账对齐）；空集如实显示。
- 配置步展示 configgen 产物全文，可编辑（走平台草稿通道并经校验）；与建单钉定的是
  同一条 config_versions 行，前端不另拼内容。
- 建单幂等键＝计划哈希；dry_run 为真实预检，execute 为真实执行。
- 模板模式（选主机步勾选）：不选主机、按平台默认值生成「模板版·未绑主机」
  配置文件，用于先看/先改模板；模板版不能直接下发；开启会清空已勾主机，
  勾选任意主机即退出模板模式。
- execute 产物登记：systemd 组件须逐件登记本地产物（路径须在平台产物目录
  内）；docker 模式组件镜像即制品（按锁定摘要核验），免登记。
- dry_run 单不落盘（配置步显式 skipped）；落盘哈希对账在 execute 单回执呈现。
- 选组件步：勾选即自动连带全部依赖；拒绝连带且缺依赖将被预览接口拦截。
- 选主机步：仅纳管主机可选，未纳管/已退役主机会被拦截。
- 部署模式步：逐组件在 systemd/docker 间二选一，模式不同即不同计划；
  docker 镜像按锁定摘要 compose 部署；「检测 Docker」实测并回写主机
  记录，部署预检时会再次复测。
- 预览建单步：install 订单携带配置步确定的版本——未改组件用生成原文，
  已改组件用校验通过的草稿。
- 选组件步为方块平铺：一屏展示全部组件（只显名称），点块切换选中；未登记
  组件显示为禁用块。
- 镜像拉取加速（两层）：①镜像前缀（设置页「镜像拉取加速」，仅管理员可改）：
  官方仓库永远是默认与事实源；可填一个镜像仓库前缀，留空即目标机直连官方。
  填了前缀后拉取先走前缀，拉完仍按版本库锁定摘要强制核验（对不上拒收），
  前缀拉不到或摘要不符自动回退官方源；平台不内置任何公共镜像地址。
  ②下单预热：execute 部署单创建后，平台自动把该单要用的镜像按锁定摘要
  提前拉到各目标机，正式部署步本地命中免拉取；预热结果记在订单任务事件
  里，预热失败不拦单（正式步会自己再拉）；dry_run 预检单不预热。

</details>

<a id="sec-links"></a>
<details>
<summary><b>组件一键关联（部署向导配置步）</b></summary>


- 配置里要填对端地址的字段（向导右面板「下一跳」类）不必再手填：字段下方
  「关联已部署组件」直接列出平台已部署的对端（组件 @ 主机＋将写入的完整地址），
  勾选后点「保存关联并改写配置」，地址由平台按对端所在主机与注册端口自动拼出
  并改写进配置全文，之后照常存草稿校验、建单下发，全程不用碰配置文件。
- 只可选状态 running 的对端；状态异常、端点缺位（主机无管理 IP 或组件无注册
  端口）的对端会灰置并写明原因。支持多选的字段：vmagent 远程写（多对端多旗标）、
  vminsert/vmselect 的 storageNode（逗号拼接）；其余为单选。
- 已关联的对端在字段下方逐条列出，可逐条「解绑」：解绑后配置自动按剩余对端
  重写；全部解绑时回到关联前的原值。
- 关联关系落库并自动进入链路图（关联边）。对端换主机、换端口或被卸载后，
  原关联会标出「地址已变更/对端不存在」警告，不会静默继续指着旧地址——
  重新勾选保存即按现行地址更新配置。
- 关联按单台主机进行：向导里选了多台主机时，先逐台部署，再在单主机向导里关联。
- 当前可关联字段：vmagent/alloy 的 remote_write（对端 vmauth、victoria-metrics、
  vminsert）、telegraf 输出（victoria-metrics、vmauth）、promtail 推送（loki、
  victoria-logs）、vminsert/vmselect 的 storageNode（vmstorage）。
- vmagent 的远程写是例外（旗标型关联）：vmagent 只认启动旗标、其抓取配置
  解析器明确拒绝 remote_write 段——关联只落库不改配置文件，docker 部署时
  平台按关联生成 -remoteWrite.url 旗标写进容器启动参数；改关联后重新部署
  vmagent 即生效。关联状态会进计划哈希，改关联再建单不会被幂等回放吞掉。
  systemd 通道下 vmagent 的旗标在 unit 文件里，待 unit 生成能力补齐后跟进。
- docker 通道下 vminsert/vmselect 的 -storageNode 同理由平台在部署时渲染：
  有 storageNode 关联用关联值，无关联用对端所在主机的可达地址
  （<主机管理 IP>:8400/8401），不再用容器内指不通的 127.0.0.1。

</details>

<a id="sec-config-management"></a>
<details>
<summary><b>配置管理（/config-management）</b></summary>


- 独立入口（运维组）：所有已部署组件的配置自动纳管，首屏全量清单一眼看全
  （主机/组件/当前版本/漂移状态/健康）；存量实例可一键补纳管。漂移列
  「未知」＝从未下发或未纳管（无生效版本可比对）；行内的「关联目标」是
  真版本实际挂载的载体文件（点开管理，一个载体可挂多个版本）。
- 行内操作：查看版本历史、下发指定版本、触发漂移对账、收编确认（主机上现状
  与平台不一致时，先看 diff 再决定收编为平台版本还是下发覆盖）。漂移对账只
  比对主机文件与生效版本的哈希、只标记不覆盖；收编是把主机现存文件拉回
  平台建草稿，确认后直接成为生效版本（适合纳管后首次对齐）。
- 下发前自动复核五项：内容哈希与校验对象一致、生效版本未被他人改动、基线
  非当前生效版时确认差异、删除模块/认证类变更二次确认、组件生效方式已核
  实；任一不过拦截并列出原因。
- 部署通道完成部署后自动回写纳管状态，不需要手工登记。

</details>

<a id="sec-config-gen"></a>
<details>
<summary><b>配置生成向导（/config）——三引擎统一八步</b></summary>



三个采集引擎（SNMP、Telegraf、Categraf）共用一条八步向导，步骤与口径一致、
只在第 6 步的写入段形态不同：

1. **选引擎与组件版本**：先选引擎（snmp / telegraf / categraf），再选采集组件
   与版本（版本下拉对应版本库锁定版本）。选 snmp 引擎时 vmagent 自动勾选并
   锁定为必选配套（snmp_exporter 只翻译不抓取，抓取靠 vmagent），不可取消。
2. **选目标设备**：多选已纳管设备；生成要件缺失的设备置灰并注明原因
   （无凭据、无采集归属实例等），不让带病设备混入生成。
3. **选 MIB 模块**：按所选设备的设备分类并集列适用模块（适用关系＝语义登记
   表 × 设备类型缺省集；lldp_neighbor 为拓扑专项、按需勾选；ups 模块仅
   device_type=ups 适用；asset 档模块不进轮询集，但 snmp.yml 仍完整包含）。
4. **勾选 OID/表列**：MIB 目录为语义登记表投影，表外模块 fail-closed；表按
   列勾选，ifName 强制纳入。顶部有 OID 分类快捷勾选（接口流量/错包丢包/
   接口状态/CPU/健康传感器/系统/资产/LLDP/UPS，分类口径与语义族一致），
   点分类整族勾选/取消，与逐项勾选双向同步。
5. **逐项真采验证**：对每个勾选项逐个真采（标量 GET、表列 walk 行顶 20），
   有值才算过、带病项默认剔除（也可显式保留，保留项标
   user_kept_after_failed_test）；实测全程留痕审计。生成条件：每个设备×模块
   至少 1 个实测通过或保留的 OID，且已保存选择集；所选设备在他模块存在
   pending 勾选会整设备拦死；多设备采集归属实例不一致时以第一台为准。
6. **写入指向与关联**：配置「写进哪套监控后端」在这一步定，不是部署旗标：
   从数据源清单里选写入目标（或用组件一键关联选已部署对端），平台把写入段
   渲染进产物全文——snmp 引擎渲染 vmagent 抓取配置的 remoteWrite 与抓取
   目标、telegraf 渲染 [[outputs.*]]、categraf 渲染 [[writers]]；不选则按
   模板缺省（单机回环）。抓取与写入双指向都在产物里可见可改。
7. **生成配置**：按引擎落 config_versions 草稿（status=generated，不直达
   active）：snmp 引擎成对生成 snmp.yml＋vmagent 抓取配置（引用闭合校验要求
   目标 exporter 实例已有对应模块的 snmp.yml 产物，故先 snmp.yml）；
   telegraf 生成含 inputs.snmp 的采集配置；categraf 生成主配置 writers 段与
   外部载体插件配置（conf/input.snmp/snmp.toml）。草稿可在部署向导里继续
   编辑校验。
8. **下发**：下发前过五项复核（内容哈希、生效版本未被他人改动、非基线差异
   确认、删除/认证类变更二次确认、生效方式核实），再经生效矩阵锁定闸；
   vmagent 抓取配置下发不整份覆盖——只增/更新平台自管的 job 段（按
   job_name 识别），目标机其余已有 job（含手写的）原样保留，下发前自动
   备份现场文件（最近 5 份滚动），下发后验 YAML 合法＋重载成功才算生效。
   生效后按数据面终判（目标实例逐台 up＋业务样本到达才算过）。下发定序
   （snmp 引擎）：先下 vmagent 抓取配置、等其生效成功，再下 snmp.yml，
   反序或同发会被拦。采样周期 ≥300s 的慢周期模块终判窗口按模块自身周期
   定，终判注记会明示「慢周期在途」——属等待口径、不是失败。

</details>

<a id="sec-overview"></a>
<details>
<summary><b>平台总览（/overview）</b></summary>



- 首屏一屏看全：主机/实例/订单/配置漂移/备份的实时计数与异常清单，数据来自
  GET /api/overview（真数据聚合，无数据即显空，不造数）。
- 「配置漂移」卡可跳转配置管理页查看明细。

</details>

<a id="sec-deploy-center"></a>
<details>
<summary><b>部署中心（/deploy-center）</b></summary>


- 部署中心只做「进度＋记录」：订单列表＝订单号、类型、
  目标（主机·组件）、实时进度条（步骤 x/y，在途自动刷新，与集群页同一
  进度组件）、状态、起止时间；行操作只留步骤详情、重试失败步、整单回滚。
  建单不在本页：升级/配置更新/下线走主机登记的实例级操作，安装走部署向导，
  配置产物与漂移对账在主机详情页按主机查看与发起。
- 生效矩阵未核实（pending_verify）的版本下发返回 422。
- 整单回滚（订单行「整单回滚」）：先出预览——逐项列出每台主机每个组件将回到
  的版本/配置与不回滚的原因（无上一版、之后又有变更等），确认后生成一张回滚单
  执行（POST /api/deploy-orders/:id/rollback）；回滚单本身不再自动回滚。
- 升级带配置：在主机登记的实例「升级」建单时可带配置取舍——先看升级预览逐项列出新旧
  模板差异，逐项勾选接受哪些差异带过去，不勾的保持旧值。比对分两种：能追
  溯到当前配置最初的模板渲染版本时为三方比对（分得清人工改动与模板变化）；
  追溯不到时为两方比对（只列当前配置与新模板的每处不同，默认保留当前内
  容）。确认后建升级单：换二进制后、起新版前落盘新配置，三步终判全过才把
  新配置设为生效；任一步失败先写回旧配置再恢复旧版二进制，恢复不成会自
  动建整单回滚单。
- 大动作前备份闸：install、整单回滚、生命周期与配置更新单在 execute 建单
  前都会先打一份平台备份（类型「大动作前」），备份失败直接拒单
  （503 pre_action_backup_failed），不带病执行；dry_run 不触发。
- 同实例在途互斥：同一台主机的同一个组件已有 install/upgrade/uninstall
  在途单（未终结）时，再建同格的新单会被拒（409 order_inflight_conflict，
  回执指认在途单号）——依赖组件也在互斥面内（如 promtail 单在途时其依赖
  loki 不许被先行退役）。等在途单终结后再建单；同计划重复提交仍走幂等
  回放、不算冲突；dry_run 单不参与互斥。
- 无配置首装的模板兜底：install 单未携配置版本时，有向导模板的组件由平台
  按模板渲染一份默认配置落盘交付（不让容器因缺配置文件崩溃循环）；主机
  上已有同路径文件时：与现行模板逐字一致→认在场；是平台旧版模板渲染且
  未被配置版本体系激活在管→自动刷新为现行模板（步骤回执标
  template_refreshed）；操作者自备配置与有激活版本在管的文件永不覆盖。
- 卸载下线（退役）：实例退役走生命周期单，退役后配置纳管同步退出（配置管理
  清单里标退役，不再参与漂移对账）。
- 部署报告：每张订单完成后可在部署中心导出该单的部署报告（组件/主机/版本/
  结果汇总）。
- 生命周期建单的产物路径在 execute 时必填；sha256 建单时实算，与版本库锁定
  digest 对账。
- 回收区（回滚去向）：整组回滚在集群部署页逐组执行（带整组终判上
  下文）；卸载退役走主机登记实例行的「下线」（可选连数据一并清）；
  配置版本回滚在配置管理页按版本执行。
- 计划预览与安装建单在部署向导中进行；计划预览不落库，本页没有历史
  计划列表。
- 实例级操作（主机登记展开行与主机详情实例表）：每行带「升级」「配置
  更新」「下线」——升级须从版本库选目标版本（无更高版本时按钮禁用并注
  明已是最新）；配置更新选该实例的配置目标与版本下发；下线即卸载单
  （可选连数据一并清）。三者都走订单引擎建单，建单后跳部署中心看进度。

</details>

<a id="sec-cluster"></a>
<details>
<summary><b>集群部署（/cluster-deploy）</b></summary>



- 分步向导建群（三步，每步可回、状态不丢）：第一步选主机（未勾主机
  不许进下一步）；第二步配角色（构成按角色成行：
  vmstorage/vminsert/vmselect/vmauth，逐台勾角色，vmauth 必带、首台默认
  勾 auth；端口冲突当场提示）；第三步定参数并确认下单（组名、整群锁
  一版、部署/执行模式、vmauth 账号口令、规模确认；分片数=storage 台数、
  副本因子自动派生——storage 台数 ≥2 时为 2、单台为 1）。没有模板/档位
  步：页面所见即下单内容，下单后逐节点成单整批执行。
- vmauth 必带：整群部署时 vmauth 随群落位；也可单独部署成普通实例，供
  vmagent/vmalert 选作 remoteWrite 入口。整群部署完成后 vmauth 自动登记
  为数据源，经它真写入、真查询通过后整群终判才标绿。
- 整群一单：按组下发＝逐节点子单整批执行；组内任一节点失败则整组不
  下发。回滚在组列表点「整群回滚」一个动作完成（逐成员退役、数据
  保留）。部署完成后平台自动跑一轮整群终判落标（组行标「自动」），
  也可手动补跑。
- 集群终判＝quorum 在线＋分片覆盖完整＋副本数达标；任一节点状态未知，
  整组不判为正常（未知不涂绿）。停掉一个 storage 节点时终判如实转非绿
  并点名未覆盖分片，恢复后回绿。
- 扩容：新增 storage 节点后旧数据不会自动再平衡，扩容需走人工窗口；
  下发前有「扩容标注确认」一步，未确认 API 422 拦截。
- 按组隔离：每组有隔离基（首组 0、其后递增），端口按基偏移（+100/组）、
  容器/目录/unit 名带组后缀，同一主机可并存多组集群；存量组隔离基 0、
  口径不变。
- 前置：注册表集群件（vmstorage/vminsert/vmselect/vmauth）须先在组件
  注册表（seed）登记齐全，缺件时页面会拦截并提示。
- 参数口径：副本因子（-replicationFactor）在 vminsert 侧定，≤ 分片数；
  分片数＝storage 角色节点数，自动计；混布＝同机多角色。
- 表单字段口径：整群版本＝四组件锁同一版、只选一次；部署通道＝整组同
  通道（docker 或 systemd）；执行方式 execute＝真实下发，dry_run＝真
  预检＋只读（不落机）。
- 整群滚动升级：组行点「整群升级…」选目标版本即整群锁一版逐节点滚
  （含 vmauth 入口的节点最后滚；节点内 storage→insert→select→auth）；
  每节点探活过才推进，任一节点失败即停滚并如实显示混合版本；停滚或
  完成后可点「降回升级前版本」按开滚前快照逆序整群降回。升级完成自
  动跑一轮终判落标。

</details>

<a id="sec-nightingale"></a>
<details>
<summary><b>Nightingale 成组部署（组件 key：nightingale）</b></summary>


- 夜莺不走普通 install：必须经成组端点建组（裸 install 单会被拦并提示
  改走成组）——MySQL＋Redis 与夜莺本体一单三服务、同生同退，整组回滚。
- 建组参数：目标主机、版本、执行模式（dry_run/execute）、管理员口令
  （必填、≥8 位、禁用官方默认口令——首启即按此口令落管理员并强制改密
  语义）、MySQL 口令（可空，平台生成并存凭据档案）、VM 数据源（从数据
  源清单显式选定，组内登记夜莺的指标数据源用）。
- 首启自动建表；部署完成后 VM 数据源自动登记进夜莺（在夜莺里可直接
  选到该数据源出图告警）。组名缺省 host-<主机号>，同主机重复建组会
  撞名，改组名再建。
- 退役走整组回滚：三服务逐个退役并验停验空后才落「已回滚」标。

</details>

<a id="sec-hosts"></a>
<details>
<summary><b>主机与主机详情（/hosts）</b></summary>


- 主机纳管、Docker 安装与状态查看在此；Docker 安装命令清单进任务日志与审计。
- 实例状态按四源合成原样渲染；审计按对象类型 host 过滤可查。
- 主机页只存凭据引用，凭据档案在「凭据」页管理。
- Docker 安装是分钟级长任务：任务号返回后在任务中心看进度与日志尾；部署单号
  经任务中心下钻步骤与回执。

</details>

<a id="sec-devices"></a>
<details>
<summary><b>设备（/devices）</b></summary>


- CSV 导入：错误行逐条呈现，不会整批静默失败。
- 设备级采集周期为默认值，实际按流量/状态/健康/邻居四档落在勾选集与模块层。
- 边界：批量设备动作 POST /api/devices/batch 本页未提供面板。
- 现行呈现为设备列表最小集；分页/过滤/CSV 导出不在本页。
- SSH 一键启用 SNMP（行操作「SSH 启用」）：先在凭据页建 SSH 类凭据
  （device_config_ssh 私钥 / ssh_password 口令），抽屉里选凭据并绑定设备 →
  「检测品牌与 SNMP 状态」（只读探针自动识别品牌，主机指纹首次登记、
  之后强制比对）→ 填 v2c community 或 v3 用户/认证/加密与系统名/位置/联系人 →
  「预览命令全文」逐条核对（改参数须重新预览）→「一键启用」（高危确认码）→
  逐条回显、报错即停不重试，最后以新参数实测 SNMP GET sysDescr，
  通了才算启用成功。十品牌：通用 Linux（net-snmp，未装自动装包，真机验证）、
  华为/思科/H3C/Juniper/Arista/Fortinet/MikroTik/戴尔/惠普（命令逐条对厂商
  官方命令参考核源，无真机验证的界面标「待生产校准」，生产使用前请先在
  测试设备上核一遍命令全文）。审计只记凭据 ID 与命令哈希，不记密码。

</details>

<a id="sec-components"></a>
<details>
<summary><b>组件与版本登记（部署向导第 2 步「版本登记」）</b></summary>


- 组件库已撤出一级导航：组件/版本/产物登记与版本管理在部署向导
  第 2 步「选版本」旁的「版本登记」抽屉里；旧地址 /components 自动
  跳转到向导并打开该抽屉。登记视图只呈现登记与版本，不直接部署。
- Alertmanager 渠道口径：当前只接邮件 / Webhook（一期封顶，其余渠道
  未接入）；组件抽屉标题只写用途，规划口径只记在此处。
- 版本管理对应 VS-1：改默认版＝恰一翻转＋审计。Docker 通道覆盖与官方镜像摘要见
  内部台账。

</details>

<a id="sec-prometheus"></a>
<details>
<summary><b>Prometheus（组件 key：prometheus）</b></summary>


- 平台扩展组件，与 vmagent 的抓取配置是两回事：本体配置文件名
  prometheus-server.yml（vmagent 的抓取配置叫 prometheus.yml，两者不撞
  名）；默认版 v3.16.0，docker 与 systemd 双通道都可部署。
- 用法：部署向导里像普通组件一样勾选 prometheus → 选版 → 选主机 → 选通
  道 → 第 5 步编辑本体配置（global/scrape_configs/remote_write/
  rule_files 等顶层段）→ 存草稿并校验（本体有专门的配置校验：顶层字段与
  段形态不对会点名报错并给行号）→ 建单下发。
- 探活口 /-/healthy（9090）；部署后自动登记为数据源（类型 Prometheus），
  可被 grafana 关联选作指标数据源；vmagent 可把数据 remote-write 进它，
  写入后在数据源页探活应为 up。
- 注意：改本体配置走配置更新单（建单前自动备份，备份失败拒单）；rule_files
  引用的规则文件需自行保证在目标机落盘路径存在。

</details>

<a id="sec-categraf"></a>
<details>
<summary><b>Categraf（组件 key：categraf）</b></summary>


- 正式组件：部署向导可勾选，
  docker / systemd 双通道与其他组件同链；默认采集周期 60 秒。
- 向导配置步落主配置 config.toml（平台模板）：[global] 取所选主机名、
  providers=["local"]；[[writers]] 默认写首台主机 :8428，按实际写入目标
  改；[http] 段开启监听 :20090，探活口 /metrics（探活口径在实测回填前记
  为待核实，平台不假装已验）。
- 夜莺 ibex 与心跳段需要 n9e 服务端地址，平台不写死：模板里两段关闭、地
  址留空，要用时自行填写。
- SNMP 插件配置仍在「配置生成」页按设备产出（conf/input.snmp/snmp.toml），
  与本体部署是两条线：systemd 通道下插件配置与主配置同目录落盘、由 local
  提供方加载；docker 通道目前只挂主配置一个文件，插件配置需另行放进容器
  的 /etc/categraf/input.snmp/（已知缺口）。
- 版本行（v0.5.24/v0.5.23/v0.5.22/v0.5.19）登记时均为待核验，镜像/资产摘
  要由 digestfill 回填后才能下单。

</details>

<a id="sec-grafana-pack"></a>
<details>
<summary><b>grafana 平台组件面板包（部署 grafana 时自动下发）</b></summary>


- 部署 grafana 且它关联了指标数据源时，平台在下发数据源 provisioning 的
  同时生成「平台组件」面板包，落在 Grafana 文件夹「平台组件」（file
  provider 下发）；设备面板走 MIB 页的设备面板通道，两边不混。
- 带哪些面板看两件事：指标数据源连的后端形态（单机 VictoriaMetrics /
  VM 集群 / Prometheus）＋同机正在运行或与 grafana 同一张订单的组件
  （vmagent/vmalert/prometheus），缺谁不带谁。
- 面板数据源经仪表盘变量 DS_METRICS 引用，不写死 uid 与地址；uid 固定带
  mibui-plat- 前缀，重新部署同 uid 覆盖；下发前会先清面板目录旧文件，
  构成变化（组件下线、后端换形态）后不残留过期面板。
- 没有指标数据源关联的 grafana：整包不生成，部署单 detail 里写明跳过原
  因，不拦单。面板要出曲线，前提是这些组件自身的 /metrics 已被抓取写进
  所选数据源。

</details>

<a id="sec-credentials"></a>
<details>
<summary><b>凭据（/credentials）</b></summary>


- 命名档案制；明文入参即加密、出参掩码；改档案一处、全部引用处生效。
- 轮换（档案行「轮换」）：状态化轮换三步——先用新口令对引用该档案的
  设备/实例实测连通，实测过才切换引用，旧口令保留 24h 可一键回退；
  实测不过不切换并点名失败对象。轮换全过程落审计。普通编辑（非轮换）
  直接改密即生效，不走实测——重要凭据请走轮换。
- SNMP 凭据全平台只读；v3 口令为 secret 槽位载荷（#auth/#priv 只记键位）。
- 写社区/写权限禁建档；community 串即只读材料，建档后永不回显。
- 改档时 secret/口令留空＝不改变现值；SSH 私钥填 OpenSSH PEM 全文，
  SSH 密码只是临时手段、建议改用私钥；api_token 凭据不支持状态化轮换，
  直接改档。
- 凭据巡检＝对引用该档案的设备各发一次单 GET sysUpTime.0，分类突变落审计。

</details>

<a id="sec-mib"></a>
<details>
<summary><b>MIB 库与 OID 树（/mib-library、/mib-oid）</b></summary>


- MIB 包需通过语法、IMPORTS 完整性、对象定义三项校验，失败包不进 OID 树；OID 树
  只投影已核验包与预设种子；勾选出处 vendor_mib | rfc | measured。
- MIB 库导入：散文件 POST /api/mib-packages，zip 包 POST /api/mib-packages/import；
  品牌按企业号段核验（华为 2011 / 华三 25506 / 思科 9）。
- 黑名单＝大表/整树 walk 防护（mib-2 及以下子树根一律拦截）；单点实测使用设备档案
  凭据（禁手填），错 OID/黑名单的失败分类如实留痕。
- 上传 MIB 包＝升级时以新版本重新上传，旧版保留；OID 树由编译结果建树，标量/
  表区分，INDEX 逐段展示；标量实例后缀 .0 恒在。
- MIB 库空库时从上方导入文件（.mib/.my/.txt 或 .zip），或用「扫描来源」登记
  目录——扫描先出预览，确认后才入库；点版本包卡片查看文件层与缺口明细。

</details>

<a id="sec-templates"></a>
<details>
<summary><b>模板资产（已下线）</b></summary>

- 该页只登记不渲染、与配置生成/向导的模板体系零引用，
  侧栏入口与页面已撤。后端登记表与接口原样留置（0 行数据），如需恢复
  另行立项。

</details>

<a id="sec-quality"></a>
<details>
<summary><b>采集质量（/quality）</b></summary>


- 已接入 GET /api/quality/silent-devices、POST /api/health/synthesis/run；静默判定
  ＝四源合成「源四数据新鲜度」down。
- 口径＝消费最近一轮四源合成，不另起判定；清单空 ≠ 无静默，无合成记录时
  available=false，须先运行一轮健康合成。
- 静默组件实例＝有部署且源三数据面 down（up=0 连续超阈值周期）；缺失 series
  提示复用合成时已取证的选择器（Detail.selector + samples=0），不做二次查询
  判定。
- 边界：样本数突降 >30% 专项、sysUpTime 回退专项与结构化失败分类、后台周期调度
  未接入。

</details>

<a id="sec-logs"></a>
<details>
<summary><b>日志（/logs）</b></summary>


- 已接入 L1 POST /api/logs/search（platform / deploy / task，时间窗 ≤90 天、级别、
  多词 AND、page_size ≤500、keyset 游标）；扫描护栏 platform≤20000 / deploy≤2000
  / task≤20000。
- 边界（归 WP-08）：设备 syslog 月分库与 FTS5 未接入，暂不支持 device_id /
  group_id / severity_max / facility / program 筛选。

</details>

<a id="sec-events"></a>
<details>
<summary><b>事件中心（/events）</b></summary>


- 只读筛选与分页；标已读接口不在当前契约内。筛选字段与接口参数同名：
  kind（事件类型，如 deploy_failed）、severity（info/warn/error）、
  read、from/to（时间窗）。
- 读侧只读 platform_events（部署/备份/健康等平台事件），与 Agent 补报
  （agent_events）、任务流（task_events）、SNMP Trap 严格分开。产生方接线：
  部署引擎（订单真实失败落一行）、备份（成功/失败各一行）、健康合成（每轮
  完成一行）。

</details>

<a id="sec-audit"></a>
<details>
<summary><b>审计（/audit）</b></summary>


- 审计日志只增不改：查询接口无任何更新/删除入口，本页无编辑入口。
- 记录范围：建单与订单状态迁移、配置下发与收编、凭据建档/轮换/巡检、
  实例退役与整群回滚、高危操作确认、备份与恢复武装、登录与账号变更等
  写操作全量落审计（谁、何时、对什么对象、做了什么、结果）。
- 用法：按对象类型（如 host / deploy_order / credential）与动作过滤、
  按时间翻页回查；可导出当前过滤结果（export）留存或交付稽核。审计是
  只读证据面：页面上的任何业务操作都不会改写既有审计行。

</details>

<a id="sec-tasks"></a>
<details>
<summary><b>任务中心与任务详情（/tasks）</b></summary>


- 任务由执行引擎入队；执行器重启时启动对账判遗留任务终态；事件源 task_events
  （seq 单调），断线按 last_seq 补拉。

</details>

<a id="sec-setup"></a>
<details>
<summary><b>首次启动（/setup）</b></summary>


- 两步：设置平台主密钥 → 创建管理员账号；两步完成前其他功能不可用，完成后
  本向导入口永久关闭并进入总览。
- 主密钥明文只展示一次：请立即导出保存，与备份分开保管；丢失则凭据不可恢复。

</details>

<a id="sec-settings"></a>
<details>
<summary><b>设置（/settings）</b></summary>


- 已接入写操作：创建备份 POST /api/backups、恢复武装 POST /api/backups/:id/restore
  （停服换文件）、账号增改停 POST/PUT/DELETE /api/users。
- 高危操作确认码（/，设置页「高危操作确认码」卡）：免登录模式下，
  退役、整群回滚、配置回滚、备份恢复等高危操作须带二次确认码才放行（防脚本
  直调误伤）。确认码由部署方在服务端配置（MIBUI_DANGER_CONFIRM_CODE），在
  设置页填写后仅存本页会话（关页即清），执行高危操作时自动带上。
- 备份恢复口径：恢复=停服换文件：接口校验 sha256 并自动打 pre-restore 预备
  份、生成恢复脚本、置待恢复状态；换文件与重启由脚本在停服状态完成。主密钥
  文件不打进备份（恢复后凭据解密依赖原主密钥，须与备份分开保管）。
- 计划备份（设置页「计划备份与备份目录」卡）：按间隔自动打平台库快照、只留
  最新 N 份；「大动作前自动备份」开启后，部署建单/整单回滚/卸载执行前自动先
  打一份；一键恢复＝武装后平台下次启动自动换库（恢复前先自动预备份一份），
  武装状态可撤销（DELETE /api/backup-restore/pending）。三类备份口径：计划与
  大动作前备份只保留最新 N 份、更旧的自动删除；手动备份与恢复前预备份从不
  自动删。备份设置本身存在平台库里，恢复到旧备份后设置也回到当时的值。
- 边界：SPEC B15 全局设置保存（阈值/并发/保留期/health_policies）、主密钥独立
  导出/轮换未接入。

</details>

<a id="sec-backup"></a>
<details>
<summary><b>备份与恢复（设置页）</b></summary>


- 三类备份：**计划备份**（设置页「计划备份与备份目录」卡按间隔自动打平台
  库快照）、**大动作前备份**（install / 整单回滚 / 卸载 / 配置更新等大动作
  建单前自动打一份，备份失败直接拒单，见部署中心）、**手动备份**（备份
  列表点「创建备份」）。另有**恢复前预备份**：执行恢复武装时自动先打
  一份当前库。
- 保留口径：计划备份与大动作前备份各自只保留最新 N 份（在设置卡里改，
  平台现行值 1），更旧的自动删除；手动备份与恢复前预备份从不自动删，
  要清在备份列表手动删。
- 恢复＝武装换库：在备份行点「恢复」即武装——接口先校验备份 sha256 并
  自动打恢复前预备份、生成恢复脚本、置「待恢复」状态；真正的换文件在
  平台下次启动时于停服状态完成（停服换文件），启动后即是备份时点的
  平台状态。武装可撤销（DELETE /api/backup-restore/pending），撤销后
  下次启动照常进现有库。恢复全程落审计与平台事件。
- 主密钥不打进备份：备份只含平台库；恢复后凭据解密依赖原主密钥文件，
  主密钥须与备份分开保管（见「首次启动」）。备份设置本身存在平台库里，
  恢复到旧备份后备份设置也回到当时的值。

</details>

<a id="sec-version-tool"></a>
<details>
<summary><b>版本摘要回填工具（运维命令）</b></summary>


- 组件版本里 digest_pending 的行可用工具离线回填：backend/cmd/digestfill 按官方
  源实算 sha256 后补登记（只写工具算出的真实摘要，算不出就保持 pending，不造数）。

</details>

<a id="sec-datasources"></a>
<details>
<summary><b>数据源（运维组「数据源」页）</b></summary>


- 数据源是一等实体：名称、类型（VictoriaMetrics/Prometheus/VictoriaLogs/
  Loki）、查询地址、写入地址、认证、备注。两种来源：
  - **外部登记**：在数据源页点「添加数据源」登记外部已有的数据源；指标类
    未填写入地址时按查询地址＋/api/v1/write 派生。登记后立即探活一次。
  - **平台部署**：平台部署的 vmauth、VictoriaMetrics 单机、vmselect、
    vminsert、Prometheus、VictoriaLogs、Loki 在部署后自动登记（来源标
    「平台部署」），地址随实例端点走，这类行只能改备注、不能在此删除
    （随实例卸载自动摘除）。
- 状态只由探活派生：可用（真实时查询/健康端点探通）、未确认（尚未探到，
  或端点要求认证——探活未带凭据，状态留灰）、不可达（探活失败并注明原因）。
  平台每 2 分钟同步+探活一轮，页面上可手动「同步并探活」或逐行「探活」。
- 用法：vmagent 的写入目标、vmalert 的数据源、grafana 的指标/日志数据源
  三处选择器统一从这份清单选（部署向导配置步的「关联数据源」）。选择器里
  没有合适的数据源时，点「添加数据源」当场登记外部已有的，添加完自动
  选中并保存关联，不用退出向导。
- vmagent 不再被写死补齐 victoria-metrics：部署 vmagent 只装它自己，写入
  目标在配置步从数据源里选；不选则按模板缺省（单机回环）走，部署后也可在
  配置管理里补关联再重新部署。
- 边界：数据源被组件关联占用时不能删除（先解绑）；vmalert 的
  remoteWrite/remoteRead 不随数据源关联（集群形态下状态回写走写入面，与
  查询面不是一个对端）；grafana 数据源关联在部署 grafana 时生成
  provisioning 文件落盘生效，改关联后重新部署 grafana 生效。

</details>

<a id="sec-panel-builder"></a>
<details>
<summary><b>面板构建（运维组「面板构建」页）</b></summary>



- 用法：给构建起名 → 选一个已登记的指标数据源 → 勾数据 → 点「生成面板」
  → 点「预览」看图 → 「保存构建」 → 在「下发到 Grafana」里选目标 grafana
  实例与凭据、读取并选定它里面的数据源 → 「下发」。构建可再编辑、再下发，
  按同一 uid 覆盖同一张仪表盘，不产生重复。
- 勾数据两路：①组件指标——指标清单从所选数据源按 job 分组实查（平台抓取
  的 job 名即组件名），勾指标名即可；②SNMP 设备指标——选设备后按 MIB
  面板映射表勾 OID（与设备面板生成器 panelgen 同一张表、同一拼法）。
- PromQL 由平台拼：普通指标为 `指标{job="组件"}`；计数器（`*_total`/
  `*_count`）自动套 `rate(...[4m])`（窗口按 60 秒抓取间隔推导）；SNMP
  面板按映射表形态拼（速率类 rate×8、状态类原值并翻枚举名）。面板清单里
  每张都明示最终 PromQL。
- 预览：平台对数据源直接跑 query_range 出图；某张面板无数据或数据源探
  不到，逐张明写原因，不画空图。下发前平台再逐面板跑一次即时查询，任何
  一张无数据就整单拦下并点名，不许空图下发。
- 边界：预览与下发前数据检查不带数据源凭据（与探活同口径）——数据源端点
  要求认证时会如实报错；下发走目标 Grafana 的 API，凭据从凭据库选
  （API key 或「用户:密码」）。SNMP 面板要求设备数据已进所选数据源
  （vmagent 抓 snmp-exporter 后写入），没有就预览无数据、下发被拦，属预期
  行为不是故障。设备面板包（MIB 页的设备面板下发）是另一条既有通道，
  与构建器并存。
- 标题口径：Grafana 面板标题只放语义名（指标的业务含义名），不拼设备/
  对象名——对象名进图例与面板说明；只有单对象面板例外，标题拼「语义名
  · 对象名」（语义名在前）。看板标题与说明带本次所选对象清单。平台内
  预览是两行制（小灰字对象名＋亮色语义名），与 Grafana 侧口径不冲突。
- 多设备呈现：同一指标选了多台设备时合并进同一张图（图例按设备区分），
  不一台设备出一张图；设备多时图面只画 TopN 曲线、其余在面板说明里给
  清单，下钻看单台走设备面板通道。

</details>

<a id="sec-states"></a>
<details>
<summary><b>状态四色</b></summary>


- 正常（绿）/ 警告（黄）/ 异常（红）/ 未知（灰）；图例不平铺在任何页面，鼠标悬停
  在任意状态徽标上即见四色对照。未知一律灰，平台不把未知涂绿。

</details>

</details>
