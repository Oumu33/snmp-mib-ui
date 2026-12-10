// ObjectPicker —— 对象多选（第四包件一·1）：设备从平台台账出清单（名＋IP＋状态点），组件实例同一套勾选；
// 两种模式统一（不再分「组件指标 / SNMP 设备指标」两个页签）。状态未知一律灰点。
import { useState } from 'react';
import {
  Activity, BarChart3, Bell, Box, Database, FileText, Flame, Gauge, Monitor,
  Network, Plug, Router, Server, Shield, Wifi, Zap,
} from 'lucide-react';
import type { PanelBuilderObject } from '../../api/client';
import { STATE_COLOR } from '@/lib/theme';
import { Input } from '@/components/ui/input';
import { useI18n } from '@/i18n';
import type { MsgKey } from '@/i18n/zh';

// 对象类型图标（构建器图形化整改）：设备按 device_type、实例按 component_key 分派；
// 图标在整行 label 内，点图标与点行同样勾选/取消（有动作、非装饰）。
const DEVICE_TYPE_ICON: Record<string, { Icon: typeof Network; key: MsgKey }> = {
  switch: { Icon: Network, key: 'pb.objtype.switch' },
  router: { Icon: Router, key: 'pb.objtype.router' },
  firewall: { Icon: Shield, key: 'pb.objtype.firewall' },
  server: { Icon: Server, key: 'pb.objtype.server' },
  host: { Icon: Server, key: 'pb.objtype.host' },
  storage: { Icon: Database, key: 'pb.objtype.storage' },
  ups: { Icon: Zap, key: 'pb.objtype.ups' },
  wireless_ac: { Icon: Wifi, key: 'pb.objtype.wireless' },
  wireless: { Icon: Wifi, key: 'pb.objtype.wireless' },
  pdu: { Icon: Plug, key: 'pb.objtype.pdu' },
};

function instanceIcon(ck: string): typeof Box {
  if (ck.includes('grafana')) return BarChart3;
  if (ck.includes('nightingale')) return Bell;
  if (ck.includes('prometheus')) return Flame;
  if (ck.includes('snmp')) return Network;
  if (ck.includes('telegraf')) return Gauge;
  if (ck.includes('vmagent')) return Activity;
  if (ck.includes('loki') || ck.includes('logs')) return FileText;
  if (ck.includes('victoria') || ck.startsWith('vm')) return Database;
  return Box;
}

export function ObjectTypeIcon({ o }: { o: PanelBuilderObject }) {
  const { t } = useI18n();
  // 图标做成带底色的 24px 座、字形 20px 深色（2026-11-28 用户亲点：16px 浅色肉眼几乎看不见）。
  if (o.kind === 'device') {
    const m = DEVICE_TYPE_ICON[(o.device_type ?? '').toLowerCase()] ?? { Icon: Monitor, key: 'pb.objtype.device' as MsgKey };
    const Icon = m.Icon;
    return (
      <span className="flex size-6 flex-none items-center justify-center rounded-md bg-[var(--accent-soft)]">
        <Icon className="size-5 text-[var(--accent-text)]" aria-label={t(m.key)}><title>{t(m.key)}</title></Icon>
      </span>
    );
  }
  const Icon = instanceIcon(o.component_key ?? '');
  return (
    <span className="flex size-6 flex-none items-center justify-center rounded-md bg-[var(--accent-soft)]">
      <Icon className="size-5 text-[var(--accent-text)]" aria-label={t('pb.objtype.instance')}><title>{o.component_key ?? t('pb.objtype.instance')}</title></Icon>
    </span>
  );
}

export function objKey(o: { kind: string; id: number }): string {
  return `${o.kind}:${o.id}`;
}

function stateKey(status: string): 'ok' | 'warn' | 'down' | 'unknown' {
  const s = (status || '').toLowerCase();
  if (['ok', 'up', 'running', 'healthy'].includes(s)) return 'ok';
  if (['warn', 'warning', 'degraded'].includes(s)) return 'warn';
  if (['down', 'failed', 'unreachable', 'error'].includes(s)) return 'down';
  return 'unknown';
}

function StatusDot({ status }: { status: string }) {
  const k = stateKey(status);
  return (
    <span
      aria-hidden
      className={`inline-block size-2 flex-none rounded-full ${k === 'unknown' ? 'border border-dashed' : ''}`}
      style={k === 'unknown' ? { borderColor: STATE_COLOR.unknown } : { background: STATE_COLOR[k] }}
    />
  );
}

function Section({ title, items, selected, onToggle }: {
  title: string;
  items: PanelBuilderObject[];
  selected: Set<string>;
  onToggle: (o: PanelBuilderObject, on: boolean) => void;
}) {
  if (items.length === 0) return null;
  return (
    <div>
      <div className="mb-1 text-[11px] font-semibold text-[var(--subtle-foreground)]">{title}</div>
      <div className="space-y-0.5">
        {items.map((o) => {
          const k = objKey(o);
          return (
            <label key={k} className="flex cursor-pointer items-center gap-2 rounded-md px-1.5 py-1 text-[12px] hover:bg-[var(--surface-active)]/60">
              <input type="checkbox" checked={selected.has(k)} onChange={(e) => onToggle(o, e.target.checked)} />
              <ObjectTypeIcon o={o} />
              <StatusDot status={o.status} />
              <span className="min-w-0 flex-1 truncate">{o.name}</span>
              <span className="flex-none text-[11px] text-muted-foreground tabular-nums">{o.ip}</span>
            </label>
          );
        })}
      </div>
    </div>
  );
}

export function ObjectPicker({ devices, instances, selected, onChange }: {
  devices: PanelBuilderObject[];
  instances: PanelBuilderObject[];
  selected: Set<string>;
  onChange: (next: Set<string>) => void;
}) {
  const { t } = useI18n();
  const [q, setQ] = useState('');
  const match = (o: PanelBuilderObject) => !q || o.name.toLowerCase().includes(q.toLowerCase()) || o.ip.includes(q);
  const fd = devices.filter(match);
  const fi = instances.filter(match);
  const toggle = (o: PanelBuilderObject, on: boolean) => {
    const next = new Set(selected);
    if (on) next.add(objKey(o)); else next.delete(objKey(o));
    onChange(next);
  };
  return (
    <div className="flex min-h-0 flex-col gap-2">
      <div className="flex items-center gap-2">
        <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('pb.objects.filter')} className="h-8 text-[12px]" />
        <span className="flex-none text-[11px] text-muted-foreground">{t('pb.objects.selected', { n: selected.size })}</span>
        {selected.size > 0 && (
          <button type="button" className="flex-none text-[11px] text-[var(--accent-text)]" onClick={() => onChange(new Set())}>{t('pb.objects.clear')}</button>
        )}
      </div>
      <div className="max-h-64 space-y-2 overflow-auto pr-1">
        <Section title={t('pb.objects.devices')} items={fd} selected={selected} onToggle={toggle} />
        <Section title={t('pb.objects.instances')} items={fi} selected={selected} onToggle={toggle} />
        {devices.length + instances.length === 0 && <div className="text-[12px] text-muted-foreground">{t('pb.objects.none')}</div>}
      </div>
    </div>
  );
}
