// v3verify.go —— v3 逐型号实测登记链（2.1 前置 P0）：登记行必附实测证据引用；result=failed 留痕不删；
// devices.v3_verify_status 只由本表推导（人工改值即打回——本包不提供任何直写通道）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// ListV3Verifications 登记清单（可按型号过滤；含 failed 行——留痕不删）。
func (d *DB) ListV3Verifications(modelName string) ([]model.V3Verification, error) {
	q := `SELECT id,model,firmware,exporter_version,tested_params,result,tested_at,created_at FROM v3_verifications`
	args := []any{}
	if modelName != "" {
		q += ` WHERE model=?`
		args = append(args, modelName)
	}
	q += ` ORDER BY id`
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.V3Verification{}
	for rows.Next() {
		var v model.V3Verification
		// tested_params 是 TEXT 列（驱动回 string），database/sql 不做 string→具名字节切片转换，
		// 直扫 *json.RawMessage 首行即 Scan 失败（修复记录 #1）——先扫 []byte 再包装。
		var testedParams []byte
		if err := rows.Scan(&v.ID, &v.Model, &v.Firmware, &v.ExporterVersion, &testedParams, &v.Result, &v.TestedAt, &v.CreatedAt); err != nil {
			return nil, err
		}
		v.TestedParams = json.RawMessage(testedParams)
		out = append(out, v)
	}
	return out, rows.Err()
}

// CreateV3VerificationWithAudit 登记（证据引用必填——禁空证据登记）。
func (d *DB) CreateV3VerificationWithAudit(v model.V3Verification, actor AuditActor) (int64, error) {
	// N1 跟进修复（，2026-11-17）：exporter_version 登记即按版本库既定口径归一（CanonicalVersion：
	// trim 空白 + 剥单个前导 v）——登记人传官方 release tag 形「v0.31.0」与库面 canonical 钉版字面
	// 「0.31.0」同格入库，与种子归一「修复一」（台账版本串一律 CanonicalVersion 归一入库）同口径；
	// 比对处（configgen/plan.go buildAuthPlan）再归一以兼容存量 v 形登记行。纯字面归一，
	// 三要素必填/result 枚举/证据必填校验零放宽。
	v.ExporterVersion = CanonicalVersion(v.ExporterVersion)
	if v.Model == "" || v.Firmware == "" || v.ExporterVersion == "" {
		return 0, fmt.Errorf("model/firmware/exporter_version 三要素必填")
	}
	if v.Result != model.V3ResultVerified && v.Result != model.V3ResultFailed {
		return 0, fmt.Errorf("result 只许 verified|failed")
	}
	if v.EvidenceRef == "" {
		return 0, fmt.Errorf("实测证据引用必填（原始回包/留底文件）；禁空证据登记（2.1 前置）")
	}
	if len(v.TestedParams) == 0 {
		return 0, fmt.Errorf("tested_params 必填（实测参数组合 JSON）")
	}
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		ts := now()
		if v.TestedAt == 0 {
			v.TestedAt = ts
		}
		res, err := tx.Exec(`INSERT INTO v3_verifications(model,firmware,exporter_version,tested_params,result,tested_at,created_at)
		    VALUES(?,?,?,?,?,?,?)`, v.Model, v.Firmware, v.ExporterVersion, string(v.TestedParams), v.Result, v.TestedAt, ts)
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"model": v.Model, "firmware": v.Firmware,
			"exporter_version": v.ExporterVersion, "result": v.Result, "evidence_ref": v.EvidenceRef})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionV3VerifyCreate,
			TargetType: model.AuditTargetV3Verify, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	return id, err
}

// DeriveV3Status 推导设备 v3 验证状态：同型号存在 result=verified 登记且（设备固件为空或与登记行匹配）→ verified，否则 pending。
// 空登记=全平台 pending（2.1：空集为合法状态）。devices.v3_verify_status 无直写通道。
func (d *DB) DeriveV3Status(dev *model.Device) (string, error) {
	if dev.SnmpVersion == nil || *dev.SnmpVersion != "v3" {
		return "", nil // 非 v3 设备无此状态位语义
	}
	n := 0
	if err := d.QueryRow(`SELECT COUNT(*) FROM v3_verifications WHERE model=? AND result='verified'`, dev.Model).Scan(&n); err != nil {
		return "", err
	}
	if n == 0 {
		return model.V3StatusPending, nil
	}
	if dev.Firmware == nil || *dev.Firmware == "" {
		return model.V3StatusVerified, nil
	}
	m := 0
	if err := d.QueryRow(`SELECT COUNT(*) FROM v3_verifications WHERE model=? AND result='verified' AND firmware=?`,
		dev.Model, *dev.Firmware).Scan(&m); err != nil {
		return "", err
	}
	if m > 0 {
		return model.V3StatusVerified, nil
	}
	return model.V3StatusPending, nil
}

// V3VerificationsCount 登记总数（空集如实出参用）。
func (d *DB) V3VerificationsCount() (int, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM v3_verifications`).Scan(&n)
	return n, err
}
