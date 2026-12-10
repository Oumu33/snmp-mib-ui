package deploy

// verify_flags_test.go ——  旗标类终判派生单测：生效复核证据面
// （文件哈希对位＋进程两读对位）；证据不可得挂起、对不上判败、非旗标
// 目标不触发。fake 通道零真实网络。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

type flagsFakeChannel struct {
	hash      string
	hashErr   error
	inspect   string // docker inspect 输出（两读同值）
	isActive  string
	mainPID   string
	cmdline   string
	runErrFor string // 命令前缀命中时 Run 返回错误（注入证据不可得）
}

func (f *flagsFakeChannel) Probe(ctx context.Context) error { return nil }
func (f *flagsFakeChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	if f.runErrFor != "" && strings.HasPrefix(cmd, f.runErrFor) {
		return nil, errFlagsInjected
	}
	switch {
	case strings.HasPrefix(cmd, "/usr/bin/docker inspect"):
		return &sshx.RunResult{ExitCode: 0, Stdout: f.inspect}, nil
	case strings.HasPrefix(cmd, "/usr/bin/systemctl is-active "):
		return &sshx.RunResult{ExitCode: 0, Stdout: f.isActive}, nil
	case strings.HasPrefix(cmd, "/usr/bin/systemctl show -p MainPID --value "):
		return &sshx.RunResult{ExitCode: 0, Stdout: f.mainPID}, nil
	case strings.HasPrefix(cmd, "/usr/bin/tr "):
		return &sshx.RunResult{ExitCode: 0, Stdout: f.cmdline}, nil
	}
	return &sshx.RunResult{ExitCode: 0}, nil
}
func (f *flagsFakeChannel) PutFile(ctx context.Context, p string, c []byte, m uint32) error {
	return nil
}
func (f *flagsFakeChannel) FetchFile(ctx context.Context, p string, max int64) ([]byte, error) {
	return nil, nil
}
func (f *flagsFakeChannel) RemoteHash(ctx context.Context, p string) (string, error) {
	return f.hash, f.hashErr
}
func (f *flagsFakeChannel) Close() error { return nil }

var errFlagsInjected = &sshx.Error{Kind: sshx.ErrKindConnect, Detail: "injected"}

const FlagsContent = "-retentionPeriod=33d\n-storageDataPath=/data\n"

func Fixture(t *testing.T) (*Engine, *model.DispatchTargetPlan, string) {
	t.Helper()
	db := engineTestDB(t)
	sum := sha256.Sum256([]byte(FlagsContent))
	hash := hex.EncodeToString(sum[:])
	now := time.Now().UnixMilli()
	seed := []struct {
		q    string
		args []any
	}{
		{`INSERT INTO hosts(id,name,mgmt_ip,status,created_at,updated_at) VALUES(900,'-host','127.0.0.1','up',?,?)`, []any{now, now}},
		{`INSERT INTO components(id,key,name,category,created_at) VALUES(25,'vmstorage','vmstorage','storage',?)`, []any{now}},
		{`INSERT INTO component_instances(id,component_id,host_id,name,status,created_at,updated_at) VALUES(90,25,900,'vmstorage-1','up',?,?)`, []any{now, now}},
		{`INSERT INTO config_targets(id,instance_id,file_path,format,active_version_id,drift_status,created_at,updated_at) VALUES(42,90,'/x/vmstorage.flags','flags',NULL,'in_sync',?,?)`, []any{now, now}},
	}
	for _, s := range seed {
		if _, err := db.Exec(s.q, s.args...); err != nil {
			t.Fatalf("种目标链: %v", err)
		}
	}
	if _, err := db.Exec(`INSERT INTO config_versions(id,target_id,version_no,origin,content,content_hash,status,created_at)
		VALUES(777,42,231,'generate',?,?, 'verifying',?)`, FlagsContent, hash, now); err != nil {
		t.Fatalf("种版本: %v", err)
	}
	// 两读间隔置零（注入缝），免真实等待。
	old := verifySettle
	verifySettle = func(ctx context.Context, d time.Duration) error { return nil }
	t.Cleanup(func() { verifySettle = old })
	e := &Engine{db: db}
	plan := &model.DispatchTargetPlan{
		OrderType: "config_update", ConfigVersionID: 777, TargetID: 42,
		ComponentKey: "vmstorage", ContentHash: hash,
	}
	return e, plan, hash
}

