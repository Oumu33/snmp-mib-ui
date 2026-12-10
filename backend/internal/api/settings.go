// settings.go —— 平台设置事实投影（缺口批二 A6 点亮，TASK-20261117 §59；用户 2026-11-17 22:05 令
// 后端 501 端点实现提为重点）。本口只读：把库内/文件侧既有真实设置事实逐类投影，
// 暂无真实配置记录的类目如实 available=false＋缺失原因，禁编数据、禁冒充设置页契约：
//   - 平台配置：seed_meta 键位（种子校验和/演示标记/主密钥标记/待恢复状态）、schema 版本、
//     主密钥指纹（masterkey 文件事实源，只露指纹掩码——setup.go 同口径）；
//   - 采集配置：设备域采集配置账计数（config_targets/config_versions——WP-03/06 点亮链）；
//     平台级全局采集参数无存储面（configgen 生成期常量口径），如实缺省；
//   - 告警阈值：health_policies(scope='global') 行直读（seed 默认 3/2/NULL/1；平台侧无阈值
//     写 API——只读事实）；无行时如实缺省（引擎此时按 DDL 缺省 3/2 合成）；
//   - 设置页契约（B15）：DESIGN 二期未定版——available=false＋原因；本口为只读事实投影，
//     非设置页契约，无写侧（SPEC 13.4 禁写壳返成功沿守）。
package api

import (
	"database/sql"
	"net/http"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/backupsvc"
)

// handleGetSettings GET /api/settings（登录即可——只读事实投影，无写侧）。
func (s *Server) handleGetSettings(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}

	// 平台配置：seed_meta 键位逐键真读（键不存在≠异常，如实 has=false）。
	seedSum, seedHas, err := s.DB.GetMeta("components_yaml_sha256")
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	demoVal, demoHas, _ := s.DB.GetMeta("demo_seeded")
	mkDone, mkHas, _ := s.DB.GetMeta("master_key_initialized")
	pendingVal, pendingHas, _ := s.DB.GetMeta(backupsvc.PendingRestoreMetaKey)

	schema, err := repo2Current(s.DB)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}

	// 主密钥指纹：文件事实源（masterkey），只露指纹掩码；标记未置或读取失败时不露（如实空）。
	mkFingerprint := ""
	if s.MK != nil && mkHas && mkDone == "1" {
		if fp, err := s.MK.ReadFingerprint(); err == nil {
			mkFingerprint = fp
		}
	}

	// 采集配置：设备域采集配置账计数（真实表；空库如实 0——0 是事实非编造）。
	var targets, versions int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM config_targets`).Scan(&targets); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM config_versions`).Scan(&versions); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	collection := gin.H{
		"available":       targets > 0 || versions > 0,
		"config_targets":  targets,
		"config_versions": versions,
		"note":            "计数=设备域采集配置账（WP-03/06 点亮链真实表）；平台级全局采集参数无存储面（configgen 生成期常量口径）",
	}
	if targets == 0 && versions == 0 {
		collection["unavailable_reason"] = "库内尚无采集配置记录——先在配置生成里建目标和版本"
	}

	// 告警阈值：health_policies(scope='global') 行直读；无行如实 available=false
	//（引擎此时按 DDL 缺省 3/2 合成——不把缺省值冒充「已存储设置」）。
	thresholds := gin.H{}
	var down, warn, grey int
	var fresh sql.NullInt64
	err = s.DB.QueryRow(`SELECT down_cycles, warn_cycles, freshness_sec, vm_unreachable_grey
	    FROM health_policies WHERE scope='global' ORDER BY updated_at DESC LIMIT 1`).
		Scan(&down, &warn, &fresh, &grey)
	switch {
	case err == nil:
		var freshVal any
		if fresh.Valid {
			freshVal = fresh.Int64
		}
		thresholds = gin.H{
			"available":           true,
			"down_cycles":         down,
			"warn_cycles":         warn,
			"freshness_sec":       freshVal,
			"vm_unreachable_grey": grey == 1,
			"source":              "health_policies 表 scope='global' 行（seed 默认口径；平台侧无阈值写 API——只读事实）",
		}
	case err == sql.ErrNoRows:
		thresholds = gin.H{
			"available": false,
			"reason":    "库内无 health_policies global 行——引擎按 DDL 缺省（down=3/warn=2）合成；无存储设置可读",
		}
	default:
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}

	// 待恢复状态：只露武装与否（值体含备份文件名等细节，以 GET /api/backups 透出口径为准）。
	pending := pendingHas && pendingVal != ""

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"platform": gin.H{
				"schema_version":         schema,
				"seed_checksum":          seedSum,
				"seed_loaded":            seedHas,
				"demo_seeded":            demoHas && demoVal == "1",
				"master_key_initialized": mkHas && mkDone == "1",
				"master_key_fingerprint": mkFingerprint,
				"pending_restore":        pending,
			},
			"collection":       collection,
			"alert_thresholds": thresholds,
			"settings_page": gin.H{
				"available": false,
				"reason":    "B15 设置页契约未定版（DESIGN 二期）——本口为只读事实投影，非设置页契约，无写侧",
			},
		},
		"generated_at": nowMs(),
		"data_time":    nowMs(),
		"note":         "只读事实投影（缺口批二 A6）：真实数据优先、无存储类目如实缺省＋原因，禁编数据；写侧随 B15 设置页契约定版（二期）",
	})
}
