-- 0005_mib_firmware_baselines.sql —— MIB—固件基线登记表（DESIGN §3.3 末「设计预留草案」转正式，WP-03 启用编号迁移；SPEC 6.2.4）
-- 两列记账：文档核对列（doc_evidence，来源=厂商发布的 MIB 版本说明，逐条标出处）与实测列
-- （measured_evidence，真机 walk 留底回填）——实测列没核过的留空并标「待真机回填」（measured_filled=0），
-- 不许拿文档列冒充实测列。设备固件升级触发对应关系复核提醒（消费面归 T7/T9）。

CREATE TABLE IF NOT EXISTS mib_firmware_baselines (
  id INTEGER PRIMARY KEY,
  vendor TEXT NOT NULL,                        -- 厂商（据 sysObjectID 企业号段判定口径，6.1.1）
  model TEXT NOT NULL,                         -- 型号
  firmware_range TEXT,                         -- 适用固件范围（可空=不限）
  mib_package_id INTEGER REFERENCES mib_packages(id), -- MIB 包版本引用（包升级生成新版本时触发引用复核提示，6.2.2.3）
  source_level TEXT NOT NULL DEFAULT 'doc',    -- doc|measured（登记时点最高证据等级：文档核对/真机实测）
  doc_evidence TEXT,                           -- 文档核对列：出处原文引用（MIB 版本说明文件与行/链接），未核留空
  measured_evidence TEXT,                      -- 实测列：真机 walk 留底引用（原始输出/留底文件），未核留空标待回填
  measured_filled INTEGER NOT NULL DEFAULT 0,  -- 0=实测列未核（待真机回填）；禁拿文档列冒充实测列
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mfb_model ON mib_firmware_baselines(vendor, model, firmware_range);
