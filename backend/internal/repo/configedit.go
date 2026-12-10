// configedit.go —— 配置管理写侧数据层（WP-06；SPEC 9.3 编辑/收编/漂移/回滚 + DESIGN §3.5 状态机）：
//
//	edited/imported draft 建改（仅 draft 可改）、漂移对账落库、收编确认特例（draft→active 直置——
//	SPEC 3.10「active 推进只许验活通过或收编采纳特例（仅 imported 来源、全程审计）」）与
//	回滚恢复特例（rollback 订单显式指向历史版本——SPEC 10.3 版本单调唯一例外）。
//	全部写路径与审计同事务（audit_log 只增不改）。
package repo

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// ---- 写侧语义错误（API 层映射 HTTP；repo 层只判定不涉状态码） ----

// ErrNotDraft 仅 draft 可改/可确认（PUT 非 draft 返 409——§4.5 契约）。
type ErrNotDraft struct {
	VersionID int64
	Status    string
}

func (e *ErrNotDraft) Error() string {
	return fmt.Sprintf("版本 %d 状态为 %s，仅 draft 可改（非 draft 返 409——§4.5）", e.VersionID, e.Status)
}

// ErrContentHashConflict 与既有版本内容哈希冲突（UNIQUE(target_id,content_hash)——不覆盖、不重复计版本）。
type ErrContentHashConflict struct {
	TargetID          int64
	ExistingVersionID int64
	ExistingVersionNo int64
}

func (e *ErrContentHashConflict) Error() string {
	return fmt.Sprintf("内容与既有版本 #%d（v%d）哈希相同——同内容不重复计版本（UNIQUE(target_id,content_hash)）",
		e.ExistingVersionID, e.ExistingVersionNo)
}

// ErrAdoptOnlyImported 收编确认仅 imported 来源可用（SPEC 9.3）。
type ErrAdoptOnlyImported struct {
	VersionID int64
	Origin    string
}

func (e *ErrAdoptOnlyImported) Error() string {
	return fmt.Sprintf("版本 %d origin=%s——收编确认仅 imported_from_host 来源可用（SPEC 9.3）", e.VersionID, e.Origin)
}

// ErrRestoreTargetInvalid 回滚目标须为曾生效版本（active/superseded/rolled_back）；
// 未生效过的内容（draft/generated）走 dispatch 链（三闸+校验），不走回滚特例。
type ErrRestoreTargetInvalid struct {
	VersionID int64
	Status    string
}

func (e *ErrRestoreTargetInvalid) Error() string {
	return fmt.Sprintf("版本 %d 状态为 %s——回滚目标须为曾生效版本（active/superseded/rolled_back）；未生效内容走 dispatch 链", e.VersionID, e.Status)
}

