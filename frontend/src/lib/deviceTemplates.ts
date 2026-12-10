// 设备配置模板纯逻辑（ 件一·7 双语化； 面3 入字典）：用户可见字符串走字典键（tpl.*），
// libT 按当前语言取词；这些函数只在渲染/交互期被调用，切语言即时生效。
// node:test 未设语言时恒为中文，既有断言不变。
import type { MsgKey } from '../i18n/zh';
import { libT } from '../i18n/libt.ts';
import type { TemplateWriteIn, TplKind, TplScope } from '../api/client';

export const TPL_KINDS: readonly TplKind[] = [
  'snmp_enable',
  'trap_target',
  'syslog',
  'ntp',
  'mgmt_network',
];

// 类别/作用域 → 字典键（文案一律走字典； 面3）。TPL_SCOPE_LABEL 保持导出
// （DeviceConfigTemplatesPage 以 Object.keys 枚举作用域；显示一律走 tplScopeLabel 取词）。
const TPL_KIND_KEY: Record<TplKind, MsgKey> = {
  snmp_enable: 'tpl.kind.snmp_enable',
  trap_target: 'tpl.kind.trap_target',
  syslog: 'tpl.kind.syslog',
  ntp: 'tpl.kind.ntp',
  mgmt_network: 'tpl.kind.mgmt_network',
};

export const TPL_SCOPE_LABEL: Record<TplScope, MsgKey> = {
  global: 'tpl.scope.global',
  group: 'tpl.scope.group',
  host: 'tpl.scope.host',
  device: 'tpl.scope.device',
  target: 'tpl.scope.target',
};

/** 模板类别双语名（渲染期取词） */
export function tplKindLabel(k: TplKind): string {
  return TPL_KIND_KEY[k] ? libT(TPL_KIND_KEY[k]) : k;
}

/** 变量作用域双语名 */
export function tplScopeLabel(s: TplScope): string {
  return TPL_SCOPE_LABEL[s] ? libT(TPL_SCOPE_LABEL[s]) : s;
}

export interface TemplateFormState {
  id: number | null;
  name: string;
  kind: TplKind;
  vendor: string;
  models: string;
  body: string;
  enabled: boolean;
  description: string;
}

export const EMPTY_TEMPLATE_FORM: TemplateFormState = {
  id: null,
  name: '',
  kind: 'snmp_enable',
  vendor: '',
  models: '',
  body: '',
  enabled: false,
  description: '',
};

export interface EnabledStateMeta {
  state: 'enabled' | 'disabled' | 'unknown';
  label: string;
  isEnabled: boolean | null;
  badgeClass: string;
}

// 状态语义：启用=绿；停用/未知=中性灰（未知绝不许用绿色）
export function templateEnabledMeta(enabled: unknown): EnabledStateMeta {
  if (enabled === true || enabled === 1) {
    return {
      state: 'enabled',
      label: libT('tpl.state.enabled'),
      isEnabled: true,
      badgeClass:
        'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]',
    };
  }
  if (enabled === false || enabled === 0) {
    return {
      state: 'disabled',
      label: libT('tpl.state.disabled'),
      isEnabled: false,
      badgeClass:
        'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
    };
  }
  return {
    state: 'unknown',
    label: libT('tpl.state.unknown'),
    isEnabled: null,
    badgeClass:
      'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
  };
}

export function validateTemplateForm(form: Pick<TemplateFormState, 'name' | 'kind' | 'body'>): string | null {
  if (!form.name.trim()) {
    return libT('tpl.err.nameRequired');
  }
  if (!TPL_KINDS.includes(form.kind)) {
    return libT('tpl.err.kindInvalid', { kinds: TPL_KINDS.join(' / ') });
  }
  if (!form.body.trim()) {
    return libT('tpl.err.bodyRequired');
  }
  return null;
}

export function buildTemplateCreatePayload(form: TemplateFormState): TemplateWriteIn {
  const vendor = form.vendor.trim();
  const models = form.models.trim();
  const description = form.description.trim();
  return {
    name: form.name.trim(),
    kind: form.kind,
    vendor: vendor ? vendor : null,
    applicable_models: models ? models : null,
    body: form.body,
    engine: 'go_text_template',
    enabled: form.enabled ? 1 : 0,
    description: description ? description : null,
  };
}

export function buildTemplateTogglePayload(currentEnabled: unknown): {
  targetEnabled: 0 | 1;
  actionLabel: string;
  payload: { enabled: 0 | 1 };
} {
  const meta = templateEnabledMeta(currentEnabled);
  const next: 0 | 1 = meta.isEnabled === true ? 0 : 1;
  return {
    targetEnabled: next,
    actionLabel: next === 1 ? libT('tpl.toggle.enable') : libT('tpl.toggle.disable'),
    payload: { enabled: next },
  };
}

export function formatTemplateApiError(err: unknown, actionLabel: string): string {
  if (err && typeof err === 'object') {
    const maybe = err as { status?: unknown; body?: { code?: unknown; message?: unknown }; message?: unknown };
    const status = typeof maybe.status === 'number' ? maybe.status : null;
    const code = maybe.body && typeof maybe.body.code === 'string' ? maybe.body.code : null;
    const msg =
      maybe.body && typeof maybe.body.message === 'string' && maybe.body.message
        ? maybe.body.message
        : typeof maybe.message === 'string' && maybe.message
          ? maybe.message
          : libT('tpl.err.requestFailed');
    const meta = [status ? `HTTP ${status}` : null, code].filter(Boolean).join(' / ');
    return meta
      ? libT('tpl.err.patternMeta', { a: actionLabel, m: meta, msg })
      : libT('tpl.err.patternPlain', { a: actionLabel, msg });
  }
  return libT('tpl.err.patternPlain', { a: actionLabel, msg: String(err) });
}

export function formatToggleSuccessMessage(
  prev: { name: string; version: number },
  next: { name: string; version: number; enabled: unknown },
  backendNote?: string,
): string {
  const nextMeta = templateEnabledMeta(next.enabled);
  const stateWord = nextMeta.state === 'unknown' ? libT('tpl.saved.updated') : libT('tpl.saved.stateWord', { w: nextMeta.label });
  const base = libT('tpl.saved.pattern', { w: stateWord, n: next.name, v: next.version, p: prev.version });
  return backendNote ? `${base} — ${backendNote}` : base;
}
