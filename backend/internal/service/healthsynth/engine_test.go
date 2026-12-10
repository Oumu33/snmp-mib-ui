// engine_test.go —— 四源健康合成引擎单测（SPEC 7.1/7.2、DESIGN §5 判定口径逐条锚定）：
//
//	最差源判定（down > unknown > warn > ok，不适用源不参评）；VM 可达时按四源着色；
//	up 周期制（连续 ≥3 周期红、1–2 黄、无样本=缺失源未知）；设备新鲜度（样本龄 1/2 周期分档、
//	>2 周期数据断）；VM 不可达全场置灰（grey+「健康数据不可用」，探活证据保留）；
//	主机容器聚合色；探活原始观测落 component_status_observations；health_policies 阈值覆盖。
//
// 库为临时库（migrations 真跑）；VM 为 httptest 假服务（真 HTTP/JSON 路径）；探活为 fake 注入，零外网。
package healthsynth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func testDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "healthsynth.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

const ts = "1700000000000"

// seedWorld 最小合成世界：主机 1 台 + 组件若干（带注册表探活口径）+ 实例行 + 图节点（host/实例/设备）。
// 组件探活口径：okProbe=http_endpoint /metrics 9116；deadProbe=http_endpoint（探活必败）；
// procProbe=process（平台无通道）；vmProbe=http_endpoint /health 8428。
func seedWorld(t *testing.T, db *repo.DB, comps []string) {
	t.Helper()
	mustExec(t, db, `INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at)
	   VALUES(7,'testbed-host','192.0.2.120',22,'root','unknown',`+ts+`,`+ts+`)`)
	for i, key := range comps {
		probe := `{"type":"http_endpoint","endpoint":"/metrics"}`
		ports := `[{"port":9116,"protocol":"http","exposure":"internal"}]`
		switch key {
		case "victoria-metrics":
			probe = `{"type":"http_endpoint","endpoint":"/health"}`
			ports = `[{"port":8428,"protocol":"http","exposure":"internal"}]`
		case "proc-comp":
			probe = `{"type":"process"}`
			ports = `[{"port":514,"protocol":"tcp","exposure":"internal"}]`
		}
		mustExec(t, db, `INSERT INTO components(id,key,name,origin,category,tier,effect_mode,health_probe,ports,created_at)
		   VALUES(`+itoa(40+i)+",'"+key+"','"+key+"','seed','snmp','standard','restart','"+probe+"','"+ports+"',"+ts+`)`)
		mustExec(t, db, `INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(`+itoa(50+i)+","+itoa(40+i)+",7,'mibui-"+key+"','na','mibui-"+key+".service','running',"+ts+`,`+ts+`)`)
		mustExec(t, db, `INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(`+itoa(60+i)+",'component_instance','component_instance:"+itoa(50+i)+"','"+key+"','collect',7,"+ts+`,`+ts+`)`)
	}
	mustExec(t, db, `INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
	   VALUES(80,'host','host:7','testbed-host','collect',7,`+ts+`,`+ts+`)`)
	mustExec(t, db, `INSERT INTO devices(id,name,mgmt_ip,device_type,onboarding_status,status,collect_interval_sec,host_id,created_at,updated_at)
	   VALUES(2,'snmpd-target','192.0.2.120','server','incomplete','unknown',300,7,`+ts+`,`+ts+`)`)
	mustExec(t, db, `INSERT INTO graph_nodes(id,kind,ref_id,label,layer,created_at,updated_at)
	   VALUES(90,'device','device:2','snmpd-target','topology',`+ts+`,`+ts+`)`)
}

