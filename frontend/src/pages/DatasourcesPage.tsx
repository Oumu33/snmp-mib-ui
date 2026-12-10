// 数据源页（0027 数据源统一）：数据源一等实体的台账——手动登记外部已有
// 数据源；平台部署的 vmauth/VM 单机/vmselect/vminsert/Prometheus/日志组件
// 自动登记（platform 行只读，地址随实例端点走）。状态只由探活派生：
// unknown 未探留灰、up/down 如实，不许手填涂绿。三处选择器（vmagent
// remote_write、vmalert、grafana）统一从这份清单选。
import { useCallback, useEffect, useState } from 'react';
import { Database, PencilLine, Plus, RefreshCw, Trash2 } from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  getDatasources, createDatasource, updateDatasource, deleteDatasource,
  probeDatasource, syncDatasources, fmtTime, ApiRequestError,
  type Datasource,
} from '../api/client';
import { useI18n } from '@/i18n';
import { DataTable } from '../components/DataTable';
import { InfoTip } from '../components/InfoTip';
import { StateBadge } from '../components/StateBadge';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { StatCard, StatCardGrid } from '../components/StatBlock';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

// 数据源类型（产品名，双语同形）
const KIND_LABEL: Record<string, string> = {
  victoriametrics: 'VictoriaMetrics',
  prometheus: 'Prometheus',
  'victoria-logs': 'VictoriaLogs',
  loki: 'Loki',
};

const DS_STATE: Record<string, string> = { up: 'ok', down: 'down', unknown: 'unknown' };

type FormState = {
  id?: number;
  origin?: string;
  name: string;
  kind: string;
  base_url: string;
  write_url: string;
  note: string;
};

const emptyForm: FormState = { name: '', kind: 'victoriametrics', base_url: '', write_url: '', note: '' };

