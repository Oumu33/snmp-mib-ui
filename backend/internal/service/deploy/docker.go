// docker.go —— docker 部署通道（混合部署线 2026-11-01）：版本库锁定 OCI 摘要镜像 +
// docker compose 部署/启停/状态回报，生命周期与健康判定与 systemd 通道同口径（同状态机、
// 同六阶段、同失败五分类；unknown 不涂绿规则不变）。
// 镜像锁定口径：compose `image: <image_ref>@sha256:<image_digest_oci>`——摘要必须来自版本库
// 锁定（component_versions.image_digest_oci，registry 实测登记）；无锁定镜像不许部署（建单闸
// + 本文件生成器双保险），禁浮动 tag、禁编造摘要。
// docker 命令以 SSH 用户身份执行（不进 sudo 白名单——与预检 ⑥ runtime_ready 同口径；靶机
// root 或 docker 组成员；sudo 白名单零扩项，两处定义同源纪律不受影响）。
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/hostinfo"
	"mibui-fusion/backend/internal/sshx"
)

// dockerComposeTimeout compose up/ps 类命令超时（首启含容器创建；放宽到 120s 顶）。
const dockerComposeTimeout = 120 * time.Second

// dockerPullTimeout 镜像拉取超时（首拉经 registry/镜像源；三档退避语义内单次上限）。
const dockerPullTimeout = 10 * time.Minute

// ChannelFor 计划内组件的部署通道（整单缺省 systemd；逐组件覆盖优先）。非 docker 值一律归
// systemd——既有 systemd 链零回归的护栏：旧订单（无模式字段）行为逐位不变。
func ChannelFor(plan *model.OrderTargetPlan, key string) string {
	if m, ok := plan.DeployModes[key]; ok {
		if m == model.DeployModeDocker {
			return model.DeployModeDocker
		}
		return model.DeployModeSystemd
	}
	if plan.DeployMode == model.DeployModeDocker {
		return model.DeployModeDocker
	}
	return model.DeployModeSystemd
}

// PlanHasDocker 计划内是否含 docker 通道组件（预检 ⑥ 运行时判定与 docker 探测回写的开关）。
func PlanHasDocker(plan *model.OrderTargetPlan) bool {
	for _, k := range plan.ResolvedKeys {
		if ChannelFor(plan, k) == model.DeployModeDocker {
			return true
		}
	}
	return false
}

// dockerTemplate docker 通道组件模板（容器侧定版元数据；首批=真机验过的组件，逐条注记）。
// 扩组件=在此登记并真机验证后放行（生成器对未登记组件拒绝，不猜容器参数）。
type dockerTemplate struct {
	// args 固定容器参数（不含配置旗标）。
	args []string
	// configContainerPath 配置文件容器内挂载点（计划携配置时 bind 挂载 ro；空=组件无配置挂载语义）。
	configContainerPath string
	// configFlag 配置命令旗标（携配置时追加；如 --config.file=/etc/.../config.yml）。
	configFlag string
	// dataContainerPath 数据目录容器内挂载点（非空时 bind 挂载 <deploy_root>/data/<key>:rw——
	// 组件有持久化语义；空=无数据目录）。
	dataContainerPath string
	// user 容器运行身份（uid:gid；空=镜像缺省）。双通道同根数据目录的属主契约：systemd 通道
	// 以 mibdeploy(uid 1000) 运行并写 <deploy_root>/data/<key>——docker 通道挂载同一目录时必须
	// 以同 uid 运行，否则容器（root）写入的文件让 systemd 侧进程打不开（真机实测发现的
	// 属主冲突：容器 root 写 cache/ 后 systemd 单元启动即 panic permission denied）。
	user string
	// configReaderGID 配置文件读取方组 ID（docker 通道专属）：镜像 entrypoint 以 root
	// 起、读配置前降权到固定非 root 用户的组件（telegraf 降到 gid 999），0600 落盘会
	// 让进程读不到配置（订单 567 实锤：容器重启循环而终判未察）。非 0 时落盘链在
	// mode==0600 后补 chgrp 本 GID + chmod 0640（见 reader_gid.go）；0=不适用。
	configReaderGID int
	// hostMounts docker 通道专属宿主机挂载（"src:dst:mode" 文本，compose volumes 直写）。
	// systemd 通道进程直接跑在宿主机上、无此概念。node-exporter 的 /host/proc 等即此位。
	hostMounts []string
	// systemdArgs systemd 通道专属参数覆盖：docker 与 systemd 路径语义不同的组件
	// （node-exporter：docker 读 /host/proc 挂载点、systemd 读宿主机原生 /proc）——
	// 非 nil 时 unit 的 ExecStart 用此组而非 args；nil=与 docker 同参。
	systemdArgs []string
	// bareService 无参常驻服务（systemd 通道专用）：制品本体即服务入口（带 shebang
	// 的脚本类组件，如 topology 的 topology_exporter.py——不解析 argv、无配置旗标），
	// unit 的 ExecStart 只写二进制路径。docker 通道无镜像可拉（自研脚本无官方镜像），
	// 不受本字段影响、仍按无模板处理。
	bareService bool
}

