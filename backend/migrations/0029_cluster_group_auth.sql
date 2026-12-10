-- 0029_cluster_group_auth.sql —— 集群方案 B（2026-11-25 用户定版）：集群组携 vmauth
-- 入口凭据引用（凭据本体进凭据库加密落存，组账只记 credential_id——凭据零入
-- 模板/组账口径不变）；组状态新增 rolled_back（整群回滚落点，TEXT 列无枚举约束，
-- 状态值在 model 层登记）。
ALTER TABLE cluster_deploy_groups ADD COLUMN auth_credential_id INTEGER;
