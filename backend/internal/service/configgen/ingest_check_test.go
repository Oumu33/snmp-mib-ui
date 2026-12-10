package configgen

// ingest_check_test.go ——  入库验证单测：VM 存根按 device_id/窗口回放样本面，
// 断言四态判定（fresh/stale/absent/unknown）与采集器归因字段。

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func ingestStubVM(t *testing.T) *httptest.Server {
	t.Helper()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		q := r.URL.Query().Get("query")
		// 真 VM 对括号不配平的查询回 400——存根同口径，防畸形查询蒙混过关（ 实锤）。
		if strings.Count(q, "{") != strings.Count(q, "}") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		row := func(mod, n string) string {
			return fmt.Sprintf(`{"metric":{"module":%q},"value":[1730000000,%q]}`, mod, n)
		}
		var rows []string
		switch {
		case strings.Contains(q, `device_id="1"`) && strings.Contains(q, "[900s]"):
			rows = []string{row("if_mib", "120")}
		case strings.Contains(q, `device_id="1"`) && strings.Contains(q, "[180s]"):
			rows = []string{row("if_mib", "12")}
		case strings.Contains(q, `device_id="3"`) && strings.Contains(q, "[900s]"):
			rows = []string{row("if_mib", "55")}
		case strings.Contains(q, `device_id="4"`) && strings.Contains(q, "[900s]"):
			rows = []string{row("if_mib,system_poll", "80")}
		case strings.Contains(q, `device_id="4"`) && strings.Contains(q, "[180s]"):
			rows = []string{row("if_mib,system_poll", "8")}
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[%s]}}`, strings.Join(rows, ","))
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func ingestSeedDevices(t *testing.T, svc *Service) {
	t.Helper()
	ts := strconv.FormatInt(ts0, 10)
	for _, q := range []string{
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(1,'ing-fresh','192.168.30.1','v2c',NULL,1,1,'pull','access','switch',161,'unknown','incomplete',` + ts + `,` + ts + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(2,'ing-absent','192.168.30.2','v2c',NULL,1,1,'pull','access','switch',161,'unknown','incomplete',` + ts + `,` + ts + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(3,'ing-stale','192.168.30.3','v2c',NULL,1,NULL,'pull','access','switch',161,'unknown','incomplete',` + ts + `,` + ts + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(4,'ing-joined','192.168.30.4','v2c',NULL,1,1,'pull','access','switch',161,'unknown','incomplete',` + ts + `,` + ts + `)`,
	} {
		if _, err := svc.DB.Exec(q); err != nil {
			t.Fatalf("种子设备: %v\nSQL: %s", err, q)
		}
	}
}

func TestCheckIngestionVerdicts(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, "", nil)
	ingestSeedDevices(t, svc)
	vm := ingestStubVM(t)
	svc.SetVMBaseURL(vm.URL)

	res, err := svc.CheckIngestion(context.Background(), []int64{1, 2, 3}, []string{"if_mib"})
	if err != nil {
		t.Fatalf("CheckIngestion: %v", err)
	}
	if !res.VMReachable {
		t.Fatalf("VM 应可达")
	}
	byID := map[int64]IngestDeviceResult{}
	for _, d := range res.Devices {
		byID[d.DeviceID] = d
	}
	if got := byID[1]; got.Verdict != "fresh" || got.WindowTotal != 120 || got.FreshTotal != 12 {
		t.Errorf("设备 1 应 fresh(120/12)，实得 %+v", got)
	}
	if got := byID[1]; got.CollectorDeployed == nil || !*got.CollectorDeployed {
		t.Errorf("设备 1 采集器应为已部署（inst 1 status=unknown），实得 %+v", got.CollectorDeployed)
	}
	if got := byID[2]; got.Verdict != "absent" || got.WindowTotal != 0 {
		t.Errorf("设备 2 应 absent，实得 %+v", got)
	}
	if got := byID[3]; got.Verdict != "stale" || got.WindowTotal != 55 || got.FreshTotal != 0 {
		t.Errorf("设备 3 应 stale(55/0)，实得 %+v", got)
	}

	// 合并标签回归（ 真机实锤）：同批 module 合并抓取时样本 module 标签
	// 是 "if_mib,system_poll" 合并串——按成员归属计数，两 module 各得全量、
	// 窗内总量只计一次、判定 fresh。
	res2, err := svc.CheckIngestion(context.Background(), []int64{4}, []string{"if_mib", "system_poll"})
	if err != nil {
		t.Fatalf("CheckIngestion(joined): %v", err)
	}
	got := res2.Devices[0]
	if got.Verdict != "fresh" || got.WindowTotal != 80 || got.FreshTotal != 8 {
		t.Errorf("设备 4 应 fresh(80/8)，实得 %+v", got)
	}
	per := map[string]int64{}
	for _, m := range got.Modules {
		per[m.Module] = m.Samples
	}
	if per["if_mib"] != 80 || per["system_poll"] != 80 {
		t.Errorf("合并标签应按成员各归 80，实得 %v", per)
	}
	if got := byID[3]; got.CollectorDeployed != nil {
		t.Errorf("设备 3 无采集归属，CollectorDeployed 应为 nil，实得 %v", *got.CollectorDeployed)
	}
}

func TestCheckIngestionVMUnreachable(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, "", nil)
	ingestSeedDevices(t, svc)
	svc.SetVMBaseURL("http://127.0.0.1:1") // 无监听：证据不可得

	res, err := svc.CheckIngestion(context.Background(), []int64{1}, nil)
	if err != nil {
		t.Fatalf("CheckIngestion: %v", err)
	}
	if res.VMReachable {
		t.Fatalf("VM 应不可达")
	}
	if res.Devices[0].Verdict != "unknown" {
		t.Errorf("不可达时结论应 unknown（如实挂起），实得 %s", res.Devices[0].Verdict)
	}
}
