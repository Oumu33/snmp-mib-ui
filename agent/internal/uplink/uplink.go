// Package uplink —— Agent 上报客户端（纯标准库 net/http；只出站 HTTPS/HTTP 到平台一个目的地，
// 对外零监听；通用头 agent_id/seq/sent_at/boot_id + Bearer 令牌——DESIGN §13.3）。
package uplink

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// Client 上报客户端。
type Client struct {
	BaseURL   string
	HTTP      *http.Client
	AgentID   int64
	Token     string
	BootID    string
	MachineID string
	Version   string
}

// New 构造（默认 10s 单报超时——含连接与响应）。
func New(baseURL string, agentID int64, token, bootID, machineID, version string) *Client {
	return &Client{
		BaseURL:   baseURL,
		HTTP:      &http.Client{Timeout: 10 * time.Second},
		AgentID:   agentID,
		Token:     token,
		BootID:    bootID,
		MachineID: machineID,
		Version:   version,
	}
}

// Identity 注册所需主机身份（与 identity 包字段对应；独立声明避免包间耦合）。
type Identity struct {
	Hostname     string
	MachineID    string
	BootID       string
	OS           string
	Arch         string
	AgentVersion string
}

// RegisterResponse 注册回执（token 明文只此一次）。
type RegisterResponse struct {
	AgentID    int64  `json:"agent_id"`
	Token      string `json:"token"`
	HostID     int64  `json:"host_id"`
	ServerTime int64  `json:"server_time"`
}

// Register 一次性注册码换 agent_id+token（POST /api/agent/v1/register；无 seq——注册先于通道序号）。
// hostFacts 可选盘点对象（task-hostdocker：注册顺带刷新主机 docker/系统事实；nil=不带，向后兼容）。
func Register(baseURL, code string, id Identity, hostFacts any, timeout time.Duration) (*RegisterResponse, error) {
	body := map[string]any{
		"registration_code": code,
		"machine_id":        id.MachineID,
		"hostname":          id.Hostname,
		"os":                id.OS,
		"arch":              id.Arch,
		"agent_version":     id.AgentVersion,
		"boot_id":           id.BootID,
		"proto_min":         0,
		"proto_max":         1,
	}
	if hostFacts != nil {
		body["host_facts"] = hostFacts
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	httpClient := &http.Client{Timeout: timeout}
	resp, err := httpClient.Post(baseURL+"/api/agent/v1/register", "application/json", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("register http %d: %s", resp.StatusCode, truncate(rb, 300))
	}
	out := &RegisterResponse{}
	if err := json.Unmarshal(rb, out); err != nil {
		return nil, fmt.Errorf("register 响应解析失败: %w", err)
	}
	if out.AgentID <= 0 || out.Token == "" {
		return nil, fmt.Errorf("register 响应缺 agent_id/token")
	}
	return out, nil
}

// UplinkResponse 三通道统一回执（只读指令位：server_time/acked_seq/want_full_report）。
// WP-10 缺口 A-2（SPEC 11.7「响应体扩展」）：heartbeat/reports 响应增补 pending_orders/min_proto_required
// 两扩展位——本包只解析显形，不消费：pending_orders 的拉单触发归 B-1 executor（本包不发拉单），
// min_proto_required 为平台最低协议通告（SPEC 11.6：不是命令，Agent 不许据此自改行为）。
// events 响应与旧平台响应无此两位，缺席=零值，向后兼容。
type UplinkResponse struct {
	ServerTime       int64 `json:"server_time"`
	AckedSeq         int64 `json:"acked_seq"`
	WantFullReport   bool  `json:"want_full_report"`
	Dedup            bool  `json:"dedup,omitempty"`
	PendingOrders    int64 `json:"pending_orders,omitempty"`     // A-2 扩展位：仅解析显形，拉单触发归 B-1
	MinProtoRequired int64 `json:"min_proto_required,omitempty"` // A-2 扩展位：仅解析显形，不许据此自改行为（11.6）
}

// PostRaw 通用上报原始面：组通用头（agent_id/seq/sent_at/boot_id/machine-id + Bearer）发送并回
// 原始响应体。seq 由调用方经分配器先递增并持久化（宁空跑不重放），本包不做持久化。
// 监控面三口与 WP-10 执行面三口（orders/pull|receipts|logs）共用同一头纪律与鉴权闸——
// 执行面客户端（internal/orders）经本面发包，不另立第二套头。
func (c *Client) PostRaw(path string, seq int64, payload any, maxResp int64) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Agent-Id", strconv.FormatInt(c.AgentID, 10))
	req.Header.Set("X-Agent-Seq", strconv.FormatInt(seq, 10))
	req.Header.Set("X-Agent-Sent-At", strconv.FormatInt(time.Now().UnixMilli(), 10))
	if c.BootID != "" {
		req.Header.Set("X-Agent-Boot-Id", c.BootID)
	}
	if c.MachineID != "" {
		req.Header.Set("X-Agent-Machine-Id", c.MachineID)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, maxResp))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s http %d: %s", path, resp.StatusCode, truncate(rb, 300))
	}
	return rb, nil
}

// Send 通用上报（心跳/快照/事件三口共用）：PostRaw + UplinkResponse 解析。
func (c *Client) Send(path string, seq int64, payload any) (*UplinkResponse, error) {
	rb, err := c.PostRaw(path, seq, payload, 256<<10)
	if err != nil {
		return nil, err
	}
	out := &UplinkResponse{}
	if err := json.Unmarshal(rb, out); err != nil {
		return nil, fmt.Errorf("%s 响应解析失败: %w", path, err)
	}
	return out, nil
}

func truncate(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n]) + "…"
	}
	return string(b)
}
