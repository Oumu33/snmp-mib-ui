// mib.go —— MIB 包管理（A1）+ OID 树（A2）API（WP-03）。
// POST /api/mib-packages：multipart 上传（vendor/name/version/source/applicable_models/applicable_firmware + files[]），
// 落盘 → mibsvc 三项编译校验 → verified/failed 随登记落库（失败明细到文件/行/缺哪个 IMPORTS/哪个 TC）。
// GET /api/oid-tree：只投影 verified 包 + 预设种子模块（禁带病入库供 OID 树使用）；
// ?module= 展开节点树；?device_id= 叠加该设备勾选集状态；黑名单标记经 configgen 预言机补齐。
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

const mibUploadMaxFiles = 500 // 单包文件数护栏（防误传整目录）

func (s *Server) handleListMibPackages(c *gin.Context) {
	pkgs, err := s.DB.ListMibPackages(c.Query("status"), c.Query("brand_key"), c.Query("q"))
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, _ := s.DB.TableDataTime("mib_packages")
	c.JSON(http.StatusOK, gin.H{
		"data": pkgs, "total": len(pkgs),
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "compile_status=verified 才对 OID 树与生成引擎可见（禁带病入库）；失败明细见 compile_error（文件/行/缺哪个 IMPORTS/哪个 TC）",
	})
}

func (s *Server) handleUploadMibPackage(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	vendor := strings.TrimSpace(c.PostForm("vendor"))
	name := strings.TrimSpace(c.PostForm("name"))
	if vendor == "" || name == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "vendor 与 name 必填", nil)
		return
	}
	form, err := c.MultipartForm()
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "multipart 解析失败: "+err.Error(), nil)
		return
	}
	files := form.File["files"]
	if len(files) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "files 必填（MIB 文本文件，可多份）", nil)
		return
	}
	if len(files) > mibUploadMaxFiles {
		errBody(c, http.StatusBadRequest, "bad_request", fmt.Sprintf("单包文件数超护栏（≤%d）", mibUploadMaxFiles), gin.H{"got": len(files)})
		return
	}
	// 落盘（data/mibs/pkg-<name>/：保存 → 三项编译校验 → 登记行落库）
	pkgDir := filepath.Join(s.MibsRoot, "pkg-"+name)
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		errBody(c, http.StatusInternalServerError, "io_error", "包目录创建失败: "+err.Error(), nil)
		return
	}
	saved := []string{}
	for _, fh := range files {
		dst := filepath.Join(pkgDir, filepath.Base(fh.Filename))
		if err := c.SaveUploadedFile(fh, dst); err != nil {
			errBody(c, http.StatusInternalServerError, "io_error", "保存文件失败: "+err.Error(), nil)
			return
		}
		saved = append(saved, filepath.Base(fh.Filename))
	}
	// 三项编译校验（工作集纳入新目录：预设种子 + 全部包目录）
	s.MIB.AddPackageDir(pkgDir)
	report := s.MIB.Compile(pkgDir)
	p := model.MibPackage{
		Vendor: vendor, Name: name, FilePath: &pkgDir,
		CompileStatus: model.MibCompileFailed,
	}
	if v := strings.TrimSpace(c.PostForm("version")); v != "" {
		p.Version = &v
	}
	if v := strings.TrimSpace(c.PostForm("source")); v != "" {
		p.Source = &v
	}
	if v := strings.TrimSpace(c.PostForm("applicable_models")); v != "" {
		p.ApplicableModels = &v
	}
	if v := strings.TrimSpace(c.PostForm("applicable_firmware")); v != "" {
		p.ApplicableFirmware = &v
	}
	p.UploadedBy = &u.ID
	if report.Verified {
		p.CompileStatus = model.MibCompileVerified
		n := report.OIDCount
		p.OIDCount = &n
	} else {
		b, _ := json.Marshal(report.Errors)
		p.CompileError = b
	}
	row, err := s.DB.CreateMibPackageWithAudit(p, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_package", err.Error(), nil)
		return
	}
	status := http.StatusCreated
	if !report.Verified {
		status = http.StatusUnprocessableEntity // 带病包如实 422 + 逐条明细（登记行仍落库供回查）
	}
	c.JSON(status, gin.H{"data": row, "compile": report, "generated_at": nowMs(),
		"note":        "三项编译校验先行（语法/IMPORTS 完整性/对象定义可解析）；失败包登记留档但对 OID 树不可见；包升级=重新上传新版本（旧版保留）",
		"saved_files": saved})
}

