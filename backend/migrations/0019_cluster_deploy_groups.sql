-- 0019_cluster_deploy_groups.sql —— 缺口 M-03（第七轮四席复审阻断缺口）点亮：集群部署模板层。
-- 口径锚定（任务书 CLUSTER-TEMPLATE-PACKAGE ①）：
--   在既有部署方案模板（0018_deploy_plan_templates）之上加集群档位——模板只存参数与拓扑：
--   节点清单、分片数、副本因子（-replicationFactor 在 vminsert 侧定）、角色分配（insert/select/storage）；
--   两档预置（3 节点混布 rf=2 起步 / 分层专职）为参数预填，不另立档位实体。
--   凭据零入模板：节点只挂 host_id 引用（主机资产），零 SSH 材料、零口令。
-- 组账（cluster_deploy_groups）：按组生成→整组下发→集群级终判的可追溯账面（②③④承载）。
--   status 词表：planning（规划中，未下发）| failed_planning（任一节点计划生成失败，整组不下发——
--   失败原因随组落账）| dispatched（整组已建单下发，order_ids 在账）| verdict_green /
--   verdict_nongreen（集群级终判结论；未知不涂绿）。verdict JSON 为终判证据（三条件逐项+逐节点探针）。
-- 边界登记：不新增部署通道（逐节点订单复用既有 install 订单链与 SSH 下发链/指纹闸）；
--   不做数据自动再平衡（④扩容标注随组与确认环节显式落账）；rollback 红线零触碰。

-- 升级护栏（解法）：0018 在 V-A 集成期顺号改名，先行库可能已把旧 0018 记为已应用、
-- 而 deploy_plan_templates 实际未建——本迁移先按 0018 原文幂等补建基表（健康库上
-- 为无操作），再执行下方 ALTER，避免老库升级在此步断裂。
CREATE TABLE IF NOT EXISTS deploy_plan_templates (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  plan_skeleton TEXT,
  step_manifest TEXT,
  version INTEGER NOT NULL DEFAULT 1,
  enabled INTEGER NOT NULL DEFAULT 0,
  description TEXT,
  created_by INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  deleted_at INTEGER
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_dpt_name_ver ON deploy_plan_templates(name, version) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_dpt_name ON deploy_plan_templates(name);

ALTER TABLE deploy_plan_templates ADD COLUMN cluster_spec TEXT;

CREATE TABLE IF NOT EXISTS cluster_deploy_groups (
  id INTEGER PRIMARY KEY,
  template_id INTEGER NOT NULL,               -- deploy_plan_templates.id（集群档位模板）
  template_name TEXT NOT NULL,                -- 下发时点模板名（快照）
  template_version INTEGER NOT NULL,          -- 下发时点模板版本（快照）
  tier TEXT NOT NULL,                         -- 档位 kind：mixed（混布）| tiered（分层专职）
  spec_snapshot TEXT NOT NULL,                -- 下发时点集群档位快照 JSON（节点/分片/副本/角色拓扑）
  order_ids TEXT,                             -- JSON 数组：逐节点 deploy_orders.id（整组原子建单）
  status TEXT NOT NULL DEFAULT 'planning',    -- planning|failed_planning|dispatched|verdict_green|verdict_nongreen
  failure_detail TEXT,                        -- failed_planning 时的逐节点失败原因（进订单事件）
  verdict TEXT,                               -- 终判 JSON（三条件逐项+逐节点探针回执；可查可追溯）
  scale_note TEXT,                            -- ④扩容标注随组落账
  created_by INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_cdg_template ON cluster_deploy_groups(template_id);
CREATE INDEX IF NOT EXISTS idx_cdg_status ON cluster_deploy_groups(status);
