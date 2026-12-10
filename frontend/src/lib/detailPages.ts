// 其余 13 个管理与明细页面的纯辅助函数（日期窗校验、凭据巡检权限判断、终判标签映射、登录回跳安全校验）。
import { libT } from '../i18n/libt.ts';

export type AuditWindowResult =
  | { ok: true; fromMs?: number; toMs?: number }
  | { ok: false; error: string };

/**
 * 校验审计筛选的起止时间（datetime-local 字符串）。
 * 禁止将 NaN 或 起 > 止 传给后端。
 */
export function validateAuditWindow(fromStr: string, toStr: string): AuditWindowResult {
  let fromMs: number | undefined;
  let toMs: number | undefined;

  if (fromStr.trim()) {
    const ms = new Date(fromStr).getTime();
    if (Number.isNaN(ms)) return { ok: false, error: libT('dpx.audit.err.invalidStart') };
    fromMs = ms;
  }
  if (toStr.trim()) {
    const ms = new Date(toStr).getTime();
    if (Number.isNaN(ms)) return { ok: false, error: libT('dpx.audit.err.invalidEnd') };
    toMs = ms;
  }
  if (fromMs !== undefined && toMs !== undefined && fromMs > toMs) {
    return { ok: false, error: libT('dpx.audit.err.startAfterEnd') };
  }
  return { ok: true, fromMs, toMs };
}

/**
 * 判断某凭据行在当前角色下是否可执行「SNMP 巡检」（POST /api/credentials/:id/check）。
 * 后端对 device_config_ssh 返回 422（不支持 SNMP 会话），对 viewer 返回 403。
 */
export function canInspectCredential(kind: string, role: string | null): { allowed: boolean; reason?: string } {
  if (role === 'viewer') {
    return { allowed: false, reason: libT('dpx.cred.inspect.viewer') };
  }
  // H14：SSH 类凭据可巡检（对引用主机做真实密钥认证尝试）；api_token 无目标
  // 端点语义，如实标注不支持。
  if (kind === 'api_token') {
    return { allowed: false, reason: libT('dpx.cred.inspect.apiToken') };
  }
  return { allowed: true };
}

export interface VerdictMeta {
  label: string;
  badgeClass: string;
}

/**
 * 映射任务事件 verify verdict。
 * 未知终判严禁涂绿或误标为 suspended。
 */
export function verifyVerdictMeta(verdict: string): VerdictMeta {
  switch (verdict) {
    case 'verified':
      return {
        label: libT('dpx.verdict.verified'),
        badgeClass: 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]',
      };
    case 'failed':
      return {
        label: libT('dpx.verdict.failed'),
        badgeClass: 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]',
      };
    case 'suspended':
      return {
        label: libT('dpx.verdict.suspended'),
        badgeClass: 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]',
      };
    default:
      return {
        label: verdict ? libT('dpx.verdict.unknown', { v: verdict }) : libT('dpx.fmt.unknown'),
        badgeClass: 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
      };
  }
}

/**
 * 防止 ?next= 跳转到外部域或协议相对路径。
 */
export function sanitizeLoginNext(raw: string | null): string {
  if (!raw) return '/';
  const trimmed = raw.trim();
  if (!trimmed.startsWith('/') || trimmed.startsWith('//')) return '/';
  return trimmed;
}
