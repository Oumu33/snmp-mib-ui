// oidtest.go —— 单设备 OID 实测（B13，WP-03 T10）：走 snmpx 直连 + 设备档案凭据（禁用户手填凭据），
// 默认 GET（标量 .0 由界面/入参携带；表对象可选 walk 子树，受大表黑名单拦截），立即返回出值/类型/耗时，
// 每次实测留痕 audit_log（谁/何时/哪台/OID/分类/原值，可被根因定位回查）。
// 黑名单护栏复用 configgen.ValidateBlacklist 同一实现（对一切路径生效——6.3.4/8.4），零重复定义。
// 任务化注记：本端点同步回结果（单点 GET/walk 秒级完成）；任务中心任务行归 B4 批次（GET /api/tasks/:id 维持 501）。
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

const oidTestWalkRowCap = 100 // walk 硬顶行数（黑名单之外的子树 walk 也受截断护栏）

// blacklistTableOIDs 大表黑名单 OID（实测面用副本：拦「子树根落在黑名单表内」的任意前缀 walk——
// configgen 的表级 walk 集恒为表根 OID 无需前缀判定，而实测面允许手传任意子树根，须前缀拦截）。
// 副本与权威登记表的同步由 TestBlacklistReplicaMatchesConfiggen 单测强制（逐条过 configgen.ValidateBlacklist 预言机）；
// configgen 侧新增黑名单表时该预言机不拦副本（副本⊆登记表），改判须同步本表并跑单测复核。
var blacklistTableOIDs = []string{
	"1.3.6.1.2.1.4.20",       // ipAddrTable（RFC 1213，本机地址表）
	"1.3.6.1.2.1.4.21",       // ipRouteTable（RFC 1213，路由表）
	"1.3.6.1.2.1.4.22",       // ipNetToMediaTable（RFC 1213，ARP 表）
	"1.3.6.1.2.1.17.4.3",     // dot1dTpFdbTable（RFC 1493，FDB）
	"1.3.6.1.2.1.17.7.1.2.2", // dot1qTpFdbTable（RFC 4363，Q-BRIDGE FDB）
}

// wholeTreePrefixes 整树 walk 前缀（≤7 段视为树级 walk——6.3.4 黑名单；与 configgen 登记表同源）。
var wholeTreePrefixes = []string{"1.3.6.1.2", "1.3.6.1", "1.3", "1"}

// oidSegCount OID 段数。
func oidSegCount(oid string) int { return strings.Count(oid, ".") + 1 }

// oidTestBlacklistGuard 黑名单护栏（复用 configgen ⑤ walk 范围护栏 + 实测面前缀扩展）：
// ① 树级闸：root ≤ mib-2（≤6 段）为树级 walk → 拦（实测发现即修：mib-2=1.3.6.1.2.1 本身 6 段，
//
//	configgen 前缀清单未含它而生成器 walk 集恒为表根不会触达；实测面手传任意根必须段数判定——
//	mibsem 注记「≤7 段视为树级」与 ifTable=7 段合法 walk 矛盾，按 mib-2 边界取 ≤6 段）；
//
// ② 前缀闸：命中黑名单表 OID（含其子列）→ 拦（实测面允许手传任意子树根，须前缀判定）；
// ③ 预言机闸：configgen.ValidateBlacklist 同一实现复核（root 精确命中/登记表新增项）。
// 文本轮询化护栏不对一次性实测生效（GET/Walk 属按需单点探查，非轮询——6.3.6.4 拦的是轮询集纯度）。
func oidTestBlacklistGuard(oid string) error {
	if oidSegCount(oid) <= 6 {
		return fmt.Errorf("树级 walk %s 禁（≤mib-2 的子树根按整树 walk 拦——6.3.4 黑名单；单点实测只许表/列级子树）", oid)
	}
	for _, pre := range wholeTreePrefixes {
		if oid == pre {
			return fmt.Errorf("整树 walk %s 禁（6.3.4 黑名单；单点实测只许子树级）", oid)
		}
	}
	for _, t := range blacklistTableOIDs {
		if oid == t || strings.HasPrefix(oid, t+".") {
			return fmt.Errorf("大表黑名单 %s：实测子树根落在黑名单表内（6.3.4 禁入常规轮询与全量 walk；只许拓扑专项低频/按需定点查）", t)
		}
	}
	mp := &configgen.ModulePlan{
		Name:        "oid-test",
		IntervalSec: 60,
		Def: &configgen.ModuleDef{
			Name:    "oid-test",
			Scalars: []configgen.ScalarDef{{OID: oid, Name: "probe"}},
		},
		SelectedOID: map[string]bool{oid: true},
	}
	return configgen.ValidateBlacklist(&configgen.DevicePlan{Modules: []*configgen.ModulePlan{mp}})
}

