// config_management.go —— 件1 独立配置管理（2026-11-25）API：
//
//	GET  /api/config-management           首屏全量清单（主机/组件/配置文件/生效版本/漂移/健康/最后变更）
//	POST /api/config-management/backfill  手动触发存量补纳管（只补缺；审计 config_target_backfill）
//
// 单组件管理不另起接口：版本列表/建草稿/改草稿/校验/下发/diff/回滚/漂移对账/收编一律复用
// /api/config-targets/* 与 /api/config-versions/* 既有链（同闸同审计）。
package api

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

// handleConfigManagement GET /api/config-management。
// counts 由本次清单逐行实数（不是另一套统计口径）；data_time=配置域数据时刻。
func (s *Server) handleConfigManagement(c *gin.Context) {
	rows, err := s.DB.ListConfigManagementRows()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	// 集群成组注解（方案 B）：成员按 (host_id, component_key) 标组号成组呈现，
	// 同时仍是普通实例行可单独管。
	if membership, merr := s.DB.ClusterMembership(); merr == nil {
		for i := range rows {
			if gid, ok := membership[strconv.FormatInt(rows[i].HostID, 10)+"|"+rows[i].ComponentKey]; ok {
				g := gid
				rows[i].ClusterGroupID = &g
			}
		}
	}
	instances := map[int64]bool{}
	hosts := map[int64]bool{}
	unmanaged := map[int64]bool{}
	drift := map[string]int{}
	health := map[string]int{}
	targets := 0
	for _, r := range rows {
		hosts[r.HostID] = true
		if !instances[r.InstanceID] {
			instances[r.InstanceID] = true
			health[r.Health]++
		}
		if r.TargetID == nil {
			unmanaged[r.InstanceID] = true
			continue
		}
		targets++
		drift[r.DriftStatus]++
	}
	undeployed, _ := s.DB.CountUndeployedInstances()
	dataTime, _ := s.DB.ConfigDomainDataTime()
	c.JSON(http.StatusOK, gin.H{
		"data": rows,
		"counts": gin.H{
			"hosts": len(hosts), "instances": len(instances), "targets": targets,
			"unmanaged_instances": len(unmanaged), "drift": drift, "health": health,
			// ：已下线实例数（同页口径注解——本清单只列在装，0 须与历史区分）
			"undeployed_instances": undeployed,
		},
		"total":        len(rows),
		"generated_at": nowMs(),
		"data_time":    dataTimeOut(dataTime),
	})
}

// handleConfigManagementBackfill POST /api/config-management/backfill（admin/operator）。
func (s *Server) handleConfigManagementBackfill(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	if s.Deploy == nil {
		errBody(c, http.StatusServiceUnavailable, "engine_unavailable", "部署引擎未装配（补纳管不可用）", nil)
		return
	}
	rep, err := s.Deploy.BackfillConfigTargets(repo.AuditActor{ID: &u.ID, Name: u.Username}, deploy.AutoManageTriggerManual)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "backfill_failed", err.Error(), gin.H{"report": rep})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rep, "generated_at": nowMs()})
}
