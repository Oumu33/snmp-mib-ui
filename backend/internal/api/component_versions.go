// component_versions.go —— 组件版本选择统一接口（VS-2/VS-3/VS-4；task-verstyle 版本选择对齐线）。
// 唯一口径：可选项=GET /api/components/:key/versions（三处前端只调这一个取可选集）；
// 官方对照=GET .../versions/upstream（独立接口，不混进可选项——老平台「拉到即选」在新平台
// 收编为「对照+候选」，未锁新版入库完成前不进可选项、不许被选，D1 锁版闸不放开）；
// 改默认=PUT .../versions/default（恰一回写+审计）；入库=POST .../versions/import
// （版本号+官方来源+sha256 三元组落库，沿用版本线口径）。
package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/upstream"
	"mibui-fusion/backend/internal/service/versionwatch"
)

// upstreamService 官方对照服务（nil 缺省装配——main 显式注入，测试可缺省直建）。
func (s *Server) upstreamService() *upstream.Service {
	if s.Upstream == nil {
		s.Upstream = upstream.New("")
	}
	return s.Upstream
}

// resolveComponentRef :key 参数双兼容（数字组件 id 或组件 key）——VS-2 文本口径
// 「/api/components/:id/versions」与既有 key 路由同一实现收口，不另起第二套。
func (s *Server) resolveComponentRef(c *gin.Context) (*model.Component, bool) {
	ref := c.Param("key")
	comp, err := func() (*model.Component, error) {
		if id, perr := strconv.ParseInt(ref, 10, 64); perr == nil {
			return s.DB.GetComponentByID(id)
		}
		return s.DB.GetComponentByKey(ref)
	}()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return nil, false
	}
	if comp == nil {
		errBody(c, http.StatusNotFound, "not_found", "组件不存在: "+ref, nil)
		return nil, false
	}
	return comp, true
}

// versionRow 可选项单行（VS-2 字段口径：id、version、source_url、sha256 短指纹、
// is_default、created_at；锁定摘要等既有字段全量保留——向导 docker 判定消费不受影响）。
// source_url 由官方仓库映射统一推导（不另设字段口径，改映射即全链一致）。
// image_ref（ 增量字段）：组件镜像引用——选择面据此区分「真无镜像
// （仅 systemd）」与「有镜像但摘要未锁定」，不再混为一谈。
func versionRow(componentKey string, v model.ComponentVersion) gin.H {
	return versionRowWithRef(componentKey, "", v)
}

// versionRowWithRef 同 versionRow，附带组件 image_ref（调用方手握 comp 时用）。
func versionRowWithRef(componentKey, imageRef string, v model.ComponentVersion) gin.H {
	return gin.H{
		"id": v.ID, "component_id": v.ComponentID, "version": v.Version,
		"source_url":   upstream.ReleaseURL(componentKey, v.Version),
		"sha256_short": shortFingerprint(v.ImageDigest),
		"image_digest": v.ImageDigest, "image_digest_oci": v.ImageDigestOCI,
		"image_ref":      imageRef,
		"digest_pending": v.DigestPending,
		// verify_status 三方验态（0015 列，返工书 12）：verified=tag/资产名/sha256 实算三对证据一致；
		// pending_verify=未验或验不过（出参增量字段——既有字段口径不动，VersionPicker 零改动）。
		"verify_status": v.VerifyStatus,
		"ports":         v.Ports, "depends_on": v.DependsOn, "config_templates": v.ConfigTemplates,
		"effect_mode": v.EffectMode, "min_agent_version": v.MinAgentVersion,
		"is_default": v.IsDefault, "created_at": v.CreatedAt,
	}
}