// handleOIDTree GET /api/oid-tree?module=&device_id=
// ?module= 直查与模块清单同一权威（verified+enabled 包 + 预设种子）：工作集入库即加载、启停不回收，
// 停用/失败包直查闸只能落在 handler 按 DB enabled 状态判（N-2 修复；与 /api/oid-tree/children 同口径）。
func (s *Server) handleOIDTree(c *gin.Context) {
	modName := c.Query("module")
	deviceID := int64(0)
	if v := c.Query("device_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			errBody(c, http.StatusBadRequest, "bad_request", "device_id 非法", nil)
			return
		}
		deviceID = n
	}
	dataTime, _ := s.DB.TableDataTime("mib_packages", "oid_selections")

	type modRow struct {
		Name      string  `json:"name"`
		Source    string  `json:"source"` // preset|package
		PackageID *int64  `json:"package_id,omitempty"`
		Vendor    *string `json:"vendor,omitempty"`
		Version   *string `json:"version,omitempty"`
		BrandKey  string  `json:"brand_key,omitempty"`
	}
	// 模块清单：verified 且启用的包 + 预设种子（失败包/停用包不可见——禁带病入库供 OID 树使用，6.2.2/change-017）
	pkgs, err := s.DB.ListMibPackages(model.MibCompileVerified, "", "")
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	modules := []modRow{}
	for _, p := range pkgs {
		if p.FilePath == nil || p.Enabled == 0 {
			continue
		}
		names, err := s.MIB.PackageModules(*p.FilePath)
		if err != nil {
			continue
		}
		pid := p.ID
		for _, n := range names {
			modules = append(modules, modRow{Name: n, Source: "package", PackageID: &pid, Vendor: &p.Vendor, Version: p.Version, BrandKey: p.BrandKey})
		}
	}
	presetNames, _ := s.MIB.PresetModules()
	for _, n := range presetNames {
		modules = append(modules, modRow{Name: n, Source: "preset"})
	}
	sort.Slice(modules, func(i, j int) bool { return modules[i].Name < modules[j].Name })

	if modName == "" {
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"modules": modules}, "generated_at": nowMs(),
			"data_time": dataTimeOut(dataTime),
			"note":      "OID 树只投影 verified 包 + 预设种子模块（三项编译校验全过才可用）；?module=<名> 展开节点树，?device_id= 叠加勾选状态"})
		return
	}

	// 直查闸（N-2 修复）：?module= 必须出自模块清单同一权威——停用包工作集仍可解析
	// （启停不回收），禁绕过清单直展树（change-017 定版 5：停用包对 OID 树与生成引擎不可见）。
	allowed := map[string]bool{}
	for _, m := range modules {
		allowed[m.Name] = true
	}
	if !allowed[modName] {
		errBody(c, http.StatusNotFound, "not_found", "模块不存在、未通过编译校验或包已停用（失败/停用包对 OID 树不可见）", gin.H{"module": modName})
		return
	}

	// INDEX 信息（AST 提取；INDEX 声明在 ROW 对象上，6.3.6.5 逐段展示含 IMPLIED）
	// 停用包同口径排除（修复记录 #2，fulltest-mib）：启停只改 DB 登记、mibsvc 工作集不回收，
	// 聚合若不滤 enabled=0，停用包的 INDEX 声明仍会泄漏进树面（change-017 定版 5：停用包对 OID 树不可见）。
	indexInfo := s.MIB.ParseIndexInfo(s.MIB.SeedDir)
	for _, p := range pkgs {
		if p.FilePath == nil || p.Enabled == 0 {
			continue
		}
		for k, v := range s.MIB.ParseIndexInfo(*p.FilePath) {
			indexInfo[k] = v
		}
	}
	nodes, ok, err := s.MIB.BuildModuleTree(modName, indexInfo)
	if err != nil || !ok {
		errBody(c, http.StatusNotFound, "not_found", "模块不存在或未通过编译校验（失败包对 OID 树不可见）", gin.H{"module": modName})
		return
	}
	// 黑名单标记（configgen 预言机零重复；树面只读标记，拦截权威在生成/实测路径）
	for i := range nodes {
		if err := oidTestBlacklistGuard(nodes[i].OID); err != nil {
			nodes[i].Blacklist = err.Error()
		}
	}
	// 设备勾选状态叠加（oid_selections 权威在 DB；出处三列随行）
	if deviceID > 0 {
		sels, err := s.DB.ListOIDSelections(deviceID, "")
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		selMap := map[string]model.OIDSelection{}
		for _, sel := range sels {
			selMap[sel.OID] = sel
		}
		for i := range nodes {
			if sel, ok := selMap[nodes[i].OID]; ok {
				nodes[i].Selected = sel.Enabled == 1
				nodes[i].SelectionSource = sel.Source
				nodes[i].SelectionVerify = sel.VerifyStatus
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"module": modName, "nodes": nodes}, "generated_at": nowMs(),
		"data_time": dataTimeOut(dataTime),
		"note":      "黑名单标记经 configgen.ValidateBlacklist 预言机（与生成/实测同一权威）；勾选状态来自设备 oid_selections（出处三列随行）"})
}
