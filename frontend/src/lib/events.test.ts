import test from 'node:test';
import assert from 'node:assert/strict';
import {
  buildEventsQuery,
  clampEventPageSize,
  DEFAULT_EVENT_FILTERS,
  deriveEventSummaryStats,
  normalizePlatformEvent,
  readStateMeta,
  severityMeta,
} from './events.ts';

test('buildEventsQuery serializes B17 parameters and enforces bounds', () => {
  const res = buildEventsQuery(
    {
      kind: ' deploy_failed ',
      severity: 'error',
      read: 'false',
      from: '2026-11-01T10:00',
      to: '2026-11-02T10:00',
    },
    2,
    100,
  );
  assert.equal(res.ok, true);
  if (res.ok) {
    const p = new URLSearchParams(res.query);
    assert.equal(p.get('kind'), 'deploy_failed');
    assert.equal(p.get('severity'), 'error');
    assert.equal(p.get('read'), 'false');
    assert.equal(p.get('page'), '2');
    assert.equal(p.get('page_size'), '100');
    assert.ok(Number(p.get('from')) > 0);
    assert.ok(Number(p.get('to')) > Number(p.get('from')));
  }
});

test('buildEventsQuery rejects kind > 64 chars and from > to', () => {
  const longKind = buildEventsQuery({ ...DEFAULT_EVENT_FILTERS, kind: 'a'.repeat(65) }, 1, 50);
  assert.equal(longKind.ok, false);

  const inverted = buildEventsQuery(
    {
      ...DEFAULT_EVENT_FILTERS,
      from: '2026-11-05T12:00',
      to: '2026-11-04T12:00',
    },
    1,
    50,
  );
  assert.equal(inverted.ok, false);
  assert.equal(clampEventPageSize(500), 50);
  assert.equal(clampEventPageSize(0), 50);
  assert.equal(clampEventPageSize(200), 200);
});

test('normalizePlatformEvent supports both Go B17 fields and dev shim fields', () => {
  const goRow = normalizePlatformEvent({
    id: 11,
    kind: 'deploy_failed',
    severity: 'error',
    title: '部署订单 #7 失败',
    detail: 'categraf config invalid',
    source: 'deploy',
    ref_type: 'deploy_order',
    ref_id: 7,
    read: false,
    read_at: null,
    created_at: 1700000000000,
  });
  assert.equal(goRow.detail, 'categraf config invalid');
  assert.equal(goRow.source, 'deploy');
  assert.equal(goRow.refDisplay, 'deploy_order#7');
  assert.equal(goRow.isRead, false);

  const shimRow = normalizePlatformEvent({
    id: 12,
    kind: 'backup_failed',
    severity: 'warn',
    title: '备份失败',
    message: 'disk full',
    ref_kind: 'backup',
    ref_id: 3,
    read_at: 1700000005000,
    created_at: 1700000001000,
  });
  assert.equal(shimRow.detail, 'disk full');
  assert.equal(shimRow.refDisplay, 'backup#3');
  assert.equal(shimRow.isRead, true);
});

test('severityMeta and readStateMeta never classify unknown or empty states as ok/green', () => {
  for (const unknownVal of ['', 'unknown', 'weird_level', null, undefined]) {
    const meta = severityMeta(unknownVal);
    assert.equal(meta.key, 'unknown');
    assert.equal(meta.dotColor, 'var(--state-unknown)');
    assert.ok(!meta.label.includes('正常'));
    assert.ok(!meta.chipClass.includes('--state-ok'));
  }

  for (const s of ['info', 'warn', 'error']) {
    const meta = severityMeta(s);
    assert.ok(!meta.chipClass.includes('--state-ok'));
    assert.ok(!meta.label.includes('正常'));
  }

  assert.equal(readStateMeta(undefined).key, 'unknown');
  assert.equal(readStateMeta(undefined).dotColor, 'var(--state-unknown)');
  assert.ok(!readStateMeta(true).label.includes('正常'));
});

test('deriveEventSummaryStats returns honest unknown placeholders on error', () => {
  const errStats = deriveEventSummaryStats({
    rows: [],
    total: 0,
    unreadTotal: 0,
    error: 'network error',
    loaded: false,
  });
  assert.equal(errStats.totalText, '—');
  assert.equal(errStats.unreadText, '—');
  assert.equal(errStats.totalDot, 'var(--state-unknown)');

  const emptyStats = deriveEventSummaryStats({
    rows: [],
    total: 0,
    unreadTotal: 0,
    error: null,
    loaded: true,
  });
  assert.equal(emptyStats.totalText, '0');
  assert.equal(emptyStats.totalDot, 'var(--state-unknown)');
  assert.equal(emptyStats.unreadDot, 'var(--state-unknown)');
});
