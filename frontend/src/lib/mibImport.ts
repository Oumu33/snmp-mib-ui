// MIB 库批量导入纯逻辑：区分 .zip 品牌包与散 MIB 文件、派生安全包名、格式化编译/隔离原因与进度汇总。
// 前端自写的兜底/汇总文案走字典键（mi.*）经 libT 取词（ 面6；渲染/调用期求值，不落模块顶层常量）。
import type { MibCompileReport, MibIngestOutcome, MibPackageOut } from '../api/client';
import { libT } from '../i18n/libt.ts';

export type MibImportKind = 'zip' | 'mib_file';
export type MibImportItemStatus = 'pending' | 'uploading' | 'success' | 'skipped' | 'failed';

export interface MibImportResultItem {
  id: string;
  fileName: string;
  fileSize: number;
  kind: MibImportKind;
  status: MibImportItemStatus;
  packageId?: number;
  packageName?: string;
  brandKey?: string;
  oidCount?: number;
  reason?: string;
}

export function isZipFileName(fileName: string): boolean {
  return fileName.trim().toLowerCase().endsWith('.zip');
}

export function deriveLoosePackageName(fileName: string, overrideName?: string, totalCount = 1): string {
  const trimmedOverride = (overrideName ?? '').trim();
  if (trimmedOverride && totalCount <= 1) {
    return trimmedOverride;
  }
  const base = fileName.trim().split(/[\\/]/).pop() ?? fileName.trim();
  const stripped = base.replace(/\.[^.]+$/, '').trim();
  return stripped || base || 'mib-pkg';
}

export function deriveLooseVendor(brandInput: string): string {
  return brandInput.trim() || 'unclassified';
}

export function formatMibCompileFailure(report?: MibCompileReport | null, fallback?: string): string {
  const errs = report?.errors;
  if (errs && errs.length > 0) {
    const first = errs[0];
    const loc = `${first.file}${first.line > 0 ? `:${first.line}` : ''}`;
    const sym = first.symbol ? libT('mi.compile.symbol', { s: first.symbol }) : '';
    const extra = errs.length > 1 ? libT('mi.compile.more', { n: errs.length }) : '';
    return `${loc}${sym} — ${first.message}${extra}`;
  }
  return fallback || libT('mi.compile.failed');
}

export function mapZipOutcomeToResult(
  base: Pick<MibImportResultItem, 'id' | 'fileName' | 'fileSize'>,
  oc: MibIngestOutcome,
): MibImportResultItem {
  if (oc.status === 'ingested') {
    return {
      ...base,
      kind: 'zip',
      status: 'success',
      packageId: oc.package_id,
      packageName: oc.name,
      brandKey: oc.brand_key,
      oidCount: oc.oid_count,
      reason: oc.note || libT('mi.import.passed', { n: oc.files }),
    };
  }
  if (oc.status === 'skipped_unchanged') {
    return {
      ...base,
      kind: 'zip',
      status: 'skipped',
      packageId: oc.package_id,
      packageName: oc.name,
      brandKey: oc.brand_key,
      reason: oc.note || libT('mi.import.unchanged'),
    };
  }
  return {
    ...base,
    kind: 'zip',
    status: 'failed',
    packageId: oc.package_id,
    packageName: oc.name,
    brandKey: oc.brand_key,
    reason: oc.compile?.errors?.length
      ? formatMibCompileFailure(oc.compile, oc.note)
      : oc.note || libT('mi.import.rejected', { status: oc.status }),
  };
}

export function mapLooseUploadToResult(
  base: Pick<MibImportResultItem, 'id' | 'fileName' | 'fileSize'>,
  out: { data: MibPackageOut; compile?: MibCompileReport; note?: string },
): MibImportResultItem {
  const pkg = out.data;
  const verified = pkg.compile_status === 'verified';
  if (verified) {
    return {
      ...base,
      kind: 'mib_file',
      status: 'success',
      packageId: pkg.id,
      packageName: pkg.name,
      brandKey: pkg.brand_key,
      oidCount: pkg.oid_count ?? out.compile?.oid_count ?? 0,
      reason: out.compile?.modules?.length
        ? libT('mi.compile.passed', { m: out.compile.modules.join(', ') })
        : libT('mi.compile.allPassed'),
    };
  }
  return {
    ...base,
    kind: 'mib_file',
    status: 'failed',
    packageId: pkg.id,
    packageName: pkg.name,
    brandKey: pkg.brand_key,
    reason: formatMibCompileFailure(out.compile, out.note || libT('mi.compile.failedKept')),
  };
}

export function summarizeMibImportBatch(items: MibImportResultItem[]) {
  const total = items.length;
  let succeeded = 0;
  let failed = 0;
  let skipped = 0;
  let pending = 0;
  let uploading = 0;
  for (const it of items) {
    if (it.status === 'success') succeeded++;
    else if (it.status === 'failed') failed++;
    else if (it.status === 'skipped') skipped++;
    else if (it.status === 'uploading') uploading++;
    else pending++;
  }
  const done = succeeded + failed + skipped;
  const percent = total > 0 ? Math.round((done / total) * 100) : 0;
  return { total, done, succeeded, failed, skipped, pending, uploading, percent };
}
