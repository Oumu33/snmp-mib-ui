// Package config —— Agent 自身配置（JSON 单文件；注册成功后明文注册码从配置中焚除）。
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Config agent 配置文件形态（/etc/mibui-agent/agent.json）。
type Config struct {
	PlatformURL      string   `json:"platform_url"`                // 平台上报根（https://host:port）
	HeartbeatSec     int      `json:"heartbeat_interval_sec"`      // 心跳周期（设计值 30）
	ReportSec        int      `json:"report_interval_sec"`         // 全量快照周期（设计值 60；启动即报）
	PollSec          int      `json:"poll_interval_sec"`           // 变化检测轮询（设计值 5；事件合并窗同源）
	DriftScanSec     int      `json:"drift_scan_sec"`              // 受管配置哈希比对周期（设计值 300）
	UnitPrefixes     []string `json:"unit_prefixes"`               // 受管 systemd unit 前缀（缺省 mibui-）
	WatchConfigs     []string `json:"watch_configs"`               // 受管配置文件清单（哈希漂移比对对象）
	RegistrationCode string   `json:"registration_code,omitempty"` // 一次性注册码：仅首装存在，注册成功即焚除

	// ---- WP-10 执行面（拉单执行器；internal/orders）----
	// 总开关缺省关：执行面会改变主机状态（写文件/动服务），风险等级与只读监控面不同——
	// 须运维显式开启并注入平台签名公钥才生效；关时 agent 不接受任何改变主机状态的指令。
	OrdersEnabled  bool   `json:"orders_enabled"`          // 执行面总开关（缺省 false）
	OrderPollSec   int    `json:"order_poll_interval_sec"` // 拉单轮询周期（缺省 15）
	OrderPubKeyB64 string `json:"order_pubkey_b64"`        // 平台订单签名公钥（base64 std，32B Ed25519）：验签根，开启执行面必填；公钥分发通道归发布面（C-1），本字段只作注入位，缺失/非法时执行面不启动（监控面不受影响）
}

// Load 读配置并落缺省值（URL 必填；周期缺省按设计值）。
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读配置 %s: %w", path, err)
	}
	c := &Config{}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, fmt.Errorf("解析配置 %s: %w", path, err)
	}
	if c.PlatformURL == "" {
		return nil, fmt.Errorf("配置 %s 缺 platform_url", path)
	}
	if c.HeartbeatSec <= 0 {
		c.HeartbeatSec = 30
	}
	if c.ReportSec <= 0 {
		c.ReportSec = 60
	}
	if c.PollSec <= 0 {
		c.PollSec = 5
	}
	if c.DriftScanSec <= 0 {
		c.DriftScanSec = 300
	}
	if c.OrderPollSec <= 0 {
		c.OrderPollSec = 15
	}
	if len(c.UnitPrefixes) == 0 {
		c.UnitPrefixes = []string{"mibui-"}
	}
	return c, nil
}

// SaveWithoutCode 注册成功后重写配置：registration_code 字段焚除（一次性语义的 Agent 侧落点）。
func SaveWithoutCode(path string, c *Config) error {
	copied := *c
	copied.RegistrationCode = ""
	b, err := json.MarshalIndent(copied, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(path, b, 0o644)
}

// atomicWrite 临时文件 + 原子改名（禁半截文件）。
func atomicWrite(path string, b []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".agent-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // 成功改名后此调用为无害空操作
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