func contentHashOf(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// hashConflictInTx 事务内查同目标同哈希既有版本（found=false=无冲突）。
func hashConflictInTx(tx *sql.Tx, targetID int64, hash string, excludeVersion int64) (*ErrContentHashConflict, error) {
	var id, vno int64
	q := `SELECT id,version_no FROM config_versions WHERE target_id=? AND content_hash=? AND id<>?`
	err := tx.QueryRow(q, targetID, hash, excludeVersion).Scan(&id, &vno)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ErrContentHashConflict{TargetID: targetID, ExistingVersionID: id, ExistingVersionNo: vno}, nil
}

// CreateEditedVersion 建 edited draft（origin=edited，status=draft；§4.5：base_version_id+content）。
// validationResult 承继 base 版本产物元数据（编辑链不重推 module 清单——内容由 validate/下发闸按真内容核，
// 结构级变更由 contentface 一致性闸拦截；承继标记 edited_inherit 显形，不冒充生成链产物）。
func (d *DB) CreateEditedVersion(targetID int64, content string, baseVersionID *int64,
	validationResult json.RawMessage, createdBy *int64, actor AuditActor) (versionID int64, created bool, err error) {
	hash := contentHashOf(content)
	// wizardcfg 线修复（2026-10-31，E2E 实测发现）：同哈希冲突原实现把 conflict 丢弃后返回
	// (0, false, nil)——调用方拿 vid=0 续查 ErrNoRows 变 404「对象不存在」，与 §4.5 已注册的
	// UNIQUE(target_id,content_hash)→409 契约相悖。冲突须如实上抛（writeEditError 映射
	// 409+existing_version_id；向导编辑流据此采用既有同内容版本，幂等不重复计版本）。
	if conflict, cerr := d.hashConflict(targetID, hash, 0); cerr != nil {
		return 0, false, cerr
	} else if conflict != nil {
		return 0, false, conflict
	}
	err = d.Write(func(tx *sql.Tx) error {
		var maxNo sql.NullInt64
		if err := tx.QueryRow(`SELECT MAX(version_no) FROM config_versions WHERE target_id=?`, targetID).Scan(&maxNo); err != nil {
			return err
		}
		ts := now()
		res, err := tx.Exec(`INSERT INTO config_versions(target_id,version_no,origin,base_version_id,content,content_hash,
		    validation_result,status,created_by,created_at)
		    VALUES(?,?,?,?,?,?,?, 'draft',?,?)`,
			targetID, maxNo.Int64+1, model.CVOriginEdited, baseVersionID, content, hash,
			nullJSON(validationResult), createdBy, ts)
		if err != nil {
			return fmt.Errorf("落 edited draft: %w", err)
		}
		if versionID, err = res.LastInsertId(); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"target_id": targetID, "version_id": versionID, "version_no": maxNo.Int64 + 1,
			"base_version_id": baseVersionID, "content_hash": hash[:16] + "…",
			"note": "建 edited draft（origin=edited status=draft；平台为唯一事实源——编辑永远在平台侧版本上）",
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionConfigDraftCreate,
			TargetType: model.AuditTargetConfigVersion, TargetID: fmt.Sprintf("%d", versionID), Detail: detail,
		})
	})
	return versionID, err == nil, err
}

// hashConflict 无事务版（写路径先查后插的冲突预检；与 hashConflictInTx 同一判定）。
func (d *DB) hashConflict(targetID int64, hash string, excludeVersion int64) (*ErrContentHashConflict, error) {
	var id, vno int64
	err := d.QueryRow(`SELECT id,version_no FROM config_versions WHERE target_id=? AND content_hash=? AND id<>?`,
		targetID, hash, excludeVersion).Scan(&id, &vno)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ErrContentHashConflict{TargetID: targetID, ExistingVersionID: id, ExistingVersionNo: vno}, nil
}

// UpdateDraftVersion 改 draft（§4.5：仅 draft 可改，非 draft 返 409；内容重算哈希，版本号不变）。
func (d *DB) UpdateDraftVersion(versionID int64, content string, actor AuditActor) (*model.ConfigVersion, error) {
	var status, origin string
	var targetID int64
	if err := d.QueryRow(`SELECT status,origin,target_id FROM config_versions WHERE id=?`, versionID).
		Scan(&status, &origin, &targetID); err != nil {
		return nil, fmt.Errorf("版本 %d 不可读: %w", versionID, err)
	}
	if status != model.CVStatusDraft {
		return nil, &ErrNotDraft{VersionID: versionID, Status: status}
	}
	hash := contentHashOf(content)
	if conflict, err := d.hashConflict(targetID, hash, versionID); err != nil || conflict != nil {
		return nil, err
	}
	err := d.Write(func(tx *sql.Tx) error {
		// 状态复核在事务内再做一次（读后写窗口内他端迁移即拒——乐观语义）
		var cur string
		if err := tx.QueryRow(`SELECT status FROM config_versions WHERE id=?`, versionID).Scan(&cur); err != nil {
			return err
		}
		if cur != model.CVStatusDraft {
			return &ErrNotDraft{VersionID: versionID, Status: cur}
		}
		if _, err := tx.Exec(`UPDATE config_versions SET content=?, content_hash=? WHERE id=?`,
			content, hash, versionID); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"version_id": versionID, "origin": origin, "content_hash": hash[:16] + "…",
			"note": "改 draft（仅 draft 可改；content_hash 重算；版本号/validated_at/diff_summary 不动——校验与 diff 归各自端点）",
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionConfigDraftEdit,
			TargetType: model.AuditTargetConfigVersion, TargetID: fmt.Sprintf("%d", versionID), Detail: detail,
		})
	})
	if err != nil {
		return nil, err
	}
	return d.GetConfigVersion(versionID)
}

