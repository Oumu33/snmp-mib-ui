-- 0022_credential_rotation.sql —— 凭据状态化轮换（SPEC 6.1.2 第 4 条「轮换顺序写死」流程状态化）。
-- 背景：此前轮换只有「改档即生效」的档案侧终点（UpdateCredential），没有流程状态：
-- 谁在轮换、实测过没有、旧值还能不能回退，全靠人脑记账，单边先改必断采的风险无闸。
-- 本表把四步落成状态机：发起（新值草稿 pending_test）→ 实测（复用 credcheck 巡检，
-- 通过才进 tested）→ 切换生效（旧值快照转 retiring、保留 24h 回退窗口）→ 确认删旧
-- （completed 时清空旧值快照）。硬门在 repo 层：非 tested 不许切换、窗口外不许回退。
-- 红线（6.1.2.3/13.2）：新旧 secret 只存 AES-GCM 密文（*_enc），出参只给掩码
-- （*_fingerprint 列存掩码，与 credentials.secret_fingerprint 同口径）；实测明细
-- test_detail 只记目标与分类，永不记值。

CREATE TABLE IF NOT EXISTS credential_rotations (
  id INTEGER PRIMARY KEY,
  credential_id INTEGER NOT NULL REFERENCES credentials(id),
  status TEXT NOT NULL,                            -- pending_test|test_failed|tested|switched|completed|rolled_back|cancelled
  new_secret_enc BLOB,                             -- 新值密文（草稿期/生效后留档；回退或取消后清空）
  new_secret_fingerprint TEXT NOT NULL DEFAULT '', -- 新值掩码（出参用）
  new_v3_json TEXT NOT NULL DEFAULT '',            -- 新 v3 参数覆盖 JSON（键缺失=沿用档案现值；口令槽位载荷在 new_secret_enc）
  old_secret_enc BLOB,                             -- 切换时快照的旧值密文（retiring）；completed 后清空=删旧
  old_secret_fingerprint TEXT NOT NULL DEFAULT '', -- 旧值掩码（切换前为空）
  old_v3_json TEXT NOT NULL DEFAULT '',            -- 切换时快照的旧 v3 参数 JSON（回退恢复用）
  test_result TEXT,                                -- 最近一次实测最差分类（6.1.2.5 四分类：ok|auth_failed|timeout_unreachable|view_no_data）
  test_detail TEXT NOT NULL DEFAULT '',            -- 实测明细 JSON（目标+分类+耗时，永不记值）
  tested_at INTEGER,                               -- 最近一次实测时刻（epoch ms）
  switched_at INTEGER,                             -- 切换生效时刻
  rollback_deadline INTEGER,                       -- 回退窗口截止（switched_at + 24h 设计值）
  completed_at INTEGER,                            -- 确认删旧时刻
  created_by TEXT NOT NULL DEFAULT '',             -- 发起人（用户名）
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_credential_rotations_cred ON credential_rotations(credential_id, id);
