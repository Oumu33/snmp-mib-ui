// Package digestfill —— 版本摘要回填工具核心（14 件批次·件9）：按台账逐条到官方源下载制品，
// 实算 sha256，与官方校验物原值、台账 image_digest 三方对账；三对证据（tag 在案 / 资产名在案 /
// 官方校验物原值 = 下载实算）全部一致才把该条翻 verified 并写证据，任何一步不一致或下载失败
// 一律保持原验态（pending_verify / digest_pending 不动），只在 note 写清原因。
//
// 口径承接：seedgen versionInfo.VerifyStatus 注释（返工书 12：verified=版本号与 upstream release
// tag 存在性、资产文件名、落库 sha256 与官方资产实算值三对证据一致；禁整表批量置 verified）。
// 本包只逐条核验逐条改写，没有「整表翻转」入口。
package digestfill

import (
	"regexp"
	"strings"
)

// ArtifactSpec 单组件官方制品定位口径（linux/amd64）。
//
// 出处：version-locks.yaml 已验行与逐行 note 里登记的资产名/校验物名/包内路径（如
// victoria-metrics-linux-amd64-v1.155.0_checksums.txt、vmutils-linux-amd64-*.tar.gz 内 vmagent-prod、
// snmp_exporter-0.31.0.linux-amd64.tar.gz、promtail-linux-amd64.zip + SHA256SUMS、
// dl.grafana.com tar.gz + .sha256、dl.influxdata.com tar 内 usr/bin/telegraf）。口径写错的后果
// 只会是「资产缺失 / 校验物缺失 → 保持 pending」，不会误翻 verified。
type ArtifactSpec struct {
	// Repo 官方 GitHub 仓库；空=取 upstream.RepoFor（官方来源统一映射）。
	Repo string
	// AssetPatterns release 资产名正则模板（{ver}=去 v 版本号、{tag}=实际 tag，代入时转义）；
	// 按序匹配，首个有命中的模板须恰好命中 1 个资产（多命中=不唯一，保持 pending）。
	AssetPatterns []string
	// ExternalURL GitHub release 内无匹配资产时的官方下载 URL 模板（{base}/{ver}/{tag}）。
	ExternalURL string
	// ExternalBase ExternalURL 的 {base} 取值键（DefaultExternalBases，可命令行覆盖）。
	ExternalBase string
	// ChecksumAssets release 内官方校验物文件名模板（{asset}/{asset_stem}/{ver}/{tag}）。
	ChecksumAssets []string
	// Sidecar 是否尝试「资产名.sha256」旁挂校验物。
	Sidecar bool
	// InnerPattern 包内二进制路径正则（空=资产本身即制品，image_digest 取资产 sha256）。
	InnerPattern string
	// Unsupported 非空=本工具不支持该组件（原因如实入报告，台账不动）。
	Unsupported string
}

// 外部官方下载基址键。
const (
	BaseGrafanaDL = "grafana_dl"
	BaseInfluxDL  = "influx_dl"
)

// DefaultExternalBases 外部官方下载基址（grafana/telegraf 的官方门户；命令行可覆盖）。
var DefaultExternalBases = map[string]string{
	BaseGrafanaDL: "https://dl.grafana.com",
	BaseInfluxDL:  "https://dl.influxdata.com",
}

// vmChecksums VictoriaMetrics 官方 release 校验物命名（台账 note：<资产名去 .tar.gz>_checksums.txt）。
var vmChecksums = []string{"{asset_stem}_checksums.txt"}

// vmutilsSpec vmutils 包内工具（vmagent/vmalert/vmauth/vmbackup/vmrestore/vmctl，包内 <名>-prod）。
func vmutilsSpec(bin string) ArtifactSpec {
	return ArtifactSpec{
		AssetPatterns:  []string{`^vmutils-linux-amd64-{tag}\.tar\.gz$`},
		ChecksumAssets: vmChecksums,
		InnerPattern:   `(^|/)` + regexp.QuoteMeta(bin+"-prod") + `$`,
	}
}