// CreateAdoptedVersion 收编建 draft（origin=imported_from_host，status=draft；SSH 拉全文——SPEC 9.3）。
// content 为平台侧存储态：凭据材料已由服务层反向映射为 cred:// 引用记法（明文禁入平台库，SPEC 13.2）。
// 同目标同哈希幂等返回既有版本（created=false）。
func (d *DB) CreateAdoptedVersion(targetID int64, content string, baseVersionID *int64,
	credentialBearing bool, diffSummary json.RawMessage, createdBy *int64, actor AuditActor) (versionID int64, created bool, err error) {
	hash := contentHashOf(content)
	// adopt 线修复（2026-11-06，专家复审 §6 缺口 8＝fulltest-alert FT-2）：同哈希冲突原实现把 conflict
	// 丢弃后返回 (0,false,nil)——调用方（service/configedit ops.go Adopt）拿 vid=0 续查
	// GetConfigVersion(0)→ErrNoRows→404「对象不存在」，服务层幂等 note 与 API 层 200 分支均为不可达死代码。
	// 照本函数文档既定语义幂等返回既有 vid（created=false，API 层映射 200，不重复计版本）；
	// 与 CreateEditedVersion 的 409 上抛通道不同向：编辑链同哈希=重写语义须显式 409 让调用方决策，
	// 收编链同哈希=幂等语义直接回既有版本。
	if conflict, cerr := d.hashConflict(targetID, hash, 0); cerr != nil {
		return 0, false, cerr
	} else if conflict != nil {
		return conflict.ExistingVersionID, false, nil
	}
	err = d.Write(func(tx *sql.Tx) error {
		var maxNo sql.NullInt64
		if err := tx.QueryRow(`SELECT MAX(version_no) FROM config_versions WHERE target_id=?`, targetID).Scan(&maxNo); err != nil {
			return err
		}
		ts := now()
		res, err := tx.Exec(`INSERT INTO config_versions(target_id,version_no,origin,base_version_id,content,content_hash,
		    diff_summary,status,created_by,created_at)
		    VALUES(?,?,?,?,?,?,?, 'draft',?,?)`,
			targetID, maxNo.Int64+1, model.CVOriginImportedFromHost, baseVersionID, content, hash,
			nullJSON(diffSummary), createdBy, ts)
		if err != nil {
			return fmt.Errorf("落 imported draft: %w", err)
		}
		if versionID, err = res.LastInsertId(); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"target_id": targetID, "version_id": versionID, "version_no": maxNo.Int64 + 1,
			"base_version_id": baseVersionID, "content_hash": hash[:16] + "…",
			"credential_bearing": credentialBearing,
			"note":               "收编建 draft（origin=imported_from_host；主机现存配置只读拉取作收编素材，人确认前不生效）",
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionConfigAdopt,
			TargetType: model.AuditTargetConfigVersion, TargetID: fmt.Sprintf("%d", versionID), Detail: detail,
		})
	})
	return versionID, err == nil, err
}

