// miblib.go —— MIB 库域 API（change-017 定版 8 P0 六条 + 品牌树）：
//
//	GET  /api/mib/brands            品牌分类树 L1（受控字典+两兜底，带计数；登录即可）
//	GET  /api/mib/scan-roots        扫描根清单（白名单登记制；登录即可）
//	POST /api/mib/scan-roots        扫描根登记（仅 admin；Abs+EvalSymlinks 规范化；穿越/软链逃逸拒绝并审计）
//	POST /api/mib-scans             扫描任务（任务化：tasks 行 kind=mib-scan + SSE 通道事件；只出候选+sha256 diff 预览+staging 登记）
//	POST /api/mib-scans/confirm     确认入库（人裁决后重扫取源现态→逐候选三项编译→library/quarantine；任务化同上）
//	GET  /api/mib-packages/:id      包详情（含 mib_files 逐文件解析状态与缺口明细）
//	PATCH /api/mib-packages/:id     启停（enabled 只改登记状态）
//	POST /api/mib-packages/import   zip 品牌包导入（上传→解压 quarantine→逐文件核验→library；坏包整包拒绝留痕）
package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/miblib"
)

// handleListMibBrands GET /api/mib/brands —— 四层分类 L1（品牌→版本包→文件→OID 的第一层；
// 受控字典 + standard/unclassified 两兜底必列，change-017 定版 1/2）。
func (s *Server) handleListMibBrands(c *gin.Context) {
	counts, err := s.DB.MibBrandCounts()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	byKey := map[string]repo.MibBrandCount{}
	for _, b := range counts {
		byKey[b.BrandKey] = b
	}
	type brandRow struct {
		Key        string   `json:"key"`
		Name       string   `json:"name"`
		Fallback   bool     `json:"fallback"` // 兜底类（standard/unclassified）
		Enterprise []uint32 `json:"enterprises,omitempty"`
		repo.MibBrandCount
	}
	out := []brandRow{}
	// 兜底两键固定排前后（standard 在前、unclassified 收尾——显形不藏）
	appendRow := func(key string, fallback bool, ents []uint32) {
		row := brandRow{Key: key, Name: miblib.BrandName(key), Fallback: fallback, Enterprise: ents}
		if b, ok := byKey[key]; ok {
			row.MibBrandCount = b
		}
		out = append(out, row)
	}
	appendRow(miblib.BrandStandard, true, nil)
	for _, k := range miblib.BrandKeys() {
		if k == miblib.BrandStandard || k == miblib.BrandUnclassified {
			continue
		}
		if def, ok := miblib.LookupBrand(k); ok {
			appendRow(k, false, def.Enterprises)
		}
	}
	appendRow(miblib.BrandUnclassified, true, nil)
	dataTime, _ := s.DB.TableDataTime("mib_packages", "mib_files")
	c.JSON(http.StatusOK, gin.H{"data": out, "generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "品牌=受控字典（归属以企业号段核验为准，禁自由文本新建）；standard=标准 MIB 兜底、unclassified=归一不了显形（change-017 定版 2）"})
}

// handleListMibScanRoots GET /api/mib/scan-roots。
func (s *Server) handleListMibScanRoots(c *gin.Context) {
	roots, err := s.DB.ListMibScanRoots()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, _ := s.DB.TableDataTime("mib_scan_roots")
	c.JSON(http.StatusOK, gin.H{"data": roots, "total": len(roots), "generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "扫描根登记制（change-017 定版 3）：白名单、只读、两段式入库；登记仅 admin，扫描任务 operator/admin"})
}

// handleCreateMibScanRoot POST /api/mib/scan-roots（仅 admin）。
func (s *Server) handleCreateMibScanRoot(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin)
	if !ok {
		return
	}
	var req struct {
		Path  string `json:"path"`
		Label string `json:"label"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "body 解析失败: "+err.Error(), nil)
		return
	}
	req.Path = strings.TrimSpace(req.Path)
	if req.Path == "" || req.Label == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "path 与 label 必填（path=绝对路径）", nil)
		return
	}
	if !filepath.IsAbs(req.Path) {
		errBody(c, http.StatusBadRequest, "bad_request", "扫描根只许绝对路径（登记制，禁相对路径）", gin.H{"got": req.Path})
		return
	}
	// 规范化：Abs+EvalSymlinks；软链/不存在即拒绝（登记时点固化，扫描时复核一致性）
	abs, err := filepath.Abs(req.Path)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "路径规范化失败: "+err.Error(), nil)
		return
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "扫描根不可达（须已存在的目录）: "+err.Error(), nil)
		return
	}
	st, err := os.Stat(real)
	if err != nil || !st.IsDir() {
		errBody(c, http.StatusBadRequest, "bad_request", "扫描根须为已存在目录", nil)
		return
	}
	if real != abs {
		errBody(c, http.StatusBadRequest, "bad_request", "路径含软链（软链逃逸拒绝）——请登记规范化后的真实路径",
			gin.H{"given": abs, "resolved": real})
		return
	}
	row, err := s.DB.CreateMibScanRoot(real, strings.TrimSpace(req.Label), 1, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			errBody(c, http.StatusConflict, "conflict", "该路径已登记过扫描根", gin.H{"path": real})
			return
		}
		errBody(c, http.StatusUnprocessableEntity, "invalid_scan_root", err.Error(), nil)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": row, "generated_at": nowMs(),
		"note": "登记成功（白名单制）：扫描只读、两段式入库；源目录请保持只读（平台承诺零改动，护栏防软链逃逸）"})
}

// scanTaskPayload mib-scan 任务 payload。
type scanTaskPayload struct {
	Phase      string `json:"phase"` // scan|confirm
	ScanRootID int64  `json:"scan_root_id"`
	Path       string `json:"path"`
	Label      string `json:"label"`
}

// runScanTask 扫描/确认任务化执行：tasks 行（kind=mib-scan）+ 进度事件（SSE 通道 GET /api/tasks/:id/events 消费）。
// 任务同步执行（扫描/编译为本地文件操作，量级受护栏约束）；事件流供任务中心与前端进度展示。
func (s *Server) runScanTask(c *gin.Context, root *model.MibScanRoot, phase string, actor repo.AuditActor, fn func(taskID int64) (any, int, error)) {
	payload, _ := json.Marshal(scanTaskPayload{Phase: phase, ScanRootID: root.ID, Path: root.Path, Label: root.Label})
	taskID, err := s.DB.CreateSimpleTask(model.TaskKindMibScan, "MIB 扫描任务（"+phase+"："+root.Label+"）", payload, actor)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", "任务行建立失败: "+err.Error(), nil)
		return
	}
	res, code, fnErr := fn(taskID)
	if fnErr != nil {
		_ = s.DB.CompleteSimpleTask(taskID, model.TaskStatusFailed, nil, fnErr.Error())
		errBody(c, code, "scan_failed", fnErr.Error(), nil)
		return
	}
	_ = s.DB.CompleteSimpleTask(taskID, model.TaskStatusSucceeded, res, "")
	c.JSON(http.StatusOK, gin.H{"data": res, "task_id": taskID, "generated_at": nowMs(),
		"note": "任务化（kind=mib-scan）：任务行+事件经 GET /api/tasks/:id/events（SSE 通道，Last-Event-ID 续拉）；扫描只出预览不入库，入库须 confirm（两段式）"})
}

// handleRunMibScan POST /api/mib-scans —— 扫描任务（候选+sha256 diff 预览+staging 登记；不编译不入库）。
func (s *Server) handleRunMibScan(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req struct {
		ScanRootID int64 `json:"scan_root_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "body 解析失败: "+err.Error(), nil)
		return
	}
	root, err := s.DB.GetMibScanRoot(req.ScanRootID)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if root == nil {
		errBody(c, http.StatusNotFound, "not_found", "扫描根不存在（须先登记）", gin.H{"scan_root_id": req.ScanRootID})
		return
	}
	s.runScanTask(c, root, "scan", repo.AuditActor{ID: &u.ID, Name: u.Username}, func(taskID int64) (any, int, error) {
		res, err := s.MibLib.RunScan(root, repo.AuditActor{ID: &u.ID, Name: u.Username})
		if err != nil {
			return nil, http.StatusUnprocessableEntity, err
		}
		return res, 0, nil
	})
}

// handleConfirmMibScan POST /api/mib-scans/confirm —— 确认入库（两段式第二段）。
func (s *Server) handleConfirmMibScan(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req struct {
		ScanRootID       int64             `json:"scan_root_id"`
		Only             []string          `json:"only"`              // 候选键白名单（空=全部）
		VersionOverrides map[string]string `json:"version_overrides"` // 候选键→指定版本（人裁决）
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "body 解析失败: "+err.Error(), nil)
		return
	}
	root, err := s.DB.GetMibScanRoot(req.ScanRootID)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if root == nil {
		errBody(c, http.StatusNotFound, "not_found", "扫描根不存在", gin.H{"scan_root_id": req.ScanRootID})
		return
	}
	only := map[string]bool{}
	for _, k := range req.Only {
		only[k] = true
	}
	s.runScanTask(c, root, "confirm", repo.AuditActor{ID: &u.ID, Name: u.Username}, func(taskID int64) (any, int, error) {
		outcomes, res, err := s.MibLib.ConfirmIngest(root, only, req.VersionOverrides, repo.AuditActor{ID: &u.ID, Name: u.Username})
		if err != nil {
			return nil, http.StatusUnprocessableEntity, err
		}
		return gin.H{"outcomes": outcomes, "scan": res}, 0, nil
	})
}

// handleGetMibPackage GET /api/mib-packages/:id —— 包详情（含逐文件解析状态与缺口明细）。
func (s *Server) handleGetMibPackage(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "id 非法", nil)
		return
	}
	p, err := s.DB.GetMibPackage(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if p == nil {
		errBody(c, http.StatusNotFound, "not_found", "包不存在", gin.H{"id": id})
		return
	}
	files, err := s.DB.ListMibFiles(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	manifestState := "absent" // absent|present|verified|mismatch（受管库包才有 manifest）
	if p.FolderPath != nil && strings.Contains(*p.FolderPath, "/"+miblib.ZoneLibrary+"/") {
		if m, merr := miblib.ReadManifest(*p.FolderPath); merr == nil {
			_, problems := miblib.VerifyManifest(*p.FolderPath, m)
			if len(problems) == 0 {
				manifestState = "verified"
			} else {
				manifestState = "mismatch"
			}
		} else if os.IsNotExist(merr) {
			manifestState = "absent"
		} else {
			manifestState = "present"
		}
	}
	dataTime, _ := s.DB.TableDataTime("mib_packages", "mib_files")
	c.JSON(http.StatusOK, gin.H{"data": p, "files": files, "manifest_state": manifestState,
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "files=逐文件解析状态（L3 层）；manifest_state=受管库对账态（verified=账实一致）；失败明细见 files[].error_detail 与 compile_error"})
}

// handlePatchMibPackage PATCH /api/mib-packages/:id —— 启停（operator/admin；只改登记状态）。
func (s *Server) handlePatchMibPackage(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "id 非法", nil)
		return
	}
	var req struct {
		Enabled *int `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Enabled == nil {
		errBody(c, http.StatusBadRequest, "bad_request", "enabled 必填（0|1）", nil)
		return
	}
	row, err := s.DB.ToggleMibPackage(id, *req.Enabled, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		if err.Error() == "sql: no rows in result set" {
			errBody(c, http.StatusNotFound, "not_found", "包不存在", gin.H{"id": id})
			return
		}
		errBody(c, http.StatusUnprocessableEntity, "invalid_request", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": row, "generated_at": nowMs(),
		"note": "启停只改登记状态；停用包对 OID 树与生成引擎不可见（禁带病+禁越权投影，change-017 定版 5）"})
}

// handleImportMibZip POST /api/mib-packages/import —— zip 品牌包导入（multipart：file=zip；
// name/version/brand 可选——name 缺省取 zip 名，version 缺省取 zip 名 @ 后段，brand=声明厂商归一）。
func (s *Server) handleImportMibZip(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	fh, err := c.FormFile("file")
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "file 必填（zip 品牌包）", nil)
		return
	}
	if !strings.EqualFold(filepath.Ext(fh.Filename), ".zip") {
		errBody(c, http.StatusBadRequest, "bad_request", "只收 .zip（品牌包形态；散文件走 POST /api/mib-packages）", gin.H{"got": fh.Filename})
		return
	}
	name := strings.TrimSpace(c.PostForm("name"))
	if name == "" {
		name, _ = miblib.DirNameToNameVersion(strings.TrimSuffix(fh.Filename, filepath.Ext(fh.Filename)))
	}
	if miblib.SafeDirName(name) == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "包名净化后为空（含路径分隔或非法字符）", gin.H{"name": name})
		return
	}
	version := strings.TrimSpace(c.PostForm("version"))
	brand := strings.TrimSpace(c.PostForm("brand"))
	// 上传 zip 先落 quarantine（原件留痕；解包在服务内做 zip-slip 防护）
	qpath := filepath.Join(s.MibsRoot, miblib.ZoneQuarantine, "import-"+miblib.NewRunID()+"-"+miblib.SafeDirNameOr(filepath.Base(fh.Filename), "pkg.zip"))
	if err := c.SaveUploadedFile(fh, qpath); err != nil {
		errBody(c, http.StatusInternalServerError, "io_error", "zip 落盘失败: "+err.Error(), nil)
		return
	}
	oc, err := s.MibLib.ImportZip(qpath, brand, name, version, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "import_failed", err.Error(), nil)
		return
	}
	status := http.StatusCreated
	if oc.Status != "ingested" {
		status = http.StatusUnprocessableEntity // 坏包/冲突/校验未过：如实 422（留痕行已在）
	}
	c.JSON(status, gin.H{"data": oc, "generated_at": nowMs(),
		"note": "zip 导入口径（change-017 定版 6）：解压 quarantine→逐文件核验（可解析+企业号段归属）→library；坏包整包拒绝留痕（原件与 DB 行均在 quarantine 侧）"})
}
