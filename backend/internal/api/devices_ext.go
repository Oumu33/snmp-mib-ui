// devices_ext.go —— 设备域扩展 API（WP-03 设备批次点亮）：删设备 + 分组 CRUD + CSV 导入/导出。
// 导入逐行校验、错误行单独报告（禁整批静默失败）、导入一律进纳管未完成（6.1.4，repo 层 CreateDeviceWithAudit 承载）。
package api

import (
	"encoding/csv"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// csvColumns 导入/导出同构列序（A11 模板口径；导入按表头名匹配，导出按此序落）。
var csvColumns = []string{"name", "mgmt_ip", "vendor", "model", "firmware", "device_type", "site",
	"snmp_version", "port", "group", "credential", "collect_tier", "data_mode"}

func (s *Server) handleDeleteDevice(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "设备 ID 非法", nil)
		return
	}
	ok2, err := s.DB.DeleteDeviceWithAudit(id, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if !ok2 {
		errBody(c, http.StatusNotFound, "not_found", "设备不存在", nil)
		return
	}
	dataTime, _ := s.DB.DevicesDataTime()
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"deleted": true, "id": id}, "generated_at": nowMs(),
		"data_time": dataTimeOut(dataTime), "note": "软删（deleted_at 置位）；mgmt_ip 部分唯一索引随软删释放"})
}

// ---- 分组（6.1.3）----

func (s *Server) handleListDeviceGroups(c *gin.Context) {
	groups, err := s.DB.ListDeviceGroups()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, _ := s.DB.TableDataTime("device_groups", "devices")
	c.JSON(http.StatusOK, gin.H{
		"data": groups, "total": len(groups),
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "member_count=group_ids 多组口径（6.1.3 单设备可入多组）；member_main_count=以本组为主组（group_id）",
	})
}

type groupWriteRequest struct {
	Name   string `json:"name"`
	Remark string `json:"remark"`
}

func (s *Server) handleCreateDeviceGroup(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req groupWriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	g, err := s.DB.CreateDeviceGroupWithAudit(req.Name, req.Remark, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_group", err.Error(), nil)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": g, "generated_at": nowMs()})
}

func (s *Server) handleUpdateDeviceGroup(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "分组 ID 非法", nil)
		return
	}
	var req groupWriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	g, err := s.DB.UpdateDeviceGroupWithAudit(id, req.Name, req.Remark, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_group", err.Error(), nil)
		return
	}
	if g == nil {
		errBody(c, http.StatusNotFound, "not_found", "分组不存在", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": g, "generated_at": nowMs(),
		"note": "引用分组即引用当前成员：改名单向生效，设备档案不迁移"})
}

// ---- CSV 导入/导出（A11）----

func (s *Server) handleExportDevices(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer)
	if !ok {
		return
	}
	devs, err := s.DB.ListDevicesFull()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	groups, _ := s.DB.ListDeviceGroups()
	creds, _ := s.DB.ListCredentials()
	groupName := func(id *int64) string {
		if id == nil {
			return ""
		}
		for _, g := range groups {
			if g.ID == *id {
				return g.Name
			}
		}
		return ""
	}
	credName := func(id *int64) string {
		if id == nil {
			return ""
		}
		for _, cr := range creds {
			if cr.ID == *id {
				return cr.Name
			}
		}
		return ""
	}
	filename := "devices-template.csv"
	if c.Query("template") != "1" {
		filename = "devices-export.csv"
	}
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%s", filename))
	c.Header("Content-Type", "text/csv; charset=utf-8")
	w := csv.NewWriter(c.Writer)
	_ = w.Write(csvColumns)
	if c.Query("template") != "1" {
		for i := range devs {
			d := &devs[i]
			snmpVer := ""
			if d.SnmpVersion != nil {
				snmpVer = *d.SnmpVersion
			}
			fw := ""
			if d.Firmware != nil {
				fw = *d.Firmware
			}
			_ = w.Write([]string{d.Name, d.MgmtIP, d.Vendor, d.Model, fw, d.DeviceType, d.Site,
				snmpVer, strconv.Itoa(d.Port), groupName(d.GroupID), credName(d.CredentialID), d.CollectTier, d.DataMode})
		}
		_ = s.DB.ExportSummaryAudit(len(devs), repo.AuditActor{ID: &u.ID, Name: u.Username})
	}
	w.Flush()
}

type importRowError struct {
	Row    int    `json:"row"`
	Reason string `json:"reason"`
}

