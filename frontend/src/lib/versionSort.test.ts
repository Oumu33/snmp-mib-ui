// TASK-20261124 #4 版本排序回归：按版本号降序（与后端 CompareVersions 同口径），钉住 1.10.0 > 1.9.0 文本字典序 bug。
import test from 'node:test';
import assert from 'node:assert/strict';
import { compareVersions, sortVersionsDesc } from './versionSort.ts';

test('1.10.0 sorts above 1.9.0 (not lexicographic)', () => {
  assert.ok(compareVersions('1.10.0', '1.9.0') > 0);
  assert.ok(compareVersions('v2.0.0', '1.99.9') > 0);
  assert.equal(compareVersions('v1.2.3', '1.2.3'), 0);
  assert.ok(compareVersions('1.2', '1.2.0') < 0);
});

test('sortVersionsDesc puts newest first, id tiebreak desc', () => {
  const out = sortVersionsDesc([
    { id: 1, version: '1.9.0' },
    { id: 2, version: '1.10.0' },
    { id: 3, version: 'v1.2.0' },
    { id: 4, version: '0.99.0' },
    { id: 5, version: '1.10.0' },
  ]);
  assert.deepEqual(out.map((v) => v.id), [5, 2, 1, 3, 4]);
});
