// ops.go —— 写侧主链（WP-06）：建/改 draft → validate →（dispatch 归既有链）→ 漂移对账 →
//
//	收编两步 → 公开回滚。语义出处逐条标 SPEC 9.3 / §8 / §3.5 / §4.5。
package configedit

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
	"mibui-fusion/backend/internal/service/dispatch"
	"mibui-fusion/backend/internal/sshx"
)

// ---- 建草稿（§4.5：POST /api/config-targets/:id/drafts，base_version_id+content）----

// DraftCreate 建 edited draft。base 存在时承继其产物元数据（module/auth 面跟着 base 走，
// edited_inherit 标记显形；内容结构级变更由 dispatch editFaceGate/validate 按真内容拦）。
// 返回（版本, 是否新建；同哈希既有版本=幂等返回 created=false）。
func (s *Service) DraftCreate(targetID int64, content string, baseVersionID *int64,
	createdBy *int64, actor repo.AuditActor) (*model.ConfigVersion, bool, error) {
	target, err := s.db.GetConfigTarget(targetID)
	if err != nil {
		return nil, false, err
	}
	if target == nil {
		return nil, false, errNotFound("配置目标不存在")
	}
	var baseVR json.RawMessage
	if baseVersionID != nil {
		base, err := s.db.GetConfigVersion(*baseVersionID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, false, errUnprocessable("invalid_base", "base_version_id 指向的版本不存在")
			}
			return nil, false, err
		}
		if base == nil || base.TargetID != targetID {
			return nil, false, errUnprocessable("invalid_base",
				fmt.Sprintf("base 版本不属于本目标（base.target=%d ≠ target %d）——编辑 base 必须是同一配置目标的版本", baseTargetOf(base), targetID))
		}
		// 承继 base 产物元数据 + edited_inherit 标记（编辑链不重推 module 清单；内容面一致性由闸保证）
		baseVR = inheritArtifact(base)
	}
	vid, created, err := s.db.CreateEditedVersion(targetID, content, baseVersionID, baseVR, createdBy, actor)
	if err != nil {
		var conflict *repo.ErrContentHashConflict
		if errors.As(err, &conflict) {
			ver, gerr := s.db.GetConfigVersion(conflict.ExistingVersionID)
			if gerr == nil && ver != nil {
				return ver, false, nil // 同内容幂等200，与注释契约一致
			}
		}
		return nil, false, err
	}
	ver, err := s.db.GetConfigVersion(vid)
	if err != nil {
		return nil, false, err
	}
	return ver, created, nil
}

func baseTargetOf(v *model.ConfigVersion) int64 {
	if v == nil {
		return -1
	}
	return v.TargetID
}

// inheritArtifact base 版本 validation_result 承继（artifact 元数据 + edited_inherit 标记；
// checks 不承继——五项 P0 是针对 base 内容的下发时点结果，对本 draft 不冒充已验）。
func inheritArtifact(base *model.ConfigVersion) json.RawMessage {
	var vr map[string]json.RawMessage
	if len(base.ValidationResult) > 0 {
		_ = json.Unmarshal(base.ValidationResult, &vr)
	}
	art, ok := vr["artifact"]
	if !ok || len(art) == 0 {
		return nil // base 无产物元数据（如收编来源）——如实不承继
	}
	out, _ := json.Marshal(map[string]any{
		"artifact":       json.RawMessage(art),
		"edited_inherit": map[string]any{"from_version": base.ID, "from_version_no": base.VersionNo},
	})
	return out
}

// DraftUpdate 改 draft（§4.5：仅 draft 可改，非 draft 返 409；内容重算哈希，版本号不变）。
func (s *Service) DraftUpdate(versionID int64, content string, actor repo.AuditActor) (*model.ConfigVersion, error) {
	ver, err := s.db.UpdateDraftVersion(versionID, content, actor)
	if err != nil {
		return nil, err
	}
	return ver, nil
}


