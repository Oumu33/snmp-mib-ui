// _sampling_timeout_test.go —— 抽验整轮总时限单测（，复审补遗 B.11 修复）：
//  1. 总时限内全过：常规抽验集在预算内 pass（回归——有界化不伤正常路径）；
//  2. 总时限触发：注入阻塞 sampler（等 ctx 结束才返回），超预算即回
//     sampling_timeout、用时≈预算（不许 25 分钟级），文案带已完成设备数；
//  3. 父上下文取消透传：PlanContext 的请求上下文中途取消，抽验立即收手
//     同回 sampling_timeout（不等 120s 预算）；
//  4. 覆盖面不变：双设备双 module 抽验集仍逐设备按各自采集面全量覆盖
//     （与 sampling_checkedset 同口径断言，锁有界化不缩覆盖面）。
//
// 全部临时库+fake 通道+注入 sampler，零真实网络/零真实设备。
package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// blockingSampler 阻塞型 sampler：等抽验上下文结束才返回（模拟慢设备/挂死响应，
// 但守上下文——snmpx 在途 PDU 由其 3s 单点超时兜底，语义同构）。
type blockingSampler struct{ calls int }

func (b *blockingSampler) VerifyDevice(ctx context.Context, dev deviceRef, scalars, columns []string, fullPreverify bool) []string {
	b.calls++
	<-ctx.Done()
	return nil
}

