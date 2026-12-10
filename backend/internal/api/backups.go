// Package api —— 平台备份/恢复 API（B8 最小闭环，task-fix-backups）：
// 创建（operator/admin）、列表（登录即可）、恢复武装（仅 admin——恢复属高危动作）。
// 恢复走「停服换文件」：接口只校验 sha256 + 自动预备份 + 生成脚本 + 置待恢复状态，
// 不在运行中覆盖当前库文件；换文件与重启由脚本完成（backupsvc 口径注释）。
// 件7（平台自身备份）增：计划备份调度设置读写（GET/PUT /api/backup-schedule）、一键恢复
// （POST /api/backups/:id/restore-on-boot：武装 + 开机换库标记，可选自重启——换文件仍在停服态、
// 开库之前完成）、撤销恢复武装（DELETE /api/backup-restore/pending）、大动作前自动备份闸 preActionBackupGate。
package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/backupsvc"
)

// backupOut 列表出参行：账面行 + 展示派生（sha256 前 8 位、key_included、文件名）。
type backupOut struct {
	repo.PlatformBackup
	FileName      string `json:"file_name"`
	SHA256Short   string `json:"sha256_short"`
	KeyIncluded   bool   `json:"key_included"`
	CreatedByName string `json:"created_by_name,omitempty"`
	Reason        string `json:"reason,omitempty"` // 件7：大动作前备份的触发原因（seed_meta backup_reason:<id>）
}

func backupOutRow(row repo.PlatformBackup, nameOf func(int64) string) backupOut {
	var includes struct {
		DB        bool `json:"db"`
		Config    bool `json:"config"`
		MasterKey bool `json:"master_key"`
	}
	_ = json.Unmarshal([]byte(row.Includes), &includes)
	out := backupOut{
		PlatformBackup: row,
		FileName:       filepath.Base(row.FilePath),
		SHA256Short:    row.SHA256,
		KeyIncluded:    includes.MasterKey,
	}
	if len(out.SHA256Short) > 8 {
		out.SHA256Short = out.SHA256Short[:8]
	}
	if row.CreatedBy != nil && nameOf != nil {
		out.CreatedByName = nameOf(*row.CreatedBy)
	}
	return out
}

// handleCreateBackup POST /api/backups —— 创建备份（operator/admin；viewer 已被角色闸拦）。
func (s *Server) handleCreateBackup(c *gin.Context) {
	if s.Backups == nil {
		errBody(c, http.StatusServiceUnavailable, "service_not_ready", "备份服务未装配", nil)
		return
	}
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	row, err := s.Backups.Create(model.BackupKindManual, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "backup_create_failed", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         backupOutRow(*row, nil),
		"note":         "主密钥文件不打进备份（key_included=false）：密钥单独导出分开保管，恢复时须配套",
		"generated_at": nowMs(),
	})
}

// handleListBackups GET /api/backups —— 备份列表（登录即可）+ 待恢复状态透出。
func (s *Server) handleListBackups(c *gin.Context) {
	if s.Backups == nil {
		errBody(c, http.StatusServiceUnavailable, "service_not_ready", "备份服务未装配", nil)
		return
	}
	rows, pending, err := s.Backups.List()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	// 创建人名字补齐（查不到留空，不冒充）
	nameByID := map[int64]string{}
	for _, row := range rows {
		if row.CreatedBy == nil {
			continue
		}
		if _, seen := nameByID[*row.CreatedBy]; !seen {
			nameByID[*row.CreatedBy] = ""
			if u, err := s.DB.GetUserAuthByID(*row.CreatedBy); err == nil && u != nil {
				nameByID[*row.CreatedBy] = u.Username
			}
		}
	}
	out := make([]backupOut, 0, len(rows))
	for _, row := range rows {
		o := backupOutRow(row, func(id int64) string { return nameByID[id] })
		if row.Kind == backupsvc.BackupKindPreAction {
			o.Reason = s.Backups.BackupReason(row.ID)
		}
		out = append(out, o)
	}
	c.JSON(http.StatusOK, gin.H{
		"data":            out,
		"pending_restore": pending,
		"restore_policy": gin.H{
			"mode":         "stop_service_swap_file",
			"min_role":     model.RoleAdmin,
			"key_included": false,
			"note":         "恢复=停服换文件：接口校验 sha256 并自动打 pre-restore 预备份、生成恢复脚本、置待恢复状态；换文件与重启由脚本在停服状态完成",
		},
		"generated_at": nowMs(),
	})
}

