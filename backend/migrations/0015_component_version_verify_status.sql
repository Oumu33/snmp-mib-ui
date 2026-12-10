-- 0015 —— 版本行逐行验态（返工书 12；task-fix-versionrows）
-- component_versions 增列 verify_status：该版本行的三方验态结论——版本号与 upstream release
-- tag 存在性、资产文件名、落库 sha256 与官方资产实算值三者一致方可置 verified；
-- 词表先例：oid_selections.verify_status（0002，verified|pending 同型状态列）。
--   verified       三对证据在案（tag/资产名/sha256 实算一致；证据=内部台账）
--   pending_verify 未验或验不过（上游无此版/资产缺失/校验不符——逐行注记原因，禁整表批量翻转）
-- 缺省 pending_verify：未验的行不冒充已验（SPEC 状态未知不涂绿同尺）。
ALTER TABLE component_versions ADD COLUMN verify_status TEXT NOT NULL DEFAULT 'pending_verify';
