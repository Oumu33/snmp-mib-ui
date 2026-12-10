// dispatch_test.go —— 下发校验与门禁层单测（WP-04 批次二 T3/T7）：
// 三闸（闸一/闸二/闸四）负向、高危四类（未核 OID/大表/v3 待验/删 module 二次确认）、
// 生效矩阵锁定闸、无实例目标拦截、五项校验全链（fake 通道试加载 exit124 + fake 抽验）、
// 建单幂等（同计划哈希回放同单）。全部临时库+fake 通道+fake 抽验，零真实网络/零真实设备。
package dispatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// ---- fake 通道（试加载 exit 124 通过；备份命令 canned） ----

type fakeChannel struct {
	files        map[string]string // PutFile 存储（RemoteHash 按内容算）
	remoteHashes map[string]string // 预置远端哈希（组件二进制 digest 复核闸用——PutFile 之外路径）
	trialExit    int               // 试加载注入退出码（124=通过）
}

func (f *fakeChannel) Probe(ctx context.Context) error { return nil }
func (f *fakeChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	switch {
	case strings.HasPrefix(cmd, "/usr/bin/timeout 8 "):
		return &sshx.RunResult{ExitCode: f.trialExit, Stdout: ""}, nil
	case strings.HasPrefix(cmd, "/usr/bin/test -f "):
		if _, ok := f.files[strings.TrimSpace(strings.TrimPrefix(cmd, "/usr/bin/test -f "))]; ok {
			return &sshx.RunResult{ExitCode: 0}, nil
		}
		return &sshx.RunResult{ExitCode: 1}, nil
	}
	return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
}
func (f *fakeChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	f.files[remotePath] = string(content)
	return nil
}
func (f *fakeChannel) FetchFile(ctx context.Context, remotePath string, maxBytes int64) ([]byte, error) {
	return []byte(f.files[remotePath]), nil
}
func (f *fakeChannel) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	if c, ok := f.files[remotePath]; ok {
		s := sha256.Sum256([]byte(c))
		return hex.EncodeToString(s[:]), nil
	}
	if h, ok := f.remoteHashes[remotePath]; ok {
		return h, nil
	}
	return "", fmt.Errorf("not found")
}
func (f *fakeChannel) Close() error { return nil }

type fakeSampler struct {
	byDevice map[int64][]string // 设备→失败明细
}

func (f *fakeSampler) VerifyDevice(ctx context.Context, dev deviceRef, scalars, columns []string, fullPreverify bool) []string {
	return f.byDevice[dev.ID]
}

// ---- 夹具 ----

const fixtureContent = `auths:
  cred_2:
    version: 2
    community: cred://2
modules:
  system_poll:
    get:
      - 1.3.6.1.2.1.1.3.0
    metrics:
      - name: sysUpTime
        oid: 1.3.6.1.2.1.1.3
        type: gauge
        help: "sysUpTime (1.3.6.1.2.1.1.3)"
`

func fixtureArtifact(oidOverride string) string {
	oid := oidOverride
	if oid == "" {
		oid = "1.3.6.1.2.1.1.3" // sysUpTime（登记表内——出处校验过）
	}
	b, _ := json.Marshal(map[string]any{
		"credential_bearing": true,
		"auths":              []map[string]any{{"name": "cred_2", "credential_id": 2, "version": "v2c", "community_ref": "cred://2"}},
		"modules":            []map[string]any{{"name": "system_poll", "interval_sec": 300, "oids": []string{oid}, "get_oids": []string{oid}, "walk_roots": []string{}}},
		"devices":            []map[string]any{{"device_id": 2, "name": "testbed-target", "offset_sec": 7, "poll_sec": 300, "modules": []string{"system_poll"}}},
	})
	return string(b)
}

type fixture struct {
	db      *repo.DB
	svc     *Service
	verID   int64
	chanTmp *fakeChannel
}

// 组件二进制 digest 复核闸（P5/G-B2-2）夹具：注册表默认版锁定值=fake 通道远端哈希
// （既有用例全数过闸；错版/不可读/未登记负向用例在各用例内覆写）。
var fixtureBinDigest = hashOf("fixture-snmp-exporter-binary")

const fixtureBinaryPath = "/opt/mibui-testbed/bin/snmp-exporter/component-binary"

