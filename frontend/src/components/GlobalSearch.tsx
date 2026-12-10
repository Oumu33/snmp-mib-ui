// GlobalSearch —— 顶栏全局搜索（SPEC B14 前端消费，task-h2-search）。
// 消费 H1 的 GET /api/search：一口四组（设备/OID/主机/组件）分组面板呈现；
// 点击跳转：主机→详情页、OID→MIB 页并定位模块（/mib?module=）、设备/组件→各自列表页。
// OID 扫描面如实回显（实扫模块数；后端 truncated=true 时明示结果已截断，不装全量）。
import { useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { Binary, Boxes, Loader2, Router, Search, Server } from 'lucide-react';
import {
  globalSearch,
  type GlobalSearchComponentHit,
  type GlobalSearchDeviceHit,
  type GlobalSearchHostHit,
  type GlobalSearchOIDHit,
  type GlobalSearchOut,
} from '../api/client';
import { useI18n } from '../i18n';
import { cn } from '@/lib/utils';

type SearchData = GlobalSearchOut['data'];

const GROUP_META = [
  { key: 'devices', labelKey: 'search.group.devices', icon: Router },
  { key: 'oids', labelKey: 'search.group.oids', icon: Binary },
  { key: 'hosts', labelKey: 'search.group.hosts', icon: Server },
  { key: 'components', labelKey: 'search.group.components', icon: Boxes },
] as const;

export default function GlobalSearch() {
  const navigate = useNavigate();
  const { t } = useI18n();
  const [query, setQuery] = useState('');
  const [open, setOpen] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [data, setData] = useState<SearchData | null>(null);
  const rootRef = useRef<HTMLDivElement>(null);
  const seqRef = useRef(0);

  // 输入防抖 250ms 后查询；序号守卫丢弃过期响应（慢响应不得覆盖新结果）。
  useEffect(() => {
    const q = query.trim();
    if (!q) {
      setData(null);
      setError(null);
      setLoading(false);
      return;
    }
    setLoading(true);
    const seq = ++seqRef.current;
    const timer = setTimeout(() => {
      globalSearch(q)
        .then((r) => {
          if (seqRef.current !== seq) return;
          setData(r.data);
          setError(null);
        })
        .catch((e: unknown) => {
          if (seqRef.current !== seq) return;
          setData(null);
          setError(e instanceof Error ? e.message : t('search.failed'));
        })
        .finally(() => {
          if (seqRef.current === seq) setLoading(false);
        });
    }, 250);
    return () => clearTimeout(timer);
  }, [query]);

  // 点击组件外关闭面板。
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [open ]);

  const go = (to: string) => {
    setOpen(false);
    setQuery('');
    navigate(to);
  };

  const total = data ? Object.values(data.counts).reduce((a, b) => a + b, 0) : 0;
  const showPanel = open && query.trim() !== '';

  return (
    <div ref={rootRef} className="relative">
      <Search className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2" />
      <input
        value={query}
        onChange={(e) => {
          setQuery(e.target.value);
          setOpen(true);
        }}
        onFocus={() => setOpen(true)}
        onKeyDown={(e) => {
          if (e.key === 'Escape') {
            setOpen(false);
            setQuery('');
          }
        }}
        placeholder={t('search.placeholder')}
        className="border-input bg-[var(--surface-input)] focus:border-ring h-8 w-72 rounded-xl border pr-8 pl-8 text-[13px] text-foreground outline-none transition-[color,border-color,box-shadow] placeholder:text-[var(--subtle-foreground)] focus:ring-2 focus:ring-ring/25"
        aria-label={t('search.aria')}
      />
      {loading && <Loader2 className="text-muted-foreground absolute top-1/2 right-2.5 size-4 -translate-y-1/2 animate-spin" />}
      {showPanel && (
        <div className="bg-popover text-popover-foreground border-[var(--border-strong)] absolute top-full right-0 z-50 mt-2 max-h-[70vh] w-[26rem] overflow-auto rounded-2xl border shadow-[0_10px_30px_rgba(110,80,50,0.16)]">
          {error && <div className="text-[var(--state-down-text)] px-3 py-3 text-[13px]">{t('search.failedWith', { err: error })}</div>}
          {!error && data && total === 0 && (
            <div className="text-muted-foreground px-3 py-3 text-[13px]">{t('search.noResults')}</div>
          )}
          {!error &&
            data &&
            GROUP_META.map(({ key, labelKey, icon: Icon }) => {
              const rows = data.groups[key] ?? [];
              if (rows.length === 0) return null;
              return (
                <div key={key} className="border-b border-border last:border-b-0">
                  <div className="text-muted-foreground flex items-center gap-1.5 bg-muted/40 px-3 py-1.5 text-[11px] font-medium tracking-wide">
                    <Icon className="size-3.5 text-[var(--accent-text)]" />
                    {t(labelKey)}
                    <span className="text-muted-foreground/70 tabular-nums">{data.counts[key] ?? rows.length}</span>
                  </div>
                  {key === 'devices' &&
                    (rows as GlobalSearchDeviceHit[]).map((d) => (
                      <Row key={d.id} onClick={() => go('/devices')} title={d.name} meta={[d.mgmt_ip, d.vendor, d.model, d.site].filter(Boolean).join(' · ')} />
                    ))}
                  {key === 'oids' &&
                    (rows as GlobalSearchOIDHit[]).map((o, i) => (
                      <Row
                        key={`${o.module}-${o.oid}-${i}`}
                        onClick={() => go(`/mib?module=${encodeURIComponent(o.module)}`)}
                        title={o.name}
                        meta={`${o.oid} · ${o.module}`}
                      />
                    ))}
                  {key === 'hosts' &&
                    (rows as GlobalSearchHostHit[]).map((h) => (
                      <Row key={h.id} onClick={() => go(`/hosts/${h.id}`)} title={h.name} meta={[h.mgmt_ip, h.os, h.site].filter(Boolean).join(' · ')} />
                    ))}
                  {key === 'components' &&
                    (rows as GlobalSearchComponentHit[]).map((cp) => (
                      <Row
                        key={cp.id}
                        onClick={() => go('/components')}
                        title={cp.display_name || cp.name}
                        meta={[cp.key, cp.category].filter(Boolean).join(' · ')}
                      />
                    ))}
                </div>
              );
            })}
          {!error && data && data.oid_scan && (
            <div className="text-muted-foreground bg-muted/40 px-3 py-2 text-xs">
              {data.oid_scan.unavailable
                ? t('search.oidUnavailable', { err: data.oid_scan.unavailable })
                : `${t('search.oidScanned', { n: data.oid_scan.modules_scanned })}${data.oid_scan.truncated ? t('search.oidTruncated') : ''}`}
            </div>
          )}
          {!error && !data && loading && <div className="text-muted-foreground px-3 py-3 text-sm">{t('search.searching')}</div>}
        </div>
      )}
    </div>
  );
}

function Row({ title, meta, onClick }: { title: string; meta?: string; onClick: () => void }) {
  return (
    <button
      onClick={onClick}
      className={cn('hover:bg-accent block w-full cursor-pointer px-3 py-1.5 text-left outline-none')}
    >
      <span className="block truncate text-sm">{title}</span>
      {meta && <span className="text-muted-foreground block truncate text-xs">{meta}</span>}
    </button>
  );
}