func mustExec(t *testing.T, db *repo.DB, q string) {
	t.Helper()
	if _, err := db.Exec(q); err != nil {
		t.Fatalf("exec %q: %v", q[:60], err)
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

// fakeProber 探活 fake：按 URL 前缀判通/断（:9116 通，其余断）。
type fakeProber struct{ okPrefix string }

func (f fakeProber) Probe(_ context.Context, rawURL string) ProbeResult {
	res := ProbeResult{At: time.UnixMilli(1700000000000)}
	if strings.Contains(rawURL, f.okPrefix) {
		res.OK, res.HTTPCode = true, 200
		return res
	}
	res.ErrKind, res.ErrMsg = "refused", "连接拒绝（端口无监听）"
	return res
}

// fakeVM httptest 假 VM：/health 200；query_range 按 query 里的 device_id 出 up 序列；query 出 timestamp 序列。
type fakeVM struct {
	upPoints    map[string][]VMPoint // device_id → up 序列（step=周期）
	lastTS      map[string]int64     // device_id → ifHCInOctets 最近样本秒
	healthOK    bool
	rangeCalled []string
}

func (f *fakeVM) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		if !f.healthOK {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("OK"))
	})
	mux.HandleFunc("/api/v1/query_range", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		f.rangeCalled = append(f.rangeCalled, q)
		if strings.Contains(q, "timestamp(") {
			// 设备新鲜度取证形态：timestamp(ifHCInOctets{...}) 逐点，Val=样本时刻
			dev := extractLabel(q, "device_id")
			if ts, ok := f.lastTS[dev]; ok {
				end, _ := strconv.ParseInt(r.URL.Query().Get("end"), 10, 64)
				writeVMSeries(w, []VMPoint{{TS: end, Val: float64(ts)}})
				return
			}
			writeVMSeries(w, nil)
			return
		}
		dev := extractLabel(q, "device_id")
		points := f.upPoints[dev]
		writeVMSeries(w, points)
	})
	mux.HandleFunc("/api/v1/query", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		dev := extractLabel(q, "device_id")
		if ts, ok := f.lastTS[dev]; ok && strings.Contains(q, "ifHCInOctets") {
			writeVMInstant(w, []VMPoint{{TS: ts, Val: float64(ts)}})
			return
		}
		writeVMInstant(w, nil)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func writeVMSeries(w http.ResponseWriter, points []VMPoint) {
	type series struct {
		Metric map[string]string `json:"metric"`
		Values [][]any           `json:"values"`
	}
	out := struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string   `json:"resultType"`
			Result     []series `json:"result"`
		} `json:"data"`
	}{Status: "success"}
	if points != nil {
		vals := make([][]any, 0, len(points))
		for _, p := range points {
			vals = append(vals, []any{float64(p.TS), strconv.FormatFloat(p.Val, 'g', -1, 64)})
		}
		out.Data.Result = []series{{Metric: map[string]string{"device_id": "2"}, Values: vals}}
	}
	_ = json.NewEncoder(w).Encode(out)
}

// writeVMInstant 即时查询响应（/api/v1/query 的 value 单点形态——与 query_range 的 values 形态区分）。
func writeVMInstant(w http.ResponseWriter, points []VMPoint) {
	type series struct {
		Metric map[string]string `json:"metric"`
		Value  []any             `json:"value"`
	}
	out := struct {
		Status string `json:"status"`
		Data   struct {
			ResultType string   `json:"resultType"`
			Result     []series `json:"result"`
		} `json:"data"`
	}{Status: "success"}
	if len(points) > 0 {
		p := points[0]
		out.Data.Result = []series{{Metric: map[string]string{"device_id": "2"},
			Value: []any{float64(p.TS), strconv.FormatFloat(p.Val, 'g', -1, 64)}}}
	}
	_ = json.NewEncoder(w).Encode(out)
}

// seedVMAgentCarrier 独立 vmagent 载体（组件 70/实例 99，不扰动既有 id 顺序）——抓取面知识源。
func seedVMAgentCarrier(t *testing.T, db *repo.DB) {
	t.Helper()
	mustExec(t, db, `INSERT INTO components(id,key,name,origin,category,tier,effect_mode,health_probe,ports,created_at)
	   VALUES(70,'vmagent','vmagent','seed','snmp','standard','restart','{"type":"metrics_up","endpoint":"/metrics"}','[{"port":8429,"protocol":"http","exposure":"internal"}]',`+ts+`)`)
	mustExec(t, db, `INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
	   VALUES(99,70,7,'mibui-vmagent','pull','mibui-vmagent.service','running',`+ts+`,`+ts+`)`)
}