// vmClusterSpec 集群包内三件套（vminsert/vmselect/vmstorage，包内 <名>-prod）。
func vmClusterSpec(bin string) ArtifactSpec {
	return ArtifactSpec{
		AssetPatterns:  []string{`^victoria-metrics-linux-amd64-{tag}-cluster\.tar\.gz$`},
		ChecksumAssets: vmChecksums,
		InnerPattern:   `(^|/)` + regexp.QuoteMeta(bin+"-prod") + `$`,
	}
}

// promSpec Prometheus 家族官方 tarball（<名>-<ver>.linux-amd64.tar.gz + sha256sums.txt）。
func promSpec(bin string) ArtifactSpec {
	return ArtifactSpec{
		AssetPatterns:  []string{`^` + regexp.QuoteMeta(bin) + `-{ver}\.linux-amd64\.tar\.gz$`},
		ChecksumAssets: []string{"sha256sums.txt"},
		InnerPattern:   `(^|/)` + regexp.QuoteMeta(bin) + `$`,
	}
}

// grafanaZipSpec grafana/loki 系 zip 资产（<名>-linux-amd64.zip + SHA256SUMS，包内同名二进制）。
func grafanaZipSpec(repo, bin string) ArtifactSpec {
	return ArtifactSpec{
		Repo:           repo,
		AssetPatterns:  []string{`^` + regexp.QuoteMeta(bin) + `-linux-amd64\.zip$`},
		ChecksumAssets: []string{"SHA256SUMS"},
		InnerPattern:   `(^|/)` + regexp.QuoteMeta(bin) + `-linux-amd64$`,
	}
}

// telegrafSpec InfluxData 官方门户 tar（GitHub release 只核 tag 在案；包内 usr/bin/telegraf）。
// 台账 note：官方未发布 tarball 校验物——旁挂 .sha256 取不到即如实保持 pending（不以单方实算冒充三对）。
func telegrafSpec() ArtifactSpec {
	return ArtifactSpec{
		Repo:         "influxdata/telegraf",
		ExternalURL:  "{base}/telegraf/releases/telegraf-{ver}_linux_amd64.tar.gz",
		ExternalBase: BaseInfluxDL,
		Sidecar:      true,
		InnerPattern: `(^|/)usr/bin/telegraf$`,
	}
}

