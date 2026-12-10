import test from 'node:test';
import assert from 'node:assert/strict';
import { appendPlace, formatValue, middleEllipsis, resolveLayout } from './panelLayout.ts';

test('第一行对象名只许中间省略', () => {
  assert.equal(middleEllipsis('core-switch-01.example.com', 11), 'core-…e.com');
  assert.equal(middleEllipsis('sw-1', 11), 'sw-1');
});

test('单位缩放', () => {
  assert.equal(formatValue(1536, 'bytes'), '1.50 KiB');
  assert.equal(formatValue(2.5e9, 'bps'), '2.50 Gbps');
  assert.equal(formatValue(85.2, 'percent'), '85.2%');
  assert.equal(formatValue(7200, 's'), '2.00 h');
  assert.equal(formatValue(Number.NaN, 'bytes'), '—');
});

test('拖拽：被撞面板下推、主动面板留在拖到的位置', () => {
  const out = resolveLayout(
    [
      { x: 0, y: 0, w: 12, h: 8 },
      { x: 12, y: 0, w: 12, h: 8 },
      { x: 6, y: 0, w: 12, h: 8 },
    ],
    2,
  );
  assert.deepEqual(out[2], { x: 6, y: 0, w: 12, h: 8 });
  assert.deepEqual(out[0], { x: 0, y: 8, w: 12, h: 8 });
  assert.deepEqual(out[1], { x: 12, y: 8, w: 12, h: 8 });
});

test('新面板从底部顺排补位', () => {
  const out = appendPlace([{ x: 0, y: 0, w: 12, h: 9 }], [
    { w: 6, h: 7 },
    { w: 6, h: 7 },
    { w: 12, h: 9 },
    { w: 12, h: 9 },
  ]);
  assert.deepEqual(out.map((p) => [p.x, p.y]), [[0, 9], [6, 9], [12, 9], [0, 18]]);
});
