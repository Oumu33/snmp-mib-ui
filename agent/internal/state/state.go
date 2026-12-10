// Package state —— Agent 本地状态（DESIGN §13.2：只用文件，原子改名落盘，不上嵌入式数据库）：
// token 文件（0600）、持久化基线（seq/pid/重启计数/丢弃数）、事件环形缓冲（journal 追加 + 收妥清账）。
package state

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Token 平台签发的 agent 身份凭据（0600；丢失须平台重发注册码轮换）。
type Token struct {
	AgentID      int64  `json:"agent_id"`
	Token        string `json:"token"`
	RegisteredAt int64  `json:"registered_at"`
	HostID       int64  `json:"host_id,omitempty"` // 注册回执的平台主机 id（执行面订单 host 围栏自查用；旧文件缺失=0=跳过自查，平台 403 兜底）
}

func tokenPath(dir string) string   { return filepath.Join(dir, "token.json") }
func statePath(dir string) string   { return filepath.Join(dir, "state.json") }
func journalPath(dir string) string { return filepath.Join(dir, "events.journal") }

// LoadToken 读 token（存在且合法才返回 true）。
func LoadToken(dir string) (*Token, bool, error) {
	b, err := os.ReadFile(tokenPath(dir))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	t := &Token{}
	if err := json.Unmarshal(b, t); err != nil {
		return nil, false, fmt.Errorf("token 文件损坏（须重发注册码轮换）: %w", err)
	}
	if t.AgentID <= 0 || t.Token == "" {
		return nil, false, fmt.Errorf("token 文件字段不完整（须重发注册码轮换）")
	}
	return t, true, nil
}

// SaveToken 落盘 token（0600；原子改名）。
func SaveToken(dir string, t *Token) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(tokenPath(dir), b, 0o600)
}

// Persisted 跨进程存续的基线（seq 回退会被平台去重吞报——先持久化再发送，宁空跑不重放）。
type Persisted struct {
	Seq          int64            `json:"seq"`
	Dropped      int64            `json:"dropped"`
	PrevPID      map[string]int64 `json:"prev_pid"`
	RestartCount map[string]int64 `json:"restart_count"`
}

// LoadPersisted 读基线（无文件=零值起步）。
func LoadPersisted(dir string) (*Persisted, error) {
	b, err := os.ReadFile(statePath(dir))
	if err != nil {
		if os.IsNotExist(err) {
			return &Persisted{PrevPID: map[string]int64{}, RestartCount: map[string]int64{}}, nil
		}
		return nil, err
	}
	p := &Persisted{PrevPID: map[string]int64{}, RestartCount: map[string]int64{}}
	if err := json.Unmarshal(b, p); err != nil {
		return nil, fmt.Errorf("state 文件损坏（基线从零重建，seq 以新轮换为准）: %w", err)
	}
	if p.PrevPID == nil {
		p.PrevPID = map[string]int64{}
	}
	if p.RestartCount == nil {
		p.RestartCount = map[string]int64{}
	}
	return p, nil
}

// SavePersisted 基线落盘（原子改名）。
func SavePersisted(dir string, p *Persisted) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return atomicWrite(statePath(dir), b, 0o600)
}

// Event 待发事件（审计语义：环形缓冲、断连恢复按时序补报不许丢）。
type Event struct {
	UID         string         `json:"uid"`
	Kind        string         `json:"kind"`
	InstanceKey string         `json:"instance_key,omitempty"`
	Detail      map[string]any `json:"detail,omitempty"`
	TsMs        int64          `json:"ts"`
}

// Ring 事件环形缓冲：内存队列 + journal 追加落盘（崩溃恢复从 journal 重放）；上限内淘汰最旧计 dropped。
type Ring struct {
	events  []Event
	max     int
	dropped int64
	journal string
}

// NewRing 构造并从 journal 恢复（恢复不影响 dropped 计数——那是运行期溢出账）。
func NewRing(dir string, max int) (*Ring, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	r := &Ring{max: max, journal: journalPath(dir)}
	if err := r.loadJournal(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Ring) loadJournal() error {
	f, err := os.Open(r.journal)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var e Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			continue // 坏行跳过（半截写入容错）
		}
		if e.UID == "" || seen[e.UID] {
			continue
		}
		seen[e.UID] = true
		r.events = append(r.events, e)
	}
	return sc.Err()
}

// Append 入队（journal 追加；超限淘汰最旧并累计 dropped，journal 同步收缩——
// 盘上形态恒等于内存环形，重放不复活已淘汰事件）。
func (r *Ring) Append(e Event) error {
	r.events = append(r.events, e)
	evicted := false
	for len(r.events) > r.max {
		r.events = r.events[1:]
		r.dropped++
		evicted = true
	}
	if evicted {
		return r.rewriteJournal()
	}
	f, err := os.OpenFile(r.journal, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		return err
	}
	return f.Sync()
}

// rewriteJournal 全量重写 journal（淘汰/清账后的收缩路径）。
func (r *Ring) rewriteJournal() error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, e := range r.events {
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	return os.WriteFile(r.journal, buf.Bytes(), 0o600)
}

// TakeAll 取走全部待发事件并清账（发送成功后调用；journal 重写为空——补报完成的收账点）。
func (r *Ring) TakeAll() []Event {
	out := r.events
	r.events = nil
	if len(out) == 0 {
		return out
	}
	if err := os.WriteFile(r.journal, []byte(""), 0o600); err != nil {
		// 清账失败：事件仍在内存待重发，平台侧 event_uid 幂等兜底
		r.events = out
		return nil
	}
	return out
}

// Pending 待发事件数。
func (r *Ring) Pending() int { return len(r.events) }

// Dropped 累计溢出丢弃数（心跳 dropped_count 载荷）。
func (r *Ring) Dropped() int64 { return r.dropped }

// atomicWrite 临时文件 + 原子改名（禁半截文件）。
func atomicWrite(path string, b []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".agent-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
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