type oidTestRequest struct {
	OID      string `json:"oid"`
	Walk     bool   `json:"walk"`
	WalkRows int    `json:"walk_rows"` // 默认 20，硬顶 100
}

type oidTestValue struct {
	OID      string `json:"oid"`
	Type     string `json:"type"`
	Value    string `json:"value"`
	ValueRaw string `json:"value_raw"` // 数值原文（TimeTicks ticks / Counter64 原值；文本型同 value）
}

func (s *Server) handleOIDTest(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "设备 ID 非法", nil)
		return
	}
	var req oidTestRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	oid := strings.TrimPrefix(strings.TrimSpace(req.OID), ".")
	if oid == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "oid 必填（标量带 .0 实例后缀；表对象可传表 OID 走 walk）", nil)
		return
	}
	for _, seg := range strings.Split(oid, ".") {
		n, err := strconv.Atoi(seg)
		if err != nil || n < 0 {
			errBody(c, http.StatusBadRequest, "bad_request", "oid 须为数字点分十进制（如 1.3.6.1.2.1.1.3.0）", gin.H{"got": oid})
			return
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
	if dev.CredentialID == nil {
		errBody(c, http.StatusUnprocessableEntity, "no_credential", "设备未引用凭据档案（实测凭据只取自设备档案，禁手填）", gin.H{"device_id": id})
		return
	}
	if !req.Walk {
		if err := oidTestBlacklistGuard(oid); err != nil {
			errBody(c, http.StatusUnprocessableEntity, "blacklist_blocked", err.Error(), gin.H{"oid": oid})
			return
		}
	} else {
		if err := oidTestBlacklistGuard(oid); err != nil {
			errBody(c, http.StatusUnprocessableEntity, "blacklist_blocked", "walk 范围护栏拦截：子树根落在黑名单/整树前缀（6.3.4）", gin.H{"oid": oid, "detail": err.Error()})
			return
		}
	}
	rows := 20
	if req.WalkRows > 0 {
		rows = req.WalkRows
	}
	if rows > oidTestWalkRowCap {
		rows = oidTestWalkRowCap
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
	// 解密必进审计（SPEC 13.2）；明文只驻内存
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
	start := time.Now()
	var pdus []snmpx.PDU
	var probeErr error
	params := snmpx.Params{Timeout: 2 * time.Second, Retries: 1}
	target := snmpx.Target{Address: dev.MgmtIP, Port: dev.Port}
	if req.Walk {
		pdus, probeErr = snmpx.Walk(target, params, auth, oid)
		if len(pdus) > rows {
			pdus = pdus[:rows]
		}
	} else {
		pdus, probeErr = snmpx.Get(target, params, auth, []string{oid})
	}
	duration := time.Since(start)
	out := gin.H{
		"device_id": id, "device_name": dev.Name, "mgmt_ip": dev.MgmtIP,
		"oid": oid, "walk": req.Walk, "duration_ms": duration.Milliseconds(),
	}
	cls := string(snmpx.ClassifyCollect(probeErr, pdus))
	if cls == "" {
		cls = "ok" // 采集六分类空串=无失败分类（出值正常）——出参归一为 ok
	}
	if req.Walk {
		cls = string(snmpx.ClassifyCollect(probeErr, pdus)) // walk 同用采集六分类（行截断注记随行）
		if cls == "" {
			cls = "ok"
		}
	}
	note := ""
	if probeErr == nil {
		if len(pdus) == 0 {
			cls = string(snmpx.FailViewBlocked)
			note = "子树 walk 无实例返回（视图无数据/空子树——如实呈现，不冒充成功）"
		}
	} else {
		note = snmpx.SafeError(probeErr)
	}
	out["classification"] = cls
	if note != "" {
		out["note"] = note
	}
	values := make([]oidTestValue, 0, len(pdus))
	for _, p := range pdus {
		v := oidTestValue{OID: p.OID, Type: p.Type}
		switch p.Type {
		case "OctetString":
			if s, ok := p.PrintableString(); ok {
				v.Value, v.ValueRaw = s, s
			} else {
				v.Value = fmt.Sprintf("0x%x", p.Bytes)
				v.ValueRaw = v.Value
			}
		case "NoSuchObject", "NoSuchInstance", "Null", "EndOfMibView":
			v.Value = ""
		default:
			if p.Uint > 0 || p.Int > 0 {
				v.Value = fmt.Sprintf("%d", p.Int)
				v.ValueRaw = fmt.Sprintf("%d", p.Uint)
			} else {
				v.Value, v.ValueRaw = "0", "0"
			}
		}
		values = append(values, v)
	}
	out["values"] = values
	if req.Walk && len(values) == oidTestWalkRowCap {
		out["truncated"] = true
	}
	// 留痕（B13：谁/何时/哪台/OID/分类/原值——根因定位引用位；原值非凭据可留痕，超长截断）
	if b, err := json.Marshal(map[string]any{"oid": oid, "walk": req.Walk, "classification": cls,
		"value_count": len(values), "duration_ms": duration.Milliseconds(), "values": truncateValues(values),
		"credential_id": *dev.CredentialID}); err == nil {
		_ = s.DB.AppendAudit(repo.AuditEntry{
			ActorID: &u.ID, ActorName: u.Username, Action: model.AuditActionDeviceOIDTest,
			TargetType: model.AuditTargetDevice, TargetID: fmt.Sprintf("%d", id), Detail: b,
		})
	}
	// 台账落行（P0-2，0031）：结构化留值/留时间，供选集闸与缺口清单查询
	// （audit 留痕保留作取证链，两者并行不互替）。
	sample := ""
	if len(values) > 0 {
		sample = values[0].Value
		if len(sample) > 256 {
			sample = sample[:256]
		}
	}
	_ = s.DB.RecordOIDTest(&repo.OIDTestRecord{
		DeviceID: id, OID: oid, Walk: req.Walk, Classification: cls,
		ValueSample: sample, ValueCount: len(values),
		DurationMs: duration.Milliseconds(), TestedBy: u.Username,
	})
	c.JSON(http.StatusOK, gin.H{"data": out, "generated_at": nowMs(),
		"note": "实测走设备档案凭据（禁手填）；黑名单护栏与生成引擎同闸（configgen.ValidateBlacklist）；留痕可按设备回查（audit-log?target_type=device&action=device_oid_test）；台账见 GET /api/devices/:id/oid-tests"})
}

// handleListOIDTests GET /api/devices/:id/oid-tests：点测台账读侧（P0-2）。
func (s *Server) handleListOIDTests(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "设备 ID 非法", nil)
		return
	}
	rows, err := s.DB.ListOIDTestRecords(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rows, "total": len(rows), "generated_at": nowMs(),
		"note": "台账口径：(设备,OID) 最近一笔 classification=ok 且 value_count>0 才算点测通过（选集 verified 闸据此判定）"})
}

// truncateValues 留痕原值截断（单值 ≤256 字符，防大文本对象进审计）。
func truncateValues(vs []oidTestValue) []map[string]string {
	out := make([]map[string]string, 0, len(vs))
	trunc := func(s string) string {
		if len(s) > 256 {
			return s[:256] + "…(截断)"
		}
		return s
	}
	for _, v := range vs {
		out = append(out, map[string]string{"oid": v.OID, "type": v.Type, "value": trunc(v.Value)})
	}
	return out
}