// Fixture checkedsetFixture 的 sampler 可注入版（种子同构，本文件自带不耦合）。
func Fixture(t *testing.T, artifact string, sampler Sampler) (*Service, int64) {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), ".db"))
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
		`INSERT INTO effect_matrix(component_id,config_kind,effect_action,effect_mode,effect_signal,verified,note,updated_at)
		   VALUES(9,'snmp.yml','restart','restart','进程起来 + 9116 /metrics 可读',1,'定版',` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at) VALUES(1,'t-host','127.0.0.1',22,'mibdeploy','reachable',` + ts + `,` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(7,9,1,'snmp-exporter@testbed','pull','mibui-snmp-exporter.service','running',` + ts + `,` + ts + `)`,
		`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		   VALUES(2,'t-v2c','snmp_v2c',x'00414243','fp●●●●(len=7)','active',` + ts + `,` + ts + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(2,'snmpd-only-01','192.0.2.1','v2c',2,1,7,'pull','access','server',161,'unknown','incomplete',` + ts + `,` + ts + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(3,'entity-switch-02','192.0.2.2','v2c',2,1,7,'pull','access','switch',161,'unknown','incomplete',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("夹具种子: %v\nSQL: %s", err, q)
		}
	}
	tid, err := db.EnsureConfigTarget(int64Ptr(7), "component_instance", "snmp.yml", "yaml")
	if err != nil {
		t.Fatalf("建目标: %v", err)
	}
	vid, _, err := db.CreateGeneratedVersion(tid, csContent, "snmp_yml", nil,
		json.RawMessage(`{"engine":"snmp_yml","checks":[],"artifact":`+artifact+`}`), nil,
		repo.AuditActor{Name: "-test"})
	if err != nil {
		t.Fatalf("落版本: %v", err)
	}
	ch := &fakeChannel{files: map[string]string{}, trialExit: 124}
	svc := NewService(Deps{
		DB: db, MK: nil, Pool: nil, Whitelist: nil, DeployRoot: "/opt/mibui-testbed",
		ChanOpen: func(hostID int64) (sshx.Channel, func(), error) { return ch, func() {}, nil },
		Sampler:  sampler,
	})
	return svc, vid
}

// Artifact 双设备双 module 产物（设备 2 仅 system_poll；设备 3 含 entity_health）。
func Artifact(t *testing.T) string {
	t.Helper()
	artifact, _ := json.Marshal(map[string]any{
		"credential_bearing": true,
		"auths":              []map[string]any{{"name": "cred_2", "credential_id": 2, "version": "v2c", "community_ref": "cred://2"}},
		"modules": []map[string]any{
			csModule("system_poll", 300, []string{csSysUpTime}, []string{csSysUpTime}, []string{}),
			csModule("entity_health", 300, []string{csEntPhySensorTyp, csEntPhySensorVal, csEntPhySensorOp}, []string{}, []string{"1.3.6.1.2.1.99.1.1"}),
		},
		"devices": []map[string]any{
			{"device_id": 2, "name": "snmpd-only-01", "offset_sec": 7, "poll_sec": 300,
				"modules": []string{"system_poll"}, "selection_mode": "checked"},
			{"device_id": 3, "name": "entity-switch-02", "offset_sec": 11, "poll_sec": 300,
				"modules": []string{"system_poll", "entity_health"}, "selection_mode": "checked"},
		},
	})
	return string(artifact)
}

func GateCode(t *testing.T, err error) *GateError {
	t.Helper()
	var ge *GateError
	if !errors.As(err, &ge) {
		t.Fatalf("应回 GateError: %v", err)
	}
	return ge
}

// TestSamplingTimeoutWithinBudgetPasses 面 1：时限内全过（快速 sampler+宽预算）。
func TestSamplingTimeoutWithinBudgetPasses(t *testing.T) {
	old := SamplingTotalTimeout
	SamplingTotalTimeout = 30 * time.Second
	t.Cleanup(func() { SamplingTotalTimeout = old })

	rs := newRecordSampler()
	svc, vid := Fixture(t, Artifact(t), rs)
	report := csPlan(t, svc, vid)
	if d := csSamplingDetail(t, report); !strings.Contains(d, "抽验通过") {
		t.Fatalf("宽预算下应抽验通过: %s", d)
	}
}

// TestSamplingTimeoutFires 面 2：阻塞 sampler+300ms 预算 → sampling_timeout、用时≈预算、
// 文案带已完成 0/2 台；不许分钟级等待。
func TestSamplingTimeoutFires(t *testing.T) {
	old := SamplingTotalTimeout
	SamplingTotalTimeout = 300 * time.Millisecond
	t.Cleanup(func() { SamplingTotalTimeout = old })

	bs := &blockingSampler{}
	svc, vid := Fixture(t, Artifact(t), bs)
	start := time.Now()
	_, _, _, err := svc.Plan(vid, &DispatchRequest{ContentHash: csHash(csContent), ExecMode: model.ExecModeDryRun},
		repo.AuditActor{Name: "-test"})
	elapsed := time.Since(start)
	ge := GateCode(t, err)
	if ge.Code != "sampling_timeout" || ge.HTTP != 422 {
		t.Fatalf("应回 sampling_timeout/422: %+v", ge)
	}
	if !strings.Contains(ge.Message, "已完成 0/2 台") || !strings.Contains(ge.Message, "已耗") {
		t.Fatalf("超时文案须带已耗时间与已完成设备数: %s", ge.Message)
	}
	if elapsed < 250*time.Millisecond || elapsed > 5*time.Second {
		t.Fatalf("用时应≈预算 300ms（实测 %s）——不许 25 分钟级挂死", elapsed)
	}
	if bs.calls != 1 {
		t.Fatalf("超时后应立即收手、不再抽下一台（实调 %d 次）", bs.calls)
	}
}

// TestSamplingTimeoutParentCancel 面 3：父上下文（请求）中途取消 → 立即收手，
// 不等 120s 默认预算。
func TestSamplingTimeoutParentCancel(t *testing.T) {
	bs := &blockingSampler{}
	svc, vid := Fixture(t, Artifact(t), bs)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(120 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, _, _, err := svc.PlanContext(ctx, vid, &DispatchRequest{ContentHash: csHash(csContent), ExecMode: model.ExecModeDryRun},
		repo.AuditActor{Name: "-test"})
	elapsed := time.Since(start)
	ge := GateCode(t, err)
	if ge.Code != "sampling_timeout" {
		t.Fatalf("父取消应回 sampling_timeout: %+v", ge)
	}
	if !strings.Contains(ge.Message, "被取消") {
		t.Fatalf("父取消文案应明示取消: %s", ge.Message)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("父取消应立即收手（实测 %s）", elapsed)
	}
}

// TestSamplingTimeoutCoverageUnchanged 面 4：覆盖面不变——双设备按各自采集面
// 全量覆盖（设备 2 不扩散、设备 3 列全抽），与有界化前的口径逐项一致。
func TestSamplingTimeoutCoverageUnchanged(t *testing.T) {
	rs := newRecordSampler()
	svc, vid := Fixture(t, Artifact(t), rs)
	csPlan(t, svc, vid)
	if got := rs.scalars[2]; !reflect.DeepEqual(got, []string{csSysUpTime + ".0"}) {
		t.Fatalf("设备 2 标量抽验集应=[sysUpTime.0]: %v", got)
	}
	if got := rs.cols[2]; len(got) != 0 {
		t.Fatalf("设备 2 不勾 entity_health，列不得进其抽验面: %v", got)
	}
	for _, c := range []string{csEntPhySensorTyp, csEntPhySensorVal, csEntPhySensorOp} {
		csContainsList(t, rs.cols[3], c)
	}
	if got := rs.scalars[3]; !reflect.DeepEqual(got, []string{csSysUpTime + ".0"}) {
		t.Fatalf("设备 3 标量抽验集应=[sysUpTime.0]: %v", got)
	}
}
