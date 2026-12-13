package corpus

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 合法最小语料（脱敏后的形态）。
const goodWalk = `# mibui-corpus-format: mibui-walk-v1
# corpus_id: test-good
# vendor_semantic: net-snmp
# device_model: sim device
# firmware: net-snmp 5.9.4
# captured_at: 2026-10-30
# capture_tool: snmpwalk (net-snmp 5.9.4); args -v2c -On -m : -c <redacted>
# provenance: local-snmpd-baseline
# sanitized: true
# sanitization_at: 2026-10-30
# sanitization_set: r1

.1.3.6.1.2.1.1.1.0 = STRING: "sanitized-system-description"
.1.3.6.1.2.1.1.3.0 = Timeticks: (8627) 0:01:26.27
.1.3.6.1.2.1.2.2.1.1.1 = INTEGER: 1
`

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "x.walk")
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadGood(t *testing.T) {
	f, err := Load(writeTemp(t, goodWalk))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if f.Meta.CorpusID != "test-good" || len(f.Varbinds) != 3 {
		t.Fatalf("meta=%+v vbs=%d", f.Meta, len(f.Varbinds))
	}
}

// 红线二：缺固件版本 → 拒载。
func TestRedLineFirmwareMissing(t *testing.T) {
	bad := strings.Replace(goodWalk, "# firmware: net-snmp 5.9.4\n", "", 1)
	_, err := Load(writeTemp(t, bad))
	if err == nil || !strings.Contains(err.Error(), "红线拦截：firmware") {
		t.Fatalf("want firmware red line, got %v", err)
	}
}

// 红线二：缺采集日期 → 拒载。
func TestRedLineCapturedAtMissing(t *testing.T) {
	bad := strings.Replace(goodWalk, "# captured_at: 2026-10-30\n", "", 1)
	_, err := Load(writeTemp(t, bad))
	if err == nil || !strings.Contains(err.Error(), "红线拦截：captured_at") {
		t.Fatalf("want captured_at red line, got %v", err)
	}
}

// 红线二：日期格式坏 → 拒载。
func TestRedLineCapturedAtBadFormat(t *testing.T) {
	bad := strings.Replace(goodWalk, "captured_at: 2026-10-30", "captured_at: yesterday", 1)
	_, err := Load(writeTemp(t, bad))
	if err == nil || !strings.Contains(err.Error(), "YYYY-MM-DD") {
		t.Fatalf("want date format error, got %v", err)
	}
}

// 红线一：未标 sanitized → 拒载。
func TestRedLineNotSanitized(t *testing.T) {
	bad := strings.Replace(goodWalk, "sanitized: true", "sanitized: false", 1)
	_, err := Load(writeTemp(t, bad))
	if err == nil || !strings.Contains(err.Error(), "sanitized") {
		t.Fatalf("want sanitized red line, got %v", err)
	}
}

// 红线一：自检 fail-closed —— 非白名单 IP 命中。
func TestSelfCheckNonAllowlistedIP(t *testing.T) {
	bad := strings.Replace(goodWalk, "sanitized-system-description", "mgmt at 192.0.2.143", 1)
	_, err := Load(writeTemp(t, bad))
	if err == nil || !strings.Contains(err.Error(), "自检未过") {
		t.Fatalf("want selfcheck block, got %v", err)
	}
}

// 白名单 IP（回环/文档段）不拦截。
func TestSelfCheckAllowlistedIP(t *testing.T) {
	ok := strings.Replace(goodWalk, "sanitized-system-description", "loopback 127.0.0.1 doc 192.0.2.9", 1)
	if _, err := Load(writeTemp(t, ok)); err != nil {
		t.Fatalf("allowlisted IP should pass: %v", err)
	}
}

// 红线一：MAC 形态命中。
func TestSelfCheckMAC(t *testing.T) {
	bad := strings.Replace(goodWalk, "sanitized-system-description", "mac 00:0C:29:7E:B7:80", 1)
	_, err := Load(writeTemp(t, bad))
	if err == nil || !strings.Contains(err.Error(), "[mac]") {
		t.Fatalf("want MAC finding, got %v", err)
	}
}

// 红线一：默认 community 命中（含 capture_tool 误留参数）。
func TestSelfCheckDefaultCommunity(t *testing.T) {
	bad := strings.Replace(goodWalk, "-c <redacted>", "-c public", 1)
	_, err := Load(writeTemp(t, bad))
	if err == nil || !strings.Contains(err.Error(), "default-community") {
		t.Fatalf("want community finding, got %v", err)
	}
}

// 完整词判定：republic 不算 public 命中。
func TestCommunityWordBoundary(t *testing.T) {
	ok := strings.Replace(goodWalk, "sanitized-system-description", "the republic of numbers", 1)
	f, err := Parse("x", strings.Split(ok, "\n"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if fd := SelfCheck(f); len(fd) != 0 {
		t.Fatalf("false positive: %v", fd)
	}
}

func TestLoadDir(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.walk"), []byte(goodWalk), 0644)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("ignored"), 0644)
	files, err := LoadDir(dir)
	if err != nil {
		t.Fatalf("loaddir: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("files=%d want 1", len(files))
	}
}