// anchorInstance external目标锚实例回退（categraf插件配置：版本artifact.anchor_instance_id）。
func (s *Service) anchorInstance(target *model.ConfigTarget) *model.ComponentInstance {
	aid, err := s.db.GetActiveVersionID(target.ID)
	if err != nil || aid == 0 { return nil }
	ver, err := s.db.GetConfigVersion(aid)
	if err != nil || ver == nil { return nil }
	var vr struct{ Artifact json.RawMessage `json:"artifact"` }
	_ = json.Unmarshal(ver.ValidationResult, &vr)
	var a struct{ AnchorInstanceID int64 `json:"anchor_instance_id"` }
	_ = json.Unmarshal(vr.Artifact, &a)
	if a.AnchorInstanceID == 0 { return nil }
	inst, err := s.db.GetInstanceByID(a.AnchorInstanceID)
	if err != nil { return nil }
	return inst
}

// ---- 漂移对账（§4.5：POST /api/config-targets/:id/drift-check；§8：只比哈希、只标不覆盖）----

// DriftCheckResult 对账回执（API 出参；结果行已落 config_drift_checks）。
type DriftCheckResult struct {
	TargetID           int64           `json:"target_id"`
	CheckVia           string          `json:"check_via"` // ssh_fetch（agent_hash 通道归 WP-05/10）
	Result             string          `json:"result"`    // in_sync|drifted|host_unreachable|never_dispatched
	PlatformActiveHash *string         `json:"platform_active_hash"`
	HostObservedHash   *string         `json:"host_observed_hash"`
	DiffSummary        json.RawMessage `json:"diff_summary,omitempty"`
	CheckedAt          int64           `json:"checked_at"`
	Note               string          `json:"note,omitempty"`
}

