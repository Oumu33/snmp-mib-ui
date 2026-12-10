// Package repo —— Agent 上报面数据访问（WP-05；DESIGN §13.3 监控面协议落库侧）。
// 纪律：所有 SQL 只许出现在本包；写路径一律走 Write 串行通道；
// (agent_id,seq) 去重与状态更新同事务（BEGIN IMMEDIATE）——去重判定不许有竞窗；
// token/注册码只存哈希；资源取不到填 NULL 禁 0（列位一律 Nullable）。
package repo

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// Agent 上报面哨兵错误（api 层映射 4xx；禁裸 500）。
var (
	ErrRegCodeInvalid = errors.New("registration_code_invalid")
	ErrRegCodeUsed    = errors.New("registration_code_used")
	ErrRegCodeExpired = errors.New("registration_code_expired")
)

// seqResetAfterMs seq 计数回退接受窗：序号回退且距上次上报超过该值（长时间断连、
// 本地状态遗失），按计数器重置接受并落 seq_reset 事件——否则去重会永久吞掉该 Agent。
const seqResetAfterMs = 600_000

// AgentAuthState agent 行认证与去重判定所需状态（token 比对在 api 层常数时间完成后入参）。
type AgentAuthState struct {
	ID        int64
	HostID    int64
	TokenHash string
	MachineID string
	Status    string
	LastSeq   int64
	LastSeen  int64
}

// AgentUplinkMeta 通用头上报（agent_id/seq/sent_at/boot_id——DESIGN §13.3；machine_id 随头）。
type AgentUplinkMeta struct {
	AgentID   int64
	Seq       int64
	SentAt    int64
	BootID    string
	MachineID string
	TSAgent   *int64
	TsRecv    int64
}

// AgentSelfStats 心跳自报自身状态（取不到的位 nil——禁 0 冒充）。
type AgentSelfStats struct {
	AgentVersion *string
	SelfCPUPct   *float64
	SelfMemBytes *int64
	DroppedCount *int64
}

// AgentObsIn 全量快照单实例入库载体（已过枚举校验）。
type AgentObsIn struct {
	InstanceKey     string
	ComponentKey    string
	ProcessState    string
	PortState       string
	VersionObserved *string
	PID             *int64
	StartedAt       *int64
	RestartCount    *int64
	CPUPct          *float64
	MemBytes        *int64
	ConfigFiles     []model.AgentConfigFile
}

// AgentEventIn 增量事件入库载体。
type AgentEventIn struct {
	EventUID    string
	Kind        string
	InstanceKey string
	Detail      any
	TSAgent     *int64
}

