// Package seed —— 组件种子脚本产物加载（components.yaml → DB；SPEC 3.2/3.4）。
// 纪律：种子只从 components.yaml 加载（由 cmd/seedgen 扫描源仓库生成，禁止手敲组件清单）；
// 幂等（按 key upsert）；启动时校验种子校验和（seed_meta），不一致拒绝启动并报错显形。
package seed

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

type componentsDoc struct {
	SchemaVersion  int             `yaml:"schema_version"`
	Components     []yamlComponent `yaml:"components"`
	Reconciliation struct {
		Match bool `yaml:"match"`
	} `yaml:"reconciliation"`
}

type yamlComponent struct {
	Key             string `yaml:"key"`
	Name            string `yaml:"name"`
	DisplayName     string `yaml:"display_name"`
	Role            string `yaml:"role"`
	Origin          string `yaml:"origin"`
	Tier            string `yaml:"tier"`
	Optional        bool   `yaml:"optional"`
	Category        string `yaml:"category"`
	DataModeApplies bool   `yaml:"data_mode_applies"`
	Image           *struct {
		Ref        string `yaml:"ref"`
		SourceTag  string `yaml:"source_tag"`
		DigestPend bool   `yaml:"digest_pending"`
	} `yaml:"image"`
	Ports     []yamlPort `yaml:"ports"`
	PortsNote string     `yaml:"ports_note"`
	DependsOn []string   `yaml:"depends_on"`
	// json 标签与 model 侧类型对齐（DESIGN §3.4 snake_case 契约）：入库 JSON 列即契约键名，
	// API 出参按结构化解码，禁 PascalCase 键名与字符串二次编码。
	HealthProbe struct {
		Type     string `yaml:"type" json:"type"`
		Endpoint string `yaml:"endpoint" json:"endpoint,omitempty"`
		Verified bool   `yaml:"verified" json:"verified"`
		Note     string `yaml:"note" json:"note,omitempty"`
	} `yaml:"health_probe"`
	ConfigFiles []struct {
		Name   string `yaml:"name" json:"name"`
		Format string `yaml:"format" json:"format"`
	} `yaml:"config_files"`
	EffectMode string `yaml:"effect_mode"`
	EffectNote string `yaml:"effect_note"`
	// 版本锁定（version-locks.yaml 台账经 seedgen 合并）：每条=有据锁定版本（版本号+官方来源+sha256
	// 三元组对齐 prep 台账）；无据组件此处为空集（digest_pending 口径如实显形，不许编造）。
	Versions     []yamlVersion `yaml:"versions"`
	ScanEvidence struct {
		ConfigDir     string   `yaml:"config_dir" json:"config_dir"`
		Files         []string `yaml:"files" json:"files"`
		PrimaryRefs   []string `yaml:"primary_compose_refs" json:"primary_compose_refs"`
		CompanionRefs []string `yaml:"companion_compose_refs" json:"companion_compose_refs"`
	} `yaml:"scan_evidence"`
}

type yamlVersion struct {
	Version     string `yaml:"version"`
	ImageDigest string `yaml:"image_digest"`
	// ImageDigestOCI 镜像 manifest 摘要锁定（混合部署线 2026-11-01；bare 64 位 hex；
	// 空=未锁定镜像——docker 通道拒绝该版本）。
	ImageDigestOCI string `yaml:"image_digest_oci,omitempty"`
	DigestPend     bool   `yaml:"digest_pending"`
	// VerifyStatus 三方验态（返工书 12；0015 列）：verified=tag 在案+资产名+官方资产 sha256
	// 实算一致三对证据在案；pending_verify=未验或验不过。词表护栏在 seedgen（verified|pending_verify），
	// 此处再归一（空/未知值一律按未验落库，不冒充已验）。
	VerifyStatus string `yaml:"verify_status"`
	Note         string `yaml:"note"`
}

// normalizeVerifyStatus 验态词表归一（非 verified 一律 pending_verify——未验不冒充已验）。
func normalizeVerifyStatus(s string) string {
	if s == "verified" {
		return "verified"
	}
	return "pending_verify"
}

type yamlPort struct {
	Port     int    `yaml:"port" json:"port"`
	Protocol string `yaml:"protocol" json:"protocol"`
	Exposure string `yaml:"exposure" json:"exposure"`
}