// shortFingerprint sha256 短指纹（12 位；空串如实空）。
func shortFingerprint(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// handleVersionsUpstream GET /api/components/:key/versions/upstream（VS-3 官方对照）。
// 三类比对（老平台打法在新平台的落法）：未锁新版（仅对照区+入库入口）、已锁（可选项已有）、
// 已下线（官方无此版但库里有——照常可选，注「官方已无此版」）；对照不可用（离线/未登记）
// 时 in_upstream=nil（未知，不冒充已核实），可选项不受影响。
func (s *Server) handleVersionsUpstream(c *gin.Context) {
	comp, ok := s.resolveComponentRef(c)
	if !ok {
		return
	}
	snap := s.upstreamService().Releases(comp.Key)
	vers, _, err := s.DB.ListVersions(comp.ID, 1, 200)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	lockedByTag := make(map[string]model.ComponentVersion, len(vers))
	for _, v := range vers {
		lockedByTag[repo.CanonicalVersion(v.Version)] = v // 归一口径（修复二）：入库/对照一律 strip 前导 v
	}
	// 官方侧逐条：tag 是否已锁
	type upstreamItem struct {
		upstream.Release
		Locked          bool   `json:"locked"`
		LockedVersionID *int64 `json:"locked_version_id"`
	}
	upstreamItems := make([]upstreamItem, 0, len(snap.Releases))
	unlockedNew := 0
	for _, r := range snap.Releases {
		it := upstreamItem{Release: r}
		if v, hit := lockedByTag[repo.CanonicalVersion(r.Tag)]; hit {
			it.Locked = true
			it.LockedVersionID = &v.ID
		} else {
			unlockedNew++
		}
		upstreamItems = append(upstreamItems, it)
	}
	// 库内侧逐条：官方是否仍有此版（对照不可用=nil 未知，不冒充已核实）
	type lockedItem struct {
		VersionID  int64  `json:"version_id"`
		Version    string `json:"version"`
		IsDefault  int    `json:"is_default"`
		InUpstream *bool  `json:"in_upstream"`
	}
	lockedItems := make([]lockedItem, 0, len(vers))
	for _, v := range vers {
		lockedItems = append(lockedItems, lockedItem{VersionID: v.ID, Version: v.Version, IsDefault: v.IsDefault})
	}
	if snap.Available {
		tags := make(map[string]bool, len(snap.Releases))
		for _, r := range snap.Releases {
			tags[repo.CanonicalVersion(r.Tag)] = true // 归一口径（修复二）：对照同样 strip 前导 v
		}
		for i := range lockedItems {
			in := tags[repo.CanonicalVersion(lockedItems[i].Version)]
			lockedItems[i].InUpstream = &in
		}
	}
	dataTime, _ := s.DB.RegistryDataTime()
	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"component_key": comp.Key, "repo": snap.Repo,
			"available": snap.Available, "reason": snap.Reason,
			"fetched_at": snap.FetchedAt, "cached": snap.Cached,
			"upstream_versions": upstreamItems, "locked_versions": lockedItems,
			"unlocked_new_count": unlockedNew,
		},
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "官方对照独立呈现（不混进可选项）：未锁新版仅对照区显示并给入库入口，入库完成前不进可选项、不许被选；已下线版本照常可选",
	})
}

func (s *Server) versionSyncService() *versionwatch.Service {
	if s.VersionSync == nil {
		s.VersionSync = &versionwatch.Service{DB: s.DB, Upstream: s.upstreamService()}
	}
	return s.VersionSync
}

// handleSyncComponentVersions POST /api/components/:key/versions/sync
// 手动触发 GitHub 官方 release 同步：新增未见稳定版本为 pending_verify（digest_pending=1）。
// 只增不改、不覆盖已锁版本、不抢默认版。
func (s *Server) handleSyncComponentVersions(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	comp, ok := s.resolveComponentRef(c)
	if !ok {
		return
	}
	res, err := s.versionSyncService().SyncComponent(c.Request.Context(), comp.Key,
		repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": res, "generated_at": nowMs(),
		"note": "GitHub release 同步：新增项为 pending_verify/digest_pending；不覆盖已锁版本，不抢默认版"})
}

