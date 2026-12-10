package devprobe

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func testDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "devprobe.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

const tsSeed = "1700000000000"

func seedDevice(t *testing.T, db *repo.DB, id int64, ip string, credID *int64, interval *int) {
	t.Helper()
	var cred, iv any
	if credID != nil {
		cred = *credID
	}
	if interval != nil {
		iv = *interval
	}
	if _, err := db.Exec(`INSERT INTO devices(id,name,mgmt_ip,port,credential_id,collect_interval_sec,created_at,updated_at)
		VALUES(?,?,?,161,?,?,`+tsSeed+`,`+tsSeed+`)`, id, "dev", ip, cred, iv); err != nil {
		t.Fatalf("seed device: %v", err)
	}
}

func TestProbeOneICMPPaths(t *testing.T) {
	db := testDB(t)
	seedDevice(t, db, 1, "10.0.0.1", nil, nil)

	// echo 有应答 → ok、method=icmp、注记交代无 SNMP 凭据
	p := &Prober{DB: db, EchoFunc: func(string, time.Duration) (bool, error) { return true, nil }}
	st, err := p.ProbeOne(model.Device{ID: 1, MgmtIP: "10.0.0.1", Port: 161})
	if err != nil || st.LastResult != model.CheckOK || st.Method != "icmp" || !strings.Contains(st.LastNote, "无 SNMP 凭据") {
		t.Fatalf("echo ok 路径不符: %+v err=%v", st, err)
	}
	if st.ConsecutiveFailures != 0 {
		t.Errorf("ok 后连续失败应 0, 得 %d", st.ConsecutiveFailures)
	}

	// echo 无应答 → timeout 且连续失败累加
	p.EchoFunc = func(string, time.Duration) (bool, error) { return false, nil }
	st, _ = p.ProbeOne(model.Device{ID: 1, MgmtIP: "10.0.0.1", Port: 161})
	if st.LastResult != model.CheckTimeoutUnreach || st.ConsecutiveFailures != 1 {
		t.Fatalf("echo timeout 路径不符: %+v", st)
	}
	st, _ = p.ProbeOne(model.Device{ID: 1, MgmtIP: "10.0.0.1", Port: 161})
	if st.ConsecutiveFailures != 2 {
		t.Fatalf("连续失败应累加到 2, 得 %+v", st)
	}

	// echo 报错（权限）→ unsupported 且不计连续失败
	p.EchoFunc = func(string, time.Duration) (bool, error) {
		return false, errors.New("listen ip4:icmp: operation not permitted")
	}
	st, _ = p.ProbeOne(model.Device{ID: 1, MgmtIP: "10.0.0.1", Port: 161})
	if st.LastResult != model.ProbeUnsupported || st.ConsecutiveFailures != 2 {
		t.Fatalf("unsupported 路径不符: %+v", st)
	}

	// 无管理 IP → unsupported
	st, _ = p.ProbeOne(model.Device{ID: 1, MgmtIP: "", Port: 161})
	if st.LastResult != model.ProbeUnsupported || !strings.Contains(st.LastNote, "无管理 IP") {
		t.Fatalf("无 IP 路径不符: %+v", st)
	}

	// 落库可读回
	got, err := db.GetDeviceProbeState(1)
	if err != nil || got == nil || got.DeviceID != 1 {
		t.Fatalf("探活状态读回失败: %+v err=%v", got, err)
	}
	never, err := db.GetDeviceProbeState(999)
	if err != nil || never != nil {
		t.Fatalf("从未探活应 nil,nil: %+v err=%v", never, err)
	}
}

