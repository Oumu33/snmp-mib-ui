package configgen

// link_cred_test.go ——  生成面凭据贯通：
//   - telegraf push 模式：同主机 VM 数据源带凭据 → outputs.http 补 cred:// 引用；
//     无凭据 → 产物逐字节不变；pull 模式永不加。
//   - categraf 装配校验闸放行 [[writers]] 的 basic_auth_* 键（草稿带凭据引用可过闸）。

import (
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func TestTelegrafPushCredRefs(t *testing.T) {
	db := epGenDB(t)
	s := New(db, "", nil)
	tgt := &model.ConfigTarget{ID: 2, InstanceID: int64p(54), Carrier: "component_instance", FilePath: "telegraf.conf", Format: "conf"}
	dev := &model.Device{ID: 2, MgmtIP: "192.0.2.120", Port: 161, DataMode: model.DataModePush,
		CollectorInstanceID: int64p(54)}
	auth := &AuthPlan{Version: "v2c", Name: "cred_1", CommunityRef: "cred://1", CredentialID: 1}
	plans := []*DevicePlan{{Device: dev, Auth: auth}}

	// 无凭据数据源在位前：push 产物不带 username/password（逐字节口径由
	// TestTelegrafPushURLOverride 的占位字面断言共同钉住）。
	content, _, err := s.assembleTelegraf(plans, tgt)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(content, "username = \"cred://") {
		t.Fatalf("无凭据时不应出现 cred 引用:\n%s", tailFor(content, "outputs.http"))
	}

	// 同主机 victoria-metrics 实例（52）的数据源挂凭据 → push 补引用行。
	credID, err := db.CreateCredential(func(b []byte) ([]byte, error) { return append([]byte("enc:"), b...), nil },
		model.CredentialWriteParams{Name: "vm-write", Kind: model.CredentialKindAPIToken, Secret: "wu:wp"},
		repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("建凭据: %v", err)
	}
	vmInst := int64(52)
	ds := &model.Datasource{
		Name: "vm@rocky", Kind: model.DatasourceKindVictoriaMetrics,
		BaseURL: "http://192.0.2.120:8428", AuthType: "basic", CredentialID: &credID,
		Origin: model.DatasourceOriginPlatform, InstanceID: &vmInst, Status: model.DatasourceStatusUnknown,
	}
	if err := db.CreateDatasource(ds); err != nil {
		t.Fatalf("建数据源: %v", err)
	}
	content, _, err = s.assembleTelegraf(plans, tgt)
	if err != nil {
		t.Fatal(err)
	}
	wantUser := "username = \"cred://" + strconv.FormatInt(credID, 10) + "#user\""
	wantPass := "password = \"cred://" + strconv.FormatInt(credID, 10) + "#pass\""
	if !strings.Contains(content, wantUser) || !strings.Contains(content, wantPass) {
		t.Fatalf("push 产物应补凭据引用 %q / %q:\n%s", wantUser, wantPass, tailFor(content, "outputs.http"))
	}

	// pull 模式：永不加凭据行。
	devPull := &model.Device{ID: 2, MgmtIP: "192.0.2.120", Port: 161, DataMode: model.DataModePull,
		CollectorInstanceID: int64p(54)}
	content, _, err = s.assembleTelegraf([]*DevicePlan{{Device: devPull, Auth: auth}}, tgt)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(content, "#user\"") || strings.Contains(content, "outputs.http") {
		t.Fatalf("pull 产物不应含 push 凭据行:\n%s", content)
	}
}

func TestCategrafGuardAllowsWriterBasicAuth(t *testing.T) {
	content := "[global]\nhostname = \"rhelhost\"\n[[writers]]\n" +
		"url = \"http://10.0.1.10:8428/api/v1/write\"\n" +
		"basic_auth_user = \"cred://19#user\"\nbasic_auth_pass = \"cred://19#pass\"\ntimeout = 5000\n"
	if err := ValidateAuthoredCategrafMainConfig(content); err != nil {
		t.Fatalf("writers 带 basic_auth 引用应放行: %v", err)
	}
}

