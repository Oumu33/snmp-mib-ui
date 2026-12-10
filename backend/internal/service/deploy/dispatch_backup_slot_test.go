// dispatch_backup_slot_test.go —— RF-1 修复回归锚点（备份槽同秒互覆，Ubuntu 夜跑 U1）：
// 病灶=stepBackup 备份槽名秒级时间戳，同秒双单同文件→同槽静默互覆（manual-rollback-sop-drill-
// 20261105 §6.1：订单 4 备份回执声明 a36d7e73 被同秒订单 5 覆盖为 7ec0a7f6，v3 备份永久丢失）。
// 修复=allocBackupSlotLocked：占用探测→毫秒兜底→拒绝覆盖（backupsvc.uniqueTarget 同款口径）＋
// backupSlotMu 进程内串行化。本文件三用例：同秒双单互不覆盖且回执哈希=槽内实况（钉时钟确定性）、
// 同秒第三份显式拒绝覆盖（宁失败不静默）、并发双单全成功且槽独立（真实时钟＋互斥）。
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// slotVFS 虚拟远端 FS（RF-1 回归专用通道；锁保护支持并发用例）。
type slotVFS struct {
	mu    sync.Mutex
	files map[string][]byte
}

func newSlotVFS(seed map[string]string) *slotVFS {
	m := map[string][]byte{}
	for k, v := range seed {
		m[k] = []byte(v)
	}
	return &slotVFS{files: m}
}

func (c *slotVFS) Probe(ctx context.Context) error { return nil }

func (c *slotVFS) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case strings.HasPrefix(cmd, "/bin/mkdir -p "):
		return &sshx.RunResult{ExitCode: 0}, nil
	case strings.HasPrefix(cmd, "/usr/bin/test -f "):
		p := strings.TrimSpace(strings.TrimPrefix(cmd, "/usr/bin/test -f "))
		if _, ok := c.files[p]; ok {
			return &sshx.RunResult{ExitCode: 0}, nil
		}
		return &sshx.RunResult{ExitCode: 1}, nil
	case strings.HasPrefix(cmd, "/bin/cp -p "):
		f := strings.Fields(cmd)
		src, dst := f[2], f[3]
		data, ok := c.files[src]
		if !ok {
			return &sshx.RunResult{ExitCode: 1}, nil
		}
		c.files[dst] = append([]byte(nil), data...)
		return &sshx.RunResult{ExitCode: 0}, nil
	case strings.HasPrefix(cmd, "/bin/ls -1 "):
		// 滚动管线仿真：ls|sort -r|tail -n +6|xargs rm——按字典序降序保留前 5、删其余。
		dir := strings.TrimPrefix(cmd, "/bin/ls -1 ")
		if i := strings.Index(dir, " | "); i >= 0 {
			dir = dir[:i]
		}
		var names []string
		for n := range c.files {
			if strings.HasPrefix(n, dir+"/") {
				names = append(names, strings.TrimPrefix(n, dir+"/"))
			}
		}
		sort.Sort(sort.Reverse(sort.StringSlice(names)))
		if len(names) > 5 {
			for _, n := range names[5:] {
				delete(c.files, dir+"/"+n)
			}
			names = names[:5]
		}
		return &sshx.RunResult{ExitCode: 0, Stdout: strings.Join(names, "\n")}, nil
	}
	return &sshx.RunResult{ExitCode: 0}, nil
}

func (c *slotVFS) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.files[remotePath] = append([]byte(nil), content...)
	return nil
}

func (c *slotVFS) FetchFile(ctx context.Context, remotePath string, maxBytes int64) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.files[remotePath]...), nil
}

func (c *slotVFS) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, ok := c.files[remotePath]
	if !ok {
		return "", fmt.Errorf("not found: %s", remotePath)
	}
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:]), nil
}

func (c *slotVFS) Close() error { return nil }

func (c *slotVFS) snapshot(path string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.files[path]...)
}

func (c *slotVFS) shaOf(path string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := sha256.Sum256(c.files[path])
	return hex.EncodeToString(s[:])
}

type slotReceipt struct {
	BackupPath string `json:"backup_path"`
	BackupSHA  string `json:"backup_sha256"`
}

func doBackup(t *testing.T, e *Engine, ch *slotVFS, fp, content string) slotReceipt {
	t.Helper()
	ch.mu.Lock()
	ch.files[fp] = []byte(content)
	ch.mu.Unlock()
	d, missing, err := e.stepBackup(context.Background(), ch, &model.DispatchSlice{FilePath: fp})
	if err != nil {
		t.Fatalf("stepBackup: %v", err)
	}
	if missing {
		t.Fatalf("现文件在场应正常备份而非 first-landing skipped")
	}
	var r slotReceipt
	if err := json.Unmarshal(d, &r); err != nil {
		t.Fatalf("回执解析: %v", err)
	}
	if r.BackupPath == "" || r.BackupSHA == "" {
		t.Fatalf("回执缺 backup_path/backup_sha256: %s", d)
	}
	return r
}