// DriftCheck 漂移对账：平台侧 active（cred:// 回填态哈希——与主机落盘同口径）vs 主机侧
// sha256sum。哈希不一致才拉全文做行级 diff 摘要（全文算完即弃，只留摘要）；只标不自动覆盖。
func (s *Service) DriftCheck(targetID int64, triggeredBy string, actor repo.AuditActor) (*DriftCheckResult, error) {
	target, err := s.db.GetConfigTarget(targetID)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, errNotFound("配置目标不存在")
	}
	var inst *model.ComponentInstance
	if target.InstanceID == nil {
		inst = s.anchorInstance(target)
		if inst == nil {
			return nil, errUnprocessable("no_instance_target",
				"目标无实例载体且无锚实例（external_generation_target）——漂移对账无通道")
		}
	} else {
		var err error
		inst, err = s.db.GetInstanceByID(*target.InstanceID)
		_ = err
	}
	if err != nil || inst == nil {
		return nil, errUnprocessable("instance_missing", "目标实例不可读——漂移对账无主机可查")
	}

	res := &DriftCheckResult{TargetID: targetID, CheckVia: "ssh_fetch", CheckedAt: nowMs()}

	// 平台侧：active 内容回填态哈希（引用态与落盘态对账同口径——deploy 引擎 write_file 同款）
	var resolvedActive *string
	var activeID int64
	if aid, err := s.db.GetActiveVersionID(targetID); err != nil {
		return nil, err
	} else if aid != 0 {
		activeID = aid
		ver, err := s.db.GetConfigVersion(activeID)
		if err != nil || ver == nil {
			return nil, errUnprocessable("active_unreadable", "现行 active 版本不可读")
		}
		resolved, _, err := deploy.ResolveCredRefs(s.db, s.mk, actor.ID, "configedit-drift-check", ver.Content)
		if err != nil {
			return nil, errUnprocessable("active_cred_resolve_failed",
				"平台 active 内容 cred:// 回填失败——对账基线不可得（凭据档案缺失或解密失败，已审计）: "+err.Error())
		}
		sum := sha256.Sum256([]byte(resolved))
		h := hex.EncodeToString(sum[:])
		res.PlatformActiveHash = &h
		resolvedActive = &resolved
	}

	// 主机侧：通道 + 存在性 + 哈希
	ch, closeCh, err := s.openChannel(inst.HostID)
	if err != nil {
		res.Result = model.DriftHostUnreachable
		res.Note = "通道不可用（凭据/指纹/网络）: " + err.Error() + "——结果落库 host_unreachable"
		s.record(target, res, triggeredBy, actor)
		return res, nil
	}
	defer closeCh()
	hostPath := dispatch.NormalizeDeployPath(s.cfg.DeployRoot, target.FilePath, target.ComponentKey)
	if idx := strings.LastIndex(target.FilePath, "/input."); idx >= 0 {
		hostPath = s.cfg.DeployRoot + "/etc/categraf/" + target.FilePath[idx+1:]
	}
	exists, err := remoteFileExists(ch, hostPath)
	if err != nil {
		res.Result = model.DriftHostUnreachable
		res.Note = "存在性探测失败: " + err.Error() + "——结果落库 host_unreachable"
		s.record(target, res, triggeredBy, actor)
		return res, nil
	}
	if !exists {
		// 主机文件缺失：有 active=漂移（文件丢了也是漂移——诚实显形）；无 active=never_dispatched
		if res.PlatformActiveHash != nil {
			res.Result = model.DriftDrifted
			res.Note = fmt.Sprintf("主机侧文件不存在（平台有 active #%d）——漂移显形，处置归人（收编无素材/按版本重下发收敛）", activeID)
		} else {
			res.Result = model.DriftNeverDispatched
			res.Note = "主机侧文件不存在且平台无 active——从未经下发/收编通道落地"
		}
		s.record(target, res, triggeredBy, actor)
		return res, nil
	}
	hctx, hcancel := remoteCtx()
	hh, err := ch.RemoteHash(hctx, hostPath)
	hcancel()
	if err != nil {
		res.Result = model.DriftHostUnreachable
		res.Note = "远端哈希计算失败: " + err.Error() + "——结果落库 host_unreachable"
		s.record(target, res, triggeredBy, actor)
		return res, nil
	}
	res.HostObservedHash = &hh

	// 判定（只比哈希；不一致才拉全文留 diff 摘要——算完即弃）
	switch {
	case res.PlatformActiveHash == nil:
		res.Result = model.DriftNeverDispatched
		res.Note = "平台无 active（从未经 dispatch/收编通道生效）——主机现况哈希已留档（收编素材位）"
	case hh == *res.PlatformActiveHash:
		res.Result = model.DriftInSync
		res.Note = "主机哈希与平台 active 回填态一致（对账基线=cred:// 回填后内容，落盘同口径）"
	default:
		res.Result = model.DriftDrifted
		res.Note = "主机哈希与平台 active 不一致——漂移显形，只标不自动覆盖；处置二选一归人（收编经人确认生效 / 按版本回滚收敛）"
		if sum := s.driftDiffSummary(ch, hostPath, resolvedActive); sum != nil {
			res.DiffSummary = sum
		}
	}
	s.record(target, res, triggeredBy, actor)
	return res, nil
}

// record 对账结果落库（失败不吞——对账写了结果行才算发生）。
func (s *Service) record(target *model.ConfigTarget, res *DriftCheckResult, triggeredBy string, actor repo.AuditActor) {
	if _, err := s.db.RecordDriftCheck(target.ID, res.CheckVia, res.PlatformActiveHash, res.HostObservedHash,
		res.Result, string(res.DiffSummary), triggeredBy, actor); err != nil {
		res.Note += "；落库失败: " + err.Error()
	}
}

// driftDiffSummary 拉 host 全文做行级 diff 摘要（算完即弃——全文不出本函数，只回摘要 JSON）。
func (s *Service) driftDiffSummary(ch sshx.Channel, hostPath string, resolvedActive *string) json.RawMessage {
	if resolvedActive == nil {
		return nil
	}
	ctx, cancel := remoteCtx15()
	defer cancel()
	raw, err := ch.FetchFile(ctx, hostPath, s.cfg.FetchCap)
	if err != nil {
		b, _ := json.Marshal(map[string]any{"fetch_error": err.Error(),
			"note": "差异全文拉取失败（只标不覆盖不受影响；下次对账重试）"})
		return b
	}
	d := lineDiff(*resolvedActive, string(raw))
	b, _ := json.Marshal(d)
	return b
}