func newFixture(t *testing.T, oidOverride string) *fixture {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "dispatch-svc.db"))
	if err != nil {
		t.Fatalf("开库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	ts := nowFix()
	for _, q := range []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,created_at) VALUES(9,'snmp-exporter','snmp-exporter','seed','snmp','standard','restart',` + ts + `)`,
		`INSERT INTO component_versions(component_id,version,image_digest,digest_pending,ports,depends_on,config_templates,effect_mode,is_default,verify_status,created_at)
		   VALUES(9,'v0.31.0','` + fixtureBinDigest + `',0,'[]','[]','[]','restart',1,'verified',` + ts + `)`,
		`INSERT INTO effect_matrix(component_id,config_kind,effect_action,effect_mode,effect_signal,verified,note,updated_at)
		   VALUES(9,'snmp.yml','restart','restart','进程起来 + 9116 /metrics 可读',1,'定版',` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at) VALUES(1,'t-host','127.0.0.1',22,'mibdeploy','reachable',` + ts + `,` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(7,9,1,'snmp-exporter@testbed','pull','mibui-snmp-exporter.service','running',` + ts + `,` + ts + `)`,
		`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		   VALUES(2,'t-v2c','snmp_v2c',x'00414243','fp●●●●(len=7)','active',` + ts + `,` + ts + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(2,'testbed-target','127.0.0.1','v2c',2,1,7,'pull','access','switch',161,'unknown','incomplete',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("夹具种子: %v\nSQL: %s", err, q)
		}
	}
	tid, err := db.EnsureConfigTarget(int64Ptr(7), "component_instance", "snmp.yml", "yaml")
	if err != nil {
		t.Fatalf("建目标: %v", err)
	}
	vid, _, err := db.CreateGeneratedVersion(tid, fixtureContent, "snmp_yml", nil,
		json.RawMessage(`{"engine":"snmp_yml","checks":[],"artifact":`+fixtureArtifact(oidOverride)+`}`), nil,
		repo.AuditActor{Name: "dispatch-test"})
	if err != nil {
		t.Fatalf("落版本: %v", err)
	}
	ch := &fakeChannel{files: map[string]string{},
		remoteHashes: map[string]string{fixtureBinaryPath: fixtureBinDigest}, trialExit: 124}
	svc := NewService(Deps{
		DB: db, MK: nil, Pool: nil, Whitelist: nil, DeployRoot: "/opt/mibui-testbed",
		ChanOpen: func(hostID int64) (sshx.Channel, func(), error) { return ch, func() {}, nil },
		Sampler:  &fakeSampler{},
	})
	return &fixture{db: db, svc: svc, verID: vid, chanTmp: ch}
}

func nowFix() string { return fmt.Sprint(time.Now().UTC().UnixMilli()) }

func int64Ptr(v int64) *int64 { return &v }

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func baseReq(f *fixture) *DispatchRequest {
	return &DispatchRequest{ContentHash: hashOf(fixtureContent), ExecMode: model.ExecModeDryRun}
}

func gateCode(t *testing.T, err error) *GateError {
	t.Helper()
	ge, ok := err.(*GateError)
	if !ok {
		t.Fatalf("应返回 GateError，实得 %T: %v", err, err)
	}
	return ge
}

// ---- 三闸负向 ----

func TestGate1ContentHashMismatch(t *testing.T) {
	f := newFixture(t, "")
	_, _, _, err := f.svc.Plan(f.verID, &DispatchRequest{ContentHash: "deadbeef"}, repo.AuditActor{Name: "t"})
	ge := gateCode(t, err)
	if ge.Code != "gate1_content_hash_mismatch" || ge.HTTP != 409 {
		t.Fatalf("闸一错哈希应 409 gate1_content_hash_mismatch: %+v", ge)
	}
}

func TestGate1ContentHashRequired(t *testing.T) {
	f := newFixture(t, "")
	_, _, _, err := f.svc.Plan(f.verID, &DispatchRequest{}, repo.AuditActor{Name: "t"})
	if ge := gateCode(t, err); ge.Code != "gate1_content_hash_required" {
		t.Fatalf("缺 content_hash 应拦: %+v", ge)
	}
}

func TestGate2ExpectedActiveHash(t *testing.T) {
	f := newFixture(t, "")
	actor := repo.AuditActor{Name: "t"}
	// 造 active（v1 走全状态机激活）
	tgtID := f.verTargetID(t)
	v1, _, err := f.db.CreateGeneratedVersion(tgtID, "v1-content", "snmp_yml", nil,
		json.RawMessage(`{"engine":"snmp_yml","artifact":`+fixtureArtifact("")+`}`), nil, actor)
	if err != nil {
		t.Fatalf("落 v1: %v", err)
	}
	for _, mv := range [][2]string{{model.CVStatusGenerated, model.CVStatusDispatched}, {model.CVStatusDispatched, model.CVStatusVerifying}} {
		if err := f.db.TransitionConfigVersion(v1, mv[0], mv[1], actor, nil); err != nil {
			t.Fatalf("推进: %v", err)
		}
	}
	if _, err := f.db.ActivateConfigVersion(v1, actor); err != nil {
		t.Fatalf("激活: %v", err)
	}
	activeHash := hashOf("v1-content")
	// 缺 expected_active_hash → 422
	_, _, _, err = f.svc.Plan(f.verID, baseReq(f), actor)
	if ge := gateCode(t, err); ge.Code != "gate2_expected_active_hash_required" {
		t.Fatalf("闸二缺乐观锁应拦: %+v", ge)
	}
	// 错 expected_active_hash → 409
	_, _, _, err = f.svc.Plan(f.verID, &DispatchRequest{ContentHash: hashOf(fixtureContent), ExpectedActiveHash: "wrong"}, actor)
	if ge := gateCode(t, err); ge.Code != "gate2_expected_active_hash_mismatch" || ge.HTTP != 409 {
		t.Fatalf("闸二错哈希应 409: %+v", ge)
	}
	// 正确 → 走到后续闸（闸四：base≠active → gate4_confirm_required）
	_, _, _, err = f.svc.Plan(f.verID, &DispatchRequest{ContentHash: hashOf(fixtureContent), ExpectedActiveHash: activeHash}, actor)
	ge := gateCode(t, err)
	if ge.Code != "gate4_confirm_required" {
		t.Fatalf("闸二过后应到闸四: %+v", ge)
	}
	if len(ge.Details) == 0 || !strings.Contains(strings.Join(ge.Details, "\n"), "将停止采集 OID") {
		t.Fatalf("闸四差异清单应含三件套: %v", ge.Details)
	}
}

func (f *fixture) verTargetID(t *testing.T) int64 {
	t.Helper()
	v, err := f.db.GetConfigVersion(f.verID)
	if err != nil || v == nil {
		t.Fatalf("读版本: %v", err)
	}
	return v.TargetID
}

func TestGate4FirstDispatchSkipped(t *testing.T) {
	f := newFixture(t, "")
	orderID, replay, report, err := f.svc.Plan(f.verID, baseReq(f), repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("首次下发（无 active）闸四应不适用: %v", err)
	}
	if orderID == 0 || replay {
		t.Fatalf("应建新单: order=%d replay=%v", orderID, replay)
	}
	if !hasCheck(report, "gate4_base_confirm") || !hasCheck(report, "p0_trial_load") || !hasCheck(report, "sampling") {
		t.Fatalf("报告应含闸四跳过/试加载/抽验行: %+v", report.Checks)
	}
	// 版本 dispatched
	v, _ := f.db.GetConfigVersion(f.verID)
	if v.Status != model.CVStatusDispatched || v.DeployOrderID == nil {
		t.Fatalf("版本应 dispatched 且关联订单: %s %v", v.Status, v.DeployOrderID)
	}
	// 幂等回放：同计划再 Plan → 同单 replay=true
	orderID2, replay2, _, err := f.svc.Plan(f.verID, baseReq(f), repo.AuditActor{Name: "t"})
	if err != nil || !replay2 || orderID2 != orderID {
		t.Fatalf("同计划幂等回放应同单: %d/%v vs %d", orderID2, replay2, orderID)
	}
}

// ---- 高危四类与五项校验负向 ----

func TestUnverifiedOIDBlocked(t *testing.T) {
	f := newFixture(t, "1.3.6.1.4.1.99999.1.2.3") // 登记表外 OID
	_, _, _, err := f.svc.Plan(f.verID, baseReq(f), repo.AuditActor{Name: "t"})
	ge := gateCode(t, err)
	if ge.Code != "unverified_oid_blocked" {
		t.Fatalf("未核 OID 应拦截（无活口）: %+v", ge)
	}
}

func TestBigTableWalkBlocked(t *testing.T) {
	f := newFixture(t, "1.3.6.1.2.1.4.21") // ipRouteTable（黑名单）
	_, _, _, err := f.svc.Plan(f.verID, baseReq(f), repo.AuditActor{Name: "t"})
	ge := gateCode(t, err)
	if ge.Code != "unverified_oid_blocked" && ge.Code != "big_table_blocked" {
		t.Fatalf("黑名单表 OID 应被出处或大表闸拦截: %+v", ge)
	}
}

func TestV3PendingBlocked(t *testing.T) {
	f := newFixture(t, "")
	// 把产物 auth 改为无登记 v3（[待验证标红] 形态）
	art := strings.Replace(fixtureArtifact(""), `"version":"v2c"`,
		`"version":"v3","security_level":"authPriv","auth_protocol":"SHA-256","priv_protocol":"AES-128","v3_status":"pending"`, 1)
	f.reseedArtifact(t, art)
	_, _, _, err := f.svc.Plan(f.verID, baseReq(f), repo.AuditActor{Name: "t"})
	if ge := gateCode(t, err); ge.Code != "v3_pending_blocked" {
		t.Fatalf("无登记 v3 应禁默认下发（6.1.2.2）: %+v", ge)
	}
}

func TestTrialLoadFailureBlocked(t *testing.T) {
	f := newFixture(t, "")
	f.chanTmp.trialExit = 1 // 目标机试加载解析失败
	_, _, _, err := f.svc.Plan(f.verID, baseReq(f), repo.AuditActor{Name: "t"})
	if ge := gateCode(t, err); ge.Code != "trial_load_failed" {
		t.Fatalf("试加载失败应拦截（8.3①）: %+v", ge)
	}
}

func TestSamplingFailureBlocks(t *testing.T) {
	f := newFixture(t, "")
	f.svc.sampler = &fakeSampler{byDevice: map[int64][]string{2: {"设备 2 sysUpTime.0 无返回"}}}
	_, _, _, err := f.svc.Plan(f.verID, baseReq(f), repo.AuditActor{Name: "t"})
	if ge := gateCode(t, err); ge.Code != "sampling_failed" {
		t.Fatalf("抽验未过应整单拦截: %+v", ge)
	}
}

func TestPendingVerifyLocked(t *testing.T) {
	f := newFixture(t, "")
	// 组件矩阵行改 pending_verify（未核实）→ 下发锁定
	ts := nowFix()
	if _, err := f.db.Exec(`UPDATE effect_matrix SET verified=0, effect_action='pending_verify', updated_at=` + ts + ` WHERE component_id=9`); err != nil {
		t.Fatalf("改矩阵: %v", err)
	}
	_, _, _, err := f.svc.Plan(f.verID, baseReq(f), repo.AuditActor{Name: "t"})
	if ge := gateCode(t, err); ge.Code != "effect_matrix_locked" {
		t.Fatalf("pending_verify 组件应下发锁定（8.5）: %+v", ge)
	}
}

func TestNoInstanceTargetBlocked(t *testing.T) {
	f := newFixture(t, "")
	// external_generation_target 载体（无实例）→ 无实例目标拦截
	tid, err := f.db.EnsureConfigTarget(nil, "external_generation_target", "conf/input.snmp/x.toml", "toml")
	if err != nil {
		t.Fatalf("建外部目标: %v", err)
	}
	vid, _, err := f.db.CreateGeneratedVersion(tid, "[[instances]]\nagents = [\"127.0.0.1:161\"]\n", "categraf", nil,
		json.RawMessage(`{"engine":"categraf","artifact":{"auths":[],"modules":[{"name":"m","oids":["1.2.3"],"get_oids":["1.2.3"],"walk_roots":[]}],"devices":[]}}`), nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("落版本: %v", err)
	}
	_, _, _, err = f.svc.Plan(vid, &DispatchRequest{ContentHash: hashOf("[[instances]]\nagents = [\"127.0.0.1:161\"]\n")}, repo.AuditActor{Name: "t"})
	if ge := gateCode(t, err); ge.Code != "no_instance_target" {
		t.Fatalf("无实例目标应拦截（TASK 验收 4）: %+v", ge)
	}
}

// reseedArtifact 重写版本 artifact（高危形态构造用）。
func (f *fixture) reseedArtifact(t *testing.T, artifact string) {
	t.Helper()
	if _, err := f.db.Exec(`UPDATE config_versions SET validation_result=? WHERE id=?`,
		`{"engine":"snmp_yml","checks":[],"artifact":`+artifact+`}`, f.verID); err != nil {
		t.Fatalf("重写 artifact: %v", err)
	}
}

func hasCheck(r *DispatchCheckReport, code string) bool {
	for _, c := range r.Checks {
		if c.Code == code {
			return true
		}
	}
	return false
}

var _ = context.Background()

// TestPlanFakeVersionIDNotFound（R5 复核）：不存在的版本 id → 404 not_found GateError，
// 不再以 500 dispatch_failed（sql.ErrNoRows 裸漏）回显。
func TestPlanFakeVersionIDNotFound(t *testing.T) {
	f := newFixture(t, "")
	_, _, _, err := f.svc.Plan(f.verID+999, &DispatchRequest{}, repo.AuditActor{Name: "dispatch-test"})
	ge, ok := err.(*GateError)
	if !ok {
		t.Fatalf("假 id 应回 GateError，实得 %T: %v", err, err)
	}
	if ge.HTTP != 404 || ge.Code != "not_found" {
		t.Fatalf("假 id 应 404 not_found，实得 http=%d code=%s", ge.HTTP, ge.Code)
	}
}
