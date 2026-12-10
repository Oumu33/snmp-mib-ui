// 类型A 入口聚合页共享原语（redesign 第三轮，照 ref-tools.jpg）：
// 胶囊分段标签（全部 / 收藏 / 最近使用 / 常用）+ 分组标题带计数 + 入口卡（彩色图标块＋名称＋一句话说明＋右箭头＋右上收藏星）。
// 收藏 / 最近使用 / 使用次数仅存 localStorage（不动后端）；卡片点击行为由页面传入（仍进原有功能/详情）。
import { useCallback, useState, type ReactNode } from 'react';
import { ArrowRight, Star, type LucideIcon } from 'lucide-react';
import { useI18n } from '@/i18n';
import { cn } from '@/lib/utils';

export type EntryTab = 'all' | 'fav' | 'recent' | 'frequent';

// 入口页胶囊标签（全部/收藏/最近使用/常用）随各页词条本地化（comp.tab.* / mib.tab.*）；
// 旧的中英文单轨常量已移除，防止未来误用回单轨中文。

interface EntryPrefs {
  fav: string[];
  recent: string[]; // 最新在前，最多 12
  uses: Record<string, number>;
}

function readPrefs(ns: string): EntryPrefs {
  try {
    const raw = localStorage.getItem(`mibui.entry.${ns}`);
    if (raw) {
      const v = JSON.parse(raw) as Partial<EntryPrefs>;
      return { fav: v.fav ?? [], recent: v.recent ?? [], uses: v.uses ?? {} };
    }
  } catch {
    /* ignore */
  }
  return { fav: [], recent: [], uses: {} };
}

/** 收藏 / 最近使用 / 常用（使用次数 ≥2 的前 12 个）——纯前端偏好 */
export function useEntryPrefs(ns: string) {
  const [prefs, setPrefs] = useState<EntryPrefs>(() => readPrefs(ns));
  const save = useCallback(
    (fn: (p: EntryPrefs) => EntryPrefs) =>
      setPrefs((p) => {
        const n = fn(p);
        try {
          localStorage.setItem(`mibui.entry.${ns}`, JSON.stringify(n));
        } catch {
          /* ignore */
        }
        return n;
      }),
    [ns],
  );
  const toggleFav = useCallback(
    (id: string) => save((p) => ({ ...p, fav: p.fav.includes(id) ? p.fav.filter((x) => x !== id) : [...p.fav, id] })),
    [save],
  );
  const touch = useCallback(
    (id: string) =>
      save((p) => ({
        ...p,
        recent: [id, ...p.recent.filter((x) => x !== id)].slice(0, 12),
        uses: { ...p.uses, [id]: (p.uses[id] ?? 0) + 1 },
      })),
    [save],
  );
  const frequent = Object.entries(prefs.uses)
    .filter(([, n]) => n >= 2)
    .sort((a, b) => b[1] - a[1])
    .slice(0, 12)
    .map(([id]) => id);
  const isFav = (id: string) => prefs.fav.includes(id);
  /** 按标签过滤；recent / frequent 保持其自身顺序 */
  function filterByTab<T>(items: T[], tab: EntryTab, idOf: (t: T) => string): T[] {
    if (tab === 'all') return items;
    if (tab === 'fav') return items.filter((t) => prefs.fav.includes(idOf(t)));
    const order = tab === 'recent' ? prefs.recent : frequent;
    const m = new Map(items.map((t) => [idOf(t), t]));
    return order.map((id) => m.get(id)).filter((t): t is T => t !== undefined);
  }
  const counts = (ids: string[]) => {
    const set = new Set(ids);
    return {
      all: ids.length,
      fav: prefs.fav.filter((x) => set.has(x)).length,
      recent: prefs.recent.filter((x) => set.has(x)).length,
      frequent: frequent.filter((x) => set.has(x)).length,
    } as Record<EntryTab, number>;
  };
  return { toggleFav, touch, isFav, filterByTab, counts };
}

