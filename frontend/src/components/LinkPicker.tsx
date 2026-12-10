// 一键关联（2026-11-25）＋数据源统一（0027）：nexthop 字段的对端从数据源
// 列表勾选——平台部署的自动登记、外部已有的手动登记，同列同选；平台拼地址、
// 改写配置、落库成图。状态如实：未探活留灰、探活未过给原因，不许涂绿。
// 无数据源角色的字段（storage_nodes 等）仍走已部署实例勾选。
import { useCallback, useEffect, useState } from 'react';
import { Link2, Loader2, Plus, Unlink } from 'lucide-react';
import {
  applyComponentLinks,
  createDatasource,
  getComponentLinks,
  getLinkOptions,
  unbindComponentLink,
  ApiRequestError,
  type ComponentLink,
  type LinkOption,
  type WizardConfigField,
} from '../api/client';
import { StateBadge } from './StateBadge';
import { useI18n } from '@/i18n';
import { cn } from '@/lib/utils';

// 选项/关联的统一选择键：数据源=ds:<id>，实例=inst:<id>
const optKey = (o: LinkOption) => (o.datasource_id != null ? `ds:${o.datasource_id}` : `inst:${o.instance_id}`);
const linkKey = (l: ComponentLink) =>
  l.target_kind === 'datasource' && l.target_datasource_id != null ? `ds:${l.target_datasource_id}` : `inst:${l.target_instance_id}`;

function splitKeys(keys: string[]): { inst: number[]; ds: number[] } {
  const inst: number[] = [];
  const ds: number[] = [];
  for (const k of keys) {
    const [kind, id] = k.split(':');
    if (kind === 'ds') ds.push(Number(id));
    else inst.push(Number(id));
  }
  return { inst, ds };
}

const DS_KINDS_BY_ROLE: Record<string, { value: string; label: string }[]> = {
  write: [
    { value: 'victoriametrics', label: 'VictoriaMetrics' },
    { value: 'prometheus', label: 'Prometheus' },
  ],
  query: [
    { value: 'victoriametrics', label: 'VictoriaMetrics' },
    { value: 'prometheus', label: 'Prometheus' },
  ],
  logs: [
    { value: 'victoria-logs', label: 'VictoriaLogs' },
    { value: 'loki', label: 'Loki' },
  ],
  push: [
    { value: 'victoria-logs', label: 'VictoriaLogs' },
    { value: 'loki', label: 'Loki' },
  ],
};

