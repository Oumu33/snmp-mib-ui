// version_updates.go —— 件8① 新版提醒（2026-11-25）：
//
//	GET /api/version-updates                       配置管理清单全部在场实例（组件+登记版本去重）逐一判定
//	GET /api/version-updates?item=<key>:<version>  指定若干「组件:当前版本」（可重复 item 参数）
//	    &include_upstream=1                        另读官方对照快照（upstream 服务进程内缓存；不可用如实标未核对）
//
// 判定只读现有版本账，不另起数据：component_versions（锁定=digest_pending=0，即可选项；待锁=digest_pending=1，
// 含 versionwatch 自动同步落的 pending_verify 行）、默认版标记、verify_status；官方对照经 upstream.Releases，
// tag 归一走 versionwatch.NormalizeReleaseTag（预发布/非稳定 tag 不计）。版本号比较一律 repo.CompareVersions
// （与前端 lib/versionSort.compareVersions 同口径：1.10.0 > 1.9.0，禁字典序）。
//
// 状态四值（前端徽标据此区分两种标记）：
//   - upgradable    库内有比当前更新的「已锁定」版本——可直接走升级入口；
//   - upstream_only 库内无更新的锁定版，但有更新的待锁版本或官方新版——需先入库锁定才能升级；
//   - latest        已知范围内无更新版本（include_upstream 未开时只代表「库内无更新」，basis 字段如实标注）；
//   - unknown       实例未登记版本 / 组件不在册——无法比对，不涂绿。
package api

import (
	"net/http"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/upstream"
	"mibui-fusion/backend/internal/service/versionwatch"
)

const (
	vuStatusUpgradable   = "upgradable"
	vuStatusUpstreamOnly = "upstream_only"
	vuStatusLatest       = "latest"
	vuStatusUnknown      = "unknown"
	// vuMaxItems 单次判定上限（防超长 query；配置管理清单去重后远低于此数）。
	vuMaxItems = 500
)

type vuItem struct {
	ComponentKey   string
	CurrentVersion string
}

// versionUpdateOut 单条判定出参。所有版本号字段 nil=无此类版本（如实空，不编造）。
type versionUpdateOut struct {
	ComponentKey   string `json:"component_key"`
	CurrentVersion string `json:"current_version"`
	Status         string `json:"status"`
	Reason         string `json:"reason,omitempty"`
	// Basis 判定依据范围：library=只看库内版本账；library+upstream=另含官方对照（对照可用时）。
	Basis string `json:"basis"`
	// 最新可选版本（库内已锁定版本里版本号最高者；可选项口径同 GET /api/components/:key/versions）。
	LatestLockedVersion   *string `json:"latest_locked_version"`
	LatestLockedVersionID *int64  `json:"latest_locked_version_id"`
	LatestLockedIsDefault bool    `json:"latest_locked_is_default"`
	LatestLockedVerify    string  `json:"latest_locked_verify_status,omitempty"`
	// NewerLockedCount 比当前版本更新的已锁定版本数。
	NewerLockedCount int `json:"newer_locked_count"`
	// LatestPendingVersion 库内待锁定（digest_pending=1）且比当前与最新锁定版都新的最高版本。
	LatestPendingVersion *string `json:"latest_pending_version"`
	// LatestUpstreamVersion 官方对照中比当前与最新锁定版都新、且库内无此版的最高稳定版（未核对=nil）。
	LatestUpstreamVersion *string `json:"latest_upstream_version"`
	// UnlockedNewer 存在比「当前」与「最新锁定版」都新、但未入库锁定的版本（待锁或官方）。
	UnlockedNewer   bool   `json:"unlocked_newer"`
	UpstreamChecked bool   `json:"upstream_checked"`
	UpstreamReason  string `json:"upstream_reason,omitempty"`
}

func strPtrOf(s string) *string { return &s }