func TestFlagsDockerPass(t *testing.T) {
	e, plan, hash := Fixture(t)
	ch := &flagsFakeChannel{hash: hash, inspect: `true|["-retentionPeriod=33d","-storageDataPath=/data"]`}
	sl := &model.DispatchSlice{HostID: 3, FilePath: "/opt/mibui-testbed/etc/vmstorage/vmstorage.flags", ContainerName: "mibui-vmstorage"}
	v := e.verifyFlagsEffect(context.Background(), ch, plan, sl)
	if !v.pass || v.suspended || v.err != nil {
		t.Fatalf("docker 旗标两读对位应 pass: %+v", v)
	}
}

func TestFlagsDockerCmdMismatchFails(t *testing.T) {
	e, plan, hash := Fixture(t)
	ch := &flagsFakeChannel{hash: hash, inspect: `true|["-retentionPeriod=30d","-storageDataPath=/data"]`}
	sl := &model.DispatchSlice{HostID: 3, FilePath: "/x/vmstorage.flags", ContainerName: "mibui-vmstorage"}
	v := e.verifyFlagsEffect(context.Background(), ch, plan, sl)
	if v.err == nil || v.pass {
		t.Fatalf("Cmd 与下发旗标不一致应判败: %+v", v)
	}
}

func TestFlagsHashMismatchFails(t *testing.T) {
	e, plan, _ := Fixture(t)
	ch := &flagsFakeChannel{hash: strings.Repeat("0", 64), inspect: `true|["-retentionPeriod=33d","-storageDataPath=/data"]`}
	sl := &model.DispatchSlice{HostID: 3, FilePath: "/x/vmstorage.flags", ContainerName: "mibui-vmstorage"}
	v := e.verifyFlagsEffect(context.Background(), ch, plan, sl)
	if v.err == nil {
		t.Fatalf("文件哈希不符应判败: %+v", v)
	}
}

func TestFlagsEvidenceMissingSuspends(t *testing.T) {
	e, plan, _ := Fixture(t)
	ch := &flagsFakeChannel{hashErr: errFlagsInjected}
	sl := &model.DispatchSlice{HostID: 3, FilePath: "/x/vmstorage.flags", ContainerName: "mibui-vmstorage"}
	v := e.verifyFlagsEffect(context.Background(), ch, plan, sl)
	if !v.suspended || v.err != nil {
		t.Fatalf("哈希不可读应挂起（不判败不放行）: %+v", v)
	}
}

func TestFlagsSystemdPassAndMissing(t *testing.T) {
	e, plan, hash := Fixture(t)
	sl := &model.DispatchSlice{HostID: 3, FilePath: "/x/vmstorage.flags", UnitName: "mibui-vmstorage.service"}
	ch := &flagsFakeChannel{hash: hash, isActive: "active\n", mainPID: "4321\n",
		cmdline: "/usr/bin/vmstorage\n-retentionPeriod=33d\n-storageDataPath=/data\n"}
	v := e.verifyFlagsEffect(context.Background(), ch, plan, sl)
	if !v.pass {
		t.Fatalf("systemd 两读 active＋cmdline 含全旗标应 pass: %+v", v)
	}
	ch2 := &flagsFakeChannel{hash: hash, isActive: "active\n", mainPID: "4321\n",
		cmdline: "/usr/bin/vmstorage\n-storageDataPath=/data\n"}
	v2 := e.verifyFlagsEffect(context.Background(), ch2, plan, sl)
	if v2.err == nil {
		t.Fatalf("cmdline 缺旗标应判败: %+v", v2)
	}
}

func TestFlagsCaseGate(t *testing.T) {
	sl := &model.DispatchSlice{FilePath: "/x/vmstorage.flags"}
	if !isFlagsVerdictCase(&model.DispatchTargetPlan{}, sl, verifyInput{}) {
		t.Fatal("派生退化＋.flags 应触发旗标终判")
	}
	if isFlagsVerdictCase(&model.DispatchTargetPlan{}, sl, verifyInput{VerdictScope: verifyScopeFallbackFull}) {
		t.Fatal("有数据面清单时不许走旗标终判")
	}
	if isFlagsVerdictCase(&model.DispatchTargetPlan{}, &model.DispatchSlice{FilePath: "/x/snmp.yml"}, verifyInput{}) {
		t.Fatal("非 .flags 目标不许走旗标终判")
	}
}
