// sampling_checkedset_test.go —— 下发闸抽验面按勾选集单测（G-B2-1/P4 闸面修正，2026-11-06）：
//  1. 同单两设备、各自勾选集不同：A 台勾选仅 system_poll，B 台勾选 system_poll+entity_health
//     ——抽验按各自产物采集面收放：A 台不抽 entity_health 列（他台改动集不扩散进本台），
//     B 台 entPhySensor 列全抽（首发改动集=全量，一项不漏）；
//  2. asset 档在场模块（snmp.yml 产物 devices[].asset_modules）纳入抽验面
//     （8.3 每 module×设备组合至少 1 台）；旧产物（无标注）按轮询集口径——不回溯改写历史语义；
//  3. 抽验报告勾选集口径显形（勾选收窄/默认集台数注记）；
//  4. 禁降级放行回归锁：勾选集内抽验失败仍整单拦截（sampling_failed）。
//
// 全部临时库+fake 通道+recording sampler，零真实网络/零真实设备。
package dispatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// ---- 本文件自带夹具（不与 dispatch_test.go 夹具符号耦合——并行修复线在途文件零依赖） ----

// csContent 可解析 snmp.yml 形态（与在库夹具同构：cred:// 引用记法+system_poll get/metrics）。
const csContent = `auths:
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

func csHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// recordSampler 抽验记录器：按设备留取实测标量/列集（抽验面断言依据），可注入失败明细。
type recordSampler struct {
	scalars map[int64][]string
	cols    map[int64][]string
	fail    map[int64][]string
}

func newRecordSampler() *recordSampler {
	return &recordSampler{scalars: map[int64][]string{}, cols: map[int64][]string{}, fail: map[int64][]string{}}
}

func (r *recordSampler) VerifyDevice(ctx context.Context, dev deviceRef, scalars, columns []string, fullPreverify bool) []string {
	r.scalars[dev.ID] = append([]string{}, scalars...)
	r.cols[dev.ID] = append([]string{}, columns...)
	return r.fail[dev.ID]
}

// checkedsetFixture 临时库夹具：component 9/effect_matrix/host 1/instance 7/credential 2/
// 设备 2（snmpd-only 形态）+设备 3（entity 形态）+目标/版本（artifact JSON 直插）。
func checkedsetFixture(t *testing.T, artifact string) (*repo.DB, *Service, *recordSampler, int64) {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "sampling-checkedset.db"))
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
		repo.AuditActor{Name: "sampling-test"})
	if err != nil {
		t.Fatalf("落版本: %v", err)
	}
	ch := &fakeChannel{files: map[string]string{}, trialExit: 124}
	rs := newRecordSampler()
	svc := NewService(Deps{
		DB: db, MK: nil, Pool: nil, Whitelist: nil, DeployRoot: "/opt/mibui-testbed",
		ChanOpen: func(hostID int64) (sshx.Channel, func(), error) { return ch, func() {}, nil },
		Sampler:  rs,
	})
	return db, svc, rs, vid
}

func csModule(name string, interval int, oids, getOids, walks []string) map[string]any {
	return map[string]any{"name": name, "interval_sec": interval,
		"oids": oids, "get_oids": getOids, "walk_roots": walks}
}

const (
	csSysUpTime       = "1.3.6.1.2.1.1.3"
	csEntPhySensorTyp = "1.3.6.1.2.1.99.1.1.1.1.1"
	csEntPhySensorVal = "1.3.6.1.2.1.99.1.1.1.1.4"
	csEntPhySensorOp  = "1.3.6.1.2.1.99.1.1.1.1.5"
	csSysName         = "1.3.6.1.2.1.1.5"
)

func csPlan(t *testing.T, svc *Service, vid int64) *DispatchCheckReport {
	t.Helper()
	_, _, report, err := svc.Plan(vid, &DispatchRequest{ContentHash: csHash(csContent), ExecMode: model.ExecModeDryRun},
		repo.AuditActor{Name: "sampling-test"})
	if err != nil {
		t.Fatalf("Plan 应过（recording sampler 不注入失败）: %v", err)
	}
	return report
}

func csSamplingDetail(t *testing.T, report *DispatchCheckReport) string {
	t.Helper()
	for _, cr := range report.Checks {
		if cr.Code == "sampling" {
			return cr.Detail
		}
	}
	t.Fatalf("报告应含 sampling 检查行: %+v", report.Checks)
	return ""
}

func csContainsList(t *testing.T, list []string, want string) {
	t.Helper()
	for _, v := range list {
		if v == want {
			return
		}
	}
	t.Fatalf("抽验集缺 %s（实得 %v）", want, list)
}

// TestSamplingBoundedToCheckedModuleSet 同单两设备各自勾选集：抽验按各自产物采集面收放，
// 他台 module 改动集不扩散进本台；报告勾选收窄口径显形。
func TestSamplingBoundedToCheckedModuleSet(t *testing.T) {
	artifact, _ := json.Marshal(map[string]any{
		"credential_bearing": true,
		"auths":              []map[string]any{{"name": "cred_2", "credential_id": 2, "version": "v2c", "community_ref": "cred://2"}},
		"modules": []map[string]any{
			csModule("system_poll", 300, []string{csSysUpTime}, []string{csSysUpTime}, []string{}),
			//  改钉：fixture walk 根随登记表修正 1.3.6.1.2.1.99.1.1.1（旧 entPhySensorEntry 弧）
			// → 1.3.6.1.2.1.99.1.1（表节点，ENTITY-SENSOR-MIB.txt L57/60/262-269）；列 OID 深一弧属
			// 字段级面（另有审计账），此处不动。
			csModule("entity_health", 300, []string{csEntPhySensorTyp, csEntPhySensorVal, csEntPhySensorOp}, []string{}, []string{"1.3.6.1.2.1.99.1.1"}),
		},
		"devices": []map[string]any{
			{"device_id": 2, "name": "snmpd-only-01", "offset_sec": 7, "poll_sec": 300,
				"modules": []string{"system_poll"}, "selection_mode": "checked"},
			{"device_id": 3, "name": "entity-switch-02", "offset_sec": 11, "poll_sec": 300,
				"modules": []string{"system_poll", "entity_health"}, "selection_mode": "checked"},
		},
	})
	_, svc, rs, vid := checkedsetFixture(t, string(artifact))
	report := csPlan(t, svc, vid)
	// A 台（设备 2，勾选仅 system_poll）：只抽本台采集面——entPhySensor 列（他台勾选扩散）不得出现
	if got := rs.scalars[2]; !reflect.DeepEqual(got, []string{csSysUpTime + ".0"}) {
		t.Fatalf("设备 2 标量抽验集应=[sysUpTime.0]: %v", got)
	}
	if got := rs.cols[2]; len(got) != 0 {
		t.Fatalf("设备 2 不勾 entity_health，entPhySensor 列不得进其抽验面（他台改动集禁扩散）: %v", got)
	}
	// B 台（设备 3，勾选含 entity_health）：entPhySensor 列全抽（首发改动集一项不漏）
	for _, c := range []string{csEntPhySensorTyp, csEntPhySensorVal, csEntPhySensorOp} {
		csContainsList(t, rs.cols[3], c)
	}
	if got := rs.scalars[3]; !reflect.DeepEqual(got, []string{csSysUpTime + ".0"}) {
		t.Fatalf("设备 3 标量抽验集应=[sysUpTime.0]: %v", got)
	}
	if d := csSamplingDetail(t, report); !strings.Contains(d, "勾选收窄 2 台") {
		t.Fatalf("报告应显形勾选收窄口径: %s", d)
	}
}

// TestSamplingCoversCheckedAssetModules asset 档在场模块（asset_modules）纳入抽验面；
// 旧产物（无标注）按轮询集口径不抽 asset——不回溯改写历史产物语义。
func TestSamplingCoversCheckedAssetModules(t *testing.T) {
	base := func(withMeta bool) string {
		dev := map[string]any{
			"device_id": 2, "name": "snmpd-only-01", "offset_sec": 7, "poll_sec": 300,
			"modules": []string{"system_poll"},
		}
		if withMeta {
			dev["asset_modules"] = []string{"system_assets"}
			dev["selection_mode"] = "checked"
		} // else：旧产物两字段俱无（asset_modules/selection_mode 未标注形态）
		artifact, _ := json.Marshal(map[string]any{
			"credential_bearing": true,
			"auths":              []map[string]any{{"name": "cred_2", "credential_id": 2, "version": "v2c", "community_ref": "cred://2"}},
			"modules": []map[string]any{
				csModule("system_poll", 300, []string{csSysUpTime}, []string{csSysUpTime}, []string{}),
				csModule("system_assets", 0, []string{csSysName}, []string{csSysName}, []string{}),
			},
			"devices": []map[string]any{dev},
		})
		return string(artifact)
	}
	t.Run("asset_modules 标注→asset 模块纳入抽验面", func(t *testing.T) {
		_, svc, rs, vid := checkedsetFixture(t, base(true))
		csPlan(t, svc, vid)
		csContainsList(t, rs.scalars[2], csSysName+".0")
		csContainsList(t, rs.scalars[2], csSysUpTime+".0")
	})
	t.Run("旧产物无标注→按轮询集口径（不抽 asset）", func(t *testing.T) {
		_, svc, rs, vid := checkedsetFixture(t, base(false)) // 旧形态：asset_modules/selection_mode 两字段俱无
		report := csPlan(t, svc, vid)
		if !reflect.DeepEqual(rs.scalars[2], []string{csSysUpTime + ".0"}) {
			t.Fatalf("旧产物抽验面应保持轮询集口径: %v", rs.scalars[2])
		}
		if d := csSamplingDetail(t, report); !strings.Contains(d, "旧产物未标注 1 台") {
			t.Fatalf("旧产物口径应如实注记: %s", d)
		}
	})
}

// TestSamplingDefaultModeReportWording 默认集口径注记（selection_mode=default）。
func TestSamplingDefaultModeReportWording(t *testing.T) {
	artifact, _ := json.Marshal(map[string]any{
		"credential_bearing": true,
		"auths":              []map[string]any{{"name": "cred_2", "credential_id": 2, "version": "v2c", "community_ref": "cred://2"}},
		"modules": []map[string]any{
			csModule("system_poll", 300, []string{csSysUpTime}, []string{csSysUpTime}, []string{}),
		},
		"devices": []map[string]any{
			{"device_id": 2, "name": "snmpd-only-01", "offset_sec": 7, "poll_sec": 300,
				"modules": []string{"system_poll"}, "selection_mode": "default"},
		},
	})
	_, svc, _, vid := checkedsetFixture(t, string(artifact))
	report := csPlan(t, svc, vid)
	if d := csSamplingDetail(t, report); !strings.Contains(d, "默认集 1 台") {
		t.Fatalf("报告应显形默认集口径: %s", d)
	}
}

// TestSamplingFailureStillBlocks 禁降级放行回归锁：勾选集内抽验失败仍整单拦截。
func TestSamplingFailureStillBlocks(t *testing.T) {
	artifact, _ := json.Marshal(map[string]any{
		"credential_bearing": true,
		"auths":              []map[string]any{{"name": "cred_2", "credential_id": 2, "version": "v2c", "community_ref": "cred://2"}},
		"modules": []map[string]any{
			csModule("system_poll", 300, []string{csSysUpTime}, []string{csSysUpTime}, []string{}),
		},
		"devices": []map[string]any{
			{"device_id": 2, "name": "snmpd-only-01", "offset_sec": 7, "poll_sec": 300,
				"modules": []string{"system_poll"}, "selection_mode": "checked"},
		},
	})
	_, svc, rs, vid := checkedsetFixture(t, string(artifact))
	rs.fail[2] = []string{"设备 2 标量抽验失败: 注入失败（禁降级放行回归锁）"}
	_, _, _, err := svc.Plan(vid, &DispatchRequest{ContentHash: csHash(csContent), ExecMode: model.ExecModeDryRun},
		repo.AuditActor{Name: "sampling-test"})
	if err == nil {
		t.Fatalf("勾选集内抽验失败必须整单拦截（禁降级放行口径不变）")
	}
	ge, ok := err.(*GateError)
	if !ok || ge.Code != "sampling_failed" {
		t.Fatalf("应 sampling_failed 拦截: %v", err)
	}
}
