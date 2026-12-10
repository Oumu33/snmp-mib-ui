-- 0036 ——  集群整群滚动升级：滚动状态落组行（JSON）。
-- upgrade_state：{status,direction,target_version,nodes,current,order_ids,
-- pre_versions,stop_reason,started_at,finished_at}；空=从未整群升级。
ALTER TABLE cluster_deploy_groups ADD COLUMN upgrade_state TEXT;
