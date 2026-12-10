package deploy

// link_auth_test.go ——  引擎侧凭据贯通：
//   - writeAuthForField 按解析序（直挂＞数据源；集群 vmauth 走组写入凭据）解密出 Basic 对；
//   - vmagent env 文件记法（envflag 下划线形、口令可含 ':'）；
//   - ResolveCredRefs 的 #user/#pass 槽回填（telegraf/categraf 产物用）。

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func linkAuthTestEngine(t *testing.T) (*Engine, *repo.DB, *masterkey.Manager) {
	t.Helper()
	db := engineTestDB(t)
	mk := masterkey.New(filepath.Join(t.TempDir(), "master.key"))
	if _, _, err := mk.Generate(); err != nil {
		t.Fatalf("主密钥: %v", err)
	}
	e := NewEngine(db, mk, nil, nil, EngineConfig{MaxHostConcurrency: HostConcurrencyInit})
	return e, db, mk
}

func TestWriteAuthForFieldAndCredSlots(t *testing.T) {
	e, db, mk := linkAuthTestEngine(t)
	actor := repo.AuditActor{Name: "tester"}
	mkCred := func(name, secret string) int64 {
		id, err := db.CreateCredential(mk.Encrypt, model.CredentialWriteParams{
			Name: name, Kind: model.CredentialKindAPIToken, Secret: secret,
		}, actor)
		if err != nil {
			t.Fatalf("建凭据 %s: %v", name, err)
		}
		return id
	}
	// 口令含 ':' —— 切分只许切首个。
	credID := mkCred("vm-write", "writer:p:a:ss")

	ds := &model.Datasource{
		Name: "vm-manual", Kind: model.DatasourceKindVictoriaMetrics,
		BaseURL: "http://10.0.0.9:8428", AuthType: "basic", CredentialID: &credID,
		Origin: "manual", Status: model.DatasourceStatusUnknown,
	}
	if err := db.CreateDatasource(ds); err != nil {
		t.Fatalf("建数据源: %v", err)
	}
	link := model.ComponentLink{
		SourceHostID: 7, SourceComponentKey: "vmagent", FieldID: "remote_write",
		TargetKind: "datasource", TargetDatasourceID: &ds.ID,
		TargetComponentKey: "victoria-metrics", RenderedURL: "http://10.0.0.9:8428/api/v1/write",
		Status: "active",
	}
	if err := db.ReplaceLinksForField(7, "vmagent", "remote_write", []model.ComponentLink{link}); err != nil {
		t.Fatalf("落关联: %v", err)
	}
	a, ok := e.writeAuthForField(7, "vmagent", "remote_write", nil)
	if !ok {
		t.Fatal("关联数据源凭据应可解析")
	}
	if a.User != "writer" || a.Pass != "p:a:ss" || a.CredID != credID {
		t.Fatalf("凭据对不符: user=%q pass=%q cred=%d", a.User, a.Pass, a.CredID)
	}
	env := vmagentAuthEnvContent(a)
	if !strings.Contains(env, "remoteWrite_basicAuth_username=writer\n") ||
		!strings.Contains(env, "remoteWrite_basicAuth_password=p:a:ss\n") {
		t.Fatalf("env 文件记法不符:\n%s", env)
	}
	if strings.Contains(env, "remoteWrite.basicAuth") {
		t.Fatalf("envflag 变量名不许点分形（真机实测不采纳）:\n%s", env)
	}
	// 无关联主机 → 无凭据（产物逐字节不变的保证）。
	if _, ok := e.writeAuthForField(99, "vmagent", "remote_write", nil); ok {
		t.Fatal("无关联主机不应解析出凭据")
	}

	// cred:// #user/#pass 槽回填（telegraf/categraf 产物形态）。
	content := "username = \"cred://" + strconv.FormatInt(credID, 10) + "#user\"\npassword = \"cred://" + strconv.FormatInt(credID, 10) + "#pass\"\n"
	out, n, err := ResolveCredRefs(db, mk, nil, "test", content)
	if err != nil || n != 2 {
		t.Fatalf("槽回填: n=%d err=%v", n, err)
	}
	if !strings.Contains(out, "username = \"writer\"") || !strings.Contains(out, "password = \"p:a:ss\"") {
		t.Fatalf("槽回填结果不符:\n%s", out)
	}
	// 无 ':' 的 secret 用 #user 槽 → 残留原样（校验阶段报错，不静默置空）。
	plainCred := mkCred("plain", "nocolon")
	bad := "username = \"cred://" + strconv.FormatInt(plainCred, 10) + "#user\"\n"
	out2, _, err := ResolveCredRefs(db, mk, nil, "test", bad)
	if err == nil {
		t.Fatalf("无分隔 secret 的 #user 槽应报错，得 out=%q", out2)
	}
}