// judgeVersionUpdate 纯判定（无 IO，单测直驱）。versions=库内该组件全部版本行；upstreamTags=官方 release
// tag 原值（upstreamChecked=false 时忽略）。
func judgeVersionUpdate(key, current string, versions []model.ComponentVersion, upstreamTags []string, upstreamChecked bool, upstreamReason string) versionUpdateOut {
	out := versionUpdateOut{ComponentKey: key, CurrentVersion: current, Basis: "library",
		UpstreamChecked: upstreamChecked, UpstreamReason: upstreamReason}
	if upstreamChecked {
		out.Basis = "library+upstream"
	}
	known := map[string]bool{}
	var bestLocked *model.ComponentVersion
	for i := range versions {
		v := &versions[i]
		known[repo.CanonicalVersion(v.Version)] = true
		if v.DigestPending != 0 {
			continue
		}
		if bestLocked == nil {
			bestLocked = v
			continue
		}
		if c := repo.CompareVersions(v.Version, bestLocked.Version); c > 0 || (c == 0 && v.ID > bestLocked.ID) {
			bestLocked = v
		}
	}
	if bestLocked != nil {
		out.LatestLockedVersion = strPtrOf(bestLocked.Version)
		id := bestLocked.ID
		out.LatestLockedVersionID = &id
		out.LatestLockedIsDefault = bestLocked.IsDefault == 1
		out.LatestLockedVerify = bestLocked.VerifyStatus
	}
	cur := repo.CanonicalVersion(current)
	if cur == "" {
		out.Status = vuStatusUnknown
		out.Reason = "实例未登记版本，无法比对"
		return out
	}
	for i := range versions {
		if versions[i].DigestPending == 0 && repo.CompareVersions(versions[i].Version, cur) > 0 {
			out.NewerLockedCount++
		}
	}
	// 未入库新版的比较基线：当前版本与最新锁定版取高者（只有比两者都新才算「官方有新版未入库」）
	floor := cur
	if bestLocked != nil && repo.CompareVersions(bestLocked.Version, floor) > 0 {
		floor = bestLocked.Version
	}
	for i := range versions {
		v := versions[i]
		if v.DigestPending == 0 || repo.CompareVersions(v.Version, floor) <= 0 {
			continue
		}
		if out.LatestPendingVersion == nil || repo.CompareVersions(v.Version, *out.LatestPendingVersion) > 0 {
			out.LatestPendingVersion = strPtrOf(v.Version)
		}
	}
	if upstreamChecked {
		for _, tag := range upstreamTags {
			ver, ok := versionwatch.NormalizeReleaseTag(key, tag)
			if !ok || known[ver] || repo.CompareVersions(ver, floor) <= 0 {
				continue
			}
			if out.LatestUpstreamVersion == nil || repo.CompareVersions(ver, *out.LatestUpstreamVersion) > 0 {
				out.LatestUpstreamVersion = strPtrOf(ver)
			}
		}
	}
	out.UnlockedNewer = out.LatestPendingVersion != nil || out.LatestUpstreamVersion != nil
	switch {
	case out.NewerLockedCount > 0:
		out.Status = vuStatusUpgradable
		out.Reason = "库内有更新的已锁定版本，可直接升级"
	case out.UnlockedNewer:
		out.Status = vuStatusUpstreamOnly
		out.Reason = "官方有新版但未入库锁定，需先入库才能升级"
	default:
		out.Status = vuStatusLatest
		if upstreamChecked {
			out.Reason = "库内与官方对照均无更新版本"
		} else {
			out.Reason = "库内无更新版本（未核对官方对照）"
		}
	}
	return out
}

// parseVersionUpdateItems item=<component_key>:<current_version>（首个冒号分隔；组件 key 不含冒号）。
func parseVersionUpdateItems(raw []string) ([]vuItem, string) {
	out := []vuItem{}
	seen := map[string]bool{}
	for _, r := range raw {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		parts := strings.SplitN(r, ":", 2)
		key := strings.TrimSpace(parts[0])
		if key == "" {
			return nil, "item 格式为 <component_key>:<current_version>，组件 key 不能为空: " + r
		}
		ver := ""
		if len(parts) == 2 {
			ver = strings.TrimSpace(parts[1])
		}
		k := key + "\x00" + ver
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, vuItem{ComponentKey: key, CurrentVersion: ver})
	}
	if len(out) > vuMaxItems {
		return nil, "item 过多（上限 500 条）"
	}
	return out, ""
}