func extractLabel(q, label string) string {
	// 仅测试用：up{device_id="2"} / max_over_time(timestamp(ifHCInOctets{device_id="2"}[1800s]))
	marker := label + `="`
	i := strings.Index(q, marker)
	if i < 0 {
		return ""
	}
	rest := q[i+len(marker):]
	j := strings.Index(rest, `"`)
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// statesOf 报告按 ref_id 取状态。
func statesOf(t *testing.T, r *RunReport) map[string]NodeResult {
	t.Helper()
	m := map[string]NodeResult{}
	for _, n := range r.Nodes {
		m[n.RefID] = n
	}
	return m
}

const (
	refVM   = "component_instance:50" // 组件序按 seedWorld comps 传入顺序
	refDead = "component_instance:51"
	refProc = "component_instance:52"
	refDev  = "device:2"
)

// TestAllSourcesOKComponentGreen 全源正常 → 绿（SPEC 7.1：取适用源最差；源三不适用不拦绿）。
func TestAllSourcesOKComponentGreen(t *testing.T) {
	db := testDB(t)
	seedWorld(t, db, []string{"victoria-metrics", "vm-comp", "dead-comp"})
	fvm := &fakeVM{healthOK: true}
	srv := fvm.server(t)
	eng := &Engine{DB: db, Prober: fakeProber{okPrefix: ":9116"}, DownCycles: 3, WarnCycles: 2}
	// VM 实例探活口径 /health:8428 → 路由映射到假 VM
	eng.Route = RouteMap{"192.0.2.120:8428": strings.TrimPrefix(srv.URL, "http://")}
	rep, err := eng.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !rep.VMReachable {
		t.Fatalf("VM 应可达: note=%s", rep.VMNote)
	}
	st := statesOf(t, rep)
	if st["component_instance:51"].State != model.HealthOK {
		t.Fatalf("running+探活通+源三不适用 应 ok: %+v", st["component_instance:51"])
	}
	// 观测原始行：源二 platform_probe 落 component_status_observations
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM component_status_observations WHERE source='platform_probe'`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("platform_probe 观测应落库: n=%d err=%v", n, err)
	}
}

// TestProbeDownWorstSourceDown 探活断（适用源有数据：负结论）→ 最差源=probe_ext → 红。
func TestProbeDownWorstSourceDown(t *testing.T) {
	db := testDB(t)
	seedWorld(t, db, []string{"victoria-metrics", "dead-comp"})
	fvm := &fakeVM{healthOK: true}
	srv := fvm.server(t)
	eng := &Engine{DB: db, Prober: fakeProber{okPrefix: "/health"}, DownCycles: 3, WarnCycles: 2,
		Route: RouteMap{"192.0.2.120:8428": strings.TrimPrefix(srv.URL, "http://")}}
	rep, err := eng.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	st := statesOf(t, rep)
	if st["component_instance:51"].State != model.HealthDown {
		t.Fatalf("探活不通应判 down: %+v", st["component_instance:51"])
	}
	// dead-comp :9116 探活断 → down；VM 自身 :8428 通 → ok
	if st["component_instance:50"].State != model.HealthOK {
		t.Fatalf("VM 节点应 ok: %+v", st["component_instance:50"])
	}
}

// TestProcessProbeUnknownGrey process 类探活平台无通道 → 源二缺失未知 → 节点灰（禁默认绿）。
func TestProcessProbeUnknownGrey(t *testing.T) {
	db := testDB(t)
	seedWorld(t, db, []string{"victoria-metrics", "proc-comp"})
	fvm := &fakeVM{healthOK: true}
	srv := fvm.server(t)
	eng := &Engine{DB: db, Prober: fakeProber{okPrefix: ":8428"}, DownCycles: 3, WarnCycles: 2,
		Route: RouteMap{"192.0.2.120:8428": strings.TrimPrefix(srv.URL, "http://")}}
	rep, err := eng.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	st := statesOf(t, rep)
	if st["component_instance:51"].State != model.HealthUnknown {
		t.Fatalf("process 探活缺失应 unknown: %+v", st["component_instance:51"])
	}
}

// TestDeviceUpCycles 设备源三周期制：连续 ≥3 周期 up=0 红、1–2 黄、up=1 绿；
// 无样本=缺失源未知（禁判红禁涂绿）。抓取面知识=active vmagent 配置（config 原文 device job 解析）。
func TestDeviceUpCycles(t *testing.T) {
	db := testDB(t)
	seedWorld(t, db, []string{"victoria-metrics"})
	seedVMAgentCarrier(t, db)
	mustExec(t, db, `INSERT INTO config_targets(id,instance_id,carrier,file_path,format,active_version_id,drift_status,created_at,updated_at)
	   VALUES(11,99,'component_instance','/etc/vmagent/prometheus.yml','prometheus',12,'in_sync',`+ts+`,`+ts+`)`)
	mustExec(t, db, `INSERT INTO config_versions(id,target_id,version_no,origin,content,content_hash,status,created_at)
	   VALUES(12,11,1,'generated','  - job_name: snmp-dev-2-300s
      labels: device_id="2"','abc','active',`+ts+`)`)

	now := time.Unix(1700003600, 0)
	fresh := now.Unix() - 100 // 新鲜度样本龄 100s（≤1 周期）——让 up 源单独决定档位
	cases := []struct {
		name   string
		points []VMPoint
		want   string
	}{
		{"up=1 在尾", []VMPoint{{TS: now.Unix() - 900, Val: 1}, {TS: now.Unix() - 600, Val: 1}, {TS: now.Unix() - 300, Val: 1}, {TS: now.Unix(), Val: 1}}, model.HealthOK},
		{"连续 2 周期 0", []VMPoint{{TS: now.Unix() - 1200, Val: 1}, {TS: now.Unix() - 900, Val: 1}, {TS: now.Unix() - 600, Val: 0}, {TS: now.Unix() - 300, Val: 0}}, model.HealthWarn},
		{"连续 3 周期 0", []VMPoint{{TS: now.Unix() - 1200, Val: 1}, {TS: now.Unix() - 900, Val: 0}, {TS: now.Unix() - 600, Val: 0}, {TS: now.Unix() - 300, Val: 0}}, model.HealthDown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fvm := &fakeVM{healthOK: true, upPoints: map[string][]VMPoint{"2": tc.points}, lastTS: map[string]int64{"2": fresh}}
			srv := fvm.server(t)
			eng := &Engine{DB: db, Prober: fakeProber{okPrefix: ":8428"}, DownCycles: 3, WarnCycles: 2,
				Now:   func() time.Time { return now },
				Route: RouteMap{"192.0.2.120:8428": strings.TrimPrefix(srv.URL, "http://")}}
			rep, err := eng.Run(context.Background())
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			st := statesOf(t, rep)
			if got := st[refDev].State; got != tc.want {
				t.Fatalf("设备节点应 %s: %+v", tc.want, st[refDev])
			}
		})
	}
}

// TestDeviceFreshnessStale 设备新鲜度：样本龄 1 周期内 ok / 2 周期内 warn / >2 周期数据断 down。
func TestDeviceFreshnessStale(t *testing.T) {
	db := testDB(t)
	seedWorld(t, db, []string{"victoria-metrics"})
	now := time.Unix(1700003600, 0)
	cases := []struct {
		name   string
		lastTS int64
		want   string
	}{
		{"样本龄 100s（≤1 周期）", now.Unix() - 100, model.HealthOK},
		{"样本龄 500s（1–2 周期）", now.Unix() - 500, model.HealthWarn},
		{"样本龄 1200s（>2 周期）", now.Unix() - 1200, model.HealthDown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fvm := &fakeVM{healthOK: true, lastTS: map[string]int64{"2": tc.lastTS}}
			srv := fvm.server(t)
			eng := &Engine{DB: db, Prober: fakeProber{okPrefix: ":8428"}, DownCycles: 3, WarnCycles: 2,
				Now:   func() time.Time { return now },
				Route: RouteMap{"192.0.2.120:8428": strings.TrimPrefix(srv.URL, "http://")}}
			rep, err := eng.Run(context.Background())
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			st := statesOf(t, rep)
			if st[refDev].State != tc.want {
				t.Fatalf("设备节点应 %s: %+v", tc.want, st[refDev])
			}
			if st[refDev].WorstSrc != SrcFreshness {
				t.Fatalf("最差源应为 freshness: %+v", st[refDev])
			}
		})
	}
}

