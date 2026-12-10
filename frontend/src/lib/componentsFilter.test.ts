import test from 'node:test';
import assert from 'node:assert/strict';
import {
  filterComponentRows,
  isDesignExtensionEntry,
  toggleComponentCardFilter,
  type ComponentTableRow,
} from './componentsFilter.ts';

const SAMPLE_ROWS = [
  { key: 'alertmanager', tier: 'core', optional: 0, origin: 'seed' },
  { key: 'grafana', tier: 'optional', optional: 1, origin: 'seed' },
  { key: 'pyroscope', tier: 'extension', optional: 1, origin: 'platform_extension' },
  { key: 'telegraf', tier: 'standard', optional: 0, origin: 'seed' },
  { key: 'tempo', display_name: 'Tempo（设计扩展条目）', tier: 'extension', note: '设计扩展条目' },
] as unknown as ComponentTableRow[];

test('isDesignExtensionEntry identifies static entries without origin', () => {
  assert.equal(isDesignExtensionEntry(SAMPLE_ROWS[0]), false);
  assert.equal(isDesignExtensionEntry(SAMPLE_ROWS[2]), false);
  assert.equal(isDesignExtensionEntry(SAMPLE_ROWS[4]), true);
});

test('toggleComponentCardFilter toggles active filter back to all when clicked twice', () => {
  assert.equal(toggleComponentCardFilter('all', 'core'), 'core');
  assert.equal(toggleComponentCardFilter('core', 'core'), 'all');
  assert.equal(toggleComponentCardFilter('core', 'optional'), 'optional');
});

test('filterComponentRows matches exact definitions of all 4 summary cards', () => {
  assert.deepEqual(
    filterComponentRows(SAMPLE_ROWS, 'all').map((r) => r.key),
    ['alertmanager', 'grafana', 'pyroscope', 'telegraf', 'tempo'],
  );

  // 在库组件：API 返回条目（含 origin='seed' 与 origin='platform_extension'，不含静态设计扩展条目 tempo）
  assert.deepEqual(
    filterComponentRows(SAMPLE_ROWS, 'in_library').map((r) => r.key),
    ['alertmanager', 'grafana', 'pyroscope', 'telegraf'],
  );

  // 核心件：tier === 'core'
  assert.deepEqual(
    filterComponentRows(SAMPLE_ROWS, 'core').map((r) => r.key),
    ['alertmanager'],
  );

  // 可选件：optional === 1（包含 tier='optional' 的 grafana 与 tier='extension' 但 optional=1 的 pyroscope）
  assert.deepEqual(
    filterComponentRows(SAMPLE_ROWS, 'optional').map((r) => r.key),
    ['grafana', 'pyroscope'],
  );

  // 设计扩展条目：仅静态 DESIGN_EXTENSION_ENTRIES（tempo）
  assert.deepEqual(
    filterComponentRows(SAMPLE_ROWS, 'design_extension').map((r) => r.key),
    ['tempo'],
  );
});