// handleSetComponentDefaultVersion PUT /api/components/:key/versions/default（VS-4 改默认）。
// {version_id} 必填且归属该组件；同事务清旧设新（0012 部分唯一索引兜底「恰一」）+审计。
func (s *Server) handleSetComponentDefaultVersion(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	comp, ok := s.resolveComponentRef(c)
	if !ok {
		return
	}
	var req struct {
		VersionID *int64 `json:"version_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.VersionID == nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: version_id 必填", nil)
		return
	}
	if err := s.DB.SetDefaultVersionWithAudit(comp.ID, *req.VersionID, repo.AuditActor{ID: &u.ID, Name: u.Username}); err != nil {
		if strings.Contains(err.Error(), "版本不存在或不归属") {
			errBody(c, http.StatusNotFound, "not_found", err.Error(), nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	v, err := s.DB.DefaultVersion(comp.ID)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": versionRowWithRef(comp.Key, comp.ImageRef, *v), "generated_at": nowMs(),
		"note": "默认版已改写（恰一；审计 action=component_version_default_set）"})
}

// handleImportComponentVersion POST /api/components/:key/versions/import（VS-3 对照区入库动作）。
// 三元组落库口径：version+sha256 必填（sha256=官方 checksums 原值，64 位 hex），官方来源=映射推导；
// ports/depends_on/config_templates/effect_mode 随组件当前注册形态随行（与种子锁定同口径）；
// 不自动抢默认（组件无默认版的首版除外）。入库完成前该版本不进可选项——入库即进。
func (s *Server) handleImportComponentVersion(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	comp, ok := s.resolveComponentRef(c)
	if !ok {
		return
	}
	var req struct {
		Version string `json:"version"`
		SHA256  string `json:"sha256"`
		Note    string `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	version, err := repo.NormalizeVersionKey(req.Version)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", err.Error(), nil)
		return
	}
	digest := strings.ToLower(strings.TrimSpace(req.SHA256))
	if !isHex64(digest) {
		errBody(c, http.StatusBadRequest, "bad_request",
			"sha256 必填且为 64 位十六进制（官方 checksums 原值；无据不入库）", nil)
		return
	}
	// 修复三·摘要强制校验：入库前回官方源核验——官方 release 资产实算 sha256 与所报对不上
	// 拒落库；官方源不可达/未登记/资产无摘要 → 回「无法校验」且不落库（无据不入库的机器面）。
	official, know := s.upstreamService().AssetDigests(comp.Key, version)
	if know {
		match := false
		for _, d := range official {
			if d == digest {
				match = true
				break
			}
		}
		if !match {
			errBody(c, http.StatusConflict, "digest_mismatch",
				"sha256 与官方 release 资产实算摘要不符，拒落库", nil)
			return
		}
	} else {
		errBody(c, http.StatusConflict, "digest_unverifiable",
			"无法校验：官方源不可达/组件官方仓库未登记/该版本无资产摘要，不落库（无据不入库）", nil)
		return
	}
	vid, err := s.DB.ImportVersionWithAudit(comp.ID, repo.ImportVersionInput{
		Version: version, ImageDigest: digest, Note: strings.TrimSpace(req.Note),
	}, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		if strings.Contains(err.Error(), "版本已存在") {
			errBody(c, http.StatusConflict, "version_exists", err.Error(), nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	v, err := s.DB.GetVersionByID(comp.ID, vid)
	if err != nil || v == nil {
		errBody(c, http.StatusInternalServerError, "db_error", "入库后回读失败", nil)
		return
	}
	// ：入库后顺手实拉锁定镜像摘要（best-effort；失败保持未锁定并在
	// note 如实标注，不许把失败说成已锁）。
	note := "版本已入库（版本号+官方来源+sha256 三元组落账；审计 action=component_version_import）；已进可选项"
	if comp.ImageRef != "" {
		if _, tag, derr := s.versionSyncService().LockVersionDigest(c.Request.Context(), comp, v,
			repo.AuditActor{ID: &u.ID, Name: u.Username}); derr != nil {
			note += "；镜像摘要未锁定（仓库实拉失败：" + derr.Error() + "），可稍后在版本行手动锁定"
		} else {
			note += "；镜像摘要已实拉锁定（tag=" + tag + "）"
			if fresh, ferr := s.DB.GetVersionByID(comp.ID, vid); ferr == nil && fresh != nil {
				v = fresh
			}
		}
	}
	raw, _ := json.Marshal(versionRowWithRef(comp.Key, comp.ImageRef, *v))
	c.JSON(http.StatusCreated, gin.H{"data": json.RawMessage(raw), "generated_at": nowMs(),
		"note": note})
}

// handleLockVersionDigest POST /api/components/:key/versions/lock-digest {version_id}
//  补登镜像摘要：到组件镜像仓库实拉 manifest 摘要并落行（只填空位、
// 已锁定不覆盖）。仓库不可达/标签不存在 → 502 如实报错、原行不动。
// 路径用静态段 lock-digest＋请求体传 version_id：与同层 sync/import 静态
// 路由并存（:vid 通配段会与之冲突，gin 注册期即 panic，故不走路径参数）。
func (s *Server) handleLockVersionDigest(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	comp, ok := s.resolveComponentRef(c)
	if !ok {
		return
	}
	var req struct {
		VersionID *int64 `json:"version_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.VersionID == nil || *req.VersionID <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: version_id 必填且为正整数", nil)
		return
	}
	vid := *req.VersionID
	v, err := s.DB.GetVersionByID(comp.ID, vid)
	if err != nil || v == nil {
		errBody(c, http.StatusNotFound, "not_found", "版本不存在或不归属该组件", nil)
		return
	}
	digest, tag, err := s.versionSyncService().LockVersionDigest(c.Request.Context(), comp, v,
		repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		if strings.Contains(err.Error(), "无镜像引用") {
			errBody(c, http.StatusUnprocessableEntity, "no_image_ref", err.Error(), nil)
			return
		}
		errBody(c, http.StatusBadGateway, "registry_fetch_failed",
			"镜像摘要实拉失败（原行未动）: "+err.Error(), nil)
		return
	}
	fresh, ferr := s.DB.GetVersionByID(comp.ID, vid)
	if ferr != nil || fresh == nil {
		errBody(c, http.StatusInternalServerError, "db_error", "锁定后回读失败", nil)
		return
	}
	note := "镜像摘要已锁定（仓库 manifest 实拉，tag=" + tag + "；审计 action=component_version_digest_lock）"
	if tag == "" {
		note = "该版本镜像摘要此前已锁定，本次未改动"
	}
	c.JSON(http.StatusOK, gin.H{"data": versionRowWithRef(comp.Key, comp.ImageRef, *fresh),
		"resolved_tag": tag, "image_digest_oci": digest, "generated_at": nowMs(), "note": note})
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}
