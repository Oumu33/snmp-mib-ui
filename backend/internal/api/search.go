// search.go —— 全局搜索一口（SPEC.md:126 B14 定版点亮，task-h1-search）。
// 契约：一口搜出设备/OID/主机/组件四类结果分组返回（接口契约先行，前端消费随后线跟进）。
// 口径：
//   - 设备/主机/组件三组=库内名册子串检索（repo.Search*，软删不查、关键词字面转义）；
//   - OID 组与 OID 树同一权威——只扫 verified 且启用的包 + 预设种子模块（失败包/停用包
//     不可见，与 handleOIDTree 同闸），经 mibsvc 解析面按节点名/OID 子串匹配；
//   - 扫描有上限（模块数封顶），命中达组上限即停扫；截断与实扫模块数如实回显
//     （oid_scan），不编造全量结论。登录即可（viewer 起）。
package api

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/mibsvc"
)

const (
	searchDefaultLimit = 10
	searchMaxLimit     = 50
	searchMaxModules   = 512 // OID 组单次扫描模块封顶（超出如实 truncated）
)

// searchOIDHit OID 组命中（节点级：模块/名/OID/种类）。
type searchOIDHit struct {
	Module string `json:"module"`
	Name   string `json:"name"`
	OID    string `json:"oid"`
	Kind   string `json:"kind"`
}

// handleSearch GET /api/search?q=&limit=&types=device,host,component,oid
func (s *Server) handleSearch(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	q := strings.TrimSpace(c.Query("q"))
	if q == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "q 必填（全局搜索关键词）", nil)
		return
	}
	if len(q) > 128 {
		errBody(c, http.StatusBadRequest, "bad_request", "q 过长（上限 128 字符）", nil)
		return
	}
	limit := searchDefaultLimit
	if v := c.Query("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			errBody(c, http.StatusBadRequest, "bad_request", "limit 非法（正整数）", nil)
			return
		}
		limit = n
	}
	if limit > searchMaxLimit {
		limit = searchMaxLimit
	}
	want := map[string]bool{"device": true, "host": true, "component": true, "oid": true}
	if v := strings.TrimSpace(c.Query("types")); v != "" {
		want = map[string]bool{}
		for _, t := range strings.Split(v, ",") {
			t = strings.TrimSpace(strings.ToLower(t))
			switch t {
			case "device", "host", "component", "oid":
				want[t] = true
			default:
				errBody(c, http.StatusBadRequest, "bad_request", "types 含未知分组（可选 device/host/component/oid）", nil)
				return
			}
		}
	}

	groups := gin.H{}
	counts := gin.H{}
	if want["device"] {
		hits, err := s.DB.SearchDevices(q, limit)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		groups["devices"] = hits
		counts["devices"] = len(hits)
	}
	if want["host"] {
		hits, err := s.DB.SearchHosts(q, limit)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		groups["hosts"] = hits
		counts["hosts"] = len(hits)
	}
	if want["component"] {
		hits, err := s.DB.SearchComponents(q, limit)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		groups["components"] = hits
		counts["components"] = len(hits)
	}
	var oidScan gin.H
	if want["oid"] {
		hits, scan := s.searchOIDs(q, limit)
		groups["oids"] = hits
		counts["oids"] = len(hits)
		oidScan = scan
	}

	dataTime, _ := s.DB.TableDataTime("devices", "hosts", "components", "mib_packages")
	data := gin.H{
		"query":  q,
		"limit":  limit,
		"groups": groups,
		"counts": counts,
	}
	if oidScan != nil {
		data["oid_scan"] = oidScan
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         data,
		"generated_at": nowMs(),
		"data_time":    dataTimeOut(dataTime),
		"note":         "B14 一口四组：设备/主机/组件=名册子串检索（软删不查）；OID=与 OID 树同一权威（verified+enabled 包+预设种子）节点名/OID 子串；counts 为组内命中数（达 limit 即截断），OID 扫描面见 oid_scan（modules_scanned/truncated 如实显形）",
	})
}

// searchOIDs OID 组扫描：模块清单与 handleOIDTree 同源同闸；命中达 limit 或模块封顶即停，
// truncated 如实标记（仍有未扫模块或命中被 limit 截断时为 true）。
func (s *Server) searchOIDs(q string, limit int) ([]searchOIDHit, gin.H) {
	hits := []searchOIDHit{}
	scan := gin.H{"modules_scanned": 0, "truncated": false}
	if s.MIB == nil {
		scan["unavailable"] = "MIB 解析面未装配"
		return hits, scan
	}
	// 模块清单（与 OID 树同一权威：verified+enabled 包的模块 + 预设种子，去重排序）。
	names := map[string]bool{}
	if pkgs, err := s.DB.ListMibPackages(model.MibCompileVerified, "", ""); err == nil {
		for _, p := range pkgs {
			if p.FilePath == nil || p.Enabled == 0 {
				continue
			}
			if mods, err := s.MIB.PackageModules(*p.FilePath); err == nil {
				for _, n := range mods {
					names[n] = true
				}
			}
		}
	}
	if preset, err := s.MIB.PresetModules(); err == nil {
		for _, n := range preset {
			names[n] = true
		}
	}
	modules := make([]string, 0, len(names))
	for n := range names {
		modules = append(modules, n)
	}
	sort.Strings(modules)

	ql := strings.ToLower(q)
	qOID := strings.TrimPrefix(q, ".")
	scanned := 0
	truncated := false
	for _, name := range modules {
		if len(hits) >= limit {
			truncated = true // 已达组上限且仍有未扫模块：命中数只是下限
			break
		}
		if scanned >= searchMaxModules {
			truncated = true
			break
		}
		mod, err := s.MIB.LoadModule(name)
		if err != nil {
			continue // 单模块加载失败不拖垮全口（与 OID 树清单跳过坏包同口径）
		}
		scanned++
		for _, n := range mibsvc.BuildTree(mod, nil) {
			if strings.Contains(strings.ToLower(n.Name), ql) || (qOID != "" && strings.Contains(n.OID, qOID)) {
				hits = append(hits, searchOIDHit{Module: name, Name: n.Name, OID: n.OID, Kind: n.Kind})
				if len(hits) >= limit {
					break
				}
			}
		}
	}
	scan["modules_scanned"] = scanned
	scan["truncated"] = truncated
	return hits, scan
}