// AdoptActivateVersion 收编确认特例（SPEC 9.3：人确认后 adopt 特例直置 active 并记审计 action=adopt；
// 仅 imported 来源可用；draft→active 为状态机特例路径不经 LegalConfigVersionTransition——DDL §3.5 注记）。
// 同事务：本版本 draft→active；旧 active→superseded；指针推进；drift_status=in_sync（收编内容=主机现况）。
func (d *DB) AdoptActivateVersion(versionID int64, actor AuditActor) (previousActive int64, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		var origin, status string
		var targetID int64
		if err := tx.QueryRow(`SELECT origin,status,target_id FROM config_versions WHERE id=?`, versionID).
			Scan(&origin, &status, &targetID); err != nil {
			return fmt.Errorf("版本 %d 不可读: %w", versionID, err)
		}
		if origin != model.CVOriginImportedFromHost {
			return &ErrAdoptOnlyImported{VersionID: versionID, Origin: origin}
		}
		if status != model.CVStatusDraft {
			return &ErrNotDraft{VersionID: versionID, Status: status}
		}
		if err := tx.QueryRow(`SELECT COALESCE(active_version_id,0) FROM config_targets WHERE id=?`, targetID).Scan(&previousActive); err != nil {
			return err
		}
		if previousActive != 0 && previousActive != versionID {
			var prevStatus string
			if err := tx.QueryRow(`SELECT status FROM config_versions WHERE id=?`, previousActive).Scan(&prevStatus); err != nil {
				return err
			}
			if !model.LegalConfigVersionTransition(prevStatus, model.CVStatusSuperseded) {
				return fmt.Errorf("旧 active 版本 %d 状态 %s 不可让位 superseded", previousActive, prevStatus)
			}
			if _, err := tx.Exec(`UPDATE config_versions SET status=? WHERE id=?`, model.CVStatusSuperseded, previousActive); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE config_versions SET status=? WHERE id=?`, model.CVStatusActive, versionID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE config_targets SET active_version_id=?, drift_status=?, last_drift_check_at=?, updated_at=? WHERE id=?`,
			versionID, model.DriftInSync, now(), now(), targetID); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"version_id": versionID, "target_id": targetID, "previous_active": previousActive,
			"note": "收编确认特例（SPEC 9.3 action=adopt）：imported draft 直置 active；旧 active superseded 让位；指针推进+漂移态 in_sync",
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionAdoptConfirm,
			TargetType: model.AuditTargetConfigVersion, TargetID: fmt.Sprintf("%d", versionID), Detail: detail,
		})
	})
	return previousActive, err
}

// ActivateRestoredVersion 回滚恢复特例（公开配置回滚：restore 落地+三步终判过=验活通过语境，
// SPEC 3.10 active 推进特例+10.3 rollback 订单显式指向历史版本）。superseded/rolled_back→active 为特例路径
// （正常状态机两者皆终态——回滚恢复是唯一合法复活口，全程审计）；现行 active（≠恢复版本）superseded 让位。
func (d *DB) ActivateRestoredVersion(versionID int64, actor AuditActor, extra map[string]any) (previousActive int64, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		var status string
		var targetID int64
		if err := tx.QueryRow(`SELECT status,target_id FROM config_versions WHERE id=?`, versionID).Scan(&status, &targetID); err != nil {
			return fmt.Errorf("版本 %d 不可读: %w", versionID, err)
		}
		if status == model.CVStatusActive {
			previousActive = versionID // 已是 active（收敛型回滚）——无指针动作
			return nil
		}
		if status != model.CVStatusSuperseded && status != model.CVStatusRolledBack {
			return &ErrRestoreTargetInvalid{VersionID: versionID, Status: status}
		}
		if err := tx.QueryRow(`SELECT COALESCE(active_version_id,0) FROM config_targets WHERE id=?`, targetID).Scan(&previousActive); err != nil {
			return err
		}
		if previousActive != 0 && previousActive != versionID {
			var prevStatus string
			if err := tx.QueryRow(`SELECT status FROM config_versions WHERE id=?`, previousActive).Scan(&prevStatus); err != nil {
				return err
			}
			if !model.LegalConfigVersionTransition(prevStatus, model.CVStatusSuperseded) {
				return fmt.Errorf("现行 active 版本 %d 状态 %s 不可让位 superseded", previousActive, prevStatus)
			}
			if _, err := tx.Exec(`UPDATE config_versions SET status=? WHERE id=?`, model.CVStatusSuperseded, previousActive); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE config_versions SET status=? WHERE id=?`, model.CVStatusActive, versionID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE config_targets SET active_version_id=?, drift_status=?, updated_at=? WHERE id=?`,
			versionID, model.DriftInSync, now(), targetID); err != nil {
			return err
		}
		detail := map[string]any{
			"version_id": versionID, "target_id": targetID, "previous_active": previousActive,
			"from_status": status,
			"note":        "回滚恢复特例（rollback 订单显式指向历史版本——SPEC 10.3）：restore 落地+三步终判过，恢复版本推回 active；现行 active superseded 让位",
		}
		for k, v := range extra {
			detail[k] = v
		}
		raw, _ := json.Marshal(detail)
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionConfigActivate,
			TargetType: model.AuditTargetConfigVersion, TargetID: fmt.Sprintf("%d", versionID), Detail: raw,
		})
	})
	return previousActive, err
}

