-- 0018_deploy_plan_templates.sql —— 缺口批二 A3 点亮：deploy_plan_templates 引用启用（变量账 job_template 联动的数据底座）
-- §3.9「设计预留草案」转正式（启用时以编号迁移另加纪律；先例=0005 mib_firmware_baselines 转正同款）。
-- 口径来源（逐条锚定，禁越界扩字段）：
--   B23 部署方案模板版本化（SPEC 135）：部署组合存为带版本的方案模板；模板不含凭据明文；版本字段先行。
--   DESIGN 014.1 作业模板（禁新表族）：在 deploy_plan_templates 一族上扩展，禁另立 job_templates 新表族；
--     扩展字段口径 plan_skeleton（组件×版本×目标选择器的计划骨架 JSON，生成订单时展开为 targets/steps 矩阵）、
--     step_manifest（步骤编排——只许部署引擎既有步骤原语的结构化字段，与 Agent 订单 action 六值同纪律（§13.4），
--     禁自由 shell 文本）。
-- 边界登记：本迁移只落登记账（表+索引）；计划生成/骨架展开/step_manifest 深度字段级 schema 校验
--   属消费工作包（WP-02 计划生成、WP-04 执行面、B23 二期实现），本线一行不实现。

CREATE TABLE IF NOT EXISTS deploy_plan_templates (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,                          -- 方案模板名（同名多版本共存在账，name+version 唯一）
  plan_skeleton TEXT,                          -- 计划骨架 JSON（组件×版本×目标选择器；014.1 扩展字段；展开归计划生成面）
  step_manifest TEXT,                          -- 步骤编排 JSON（action 六值：write_file|service_action|run_validate|http_probe|sleep|capture_hash；
                                               -- 参数只许结构化字段，禁自由 shell 文本——§13.4 同纪律，repo 层登记闸校验）
  version INTEGER NOT NULL DEFAULT 1,          -- B23 版本字段先行：同名版本单调递增（首版=1）
  enabled INTEGER NOT NULL DEFAULT 0,          -- 登记状态位：默认 0；只改登记状态，本位零运行时行为挂载
  description TEXT,
  created_by INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  deleted_at INTEGER
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_dpt_name_ver ON deploy_plan_templates(name, version) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_dpt_name ON deploy_plan_templates(name);