// TestDeviceNoExpectationUnknown 无采集预期（无周期登记、无抓取面）且无样本 → 源四不适用 → 节点未知灰（缺失源，非数据断）。
func TestDeviceNoExpectationUnknown(t *testing.T) {
	db := testDB(t)
	seedWorld(t, db, []string{"victoria-metrics"})
	mustExec(t, db, `UPDATE devices SET collect_interval_sec=NULL WHERE id=2`)
	fvm := &fakeVM{healthOK: true}
	srv := fvm.server(t)
	eng := &Engine{DB: db, Prober: fakeProber{okPrefix: ":8428"}, DownCycles: 3, WarnCycles: 2,
		Route: RouteMap{"192.0.2.120:8428": strings.TrimPrefix(srv.URL, "http://")}}
	rep, err := eng.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	st := statesOf(t, rep)
	if st[refDev].State != model.HealthUnknown {
		t.Fatalf("无预期无样本应 unknown（缺失源灰）: %+v", st[refDev])
	}
}

// TestVMUnreachableGreysAll VM 不可达 → 全场置灰（grey），探活证据保留，basis 标「健康数据不可用」。
func TestVMUnreachableGreysAll(t *testing.T) {
	db := testDB(t)
	seedWorld(t, db, []string{"victoria-metrics", "vm-comp", "dead-comp"})
	eng := &Engine{DB: db, Prober: fakeProber{okPrefix: ":8428"}, DownCycles: 3, WarnCycles: 2,
		// VM 端点指向不存在的本地口：真实连接拒绝（单元内不依赖外网）；探活 fake 令 :8428 通、
		// :9116（dead-comp）断——置灰下证据保留断言用。
		Route: RouteMap{"192.0.2.120:8428": "127.0.0.1:1"}}
	rep, err := eng.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.VMReachable || !rep.GreyAll {
		t.Fatalf("VM 应不可达且全场置灰: %+v", rep)
	}
	for _, n := range rep.Nodes {
		if n.State != model.HealthGrey {
			t.Fatalf("节点 %s 应 grey: %+v", n.RefID, n)
		}
		if n.WorstSrc != "" {
			t.Fatalf("置灰态不应携带最差源: %+v", n)
		}
	}
	// 落库记录：state=grey、basis 含「健康数据不可用」、探活源结论保留（dead-comp probe_ext=down）
	obs, err := db.LatestHealth("graph_node", "component_instance:52")
	if err != nil || obs == nil {
		t.Fatalf("应读到合成记录: %v", err)
	}
	if obs.State != model.HealthGrey {
		t.Fatalf("落库态应 grey: %+v", obs)
	}
	if !strings.Contains(obs.Basis, "健康状态无法判定") {
		t.Fatalf("basis 应标「健康状态无法判定」: %s", obs.Basis)
	}
	var sources struct {
		ProbeExt struct {
			State string `json:"state"`
		} `json:"probe_ext"`
		DataPlane struct {
			Note string `json:"note"`
		} `json:"data_plane"`
	}
	if err := json.Unmarshal([]byte(obs.Sources), &sources); err != nil {
		t.Fatalf("sources 解码: %v", err)
	}
	if sources.ProbeExt.State != model.HealthDown {
		t.Fatalf("置灰下探活证据应保留 down: %s", sources.ProbeExt.State)
	}
	if !strings.Contains(sources.DataPlane.Note, "不可判定") {
		t.Fatalf("数据面源应注记不可判定: %s", sources.DataPlane.Note)
	}
}

