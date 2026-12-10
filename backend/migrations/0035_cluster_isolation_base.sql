-- 0035 ——  集群按组隔离：组隔离基落组行。
-- isolation_base=0：存量组与第一组（现行端口/目录/命名原样，零迁移）；
-- 新组建组时自动领下一个基（MAX+1），端口偏移=基×100、落位 slug 带 -g<基>。
ALTER TABLE cluster_deploy_groups ADD COLUMN isolation_base INTEGER NOT NULL DEFAULT 0;