export function DatasourcesPage() {
  const { t } = useI18n();
  const [rows, setRows] = useState<Datasource[]>([]);
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState<string | null>(null);
  const [form, setForm] = useState<FormState | null>(null);
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const r = await getDatasources();
      setRows(r.data);
      setErr(null);
    } catch (e) {
      setErr(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const act = async (fn: () => Promise<unknown>) => {
    setBusy(true);
    setErr(null);
    try {
      await fn();
      await load();
    } catch (e) {
      setErr(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const submitForm = async () => {
    if (!form) return;
    await act(async () => {
      if (form.id != null) {
        await updateDatasource(form.id, {
          name: form.name, kind: form.kind, base_url: form.base_url,
          write_url: form.write_url || undefined, note: form.note,
        });
      } else {
        await createDatasource({
          name: form.name, kind: form.kind, base_url: form.base_url,
          write_url: form.write_url || undefined, note: form.note,
        });
      }
      setForm(null);
    });
  };

  const columns: ColumnDef<Datasource>[] = [
    {
      header: t('ds.col.status'),
      accessorKey: 'status',
      cell: ({ row }) => (
        <span className="inline-flex items-center gap-1.5">
          <StateBadge state={DS_STATE[row.original.status] ?? 'unknown'} />
          {row.original.status === 'down' && row.original.last_error && (
            <span className="max-w-56 truncate text-[11px] text-[var(--state-down-text)]" title={row.original.last_error}>
              {row.original.last_error}
            </span>
          )}
          {row.original.status === 'unknown' && row.original.last_error && (
            <span className="max-w-56 truncate text-[11px] text-muted-foreground" title={row.original.last_error}>
              {row.original.last_error}
            </span>
          )}
        </span>
      ),
    },
    { header: t('ds.col.name'), accessorKey: 'name' },
    {
      header: t('ds.col.kind'),
      accessorKey: 'kind',
      cell: ({ row }) => KIND_LABEL[row.original.kind] ?? row.original.kind,
    },
    {
      header: t('ds.col.baseUrl'),
      accessorKey: 'base_url',
      cell: ({ row }) => <span className="font-mono text-[11px]">{row.original.base_url || '—'}</span>,
    },
    {
      header: t('ds.col.writeUrl'),
      accessorKey: 'write_url',
      cell: ({ row }) => <span className="font-mono text-[11px]">{row.original.write_url || '—'}</span>,
    },
    {
      header: t('ds.col.origin'),
      accessorKey: 'origin',
      cell: ({ row }) =>
        row.original.origin === 'platform' ? (
          <span className="text-[11px]">{t('ds.origin.platform')}{row.original.instance_host_name ? ` · ${row.original.instance_host_name}` : ''}</span>
        ) : (
          <span className="text-[11px]">{t('ds.origin.manual')}</span>
        ),
    },
    {
      header: t('ds.col.lastProbe'),
      accessorKey: 'last_probe_at',
      cell: ({ row }) => (row.original.last_probe_at ? fmtTime(row.original.last_probe_at) : t('ds.neverProbed')),
    },
    {
      header: t('ds.col.actions'),
      id: 'actions',
      cell: ({ row }) => {
        const ds = row.original;
        return (
          <span className="inline-flex items-center gap-1">
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => void act(() => probeDatasource(ds.id))}>
              <RefreshCw className="size-3.5" />
              {t('ds.probe')}
            </Button>
            <Button
              size="sm"
              variant="ghost"
              disabled={busy}
              onClick={() =>
                setForm({
                  id: ds.id, origin: ds.origin, name: ds.name, kind: ds.kind,
                  base_url: ds.base_url, write_url: ds.write_url, note: ds.note,
                })
              }
            >
              <PencilLine className="size-3.5" />
              {t('ds.edit')}
            </Button>
            {ds.origin === 'manual' && (
              <Button
                size="sm"
                variant="ghost"
                disabled={busy}
                onClick={() => {
                  if (window.confirm(t('ds.confirmDelete', { name: ds.name }))) {
                    void act(() => deleteDatasource(ds.id));
                  }
                }}
              >
                <Trash2 className="size-3.5" />
                {t('ds.delete')}
              </Button>
            )}
          </span>
        );
      },
    },
  ];

  const up = rows.filter((r) => r.status === 'up').length;
  const down = rows.filter((r) => r.status === 'down').length;
  const unknown = rows.filter((r) => r.status === 'unknown').length;

  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between">
        <h1 className="flex items-center gap-2 text-lg font-semibold">
          <Database className="size-5 text-primary" />
          {t('ds.title')}
        </h1>
        <span className="inline-flex gap-1.5">
          <Button size="sm" variant="outline" disabled={busy} onClick={() => void act(() => syncDatasources())}>
            <RefreshCw className="size-3.5" />
            {t('ds.sync')}
          </Button>
          <Button size="sm" disabled={busy} onClick={() => setForm({ ...emptyForm })}>
            <Plus className="size-3.5" />
            {t('ds.add')}
          </Button>
        </span>
      </div>

      <StatCardGrid>
        <StatCard label={t('ds.stat.total')} value={rows.length} />
        <StatCard label={t('ds.stat.up')} value={up} />
        <StatCard label={t('ds.stat.unknown')} value={unknown} />
        <StatCard label={t('ds.stat.down')} value={down} />
      </StatCardGrid>

      {err && (
        <Alert variant="destructive">
          <AlertDescription>{err}</AlertDescription>
        </Alert>
      )}

      {form && (
        <Card className="space-y-3 p-4">
          <p className="text-sm font-semibold">{form.id != null ? t('ds.form.edit', { name: form.name }) : t('ds.form.add')}</p>
          <div className="grid grid-cols-2 gap-3">
            <div className="space-y-1">
              <Label>{t('ds.form.name')}</Label>
              <Input
                value={form.name}
                disabled={form.origin === 'platform'}
                onChange={(e) => setForm({ ...form, name: e.target.value })}
                placeholder={t('ds.form.namePh')}
              />
            </div>
            <div className="space-y-1">
              <Label>{t('ds.form.kind')}</Label>
              <Select value={form.kind} disabled={form.origin === 'platform'} onValueChange={(v) => setForm({ ...form, kind: v })}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {Object.entries(KIND_LABEL).map(([v, l]) => (
                    <SelectItem key={v} value={v}>
                      {l}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1">
              <Label>{t('ds.form.baseUrl')}</Label>
              <Input
                value={form.base_url}
                disabled={form.origin === 'platform'}
                onChange={(e) => setForm({ ...form, base_url: e.target.value })}
                placeholder="http://192.168.1.10:8428"
                className="font-mono"
              />
            </div>
            <div className="space-y-1">
              <Label className="flex items-center gap-1">{t('ds.form.writeUrl')}<InfoTip>{t('ds.form.writeUrlTip')}</InfoTip></Label>
              <Input
                value={form.write_url}
                disabled={form.origin === 'platform'}
                onChange={(e) => setForm({ ...form, write_url: e.target.value })}
                placeholder="http://192.168.1.10:8428/api/v1/write"
                className="font-mono"
              />
            </div>
            <div className="col-span-2 space-y-1">
              <Label>{t('ds.form.note')}</Label>
              <Input value={form.note} onChange={(e) => setForm({ ...form, note: e.target.value })} />
            </div>
          </div>
          <div className="flex gap-1.5">
            <Button size="sm" disabled={busy || !form.name.trim() || !form.base_url.trim()} onClick={() => void submitForm()}>
              {t('ds.save')}
            </Button>
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => setForm(null)}>
              {t('ds.cancel')}
            </Button>
          </div>
        </Card>
      )}

      <Card className="p-2">
        <DataTable columns={columns} data={rows} loading={loading} emptyMessage={t('ds.empty')} />
      </Card>
    </div>
  );
}

export default DatasourcesPage;