// TestHostAggregationWorstChild 主机容器聚合色=子实例最差态。
func TestHostAggregationWorstChild(t *testing.T) {
	db := testDB(t)
	seedWorld(t, db, []string{"victoria-metrics", "dead-comp"})
	fvm := &fakeVM{healthOK: true}
	srv := fvm.server(t)
	eng := &Engine{DB: db, Prober: fakeProber{okPrefix: ":8428"}, DownCycles: 3, WarnCycles: 2,
		Route: RouteMap{"192.0.2.120:8428": strings.TrimPrefix(srv.URL, "http://")}}
	rep, err := eng.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	st := statesOf(t, rep)
	if st["host:7"].State != model.HealthDown {
		t.Fatalf("主机聚合应=子实例最差(down): %+v", st["host:7"])
	}
}

// TestComponentUpJobFromArtifact 组件抓取面（artifact.component_jobs）：job 在库则源三适用；
// up=1 → 绿；无样本 → 缺失源未知灰。
func TestComponentUpJobFromArtifact(t *testing.T) {
	db := testDB(t)
	seedWorld(t, db, []string{"victoria-metrics", "ok-comp", "telegraf"})
	seedVMAgentCarrier(t, db)
	mustExec(t, db, `INSERT INTO config_targets(id,instance_id,carrier,file_path,format,active_version_id,drift_status,created_at,updated_at)
	   VALUES(11,99,'component_instance','/etc/vmagent/prometheus.yml','prometheus',12,'in_sync',`+ts+`,`+ts+`)`)
	art := `{"artifact":{"component_jobs":["telegraf:9273"]}}`
	mustExec(t, db, `INSERT INTO config_versions(id,target_id,version_no,origin,content,content_hash,validation_result,status,created_at)
	   VALUES(12,11,1,'generated','jobs','','`+art+`','active',`+ts+`)`)

	t.Run("up=1 绿", func(t *testing.T) {
		now := time.Unix(1700003600, 0)
		fvm := &fakeVM{healthOK: true, upPoints: map[string][]VMPoint{"": {
			{TS: now.Unix() - 300, Val: 1}, {TS: now.Unix(), Val: 1},
		}}}
		srv := fvm.server(t)
		eng := &Engine{DB: db, Prober: fakeProber{okPrefix: ":9116"}, DownCycles: 3, WarnCycles: 2,
			Now:   func() time.Time { return now },
			Route: RouteMap{"192.0.2.120:8428": strings.TrimPrefix(srv.URL, "http://")}}
		rep, err := eng.Run(context.Background())
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		st := statesOf(t, rep)
		// telegraf 实例=组件 42 → ref component_instance:52；探活 :9116 通 + 源三 up=1 → ok
		if st["component_instance:52"].State != model.HealthOK {
			t.Fatalf("telegraf 源三 up=1 应 ok: %+v", st["component_instance:52"])
		}
	})
	t.Run("job 在库但无样本 缺失源灰", func(t *testing.T) {
		fvm := &fakeVM{healthOK: true}
		srv := fvm.server(t)
		eng := &Engine{DB: db, Prober: fakeProber{okPrefix: ":9116"}, DownCycles: 3, WarnCycles: 2,
			Route: RouteMap{"192.0.2.120:8428": strings.TrimPrefix(srv.URL, "http://")}}
		rep, err := eng.Run(context.Background())
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		st := statesOf(t, rep)
		if st["component_instance:52"].State != model.HealthUnknown {
			t.Fatalf("telegraf 抓取面无样本应 unknown（未知压过 ok）: %+v", st["component_instance:52"])
		}
	})
}

