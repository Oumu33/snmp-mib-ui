// batch.go —— 设备批量动作 API（D1，WP-03 T12；SPEC 6.1.6 五护栏全落）：
// ① 并发 ≤10 台硬顶（经验值，常量承载——可配化随部署配置批次）；② 单台独立超时 5s（GET 级采样）；
// ③ 默认 GET 级采样、批量面禁 walk（全量 walk 只许单设备且受黑名单拦截——单点 oid-test 承载）；
// ④ 错峰避整点（逐台 100ms 启动错峰 + 注记）+ >50 台自动分片（50/片顺序推进）+ 200 台硬顶 422；
// ⑤ 全程留痕（tasks 表行=范围快照+逐台分类+汇总计数 + audit device_batch 行）。
// 动作：connect（连通）/ check_credential（验凭据）/ oid_test（单 OID GET 实测）/ set_group / set_credential。
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/snmpx"
)

const (
	batchMaxConcurrency   = 10                     // 护栏①：并发硬顶 10 台（经验值，可配化随部署配置批次）
	batchDeviceTimeout    = 5 * time.Second        // 护栏②：单台独立超时默认 5s
	batchShardSize        = 50                     // 护栏④：>50 台自动分片（50/片顺序推进）
	batchMaxDevices       = 200                    // 护栏④：单批硬顶（超出 422——任务中心分批异步面归 B4）
	batchStaggerPerDevice = 100 * time.Millisecond // 护栏④：错峰（人工触发避开整点轮询高峰的注记随行）
)

type batchRequest struct {
	Action       string  `json:"action"` // connect|check_credential|oid_test|set_group|set_credential
	DeviceIDs    []int64 `json:"device_ids"`
	OID          string  `json:"oid"`           // oid_test 动作必填（GET 级；walk 禁）
	GroupID      *int64  `json:"group_id"`      // set_group 必填
	CredentialID *int64  `json:"credential_id"` // set_credential 必填
}

type batchDeviceResult struct {
	DeviceID       int64  `json:"device_id"`
	Name           string `json:"name"`
	MgmtIP         string `json:"mgmt_ip"`
	Classification string `json:"classification"`
	Note           string `json:"note,omitempty"`
	RawValue       int64  `json:"raw_value,omitempty"`
	DurationMS     int64  `json:"duration_ms"`
	Error          string `json:"error,omitempty"` // 写类动作的错误（分类字段留空）
	Changed        bool   `json:"changed,omitempty"`
}

