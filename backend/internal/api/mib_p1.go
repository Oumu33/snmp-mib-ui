// mib_p1.go —— MIB 库域 P1 端点（change-017 P1 三件之代码件，change017-leftover-20261104）：
//
//	GET /api/oid-tree/children?module=&oid=   OID 树懒加载（单层子节点；模块闸门与 /api/oid-tree 同口径）
//	DELETE /api/mib-packages/:id              包删除（带引用检查：baselines 直引或 oid_selections 来源留痕指向该包 → 409）
//
// 独立新文件落位（api/mib.go 携 fulltest-mib 线修复记录 #2 在途改动，本线零触碰）。
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// mibPkgDirRemove 版本目录删档执行器（包级变量仅作单测失败注入位；生产恒为 os.RemoveAll）。
var mibPkgDirRemove = os.RemoveAll

// handleOIDTreeChildren GET /api/oid-tree/children?module=&oid=
// 懒加载契约（SPEC 6.2.8）：返回 module 下 oid 节点的直接子节点数组（oid 省略=模块根节点列表）；
// 节点结构与 /api/oid-tree 同构；模块闸门同口径（只投影 verified+enabled 包+预设种子，失败/停用包 404）。
func (s *Server) handleOIDTreeChildren(c *gin.Context) {
	modName := c.Query("module")
	if modName == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "module 必填", nil)
		return
	}
	dataTime, _ := s.DB.TableDataTime("mib_packages", "oid_selections")
	// 模块清单权威与 /api/oid-tree 同源（verified+enabled 包 + 预设种子）
	pkgs, err := s.DB.ListMibPackages(model.MibCompileVerified, "", "")
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	allowed := map[string]bool{}
	for _, p := range pkgs {
		if p.FilePath == nil || p.Enabled == 0 {
			continue
		}
		names, err := s.MIB.PackageModules(*p.FilePath)
		if err != nil {
			continue
		}
		for _, n := range names {
			allowed[n] = true
		}
	}
	presetNames, _ := s.MIB.PresetModules()
	for _, n := range presetNames {
		allowed[n] = true
	}
	if !allowed[modName] {
		errBody(c, http.StatusNotFound, "not_found", "模块不存在、未通过编译校验或包已停用（失败/停用包对 OID 树不可见）", gin.H{"module": modName})
		return
	}
	oidPath := c.Query("oid")
	nodes, err := s.MIB.Children(modName, oidPath)
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_reference", "子节点解析失败: "+err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"module": modName, "oid": oidPath, "nodes": nodes},
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "懒加载单层子节点（SPEC 6.2.8）；节点结构与 /api/oid-tree 同构；黑名单/勾选叠加不在本端点（整树端点负责）"})
}

// handleDeleteMibPackage DELETE /api/mib-packages/:id
// 包删除（SPEC 6.2.8）：行+受管库版本目录删档；带引用检查——
// ① mib_firmware_baselines.mib_package_id 直引；② oid_selections 行 source_ref 登记指向该包版本目录名（来源留痕）。
// 命中任一引用 → 409（明细带引用方清单，禁硬删）；未引用 → 200 删除并审计（mib_package_delete）。
// 失败留痕（HOST-R3-2 缺口24）：folder_path 在册而目录未能删档时落 mib_package_delete_dir_fail 审计（result=failed）。
func (s *Server) handleDeleteMibPackage(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "id 非法", nil)
		return
	}
	pkg, err := s.DB.GetMibPackage(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if pkg == nil {
		errBody(c, http.StatusNotFound, "not_found", "MIB 包不存在", gin.H{"id": id})
		return
	}
	refs, err := s.DB.MibPackageReferences(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if len(refs) > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": gin.H{"code": "referenced", "message": "MIB 包被引用，禁硬删（409）——先解除引用（基线改挂/勾选来源改登记）再删"},
			"data": gin.H{"id": id, "name": pkg.Name, "references": refs}, "generated_at": nowMs()})
		return
	}
	if err := s.DB.DeleteMibPackage(id, repo.AuditActor{ID: &u.ID, Name: u.Username}); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	// 受管库版本目录删档（change-017 定版 4「入库即冻结」的删除侧）：目录须真实落在 MibsRoot
	// 内（Abs 双侧规范化+分隔符前缀护栏，防任意路径删除）；删除失败不回滚账面（行已删、目录
	// 残留显形为孤儿目录，运维侧清），目录缺失照常成功（幂等）。
	// 失败留痕（HOST-R3-2 缺口24）：凡 folder_path 在册而目录未能删档（护栏拦截/删档失败/
	// MibsRoot 未配置），必落 mib_package_delete_dir_fail 审计行（result=failed，明细带
	// folder_path+reason），账面-磁盘分歧运维可查，禁静默孤儿目录。
	dirRemoved := false
	dirFailReason := ""
	switch {
	case pkg.FolderPath == nil || *pkg.FolderPath == "":
		// 无版本目录登记（历史行/极老资产形态）：无删档面，无留痕需要
	case s.MibsRoot == "":
		dirFailReason = "MibsRoot 未配置，删档跳过"
	default:
		abs, err1 := filepath.Abs(*pkg.FolderPath)
		root, err2 := filepath.Abs(s.MibsRoot)
		switch {
		case err1 != nil || err2 != nil:
			dirFailReason = "路径规范化失败（folder_path/MibsRoot Abs 异常）"
		case abs == root:
			dirFailReason = "护栏拦截：folder_path 指向 MibsRoot 本身"
		case !strings.HasPrefix(abs, root+string(os.PathSeparator)):
			dirFailReason = "护栏拦截：版本目录不在 MibsRoot 内（folder_path 异常，疑非受管库路径）"
		default:
			if err := mibPkgDirRemove(abs); err != nil {
				dirFailReason = "目录删档失败: " + err.Error()
			} else {
				dirRemoved = true
			}
		}
	}
	if dirFailReason != "" {
		traceDetail, _ := json.Marshal(map[string]any{"id": id, "name": pkg.Name,
			"folder_path": pkg.FolderPath, "reason": dirFailReason})
		if aerr := s.DB.AppendAudit(repo.AuditEntry{
			ActorID: &u.ID, ActorName: u.Username, Action: model.AuditActionMibPackageDeleteDirFail,
			TargetType: model.AuditTargetMibPackage, TargetID: fmt.Sprintf("mib-package:%d", id),
			Result: model.AuditResultFailed, ErrorClass: "dir_remove_unresolved", Detail: traceDetail,
		}); aerr != nil {
			// 留痕写入失败不掩盖主删除结果（200 已成立），但响应显形，禁双静默
			c.JSON(http.StatusOK, gin.H{"data": gin.H{"deleted": true, "id": id, "name": pkg.Name, "dir_removed": false, "dir_fail_reason": dirFailReason}, "generated_at": nowMs(),
				"note": "行+mib_files 级联删除已落账；目录未能删档且失败留痕写入失败（" + aerr.Error() + "）——运维必查"})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"deleted": true, "id": id, "name": pkg.Name, "dir_removed": dirRemoved}, "generated_at": nowMs(),
		"note": "行+mib_files 级联+受管库版本目录删档；mib_package_delete 审计落账（change-017 P1，SPEC 6.2.8）"})
}
