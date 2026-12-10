// state_test.go —— 本地状态单测：token 0600/原子改名、事件环形缓冲溢出淘汰与 journal 重放、
// 先持久化后发送的基线口径。
package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTokenSaveLoadPerms(t *testing.T) {
	dir := t.TempDir()
	tk := &Token{AgentID: 7, Token: "abcd", RegisteredAt: 123}
	if err := SaveToken(dir, tk); err != nil {
		t.Fatalf("save: %v", err)
	}
	fi, err := os.Stat(filepath.Join(dir, "token.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("token 必须 0600, got %v", fi.Mode().Perm())
	}
	got, ok, err := LoadToken(dir)
	if err != nil || !ok || got.AgentID != 7 || got.Token != "abcd" {
		t.Fatalf("reload: ok=%v err=%v got=%+v", ok, err, got)
	}
	if _, ok, _ := LoadToken(filepath.Join(dir, "empty")); ok {
		t.Fatalf("无 token 目录应 false")
	}
}

func TestRingOverflowAndReplay(t *testing.T) {
	dir := t.TempDir()
	r, err := NewRing(dir, 3)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := r.Append(Event{UID: string(rune('a' + i)), Kind: "process_stop", TsMs: int64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if r.Dropped() != 2 {
		t.Fatalf("溢出 2 条应计 dropped, got %d", r.Dropped())
	}
	if r.Pending() != 3 {
		t.Fatalf("缓冲上限 3, got %d", r.Pending())
	}
	// journal 重放：新实例从盘上恢复（时序补报不许丢）
	r2, err := NewRing(dir, 100)
	if err != nil {
		t.Fatal(err)
	}
	if r2.Pending() != 3 {
		t.Fatalf("journal 重放应 3 条, got %d", r2.Pending())
	}
	// TakeAll 清账后重放为空
	taken := r2.TakeAll()
	if len(taken) != 3 {
		t.Fatalf("takeall 应 3, got %d", len(taken))
	}
	r3, err := NewRing(dir, 100)
	if err != nil {
		t.Fatal(err)
	}
	if r3.Pending() != 0 {
		t.Fatalf("清账后重放应 0, got %d", r3.Pending())
	}
}

func TestPersistedRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p, err := LoadPersisted(dir)
	if err != nil || p.Seq != 0 {
		t.Fatalf("零值起步: %+v err=%v", p, err)
	}
	p.Seq = 42
	p.PrevPID["mibui-a.service"] = 100
	p.RestartCount["mibui-a.service"] = 2
	if err := SavePersisted(dir, p); err != nil {
		t.Fatal(err)
	}
	got, err := LoadPersisted(dir)
	if err != nil || got.Seq != 42 || got.PrevPID["mibui-a.service"] != 100 || got.RestartCount["mibui-a.service"] != 2 {
		t.Fatalf("roundtrip: %+v err=%v", got, err)
	}
}