// configKindByComponent —— 生效矩阵首批条目的 config_kind（SPEC 8.5）。
var configKindByComponent = map[string]string{
	"victoria-metrics": "自身参数",
	"vmagent":          "抓取配置",
	"snmp-exporter":    "snmp.yml",
	"vmalert":          "告警规则",
	"alertmanager":     "路由配置",
	"grafana":          "provisioning/各自配置",
	"loki":             "各自配置",
	// （2026-11-29）：categraf SNMP 插件配置（input.snmp/snmp.toml，external 载体）
	// 立专属 kind——dispatch 生效矩阵派生按同键取行（meta.go EffectForConfigTarget）。
	"categraf": "插件配置",
}

// effectSignalByComponent —— 生效信号（未核实的为空并注记待核实）。
var effectSignalByComponent = map[string]string{
	"victoria-metrics": "进程重启后 GET /health 返回 OK（官方端点）",
	"snmp-exporter":    "进程起来 + 9116 /metrics 可读（TCP 双条件）",
	"vmagent":          "SIGHUP 后新 job 出现在 /targets（2026-11-26 真机实测）",
}

// NormalizeEffectMode 组件 effect_mode 入库归一：只许 restart/reload；其余值
// （种子 YAML 的 pending_verify 占位）按已核实覆盖值或平台缺省（重启）归一。
func NormalizeEffectMode(key, raw string) string {
	if raw == model.EffectReload || raw == model.EffectRestart {
		return raw
	}
	if ov, ok := effectOverrideByComponent[key]; ok && ov.Mode != "" {
		return ov.Mode
	}
	return model.EffectRestart
}

// effectOverrideByComponent —— DESIGN §6 定版条目对 components.yaml pending_verify 缺省的覆盖。
// vmalert：复审批注（2026-10-29）改判——validate 通过后 SIGHUP 热重载，verified=1。
// victoria-metrics：验收复审（2026-10-29）对齐——DESIGN §6 定版 effect_action=restart（重启生效），
// verified=0（未做热加载核实，不许冒充已核实；参数类变更默认重启、不许假定热加载）。
var effectOverrideByComponent = map[string]struct {
	Action, Mode, Signal string
	Verified             int
}{
	"victoria-metrics": {Action: "restart", Mode: "restart",
		Signal:   "进程重启后 GET /health 返回 OK（官方端点）",
		Verified: 0},
	"vmalert": {Action: "signal", Mode: "reload",
		Signal:   "规则先校验（validate）通过、再发 SIGHUP 热重载；生效证据=校验通过 + SIGHUP 发出且进程存活",
		Verified: 1},
	// vmagent：2026-11-26 第八轮复审活验回填——真机实测：改抓取配置后 45s 内
	// /targets 无新 job（无自动重载），SIGHUP 后新 job 出现 → signal/reload 核实成立。
	"vmagent": {Action: "signal", Mode: "reload",
		Signal:   "SIGHUP 热重载；生效证据=SIGHUP 发出后新 job 出现在 vmagent /targets 且进程存活（2026-11-26 真机实测回填）",
		Verified: 1},
	// categraf：（2026-11-29）定版——SNMP 插件配置（input.snmp/snmp.toml）在配置根
	// conf/ 下由 local 提供方于进程启动期加载（加载口径平台定版：wizard_config_templates
	// config.toml 模板 providers=["local"] 注记 + 2026-11-26 专线实拉 inspect 定版镜像内置
	// exec categraf -configs=/etc/categraf/conf），无热重载语义——重启生效（systemd unit
	// 或 docker 容器重启，dispatch 执行链按实例通道分派）。verified=1 依据：加载时点
	// （进程启动）与生效动作（重启）机械因果确定——重启后必然重读 conf 目录。
	"categraf": {Action: "restart", Mode: "restart",
		Signal:   "插件配置（conf/<input.*>/）启动期由 local 提供方加载——重启生效；生效证据=重启后进程/容器存活（is-active 或 State.Running 复核）且新插件配置在 conf 目录",
		Verified: 1},
	// telegraf：2026-12-04 全矩阵实测回填——telegraf.conf 于进程启动期加载、无热重载
	// 语义（平台部署形态不启用 --watch-config）→ 重启生效，机械因果确定（与 categraf
	// 同口径）；verified=1 依据=加载时点与生效动作的因果 + 真机 docker 实例配置
	// 下发活验（同日矩阵实测）。
	"telegraf": {Action: "restart", Mode: "restart",
		Signal:   "重启生效；生效证据=重启后进程/容器存活（is-active 或 State.Running 复核）且按新配置采集（prometheus_client 端点出新样本）",
		Verified: 1},
	// vmstorage：（2026-11-30）活验回填——旗标型配置（vmstorage.flags）docker 通道
	// 生效=按下发旗标重写 compose command 并重建容器。实测证据（Rocky 单机 vmstorage，
	// 2026-11-30）：手工实证与平台下发单 #480 生效步两路均使容器 Cmd 逐项变为下发旗标
	// （新增 -retentionPeriod=33d）、inspect 两读 Running 且 Cmd 一致——重启（重建）生效
	// 机械因果成立。注记：vminsert/vmselect 当时未各自实测未回填——已于 
	// （2026-12-03）各自实测回填，见下方两条。
	"vmstorage": {Action: "restart", Mode: "restart",
		Signal:   "旗标文件（vmstorage.flags）docker 通道按下发旗标重写 compose command 并重建容器——重启生效；生效证据=重建后 inspect 两读 Running 且 Config.Cmd 与下发旗标逐项一致（ 真机实测）",
		Verified: 1},
	// vminsert/vmselect：（2026-12-03）各自活验回填——与 vmstorage 同为旗标型。
	// 实测证据（Rocky 单机三件套 inst 19/20/21，2026-12-03）：手工实证——按草稿旗标
	// （基线＋-loggerTimezone=Asia/Shanghai）改 compose→up -d 重建，inspect 两读 Running
	// 且 Cmd 逐项含新旗标；改回基线再验还原。平台下发单复证随后于同日完成（见 
	// 报告）。注记自此消除：两件不再「未各自实测」。
	"vminsert": {Action: "restart", Mode: "restart",
		Signal:   "旗标文件（vminsert.flags）docker 通道按下发旗标重写 compose command 并重建容器——重启生效；生效证据=重建后 inspect 两读 Running 且 Config.Cmd 与下发旗标逐项一致（ 真机实测）",
		Verified: 1},
	"vmselect": {Action: "restart", Mode: "restart",
		Signal:   "旗标文件（vmselect.flags）docker 通道按下发旗标重写 compose command 并重建容器——重启生效；生效证据=重建后 inspect 两读 Running 且 Config.Cmd 与下发旗标逐项一致（ 真机实测）",
		Verified: 1},
}

