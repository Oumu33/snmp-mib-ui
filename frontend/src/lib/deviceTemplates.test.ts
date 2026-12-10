import test from 'node:test';
import assert from 'node:assert/strict';
import {
  EMPTY_TEMPLATE_FORM,
  buildTemplateCreatePayload,
  buildTemplateTogglePayload,
  formatTemplateApiError,
  formatToggleSuccessMessage,
  templateEnabledMeta,
  validateTemplateForm,
} from './deviceTemplates.ts';

test('templateEnabledMeta never uses green for disabled or unknown states', () => {
  const onBool = templateEnabledMeta(true);
  assert.equal(onBool.state, 'enabled');
  assert.equal(onBool.label, '启用');
  assert.match(onBool.badgeClass, /state-ok/);

  const onNum = templateEnabledMeta(1);
  assert.equal(onNum.state, 'enabled');
  assert.equal(onNum.isEnabled, true);

  const off = templateEnabledMeta(false);
  assert.equal(off.state, 'disabled');
  assert.equal(off.label, '停用');
  assert.doesNotMatch(off.badgeClass, /state-ok/);

  const unknown = templateEnabledMeta(null);
  assert.equal(unknown.state, 'unknown');
  assert.equal(unknown.label, '未知');
  assert.equal(unknown.isEnabled, null);
  assert.doesNotMatch(unknown.badgeClass, /state-ok/);
  assert.doesNotMatch(unknown.badgeClass, /green/i);
});

test('validateTemplateForm checks trimmed name, kind enum, and body', () => {
  assert.equal(
    validateTemplateForm({ name: '   ', kind: 'snmp_enable', body: 'line' }),
    '模板名称（name）不能为空',
  );
  assert.equal(
    validateTemplateForm({ name: 'tpl-1', kind: 'snmp_enable', body: '  \n ' }),
    '模板正文（body）不能为空',
  );
  assert.match(
    validateTemplateForm({ name: 'tpl-1', kind: 'bad_kind' as never, body: 'line' }) ?? '',
    /不合法/,
  );
  assert.equal(
    validateTemplateForm({ name: 'tpl-1', kind: 'ntp', body: 'ntp-service unicast-server 10.0.0.1' }),
    null,
  );
});

test('buildTemplateCreatePayload maps nullable fields, engine, and numeric enabled flag', () => {
  const payload = buildTemplateCreatePayload({
    ...EMPTY_TEMPLATE_FORM,
    name: '  snmp-huawei-v2c  ',
    kind: 'snmp_enable',
    vendor: '  Huawei ',
    models: '   ',
    body: 'snmp-agent community read {{ .ro_community }}',
    enabled: true,
    description: '',
  });
  assert.deepEqual(payload, {
    name: 'snmp-huawei-v2c',
    kind: 'snmp_enable',
    vendor: 'Huawei',
    applicable_models: null,
    body: 'snmp-agent community read {{ .ro_community }}',
    engine: 'go_text_template',
    enabled: 1,
    description: null,
  });

  const disabledPayload = buildTemplateCreatePayload({
    ...EMPTY_TEMPLATE_FORM,
    name: 'ntp-default',
    kind: 'ntp',
    body: 'ntp server {{ .ntp_ip }}',
    enabled: false,
  });
  assert.equal(disabledPayload.enabled, 0);
});

test('buildTemplateTogglePayload flips enabled/disabled and defaults unknown to enable', () => {
  const disable = buildTemplateTogglePayload(true);
  assert.equal(disable.targetEnabled, 0);
  assert.equal(disable.actionLabel, '停用');
  assert.deepEqual(disable.payload, { enabled: 0 });

  const enable = buildTemplateTogglePayload(false);
  assert.equal(enable.targetEnabled, 1);
  assert.equal(enable.actionLabel, '启用');
  assert.deepEqual(enable.payload, { enabled: 1 });

  const fromUnknown = buildTemplateTogglePayload(undefined);
  assert.equal(fromUnknown.targetEnabled, 1);
  assert.equal(fromUnknown.actionLabel, '启用');
});

test('formatTemplateApiError includes HTTP status, code, and backend message', () => {
  const msg = formatTemplateApiError(
    {
      status: 422,
      body: { code: 'invalid_template', message: 'kind 只许五类封顶' },
      message: 'kind 只许五类封顶',
    },
    '登记模板',
  );
  assert.equal(msg, '登记模板失败（HTTP 422 / invalid_template）：kind 只许五类封顶');

  const plain = formatTemplateApiError(new Error('network down'), '启用模板');
  assert.equal(plain, '启用模板失败：network down');
});

test('formatToggleSuccessMessage explains version increment semantics honestly', () => {
  const msg = formatToggleSuccessMessage(
    { name: 'snmp-huawei', version: 1 },
    { name: 'snmp-huawei', version: 2, enabled: true },
    '改版=落新版本行',
  );
  assert.match(msg, /已启用模板「snmp-huawei」/);
  assert.match(msg, /v2/);
  assert.match(msg, /v1/);
  assert.match(msg, /改版=落新版本行/);
});
