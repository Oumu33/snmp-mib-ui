// devices_gnmi.go —— 设备 gNMI 订阅档案编辑端点（ZV392 包件三）：
// PUT /api/devices/:id/gnmi —— 设备域权限闸内（admin/operator；viewer 403 走通用角色闸）。
// 全量覆盖语义：带档案=整档案覆盖写入；空档案（address 空）=整档案清除。值域闸唯一出处
// repo.ValidateDeviceGnmi（api 预检与 configgen 计划层同函数复跑，禁两处分叉）。
// 生成链联动：档案改动只改生成依据，不自动重生成——configgen 重新生成后随下一版产物生效
// （生成永远只产新 draft，禁运行时无痕切换——SPEC 6.3.1 口径原样适用）。
package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// deviceGnmiIn PUT /api/devices/:id/gnmi 入参。
type deviceGnmiIn struct {
	Address       string `json:"address"`  // host:port（空=整档案清除）
	Encoding      string `json:"encoding"` // proto|json|json_gpb|json_ietf|ascii（空=缺省 proto）
	Subscriptions []struct {
		Name              string `json:"name"`
		Path              string `json:"path"`
		SubscriptionMode  string `json:"subscription_mode"`
		SampleIntervalSec int    `json:"sample_interval_sec"`
	} `json:"subscriptions"`
}

// handleDeviceGnmiSet 设备 gNMI 订阅档案写面（全量覆盖/整档案清除）。
func (s *Server) handleDeviceGnmiSet(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "设备 ID 非法", nil)
		return
	}
	var in deviceGnmiIn
	if err := c.ShouldBindJSON(&in); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	// 清除语义：address 空 → 整档案清；此时订阅集须空（禁半清——半清=生成依据残缺）。
	if in.Address == "" && len(in.Subscriptions) > 0 {
		errBody(c, http.StatusUnprocessableEntity, "invalid_gnmi",
			"清除 gNMI 订阅须整档案清：address 空时 subscriptions 须空", nil)
		return
	}
	p := repo.DeviceGnmiWriteParams{Address: strings.TrimSpace(in.Address), Encoding: in.Encoding}
	for _, sub := range in.Subscriptions {
		p.Subscriptions = append(p.Subscriptions, repo.DeviceGnmiSubscription{
			Name:              strings.TrimSpace(sub.Name),
			Path:              strings.TrimSpace(sub.Path),
			SubscriptionMode:  strings.TrimSpace(sub.SubscriptionMode),
			SampleIntervalSec: sub.SampleIntervalSec,
		})
	}
	if err := s.DB.SetDeviceGnmi(id, p, repo.AuditActor{ID: &u.ID, Name: u.Username}); err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_gnmi", err.Error(), nil)
		return
	}
	dev, err := s.DB.GetDeviceFull(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if dev == nil {
		errBody(c, http.StatusNotFound, "not_found", "设备不存在", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{
		"device_id":          dev.ID,
		"gnmi_address":       dev.GnmiAddress,
		"gnmi_encoding":      dev.GnmiEncoding,
		"gnmi_subscriptions": dev.GnmiSubscriptions,
	}, "note": "档案为生成依据：configgen 重新生成后随下一版产物生效（生成只产新 draft，禁运行时无痕切换）"})
}