// TestHealthPolicyOverrides health_policies.global 行覆盖缺省阈值（3/2）。
func TestHealthPolicyOverrides(t *testing.T) {
	db := testDB(t)
	dc, wc, fs, vg, err := db.HealthPolicyGlobal()
	if err != nil || dc != 3 || wc != 2 || fs != 0 || !vg {
		t.Fatalf("缺省阈值应 3/2/0/true: %d %d %d %v %v", dc, wc, fs, vg, err)
	}
	mustExec(t, db, `INSERT INTO health_policies(scope,down_cycles,warn_cycles,freshness_sec,vm_unreachable_grey,updated_at)
	   VALUES('global',5,3,600,1,`+ts+`)`)
	dc, wc, fs, vg, err = db.HealthPolicyGlobal()
	if err != nil || dc != 5 || wc != 3 || fs != 600 || !vg {
		t.Fatalf("global 行应覆盖: %d %d %d %v %v", dc, wc, fs, vg, err)
	}
}

// TestRouteMapRewrite 路由映射：host:port 精确命中优先，host 级改写保端口，未命中直连。
func TestRouteMapRewrite(t *testing.T) {
	m := RouteMap{"192.0.2.120:8428": "127.0.0.1:18428", "192.0.2.120": "127.0.0.1"}
	if got := m.Rewrite("192.0.2.120:8428"); got != "127.0.0.1:18428" {
		t.Fatalf("精确映射: %s", got)
	}
	if got := m.Rewrite("192.0.2.120:9093"); got != "127.0.0.1:9093" {
		t.Fatalf("host 级映射保端口: %s", got)
	}
	if got := m.Rewrite("10.0.0.9:8428"); got != "10.0.0.9:8428" {
		t.Fatalf("未命中直连: %s", got)
	}
	if got := m.RewriteURL("http://192.0.2.120:8428/health"); got != "http://127.0.0.1:18428/health" {
		t.Fatalf("URL 改写: %s", got)
	}
}