func (s *Server) handleBatchDevices(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req batchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	switch req.Action {
	case "connect", "check_credential", "oid_test", "set_group", "set_credential":
	default:
		errBody(c, http.StatusBadRequest, "bad_request", "action 只许 connect|check_credential|oid_test|set_group|set_credential", gin.H{"got": req.Action})
		return
	}
	if req.OID != "" && req.Action != "oid_test" {
		errBody(c, http.StatusBadRequest, "bad_request", "oid 只在 oid_test 动作下有效", nil)
		return
	}
	// 护栏③：批量面禁 walk——语义上本接口就是 GET 级采样（全量 walk 只许单设备且受黑名单拦截）
	ids := dedupInt64(req.DeviceIDs)
	if len(ids) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "device_ids 必填（非空数组）", nil)
		return
	}
	if len(ids) > batchMaxDevices {
		errBody(c, http.StatusUnprocessableEntity, "batch_too_large",
			fmt.Sprintf("单批硬顶 %d 台（护栏④）；更大范围请分批提交（任务中心分批异步面归 B4）", batchMaxDevices), gin.H{"got": len(ids)})
		return
	}
	if req.Action == "oid_test" {
		oid := trimDotOid(req.OID)
		if oid == "" {
			errBody(c, http.StatusBadRequest, "bad_request", "oid_test 动作须提供 oid（标量带 .0）", nil)
			return
		}
		if err := oidTestBlacklistGuard(oid); err != nil {
			errBody(c, http.StatusUnprocessableEntity, "blacklist_blocked", err.Error(), gin.H{"oid": oid})
			return
		}
	}
	if req.Action == "set_group" && req.GroupID == nil {
		errBody(c, http.StatusBadRequest, "bad_request", "set_group 动作须提供 group_id", nil)
		return
	}
	if req.Action == "set_credential" && req.CredentialID == nil {
		errBody(c, http.StatusBadRequest, "bad_request", "set_credential 动作须提供 credential_id", nil)
		return
	}

	// 范围快照（护栏⑤：发起人/时间/范围在 task payload 落库）
	devs := make([]model.Device, 0, len(ids))
	for _, id := range ids {
		dev, err := s.DB.GetDeviceFull(id)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		if dev == nil {
			errBody(c, http.StatusUnprocessableEntity, "invalid_reference", fmt.Sprintf("设备 %d 不存在", id), gin.H{"device_id": id})
			return
		}
		devs = append(devs, *dev)
	}
	scope, _ := json.Marshal(map[string]any{"device_ids": ids, "names": deviceNames(devs), "action": req.Action})
	taskID, err := s.DB.CreateBatchTask("device_batch", "设备批量动作·"+req.Action, scope, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	_ = s.DB.UpdateBatchTask(taskID, model.TaskStatusRunning, nil, "", "")

	results := make([]batchDeviceResult, len(devs))
	start := time.Now()
	switch req.Action {
	case "connect", "check_credential", "oid_test":
		results = s.runProbeBatch(devs, req, u)
	case "set_group":
		for i := range devs {
			r := batchDeviceResult{DeviceID: devs[i].ID, Name: devs[i].Name, MgmtIP: devs[i].MgmtIP}
			if err := s.DB.BatchSetDeviceGroup(devs[i].ID, *req.GroupID, repo.AuditActor{ID: &u.ID, Name: u.Username}); err != nil {
				r.Error = err.Error()
			} else {
				r.Changed = true
				r.Classification = "ok"
			}
			results[i] = r
		}
	case "set_credential":
		for i := range devs {
			r := batchDeviceResult{DeviceID: devs[i].ID, Name: devs[i].Name, MgmtIP: devs[i].MgmtIP}
			if err := s.DB.BatchSetDeviceCredential(devs[i].ID, *req.CredentialID, devs[i].SnmpVersion, repo.AuditActor{ID: &u.ID, Name: u.Username}); err != nil {
				r.Error = err.Error()
			} else {
				r.Changed = true
				r.Classification = "ok"
			}
			results[i] = r
		}
	}
	duration := time.Since(start)

	// 汇总计数（护栏⑤）
	summary := map[string]int{}
	for _, r := range results {
		if r.Error != "" {
			summary["error"]++
			continue
		}
		if r.Classification == "" {
			summary["no_result"]++
			continue
		}
		summary[r.Classification]++
	}
	finalStatus := model.TaskStatusSucceeded
	if summary["error"] > 0 && summary["error"] < len(results) {
		finalStatus = model.TaskStatusPartial
	} else if summary["error"] > 0 && summary["error"] == len(results) {
		finalStatus = model.TaskStatusFailed
	}
	resultJSON, _ := json.Marshal(map[string]any{"action": req.Action, "summary": summary,
		"per_device": results, "duration_ms": duration.Milliseconds()})
	_ = s.DB.UpdateBatchTask(taskID, finalStatus, resultJSON, "", "")

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{"task_id": taskID, "action": req.Action, "status": finalStatus,
			"scope": gin.H{"total": len(results), "device_ids": ids}, "summary": summary,
			"per_device": results, "duration_ms": duration.Milliseconds()},
		"generated_at": nowMs(),
		"note": "五护栏：并发≤10/单台超时 5s/GET 级采样（批量面禁 walk——单点实测承载）/错峰+分片（>50 台 50 片推进，单批 ≤200）/" +
			"全程留痕（tasks 行可查 + device_batch 审计）；任务详情查询归任务中心（GET /api/tasks/:id 维持 501）",
	})
}

