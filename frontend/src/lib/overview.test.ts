import test from 'node:test';
import assert from 'node:assert/strict';
import {
  agentSegments,
  anomalyLinks,
  blockValue,
  demoSummary,
  fmtCount,
  healthSegments,
  mapSegments,
  orderLink,
  orderStatusMeta,
  probeTone,
  unavailableReasons,
  PROBE_LABEL,
} from './overview.ts';

const health = { ok: 1, warn: 2, down: 3, unknown: 4, grey: 1, no_record: 2, computed_at: 10 };

test('healthSegments keeps four states and returns null when health unavailable', () => {
  const segs = healthSegments(health);
  assert.deepEqual(segs?.map((s) => [s.key, s.tone, s.count]), [
    ['ok', 'ok', 1],
    ['warn', 'warn', 2],
    ['down', 'down', 3],
    ['unknown', 'unknown', 4],
  ]);
  assert.equal(healthSegments(null), null);
});

test('blockValue returns null for unavailable blocks (no fake zero)', () => {
  const bad = { available: false, reason: 'x', data_time: null, data: null };
  assert.equal(blockValue(bad, (d: { total: number }) => d.total), null);
  assert.equal(fmtCount(null), '未知');
  const ok = { available: true, data_time: 1, data: { total: 0 } };
  assert.equal(blockValue(ok, (d) => d.total), 0);
  assert.equal(fmtCount(0), '0');
});

test('agentSegments maps not_installed/other to grey, offline to red', () => {
  const segs = agentSegments({ online: 1, late: 0, offline: 2, not_installed: 3, other: 1 });
  const by = Object.fromEntries((segs ?? []).map((s) => [s.key, s]));
  assert.equal(by.online.tone, 'ok');
  assert.equal(by.offline.tone, 'down');
  assert.equal(by.not_installed.tone, 'unknown');
  assert.equal(by.other.tone, 'unknown');
  assert.equal(by.other.filter, null);
  assert.equal(agentSegments(null), null);
});

test('mapSegments sorts by count and greys unknown keys', () => {
  const segs = mapSegments({ ok: 1, never_probed: 5, weird: 2 }, PROBE_LABEL, probeTone) ?? [];
  assert.deepEqual(segs.map((s) => s.key), ['never_probed', 'weird', 'ok']);
  assert.equal(segs[0].tone, 'unknown');
  assert.equal(segs[1].label, 'weird');
  assert.equal(segs[1].tone, 'unknown');
  assert.equal(segs[2].tone, 'ok');
});

test('order/anomaly links route to task detail or event center', () => {
  assert.equal(orderLink({ task_id: 7 }), '/tasks/7');
  assert.equal(orderLink({ task_id: null }), '/deploy-center');
  assert.equal(orderStatusMeta('weird').tone, 'unknown');
  assert.equal(orderStatusMeta('succeeded').tone, 'ok');
  const t = anomalyLinks({ source: 'task', id: 5, severity: 'error', kind: 'task_failed', title: 't', at: 1 });
  assert.equal(t.primary, '/tasks/5');
  const e = anomalyLinks({ source: 'event', id: 9, severity: 'warn', kind: 'deploy_failed', title: 'e', at: 1, ref_type: 'deploy_order', ref_id: 3, task_id: 11 });
  assert.equal(e.primary, '/events?severity=warn');
  assert.deepEqual(e.secondary, { to: '/tasks/11', label: '任务' });
});

test('demoSummary and unavailableReasons only report real block facts', () => {
  const blk = <T,>(data: T) => ({ available: true, data_time: 1, data });
  const d = {
    demo_seeded: true,
    hosts: { ...blk({ total: 1, demo: 1, health: null, docker: {} }), health_available: false, health_reason: '健康不可读' },
    agents: blk({ total: 1, online: 0, late: 0, offline: 0, not_installed: 1, other: 0, demo: 1 }),
    components: blk({ registered: 3, instances: 0, demo_instances: 5, status: {}, health: null }),
    devices: { available: false, reason: '设备表不可读', data_time: null, data: null },
    config_drift: blk({ total: 0, demo: 0, drift: {} }),
    recent_orders: blk({ limit: 10, items: [] }),
    recent_anomalies: { ...blk({ limit: 10, partial: true, sources: {}, items: [] }), reason: '事件中心不可读' },
  };
  assert.deepEqual(demoSummary(d), [
    { label: '主机', count: 1 },
    { label: '组件实例', count: 5 },
  ]);
  const reasons = unavailableReasons(d).map((r) => r.block);
  assert.deepEqual(reasons, ['主机健康', '设备', '最近异常']);
});