// handleRestoreBackup POST /api/backups/:id/restore —— 恢复武装（仅 admin）。
// 只校验与登记（sha256/pre-restore 备份/脚本/待恢复状态），不碰运行中库文件。
func (s *Server) handleRestoreBackup(c *gin.Context) {
	if s.Backups == nil {
		errBody(c, http.StatusServiceUnavailable, "service_not_ready", "备份服务未装配", nil)
		return
	}
	u, ok := s.requireRole(c, model.RoleAdmin)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "备份 ID 非法", nil)
		return
	}
	plan, err := s.Backups.ArmRestore(id, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		switch {
		case errors.Is(err, backupsvc.ErrNotFound):
			errBody(c, http.StatusNotFound, "not_found", "备份记录不存在", nil)
		case errors.Is(err, backupsvc.ErrFileMissing):
			errBody(c, http.StatusConflict, "backup_file_missing", err.Error(), nil)
		case errors.Is(err, backupsvc.ErrSHAMismatch):
			errBody(c, http.StatusUnprocessableEntity, "sha256_mismatch",
				"目标备份 sha256 校验不符（文件损坏或被改动），恢复拒绝", gin.H{"detail": err.Error()})
		default:
			errBody(c, http.StatusInternalServerError, "restore_arm_failed", err.Error(), nil)
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         plan,
		"message":      "已置为待恢复状态并生成恢复脚本；按「停服换文件」口径执行脚本完成换文件与重启",
		"generated_at": nowMs(),
	})
}

// ===== 件7 平台自身备份：计划备份调度 / 一键恢复 / 撤销恢复 / 大动作前自动备份闸 =====

// handleGetBackupSchedule GET /api/backup-schedule —— 调度设置 + 下次计划时刻 + 备份目录实测（登录即可）。
func (s *Server) handleGetBackupSchedule(c *gin.Context) {
	if s.Backups == nil {
		errBody(c, http.StatusServiceUnavailable, "service_not_ready", "备份服务未装配", nil)
		return
	}
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	st, err := s.Backups.Status()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "backup_schedule_read_failed", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": st, "limits": backupScheduleLimits(), "generated_at": nowMs()})
}

func backupScheduleLimits() gin.H {
	return gin.H{
		"interval_hours":  gin.H{"min": backupsvc.MinIntervalHours, "max": backupsvc.MaxIntervalHours},
		"keep_scheduled":  gin.H{"min": backupsvc.MinKeep, "max": backupsvc.MaxKeepScheduled},
		"keep_pre_action": gin.H{"min": backupsvc.MinKeep, "max": backupsvc.MaxKeepPreAction},
	}
}

// backupScheduleRequest PUT 入参（字段可缺省=沿用当前值）。
type backupScheduleRequest struct {
	Enabled          *bool `json:"enabled"`
	IntervalHours    *int  `json:"interval_hours"`
	KeepScheduled    *int  `json:"keep_scheduled"`
	PreActionEnabled *bool `json:"pre_action_enabled"`
	KeepPreAction    *int  `json:"keep_pre_action"`
}

// handlePutBackupSchedule PUT /api/backup-schedule —— 改调度设置（仅 admin：保留份数决定自动删旧备份）。
func (s *Server) handlePutBackupSchedule(c *gin.Context) {
	if s.Backups == nil {
		errBody(c, http.StatusServiceUnavailable, "service_not_ready", "备份服务未装配", nil)
		return
	}
	u, ok := s.requireRole(c, model.RoleAdmin)
	if !ok {
		return
	}
	var req backupScheduleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	next := backupsvc.DefaultScheduleSettings()
	if cur, err := s.Backups.GetSchedule(); err == nil {
		next = cur.Settings
	}
	if req.Enabled != nil {
		next.Enabled = *req.Enabled
	}
	if req.IntervalHours != nil {
		next.IntervalHours = *req.IntervalHours
	}
	if req.KeepScheduled != nil {
		next.KeepScheduled = *req.KeepScheduled
	}
	if req.PreActionEnabled != nil {
		next.PreActionEnabled = *req.PreActionEnabled
	}
	if req.KeepPreAction != nil {
		next.KeepPreAction = *req.KeepPreAction
	}
	view, err := s.Backups.SaveSchedule(next, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		if errors.Is(err, backupsvc.ErrBadSchedule) {
			errBody(c, http.StatusBadRequest, "bad_schedule", err.Error(), gin.H{"limits": backupScheduleLimits()})
			return
		}
		errBody(c, http.StatusInternalServerError, "backup_schedule_save_failed", err.Error(), nil)
		return
	}
	var data any = view
	if st, err := s.Backups.Status(); err == nil {
		data = st
	}
	c.JSON(http.StatusOK, gin.H{"data": data, "message": "备份调度设置已保存", "generated_at": nowMs()})
}

// restoreOnBootRequest 一键恢复入参（body 可空）。
type restoreOnBootRequest struct {
	RestartNow bool `json:"restart_now"`
}