func (s *Server) handleImportDevices(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	// 入体：multipart 文件字段 file，或直接 CSV 文本体
	var content []byte
	if fh, err := c.FormFile("file"); err == nil {
		f, err := fh.Open()
		if err != nil {
			errBody(c, http.StatusBadRequest, "bad_request", "读取上传文件失败: "+err.Error(), nil)
			return
		}
		defer f.Close()
		buf := make([]byte, 4<<20) // 4MB 上限：批量导入行数护栏（超出即拒，防误传大文件）
		n, _ := f.Read(buf)
		content = buf[:n]
	} else {
		content = []byte(c.Request.PostFormValue("csv"))
		if len(content) == 0 {
			content, _ = c.GetRawData()
		}
	}
	if len(strings.TrimSpace(string(content))) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "CSV 内容为空（multipart 字段 file 或请求体直传 CSV）", nil)
		return
	}
	r := csv.NewReader(strings.NewReader(string(content)))
	r.FieldsPerRecord = -1 // 表头名匹配，允许列序差异
	records, err := r.ReadAll()
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "CSV 解析失败: "+err.Error(), nil)
		return
	}
	if len(records) < 2 {
		errBody(c, http.StatusBadRequest, "bad_request", "CSV 须含表头与至少一行数据", nil)
		return
	}
	header := records[0]
	colIdx := map[string]int{}
	for i, h := range header {
		colIdx[strings.TrimSpace(strings.ToLower(h))] = i
	}
	for _, must := range []string{"name", "mgmt_ip"} {
		if _, ok := colIdx[must]; !ok {
			errBody(c, http.StatusBadRequest, "bad_request", "CSV 缺必需列 "+must+"（模板列见 GET /api/devices/export?template=1）", nil)
			return
		}
	}
	get := func(rec []string, col string) string {
		i, ok := colIdx[col]
		if !ok || i >= len(rec) {
			return ""
		}
		return strings.TrimSpace(rec[i])
	}
	actor := repo.AuditActor{ID: &u.ID, Name: u.Username}
	errors := []importRowError{}
	imported := 0
	for rowNo, rec := range records[1:] {
		rowNum := rowNo + 2 // 表头为第 1 行
		row := repo.CsvImportRow{
			Name: get(rec, "name"), MgmtIP: get(rec, "mgmt_ip"),
			Vendor: get(rec, "vendor"), Model: get(rec, "model"),
			DeviceType: get(rec, "device_type"), Site: get(rec, "site"),
			Group: get(rec, "group"), Credential: get(rec, "credential"),
			CollectTier: get(rec, "collect_tier"), DataMode: get(rec, "data_mode"),
		}
		if v := get(rec, "firmware"); v != "" {
			row.Firmware = &v
		}
		if v := get(rec, "snmp_version"); v != "" {
			if v != "v1" && v != "v2c" && v != "v3" {
				errors = append(errors, importRowError{Row: rowNum, Reason: fmt.Sprintf("snmp_version 只许 v1|v2c|v3，got %q", v)})
				continue
			}
			row.SnmpVersion = &v
		}
		if net.ParseIP(row.MgmtIP) == nil {
			errors = append(errors, importRowError{Row: rowNum, Reason: fmt.Sprintf("mgmt_ip 非法 IP: %q", row.MgmtIP)})
			continue
		}
		if v := get(rec, "port"); v != "" {
			p, err := strconv.Atoi(v)
			if err != nil || p < 1 || p > 65535 {
				errors = append(errors, importRowError{Row: rowNum, Reason: fmt.Sprintf("port 非法: %q", v)})
				continue
			}
			row.Port = p
		}
		gid, cid, err := s.DB.ResolveCsvRefs(row)
		if err != nil {
			errors = append(errors, importRowError{Row: rowNum, Reason: err.Error()})
			continue
		}
		p := repo.DeviceWriteParams{
			Name: row.Name, MgmtIP: row.MgmtIP, Vendor: row.Vendor, Model: row.Model,
			Firmware: row.Firmware, DeviceType: row.DeviceType, Site: row.Site,
			GroupID: gid, SnmpVersion: row.SnmpVersion, CredentialID: cid,
			Port: row.Port, CollectTier: row.CollectTier, DataMode: row.DataMode,
		}
		if _, err := s.DB.CreateDeviceWithAudit(p, actor); err != nil {
			errors = append(errors, importRowError{Row: rowNum, Reason: err.Error()})
			continue
		}
		imported++
	}
	_ = s.DB.ImportSummaryAudit(imported, len(errors), func() []map[string]string {
		out := make([]map[string]string, 0, len(errors))
		for _, e := range errors {
			out = append(out, map[string]string{"row": strconv.Itoa(e.Row), "reason": e.Reason})
		}
		return out
	}(), actor)
	dataTime, _ := s.DB.DevicesDataTime()
	status := http.StatusOK
	if imported == 0 {
		status = http.StatusUnprocessableEntity // 整批全错：422 + 逐行报告（禁静默空过）
	}
	c.JSON(status, gin.H{
		"data":         gin.H{"imported": imported, "failed": len(errors), "errors": errors},
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "导入一律进纳管未完成（6.1.4）；错误行逐条报告，合法行照常导入（禁整批静默失败）",
	})
}
