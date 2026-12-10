// mib.go —— MIB 包登记写路径（A1；编译校验结果随行落库，三项全过才 verified）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"

	"mibui-fusion/backend/internal/model"
)

const mibPkgCols = `id,vendor,name,version,file_path,compile_status,compile_error,oid_count,source,applicable_models,applicable_firmware,uploaded_by,created_at,enabled,origin,brand_key,folder_path,content_hash`

func scanMibPkg(scan func(...any) error) (*model.MibPackage, error) {
	var p model.MibPackage
	var version, filePath, source, models, firmware, folderPath, contentHash sql.NullString
	var compileError sql.NullString
	var oidCount sql.NullInt64
	err := scan(&p.ID, &p.Vendor, &p.Name, &version, &filePath, &p.CompileStatus, &compileError, &oidCount,
		&source, &models, &firmware, &p.UploadedBy, &p.CreatedAt, &p.Enabled, &p.Origin, &p.BrandKey,
		&folderPath, &contentHash)
	if err != nil {
		return nil, err
	}
	if version.Valid {
		p.Version = &version.String
	}
	if filePath.Valid {
		p.FilePath = &filePath.String
	}
	if compileError.Valid && compileError.String != "" && compileError.String != "null" {
		p.CompileError = json.RawMessage(compileError.String)
	}
	if oidCount.Valid {
		p.OIDCount = &oidCount.Int64
	}
	if source.Valid {
		p.Source = &source.String
	}
	if models.Valid {
		p.ApplicableModels = &models.String
	}
	if firmware.Valid {
		p.ApplicableFirmware = &firmware.String
	}
	if folderPath.Valid {
		p.FolderPath = &folderPath.String
	}
	if contentHash.Valid {
		p.ContentHash = &contentHash.String
	}
	return &p, nil
}

