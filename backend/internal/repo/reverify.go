// reverify.go —— verifying 挂起版本复验留痕数据层（真机 §24.4 F4 修复）：
//
//	复验历史以 reverify_history 子键只增追加进 config_versions.validation_result（merge 语义同
//	SaveValidationResult：artifact/validate/edited_inherit 等既有子键原样保留——按键取用的既有
//	消费方不受追加影响）。读侧经既有 GET /api/config-versions/:id 原样可见（版本记录留痕面）；
//	另两面（audit_log config_reverify + 订单任务事件 kind=verify reverify=true）由 service 层落。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
)

// AppendReverifyHistory 复验历史追加（一条复验一 entry；只增不改，禁覆盖既有子键）。
func (d *DB) AppendReverifyHistory(versionID int64, entry map[string]any) error {
	return d.Write(func(tx *sql.Tx) error {
		var cur sql.NullString
		if err := tx.QueryRow(`SELECT validation_result FROM config_versions WHERE id=?`, versionID).Scan(&cur); err != nil {
			return fmt.Errorf("版本 %d 不可读: %w", versionID, err)
		}
		doc := map[string]json.RawMessage{}
		if cur.Valid && len(cur.String) > 0 {
			_ = json.Unmarshal([]byte(cur.String), &doc)
		}
		hist := []json.RawMessage{}
		if raw, ok := doc["reverify_history"]; ok && len(raw) > 0 {
			if err := json.Unmarshal(raw, &hist); err != nil {
				// 既有值非数组（异常形态）：不覆盖不吞错——如实拒绝追加，人工核对
				return fmt.Errorf("版本 %d validation_result.reverify_history 形态异常（非数组），追加拒绝: %w", versionID, err)
			}
		}
		er, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		hist = append(hist, er)
		histRaw, err := json.Marshal(hist)
		if err != nil {
			return err
		}
		doc["reverify_history"] = histRaw
		raw, err := json.Marshal(doc)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE config_versions SET validation_result=? WHERE id=?`, string(raw), versionID); err != nil {
			return err
		}
		return nil
	})
}