// TestNoNodesReportEmpty 空图一轮运行：零写入零报错。
func TestNoNodesReportEmpty(t *testing.T) {
	db := testDB(t)
	eng := &Engine{DB: db}
	rep, err := eng.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(rep.Nodes) != 0 {
		t.Fatalf("空图应零节点: %+v", rep.Nodes)
	}
}

// TestLatestHealthRoundtrip repo 往返：写入→LatestHealth/LatestHealthAll 读最近一轮。
func TestLatestHealthRoundtrip(t *testing.T) {
	db := testDB(t)
	t1 := time.Unix(1700000000, 0).UnixMilli()
	t2 := t1 + 60000
	if err := db.WriteHealthObservations([]repo.HealthObsWrite{
		{NodeKind: "graph_node", NodeID: "component_instance:1", State: "down", Sources: `{"a":1}`, ComputedAt: t1},
		{NodeKind: "graph_node", NodeID: "component_instance:1", State: "ok", Sources: `{"a":2}`, ComputedAt: t2},
		{NodeKind: "graph_node", NodeID: "component_instance:2", State: "unknown", Sources: `{}`, ComputedAt: t2},
	}); err != nil {
		t.Fatalf("写入: %v", err)
	}
	o, err := db.LatestHealth("graph_node", "component_instance:1")
	if err != nil || o == nil || o.State != "ok" || o.ComputedAt != t2 {
		t.Fatalf("LatestHealth 应取最近: %+v %v", o, err)
	}
	all, err := db.LatestHealthAll()
	if err != nil || len(all) != 2 {
		t.Fatalf("LatestHealthAll 应 2 节点: %+v %v", all, err)
	}
	var obsN int
	if err := db.QueryRow(`SELECT COUNT(*) FROM health_observations`).Scan(&obsN); err != nil || obsN != 3 {
		t.Fatalf("历史追加不覆盖: n=%d err=%v", obsN, err)
	}
}

// TestProbeObservationSeq 探活原始观测 seq 按流单调递增。
func TestProbeObservationSeq(t *testing.T) {
	db := testDB(t)
	inst := int64(50)
	for i := 0; i < 3; i++ {
		if err := db.AppendPlatformProbeObservation(7, &inst, "ok", "", 1700000000000+int64(i)*1000); err != nil {
			t.Fatalf("落观测: %v", err)
		}
	}
	rows, err := db.Query(`SELECT seq, health_state FROM component_status_observations WHERE host_id=7 AND instance_id=50 ORDER BY seq`)
	if err != nil {
		t.Fatalf("查询: %v", err)
	}
	defer rows.Close()
	want := 1
	for rows.Next() {
		var seq int
		var st string
		if err := rows.Scan(&seq, &st); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if seq != want || st != "ok" {
			t.Fatalf("seq 应单调: got %d want %d", seq, want)
		}
		want++
	}
}