// BuiltinSpecs 内置组件制品口径表（每次返回新副本，调用方改动不污染全局）。
func BuiltinSpecs() map[string]ArtifactSpec {
	return map[string]ArtifactSpec{
		"victoria-metrics": {
			AssetPatterns:  []string{`^victoria-metrics-linux-amd64-{tag}\.tar\.gz$`},
			ChecksumAssets: vmChecksums,
			InnerPattern:   `(^|/)victoria-metrics-prod$`,
		},
		"vmagent":   vmutilsSpec("vmagent"),
		"vmalert":   vmutilsSpec("vmalert"),
		"vmauth":    vmutilsSpec("vmauth"),
		"vmbackup":  vmutilsSpec("vmbackup"),
		"vmrestore": vmutilsSpec("vmrestore"),
		"vmctl":     vmutilsSpec("vmctl"),
		"vminsert":  vmClusterSpec("vminsert"),
		"vmselect":  vmClusterSpec("vmselect"),
		"vmstorage": vmClusterSpec("vmstorage"),
		"victoria-logs": {
			AssetPatterns:  []string{`^victoria-logs-linux-amd64-{tag}\.tar\.gz$`},
			ChecksumAssets: vmChecksums,
			InnerPattern:   `(^|/)victoria-logs-prod$`,
		},
		"alertmanager":      promSpec("alertmanager"),
		"blackbox-exporter": promSpec("blackbox_exporter"),
		"node-exporter":     promSpec("node_exporter"),
		"snmp-exporter":     promSpec("snmp_exporter"),
		"ipmi-exporter":     promSpec("ipmi_exporter"),
		"alloy":             grafanaZipSpec("", "alloy"),
		"loki":              grafanaZipSpec("", "loki"),
		// promtail 随官方 Loki release 发布（台账 note：releases/download/v3.6.10/SHA256SUMS，
		// 原件 loki-SHA256SUMS-v3.6.10.txt）——仓库取 grafana/loki，不走 upstream 映射。
		"promtail": grafanaZipSpec("grafana/loki", "promtail"),
		"pyroscope": {
			AssetPatterns:  []string{`^pyroscope_{ver}_linux_amd64\.tar\.gz$`},
			ChecksumAssets: []string{"checksums.txt"},
			InnerPattern:   `(^|/)pyroscope$`,
		},
		// grafana：优先 GitHub release 资产（新旧两种命名），无则官方门户 dl.grafana.com + .sha256 旁挂。
		"grafana": {
			AssetPatterns: []string{
				`^grafana_{ver}_[0-9]+_linux_amd64\.tar\.gz$`,
				`^grafana-{ver}\.linux-amd64\.tar\.gz$`,
			},
			ExternalURL:  "{base}/oss/release/grafana-{ver}.linux-amd64.tar.gz",
			ExternalBase: BaseGrafanaDL,
			Sidecar:      true,
			InnerPattern: `(^|/)bin/grafana$`,
		},
		// categraf（flashcatcloud/categraf）：release 资产 categraf-<tag>-linux-amd64.tar.gz
		// ＋同 release checksums.txt（2026-11-26 对 v0.5.24 资产清单实查在案）；包内二进制
		// 路径以实拉 tar 清单为准（顶层 categraf 文件）。
		"categraf": {
			AssetPatterns:  []string{`^categraf-{tag}-linux-amd64\.tar\.gz$`},
			ChecksumAssets: []string{"checksums.txt"},
			InnerPattern:   `(^|/)categraf$`,
		},
		"telegraf": telegrafSpec(),
		// telegraf-gnmi 与 telegraf 同上游同制品（台账 note「同哈希」）；upstream 映射未登记该键，此处显式取同仓。
		"telegraf-gnmi": telegrafSpec(),
		// redfish-exporter：release 资产即二进制 redfish_exporter（上游无 checksums 文件，官方校验值只能取
		// GitHub 资产 digest；取不到即保持 pending）。
		"redfish-exporter": {
			AssetPatterns: []string{`^redfish_exporter$`},
		},
		"syslog-ng": {
			Unsupported: "制品为发行版 RPM（Fedora Koji / EPEL 构建，包内 /usr/sbin/syslog-ng），非上游 GitHub release 资产——本工具不支持，保持原验态",
		},
		"topology": {
			Unsupported: "源仓库自研 source_build 制品，无上游 release——本工具不适用",
		},
	}
}

// expandRegex 正则模板代入（值一律 QuoteMeta，防版本串里的「.」被当通配）。
func expandRegex(tpl, ver, tag string) string {
	r := strings.NewReplacer("{ver}", regexp.QuoteMeta(ver), "{tag}", regexp.QuoteMeta(tag))
	return r.Replace(tpl)
}

// expandName 文件名/URL 模板代入。
func expandName(tpl, ver, tag, asset, base string) string {
	r := strings.NewReplacer("{ver}", ver, "{tag}", tag, "{asset_stem}", assetStem(asset), "{asset}", asset, "{base}", base)
	return r.Replace(tpl)
}

// assetStem 资产名去包后缀（.tar.gz/.tgz/.zip）。
func assetStem(asset string) string {
	for _, suf := range []string{".tar.gz", ".tgz", ".zip"} {
		if strings.HasSuffix(asset, suf) {
			return strings.TrimSuffix(asset, suf)
		}
	}
	return asset
}

// tagCandidates tag 双探：原样优先，再试加/去 v 前缀（均属官方命名空间）。
func tagCandidates(version string) []string {
	v := strings.TrimSpace(version)
	if v == "" {
		return nil
	}
	out := []string{v}
	if len(v) >= 2 && v[0] == 'v' && v[1] >= '0' && v[1] <= '9' {
		out = append(out, v[1:])
	} else if v[0] >= '0' && v[0] <= '9' {
		out = append(out, "v"+v)
	}
	return out
}

// bareVersion 去单个前导 v（后随数字才去；与 repo.CanonicalVersion 同口径，避免引入 repo 包）。
func bareVersion(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == 'v' && v[1] >= '0' && v[1] <= '9' {
		return v[1:]
	}
	return v
}
