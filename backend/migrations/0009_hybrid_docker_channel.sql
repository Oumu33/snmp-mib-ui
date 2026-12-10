-- 0009_hybrid_docker_channel.sql —— 混合部署线（2026-11-01）：
-- component_versions 增列 image_digest_oci = 镜像 manifest 摘要锁定（OCI registry 形态
-- sha256:<64hex>，即 docker pull 时 RepoDigests 记录的值）。与既有 image_digest（实部署制品
-- sha256，本机靶机 local_file 形态对账值）并存：systemd 通道产物对账用后者，docker 通道
-- compose `image: <ref>@sha256:<oci>` 锁定用前者。空串=该版本未锁定镜像摘要——docker 通道
-- 建单闸拒绝（无锁定镜像不许部署，不编造）。
ALTER TABLE component_versions ADD COLUMN image_digest_oci TEXT NOT NULL DEFAULT '';