// ---- 收编（§4.5：POST adopt + adopt-confirm；SPEC 9.3：拉全文建 imported draft，人确认特例生效）----

// AdoptResult 收编回执。
type AdoptResult struct {
	Version        *model.ConfigVersion `json:"version"`
	Created        bool                 `json:"created"`
	CredRefsMapped int                  `json:"cred_refs_mapped"`
	DiffSummary    json.RawMessage      `json:"diff_summary,omitempty"`
	Note           string               `json:"note,omitempty"`
}

// Adopt 收编第一步：SSH 拉主机现存配置全文 → 凭据材料反向映射为 cred:// 引用记法（明文禁入库）→
// 建 origin=imported_from_host 的 draft（人确认前不生效）。与 active 的行级 diff 随回执显形。
func (s *Service) Adopt(targetID int64, createdBy *int64, actor repo.AuditActor) (*AdoptResult, error) {
	target, err := s.db.GetConfigTarget(targetID)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, errNotFound("配置目标不存在")
	}
	if target.InstanceID == nil {
		return nil, errUnprocessable("no_instance_target",
			"目标无实例载体（external_generation_target）——收编一期走 SSH 拉全文，无实例无通道")
	}
	inst, err := s.db.GetInstanceByID(*target.InstanceID)
	if err != nil || inst == nil {
		return nil, errUnprocessable("instance_missing", "目标实例不可读——收编无主机可拉")
	}
	ch, closeCh, err := s.openChannel(inst.HostID)
	if err != nil {
		return nil, errUnprocessable("channel_unavailable", "收编通道不可用（凭据/指纹/网络）: "+err.Error())
	}
	defer closeCh()
	hostPath := dispatch.NormalizeDeployPath(s.cfg.DeployRoot, target.FilePath, target.ComponentKey)
	if idx := strings.LastIndex(target.FilePath, "/input."); idx >= 0 {
		hostPath = s.cfg.DeployRoot + "/etc/categraf/" + target.FilePath[idx+1:]
	}
	ctx, cancel := remoteCtx()
	defer cancel()
	raw, err := ch.FetchFile(ctx, hostPath, s.cfg.FetchCap)
	if err != nil {
		return nil, errUnprocessable("fetch_failed", "主机配置全文拉取失败: "+err.Error())
	}
	content, mapped, err := s.mapCredsToRefs(string(raw), actor)
	if err != nil {
		return nil, err
	}

	// 与 active 的行级 diff（引用态对引用态——两侧同为 cred:// 记法口径）
	var diffSummary json.RawMessage
	var activeID int64
	if activeID, err = s.db.GetActiveVersionID(targetID); err == nil && activeID != 0 {
		if av, err := s.db.GetConfigVersion(activeID); err == nil && av != nil {
			d := lineDiff(av.Content, content)
			diffSummary, _ = json.Marshal(d)
		}
	}

	vid, created, err := s.db.CreateAdoptedVersion(targetID, content, boolPtr(activeID != 0, activeID),
		mapped > 0, diffSummary, createdBy, actor)
	if err != nil {
		return nil, err
	}
	ver, err := s.db.GetConfigVersion(vid)
	if err != nil {
		return nil, err
	}
	note := "收编 draft 已建（origin=imported_from_host，人确认前不生效）；确认走 POST /api/config-versions/:id/adopt-confirm（特例直置 active，action=adopt）"
	if !created {
		// FT-2 修复（2026-11-05）：同哈希冲突分支修复后本 note 可达；既有版本可能是任意 origin/
		// 状态（UNIQUE(target_id,content_hash) 目标级判定），措辞从「既有收编 draft」订正为「既有版本」
		//——版本对象内 origin/status 为真值，客户端按回执判断。
		note = "主机内容与既有版本哈希相同——幂等返回既有版本（不重复计版本）"
	}
	if mapped > 0 {
		note += fmt.Sprintf("；凭据材料已反向映射为 cred:// 引用 %d 处（明文禁入平台库——SPEC 13.2）", mapped)
	}
	return &AdoptResult{Version: ver, Created: created, CredRefsMapped: mapped, DiffSummary: diffSummary, Note: note}, nil
}