// IssueAgentRegistrationCode 发放一次性注册码（明文只经调用方返回路径出现一次，库内只存哈希）。
func (d *DB) IssueAgentRegistrationCode(hostID int64, codeHash, issuedBy string, ttlMs int64) (int64, error) {
	var expires int64
	err := d.Write(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM hosts WHERE id=? AND deleted_at IS NULL`, hostID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("主机不存在或已退役: %d", hostID)
		}
		ts := now()
		expires = ts + ttlMs
		_, err := tx.Exec(`INSERT INTO agent_registration_codes(host_id,code_hash,issued_by,issued_at,expires_at,status,created_at)
		    VALUES(?,?,?,?,?,'active',?)`, hostID, codeHash, issuedBy, ts, expires, ts)
		return err
	})
	return expires, err
}

// AgentRegister 注册事务：按哈希找码 → 生命周期校验 → 即焚消费 → upsert agents 行 → registered 事件。
// tokenHash 为本次新发 Agent 令牌的哈希（明文只在注册响应出现一次）；同码并发注册由单写通道
// 串行化保证：后到者见到 status='used' 拒绝。同主机重发码=轮换：覆盖 token/machine，last_seq 归零。
func (d *DB) AgentRegister(codeHash, tokenHash, machineID, agentVersion, bootID string, protoMin, protoMax int, tsRecv int64) (agentID, hostID int64, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		var codeID, cHostID, expiresAt int64
		var status string
		var usedAt sql.NullInt64
		err := tx.QueryRow(`SELECT id,host_id,expires_at,status,used_at FROM agent_registration_codes WHERE code_hash=?`, codeHash).
			Scan(&codeID, &cHostID, &expiresAt, &status, &usedAt)
		if err == sql.ErrNoRows {
			return ErrRegCodeInvalid
		}
		if err != nil {
			return err
		}
		switch {
		case status == model.RegCodeUsed || usedAt.Valid:
			return ErrRegCodeUsed
		case status == model.RegCodeRevoked:
			return ErrRegCodeInvalid
		case tsRecv > expiresAt:
			_ = markRegCode(tx, codeID, model.RegCodeExpired)
			return ErrRegCodeExpired
		}
		if _, err := tx.Exec(`UPDATE agent_registration_codes SET status='used',used_at=? WHERE id=?`, tsRecv, codeID); err != nil {
			return err
		}
		capJSON, _ := json.Marshal(map[string]int{"proto_min": protoMin, "proto_max": protoMax})
		var existing int64
		err = tx.QueryRow(`SELECT id FROM agents WHERE host_id=?`, cHostID).Scan(&existing)
		switch {
		case err == sql.ErrNoRows:
			res, ierr := tx.Exec(`INSERT INTO agents(host_id,agent_version,token_hash,machine_id,status,boot_id,last_seq,last_seen_at,capabilities,registered_at,created_at,updated_at)
			    VALUES(?,?,?,?,'online',?,0,?,?,?,?,?)`,
				cHostID, agentVersion, tokenHash, machineID, bootID, tsRecv, string(capJSON), tsRecv, tsRecv, tsRecv, tsRecv)
			if ierr != nil {
				return ierr
			}
			agentID, _ = res.LastInsertId()
		case err != nil:
			return err
		default:
			agentID = existing
			if _, ierr := tx.Exec(`UPDATE agents SET agent_version=?,token_hash=?,machine_id=?,status='online',boot_id=?,last_seq=0,last_seen_at=?,capabilities=?,registered_at=COALESCE(registered_at,?),updated_at=? WHERE id=?`,
				agentVersion, tokenHash, machineID, bootID, tsRecv, string(capJSON), tsRecv, tsRecv, agentID); ierr != nil {
				return ierr
			}
		}
		if _, err := tx.Exec(`UPDATE agent_registration_codes SET used_agent_id=? WHERE id=?`, agentID, codeID); err != nil {
			return err
		}
		hostID = cHostID
		return insertAgentEvent(tx, agentID, hostID, fmt.Sprintf("sys-registered-%d-%d", agentID, tsRecv),
			model.AgentEventRegistered, "", map[string]any{"machine_id": machineID, "agent_version": agentVersion}, 0, nil, tsRecv)
	})
	return agentID, hostID, err
}

// AgentAuth 按 agent_id 载入认证判定所需行（token 明文不入库；比对在 api 层常数时间完成）。
func (d *DB) AgentAuth(agentID int64) (*AgentAuthState, error) {
	row := d.QueryRow(`SELECT id,host_id,COALESCE(token_hash,''),COALESCE(machine_id,''),status,COALESCE(last_seq,0),COALESCE(last_seen_at,0) FROM agents WHERE id=?`, agentID)
	var a AgentAuthState
	err := row.Scan(&a.ID, &a.HostID, &a.TokenHash, &a.MachineID, &a.Status, &a.LastSeq, &a.LastSeen)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// AgentHeartbeat 心跳落库：seq 去重（含计数回退接受窗）+ agents 行更新 + 失联恢复事件，单事务。
func (d *DB) AgentHeartbeat(m AgentUplinkMeta, self AgentSelfStats) (dedup bool, ackedSeq int64, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		var hostID, lastSeq, lastSeen int64
		var status string
		if err := tx.QueryRow(`SELECT host_id,COALESCE(last_seq,0),COALESCE(last_seen_at,0),status FROM agents WHERE id=?`, m.AgentID).Scan(&hostID, &lastSeq, &lastSeen, &status); err != nil {
			return err
		}
		ackedSeq = lastSeq
		if m.Seq <= lastSeq {
			return seqResetOrDedup(tx, m, hostID, lastSeq, lastSeen, func() error {
				_, e := tx.Exec(`UPDATE agents SET last_seq=?,last_seen_at=?,status='online',boot_id=CASE WHEN ?<>'' THEN ? ELSE boot_id END,updated_at=? WHERE id=?`,
					m.Seq, m.TsRecv, m.BootID, m.BootID, m.TsRecv, m.AgentID)
				return e
			}, &ackedSeq, &dedup)
		}
		if _, err := tx.Exec(`UPDATE agents SET last_seq=?,last_seen_at=?,status='online',
		      boot_id=CASE WHEN ?<>'' THEN ? ELSE boot_id END,
		      agent_version=COALESCE(?,agent_version),
		      self_cpu_pct=?,self_mem_bytes=?,dropped_count=?,updated_at=? WHERE id=?`,
			m.Seq, m.TsRecv, m.BootID, m.BootID, self.AgentVersion,
			self.SelfCPUPct, self.SelfMemBytes, self.DroppedCount, m.TsRecv, m.AgentID); err != nil {
			return err
		}
		ackedSeq = m.Seq
		if status == model.AgentOffline {
			return insertAgentEvent(tx, m.AgentID, hostID, fmt.Sprintf("sys-agent_recovered-%d-%d", m.AgentID, m.TsRecv),
				model.AgentEventRecovered, "", map[string]any{"seq": m.Seq}, m.Seq, m.TSAgent, m.TsRecv)
		}
		return nil
	})
	return dedup, ackedSeq, err
}

// AgentRecordReports 全量快照落库（快照语义：只记最新事实，逐实例一行 component_status_observations
// source=agent_local；health_state 恒 NULL——Agent 禁自合成健康结论，合成归平台四源）。
func (d *DB) AgentRecordReports(m AgentUplinkMeta, insts []AgentObsIn) (dedup bool, ackedSeq int64, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		var hostID, lastSeq, lastSeen int64
		var status string
		if err := tx.QueryRow(`SELECT host_id,COALESCE(last_seq,0),COALESCE(last_seen_at,0),status FROM agents WHERE id=?`, m.AgentID).Scan(&hostID, &lastSeq, &lastSeen, &status); err != nil {
			return err
		}
		ackedSeq = lastSeq
		if m.Seq <= lastSeq {
			return seqResetOrDedup(tx, m, hostID, lastSeq, lastSeen, func() error {
				_, e := tx.Exec(`UPDATE agents SET last_seq=?,last_seen_at=?,last_report_at=?,updated_at=? WHERE id=?`,
					m.Seq, m.TsRecv, m.TsRecv, m.TsRecv, m.AgentID)
				return e
			}, &ackedSeq, &dedup)
		}
		if _, err := tx.Exec(`UPDATE agents SET last_seq=?,last_seen_at=?,last_report_at=?,boot_id=CASE WHEN ?<>'' THEN ? ELSE boot_id END,updated_at=? WHERE id=?`,
			m.Seq, m.TsRecv, m.TsRecv, m.BootID, m.BootID, m.TsRecv, m.AgentID); err != nil {
			return err
		}
		ackedSeq = m.Seq
		if status == model.AgentOffline {
			if err := insertAgentEvent(tx, m.AgentID, hostID, fmt.Sprintf("sys-agent_recovered-%d-%d", m.AgentID, m.TsRecv),
				model.AgentEventRecovered, "", map[string]any{"seq": m.Seq, "via": "reports"}, m.Seq, m.TSAgent, m.TsRecv); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE agents SET status='online' WHERE id=?`, m.AgentID); err != nil {
				return err
			}
		}
		for _, in := range insts {
			instID, err := matchInstanceID(tx, hostID, in.InstanceKey)
			if err != nil {
				return err
			}
			var rowSeq int64
			if err := tx.QueryRow(`SELECT COALESCE(MAX(seq),0)+1 FROM component_status_observations WHERE host_id=? AND instance_id IS ?`, hostID, nullInt64(instID)).Scan(&rowSeq); err != nil {
				return err
			}
			hashes := []byte("[]")
			if in.ConfigFiles != nil {
				if hashes, err = json.Marshal(in.ConfigFiles); err != nil {
					return fmt.Errorf("config_hashes 编码失败: %w", err)
				}
			}
			if _, err := tx.Exec(`INSERT INTO component_status_observations(host_id,instance_id,instance_key,source,process_state,port_state,version_observed,pid,started_at,restart_count,cpu_pct,mem_bytes,config_hashes,ts_agent,ts_recv,seq,created_at)
			    VALUES(?,?,?,'agent_local',?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				hostID, nullInt64(instID), in.InstanceKey, in.ProcessState, in.PortState, in.VersionObserved,
				in.PID, in.StartedAt, in.RestartCount, in.CPUPct, in.MemBytes, string(hashes),
				m.TSAgent, m.TsRecv, rowSeq, m.TsRecv); err != nil {
				return err
			}
		}
		return nil
	})
	return dedup, ackedSeq, err
}

// AgentRecordEvents 增量事件落库（审计语义；(agent_id,event_uid) 幂等——重传不重计；
// seq 仍走同通道去重与单调推进）。
func (d *DB) AgentRecordEvents(m AgentUplinkMeta, evs []AgentEventIn) (dedup bool, inserted int, ackedSeq int64, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		var hostID, lastSeq, lastSeen int64
		var status string
		if err := tx.QueryRow(`SELECT host_id,COALESCE(last_seq,0),COALESCE(last_seen_at,0),status FROM agents WHERE id=?`, m.AgentID).Scan(&hostID, &lastSeq, &lastSeen, &status); err != nil {
			return err
		}
		ackedSeq = lastSeq
		if m.Seq <= lastSeq {
			return seqResetOrDedup(tx, m, hostID, lastSeq, lastSeen, func() error {
				_, e := tx.Exec(`UPDATE agents SET last_seq=?,last_seen_at=?,updated_at=? WHERE id=?`, m.Seq, m.TsRecv, m.TsRecv, m.AgentID)
				return e
			}, &ackedSeq, &dedup)
		}
		if _, err := tx.Exec(`UPDATE agents SET last_seq=?,last_seen_at=?,boot_id=CASE WHEN ?<>'' THEN ? ELSE boot_id END,updated_at=? WHERE id=?`,
			m.Seq, m.TsRecv, m.BootID, m.BootID, m.TsRecv, m.AgentID); err != nil {
			return err
		}
		ackedSeq = m.Seq
		if status == model.AgentOffline {
			if err := insertAgentEvent(tx, m.AgentID, hostID, fmt.Sprintf("sys-agent_recovered-%d-%d", m.AgentID, m.TsRecv),
				model.AgentEventRecovered, "", map[string]any{"seq": m.Seq, "via": "events"}, m.Seq, m.TSAgent, m.TsRecv); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE agents SET status='online' WHERE id=?`, m.AgentID); err != nil {
				return err
			}
		}
		for _, ev := range evs {
			res, ierr := tx.Exec(`INSERT OR IGNORE INTO agent_events(agent_id,host_id,event_uid,kind,instance_key,detail,seq,ts_agent,ts_recv,created_at)
			    VALUES(?,?,?,?,?,?,?,?,?,?)`, m.AgentID, hostID, ev.EventUID, ev.Kind, ev.InstanceKey, jsonOrNull(ev.Detail), m.Seq, ev.TSAgent, m.TsRecv, m.TsRecv)
			if ierr != nil {
				return ierr
			}
			if n, _ := res.RowsAffected(); n > 0 {
				inserted++
			}
		}
		return nil
	})
	return dedup, inserted, ackedSeq, err
}