func Load(db *repo.DB, yamlPath string) (seeded int, checksum string, err error) {
	raw, err := os.ReadFile(yamlPath)
	if err != nil {
		return 0, "", fmt.Errorf("读取 components.yaml: %w", err)
	}
	sum := sha256.Sum256(raw)
	checksum = hex.EncodeToString(sum[:])

	// 启动校验：种子校验和不一致且库中已有组件数据 → 拒绝启动（SPEC 3.4）
	stored, has, err := db.GetMeta("components_yaml_sha256")
	if err != nil {
		return 0, "", err
	}
	var existing int
	_ = db.QueryRow(`SELECT COUNT(*) FROM components`).Scan(&existing)
	if has && stored != checksum && existing > 0 {
		return 0, checksum, fmt.Errorf("种子校验和不一致（库 %s ≠ 文件 %s）：components.yaml 与已入库种子不符，拒绝启动；请核对种子生成流程（SPEC 3.4）", short(stored), short(checksum))
	}

	var doc componentsDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return 0, checksum, fmt.Errorf("解析 components.yaml: %w", err)
	}
	if len(doc.Components) == 0 {
		return 0, checksum, fmt.Errorf("components.yaml 无组件条目")
	}
	if !doc.Reconciliation.Match {
		return 0, checksum, fmt.Errorf("components.yaml 对账块 match=false，拒绝入库")
	}

	ts := time.Now().UTC().UnixMilli()
	seededCompIDs := []int64{}
	err = db.Write(func(tx *sql.Tx) error {
		for _, c := range doc.Components {
			optional := 0
			if c.Optional {
				optional = 1
			}
			digestPending := 1
			imageRef, imageTag := "", ""
			if c.Image != nil {
				imageRef, imageTag = c.Image.Ref, c.Image.SourceTag
			}
			probe, _ := json.Marshal(c.HealthProbe)
			ports, _ := json.Marshal(c.Ports)
			deps, _ := json.Marshal(c.DependsOn)
			cfs := make([]map[string]string, 0, len(c.ConfigFiles))
			for _, f := range c.ConfigFiles {
				cfs = append(cfs, map[string]string{"name": f.Name, "format": f.Format})
			}
			configFiles, _ := json.Marshal(cfs)
			ev, _ := json.Marshal(c.ScanEvidence)
			// 生效方式归一（2026-12-10 截图亲核 F3）：components.yaml 里未核实组件的
			// effect_mode 写作 pending_verify——那是核验态占位、不是生效方式，早期原样
			// 入库后串进向导预览「生效方式」列。归一口径与下方生效矩阵播种一致：已核实
			// 组件按 effectOverrideByComponent 定版值，其余按平台缺省生效行为（重启）；
			// 只许 restart/reload 落 effect_mode 列，核验态留在 verify_status/矩阵 verified。
			compEffectMode := NormalizeEffectMode(c.Key, c.EffectMode)
			if _, err := tx.Exec(`INSERT INTO components(key,name,display_name,role,origin,optional,tier,category,
			    description,image_ref,image_source_tag,digest_pending,data_mode_applies,health_probe,ports,
			    depends_on,config_files,effect_mode,scan_evidence,created_at)
			    VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			    ON CONFLICT(key) DO UPDATE SET
			      name=excluded.name, display_name=excluded.display_name, role=excluded.role,
			      origin=excluded.origin, optional=excluded.optional, tier=excluded.tier,
			      category=excluded.category, description=excluded.description,
			      image_ref=excluded.image_ref, image_source_tag=excluded.image_source_tag,
			      digest_pending=excluded.digest_pending, data_mode_applies=excluded.data_mode_applies,
			      health_probe=excluded.health_probe, ports=excluded.ports, depends_on=excluded.depends_on,
			      config_files=excluded.config_files, effect_mode=excluded.effect_mode,
			      scan_evidence=excluded.scan_evidence`,
				c.Key, c.Name, c.DisplayName, c.Role, c.Origin, optional, c.Tier, c.Category,
				c.Role, imageRef, imageTag, digestPending, b2i(c.DataModeApplies), string(probe), string(ports),
				string(deps), string(configFiles), compEffectMode, string(ev), ts); err != nil {
				return fmt.Errorf("种子组件 %s: %w", c.Key, err)
			}
			seeded++

			// 生效矩阵首批条目（数据落表不写死代码；未核实一律 verified=0 + pending_verify 按重启）
			kind := configKindByComponent[c.Key]
			if kind == "" {
				kind = "各自配置"
			}
			effectAction := "pending_verify"
			effectMode := "restart"
			if c.EffectMode == "restart" {
				effectAction = "restart"
			}
			signal := effectSignalByComponent[c.Key]
			verified := 0
			if c.EffectMode == "restart" {
				// snmp-exporter snmp.yml 重启生效为 SPEC 8.5 定版
				verified = 1
			}
			note := c.EffectNote
			if ov, ok := effectOverrideByComponent[c.Key]; ok {
				effectAction, effectMode, signal, verified = ov.Action, ov.Mode, ov.Signal, ov.Verified
			}
			if signal == "" && verified == 0 {
				note = "待核实，按重启处理、下发锁定（SPEC 8.5）" + orDefault(note, "")
			}
			var componentID int64
			if err := tx.QueryRow(`SELECT id FROM components WHERE key=?`, c.Key).Scan(&componentID); err != nil {
				return err
			}
			seededCompIDs = append(seededCompIDs, componentID)
			var existingEffect int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM effect_matrix WHERE component_id=? AND config_kind=?`,
				componentID, kind).Scan(&existingEffect); err != nil {
				return err
			}
			if existingEffect == 0 {
				if _, err := tx.Exec(`INSERT INTO effect_matrix(component_id,config_kind,effect_action,effect_mode,
				    effect_signal,verified,note,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
					componentID, kind, effectAction, effectMode, signal, verified, note, ts); err != nil {
					return fmt.Errorf("种子生效矩阵 %s: %w", c.Key, err)
				}
			} else {
				// 生效矩阵是种子自有参考数据（无运行时写入方），回填须能达存量库：
				// 随种子加载刷新既有行（与上方 components 的 ON CONFLICT 更新同口径；
				// 2026-11-26 第八轮复审活验实锤：只插不更则 SPEC 8.5 回填对已部署实例永不生效）。
				if _, err := tx.Exec(`UPDATE effect_matrix SET effect_action=?, effect_mode=?,
				    effect_signal=?, verified=?, note=?, updated_at=?
				    WHERE component_id=? AND config_kind=?`,
					effectAction, effectMode, signal, verified, note, ts, componentID, kind); err != nil {
					return fmt.Errorf("种子生效矩阵刷新 %s: %w", c.Key, err)
				}
			}

			// 附加矩阵行（2026-12-04）：vmagent 旗标型配置（remote-write.flags 等
			// 「各自配置」）——旗标是启动参数、无热加载路径，重启生效（机械因果）；
			// systemd 通道由 dispatch 旗标生效步重拼 unit 后重启、docker 通道走
			//  flags 重建。主行（抓取配置/SIGHUP）只管抓取面，两行分工不混。
			if c.Key == "vmagent" {
				const flagsKind = "各自配置"
				var nFlags int
				if err := tx.QueryRow(`SELECT COUNT(*) FROM effect_matrix WHERE component_id=? AND config_kind=?`,
					componentID, flagsKind).Scan(&nFlags); err != nil {
					return err
				}
				flagsSignal := "重启生效；生效证据=unit ExecStart/容器参数含新旗标且进程存活、远端文件哈希与下发内容一致（ 旗标终判同口径）"
				flagsNote := "旗标型配置（启动参数）无热加载路径——重启生效（2026-12-04 回填，Rocky systemd 活验）"
				if nFlags == 0 {
					if _, err := tx.Exec(`INSERT INTO effect_matrix(component_id,config_kind,effect_action,effect_mode,
					    effect_signal,verified,note,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
						componentID, flagsKind, "restart", "restart", flagsSignal, 1, flagsNote, ts); err != nil {
						return fmt.Errorf("种子生效矩阵 vmagent 旗标行: %w", err)
					}
				} else {
					if _, err := tx.Exec(`UPDATE effect_matrix SET effect_action=?, effect_mode=?,
					    effect_signal=?, verified=?, note=?, updated_at=?
					    WHERE component_id=? AND config_kind=?`,
						"restart", "restart", flagsSignal, 1, flagsNote, ts, componentID, flagsKind); err != nil {
						return fmt.Errorf("种子生效矩阵 vmagent 旗标行刷新: %w", err)
					}
				}
			}

			// 版本锁定入库（component_versions；按 component_id+version 幂等 upsert）。
			// ports/depends_on/config_templates/effect_mode 随组件注册口径随行（锁定版本=该组件当前
			// 注册形态的定版快照）；image_digest=实部署制品 sha256（对账值），digest_pending=0；
			// image_digest_oci=镜像 manifest 摘要锁定（0009 列，混合部署线；docker 通道按此引用）；
			// verify_status=三方验态（0015 列，返工书 12；种子只载有据结论，非 verified 归一未验）。
			for _, v := range c.Versions {
				if _, err := tx.Exec(`INSERT INTO component_versions(component_id,version,image_digest,image_digest_oci,digest_pending,
				    ports,depends_on,config_templates,effect_mode,verify_status,created_at)
				    VALUES(?,?,?,?,?,?,?,?,?,?,?)
				    ON CONFLICT(component_id,version) DO UPDATE SET
				      image_digest=excluded.image_digest, image_digest_oci=excluded.image_digest_oci,
				      digest_pending=excluded.digest_pending,
				      ports=excluded.ports, depends_on=excluded.depends_on,
				      config_templates=excluded.config_templates, effect_mode=excluded.effect_mode,
				      verify_status=excluded.verify_status`,
					// 修复一·种子归一：台账版本串一律 CanonicalVersion 归一入库（正例 v13.3.0→13.3.0），
					// 与 import/对照同口径；幂等 upsert 同在归一形上对账。
					componentID, repo.CanonicalVersion(v.Version), v.ImageDigest, v.ImageDigestOCI, b2i(v.DigestPend),
					string(ports), string(deps), string(configFiles), compEffectMode, normalizeVerifyStatus(v.VerifyStatus), ts); err != nil {
					return fmt.Errorf("种子版本锁定 %s %s: %w", c.Key, v.Version, err)
				}
			}
		}
		// 修复残留 (b)·重播存量行归一：旧库既有旧 v 前缀版本行在重播时归一 canonical 形——
		// 同组件内 CanonicalVersion 相同者去重（旧形行删除、默认位随迁 twin），无孪生者行内改写。
		// 真实升级路径机制位（老库 17 行＝13 旧 v 形＋4 canonical 形 → 收拢回种子形 69→56）。
		for _, cid := range seededCompIDs {
			if err := normalizeLegacyVersionRows(tx, cid); err != nil {
				return fmt.Errorf("重播存量版本行归一: %w", err)
			}
		}
		// 默认版对账（VS-4 每组件恰一；task-verstyle）：目标默认=最高 verified +
		// digest 已锁版，无已验版时回退最高版。无默认版的组件直接补；
		// 已有默认版的组件分两类——操作员在组件页改过的默认（审计
		// component_version_default_set 最新一条指向现默认行）是权威，一律不动；
		// 种子派生的旧默认在台账验态推进后（如 digestfill 把更高版验过）随重播
		// 对齐到目标默认，否则默认版会永远停在首次播种那一版。
		// 序=CompareVersions 数值分段序（f1.10.1 > 1.9.0，植入多版本必守此规；f段内等值取高 id）。
		// 对账范围=库内全部版本行（含历史导入行，与旧窗口函数口径一致）。
		rows, err := tx.Query(`SELECT id, component_id, version, is_default,
		    COALESCE(verify_status,'pending_verify'), digest_pending FROM component_versions`)
		if err != nil {
			return fmt.Errorf("种子默认版对账查询: %w", err)
		}
		byComp := map[int64][]int64{}
		curDefault := map[int64]int64{}
		vers := map[int64]string{}
		isVerified := map[int64]bool{}
		for rows.Next() {
			var id, comp int64
			var version, verifyStatus string
			var def, digestPending int
			if err := rows.Scan(&id, &comp, &version, &def, &verifyStatus, &digestPending); err != nil {
				rows.Close()
				return fmt.Errorf("种子默认版对账扫描: %w", err)
			}
			if def == 1 {
				curDefault[comp] = id
			}
			byComp[comp] = append(byComp[comp], id)
			vers[id] = version
			isVerified[id] = verifyStatus == "verified" && digestPending == 0
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("种子默认版对账游标: %w", err)
		}
		for comp, ids := range byComp {
			var best int64
			for _, id := range ids {
				if !isVerified[id] {
					continue
				}
				if best == 0 || repo.CompareVersions(vers[id], vers[best]) > 0 || (vers[id] == vers[best] && id > best) {
					best = id
				}
			}
			if best == 0 {
				best = ids[0]
				for _, id := range ids[1:] {
					if repo.CompareVersions(vers[id], vers[best]) > 0 || (vers[id] == vers[best] && id > best) {
						best = id
					}
				}
			}
			cur, has := curDefault[comp]
			if has && cur == best {
				continue
			}
			if has {
				// 操作员改过的默认不许重播覆写：审计链最新一条改默认指向现
				// 默认行才算钉住；查不到/指向别行＝种子派生旧默认，随台账对齐。
				var diff string
				qerr := tx.QueryRow(`SELECT COALESCE(diff_summary,'') FROM audit_log
					WHERE action='component_version_default_set' AND target_type='component' AND target_id=?
					ORDER BY id DESC LIMIT 1`, fmt.Sprintf("%d", comp)).Scan(&diff)
				if qerr == nil && diff != "" {
					var d struct {
						NewDefaultVersionID int64 `json:"new_default_version_id"`
					}
					if json.Unmarshal([]byte(diff), &d) == nil && d.NewDefaultVersionID == cur {
						continue
					}
				}
				if _, err := tx.Exec(`UPDATE component_versions SET is_default = 0 WHERE component_id=? AND is_default=1`, comp); err != nil {
					return fmt.Errorf("种子默认版对账清旧: %w", err)
				}
			}
			if _, err := tx.Exec(`UPDATE component_versions SET is_default = 1 WHERE id=?`, best); err != nil {
				return fmt.Errorf("种子默认版对账: %w", err)
			}
		}
		// 默认健康合成口径（四源阈值周期制；无 probe_precedence 位）
		if _, err := tx.Exec(`INSERT INTO health_policies(scope,scope_key,down_cycles,warn_cycles,freshness_sec,vm_unreachable_grey,updated_at)
		    VALUES('global',NULL,3,2,NULL,1,?)
		    ON CONFLICT(id) DO NOTHING`, ts); err != nil {
			return err
		}
		return repo.SetMeta(tx, "components_yaml_sha256", checksum)
	})
	if err != nil {
		return 0, checksum, err
	}
	return seeded, checksum, nil
}

func orDefault(v, d string) string {
	if v != "" {
		return "；" + v
	}
	return d
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}


// AcceptChecksum 显式接受新种子器校验和（修复残留 (a)）：读种子文件实算 sha256——
// 「不许造假摘要」的对账面在这里：期望值（可选）必须与文件实算逐位一致，不符即拒且不落库。
// 落库只经显式步骤（repo.AcceptSeedChecksum 与审计同写），不跳过启动守卫（Load 语义不变）。
func AcceptChecksum(db *repo.DB, yamlPath string, expected string, actor repo.AuditActor) (old, new string, err error) {
	raw, err := os.ReadFile(yamlPath)
	if err != nil {
		return "", "", fmt.Errorf("读取种子文件: %w", err)
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	if exp := strings.TrimSpace(expected); exp != "" && !strings.EqualFold(exp, digest) {
		return "", "", fmt.Errorf("种子校验和不符（文件实算 %s ≠ 所报 %s）：请核对提交值，不许造假摘要", short(digest), short(exp))
	}
	old, err = db.AcceptSeedChecksum(digest, actor)
	if err != nil {
		return "", "", fmt.Errorf("种子校验和落库: %w", err)
	}
	return old, digest, nil
}

// normalizeLegacyVersionRows 重播存量版本行归一（修复残留 (b)）：对单组件库内全部版本行——
// 凡 CanonicalVersion 与原串不同的存量行（旧 v 前缀形），同组件已存在 canonical 形行时删旧行
// （该旧行恰默认版时默认位随迁 twin；先删后迁，防部分唯一索引翻转）；无孪生者行内改写 canonical 形。
func normalizeLegacyVersionRows(tx *sql.Tx, compID int64) error {
	rows, err := tx.Query(`SELECT id, version, is_default FROM component_versions WHERE component_id=?`, compID)
	if err != nil {
		return err
	}
	type vrow struct {
		id        int64
		version   string
		isDefault int
	}
	var cands []vrow
	twinByExact := map[string]int64{} // canonical 形行（精确版本串 → id）
	for rows.Next() {
		var r vrow
		if err := rows.Scan(&r.id, &r.version, &r.isDefault); err != nil {
			rows.Close()
			return err
		}
		if c := repo.CanonicalVersion(r.version); r.version != c {
			cands = append(cands, r)
		} else {
			twinByExact[r.version] = r.id
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range cands {
		canon := repo.CanonicalVersion(c.version)
		if tid, ok := twinByExact[canon]; ok {
			// 同组件已有 canonical 孪生 → 删除旧形行；旧行恰为默认版时默认位随迁 twin。
			if _, err := tx.Exec(`DELETE FROM component_versions WHERE id=?`, c.id); err != nil {
				return fmt.Errorf("删除旧形版本行: %w", err)
			}
			if c.isDefault == 1 {
				if _, err := tx.Exec(`UPDATE component_versions SET is_default=1 WHERE id=?`, tid); err != nil {
					return fmt.Errorf("默认位随迁 canonical 孪生: %w", err)
				}
			}
			continue
		}
		// 无孪生 → 行内改写 canonical 形（默认位原地保留；后续同类旧形行可对账去重）。
		if _, err := tx.Exec(`UPDATE component_versions SET version=? WHERE id=?`, canon, c.id); err != nil {
			return fmt.Errorf("旧形版本行归一改写: %w", err)
		}
		twinByExact[canon] = c.id
	}
	return nil
}
