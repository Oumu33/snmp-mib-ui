package deploy

// link_auth.go ——  关联凭据解析（写入端渲染共用）。
//
// 凭据单一事实源（口径定死）：写入端组件（vmagent/telegraf/categraf 等）经
// component_links 关联到目标端时，Basic 凭据按序解析——
//  1. 关联行直挂 credential_id（0033；无数据源可依时的兜底）；
//  2. 目标数据源（target_datasource_id）的 credential_id。
// 集群例外：目标数据源是集群组 vmauth 数据源时，其 credential_id 承载的是
// 只读（/select）凭据（消费侧用）；写入凭据取组账 auth_credential_id（经
// ClusterMembership 按 数据源实例主机+vmauth 反推组）。旧组未分用户时组凭据
// 即读写凭据，行为与分用户前一致。
//
// 解密只在后端进程内发生（DecryptWithAudit 留痕）；明文只进渲染产物
// （env 文件 0600 / cred:// 回填），禁入日志、回执、计划原文与 rendered_url。

import (
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// basicAuth 解析出的 Basic 凭据（明文只在内存）。
type basicAuth struct {
	User   string
	Pass   string
	CredID int64
}

// decryptBasic 凭据档案 → Basic 凭据对（secret 记法 user:pass，首个 ':' 切分）。
func (e *Engine) decryptBasic(credID int64, actorID *int64) (basicAuth, bool) {
	row, err := e.db.GetCredentialFullByID(credID)
	if err != nil || row == nil {
		return basicAuth{}, false
	}
	plain, err := e.mk.DecryptWithAudit(e.db, actorID, "deploy-engine",
		model.AuditTargetCredential, fmt.Sprintf("%d", credID), row.SecretEnc)
	if err != nil {
		return basicAuth{}, false
	}
	u, p, ok := cutPair(string(plain))
	if !ok {
		return basicAuth{}, false
	}
	return basicAuth{User: u, Pass: p, CredID: credID}, true
}

// cutPair user:pass 切分（口令可含 ':'，只切首个）。
func cutPair(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == ':' {
			return s[:i], s[i+1:], true
		}
	}
	return "", "", false
}

// resolveBasicAuthForLink 单条关联的写入凭据解析（序见 repo.ResolveLinkWriteCredentialID）。
func (e *Engine) resolveBasicAuthForLink(l model.ComponentLink, actorID *int64) (basicAuth, bool) {
	credID, ok := e.db.ResolveLinkWriteCredentialID(l)
	if !ok {
		return basicAuth{}, false
	}
	return e.decryptBasic(credID, actorID)
}

// writeAuthForField 某主机某组件某字段的 active 关联集 → 首个可解析的写入凭据。
// 多目标关联（多 url）时各目标凭据可能不同；vmagent envflag 只有一个
// basicAuth 槽位——多目标多凭据形态本件按首个可解析凭据统一（报告登记此限）。
func (e *Engine) writeAuthForField(hostID int64, compKey, field string, actorID *int64) (basicAuth, bool) {
	links, err := e.db.ListLinksForField(hostID, compKey, field)
	if err != nil {
		return basicAuth{}, false
	}
	for _, l := range links {
		if a, ok := e.resolveBasicAuthForLink(l, actorID); ok {
			return a, true
		}
	}
	return basicAuth{}, false
}

// vmagentAuthEnv vmagent 写入凭据的 envflag 环境文件内容与落盘路径。
// envflag 记法（真机实测 2026-11-29）：旗标名 '.'/'-' → '_'，大小写保留
// （remoteWrite.basicAuth.password → remoteWrite_basicAuth_password）。
func (e *Engine) vmagentAuthEnvPath() string {
	return fmt.Sprintf("%s/etc/vmagent/vmagent-auth.env", e.cfg.DeployRoot)
}

func vmagentAuthEnvContent(a basicAuth) string {
	return "# 由 mibui-fusion 部署引擎按关联凭据生成（0600；禁手改；改凭据/关联后重新部署刷新）\n" +
		"remoteWrite_basicAuth_username=" + a.User + "\n" +
		"remoteWrite_basicAuth_password=" + a.Pass + "\n"
}
