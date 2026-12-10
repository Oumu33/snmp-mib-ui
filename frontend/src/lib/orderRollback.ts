// 件2 整单回滚 / 件5 升级换版 前端纯逻辑（无副作用；node:test 覆盖）。
// 判定口径与后端一致只做「入口是否出现」的预筛：真正能否回滚、回到哪一版、为何不回滚，一律以
// GET /api/deploy-orders/:id/rollback-preview 的返回为准（前端不预判版本、不编造原因）。
import type { CarryHunkOut, OrderRollbackPreviewOut, RollbackPreviewConfigOut, RollbackPreviewItemOut } from '../api/client';
import type { Tone } from './configManagement';
// 标签双语（ 面6 入字典）：文案一律走字典键（orb.*），libT 渲染/调用期取词。
import { libT } from '../i18n/libt.ts';

// 订单类型 → 字典键（getter 形态保持 Record<string, string> 消费面，渲染期经 libT 现取词）。
export const ORDER_TYPE_LABEL: Record<string, string> = {
  get install() { return libT('orb.type.install'); },
  get upgrade() { return libT('orb.type.upgrade'); },
  get uninstall() { return libT('orb.type.uninstall'); },
  get config_update() { return libT('orb.type.config_update'); },
  get rollback() { return libT('orb.type.rollback'); },
};

const ROLLBACKABLE_TYPES = new Set(['install', 'upgrade', 'config_update']);
const ROLLBACKABLE_STATUS = new Set(['succeeded', 'partial_failed']);

/** 订单行是否出现「整单回滚」入口（类型与终态预筛；细节以预览为准）。 */
export function canOfferRollback(o: { order_type: string; status: string }): boolean {
  return ROLLBACKABLE_TYPES.has(o.order_type) && ROLLBACKABLE_STATUS.has(o.status);
}

export interface RollbackSummary {
  restore: number;
  skip: number;
  blocked: string | null;
  inFlight: number | null;
  canConfirm: boolean;
}

export function summarizeRollback(pv: OrderRollbackPreviewOut): RollbackSummary {
  const restore = pv.items.filter((i) => i.action === 'restore').length;
  const skip = pv.items.length - restore;
  const blocked = pv.blocked ? pv.blocked : null;
  const inFlight = pv.in_flight_order_id ? pv.in_flight_order_id : null;
  return { restore, skip, blocked, inFlight, canConfirm: !blocked && !inFlight && pv.restorable > 0 };
}

/** 单项版本去向：「v0.29.1 → v0.26.0（来自订单 #3）」；版本不动返回「—」。 */
export function versionMove(it: RollbackPreviewItemOut): string {
  if (!it.to_version) return '—';
  const from = it.from_version || libT('orb.move.notRegistered');
  const src = it.prev_order_id ? libT('orb.move.fromOrder', { id: it.prev_order_id }) : '';
  return `${from} → ${it.to_version}${src}`;
}

/** 单项配置去向：写回哪一版 / 保持现状（原因由后端给出）。 */
export function configMove(c: RollbackPreviewConfigOut | null | undefined): { text: string; tone: Tone } {
  if (!c) return { text: libT('orb.config.untouched'), tone: 'unknown' };
  if (c.action === 'restore') {
    const to = c.to_version_no ? `v${c.to_version_no}` : `#${c.to_version_id ?? '—'}`;
    const promote = c.promote_active ? libT('orb.config.promote') : '';
    return { text: libT('orb.config.writeBack', { to, promote }), tone: 'ok' };
  }
  return {
    text: c.reason ? libT('orb.config.keptWith', { reason: c.reason }) : libT('orb.config.kept'),
    tone: 'unknown',
  };
}

/** 差异块状态标记。 */
export function hunkMeta(h: CarryHunkOut): { label: string; tone: Tone } {
  if (h.kind === 'difference') return { label: libT('orb.hunk.different'), tone: 'unknown' };
  if (h.status === 'conflict') return { label: libT('orb.hunk.conflict'), tone: 'warn' };
  return { label: libT('orb.hunk.safe'), tone: 'ok' };
}

/** 缺省勾选（后端 default_carry）。 */
export function defaultAccept(hunks: CarryHunkOut[]): number[] {
  return hunks.filter((h) => h.default_carry).map((h) => h.id);
}

/** 勾选切换（保持升序，便于提交与比较）。 */
export function toggleAccept(cur: number[], id: number): number[] {
  const set = new Set(cur);
  if (set.has(id)) set.delete(id);
  else set.add(id);
  return [...set].sort((a, b) => a - b);
}

/** 冲突块数（确认按钮旁提示用）。 */
export function conflictCount(hunks: CarryHunkOut[]): number {
  return hunks.filter((h) => h.status === 'conflict').length;
}
