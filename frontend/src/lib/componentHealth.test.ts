import test from 'node:test';
import assert from 'node:assert/strict';
import {
  collectVerifiableComponentKeys,
  normalizeComponentHealthView,
  resolveComponentProbePath,
  summarizeComponentHealth,
} from './componentHealth.ts';
import type { ComponentHealthResultOut, ComponentOut } from '../api/client';
import type { DesignExtensionEntry } from './componentsFilter.ts';

const vmComp = {
  key: 'victoria-metrics',
  origin: 'seed',
  health_probe: { type: 'http_endpoint', endpoint: '/health', verified: true },
} as unknown as ComponentOut;

const lokiComp = {
  key: 'loki',
  origin: 'seed',
  health_probe: { type: 'http_endpoint', endpoint: '/ready', verified: false },
} as unknown as ComponentOut;

const ipmiComp = {
  key: 'ipmi-exporter',
  origin: 'seed',
  health_probe: { type: 'metrics_up', verified: false },
} as unknown as ComponentOut;

const topoComp = {
  key: 'topology',
  origin: 'seed',
  health_probe: { type: 'process', verified: false, note: '进程存活' },
} as unknown as ComponentOut;

const tempoExt: DesignExtensionEntry = {
  key: 'tempo',
  display_name: 'Tempo（设计扩展条目）',
  tier: 'extension',
  note: '设计扩展条目',
};

test('resolveComponentProbePath derives endpoint from health_probe accurately', () => {
  assert.equal(resolveComponentProbePath(vmComp), '/health');
  assert.equal(resolveComponentProbePath(lokiComp), '/ready');
  assert.equal(resolveComponentProbePath(ipmiComp), '/metrics');
  assert.equal(resolveComponentProbePath(topoComp), null);
  assert.equal(resolveComponentProbePath(tempoExt), null);
});

test('collectVerifiableComponentKeys skips static design extension rows', () => {
  assert.deepEqual(
    collectVerifiableComponentKeys([vmComp, lokiComp, tempoExt]),
    ['victoria-metrics', 'loki'],
  );
});

test('normalizeComponentHealthView never labels unverified or no-instance states as healthy', () => {
  const unverified = normalizeComponentHealthView(vmComp, undefined, false);
  assert.equal(unverified.state, 'unknown');
  assert.equal(unverified.label, '未核实');
  assert.equal(unverified.probePath, '/health');

  const checking = normalizeComponentHealthView(lokiComp, undefined, true);
  assert.equal(checking.state, 'checking');
  assert.equal(checking.label, '核实中');

  const noInst: ComponentHealthResultOut = {
    component_key: 'loki',
    status: 'unknown',
    probe_type: 'http_endpoint',
    endpoint_path: '/ready',
    http_code: null,
    latency_ms: null,
    target_url: '',
    message: '暂无在库部署实例，未执行探测',
    instances: [],
    checked_at: 1700000000000,
  };
  const noInstView = normalizeComponentHealthView(lokiComp, noInst, false);
  assert.equal(noInstView.state, 'unknown');
  assert.equal(noInstView.label, '无实例');
  assert.doesNotMatch(noInstView.label, /正常/);

  const okRes: ComponentHealthResultOut = {
    component_key: 'victoria-metrics',
    status: 'healthy',
    probe_type: 'http_endpoint',
    endpoint_path: '/health',
    http_code: 200,
    latency_ms: 14,
    target_url: 'http://127.0.0.1:8428/health',
    message: '1 个实例均可达',
    instances: [],
    checked_at: 1700000000000,
  };
  const okView = normalizeComponentHealthView(vmComp, okRes, false);
  assert.equal(okView.state, 'healthy');
  assert.equal(okView.label, '正常');
  assert.equal(okView.detail, '200 · 14ms');

  const downRes: ComponentHealthResultOut = {
    component_key: 'victoria-metrics',
    status: 'unhealthy',
    probe_type: 'http_endpoint',
    endpoint_path: '/health',
    http_code: 503,
    latency_ms: 9,
    target_url: 'http://10.255.1.10:8428/health',
    message: '1/1 个实例探测失败：HTTP 503',
    instances: [],
    checked_at: 1700000000000,
  };
  const downView = normalizeComponentHealthView(vmComp, downRes, false);
  assert.equal(downView.state, 'unhealthy');
  assert.equal(downView.label, '异常');
  assert.equal(downView.detail, 'HTTP 503');
});

test('summarizeComponentHealth aggregates verified rows and excludes design extensions', () => {
  const results: Record<string, ComponentHealthResultOut> = {
    'victoria-metrics': {
      component_key: 'victoria-metrics',
      status: 'healthy',
      probe_type: 'http_endpoint',
      endpoint_path: '/health',
      http_code: 200,
      latency_ms: 10,
      target_url: 'http://127.0.0.1:8428/health',
      message: 'ok',
      instances: [],
      checked_at: 1,
    },
    loki: {
      component_key: 'loki',
      status: 'unknown',
      probe_type: 'http_endpoint',
      endpoint_path: '/ready',
      http_code: null,
      latency_ms: null,
      target_url: '',
      message: '无实例',
      instances: [],
      checked_at: 1,
    },
    topology: {
      component_key: 'topology',
      status: 'unsupported',
      probe_type: 'process',
      endpoint_path: '',
      http_code: null,
      latency_ms: null,
      target_url: '',
      message: 'process',
      instances: [],
      checked_at: 1,
    },
  };
  assert.deepEqual(summarizeComponentHealth([vmComp, lokiComp, topoComp, tempoExt], results), {
    total: 3,
    healthy: 1,
    unhealthy: 0,
    unknown: 1,
    unsupported: 1,
  });
});
