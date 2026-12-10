// credential_rotation.go —— 凭据状态化轮换状态机（SPEC 6.1.2 第 4 条「轮换顺序写死」）。
//
// 四步：发起（新值草稿 pending_test）→ 实测（结果经 RecordRotationTest 落库，通过=tested、
// 未过=test_failed）→ 切换（SwitchRotation：旧值快照转 retiring、新值写回 credentials
// 档案行，引用设备下次采集即用新值——沿用「改一处全网生效」机制）→ 确认删旧
// （CompleteRotation 清空旧值快照）。回退：Switched 且窗口内 RollbackRotation 恢复旧值。
//
// 硬门（本层权威，API 层不许绕）：
//   - 非 tested 状态不许切换；test_failed/pending_test 切换一律拒。
//   - 同一档案同时只许一张未终结轮换单。
//   - 回退只许 switched 且 now <= rollback_deadline。
//   - 实测本身在 API 层经 service/credcheck 执行（复用巡检，不另造检活），本层只记账推进。
//
// 红线（6.1.2.3/13.2）：新旧 secret 只存密文（调用方注入 EncryptFn）；审计 detail
// 只记掩码与分类，永不记值；出参行（model.CredentialRotation）不含密文字段。
package repo

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// ErrRotationState 轮换单状态不许此步推进（API 层映射 409）。
var ErrRotationState = errors.New("rotation_state")

func rotationStateErr(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrRotationState, fmt.Sprintf(format, a...))
}

// RotationRow 轮换单全行（含密文；仅服务层内部用，禁出 API 层）。
type RotationRow struct {
	model.CredentialRotation
	NewSecretEnc []byte
	OldSecretEnc []byte
	NewV3JSON    string
	OldV3JSON    string
	TestDetail   string
}

const rotationCols = `id,credential_id,status,new_secret_enc,new_secret_fingerprint,new_v3_json,
old_secret_enc,old_secret_fingerprint,old_v3_json,test_result,test_detail,tested_at,switched_at,
rollback_deadline,completed_at,created_by,created_at,updated_at`