func boolPtr(cond bool, v int64) *int64 {
	if !cond {
		return nil
	}
	return &v
}

// mapCredsToRefs 凭据材料反向映射：逐档案解密（必经审计）→ 精确匹配替换为 cred:// 记法。
// v2c：community → cred://<id>；v3：槽位 auth/priv → cred://<id>#auth|#priv。
// 映射后校验已知秘密零残留；主机文件中不属任何凭据档案的字面材料无法识别（边界：人确认闸+审计兜底）。
func (s *Service) mapCredsToRefs(content string, actor repo.AuditActor) (string, int, error) {
	creds, err := s.db.ListCredentialsFullForAdopt()
	if err != nil {
		return "", 0, err
	}
	type known struct{ val string }
	secrets := []known{}
	mapped := 0
	for _, c := range creds {
		plain, err := s.mk.DecryptWithAudit(s.db, actor.ID, actor.Name, model.AuditTargetCredential,
			fmt.Sprintf("%d", c.ID), c.SecretEnc)
		if err != nil {
			return "", 0, errUnprocessable("cred_decrypt_failed",
				fmt.Sprintf("凭据档案 %d 解密失败（已审计）——收编中止，禁明文入库", c.ID))
		}
		switch c.Kind {
		case model.CredentialKindSNMPv2c:
			secret := string(plain)
			if secret == "" {
				continue
			}
			secrets = append(secrets, known{val: secret})
			if strings.Contains(content, secret) {
				content = strings.ReplaceAll(content, secret, fmt.Sprintf("cred://%d", c.ID))
				mapped++
			}
		case model.CredentialKindSNMPv3:
			var slots map[string]string
			if json.Unmarshal(plain, &slots) != nil {
				continue
			}
			for _, slot := range []string{"auth", "priv"} {
				if v := slots[slot]; v != "" {
					secrets = append(secrets, known{val: v})
					if strings.Contains(content, v) {
						content = strings.ReplaceAll(content, v, fmt.Sprintf("cred://%d#%s", c.ID, slot))
						mapped++
					}
				}
			}
		}
	}
	// 已知秘密零残留校验（双保险：替换应已覆盖全部出现；残留=映射不完备，收编拒绝）
	for _, k := range secrets {
		if strings.Contains(content, k.val) {
			return "", 0, errUnprocessable("cred_map_incomplete",
				"凭据反向映射后仍有已知秘密材料残留——映射不完备，收编拒绝（禁明文入库，SPEC 13.2）")
		}
	}
	return content, mapped, nil
}

// AdoptConfirm 收编第二步（人确认）：imported draft 特例直置 active（action=adopt 审计）。
func (s *Service) AdoptConfirm(versionID int64, actor repo.AuditActor) (previousActive int64, ver *model.ConfigVersion, err error) {
	previousActive, err = s.db.AdoptActivateVersion(versionID, actor)
	if err != nil {
		return 0, nil, err
	}
	ver, err = s.db.GetConfigVersion(versionID)
	if err != nil {
		return 0, nil, err
	}
	return previousActive, ver, nil
}

// ---- 公开配置回滚（§4.5：POST /api/config-versions/:id/rollback；配置回滚只走 config-versions 通道。
// 件2 部署中心整单回滚配置下发单时经 RollbackLinked 复用本链，rollback_of_order 关联原单）----