// dockerTemplates 模板登记（缺省 CMD 语义逐条注记）：
//   - victoria-metrics：-storageDataPath 指向数据卷、-httpListenAddr=:8428（注册表端口）；
//     数据卷=<deploy_root>/data/victoria-metrics（与 systemd 通道同根同目录）。
//   - blackbox-exporter：官方镜像缺省 CMD 带 --config.file，携配置时以本旗标显式覆盖到引擎
//     落盘路径；无持久化语义。
//   - 2026-11-25 Docker 通道覆盖线扩登 21 件：容器语义逐条以官方镜像实拉 inspect 为据
//     （evan-VVP docker 经镜像源实拉各钉定版本：Entrypoint/Cmd/User/Volumes/ExposedPorts
//     逐项抄录，摘要回填版本库 image_digest_oci 同批落账）；数据卷属主契约同 victoria-metrics
//     （挂数据卷者一律 user=1000:1000 对齐 mibdeploy）。未登记仅剩 2 件，如实登记原因：
//     redfish-exporter——上游 mrlhansen 项目已更名 idrac_exporter，GHCR/Docker Hub 均无
//     redfish_exporter 官方镜像（0.11.0 版本行无官方容器制品），不拿第三方镜像顶替；
//     topology——平台自研脚本（source_build），无官方镜像。二者证据见 内部台账。
var dockerTemplates = map[string]dockerTemplate{
	"victoria-metrics": {
		args:              []string{"-storageDataPath=/data", "-httpListenAddr=:8428"},
		dataContainerPath: "/data",
		user:              "1000:1000", // mibdeploy（testbed-ssh.md §1）；双通道同根数据目录属主契约
	},
	"blackbox-exporter": {
		args:                []string{},
		configContainerPath: "/etc/blackbox_exporter/config.yml",
		configFlag:          "--config.file=/etc/blackbox_exporter/config.yml",
	},
	// alertmanager（prom/alertmanager 实拉：User=nobody、Cmd 缺省 --config.file=/etc/alertmanager/alertmanager.yml
	// --storage.path=/alertmanager、Volumes=/alertmanager）：args 只固定存储路径，配置旗标携配置时追加
	// （二进制 --config.file 缺省值即同一路径，无配置时镜像自带示例配置可起）。
	"alertmanager": {
		args:                []string{"--storage.path=/alertmanager"},
		configContainerPath: "/etc/alertmanager/alertmanager.yml",
		configFlag:          "--config.file=/etc/alertmanager/alertmanager.yml",
		dataContainerPath:   "/alertmanager",
		user:                "1000:1000",
	},
	// prometheus（prom/prometheus 实拉：User=nobody(65534)、数据位 /prometheus）：
	// --web.enable-remote-write-receiver 开 remote-write 接收（用户 2026-11-25 优先4 定版：
	// 本体可作 vmagent remote_write 下一跳）；抓取配置经 --config.file 挂载（携配置时追加）。
	"prometheus": {
		args:                []string{"--storage.tsdb.path=/prometheus", "--web.listen-address=0.0.0.0:9090", "--web.enable-remote-write-receiver"},
		configContainerPath: "/etc/prometheus/prometheus.yml",
		configFlag:          "--config.file=/etc/prometheus/prometheus.yml",
		dataContainerPath:   "/prometheus",
		user:                "65534:65534",
	},
	// alloy（grafana/alloy 实拉：Entrypoint=/bin/alloy、Cmd=run /etc/alloy/config.alloy
	// --storage.path=/var/lib/alloy/data）：配置路径是 run 的位置参数——以 configFlag 充当尾随
	// 位置参数（生成器把 configFlag 追加在 args 末尾，语义恰合）；无配置不起（alloy 必带配置，
	// 向导恒生成）。数据卷不用镜像缺省 /var/lib/alloy/data：该路径父目录 /var/lib/alloy 在
	// 镜像内为 alloy:alloy 0770，uid 1000 无法穿越父目录触达挂载点（2026-11-25 真机实测
	// mkdir permission denied crash-loop；同机 root 运行与根级挂载点均正常）——改根级
	// /alloy-data 作 storage.path 与挂载点，语义等价、属主契约不变。
	"alloy": {
		args:                []string{"run", "--storage.path=/alloy-data", "--server.http.listen-addr=0.0.0.0:12345"},
		configContainerPath: "/etc/alloy/config.alloy",
		configFlag:          "/etc/alloy/config.alloy",
		dataContainerPath:   "/alloy-data",
		user:                "1000:1000",
	},
	// grafana（grafana/grafana 实拉：User=472、Entrypoint=/run.sh、ExposedPorts=3000）：
	// 配置缺省路径即 /etc/grafana/grafana.ini（挂载即生效、无旗标）；数据卷 /var/lib/grafana，
	// 以卷属主 1000 运行（官方镜像支持任意 uid，run.sh 非 root 时直启）。
	"grafana": {
		args:                []string{},
		configContainerPath: "/etc/grafana/grafana.ini",
		dataContainerPath:   "/var/lib/grafana",
		user:                "1000:1000",
	},
	// ipmi-exporter（prometheuscommunity/ipmi-exporter 实拉：User=nobody、Cmd 空）：
	// --config.file 携配置时追加。注记：本机 IPMI 模式需 /dev/ipmi0 设备直通，生成器无
	// devices 字段——docker 通道仅覆盖远程 IPMI 配置形态，本机模式走 systemd 通道。
	"ipmi-exporter": {
		args:                []string{},
		configContainerPath: "/etc/ipmi_exporter/config.yml",
		configFlag:          "--config.file=/etc/ipmi_exporter/config.yml",
	},
	// loki（grafana/loki 实拉：User=10001、Cmd=-config.file=/etc/loki/local-config.yaml）：
	// 缺省配置路径与镜像自带 local-config.yaml 同位（其存储路径缺省 /loki）；数据卷 /loki。
	"loki": {
		args:                []string{},
		configContainerPath: "/etc/loki/local-config.yaml",
		configFlag:          "-config.file=/etc/loki/local-config.yaml",
		dataContainerPath:   "/loki",
		user:                "1000:1000",
	},
	// promtail（grafana/promtail 实拉：Cmd=-config.file=/etc/promtail/config.yml）：
	// positions 文件路径由配置内容自带（positions.filename），模板不设数据卷；注记：
	// 宿主日志目录挂载生成器未覆盖，docker 通道按配置内路径采集（容器内可见路径为准）。
	"promtail": {
		args:                []string{},
		configContainerPath: "/etc/promtail/config.yml",
		configFlag:          "-config.file=/etc/promtail/config.yml",
		dataContainerPath:   "/var/lib/promtail",
		user:                "1000:1000",
	},
	// pyroscope（grafana/pyroscope 实拉：User=pyroscope、Cmd=-config.file=/etc/pyroscope/config.yaml、
	// Volumes=/data,/data-compactor,/data-metastore）：数据卷只登记主存储 /data（生成器单数据位）；
	// compactor/metastore 两卷走容器本地层（临时元数据，重启丢弃可重建，主数据不丢）。
	"pyroscope": {
		args:                []string{},
		configContainerPath: "/etc/pyroscope/config.yaml",
		configFlag:          "-config.file=/etc/pyroscope/config.yaml",
		dataContainerPath:   "/data",
		user:                "1000:1000",
	},
	// snmp-exporter（prom/snmp-exporter 实拉：Cmd=--config.file=/etc/snmp_exporter/snmp.yml）。
	"snmp-exporter": {
		args:                []string{},
		configContainerPath: "/etc/snmp_exporter/snmp.yml",
		configFlag:          "--config.file=/etc/snmp_exporter/snmp.yml",
	},
	// syslog-ng（balabit/syslog-ng 实拉：Entrypoint=entrypoint.sh、ExposedPorts 514/udp,601,6514）：
	// 官方入口以缺省路径 /etc/syslog-ng/syslog-ng.conf 启动，挂载即生效、无旗标；
	// 数据卷 /var/lib/syslog-ng（persist 文件与磁盘缓冲）。
	"syslog-ng": {
		args:                []string{},
		configContainerPath: "/etc/syslog-ng/syslog-ng.conf",
		dataContainerPath:   "/var/lib/syslog-ng",
		user:                "1000:1000",
	},
	// telegraf（library/telegraf 实拉：Entrypoint=tini+entrypoint.sh、Cmd=telegraf）：
	// 官方 entrypoint 对以 - 开头的参数自动补 telegraf 主命令，故 configFlag 单串即合法命令；
	// 无配置时 Cmd 缺省 telegraf 读镜像自带 /etc/telegraf/telegraf.conf。
	"telegraf": {
		args:                []string{},
		configContainerPath: "/etc/telegraf/telegraf.conf",
		configFlag:          "--config=/etc/telegraf/telegraf.conf",
		configReaderGID:     999, // 官方镜像 entrypoint 降权到 telegraf 用户（uid/gid 999）
	},
	// node-exporter（prom/node-exporter 实拉：Entrypoint=node_exporter、无 Cmd）：
	// docker 通道靠 host 卷挂载读宿主机 /proc /sys /（源仓库 compose 定版参数）；
	// systemd 通道进程在宿主机原生路径上跑，systemdArgs 改回 /proc /sys。
	// 配置面=--web.config.file 的 web.yml（可空跑，无配置时不加旗标）。
	"node-exporter": {
		args: []string{"--path.procfs=/host/proc", "--path.sysfs=/host/sys", "--path.rootfs=/rootfs",
			"--collector.filesystem.mount-points-exclude=^/(sys|proc|dev|host|etc)($|/)"},
		systemdArgs:         []string{"--path.procfs=/proc", "--path.sysfs=/sys"},
		configContainerPath: "/etc/node-exporter/web.yml",
		configFlag:          "--web.config.file=/etc/node-exporter/web.yml",
		hostMounts:          []string{"/proc:/host/proc:ro", "/sys:/host/sys:ro", "/:/rootfs:ro"},
	},
	// topology（自研脚本 topology_exporter.py，单文件、shebang、不解析 argv）：
	// 无官方镜像，docker 通道不适用；systemd 通道以 bareService 形态登记——
	// ExecStart 只写制品本体，脚本自启 HTTP :9700 输出拓扑指标（数据文件缺失
	// 时如实输出空集，不冒充有数据）。2026-11-26 第 2 件恢复补登。
	"topology": {
		args:        []string{},
		bareService: true,
	},
	// redfish-exporter（jenningsloy318/redfish_exporter 单二进制，无官方镜像、
	// docker 通道仍由 OCI 摘要闸拦）：本条目只供 systemd 通道渲染 unit——
	// 此前无条目致 systemdUnitContent 判覆盖面外、冷装不落 unit、start 必败
	// （2026-11-28 战役实测：退役后重装 order 275 step4 exit 5）。
	"redfish-exporter": {
		args:                []string{},
		configContainerPath: "/etc/redfish-exporter/redfish.yml",
		configFlag:          "--config.file=/etc/redfish-exporter/redfish.yml",
	},
	// telegraf-gnmi：与 telegraf 同一官方镜像（gnmi 为 telegraf 内置 input 插件），模板同构。
	"telegraf-gnmi": {
		args:                []string{},
		configContainerPath: "/etc/telegraf/telegraf.conf",
		configFlag:          "--config=/etc/telegraf/telegraf.conf",
		configReaderGID:     999, // 与 telegraf 同一官方镜像、同降权口径
	},
	// victoria-logs（victoriametrics/victoria-logs 实拉：Entrypoint=/victoria-logs-prod、9428）。
	"victoria-logs": {
		args:              []string{"-storageDataPath=/storage", "-httpListenAddr=:9428"},
		dataContainerPath: "/storage",
		user:              "1000:1000",
	},
	// vmagent（victoriametrics/vmagent 实拉：8429）：remoteWrite 缺省配对=同机 victoria-metrics
	// 8428。remoteWrite 只认启动旗标（promscrape 配置拒绝 remote_write 段，真机实测）：
	// 一键关联（旗标型）经 dockerArgOverrides 在渲染时替换本缺省旗标，不落配置文件。
	// 抓取配置经 -promscrape.config 挂载；远程写队列落数据卷 /vmagentdata。
	"vmagent": {
		args:                []string{"-httpListenAddr=:8429", "-remoteWrite.url=http://127.0.0.1:8428/api/v1/write", "-remoteWrite.tmpDataPath=/vmagentdata"},
		configContainerPath: "/etc/vmagent/config.yml",
		configFlag:          "-promscrape.config=/etc/vmagent/config.yml",
		dataContainerPath:   "/vmagentdata",
		user:                "1000:1000",
	},
	// vmalert（victoriametrics/vmalert 实拉：8880）：datasource/remoteWrite/remoteRead 缺省同机
	// victoria-metrics 8428（同 vmagent 口径）；规则文件经 -rule 挂载（携配置时追加）。
	// -notifier.url 缺省同机 alertmanager 9093：vmalert 载入告警规则时无 notifier 即 fatal
	// 退出（2026-11-25 真机实测；systemd 向导模板 ExecStart 本就带此旗标，docker 模板补齐）。
	"vmalert": {
		args:                []string{"-httpListenAddr=:8880", "-datasource.url=http://127.0.0.1:8428", "-remoteWrite.url=http://127.0.0.1:8428", "-remoteRead.url=http://127.0.0.1:8428", "-notifier.url=http://127.0.0.1:9093"},
		configContainerPath: "/etc/vmalert/rules.yml",
		configFlag:          "-rule=/etc/vmalert/rules.yml",
	},
	// vmauth（victoriametrics/vmauth 实拉：8427）：配置经 -auth.config 挂载（携配置时追加）。
	"vmauth": {
		args:                []string{"-httpListenAddr=:8427"},
		configContainerPath: "/etc/vmauth/config.yml",
		configFlag:          "-auth.config=/etc/vmauth/config.yml",
	},
	// vmstorage（victoriametrics/vmstorage 实拉：8400/8401/8482；镜像 tag 带 -cluster 后缀，
	// 摘要按 -cluster 清单锁定）：数据卷 /storage。
	"vmstorage": {
		args:              []string{"-storageDataPath=/storage", "-httpListenAddr=:8482"},
		dataContainerPath: "/storage",
		user:              "1000:1000",
	},
	// vminsert/vmselect（-cluster 清单）：模板不带 -storageNode——旧占位
	// 127.0.0.1:8480/8481 在容器内指向自身、端口也是自身 HTTP 口，是能起
	// 进程却写不进/查不到的假默认（ 消灭）。storageNode 一律由渲染期
	// dockerArgOverrides 按真实端点派生（集群拓扑＞关联＞同机 vmstorage
	// 实例/同单共装）；无端点可派生时计划期硬拦（storage_endpoint_missing）。
	"vminsert": {
		args: []string{"-httpListenAddr=:8480"},
	},
	"vmselect": {
		args: []string{"-httpListenAddr=:8481"},
	},
	// vmbackup/vmrestore/vmctl（victoriametrics/vmutils 三件，实拉 Entrypoint=/vm*-prod、无端口）：
	// 一次性工具——模板只登记镜像形态与数据位，运行参数属单次作业参数、不进定版模板。
	// 部署语义（2026-11-26 定版，engine oneshotComponent 同口径）：两通道均止于投递＋
	// 登记（oneshot_never_run），不起 unit/容器；真实运行以作业参数单次执行，退出码
	// 由复探按 oneshot_runs 对账。此前 systemd 通道无 unit 恒败退出 5、docker 通道裸
	// 起容器立即退出，均属把工具当常驻服务建模的缺口，已修。
	"vmbackup": {
		args:              []string{},
		dataContainerPath: "/backup",
		user:              "1000:1000",
	},
	"vmrestore": {
		args:              []string{},
		dataContainerPath: "/storage",
		user:              "1000:1000",
	},
	"vmctl": {
		args: []string{},
	},
	// categraf（flashcatcloud/categraf；2026-11-25 升格为可部署组件）：2026-11-26 专线实拉
	// v0.5.24 镜像 inspect 核对——ENTRYPOINT=["/usr/bin/tini","--"]、CMD=["/entrypoint.sh"]，
	// entrypoint.sh setcap 后 exec /usr/bin/categraf -configs=/etc/categraf/conf（旗标内置、
	// 不转发 "$@"），配置在 /etc/categraf/conf/config.toml、同目录 input.* 插件配置。
	// 故平台配置挂 /etc/categraf/conf/config.toml 覆盖镜像自带主配置即可；configFlag 必须
	// 留空——compose 一旦写 command 就会顶掉镜像 CMD，tini 会把旗标当程序 exec（订单 97
	// 实测 Restarting 127 循环），镜像内置旗标与挂载点已同口径、无需平台再下旗标。
	// 无持久化数据位。
	// （2026-11-29）缺口收口：插件配置 input.snmp/snmp.toml 随单送达——建单时点解析
	// 该实例锚定的 external 载体生成版本（artifact.anchor_instance_id），部署期落盘
	// <deploy_root>/etc/categraf/input.snmp/snmp.toml（与 config.toml 同根 etc/categraf/），
	// compose 目录挂载 <…>/input.snmp:/etc/categraf/conf/input.snmp:ro（目录挂载：落盘
	// 临时文件+原子改名不脱钩 inode）——落盘路径与容器内加载口径（conf/<input.*>/）一致。
	"categraf": {
		args:                []string{},
		configContainerPath: "/etc/categraf/conf/config.toml",
		configFlag:          "",
	},
	// nightingale（flashcatcloud/nightingale； 第 29 组件线 2026-11-27）：模板只承载 n9e 本体
	// 容器定版参数（组伴生 mysql/redis 由 nightingale.go 组 compose 生成器承载——成组单 compose
	// 走 stepRenderConfigNightingaleGroup，不经 generateComposeFile 单服务生成器）。
	// 官方 compose-bridge 实物口径：挂 etc→/app/etc、command /app/n9e、端口 17000（HTTP）/20090
	//（ibex RPC）。配置挂载位 /app/etc/config.toml（官方镜像工作目录 /app，缺省读 ./etc/config.toml
	// ——configFlag 留空，与 categraf 同形态：compose 一旦写 command 即顶掉镜像 CMD，须显式 /app/n9e，
	// 组生成器已带该 command）。无独立数据卷（平台模板 [Log] Output=stdout、内嵌 TSDB 关闭——
	// 指标存储统一走平台 VictoriaMetrics 数据源）。
	"nightingale": {
		args:                []string{},
		configContainerPath: "/app/etc/config.toml",
		configFlag:          "",
		// systemd 二进制模式（2026-12-11 用户令补）：n9e -configs <配置目录>
		// （目录含 config.toml＋metrics.yaml，落盘步同目录交付）；/app/etc 由
		// unit 渲染改写为主机配置路径的目录。
		systemdArgs: []string{"-configs", "/app/etc"},
	},
}