// RecordDriftCheck 漂移对账落库（同事务：config_drift_checks 行 + config_targets.drift_status/
// last_drift_check_at 更新——B21/D2 对账字段；只标不自动覆盖）。platformHash/hostHash 可空
// （无 active=never_dispatched；主机文件缺失/通道不可达无哈希）。
func (d *DB) RecordDriftCheck(targetID int64, checkVia string, platformHash, hostHash *string,
	result, diffSummary, triggeredBy string, actor AuditActor) (int64, error) {
	var checkID int64
	err := d.Write(func(tx *sql.Tx) error {
		ts := now()
		res, err := tx.Exec(`INSERT INTO config_drift_checks(target_id,checked_at,check_via,platform_active_hash,
		    host_observed_hash,result,diff_summary,triggered_by,created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			targetID, ts, checkVia, platformHash, hostHash, result, diffSummary, triggeredBy, ts)
		if err != nil {
			return fmt.Errorf("落漂移对账行: %w", err)
		}
		if checkID, err = res.LastInsertId(); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE config_targets SET drift_status=?, last_drift_check_at=?, updated_at=? WHERE id=?`,
			result, ts, ts, targetID); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"target_id": targetID, "check_id": checkID, "check_via": checkVia, "result": result,
			"platform_hash_16": deref16(platformHash), "host_hash_16": deref16(hostHash),
			"note": "漂移对账：常态只比哈希、看差异才拉全文（算完即弃只留 diff 摘要）；只标不自动覆盖（SPEC 1331 红线：不许替人做主）",
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionConfigDriftCheck,
			TargetType: model.AuditTargetConfigTarget, TargetID: fmt.Sprintf("%d", targetID), Detail: detail,
		})
	})
	return checkID, err
}

func deref16(p *string) any {
	if p == nil || len(*p) < 16 {
		return nil
	}
	return (*p)[:16] + "…"
}

// SaveValidationResult 校验端点结果落库（WP-06 POST /api/config-versions/:id/validate）：
//
//	merge 语义——validation_result 以 validate 子键并入既有文档（artifact/edited_inherit 等生成链
//	元数据禁覆盖，下发闸面一致性读取依赖其原样在场）；validated_at=本次校验时点。
//	校验是只读事实陈述（不迁状态），落库为留痕：同事务写审计 action=config_validate。
func (d *DB) SaveValidationResult(versionID int64, report json.RawMessage, ok bool, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		var cur sql.NullString
		if err := tx.QueryRow(`SELECT validation_result FROM config_versions WHERE id=?`, versionID).Scan(&cur); err != nil {
			return fmt.Errorf("版本 %d 不可读: %w", versionID, err)
		}
		doc := map[string]json.RawMessage{}
		if cur.Valid && len(cur.String) > 0 {
			_ = json.Unmarshal([]byte(cur.String), &doc)
		}
		doc["validate"] = report
		raw, err := json.Marshal(doc)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE config_versions SET validation_result=?, validated_at=? WHERE id=?`,
			raw, now(), versionID); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"version_id": versionID, "ok": ok,
			"note": "校验端点留痕（只读动作）：结构化结果以 validate 子键并入 validation_result（artifact 元数据原样保留）；validated_at=本次校验时点",
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionConfigValidate,
			TargetType: model.AuditTargetConfigVersion, TargetID: fmt.Sprintf("%d", versionID), Detail: detail,
		})
	})
}

// ListCredentialsFullForAdopt 收编反向映射用：全部 active 凭据档案全行（含 secret_enc；仅服务层解密用）。
func (d *DB) ListCredentialsFullForAdopt() ([]CredentialFull, error) {
	rows, err := d.Query(`SELECT ` + credentialCols + ` FROM credentials WHERE status='active' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CredentialFull{}
	for rows.Next() {
		c, err := scanCredentialFull(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}
