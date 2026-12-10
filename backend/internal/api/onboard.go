// onboard.go —— 七步纳管向导 API（WP-03 遗留补完线 devicepage；SPEC 6.1.5 七步语义 × 任务步名）：
//
//	步1 基本信息 / 步2 凭据绑定 / 步4 采集模块 / 步5 采集计划 / 步6 归属主机/采集器：
//	  走既有 devices POST/PUT 与 oid-selections 通道（同一套校验闸，本文件不复制判定权威）；
//	步3 连通与分类巡检：POST /api/devices/:id/onboard-inspect —— 逐项实测（巡检四类全平台共用一表，
//	  逐项显形原因与原始回包摘要；失败显形不隐藏，向导侧禁跳过）；
//	步7 确认落档：POST /api/devices/:id/onboard-commit —— 服务端对连通/身份逐项重验（客户端报文不承载
//	  巡检结论，无造假通道），真实状态推导缺步清单；缺步非空 → incomplete（与建档/导入口径一致），
//	  全过 → complete。落档全程留痕（device_onboard / device_onboard_inspect 审计行）。
//
// 探测源注记：本线探测从平台后端发出；「从实际采集主机出发验 UDP 161」（SPEC 6.1.5 步1）的分布式探活
// 通道归 Agent 执行面（WP-05/WP-10），未点亮前设备侧 ACL 差异须人工复核——响应逐次注记，不冒充主机侧结论。
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configgen"
	"mibui-fusion/backend/internal/snmpx"
)

const onboardWalkRowCap = 100 // 基线抽查 walk 行硬顶/子树（大表黑名单闸之外的第二道护栏）

// onboardStep 巡检单项结果（ok=false 时原因必显形；skipped=前置失败未探测，如实标跳过）。
type onboardStep struct {
	Key            string         `json:"key"`
	Label          string         `json:"label"`
	OK             bool           `json:"ok"`
	Skipped        bool           `json:"skipped,omitempty"`
	Classification string         `json:"classification,omitempty"`
	Note           string         `json:"note,omitempty"`
	DurationMS     int64          `json:"duration_ms,omitempty"`
	Raw            map[string]any `json:"raw,omitempty"`
}

// enterpriseVendors 企业号段→厂商（SPEC 6.1.1 定版表 + IANA 8072=Net-SNMP 开源实现
// 为本线按「号段登记后扩展」口径登记的首条，出处 IANA enterprise-numbers 公开登记）。
var enterpriseVendors = map[string]string{
	"2011": "华为", "25506": "华三", "9": "思科", "2636": "Juniper",
	"30065": "Arista", "674": "Dell", "11": "HP", "6876": "VMware",
	"8072": "Net-SNMP",
}

// vendorFromSysObjectID 从 sysObjectID 提取企业号段并映射厂商（未登记号段如实返回号段值，不编造厂商）。
func vendorFromSysObjectID(oid string) (vendor, enterprise string) {
	segs := strings.Split(oid, ".")
	// 前缀 1.3.6.1.4.1 后第一段即企业号段（SNMPv2-SMI enterprises 子树）
	if len(segs) >= 7 && strings.Join(segs[:6], ".") == "1.3.6.1.4.1" {
		ent := segs[6]
		if v, ok := enterpriseVendors[ent]; ok {
			return v, ent
		}
		return "", ent
	}
	return "", ""
}