// rewriteDockerDataPaths docker 通道配置内容路径改写：模板按主机口径渲染数据目录
// （<deploy_root>/data/<key>），容器内该路径不存在/无权限（loki mkdir /opt 拒、
// promtail positions 同理）——落盘前改写为模板定版容器数据挂载点。
func (e *Engine) rewriteDockerDataPaths(plan *model.OrderTargetPlan, key, content string) string {
	if ChannelFor(plan, key) != model.DeployModeDocker {
		return content
	}
	tpl, ok := dockerTemplates[key]
	if !ok || tpl.dataContainerPath == "" {
		return content
	}
	return strings.ReplaceAll(content, e.cfg.DeployRoot+"/data/"+key, tpl.dataContainerPath)
}

// DockerChannelCovered 组件是否被 docker 通道覆盖（建单闸与向导置灰依据）：
// 模板已登记。镜像摘要锁定与否另查（锁定在版本库，随所选版本走）。
func DockerChannelCovered(key string) bool {
	_, ok := dockerTemplates[key]
	return ok
}

// composeFilePath 目标机 compose 文件路径（引擎生成落盘位；与配置落盘同根）。
// 入参为落位 slug（：集群组单传 PlanSlug，非集群恒等于组件键）。
func (e *Engine) composeFilePath(slug string) string {
	return fmt.Sprintf("%s/compose/%s/docker-compose.yml", e.cfg.DeployRoot, slug)
}