// TestStepBackupSameSecondSlotsNoOverwrite 同秒双单备份：第二单必须落毫秒兜底槽，
// 两单各有独立槽文件、互不覆盖，且回执哈希与槽内实况逐位一致（钉时钟确定性复现事故序列）。
func TestStepBackupSameSecondSlotsNoOverwrite(t *testing.T) {
	T := time.Date(2026, 11, 5, 2, 30, 40, int(123*time.Millisecond), time.UTC)
	reads := 0
	var clockMu sync.Mutex
	backupSlotClock = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		reads++
		if reads <= 2 { // 单A取时 + 单B取秒：同秒确定性
			return T
		}
		return T.Add(time.Millisecond) // 单B毫秒兜底取时
	}
	t.Cleanup(func() { backupSlotClock = time.Now })

	e := &Engine{}
	fp := "/opt/mibui-testbed/etc/snmp-exporter/config"
	ch := newSlotVFS(map[string]string{fp: "v3\n"})
	rA := doBackup(t, e, ch, fp, "v3\n")
	rB := doBackup(t, e, ch, fp, "v4\n")

	dir := fp + ".platform-backups"
	wantA := dir + "/" + T.UTC().Format("20060102T150405Z") + ".bak"
	wantMS := fmt.Sprintf("%s/%s.m%03d.bak", dir, T.UTC().Format("20060102T150405Z"), T.Add(time.Millisecond).UTC().UnixMilli()%1000)
	if rA.BackupPath != wantA {
		t.Fatalf("单A应落秒级基名槽: got %s want %s", rA.BackupPath, wantA)
	}
	if rB.BackupPath != wantMS {
		t.Fatalf("单B应落毫秒兜底槽（同秒不互覆）: got %s want %s", rB.BackupPath, wantMS)
	}
	if got := string(ch.snapshot(wantA)); got != "v3\n" {
		t.Fatalf("单A槽内容被单B覆盖（互覆复现）: %q", got)
	}
	if rA.BackupSHA != ch.shaOf(wantA) {
		t.Fatalf("回执A哈希≠槽内实况哈希（账面失真）: %s vs %s", rA.BackupSHA, ch.shaOf(wantA))
	}
	if rB.BackupSHA != ch.shaOf(wantMS) {
		t.Fatalf("回执B哈希≠槽内实况哈希: %s vs %s", rB.BackupSHA, ch.shaOf(wantMS))
	}
}

// TestStepBackupSlotRefuseOverwrite 同秒同毫秒第三份备份：显式报错拒绝覆盖（回滚槽=保命件，
// 宁失败不静默互覆；uniqueTarget 同款口径），既有两槽内容原样无损。
func TestStepBackupSlotRefuseOverwrite(t *testing.T) {
	T := time.Date(2026, 11, 5, 2, 30, 40, int(123*time.Millisecond), time.UTC)
	backupSlotClock = func() time.Time { return T } // 恒定时钟：同秒且同毫秒
	t.Cleanup(func() { backupSlotClock = time.Now })

	e := &Engine{}
	fp := "/opt/mibui-testbed/etc/snmp-exporter/config"
	ch := newSlotVFS(map[string]string{fp: "v3\n"})
	rA := doBackup(t, e, ch, fp, "v3\n")
	rB := doBackup(t, e, ch, fp, "v4\n")
	if rA.BackupPath == rB.BackupPath {
		t.Fatalf("同毫秒第二单仍应分配毫秒兜底槽，不得与第一单同槽")
	}
	ch.mu.Lock()
	ch.files[fp] = []byte("v5\n")
	ch.mu.Unlock()
	_, _, err := e.stepBackup(context.Background(), ch, &model.DispatchSlice{FilePath: fp})
	if err == nil {
		t.Fatalf("同秒同毫秒第三份备份应显式拒绝覆盖（不得静默互覆）")
	}
	if !strings.Contains(err.Error(), "拒绝覆盖") || !strings.Contains(err.Error(), "备份槽冲突") {
		t.Fatalf("拒绝覆盖错误信息应明示冲突: %v", err)
	}
	if got := string(ch.snapshot(rA.BackupPath)); got != "v3\n" {
		t.Fatalf("拒绝覆盖后单A槽应原样无损: %q", got)
	}
	if got := string(ch.snapshot(rB.BackupPath)); got != "v4\n" {
		t.Fatalf("拒绝覆盖后单B槽应原样无损: %q", got)
	}
}

// TestStepBackupConcurrentNoOverwrite 并发双单（真实时钟＋backupSlotMu 串行化）：两单全成功、
// 槽路径互异、回执哈希与各自槽内实况逐位一致——进程内并发窗口闭合的回归锚点。
func TestStepBackupConcurrentNoOverwrite(t *testing.T) {
	e := &Engine{}
	fp := "/opt/mibui-testbed/etc/snmp-exporter/config"
	ch := newSlotVFS(map[string]string{fp: "v3\n"})
	start := make(chan struct{})
	var w sync.WaitGroup
	var mu sync.Mutex
	receipts := make([]slotReceipt, 0, 2)
	var errs []error
	for i, v := range []string{"v4\n", "v5\n"} {
		w.Add(1)
		go func(i int, v string) {
			defer w.Done()
			<-start
			ch.mu.Lock()
			ch.files[fp] = []byte(v)
			ch.mu.Unlock()
			d, _, err := e.stepBackup(context.Background(), ch, &model.DispatchSlice{FilePath: fp})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Errorf("goroutine %d: %w", i, err))
				return
			}
			var r slotReceipt
			_ = json.Unmarshal(d, &r)
			receipts = append(receipts, r)
		}(i, v)
	}
	close(start)
	w.Wait()
	if len(errs) > 0 {
		t.Fatalf("并发备份应全成功（拒绝覆盖=失败不静默，但本形态两单必须各得独立槽）: %v", errs)
	}
	if receipts[0].BackupPath == receipts[1].BackupPath {
		t.Fatalf("并发两单不得同槽: %s", receipts[0].BackupPath)
	}
	for _, r := range receipts {
		if r.BackupSHA != ch.shaOf(r.BackupPath) {
			t.Fatalf("回执哈希≠槽内实况（%s）: %s vs %s", r.BackupPath, r.BackupSHA, ch.shaOf(r.BackupPath))
		}
	}
}