export function PillTabs<K extends string>({
  value,
  onChange,
  options,
  className,
}: {
  value: K;
  onChange: (k: K) => void;
  options: Array<{ key: K; label: ReactNode; count?: number }>;
  className?: string;
}) {
  return (
    <div className={cn('pill-bar', className)} role="tablist">
      {options.map((o) => (
        <button
          key={o.key}
          type="button"
          role="tab"
          aria-selected={value === o.key}
          data-active={value === o.key}
          className="pill"
          onClick={() => onChange(o.key)}
        >
          {o.label}
          {o.count != null && <span className="pill-count">{o.count}</span>}
        </button>
      ))}
    </div>
  );
}

export function EntryGroup({ title, count, children }: { title: ReactNode; count: number; children: ReactNode }) {
  const { t } = useI18n();
  return (
    <section className="space-y-2.5">
      <h3 className="flex items-baseline gap-2 text-[15px] font-bold text-foreground">
        {title}
        <span className="text-xs font-medium text-muted-foreground tabular-nums">{t('ep.count', { n: count })}</span>
      </h3>
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">{children}</div>
    </section>
  );
}

// 柔和图标块配色（非状态色：紫 / 靛 / 蓝 / 粉 / 青 / 橙褐），按分组名稳定取色
const ICON_TONES = [
  'bg-[#EEEBFE] text-[#6C5CE7]',
  'bg-[#E9EEFE] text-[#4F6FE0]',
  'bg-[#FBEAF3] text-[#C2558F]',
  'bg-[#E5F4F6] text-[#2F8E9C]',
  'bg-[#F3EEFE] text-[#8E5CD9]',
  'bg-[#FBF0E6] text-[#B8742F]',
];
export function toneOf(seed: string): string {
  let h = 0;
  for (let i = 0; i < seed.length; i++) h = (h * 31 + seed.charCodeAt(i)) >>> 0;
  return ICON_TONES[h % ICON_TONES.length];
}

export function EntryCard({
  icon: Icon,
  tone,
  title,
  desc,
  badges,
  extra,
  actions,
  fav,
  onToggleFav,
  hideFav = false,
  onOpen,
  selected = false,
  testId,
}: {
  icon: LucideIcon;
  tone: string;
  title: ReactNode;
  desc: ReactNode;
  badges?: ReactNode;
  /** 卡内附加信息（状态、计数等） */
  extra?: ReactNode;
  /** 卡内操作入口（原有功能按钮：版本管理 / 启停 等），点击不触发 onOpen */
  actions?: ReactNode;
  fav: boolean;
  onToggleFav: () => void;
  /** hideFav 隐藏收藏星标（组件库 2026-12-09 瘦身：去掉消费级收藏摆设；MIB 库页不传、保持原样） */
  hideFav?: boolean;
  onOpen: () => void;
  selected?: boolean;
  testId?: string;
}) {
  const { t } = useI18n();
  return (
    <div
      role="button"
      tabIndex={0}
      data-testid={testId}
      onClick={onOpen}
      onKeyDown={(e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          onOpen();
        }
      }}
      className={cn('entry-card group', selected && 'border-primary/60 ring-2 ring-primary/20')}
    >
      <span className={cn('entry-icon', tone)}>
        <Icon className="size-5" />
      </span>
      <div className="min-w-0 flex-1 pr-6">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="truncate text-[14px] font-semibold text-foreground">{title}</span>
          {badges}
        </div>
        <div className="mt-0.5 line-clamp-2 text-xs leading-snug text-muted-foreground">{desc}</div>
        {extra && <div className="mt-1.5">{extra}</div>}
        {actions && (
          <div className="mt-2 flex flex-wrap gap-1.5" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
            {actions}
          </div>
        )}
      </div>
      <ArrowRight className="size-4 flex-none text-[var(--subtle-foreground)] transition-transform group-hover:translate-x-0.5 group-hover:text-primary" />
      {!hideFav && (
      <button
        type="button"
        aria-label={fav ? t('ep.fav.remove') : t('ep.fav.add')}
        aria-pressed={fav}
        onClick={(e) => {
          e.stopPropagation();
          onToggleFav();
        }}
        className="absolute top-2.5 right-2.5 flex size-6 cursor-pointer items-center justify-center rounded-lg text-[var(--subtle-foreground)] hover:bg-[var(--surface-active)] hover:text-primary"
      >
        <Star className={cn('size-4', fav && 'fill-primary text-primary')} />
      </button>
      )}
    </div>
  );
}