// RollbackResult 公开回滚建单回执。
type RollbackResult struct {
	OrderID int64                     `json:"order_id"`
	Replay  bool                      `json:"replay"`
	Plan    *model.DispatchTargetPlan `json:"plan"`
	Note    string                    `json:"note"`
}

// Rollback 建 rollback 订单（restore 显式指向历史版本——SPEC 10.3 版本单调唯一例外）：
// 同一下发通道同一状态机（备份→cred:// 回填落盘→生效矩阵动作→三步终判），restore 落地且终判
// 无判败 → 恢复版本推回 active（回滚恢复特例，PromoteRestored）。回滚不做下发五项校验/闸二闸四
// （恢复已知安全态是恢复动作——SPEC 11.7 同款语义；生效矩阵锁定仍拦截：无生效动作对象不许动主机）。
func (s *Service) Rollback(versionID int64, actor repo.AuditActor) (*RollbackResult, error) {
	return s.RollbackLinked(versionID, 0, actor)
}

// RollbackLinked 同 Rollback，并把回滚单关联到原订单（件2 部署中心整单回滚：配置下发单回到下发前的
// 生效版本；rollbackOfOrder=0 时与 Rollback 逐字节同计划——rollback_of_order omitempty 不进哈希原文）。
func (s *Service) RollbackLinked(versionID, rollbackOfOrder int64, actor repo.AuditActor) (*RollbackResult, error) {
	ver, err := s.db.GetConfigVersion(versionID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errNotFound("配置版本不存在")
		}
		return nil, err
	}
	if ver == nil {
		return nil, errNotFound("配置版本不存在")
	}
	target, err := s.db.GetConfigTarget(ver.TargetID)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, errUnprocessable("target_missing", "版本所属配置目标不可读")
	}
	if target.InstanceID == nil {
		if inst := s.anchorInstance(target); inst != nil {
			target.InstanceID = &inst.ID
			if target.ComponentKey == "" { target.ComponentKey = "categraf" }
		}
	}
	if target.ComponentKey == "" || target.InstanceID == nil {
		return nil, errUnprocessable("no_instance_target", "目标无组件实例归属且无锚实例——回滚拦截")
	}
	switch ver.Status {
	case model.CVStatusActive, model.CVStatusSuperseded, model.CVStatusRolledBack:
		// 曾生效版本方可作恢复目标（draft/generated 走 dispatch 链——五项校验+三闸不豁免）
	default:
		return nil, errUnprocessable("rollback_target_invalid",
			fmt.Sprintf("版本状态 %s 不可作回滚目标（须为曾生效版本 active/superseded/rolled_back）；未生效内容走 dispatch 链", ver.Status))
	}
	inst, err := s.db.GetInstanceByID(*target.InstanceID)
	if err != nil || inst == nil {
		return nil, errUnprocessable("instance_missing", "目标实例不可读——回滚无生效对象")
	}
	unit := inst.UnitName
	if unit == "" {
		return nil, errUnprocessable("unit_missing", "实例无 unit_name（生效动作对象缺失）——按生效矩阵动作无对象，拦截")
	}
	effect, err := dispatch.EffectForConfigTarget(s.db, target)
	if err != nil {
		return nil, err
	}
	if effect == nil {
		return nil, errUnprocessable("effect_matrix_missing",
			fmt.Sprintf("组件 %s 无生效矩阵条目——未核实组件回滚锁定（恢复动作同样要按矩阵重新生效）", target.ComponentKey))
	}
	if effect.Verified == 0 {
		return nil, errUnprocessable("effect_matrix_locked",
			fmt.Sprintf("组件 %s×%s 生效方式 pending_verify——回滚锁定（未核实组件禁动主机）", target.ComponentKey, effect.ConfigKind))
	}
	activeID, err := s.db.GetActiveVersionID(target.ID)
	if err != nil {
		return nil, err
	}
	credBearing := strings.Contains(ver.Content, "cred://")
	plan := &model.DispatchTargetPlan{
		OrderType:             model.OrderTypeRollback,
		ExecMode:              model.ExecModeExec,
		ConfigVersionID:       ver.ID,
		TargetID:              target.ID,
		ComponentKey:          target.ComponentKey,
		ComponentID:           inst.ComponentID,
		Carrier:               target.Carrier,
		CredentialBearing:     credBearing,
		ContentHash:           ver.ContentHash,
		Effect:                model.EffectActionPlan{ConfigKind: effect.ConfigKind, EffectAction: effect.EffectAction, EffectMode: effect.EffectMode, EffectSignal: effect.EffectSignal, Verified: effect.Verified},
		RollbackBaseVersionID: activeID,
		RollbackOfOrder:       rollbackOfOrder,
		PromoteRestored:       true,
		Slices: []model.DispatchSlice{{
			HostID: inst.HostID, InstanceID: &inst.ID, InstanceName: inst.Name,
			FilePath: func() string {
				if idx := strings.LastIndex(target.FilePath, "/input."); idx >= 0 {
					return s.cfg.DeployRoot + "/etc/categraf/" + target.FilePath[idx+1:]
				}
				return dispatch.NormalizeDeployPath(s.cfg.DeployRoot, target.FilePath, target.ComponentKey)
			}(),
			UnitName: unit,
			//  实证修复：docker 实例必须带 ContainerName——生效分派以此判
			// docker 通道（旗标型走 compose 重建、其余走容器重启）；此前回滚片
			// 只填 UnitName，docker 实例被误赶 systemd 重启路径（实测 exit 5
			// unit 不存在），一切 docker 承载目标的公开回滚都落不了地。
			ContainerName: inst.ContainerName,
		}},
	}
	promoteNote := fmt.Sprintf("公开配置回滚（restore=版本 v%d，hash %.16s…）→ 同一通道落地+按矩阵重新生效+三步终判；restore 达成后恢复版本推回 active（回滚恢复特例）", ver.VersionNo, ver.ContentHash)
	if activeID == ver.ID {
		promoteNote = fmt.Sprintf("公开配置回滚（restore=现行 active v%d）——按当前版本重下发收敛（SPEC §8 漂移处置口之一）", ver.VersionNo)
	}
	plan.Notes = append(plan.Notes, promoteNote,
		"粒度定版点 3：回滚以整文件为粒度；回执与回滚源证据同自动回滚链（无第二套回滚机制）")
	if rollbackOfOrder != 0 {
		plan.Notes = append(plan.Notes, fmt.Sprintf("整单回滚原配置下发单 #%d（部署中心发起；回到下发前的生效版本）", rollbackOfOrder))
	}
	steps := dispatch.BuildDispatchSteps(plan)
	planJSON, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(planJSON)
	orderID, replay, err := s.db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeRollback, PlanHash: "rb-manual-" + hex.EncodeToString(sum[:]),
		Targets: planJSON, Steps: steps, CreatedBy: actor.ID, Actor: actor,
	})
	if err != nil {
		return nil, err
	}
	if !replay {
		detail, _ := json.Marshal(map[string]any{
			"version_id": ver.ID, "target_id": target.ID, "order_id": orderID,
			"restore_version_no": ver.VersionNo, "current_active": activeID,
			"rollback_of_order": rollbackOfOrder,
			"note":              "公开配置回滚建单（config-versions 通道；rollback_of_order 非 0=部署中心整单回滚配置下发单）",
		})
		_ = s.db.AppendAudit(repo.AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionConfigRollback,
			TargetType: model.AuditTargetConfigVersion, TargetID: fmt.Sprintf("%d", ver.ID), Detail: detail,
		})
	}
	return &RollbackResult{OrderID: orderID, Replay: replay, Plan: plan,
		Note: "回滚订单已建（幂等键=计划哈希）；执行归引擎异步：备份→cred:// 回填 0600 落盘→生效矩阵动作→三步终判；restore 达成后恢复版本推回 active"}, nil
}