// CreateMibPackageWithAudit 登记 MIB 包（编译结果=先行实测产物；失败包 compile_error 带逐条明细入库）。
// change-017：包唯一键 (brand_key,name,version) 撞键以 SQLite UNIQUE 错误上抛（同键内容变更出新版本行由调用方裁决版本号后再入库）。
func (d *DB) CreateMibPackageWithAudit(p model.MibPackage, actor AuditActor) (*model.MibPackage, error) {
	if p.Vendor == "" || p.Name == "" {
		return nil, fmt.Errorf("vendor 与 name 必填")
	}
	if p.CompileStatus != model.MibCompileVerified && p.CompileStatus != model.MibCompileFailed {
		return nil, fmt.Errorf("compile_status 只许 verified|failed（编译校验先行，禁未验登记）")
	}
	err := d.Write(func(tx *sql.Tx) error {
		var actorID any
		if actor.ID != nil {
			actorID = *actor.ID
		}
		var ce any
		if len(p.CompileError) > 0 {
			ce = string(p.CompileError)
		}
		if p.Enabled == 0 {
			p.Enabled = 1 // 默认启用（登记即启用；启停只经 PATCH 改）
		}
		if p.Origin == "" {
			p.Origin = model.MibOriginUpload
		}
		if p.BrandKey == "" {
			p.BrandKey = model.MibBrandUnclassified
		}
		res, err := tx.Exec(`INSERT INTO mib_packages(vendor,name,version,file_path,compile_status,compile_error,oid_count,source,applicable_models,applicable_firmware,uploaded_by,created_at,enabled,origin,brand_key,folder_path,content_hash)
		    VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			p.Vendor, p.Name, p.Version, p.FilePath, p.CompileStatus, ce, p.OIDCount, p.Source,
			p.ApplicableModels, p.ApplicableFirmware, actorID, now(), p.Enabled, p.Origin, p.BrandKey,
			p.FolderPath, p.ContentHash)
		if err != nil {
			return fmt.Errorf("登记 MIB 包 %s: %w", p.Name, err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"name": p.Name, "vendor": p.Vendor, "version": p.Version,
			"compile_status": p.CompileStatus, "oid_count": p.OIDCount, "source": p.Source,
			"origin": p.Origin, "brand_key": p.BrandKey, "folder_path": p.FolderPath, "content_hash": p.ContentHash,
			"note": "三项编译校验（语法/IMPORTS 完整性/对象定义可解析）；失败包对 OID 树不可见（禁带病入库供 OID 树与生成引擎使用）；品牌归属以企业号段核验为准（change-017）"})
		if err := appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionMibPackageCreate,
			TargetType: model.AuditTargetMibPackage, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		}); err != nil {
			return err
		}
		p.ID = id
		p.CreatedAt = now()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// CreateMibPackageWithFiles 包登记+文件行同事务落库（入库原子性：包行与逐文件行一次写全，禁半截账）。
func (d *DB) CreateMibPackageWithFiles(p model.MibPackage, files []model.MibFile, actor AuditActor) (*model.MibPackage, error) {
	row, err := d.CreateMibPackageWithAudit(p, actor)
	if err != nil {
		return nil, err
	}
	err = d.Write(func(tx *sql.Tx) error {
		return ReplaceMibFilesTx(tx, row.ID, files, now())
	})
	if err != nil {
		return nil, err
	}
	return row, nil
}

// GetMibPackageByKey 包唯一键回读（brand_key,name,version；version 空串=无版本行）。
func (d *DB) GetMibPackageByKey(brandKey, name, version string) (*model.MibPackage, error) {
	row := d.QueryRow(`SELECT `+mibPkgCols+` FROM mib_packages WHERE brand_key=? AND name=? AND IFNULL(version,'')=?`, brandKey, name, version)
	p, err := scanMibPkg(row.Scan)
	if err == sql.ErrNoRows {
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

// ListMibPackages 包清单（compile_status / brand_key / q 模糊过滤可选；q 匹配 name/version/vendor/brand_key）。
func (d *DB) ListMibPackages(status, brandKey, q string) ([]model.MibPackage, error) {
	qry := `SELECT ` + mibPkgCols + ` FROM mib_packages WHERE 1=1`
	args := []any{}
	if status != "" {
		qry += ` AND compile_status=?`
		args = append(args, status)
	}
	if brandKey != "" {
		qry += ` AND brand_key=?`
		args = append(args, brandKey)
	}
	if q != "" {
		like := "%" + q + "%"
		qry += ` AND (name LIKE ? OR IFNULL(version,'') LIKE ? OR vendor LIKE ? OR brand_key LIKE ?)`
		args = append(args, like, like, like, like)
	}
	qry += ` ORDER BY brand_key, name, IFNULL(version,''), id`
	rows, err := d.Query(qry, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.MibPackage{}
	for rows.Next() {
		p, err := scanMibPkg(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// BrandCounts 品牌分类树 L1 聚合（change-017 定版 1：品牌→版本包→文件→OID 四层的第一层计数）。
type MibBrandCount struct {
	BrandKey     string `json:"brand_key"`
	Packages     int    `json:"packages"`
	Verified     int    `json:"verified"`
	Files        int    `json:"files"`
	OIDs         int64  `json:"oids"`
	UnparsedOIDs int64  `json:"unparsed_oids"` // 校验未过包的 compile 明细条数（缺口显形）
}

func (d *DB) MibBrandCounts() ([]MibBrandCount, error) {
	rows, err := d.Query(`SELECT p.brand_key,
	      COUNT(*) AS packages,
	      SUM(CASE WHEN p.compile_status='verified' THEN 1 ELSE 0 END) AS verified,
	      COALESCE((SELECT COUNT(*) FROM mib_files f WHERE f.package_id IN (SELECT id FROM mib_packages p2 WHERE p2.brand_key=p.brand_key)),0) AS files,
	      COALESCE(SUM(CASE WHEN p.compile_status='verified' THEN p.oid_count ELSE 0 END),0) AS oids,
	      COALESCE(SUM(CASE WHEN p.compile_status!='verified' THEN 1 ELSE 0 END),0) AS unparsed_oids
	    FROM mib_packages p GROUP BY p.brand_key ORDER BY p.brand_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MibBrandCount{}
	for rows.Next() {
		var b MibBrandCount
		if err := rows.Scan(&b.BrandKey, &b.Packages, &b.Verified, &b.Files, &b.OIDs, &b.UnparsedOIDs); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ToggleMibPackage 启停（PATCH；只改登记状态不触发任何编译/下发动作；留审计）。
func (d *DB) ToggleMibPackage(id int64, enabled int, actor AuditActor) (*model.MibPackage, error) {
	if enabled != 0 && enabled != 1 {
		return nil, fmt.Errorf("enabled 只许 0|1")
	}
	var out *model.MibPackage
	err := d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE mib_packages SET enabled=? WHERE id=?`, enabled, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		detail, _ := json.Marshal(map[string]any{"enabled": enabled, "note": "启停只改登记状态；停用包对 OID 树与生成引擎不可见（change-017 定版 5）"})
		if err := appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionMibPackageToggle,
			TargetType: model.AuditTargetMibPackage, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out, err = d.GetMibPackage(id)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ReplaceMibFilesTx 事务内重写包的文件行（入库/隔离留痕一次性落全：先删后插保证与磁盘目录对账一致）。
func ReplaceMibFilesTx(tx *sql.Tx, packageID int64, files []model.MibFile, createdAt int64) error {
	if _, err := tx.Exec(`DELETE FROM mib_files WHERE package_id=?`, packageID); err != nil {
		return err
	}
	for i := range files {
		f := files[i]
		f.PackageID = packageID
		f.CreatedAt = createdAt
		var modName, originPath any
		if f.ModuleName != nil {
			modName = *f.ModuleName
		}
		if f.OriginPath != nil {
			originPath = *f.OriginPath
		}
		var ed any
		if len(f.ErrorDetail) > 0 {
			ed = string(f.ErrorDetail)
		}
		if _, err := tx.Exec(`INSERT INTO mib_files(package_id,file_name,module_name,sha256,size_bytes,parse_status,error_detail,origin_path,created_at)
		    VALUES(?,?,?,?,?,?,?,?,?)`, f.PackageID, f.FileName, modName, f.Sha256, f.SizeBytes, f.ParseStatus, ed, originPath, f.CreatedAt); err != nil {
			return fmt.Errorf("登记文件行 %s: %w", f.FileName, err)
		}
	}
	return nil
}

// ListMibFiles 包下文件行（L3 列表；parse_status=failed 的 error_detail 随行）。
func (d *DB) ListMibFiles(packageID int64) ([]model.MibFile, error) {
	rows, err := d.Query(`SELECT id,package_id,file_name,module_name,sha256,size_bytes,parse_status,error_detail,origin_path,created_at
	    FROM mib_files WHERE package_id=? ORDER BY file_name`, packageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.MibFile{}
	for rows.Next() {
		var f model.MibFile
		var modName, originPath, errDetail sql.NullString
		if err := rows.Scan(&f.ID, &f.PackageID, &f.FileName, &modName, &f.Sha256, &f.SizeBytes, &f.ParseStatus, &errDetail, &originPath, &f.CreatedAt); err != nil {
			return nil, err
		}
		if modName.Valid {
			f.ModuleName = &modName.String
		}
		if originPath.Valid {
			f.OriginPath = &originPath.String
		}
		if errDetail.Valid && errDetail.String != "" && errDetail.String != "null" {
			f.ErrorDetail = json.RawMessage(errDetail.String)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetMibFileByPackageAndName 单文件行回读（入库幂等判定用）。
func (d *DB) GetMibFileByPackageAndName(packageID int64, fileName string) (*model.MibFile, error) {
	rows, err := d.Query(`SELECT id,package_id,file_name,module_name,sha256,size_bytes,parse_status,error_detail,origin_path,created_at
	    FROM mib_files WHERE package_id=? AND file_name=?`, packageID, fileName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var f model.MibFile
	var modName, originPath, errDetail sql.NullString
	if err := rows.Scan(&f.ID, &f.PackageID, &f.FileName, &modName, &f.Sha256, &f.SizeBytes, &f.ParseStatus, &errDetail, &originPath, &f.CreatedAt); err != nil {
		return nil, err
	}
	if modName.Valid {
		f.ModuleName = &modName.String
	}
	if originPath.Valid {
		f.OriginPath = &originPath.String
	}
	if errDetail.Valid && errDetail.String != "" && errDetail.String != "null" {
		f.ErrorDetail = json.RawMessage(errDetail.String)
	}
	return &f, nil
}

// ---- 扫描根登记（change-017 定版 3：白名单制，仅 admin 登记；路径登记时规范化）----

// CreateMibScanRoot 登记扫描根（path 须已规范化绝对路径——调用方负责 Abs+EvalSymlinks 与存在性校验）。
func (d *DB) CreateMibScanRoot(path, label string, enabled int, actor AuditActor) (*model.MibScanRoot, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("扫描根只许绝对路径")
	}
	if label == "" {
		return nil, fmt.Errorf("label 必填")
	}
	if enabled != 0 && enabled != 1 {
		return nil, fmt.Errorf("enabled 只许 0|1")
	}
	var out model.MibScanRoot
	err := d.Write(func(tx *sql.Tx) error {
		var actorID any
		if actor.ID != nil {
			actorID = *actor.ID
		}
		res, err := tx.Exec(`INSERT INTO mib_scan_roots(path,label,enabled,registered_by,created_at) VALUES(?,?,?,?,?)`,
			path, label, enabled, actorID, now())
		if err != nil {
			return fmt.Errorf("登记扫描根: %w", err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"path": path, "label": label, "enabled": enabled,
			"note": "扫描根登记制（change-017 定版 3）：白名单、只读、两段式入库；穿越与软链逃逸扫描时拒绝并审计"})
		if err := appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionMibScanRootReg,
			TargetType: model.AuditTargetMibScanRoot, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		}); err != nil {
			return err
		}
		out = model.MibScanRoot{ID: id, Path: path, Label: label, Enabled: enabled, RegisteredBy: actor.ID, CreatedAt: now()}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ListMibScanRoots 扫描根清单。
func (d *DB) ListMibScanRoots() ([]model.MibScanRoot, error) {
	rows, err := d.Query(`SELECT id,path,label,enabled,registered_by,last_scan_at,created_at FROM mib_scan_roots ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.MibScanRoot{}
	for rows.Next() {
		var r model.MibScanRoot
		var regBy, lastScan sql.NullInt64
		if err := rows.Scan(&r.ID, &r.Path, &r.Label, &r.Enabled, &regBy, &lastScan, &r.CreatedAt); err != nil {
			return nil, err
		}
		if regBy.Valid {
			v := regBy.Int64
			r.RegisteredBy = &v
		}
		if lastScan.Valid {
			v := lastScan.Int64
			r.LastScanAt = &v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetMibScanRoot 单根回读。
func (d *DB) GetMibScanRoot(id int64) (*model.MibScanRoot, error) {
	rows, err := d.Query(`SELECT id,path,label,enabled,registered_by,last_scan_at,created_at FROM mib_scan_roots WHERE id=?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var r model.MibScanRoot
	var regBy, lastScan sql.NullInt64
	if err := rows.Scan(&r.ID, &r.Path, &r.Label, &r.Enabled, &regBy, &lastScan, &r.CreatedAt); err != nil {
		return nil, err
	}
	if regBy.Valid {
		v := regBy.Int64
		r.RegisteredBy = &v
	}
	if lastScan.Valid {
		v := lastScan.Int64
		r.LastScanAt = &v
	}
	return &r, nil
}

// TouchMibScanRoot 扫描完成回写 last_scan_at。
func (d *DB) TouchMibScanRoot(id int64, ts int64) error {
	return d.Write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE mib_scan_roots SET last_scan_at=? WHERE id=?`, ts, id)
		return err
	})
}

// GetMibPackage 单包回读。
func (d *DB) GetMibPackage(id int64) (*model.MibPackage, error) {
	row := d.QueryRow(`SELECT `+mibPkgCols+` FROM mib_packages WHERE id=?`, id)
	p, err := scanMibPkg(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

// MibPackageReferences 包引用检查（change-017 P1 包删除；SPEC 6.2.8）：
// ① mib_firmware_baselines.mib_package_id 直引；② oid_selections 行 source_ref 登记指向该包版本目录名。
// 返回引用方清单（空=可删）。
func (d *DB) MibPackageReferences(id int64) ([]string, error) {
	refs := []string{}
	var nb int
	if err := d.QueryRow(`SELECT COUNT(*) FROM mib_firmware_baselines WHERE mib_package_id=?`, id).Scan(&nb); err != nil {
		return nil, err
	}
	if nb > 0 {
		refs = append(refs, fmt.Sprintf("mib_firmware_baselines×%d（mib_package_id 直引）", nb))
	}
	pkg, err := d.GetMibPackage(id)
	if err != nil {
		return nil, err
	}
	if pkg != nil && pkg.FolderPath != nil && *pkg.FolderPath != "" {
		base := filepath.Base(*pkg.FolderPath)
		var ns int
		if err := d.QueryRow(`SELECT COUNT(*) FROM oid_selections WHERE source_ref LIKE ?`, "%"+base+"%").Scan(&ns); err != nil {
			return nil, err
		}
		if ns > 0 {
			refs = append(refs, fmt.Sprintf("oid_selections×%d（source_ref 留痕指向版本目录 %s）", ns, base))
		}
	}
	return refs, nil
}

// DeleteMibPackage 包删除（mib_files 级联+行删除+审计同事务；引用复查防 TOCTOU）。
// 受管库版本目录磁盘删档由调用方（api 层）执行——本函数只管账。
func (d *DB) DeleteMibPackage(id int64, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		// 事务内引用复核（防读后他事务新增引用）
		var nb int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM mib_firmware_baselines WHERE mib_package_id=?`, id).Scan(&nb); err != nil {
			return err
		}
		if nb > 0 {
			return fmt.Errorf("被 mib_firmware_baselines×%d 引用，禁删（409 referenced）", nb)
		}
		var name, folderPath sql.NullString
		if err := tx.QueryRow(`SELECT name,folder_path FROM mib_packages WHERE id=?`, id).Scan(&name, &folderPath); err != nil {
			if err == sql.ErrNoRows {
				return fmt.Errorf("MIB 包不存在: %d", id)
			}
			return err
		}
		if folderPath.Valid && folderPath.String != "" {
			var ns int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM oid_selections WHERE source_ref LIKE ?`, "%"+filepath.Base(folderPath.String)+"%").Scan(&ns); err != nil {
				return err
			}
			if ns > 0 {
				return fmt.Errorf("被 oid_selections×%d（source_ref 指向 %s）引用，禁删（409 referenced）", ns, filepath.Base(folderPath.String))
			}
		}
		if _, err := tx.Exec(`DELETE FROM mib_files WHERE package_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM mib_packages WHERE id=?`, id); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"id": id, "name": name.String,
			"folder_path": folderPath.String, "cascade_files": "mib_files 随包级联删除"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionMibPackageDelete,
			TargetType: model.AuditTargetMibPackage, TargetID: fmt.Sprintf("mib-package:%d", id), Detail: detail,
		})
	})
}
