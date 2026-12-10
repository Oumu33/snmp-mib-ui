import test from 'node:test';
import assert from 'node:assert/strict';
import {
  canAdoptConfirm,
  canDispatch,
  canRollbackTo,
  driftMeta,
  filterRows,
  healthMeta,
  lineDiff,
  summarizeRows,
} from './configManagement.ts';
import type { ConfigManagementRowOut } from '../api/client';

function row(p: Partial<ConfigManagementRowOut>): ConfigManagementRowOut {
  return {
    instance_id: 1, instance_name: 'mibui-1', instance_status: 'running', host_id: 1, host_name: 'h1', host_mgmt_ip: '10.0.0.1',
    component_key: 'vmagent', component_name: 'vmagent', component_version: '', target_id: null, file_path: '', format: '',
    active_version_id: null, active_version_no: null, active_content_hash: '', version_count: 0, latest_version_id: null,
    latest_version_no: null, latest_version_status: '', drift_status: '', last_drift_check_at: null, health: 'unknown',
    linked_targets: [],
    health_computed_at: null, last_change_at: null, last_change_by: '', last_change_action: '', demo: false,
    ...p,
  };
}

test('漂移：从未下发/未纳管/未识别值一律灰，漂移红、不可达黄、一致绿', () => {
  assert.equal(driftMeta('never_dispatched').tone, 'unknown');
  assert.equal(driftMeta('').tone, 'unknown');
  assert.equal(driftMeta('').label, '未纳管');
  assert.equal(driftMeta('weird').tone, 'unknown');
  assert.equal(driftMeta('drifted').tone, 'down');
  assert.equal(driftMeta('host_unreachable').tone, 'warn');
  assert.equal(driftMeta('in_sync').tone, 'ok');
});

test('健康：无合成记录即使 state=ok 也不涂绿', () => {
  assert.equal(healthMeta('ok', null).tone, 'unknown');
  assert.equal(healthMeta('ok', 1).tone, 'ok');
  assert.equal(healthMeta('grey', 1).tone, 'unknown');
  assert.equal(healthMeta('down', 1).tone, 'down');
  assert.equal(healthMeta('warn', 1).tone, 'warn');
});

test('汇总按实例去重、未纳管单列、未知不计入一致', () => {
  const rows = [
    row({ instance_id: 1, target_id: 10, drift_status: 'never_dispatched' }),
    row({ instance_id: 1, target_id: 11, drift_status: 'in_sync' }),
    row({ instance_id: 2, host_id: 2, target_id: null }),
    row({ instance_id: 3, target_id: 12, drift_status: 'drifted', health: 'down', health_computed_at: 5 }),
  ];
  const s = summarizeRows(rows);
  assert.equal(s.hosts, 2);
  assert.equal(s.instances, 3);
  assert.equal(s.targets, 3);
  assert.equal(s.unmanaged, 1);
  assert.equal(s.inSync, 1);
  assert.equal(s.drifted, 1);
  assert.equal(s.driftUnknown, 1);
  assert.equal(s.healthDown, 1);
  assert.equal(s.healthUnknown, 2);
  assert.equal(filterRows(rows, 'unmanaged').length, 1);
  assert.equal(filterRows(rows, 'drift_unknown').length, 1);
  assert.equal(filterRows(rows, 'health_down').length, 1);
});

test('版本入口判定', () => {
  assert.ok(canDispatch({ id: 1, origin: 'edited', status: 'draft' }));
  assert.ok(!canDispatch({ id: 1, origin: 'edited', status: 'active' }));
  assert.ok(canRollbackTo({ id: 1, origin: 'generated', status: 'superseded' }));
  assert.ok(!canRollbackTo({ id: 1, origin: 'generated', status: 'draft' }));
  assert.ok(canAdoptConfirm({ id: 1, origin: 'imported_from_host', status: 'draft' }));
});

test('行级 diff', () => {
  const d = lineDiff('a\nb\nc', 'a\nx\nc');
  assert.deepEqual(d.lines.map((l) => l.kind), ['same', 'del', 'add', 'same']);
  assert.equal(d.truncated, false);
  assert.equal(lineDiff('a\nb\nc', 'a', 2).truncated, true);
});
