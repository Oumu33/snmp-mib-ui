-- 0013_mib_module.sql —— MIB 模块页落地（change-017 定版 3/4/5；task-fix-mibmodule）：
--   ① mib_scan_roots 扫描根登记表（白名单登记制：绝对路径、仅 admin 登记、启停、最近扫描时刻）
--   ② mib_files 文件行表（包下逐文件：sha256/parse_status/error_detail/来源登记——L3 文件层）
--   ③ mib_packages 加五列（enabled 启停 / origin 来源 / brand_key 归一品牌键 / folder_path 受管库版本目录 /
--      content_hash 整包内容哈希）；唯一键 (brand_key, name, version)——同键内容变更出新版本行，
--      跨品牌同名不合并不覆盖（change-017 定版 3）。
-- 品牌不建实体表（change-017 定版 2）：受控字典在代码内（miblib.branddict），brand_key 归一落列；
-- 标准兜底 standard、归一不了进 unclassified 显形。

CREATE TABLE IF NOT EXISTS mib_scan_roots (
  id INTEGER PRIMARY KEY,
  path TEXT NOT NULL UNIQUE,               -- 登记时 filepath.Abs+EvalSymlinks 规范化的绝对路径（登记后只读扫描）
  label TEXT NOT NULL,                     -- 人类可读登记名
  enabled INTEGER NOT NULL DEFAULT 1,      -- 启停（停用后扫描任务拒绝跑，登记保留）
  registered_by INTEGER,                   -- 登记人（仅 admin 可登记）
  last_scan_at INTEGER,                    -- 最近一次扫描任务完成时刻（毫秒）
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS mib_files (
  id INTEGER PRIMARY KEY,
  package_id INTEGER NOT NULL REFERENCES mib_packages(id),
  file_name TEXT NOT NULL,                 -- 受管库内文件名（<MODULE>.<ext> 或 zip 内原名留痕）
  module_name TEXT,                        -- 语法解析出的模块名（语法未过为 NULL）
  sha256 TEXT NOT NULL,                    -- 文件内容哈希（64 位小写 hex；manifest 逐文件一致对账）
  size_bytes INTEGER NOT NULL,
  parse_status TEXT NOT NULL,              -- verified|failed（三项编译校验按文件粒度落点）
  error_detail TEXT,                       -- 失败明细 JSON（CompileError[]：文件/行/缺哪个 IMPORTS/哪个 TC）
  origin_path TEXT,                        -- 来源登记（扫描根内原路径 / zip 名+条目路径；受管拷贝后原路径只作登记）
  created_at INTEGER NOT NULL,
  UNIQUE(package_id, file_name)
);
CREATE INDEX IF NOT EXISTS idx_mib_files_pkg ON mib_files(package_id);

ALTER TABLE mib_packages ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1;    -- PATCH 启停（停用对 OID 树与生成引擎不可见）
ALTER TABLE mib_packages ADD COLUMN origin TEXT NOT NULL DEFAULT 'upload'; -- upload|scan|preset（zip 上传也算 upload）
ALTER TABLE mib_packages ADD COLUMN brand_key TEXT NOT NULL DEFAULT 'unclassified'; -- 受控字典归一键（standard/unclassified 兜底）
ALTER TABLE mib_packages ADD COLUMN folder_path TEXT;   -- 受管库版本目录（library/<品牌slug>/<包名>@<版本>；入库即冻结）
ALTER TABLE mib_packages ADD COLUMN content_hash TEXT;  -- 整包 SHA-256（manifest.json 内 package_sha256 同一口径）

-- 包唯一键（change-017 定版 3）：同键同内容拒绝重复入库（幂等跳过）；同键不同内容出新版本行
-- （版本号追加 -r<n>）；跨品牌同名各归各键，不自动合并、不覆盖。
CREATE UNIQUE INDEX IF NOT EXISTS idx_mib_pkg_key
  ON mib_packages(brand_key, name, IFNULL(version, ''));