// runProbeBatch 探测类动作（connect/check_credential/oid_test）：分片顺序推进（护栏④）+
// 分片内并发信号量（护栏①）+ 单台超时（护栏②）+ 启动错峰（护栏④）。
// 凭据按设备档案解密（按档案去重，每档案一次 DecryptWithAudit，明文只驻内存）。
func (s *Server) runProbeBatch(devs []model.Device, req batchRequest, u *model.UserAuth) []batchDeviceResult {
	type credBundle struct {
		cred model.Credential
		auth *snmpx.Auth
	}
	bundles := map[int64]*credBundle{}
	for i := range devs {
		if devs[i].CredentialID == nil {
			continue
		}
		cid := *devs[i].CredentialID
		if _, seen := bundles[cid]; seen {
			continue
		}
		bundles[cid] = nil
		full, err := s.DB.GetCredentialFullByID(cid)
		if err != nil || full == nil {
			continue
		}
		plain, err := s.MK.DecryptWithAudit(s.DB, &u.ID, u.Username, model.AuditTargetCredential,
			fmt.Sprintf("%d", cid), full.SecretEnc)
		if err != nil {
			continue
		}
		auth, err := s.buildAuth(full.Credential, plain)
		if err != nil {
			continue
		}
		bundles[cid] = &credBundle{cred: full.Credential, auth: auth}
	}

	results := make([]batchDeviceResult, len(devs))
	probeOID := "1.3.6.1.2.1.1.3.0"
	if req.Action == "oid_test" {
		probeOID = trimDotOid(req.OID)
	}
	// 护栏④：>50 台自动分片（50/片顺序推进；片内并发 ≤10 + 逐台启动错峰）
	for shardStart := 0; shardStart < len(devs); shardStart += batchShardSize {
		shardEnd := shardStart + batchShardSize
		if shardEnd > len(devs) {
			shardEnd = len(devs)
		}
		var wg sync.WaitGroup
		sem := make(chan struct{}, batchMaxConcurrency) // 护栏①
		for idx := shardStart; idx < shardEnd; idx++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				time.Sleep(time.Duration(i-shardStart) * batchStaggerPerDevice) // 错峰启动（不占并发位）
				sem <- struct{}{}
				defer func() { <-sem }()
				d := devs[i]
				r := batchDeviceResult{DeviceID: d.ID, Name: d.Name, MgmtIP: d.MgmtIP}
				if d.CredentialID == nil {
					r.Classification = "no_credential"
					r.Note = "设备未引用凭据档案（实测凭据只取自设备档案）"
					results[i] = r
					return
				}
				b := bundles[*d.CredentialID]
				if b == nil {
					r.Classification = "credential_error"
					r.Note = "凭据档案解密/会话构造失败（解密审计已留痕）"
					results[i] = r
					return
				}
				st := time.Now()
				pdus, err := snmpx.Get(snmpx.Target{Address: d.MgmtIP, Port: d.Port},
					snmpx.Params{Timeout: batchDeviceTimeout, Retries: 0}, b.auth, []string{probeOID})
				r.DurationMS = time.Since(st).Milliseconds()
				cls := string(snmpx.ClassifyCollect(err, pdus))
				if cls == "" {
					cls = "ok"
					if len(pdus) > 0 {
						r.Note = fmt.Sprintf("type=%s", pdus[0].Type)
						r.RawValue = pdus[0].Int
					}
				} else if cls == string(snmpx.FailTimeout) && req.Action != "oid_test" {
					r.Note = snmpx.V2CSilentDropNote
				}
				r.Classification = cls
				results[i] = r
			}(idx)
		}
		wg.Wait()
	}
	return results
}

func dedupInt64(in []int64) []int64 {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(in))
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func deviceNames(devs []model.Device) []string {
	out := make([]string, 0, len(devs))
	for i := range devs {
		out = append(out, fmt.Sprintf("%d:%s", devs[i].ID, devs[i].Name))
	}
	return out
}

func trimDotOid(s string) string {
	for len(s) > 0 && (s[0] == '.' || s[0] == ' ') {
		s = s[1:]
	}
	return s
}
