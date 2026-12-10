// 采集质量页（B11 L1）：数据只来自 GET /api/quality/silent-devices——
// 即 health_observations 最近一轮四源合成的投影（静默设备/静默实例/数据新鲜度/缺失 series），
// 本页不另起判定、不编数据。无合成记录或加载报错时，绝不用绿色或「正常」表示未知状态。
import { InfoTip } from '../components/InfoTip';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  CheckCircle2,
  Eye,
  EyeOff,
  Gauge,
  PlayCircle,
  RefreshCw,
} from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  getQualitySilentDevices,
  runHealthSynthesis,
  fmtTime,
  type QualityOut,
  type QualityDeviceRow,
  type QualityInstanceRow,
  type QualityMissingSeries,
} from '../api/client';
import { useI18n } from '@/i18n';
import { tr } from '../i18n/tr';
import { DataTable } from '../components/DataTable';
import { StatCard, StatCardGrid } from '../components/StatBlock';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import {
  deriveQualitySummary,
  filterFreshnessByState,
  formatOpsApiError,
  qualityStateMeta,
} from '../lib/opsPages';

function QualityStateBadge({ state }: { state: string | null | undefined }) {
  const meta = qualityStateMeta(state);
  return (
    <Badge variant="outline" className={meta.badgeClass}>
      {meta.label}
    </Badge>
  );
}