// handleOnboardInspect 步3 连通与分类巡检（只读探测，不改档案；落档以 commit 重验为准）。
func (s *Server) handleOnboardInspect(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "设备 ID 非法", nil)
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
	if dev.CredentialID == nil {
		errBody(c, http.StatusUnprocessableEntity, "no_credential",
			"设备未引用凭据档案（步2 凭据绑定未完成——巡检凭据只取自设备档案，禁手填）", gin.H{"device_id": id})
		return
	}
	full, err := s.DB.GetCredentialFullByID(*dev.CredentialID)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if full == nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_reference", "凭据档案不存在或已吊销", gin.H{"credential_id": *dev.CredentialID})
		return
	}
	plain, err := s.MK.DecryptWithAudit(s.DB, &u.ID, u.Username, model.AuditTargetCredential,
		fmt.Sprintf("%d", full.Credential.ID), full.SecretEnc)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "decrypt_failed", "凭据解密失败（审计已留痕）", nil)
		return
	}
	auth, err := s.buildAuth(full.Credential, plain)
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_credential", err.Error(), nil)
		return
	}

	target := snmpx.Target{Address: dev.MgmtIP, Port: dev.Port}
	params := snmpx.Params{Timeout: 3 * time.Second, Retries: 1}
	steps := make([]onboardStep, 0, 6)
	probeSourceNote := "探测源=平台后端（从实际采集主机出发验 161 的分布式探活通道归 Agent 执行面 WP-05/WP-10，未点亮；设备侧 ACL/绑定差异须人工复核）"

	// ---- ① 管理面可达 + 凭据实测（SPEC 6.1.5 步1+步2：GET sysUpTime.0，原始回包摘要+耗时留底）----
	st := time.Now()
	upPdus, upErr := snmpx.Get(target, params, auth, []string{"1.3.6.1.2.1.1.3.0"})
	dur := time.Since(st)
	cls := snmpx.ClassifyCheck(upErr, upPdus)
	stepReach := onboardStep{Key: "reachability", Label: "管理面可达+凭据实测（GET sysUpTime.0）",
		DurationMS: dur.Milliseconds(), Classification: string(cls), Note: probeSourceNote}
	var uptimeTicks uint64
	if cls != snmpx.CheckOK {
		stepReach.Note = snmpx.CheckNote(cls) + "；" + probeSourceNote
		if len(upPdus) > 0 {
			stepReach.Raw = map[string]any{"type": upPdus[0].Type}
		}
	} else {
		stepReach.OK = true
		uptimeTicks = upPdus[0].Uint
		stepReach.Raw = map[string]any{"oid": upPdus[0].OID, "type": upPdus[0].Type, "sys_uptime_ticks": uptimeTicks,
			"raw_note": "原始回包=TimeTicks 原值留底（禁展示为时刻）"}
	}
	steps = append(steps, stepReach)
	reachOK := cls == snmpx.CheckOK

	// ---- ② 身份识别（步3：GET sysObjectID.0 + sysDescr.0，回填身份组候选值）----
	var sysObjID, sysDescr string
	identityOK := false
	if !reachOK {
		steps = append(steps, onboardStep{Key: "identity", Label: "身份识别（GET sysObjectID.0 + sysDescr.0）",
			Skipped: true, Note: "前置连通失败，未探测（如实标跳过，不冒充结果）"})
	} else {
		idPdus, idErr := snmpx.Get(target, params, auth, []string{"1.3.6.1.2.1.1.2.0", "1.3.6.1.2.1.1.1.0"})
		icls := snmpx.ClassifyCheck(idErr, idPdus)
		stepID := onboardStep{Key: "identity", Label: "身份识别（GET sysObjectID.0 + sysDescr.0）", Classification: string(icls)}
		if icls != snmpx.CheckOK {
			stepID.Note = snmpx.CheckNote(icls)
		} else {
			for _, p := range idPdus {
				// sysObjectID 响应为 OID 类型值（gosnmp→string 进 Bytes）；sysDescr 为可打印 OctetString
				if strings.HasPrefix(p.OID, "1.3.6.1.2.1.1.2.0") {
					if p.Type == "OID" {
						sysObjID = strings.TrimPrefix(string(p.Bytes), ".")
					} else if s, ok := p.PrintableString(); ok {
						sysObjID = strings.TrimPrefix(s, ".")
					}
				} else if strings.HasPrefix(p.OID, "1.3.6.1.2.1.1.1.0") {
					if s, ok := p.PrintableString(); ok {
						sysDescr = s
					}
				}
			}
			if sysObjID == "" {
				stepID.OK = false
				stepID.Classification = string(snmpx.CheckViewNoData)
				stepID.Note = "sysObjectID 未取得可打印值（身份识别不完整——型号未回填前 MIB 匹配不判）"
			} else {
				identityOK = true
				stepID.OK = true
				suggest, ent := vendorFromSysObjectID(sysObjID)
				rawID := map[string]any{"sys_object_id": sysObjID, "enterprise": ent}
				if suggest != "" {
					rawID["vendor_suggest"] = suggest
				} else {
					rawID["vendor_suggest"] = fmt.Sprintf("（号段 %s 未登记厂商——按号段登记后扩展，不编造）", ent)
				}
				if sysDescr != "" {
					rawID["sys_descr"] = sysDescr
				}
				stepID.Raw = rawID
				if dev.Vendor != "" {
					stepID.Note = fmt.Sprintf("档案厂商已填（%s），识别建议仅供比对，不静默覆盖", dev.Vendor)
				}
			}
		}
		steps = append(steps, stepID)
	}

	// ---- ③ ifIndex 持久化证据（步5 ifIndex 确认的实测证据面）----
	if reachOK {
		ifcPdus, ifcErr := snmpx.Get(target, params, auth, []string{"1.3.6.1.2.1.31.1.5.0"})
		stepIF := onboardStep{Key: "ifindex", Label: "ifIndex 持久化证据（GET ifTableLastChange.0）"}
		if ifcErr != nil || snmpx.ClassifyCheck(ifcErr, ifcPdus) != snmpx.CheckOK {
			stepIF.OK = false
			stepIF.Classification = string(snmpx.ClassifyCheck(ifcErr, ifcPdus))
			stepIF.Note = "ifTableLastChange 未取得（设备不支持/视图无该对象）——持久化状态按未确认处理，采集关联键走 ifName（6.3.6）"
		} else {
			v := ifcPdus[0].Uint
			stepIF.OK = true
			stepIF.Raw = map[string]any{"if_table_last_change_ticks": v, "sys_uptime_ticks": uptimeTicks}
			if v == 0 {
				stepIF.Note = "自本次启动以来接口表无变更；跨重启持久化无标准 OID 可实测——最终状态须人工确认（enabled/disabled/unconfirmed）"
			} else {
				stepIF.Note = "接口表在本次启动后曾变更（ticks 见 raw）——持久化存疑，建议按 disabled/unconfirmed 登记，采集关联键走 ifName（6.3.6）"
			}
		}
		steps = append(steps, stepIF)
	} else {
		steps = append(steps, onboardStep{Key: "ifindex", Label: "ifIndex 持久化证据（GET ifTableLastChange.0）",
			Skipped: true, Note: "前置连通失败，未探测"})
	}

	// ---- ④ MIB 自动匹配（步4：按型号+固件查 MIB—固件基线登记表）----
	stepMIB := onboardStep{Key: "mib_match", Label: "MIB 自动匹配（查 mib_firmware_baselines）"}
	if dev.Vendor == "" || dev.Model == "" {
		stepMIB.OK = false
		stepMIB.Classification = "pending_identity"
		stepMIB.Note = "厂商/型号未回填（身份识别未完成或档案未填）——型号回填后重新巡检判定"
	} else if b, err := s.DB.MatchMibBaseline(dev.Vendor, dev.Model, ptrStr(dev.Firmware)); err == nil && b != nil {
		stepMIB.OK = true
		stepMIB.Classification = "matched"
		stepMIB.Raw = map[string]any{"baseline_id": b.ID, "source_level": b.SourceLevel,
			"measured_filled": b.MeasuredFilled, "firmware_range": b.FirmwareRange}
		stepMIB.Note = "基线登记命中（记 MIB 包版本引用；source_level=doc 时实测列仍未核——待真机回填，6.2.4）"
	} else if err == nil {
		stepMIB.OK = false
		stepMIB.Classification = "unmatched"
		stepMIB.Note = "无基线登记：标红并阻断默认集生成（SPEC 6.1.5 步4——可继续走完其余步，但落档状态为未完成）"
	} else {
		stepMIB.OK = false
		stepMIB.Classification = "error"
		stepMIB.Note = "基线查询失败：" + err.Error()
	}
	steps = append(steps, stepMIB)

	// ---- ⑤ v3 参数处置（步6：登记表推导；非 v3 设备不适用）----
	stepV3 := onboardStep{Key: "v3", Label: "v3 参数处置（v3_verifications 登记表推导）"}
	if dev.SnmpVersion == nil || *dev.SnmpVersion != "v3" {
		stepV3.OK = true
		stepV3.Classification = "not_applicable"
		stepV3.Note = "非 v3 设备，本步不适用（处置完成）"
	} else if vstat, err := s.DB.DeriveV3Status(dev); err == nil {
		stepV3.OK = true // 处置=待验证标红+禁下发 即为完成态（SPEC 6.1.5 步6 处置语义）
		stepV3.Classification = vstat
		if vstat == model.V3StatusPending {
			stepV3.Note = "该型号无 v3 实测登记：配置只许「待验证」生成并标红，禁默认下发（6.1.2.2）"
		}
	} else {
		stepV3.OK = false
		stepV3.Classification = "error"
		stepV3.Note = "登记推导失败：" + err.Error()
	}
	steps = append(steps, stepV3)

	// ---- ⑥ 基线 walk 留底（步7 前置证据：关键子树抽查，严禁整树 walk）----
	ref := fmt.Sprintf("onboard:%d:%d", id, time.Now().UnixMilli())
	stepWalk := onboardStep{Key: "baseline_walk", Label: "基线 walk 留底（关键子树抽查：system + ifTable）"}
	if !reachOK {
		stepWalk.Skipped = true
		stepWalk.Note = "前置连通失败，未 walk（留底以实际可达为前提）"
	} else {
		detail := map[string]any{"ref": ref, "device_id": id, "roots": []string{}, "scope_note": "关键子树抽查留底，非全量对象清单（6.1.5 步7：严禁整树 walk）"}
		walkOK := true
		for _, root := range []string{"1.3.6.1.2.1.1", "1.3.6.1.2.1.2.2"} {
			if err := oidTestBlacklistGuard(root); err != nil {
				stepWalk.OK = false
				stepWalk.Note = "walk 护栏拦截：" + err.Error()
				walkOK = false
				break
			}
			pdus, err := snmpx.Walk(target, params, auth, root)
			if len(pdus) > onboardWalkRowCap {
				pdus = pdus[:onboardWalkRowCap]
				detail["truncated"] = true
			}
			roots, _ := detail["roots"].([]string)
			detail["roots"] = append(roots, root)
			rows := make([]map[string]string, 0, len(pdus))
			for _, p := range pdus {
				v := ""
				if sv, ok := p.PrintableString(); ok {
					v = sv
				} else {
					v = fmt.Sprintf("%d", p.Uint)
				}
				if len(v) > 256 {
					v = v[:256] + "…(截断)"
				}
				rows = append(rows, map[string]string{"oid": p.OID, "type": p.Type, "value": v})
			}
			detail[fmt.Sprintf("rows_%s", root)] = rows
			if err != nil && walkOK {
				// walk 中途出错（如 agent 限流）：已取行照常留底，错误如实显形
				stepWalk.Note = fmt.Sprintf("子树 %s walk 中途失败（已取 %d 行照常留底）：%s", root, len(rows), snmpx.SafeError(err))
			}
		}
		if walkOK {
			stepWalk.OK = true
			if stepWalk.Note == "" {
				stepWalk.Note = "关键子树抽查完成（留底引用 " + ref + "；审计行 action=device_onboard_inspect 可回查）"
			}
			stepWalk.Raw = map[string]any{"evidence_ref": ref, "truncated": detail["truncated"]}
		}
		detail["steps_ok"] = stepWalk.OK
		if b, err := json.Marshal(detail); err == nil {
			_ = s.DB.AppendAudit(repo.AuditEntry{
				ActorID: &u.ID, ActorName: u.Username, Action: "device_onboard_inspect",
				TargetType: model.AuditTargetDevice, TargetID: fmt.Sprintf("%d", id), Detail: b,
			})
		}
	}
	steps = append(steps, stepWalk)

	inspectOK := reachOK && identityOK
	c.JSON(http.StatusOK, gin.H{
		"data":         gin.H{"device_id": id, "inspect_ok": inspectOK, "steps": steps},
		"generated_at": nowMs(),
		"note":         "巡检只读不改档案；失败项原因显形、向导侧禁跳过（SPEC 6.1.5）；落档以 onboard-commit 服务端重验为准（客户端报文不承载巡检结论）",
	})
}