// handleRestoreOnBoot POST /api/backups/:id/restore-on-boot —— 一键恢复（仅 admin）：
// 武装（同 /restore：sha256 复核 + pre-restore 预备份 + 脚本 + 待恢复状态）+ 开机换库标记；
// restart_now=true 且已开启自重启时平台随后自退出由守护进程拉起，启动时开库前自动换库。
func (s *Server) handleRestoreOnBoot(c *gin.Context) {
	if s.Backups == nil {
		errBody(c, http.StatusServiceUnavailable, "service_not_ready", "备份服务未装配", nil)
		return
	}
	u, ok := s.requireRole(c, model.RoleAdmin)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "备份 ID 非法", nil)
		return
	}
	var req restoreOnBootRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	plan, err := s.Backups.ArmRestoreOnBoot(id, repo.AuditActor{ID: &u.ID, Name: u.Username}, req.RestartNow)
	if err != nil {
		switch {
		case errors.Is(err, backupsvc.ErrNotFound):
			errBody(c, http.StatusNotFound, "not_found", "备份记录不存在", nil)
		case errors.Is(err, backupsvc.ErrFileMissing):
			errBody(c, http.StatusConflict, "backup_file_missing", err.Error(), nil)
		case errors.Is(err, backupsvc.ErrSHAMismatch):
			errBody(c, http.StatusUnprocessableEntity, "sha256_mismatch",
				"目标备份 sha256 校验不符（文件损坏或被改动），恢复拒绝", gin.H{"detail": err.Error()})
		case errors.Is(err, backupsvc.ErrSeedChecksumMismatch):
			errBody(c, http.StatusConflict, "seed_checksum_mismatch", err.Error(), nil)
		default:
			errBody(c, http.StatusInternalServerError, "restore_on_boot_failed", err.Error(), nil)
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         plan,
		"message":      "已武装一键恢复：" + plan.RestartNote,
		"generated_at": nowMs(),
	})
}

// handleDisarmRestore DELETE /api/backup-restore/pending —— 撤销已武装的恢复（仅 admin；脚本武装与一键恢复通用）。
func (s *Server) handleDisarmRestore(c *gin.Context) {
	if s.Backups == nil {
		errBody(c, http.StatusServiceUnavailable, "service_not_ready", "备份服务未装配", nil)
		return
	}
	u, ok := s.requireRole(c, model.RoleAdmin)
	if !ok {
		return
	}
	p, err := s.Backups.DisarmRestore(repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		if errors.Is(err, backupsvc.ErrNoPendingRestore) {
			errBody(c, http.StatusNotFound, "no_pending_restore", err.Error(), nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "restore_disarm_failed", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         gin.H{"disarmed": p},
		"message":      "已撤销恢复计划：开机换库标记与恢复脚本已删除，目标备份回到已校验状态（恢复前预备份保留）",
		"generated_at": nowMs(),
	})
}

// preActionBackupGate 大动作前自动备份闸（件7）：部署建单（execute）、整单回滚、卸载下线、升级换版等
// handler 在真正执行动作前调用。返回 true=放行（备份成功；或备份服务未装配 / 设置里关闭了大动作前备份——跳过）；
// 返回 false=备份失败，已写 503 pre_action_backup_failed 错误体，调用方须直接 return（动作被拦截）。
func (s *Server) preActionBackupGate(c *gin.Context, reason string, actor repo.AuditActor) bool {
	if s.Backups == nil {
		return true
	}
	row, err := s.Backups.PreActionBackup(reason, actor)
	if errors.Is(err, backupsvc.ErrPreActionDisabled) {
		return true
	}
	if err != nil {
		errBody(c, http.StatusServiceUnavailable, "pre_action_backup_failed",
			"大动作前自动备份失败，动作已拦截："+err.Error(), gin.H{"reason": reason})
		return false
	}
	if row != nil {
		c.Set("pre_action_backup_id", row.ID)
	}
	return true
}

// preActionBackupGateStatus 大动作前自动备份闸·可指定拦截状态码变体（第二包第 5 件，
// ZV392 基线修复：2026-11-27 同步把该件测试 config_update_backup_gate_test.go 带进树、
// 却漏了生产侧本函数——api 包测试编译失败）。语义与 preActionBackupGate 全同
// （返回 true=放行；false=已写错误体须 return），仅两处差异：
//  1. 拦截状态码按入参（配置更新建单按 409——与版本冲突同族「请求语义不成立」状态）；
//  2. 缺省实现 preActionBackupGate 保持 503 原状（其余调用方零回归）。
func (s *Server) preActionBackupGateStatus(c *gin.Context, reason string, actor repo.AuditActor, status int) bool {
	if s.Backups == nil {
		return true
	}
	row, err := s.Backups.PreActionBackup(reason, actor)
	if errors.Is(err, backupsvc.ErrPreActionDisabled) {
		return true
	}
	if err != nil {
		errBody(c, status, "pre_action_backup_failed",
			"大动作前自动备份失败，动作已拦截："+err.Error(), gin.H{"reason": reason})
		return false
	}
	if row != nil {
		c.Set("pre_action_backup_id", row.ID)
	}
	return true
}
