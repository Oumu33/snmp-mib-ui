import test from 'node:test';
import assert from 'node:assert/strict';
import {
  indexByInstance,
  instanceStatusMeta,
  observedLabel,
  reconciledStatusMeta,
  registeredStatusMeta,
  sourceLabel,
  trackerColor,
  type ReconcileStateRow,
} from './reconcileStatus.ts';

function row(p: Partial<ReconcileStateRow>): ReconcileStateRow {
  return {
    instance_id: 1, host_id: 1, component_key: 'x', kind: 'service', channel: 'systemd', source: 'ssh_systemd',
    observed: 'running', registered_status: 'running', final_status: 'running', mismatch: false, reason: '',
    restart_count: null, exit_code: null, since_at: null, checked_at: 1, flipped_at: null, ...p,
  };
}

test('instanceStatusMeta maps known states and greys unknown values', () => {
  assert.deepEqual(instanceStatusMeta('running'), { state: 'ok', label: '运行中' });
  assert.equal(instanceStatusMeta('down').state, 'down');
  assert.equal(instanceStatusMeta('degraded').state, 'warn');
  assert.deepEqual(instanceStatusMeta('weird'), { state: 'unknown', label: 'weird' });
  assert.equal(instanceStatusMeta(null).state, 'unknown');
});

test('oneshot statuses read as last-run results, never running', () => {
  assert.equal(instanceStatusMeta('oneshot_succeeded').label, '最近运行：成功');
  assert.equal(instanceStatusMeta('oneshot_failed').state, 'down');
  assert.equal(instanceStatusMeta('oneshot_never_run').state, 'unknown');
  const r = row({ kind: 'oneshot', final_status: 'running' });
  assert.notEqual(reconciledStatusMeta(r).label, '运行中');
  assert.equal(registeredStatusMeta('running', r).label, '最近运行：未知');
  assert.equal(registeredStatusMeta('running', row({})).label, '运行中');
});

test('never reconciled is grey', () => {
  assert.deepEqual(reconciledStatusMeta(undefined), { state: 'unknown', label: '未复探' });
});

test('labels and index', () => {
  assert.equal(observedLabel('absent'), '无实体');
  assert.equal(observedLabel('restart_loop'), '重启循环');
  assert.equal(sourceLabel('channel_unavailable'), '通道不可用');
  const m = indexByInstance([row({ instance_id: 5 }), row({ instance_id: 9 })]);
  assert.equal(m.get(9)?.instance_id, 9);
  assert.equal(m.size, 2);
  assert.equal(trackerColor('unknown'), 'zinc');
  assert.equal(trackerColor('ok'), 'emerald');
});
