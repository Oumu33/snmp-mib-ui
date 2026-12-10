import test from 'node:test';
import assert from 'node:assert/strict';
import {
  backupKindLabel,
  bootRestoreMeta,
  clampKeep,
  intervalLabel,
  intervalOptions,
  scheduleDirty,
  scheduleStateMeta,
} from './backupSchedule.ts';

test('backupKindLabel covers the four kinds and passes unknown through', () => {
  assert.equal(backupKindLabel('manual'), '手动');
  assert.equal(backupKindLabel('scheduled'), '计划');
  assert.equal(backupKindLabel('pre_action'), '大动作前');
  assert.equal(backupKindLabel('pre_restore'), '恢复前预备份');
  assert.equal(backupKindLabel('weird'), 'weird');
  assert.equal(backupKindLabel(undefined), '未知');
});

test('intervalOptions adds the stored value when it is not a preset', () => {
  assert.equal(intervalOptions(24).length, 5);
  const opts = intervalOptions(36);
  assert.equal(opts.length, 6);
  assert.deepEqual(opts.map((o) => o.hours), [6, 12, 24, 36, 48, 168]);
  assert.equal(intervalLabel(24), '每天');
  assert.equal(intervalLabel(36), '36 小时');
  assert.equal(intervalLabel(null), '—');
});

test('clampKeep rounds and clamps', () => {
  assert.equal(clampKeep(0, 1, 100), 1);
  assert.equal(clampKeep(101, 1, 100), 100);
  assert.equal(clampKeep(3.6, 1, 100), 4);
  assert.equal(clampKeep(Number.NaN, 1, 100), 1);
});

test('scheduleStateMeta never paints unknown or stopped states green', () => {
  assert.equal(scheduleStateMeta(null).tone, 'unknown');
  assert.equal(scheduleStateMeta({ settings: { enabled: false }, scheduler_running: true, root_writable: true }).tone, 'unknown');
  assert.equal(scheduleStateMeta({ settings: { enabled: true }, scheduler_running: false, root_writable: true }).tone, 'warn');
  assert.equal(scheduleStateMeta({ settings: { enabled: true }, scheduler_running: true, root_writable: false }).tone, 'down');
  assert.equal(scheduleStateMeta({ settings: { enabled: true }, scheduler_running: true, root_writable: true, last_error: 'x' }).tone, 'down');
  assert.equal(scheduleStateMeta({ settings: { enabled: true }, scheduler_running: true, root_writable: true }).tone, 'ok');
});

test('bootRestoreMeta and scheduleDirty', () => {
  assert.equal(bootRestoreMeta('applied').tone, 'ok');
  assert.equal(bootRestoreMeta('failed').tone, 'down');
  assert.equal(bootRestoreMeta(undefined).tone, 'unknown');
  const a = { enabled: true, interval_hours: 24, keep_scheduled: 7, pre_action_enabled: true, keep_pre_action: 20 };
  assert.equal(scheduleDirty(a, { ...a }), false);
  assert.equal(scheduleDirty({ ...a, keep_scheduled: 8 }, a), true);
  assert.equal(scheduleDirty(null, a), false);
});
