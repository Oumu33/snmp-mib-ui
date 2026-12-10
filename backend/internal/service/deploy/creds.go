// creds.go —— cred:// 引用记法的通道层回填（DESIGN §18.1 接缝契约；WP-03 T16 交割）：
//
//	`cred://<credentials_id>` → v2c community 明文；`cred://<credentials_id>#<keyslot>` →
//	v3 口令槽（#auth/#priv，槽位载荷 JSON {"auth":..,"priv":..}）。
//	真实值仅通道层内存回填（SPEC 10.4.2 凭据引用注入）；解密必走 masterkey.DecryptWithAudit；
//	回执/日志/步骤 detail 禁出现任何凭据材料——本文件所有错误与返回值只含「替换计数」不含值。
package deploy

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

var credRefPattern = regexp.MustCompile(`cred://(\d+)(?:#([a-z_]+))?`)

// ResolveCredRefs 回填 config 内容中的全部 cred:// 引用（返回替换计数；无引用返回 0）。
// 禁改语义：只替换记法本身，内容其余字节不动。
func ResolveCredRefs(db *repo.DB, mk *masterkey.Manager, actorID *int64, actorName, content string) (string, int, error) {
	matches := credRefPattern.FindAllStringSubmatch(content, -1)
	if len(matches) == 0 {
		return content, 0, nil
	}
	// 同 ID 只解密一次（同一档案多处引用不重复触发审计事件）
	type resolved struct {
		community string
		auth      string
		priv      string
		user      string // ：basic 凭据（secret=user:pass）用户名段
		pass      string // ：basic 凭据口令段（首个 ':' 之后全部，口令可含 ':'）
		pair      bool   // ：secret 含 ':' 分隔（#user/#pass 可解析）
	}
	cache := map[int64]*resolved{}
	out := credRefPattern.ReplaceAllStringFunc(content, func(ref string) string {
		m := credRefPattern.FindStringSubmatch(ref)
		var id int64
		fmt.Sscanf(m[1], "%d", &id)
		slot := m[2]
		r, ok := cache[id]
		if !ok {
			row, err := db.GetCredentialFullByID(id)
			if err != nil {
				return ref // 保持原样；替换校验阶段统一报错
			}
			if row == nil {
				return ref
			}
			plain, err := mk.DecryptWithAudit(db, actorID, actorName,
				model.AuditTargetCredential, fmt.Sprintf("%d", id), row.SecretEnc)
			if err != nil {
				return ref
			}
			r = &resolved{community: string(plain)}
			if u, p, ok := strings.Cut(string(plain), ":"); ok {
				r.user, r.pass, r.pair = u, p, true
			}
			if row.Kind == model.CredentialKindSNMPv3 {
				var slots map[string]string
				if json.Unmarshal([]byte(string(plain)), &slots) == nil {
					r.auth, r.priv = slots["auth"], slots["priv"]
				}
			}
			cache[id] = r
		}
		switch {
		case slot == "auth":
			return r.auth
		case slot == "priv":
			return r.priv
		case slot == "user":
			if r.pair {
				return r.user
			}
		case slot == "pass":
			if r.pair {
				return r.pass
			}
		case slot == "":
			return r.community
		}
		return ref
	})
	// 校验：不允许残留任何 cred://（残留=回填失败，禁把未回填产物当成功落盘）
	if remain := credRefPattern.FindAllString(out, -1); len(remain) > 0 {
		return out, 0, fmt.Errorf("cred:// 回填未完成（残留 %d 处，档案缺失或解密失败）；禁以未回填产物落盘", len(remain))
	}
	return out, len(matches), nil
}

// HasCredRefs 内容是否含凭据引用（credential_bearing 判定的内容级依据，叠加版本元数据）。
// 判定与回填同一把尺（credRefPattern：cred://<id> 记法本体）：注释里只提及
// cred:// 字面（如「凭据走 cred:// 引用」的说明行）不算承载——裸子串判定曾把
// 这类纯说明内容误判 0600 落盘（校验线 2026-12-05 提出）。
func HasCredRefs(content string) bool {
	return credRefPattern.MatchString(content)
}

// FileModeForContent 配置落盘权限：凭据承载（元数据标记或**引用态**内容含
// cred://）→ 0600，否则 0644。注意必须对回填前的引用态内容判定——回填后
// 内容里已无 cred:// 字面（残留即报错），对回填态判定恒为假（ 活验
// 抓到的落盘 0644 缺陷即此）。
func FileModeForContent(bearing bool, rawContent string) uint32 {
	if bearing || HasCredRefs(rawContent) {
		return 0o600
	}
	return 0o644
}
