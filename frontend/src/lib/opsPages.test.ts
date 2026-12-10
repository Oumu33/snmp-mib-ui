import test from 'node:test';
import assert from 'node:assert/strict';
import {
  LOG_WINDOW_MAX_MS,
  backupStatusMeta,
  deriveQualitySummary,
  filterFreshnessByState,
  fmtBytes,
  formatOpsApiError,
  logLevelMeta,
  parseBackupIncludes,
  qualityStateMeta,
  toggleLogSource,
  userStatusMeta,
  validateCreateUserForm,
  validateLogWindow,
  validateUpdateUserForm,
} from './opsPages.ts';

test('validateLogWindow handles quick ranges and rejects invalid or >90d custom ranges', () => {
  const now = 1_700_000_000_000;
  const quick = validateLogWindow(24, '', '', now);
  assert.equal(quick.ok, true);
  if (quick.ok) {
    assert.equal(quick.to, now);
    assert.equal(quick.from, now - 24 * 3_600_000);
  }

  const badOrder = validateLogWindow(0, '2026-11-17T10:00', '2026-11-17T09:00', now);
  assert.equal(badOrder.ok, false);

  const startIso = new Date(now - LOG_WINDOW_MAX_MS - 3_600_000).toISOString();
  const endIso = new Date(now).toISOString();
  const tooLong = validateLogWindow(0, startIso, endIso, now);
  assert.equal(tooLong.ok, false);
});

test('toggleLogSource supports multi-select and clearing back to all', () => {
  let s = toggleLogSource([], 'platform');
  assert.deepEqual(s, ['platform']);
  s = toggleLogSource(s, 'deploy');
  assert.deepEqual(s, ['platform', 'deploy']);
  s = toggleLogSource(s, 'platform');
  assert.deepEqual(s, ['deploy']);
});

test('qualityStateMeta and deriveQualitySummary never mark unknown or grey states as ok/green', () => {
  for (const st of ['unknown', 'grey', '', null, undefined]) {
    const meta = qualityStateMeta(st);
    assert.doesNotMatch(meta.badgeClass, /state-ok/);
    assert.doesNotMatch(meta.label, /正常/);
  }
  assert.equal(qualityStateMeta('ok').norm, 'ok');
  assert.equal(qualityStateMeta('warn').norm, 'warn');
  assert.equal(qualityStateMeta('down').norm, 'down');

  const unavail = deriveQualitySummary(
    {
      available: false,
      grey_all: true,
      silent_devices: [],
      silent_instances: [],
      freshness: [],
      missing_series: [],
      counts: {},
    },
    null,
  );
  assert.equal(unavail.available, false);
  assert.equal(unavail.totalNodes, '未知');
  assert.doesNotMatch(unavail.vmReachableClass, /state-ok/);
  assert.doesNotMatch(unavail.vmReachableText, /正常/);

  const errSummary = deriveQualitySummary(null, 'HTTP 500');
  assert.equal(errSummary.available, false);
  assert.equal(errSummary.silentDevices, '未知');
});

test('filterFreshnessByState filters normalized state values', () => {
  const rows = [
    { device_id: 1, node_id: 1, state: 'ok', evidence: 'ok' },
    { device_id: 2, node_id: 2, state: 'down', evidence: 'down' },
    { device_id: 3, node_id: 3, state: 'mystery', evidence: '?' },
  ];
  assert.equal(filterFreshnessByState(rows, 'all').length, 3);
  assert.equal(filterFreshnessByState(rows, 'down').length, 1);
  assert.equal(filterFreshnessByState(rows, 'unknown').length, 1);
});

test('backupStatusMeta, userStatusMeta, and logLevelMeta never map unknown to green', () => {
  assert.doesNotMatch(backupStatusMeta('unknown').badgeClass, /state-ok/);
  assert.doesNotMatch(backupStatusMeta('created').badgeClass, /state-ok/);
  assert.match(backupStatusMeta('verified').badgeClass, /state-ok/);

  assert.doesNotMatch(userStatusMeta('disabled').badgeClass, /state-ok/);
  assert.doesNotMatch(userStatusMeta(null).badgeClass, /state-ok/);
  assert.match(userStatusMeta('active').badgeClass, /state-ok/);

  assert.doesNotMatch(logLevelMeta('weird').badgeClass, /state-ok/);
});

test('parseBackupIncludes, fmtBytes, and user form validators behave accurately', () => {
  assert.equal(
    parseBackupIncludes('{"db":true,"config":true,"mib_lib":true,"master_key":false}'),
    '平台库 / 配置资产 / MIB 库 / 不含主密钥',
  );
  assert.equal(fmtBytes(1536), '1.5 KB');
  assert.equal(fmtBytes(null), '—');

  assert.match(validateCreateUserForm('', '12345678', 'viewer') ?? '', /用户名/);
  assert.match(validateCreateUserForm('ops1', 'short', 'viewer') ?? '', /8 位/);
  assert.equal(validateCreateUserForm('ops1', '12345678', 'operator'), null);

  assert.match(validateUpdateUserForm(1, 1, { role: 'viewer' }) ?? '', /降级/);
  assert.match(validateUpdateUserForm(1, 1, { status: 'disabled' }) ?? '', /停用/);
  assert.equal(validateUpdateUserForm(2, 1, { role: 'operator', status: 'active' }), null);
});

test('formatOpsApiError preserves HTTP status, code, and message', () => {
  const s = formatOpsApiError(
    { status: 403, body: { code: 'forbidden', message: '只读账号无写权限' } },
    '创建备份',
  );
  assert.equal(s, '创建备份失败（HTTP 403 / forbidden）：只读账号无写权限');
});
