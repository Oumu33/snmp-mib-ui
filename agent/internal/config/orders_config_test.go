// orders_config_test.go —— WP-10 执行面配置位：缺省关/轮询缺省 15s/显式值保真。
package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeCfg(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "agent.json")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestOrdersConfigDefaultsOff(t *testing.T) {
	c, err := Load(writeCfg(t, `{"platform_url":"http://127.0.0.1:1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.OrdersEnabled {
		t.Fatal("执行面缺省必须关（会改变主机状态，须显式开启）")
	}
	if c.OrderPollSec != 15 {
		t.Fatalf("拉单轮询缺省应 15s, 得 %d", c.OrderPollSec)
	}
	if c.OrderPubKeyB64 != "" {
		t.Fatal("公钥缺省应为空（开启执行面时必填，装配层校验）")
	}
}

func TestOrdersConfigExplicit(t *testing.T) {
	c, err := Load(writeCfg(t, `{"platform_url":"http://127.0.0.1:1","orders_enabled":true,"order_poll_interval_sec":30,"order_pubkey_b64":"AAAA"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !c.OrdersEnabled || c.OrderPollSec != 30 || c.OrderPubKeyB64 != "AAAA" {
		t.Fatalf("显式值应保真: %+v", c)
	}
}
