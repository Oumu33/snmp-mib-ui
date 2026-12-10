// credentials.go —— 凭据档案写路径（B10 命名档案制；SPEC 6.1.2 / 13.2 红线）：
//
//	明文只经服务层内存、AES-GCM 加密落 secret_enc；secret_fingerprint 只存掩码；
//	全平台只读（写社区/写权限禁建档，kind=snmp_* 无写形态）；解密必走 masterkey.DecryptWithAudit（WP-02 T5）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// MaskSecret 掩码呈现（首2尾1 + 长度；永不回显明文）。
func MaskSecret(s string) string {
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= 3 {
		return fmt.Sprintf("●×%d", len(r))
	}
	return string(r[:2]) + "●●●" + string(r[len(r)-1:]) + fmt.Sprintf("(len=%d)", len(r))
}

// GetCredentialFull 凭据全行（含 secret_enc；仅服务层解密用，禁出 API 层）。
type CredentialFull struct {
	model.Credential
	SecretEnc []byte `json:"-"`
}

const credentialCols = `id,name,kind,secret_enc,secret_fingerprint,owner_scope,valid_until,status,revoked_at,
last_check_at,last_check_result,v3_security_level,v3_auth_protocol,v3_auth_passphrase_ref,v3_priv_protocol,
v3_priv_passphrase_ref,v3_username,v3_context,ssh_user,created_at,updated_at`

