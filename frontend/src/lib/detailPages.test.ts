import test from 'node:test';
import assert from 'node:assert/strict';
import {
  canInspectCredential,
  sanitizeLoginNext,
  validateAuditWindow,
  verifyVerdictMeta,
} from './detailPages.ts';

test('validateAuditWindow handles empty, valid, invalid, and reversed ranges', () => {
  assert.deepEqual(validateAuditWindow('', ''), { ok: true, fromMs: undefined, toMs: undefined });

  const valid = validateAuditWindow('2026-11-17T08:00', '2026-11-17T09:00');
  assert.equal(valid.ok, true);
  if (valid.ok) {
    assert.ok(typeof valid.fromMs === 'number' && typeof valid.toMs === 'number');
    assert.ok(valid.fromMs < valid.toMs);
  }

  const invalid = validateAuditWindow('not-a-date', '');
  assert.equal(invalid.ok, false);

  const reversed = validateAuditWindow('2026-11-17T10:00', '2026-11-17T09:00');
  assert.equal(reversed.ok, false);
});

test('canInspectCredential allows SSH checks, blocks api_token and viewer role honestly', () => {
  assert.equal(canInspectCredential('snmp_v2c', 'admin').allowed, true);
  assert.equal(canInspectCredential('snmp_v3', 'operator').allowed, true);
  // H14：SSH 类凭据可巡检（引用主机密钥认证尝试）
  assert.equal(canInspectCredential('device_config_ssh', 'admin').allowed, true);
  // api_token 无目标端点语义：不支持并给出原因
  const tok = canInspectCredential('api_token', 'admin');
  assert.equal(tok.allowed, false);
  assert.match(tok.reason ?? '', /无目标端点语义/);
  assert.equal(canInspectCredential('snmp_v2c', 'viewer').allowed, false);
});

test('verifyVerdictMeta never mislabels unknown verdicts as green or suspended', () => {
  assert.match(verifyVerdictMeta('verified').badgeClass, /state-ok/);
  assert.match(verifyVerdictMeta('failed').badgeClass, /state-down/);
  assert.match(verifyVerdictMeta('suspended').badgeClass, /state-warn/);

  const unk = verifyVerdictMeta('mystery');
  assert.match(unk.badgeClass, /state-unknown/);
  assert.doesNotMatch(unk.badgeClass, /state-ok/);
  assert.doesNotMatch(unk.label, /suspended|正常/);
});

test('sanitizeLoginNext rejects external and protocol-relative targets', () => {
  assert.equal(sanitizeLoginNext(null), '/');
  assert.equal(sanitizeLoginNext(''), '/');
  assert.equal(sanitizeLoginNext('https://evil.example/'), '/');
  assert.equal(sanitizeLoginNext('//evil.example/foo'), '/');
  assert.equal(sanitizeLoginNext('/hosts/1?tab=overview'), '/hosts/1?tab=overview');
});
