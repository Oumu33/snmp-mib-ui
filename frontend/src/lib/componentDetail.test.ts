import test from 'node:test';
import assert from 'node:assert/strict';
import {
  buildComposeReferenceItems,
  buildConfigFileItems,
  buildPortExposureSummary,
  endpointSourceLabel,
  parseComposeRef,
} from './componentDetail.ts';

test('buildConfigFileItems merges config_files and scan_evidence.files without duplicates', () => {
  const items = buildConfigFileItems({
    config_files: [
      { name: 'alertmanager.yml', format: 'yaml' },
      { name: 'webhook-router.yml', format: 'yaml' },
    ],
    scan_evidence: {
      config_dir: 'config/alertmanager/',
      files: ['alertmanager.yml', 'extra.conf'],
      primary_compose_refs: [],
      companion_compose_refs: [],
    },
  });

  assert.equal(items.length, 3);
  assert.deepEqual(items[0], {
    name: 'alertmanager.yml',
    format: 'yaml',
    relativePath: 'config/alertmanager/alertmanager.yml',
    fromScanOnly: false,
  });
  assert.deepEqual(items[2], {
    name: 'extra.conf',
    format: 'conf',
    relativePath: 'config/alertmanager/extra.conf',
    fromScanOnly: true,
  });
});

test('parseComposeRef and buildComposeReferenceItems parse primary and companion refs', () => {
  assert.deepEqual(parseComposeRef('docker-compose.yaml#alertmanager', 'primary'), {
    raw: 'docker-compose.yaml#alertmanager',
    file: 'docker-compose.yaml',
    service: 'alertmanager',
    kind: 'primary',
  });
  assert.deepEqual(parseComposeRef('docker-compose-only.yml', 'companion'), {
    raw: 'docker-compose-only.yml',
    file: 'docker-compose-only.yml',
    service: '',
    kind: 'companion',
  });

  const refs = buildComposeReferenceItems({
    scan_evidence: {
      config_dir: 'config/alertmanager',
      files: [],
      primary_compose_refs: ['docker-compose.yaml#alertmanager', 'docker-compose.yaml#alertmanager'],
      companion_compose_refs: ['docker-compose-enhanced-notifications.yml#dingtalk-webhook-adapter'],
    },
  });

  assert.equal(refs.length, 2);
  assert.equal(refs[0].kind, 'primary');
  assert.equal(refs[0].service, 'alertmanager');
  assert.equal(refs[1].kind, 'companion');
  assert.equal(refs[1].file, 'docker-compose-enhanced-notifications.yml');
});

test('buildPortExposureSummary filters endpoints to target component and formats sources', () => {
  const summary = buildPortExposureSummary(
    null,
    {
      id: 1,
      key: 'victoria-metrics',
      name: 'victoria-metrics',
      display_name: 'VictoriaMetrics',
      role: '',
      origin: 'seed',
      optional: 0,
      tier: 'core',
      category: 'storage',
      description: '',
      image_ref: 'victoriametrics/victoria-metrics',
      image_source_tag: 'latest',
      digest_pending: 1,
      data_mode_applies: 0,
      health_probe: { type: 'http_endpoint', endpoint: '/health' },
      ports: [{ port: 8428, protocol: 'http', exposure: 'compose 实物端口（来源 8428:8428）' }],
      depends_on: [],
      config_files: [],
      effect_mode: 'pending_verify',
      scan_evidence: { config_dir: '', files: [], primary_compose_refs: [], companion_compose_refs: [] },
      created_at: 1,
    },
    [
      {
        host_id: 1,
        host_name: 'demo-host-01',
        component_key: 'victoria-metrics',
        instance_id: 10,
        instance_name: '[演示] victoria-metrics',
        endpoint: 'http://10.255.1.10:8428',
        source: 'derived',
      },
      {
        host_id: 1,
        host_name: 'demo-host-01',
        component_key: 'alertmanager',
        instance_id: 11,
        instance_name: '[演示] alertmanager',
        endpoint: 'http://10.255.1.10:9093',
        source: 'overridden',
      },
    ],
  );

  assert.equal(summary.declaredPorts.length, 1);
  assert.equal(summary.declaredPorts[0].port, 8428);
  assert.equal(summary.activeEndpoints.length, 1);
  assert.equal(summary.activeEndpoints[0].endpoint, 'http://10.255.1.10:8428');
  assert.equal(endpointSourceLabel('derived'), '默认端点，随实例派生');
  assert.equal(endpointSourceLabel('overridden'), '主机覆盖');
  assert.equal(endpointSourceLabel('overridden_deploy'), '部署覆盖');
});