func TestProbeOneSNMPSelectionDeadTarget(t *testing.T) {
	db := testDB(t)
	mk := masterkey.New(filepath.Join(t.TempDir(), "master.key"))
	if _, _, err := mk.Generate(); err != nil {
		t.Fatal(err)
	}
	enc, err := mk.Encrypt([]byte("public"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		VALUES(3,'v2c','snmp_v2c',?,'fp','active',`+tsSeed+`,`+tsSeed+`)`, enc); err != nil {
		t.Fatal(err)
	}
	credID := int64(3)
	seedDevice(t, db, 2, "127.0.0.1", &credID, nil)
	// 端口改到无监听口：探法应选 snmp 且如实 timeout（本机回环 UDP 无应答）
	if _, err := db.Exec(`UPDATE devices SET port=1 WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	dev, err := db.GetDeviceFull(2)
	if err != nil || dev == nil {
		t.Fatalf("读设备: %v", err)
	}
	p := &Prober{DB: db, MK: mk}
	st, err := p.ProbeOne(*dev)
	if err != nil {
		t.Fatal(err)
	}
	if st.Method != "snmp" || st.LastResult != model.CheckTimeoutUnreach {
		t.Fatalf("SNMP 选路/分类不符: %+v", st)
	}
}

func TestSchedulerDueLogic(t *testing.T) {
	db := testDB(t)
	iv := 3600
	seedDevice(t, db, 1, "10.0.0.1", nil, &iv) // 设备级周期 3600s
	seedDevice(t, db, 2, "10.0.0.2", nil, nil) // 缺省周期（调度器 DefaultInterval=300s）
	echo := func(string, time.Duration) (bool, error) { return true, nil }
	s := &Scheduler{DB: db, DefaultInterval: 300 * time.Second, EchoFunc: echo, Logf: func(string, ...any) {}}

	// 首轮：两台都无状态 → 都探
	if n := s.RunOnce(context.Background()); n != 2 {
		t.Fatalf("首轮应探 2 台, 得 %d", n)
	}
	// 紧接着第二轮：都未到期 → 0
	if n := s.RunOnce(context.Background()); n != 0 {
		t.Fatalf("未到期应探 0 台, 得 %d", n)
	}
	// 把设备 2 的状态拨老 400s（>缺省 300s 到期；设备 1 周期 3600s 仍未到期）
	old := time.Now().Add(-400 * time.Second).UnixMilli()
	if _, err := db.Exec(`UPDATE device_probe_states SET last_probe_at=? WHERE device_id=2`, old); err != nil {
		t.Fatal(err)
	}
	if n := s.RunOnce(context.Background()); n != 1 {
		t.Fatalf("只有设备 2 到期应探 1 台, 得 %d", n)
	}
}

// TestProbeOneWritesBackDeviceStatus F-D2：探活结果按轮回填 devices.status 与
// last_seen_at——ok→ok 并推进 last_seen_at；单轮失败→warn（不覆盖 last_seen_at）；
// 连续失败 ≥2→down；恢复 ok→ok；无管理 IP（unsupported）→unknown。
func TestProbeOneWritesBackDeviceStatus(t *testing.T) {
	db := testDB(t)
	seedDevice(t, db, 1, "10.0.0.1", nil, nil)
	seedDevice(t, db, 2, "", nil, nil)
	dev := model.Device{ID: 1, MgmtIP: "10.0.0.1", Port: 161}

	statusOf := func(id int64) (string, *int64) {
		d, err := db.GetDeviceFull(id)
		if err != nil {
			t.Fatalf("读设备 %d: %v", id, err)
		}
		return d.Status, d.LastSeenAt
	}
	if s, seen := statusOf(1); s != "unknown" || seen != nil {
		t.Fatalf("建档初始应 unknown/last_seen 空，实得 %s/%v", s, seen)
	}

	p := &Prober{DB: db, EchoFunc: func(string, time.Duration) (bool, error) { return true, nil }}
	if _, err := p.ProbeOne(dev); err != nil {
		t.Fatal(err)
	}
	s, seen := statusOf(1)
	if s != "ok" || seen == nil || *seen <= 0 {
		t.Fatalf("ok 探活后应 ok 且 last_seen_at 已写，实得 %s/%v", s, seen)
	}
	firstSeen := *seen

	p.EchoFunc = func(string, time.Duration) (bool, error) { return false, nil }
	if _, err := p.ProbeOne(dev); err != nil {
		t.Fatal(err)
	}
	if s, seen := statusOf(1); s != "warn" || seen == nil || *seen != firstSeen {
		t.Fatalf("单轮失败应 warn 且 last_seen_at 不动，实得 %s/%v", s, seen)
	}
	if _, err := p.ProbeOne(dev); err != nil {
		t.Fatal(err)
	}
	if s, _ := statusOf(1); s != "down" {
		t.Fatalf("连续失败 2 轮应 down，实得 %s", s)
	}

	p.EchoFunc = func(string, time.Duration) (bool, error) { return true, nil }
	if _, err := p.ProbeOne(dev); err != nil {
		t.Fatal(err)
	}
	if s, seen := statusOf(1); s != "ok" || seen == nil || *seen < firstSeen {
		t.Fatalf("恢复后应 ok 且 last_seen_at 推进，实得 %s/%v", s, seen)
	}

	// 无管理 IP → unsupported → unknown
	if _, err := p.ProbeOne(model.Device{ID: 2, MgmtIP: "", Port: 161}); err != nil {
		t.Fatal(err)
	}
	if s, seen := statusOf(2); s != "unknown" || seen != nil {
		t.Fatalf("unsupported 应 unknown 且 last_seen_at 空，实得 %s/%v", s, seen)
	}
}
