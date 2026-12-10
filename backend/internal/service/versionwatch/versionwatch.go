package versionwatch

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/upstream"
)

// Service periodically pulls official GitHub release tags and inserts unseen
// versions as pending_verify rows. It never overwrites verified/digest-locked
// rows and never makes a new unverified version the default.
type Service struct {
	DB       *repo.DB
	Upstream *upstream.Service
	Interval time.Duration
	// DigestClient 仓库 manifest 抓取客户端（；nil=按环境构造，测试可注入）。
	DigestClient *http.Client
}

type SyncResult struct {
	ComponentKey  string   `json:"component_key"`
	Repo          string   `json:"repo"`
	Available     bool     `json:"available"`
	Reason        string   `json:"reason,omitempty"`
	Scanned       int      `json:"scanned"`
	Added         int      `json:"added"`
	AddedVersions []string `json:"added_versions"`
	// DigestLocked/DigestFailed 本轮新增行中镜像摘要锁定成功/失败数。
	DigestLocked int `json:"digest_locked"`
	DigestFailed int `json:"digest_failed"`
}

// LockVersionDigest 到镜像仓库实拉 manifest 摘要并补登版本行：
// 组件无 image_ref、版本行已锁定、仓库拉不到——三种情形都如实返回，
// 不写任何编造值。返回 (摘要, 命中标签)。
func (s *Service) LockVersionDigest(ctx context.Context, comp *model.Component, v *model.ComponentVersion, actor repo.AuditActor) (string, string, error) {
	if comp.ImageRef == "" {
		return "", "", fmt.Errorf("组件 %s 无镜像引用（image_ref 空），无摘要可锁", comp.Key)
	}
	if v.ImageDigestOCI != "" {
		return v.ImageDigestOCI, "", nil // 已锁定：幂等回现有值
	}
	digest, tag, err := FetchManifestDigest(ctx, s.DigestClient, comp.ImageRef, v.Version)
	if err != nil {
		return "", "", err
	}
	locked, err := s.DB.SetVersionOCIDigestWithAudit(v.ID, digest, tag, actor)
	if err != nil {
		return "", "", err
	}
	if !locked {
		return digest, tag, nil // 并发下已被他人锁定：以库内为准，不报错
	}
	return digest, tag, nil
}

var stableVersionRe = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
var unstableRe = regexp.MustCompile(`(?i)(rc|alpha|beta|preview|nightly|weekly|untagged|helm-chart|syntax|operator|pmm|cluster)`)

// NormalizeReleaseTag converts an upstream release tag/title into the platform's
// canonical version string. Return false for prereleases and non-semver tags.
func NormalizeReleaseTag(componentKey, tag string) (string, bool) {
	t := strings.TrimSpace(tag)
	t = strings.TrimPrefix(t, "syslog-ng-")
	if len(t) > 1 && (t[0] == 'v' || t[0] == 'V') && t[1] >= '0' && t[1] <= '9' {
		t = t[1:]
	}
	if !stableVersionRe.MatchString(t) || unstableRe.MatchString(t) {
		return "", false
	}
	if componentKey == "promtail" && !strings.HasPrefix(t, "3.6.") {
		return "", false
	}
	return repo.CanonicalVersion(t), true
}

// SyncComponent fetches one component's latest official releases and inserts
// unseen stable tags as pending versions. It returns a per-component report.
func (s *Service) SyncComponent(ctx context.Context, key string, actor repo.AuditActor) (SyncResult, error) {
	res := SyncResult{ComponentKey: key, AddedVersions: []string{}}
	comp, err := s.DB.GetComponentByKey(key)
	if err != nil {
		return res, err
	}
	if comp == nil {
		return res, fmt.Errorf("组件不存在: %s", key)
	}
	snap := s.Upstream.Releases(key)
	res.Repo = snap.Repo
	res.Available = snap.Available
	res.Reason = snap.Reason
	if !snap.Available {
		return res, nil
	}
	res.Scanned = len(snap.Releases)
	for _, release := range snap.Releases {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		ver, ok := NormalizeReleaseTag(key, release.Tag)
		if !ok {
			continue
		}
		added, err := s.DB.AddPendingVersionWithAudit(comp.ID, ver, actor)
		if err != nil {
			return res, err
		}
		if added {
			res.Added++
			res.AddedVersions = append(res.AddedVersions, ver)
			// ：新增行同步实拉锁定镜像摘要（best-effort——拉不到保持
			// 未锁定原样并计数，不许把失败写成已锁；digest_pending 验态轴
			// 与镜像摘要轴相互独立，本步只动后者）。
			if comp.ImageRef != "" {
				if row := s.findVersionRow(comp.ID, ver); row != nil {
					if _, _, derr := s.LockVersionDigest(ctx, comp, row, actor); derr != nil {
						res.DigestFailed++
						log.Printf("[versionwatch] %s %s 镜像摘要锁定失败（保持未锁定）: %v", key, ver, derr)
					} else {
						res.DigestLocked++
					}
				}
			}
		}
	}
	return res, nil
}

// findVersionRow 按 (component_id, version) 取版本行（sync 补锁摘要用）。
func (s *Service) findVersionRow(componentID int64, version string) *model.ComponentVersion {
	rows, err := s.DB.Query(`SELECT id FROM component_versions WHERE component_id=? AND version=?`,
		componentID, version)
	if err != nil {
		return nil
	}
	defer rows.Close()
	if !rows.Next() {
		return nil
	}
	var id int64
	if err := rows.Scan(&id); err != nil {
		return nil
	}
	v, err := s.DB.GetVersionByID(componentID, id)
	if err != nil {
		return nil
	}
	return v
}

// SyncAll syncs every component that has a registered upstream repository.
func (s *Service) SyncAll(ctx context.Context, actor repo.AuditActor) []SyncResult {
	rows, err := s.DB.Query(`SELECT key FROM components ORDER BY key`)
	if err != nil {
		log.Printf("版本自动同步：组件列举失败: %v", err)
		return nil
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			log.Printf("版本自动同步：组件扫描失败: %v", err)
			return nil
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		log.Printf("版本自动同步：组件游标失败: %v", err)
		return nil
	}
	out := make([]SyncResult, 0, len(keys))
	for _, key := range keys {
		if _, ok := upstream.RepoFor(key); !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			break
		}
		res, err := s.SyncComponent(ctx, key, actor)
		if err != nil {
			log.Printf("版本自动同步 %s 失败: %v", key, err)
			continue
		}
		if res.Added > 0 {
			log.Printf("版本自动同步 %s：扫描 %d 条，新增 %d 个待锁版本 %v", key, res.Scanned, res.Added, res.AddedVersions)
		}
		out = append(out, res)
	}
	return out
}

// Run performs an initial sync after startup and then repeats every Interval.
func (s *Service) Run(ctx context.Context) {
	interval := s.Interval
	if interval <= 0 {
		interval = 6 * time.Hour
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(5 * time.Second):
	}
	s.SyncAll(ctx, repo.AuditActor{Name: "upstream-sync"})
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.SyncAll(ctx, repo.AuditActor{Name: "upstream-sync"})
		}
	}
}