export function LinkPicker({
  sourceComponentKey,
  field,
  hostId,
  content,
  onContent,
}: {
  sourceComponentKey: string;
  field: WizardConfigField;
  hostId: number | null;
  content: string;
  onContent: (next: string) => void;
}) {
  const [options, setOptions] = useState<LinkOption[]>([]);
  const [links, setLinks] = useState<ComponentLink[]>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [dsRole, setDsRole] = useState<string | undefined>(undefined);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [showMore, setShowMore] = useState(false);
  const [showAdd, setShowAdd] = useState(false);
  const [addForm, setAddForm] = useState({ name: '', kind: '', base_url: '', write_url: '', note: '' });
  const { t } = useI18n();
  const multi = field.link_multi ?? false;

  const load = useCallback(async () => {
    if (hostId == null) return;
    try {
      const [opts, lnks] = await Promise.all([
        getLinkOptions(sourceComponentKey, field.id),
        getComponentLinks(hostId, sourceComponentKey),
      ]);
      setOptions(opts.data);
      setDsRole(opts.ds_role);
      const mine = lnks.data.filter((l) => l.field_id === field.id);
      setLinks(mine);
      setSelected(mine.map(linkKey));
    } catch {
      /* 选项加载失败静默：手填输入框仍在，不挡原有流程 */
    }
  }, [hostId, sourceComponentKey, field.id]);

  useEffect(() => {
    void load();
  }, [load]);

  if (hostId == null) {
    return (
      <p className="text-[11px] leading-relaxed text-muted-foreground">
        {t('lp.singleHostNote')}
      </p>
    );
  }

  const linkKeys = links.map(linkKey);
  const dirty = selected.length !== linkKeys.length || selected.some((k) => !linkKeys.includes(k));
  const flagCarried = field.link_flag ?? false;
  // 关联在库但当前编辑器全文尚未包含其地址（如重进向导、配置回到钉定原文）：
  // 必须显形并给一键重新写入，不许让用户对着「已关联」却部署出无地址的配置。
  // 旗标型字段（如 vmagent remoteWrite）除外：地址不落配置文件，部署时由
  // 平台按关联生成启动旗标，全文里永远不会出现该地址。
  const missingInContent =
    !flagCarried && links.length > 0 && links.some((l) => !content.includes(l.rendered_url));

  const applyKeys = async (keys: string[]) => {
    const { inst, ds } = splitKeys(keys);
    const r = await applyComponentLinks({
      source_host_id: hostId,
      source_component_key: sourceComponentKey,
      field_id: field.id,
      content,
      target_instance_ids: inst,
      target_datasource_ids: ds,
    });
    onContent(r.content);
    setLinks(r.links);
    setSelected(r.links.map(linkKey));
    return r;
  };

  const reapply = async () => {
    setBusy(true);
    setErr(null);
    try {
      await applyKeys(linkKeys);
    } catch (e) {
      setErr(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const toggle = (o: LinkOption) => {
    if (!o.selectable || busy) return;
    const k = optKey(o);
    setSelected((prev) => {
      if (multi) return prev.includes(k) ? prev.filter((x) => x !== k) : [...prev, k];
      return prev.includes(k) ? [] : [k];
    });
  };

  const save = async () => {
    setBusy(true);
    setErr(null);
    try {
      await applyKeys(selected);
    } catch (e) {
      setErr(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const unbind = async (l: ComponentLink) => {
    setBusy(true);
    setErr(null);
    try {
      const r = await unbindComponentLink(l.id, content);
      onContent(r.content);
      setLinks(r.links);
      setSelected(r.links.map(linkKey));
    } catch (e) {
      setErr(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  // 当场添加数据源：登记→（后端立即探活）→刷新选项→自动选中并保存关联。
  const addDatasource = async () => {
    if (!dsRole) return;
    const kind = addForm.kind || DS_KINDS_BY_ROLE[dsRole]?.[0]?.value || 'victoriametrics';
    setBusy(true);
    setErr(null);
    try {
      const created = await createDatasource({
        name: addForm.name.trim(),
        kind,
        base_url: addForm.base_url.trim(),
        write_url: addForm.write_url.trim() || undefined,
        note: addForm.note.trim() || undefined,
      });
      const newKey = `ds:${created.data.id}`;
      const nextSel = multi ? [...selected, newKey] : [newKey];
      await load();
      await applyKeys(nextSel);
      setShowAdd(false);
      setAddForm({ name: '', kind: '', base_url: '', write_url: '', note: '' });
      if (created.data.status === 'down') {
        setErr(t('lp.addFailProbe', { err: created.data.last_error ?? t('lp.addrUnreachable') }));
      } else if (created.data.status === 'unknown') {
        setErr(t('lp.addUnknownProbe'));
      }
    } catch (e) {
      setErr(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const kindOptions = dsRole ? (DS_KINDS_BY_ROLE[dsRole] ?? []) : [];
  const isMetricsRole = dsRole === 'write' || dsRole === 'query';

  return (
    <div className="space-y-1.5 border-t border-border pt-1.5" data-testid={`link-picker-${field.id}`}>
      <p className="flex items-center gap-1 text-[11px] font-semibold text-[var(--subtle-foreground)]">
        <Link2 className="size-3.5 text-primary" />
        {dsRole ? t('lp.title.ds') + (multi ? t('lp.multi') : '') : t('lp.title.comp') + (multi ? t('lp.multi') : '')}
      </p>
      {links.map((l) => (
        <div key={l.id} className="flex items-start gap-1.5 rounded-xl bg-[var(--state-ok-bg)] px-2 py-1.5">
          <div className="min-w-0 flex-1">
            <p className="truncate text-[11px] font-medium text-foreground">
              {l.target_kind === 'datasource'
                ? (l.target_name ?? l.target_component_key)
                : `${l.target_component_key} @ ${l.target_host_name || t('lp.hostSuffix', { id: l.target_host_id })}`}
            </p>
            <p className="truncate font-mono text-[10px] text-muted-foreground">{l.rendered_url}</p>
            {l.status !== 'active' && (
              <p className="text-[10px] font-medium text-[var(--state-warn-text)]" role="alert">
                ⚠ {l.stale_reason}
              </p>
            )}
          </div>
          <StateBadge state={l.status === 'active' ? 'ok' : l.status === 'stale' ? 'warn' : 'down'} />
          <button
            type="button"
            disabled={busy}
            onClick={() => void unbind(l)}
            className="inline-flex items-center gap-0.5 rounded-full border border-border px-1.5 py-0.5 text-[10px] text-muted-foreground hover:text-foreground disabled:opacity-50"
            aria-label={t('lp.unbindAria', { k: l.target_component_key })}
          >
            <Unlink className="size-3" />
            {t('lp.unbind')}
          </button>
        </div>
      ))}
      {(() => {
        const renderOption = (o: LinkOption) => (
          <label
            key={optKey(o)}
            className={cn(
              'flex items-start gap-1.5 rounded-xl px-2 py-1.5',
              o.selectable ? 'cursor-pointer hover:bg-[var(--secondary)]' : 'cursor-not-allowed opacity-60',
            )}
          >
            <input
              type={multi ? 'checkbox' : 'radio'}
              checked={selected.includes(optKey(o))}
              disabled={!o.selectable || busy}
              onChange={() => toggle(o)}
              className="mt-0.5"
            />
            <span className="min-w-0 flex-1">
              <span className="flex items-center gap-1.5 truncate text-[11px] font-medium text-foreground">
                {o.datasource_id != null ? (o.name ?? o.component_key) : `${o.component_key} @ ${o.host_name}`}
                {o.datasource_id != null && (
                  <span className="inline-flex flex-none items-center rounded-full border border-border px-1.5 py-px text-[9px] font-medium text-muted-foreground">
                    {o.origin === 'platform' ? t('lp.originPlatform') : t('lp.originExternal')}
                  </span>
                )}
                {o.recommended && (
                  <span className="inline-flex flex-none items-center rounded-full bg-primary px-1.5 py-px text-[9px] font-semibold text-primary-foreground">
                    {t('lp.recommended')}
                  </span>
                )}
              </span>
              <span className="block truncate font-mono text-[10px] text-muted-foreground">{o.rendered_url}</span>
              {o.reason && <span className="block text-[10px] text-[var(--state-warn-text)]">⚠ {o.reason}</span>}
            </span>
          </label>
        );
        // 指向分层：推荐项置顶直显；其余可选直连项折叠（已选中的自动展开，
        // 不藏用户已选）；不可选项带原因常显。避免三个指向平铺让人发懵。
        const recommended = options.filter((o) => o.recommended && o.selectable);
        const restSelectable = options.filter((o) => o.selectable && !o.recommended);
        const unselectable = options.filter((o) => !o.selectable);
        const moreOpen = showMore || restSelectable.some((o) => selected.includes(optKey(o)));
        return (
          <>
            {recommended.map(renderOption)}
            {restSelectable.length > 0 && (
              <button
                type="button"
                onClick={() => setShowMore((v) => !v)}
                className="px-2 py-0.5 text-[11px] font-medium text-muted-foreground hover:text-foreground"
                aria-expanded={moreOpen}
              >
                {moreOpen ? t('lp.collapse') : t('lp.more', { n: restSelectable.length })}
              </button>
            )}
            {moreOpen && restSelectable.map(renderOption)}
            {unselectable.map(renderOption)}
          </>
        );
      })()}
      {options.length === 0 && links.length === 0 && !showAdd && (
        <p className="text-[11px] text-muted-foreground">
          {dsRole ? t('lp.noneDs') : t('lp.noneComp')}
        </p>
      )}
      {dsRole && !showAdd && (
        <button
          type="button"
          disabled={busy}
          onClick={() => setShowAdd(true)}
          className="inline-flex items-center gap-1 rounded-full border border-border px-2.5 py-1 text-[11px] font-medium text-foreground hover:bg-[var(--secondary)] disabled:opacity-50"
        >
          <Plus className="size-3" />
          {t('lp.addDs')}
        </button>
      )}
      {dsRole && showAdd && (
        <div className="space-y-1.5 rounded-xl border border-border px-2 py-2">
          <div className="grid grid-cols-2 gap-1.5">
            <input
              value={addForm.name}
              onChange={(e) => setAddForm((f) => ({ ...f, name: e.target.value }))}
              placeholder={t('lp.namePh')}
              className="rounded-lg border border-border bg-background px-2 py-1 text-[11px]"
            />
            <select
              value={addForm.kind || kindOptions[0]?.value || ''}
              onChange={(e) => setAddForm((f) => ({ ...f, kind: e.target.value }))}
              className="rounded-lg border border-border bg-background px-2 py-1 text-[11px]"
            >
              {kindOptions.map((k) => (
                <option key={k.value} value={k.value}>
                  {k.label}
                </option>
              ))}
            </select>
          </div>
          <input
            value={addForm.base_url}
            onChange={(e) => setAddForm((f) => ({ ...f, base_url: e.target.value }))}
            placeholder={t('lp.addrPh')}
            className="w-full rounded-lg border border-border bg-background px-2 py-1 font-mono text-[11px]"
          />
          {isMetricsRole && (
            <input
              value={addForm.write_url}
              onChange={(e) => setAddForm((f) => ({ ...f, write_url: e.target.value }))}
              placeholder={t('lp.writePh')}
              className="w-full rounded-lg border border-border bg-background px-2 py-1 font-mono text-[11px]"
            />
          )}
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              disabled={busy || !addForm.name.trim() || !addForm.base_url.trim()}
              onClick={() => void addDatasource()}
              className="inline-flex items-center gap-1 rounded-full bg-primary px-2.5 py-1 text-[11px] font-semibold text-primary-foreground disabled:opacity-50"
            >
              {busy && <Loader2 className="size-3 animate-spin" />}
              {t('lp.addSelect')}
            </button>
            <button
              type="button"
              disabled={busy}
              onClick={() => setShowAdd(false)}
              className="rounded-full border border-border px-2.5 py-1 text-[11px] text-muted-foreground"
            >
              {t('lp.cancel')}
            </button>
          </div>
        </div>
      )}
      {err && (
        <p className="text-[11px] font-medium text-[var(--state-down-text)]" role="alert">
          {err}
        </p>
      )}
      {missingInContent && (
        <div className="space-y-1 rounded-xl border border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] px-2 py-1.5">
          <p className="text-[11px] font-medium text-[var(--state-warn-text)]">
            {t('lp.missingWarn')}
          </p>
          <button
            type="button"
            disabled={busy}
            onClick={() => void reapply()}
            className="inline-flex items-center gap-1 rounded-full bg-primary px-2.5 py-1 text-[11px] font-semibold text-primary-foreground disabled:opacity-50"
          >
            {busy && <Loader2 className="size-3 animate-spin" />}
            {t('lp.reapply')}
          </button>
        </div>
      )}
      {dirty && selected.length > 0 && (
        <button
          type="button"
          disabled={busy}
          onClick={() => void save()}
          className="inline-flex items-center gap-1 rounded-full bg-primary px-2.5 py-1 text-[11px] font-semibold text-primary-foreground disabled:opacity-50"
        >
          {busy && <Loader2 className="size-3 animate-spin" />}
          {flagCarried ? t('lp.save') : t('lp.saveRewrite')}
        </button>
      )}
    </div>
  );
}