func scanCredentialFull(scan func(...any) error) (*CredentialFull, error) {
	var c CredentialFull
	var owner, v3sec, v3auth, v3authref, v3priv, v3privref, v3user, v3ctx sql.NullString
	var validUntil, revokedAt, lastCheckAt sql.NullInt64
	var lastCheckResult sql.NullString
	var sshUser sql.NullString
	var secret sql.Null[[]byte]
	err := scan(&c.ID, &c.Name, &c.Kind, &secret, &c.SecretMasked, &owner, &validUntil, &c.Status, &revokedAt,
		&lastCheckAt, &lastCheckResult, &v3sec, &v3auth, &v3authref, &v3priv, &v3privref, &v3user, &v3ctx, &sshUser,
		&c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if secret.Valid {
		c.SecretEnc = secret.V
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
	c.OwnerScope, c.ValidUntil, c.RevokedAt, c.LastCheckAt = nullStr(owner), nullI64(validUntil), nullI64(revokedAt), nullI64(lastCheckAt)
	c.LastCheckResult = nullStr(lastCheckResult)
	c.V3SecurityLevel, c.V3AuthProtocol, c.V3AuthPassphraseRef = nullStr(v3sec), nullStr(v3auth), nullStr(v3authref)
	c.V3PrivProtocol, c.V3PrivPassphraseRef, c.V3Username, c.V3Context = nullStr(v3priv), nullStr(v3privref), nullStr(v3user), nullStr(v3ctx)
	c.SSHUser = nullStr(sshUser)
	return &c, nil
}

// GetCredentialFullByID 解密前取行（internal）。
func (d *DB) GetCredentialFullByID(id int64) (*CredentialFull, error) {
	row := d.QueryRow(`SELECT `+credentialCols+` FROM credentials WHERE id=?`, id)
	c, err := scanCredentialFull(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

// ListCredentials 凭据档案清单（掩码出参，无 secret_enc）。
func (d *DB) ListCredentials() ([]model.Credential, error) {
	rows, err := d.Query(`SELECT ` + credentialCols + ` FROM credentials ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Credential{}
	for rows.Next() {
		c, err := scanCredentialFull(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, c.Credential)
	}
	return out, rows.Err()
}

// CredentialExists 引用校验（存在且未吊销）。
func (d *DB) CredentialExists(id int64) (bool, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM credentials WHERE id=? AND status='active'`, id).Scan(&n)
	return n > 0, err
}

// EncryptFn 加密函数（API 层注入 masterkey.Encrypt；repo 不反向依赖 masterkey——避免 import 环）。
type EncryptFn func([]byte) ([]byte, error)

// CreateCredential 建档（secret 明文→AES-GCM 密文；审计同事务，审计只记掩码与档案名）。
func (d *DB) CreateCredential(encryptFn EncryptFn, p model.CredentialWriteParams, actor AuditActor) (int64, error) {
	if p.Kind != model.CredentialKindSNMPv2c && p.Kind != model.CredentialKindSNMPv3 && p.Kind != model.CredentialKindDeviceSSH && p.Kind != model.CredentialKindAPIToken && p.Kind != model.CredentialKindSSHPassword {
		return 0, fmt.Errorf("kind 只许 snmp_v2c|snmp_v3|device_config_ssh|api_token|ssh_password，实得 %s", p.Kind)
	}
	if p.Kind == model.CredentialKindAPIToken && p.Secret == "" {
		return 0, fmt.Errorf("api_token 档案 secret 必填（明文只经内存与加密落库——SPEC 13.2）")
	}
	if p.Kind == model.CredentialKindDeviceSSH && p.Secret == "" {
		return 0, fmt.Errorf("SSH 档案 secret 必填（OpenSSH PEM 私钥，明文只经内存与加密落库——SPEC 10.4.2/13.2）")
	}
	if p.Kind == model.CredentialKindSSHPassword && p.Secret == "" {
		return 0, fmt.Errorf("ssh_password 档案 secret 必填（登录密码，明文只经内存与加密落库——契约 §1）")
	}
	if p.Kind == model.CredentialKindSNMPv2c && p.Secret == "" {
		return 0, fmt.Errorf("v2c 档案 community 串必填")
	}
	if p.Kind == model.CredentialKindSNMPv3 {
		if p.V3Username == nil || p.V3SecurityLevel == nil {
			return 0, fmt.Errorf("v3 档案必须登记用户名与安全级别（6.1.2.2）")
		}
		if *p.V3SecurityLevel == model.V3SecLevelAuthPriv && (p.V3AuthProtocol == nil || p.V3PrivProtocol == nil) {
			return 0, fmt.Errorf("authPriv 级别必须登记认证与加密协议")
		}
	}
	enc, err := encryptFn([]byte(p.Secret))
	if err != nil {
		return 0, fmt.Errorf("凭据加密失败: %w", err)
	}
	mask := MaskSecret(p.Secret)
	var id int64
	err = d.Write(func(tx *sql.Tx) error {
		ts := now()
		res, err := tx.Exec(`INSERT INTO credentials(name,kind,secret_enc,secret_fingerprint,owner_scope,valid_until,
		    status,v3_security_level,v3_auth_protocol,v3_auth_passphrase_ref,v3_priv_protocol,v3_priv_passphrase_ref,
		    v3_username,v3_context,ssh_user,created_at,updated_at)
		    VALUES(?,?,?,?,?,?,'active',?,?,?,?,?,?,?,?,?,?)`,
			p.Name, p.Kind, enc, mask, p.OwnerScope, p.ValidUntil,
			p.V3SecurityLevel, p.V3AuthProtocol, p.V3AuthPassphraseRef, p.V3PrivProtocol, p.V3PrivPassphraseRef,
			p.V3Username, p.V3Context, p.SSHUser, ts, ts)
		if err != nil {
			return fmt.Errorf("建凭据档案 %s: %w", p.Name, err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		note := "SNMP 凭据全平台只读（6.1.2.1）；明文加密落 secret_enc，本行不含任何凭据材料"
		if p.Kind == model.CredentialKindDeviceSSH {
			note = "SSH 部署通道凭据（SPEC 10.4.2）；专用部署账户使用，明文加密落 secret_enc、只驻内存，本行不含任何凭据材料"
		}
		if p.Kind == model.CredentialKindSSHPassword {
			note = "SSH 口令凭据（临时方案，建议改用私钥档案）；口令加密落 secret_enc、只驻内存，本行不含任何凭据材料"
		}
		detail, _ := json.Marshal(map[string]any{
			"name": p.Name, "kind": p.Kind, "secret_fingerprint": mask, "note": note,
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionCredentialCreate,
			TargetType: model.AuditTargetCredential, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	return id, err
}

// UpdateCredential 改档（轮换走「改档案」步——6.1.2.4 流程状态化的档案侧终点；审计 diff 不含 secret 值）。
func (d *DB) UpdateCredential(encryptFn EncryptFn, id int64, p model.CredentialWriteParams, actor AuditActor) (bool, error) {
	old, err := d.GetCredentialFullByID(id)
	if err != nil {
		return false, err
	}
	if old == nil {
		return false, nil
	}
	enc := old.SecretEnc
	mask := old.SecretMasked
	secretChanged := false
	if p.Secret != "" && p.Secret != "__unchanged__" {
		enc, err = encryptFn([]byte(p.Secret))
		if err != nil {
			return false, fmt.Errorf("凭据加密失败: %w", err)
		}
		mask = MaskSecret(p.Secret)
		secretChanged = true
	}
	merge := func(o *string, n *string) *string {
		if n != nil {
			return n
		}
		return o
	}
	err = d.Write(func(tx *sql.Tx) error {
		ts := now()
		if _, err := tx.Exec(`UPDATE credentials SET name=?,secret_enc=?,secret_fingerprint=?,owner_scope=?,valid_until=?,
		    v3_security_level=?,v3_auth_protocol=?,v3_auth_passphrase_ref=?,v3_priv_protocol=?,v3_priv_passphrase_ref=?,
		    v3_username=?,v3_context=?,ssh_user=?,updated_at=? WHERE id=?`,
			p.Name, enc, mask, p.OwnerScope, p.ValidUntil,
			merge(old.V3SecurityLevel, p.V3SecurityLevel), merge(old.V3AuthProtocol, p.V3AuthProtocol),
			merge(old.V3AuthPassphraseRef, p.V3AuthPassphraseRef), merge(old.V3PrivProtocol, p.V3PrivProtocol),
			merge(old.V3PrivPassphraseRef, p.V3PrivPassphraseRef), merge(old.V3Username, p.V3Username),
			merge(old.V3Context, p.V3Context), merge(old.SSHUser, p.SSHUser), ts, id); err != nil {
			return fmt.Errorf("改凭据档案 %d: %w", id, err)
		}
		diff := map[string]any{"name": map[string]any{"from": old.Name, "to": p.Name}}
		if secretChanged {
			diff["secret"] = map[string]any{"from": old.SecretMasked, "to": mask, "note": "值只存掩码；轮换四步流程见 SPEC 6.1.2.4"}
		}
		detail, _ := json.Marshal(diff)
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionCredentialUpdate,
			TargetType: model.AuditTargetCredential, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	return true, err
}

// RecordCheckResult 巡检结果落库（分类入库 + 突变审计：最差分类变化即 credential_check_flap）。
func (d *DB) RecordCheckResult(id int64, worst string, detail json.RawMessage, actor AuditActor) error {
	old, err := d.GetCredentialFullByID(id)
	if err != nil {
		return err
	}
	if old == nil {
		return fmt.Errorf("凭据档案 %d 不存在", id)
	}
	return d.Write(func(tx *sql.Tx) error {
		ts := now()
		if _, err := tx.Exec(`UPDATE credentials SET last_check_at=?,last_check_result=?,updated_at=? WHERE id=?`,
			ts, worst, ts, id); err != nil {
			return err
		}
		if old.LastCheckResult != nil && *old.LastCheckResult != worst {
			flap, _ := json.Marshal(map[string]any{"from": *old.LastCheckResult, "to": worst,
				"note": "巡检分类突变：凭据被改的第一手证据（6.1.2.5）；事件中心呈现归 WP-04"})
			if err := appendAuditTx(tx, AuditEntry{
				ActorID: actor.ID, ActorName: actor.Name, Action: "credential_check_flap",
				TargetType: model.AuditTargetCredential, TargetID: fmt.Sprintf("%d", id), Detail: flap,
			}); err != nil {
				return err
			}
		}
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "credential_check",
			TargetType: model.AuditTargetCredential, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
}

// DevicesReferencingCredential 引用该档案的设备清单（改档案全网生效口径的最小实证数据源）。
func (d *DB) DevicesReferencingCredential(credID int64) ([]model.Device, error) {
	rows, err := d.Query(`SELECT `+deviceFullCols+` FROM devices WHERE credential_id=? AND deleted_at IS NULL ORDER BY id`, credID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Device{}
	for rows.Next() {
		dev, err := scanDeviceFull(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *dev)
	}
	return out, rows.Err()
}

// HostsReferencingCredential 引用该档案的主机清单（H14：SSH 类凭据的巡检对象——
// SSH 档案由主机引用而非设备引用，巡检目标解析与设备侧同口径）。
func (d *DB) HostsReferencingCredential(credID int64) ([]model.Host, error) {
	rows, err := d.Query(`SELECT `+hostColumns+` FROM hosts WHERE credential_id=? AND deleted_at IS NULL ORDER BY id`, credID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Host{}
	for rows.Next() {
		var h model.Host
		if err := scanHostRow(rows, &h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// CredentialNameByID 凭据名读取（主机详情区1「凭据绑定」呈现面：只出名与指纹，禁解密禁明文）。
func (d *DB) CredentialNameByID(id int64) (string, string, error) {
	var name, kind string
	err := d.QueryRow(`SELECT name,COALESCE(kind,'') FROM credentials WHERE id=?`, id).Scan(&name, &kind)
	if err == sql.ErrNoRows {
		return "", "", nil
	}
	return name, kind, err
}
