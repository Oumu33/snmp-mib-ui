import test from 'node:test';
import assert from 'node:assert/strict';
import {
  deriveLoosePackageName,
  deriveLooseVendor,
  isZipFileName,
  mapLooseUploadToResult,
  mapZipOutcomeToResult,
  summarizeMibImportBatch,
} from './mibImport.ts';

test('isZipFileName and deriveLoosePackageName handle single and batch file names', () => {
  assert.equal(isZipFileName('huawei-vrp.ZIP'), true);
  assert.equal(isZipFileName('IF-MIB.mib'), false);
  assert.equal(deriveLoosePackageName('IF-MIB.mib', 'custom-pkg', 1), 'custom-pkg');
  assert.equal(deriveLoosePackageName('IF-MIB.mib', 'custom-pkg', 3), 'IF-MIB');
  assert.equal(deriveLooseVendor(''), 'unclassified');
  assert.equal(deriveLooseVendor(' huawei '), 'huawei');
});

test('mapZipOutcomeToResult keeps quarantined/conflict outcomes as failed rather than success', () => {
  const ok = mapZipOutcomeToResult(
    { id: '1', fileName: 'ok.zip', fileSize: 100 },
    { key: 'huawei/ok', brand_key: 'huawei', name: 'ok', version: '1.0', status: 'ingested', files: 2, oid_count: 15 },
  );
  assert.equal(ok.status, 'success');
  assert.equal(ok.oidCount, 15);

  const bad = mapZipOutcomeToResult(
    { id: '2', fileName: 'bad.zip', fileSize: 100 },
    {
      key: 'unclassified/bad',
      brand_key: 'unclassified',
      name: 'bad',
      version: '1.0',
      status: 'quarantined',
      files: 1,
      note: '企业号段缺失',
      compile: { verified: false, modules: [], oid_count: 0, errors: [{ file: 'A.mib', line: 12, check: 'imports', message: 'missing IF-MIB' }] },
    },
  );
  assert.equal(bad.status, 'failed');
  assert.match(bad.reason ?? '', /A\.mib:12/);
});

test('mapLooseUploadToResult reflects verified vs failed compile_status accurately', () => {
  const base = { id: '3', fileName: 'BAD-MIB.mib', fileSize: 512 };
  const failRes = mapLooseUploadToResult(base, {
    data: {
      id: 9, vendor: 'unclassified', name: 'BAD-MIB', version: null, file_path: null,
      compile_status: 'failed', compile_error: null, oid_count: null, source: null,
      applicable_models: null, applicable_firmware: null, uploaded_by: 1, created_at: 1,
      enabled: 1, origin: 'upload', brand_key: 'unclassified', folder_path: null, content_hash: null,
    },
    compile: {
      verified: false, modules: [], oid_count: 0,
      errors: [{ file: 'BAD-MIB.mib', line: 5, symbol: 'Counter64', check: 'tc', message: '未解析的文本约定' }],
    },
  });
  assert.equal(failRes.status, 'failed');
  assert.match(failRes.reason ?? '', /BAD-MIB\.mib:5/);

  const batch = summarizeMibImportBatch([
    { ...base, kind: 'mib_file', status: 'success' },
    failRes,
    { ...base, id: '4', kind: 'zip', status: 'pending' },
  ]);
  assert.equal(batch.total, 3);
  assert.equal(batch.done, 2);
  assert.equal(batch.succeeded, 1);
  assert.equal(batch.failed, 1);
  assert.equal(batch.percent, 67);
});
