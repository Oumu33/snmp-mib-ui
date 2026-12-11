// 部署向导页：六步=①选组件（depends_on 自动补齐并展示；拒绝连带勾选且缺依赖即拦）
// → ②选版本（版本库=有据锁定版本逐件选版；空集组件 digest_pending 如实显形）→ ③选主机（仅纳管主机可选）
// → ④部署模式（混合部署线：逐组件 systemd/docker 二选一；docker 置灰=主机无 docker/未锁定镜像摘要/
//    通道未覆盖，原因逐条显形；主机可一键「检测 Docker」实测回写）
// → ⑤配置文件（wizardcfg 线：按所选组件展示将要下发的 configgen 产物全文——文件名+内容+每台主机落盘路径，
//    同源=建单钉定的同一 config_versions 行；修改只走 WP-06 草稿通道并经 validate，校验不过不许落单）
// → ⑥计划预览与建单（矩阵+步骤骨架+计划哈希；建单幂等键=计划哈希，configs 钉定实际下发版本，
//    订单回执落盘哈希与向导所见逐位对账）。执行能力已开放（WP-04）：dry_run 预检单 / execute 真实执行。
import { lazy, Suspense, useEffect, useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import type { ColumnDef } from '@tanstack/react-table';
import {
  listComponents, listHosts, previewDeployPlan, previewDeployPlanConfigs, parseDeployPlanConfigFields,
  createConfigDraft, validateConfigVersion, applyDeployPlanConfigField, createDeployOrder, createNightingaleGroup, getDeployOrder, probeHostDocker,
  dockerInstallBatch,
  ApiRequestError,
  type DockerInstallVia,
  type ComponentOut, type HostOut, type DeployPlanOut, type ComponentVersionOut,
  type WizardConfigPreviewOut, type WizardConfigEntry, type ValidateReportOut, type WizardConfigField,
  type OrderHostSummaryOut, type DeployOrderOut, type ConfigVersionMetaLikeOut,
} from '../api/client';
import { DataTable } from '../components/DataTable';
import { CopyButton } from '../components/CopyButton';
import { DockerBadge } from '../components/DockerBadge';
import { VersionPicker } from '../components/VersionPicker';
import { ConfigFieldsPanel } from '../components/ConfigFieldsPanel';
import { InfoTip } from '../components/InfoTip';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { cn } from '@/lib/utils';
import { Sheet, SheetContent, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { useI18n } from '@/i18n';

// 组件库登记视图（原一级页 /components 已撤，2026-12-09 定案）：收进向导
// 第 2 步「版本登记」抽屉；/components 路由跳转到此并自动打开抽屉。
const ComponentsPage = lazy(() => import('./ComponentsPage'));

// 步骤名走 i18n 键（渲染期 t() 现取词；切语言整路由重挂载，无顶层求值问题）。
const STEP_LABELS = ['dw.step.1', 'dw.step.2', 'dw.step.3', 'dw.step.4', 'dw.step.5', 'dw.step.6'] as const;

// 配置步单组件状态：text=当前编辑文本；draftId/validated/draftHash=已存草稿与校验结论；
// validatedText=校验通过时的文本快照（其后再改动即须重新存草稿并校验）。
interface CfgEditState {
  text: string;
  draftId?: number;
  draftHash?: string;
  validated?: ValidateReportOut;
  validatedText?: string;
  saving?: boolean;
  err?: string;
  // H10 右侧功能面板：提交中的字段 id 与面板级错误（仅界面态，不进落单判定）
  fieldBusy?: string;
  fieldErr?: string;
  // 第 5 步双视图：当前页签（渲染版可编辑 / 模板原文只读）；切页签不动 text，切回不丢编辑
  view?: 'rendered' | 'template';
  // 未改动时点灰按钮的提示（不许装死）
  hint?: string;
}

export default function DeployWizardPage({ role }: { role: string | null }) {
  const { t, lang } = useI18n();
  // 列表拼接分隔符随语言走（中文顿号 / 英文逗号）
  const joinSep = lang === 'en' ? ', ' : '、';
  const [step, setStep] = useState(1);
  const [registryOpen, setRegistryOpen] = useState(false);
  const [searchParams] = useSearchParams();
  useEffect(() => {
    if (searchParams.get('open') === 'registry') setRegistryOpen(true);
  }, [searchParams]);
  const [error, setError] = useState<string | null>(null);
  const canWrite = role === 'admin' || role === 'operator';

  const [comps, setComps] = useState<ComponentOut[]>([]);
  const [hosts, setHosts] = useState<HostOut[]>([]);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [selHosts, setSelHosts] = useState<Set<number>>(new Set());
  // H13 模板模式：跳过主机、按平台默认值生成「模板版·未绑主机」配置文件（只生成模板、不建单）。
  const [templateMode, setTemplateMode] = useState(false);
  // 版本步状态：所选组件的可选版本（版本库=有据锁定版本）与逐件钉定。
  // VS-1：选择入口=全平台唯一 VersionPicker 组件（每组件一件，自取 versions 唯一口径），
  // 默认选中该组件默认版（VS-4），用户可改，改选落单留痕（建单 versions 钉定即为据）。
  const [versionsByComp, setVersionsByComp] = useState<Record<string, ComponentVersionOut[]>>({});
  const [dockerRecByComp, setDockerRecByComp] = useState<Record<string, { id: number; version: string } | null>>({});
  const [loadedKeys, setLoadedKeys] = useState<Set<string>>(new Set());
  const [selVersions, setSelVersions] = useState<Record<string, number>>({});
  const [plan, setPlan] = useState<DeployPlanOut | null>(null);
  const [busy, setBusy] = useState(false);

  // 配置步状态（wizardcfg）：预览与逐组件编辑/草稿/校验
  const [cfgPreview, setCfgPreview] = useState<WizardConfigPreviewOut | null>(null);
  const [cfgLoading, setCfgLoading] = useState(false);
  const [cfgEdits, setCfgEdits] = useState<Record<string, CfgEditState>>({});
  // 左右同步：编辑器手改后按当前全文重解析的面板字段（覆盖预览的一次性快照 fields）
  const [parsedFields, setParsedFields] = useState<Record<string, WizardConfigField[]>>({});

  // 部署模式状态（混合部署线第 4 步）：逐组件 systemd/docker 显式映射（全部组件 entries 落单；
  // 后端 DeployModesView 只把 docker 进计划哈希，systemd 项不影响哈希）。主机 docker 探测态随 hosts 刷新。
  const [deployModes, setDeployModes] = useState<Record<string, 'systemd' | 'docker'>>({});
  // 夜莺专属参数（成组/二进制两模式共用建单口）：管理员新口令＋systemd 外接库
  const [n9e, setN9e] = useState({ admin: '', mysqlPass: '', mysqlAddr: '', mysqlUser: '', mysqlDb: '', redisAddr: '', redisPass: '', companion: true });
  const [probing, setProbing] = useState<Set<number>>(new Set());

  // 建单状态：执行模式、execute 产物路径、订单与轮询详情
  const [execMode, setExecMode] = useState<'dry_run' | 'execute'>('dry_run');
  const [artifactsIn, setArtifactsIn] = useState<Record<string, string>>({});
  const [order, setOrder] = useState<DeployOrderOut | null>(null);
  const [orderHosts, setOrderHosts] = useState<OrderHostSummaryOut[] | null>(null);

  useEffect(() => {
    listComponents('page_size=50').then((r) => setComps(r.data)).catch((e) => setError(String(e)));
    listHosts('page_size=100').then((r) => setHosts(r.data)).catch((e) => setError(String(e)));
  }, []);

  // 版本步：选择数据由各 VersionPicker 自取（versions 唯一口径）；本 effect 只负责
  // 进入第 2 步时重置装载集（选择集变化必然经第 1→2 步过渡触发重挂载重取）。
  useEffect(() => {
    if (step !== 2) return;
    setLoadedKeys(new Set());
    setVersionsByComp({});
  }, [step]);

  // 单组件版本装载回调（VersionPicker onVersionsLoaded）：docker 判定/钉定派生同源消费。
  const handleVersionsLoaded = (k: string) => (vs: ComponentVersionOut[], rec?: { id: number; version: string } | null) => {
    setVersionsByComp((s) => ({ ...s, [k]: vs }));
    setDockerRecByComp((s) => ({ ...s, [k]: rec ?? null }));
    setLoadedKeys((s) => new Set(s).add(k));
  };

  // 钉定改选：落单留痕（建单 versions 钉定即为据）；下游预览/配置步作废重进（旧预览不再代表将要下发的内容）。
  const handleVersionChange = (k: string) => (versionId: number | null) => {
    invalidateDownstream();
    setSelVersions((s) => {
      const ns = { ...s };
      if (versionId == null) delete ns[k];
      else ns[k] = versionId;
      return ns;
    });
  };

  // 进入配置步：拉取将要下发的配置文件全文（同源=config_versions 行）。
  // 已有预览不重拉（保住未保存的修改）；选择集变化经 invalidateDownstream 作废后重进即重拉。
  useEffect(() => {
    if (step !== 5 || selected.size === 0 || (selHosts.size === 0 && !templateMode)) return;
    if (cfgPreview) return;
    setCfgLoading(true);
    setError(null);
    previewDeployPlanConfigs(
      [...selected],
      Object.fromEntries(Object.entries(selVersions).filter(([k]) => selected.has(k))),
      [...selHosts],
      templateMode,
    )
      .then((p) => {
        setCfgPreview(p);
        const fresh: Record<string, CfgEditState> = {};
        for (const e of p.configs) {
          if (e.coverage === 'pinned' && e.version) fresh[e.component_key] = { text: e.version.content };
        }
        setCfgEdits(fresh);
      })
      .catch((e) => setError(e instanceof ApiRequestError ? e.message : String(e)))
      .finally(() => setCfgLoading(false));
    // 选择集变化必然经第 4→5 步过渡触发本拉取
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [step]);

  // 进模式步（含依赖补齐件）初始化逐组件模式：缺省 systemd（既有通道零迁移）；已选集变化即补齐
  useEffect(() => {
    if (step !== 4) return;
    setDeployModes((prev) => {
      const next = { ...prev };
      for (const k of selected) if (!(k in next)) next[k] = 'systemd';
      for (const k of Object.keys(next)) if (!selected.has(k)) delete next[k];
      return next;
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [step]);

  // 建单后轮询订单详情（3s；终态停——回执含 deploy_time_config 步落盘哈希，向导逐位对账）
  const [orderStatus, setOrderStatus] = useState<string | null>(null);
  useEffect(() => {
    if (!order) return;
    let stopped = false;
    let iv: number | undefined;
    const tick = async () => {
      try {
        const r = await getDeployOrder(order.id);
        if (stopped) return;
        setOrderHosts(r.data.hosts ?? null);
        const st = r.data.order?.status ?? '';
        setOrderStatus(st || null);
        if (st && st !== 'queued' && st !== 'running' && iv !== undefined) {
          window.clearInterval(iv);
          iv = undefined;
        }
      } catch {
        // 轮询失败保留上次快照；终态判定随后续轮询收敛
      }
    };
    tick();
    iv = window.setInterval(tick, 3000);
    return () => {
      stopped = true;
      if (iv !== undefined) window.clearInterval(iv);
    };
  }, [order]);

  // 依赖闭包展示（与后端 preview 的权威计算互为镜像；拒绝连带勾选后由后端 422 拦）
  const byKey = useMemo(() => Object.fromEntries(comps.map((c) => [c.key, c])), [comps]);
  const missingDeps = useMemo(() => {
    const miss: string[] = [];
    for (const k of selected) {
      for (const dep of byKey[k]?.depends_on ?? []) {
        if (!selected.has(dep)) miss.push(dep);
      }
    }
    return [...new Set(miss)];
  }, [selected, byKey]);

  // 选择集变化即作废配置步/预览态（旧预览不再代表将要下发的内容）
  const invalidateDownstream = () => {
    setCfgPreview(null);
    setCfgEdits({});
    setParsedFields({});
    setPlan(null);
    setOrder(null);
    setOrderHosts(null);
  };

  // 左右同步：配置步内任一组件编辑器全文变化（手改或面板回写）后防抖 800ms
  // 调 config-fields 按当前全文重解析面板字段——修「左边改了右边不同步」：
  // 预览 fields 只在进配置步时取一次，编辑器改动此前永不回流面板。
  useEffect(() => {
    if (step !== 5 || !cfgPreview) return;
    const pending = cfgPreview.configs.filter((e) => {
      const st = cfgEdits[e.component_key];
      return e.coverage === 'pinned' && st?.text != null && st.text !== e.version?.content && !st.fieldBusy;
    });
    if (pending.length === 0) return;
    const t = setTimeout(() => {
      for (const e of pending) {
        const text = cfgEdits[e.component_key]?.text;
        if (text == null) continue;
        parseDeployPlanConfigFields(e.component_key, text, [...selected])
          .then((r) => setParsedFields((s) => ({ ...s, [e.component_key]: r.data.fields })))
          .catch(() => { /* 重解析失败静默：面板保留上次字段，不挡编辑 */ });
      }
    }, 800);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [step, cfgEdits, cfgPreview]);

  const toggleComp = (key: string, on: boolean) => {
    const next = new Set(selected);
    if (on) {
      // 连带勾选全部依赖（第 1 步：depends_on 自动补齐）
      const add = (k: string) => {
        if (next.has(k)) return;
        next.add(k);
        for (const d of byKey[k]?.depends_on ?? []) add(d);
      };
      add(key);
    } else {
      next.delete(key);
      // 取消勾选同步清理该组件的钉定版本（防预览携带孤儿版本引用）
      setSelVersions((s) => {
        if (!(key in s)) return s;
        const ns = { ...s };
        delete ns[key];
        return ns;
      });
    }
    invalidateDownstream();
    setSelected(next);
  };

  const toggleHost = (id: number, on: boolean) => {
    const next = new Set(selHosts);
    if (on) next.add(id);
    else next.delete(id);
    invalidateDownstream();
    setSelHosts(next);
    if (on) setTemplateMode(false); // 勾了真实主机即退出模板模式（二者互斥）
  };

  // H13：开/关模板模式。开启即清空主机勾选（未绑主机口径），下游预览作废重拉。
  const toggleTemplateMode = (on: boolean) => {
    invalidateDownstream();
    setTemplateMode(on);
    if (on) setSelHosts(new Set());
  };

  const genPlan = async () => {
    setBusy(true);
    setError(null);
    try {
      const p = await previewDeployPlan(
        [...selected],
        Object.fromEntries(Object.entries(selVersions).filter(([k]) => selected.has(k))),
        [...selHosts],
        { deploy_modes: deployModes },
      );
      setPlan(p);
      setStep(6);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  // ---- 部署模式步派生（混合部署线）----
  // 主机 docker 态：所选主机全数具备 docker 才可选 docker 模式；置灰原因逐主机点名。
  const hostDockerState = (h: HostOut): { ok: boolean; label: string } => {
    if (h.docker_version == null) return { ok: false, label: t('dw.docker.unprobed') };
    if (h.docker_version === 'absent') return { ok: false, label: t('dw.docker.absent') };
    if (h.docker_version === 'unavailable') return { ok: false, label: t('dw.docker.daemonDown') };
    return { ok: true, label: t('dw.docker.version', { v: h.docker_version }) };
  };
  const dockerHostsBlockReason = useMemo(() => {
    const bad = [...selHosts]
      .map((id) => hosts.find((h) => h.id === id))
      .filter((h): h is HostOut => Boolean(h))
      .filter((h) => !hostDockerState(h).ok)
      .map((h) => t('dw.docker.hostReason', { name: h.name, label: hostDockerState(h).label }));
    return bad.length > 0 ? t('dw.docker.hostsBlock', { list: bad.join(joinSep) }) : null;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selHosts, hosts]);

  // 逐组件 docker 置灰原因（主机态 + 所钉版本锁定摘要 + 通道覆盖三源合成）
  const dockerBlockReasonOf = (key: string): string | null => {
    const comp = byKey[key];
    if (!comp?.docker_channel_covered) return t('dw.block.channel');
    const vid = selVersions[key];
    if (vid == null) return t('dw.block.noVersion');
    const v = (versionsByComp[key] ?? []).find((x) => x.id === vid);
    if (!v) return t('dw.block.versionUnreadable');
    if (v.digest_pending === 1 || !v.image_digest_oci) {
      const rec = dockerRecByComp[key];
      if (rec) return t('dw.block.noDigest', { v: rec.version });
      return t('dw.block.noLockedImage');
    }
    return dockerHostsBlockReason;
  };
  // 所钉版本因未锁定镜像被 docker 置灰且有推荐版时，给一键切换入口（H17）。
  const dockerSwitchRecOf = (key: string): { id: number; version: string } | null => {
    const vid = selVersions[key];
    if (vid == null) return null;
    const v = (versionsByComp[key] ?? []).find((x) => x.id === vid);
    if (!v || (v.digest_pending !== 1 && v.image_digest_oci)) return null;
    return dockerRecByComp[key] ?? null;
  };
  const dockerCount = useMemo(
    () => Object.values(deployModes).filter((m) => m === 'docker').length,
    [deployModes],
  );
  const probeDocker = async (id: number) => {
    setProbing((s) => new Set(s).add(id));
    setError(null);
    try {
      await probeHostDocker(id);
      const r = await listHosts('page_size=100');
      setHosts(r.data);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setProbing((s) => {
        const n = new Set(s);
        n.delete(id);
        return n;
      });
    }
  };
  // 向导内直接装 Docker（用户 2026-11-24 亲令：不必跳主机页；主机页入口保留不动）。
  // 逐台独立：选通道（ssh/agent，agent 不在线禁用）→ 行内二次确认 → 落任务 → 轮询主机态回写，
  // 装好即本页解灰，不离开向导。precheck 不合格（eligible=false）原样显形原因，不假报已提交。
  const [dockerInstallUI, setDockerInstallUI] = useState<Record<number, { phase: 'confirm' | 'busy' | 'submitted' | 'error'; via: DockerInstallVia; msg?: string }>>({});
  const startDockerInstall = async (h: HostOut) => {
    const ui = dockerInstallUI[h.id];
    if (!ui || ui.phase !== 'confirm') {
      setDockerInstallUI((m) => ({ ...m, [h.id]: { phase: 'confirm', via: h.agent?.status === 'online' ? 'agent' : 'ssh' } }));
      return;
    }
    setDockerInstallUI((m) => ({ ...m, [h.id]: { ...ui, phase: 'busy' } }));
    try {
      const r = await dockerInstallBatch([h.id], ui.via);
      const pre = (r.data.precheck ?? []).find((x) => x.host_id === h.id);
      if (pre && !pre.eligible) {
        setDockerInstallUI((m) => ({ ...m, [h.id]: { ...ui, phase: 'error', msg: pre.reason ?? t('dw.docker.precheckFail') } }));
        return;
      }
      setDockerInstallUI((m) => ({ ...m, [h.id]: { ...ui, phase: 'submitted', msg: t('dw.docker.installSubmitted', { id: r.data.task_id, via: ui.via === 'agent' ? t('dw.via.agent') : t('dw.via.ssh') }) } }));
      // 轮询主机态：docker_state 回写 installed 即收（最多约 5 分钟；超时保留提示，用户可手动「检测」）
      for (let i = 0; i < 20; i++) {
        await new Promise((res) => setTimeout(res, 15000));
        try {
          const lr = await listHosts('page_size=100');
          setHosts(lr.data);
          const cur = lr.data.find((x) => x.id === h.id);
          if (cur?.docker_state === 'installed') {
            setDockerInstallUI((m) => { const n = { ...m }; delete n[h.id]; return n; });
            break;
          }
        } catch { /* 单轮刷新失败不中断轮询 */ }
      }
    } catch (e) {
      setDockerInstallUI((m) => ({ ...m, [h.id]: { ...ui, phase: 'error', msg: e instanceof ApiRequestError ? e.message : String(e) } }));
    }
  };
  const setAllModes = (m: 'systemd' | 'docker') => {
    invalidateDownstream();
    setDeployModes(Object.fromEntries([...selected].map((k) => [k, m])) as Record<string, 'systemd' | 'docker'>);
  };

  // 版本步派生：有可选版本的组件须逐件钉定；空集组件（真无可选）按 digest_pending 口径显形
  const versionedComps = useMemo(
    () => [...selected].filter((k) => (versionsByComp[k]?.length ?? 0) > 0),
    [selected, versionsByComp],
  );
  const unpinnedComps = useMemo(
    () => versionedComps.filter((k) => selVersions[k] == null),
    [versionedComps, selVersions],
  );

  // ---- 配置步派生与动作 ----

  const cfgEntryOf = (key: string): WizardConfigEntry | undefined =>
    cfgPreview?.configs.find((c) => c.component_key === key);

  // credential_bearing 判定（生成链 artifact 元数据；→ 建单 0600 落盘判定同口径）
  const credBearingOf = (vr: unknown): boolean => {
    try {
      const doc = vr as { artifact?: { credential_bearing?: boolean } } | null;
      return Boolean(doc?.artifact?.credential_bearing);
    } catch {
      return false;
    }
  };

  const setEdit = (key: string, patch: Partial<CfgEditState>) =>
    setCfgEdits((s) => ({ ...s, [key]: { ...s[key], ...patch } }));

  // 落单资格：未改的组件用生成原文；改过的组件必须有草稿且校验通过、且校验对象=当前文本
  const entryReady = (e: WizardConfigEntry): boolean => {
    if (e.coverage !== 'pinned' || !e.version) return true;
    const st = cfgEdits[e.component_key];
    if (!st || st.text === e.version.content) return true; // 未改=生成原文
    return Boolean(st.draftId && st.validated?.ok && st.validatedText === st.text);
  };
  const allConfigsReady = useMemo(
    () => (cfgPreview?.configs ?? []).every(entryReady),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [cfgPreview, cfgEdits],
  );
  const editedCount = useMemo(
    () => (cfgPreview?.configs ?? []).filter((e) => {
      const st = cfgEdits[e.component_key];
      return e.coverage === 'pinned' && e.version && st && st.text !== e.version.content;
    }).length,
    [cfgPreview, cfgEdits],
  );

  const saveDraft = async (key: string) => {
    const e = cfgEntryOf(key);
    const st = cfgEdits[key];
    if (!e?.version || !e.target_id || !st) return;
    if (st.saving) return;
    setEdit(key, { saving: true, err: undefined });
    try {
      if (st.text === e.version.content) {
        // 回到生成原文=未编辑（落单用原文，不留无意义草稿）
        setEdit(key, { draftId: undefined, draftHash: undefined, validated: undefined, validatedText: undefined });
        return;
      }
      let draftId = st.draftId;
      let draftHash = st.draftHash;
      // 每次保存=新草稿快照（恒 POST 建新 draft）：计划哈希按 config_version_id 计——
      // 原地 PUT 改内容不换 id 会让「改后再落单」命中旧计划幂等重放；快照式草稿保证
      // 落单钉住的 id 所指内容=校验通过的那份。409=同内容版本已存在（真幂等）——采用既有 id。
      {
        let created: ConfigVersionMetaLikeOut | undefined;
        try {
          const r = await createConfigDraft(e.target_id, st.text, e.version.id);
          created = r.data;
        } catch (dup) {
          if (dup instanceof ApiRequestError && dup.status === 409 && dup.body?.code === 'content_hash_conflict') {
            const existing = (dup.body?.details as { existing_version_id?: number } | null)?.existing_version_id;
            if (existing) created = { id: existing, version_no: 0, origin: 'edited', status: 'draft', content_hash: '', created_at: 0 };
          }
          if (!created) throw dup;
        }
        draftId = created.id;
        draftHash = created.content_hash || undefined;
      }
      const vr = await validateConfigVersion(draftId);
      setEdit(key, { draftId, draftHash: vr.data.content_hash || draftHash, validated: vr.data, validatedText: st.text });
    } catch (err) {
      setEdit(key, { err: err instanceof ApiRequestError ? err.message : String(err) });
    } finally {
      setEdit(key, { saving: false });
    }
  };

  // H10：字段回写——以当前编辑器全文调 config-apply-field，返回全文经 setEdit 写回（dirty 判定不变，落版仍需「存草稿并校验」）
  const applyField = async (key: string, fieldId: string, value: string) => {
    const e = cfgEntryOf(key);
    const st = cfgEdits[key];
    if (!e?.version || st?.fieldBusy) return;
    const content = st?.text ?? e.version.content;
    setEdit(key, { fieldBusy: fieldId, fieldErr: undefined });
    try {
      const next = await applyDeployPlanConfigField(key, content, fieldId, value);
      setEdit(key, { text: next });
    } catch (err) {
      setEdit(key, { fieldErr: err instanceof ApiRequestError ? err.message : String(err) });
    } finally {
      setEdit(key, { fieldBusy: undefined });
    }
  };

  // ---- 建单（落单贯通：configs 钉定实际下发的那份内容）----

  const canPlaceOrder = plan && allConfigsReady;
  // execute 产物登记：docker 模式组件镜像即制品（锁定摘要核验在 image_fetch 步），免除本地产物
  const artifactsMissing = execMode === 'execute'
    ? (plan?.resolved_component_keys ?? []).filter((k) => k !== 'nightingale' && deployModes[k] !== 'docker' && !artifactsIn[k]?.trim())
    : [];

  const placeOrder = async () => {
    if (!plan || !canPlaceOrder) return;
    setBusy(true);
    setError(null);
    try {
      // 夜莺单组件单主机走成组/二进制专用建单口（模式随 deployModes）
      if (selected.size === 1 && selected.has('nightingale') && selHosts.size === 1) {
        const mode = deployModes['nightingale'] ?? 'docker';
        const r = await createNightingaleGroup({
          host_id: [...selHosts][0],
          version_id: selVersions['nightingale'],
          admin_password: n9e.admin,
          mysql_password: n9e.mysqlPass || undefined,
          exec_mode: execMode,
          deploy_mode: mode,
          mysql_addr: n9e.mysqlAddr || undefined,
          mysql_user: n9e.mysqlUser || undefined,
          mysql_db: n9e.mysqlDb || undefined,
          redis_addr: n9e.redisAddr || undefined,
          redis_password: n9e.redisPass || undefined,
          companion: mode === 'systemd' ? n9e.companion : undefined,
        });
        const o = await getDeployOrder(r.data.order_id);
        setOrder(o.data.order);
        setOrderHosts(null);
        return;
      }
      const configs: Record<string, { config_version_id: number; credential_bearing?: boolean }> = {};
      if (cfgPreview) {
        for (const e of cfgPreview.configs) {
          if (e.coverage !== 'pinned' || !e.version) continue;
          const st = cfgEdits[e.component_key];
          const draftId = st && st.draftId && st.validated?.ok && st.validatedText === st.text && st.text !== e.version.content
            ? st.draftId
            : null;
          configs[e.component_key] = {
            config_version_id: draftId ?? e.version.id,
            credential_bearing: credBearingOf(e.version.validation_result),
          };
        }
      }
      const artifacts: Record<string, { source: 'local_file'; path: string }> = {};
      if (execMode === 'execute') {
        for (const k of plan.resolved_component_keys) {
          if (deployModes[k] === 'docker') continue; // docker 组件镜像即制品，免登记产物
          const p = artifactsIn[k]?.trim();
          if (p) artifacts[k] = { source: 'local_file', path: p };
        }
      }
      const r = await createDeployOrder({
        component_keys: [...selected],
        versions: Object.fromEntries(Object.entries(selVersions).filter(([k]) => selected.has(k))),
        host_ids: [...selHosts],
        order_type: 'install',
        exec_mode: execMode,
        deploy_modes: deployModes,
        artifacts: execMode === 'execute' ? artifacts : undefined,
        configs,
      });
      setOrder(r.data);
      setOrderHosts(null);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  // 落盘哈希对账：向导所见版本哈希（草稿或原文）vs 订单回执 content_sha256/remote_sha256
  // （含凭据产物落盘为 cred:// 回填态——逐字对账以回执双哈希互证，平台账面以引用记法为准）
  const wizardHashFor = (key: string, configVersionId: number): { hash: string | null; cred: boolean } => {
    const e = cfgEntryOf(key);
    if (!e?.version) return { hash: null, cred: false };
    const cred = credBearingOf(e.version.validation_result);
    if (e.version.id === configVersionId) return { hash: e.version.content_hash, cred };
    const st = cfgEdits[key];
    return { hash: st?.draftHash ?? null, cred };
  };

  const hostColumns = useMemo<ColumnDef<HostOut, any>[]>(
    () => [
      {
        id: 'pick',
        header: t('dw.col.pick'),
        enableSorting: false,
        cell: ({ row }) => (
          <Checkbox
            checked={selHosts.has(row.original.id)}
            onCheckedChange={(v) => toggleHost(row.original.id, Boolean(v))}
          />
        ),
      },
      { accessorKey: 'id', header: 'ID' },
      {
        accessorKey: 'name',
        header: t('dw.col.name'),
        cell: ({ row }) => (
          <span className="block whitespace-normal">
            <span className="flex items-center gap-1.5">
              {row.original.name}
              {row.original.demo && <Badge variant="outline" className="border-[var(--state-demo)]/60 bg-[var(--state-demo)]/10 text-[var(--state-demo)]">{t('dw.demo')}</Badge>}
            </span>
            {(row.original.installed_components?.length ?? 0) > 0 && (
              <span className="mt-1 flex flex-wrap gap-1">
                {row.original.installed_components!.map((k) => (
                  <Badge key={k} variant="outline" className="px-1.5 py-0 text-[10px] font-normal text-muted-foreground">{k}</Badge>
                ))}
              </span>
            )}
          </span>
        ),
      },
      { accessorKey: 'mgmt_ip', header: t('dw.col.ip') },
      { accessorKey: 'status', header: t('dw.col.status') },
      { id: 'agent', accessorFn: (r) => r.agent?.status ?? 'not_installed', header: 'Agent' },
      {
        // DK-2 选主机步同源徽标（DockerBadge 三处之三）+ 注因不等于禁选（禁选口径归模式步）
        id: 'docker',
        header: 'Docker',
        cell: ({ row }) => {
          const h = row.original;
          const reason =
            h.docker_state === 'absent' ? t('dw.host.reasonAbsent')
              : h.docker_state === 'unknown' ? t('dw.host.reasonUnknown')
                : undefined;
          return (
            <span className="block whitespace-normal">
              <DockerBadge state={h.docker_state} version={h.docker_version} composeVersion={h.compose_version} detectedAt={h.docker_detected_at} source={h.docker_detect_source} />
              {reason && (
                <span className="mt-0.5 block text-xs text-[var(--state-warn-text)]">
                  {reason}
                  {h.docker_state === 'absent' && (
                    <>
                      {' '}
                      <Link to="/hosts" className="underline">{t('dw.host.installLink')}</Link>
                    </>
                  )}
                </span>
              )}
            </span>
          );
        },
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [selHosts],
  );

  if (!canWrite) {
    return (
      <div className="flex-1 p-5">
        <Alert variant="destructive">
          <AlertTitle>{t('dw.title')}</AlertTitle>
          <AlertDescription>{t('dw.readonlyDenied')}</AlertDescription>
        </Alert>
      </div>
    );
  }

  const stepDisabled = (n: number): boolean => {
    if (n >= 3 && selected.size === 0) return true;
    if (n >= 4 && (selected.size === 0 || (selHosts.size === 0 && !templateMode))) return true; // 模式步起需组件+主机齐（模板模式免主机）
    if (n === 6 && templateMode) return true; // H13：模板模式只生成模板、不建单
    return false;
  };

  // 第 1 步组件平铺（2026-12-10 用户亲定去分类）：29 件单网格、按显示名
  // 字母序（不分大小写），分类分段撤销。
  const sortedComps = [...comps].sort((a, b) =>
    (a.display_name || a.name).toLowerCase().localeCompare((b.display_name || b.name).toLowerCase()));
  // 方块字母标记：组件键各段首字母（无官方图标时的统一风格标记，不冒充品牌图）
  const compMark = (key: string): string => {
    const parts = key.split(/[-_]/).filter(Boolean);
    if (parts.length >= 2) return (parts[0][0] + parts[1][0]).toUpperCase();
    return key.slice(0, 2).toUpperCase();
  };

  const orderPanel = plan ? (
          <div className="rounded-xl border p-4">
            <h5 className="flex items-center gap-1 text-sm font-semibold">{t('dw.step6.orderTitle')}</h5>
            <div className="mt-2 flex flex-wrap items-center gap-2">
              {(['dry_run', 'execute'] as const).map((m) => (
                <button
                  key={m}
                  className={cn(
                    'rounded-xl border px-4 py-2 text-sm font-medium transition-colors',
                    execMode === m
                      ? 'border-primary bg-primary/15 text-primary'
                      : 'text-muted-foreground hover:bg-accent',
                  )}
                  onClick={() => setExecMode(m)}
                >
                  {m === 'dry_run' ? t('dw.step6.dryRun') : t('dw.step6.execute')}
                </button>
              ))}
            </div>
            {execMode === 'execute' && (
              <div className="mt-2 space-y-2">
                <p className="text-xs text-muted-foreground">
                  {t('dw.step6.artifactsNote')}
                </p>
                {plan.resolved_component_keys.map((k) => (
                  <div key={k} className="flex items-center gap-2">
                    <code className="w-40 shrink-0 text-xs">{k}</code>
                    {deployModes[k] === 'docker' ? (
                      <span className="text-xs text-muted-foreground">{t('dw.step6.dockerNoArtifact')}</span>
                    ) : (
                      <Input
                        className="h-8 text-xs"
                        placeholder={t('dw.step6.artifactPlaceholder')}
                        value={artifactsIn[k] ?? ''}
                        onChange={(ev) => setArtifactsIn((s) => ({ ...s, [k]: ev.target.value }))}
                      />
                    )}
                  </div>
                ))}
                {artifactsMissing.length > 0 && (
                  <p className="text-xs text-[var(--state-warn-text)]">{t('dw.step6.missingArtifacts', { list: artifactsMissing.join(joinSep) })}</p>
                )}
              </div>
            )}
            {cfgPreview && (
              <p className="mt-2 text-xs text-muted-foreground">
                {t('dw.step6.cfgVerList', {
                  list: cfgPreview.configs.filter((e) => e.coverage === 'pinned' && e.version).map((e) => {
                    const st = cfgEdits[e.component_key];
                    const useDraft = st && e.version && st.text !== e.version.content && st.draftId && st.validated?.ok;
                    return t('dw.step6.cfgVer', {
                      k: e.component_key,
                      id: useDraft ? st!.draftId! : e.version!.id,
                      mark: useDraft ? t('dw.step6.draftMark') : t('dw.step6.genMark'),
                    });
                  }).join(lang === 'en' ? '; ' : '；') || t('dw.step6.noCfg'),
                })}
              </p>
            )}
            <div className="mt-3 flex items-center gap-3">
              <Button
                disabled={!canPlaceOrder || busy || (execMode === 'execute' && artifactsMissing.length > 0)}
                onClick={placeOrder}
              >
                {busy ? t('dw.step6.placing') : t('dw.step6.placeOrder')}
              </Button>
              {!allConfigsReady && (
                <span className="text-xs text-[var(--state-warn-text)]">{t('dw.step6.invalidBlock')}</span>
              )}
            </div>
          </div>
  ) : null;

  return (
    <div className="flex-1 overflow-auto p-1" data-skeleton="workbench">
      <div className="mx-auto flex min-h-full max-w-[1460px] items-stretch gap-4">
        <div className="flex min-w-0 flex-1 flex-col">
      <div className="pill-bar mb-4" role="tablist" aria-label={t('dw.stepsAria')}>
        {STEP_LABELS.map((label, i) => {
          const n = i + 1;
          return (
            <button
              key={n}
              className={cn(
                'flex h-10 cursor-pointer items-center gap-2 rounded-xl px-4 text-sm font-medium transition-colors',
                step === n
                  ? 'bg-[var(--surface-active)] text-[var(--accent-text)]'
                  : 'text-muted-foreground hover:bg-[var(--surface-active)]/60',
                stepDisabled(n) && 'opacity-40',
              )}
              onClick={() => setStep(n)}
              disabled={stepDisabled(n)}
            >
              <span className={cn('flex size-5 items-center justify-center rounded-full text-[11px]', step === n ? 'bg-primary text-primary-foreground' : 'bg-muted')}>
                {n}
              </span>
              {t(label)}
            </button>
          );
        })}
      </div>
      {error && (
        <Alert variant="destructive" className="mb-4">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      {step === 1 && (
        <Card className="flex-1 gap-4 px-6 py-5">
          <h4 className="flex items-center gap-1 text-sm font-semibold">{t('dw.step.1')}</h4>
          {missingDeps.length > 0 && (
            <Alert variant="destructive">
              <AlertDescription>{t('dw.step1.missingDeps', { list: missingDeps.join(joinSep) })}</AlertDescription>
            </Alert>
          )}
          {/* 选组件方块：单网格平铺按名称字母序、方块带字母标记、
              第二行默认版本·在册实例数真值；被封件禁用块＋未登记小标。 */}
          <div role="group" aria-label={t('dw.step.1')}>
                <div className="grid grid-cols-3 gap-2.5 lg:grid-cols-4 xl:grid-cols-5">
                  {sortedComps.map((c) => {
                    const on = selected.has(c.key);
                    const blocked = Boolean(c.deploy_blocked);
                    return (
                      <button
                        key={c.key}
                        type="button"
                        disabled={blocked}
                        aria-pressed={on}
                        onClick={() => toggleComp(c.key, !on)}
                        className={cn(
                          'relative flex min-h-[104px] flex-col items-center justify-center gap-1 rounded-2xl border px-2 py-3 text-center transition-colors',
                          on
                            ? 'border-primary bg-primary/15 font-semibold text-[var(--accent-text)] ring-2 ring-primary/50'
                            : 'border-[var(--border)] bg-[var(--surface-input)] hover:border-primary/50 hover:bg-primary/5',
                          blocked && 'cursor-not-allowed opacity-50 hover:border-[var(--border)] hover:bg-[var(--surface-input)]',
                        )}
                      >
                        <span className={cn('flex size-10 items-center justify-center rounded-xl text-[13px] font-bold tracking-wide', on && !blocked ? 'bg-primary text-primary-foreground' : 'bg-primary/10 text-primary')}>
                          {compMark(c.key)}
                        </span>
                        <span className="text-sm leading-tight">{c.display_name || c.name}</span>
                        {blocked && <span className="text-[11px] text-[var(--state-down-text)]">{t('comp.deployable.blocked')}</span>}
                        {!blocked && (
                          <span className="text-[11px] font-normal text-muted-foreground">
                            {c.default_version
                              ? t('dw.tile.meta', { v: c.default_version, n: c.instances_count ?? 0 })
                              : t('dw.tile.metaNoVer', { n: c.instances_count ?? 0 })}
                          </span>
                        )}
                        {on && !blocked && (
                          <span className="absolute right-1.5 top-1.5 flex size-4 items-center justify-center rounded-full bg-primary text-[10px] text-primary-foreground">✓</span>
                        )}
                      </button>
                    );
                  })}
                </div>
          </div>
          <div className="mt-auto pt-2">
            <Button disabled={selected.size === 0} onClick={() => setStep(2)}>
              {t('dw.step1.next', { n: selected.size })}
            </Button>
          </div>
        </Card>
      )}

      {step === 2 && (
        <Card className="flex-1 gap-4 px-6 py-5">
          <h4 className="flex items-center gap-1 text-sm font-semibold">
            {t('dw.step.2')}
            <Button variant="outline" size="sm" className="ml-auto" onClick={() => setRegistryOpen(true)}>
              {t('dw.step2.registry')}
            </Button>
          </h4>
          <div className="space-y-3" data-testid="wizard-version-step">
            {[...selected].map((k) => {
              const vs = versionsByComp[k] ?? [];
              return (
                <div key={k} className="rounded-xl border p-4">
                  <div className="mb-2 flex items-center gap-2"><p className="text-sm font-medium"><code>{k}</code></p><Badge variant="outline">{t('dw.step2.versionCount', { n: vs.length })}</Badge></div>
                  <VersionPicker
                    componentKey={k}
                    value={selVersions[k] ?? null}
                    onChange={handleVersionChange(k)}
                    onVersionsLoaded={handleVersionsLoaded(k)}
                    disabled={!canWrite}
                    emptyHint={t('dw.step2.emptyHint')}
                  />
                  {vs.length === 0 && loadedKeys.has(k) && (
                    <p className="text-muted-foreground mt-1 text-xs">{t('dw.step2.none')}</p>
                  )}
                </div>
              );
            })}
          </div>
          {loadedKeys.size < selected.size && (
            <p className="text-muted-foreground text-sm">{t('dw.step2.loading', { a: loadedKeys.size, b: selected.size })}</p>
          )}
          {loadedKeys.size >= selected.size && unpinnedComps.length > 0 && (
            <Alert variant="destructive">
              <AlertDescription>{t('dw.step2.needVersions', { list: unpinnedComps.join(joinSep) })}</AlertDescription>
            </Alert>
          )}
          <div className="mt-auto flex gap-2 pt-2">
            <Button variant="outline" onClick={() => setStep(1)}>{t('dw.prev')}</Button>
            <Button disabled={loadedKeys.size < selected.size || unpinnedComps.length > 0} onClick={() => setStep(3)}>
              {t('dw.step2.next', { n: selected.size, m: Object.keys(selVersions).filter((k) => selected.has(k)).length })}
            </Button>
          </div>
        </Card>
      )}

      {step === 3 && (
        <Card className="flex-1 gap-4 px-6 py-5">
          <h4 className="flex items-center gap-1 text-sm font-semibold">{t('dw.step.3')}</h4>
          <label className="flex cursor-pointer items-start gap-2 rounded-[16px] border border-border bg-muted/40 px-3 py-2.5">
            <Checkbox checked={templateMode} onCheckedChange={(v) => toggleTemplateMode(Boolean(v))} className="mt-0.5" />
            <span className="text-xs leading-relaxed">
              <span className="text-sm font-medium">{t('dw.step3.templateMode')}</span>
            </span>
          </label>
          <DataTable<HostOut>
            columns={hostColumns}
            data={hosts}
            error={null}
            getRowId={(h) => String(h.id)}
            searchPlaceholder={t('dw.searchHosts')}
            emptyMessage={t('dw.step3.emptyHosts')}
          />
          <div className="mt-auto flex gap-2 pt-2">
            <Button variant="outline" onClick={() => setStep(2)}>{t('dw.prev')}</Button>
            <Button disabled={selHosts.size === 0 && !templateMode} onClick={() => setStep(4)}>
              {templateMode
                ? t('dw.step3.nextTemplate')
                : t('dw.step3.next', { n: selHosts.size })}
            </Button>
          </div>
        </Card>
      )}

      {step === 4 && (
        <Card className="flex-1 gap-4 px-6 py-5">
          <h4 className="flex items-center gap-1 text-sm font-semibold">
            {t('dw.step.4')}
          </h4>
          <div className="space-y-1">
            {dockerHostsBlockReason && (
              <p className="text-xs text-[var(--state-warn-text)]">{t('dw.step4.hostsBlockHint', { r: dockerHostsBlockReason })}</p>
            )}
            {[...selHosts]
              .map((id) => hosts.find((h) => h.id === id))
              .filter((h): h is HostOut => Boolean(h))
              .filter((h) => !hostDockerState(h).ok && h.docker_state !== 'installed')
              .map((h) => {
                const ui = dockerInstallUI[h.id];
                const agentOnline = h.agent?.status === 'online';
                const via = ui?.via ?? (agentOnline ? 'agent' : 'ssh');
                return (
                  <div key={h.id} className="flex flex-wrap items-center gap-2 text-xs">
                    <span className="font-medium">{h.name}</span>
                    <span className="text-muted-foreground">{hostDockerState(h).label}</span>
                    {(!ui || ui.phase === 'error') && (
                      <>
                        <span className="inline-flex overflow-hidden rounded-lg border">
                          {(['ssh', 'agent'] as const).map((v) => (
                            <button
                              key={v}
                              disabled={v === 'agent' && !agentOnline}
                              title={v === 'agent' && !agentOnline ? t('dw.step4.agentOffline') : v === 'agent' ? t('dw.step4.viaAgentTip') : t('dw.step4.viaSshTip')}
                              className={cn('px-2 py-1', via === v ? 'bg-primary/15 font-medium text-primary' : 'text-muted-foreground', v === 'agent' && !agentOnline && 'cursor-not-allowed opacity-40')}
                              onClick={() => setDockerInstallUI((m) => ({ ...m, [h.id]: { phase: 'error', via: v, msg: undefined } }))}
                            >
                              {v === 'agent' ? 'Agent' : 'SSH'}
                            </button>
                          ))}
                        </span>
                        <Button size="sm" variant="outline" className="h-7 px-2 text-xs" onClick={() => startDockerInstall(h)}>{t('dw.step4.installDocker')}</Button>
                        {ui?.phase === 'error' && ui.msg && <span className="text-destructive">{ui.msg}</span>}
                      </>
                    )}
                    {ui?.phase === 'confirm' && (
                      <>
                        <span>{t('dw.step4.confirmInstall', { name: h.name })}</span>
                        <Button size="sm" className="h-7 px-2 text-xs" onClick={() => startDockerInstall(h)}>{t('dw.step4.confirmInstallBtn')}</Button>
                        <Button size="sm" variant="ghost" className="h-7 px-2 text-xs" onClick={() => setDockerInstallUI((m) => { const n = { ...m }; delete n[h.id]; return n; })}>{t('dw.cancel')}</Button>
                      </>
                    )}
                    {ui?.phase === 'busy' && <span className="text-muted-foreground">{t('dw.step4.submitting')}</span>}
                    {ui?.phase === 'submitted' && <span className="text-muted-foreground">{ui.msg}</span>}
                  </div>
                );
              })}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs text-muted-foreground">{t('dw.step4.switchAll')}</span>
            {(['systemd', 'docker'] as const).map((m) => (
              <button
                key={m}
                className={cn(
                  'rounded-xl border px-4 py-2 text-sm font-medium transition-colors',
                  dockerCount === selected.size && m === 'docker' ? 'border-primary bg-primary/15 text-primary'
                    : m === 'systemd' && dockerCount === 0 ? 'border-primary bg-primary/15 text-primary'
                      : 'text-muted-foreground hover:bg-accent',
                )}
                onClick={() => setAllModes(m)}
              >
                {t('dw.step4.allMode', { m })}
              </button>
            ))}
            <span className="text-xs text-muted-foreground">{t('dw.step4.dockerCount', { n: dockerCount, total: selected.size })}</span>
          </div>
          <div className="space-y-2">
            {[...selected].map((k) => {
              const reason = dockerBlockReasonOf(k);
              const mode = deployModes[k] ?? 'systemd';
              return (
                <div key={k} className="rounded-xl border p-4">
                  <div className="flex flex-wrap items-center gap-2">
                    <p className="text-sm font-medium"><code>{k}</code></p>
                    <div className="flex gap-1.5">
                      {(['systemd', 'docker'] as const).map((m) => {
                        const blocked = m === 'docker' && Boolean(reason);
                        return (
                          <button
                            key={m}
                            className={cn(
                              'rounded-xl border px-4 py-2 text-sm font-medium transition-colors',
                              mode === m
                                ? 'border-primary bg-primary/15 text-primary'
                                : blocked
                                  ? 'cursor-not-allowed text-muted-foreground/50 line-through'
                                  : 'text-muted-foreground hover:bg-accent',
                            )}
                            title={blocked ? reason ?? '' : undefined}
                            disabled={blocked}
                            onClick={() => { invalidateDownstream(); setDeployModes((s) => ({ ...s, [k]: m })); }}
                          >
                            {m}
                          </button>
                        );
                      })}
                    </div>
                  </div>
                  {reason && <p className="mt-1 text-xs text-[var(--state-warn-text)]">{t('dw.step4.blockReason', { r: reason })}</p>}
                  {k === 'nightingale' && (
                    <div className="mt-3 grid grid-cols-2 gap-2">
                      <Input type="password" placeholder="Nightingale admin password (new)" value={n9e.admin} onChange={(e) => setN9e({ ...n9e, admin: e.target.value })} />
                      <Input type="password" placeholder={mode === 'systemd' ? 'MySQL password' : 'MySQL password (empty = auto)'} value={n9e.mysqlPass} onChange={(e) => setN9e({ ...n9e, mysqlPass: e.target.value })} />
                      {mode === 'systemd' && (
                        <label className="col-span-2 flex items-center gap-2 text-sm">
                          <input type="checkbox" checked={n9e.companion} onChange={(e) => setN9e({ ...n9e, companion: e.target.checked })} />
                          {t('dw.n9e.companion')}
                        </label>
                      )}
                      {mode === 'systemd' && !n9e.companion && (<>
                        <Input placeholder="MySQL addr host:port" value={n9e.mysqlAddr} onChange={(e) => setN9e({ ...n9e, mysqlAddr: e.target.value })} />
                        <Input placeholder="Redis addr host:port" value={n9e.redisAddr} onChange={(e) => setN9e({ ...n9e, redisAddr: e.target.value })} />
                        <Input placeholder="MySQL user (n9e)" value={n9e.mysqlUser} onChange={(e) => setN9e({ ...n9e, mysqlUser: e.target.value })} />
                        <Input placeholder="MySQL db (n9e)" value={n9e.mysqlDb} onChange={(e) => setN9e({ ...n9e, mysqlDb: e.target.value })} />
                        <Input type="password" placeholder="Redis password (optional)" value={n9e.redisPass} onChange={(e) => setN9e({ ...n9e, redisPass: e.target.value })} />
                      </>)}
                    </div>
                  )}
                  {dockerSwitchRecOf(k) && (
                    <Button
                      variant="outline"
                      size="sm"
                      className="mt-1"
                      onClick={() => {
                        const rec = dockerSwitchRecOf(k);
                        if (!rec) return;
                        handleVersionChange(k)(rec.id);
                        setDeployModes((s) => ({ ...s, [k]: 'docker' }));
                      }}
                    >
                      {t('dw.step4.switchDocker', { v: dockerSwitchRecOf(k)?.version ?? '' })}
                    </Button>
                  )}
                </div>
              );
            })}
          </div>
          <div>
            <h5 className="mb-2 flex items-center gap-1 text-sm font-semibold">{t('dw.step4.hostCap')}</h5>
            <div className="flex flex-wrap gap-2">
              {[...selHosts].map((id) => {
                const h = hosts.find((x) => x.id === id);
                if (!h) return null;
                const st = hostDockerState(h);
                return (
                  <div key={id} className="flex items-center gap-2 rounded-xl border p-2 text-xs">
                    <span className="font-medium">{t('dw.hostTag', { name: h.name, id })}</span>
                    <span className={st.ok ? 'text-[var(--state-ok-text)]' : h.docker_version == null ? 'text-[var(--state-unknown-text)]' : 'text-[var(--state-warn-text)]'}>{st.label}</span>
                    <Button variant="outline" size="sm" disabled={probing.has(id)} onClick={() => probeDocker(id)}>
                      {probing.has(id) ? t('dw.step4.probing') : t('dw.step4.probe')}
                    </Button>
                  </div>
                );
              })}
            </div>
          </div>
          <div className="mt-auto flex gap-2 pt-2">
            <Button variant="outline" onClick={() => setStep(3)}>{t('dw.prev')}</Button>
            <Button onClick={() => setStep(5)}>
              {t('dw.step4.next', { s: selected.size - dockerCount, d: dockerCount })}
            </Button>
          </div>
        </Card>
      )}

      {step === 5 && (
        <Card className="flex-1 gap-4 px-6 py-5">
          <h4 className="flex items-center gap-1 text-sm font-semibold">
            {t('dw.step.5')}
          </h4>
          {templateMode && (
            <p className="rounded-[16px] border border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] px-3 py-2 text-xs leading-relaxed text-[var(--state-warn-text)]">
              {t('dw.step5.templateWarn')}
            </p>
          )}
          {cfgLoading || !cfgPreview ? (
            <p className="text-muted-foreground text-sm">{t('dw.step5.generating')}</p>
          ) : (
            <div className="space-y-3">
              <p className="text-muted-foreground text-xs leading-relaxed">
                {t('dw.step5.pickTopo', { sel: selected.size ? [...selected].join(joinSep) : '—', topo: cfgPreview.configs.map((c) => c.component_key).join(' → ') || '—' })}
              </p>
              {cfgPreview.configs.map((e) => {
                const st = cfgEdits[e.component_key];
                const dirty = Boolean(e.version && st && st.text !== e.version.content);
                const stale = Boolean(
                  e.version && st && st.text !== e.version.content
                  && st.draftId && st.validated?.ok && st.validatedText !== undefined && st.validatedText !== st.text,
                );
                return (
                  <div key={e.component_key} className="rounded-[20px] border border-border bg-card p-4 shadow-[var(--shadow-soft)]">
                    <div className="flex flex-wrap items-center gap-2">
                      <p className="text-sm font-medium"><code>{e.component_key}</code></p>
                      <CopyButton text={st?.text ?? e.version?.content ?? ''} />
                      {e.engine && <Badge variant="outline" className="border-primary/40 bg-primary/10 text-primary">{e.engine}</Badge>}
                      {e.template_mode && <Badge variant="outline" className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]">{t('dw.step5.templateWarnShort')}</Badge>}
                      {e.file_name && e.coverage === 'pinned' && e.version ? (
                        <div className="pill-bar p-1" role="tablist" aria-label={t('dw.step5.viewAria', { k: e.component_key })}>
                          <button type="button" role="tab" className="pill h-7 px-2.5 text-xs" aria-selected={(st?.view ?? 'rendered') === 'rendered'} data-active={(st?.view ?? 'rendered') === 'rendered'} onClick={() => setEdit(e.component_key, { view: 'rendered' })}>
                            {t('dw.step5.rendered')}<code className="text-[11px]">{e.file_name}</code>
                          </button>
                          <button type="button" role="tab" className="pill h-7 px-2.5 text-xs" aria-selected={st?.view === 'template'} data-active={st?.view === 'template'} onClick={() => setEdit(e.component_key, { view: 'template' })}>
                            {t('dw.step5.template')}
                            {(e.template_flags ?? []).map((f) => <span key={f} className="type-chip ml-1 py-0 text-[10px]">{f}</span>)}
                          </button>
                        </div>
                      ) : (
                        e.file_name && <span className="text-xs"><code>{e.file_name}</code>{t('dw.step5.fileFmt', { f: '', fmt: e.format ?? '' })}</span>
                      )}
                      {e.coverage === 'pinned' && e.version && (
                        <>
                          <InfoTip label={t('dw.versionDetails')}>{t('dw.step5.versionLine', { n: e.version.version_no, meta: `${e.version.origin}/${e.version.status}` })}<br />sha256 <code className="break-all">{e.version.content_hash}</code></InfoTip>
                          {dirty ? (
                            <Badge variant="outline" className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]">{t('dw.step5.modified')}</Badge>
                          ) : (
                            <Badge variant="outline" className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]">{t('dw.step5.unmodified')}</Badge>
                          )}
                        </>
                      )}
                    </div>
                    {e.coverage !== 'pinned' && (
                      <p className="text-muted-foreground mt-1 text-xs">{e.note}</p>
                    )}
                    {e.coverage === 'pinned' && e.version && (
                      <>
                        <div className="mt-1.5 space-y-0.5">
                          {e.hosts.map((h) => (
                            <p key={h.host_id} className="text-xs text-muted-foreground">
                              {t('dw.step5.writeTo', { name: h.host_name, id: h.host_id })}<code>{h.remote_path}</code>
                            </p>
                          ))}
                        </div>
                        <div className={cn('mt-2', (e.fields?.length ?? 0) > 0 && 'flex flex-col gap-3 lg:flex-row lg:items-start')}>
                        <div className="min-w-0 flex-1">
                        {st?.view === 'template' ? (
                          e.template_source != null ? (
                            <Textarea
                              readOnly
                              aria-label={t('dw.step5.template')}
                              className="h-96 bg-[var(--secondary)] font-mono text-xs"
                              value={e.template_source}
                            />
                          ) : (
                            <p className="flex h-96 items-center justify-center rounded-xl border border-dashed text-xs text-muted-foreground">
                              {t('dw.step5.noTemplateSource')}
                            </p>
                          )
                        ) : (
                        <Textarea
                          className="h-96 font-mono text-xs"
                          value={st?.text ?? e.version.content}
                          onChange={(ev) => setEdit(e.component_key, { text: ev.target.value, hint: undefined })}
                        />
                        )}
                        <div className="mt-2 flex flex-wrap items-center gap-2">
                          <Button
                            variant="outline"
                            size="sm"
                            disabled={st?.saving}
                            aria-disabled={!dirty}
                            className={cn(!dirty && 'opacity-45')}
                            onClick={() => (dirty
                              ? saveDraft(e.component_key)
                              : setEdit(e.component_key, { hint: t('dw.step5.hintUnmodified') }))}
                          >
                            {st?.saving ? t('dw.step5.saving') : t('dw.step5.saveDraft')}
                          </Button>
                          <Button
                            variant="ghost"
                            size="sm"
                            disabled={st?.saving}
                            aria-disabled={!dirty}
                            className={cn(!dirty && 'opacity-45')}
                            onClick={() => (dirty
                              ? setEdit(e.component_key, { text: e.version!.content, hint: undefined })
                              : setEdit(e.component_key, { hint: t('dw.step5.hintNoRevert') }))}
                          >
                            {t('dw.step5.revert')}
                          </Button>
                          {st?.hint && !dirty && <span className="text-xs text-muted-foreground" role="status">{st.hint}</span>}
                          {dirty && st?.draftId && st.validated?.ok && !stale && (
                            <Badge variant="outline" className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]">
                              {t('dw.step5.validated', { id: st.draftId })}
                            </Badge>
                          )}
                          {stale && (
                            <Badge variant="outline" className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]">
                              {t('dw.step5.stale')}
                            </Badge>
                          )}
                        </div>
                        {st?.validated && !st.validated.ok && (
                          <Alert variant="destructive" className="mt-2">
                            <AlertTitle>{t('dw.step5.invalidTitle')}</AlertTitle>
                            <AlertDescription>
                              <ul className="list-disc space-y-1 pl-4">
                                {st.validated.errors.map((it, i) => (
                                  <li key={i} className="text-xs">
                                    <code>{it.code}</code>
                                    {t('dw.step5.errorLine', {
                                      line: it.line ? t('dw.step5.atLine', { n: it.line }) : '',
                                      field: it.field ? t('dw.step5.field', { f: it.field }) : '',
                                      reason: it.reason,
                                    })}
                                  </li>
                                ))}
                              </ul>
                            </AlertDescription>
                          </Alert>
                        )}
                        {st?.err && (
                          <Alert variant="destructive" className="mt-2">
                            <AlertDescription>{st.err}</AlertDescription>
                          </Alert>
                        )}
                        </div>
                        {((parsedFields[e.component_key] ?? e.fields)?.length ?? 0) > 0 && (
                          <ConfigFieldsPanel
                            fields={parsedFields[e.component_key] ?? e.fields ?? []}
                            busyFieldId={st?.fieldBusy ?? null}
                            error={st?.fieldErr ?? null}
                            onApply={(fid, v) => void applyField(e.component_key, fid, v)}
                            linkSource={{
                              componentKey: e.component_key,
                              hostId: selHosts.size === 1 ? [...selHosts][0] : null,
                              content: st?.text ?? e.version.content,
                              onContent: (next) => setEdit(e.component_key, { text: next }),
                            }}
                          />
                        )}
                        </div>
                      </>
                    )}
                  </div>
                );
              })}
            </div>
          )}
          <div className="mt-auto flex gap-2 pt-2">
            <Button variant="outline" onClick={() => setStep(4)}>{t('dw.prev')}</Button>
            <Button disabled={cfgLoading || !cfgPreview || !allConfigsReady || busy || templateMode} onClick={genPlan}>
              {templateMode
                ? t('dw.step5.templateNoOrder')
                : busy ? t('dw.step5.building') : editedCount > 0
                  ? t('dw.step5.nextEdited', { n: editedCount, ok: allConfigsReady ? t('dw.step5.allValid') : t('dw.step5.someInvalid') })
                  : t('dw.step5.next')}
            </Button>
          </div>
        </Card>
      )}

      {step === 6 && plan && (
        <Card className="flex-1 gap-4 px-6 py-5">
          <h4 className="flex items-center gap-1 text-sm font-semibold">
            {t('dw.step.6')}
            {plan.notes.length > 0 && (
              <InfoTip>
                {plan.notes.map((n, i) => (
                  <span key={i}>{i > 0 && <br />}{n}</span>
                ))}
              </InfoTip>
            )}
          </h4>
          <p className="text-muted-foreground text-xs leading-relaxed">
            {t('dw.step5.pickTopo', { sel: plan.requested_component_keys.join(joinSep), topo: plan.resolved_component_keys.join(' → ') })}
            {plan.auto_added.length > 0 && (
              <>{t('dw.step6.autoAdded', { list: plan.auto_added.map((a) => a.key).join(joinSep), reason: plan.auto_added[0].reason })}</>
            )}
          </p>
          {plan.digest_pending && (
            <Alert variant="warning">
              <AlertTitle>{t('dw.step6.digestPendingTitle')}</AlertTitle>
              <AlertDescription>{t('dw.step6.digestPendingDesc')}</AlertDescription>
            </Alert>
          )}
          <DataTable<DeployPlanOut['matrix'][number]['steps'][number] & { host_label?: string }>
            columns={[
              {
                id: 'host',
                header: t('dw.col.host'),
                enableSorting: false,
                cell: ({ row }) => (row.original.host_label ?? ''),
              },
              { accessorKey: 'seq', header: t('dw.col.step') },
              {
                accessorKey: 'component_key',
                header: t('dw.col.component'),
                cell: ({ row }) => (
                  <span className="flex items-center gap-1.5">
                    <code>{row.original.component_key}</code>
                    {row.original.version && (
                      <Badge variant="outline" className="border-primary/40 bg-primary/10 text-primary">
                        {row.original.version}
                      </Badge>
                    )}
                    {row.original.digest_pending && <span className="text-xs text-[var(--state-warn-text)]">{t('dw.digestPendingTag')}</span>}
                  </span>
                ),
              },
              { accessorKey: 'effect_mode', header: t('dw.col.effectMode') },
              {
                id: 'actions_seq',
                header: t('dw.col.actions'),
                enableSorting: false,
                size: 400,
                cell: ({ row }) => <span className="text-muted-foreground block max-w-md whitespace-normal break-all text-xs">{row.original.actions.join(' → ')}</span>,
              },
            ]}
            data={plan.matrix.flatMap((m) =>
              m.steps.map((s) => ({ ...s, host_label: s.seq === 1 ? t('dw.hostTag', { name: m.host_name, id: m.host_id }) : '' })),
            )}
            error={null}
            emptyMessage="—"
            pageSize={20}
          />
          {/* 订单回执与落盘哈希对账（wizardcfg：向导所见逐位对账） */}
          {order && (
            <div className="rounded-xl border p-4">
              <h5 className="text-sm font-semibold">
                {t('dw.step6.orderTitleLine', { id: order.id, meta: `${order.order_type}/${orderStatus ?? order.status}` })}
              </h5>
              {!orderHosts && <p className="mt-1 text-xs text-muted-foreground">{t('dw.step6.orderLoading')}</p>}
              {orderHosts && (
                <div className="mt-2 space-y-2">
                  {orderHosts.map((h) => (
                    <div key={h.host_id} className="rounded border p-2">
                      <p className="text-xs font-medium">
                        {t('dw.hostTagDash', { name: h.host_name, id: h.host_id })} <span className={cn(
                          h.status === 'succeeded' ? 'text-[var(--state-ok-text)]' : h.status === 'failed' ? 'text-[var(--state-down-text)]' : 'text-muted-foreground',
                        )}>{h.status}</span>
                        {h.failure_msg && <span className="text-[var(--state-down-text)]">{t('dw.step6.failureWrap', { m: h.failure_msg })}</span>}
                      </p>
                      <div className="mt-1 flex flex-wrap gap-1">
                        {h.steps.map((s) => (
                          <span key={s.seq} className={cn(
                            'rounded border px-1.5 py-0.5 text-[10px]',
                            s.status === 'succeeded' ? 'border-[var(--state-ok-border)] text-[var(--state-ok-text)]'
                              : s.status === 'failed' ? 'border-[var(--state-down-border)] text-[var(--state-down-text)]'
                                : 'text-muted-foreground',
                          )}>
                            {s.seq}:{s.component_key || t('dw.step6.precheck')}:{s.action}
                            {s.status === 'skipped' ? t('dw.step6.stSkipped') : s.status === 'failed' ? t('dw.step6.stFailed') : ''}
                          </span>
                        ))}
                      </div>
                      {h.steps.filter((s) => {
                        if (s.action !== 'deploy_time_config') return false;
                        const d = (s.detail ?? {}) as { content_sha256?: string };
                        // 只对拿到落盘回执的成功步渲染对账行；跳过/未执行步不预判 ✗（dry_run 落盘口径见下方整单注记）
                        return s.status === 'succeeded' && Boolean(d.content_sha256);
                      }).map((s) => {
                        const d = (s.detail ?? {}) as {
                          remote_path?: string; content_sha256?: string; remote_sha256?: string;
                          config_version_id?: number; cred_refs_replaced?: number;
                        };
                        const w = wizardHashFor(s.component_key, d.config_version_id ?? 0);
                        const match = w.hash != null && d.content_sha256 != null && w.hash === d.content_sha256;
                        const onDisk = d.content_sha256 != null && d.content_sha256 === d.remote_sha256;
                        return (
                          <div key={`rc-${s.seq}`} className="mt-1 rounded bg-muted/40 p-2 text-[11px] leading-relaxed">
                            <p>{t('dw.step6.recon', { k: s.component_key })}<code>{d.remote_path}</code> ← {t('dw.step6.cfgRef', { id: d.config_version_id ?? 0 })}</p>
                            <p className={cn(match ? 'text-[var(--state-ok-text)]' : w.cred ? 'text-muted-foreground' : 'text-[var(--state-down-text)]')}>
                              {w.cred
                                ? t('dw.step6.reconCred')
                                : match ? t('dw.step6.reconMatch') : t('dw.step6.reconMismatch')}
                            </p>
                            <p className={cn(onDisk ? 'text-[var(--state-ok-text)]' : 'text-[var(--state-down-text)]')}>
                              {onDisk ? t('dw.step6.diskMatch') : t('dw.step6.diskMismatch')}
                            </p>
                            <p className="text-muted-foreground">{t('dw.step6.hashLine', { w: w.hash ? w.hash.slice(0, 16) + '…' : '—', r: d.content_sha256?.slice(0, 16) ?? '—', d: d.remote_sha256?.slice(0, 16) ?? '—' })}</p>
                          </div>
                        );
                      })}
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}

          <div className="mt-auto flex items-center gap-3 pt-2">
            <Button variant="outline" onClick={() => setStep(5)}>{t('dw.prev')}</Button>
          </div>
        </Card>
      )}

        </div>
        <aside className="sticky top-1 h-[calc(100dvh-6rem)] w-[320px] shrink-0 self-start">
          <Card className="h-full gap-3 px-4 py-4">
            <h4 className="text-sm font-semibold">{t('dw.summary.title')}</h4>
            <div>
              <p className="text-xs font-medium text-muted-foreground">{t('dw.summary.components')}</p>
              {selected.size === 0 ? (
                <p className="mt-0.5 text-xs">{t('dw.summary.none')}</p>
              ) : (
                <ul className="mt-1 space-y-0.5">
                  {[...selected].map((k) => {
                    const c = comps.find((x) => x.key === k);
                    const pinned = selVersions[k] ? (versionsByComp[k] ?? []).find((v) => v.id === selVersions[k]) : undefined;
                    return (
                      <li key={k} className="flex items-baseline justify-between gap-2 text-xs">
                        <span className="truncate">{c?.display_name || c?.name || k}</span>
                        <span className="shrink-0 text-muted-foreground">{pinned?.version ?? c?.default_version ?? '—'}</span>
                      </li>
                    );
                  })}
                </ul>
              )}
            </div>
            <div>
              <p className="text-xs font-medium text-muted-foreground">{t('dw.summary.hosts')}</p>
              {templateMode ? (
                <p className="mt-0.5 text-xs">{t('dw.summary.templateMode')}</p>
              ) : selHosts.size === 0 ? (
                <p className="mt-0.5 text-xs">{t('dw.summary.none')}</p>
              ) : (
                <ul className="mt-1 space-y-0.5">
                  {[...selHosts].map((id) => {
                    const h = hosts.find((x) => x.id === id);
                    return (
                      <li key={id} className="flex items-baseline justify-between gap-2 text-xs">
                        <span className="truncate">{h?.name ?? `#${id}`}</span>
                        <span className="shrink-0 text-muted-foreground">{h?.mgmt_ip ?? ''}</span>
                      </li>
                    );
                  })}
                </ul>
              )}
            </div>
            <div>
              <p className="text-xs font-medium text-muted-foreground">{t('dw.summary.modes')}</p>
              {[...selected].filter((k) => deployModes[k]).length === 0 ? (
                <p className="mt-0.5 text-xs">{t('dw.summary.none')}</p>
              ) : (
                <ul className="mt-1 space-y-0.5">
                  {[...selected].filter((k) => deployModes[k]).map((k) => (
                    <li key={k} className="flex items-baseline justify-between gap-2 text-xs">
                      <span className="truncate">{k}</span>
                      <span className="shrink-0 text-muted-foreground">{deployModes[k]}</span>
                    </li>
                  ))}
                </ul>
              )}
            </div>
            <div>
              <p className="text-xs font-medium text-muted-foreground">{t('dw.summary.configs')}</p>
              {!cfgPreview || cfgPreview.configs.filter((e) => e.file_name).length === 0 ? (
                <p className="mt-0.5 text-xs">{t('dw.summary.none')}</p>
              ) : (
                <ul className="mt-1 space-y-0.5">
                  {cfgPreview.configs.filter((e) => e.file_name).map((e) => (
                    <li key={e.component_key} className="flex items-baseline justify-between gap-2 text-xs">
                      <span className="truncate">{e.component_key}</span>
                      <span className="shrink-0 text-muted-foreground">{e.file_name}</span>
                    </li>
                  ))}
                </ul>
              )}
            </div>
            <div className="mt-auto">{step === 6 && orderPanel}</div>
          </Card>
        </aside>
      </div>

      <Sheet open={registryOpen} onOpenChange={setRegistryOpen}>
        <SheetContent side="right" className="flex flex-col sm:max-w-6xl" data-testid="version-registry-drawer">
          <SheetHeader>
            <SheetTitle>{t('dw.step2.registryTitle')}</SheetTitle>
          </SheetHeader>
          <div className="flex min-h-0 flex-1 flex-col px-4 pb-4">
            {registryOpen && (
              <Suspense fallback={<p className="text-muted-foreground py-8 text-center text-sm">{t('comp.loading')}</p>}>
                <ComponentsPage />
              </Suspense>
            )}
          </div>
        </SheetContent>
      </Sheet>
    </div>
  );
}