// AgentSweepOffline 失联翻转：online 且 last_seen_at 早于 cutoff 的 agent 行置 offline 并落 agent_lost 事件
// （DESIGN §13.3：超 3 个心跳周期判失联；观测按缺失处理——Agent 永不是任何状态的唯一来源）。
func (d *DB) AgentSweepOffline(cutoff, ts int64) (int, error) {
	flipped := 0
	err := d.Write(func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id,COALESCE(last_seq,0) FROM agents WHERE status='online' AND last_seen_at IS NOT NULL AND last_seen_at<?`, cutoff)
		if err != nil {
			return err
		}
		type lost struct {
			id  int64
			seq int64
		}
		var doomed []lost
		for rows.Next() {
			var l lost
			if err := rows.Scan(&l.id, &l.seq); err != nil {
				rows.Close()
				return err
			}
			doomed = append(doomed, l)
		}
		rows.Close()
		for _, l := range doomed {
			if _, err := tx.Exec(`UPDATE agents SET status='offline',updated_at=? WHERE id=? AND status='online'`, ts, l.id); err != nil {
				return err
			}
			if err := insertAgentEvent(tx, l.id, 0, fmt.Sprintf("sys-agent_lost-%d-%d", l.id, ts),
				model.AgentEventLost, "", map[string]any{"last_seq": l.seq}, l.seq, nil, ts); err != nil {
				return err
			}
			flipped++
		}
		return nil
	})
	return flipped, err
}

// LastAgentLocalObservationAt 该主机最近一条 agent_local 观测的 ts_recv（0=从未上报）。
// want_full_report 判定依据：缺失或超时陈旧即要求 Agent 下轮先报全量收敛（断连恢复先报全量）。
func (d *DB) LastAgentLocalObservationAt(hostID int64) (int64, error) {
	var last sql.NullInt64
	err := d.QueryRow(`SELECT MAX(ts_recv) FROM component_status_observations WHERE host_id=? AND source='agent_local'`, hostID).Scan(&last)
	if err != nil {
		return 0, err
	}
	if !last.Valid {
		return 0, nil
	}
	return last.Int64, nil
}

// RecordClockSkewEvent 时钟偏差超限事件（按小时桶去重：同一偏差方向每小时至多一条，防 30s 心跳刷屏）。
func (d *DB) RecordClockSkewEvent(agentID int64, skewMs int64, ts int64) error {
	sign := "ahead"
	if skewMs < 0 {
		sign = "behind"
	}
	bucket := ts / 3_600_000
	return d.Write(func(tx *sql.Tx) error {
		return insertAgentEvent(tx, agentID, 0, fmt.Sprintf("sys-clock_skew-%d-%s-%d", agentID, sign, bucket),
			model.AgentEventClockSkew, "", map[string]any{"skew_ms": skewMs, "threshold_ms": model.AgentClockSkewWarnMs}, 0, nil, ts)
	})
}

// RecordReboundEvent 同 token 换 machine-id：拒绝并告警（DESIGN §3.2 token_hash 注记）。
func (d *DB) RecordReboundEvent(agentID int64, claimed, stored string, ts int64) error {
	return d.Write(func(tx *sql.Tx) error {
		return insertAgentEvent(tx, agentID, 0, fmt.Sprintf("sys-agent_rebound-%d-%d", agentID, ts),
			model.AgentEventRebound, "", map[string]any{"claimed_machine_id": claimed, "stored_machine_id": stored}, 0, nil, ts)
	})
}

// ---- 事务内工具 ----

// seqResetOrDedup 序号回退的两分支：超接受窗=计数器重置（更新行+seq_reset 事件）；否则纯去重跳过。
func seqResetOrDedup(tx *sql.Tx, m AgentUplinkMeta, hostID, lastSeq, lastSeen int64, apply func() error, acked *int64, dedup *bool) error {
	if m.SentAt-lastSeen > seqResetAfterMs {
		if err := apply(); err != nil {
			return err
		}
		*acked = m.Seq
		return insertAgentEvent(tx, m.AgentID, hostID, fmt.Sprintf("sys-seq_reset-%d-%d", m.AgentID, m.TsRecv),
			model.AgentEventSeqReset, "", map[string]any{"seq": m.Seq, "prev": lastSeq}, m.Seq, m.TSAgent, m.TsRecv)
	}
	*dedup = true
	return nil
}

func insertAgentEvent(tx *sql.Tx, agentID, hostID int64, uid, kind, instanceKey string, detail any, seq int64, tsAgent *int64, tsRecv int64) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO agent_events(agent_id,host_id,event_uid,kind,instance_key,detail,seq,ts_agent,ts_recv,created_at)
	    VALUES(?,?,?,?,?,?,?,?,?,?)`, agentID, hostID, uid, kind, instanceKey, jsonOrNull(detail), seq, tsAgent, tsRecv, tsRecv)
	return err
}

// matchInstanceID Agent 侧实例键 → 平台受管实例（先 unit_name 精确、后 container_name；无匹配 nil 如实）。
func matchInstanceID(tx *sql.Tx, hostID int64, key string) (*int64, error) {
	if key == "" {
		return nil, nil
	}
	var id int64
	err := tx.QueryRow(`SELECT id FROM component_instances WHERE host_id=? AND unit_name=? LIMIT 1`, hostID, key).Scan(&id)
	if err == nil {
		return &id, nil
	}
	if err != sql.ErrNoRows {
		return nil, err
	}
	err = tx.QueryRow(`SELECT id FROM component_instances WHERE host_id=? AND container_name=? LIMIT 1`, hostID, key).Scan(&id)
	if err == nil {
		return &id, nil
	}
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return nil, err
}

func markRegCode(tx *sql.Tx, id int64, status string) error {
	_, err := tx.Exec(`UPDATE agent_registration_codes SET status=? WHERE id=?`, status, id)
	return err
}

func nullInt64(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func jsonOrNull(v any) any {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return string(b)
}
