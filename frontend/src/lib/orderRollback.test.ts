import test from 'node:test';
import assert from 'node:assert/strict';
import { canOfferRollback, configMove, conflictCount, defaultAccept, hunkMeta, summarizeRollback, toggleAccept, versionMove } from './orderRollback.ts';
import type { CarryHunkOut, OrderRollbackPreviewOut } from '../api/client';

function hunk(p: Partial<CarryHunkOut>): CarryHunkOut {
  return { id: 1, kind: 'manual', status: 'clean', base_start: 1, base_lines: [], mine_lines: [], new_lines: [], default_carry: true, ...p };
}

test('整单回滚入口：只对已结束的安装/升级/配置下发单出现', () => {
  assert.ok(canOfferRollback({ order_type: 'upgrade', status: 'succeeded' }));
  assert.ok(canOfferRollback({ order_type: 'install', status: 'partial_failed' }));
  assert.ok(canOfferRollback({ order_type: 'config_update', status: 'succeeded' }));
  assert.ok(!canOfferRollback({ order_type: 'rollback', status: 'rolled_back' }));
  assert.ok(!canOfferRollback({ order_type: 'uninstall', status: 'succeeded' }));
  assert.ok(!canOfferRollback({ order_type: 'upgrade', status: 'running' }));
  assert.ok(!canOfferRollback({ order_type: 'upgrade', status: 'failed' }));
});

test('预览汇总：被拦截/有进行中回滚单/无可回滚项都不许确认', () => {
  const base: OrderRollbackPreviewOut = { order_id: 2, order_type: 'upgrade', order_status: 'succeeded', items: [], restorable: 0 };
  const ok = summarizeRollback({ ...base, restorable: 1, items: [
    { host_id: 1, host_name: 'h', component_key: 'bb', action: 'restore' },
    { host_id: 2, host_name: 'h2', component_key: 'bb', action: 'skip', reason: '没有上一版' },
  ] });
  assert.equal(ok.restore, 1);
  assert.equal(ok.skip, 1);
  assert.ok(ok.canConfirm);
  assert.ok(!summarizeRollback({ ...base, blocked: '卸载单不支持整单回滚' }).canConfirm);
  assert.ok(!summarizeRollback({ ...base, restorable: 1, in_flight_order_id: 9 }).canConfirm);
  assert.ok(!summarizeRollback(base).canConfirm);
});

test('版本与配置去向文案只用后端给出的事实', () => {
  assert.equal(versionMove({ host_id: 1, host_name: 'h', component_key: 'bb', action: 'restore', from_version: 'v0.29.1', to_version: 'v0.26.0', prev_order_id: 3 }), 'v0.29.1 → v0.26.0（来自订单 #3）');
  assert.equal(versionMove({ host_id: 1, host_name: 'h', component_key: 'bb', action: 'skip' }), '—');
  assert.equal(configMove(null).tone, 'unknown');
  assert.equal(configMove({ action: 'restore', to_version_no: 4, promote_active: true }).text, '写回 v4（并恢复为生效版本）');
  const keep = configMove({ action: 'keep', promote_active: false, reason: '升级前没有版本记录' });
  assert.equal(keep.tone, 'unknown');
  assert.ok(keep.text.includes('升级前没有版本记录'));
});

test('差异块：冲突黄、可直接带过去绿、两方差异灰；勾选切换保持升序', () => {
  assert.equal(hunkMeta(hunk({ status: 'conflict' })).tone, 'warn');
  assert.equal(hunkMeta(hunk({})).tone, 'ok');
  assert.equal(hunkMeta(hunk({ kind: 'difference' })).tone, 'unknown');
  const hs = [hunk({ id: 1 }), hunk({ id: 2, status: 'conflict', default_carry: false }), hunk({ id: 3 })];
  assert.deepEqual(defaultAccept(hs), [1, 3]);
  assert.equal(conflictCount(hs), 1);
  assert.deepEqual(toggleAccept([3, 1], 2), [1, 2, 3]);
  assert.deepEqual(toggleAccept([1, 2, 3], 2), [1, 3]);
});