// onboardCommitRequest 落档请求（basic 复用设备建档/改档结构——同一套校验闸；巡检结论不收客户端报文）。
type onboardCommitRequest struct {
	Basic             *deviceWriteRequest `json:"basic"`
	Modules           []string            `json:"modules"`            // 选中采集模块（步4；空=未完成）
	IfindexPersistent string              `json:"ifindex_persistent"` // enabled|disabled|unconfirmed（步3 确认动作，必填）
	IdentityApply     bool                `json:"identity_apply"`     // 步3 识别回填（sysObjectID/sysDescr 为服务端实测重取值，非客户端报文）
}

func (r *deviceWriteRequest) anyFieldSet() bool {
	return r.Name != "" || r.MgmtIP != "" || r.BusinessIP != nil || r.Vendor != "" || r.Model != "" ||
		r.Firmware != nil || r.DeviceType != "" || r.Site != "" || r.GroupID != nil || r.SnmpVersion != nil ||
		r.CredentialID != nil || r.Port != nil || r.HostID != nil || r.CollectorInstanceID != nil ||
		r.DataMode != "" || r.CollectTier != "" || r.CollectIntervalSec != nil
}

// handleOnboardCommit 步7 确认落档：档案编辑（既有闸）+ 模块勾选落库 + 服务端重验 + 缺步推导 + 落档审计。
func (s *Server) handleOnboardCommit(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "设备 ID 非法", nil)
		return
	}
	var req onboardCommitRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	switch req.IfindexPersistent {
	case "enabled", "disabled", "unconfirmed":
	default:
		errBody(c, http.StatusUnprocessableEntity, "ifindex_unconfirmed",
			"ifindex_persistent 必填且只许 enabled|disabled|unconfirmed（步3 确认动作不许跳过）", gin.H{"got": req.IfindexPersistent})
		return
	}
	if req.Basic == nil {
		req.Basic = &deviceWriteRequest{}
	}
	actor := repo.AuditActor{ID: &u.ID, Name: u.Username}

	// ---- 档案编辑（基本信息/凭据/采集计划/归属——UpdateDeviceWithAudit 同一套引用校验闸）----
	if req.Basic.anyFieldSet() {
		if _, err := s.DB.UpdateDeviceWithAudit(id, req.Basic.toParams(), actor); err != nil {
			if err.Error() == "无可更新字段" {
				err = nil
			} else {
				errBody(c, http.StatusUnprocessableEntity, "invalid_device", err.Error(), nil)
				return
			}
		}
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

	// ---- 步4 采集模块勾选落库（对象清单取自 configgen 登记表——与生成链同源，出处三列随行）----
	modulesSaved := 0
	moduleErr := ""
	for _, m := range req.Modules {
		def := moduleDefFor(m)
		if def == nil {
			moduleErr = fmt.Sprintf("未知采集模块 %q（登记表无此模块）", m)
			break
		}
		if m == "ups" && dev.DeviceType != "ups" {
			moduleErr = "ups 模块仅 UPS 设备可勾选（DefaultSetModules 口径）"
			break
		}
		rows := make([]repo.OIDSelectionInput, 0, len(def.Scalars)+len(def.Tables))
		verified := model.OIDVerifyVerified
		for _, sc := range def.Scalars {
			oid, name, src, ref := sc.OID, sc.Name, sc.Source, sc.SourceRef
			rows = append(rows, repo.OIDSelectionInput{OID: oid, OIDName: &name, Enabled: intPtr(1), Source: &src, SourceRef: &ref, VerifyStatus: &verified})
		}
		for _, t := range def.Tables {
			src, ref := t.Source, t.SourceRef
			for _, col := range t.Columns {
				oid, name := col.OID, t.Name+"."+col.Name
				rows = append(rows, repo.OIDSelectionInput{OID: oid, OIDName: &name, Enabled: intPtr(1), Source: &src, SourceRef: &ref, VerifyStatus: &verified})
			}
		}
		if _, err := s.DB.ReplaceOIDSelections(id, m, rows, actor); err != nil {
			moduleErr = fmt.Sprintf("模块 %s 勾选落库失败：%s", m, err.Error())
			break
		}
		modulesSaved++
	}

	// ---- 服务端重验（步3 连通/身份：巡检结论由本端实测得出，客户端无造假通道）----
	missing := []string{}
	reachCls, identityOK := "", false
	var sysObjID, sysDescr string
	verifyNote := ""
	if dev.CredentialID == nil {
		reachCls = "no_credential"
	} else {
		if full, err := s.DB.GetCredentialFullByID(*dev.CredentialID); err == nil && full != nil {
			if plain, err := s.MK.DecryptWithAudit(s.DB, &u.ID, u.Username, model.AuditTargetCredential,
				fmt.Sprintf("%d", full.Credential.ID), full.SecretEnc); err == nil {
				if auth, err := s.buildAuth(full.Credential, plain); err == nil {
					target := snmpx.Target{Address: dev.MgmtIP, Port: dev.Port}
					params := snmpx.Params{Timeout: 3 * time.Second, Retries: 1}
					upPdus, upErr := snmpx.Get(target, params, auth, []string{"1.3.6.1.2.1.1.3.0"})
					reachCls = string(snmpx.ClassifyCheck(upErr, upPdus))
					if reachCls == string(snmpx.CheckOK) {
						idPdus, idErr := snmpx.Get(target, params, auth, []string{"1.3.6.1.2.1.1.2.0", "1.3.6.1.2.1.1.1.0"})
						if snmpx.ClassifyCheck(idErr, idPdus) == snmpx.CheckOK {
							for _, p := range idPdus {
								if strings.HasPrefix(p.OID, "1.3.6.1.2.1.1.2.0") {
									if p.Type == "OID" {
										sysObjID = strings.TrimPrefix(string(p.Bytes), ".")
									} else if sv, ok := p.PrintableString(); ok {
										sysObjID = strings.TrimPrefix(sv, ".")
									}
								} else if strings.HasPrefix(p.OID, "1.3.6.1.2.1.1.1.0") {
									if sv, ok := p.PrintableString(); ok {
										sysDescr = sv
									}
								}
							}
							identityOK = sysObjID != ""
						} else {
							reachCls = string(snmpx.ClassifyCheck(idErr, idPdus))
						}
					}
				} else {
					reachCls = "invalid_credential"
				}
			} else {
				reachCls = "decrypt_failed"
			}
		} else {
			reachCls = "invalid_reference"
		}
	}

	// ---- 缺步推导（服务端按真实状态逐项判，客户端报文不参与）----
	nm, mn := dev.Name, dev.MgmtIP
	if nm == "" || mn == "" || dev.DeviceType == "" {
		missing = append(missing, "基本信息（名称/管理 IP/设备类型须齐）")
	}
	if dev.SnmpVersion == nil || *dev.SnmpVersion == "" || dev.CredentialID == nil {
		missing = append(missing, "凭据绑定（SNMP 版本与凭据档案须齐）")
	}
	if reachCls != string(snmpx.CheckOK) {
		note := map[string]string{string(snmpx.CheckTimeoutUnreach): snmpx.CheckNote(snmpx.CheckTimeoutUnreach),
			string(snmpx.CheckAuthFailed): snmpx.CheckNote(snmpx.CheckAuthFailed),
			string(snmpx.CheckViewNoData): snmpx.CheckNote(snmpx.CheckViewNoData),
			"no_credential":               "设备未引用凭据档案（步2 未完成）",
			"invalid_reference":           "凭据档案不存在或已吊销", "decrypt_failed": "凭据解密失败（审计已留痕）", "invalid_credential": "凭据档案与会话构造失败"}[reachCls]
		verifyNote = fmt.Sprintf("落档重验未过（%s：%s）", reachCls, note)
		missing = append(missing, "连通与分类巡检——"+verifyNote)
	} else if !identityOK {
		missing = append(missing, "连通与分类巡检——身份识别未取得 sysObjectID")
	}
	if modulesSaved == 0 || moduleErr != "" {
		msg := "采集模块选择（至少勾选一个模块）"
		if moduleErr != "" {
			msg += "——" + moduleErr
		}
		missing = append(missing, msg)
	}
	// MIB 匹配（6.1.5 步4：型号齐才判；unmatched 标红阻断默认集生成→落档未完成）
	mibStatus := ""
	mibNote := ""
	var identity *repo.IdentityBackfill
	if req.IdentityApply && identityOK {
		identity = &repo.IdentityBackfill{SysObjectID: &sysObjID}
		if sysDescr != "" {
			identity.SysDescr = &sysDescr
		}
		if dev.Vendor == "" {
			if vs, _ := vendorFromSysObjectID(sysObjID); vs != "" {
				identity.Vendor = &vs
			}
		}
	}
	matchDev := *dev
	if identity != nil && identity.Vendor != nil {
		matchDev.Vendor = *identity.Vendor
	}
	if b, err := s.DB.MatchMibBaseline(matchDev.Vendor, matchDev.Model, ptrStr(matchDev.Firmware)); err == nil {
		if b != nil {
			mibStatus = model.MibMatchMatched
			mibNote = fmt.Sprintf("基线登记命中 #%d（source_level=%s）", b.ID, b.SourceLevel)
		} else {
			mibStatus = model.MibMatchUnmatched
			mibNote = "无 MIB—固件基线登记：标红并阻断默认集生成（6.1.5 步4）"
			missing = append(missing, "MIB 匹配——"+mibNote)
		}
	} else {
		mibStatus = model.MibMatchUnmatched
		mibNote = "厂商/型号未回填，MIB 匹配未判（身份识别回填后重新巡检）"
		missing = append(missing, "MIB 匹配——"+mibNote)
	}
	if dev.CollectTier == "" || dev.DataMode == "" {
		missing = append(missing, "采集计划（采集档与数据模式须齐）")
	}
	if dev.HostID == nil || dev.CollectorInstanceID == nil {
		missing = append(missing, "归属主机/采集器（采集归属唯一，须主机与采集类实例齐——6.3.3）")
	}

	status := model.OnboardingComplete
	if len(missing) > 0 {
		status = model.OnboardingIncomplete
	}
	nd, err := s.DB.SetDeviceOnboardingWithAudit(id, repo.OnboardingWriteParams{
		Status: status, MissingSteps: missing, MibMatch: &mibStatus, Ifindex: &req.IfindexPersistent,
		Identity: identity,
	}, actor)
	if err != nil {
		if err == repo.ErrDeviceNotFound {
			errBody(c, http.StatusNotFound, "not_found", "设备不存在", nil)
			return
		}
		errBody(c, http.StatusUnprocessableEntity, "invalid_onboarding", err.Error(), nil)
		return
	}
	out := s.deviceOut(nd)
	out["missing_steps_detail"] = missing
	out["mib_match_note"] = mibNote
	if verifyNote != "" {
		out["verify_note"] = verifyNote
	}
	c.JSON(http.StatusOK, gin.H{
		"data": out, "generated_at": nowMs(),
		"note": "落档=服务端重验+真实缺步推导（缺步非空→incomplete，与建档/导入口径一致）；巡检结论不收客户端报文，无造假通道；全程 device_onboard 审计留痕",
	})
}

func intPtr(i int) *int { return &i }

// ptrStr 指针字符串解引用（nil→空串）。
func ptrStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// moduleDefFor 登记表访问（RegistryModule 导出访问器——configgen 同源，禁在 API 层复制对象清单）。
func moduleDefFor(name string) *configgen.ModuleDef { return configgen.RegistryModule(name) }
