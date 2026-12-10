// hosts_probe.go —— 主机 docker 能力探测（混合部署线 2026-11-01 任务 1）：
// POST /api/hosts/:id/probe-docker —— 经 SSH 实测 docker 存在与版本 → hosts.docker_version
// 三态回写（版本串/absent/unavailable）+ host_docker_probe 审计；纳管后主动探测与部署预检
// （引擎逐台探测回写）同源同一实现（deploy.Engine.ProbeHostDockerViaSSH）。
package api

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
)

// handleProbeHostDocker 主机 docker 能力探测（角色闸 operator/admin）。
func (s *Server) handleProbeHostDocker(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "主机 ID 非法", nil)
		return
	}
	h, herr := s.DB.GetHost(id)
	if herr != nil {
		errBody(c, http.StatusInternalServerError, "db_error", herr.Error(), nil)
		return
	}
	if h == nil {
		errBody(c, http.StatusNotFound, "not_found", "主机不存在", nil)
		return
	}
	version, perr := s.Deploy.ProbeHostDockerViaSSH(c.Request.Context(), id)
	if perr != nil {
		errBody(c, http.StatusUnprocessableEntity, "probe_failed",
			"docker 探测失败（通道建立/实测未过）: "+perr.Error(), nil)
		return
	}
	state := version
	note := "docker server " + version
	switch version {
	case "absent":
		note = "docker 命令缺席（exit 127）——docker 模式置灰原因"
	case "unavailable":
		note = "docker daemon 不可用——docker 模式置灰原因"
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         gin.H{"host_id": id, "docker_version": version, "state": state, "note": note},
		"generated_at": nowMs(),
		"note":         "探测经 SSH 实测（docker version）；结果已回写 hosts.docker_version（null=未探测/absent=命令缺席/unavailable=daemon 不可用/其余=版本串）",
	})
	_ = u
}
