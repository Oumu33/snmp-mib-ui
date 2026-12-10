package orders

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ---- 本地订单 journal（幂等账本；state-dir/orders.journal.json，原子改名落盘）----
// 先落账再执行：Begin 落盘成功才许动手——进程任何点崩溃，重启后按账本收口
// （终态重送回执 / 执行中回 interrupted），同一单绝不重复执行。

// 账本阶段。
const (
	PhaseBegun       = "begun"       // 已落账、执行未终结（进程内执行中或崩溃残留）
	PhaseFinished    = "finished"    // 已终结（FinalState 为终态回执状态）
	PhaseInterrupted = "interrupted" // 执行中被进程中断打断：已回 interrupted，不自动重执行
)

// Record 单条订单账（order_id 唯一）。
type Record struct {
	OrderID      string    `json:"order_id"`
	PlanHash     string    `json:"plan_hash"`
	TokenID      string    `json:"token_id,omitempty"`
	Phase        string    `json:"phase"`
	FinalState   string    `json:"final_state,omitempty"`
	ErrorClass   string    `json:"error_class,omitempty"`
	ErrorDetail  string    `json:"error_detail,omitempty"`
	Evidence     *Evidence `json:"evidence,omitempty"`
	NextShardSeq int64     `json:"next_shard_seq"`
	UpdatedAt    int64     `json:"updated_at"`
}

// finalReceipt 终态回执重送形态（崩溃/丢报后收敛用：账本即事实源）。
func (r *Record) finalReceipt() Receipt {
	return Receipt{
		OrderID: r.OrderID, State: r.FinalState,
		ErrorClass: r.ErrorClass, ErrorDetail: r.ErrorDetail, Evidence: r.Evidence,
	}
}

// Journal 订单账本（单进程内由拉单循环单 goroutine 消费；内部互斥只防日志分片序号分配竞态）。
type Journal struct {
	mu      sync.Mutex
	path    string
	records map[string]*Record
}

// OpenJournal 打开（或新建）state-dir 下的订单账本；文件损坏如实报错（不静默清账——清账=重执行风险）。
func OpenJournal(dir string) (*Journal, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	j := &Journal{path: filepath.Join(dir, "orders.journal.json"), records: map[string]*Record{}}
	b, err := os.ReadFile(j.path)
	if err != nil {
		if os.IsNotExist(err) {
			return j, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(b, &j.records); err != nil {
		return nil, fmt.Errorf("订单 journal 损坏（拒绝清账重跑，人工对账后处理）: %w", err)
	}
	if j.records == nil {
		j.records = map[string]*Record{}
	}
	return j, nil
}

func (j *Journal) persistLocked() error {
	b, err := json.Marshal(j.records)
	if err != nil {
		return err
	}
	dir := filepath.Dir(j.path)
	tmp, err := os.CreateTemp(dir, ".orders-*")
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
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpName, j.path)
}

// Get 取账本记录副本（无=false）。
func (j *Journal) Get(orderID string) (*Record, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	r, ok := j.records[orderID]
	if !ok {
		return nil, false
	}
	cp := *r
	return &cp, true
}

// Running 返回处于 begun 阶段的记录（至多一条——单写者一次一单）。
func (j *Journal) Running() *Record {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, r := range j.records {
		if r.Phase == PhaseBegun {
			cp := *r
			return &cp
		}
	}
	return nil
}

// Begin 落账新单（已存在同 order_id 时返回既有记录与 false——调用方按分账处理，不重复 Begin）。
func (j *Journal) Begin(orderID, planHash, tokenID string) (*Record, bool, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if r, ok := j.records[orderID]; ok {
		cp := *r
		return &cp, false, nil
	}
	r := &Record{OrderID: orderID, PlanHash: planHash, TokenID: tokenID,
		Phase: PhaseBegun, UpdatedAt: time.Now().UnixMilli()}
	j.records[orderID] = r
	if err := j.persistLocked(); err != nil {
		delete(j.records, orderID)
		return nil, false, err
	}
	cp := *r
	return &cp, true, nil
}

// Finish 落终态（先落账再发终态回执——崩溃后靠账本重送收敛）。
func (j *Journal) Finish(orderID, finalState, errClass, errDetail string, ev *Evidence) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	r, ok := j.records[orderID]
	if !ok {
		return fmt.Errorf("journal 无此单: %s", orderID)
	}
	r.Phase = PhaseFinished
	r.FinalState = finalState
	r.ErrorClass = errClass
	r.ErrorDetail = errDetail
	r.Evidence = ev
	r.UpdatedAt = time.Now().UnixMilli()
	return j.persistLocked()
}

// MarkInterrupted 执行中残留单落 interrupted（不自动重执行，对账裁决归人）。
func (j *Journal) MarkInterrupted(orderID string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	r, ok := j.records[orderID]
	if !ok {
		return fmt.Errorf("journal 无此单: %s", orderID)
	}
	r.Phase = PhaseInterrupted
	r.FinalState = StateInterrupted
	r.UpdatedAt = time.Now().UnixMilli()
	return j.persistLocked()
}

// AllocShardSeq 分配下一日志分片序号并落盘（崩溃后续片不复用旧序号；序号空洞可接受，复用不可）。
func (j *Journal) AllocShardSeq(orderID string) (int64, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	r, ok := j.records[orderID]
	if !ok {
		return 0, fmt.Errorf("journal 无此单: %s", orderID)
	}
	seq := r.NextShardSeq
	r.NextShardSeq++
	r.UpdatedAt = time.Now().UnixMilli()
	if err := j.persistLocked(); err != nil {
		return 0, err
	}
	return seq, nil
}
