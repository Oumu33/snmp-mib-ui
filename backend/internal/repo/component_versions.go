// component_versions.go —— 组件默认版与版本入库（VS-2/VS-4/VS-3；task-verstyle 版本选择对齐线）。
// 唯一口径：可选项读侧=ListVersions（CompareVersions 版本号序倒序，H16 钉版：
// 禁 SQL 文本字典序——1.9.0 会压过 1.10.0）；默认版恰一由 0012 部分唯一索引钉死，
// 改默认=同事务清旧设新+审计；入库=版本号+官方来源+sha256 三元组落库（沿用版本线口径），
// 不自动抢默认（组件此前无默认版的首版除外——「恰一」要求下无默认可让位）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// GetComponentByID 按 ID 取组件（versions 接口 :key 参数双兼容：数字 id 或组件 key）。
func (d *DB) GetComponentByID(id int64) (*model.Component, error) {
	var c model.Component
	var probe, ports, deps, cfs, ev string
	err := d.QueryRow(`SELECT id,key,name,COALESCE(display_name,''),COALESCE(role,''),origin,optional,tier,category,
	      COALESCE(description,''),COALESCE(image_ref,''),COALESCE(image_source_tag,''),digest_pending,
	      data_mode_applies,COALESCE(health_probe,'{}'),COALESCE(ports,'[]'),COALESCE(depends_on,'[]'),
	      COALESCE(config_files,'[]'),effect_mode,COALESCE(scan_evidence,'{}'),created_at
	      FROM components WHERE id=?`, id).
		Scan(&c.ID, &c.Key, &c.Name, &c.DisplayName, &c.Role, &c.Origin, &c.Optional,
			&c.Tier, &c.Category, &c.Description, &c.ImageRef, &c.ImageSourceTag, &c.DigestPending,
			&c.DataModeApplies, &probe, &ports, &deps, &cfs, &c.EffectMode,
			&ev, &c.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := decodeComponentJSON(&c, probe, ports, deps, cfs, ev); err != nil {
		return nil, err
	}
	return &c, nil
}

// DefaultVersion 组件默认版（恰一；无默认版返回 nil——空集组件如实）。
func (d *DB) DefaultVersion(componentID int64) (*model.ComponentVersion, error) {
	var v model.ComponentVersion
	var ports, deps, tpl string
	err := d.QueryRow(`SELECT id,component_id,version,COALESCE(image_digest,''),COALESCE(image_digest_oci,''),digest_pending,
	      COALESCE(ports,'[]'),COALESCE(depends_on,'[]'),COALESCE(config_templates,'[]'),effect_mode,
	      COALESCE(min_agent_version,''),is_default,COALESCE(verify_status,'pending_verify'),created_at
	      FROM component_versions WHERE component_id=? AND is_default=1`, componentID).
		Scan(&v.ID, &v.ComponentID, &v.Version, &v.ImageDigest, &v.ImageDigestOCI, &v.DigestPending,
			&ports, &deps, &tpl, &v.EffectMode, &v.MinAgentVersion, &v.IsDefault, &v.VerifyStatus, &v.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := decodeVersionJSON(&v, ports, deps, tpl); err != nil {
		return nil, err
	}
	return &v, nil
}

// ImportVersionInput 版本入库入参（三元组：版本号+sha256 必填；官方来源=官方仓库映射推导落账）。
type ImportVersionInput struct {
	Version     string
	ImageDigest string // 制品 sha256（64 位 hex；官方 checksums 原值——调用方携证据）
	Note        string // 证据留痕（出处/校验方式；入审计）
}

// ImportVersionWithAudit 版本入库（VS-3 对照区「入库」动作的后端落库口径）：
// ports/depends_on/config_templates/effect_mode 随组件当前注册形态随行（与种子锁定同口径——
// 锁定版本=该组件当前注册形态的定版快照）；digest_pending=0（携 sha256 即锁定）；
// image_digest_oci 空=未锁镜像摘要（docker 通道不许部署该版本，如实显形）。
// 默认版：组件当前无任何默认版（含零锁版组件首版）才置 1——「恰一」语义下无默认可让位；
// 其余情形一律 0（新锁版不自动抢默认，VS-4）。
func (d *DB) ImportVersionWithAudit(componentID int64, in ImportVersionInput, actor AuditActor) (int64, error) {
	comp, err := d.GetComponentByID(componentID)
	if err != nil {
		return 0, err
	}
	if comp == nil {
		return 0, fmt.Errorf("组件 %d 不存在", componentID)
	}
	ports, err := json.Marshal(comp.Ports)
	if err != nil {
		return 0, err
	}
	deps, err := json.Marshal(comp.DependsOn)
	if err != nil {
		return 0, err
	}
	cfgFiles, err := json.Marshal(comp.ConfigFiles)
	if err != nil {
		return 0, err
	}
	var vid int64
	err = d.Write(func(tx *sql.Tx) error {
		var existing int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM component_versions WHERE component_id=? AND version=?`,
			componentID, in.Version).Scan(&existing); err != nil {
			return err
		}
		if existing > 0 {
			return fmt.Errorf("版本已存在（component_id=%d version=%s）", componentID, in.Version)
		}
		var hasDefault int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM component_versions WHERE component_id=? AND is_default=1`,
			componentID).Scan(&hasDefault); err != nil {
			return err
		}
		isDefault := 0
		if hasDefault == 0 {
			isDefault = 1
		}
		res, err := tx.Exec(`INSERT INTO component_versions(component_id,version,image_digest,image_digest_oci,digest_pending,
		    ports,depends_on,config_templates,effect_mode,is_default,created_at)
		    VALUES(?,?,?,?,0,?,?,?,?,?,?)`,
			componentID, in.Version, in.ImageDigest, "", ports, string(deps), string(cfgFiles),
			comp.EffectMode, isDefault, now())
		if err != nil {
			return err
		}
		if vid, err = res.LastInsertId(); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"component_key": comp.Key, "version": in.Version, "source": "upstream_comparison_import",
			"sha256": in.ImageDigest, "evidence_note": in.Note, "is_default": isDefault,
		})
		return appendAuditTx(tx, AuditEntry{ActorID: actor.ID, ActorName: actor.Name,
			Action: "component_version_import", TargetType: "component_version",
			TargetID: fmt.Sprintf("%d", vid), DiffSummary: detail,
			Detail: detail})
	})
	if err != nil {
		return 0, err
	}
	return vid, nil
}