// generateComposeFile 生成 docker-compose.yml（注册表与 configgen 同源）：
//   - 镜像：components.image_ref + 版本库锁定 image_digest_oci（`ref@sha256:<oci>`）——禁浮动 tag；
//   - 端口：components.ports 逐条宿主映射（udp 显式 /udp）；
//   - 配置：计划携配置时把引擎落盘路径 bind 进容器（挂载位=模板定版）并追加命令旗标——
//     配置内容与 systemd 通道同源（同一 config_versions 行、同一 cred:// 回填）；
//   - 不写 compose depends_on：跨组件依赖由引擎拓扑序保证（依赖组件先行）；同 compose 文件
//     内只有单服务；跨项目互通走宿主映射端口（与 systemd 通道 127.0.0.1 互联同口径）。
//
// argOverrides 旗标覆盖（部署时按一键关联/主机可达地址生成）：键=旗标前缀
// （如 "-remoteWrite.url="），值=替换值集。模板 args 中同前缀旗标全部被替换。
type argOverrides map[string][]string

// applyArgOverrides 旗标覆盖应用（docker compose 与 systemd unit 共用实现）：
// 覆盖表命中的前缀，缺省旗标整体替换为覆盖值集（前缀字典序确定性输出）。
func applyArgOverrides(args []string, overrides argOverrides) []string {
	if len(overrides) == 0 {
		return args
	}
	prefixes := make([]string, 0, len(overrides))
	for p := range overrides {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	kept := make([]string, 0, len(args))
	for _, a := range args {
		drop := false
		for _, p := range prefixes {
			if strings.HasPrefix(a, p) {
				drop = true
				break
			}
		}
		if !drop {
			kept = append(kept, a)
		}
	}
	for _, p := range prefixes {
		for _, v := range overrides[p] {
			kept = append(kept, p+v)
		}
	}
	return kept
}

// generateComposeFile 参数 orderID（ZV392 缺口3）：compose 服务打订单标签——失败单孤儿容器
// 按订单标签回收本单容器（orphan_reclaim.go）的定位依据。
func generateComposeFile(plan *model.OrderTargetPlan, key string, pin model.OrderVersionPin, configRemote, planHash, deployRoot string, orderID int64, overrides argOverrides, authEnvFile string, imageRepoOverride string, extraVolumes ...string) (string, error) {
	comp, ok := plan.Components[key]
	if !ok {
		return "", fmt.Errorf("组件 %s 未在计划解析结果中", key)
	}
	tpl, ok := dockerTemplates[key]
	if !ok {
		return "", fmt.Errorf("组件 %s 未被 docker 通道首批覆盖（生成器无容器定版模板，不猜参数）", key)
	}
	if comp.ImageRef == "" {
		return "", fmt.Errorf("组件 %s 注册表无 image_ref（非镜像形态组件，docker 通道拒绝）", key)
	}
	if pin.ImageDigestOCI == "" {
		return "", fmt.Errorf("组件 %s 所钉版本 %s 未锁定镜像摘要（image_digest_oci 空）——无锁定镜像不许部署", key, pin.Version)
	}
	var b strings.Builder
	b.WriteString("# docker-compose.yml —— mibui-fusion 部署引擎生成（混合部署线；禁手改）\n")
	b.WriteString("# 同源：组件注册表（image_ref/ports）+ configgen 钉定配置（cred:// 回填后落盘 bind）+ 版本库锁定镜像摘要（component_versions.image_digest_oci）\n")
	fmt.Fprintf(&b, "# 计划 %s / 组件 %s / 钉定版本 %s\n", shortHash(planHash), key, pin.Version)
	slug := PlanSlug(plan, key)
	fmt.Fprintf(&b, "name: mibui-%s\n", slug)
	fmt.Fprintf(&b, "services:\n")
	fmt.Fprintf(&b, "  %s:\n", key)
	imageRepo := comp.ImageRef
	if imageRepoOverride != "" {
		// 镜像加速前缀生效时 compose 引用实际拉取的仓库形（本地镜像按该引用
		// 登记 RepoDigests，官方形在本机解析不到——2026-12-10 真机实测）。
		imageRepo = imageRepoOverride
	}
	fmt.Fprintf(&b, "    image: %s@sha256:%s\n", imageRepo, pin.ImageDigestOCI)
	fmt.Fprintf(&b, "    container_name: mibui-%s\n", slug)
	b.WriteString("    pull_policy: never  # 镜像由 image_fetch 步按锁定摘要拉取并核验；compose 不再远端拉取（禁漂移）\n")
	// ：凭据 env 文件（0600，引擎渲染步落盘；只引路径，凭据本体不进 compose 正文）。
	if authEnvFile != "" {
		fmt.Fprintf(&b, "    env_file:\n      - %s\n", authEnvFile)
	}
	// ZV392 缺口3：订单标签（失败单孤儿容器按订单标签回收本单容器的定位依据；标签前时代
	// 存量容器无标签、回收链够不着——如实登记不冒充覆盖）。
	fmt.Fprintf(&b, "    labels:\n")
	fmt.Fprintf(&b, "      %s: \"%d\"\n", reclaimLabelOrderID, orderID)
	fmt.Fprintf(&b, "      %s: \"%s\"\n", reclaimLabelComp, key)
	fmt.Fprintf(&b, "      %s: \"%s\"\n", reclaimLabelPlan, planHash)
	// 端口映射（注册表定版口径；udp 显式 /udp）
	// F-D4 订正（组 26 实锤，推翻 e6c2f910 的 F-D3 端口诊断）：计划端口在建单时已由
	// applyClusterIsolation 按隔离基偏移过一次（cluster_deploy.go），generateComposeFile
	// 收到的是已偏移的终值——此处原样发布即与监听口一致，绝不许再调 ClusterPort，
	// 否则发布口 = 监听口 + base×100（组 26 vmstorage：听 9682/9600/9601，发布
	// 10882/10800/10801，双倍偏移，探针全拒、三单卡第 5 步）。监听口的单次偏移
	// 由 dockerArgOverrides 对注册表常量做（同源不同入口），与此处不叠加。
	ports := append([]model.PortEntry{}, comp.Ports...)
	sort.Slice(ports, func(i, j int) bool { return ports[i].Port < ports[j].Port })
	if len(ports) > 0 {
		b.WriteString("    ports:\n")
		for _, pe := range ports {
			hostPort, containerPort := pe.Port, pe.Port
			if pe.Protocol == "udp" {
				fmt.Fprintf(&b, "      - \"%d:%d/udp\"\n", hostPort, containerPort)
			} else {
				fmt.Fprintf(&b, "      - \"%d:%d\"\n", hostPort, containerPort)
			}
		}
	}
	// 挂载（配置 ro=计划携配置时与 systemd 通道同一份落盘内容同一路径；数据 rw=模板定版数据目录，
	// 与 systemd 通道 <deploy_root>/data/<key> 同根）
	var volumes []string
	if configRemote != "" && tpl.configContainerPath != "" {
		volumes = append(volumes, fmt.Sprintf("%s:%s:ro", configRemote, tpl.configContainerPath))
	}
	if tpl.dataContainerPath != "" {
		volumes = append(volumes, fmt.Sprintf("%s/data/%s:%s", deployRoot, slug, tpl.dataContainerPath))
	}
	volumes = append(volumes, extraVolumes...)
	volumes = append(volumes, tpl.hostMounts...)
	if len(volumes) > 0 {
		b.WriteString("    volumes:\n")
		for _, v := range volumes {
			fmt.Fprintf(&b, "      - \"%s\"\n", v)
		}
	}
	// 运行身份（数据目录属主契约；仅挂载数据卷的组件有此位）
	if tpl.user != "" {
		fmt.Fprintf(&b, "    user: %q\n", tpl.user)
	}
	// 命令（模板定版参数 + 携配置时追加配置旗标）
	args := append([]string{}, tpl.args...)
	// 旗标覆盖（一键关联旗标型字段 + 跨容器可达地址）：与 systemd 通道 unit
	// 渲染共用 applyArgOverrides（同一套前缀替换语义，禁两处分叉）。
	args = applyArgOverrides(args, overrides)
	if configRemote != "" && tpl.configFlag != "" {
		args = append(args, tpl.configFlag)
	}
	if len(args) > 0 {
		b.WriteString("    command:\n")
		for _, a := range args {
			fmt.Fprintf(&b, "      - %q\n", a)
		}
	}
	b.WriteString("    restart: unless-stopped\n")
	return b.String(), nil
}

// shortHash 任意哈希视图截短（显示位，非对账位）。
func shortHash(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// stepImageFetchDocker 镜像获取与锁定核验（image_fetch 阶段 docker 分支）：
// 本地已有按摘要引用的镜像则跳过拉取；否则 docker pull（三档退避 5s→15s→45s，
// SPEC 10.2.4 镜像获取失败可重试口径；ctx 取消即时停）；核验 RepoDigests 含锁定摘要
// ——摘要不符判败不部署（禁把未锁定镜像洗白成已锁定）。
func (e *Engine) stepImageFetchDocker(ctx context.Context, ch sshx.Channel, o *model.DeployOrder,
	plan *model.OrderTargetPlan, hr *model.HostRun, s *model.OrderStep) (json.RawMessage, error) {
	pin, ok := plan.Versions[s.ComponentKey]
	if !ok || pin.ImageDigestOCI == "" {
		return nil, fmt.Errorf("组件 %s 无锁定镜像摘要（image_digest_oci 空）——无锁定镜像不许部署", s.ComponentKey)
	}
	comp, ok := plan.Components[s.ComponentKey]
	if !ok || comp.ImageRef == "" {
		return nil, fmt.Errorf("组件 %s 注册表无 image_ref", s.ComponentKey)
	}
	out, err := e.pullDigestImage(ctx, ch, o, hr, s, comp.ImageRef, pin.ImageDigestOCI)
	if err != nil {
		return mustJSONRaw(map[string]string{"image": fmt.Sprintf("%s@sha256:%s", comp.ImageRef, pin.ImageDigestOCI), "pull_error": err.Error()}),
			fmt.Errorf("镜像拉取/核验失败（锁定摘要 %s…）: %w", shortHash(pin.ImageDigestOCI), err)
	}
	detail := map[string]any{
		"image": out.EffectiveRef, "effective_image": out.EffectiveRef, "repo_digests": out.RepoDigests, "pulled": out.Pulled,
		"locked_oci": pin.ImageDigestOCI, "version": pin.Version, "via_mirror": out.ViaMirror,
		"note": "docker 通道：按版本库锁定摘要引用镜像；RepoDigests 核验通过（禁浮动 tag）",
	}
	if out.MirrorPrefix != "" {
		detail["mirror_prefix"] = out.MirrorPrefix
		detail["mirror_fallback"] = out.FellBack
	}
	return mustJSONRaw(detail), nil
}

// dockerInspectRepoDigests 按摘要引用读镜像 RepoDigests（本地无此镜像=has=false，不判错）。
func (e *Engine) dockerInspectRepoDigests(ctx context.Context, ch sshx.Channel, digestRef string) (string, bool) {
	r, err := ch.Run(ctx, "/usr/bin/docker image inspect "+digestRef+" --format '{{json .RepoDigests}}'",
		sshx.RunOpts{Timeout: 30 * time.Second})
	if err != nil || r.ExitCode != 0 {
		return "", false
	}
	out := strings.TrimSpace(r.Stdout)
	if out == "" || out == "null" {
		return "", false
	}
	return out, true
}

// stepRenderConfigDocker 配置落盘 + compose 文件落盘（render_config 阶段 docker 分支）。
// 配置与 systemd 通道同源（同一 config_versions 行、同一 cred:// 回填、同一 0600 判定、
// 同一落盘路径口径）；compose 文件由引擎按注册表+configgen 同源生成后投递（哈希对账）。
// 回执顶层键与 systemd 通道一致（remote_path/content_sha256/...，向导落盘对账复用），另附
// compose 子对象与 deploy_mode 标记。
// dockerArgOverrides 部署时旗标覆盖（一键关联的生效面）：
//   - vmagent remote_write（旗标型关联）：有 active 关联时 -remoteWrite.url
//     整体替换为关联 rendered_url 集；无关联保留模板缺省（单机回环）。
//   - vminsert/vmselect -storageNode： 后模板无缺省——集群单用拓扑、
//     有 storage_nodes 关联用关联值、无关联按同机真实 storage 端点派生
//     （sameHostStorageNodes：同单共装或在册 vmstorage 实例），无端点不
//     覆盖（计划期已硬拦，落空则进程起不来、探针如实判败）。
//
// sameHostStorageNodes ：单组件（非集群单）vminsert/vmselect 的
// storageNode 同机派生——只认真实存在的 storage 端点，消灭旧口径「本机
// IP 必派生」的假默认（同机根本没有 vmstorage 时照样拼 <mgmt_ip>:8400，
// 进程能起、数据面空转）。来源二：①同单共装 vmstorage（端点即本机，
// 端口随计划 planPort）；②同机在册 running 的 vmstorage 实例——
// 隔离组成员按其落位名 -gN 后缀偏移端口。两者皆无返回空（不覆盖）。
func (e *Engine) sameHostStorageNodes(plan *model.OrderTargetPlan, hostID int64, key, planPort string) []string {
	base := 8400
	if key == "vmselect" {
		base = 8401
	}
	h, err := e.db.GetHost(hostID)
	if err != nil || h == nil || h.MgmtIP == "" {
		return nil
	}
	if plan != nil {
		coInstall := false
		for _, k := range plan.ResolvedKeys {
			if k == "vmstorage" {
				coInstall = true
				break
			}
		}
		if coInstall {
			for _, hid := range plan.HostIDs {
				if hid == hostID {
					return []string{h.MgmtIP + ":" + planPort}
				}
			}
		}
	}
	storageComp, err := e.db.GetComponentByKey("vmstorage")
	if err != nil || storageComp == nil {
		return nil
	}
	insts, err := e.db.ListInstancesOfHost(hostID)
	if err != nil {
		return nil
	}
	var out []string
	for _, in := range insts {
		// 只认 running：unknown 是平台未探明态、undeployed 是已下线——把
		// unknown 当端点来源等于拿未探明状态涂绿（ 活验实锤：已回滚
		// 组的 storage 实例行滞留 unknown，容器早已不存在）。
		if in.ComponentID != storageComp.ID || in.Status != model.InstanceRunning {
			continue
		}
		out = append(out, fmt.Sprintf("%s:%d", h.MgmtIP, ClusterPort(slugBaseOfInstance(in), base)))
	}
	sort.Strings(out)
	return out
}

// slugBaseOfInstance 从实例落位名（容器名＞unit 名＞实例名）解析 -gN 隔离
// 基；无后缀（存量单机落位）返回 0。
func slugBaseOfInstance(in model.ComponentInstance) int {
	for _, name := range []string{in.ContainerName, in.UnitName, in.Name} {
		if idx := strings.LastIndex(name, "-g"); idx >= 0 {
			if n, err := strconv.Atoi(name[idx+2:]); err == nil && n >= 0 {
				return n
			}
		}
	}
	return 0
}

func (e *Engine) dockerArgOverrides(plan *model.OrderTargetPlan, hostID int64, key string) argOverrides {
	out := argOverrides{}
	linkURLs := func(field string) []string {
		links, err := e.db.ListLinksForField(hostID, key, field)
		if err != nil {
			return nil
		}
		var urls []string
		for _, l := range links {
			urls = append(urls, l.RenderedURL)
		}
		sort.Strings(urls)
		return urls
	}
	//  集群按组隔离：组单（ClusterSpec 在场）隔离基>0 时，集群四组件的
	// 监听口与 storage RPC 口按基偏移（模板 args 是存量定版口，靠覆盖改写；
	// vmstorage 的 RPC 口模板未列、由覆盖新增——applyArgOverrides 恒追加）。
	if plan != nil && plan.ClusterSpec != nil && plan.ClusterBase > 0 {
		off := plan.ClusterBase
		switch key {
		case "vminsert":
			out["-httpListenAddr="] = []string{fmt.Sprintf(":%d", ClusterPort(off, 8480))}
		case "vmselect":
			out["-httpListenAddr="] = []string{fmt.Sprintf(":%d", ClusterPort(off, 8481))}
		case "vmstorage":
			out["-httpListenAddr="] = []string{fmt.Sprintf(":%d", ClusterPort(off, 8482))}
			out["-vminsertAddr="] = []string{fmt.Sprintf(":%d", ClusterPort(off, 8400))}
			out["-vmselectAddr="] = []string{fmt.Sprintf(":%d", ClusterPort(off, 8401))}
		case "vmauth":
			out["-httpListenAddr="] = []string{fmt.Sprintf(":%d", ClusterPort(off, 8427))}
		}
	}
	switch key {
	case "vmagent":
		if urls := linkURLs("remote_write"); len(urls) > 0 {
			out["-remoteWrite.url="] = urls
		}
		// ：有关联凭据时启用 envflag（凭据走 env_file 0600 注入，
		// 不上命令行明文——硬化③；env 文件由渲染步落盘，见 stepRenderConfigDocker
		// 与 stepSystemdUnit）。无凭据时不加此旗标，产物逐字节不变。
		if _, ok := e.writeAuthForField(hostID, "vmagent", "remote_write", nil); ok {
			out["-envflag.enable"] = []string{""}
		}
	case "vmalert":
		// 件⑩ 关联推广：数据源关联覆盖 -datasource.url（仅查询面；
		// remoteWrite/remoteRead 保留模板缺省，理由见 component_links 登记）。
		if urls := linkURLs("datasource_url"); len(urls) > 0 {
			out["-datasource.url="] = urls
		}
	case "vminsert", "vmselect":
		port := "8400"
		if key == "vmselect" {
			port = "8401"
		}
		if plan != nil && plan.ClusterBase > 0 {
			if key == "vmselect" {
				port = fmt.Sprintf("%d", ClusterPort(plan.ClusterBase, 8401))
			} else {
				port = fmt.Sprintf("%d", ClusterPort(plan.ClusterBase, 8400))
			}
		}
		if plan != nil && plan.ClusterSpec != nil {
			// 集群单：拓扑即本单真值，优先于关联面 storage_nodes 链接——链接
			// 可能是单组件时代的存量指向（端口/落位与本组隔离基无关），让它
			// 压过拓扑会把组内数据面指向组外地址（ 活验实锤）。
			nodes := []string{}
			for _, n := range plan.ClusterSpec.Nodes {
				hasStorage := false
				for _, r := range n.Roles {
					if r == model.ClusterRoleStorage {
						hasStorage = true
						break
					}
				}
				if !hasStorage {
					continue
				}
				if h, err := e.db.GetHost(n.HostID); err == nil && h != nil && h.MgmtIP != "" {
					nodes = append(nodes, h.MgmtIP+":"+port)
				}
			}
			if len(nodes) > 0 {
				out["-storageNode="] = nodes
			} else if h, err := e.db.GetHost(hostID); err == nil && h != nil && h.MgmtIP != "" {
				out["-storageNode="] = []string{h.MgmtIP + ":" + port}
			}
		} else if urls := linkURLs("storage_nodes"); len(urls) > 0 {
			out["-storageNode="] = urls
		} else if nodes := e.sameHostStorageNodes(plan, hostID, key, port); len(nodes) > 0 {
			out["-storageNode="] = nodes
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (e *Engine) stepRenderConfigDocker(ctx context.Context, ch sshx.Channel, o *model.DeployOrder,
	plan *model.OrderTargetPlan, s *model.OrderStep, hostID int64, hr *model.HostRun) (json.RawMessage, error) {
	cfgReceipt, err := e.stepDeployConfig(ctx, ch, o, plan, s, hostID)
	if err != nil {
		return nil, err
	}
	// 插件配置随单落盘：external 载体生成版本（categraf input.snmp/snmp.toml）
	// 与主配置同单送达；无登记=零动作（既有单行为不变）。主配置缺席也独立落盘。
	pluginReceipt, perr := e.stepDeployPluginConfigs(ctx, ch, o, plan, s, hostID)
	if perr != nil {
		return nil, perr
	}
	// compose 挂载源=配置落盘路径（与落盘步/unit 渲染同一解析
	// resolveConfigHostPath；无配置=无挂载）。旧实现只携版本引用时按旧缺省拼
	// …/etc/<key>/config，与登记名落盘位（snmp.yml 等）脱节、挂载源不存在致
	// compose up 失败（ 实锤）。
	configRemote := e.dockerConfigRemote(plan, s.ComponentKey)
	receipt := map[string]any{"deploy_mode": model.DeployModeDocker}
	if len(cfgReceipt) > 0 {
		_ = json.Unmarshal(cfgReceipt, &receipt)
	}
	if pluginReceipt != nil {
		// 随单落盘明细并入渲染回执（remote_path/mode/sha256/版本——订单步骤回执留痕）
		var pluginDetail map[string]any
		if json.Unmarshal(pluginReceipt, &pluginDetail) == nil {
			receipt["plugin_configs"] = pluginDetail
		}
	}
	pin := plan.Versions[s.ComponentKey] // 建单闸已保证 docker 组件钉定+锁定；此处空值由生成器拦
	// 件⑩ grafana provisioning：该主机有数据源关联时，compose 把 provisioning
	// 目录 bind 进容器缺省位（文件本体由渲染配置步的附带步落盘，时序在本步之后、
	// compose up 之前）。
	var extraVolumes []string
	if s.ComponentKey == "grafana" {
		if _, _, ok := e.grafanaProvisioningContent(hostID); ok {
			extraVolumes = append(extraVolumes, fmt.Sprintf("%s:/etc/grafana/provisioning:ro", e.grafanaProvisioningDir()))
		}
	}
	// 插件配置目录挂载：主机插件目录 → 容器 conf/<input.*>/ 目录（ro）。
	// 目录挂载纪律：落盘走临时文件+原子改名（PutFile 语义）——单文件 bind mount 钉死旧
	// inode、改名即脱钩；目录挂载同目录内改名即时可见，容器重启后 local 提供方加载。
	extraVolumes = append(extraVolumes, pluginCarryMountVolumes(pluginCarriesFor(plan, hostID, s.ComponentKey))...)
	// MIB 供给挂载（缺陷 36）：categraf 镜像自带 MIB 仅两件，input.snmp 引用的标准
	// 模块无处解析——平台内嵌标准 MIB 集落盘主机 etc/categraf/mibs 后目录挂载进
	// 容器 /root/.snmp/mibs（gosmi 检索路径首位）。落盘失败=整步失败（禁无 MIB 上线）。
	if s.ComponentKey == "categraf" {
		n, merr := e.ensureCategrafMIBs(ctx, ch)
		if merr != nil {
			return mustJSONRaw(receipt), fmt.Errorf("categraf MIB 集供给失败: %w", merr)
		}
		receipt["mib_supply_files"] = n
		extraVolumes = append(extraVolumes, categrafMIBMount(e.cfg.DeployRoot))
	}
	// ：vmagent 关联凭据 env 文件先行落盘（0600＋哈希对账；失败整步失败，
	// 禁无凭据上线冒充已贯通）。回执只记路径与凭据档案 id，不记值。
	authEnvFile := ""
	if s.ComponentKey == "vmagent" {
		if a, ok := e.writeAuthForField(hostID, "vmagent", "remote_write", o.CreatedBy); ok {
			envPath := e.vmagentAuthEnvPath()
			envBody := vmagentAuthEnvContent(a)
			if err := ch.PutFile(ctx, envPath, []byte(envBody), 0o600); err != nil {
				return mustJSONRaw(receipt), fmt.Errorf("vmagent 凭据 env 文件落盘失败: %w", err)
			}
			rh, err := ch.RemoteHash(ctx, envPath)
			if err != nil {
				return mustJSONRaw(receipt), fmt.Errorf("vmagent 凭据 env 文件远端哈希对账失败: %w", err)
			}
			esum := sha256.Sum256([]byte(envBody))
			if rh != hex.EncodeToString(esum[:]) {
				return mustJSONRaw(receipt), fmt.Errorf("vmagent 凭据 env 文件远端哈希与本地不符（落地不完整）")
			}
			authEnvFile = envPath
			receipt["auth_env_file"] = map[string]any{
				"remote_path": envPath, "mode": "0600", "credential_id": a.CredID,
				"note": "vmagent 写入凭据经 envflag 注入（remoteWrite_basicAuth_*），不走命令行明文",
			}
		}
	}
	composeContent, gerr := generateComposeFile(plan, s.ComponentKey, pin, configRemote, o.PlanHash, e.cfg.DeployRoot, o.ID, e.dockerArgOverrides(plan, hostID, s.ComponentKey), authEnvFile, effectiveImageRepo(hr, s.ComponentKey), extraVolumes...)
	if gerr != nil {
		return mustJSONRaw(receipt), gerr
	}
	composePath := e.composeFilePath(PlanSlug(plan, s.ComponentKey))
	if err := ch.PutFile(ctx, composePath, []byte(composeContent), 0o644); err != nil {
		return mustJSONRaw(receipt), fmt.Errorf("compose 文件落盘失败: %w", err)
	}
	rh, err := ch.RemoteHash(ctx, composePath)
	if err != nil {
		return mustJSONRaw(receipt), fmt.Errorf("compose 远端哈希对账失败: %w", err)
	}
	sum := sha256.Sum256([]byte(composeContent))
	if rh != hex.EncodeToString(sum[:]) {
		return mustJSONRaw(receipt), fmt.Errorf("compose 远端哈希与本地不符（落地不完整）")
	}
	receipt["compose"] = map[string]any{
		"remote_path": composePath, "sha256": hex.EncodeToString(sum[:]), "remote_sha256": rh,
		"image": func() string {
			comp := plan.Components[s.ComponentKey]
			if comp.ImageRef == "" {
				return ""
			}
			return comp.ImageRef + "@sha256:" + plan.Versions[s.ComponentKey].ImageDigestOCI
		}(),
		"note": "docker-compose.yml 引擎生成（注册表+configgen 同源）；image_fetch 步按锁定摘要拉取核验",
	}
	return mustJSONRaw(receipt), nil
}

// dockerConfigRemote docker compose 配置挂载源（F-C1 模板兜底同位）：
// 计划携版本引用时按版本目标登记名；无版本引用时有向导模板的组件按模板
// 兜底路径（stepDeployConfig 已落盘或确认在场）——无配置=无挂载的旧口径
// 只对无模板组件保留。
func (e *Engine) dockerConfigRemote(plan *model.OrderTargetPlan, key string) string {
	if ref, ok := plan.Configs[key]; ok && ref.ConfigVersionID != 0 {
		return e.resolveConfigHostPath(ref, key)
	}
	if fb, ok := fallbackConfigRef(key); ok {
		return e.resolveConfigHostPath(fb, key)
	}
	return ""
}

// stepServiceStartDocker compose 起容器（start_stop 阶段 docker 分支）：
// 数据目录属主对齐 → up -d → compose ps 状态回报 → inspect .State.Running 复核
// （=systemctl is-active 复核同位）；失败收集 compose logs --tail 20 回执后停该台
// （=journalctl tail 同位，10.2.3）。
func (e *Engine) stepServiceStartDocker(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, s *model.OrderStep) (json.RawMessage, error) {
	// 一次性任务型组件：镜像已由 image_fetch 拉取核验、compose 已渲染落盘即为
	// 投递完成；不起容器（无作业参数的裸启动只会立即退出并被复探判
	// oneshot_failed——被当常驻服务拉起正是该状态的定义之一）。
	if oneshotComponent(plan, s.ComponentKey) {
		return oneshotStartDetail(s.ComponentKey), nil
	}
	composePath := e.composeFilePath(PlanSlug(plan, s.ComponentKey))
	project := "mibui-" + PlanSlug(plan, s.ComponentKey)
	base := "/usr/bin/docker compose -p " + project + " -f " + composePath
	// 数据目录属主对齐（2026-11-25 订单 64/68 实证缺陷修复）：数据目录由部署通道以
	// root 建出，compose 却强制以模板 user（多为 1000:1000）运行——不对齐属主，
	// VM/grafana/vmagent 在新机必因写不进数据目录（flock.lock 等）崩溃循环，手工
	// chown 后即愈。up 之前先 mkdir -p 把 data/var 目录建出来再递归 chown 到模板
	// user：目录若等 compose up 时由 docker 自动建，必是 root 属主、chown 时机已过
	// （首版只 chown 已存在目录，集群订单 74/75 实证仍踩 flock.lock——目录正是
	// up 时才被建出来的）。模板未声明 user（镜像缺省身份自洽）时跳过。
	// chown 失败如实判败，不许带着错属主硬起容器再靠健康检查兜圈。
	chownNote := ""
	if tpl, ok := dockerTemplates[s.ComponentKey]; ok && tpl.user != "" {
		dirs := []string{
			e.cfg.DeployRoot + "/data/" + PlanSlug(plan, s.ComponentKey),
			e.cfg.DeployRoot + "/var/" + PlanSlug(plan, s.ComponentKey),
		}
		mr, merr := ch.Run(ctx, "/bin/mkdir -p "+strings.Join(dirs, " "), sshx.RunOpts{Timeout: 15 * time.Second})
		if merr != nil || mr == nil || mr.ExitCode != 0 {
			return mustJSONRaw(map[string]string{"project": project, "chown_target": tpl.user}),
				fmt.Errorf("数据目录预建失败（mkdir -p %s）: %v", strings.Join(dirs, " "), merr)
		}
		cr, cerr := ch.Run(ctx, "/bin/chown -R "+tpl.user+" "+strings.Join(dirs, " "), sshx.RunOpts{Timeout: 60 * time.Second, Sudo: true, WhiteList: e.wl})
		if cerr != nil || cr == nil || cr.ExitCode != 0 {
			detail := ""
			if cr != nil {
				detail = firstLineOf(cr.Stderr)
			}
			return mustJSONRaw(map[string]string{"project": project, "chown_target": tpl.user, "chown_dirs": strings.Join(dirs, ",")}),
				fmt.Errorf("数据目录属主对齐失败（chown %s %s）: %v %s", tpl.user, strings.Join(dirs, " "), cerr, detail)
		}
		chownNote = fmt.Sprintf("数据目录属主已对齐 %s（%s）", tpl.user, strings.Join(dirs, ","))
	}
	r, err := ch.Run(ctx, base+" up -d", sshx.RunOpts{Timeout: dockerComposeTimeout})
	if err != nil && (r == nil || sshx.KindOf(err) != sshx.ErrKindExit) {
		return nil, fmt.Errorf("compose up 失败: %w", err) // 通道层（连接/超时），非 compose 自身非零
	}
	if r != nil && r.ExitCode != 0 {
		lr, _ := ch.Run(ctx, base+" logs --tail 20", sshx.RunOpts{Timeout: 30 * time.Second})
		logs := ""
		if lr != nil && lr.ExitCode == 0 {
			logs = strings.TrimSpace(lr.Stdout)
		}
		return mustJSONRaw(map[string]string{"project": project, "compose_file": composePath, "logs_tail": logs}),
			fmt.Errorf("docker compose up 非零退出 %d", r.ExitCode)
	}
	psOut := ""
	if pr, perr := ch.Run(ctx, base+" ps", sshx.RunOpts{Timeout: 30 * time.Second}); perr == nil && pr.ExitCode == 0 {
		psOut = strings.TrimSpace(pr.Stdout)
	}
	ir, err := ch.Run(ctx, "/usr/bin/docker inspect --format '{{.State.Running}} {{.State.Status}}' "+project,
		sshx.RunOpts{Timeout: 15 * time.Second})
	if err != nil || ir.ExitCode != 0 || !strings.HasPrefix(strings.TrimSpace(ir.Stdout), "true") {
		state := ""
		if ir != nil {
			state = strings.TrimSpace(ir.Stdout)
		}
		return mustJSONRaw(map[string]string{"project": project, "compose_ps": psOut, "state": state}),
			fmt.Errorf("容器运行态复核未过（State.Running 非 true）")
	}
	note := "docker compose up -d；inspect State.Running 复核通过（=is-active 复核同位）"
	if chownNote != "" {
		note += "；" + chownNote
	}
	return mustJSONRaw(map[string]string{
		"project": project, "compose_file": composePath, "compose_ps": psOut,
		"state": strings.TrimSpace(ir.Stdout),
		"note":  note,
	}), nil
}

// healthCheckProcessDocker 进程级判活的 docker 分支（health_probe.type=process 注册语义；
// inspect State.Running=systemctl is-active 同位判定，不落 HTTP 探测）。
func (e *Engine) healthCheckProcessDocker(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, s *model.OrderStep) (json.RawMessage, error) {
	container := "mibui-" + PlanSlug(plan, s.ComponentKey)
	basis := "health_probe type=process（docker 通道：inspect State.Running 进程级判活；无 HTTP 端点件不落 HTTP 探测）"
	r, err := ch.Run(ctx, "/usr/bin/docker inspect --format '{{.State.Running}}' "+container, sshx.RunOpts{Timeout: 15 * time.Second})
	if err != nil && (r == nil || sshx.KindOf(err) != sshx.ErrKindExit) {
		return mustJSONRaw(map[string]string{"basis": basis, "probe_error": err.Error()}),
			fmt.Errorf("健康检查执行失败: %w", err) // 通道层；容器缺失=非零退出走下方如实判败
	}
	state := ""
	if r != nil {
		state = strings.TrimSpace(r.Stdout)
	}
	if r != nil && r.ExitCode != 0 && state == "" {
		state = fmt.Sprintf("inspect exit=%d（容器缺失？）", r.ExitCode)
	}
	if r.ExitCode != 0 || state != "true" {
		return mustJSONRaw(map[string]string{"basis": basis, "state": state}),
			fmt.Errorf("健康检查未过（State.Running=%s，exit=%d）——停该台并保留现场", state, r.ExitCode)
	}
	return mustJSONRaw(map[string]string{"basis": basis, "state": "true", "note": "容器级判活出真值；组件实例状态照实推进"}), nil
}

// ProbeHostDockerViaSSH 单主机 docker 能力实测与回写（API 入口；纳管后主动探测口径）：
// 经主机登记通道材料建连 → docker version 实测 → hosts.docker_version 三态回写并返回版本视图
// （"absent"/"unavailable"/版本串）。通道建立失败原样上抛（api 层如实回 4xx/5xx）。
func (e *Engine) ProbeHostDockerViaSSH(ctx context.Context, hostID int64) (string, error) {
	hr := &model.HostRun{HostID: hostID}
	ch, closeCh, err := e.channelForHost(ctx, hr)
	if err != nil {
		return "", err
	}
	defer closeCh()
	return e.ProbeDockerAndWriteback(ctx, ch, hostID), nil
}

// ProbeDockerAndWriteback docker 能力实测与回写（部署预检时逐台执行；探测失败不判败部署——
// systemd 通道不依赖 docker，如实留探测错误于审计不拦单）。
// DK-3 合并收口（task-hostdocker）：实测/解析/三态回写唯一下沉 hostinfo.DetectViaChannel
// （docker_state 权威+老字段兼容映射+系统信息），本函数只做 legacy 版本视图适配
// （installed→版本串 / absent→"absent" / unknown→"unavailable"——向导模式步既有显示词）。
func (e *Engine) ProbeDockerAndWriteback(ctx context.Context, ch sshx.Channel, hostID int64) string {
	hi := &hostinfo.Service{DB: e.db}
	out, err := hi.DetectViaChannel(ctx, ch, hostID, model.DetectSourceSSH, repo.AuditActor{Name: "deploy-engine"})
	if err != nil {
		// 通道层失败：docker_state 保持原值（hostinfo 已审计 failed）；预检不拦单，legacy 视图如实不可判
		log.Printf("[deploy] 主机 %d docker 探测失败（不拦单）: %v", hostID, err)
		return "unavailable"
	}
	switch out.DockerState {
	case model.DockerStateInstalled:
		return out.DockerVersion
	case model.DockerStateAbsent:
		return "absent"
	default:
		return "unavailable"
	}
}