func scanRotation(scan func(...any) error) (*RotationRow, error) {
	var r RotationRow
	var newEnc, oldEnc sql.Null[[]byte]
	var testResult sql.NullString
	var testedAt, switchedAt, deadline, completedAt sql.NullInt64
	err := scan(&r.ID, &r.CredentialID, &r.Status, &newEnc, &r.NewSecretMasked, &r.NewV3JSON,
		&oldEnc, &r.OldSecretMasked, &r.OldV3JSON, &testResult, &r.TestDetail, &testedAt, &switchedAt,
		&deadline, &completedAt, &r.CreatedBy, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if newEnc.Valid {
		r.NewSecretEnc = newEnc.V
	}
	if oldEnc.Valid {
		r.OldSecretEnc = oldEnc.V
	}
	nullStr := func(n sql.NullString) *string {
		if n.Valid {
			s := n.String
			return &s
		}
		return nil
	}
	nullI64 := func(n sql.NullInt64) *int64 {
		if n.Valid {
			v := n.Int64
			return &v
		}
		return nil
	}
	r.TestResult = nullStr(testResult)
	r.TestedAt, r.SwitchedAt, r.RollbackDeadline, r.CompletedAt = nullI64(testedAt), nullI64(switchedAt), nullI64(deadline), nullI64(completedAt)
	return &r, nil
}

// GetRotationByID 取轮换单全行（internal）。
func (d *DB) GetRotationByID(id int64) (*RotationRow, error) {
	row := d.QueryRow(`SELECT `+rotationCols+` FROM credential_rotations WHERE id=?`, id)
	r, err := scanRotation(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r, nil
}

// ListRotations 某档案的轮换单清单（新→旧；出参形态无密文）。
func (d *DB) ListRotations(credID int64) ([]model.CredentialRotation, error) {
	rows, err := d.Query(`SELECT `+rotationCols+` FROM credential_rotations WHERE credential_id=? ORDER BY id DESC`, credID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.CredentialRotation{}
	for rows.Next() {
		r, err := scanRotation(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, r.CredentialRotation)
	}
	return out, rows.Err()
}

// OpenRotation 取某档案未终结的轮换单（无则 nil）。
func (d *DB) OpenRotation(credID int64) (*RotationRow, error) {
	row := d.QueryRow(`SELECT `+rotationCols+` FROM credential_rotations WHERE credential_id=? AND status NOT IN ('completed','rolled_back','cancelled') ORDER BY id DESC LIMIT 1`, credID)
	r, err := scanRotation(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r, nil
}

func rotationAudit(actor AuditActor, action string, credID, rotationID int64, detail map[string]any) AuditEntry {
	detail["rotation_id"] = rotationID
	b, _ := json.Marshal(detail)
	return AuditEntry{
		ActorID: actor.ID, ActorName: actor.Name, Action: action,
		TargetType: model.AuditTargetCredential, TargetID: fmt.Sprintf("%d", credID), Detail: b,
	}
}

// CreateRotation 发起轮换：新值加密落草稿（pending_test），档案现值不动。
// 同一档案已有未终结轮换单时拒绝（先推进或取消既有单）。
func (d *DB) CreateRotation(encryptFn EncryptFn, credID int64, newSecret string, v3 model.RotationV3Params, actor AuditActor) (*RotationRow, error) {
	cred, err := d.GetCredentialFullByID(credID)
	if err != nil {
		return nil, err
	}
	if cred == nil {
		return nil, fmt.Errorf("凭据档案 %d 不存在", credID)
	}
	if cred.Status != model.CredentialStatusActive {
		return nil, fmt.Errorf("凭据档案 %d 状态为 %s，不许发起轮换（只许 active 档案）", credID, cred.Status)
	}
	if newSecret == "" {
		return nil, fmt.Errorf("轮换新值必填（明文只经内存，加密落草稿）")
	}
	open, err := d.OpenRotation(credID)
	if err != nil {
		return nil, err
	}
	if open != nil {
		return nil, rotationStateErr("档案 %d 已有进行中的轮换单 #%d（状态 %s），先推进或取消它", credID, open.ID, open.Status)
	}
	enc, err := encryptFn([]byte(newSecret))
	if err != nil {
		return nil, fmt.Errorf("新值加密失败: %w", err)
	}
	v3json, _ := json.Marshal(v3)
	var id int64
	err = d.Write(func(tx *sql.Tx) error {
		ts := now()
		res, err := tx.Exec(`INSERT INTO credential_rotations(credential_id,status,new_secret_enc,new_secret_fingerprint,
		    new_v3_json,created_by,created_at,updated_at) VALUES(?,'pending_test',?,?,?,?,?,?)`,
			credID, enc, MaskSecret(newSecret), string(v3json), actor.Name, ts, ts)
		if err != nil {
			return fmt.Errorf("建轮换单: %w", err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		return appendAuditTx(tx, rotationAudit(actor, model.AuditActionCredentialRotationStart, credID, id,
			map[string]any{"new_secret_fingerprint": MaskSecret(newSecret),
				"note": "轮换四步第 1 步：新值只落草稿，档案现值未动（6.1.2 第 4 条）；设备侧请先加新凭据再实测"}))
	})
	if err != nil {
		return nil, err
	}
	return d.GetRotationByID(id)
}

// RecordRotationTest 实测记账：worst=ok → tested；其余分类 → test_failed（可重测）。
// 只许 pending_test/test_failed/tested 三态记账（tested 重测=切换前复测）。
func (d *DB) RecordRotationTest(id int64, worst string, detail json.RawMessage, actor AuditActor) (*RotationRow, error) {
	r, err := d.GetRotationByID(id)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, fmt.Errorf("轮换单 %d 不存在", id)
	}
	switch r.Status {
	case model.RotationStatusPendingTest, model.RotationStatusTestFailed, model.RotationStatusTested:
	default:
		return nil, rotationStateErr("轮换单 #%d 状态 %s，不许再实测", id, r.Status)
	}
	next := model.RotationStatusTestFailed
	if worst == model.CheckOK {
		next = model.RotationStatusTested
	}
	err = d.Write(func(tx *sql.Tx) error {
		ts := now()
		if _, err := tx.Exec(`UPDATE credential_rotations SET status=?,test_result=?,test_detail=?,tested_at=?,updated_at=? WHERE id=?`,
			next, worst, string(detail), ts, ts, id); err != nil {
			return err
		}
		return appendAuditTx(tx, rotationAudit(actor, model.AuditActionCredentialRotationTest, r.CredentialID, id,
			map[string]any{"worst": worst, "status": next,
				"note": "轮换四步第 2 步：实测复用 credcheck 巡检（SNMP 单 GET sysUpTime.0 / SSH 真实认证）；只记分类不记值（6.1.2.3）"}))
	})
	if err != nil {
		return nil, err
	}
	return d.GetRotationByID(id)
}

// v3ParamsOf 档案行 → v3 参数组（切换快照/回退恢复共用）。
func v3ParamsOf(c *CredentialFull) model.RotationV3Params {
	return model.RotationV3Params{
		SecurityLevel: c.V3SecurityLevel, AuthProtocol: c.V3AuthProtocol,
		AuthPassphraseRef: c.V3AuthPassphraseRef, PrivProtocol: c.V3PrivProtocol,
		PrivPassphraseRef: c.V3PrivPassphraseRef, Username: c.V3Username, Context: c.V3Context,
	}
}

// applyV3 覆盖合并：override 非 nil 字段胜出，其余沿用 base。
func applyV3(base, override model.RotationV3Params) model.RotationV3Params {
	out := base
	if override.SecurityLevel != nil {
		out.SecurityLevel = override.SecurityLevel
	}
	if override.AuthProtocol != nil {
		out.AuthProtocol = override.AuthProtocol
	}
	if override.AuthPassphraseRef != nil {
		out.AuthPassphraseRef = override.AuthPassphraseRef
	}
	if override.PrivProtocol != nil {
		out.PrivProtocol = override.PrivProtocol
	}
	if override.PrivPassphraseRef != nil {
		out.PrivPassphraseRef = override.PrivPassphraseRef
	}
	if override.Username != nil {
		out.Username = override.Username
	}
	if override.Context != nil {
		out.Context = override.Context
	}
	return out
}

// SwitchRotation 切换生效（硬门：只许 tested）。同事务：旧值快照进轮换单（retiring）、
// 新值写回档案行（引用设备下次采集即用新值）、置回退窗口。
func (d *DB) SwitchRotation(id int64, actor AuditActor) (*RotationRow, error) {
	r, err := d.GetRotationByID(id)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, fmt.Errorf("轮换单 %d 不存在", id)
	}
	if r.Status != model.RotationStatusTested {
		return nil, rotationStateErr("轮换单 #%d 状态 %s：实测通过（tested）才许切换，未实测/实测未过不许切换（6.1.2 第 4 条硬门）", id, r.Status)
	}
	cred, err := d.GetCredentialFullByID(r.CredentialID)
	if err != nil {
		return nil, err
	}
	if cred == nil {
		return nil, fmt.Errorf("凭据档案 %d 不存在", r.CredentialID)
	}
	var newV3 model.RotationV3Params
	if r.NewV3JSON != "" {
		if err := json.Unmarshal([]byte(r.NewV3JSON), &newV3); err != nil {
			return nil, fmt.Errorf("轮换单新 v3 参数解析失败: %w", err)
		}
	}
	merged := applyV3(v3ParamsOf(cred), newV3)
	oldV3JSON, _ := json.Marshal(v3ParamsOf(cred))
	err = d.Write(func(tx *sql.Tx) error {
		ts := now()
		deadline := ts + model.RotationRollbackWindowMS
		if _, err := tx.Exec(`UPDATE credential_rotations SET status='switched',old_secret_enc=?,old_secret_fingerprint=?,
		    old_v3_json=?,switched_at=?,rollback_deadline=?,updated_at=? WHERE id=?`,
			cred.SecretEnc, cred.SecretMasked, string(oldV3JSON), ts, deadline, ts, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE credentials SET secret_enc=?,secret_fingerprint=?,
		    v3_security_level=?,v3_auth_protocol=?,v3_auth_passphrase_ref=?,v3_priv_protocol=?,
		    v3_priv_passphrase_ref=?,v3_username=?,v3_context=?,updated_at=? WHERE id=?`,
			r.NewSecretEnc, r.NewSecretMasked,
			merged.SecurityLevel, merged.AuthProtocol, merged.AuthPassphraseRef, merged.PrivProtocol,
			merged.PrivPassphraseRef, merged.Username, merged.Context, ts, r.CredentialID); err != nil {
			return fmt.Errorf("切换写回档案 %d: %w", r.CredentialID, err)
		}
		return appendAuditTx(tx, rotationAudit(actor, model.AuditActionCredentialRotationSwitch, r.CredentialID, id,
			map[string]any{"from_fingerprint": cred.SecretMasked, "to_fingerprint": r.NewSecretMasked,
				"rollback_deadline": deadline,
				"note":              "轮换四步第 3 步：新值已生效（改一处全网生效，引用设备下次采集即用新值）；旧值转 retiring 快照，窗口内可一键回退；设备侧旧凭据请在确认删旧后再删"}))
	})
	if err != nil {
		return nil, err
	}
	return d.GetRotationByID(id)
}

// RollbackRotation 回退旧值（只许 switched 且窗口内）：旧快照写回档案行，新值密文清除。
func (d *DB) RollbackRotation(id int64, actor AuditActor) (*RotationRow, error) {
	r, err := d.GetRotationByID(id)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, fmt.Errorf("轮换单 %d 不存在", id)
	}
	if r.Status != model.RotationStatusSwitched {
		return nil, rotationStateErr("轮换单 #%d 状态 %s：只有 switched（已切换未确认）可回退", id, r.Status)
	}
	if r.RollbackDeadline != nil && now() > *r.RollbackDeadline {
		return nil, rotationStateErr("轮换单 #%d 回退窗口已过（截止 %d），旧值不再可回退；如需换回请新开轮换单", id, *r.RollbackDeadline)
	}
	var oldV3 model.RotationV3Params
	if r.OldV3JSON != "" {
		if err := json.Unmarshal([]byte(r.OldV3JSON), &oldV3); err != nil {
			return nil, fmt.Errorf("轮换单旧 v3 参数解析失败: %w", err)
		}
	}
	err = d.Write(func(tx *sql.Tx) error {
		ts := now()
		if _, err := tx.Exec(`UPDATE credentials SET secret_enc=?,secret_fingerprint=?,
		    v3_security_level=?,v3_auth_protocol=?,v3_auth_passphrase_ref=?,v3_priv_protocol=?,
		    v3_priv_passphrase_ref=?,v3_username=?,v3_context=?,updated_at=? WHERE id=?`,
			r.OldSecretEnc, r.OldSecretMasked,
			oldV3.SecurityLevel, oldV3.AuthProtocol, oldV3.AuthPassphraseRef, oldV3.PrivProtocol,
			oldV3.PrivPassphraseRef, oldV3.Username, oldV3.Context, ts, r.CredentialID); err != nil {
			return fmt.Errorf("回退写回档案 %d: %w", r.CredentialID, err)
		}
		if _, err := tx.Exec(`UPDATE credential_rotations SET status='rolled_back',new_secret_enc=NULL,updated_at=? WHERE id=?`,
			ts, id); err != nil {
			return err
		}
		return appendAuditTx(tx, rotationAudit(actor, model.AuditActionCredentialRotationRollback, r.CredentialID, id,
			map[string]any{"restored_fingerprint": r.OldSecretMasked,
				"note": "窗口内回退：档案已恢复旧值（引用设备下次采集即用旧值）；新值密文已清除，轮换单终结"}))
	})
	if err != nil {
		return nil, err
	}
	return d.GetRotationByID(id)
}

// CompleteRotation 确认删旧（只许 switched）：清空旧值快照密文，轮换单终结。
// 注：设备侧旧凭据的实际删除在设备上执行（平台不代删），本步是平台侧旧值材料的销毁点。
func (d *DB) CompleteRotation(id int64, actor AuditActor) (*RotationRow, error) {
	r, err := d.GetRotationByID(id)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, fmt.Errorf("轮换单 %d 不存在", id)
	}
	if r.Status != model.RotationStatusSwitched {
		return nil, rotationStateErr("轮换单 #%d 状态 %s：只有 switched（已切换）可确认删旧", id, r.Status)
	}
	err = d.Write(func(tx *sql.Tx) error {
		ts := now()
		if _, err := tx.Exec(`UPDATE credential_rotations SET status='completed',old_secret_enc=NULL,completed_at=?,updated_at=? WHERE id=?`,
			ts, ts, id); err != nil {
			return err
		}
		return appendAuditTx(tx, rotationAudit(actor, model.AuditActionCredentialRotationComplete, r.CredentialID, id,
			map[string]any{"retired_fingerprint": r.OldSecretMasked,
				"note": "轮换四步第 4 步：平台侧旧值快照密文已销毁、不可再回退；设备侧旧凭据请运维同步删除（6.1.2 第 4 条顺序：先删设备侧旧凭据的动作在本步确认后执行）"}))
	})
	if err != nil {
		return nil, err
	}
	return d.GetRotationByID(id)
}

// CancelRotation 取消（只许切换前三态）：新值草稿密文清除，轮换单终结，档案不动。
func (d *DB) CancelRotation(id int64, actor AuditActor) (*RotationRow, error) {
	r, err := d.GetRotationByID(id)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, fmt.Errorf("轮换单 %d 不存在", id)
	}
	switch r.Status {
	case model.RotationStatusPendingTest, model.RotationStatusTestFailed, model.RotationStatusTested:
	default:
		return nil, rotationStateErr("轮换单 #%d 状态 %s：已切换的单不许取消（走回退或确认删旧）", id, r.Status)
	}
	err = d.Write(func(tx *sql.Tx) error {
		ts := now()
		if _, err := tx.Exec(`UPDATE credential_rotations SET status='cancelled',new_secret_enc=NULL,updated_at=? WHERE id=?`,
			ts, id); err != nil {
			return err
		}
		return appendAuditTx(tx, rotationAudit(actor, model.AuditActionCredentialRotationCancel, r.CredentialID, id,
			map[string]any{"from_status": r.Status,
				"note": "切换前取消：新值草稿密文已清除，档案现值未动"}))
	})
	if err != nil {
		return nil, err
	}
	return d.GetRotationByID(id)
}
