-- 0033 ——  vmauth 认证贯通：关联行直挂凭据兜底 + 集群组读写分用户凭据。
-- 两列全可空，NULL = 旧行为（关联凭据只经目标数据源解析；组只有单一 vmauth 凭据），零回归。
--   component_links.credential_id          关联行直挂凭据（无数据源可依时的兜底事实源；
--                                          渲染解析序：行直挂 > 目标数据源凭据）。
--   cluster_deploy_groups.auth_read_credential_id  集群组只读（/select）凭据；
--                                          auth_credential_id 保持写入（/insert）凭据语义。
ALTER TABLE component_links ADD COLUMN credential_id INTEGER;
ALTER TABLE cluster_deploy_groups ADD COLUMN auth_read_credential_id INTEGER;
