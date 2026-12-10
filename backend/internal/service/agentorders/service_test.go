// service_test.go —— WP-10 执行面订单封包与签发单测（缺口清单 A-1 服务层）。
// 钉死：canonical JSON 确定性（键字典序/整数原样）、Ed25519 签名-验签闭环与逐字段篡改必失效、
// plan_hash 幂等同源、steps 六值白名单与结构化参数校验、发单幂等、交付签名闭环
// （execution_token 在载荷内、重交付同包同签名）、密钥文件 0600。
package agentorders

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func newTestService(t *testing.T) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := repo.Open(filepath.Join(dir, "svc.db"))
	if err != nil {
		t.Fatalf("开库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	home := filepath.Join(dir, "data", "keys")
	return New(db, home), home
}

func mustHost(t *testing.T, db *repo.DB) int64 {
	t.Helper()
	ts := int64(1700000000000)
	res, err := db.Exec(`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,status,agent_expected,created_at,updated_at)
	  VALUES(1,'svc-host','10.1.1.1',22,'unknown',1,?,?)`, ts, ts)
	if err != nil {
		t.Fatalf("夹具 host: %v", err)
	}
	_ = res
	return 1
}

func TestCanonicalJSONDeterminism(t *testing.T) {
	a := map[string]any{"z": int64(1), "a": "x", "m": map[string]any{"b": int64(2), "a": []any{int64(3), true}}}
	b := map[string]any{"a": "x", "m": map[string]any{"a": []any{int64(3), true}, "b": int64(2)}, "z": int64(1)}
	ca, err := CanonicalJSON(a)
	if err != nil {
		t.Fatal(err)
	}
	cb, err := CanonicalJSON(b)
	if err != nil {
		t.Fatal(err)
	}
	if string(ca) != string(cb) {
		t.Fatalf("canonical 应与键序无关:\n%s\n%s", ca, cb)
	}
	if !strings.Contains(string(ca), `"a":"x"`) || strings.Contains(string(ca), ", ") {
		t.Fatalf("键应字典序且无空白: %s", ca)
	}
	if !strings.Contains(string(ca), `"z":1`) {
		t.Fatalf("整数应原样（禁浮点化）: %s", ca)
	}
}

func mustPkg(t *testing.T) *model.AgentOrderPackage {
	t.Helper()
	three := 30
	return &model.AgentOrderPackage{
		OrderSchema: 1, OrderID: "ao-1", OrderType: model.AgentOrderProbeOnly, HostID: 7,
		PlanHash: "sha256:abc", ManifestVersion: 0, TargetVersion: "", ContentHash: "",
		IssuedAt: "2026-11-06T00:00:00Z", ExpiresAt: "2026-11-07T00:00:00Z",
		ExecutionToken: model.AgentExecToken{TokenID: "tok-h7-e1", Epoch: 1},
		Steps: []model.AgentOrderStep{
			{StepID: "s1", Action: model.StepActionCaptureHash, Path: "/opt/x.conf"},
			{StepID: "s2", Action: model.StepActionSleep, Seconds: &three},
		},
	}
}

func TestSignVerifyRoundTripAndTamper(t *testing.T) {
	svc, _ := newTestService(t)
	priv, pub, err := svc.loadOrGenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	pkg := mustPkg(t)
	sig, err := SignPackage(priv, pkg)
	if err != nil {
		t.Fatal(err)
	}
	pkg.Signature = sig
	ok, err := VerifyPackageSignature(pub, pkg)
	if err != nil || !ok {
		t.Fatalf("验签应过: %v %v", ok, err)
	}
	// 逐字段篡改必失效（含 execution_token——载荷六字段全量在包内）
	for _, mut := range []func(p *model.AgentOrderPackage){
		func(p *model.AgentOrderPackage) { p.OrderID = "ao-2" },
		func(p *model.AgentOrderPackage) { p.HostID = 8 },
		func(p *model.AgentOrderPackage) { p.ExecutionToken.Epoch = 2 },
		func(p *model.AgentOrderPackage) { p.ExecutionToken.TokenID = "tok-h7-e9" },
		func(p *model.AgentOrderPackage) { p.TargetVersion = "1.2.3" },
		func(p *model.AgentOrderPackage) { p.ContentHash = "sha256:zzz" },
		func(p *model.AgentOrderPackage) { p.ExpiresAt = "2026-11-08T00:00:00Z" },
		func(p *model.AgentOrderPackage) { p.Steps[0].Path = "/etc/passwd" },
		func(p *model.AgentOrderPackage) { p.PlanHash = "sha256:other" },
	} {
		p := mustPkg(t)
		p.Signature = sig
		mut(p)
		if ok, err := VerifyPackageSignature(pub, p); err != nil || ok {
			t.Fatalf("篡改后验签必须失败（载荷含全量字段）: ok=%v err=%v", ok, err)
		}
	}
}

func TestSignPayloadExcludesSignature(t *testing.T) {
	pkg := mustPkg(t)
	pl, err := SignPayload(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(pl), `"signature"`) {
		t.Fatalf("签名载荷不得含 signature 键: %s", pl)
	}
	for _, k := range []string{"order_id", "host_id", "epoch", "target_version", "content_hash", "expires_at"} {
		if !strings.Contains(string(pl), `"`+k+`"`) {
			t.Fatalf("签名载荷应含 %s: %s", k, pl)
		}
	}
}

func TestValidateStepsSixActions(t *testing.T) {
	threeHundred := 300
	tooLong := 301
	exit0 := 0
	status200 := 200
	happy := []model.AgentOrderStep{
		{StepID: "s1", Action: model.StepActionWriteFile, Path: "/opt/a.conf", ContentB64: "aGk="},
		{StepID: "s2", Action: model.StepActionServiceAction, Unit: "x.service", Op: "restart"},
		{StepID: "s3", Action: model.StepActionRunValidate, Argv: []string{"/usr/bin/x", "--check"}, ExpectExit: &exit0},
		{StepID: "s4", Action: model.StepActionHTTPProbe, URL: "http://127.0.0.1:8080/-/ready", ExpectStatus: &status200},
		{StepID: "s5", Action: model.StepActionSleep, Seconds: &threeHundred},
		{StepID: "s6", Action: model.StepActionCaptureHash, Path: "/opt/a.conf"},
	}
	if err := ValidateSteps(happy); err != nil {
		t.Fatalf("六动作合法样例应过: %v", err)
	}
	bad := []struct {
		name  string
		steps []model.AgentOrderStep
	}{
		{"未知 action", []model.AgentOrderStep{{StepID: "s", Action: "rm_rf"}}},
		{"缺 step_id", []model.AgentOrderStep{{Action: model.StepActionSleep}}},
		{"step_id 重复", []model.AgentOrderStep{{StepID: "s", Action: model.StepActionCaptureHash, Path: "/a"}, {StepID: "s", Action: model.StepActionCaptureHash, Path: "/b"}}},
		{"write_file 缺内容", []model.AgentOrderStep{{StepID: "s", Action: model.StepActionWriteFile, Path: "/a"}}},
		{"service_action 非法 op", []model.AgentOrderStep{{StepID: "s", Action: model.StepActionServiceAction, Unit: "x", Op: "kill"}}},
		{"run_validate 禁自由 shell 文本（无 argv 数组）", []model.AgentOrderStep{{StepID: "s", Action: model.StepActionRunValidate, ExpectExit: &exit0}}},
		{"http_probe 缺期望码", []model.AgentOrderStep{{StepID: "s", Action: model.StepActionHTTPProbe, URL: "http://x"}}},
		{"sleep 超 300s", []model.AgentOrderStep{{StepID: "s", Action: model.StepActionSleep, Seconds: &tooLong}}},
		{"capture_hash 缺 path", []model.AgentOrderStep{{StepID: "s", Action: model.StepActionCaptureHash}}},
	}
	for _, tc := range bad {
		if err := ValidateSteps(tc.steps); err == nil {
			t.Fatalf("%s 应拒: %v", tc.name, tc.steps)
		}
	}
}

func TestIssueAndIdempotency(t *testing.T) {
	svc, _ := newTestService(t)
	hostID := mustHost(t, svc.DB)
	in := IssueIn{HostID: hostID, OrderType: model.AgentOrderProbeOnly, CreatedBy: "tester",
		Steps: []model.AgentOrderStep{{StepID: "s1", Action: model.StepActionCaptureHash, Path: "/opt/x"}}}
	o1, created, err := svc.Issue(in)
	if err != nil || !created {
		t.Fatalf("首发: %v created=%v", err, created)
	}
	if o1.OrderUID == "" || o1.PlanHash == "" || o1.Status != model.AOStatusPending {
		t.Fatalf("发单字段: %+v", o1)
	}
	o2, created, err := svc.Issue(in)
	if err != nil || created || o2.ID != o1.ID {
		t.Fatalf("同计划幂等重发应返回既有单: %v created=%v", err, created)
	}
	// 内容变化 → 新单（不同 plan_hash）
	in2 := in
	in2.Steps = []model.AgentOrderStep{{StepID: "s1", Action: model.StepActionCaptureHash, Path: "/opt/y"}}
	o3, created, err := svc.Issue(in2)
	if err != nil || !created || o3.ID == o1.ID {
		t.Fatalf("不同计划应另立新单: %v created=%v", err, created)
	}
	// 非法 order_type 400
	if _, _, err := svc.Issue(IssueIn{HostID: hostID, OrderType: "nope"}); err == nil {
		t.Fatalf("非法 order_type 应拒")
	}
	// 非法 steps 400
	if _, _, err := svc.Issue(IssueIn{HostID: hostID, OrderType: model.AgentOrderProbeOnly,
		Steps: []model.AgentOrderStep{{StepID: "s", Action: "nope"}}}); err == nil {
		t.Fatalf("非法 steps 应拒")
	}
}

func TestDeliverSignedCycle(t *testing.T) {
	svc, home := newTestService(t)
	hostID := mustHost(t, svc.DB)
	o, _, err := svc.Issue(IssueIn{HostID: hostID, OrderType: model.AgentOrderProbeOnly, CreatedBy: "t",
		Steps: []model.AgentOrderStep{{StepID: "s1", Action: model.StepActionCaptureHash, Path: "/opt/x"}}})
	if err != nil {
		t.Fatal(err)
	}
	if o.Signature != "" {
		t.Fatalf("发单时不应有签名（签名随交付落包）: %q", o.Signature)
	}
	// 首交付：pending→delivered + 签名 + 令牌
	pkg1, err := svc.DeliverSigned(o, 5)
	if err != nil {
		t.Fatalf("交付: %v", err)
	}
	if pkg1.ExecutionToken.Epoch != 1 || pkg1.ExecutionToken.TokenID == "" {
		t.Fatalf("交付包应带令牌: %+v", pkg1.ExecutionToken)
	}
	if pkg1.Signature == "" {
		t.Fatalf("交付包应有签名")
	}
	pub, err := svc.Pubkey()
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyPackageSignature(pub, pkg1); err != nil || !ok {
		t.Fatalf("交付包验签应过: %v %v", ok, err)
	}
	// 重交付：同包同签名（SPEC 11.7 plan_hash 行幂等口径）
	row2, err := svc.DB.AgentOrderByUID(o.OrderUID)
	if err != nil {
		t.Fatal(err)
	}
	pkg2, err := svc.DeliverSigned(row2, 5)
	if err != nil {
		t.Fatal(err)
	}
	if pkg2.Signature != pkg1.Signature || pkg2.ExecutionToken != pkg1.ExecutionToken {
		t.Fatalf("重交付应返回同包: %v vs %v", pkg2.ExecutionToken, pkg1.ExecutionToken)
	}
	// 密钥文件 0600（主密钥同款纪律）
	st, err := os.Stat(filepath.Join(home, "order_signing.key"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("密钥文件应 0600: %v", perm)
	}
}

func TestPlanHashStableAndSensitive(t *testing.T) {
	steps := []byte(`[{"step_id":"s1","action":"capture_hash","path":"/a"}]`)
	h1, err := PlanHash(model.AgentOrderProbeOnly, 7, 0, "", "", steps)
	if err != nil {
		t.Fatal(err)
	}
	h2, _ := PlanHash(model.AgentOrderProbeOnly, 7, 0, "", "", steps)
	if h1 != h2 {
		t.Fatalf("同计划同哈希")
	}
	h3, _ := PlanHash(model.AgentOrderConfigUpdate, 7, 0, "", "", steps)
	if h1 == h3 {
		t.Fatalf("order_type 变化应改哈希")
	}
	h4, _ := PlanHash(model.AgentOrderProbeOnly, 8, 0, "", "", steps)
	if h1 == h4 {
		t.Fatalf("host 变化应改哈希")
	}
}