// allComponentVersions 组件全部版本行（ListVersions 单页上限 200，逐页取全——不截断）。
func (s *Server) allComponentVersions(componentID int64) ([]model.ComponentVersion, error) {
	var all []model.ComponentVersion
	for page := 1; ; page++ {
		vers, total, err := s.DB.ListVersions(componentID, page, 200)
		if err != nil {
			return nil, err
		}
		all = append(all, vers...)
		if len(vers) == 0 || page*200 >= total {
			break
		}
	}
	return all, nil
}

// handleVersionUpdates GET /api/version-updates（只读；任一登录角色可读）。
func (s *Server) handleVersionUpdates(c *gin.Context) {
	items, bad := parseVersionUpdateItems(c.QueryArray("item"))
	if bad != "" {
		errBody(c, http.StatusBadRequest, "bad_request", bad, nil)
		return
	}
	if len(items) == 0 {
		rows, err := s.DB.ListConfigManagementRows()
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		seen := map[string]bool{}
		for _, r := range rows {
			k := r.ComponentKey + "\x00" + r.ComponentVersion
			if seen[k] {
				continue
			}
			seen[k] = true
			items = append(items, vuItem{ComponentKey: r.ComponentKey, CurrentVersion: r.ComponentVersion})
		}
	}
	includeUp := c.Query("include_upstream") == "1" || c.Query("include_upstream") == "true"

	type compVersions struct {
		found    bool
		versions []model.ComponentVersion
		tags     []string
		checked  bool
		upReason string
	}
	cache := map[string]*compVersions{}
	load := func(key string) (*compVersions, error) {
		if cv, ok := cache[key]; ok {
			return cv, nil
		}
		cv := &compVersions{}
		comp, err := s.DB.GetComponentByKey(key)
		if err != nil {
			return nil, err
		}
		if comp != nil {
			cv.found = true
			if cv.versions, err = s.allComponentVersions(comp.ID); err != nil {
				return nil, err
			}
			if includeUp {
				if _, ok := upstream.RepoFor(key); !ok {
					cv.upReason = "官方仓库未登记，未核对官方对照"
				} else if snap := s.upstreamService().Releases(key); snap.Available {
					cv.checked = true
					for _, r := range snap.Releases {
						cv.tags = append(cv.tags, r.Tag)
					}
				} else {
					cv.upReason = snap.Reason
				}
			}
		}
		cache[key] = cv
		return cv, nil
	}

	out := make([]versionUpdateOut, 0, len(items))
	counts := map[string]int{}
	for _, it := range items {
		cv, err := load(it.ComponentKey)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		var v versionUpdateOut
		if !cv.found {
			v = versionUpdateOut{ComponentKey: it.ComponentKey, CurrentVersion: it.CurrentVersion, Basis: "library",
				Status: vuStatusUnknown, Reason: "组件不在册，无法比对"}
		} else {
			v = judgeVersionUpdate(it.ComponentKey, it.CurrentVersion, cv.versions, cv.tags, cv.checked, cv.upReason)
		}
		counts[v.Status]++
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ComponentKey != out[j].ComponentKey {
			return out[i].ComponentKey < out[j].ComponentKey
		}
		return repo.CompareVersions(out[i].CurrentVersion, out[j].CurrentVersion) < 0
	})
	dataTime, _ := s.DB.RegistryDataTime()
	c.JSON(http.StatusOK, gin.H{
		"data": out, "counts": counts, "total": len(out),
		"include_upstream": includeUp,
		"generated_at":     nowMs(), "data_time": dataTimeOut(dataTime),
	})
}
