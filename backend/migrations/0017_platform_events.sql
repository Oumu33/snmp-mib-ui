-- 0017_platform_events.sql —— 站内事件中心（SPEC B17）事件表点亮（task-h3-events）。
-- 结构演进循 §3.0 迁移纪律：不回改既有迁移，以编号迁移补齐。
--
-- 口径（B17 定版）：部署失败、备份失败、健康转红等「平台事件」统一落本表，供
-- GET /api/events 读侧筛选/分页；与 B7 外发渠道（邮件/Webhook）分工——本表是站内
-- 事实源，外发是投递面。与下列同名异物严格分开、不许混称：
--   - agent_events（WP-05 Agent 增量补报，Agent 侧观测的审计留痕）；
--   - task_events（B4 任务 SSE 进度流，单任务作用域）；
--   - SNMP Trap（B42：一期不进判定链、不落本表）。
--
-- 产生方接线现状（如实登记）：本迁移只落表与读侧；部署引擎/备份服务/健康合成
-- 尚未向本表写事件（产生方接线归各产生方批次），在此之前表为空、读侧如实空态。
-- 标已读：read_at 列先行（NULL=未读）；标已读写端点不在占位清单内，本批次不自创
-- 端点，待契约定版登记后另行点亮。

CREATE TABLE IF NOT EXISTS platform_events (
  id INTEGER PRIMARY KEY,
  kind TEXT NOT NULL,                        -- 事件类型（产生方登记，如 deploy_failed/backup_failed/health_red/agent_offline）
  severity TEXT NOT NULL,                    -- info|warn|error（与 platform_logs 级别口径一致）
  title TEXT NOT NULL,                       -- 事件摘要（一行，人读）
  detail TEXT,                               -- 详情（文本或 JSON，产生方口径；可空）
  source TEXT,                               -- 产生方模块（deploy/backup/health/agent/system；可空）
  ref_type TEXT,                             -- 关联对象类型（deploy_order/platform_backup/host/component_instance；可空）
  ref_id INTEGER,                            -- 关联对象 id（可空）
  read_at INTEGER,                           -- NULL=未读；非空=标已读时刻（ms epoch）
  created_at INTEGER NOT NULL                -- 事件时刻（ms epoch）
);
CREATE INDEX IF NOT EXISTS idx_platform_events_created ON platform_events(created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_platform_events_kind ON platform_events(kind, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_platform_events_unread ON platform_events(read_at, created_at DESC);