export default function QualityPage({ role }: { role: string | null }) {
  const { t, lang } = useI18n();
  const canRun = role === 'admin' || role === 'operator';
  const [q, setQ] = useState<QualityOut | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);

  const [freshnessFilter, setFreshnessFilter] = useState('all');
  const [expandedKey, setExpandedKey] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const r = await getQualitySilentDevices();
      setQ(r.data);
      setError(null);
    } catch (e) {
      setError(formatOpsApiError(e, tr('加载采集质量', 'Load collection quality')));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const doRun = async () => {
    setBusy(true);
    setNotice(null);
    setError(null);
    try {
      const r = await runHealthSynthesis();
      const counts = r.data.counts ?? {};
      const countText =
        Object.entries(counts)
          .map(([k, v]) => `${k}=${v}`)
          .join(lang === 'en' ? ', ' : '，') || t('qa.synth.noCounts');
      setNotice(
        t('qa.synth.done', {
          time: fmtTime(r.data.computed_at),
          reachable: r.data.vm_reachable ? t('qa.yes') : t('qa.no'),
          counts: countText,
        }),
      );
      await load();
    } catch (e) {
      setError(formatOpsApiError(e, t('qa.action.synth')));
    } finally {
      setBusy(false);
    }
  };

  const summary = useMemo(() => deriveQualitySummary(q, error), [q, error]);
  const filteredFreshness = useMemo(
    () => filterFreshnessByState(q?.freshness ?? [], freshnessFilter),
    [q?.freshness, freshnessFilter],
  );

  const buildDeviceColumns = (
    tableTag: string,
    showState: boolean,
  ): ColumnDef<QualityDeviceRow>[] => {
    const cols: ColumnDef<QualityDeviceRow>[] = [
      {
        accessorKey: 'device_id',
        header: t('qa.col.deviceId'),
        cell: ({ getValue }) => (
          <span className="font-mono text-xs tabular-nums">#{getValue<number>()}</span>
        ),
      },
      {
        accessorKey: 'device_name',
        header: t('qa.col.device'),
        cell: ({ getValue }) =>
          getValue<string>() || t('qa.noProfile'),
      },
      {
        accessorKey: 'collect_cycle_sec',
        header: t('qa.col.cycle'),
        cell: ({ getValue }) =>
          getValue<number | null>() ? `${getValue<number>()}s` : '—',
      },
      {
        accessorKey: 'last_sample_at',
        header: t('qa.col.lastSample'),
        cell: ({ getValue }) =>
          getValue<number | null>() ? (
            <span className="font-mono text-xs tabular-nums">
              {fmtTime(getValue<number>())}
            </span>
          ) : (
            t('qa.noSample')
          ),
      },
    ];
    if (showState) {
      cols.push({
        accessorKey: 'state',
        header: t('qa.col.state'),
        cell: ({ row }) => <QualityStateBadge state={row.original.state} />,
      });
    }
    cols.push({
      accessorKey: 'evidence',
      header: t('qa.col.evidence'),
      enableSorting: false,
      cell: ({ row }) => (
        <span className="text-muted-foreground block max-w-lg truncate text-xs" title={row.original.evidence}>
          {row.original.evidence || '—'}
        </span>
      ),
    });
    cols.push({
      id: 'actions',
      header: t('qa.col.detail'),
      enableSorting: false,
      cell: ({ row }) => {
        const k = `${tableTag}-${row.original.device_id}-${row.original.node_id}`;
        const open = expandedKey === k;
        return (
          <Button
            variant={open ? 'secondary' : 'outline'}
            size="sm"
            className="h-7 gap-1 px-2 text-xs"
            onClick={() => setExpandedKey(open ? null : k)}
          >
            {open ? <EyeOff className="size-3" /> : <Eye className="size-3" />}
            {open ? t('qa.collapse') : t('qa.view')}
          </Button>
        );
      },
    });
    return cols;
  };

  const instanceColumns: ColumnDef<QualityInstanceRow>[] = [
    {
      accessorKey: 'instance_id',
      header: t('qa.col.instanceId'),
      cell: ({ getValue }) => (
        <span className="font-mono text-xs tabular-nums">#{getValue<number>()}</span>
      ),
    },
    {
      accessorKey: 'component_key',
      header: t('qa.col.component'),
      cell: ({ getValue }) => getValue<string>() || '—',
    },
    {
      accessorKey: 'host_id',
      header: t('qa.col.hostId'),
      cell: ({ getValue }) => (getValue<number>() ? `#${getValue<number>()}` : '—'),
    },
    {
      accessorKey: 'state',
      header: t('qa.col.state'),
      cell: ({ row }) => <QualityStateBadge state={row.original.state} />,
    },
    {
      accessorKey: 'last_sample_at',
      header: t('qa.col.lastSample'),
      cell: ({ getValue }) =>
        getValue<number | null>() ? (
          <span className="font-mono text-xs tabular-nums">
            {fmtTime(getValue<number>())}
          </span>
        ) : (
          t('qa.noSample')
        ),
    },
    {
      accessorKey: 'evidence',
      header: t('qa.col.evidence'),
      enableSorting: false,
      cell: ({ row }) => (
        <span className="text-muted-foreground block max-w-lg truncate text-xs" title={row.original.evidence}>
          {row.original.evidence || '—'}
        </span>
      ),
    },
    {
      id: 'actions',
      header: t('qa.col.detail'),
      enableSorting: false,
      cell: ({ row }) => {
        const k = `inst-${row.original.instance_id}`;
        const open = expandedKey === k;
        return (
          <Button
            variant={open ? 'secondary' : 'outline'}
            size="sm"
            className="h-7 gap-1 px-2 text-xs"
            onClick={() => setExpandedKey(open ? null : k)}
          >
            {open ? <EyeOff className="size-3" /> : <Eye className="size-3" />}
            {open ? t('qa.collapse') : t('qa.view')}
          </Button>
        );
      },
    },
  ];

  const missingColumns: ColumnDef<QualityMissingSeries>[] = [
    {
      accessorKey: 'node_ref',
      header: t('qa.col.object'),
      cell: ({ getValue }) => <code className="text-xs">{getValue<string>()}</code>,
    },
    {
      accessorKey: 'selector',
      header: t('qa.col.selector'),
      cell: ({ row }) => <code className="text-xs break-all">{row.original.selector}</code>,
    },
    {
      accessorKey: 'reason',
      header: t('qa.col.reason'),
      enableSorting: false,
      cell: ({ row }) => {
        // 判定来源：后端 reason 文案以「设备新鲜度」开头即源四，否则按数据面（源三）呈现——判定逻辑不动
        const src = row.original.reason.startsWith('设备新鲜度')
          ? t('qa.source.freshness')
          : t('qa.source.dataPlane');
        return (
          <span className="text-muted-foreground block max-w-xl whitespace-normal text-xs">
            [{src}] {row.original.reason}
          </span>
        );
      },
    },
  ];

  const renderDeviceDetail = (r: QualityDeviceRow) => (
    <div className="space-y-2 whitespace-normal text-xs">
      <div className="flex flex-wrap items-center gap-x-6 gap-y-1.5">
        <div>
          <span className="text-muted-foreground">{t('qa.detail.deviceNode')}</span>
          <span className="font-mono text-foreground">device:{r.device_id} / node:{r.node_id}</span>
        </div>
        <div>
          <span className="text-muted-foreground">{t('qa.detail.deviceName')}</span>
          <span className="text-foreground">{r.device_name || t('qa.noProfile')}</span>
        </div>
        <div className="flex items-center gap-1.5">
          <span className="text-muted-foreground">{t('qa.detail.srcState')}</span>
          <QualityStateBadge state={r.state} />
        </div>
        <div>
          <span className="text-muted-foreground">{t('qa.detail.cycle')}</span>
          <span className="font-mono text-foreground">
            {r.collect_cycle_sec ? `${r.collect_cycle_sec}s` : '—'}
          </span>
        </div>
        <div>
          <span className="text-muted-foreground">{t('qa.detail.lastSample')}</span>
          <span className="font-mono text-foreground">
            {r.last_sample_at ? fmtTime(r.last_sample_at) : t('qa.noSample')}
          </span>
        </div>
      </div>
      <pre className="bg-background border-border overflow-auto rounded-xl border p-2.5 font-mono text-xs text-foreground">
        {r.evidence || t('qa.detail.noEvidence')}
      </pre>
    </div>
  );

  const emptyPlaceholder = error
    ? t('qa.empty.queryFailed')
    : q && !q.available
      ? t('qa.empty.noSynth')
      : null;

  return (
    <div className="workbench-page flex-1 space-y-4 overflow-auto p-1">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <Gauge className="size-5 text-[var(--accent-text)]" />
          <h1 className="text-lg font-semibold text-foreground">{t('qa.title')}</h1>
          <Badge variant="outline" className={summary.vmReachableClass}>
            {summary.vmReachableText}
          </Badge>
          <span className="text-muted-foreground text-xs">
            {t('qa.computedAt')}{q?.computed_at ? fmtTime(q.computed_at) : t('qa.computedNone')}
          </span>
        </div>
        <div className="flex items-center gap-2">
          <Button variant="outline" size="sm" disabled={loading || busy} onClick={() => void load()}>
            <RefreshCw className={`size-3.5 ${loading ? 'animate-spin' : ''}`} />
            {t('qa.refresh')}
          </Button>
          {canRun && (
            <Button onClick={() => void doRun()} disabled={busy} size="sm">
              {busy ? <RefreshCw className="size-3.5 animate-spin" /> : <PlayCircle className="size-3.5" />}
              {busy ? t('qa.synth.running') : t('qa.synth.run')}
            </Button>
          )}
        </div>
      </div>

      <StatCardGrid>
        <StatCard
          label={t('qa.stat.nodes')}
          value={summary.totalNodes}
          sub={summary.available ? t('qa.stat.nodesSubOk') : t('qa.stat.nodesSubNone')}
        />
        <StatCard
          label={t('qa.stat.silentDevices')}
          value={summary.silentDevices}
          sub={t('qa.stat.silentDevicesSub')}
          dot={
            summary.available && Number(summary.silentDevices) > 0
              ? 'var(--state-down)'
              : 'var(--state-unknown)'
          }
        />
        <StatCard
          label={t('qa.stat.silentInstances')}
          value={summary.silentInstances}
          sub={t('qa.stat.silentInstancesSub')}
          dot={
            summary.available && Number(summary.silentInstances) > 0
              ? 'var(--state-down)'
              : 'var(--state-unknown)'
          }
        />
        <StatCard
          label={t('qa.stat.missing')}
          value={summary.missingSeries}
          sub={t('qa.stat.missingSub')}
          dot={
            summary.available && Number(summary.missingSeries) > 0
              ? 'var(--state-warn)'
              : 'var(--state-unknown)'
          }
        />
      </StatCardGrid>

      {notice && (
        <Alert variant="success">
          <CheckCircle2 className="size-4" />
          <AlertTitle>{t('qa.noticeTitle')}</AlertTitle>
          <AlertDescription>{notice}</AlertDescription>
        </Alert>
      )}
      {error && (
        <Alert variant="destructive">
          <AlertTitle>{t('qa.errorTitle')}</AlertTitle>
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      {q && !q.available && (
        <Alert variant="warning">
          <AlertTitle>{t('qa.noSynthTitle')}</AlertTitle>
          <AlertDescription>
            {q.unavailable_reason} {t('qa.noSynthHonest')}
            {canRun ? t('qa.noSynthCanRun') : t('qa.noSynthNeedRun')}
          </AlertDescription>
        </Alert>
      )}

      <Card className="p-4">
        <h2 className="mb-3 flex items-center gap-1 text-sm font-medium text-foreground">
          {t('qa.silentDevicesTitle')}
          <InfoTip>{t('qa.silentDevicesTip')}</InfoTip>
        </h2>
        <DataTable<QualityDeviceRow>
          columns={buildDeviceColumns('silent', false)}
          data={q?.silent_devices ?? []}
          loading={loading}
          error={null}
          searchPlaceholder={t('qa.searchSilent')}
          getRowId={(r) => `silent-${r.device_id}-${r.node_id}`}
          isExpanded={(r) => expandedKey === `silent-${r.device_id}-${r.node_id}`}
          expandedContent={renderDeviceDetail}
          emptyMessage={
            emptyPlaceholder ?? t('qa.empty.silentDevices')
          }
        />
      </Card>

      <Card className="p-4">
        <h2 className="mb-1 text-sm font-medium text-foreground">
          {t('qa.instancesTitle')}
        </h2>
        <DataTable<QualityInstanceRow>
          columns={instanceColumns}
          data={q?.silent_instances ?? []}
          loading={loading}
          error={null}
          searchPlaceholder={t('qa.searchInstances')}
          getRowId={(r) => `inst-${r.instance_id}`}
          isExpanded={(r) => expandedKey === `inst-${r.instance_id}`}
          expandedContent={(r) => (
            <div className="space-y-2 whitespace-normal text-xs">
              <div className="flex flex-wrap items-center gap-x-6 gap-y-1.5">
                <div>
                  <span className="text-muted-foreground">{t('qa.col.instanceId')}</span>
                  <span className="font-mono text-foreground">#{r.instance_id}</span>
                </div>
                <div>
                  <span className="text-muted-foreground">{t('qa.detail.component')}</span>
                  <span className="text-foreground">{r.component_key || '—'}</span>
                </div>
                <div>
                  <span className="text-muted-foreground">{t('qa.detail.hostId')}</span>
                  <span className="font-mono text-foreground">{r.host_id ? `#${r.host_id}` : '—'}</span>
                </div>
                <div className="flex items-center gap-1.5">
                  <span className="text-muted-foreground">{t('qa.detail.dpState')}</span>
                  <QualityStateBadge state={r.state} />
                </div>
                <div>
                  <span className="text-muted-foreground">{t('qa.detail.lastSample')}</span>
                  <span className="font-mono text-foreground">
                    {r.last_sample_at ? fmtTime(r.last_sample_at) : t('qa.noSample')}
                  </span>
                </div>
              </div>
              <pre className="bg-background border-border overflow-auto rounded-xl border p-2.5 font-mono text-xs text-foreground">
                {r.evidence || t('qa.detail.noEvidence')}
              </pre>
            </div>
          )}
          emptyMessage={
            emptyPlaceholder ?? t('qa.empty.silentInstances')
          }
        />
      </Card>

      <Card className="p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-sm font-medium text-foreground">
            {t('qa.freshnessTitle')}
          </h2>
          <Select value={freshnessFilter} onValueChange={setFreshnessFilter}>
            <SelectTrigger size="sm" className="w-40" aria-label={t('qa.freshnessAria')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{t('qa.state.all')}</SelectItem>
              <SelectItem value="ok">{t('qa.state.ok')}</SelectItem>
              <SelectItem value="warn">{t('qa.state.warn')}</SelectItem>
              <SelectItem value="down">{t('qa.state.down')}</SelectItem>
              <SelectItem value="grey">{t('qa.state.grey')}</SelectItem>
              <SelectItem value="unknown">{t('qa.state.unknown')}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <DataTable<QualityDeviceRow>
          columns={buildDeviceColumns('fresh', true)}
          data={filteredFreshness}
          loading={loading}
          error={null}
          searchPlaceholder={t('qa.searchFresh')}
          getRowId={(r) => `fresh-${r.device_id}-${r.node_id}`}
          isExpanded={(r) => expandedKey === `fresh-${r.device_id}-${r.node_id}`}
          expandedContent={renderDeviceDetail}
          emptyMessage={
            emptyPlaceholder ?? t('qa.empty.freshness')
          }
        />
      </Card>

      <Card className="p-4">
        <h2 className="mb-1 text-sm font-medium text-foreground">
          {t('qa.missingTitle')}
        </h2>
        <DataTable<QualityMissingSeries>
          columns={missingColumns}
          data={q?.missing_series ?? []}
          loading={loading}
          error={null}
          searchPlaceholder={t('qa.searchMissing')}
          emptyMessage={
            emptyPlaceholder ?? t('qa.empty.missing')
          }
        />
      </Card>

    </div>
  );
}
