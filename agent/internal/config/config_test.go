// config_test.go —— 配置单测：缺省值回填、注册码焚除重写。
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "agent.json")
	if err := os.WriteFile(p, []byte(`{"platform_url":"http://p:1","registration_code":"c-1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.HeartbeatSec != 30 || c.ReportSec != 60 || c.PollSec != 5 || c.DriftScanSec != 300 {
		t.Fatalf("缺省周期口径: %+v", c)
	}
	if len(c.UnitPrefixes) != 1 || c.UnitPrefixes[0] != "mibui-" {
		t.Fatalf("缺省前缀: %+v", c.UnitPrefixes)
	}
	if c.RegistrationCode != "c-1" {
		t.Fatalf("码应保留: %+v", c)
	}
	if _, err := Load(filepath.Join(dir, "no-url.json")); err == nil {
		if err := os.WriteFile(filepath.Join(dir, "no-url.json"), []byte(`{}`), 0o644); err == nil {
			if _, err = Load(filepath.Join(dir, "no-url.json")); err == nil {
				t.Fatalf("缺 platform_url 应报错")
			}
		}
	}
}

func TestSaveWithoutCode(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "agent.json")
	c := &Config{PlatformURL: "http://p:1", RegistrationCode: "secret-code", HeartbeatSec: 30}
	if err := SaveWithoutCode(p, c); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "secret-code") || strings.Contains(string(b), "registration_code") {
		t.Fatalf("码须焚除: %s", b)
	}
	if !strings.Contains(string(b), `"platform_url": "http://p:1"`) {
		t.Fatalf("其余字段须保留: %s", b)
	}
}