// AddPendingVersionWithAudit 上游自动同步新增版本：digest_pending=true / pending_verify，
// 只增不改——已存在行（含 verified）绝不被覆盖；新行不抢默认，只有组件当前无默认版时才补默认。
func (d *DB) AddPendingVersionWithAudit(componentID int64, version string, actor AuditActor) (bool, error) {
	version = CanonicalVersion(version)
	if version == "" {
		return false, fmt.Errorf("版本号必填")
	}
	added := false
	err := d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO component_versions(component_id,version,image_digest,image_digest_oci,digest_pending,
		    ports,depends_on,config_templates,effect_mode,is_default,verify_status,created_at)
		  SELECT id, ?, '', '', 1, COALESCE(ports,'[]'), COALESCE(depends_on,'[]'), COALESCE(config_files,'[]'),
		    effect_mode,
		    CASE WHEN EXISTS(SELECT 1 FROM component_versions cv WHERE cv.component_id=components.id AND cv.is_default=1)
		      THEN 0 ELSE 1 END,
		    'pending_verify', ?
		  FROM components WHERE id=?
		  ON CONFLICT(component_id,version) DO NOTHING`, version, now(), componentID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		added = true
		detail, _ := json.Marshal(map[string]any{
			"component_id": componentID, "version": version, "source": "github_release_auto_sync",
			"digest_pending": true, "verify_status": "pending_verify",
		})
		return appendAuditTx(tx, AuditEntry{ActorID: actor.ID, ActorName: actor.Name,
			Action: "component_version_auto_sync", TargetType: "component_version",
			TargetID: version, DiffSummary: detail, Detail: detail})
	})
	return added, err
}

// SetVersionOCIDigestWithAudit 补登镜像 manifest 摘要：只填空位——
// 已锁定行绝不覆盖（返回 locked=false 且不写审计外的任何变更）；摘要须为
// 64 位 hex（仓库 Docker-Content-Digest 去前缀形），格式不对直接拒。
func (d *DB) SetVersionOCIDigestWithAudit(versionID int64, digest, resolvedTag string, actor AuditActor) (bool, error) {
	if len(digest) != 64 {
		return false, fmt.Errorf("摘要长度异常（期望 64 位 hex）: %d", len(digest))
	}
	locked := false
	err := d.Write(func(tx *sql.Tx) error {
		var version string
		var compID int64
		var existing string
		err := tx.QueryRow(`SELECT version, component_id, COALESCE(image_digest_oci,'') FROM component_versions WHERE id=?`, versionID).
			Scan(&version, &compID, &existing)
		if err == sql.ErrNoRows {
			return fmt.Errorf("版本不存在（version_id=%d）", versionID)
		}
		if err != nil {
			return err
		}
		if existing != "" {
			return nil // 已锁定：幂等不覆盖
		}
		if _, err := tx.Exec(`UPDATE component_versions SET image_digest_oci=? WHERE id=? AND COALESCE(image_digest_oci,'')=''`,
			digest, versionID); err != nil {
			return err
		}
		locked = true
		detail, _ := json.Marshal(map[string]any{
			"version_id": versionID, "version": version, "component_id": compID,
			"image_digest_oci": digest, "resolved_tag": resolvedTag, "source": "registry_manifest_fetch",
		})
		return appendAuditTx(tx, AuditEntry{ActorID: actor.ID, ActorName: actor.Name,
			Action: "component_version_digest_lock", TargetType: "component_version",
			TargetID: fmt.Sprintf("%d", versionID), DiffSummary: detail, Detail: detail})
	})
	return locked, err
}

// SetDefaultVersionWithAudit 改默认版（VS-4：组件管理页入口；同事务清旧设新——
// 0012 部分唯一索引兜底「恰一」，双行翻转任一半失败整单回滚）。
func (d *DB) SetDefaultVersionWithAudit(componentID, versionID int64, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		var v model.ComponentVersion
		var ports, deps, tpl string
		err := tx.QueryRow(`SELECT id,component_id,version,COALESCE(image_digest,''),COALESCE(image_digest_oci,''),digest_pending,
		      COALESCE(ports,'[]'),COALESCE(depends_on,'[]'),COALESCE(config_templates,'[]'),effect_mode,
		      COALESCE(min_agent_version,''),is_default,COALESCE(verify_status,'pending_verify'),created_at
		      FROM component_versions WHERE id=? AND component_id=?`, versionID, componentID).
			Scan(&v.ID, &v.ComponentID, &v.Version, &v.ImageDigest, &v.ImageDigestOCI, &v.DigestPending,
				&ports, &deps, &tpl, &v.EffectMode, &v.MinAgentVersion, &v.IsDefault, &v.VerifyStatus, &v.CreatedAt)
		if err == sql.ErrNoRows {
			return fmt.Errorf("版本不存在或不归属该组件（component_id=%d version_id=%d）", componentID, versionID)
		}
		if err != nil {
			return err
		}
		if v.IsDefault == 1 {
			return nil // 幂等：已是默认版
		}
		var oldID any
		if err := tx.QueryRow(`SELECT id FROM component_versions WHERE component_id=? AND is_default=1`,
			componentID).Scan(&oldID); err != nil && err != sql.ErrNoRows {
			return err
		}
		if _, err := tx.Exec(`UPDATE component_versions SET is_default=0 WHERE component_id=? AND is_default=1`, componentID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE component_versions SET is_default=1 WHERE id=?`, versionID); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"component_id": componentID, "old_default_version_id": oldID, "new_default_version_id": versionID,
			"new_default_version": v.Version,
		})
		return appendAuditTx(tx, AuditEntry{ActorID: actor.ID, ActorName: actor.Name,
			Action: "component_version_default_set", TargetType: "component",
			TargetID: fmt.Sprintf("%d", componentID), DiffSummary: detail,
			Detail: detail})
	})
}

// CountVersionsByKeys 批量版本计数（组件列表页 default 呈现用，N+1 防杜）。
func (d *DB) HasAnyVersion(componentID int64) (bool, error) {
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM component_versions WHERE component_id=?`, componentID).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// HasVersionWithDigest 组件是否已有带摘要的版本行（正规登记事实：任一通道
// 的制品摘要在册——image_digest 或 image_digest_oci 非空）。
func (d *DB) HasVersionWithDigest(componentID int64) (bool, error) {
	var n int
	if err := d.QueryRow(`SELECT COUNT(*) FROM component_versions WHERE component_id=?
		AND (COALESCE(image_digest,'')<>'' OR COALESCE(image_digest_oci,'')<>'')`, componentID).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// CanonicalVersion 版本串归一口径（修复二·归一）：trim 空白 + 剥离单个前导 v（后随数字才剥；
// 其余一概不动）。例：v13.3.0→13.3.0，13.3.0→13.3.0，0.11.0→0.11.0，source-20261031→source-20261031。
func CanonicalVersion(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == 'v' && v[1] >= '0' && v[1] <= '9' {
		return v[1:]
	}
	return v
}

// NormalizeVersionKey 版本串规整（入库口径）：CanonicalVersion 归一 + 禁空校验。
func NormalizeVersionKey(v string) (string, error) {
	v = CanonicalVersion(v)
	if v == "" {
		return "", fmt.Errorf("版本号必填")
	}
	return v, nil
}

// CompareVersions 版本串可排序比较（归一口径；默认版对账/多版本定序用）：CanonicalVersion
// 归一后按 '.' 分段逐段比较——纯数字段在剥前导零后按数值比较，非数字段按字典序；段数不同时
// 段少者小；全等返回 0。例：1.10.1 > 1.9.0（数值序而非字符串序）、13.4.0 > 13.3.0、
// 4.8.2-1.el10_1 按首三段数值比较。
func CompareVersions(a, b string) int {
	a, b = CanonicalVersion(a), CanonicalVersion(b)
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		if c := compareVersionSegment(as[i], bs[i]); c != 0 {
			return c
		}
	}
	if len(as) != len(bs) {
		if len(as) < len(bs) {
			return -1
		}
		return 1
	}
	return 0 // 同段数且逐段等值（含前导零填充差 1.2 vs 1.02）→ 归一等值
}

// compareVersionSegment 单段比较：双纯数字→剥前导零的数值序，否则字典序。
func compareVersionSegment(x, y string) int {
	if isAllDigits(x) && isAllDigits(y) {
		x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
		if len(x) != len(y) {
			if len(x) < len(y) {
				return -1
			}
			return 1
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
		return 0
	}
	if x != y {
		if x < y {
			return -1
		}
		return 1
	}
	return 0
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// PickDockerRecommended Docker 部署推荐版（H17）：已锁定 OCI 镜像摘要
// （image_digest_oci 非空且 digest_pending=0）的版本里按 CompareVersions
// 最新的一版（同版本序以 ID 大者胜）；无锁定版返回 nil——如实无推荐，
// 前端据此提示 systemd 通道，禁编造。docker 闸本身不变（无锁定不许建单）。
func PickDockerRecommended(versions []model.ComponentVersion) *model.ComponentVersion {
	var best *model.ComponentVersion
	for i := range versions {
		v := &versions[i]
		if v.ImageDigestOCI == "" || v.DigestPending != 0 {
			continue
		}
		if best == nil {
			best = v
			continue
		}
		if c := CompareVersions(v.Version, best.Version); c > 0 || (c == 0 && v.ID > best.ID) {
			best = v
		}
	}
	return best
}
