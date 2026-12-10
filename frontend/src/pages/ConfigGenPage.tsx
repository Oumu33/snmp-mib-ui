// 配置生成页 —— 六步向导（用户 2026-10-31 亲定链路）：选组件 → 选设备 → 选 MIB → 选 OID → 测试数据 → 生成配置。
// 第 5 步是硬闸：OID 未在真设备上实测出值不许进生成（勾选集只落实测通过项；带病 OID 默认剔除，
// 用户坚持保留须显式确认并以 source_ref=user_kept_after_failed_test 留痕，实测明细在 audit device_oid_test 可回查）。
// 第 6 步按现行 configgen 通道落 config_versions 草稿（生成即落草稿，不直达 active）；与 WP-06 draft/validate
// 写侧接口的对接（草稿编辑/validate/收编）留待 WP-06 线完工后接入，本页先给部署中心下发入口（既有 dispatch 通道）。
// 「MIB 模块×OID」目录=backend mibsem.go 语义登记表的前端投影（configModules.ts），生成层预言机 fail-closed 兜底。
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { DragScrollDiv } from '@/components/DragScroll';
import { InfoTip } from '@/components/InfoTip';
import { CopyButton } from '../components/CopyButton';
import { ArrowLeft, ArrowRight, FlaskConical, RefreshCw, Wand2, Router, Target, Boxes, Workflow } from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  GenEngine, GenResult, GenDiff, listDevices, listConfigTargets, generateConfig, oidTest, checkIngestion,
  type IngestCheckOut,
  listHosts, getHost, DeviceOut, ConfigTargetOut, InstanceOut, OIDSelectionOut, OIDTestOut,
  listOIDSelections, saveOIDSelections, listConfigVersions, getConfigVersion, configVersionDiff,
  dispatchConfigGroup,
  ConfigVersionFull, ApiRequestError, fmtTime,
  type ComponentVersionOut,
  getLinkOptions, getComponentLinks, applyComponentLinks, unbindComponentLink,
  type LinkOption, type ComponentLink,
} from '../api/client';
import { useI18n } from '@/i18n';
import { CONFIG_MODULES, applicableModuleKeys, moduleByKey, checkableOIDs, tierLabel, moduleLabel, moduleNote, moduleMibRef, oidHelp, OID_CATEGORIES, oidCategoryOf, oidCategoryLabel } from '../lib/configModules';
import { DataTable } from '../components/DataTable';
import { RenderGuard } from '../components/RenderGuard';
import { VersionPicker } from '../components/VersionPicker';
import { StatCard, StatCardGrid } from '../components/StatBlock';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Checkbox } from '@/components/ui/checkbox';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';

// 引擎名走词条表（双语）；此映射只存键，渲染期 t() 取词。
const ENGINE_KEY: Record<GenEngine, 'cg.engine.snmpYml' | 'cg.engine.vmagent' | 'cg.engine.telegraf' | 'cg.engine.categraf'> = {
  snmp_yml: 'cg.engine.snmpYml',
  vmagent: 'cg.engine.vmagent',
  telegraf: 'cg.engine.telegraf',
  categraf: 'cg.engine.categraf',
};

//  入库验证四态词条键。
const INGEST_VERDICT_KEY: Record<'fresh' | 'stale' | 'absent' | 'unknown', 'cg.ingest.verdict.fresh' | 'cg.ingest.verdict.stale' | 'cg.ingest.verdict.absent' | 'cg.ingest.verdict.unknown'> = {
  fresh: 'cg.ingest.verdict.fresh',
  stale: 'cg.ingest.verdict.stale',
  absent: 'cg.ingest.verdict.absent',
  unknown: 'cg.ingest.verdict.unknown',
};

// 实测失败分类呈现（snmpx 采集六分类如实转述；禁把超时冒充认证失败——定版点 4）。
// 双语键表（UI 渲染用）；另留 CLASS_LABEL 中文原表仅供审计留痕 source_ref 拼装（数据不改）。
const CLASS_KEY: Record<string, 'cg.cls.timeout' | 'cg.cls.noSuchObject' | 'cg.cls.authFailed' | 'cg.cls.viewBlocked' | 'cg.cls.tooBig' | 'cg.cls.counterAbnormal'> = {
  timeout: 'cg.cls.timeout',
  noSuchObject: 'cg.cls.noSuchObject',
  auth_failed: 'cg.cls.authFailed',
  view_blocked: 'cg.cls.viewBlocked',
  tooBig: 'cg.cls.tooBig',
  counter_abnormal: 'cg.cls.counterAbnormal',
};

const CLASS_LABEL: Record<string, string> = {
  timeout: '超时/不可达',
  noSuchObject: '无此对象',
  auth_failed: '凭据认证失败',
  view_blocked: '视图无数据/空子树',
  tooBig: '响应过大（PDU 超限）',
  counter_abnormal: '计数器异常',
};

// 七步链步骤名（双语键；顺序即步骤序）：第 6 步「选承接配置文件的设备」是本次新增，
// 与第 2 步「选需要抓取的设备」分清两种设备——一个是被抓取的监控对象，一个是承接生成配置文件的主机。
const STEP_KEYS = ['cg.step.1', 'cg.step.2', 'cg.step.3', 'cg.step.4', 'cg.step.5', 'cg.step.6', 'cg.step.7', 'cg.step.8'] as const;

// 生成引擎→组件 key（VS-5：生成入参钉所用组件版本；映射与后端 engineComponentKey 同尺）
const ENGINE_COMPONENT: Record<GenEngine, string> = {
  snmp_yml: 'snmp-exporter',
  vmagent: 'vmagent',
  telegraf: 'telegraf',
  categraf: 'categraf',
};

// 承接设备候选（第 6 步）：component_key 匹配且已部署（status!=='undeployed'，与平台已部署闸同口径）。
function deployedCandidates(instances: InstanceOut[], componentKey: string): InstanceOut[] {
  return instances.filter((i) => i.component_key === componentKey && i.status !== 'undeployed');
}

// 设备抓取 target 地址（与后端 configgen/vmagent.go 的 snmpTargetAddr 同口径：非缺省 161 端口才显式带端口）。
function deviceTargetAddr(d: DeviceOut): string {
  return d.port > 0 && d.port !== 161 ? `${d.mgmt_ip}:${d.port}` : d.mgmt_ip;
}

type TestCell = { status: 'running' | 'pass' | 'fail'; out?: OIDTestOut; error?: string };

// 生成结果束（ 融合生成：一轮向导可成对产出多引擎结果，各带生效版本对照）
type GenBundle = {
  engine: GenEngine;
  result: GenResult;
  activeVersion: ConfigVersionFull | null;
  diffInfo: GenResult['diff'];
  // 多 agent 口径：snmp_yml+vmagent 融合生成按承接主机分组，标签用于第⑦步分组展示（非融合引擎为空）。
  groupLabel?: string;
};

const cellKey = (deviceId: number, oid: string) => `${deviceId}|${oid}`;
const cellModuleKey = (deviceId: number, module: string) => `${deviceId}|${module}`;

async function runPool<T>(items: T[], n: number, fn: (t: T) => Promise<void>) {
  let i = 0;
  const workers = Array.from({ length: Math.max(1, Math.min(n, items.length)) }, async () => {
    while (i < items.length) {
      const idx = i++;
      await fn(items[idx]);
    }
  });
  await Promise.all(workers);
}

export default function ConfigGenPage({ role }: { role: string | null }) {
  const readOnly = role === 'viewer';
  const { t, lang } = useI18n();
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [step, setStep] = useState(0);

  // ---- ① 组件 ----
  const [engine, setEngine] = useState<GenEngine>('snmp_yml');
  // VS-1/VS-4：选组件后版本下拉展开（全平台唯一 VersionPicker）；默认选中该组件默认版，用户可改。
  const [versionByEngine, setVersionByEngine] = useState<Record<GenEngine, number | null>>({ snmp_yml: null, vmagent: null, telegraf: null, categraf: null });
  const [versionObjByEngine, setVersionObjByEngine] = useState<Record<GenEngine, ComponentVersionOut | undefined>>({ snmp_yml: undefined, vmagent: undefined, telegraf: undefined, categraf: undefined });
  const [versionsByEngine, setVersionsByEngine] = useState<Record<GenEngine, ComponentVersionOut[]>>({ snmp_yml: [], vmagent: [], telegraf: [], categraf: [] });

  // ---- ② 设备 ----
  const [devices, setDevices] = useState<DeviceOut[]>([]);
  const [targets, setTargets] = useState<ConfigTargetOut[]>([]);
  const [instances, setInstances] = useState<InstanceOut[]>([]);
  const [deviceIds, setDeviceIds] = useState<Set<number>>(new Set());

  // ---- ③④ MIB 模块与 OID 勾选 ----
  const [moduleKeys, setModuleKeys] = useState<Set<string>>(new Set());
  const [checked, setChecked] = useState<Set<string>>(new Set());

  // ---- ⑤ 实测 ----
  const [tests, setTests] = useState<Record<string, TestCell>>({});
  const [testBusy, setTestBusy] = useState(false);
  //  入库验证（实测的最后一环：回查 VM 确认数据真入库；证据面、不进落集硬闸）
  const [ingestBusy, setIngestBusy] = useState(false);
  const [ingestRes, setIngestRes] = useState<IngestCheckOut | null>(null);
  const runIngestCheck = async () => {
    setIngestBusy(true);
    try {
      const r = await checkIngestion({ device_ids: Array.from(deviceIds), modules: Array.from(moduleKeys).sort() });
      setIngestRes(r.data);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setIngestBusy(false);
    }
  };
  const [keepAllowed, setKeepAllowed] = useState(false);
  const [keeps, setKeeps] = useState<Set<string>>(new Set()); // cellKey 用户确认保留的带病 OID
  const [savedCells, setSavedCells] = useState<Record<string, number>>({}); // device|module → 已落选择集行数
  const [saving, setSaving] = useState(false);
  const autoSigRef = useRef(''); //  自动落集签名（实测/保留/勾选变化才重落）
  const [strayPending, setStrayPending] = useState<OIDSelectionOut[]>([]); // 所选设备在他模块的 pending 勾选（生成硬闸）

  // ---- ⑥ 生成 ----
  const [bundles, setBundles] = useState<GenBundle[]>([]);
  const [genBusy, setGenBusy] = useState(false);
  const [groupBusy, setGroupBusy] = useState(false);

  // 分组同单下发（缺口① C 案）：同一承接分组的成对版本（snmp_yml + vmagent 抓取
  // 配置 + remote-write.flags）合成一张订单——全员落地后联合终判、判败整组回滚，
  // 不再两单分发互等对方先生效。成员闸参数在此按各版本现行 active 取齐。
  const doGroupDispatch = async (anchor: GenBundle) => {
    setGroupBusy(true);
    setError(null);
    try {
      const group = anchor.groupLabel ? bundles.filter((b) => b.groupLabel === anchor.groupLabel) : [anchor];
      const vers: Array<{ id: number; hash: string; targetId: number }> = [];
      for (const b of group) {
        if (b.result.version && b.result.target) {
          vers.push({ id: b.result.version.id, hash: b.result.version.content_hash, targetId: b.result.target.id });
        }
        const wd = b.result.write_dest;
        if (wd?.version && wd.target) {
          vers.push({ id: wd.version.id, hash: wd.version.content_hash, targetId: wd.target.id });
        }
      }
      if (vers.length < 2) throw new Error(t('cg.groupDispatchTooFew'));
      const members = [];
      for (const v of vers) {
        const tgt = targets.find((tg) => tg.id === v.targetId);
        let expected = '';
        if (tgt?.active_version_id) {
          const av = await getConfigVersion(tgt.active_version_id);
          expected = av.data.content_hash;
        }
        members.push({ version_id: v.id, content_hash: v.hash, expected_active_hash: expected, gate4_confirm: true, deletion_confirm: true });
      }
      const r = await dispatchConfigGroup({ exec_mode: 'execute', members });
      setNotice(t('cg.groupDispatchDone', { id: r.data.order_id, n: members.length }));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setGroupBusy(false);
    }
  };
  //  融合（用户定版）：选 snmp_yml 时 vmagent 为必选配套——同一轮向导成对
  // 生成 snmp.yml + vmagent 抓取配置（vmagent 的 job 由后端生成器自动指向
  // snmp_exporter），不再让用户切引擎重走一遍。
  const fused = engine === 'snmp_yml';
  const activeEngines: GenEngine[] = fused ? ['snmp_yml', 'vmagent'] : [engine];

  const selectedDevices = useMemo(() => devices.filter((d) => deviceIds.has(d.id)), [devices, deviceIds]);

  // ---- ⑥ 承接配置文件的设备（与第②步「被抓取的设备」是两种不同的设备，不许混）----
  // snmp.yml 的承接实例由所选设备的「采集归属」决定（既有口径：生成 vmagent 抓取配置时，
  // 其 scrape 目标写死指向该采集归属——换一个承接实例会导致 snmp.yml 与 vmagent 的目标错配，
  // 故本步不单独选它，只展示与校验部署闸）。
  // 多 agent 口径（用户 2026-12-04 追加）：所选设备若归属不同采集器（collector_instance_id
  // 不同），按承接主机（即该采集器实例）拆成多套配置对，分别生成、分别下发——不许混进
  // 一份配置。零采集归属的设备在第②步已被 deviceBlockReason 挡住，不会流入这里。
  interface CollectorGroup { collectorId: number; exporterInstance: InstanceOut | null; devices: DeviceOut[] }
  const collectorGroups = useMemo<CollectorGroup[]>(() => {
    if (!fused) return [];
    const byCollector = new Map<number, DeviceOut[]>();
    for (const d of selectedDevices) {
      const cid = d.collector_instance_id;
      if (cid == null) continue;
      byCollector.set(cid, [...(byCollector.get(cid) ?? []), d]);
    }
    return Array.from(byCollector.entries())
      .map(([cid, devs]) => ({ collectorId: cid, exporterInstance: instances.find((i) => i.id === cid) ?? null, devices: devs }))
      .sort((a, b) => a.collectorId - b.collectorId);
  }, [fused, selectedDevices, instances]);

  // telegraf / categraf 的承接实例是用户在第⑥步真正可选的（无类似耦合约束；
  // fused 时的 vmagent 不走这条——见下方「确认关联」，按承接主机分组各自关联）。
  const [carrierByEngine, setCarrierByEngine] = useState<Record<GenEngine, number | null>>({ snmp_yml: null, vmagent: null, telegraf: null, categraf: null });
  useEffect(() => {
    setCarrierByEngine((prev) => {
      const next = { ...prev };
      let changed = false;
      // fused 时 vmagent 走「确认关联」（vmagentAssoc），不占这条自动选位；
      // 独立选 vmagent 为主引擎（非经 snmp_yml 融合）时仍用本通用自动选位。
      for (const e of (fused ? ['telegraf', 'categraf'] : ['vmagent', 'telegraf', 'categraf']) as GenEngine[]) {
        const cands = deployedCandidates(instances, ENGINE_COMPONENT[e]);
        if (next[e] == null || !cands.some((c) => c.id === next[e])) {
          const pick = cands[0]?.id ?? null;
          if (pick !== next[e]) { next[e] = pick; changed = true; }
        }
      }
      return changed ? next : prev;
    });
  }, [instances, fused]);

  // ---- 确认关联（vmagent ↔ snmp-exporter，用户 2026-12-04 追加）----
  // 走平台既有「组件一键关联」口径（component_links）：source=snmp-exporter 承接实例，
  // field_id=scraped_by_vmagent，target=vmagent 实例。候选只列已登记 vmagent 实例，
  // running 才可选（后端 handleComponentLinkOptions 同口径）；改选/解绑即调既有
  // apply/unbind 接口，stale 由接口读时派生（enrichLink）。该字段是旗标型
  // （Compose=flag）：不落任何配置文本，content 参数传固定占位值即可。
  interface VMAgentAssoc { options: LinkOption[]; link: ComponentLink | null; selected: number | null; loading: boolean; busy: boolean; err: string | null }
  const [vmagentAssoc, setVmagentAssoc] = useState<Record<number, VMAgentAssoc>>({});

  const loadVmagentAssoc = useCallback(async (group: CollectorGroup) => {
    if (!group.exporterInstance || group.exporterInstance.component_key !== 'snmp-exporter') return;
    setVmagentAssoc((prev) => ({ ...prev, [group.collectorId]: { ...(prev[group.collectorId] ?? { options: [], link: null, selected: null, busy: false, loading: false, err: null }), loading: true, err: null } }));
    try {
      const [opts, lnks] = await Promise.all([
        getLinkOptions('snmp-exporter', 'scraped_by_vmagent'),
        getComponentLinks(group.exporterInstance.host_id, 'snmp-exporter'),
      ]);
      const mine = lnks.data.find((l) => l.field_id === 'scraped_by_vmagent') ?? null;
      const firstRunning = opts.data.find((o) => o.selectable);
      setVmagentAssoc((prev) => ({ ...prev, [group.collectorId]: {
        options: opts.data, link: mine, selected: mine ? mine.target_instance_id : (firstRunning?.instance_id ?? null),
        loading: false, busy: false, err: null,
      } }));
    } catch (e) {
      setVmagentAssoc((prev) => ({ ...prev, [group.collectorId]: { ...(prev[group.collectorId] ?? { options: [], link: null, selected: null, busy: false, loading: false, err: null }), loading: false, err: e instanceof ApiRequestError ? e.message : String(e) } }));
    }
  }, []);

  useEffect(() => {
    for (const g of collectorGroups) {
      if (g.exporterInstance && !vmagentAssoc[g.collectorId]) void loadVmagentAssoc(g);
    }
  }, [collectorGroups, vmagentAssoc, loadVmagentAssoc]);

  const saveVmagentAssoc = async (group: CollectorGroup, instanceId: number) => {
    if (!group.exporterInstance) return;
    setVmagentAssoc((prev) => ({ ...prev, [group.collectorId]: { ...prev[group.collectorId], busy: true, err: null } }));
    try {
      const r = await applyComponentLinks({
        source_host_id: group.exporterInstance.host_id, source_component_key: 'snmp-exporter',
        field_id: 'scraped_by_vmagent', content: 'n/a', target_instance_ids: [instanceId], target_datasource_ids: [],
      });
      const mine = r.links.find((l) => l.field_id === 'scraped_by_vmagent') ?? null;
      setVmagentAssoc((prev) => ({ ...prev, [group.collectorId]: { ...prev[group.collectorId], link: mine, selected: mine?.target_instance_id ?? instanceId, busy: false } }));
    } catch (e) {
      setVmagentAssoc((prev) => ({ ...prev, [group.collectorId]: { ...prev[group.collectorId], busy: false, err: e instanceof ApiRequestError ? e.message : String(e) } }));
    }
  };

  const unbindVmagentAssoc = async (group: CollectorGroup) => {
    const assoc = vmagentAssoc[group.collectorId];
    if (!assoc?.link) return;
    setVmagentAssoc((prev) => ({ ...prev, [group.collectorId]: { ...prev[group.collectorId], busy: true, err: null } }));
    try {
      await unbindComponentLink(assoc.link.id, 'n/a');
      const firstRunning = assoc.options.find((o) => o.selectable);
      setVmagentAssoc((prev) => ({ ...prev, [group.collectorId]: { ...prev[group.collectorId], link: null, selected: firstRunning?.instance_id ?? null, busy: false } }));
    } catch (e) {
      setVmagentAssoc((prev) => ({ ...prev, [group.collectorId]: { ...prev[group.collectorId], busy: false, err: e instanceof ApiRequestError ? e.message : String(e) } }));
    }
  };


  // ---- 写入指向（用户 2026-12-04 追加）：采集终点不许藏在部署旗标里——同一「确认关联」步
  // 一并呈现「这台 vmagent 写进哪套 VM」，候选=已部署 VM 接入点（vmauth/vminsert/
  // victoria-metrics，走既有 linkSpecs["vmagent"]["remote_write"] 口径，Preferred=vmauth）；
  // 默认带出该 vmagent 现有关联，可改选/可多选（remote_write 本身 Multi=true）。
  // 该字段 Compose=flag：关联只落库，不改配置文本；docker/systemd 渲染时按关联生成
  // -remoteWrite.url 旗标（既有口径，未改）——这里只是把决定权从「部署时隐藏」搬到
  // 「生成前用户可见可改」。
  const vmagentOptKey = (o: LinkOption) => (o.datasource_id != null ? `ds:${o.datasource_id}` : `inst:${o.instance_id}`);
  const vmagentLinkKey = (l: ComponentLink) =>
    l.target_kind === 'datasource' && l.target_datasource_id != null ? `ds:${l.target_datasource_id}` : `inst:${l.target_instance_id}`;

  interface WriteDestState { options: LinkOption[]; selectedKeys: string[]; loading: boolean; busy: boolean; err: string | null }
  const [writeDest, setWriteDest] = useState<Record<number, WriteDestState>>({}); // 键=vmagent 实例 id

  const loadWriteDest = useCallback(async (vmagentInst: InstanceOut) => {
    setWriteDest((prev) => ({ ...prev, [vmagentInst.id]: { ...(prev[vmagentInst.id] ?? { options: [], selectedKeys: [], busy: false, loading: false, err: null }), loading: true, err: null } }));
    try {
      // C1 定版口径（QUICK-CONTRACT-ADDENDUM 契约 1）：默认勾选只认 options 接口
      // 带 source_host_id 时回的 selected 标记，不再前端拼 links 重建（旧法实查
      // 列表无勾选——缺陷 C1 本体）。
      const opts = await getLinkOptions('vmagent', 'remote_write', vmagentInst.host_id);
      const selectedKeys = opts.data.filter((o) => o.selected).map(vmagentOptKey);
      setWriteDest((prev) => ({ ...prev, [vmagentInst.id]: { options: opts.data, selectedKeys, loading: false, busy: false, err: null } }));
    } catch (e) {
      setWriteDest((prev) => ({ ...prev, [vmagentInst.id]: { ...(prev[vmagentInst.id] ?? { options: [], selectedKeys: [], busy: false, loading: false, err: null }), loading: false, err: e instanceof ApiRequestError ? e.message : String(e) } }));
    }
  }, []);

  const saveWriteDest = async (vmagentInst: InstanceOut, keys: string[]) => {
    setWriteDest((prev) => ({ ...prev, [vmagentInst.id]: { ...prev[vmagentInst.id], busy: true, err: null } }));
    try {
      const inst: number[] = [], ds: number[] = [];
      for (const k of keys) {
        const [kind, id] = k.split(':');
        if (kind === 'ds') ds.push(Number(id)); else inst.push(Number(id));
      }
      const r = await applyComponentLinks({
        source_host_id: vmagentInst.host_id, source_component_key: 'vmagent',
        field_id: 'remote_write', content: 'n/a', target_instance_ids: inst, target_datasource_ids: ds,
      });
      const mine = r.links.filter((l) => l.field_id === 'remote_write');
      setWriteDest((prev) => ({ ...prev, [vmagentInst.id]: { ...prev[vmagentInst.id], selectedKeys: mine.map(vmagentLinkKey), busy: false } }));
    } catch (e) {
      setWriteDest((prev) => ({ ...prev, [vmagentInst.id]: { ...prev[vmagentInst.id], busy: false, err: e instanceof ApiRequestError ? e.message : String(e) } }));
    }
  };

  const toggleWriteDest = (vmagentInst: InstanceOut, o: LinkOption) => {
    if (!o.selectable) return;
    const cur = writeDest[vmagentInst.id]?.selectedKeys ?? [];
    const k = vmagentOptKey(o);
    const next = cur.includes(k) ? cur.filter((x) => x !== k) : [...cur, k];
    void saveWriteDest(vmagentInst, next);
  };

  // ---- telegraf/categraf 写入指向（向导改造包第⑥步，三引擎同呈）：关联挂在引擎
  // 实例自身（source=实例所在主机+引擎组件键，field=output_url/writer_url，均单选），
  // 后端生成时按该关联渲染 outputs/[[writer]] 段。默认勾选同 C1 口径：只认
  // options 带 source_host_id 回的 selected 标记。未选时第⑦步生成被拦（见
  // engineWriteGateOk），不许静默生成无写入配置的产物。
  const ENGINE_WRITE_FIELD: Partial<Record<GenEngine, string>> = { telegraf: 'output_url', categraf: 'writer_url' };
  const [engineWriteDest, setEngineWriteDest] = useState<Record<number, WriteDestState>>({}); // 键=引擎实例 id

  const loadEngineWriteDest = useCallback(async (inst: InstanceOut, engineKey: GenEngine) => {
    const field = ENGINE_WRITE_FIELD[engineKey];
    if (!field) return;
    setEngineWriteDest((prev) => ({ ...prev, [inst.id]: { ...(prev[inst.id] ?? { options: [], selectedKeys: [], busy: false, loading: false, err: null }), loading: true, err: null } }));
    try {
      const opts = await getLinkOptions(ENGINE_COMPONENT[engineKey], field, inst.host_id);
      const selectedKeys = opts.data.filter((o) => o.selected).map(vmagentOptKey);
      setEngineWriteDest((prev) => ({ ...prev, [inst.id]: { options: opts.data, selectedKeys, loading: false, busy: false, err: null } }));
    } catch (e) {
      setEngineWriteDest((prev) => ({ ...prev, [inst.id]: { ...(prev[inst.id] ?? { options: [], selectedKeys: [], busy: false, loading: false, err: null }), loading: false, err: e instanceof ApiRequestError ? e.message : String(e) } }));
    }
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  const saveEngineWriteDest = async (inst: InstanceOut, engineKey: GenEngine, opt: LinkOption) => {
    const field = ENGINE_WRITE_FIELD[engineKey];
    if (!field || !opt.selectable) return;
    setEngineWriteDest((prev) => ({ ...prev, [inst.id]: { ...prev[inst.id], busy: true, err: null } }));
    try {
      // Compose=single 字段（telegraf output_url）的 apply 要在源实例现行配置全文里
      // 改写字段：取该实例配置目标的生效版本全文作 content；取不到（无目标/无生效版，
      // 如 pull 形态字段本就不在本文件）退回 'n/a'——后端对字段真缺席的内容放行
      // 关联保存（关联行即状态）。flag 型（categraf writer_url）内容不参与改写。
      let content = 'n/a';
      const tgt = targets.find((x) => x.instance_id === inst.id);
      if (tgt) {
        try {
          const vers = await listConfigVersions(tgt.id);
          const active = vers.data.versions.find((v) => v.status === 'active');
          if (active) {
            const full = await getConfigVersion(active.id);
            if (full.data.content) content = full.data.content;
          }
        } catch { /* 取全文失败不拦保存，退回占位口径 */ }
      }
      const isDs = opt.datasource_id != null;
      const r = await applyComponentLinks({
        source_host_id: inst.host_id, source_component_key: ENGINE_COMPONENT[engineKey],
        field_id: field, content,
        target_instance_ids: isDs ? [] : [opt.instance_id],
        target_datasource_ids: isDs && opt.datasource_id != null ? [opt.datasource_id] : [],
      });
      const mine = r.links.filter((l) => l.field_id === field);
      setEngineWriteDest((prev) => ({ ...prev, [inst.id]: { ...prev[inst.id], selectedKeys: mine.map(vmagentLinkKey), busy: false } }));
    } catch (e) {
      setEngineWriteDest((prev) => ({ ...prev, [inst.id]: { ...prev[inst.id], busy: false, err: e instanceof ApiRequestError ? e.message : String(e) } }));
    }
  };

  // 非融合引擎的承接实例一经确定（第①步后自动默认/第⑧步改选），即加载其写入指向。
  useEffect(() => {
    if (fused) return;
    const instId = carrierByEngine[engine];
    if (instId == null || engineWriteDest[instId]) return;
    const inst = instances.find((i) => i.id === instId);
    if (inst) void loadEngineWriteDest(inst, engine);
  }, [fused, engine, carrierByEngine, instances, engineWriteDest, loadEngineWriteDest]);

  // 组→其确认关联选定的 vmagent 实例（跨组可能重复命中同一 vmagent，各自独立加载一次即可）。
  useEffect(() => {
    for (const g of collectorGroups) {
      const vmagentId = vmagentAssoc[g.collectorId]?.selected;
      if (vmagentId == null) continue;
      if (writeDest[vmagentId]) continue;
      const inst = instances.find((i) => i.id === vmagentId);
      if (inst) void loadWriteDest(inst);
    }
  }, [collectorGroups, vmagentAssoc, instances, writeDest, loadWriteDest]);

  const reload = useCallback(async () => {
    try {
      const [d, t, h] = await Promise.all([listDevices(), listConfigTargets(), listHosts()]);
      setDevices(d.data);
      setTargets(t.data);
      // 载体实例解析用（vmagent/telegraf 目标实例）：实例权威在主机档案（config-targets 只在有产物后存在）
      const insts: InstanceOut[] = [];
      for (const host of h.data) {
        try {
          const hd = await getHost(host.id);
          for (const i of hd.data.instances ?? []) insts.push(i as InstanceOut);
        } catch { /* 单主机读取失败不阻断 */ }
      }
      setInstances(insts);
      setError(null);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    }
  }, []);

  useEffect(() => { void reload(); }, [reload]);

  // 设备生成要件（planForDevice 生成层校验集的同款前置：凭据/snmp 版本/采集档/采集归属）。
  // 平台纳管闭环（onboarding_status=complete）当前无写入路径（建档一律 incomplete，6.1.4），
  // 故置灰口径=生成要件缺失；纳管状态列如实展示，不据此置灰（偏差登记 config-flow 报告）。
  const deviceBlockReason = (d: DeviceOut): string | null => {
    const missing: string[] = [];
    if (!d.credential_id) missing.push(t('cg.blockNoCredential'));
    if (!d.snmp_version) missing.push(t('cg.blockNoSnmpVersion'));
    if (!['core', 'aggregation', 'access'].includes(d.collect_tier)) missing.push(t('cg.blockNoTier'));
    if (d.collector_instance_id == null) missing.push(t('cg.blockNoCollector'));
    return missing.length > 0 ? missing.join(lang === 'en' ? ', ' : '、') : null;
  };

  const selectedDeviceTypes = useMemo(() => Array.from(new Set(selectedDevices.map((d) => d.device_type))), [selectedDevices]);
  const selectableModules = useMemo(() => {
    if (selectedDevices.length === 0) return [];
    return CONFIG_MODULES.filter((m) => {
      if (m.optIn) return true;
      if (m.upsOnly) return selectedDeviceTypes.includes('ups');
      return selectedDeviceTypes.every((t) => applicableModuleKeys(t).includes(m.key));
    });
  }, [selectedDeviceTypes]);

  const checkedOIDsOf = useCallback((mkey: string) => {
    const m = moduleByKey(mkey);
    if (!m) return [] as string[];
    return checkableOIDs(m).filter((o) => checked.has(o.oid)).map((o) => o.oid);
  }, [checked]);

  const totalChecked = useMemo(() => {
    let n = 0;
    for (const mk of moduleKeys) n += checkedOIDsOf(mk).length;
    return n;
  }, [moduleKeys, checkedOIDsOf]);

  // ---- 第 5 步：逐 cell 真实测（设备×OID；标量 GET 带实例后缀，表列 walk）----
  const runTests = async () => {
    const jobs: Array<{ d: DeviceOut; oid: string; walk: boolean }> = [];
    for (const d of selectedDevices) {
      for (const mk of moduleKeys) {
        const m = moduleByKey(mk);
        if (!m) continue;
        if (m.upsOnly && d.device_type !== 'ups') continue;
        if (!m.optIn && !applicableModuleKeys(d.device_type).includes(mk)) continue;
        for (const o of checkableOIDs(m)) {
          if (!checked.has(o.oid)) continue;
          jobs.push({ d, oid: o.oid, walk: o.kind === 'column' });
        }
      }
    }
    if (jobs.length === 0) return;
    setTestBusy(true);
    setError(null);
    setNotice(null);
    setTests((prev) => {
      const next = { ...prev };
      for (const j of jobs) next[cellKey(j.d.id, j.oid)] = { status: 'running' };
      return next;
    });
    let done = 0;
    await runPool(jobs, 3, async (j) => {
      const oid = j.walk ? j.oid : `${j.oid}.0`;
      try {
        const r = await oidTest(j.d.id, oid, j.walk, 20);
        const out = r.data;
        const pass = out.classification === 'ok' && out.values.some((v) => v.value !== '');
        setTests((prev) => ({ ...prev, [cellKey(j.d.id, j.oid)]: { status: pass ? 'pass' : 'fail', out } }));
      } catch (e) {
        setTests((prev) => ({ ...prev, [cellKey(j.d.id, j.oid)]: { status: 'fail', error: e instanceof ApiRequestError ? e.message : String(e) } }));
      } finally {
        done++;
        if (done % 5 === 0 || done === jobs.length) setNotice(t('cg.testProgress', { d: done, n: jobs.length }));
      }
    });
    setTestBusy(false);
    setNotice(t('cg.testDone', { n: jobs.length }));
  };

  // 实测结论聚合（按当前勾选集）。
  const testSummary = useMemo(() => {
    let total = 0, pass = 0, fail = 0, untested = 0;
    for (const d of selectedDevices) {
      for (const mk of moduleKeys) {
        const m = moduleByKey(mk);
        if (!m) continue;
        if (m.upsOnly && d.device_type !== 'ups') continue;
        if (!m.optIn && !applicableModuleKeys(d.device_type).includes(mk)) continue;
        for (const o of checkableOIDs(m)) {
          if (!checked.has(o.oid)) continue;
          total++;
          const c = tests[cellKey(d.id, o.oid)];
          if (!c || c.status === 'running') untested++;
          else if (c.status === 'pass') pass++;
          else fail++;
        }
      }
    }
    return { total, pass, fail, untested };
  }, [selectedDevices, moduleKeys, checked, tests]);

  // 生成硬闸：每个（设备×适用模块）格子至少 1 个实测通过/显式保留 OID，且选择集已落库。
  const perDeviceModule = useMemo(() => {
    const rows: Array<{ d: DeviceOut; mkey: string; pass: number; kept: number; saved: number; blocked: boolean }> = [];
    for (const d of selectedDevices) {
      for (const mk of Array.from(moduleKeys).sort()) {
        const m = moduleByKey(mk);
        if (!m) continue;
        if (m.upsOnly && d.device_type !== 'ups') continue;
        if (!m.optIn && !applicableModuleKeys(d.device_type).includes(mk)) continue;
        let pass = 0, kept = 0;
        for (const o of checkableOIDs(m)) {
          if (!checked.has(o.oid)) continue;
          const c = tests[cellKey(d.id, o.oid)];
          if (c?.status === 'pass') pass++;
          else if (c?.status === 'fail' && keeps.has(cellKey(d.id, o.oid))) kept++;
        }
        const saved = savedCells[cellModuleKey(d.id, mk)] ?? 0;
        rows.push({ d, mkey: mk, pass, kept, saved, blocked: pass + kept === 0 });
      }
    }
    return rows;
  }, [selectedDevices, moduleKeys, checked, tests, keeps, savedCells]);

  const step5GateOk = perDeviceModule.length > 0 && perDeviceModule.every((r) => !r.blocked && r.saved > 0) && testSummary.untested === 0;

  // 落选择集（第 5 步完成动作）：整组替换（device+module），只落 实测通过 + 显式保留 两类。
  const persistSelections = async () => {
    if (testSummary.untested > 0) { setError(t('cg.untestedBlock')); return; }
    setSaving(true);
    setError(null);
    const saved: Record<string, number> = { ...savedCells };
    const keptList: string[] = [];
    try {
      for (const d of selectedDevices) {
        for (const mk of Array.from(moduleKeys).sort()) {
          const m = moduleByKey(mk);
          if (!m) continue;
          if (m.upsOnly && d.device_type !== 'ups') continue;
          if (!m.optIn && !applicableModuleKeys(d.device_type).includes(mk)) continue;
          const rows: Array<{ oid: string; oid_name: string; ref: string; kept: boolean }> = [];
          for (const o of checkableOIDs(m)) {
            if (!checked.has(o.oid)) continue;
            const c = tests[cellKey(d.id, o.oid)];
            if (c?.status === 'pass' && c.out) {
              rows.push({ oid: o.oid, oid_name: o.name, kept: false,
                ref: `oid-test pass cls=ok dur=${c.out.duration_ms}ms device=${d.mgmt_ip}` });
            } else if (c?.status === 'fail' && keeps.has(cellKey(d.id, o.oid))) {
              const cls = c.out ? CLASS_LABEL[c.out.classification] ?? c.out.classification : (c.error ?? 'fail');
              rows.push({ oid: o.oid, oid_name: o.name, kept: true,
                ref: `user_kept_after_failed_test(${cls})；实测明细见审计 device_oid_test device=${d.mgmt_ip}` });
              keptList.push(`${d.name}/${o.name}`);
            }
          }
          if (rows.length === 0) continue; // 零通过格子不落集——生成闸按 blocked 拦
          try {
            await saveOIDSelections({
              device_id: d.id, module: mk,
              selections: rows.map((r) => ({
                oid: r.oid, oid_name: r.oid_name, enabled: 1,
                source: 'measured', source_ref: r.ref, verify_status: 'verified',
              })),
            });
          } catch (e) {
            // 点测闸的 missing 名单在 details 里——必须点名到 OID（带设备/模块），
            // 只报 message 用户无从下手（2026-12-04 主聊亲测发现）。
            if (e instanceof ApiRequestError && e.body?.code === 'oid_not_tested') {
              const det = e.body.details as { missing?: string[] } | undefined;
              const list = det?.missing?.length ? det.missing.join(', ') : '';
              throw new Error(`${d.name} / ${mk}: ${e.message}${list ? ` — ${list}` : ''}`);
            }
            throw e;
          }
          saved[cellModuleKey(d.id, mk)] = rows.length;
        }
      }
      setSavedCells(saved);
      setNotice(keptList.length > 0
        ? t('cg.savedKept', { n: keptList.length, list: keptList.join(lang === 'en' ? ', ' : '、') })
        : t('cg.savedClean'));
      await refreshStrayPending();
    } catch (e) {
      // 失败不许清签名：自动落集 effect 依赖 saving，清签名会在 saving 复位后
      // 立即以同一签名重试、失败再清——无限打转（按钮在「落选择集/落集中…」
      // 间反复切换，2026-12-04 主聊亲测）。保留签名后，同一条件不再自动重试；
      // 条件变化（实测/保留/勾选变）产生新签名才再落，或用户点手动按钮重试。
      setError(t('cg.saveFailed', { e: e instanceof Error ? e.message : String(e) }));
    } finally {
      setSaving(false);
    }
  };

  //  自动落集：实测全部完成（无未测、无空转格）后自动落选择集——用户不必再
  // 满页找按钮；签名（实测结论+保留集+勾选集）变化才重落，失败保留签名不自动重试。
  const persistRef = useRef(persistSelections);
  persistRef.current = persistSelections;
  useEffect(() => {
    if (step !== 4 || readOnly || testBusy || saving) return;
    if (testSummary.total === 0 || testSummary.untested > 0) return;
    if (perDeviceModule.length === 0 || perDeviceModule.some((r) => r.blocked)) return;
    const sig = JSON.stringify([
      Object.keys(tests).sort().map((k) => [k, tests[k].status]),
      Array.from(keeps).sort(),
      Array.from(checked).sort(),
    ]);
    if (sig === autoSigRef.current) return;
    autoSigRef.current = sig;
    void persistRef.current();
  }, [step, tests, keeps, checked, testBusy, saving, testSummary, perDeviceModule, readOnly]);

  // 第 6 步门控缺项（：置灰必须给具体缺什么，不再给笼统注记）
  const gateMissing: string[] = [];
  if (step === 4 && !step5GateOk) {
    if (testSummary.untested > 0) gateMissing.push(t('cg.gateMissingUntested', { n: testSummary.untested }));
    const blockedNames = perDeviceModule.filter((r) => r.blocked).map((r) => `${r.d.name}×${r.mkey}`);
    if (blockedNames.length > 0) gateMissing.push(t('cg.gateMissingBlocked', { list: blockedNames.join(lang === 'en' ? ', ' : '、') }));
    const unsaved = perDeviceModule.filter((r) => !r.blocked && r.saved === 0).length;
    if (unsaved > 0 && testSummary.untested === 0) gateMissing.push(t('cg.gateMissingUnsaved', { n: unsaved }));
  }

  // 所选设备的全部勾选集回查：本轮模块之外若存在 pending 行，生成层 6.2.3.2 会整设备拦死——显形并给清理口。
  const refreshStrayPending = useCallback(async () => {
    const out: OIDSelectionOut[] = [];
    try {
      for (const d of selectedDevices) {
        const r = await listOIDSelections(d.id);
        for (const row of r.data) {
          if (row.verify_status === 'pending' && row.enabled === 1 && !moduleKeys.has(row.module)) out.push(row);
        }
      }
    } catch { /* 回查失败不阻断主流程——生成层硬闸兜底 */ }
    setStrayPending(out);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedDevices, moduleKeys]);

  useEffect(() => { if (step === 4) void refreshStrayPending(); }, [step, refreshStrayPending]);

  const clearStrayModule = async (deviceId: number, module: string) => {
    try {
      await saveOIDSelections({ device_id: deviceId, module, selections: [] });
      setNotice(t('cg.strayCleared', { id: deviceId, mod: module }));
      await refreshStrayPending();
    } catch (e) {
      setError(t('cg.clearFailed', { e: e instanceof ApiRequestError ? e.message : String(e) }));
    }
  };

  // ---- 第⑥步承接设备闸：每个要生效的引擎都要有合法承接实例（已部署、口径同上）----
  const carrierGateOk = useMemo(() => {
    if (fused) {
      if (collectorGroups.length === 0) return false;
      for (const g of collectorGroups) {
        if (!g.exporterInstance || g.exporterInstance.status === 'undeployed') return false;
        const assoc = vmagentAssoc[g.collectorId];
        if (!assoc || assoc.loading || assoc.selected == null) return false;
      }
      return true;
    }
    for (const e of activeEngines) {
      const cands = deployedCandidates(instances, ENGINE_COMPONENT[e]);
      if (cands.length === 0 || carrierByEngine[e] == null || !cands.some((c) => c.id === carrierByEngine[e])) return false;
    }
    return true;
  }, [engine, fused, instances, carrierByEngine, collectorGroups, vmagentAssoc]); // eslint-disable-line react-hooks/exhaustive-deps

  // ---- 第⑥步闸（确认关联＋写入指向）：融合看分组关联齐备；非融合看引擎写入
  // 指向已选（未选不许进第⑦步生成——不许静默生成无写入配置的产物）。
  const engineWriteGateOk = useMemo(() => {
    if (fused) return true;
    const instId = carrierByEngine[engine];
    if (instId == null) return false;
    const st = engineWriteDest[instId];
    return !!st && !st.loading && st.selectedKeys.length > 0;
  }, [fused, engine, carrierByEngine, engineWriteDest]);
  const linkGateOk = useMemo(() => {
    if (!fused) return engineWriteGateOk;
    if (collectorGroups.length === 0) return false;
    for (const g of collectorGroups) {
      if (!g.exporterInstance || g.exporterInstance.status === 'undeployed') return false;
      // 采集归属不是 snmp-exporter 的组（如被改归 categraf 的设备）不许混进 snmp
      // 向导：此前直撞后端 6.4.1 校验才暴露（红字「实得 categraf」），现前置拦明。
      if (g.exporterInstance.component_key !== 'snmp-exporter') return false;
      const assoc = vmagentAssoc[g.collectorId];
      if (!assoc || assoc.loading || assoc.selected == null) return false;
    }
    return true;
  }, [fused, engineWriteGateOk, collectorGroups, vmagentAssoc]);

  // 生成时的承接锚点（非融合）：第⑧步改选承接若与此不一致，本次草稿作废须重生成。
  const [generatedAnchor, setGeneratedAnchor] = useState<Partial<Record<GenEngine, number | null>>>({});

  // ---- 第⑦步：生成 ----
  const canGenerate = step5GateOk && linkGateOk && (fused || carrierByEngine[engine] != null) && !readOnly;

  // 生成响应空值归一（2026-12-06 页面实测复发定位）：后端 Go nil 切片序列化为
  // JSON null——diff.changed_modules[].added_oids/removed_oids 在 categraf 响应里
  // 实测为 null，渲染层 .length/.map 即整页白屏（telegraf 同路）。在数据入口
  // 统一归一为 []，渲染层不再逐点设防；notes/checks/auths/devices/urls 同理。
  const sanitizeDiff = (d: GenDiff | null | undefined): GenDiff | null => {
    if (!d) return null;
    return {
      ...d,
      added_modules: d.added_modules ?? [],
      removed_modules: d.removed_modules ?? [],
      changed_modules: (d.changed_modules ?? []).map((c) => ({ ...c, added_oids: c.added_oids ?? [], removed_oids: c.removed_oids ?? [] })),
      expected_sample_delta: d.expected_sample_delta ?? {},
    };
  };
  const sanitizeGenResult = (r: GenResult): GenResult => {
    if (!Array.isArray(r.notes)) r.notes = [];
    if (r.artifact) {
      if (!Array.isArray(r.artifact.checks)) r.artifact.checks = [];
      if (r.artifact.artifact) {
        if (!Array.isArray(r.artifact.artifact.auths)) r.artifact.artifact.auths = [];
        if (!Array.isArray(r.artifact.artifact.devices)) r.artifact.artifact.devices = [];
        if (!Array.isArray(r.artifact.artifact.modules)) r.artifact.artifact.modules = [];
      }
    }
    for (const wd of [r.write_dest, r.writer_dest]) {
      if (wd && !Array.isArray(wd.remote_write_urls)) wd.remote_write_urls = [];
    }
    r.diff = sanitizeDiff(r.diff);
    return r;
  };

  // genOne 单次生成（单引擎×单设备子集×单载体目标）；追加到 out 并同步 setBundles，
  // 与生效版本并排 diff（diff 走既有 module 粒度契约）。groupLabel 非空时打到 bundle 上，
  // 第⑦步摘要按此分组展示（多 agent 口径：不同承接主机各自一组，不许混）。
  const genOne = async (
    out: GenBundle[], e: GenEngine, devIds: number[], targetInstanceId: number | undefined | null,
    groupLabel: string | undefined,
  ) => {
    const req: Parameters<typeof generateConfig>[0] = {
      engine: e, device_ids: devIds, modules: Array.from(moduleKeys).sort(),
      version_id: versionByEngine[e] ?? undefined, // VS-5 选版即生效
    };
    if (e === 'categraf') {
      req.external_target = { file_path: 'conf/input.snmp/snmp.toml', format: 'toml' };
      // categraf 插件配置不挂实例（backend 固定 external_target 载体）；承接设备在第⑥步
      // 只做部署闸校验与留痕展示，不进此处请求——与既有口径一致。
    } else {
      if (targetInstanceId == null) throw new Error(t('cg.noDeployedInstance', { k: ENGINE_COMPONENT[e] }));
      req.target_instance_id = targetInstanceId;
    }
    const res = await generateConfig(req);
    const data = sanitizeGenResult(res.data);
    const bundle: GenBundle = { engine: e, result: data, activeVersion: null, diffInfo: data.diff ?? null, groupLabel };
    if (data.target?.id != null) {
      try {
        const [vers, dif] = await Promise.all([
          listConfigVersions(data.target.id),
          data.version ? configVersionDiff(data.version.id).catch(() => null) : Promise.resolve(null),
        ]);
        bundle.diffInfo = sanitizeDiff(dif?.data ?? data.diff);
        const active = vers.data.versions.find((v) => v.status === 'active');
        if (active) {
          const full = await getConfigVersion(active.id);
          bundle.activeVersion = full.data;
        }
      } catch { /* 对照失败如实降级为仅草稿全文——不冒充 diff */ }
    }
    out.push(bundle);
    setBundles([...out]);
  };

  const runGenerate = async () => {
    setGenBusy(true);
    setError(null);
    setBundles([]);
    try {
      const out: GenBundle[] = [];
      if (fused) {
        // 多 agent 口径（用户 2026-12-04 追加）：每个承接主机分组各自成对生成
        // snmp_yml+vmagent，设备子集不跨组混用；vmagent 目标取该组「确认关联」的选定值。
        for (const group of collectorGroups) {
          const exp = group.exporterInstance;
          if (!exp || exp.status === 'undeployed') {
            throw new Error(t('cg.collectorNotDeployed', { id: exp?.id ?? 0, k: exp?.component_key ?? 'snmp-exporter', h: exp?.host_name ?? '' }));
          }
          if (exp.component_key !== 'snmp-exporter') {
            throw new Error(t('cg.carrier.notSnmpExporter', { k: exp.component_key, id: exp.id }));
          }
          const devIds = group.devices.map((d) => d.id);
          const label = t('cg.carrier.groupTitle', { host: exp.host_name, n: group.devices.length });
          await genOne(out, 'snmp_yml', devIds, exp.id, label);
          const vmagentId = vmagentAssoc[group.collectorId]?.selected ?? null;
          await genOne(out, 'vmagent', devIds, vmagentId, label);
        }
      } else {
        await genOne(out, engine, Array.from(deviceIds), carrierByEngine[engine], undefined);
        setGeneratedAnchor({ [engine]: carrierByEngine[engine] });
      }
      setNotice(t('cg.genDone'));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setGenBusy(false);
    }
  };

  const stepUnlocked = (i: number): boolean => {
    if (i <= step) return true;
    switch (i) {
      case 1:
        // ①→② 闸：组件有锁版时须已选版（VS-4 默认版自动选中；零锁版组件放行）；
        //  融合时 snmp-exporter 与 vmagent 两件都须选版。
        return activeEngines.every((e) => versionsByEngine[e].length === 0 || versionByEngine[e] != null);
      case 2: return deviceIds.size > 0;
      case 3: return deviceIds.size > 0 && moduleKeys.size > 0;
      case 4: return deviceIds.size > 0 && moduleKeys.size > 0 && totalChecked > 0;
      case 5: return deviceIds.size > 0 && moduleKeys.size > 0 && totalChecked > 0 && step5GateOk;
      case 6: return deviceIds.size > 0 && moduleKeys.size > 0 && totalChecked > 0 && step5GateOk && linkGateOk;
      case 7: return deviceIds.size > 0 && moduleKeys.size > 0 && totalChecked > 0 && step5GateOk && linkGateOk && bundles.length > 0 && carrierGateOk;
      default: return false;
    }
  };

  const goStep = (i: number) => { if (i <= step || stepUnlocked(i)) setStep(i); };

  const targetColumns: ColumnDef<ConfigTargetOut, any>[] = [
    { accessorKey: 'id', header: 'ID' },
    { accessorKey: 'carrier', header: t('cg.tcol.carrier') },
    {
      id: 'instance',
      header: t('cg.tcol.instance'),
      cell: ({ row }) =>
        row.original.carrier === 'external_generation_target' ? t('cg.externalCarrier') : (row.original.instance_name || row.original.component_key),
    },
    { accessorKey: 'file_path', header: t('cg.tcol.filePath'), cell: ({ getValue }) => <code className="text-xs">{getValue<string>()}</code> },
    { accessorKey: 'format', header: t('cg.tcol.format') },
    {
      accessorKey: 'drift_status',
      header: t('cg.tcol.drift'),
      cell: ({ getValue }) => {
        const v = getValue<string>();
        return (
          <Badge variant="outline" className={v === 'drifted' ? 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]' : undefined}>
            {v}
          </Badge>
        );
      },
    },
  ];

  const failCells = useMemo(() => {
    const out: Array<{ d: DeviceOut; oid: string; name: string; cls: string }> = [];
    for (const d of selectedDevices) {
      for (const mk of moduleKeys) {
        const m = moduleByKey(mk);
        if (!m) continue;
        for (const o of checkableOIDs(m)) {
          if (!checked.has(o.oid)) continue;
          const c = tests[cellKey(d.id, o.oid)];
          if (c?.status === 'fail') {
            out.push({ d, oid: o.oid, name: o.name, cls: c.out ? (CLASS_KEY[c.out.classification] ? t(CLASS_KEY[c.out.classification]) : c.out.classification) : (c.error ?? t('cg.requestFailed')) });
          }
        }
      }
    }
    return out;
  }, [selectedDevices, moduleKeys, checked, tests]);


  return (
    <div className="ledger-page flex-1 overflow-auto p-1">
      {/* 第三轮 类型B 台账骨架：统计卡（数字取页面已加载列表计数，纯展示） */}
      <StatCardGrid>
        <StatCard icon={Router} label={t('cg.stat.devices')} value={devices.length} sub={t('cg.stat.devicesSub')} />
        <StatCard icon={Target} label={t('cg.stat.targets')} value={targets.length} />
        <StatCard icon={Boxes} label={t('cg.stat.instances')} value={instances.length} />
        <StatCard icon={Workflow} label={t('cg.stat.steps')} value={8} />
      </StatCardGrid>
      {readOnly && (
        <Alert variant="destructive" className="mb-4">
          <AlertDescription>{t('cg.readonly')}</AlertDescription>
        </Alert>
      )}
      {error && (
        <Alert variant="destructive" className="mb-4">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      {notice && (
        <Alert variant="success" className="mb-4">
          <AlertTitle>{t('cg.progress')}</AlertTitle>
          <AlertDescription>{notice}</AlertDescription>
        </Alert>
      )}

      {/* 步骤条 */}
      <div className="mb-4 flex flex-wrap items-center gap-2">
        {STEP_KEYS.map((sk, i) => {
          const current = i === step;
          const unlocked = stepUnlocked(i);
          return (
            <Button
              key={sk}
              variant={current ? 'default' : unlocked ? 'outline' : 'ghost'}
              size="sm"
              className={!unlocked && !current ? 'text-muted-foreground' : undefined}
              onClick={() => goStep(i)}
            >
              {t(sk)}
            </Button>
          );
        })}
      </div>

      {/* ① 选组件 */}
      {step === 0 && (
        <Card className="mb-4 gap-3 py-4">
          <CardHeader><CardTitle className="flex items-center gap-1 text-sm">{t('cg.step.1')}</CardTitle></CardHeader>
          <CardContent className="grid gap-2 md:grid-cols-2">
            {/* ：vmagent 不设独立入口——选 snmp 时它以「必选配套」锁定呈现（见下方 fused 行），
                单列一个可选项只会让人误以为能单走 vmagent（用户 2026-12-03 亲问后定）。 */}
            {(Object.keys(ENGINE_KEY) as GenEngine[]).filter((k) => k !== 'vmagent').map((k) => (
              <label
                key={k}
                className={`flex cursor-pointer items-start gap-3 rounded-xl border p-3 ${engine === k ? 'border-primary bg-primary/5' : ''}`}
              >
                <input
                  type="radio"
                  name="engine"
                  className="mt-1"
                  checked={engine === k}
                  disabled={readOnly}
                  onChange={() => setEngine(k)}
                />
                <span>
                  <span className="block text-sm font-medium">{t(ENGINE_KEY[k])}</span>
                </span>
              </label>
            ))}
          </CardContent>
          {fused && (
            <CardContent className="border-t pt-3">
              <label className="flex cursor-not-allowed items-start gap-3 rounded-xl border border-primary/50 bg-primary/5 p-3">
                <Checkbox checked disabled className="mt-1" />
                <span>
                  <span className="flex items-center gap-2 text-sm font-medium">
                    {t('cg.engine.vmagent')}
                    <Badge variant="outline" className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]">{t('cg.fusedRequired')}</Badge>
                    <InfoTip>{t('cg.fusedNote')}</InfoTip>
                  </span>
                </span>
              </label>
            </CardContent>
          )}
          {activeEngines.map((e) => (
            <CardContent key={e} className="border-t pt-3" data-testid={e === engine ? 'configgen-version-step' : undefined}>
              <p className="mb-2 text-sm font-medium">{t('cg.componentVersion', { k: ENGINE_COMPONENT[e] })}</p>

              <Badge variant="outline" data-testid={e === engine ? 'configgen-version-count' : undefined}>{t('cg.versionCount', { n: versionsByEngine[e].length })}</Badge>
              <VersionPicker
                componentKey={ENGINE_COMPONENT[e]}
                value={versionByEngine[e]}
                onChange={(id, v) => {
                  setVersionByEngine((prev) => ({ ...prev, [e]: id }));
                  setVersionObjByEngine((prev) => {
                    const next = { ...prev };
                    next[e] = v;
                    return next;
                  });
                }}
                onVersionsLoaded={(vs: ComponentVersionOut[]) => setVersionsByEngine((prev) => ({ ...prev, [e]: vs }))}
                disabled={readOnly}
                emptyHint={t('cg.versionEmptyHint')}
              />
            </CardContent>
          ))}
        </Card>
      )}

      {/* ② 选设备 */}
      {step === 1 && (
        <Card className="mb-4 gap-3 py-4">
          <CardHeader>
            <CardTitle className="flex items-center gap-1 text-sm">{t('cg.step.2')}</CardTitle>
          </CardHeader>
          <CardContent>
            <DragScrollDiv className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead>
                  <tr className="text-muted-foreground border-b text-left text-xs">
                    <th className="w-10 py-2">{t('cg.col.pick')}</th>
                    <th className="py-2">{t('cg.col.device')}</th>
                    <th className="py-2">{t('cg.col.mgmtIp')}</th>
                    <th className="py-2">{t('cg.col.typeModel')}</th>
                    <th className="py-2">{t('cg.col.snmp')}</th>
                    <th className="py-2">{t('cg.col.tier')}</th>
                    <th className="py-2">{t('cg.col.onboarding')}</th>
                    <th className="py-2">{t('cg.col.credential')}</th>
                    <th className="py-2">{t('cg.col.collector')}</th>
                    <th className="py-2">{t('cg.col.note')}</th>
                  </tr>
                </thead>
                <tbody>
                  {devices.map((d) => {
                    const blocked = deviceBlockReason(d);
                    const on = deviceIds.has(d.id);
                    return (
                      <tr key={d.id} className={`border-b ${blocked ? 'opacity-50' : ''}`}>
                        <td className="py-2">
                          <Checkbox
                            checked={on}
                            disabled={readOnly || !!blocked}
                            onCheckedChange={(v) => {
                              const next = new Set(deviceIds);
                              if (v) next.add(d.id); else next.delete(d.id);
                              setDeviceIds(next);
                            }}
                          />
                        </td>
                        <td className="py-2 font-medium">{d.name}{d.demo && <Badge variant="outline" className="ml-1.5">{t('cg.demo')}</Badge>}</td>
                        <td className="py-2">{d.mgmt_ip}:{d.port}</td>
                        <td className="py-2">{d.device_type} / {d.model || d.vendor || '—'}</td>
                        <td className="py-2">{d.snmp_version ?? '—'}</td>
                        <td className="py-2">{d.collect_tier || '—'}</td>
                        <td className="py-2">
                          <Badge variant="outline" className={d.onboarding_status === 'complete' ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]' : 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'}>
                            {d.onboarding_status === 'complete' ? t('cg.onboarded') : t('cg.notOnboarded')}
                          </Badge>
                        </td>
                        <td className="py-2">{d.credential_id != null ? `#${d.credential_id}` : <span className="text-destructive">{t('cg.noCredential')}</span>}</td>
                        <td className="py-2">{d.collector_instance_id != null ? `#${d.collector_instance_id}` : <span className="text-destructive">{t('cg.noCollector')}</span>}</td>
                        <td className="text-muted-foreground py-2 text-xs">{blocked ? t('cg.blocked', { r: blocked }) : d.onboarding_missing_steps ? t('cg.missingSteps', { r: d.onboarding_missing_steps.join(lang === 'en' ? ', ' : '、') }) : '—'}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </DragScrollDiv>
            <p className="text-muted-foreground mt-2 text-xs">{t('cg.selectedCount', { n: deviceIds.size })}</p>
          </CardContent>
        </Card>
      )}

      {/* ③ 选 MIB 模块 */}
      {step === 2 && (
        <Card className="mb-4 gap-3 py-4">
          <CardHeader>
            <CardTitle className="flex items-center gap-1 text-sm">{t('cg.step3.card')}<InfoTip>{t('cg.lldpHint')}</InfoTip></CardTitle>
          </CardHeader>
          <CardContent className="space-y-2">
            {selectableModules.map((m) => {
              const on = moduleKeys.has(m.key);
              const perDevice = selectedDevices.filter((d) => (m.upsOnly ? d.device_type === 'ups' : applicableModuleKeys(d.device_type).includes(m.key))).length;
              const oidCount = checkableOIDs(m).length;
              return (
                <label key={m.key} className={`flex items-start gap-3 rounded-xl border p-3 ${on ? 'border-primary bg-primary/5' : ''} ${readOnly ? 'opacity-60' : 'cursor-pointer'}`}>
                  <Checkbox
                    className="mt-1"
                    checked={on}
                    disabled={readOnly}
                    onCheckedChange={(v) => {
                      const next = new Set(moduleKeys);
                      const cnext = new Set(checked);
                      for (const o of checkableOIDs(m)) cnext.delete(o.oid);
                      if (v) { next.add(m.key); } else { next.delete(m.key); }
                      setModuleKeys(next);
                      setChecked(cnext);
                    }}
                  />
                  <span className="min-w-0 flex-1">
                    <span className="flex flex-wrap items-center gap-2">
                      <span className="text-sm font-medium">{moduleLabel(m)}</span>
                      <InfoTip>{t('cg.source', { ref: moduleMibRef(m), note: moduleNote(m) })}</InfoTip>
                      <Badge variant="outline">{tierLabel(m.tier)}</Badge>
                      <Badge variant="outline">{t('cg.oidCount', { n: oidCount })}</Badge>
                      <Badge variant="outline" className={perDevice === selectedDevices.length ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]' : 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'}>
                        {t('cg.applicable', { a: perDevice, b: selectedDevices.length })}
                      </Badge>
                    </span>
                  </span>
                </label>
              );
            })}
            <p className="text-muted-foreground text-xs">{t('cg.selectedModules', { n: moduleKeys.size })}</p>
          </CardContent>
        </Card>
      )}

      {/* ④ 选 OID */}
      {step === 3 && (
        <Card className="mb-4 gap-3 py-4">
          <CardHeader>
            <CardTitle className="flex items-center gap-1 text-sm">{t('cg.step.4')}</CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            {/* OID 分类智能推荐（2026-12-10）：分类键与 mibsem 语义族同口径，
                点分类整族勾选/取消，与下方逐项勾选共用 checked 集双向同步 */}
            <div>
              <p className="text-muted-foreground mb-1.5 text-xs">{t('cg.catHint')}</p>
              <div className="flex flex-wrap gap-1.5">
                {OID_CATEGORIES.map((cat) => {
                  const oids: string[] = [];
                  for (const mk of moduleKeys) {
                    const m = moduleByKey(mk);
                    if (!m) continue;
                    for (const o of checkableOIDs(m)) {
                      if (!o.lookup && oidCategoryOf(o.oid) === cat.key) oids.push(o.oid);
                    }
                  }
                  if (oids.length === 0) return null;
                  const onCount = oids.filter((o) => checked.has(o)).length;
                  const allOn = onCount === oids.length;
                  const partial = onCount > 0 && !allOn;
                  return (
                    <button
                      key={cat.key}
                      type="button"
                      disabled={readOnly}
                      aria-pressed={allOn}
                      onClick={() => {
                        const next = new Set(checked);
                        for (const o of oids) { if (allOn) next.delete(o); else next.add(o); }
                        setChecked(next);
                      }}
                      className={
                        'rounded-full border px-3 py-1 text-xs font-medium transition-colors ' +
                        (allOn
                          ? 'border-primary bg-primary/15 text-[var(--accent-text)] ring-1 ring-primary/50'
                          : partial
                            ? 'border-primary/50 bg-primary/5 text-foreground'
                            : 'border-[var(--border)] bg-[var(--surface-input)] text-muted-foreground hover:border-primary/50')
                      }
                    >
                      {oidCategoryLabel(cat.key)} {onCount}/{oids.length}
                    </button>
                  );
                })}
              </div>
            </div>
            {Array.from(moduleKeys).sort().map((mk) => {
              const m = moduleByKey(mk);
              if (!m) return null;
              const items = checkableOIDs(m);
              const allOn = items.every((o) => checked.has(o.oid));
              return (
                <div key={mk} className="rounded-xl border p-3">
                  <div className="mb-2 flex items-center gap-3">
                    <Checkbox
                      checked={allOn}
                      disabled={readOnly}
                      onCheckedChange={(v) => {
                        const next = new Set(checked);
                        for (const o of items) { if (v) next.add(o.oid); else next.delete(o.oid); }
                        setChecked(next);
                      }}
                    />
                    <span className="text-sm font-medium">{moduleLabel(m)}</span>
                    <span className="text-muted-foreground text-xs">{moduleMibRef(m)}｜{t('cg.selectAllHint')}</span>
                  </div>
                  {m.scalars.length > 0 && (
                    <div className="mb-2">
                      <p className="text-muted-foreground mb-1 text-xs">{t('cg.scalars')}</p>
                      <div className="grid gap-1.5 md:grid-cols-2 xl:grid-cols-3">
                        {m.scalars.map((s) => (
                          <label key={s.oid} className="flex items-start gap-2 text-sm">
                            <Checkbox
                              className="mt-0.5"
                              checked={checked.has(s.oid)}
                              disabled={readOnly}
                              onCheckedChange={(v) => {
                                const next = new Set(checked);
                                if (v) next.add(s.oid); else next.delete(s.oid);
                                setChecked(next);
                              }}
                            />
                            <span className="min-w-0">
                              <span className="block font-medium">{s.name}{s.unit ? t('cg.unitWrap', { u: s.unit }) : ''}</span>
                              <code className="text-muted-foreground block break-all text-xs">{s.oid}</code>
                              {oidHelp(s) && <span className="text-muted-foreground block text-xs">{oidHelp(s)}</span>}
                            </span>
                          </label>
                        ))}
                      </div>
                    </div>
                  )}
                  {m.tables.map((tb) => (
                    <div key={tb.oid} className="mb-2">
                      <div className="mb-1 flex items-center gap-2">
                        <Checkbox
                          checked={tb.columns.every((c) => checked.has(c.oid))}
                          disabled={readOnly}
                          onCheckedChange={(v) => {
                            const next = new Set(checked);
                            for (const c of tb.columns) { if (v) next.add(c.oid); else next.delete(c.oid); }
                            setChecked(next);
                          }}
                        />
                        <span className="text-sm font-medium">{tb.name}</span>
                        <code className="text-muted-foreground text-xs">{tb.oid}</code>
                        <span className="text-muted-foreground text-xs">{t('cg.walkHint')}</span>
                      </div>
                      <div className="grid gap-1.5 pl-6 md:grid-cols-2 xl:grid-cols-3">
                        {tb.columns.map((c) => (
                          <label key={c.oid} className="flex items-start gap-2 text-sm">
                            <Checkbox
                              className="mt-0.5"
                              checked={checked.has(c.oid)}
                              disabled={readOnly || !!c.lookup}
                              onCheckedChange={(v) => {
                                const next = new Set(checked);
                                if (v) next.add(c.oid); else next.delete(c.oid);
                                setChecked(next);
                              }}
                            />
                            <span className="min-w-0">
                              <span className="block font-medium">
                                {c.name}{c.unit ? t('cg.unitWrap', { u: c.unit }) : ''}{c.lookup && <Badge variant="outline" className="ml-1.5">{t('cg.lookup')}</Badge>}
                              </span>
                              <code className="text-muted-foreground block break-all text-xs">{c.oid}</code>
                              {oidHelp(c) && <span className="text-muted-foreground block text-xs">{oidHelp(c)}</span>}
                            </span>
                          </label>
                        ))}
                      </div>
                    </div>
                  ))}
                </div>
              );
            })}
            <p className="text-muted-foreground text-xs">{t('cg.checkedTotal', { n: totalChecked, m: moduleKeys.size })}</p>
          </CardContent>
        </Card>
      )}

      {/* ⑤ 测试数据（硬闸） */}
      {step === 4 && (
        <Card className="mb-4 gap-3 py-4">
          <CardHeader>
            <CardTitle className="flex items-center gap-1 text-sm">{t('cg.step.5')}<InfoTip>{t('cg.untestedRule')}</InfoTip></CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="flex flex-wrap items-center gap-3">
              <Button onClick={runTests} disabled={testBusy || readOnly || totalChecked === 0}>
                <FlaskConical /> {testBusy ? t('cg.testing') : tests && Object.keys(tests).length > 0 && testSummary.untested === 0 ? t('cg.retestAll') : t('cg.testAll')}
              </Button>
              <span className="text-muted-foreground text-xs">
                {t('cg.testSummaryHead', { n: testSummary.total })}<b className="text-[var(--state-ok-text)]">{testSummary.pass}</b>{t('cg.testSummarySep1')}<b className="text-[var(--state-warn-text)]">{testSummary.fail}</b>{t('cg.testSummarySep2')}<b>{testSummary.untested}</b>{t('cg.testSummaryTail')}
              </span>
              <Button variant="outline" onClick={persistSelections} disabled={saving || testBusy || readOnly || testSummary.total === 0 || testSummary.untested > 0}>
                {saving ? t('cg.saving') : t('cg.saveSelection')}
              </Button>
            </div>

            {/* 实测矩阵 */}
            <DragScrollDiv className="overflow-x-auto rounded-xl border">
              <table className="w-full text-sm">
                <thead>
                  <tr className="text-muted-foreground border-b text-left text-xs">
                    <th className="px-3 py-2">{t('cg.col.oidName')}</th>
                    {selectedDevices.map((d) => <th key={d.id} className="px-3 py-2">{d.name}（{d.mgmt_ip}）</th>)}
                  </tr>
                </thead>
                <tbody>
                  {Array.from(moduleKeys).sort().flatMap((mk) => {
                    const m = moduleByKey(mk);
                    if (!m) return [];
                    return checkableOIDs(m).filter((o) => checked.has(o.oid)).map((o) => (
                      <tr key={`${mk}-${o.oid}`} className="border-b">
                        <td className="px-3 py-2">
                          <span className="block font-medium">{o.name}{o.unit ? t('cg.unitWrap', { u: o.unit }) : ''}</span>
                          <code className="text-muted-foreground block break-all text-xs">{o.oid}{o.kind === 'scalar' ? t('cg.getSuffix') : t('cg.walkSuffix')}</code>
                        </td>
                        {selectedDevices.map((d) => {
                          if (m.upsOnly && d.device_type !== 'ups') return <td key={d.id} className="text-muted-foreground px-3 py-2 text-xs">{t('cg.naUps')}</td>;
                          if (!m.optIn && !applicableModuleKeys(d.device_type).includes(mk)) return <td key={d.id} className="text-muted-foreground px-3 py-2 text-xs">{t('cg.naType')}</td>;
                          const c = tests[cellKey(d.id, o.oid)];
                          return (
                            <td key={d.id} className="px-3 py-2 align-top">
                              {!c || c.status === 'running' ? (
                                <span className="text-muted-foreground text-xs">{c?.status === 'running' ? t('cg.testing') : t('cg.untestedCell')}</span>
                              ) : c.status === 'pass' && c.out ? (
                                <div className="text-xs">
                                  <Badge variant="outline" className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]">{t('cg.hasValue', { ms: c.out.duration_ms })}</Badge>
                                  {c.out.values.slice(0, 2).map((v) => (
                                    <div key={v.oid} className="text-muted-foreground mt-0.5 break-all"><code>{v.oid}</code>={v.type}:{v.value || '—'}</div>
                                  ))}
                                  {c.out.values.length > 2 && <div className="text-muted-foreground">{t('cg.rowsMore', { n: c.out.values.length })}{c.out.truncated ? t('cg.rowsTruncated') : ''}</div>}
                                </div>
                              ) : (
                                <div className="text-xs">
                                  <Badge variant="outline" className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]">
                                    {c.out ? (CLASS_KEY[c.out.classification] ? t(CLASS_KEY[c.out.classification]) : c.out.classification) : t('cg.requestFailed')}
                                  </Badge>
                                  {c.out?.note && <div className="text-muted-foreground mt-0.5">{c.out.note}</div>}
                                  {c.error && <div className="text-destructive mt-0.5 break-all">{c.error}</div>}
                                  <label className="mt-1 flex items-center gap-1.5">
                                    <Checkbox
                                      className="size-3"
                                      checked={keeps.has(cellKey(d.id, o.oid))}
                                      disabled={!keepAllowed}
                                      onCheckedChange={(v) => {
                                        const next = new Set(keeps);
                                        if (v) next.add(cellKey(d.id, o.oid)); else next.delete(cellKey(d.id, o.oid));
                                        setKeeps(next);
                                      }}
                                    />
                                    <span className="text-muted-foreground">{t('cg.keep')}</span>
                                  </label>
                                </div>
                              )}
                            </td>
                          );
                        })}
                      </tr>
                    ));
                  })}
                </tbody>
              </table>
            </DragScrollDiv>

            {failCells.length > 0 && (
              <div className="rounded-xl border border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] p-3">
                <p className="flex items-center gap-1 text-sm font-medium text-[var(--state-warn-text)]">{t('cg.sickTitle')}<InfoTip>{t('cg.sickBody')}</InfoTip></p>
                <label className="mt-2 flex items-center gap-2 text-sm">
                  <Checkbox checked={keepAllowed} onCheckedChange={(v) => { setKeepAllowed(!!v); if (!v) setKeeps(new Set()); }} disabled={readOnly} />
                  {t('cg.keepConfirm')}
                  <InfoTip>{t('cg.keepConfirmTip')}</InfoTip>
                </label>
                <ul className="text-muted-foreground mt-1 list-disc pl-5 text-xs">
                  {failCells.map((f, i) => <li key={i}>{f.d.name} × {f.name}（{f.oid}）：{f.cls}</li>)}
                </ul>
              </div>
            )}

            {/* 逐设备×模块落集闸 */}
            <div className="rounded-xl border p-3">
              <p className="flex items-center gap-1 text-sm font-medium">{t('cg.gateTitle')}<InfoTip>{t('cg.gateTip')}</InfoTip></p>
              <div className="mt-2 grid gap-1.5 md:grid-cols-2 xl:grid-cols-3">
                {perDeviceModule.map((r) => (
                  <div key={cellModuleKey(r.d.id, r.mkey)} className="flex items-center justify-between gap-2 rounded border px-2.5 py-1.5 text-xs">
                    <span>{r.d.name} × {r.mkey}</span>
                    <span className="flex items-center gap-1.5">
                      <Badge variant="outline" className={r.blocked ? 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]' : 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]'}>
                        {r.blocked ? t('cg.blockedBadge') : `${t('cg.passBadge', { p: r.pass })}${r.kept ? t('cg.keptBadge', { k: r.kept }) : ''}`}
                      </Badge>
                      <Badge variant="outline">{r.saved > 0 ? t('cg.savedN', { n: r.saved }) : t('cg.notSaved')}</Badge>
                    </span>
                  </div>
                ))}
              </div>
            </div>

            {strayPending.length > 0 && (
              <div className="rounded-xl border border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] p-3">
                <p className="text-sm font-medium text-[var(--state-warn-text)]">{t('cg.strayTitle')}</p>
                <ul className="mt-1 space-y-1 text-xs">
                  {strayPending.map((p) => (
                    <li key={`${p.device_id}-${p.module}-${p.oid}`} className="flex items-center gap-2">
                      <span className="text-muted-foreground">{t('cg.strayItem', { id: p.device_id, mod: p.module, oid: p.oid })}</span>
                      <Button variant="outline" size="sm" onClick={() => clearStrayModule(p.device_id, p.module)}>{t('cg.clearStray')}</Button>
                    </li>
                  ))}
                </ul>
              </div>
            )}
            {/*  入库验证：实测最后一环——回查 VM 确认数据真入库（证据面，不进落集闸） */}
            <div className="rounded-xl border p-3">
              <div className="flex flex-wrap items-center gap-3">
                <p className="text-sm font-medium">{t('cg.ingest.title')}</p>
                <Button variant="outline" size="sm" onClick={runIngestCheck} disabled={ingestBusy || readOnly || deviceIds.size === 0}>
                  {ingestBusy ? t('cg.ingest.running') : t('cg.ingest.run')}
                </Button>
                {ingestRes && !ingestRes.vm_reachable && (
                  <span className="text-xs text-[var(--state-warn-text)]">{t('cg.ingest.vmDown', { url: ingestRes.vm_endpoint })}</span>
                )}
                {ingestRes && ingestRes.vm_reachable && (
                  <span className="text-muted-foreground text-xs">{t('cg.ingest.windowNote', { w: Math.round(ingestRes.window_sec / 60), f: Math.round(ingestRes.fresh_sec / 60) })}</span>
                )}
              </div>
              {ingestRes && (
                <div className="mt-2 grid gap-1.5 md:grid-cols-2 xl:grid-cols-3">
                  {ingestRes.devices.map((d) => (
                    <div key={d.device_id} className="rounded border px-2.5 py-1.5 text-xs">
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-medium">{d.device_name}</span>
                        <Badge variant="outline" className={d.verdict === 'fresh' ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]' : d.verdict === 'unknown' ? '' : 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'}>
                          {t(INGEST_VERDICT_KEY[d.verdict])}
                        </Badge>
                      </div>
                      <div className="text-muted-foreground mt-1">
                        {t('cg.ingest.samples', { w: d.window_samples, f: d.fresh_samples })}
                        {d.modules.length > 0 && <> · {d.modules.map((m) => `${m.module}:${m.samples}`).join(' ')}</>}
                      </div>
                      {d.verdict === 'absent' && d.collector_deployed === false && (
                        <div className="mt-0.5 text-[var(--state-warn-text)]">{t('cg.ingest.collectorNotDeployed')}</div>
                      )}
                      {d.verdict === 'absent' && d.collector_deployed === null && (
                        <div className="mt-0.5 text-[var(--state-warn-text)]">{t('cg.ingest.noCollector')}</div>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </div>
          </CardContent>
        </Card>
      )}

      {/* ⑥ 确认关联＋写入指向（向导改造包 8 步定版）：三引擎同呈——snmp 融合走分组
          「确认关联（选哪台 vmagent 承接）＋该 vmagent 的写入指向」；telegraf/categraf
          走引擎实例自身的写入指向（output_url/writer_url 关联，生成时渲染进产物）。
          承接设备的最终选定在第⑧步（与第②步被抓取设备是两种设备，不许混）。 */}
      {step === 5 && (
        <Card className="mb-4 gap-3 py-4">
          <CardHeader>
            <CardTitle className="flex items-center gap-1 text-sm">{t('cg.step.6')}</CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            {fused && collectorGroups.length === 0 && (
              <p className="text-destructive text-sm">{t('cg.carrier.selectedNone')}</p>
            )}
            {fused && collectorGroups.map((group) => {
              const exp = group.exporterInstance;
              const assoc = vmagentAssoc[group.collectorId];
              const vmagentCands = assoc?.options ?? [];
              const selectableCands = vmagentCands.filter((o) => o.selectable);
              if (exp && exp.component_key !== 'snmp-exporter') {
                return (
                  <div key={group.collectorId} className="rounded-xl border p-3">
                    <p className="text-sm font-semibold">{t('cg.carrier.groupTitle', { host: exp.host_name ?? '?', n: group.devices.length })}</p>
                    <p className="text-muted-foreground mt-0.5 text-xs">{group.devices.map((d) => d.name).join(lang === 'en' ? ', ' : '、')}</p>
                    <p className="text-destructive mt-2 text-sm">{t('cg.carrier.notSnmpExporter', { k: exp.component_key, id: exp.id })}</p>
                  </div>
                );
              }
              return (
                <div key={group.collectorId} className="rounded-xl border p-3">
                  <p className="text-sm font-semibold">{t('cg.carrier.groupTitle', { host: exp?.host_name ?? '?', n: group.devices.length })}</p>
                  <p className="text-muted-foreground mt-0.5 text-xs">{group.devices.map((d) => d.name).join(lang === 'en' ? ', ' : '、')}</p>

                  <div className="mt-3">
                    <p className="flex items-center gap-1 text-sm font-medium">{t('cg.carrier.snmpTitle')}<InfoTip>{t('cg.carrier.snmpFromCollector')}</InfoTip></p>
                    {exp ? (
                      <div className="mt-2 flex items-center gap-2 text-sm">
                        <span>{t('cg.carrier.snmpInstance', { name: exp.name || exp.component_key, host: exp.host_name })}</span>
                        <Badge variant="outline" className={exp.status === 'undeployed' ? 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]' : 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]'}>
                          {exp.status}
                        </Badge>
                      </div>
                    ) : (
                      <p className="text-destructive mt-2 text-sm">{t('cg.carrier.selectedNone')}</p>
                    )}
                    {exp?.status === 'undeployed' && (
                      <p className="mt-1 text-xs text-[var(--state-warn-text)]">{t('cg.collectorNotDeployed', { id: exp.id, k: exp.component_key, h: exp.host_name })}</p>
                    )}
                  </div>

                  <div className="mt-3 border-t pt-3">
                    <p className="flex items-center gap-1 text-sm font-medium">{t('cg.link.title')}<InfoTip>{t('cg.link.hint')}</InfoTip></p>
                    {assoc?.loading && <p className="text-muted-foreground mt-2 text-xs">{t('cg.link.loading')}</p>}
                    {assoc?.err && <p className="text-destructive mt-2 text-xs">{assoc.err}</p>}
                    {assoc && !assoc.loading && (
                      <>
                        {assoc.link && (
                          <div className="mt-2 flex items-start gap-2 rounded-lg bg-[var(--state-ok-bg)] px-2 py-1.5 text-xs">
                            <div className="min-w-0 flex-1">
                              <p className="font-medium text-foreground">{t('cg.link.saved', { name: assoc.link.target_component_key, host: assoc.link.target_host_name || String(assoc.link.target_host_id) })}</p>
                              {assoc.link.status !== 'active' && (
                                <p className="mt-0.5 font-medium text-[var(--state-warn-text)]">⚠ {assoc.link.stale_reason}</p>
                              )}
                            </div>
                            <Badge variant="outline" className={assoc.link.status === 'active' ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]' : 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'}>
                              {assoc.link.status}
                            </Badge>
                            <button type="button" disabled={readOnly || assoc.busy} onClick={() => void unbindVmagentAssoc(group)} className="text-muted-foreground hover:text-foreground disabled:opacity-50">
                              {t('cg.link.unbind')}
                            </button>
                          </div>
                        )}
                        {!assoc.link && (
                          <p className="text-muted-foreground mt-2 text-xs">{t('cg.link.autoNote')}</p>
                        )}
                        {vmagentCands.length === 0 ? (
                          <p className="text-destructive mt-2 text-sm">{t('cg.noDeployedInstance', { k: 'vmagent' })}</p>
                        ) : (
                          <div className="mt-2 space-y-1">
                            {vmagentCands.map((c) => (
                              <label key={c.instance_id} className={`flex items-center gap-2 text-sm ${c.selectable ? 'cursor-pointer' : 'cursor-not-allowed opacity-60'}`}>
                                <input
                                  type="radio"
                                  name={`vmagent-link-${group.collectorId}`}
                                  checked={assoc.selected === c.instance_id}
                                  disabled={readOnly || !c.selectable || assoc.busy}
                                  onChange={() => void saveVmagentAssoc(group, c.instance_id)}
                                />
                                <span>{t('cg.carrier.hostLine', { name: c.component_key, host: c.host_name })}</span>
                                <Badge variant="outline" className={c.selectable ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]' : 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'}>{c.status}</Badge>
                                {c.reason && <span className="text-[11px] text-[var(--state-warn-text)]">{c.reason}</span>}
                              </label>
                            ))}
                          </div>
                        )}
                        {selectableCands.length === 0 && vmagentCands.length > 0 && (
                          <p className="mt-1 text-xs text-[var(--state-warn-text)]">{t('cg.link.noneRunning')}</p>
                        )}
                      </>
                    )}
                  </div>

                  {(() => {
                    const vmagentId = assoc?.selected;
                    const vmagentInst = vmagentId != null ? instances.find((i) => i.id === vmagentId) : null;
                    const wd = vmagentInst ? writeDest[vmagentInst.id] : undefined;
                    return (
                      <div className="mt-3 border-t pt-3">
                        <p className="flex items-center gap-1 text-sm font-medium">{t('cg.write.title')}<InfoTip>{t('cg.write.hint')}</InfoTip></p>
                        {!vmagentInst && <p className="text-muted-foreground mt-2 text-xs">{t('cg.write.needLink')}</p>}
                        {vmagentInst && wd?.loading && <p className="text-muted-foreground mt-2 text-xs">{t('cg.link.loading')}</p>}
                        {vmagentInst && wd?.err && <p className="text-destructive mt-2 text-xs">{wd.err}</p>}
                        {vmagentInst && wd && !wd.loading && (
                          <>
                            {wd.options.length === 0 ? (
                              <p className="text-destructive mt-2 text-sm">{t('cg.write.noneDeployed')}</p>
                            ) : (
                              <div className="mt-2 space-y-1">
                                {wd.options.map((o) => {
                                  const k = vmagentOptKey(o);
                                  const checked = wd.selectedKeys.includes(k);
                                  return (
                                    <label key={k} className={`flex items-center gap-2 text-sm ${o.selectable ? 'cursor-pointer' : 'cursor-not-allowed opacity-60'}`}>
                                      <input
                                        type="checkbox"
                                        checked={checked}
                                        disabled={readOnly || !o.selectable || wd.busy}
                                        onChange={() => toggleWriteDest(vmagentInst, o)}
                                      />
                                      <span>{o.datasource_id != null ? (o.name ?? o.component_key) : t('cg.carrier.hostLine', { name: o.component_key, host: o.host_name })}</span>
                                      {o.recommended && <Badge className="bg-primary text-primary-foreground">{t('lp.recommended')}</Badge>}
                                      <Badge variant="outline" className={o.selectable ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]' : 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'}>{o.status}</Badge>
                                      {o.reason && <span className="text-[11px] text-[var(--state-warn-text)]">{o.reason}</span>}
                                      {checked && <span className="font-mono text-[11px] text-muted-foreground">{o.rendered_url}</span>}
                                    </label>
                                  );
                                })}
                              </div>
                            )}
                            {wd.selectedKeys.length === 0 && wd.options.length > 0 && (
                              <p className="mt-1 text-xs text-[var(--state-warn-text)]">{t('cg.write.noneSelected')}</p>
                            )}
                          </>
                        )}
                      </div>
                    );
                  })()}
                </div>
              );
            })}
            {!fused && activeEngines.map((e) => {
              const instId = carrierByEngine[e];
              const inst = instId != null ? instances.find((i) => i.id === instId) : null;
              const wd = inst ? engineWriteDest[inst.id] : undefined;
              return (
                <div key={e} className="rounded-xl border p-3">
                  <p className="flex items-center gap-1 text-sm font-medium">{t('cg.write.engineTitle', { k: ENGINE_COMPONENT[e] })}<InfoTip>{t('cg.write.engineHint')}</InfoTip></p>
                  {!inst && <p className="text-destructive mt-2 text-sm">{t('cg.noDeployedInstance', { k: ENGINE_COMPONENT[e] })}</p>}
                  {inst && (
                    <p className="text-muted-foreground mt-2 text-xs">{t('cg.carrier.hostLine', { name: inst.name || inst.component_key, host: inst.host_name })}</p>
                  )}
                  {inst && wd?.loading && <p className="text-muted-foreground mt-2 text-xs">{t('cg.link.loading')}</p>}
                  {inst && wd?.err && <p className="text-destructive mt-2 text-xs">{wd.err}</p>}
                  {inst && wd && !wd.loading && (
                    <>
                      {wd.options.length === 0 ? (
                        <p className="text-destructive mt-2 text-sm">{t('cg.write.noneDeployed')}</p>
                      ) : (
                        <div className="mt-2 space-y-1">
                          {wd.options.map((o) => {
                            const k = vmagentOptKey(o);
                            const checked = wd.selectedKeys.includes(k);
                            return (
                              <label key={k} className={`flex items-center gap-2 text-sm ${o.selectable ? 'cursor-pointer' : 'cursor-not-allowed opacity-60'}`}>
                                <input
                                  type="radio"
                                  name={`engine-write-${e}`}
                                  checked={checked}
                                  disabled={readOnly || !o.selectable || wd.busy}
                                  onChange={() => void saveEngineWriteDest(inst, e, o)}
                                />
                                <span>{o.datasource_id != null ? (o.name ?? o.component_key) : t('cg.carrier.hostLine', { name: o.component_key, host: o.host_name })}</span>
                                {o.recommended && <Badge className="bg-primary text-primary-foreground">{t('lp.recommended')}</Badge>}
                                <Badge variant="outline" className={o.selectable ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]' : 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'}>{o.status}</Badge>
                                {o.reason && <span className="text-[11px] text-[var(--state-warn-text)]">{o.reason}</span>}
                                {checked && <span className="font-mono text-[11px] text-muted-foreground">{o.rendered_url}</span>}
                              </label>
                            );
                          })}
                        </div>
                      )}
                      {wd.selectedKeys.length === 0 && wd.options.length > 0 && (
                        <p className="mt-1 text-xs font-medium text-[var(--state-warn-text)]">{t('cg.write.requiredNote')}</p>
                      )}
                    </>
                  )}
                </div>
              );
            })}
          </CardContent>
        </Card>
      )}

      {/* ⑦ 生成并预览：生成草稿后在本步内展示全文＋与生效版并排 diff（多产物逐份：
          snmp 的 snmp.yml＋vmagent 抓取＋旗标产物、categraf 的插件配置＋writer_dest
          本体产物）。下发动作不在本步——选承接设备在第⑧步、选完直接下发。 */}
      {step === 6 && (
        <Card className="mb-4 gap-3 py-4">
          <CardHeader>
            <CardTitle className="flex items-center gap-1 text-sm">{t('cg.step.7')}</CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="grid gap-x-8 gap-y-1 text-sm md:grid-cols-2">
              <InfoRow k={t('cg.k.engine')} v={activeEngines.map((e) => t(ENGINE_KEY[e])).join(' + ')} />
              {activeEngines.map((e) => (
                <InfoRow key={e} k={t('cg.k.componentVersion')} v={versionObjByEngine[e] ? t('cg.versionValue', { v: versionObjByEngine[e]!.version, id: versionObjByEngine[e]!.id, d: versionObjByEngine[e]!.is_default === 1 ? t('cg.defaultVersionSuffix') : '' }) : t('cg.zeroLock')} />
              ))}
              <InfoRow k={t('cg.k.devices')} v={selectedDevices.map((d) => d.name).join(lang === 'en' ? ', ' : '、') || '—'} />
              <InfoRow k={t('cg.k.modules')} v={Array.from(moduleKeys).sort().join(lang === 'en' ? ', ' : '、') || '—'} />
              <InfoRow k={t('cg.k.selection')} v={perDeviceModule.map((r) => `${r.d.name}×${r.mkey}=${r.pass + r.kept}`).join(lang === 'en' ? ', ' : '，') || '—'} />
              <InfoRow k={t('cg.k.kept')} v={keeps.size > 0 ? t('cg.keptValue', { n: keeps.size }) : t('cg.keptNone')} />
              {fused && collectorGroups.length > 1 && <InfoRow k={t('cg.k.collectorWarn')} v={<span className="text-[var(--state-warn-text)]">{t('cg.carrier.multiGroupNote', { n: collectorGroups.length })}</span>} />}
              {/* 承接设备：来自第⑥步的选定值（不是第②步被抓取的设备），generate 请求据此下发 */}
              <InfoRow k={t('cg.k.carrier')} v={fused
                ? collectorGroups.map((group) => {
                    const exp = group.exporterInstance;
                    const vmagentInst = vmagentAssoc[group.collectorId]?.selected != null
                      ? instances.find((i) => i.id === vmagentAssoc[group.collectorId]!.selected) : null;
                    const expLabel = exp ? t('cg.carrier.hostLine', { name: exp.name || exp.component_key, host: exp.host_name }) : t('cg.carrier.selectedNone');
                    const vmLabel = vmagentInst ? t('cg.carrier.hostLine', { name: vmagentInst.name || vmagentInst.component_key, host: vmagentInst.host_name }) : t('cg.carrier.selectedNone');
                    return `${t('cg.carrier.groupTitle', { host: exp?.host_name ?? '?', n: group.devices.length })}: ${expLabel} + ${vmLabel}`;
                  }).join(lang === 'en' ? '; ' : '；') || '—'
                : activeEngines.map((e) => {
                    const inst = carrierByEngine[e] != null ? instances.find((i) => i.id === carrierByEngine[e]) : null;
                    return t('cg.carrierSummaryItem', { engine: t(ENGINE_KEY[e]), v: inst ? t('cg.carrier.hostLine', { name: inst.name || inst.component_key, host: inst.host_name }) : t('cg.carrier.selectedNone') });
                  }).join(lang === 'en' ? '; ' : '；') || '—'} />
            </div>
            <Button onClick={runGenerate} disabled={genBusy || !canGenerate}>
              <Wand2 /> {genBusy ? t('cg.generating') : t('cg.generate')}
            </Button>
            {!canGenerate && !readOnly && (
              <p className="text-muted-foreground text-xs">
                {t('cg.cannotPrefix')}{testSummary.untested > 0 ? t('cg.untestedRemain', { n: testSummary.untested }) : ''}
                {perDeviceModule.some((r) => r.blocked || r.saved === 0) ? t('cg.blockedRemain') : ''}
                {!fused && !engineWriteGateOk ? t('cg.write.requiredNote') : ''}
              </p>
            )}

            {bundles.map((bundle) => {
              const result = bundle.result;
              const activeVersion = bundle.activeVersion;
              const diffInfo = bundle.diffInfo;
              // 输出目标核对（用户 2026-12-04 追加「写进哪套 VM 不许藏」）：telegraf 的
              // output_url 是直接写进生成内容的真实字段（Compose=single，非旗标），从产物
              // 全文原样抠出展示，供用户核对——不是另算一遍，缺席即不出（不编造）。
              const telegrafOutputMatch = bundle.engine === 'telegraf' ? bundle.result.content?.match(/^\s*url\s*=\s*"(https?:\/\/[^"]+)"/m) : null;
              return (
              <RenderGuard key={bundle.engine} label={t('cg.renderError')}>
              <div className="space-y-3 rounded-xl border p-3">
                {bundle.groupLabel && (
                  <p className="flex items-center gap-1 text-sm font-semibold">
                    {bundle.groupLabel}
                    {(result.notes ?? []).length > 0 && (
                      <InfoTip>
                        <ul className="list-disc space-y-0.5 pl-4">
                          {(result.notes ?? []).map((n, i) => <li key={i}>{n}</li>)}
                        </ul>
                      </InfoTip>
                    )}
                  </p>
                )}
                {telegrafOutputMatch && (
                  <p className="text-muted-foreground text-xs">{t('cg.write.telegrafCheck', { url: telegrafOutputMatch[1] })}</p>
                )}
                {bundle.engine === 'categraf' && bundle.result.writer_dest && (
                  <div className={`rounded-xl border p-3 ${bundle.result.writer_dest.missing ? 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)]' : 'bg-muted/20'}`}>
                    <p className="text-sm font-medium">{t('cg.write.writerDestTitle')}</p>
                    {bundle.result.writer_dest.missing ? (
                      <p className="mt-1 text-xs font-medium text-[var(--state-warn-text)]">{t('cg.write.destMissingWarn')}</p>
                    ) : (
                      <p className="text-muted-foreground mt-1 text-xs">{t('cg.write.destUrls', { urls: bundle.result.writer_dest.remote_write_urls.join(', ') })}</p>
                    )}
                    {bundle.result.writer_dest.version && (
                      <p className="text-muted-foreground mt-1 text-xs">{t('cg.versionBadge', { no: bundle.result.writer_dest.version.version_no, id: bundle.result.writer_dest.version.id, s: bundle.result.writer_dest.version.status })}</p>
                    )}
                    <pre className="bg-background mt-2 max-h-[160px] overflow-auto rounded-lg border p-2 text-xs leading-relaxed">{bundle.result.writer_dest.content}</pre>
                  </div>
                )}
                {bundle.engine === 'vmagent' && bundle.result.write_dest && (
                  <div className={`rounded-xl border p-3 ${bundle.result.write_dest.missing ? 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)]' : 'bg-muted/20'}`}>
                    <p className="text-sm font-medium">{t('cg.write.destArtifactTitle')}</p>
                    {bundle.result.write_dest.missing ? (
                      <p className="mt-1 text-xs font-medium text-[var(--state-warn-text)]">{t('cg.write.destMissingWarn')}</p>
                    ) : (
                      <p className="text-muted-foreground mt-1 text-xs">{t('cg.write.destUrls', { urls: bundle.result.write_dest.remote_write_urls.join(', ') })}</p>
                    )}
                    {bundle.result.write_dest.version && (
                      <p className="text-muted-foreground mt-1 text-xs">{t('cg.versionBadge', { no: bundle.result.write_dest.version.version_no, id: bundle.result.write_dest.version.id, s: bundle.result.write_dest.version.status })}</p>
                    )}
                    <pre className="bg-background mt-2 max-h-[160px] overflow-auto rounded-lg border p-2 text-xs leading-relaxed">{bundle.result.write_dest.content}</pre>
                  </div>
                )}
                {/* VS-5 页头：所用组件版本全表（后端落账真值，非前端拼装） */}
                {result.component_version && (
                  <div className="rounded-xl border bg-muted/20 p-3" data-testid="gen-result-version-table">
                    <p className="flex items-center gap-1 text-sm font-medium">
                      {t('cg.genResultTitle', { k: result.component_version.component_key })}
                      {!bundle.groupLabel && (result.notes ?? []).length > 0 && (
                        <InfoTip>
                          <ul className="list-disc space-y-0.5 pl-4">
                            {(result.notes ?? []).map((n, i) => <li key={i}>{n}</li>)}
                          </ul>
                        </InfoTip>
                      )}
                    </p>
                    <div className="mt-1 grid gap-x-8 gap-y-1 text-sm md:grid-cols-2">
                      <InfoRow k={t('cg.k.version')} v={<span className="flex items-center gap-2"><b>{result.component_version.version}</b>{result.component_version.is_default === 1 && <Badge variant="outline" className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]">{t('cg.defaultBadge')}</Badge>}</span>} />
                      <InfoRow k="version_id" v={result.component_version.version_id} />
                      <InfoRow k={t('cg.k.sha')} v={<code className="break-all">{result.component_version.sha256_short}…</code>} />
                      <InfoRow k={t('cg.k.sourceUrl')} v={<a className="text-primary hover:underline" href={result.component_version.source_url} target="_blank" rel="noreferrer">{result.component_version.source_url}</a>} />
                      <InfoRow k={t('cg.k.lockedAt')} v={fmtTime(result.component_version.created_at)} />
                    </div>
                  </div>
                )}
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant="outline" className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]">
                    {result.created ? t('cg.newDraft') : t('cg.unchanged')}
                  </Badge>
                  {result.version && <Badge variant="outline">{t('cg.versionBadge', { no: result.version.version_no, id: result.version.id, s: result.version.status })}</Badge>}
                  {result.target && <Badge variant="outline">{t('cg.targetBadge', { t: result.target.carrier === 'external_generation_target' ? t('cg.targetExternal', { p: result.target.file_path }) : `${result.target.instance_name || result.target.component_key} · ${result.target.file_path}` })}</Badge>}
                  <code className="text-muted-foreground text-xs">hash={(result.content_hash ?? '').slice(0, 16)}…</code>
                </div>
                <div className="grid gap-x-8 gap-y-1.5 text-sm xl:grid-cols-2">
                  <InfoRow k={t('cg.k.checks')} v={(result.artifact?.checks ?? []).map((c) => `${c.code}=${c.result}`).join(lang === 'en' ? ', ' : '，') || '—'} />
                  <InfoRow
                    k={t('cg.k.overhead')}
                    v={t('cg.overheadValue', { d: result.overhead?.object_defs ?? '—', i: result.overhead?.est_instances ?? '—', p: result.overhead?.packets_per_round ?? '—', s: result.overhead?.poll_interval_sec ?? '—', w: result.overhead?.over_budget ? t('cg.overBudget') : '' })}
                  />
                  <InfoRow
                    k={t('cg.k.credRef')}
                    v={t('cg.credRefValue', { a: (result.artifact?.artifact?.auths ?? []).map((a) => `${a.name}（${a.version}）`).join(lang === 'en' ? ', ' : '，') || '—', b: String(result.artifact?.artifact.credential_bearing) })}
                  />
                  <InfoRow k={t('cg.k.stagger')} v={(result.artifact?.artifact?.devices ?? []).map((d) => `${d.name}: offset=${d.offset_sec}s`).join(lang === 'en' ? ', ' : '，') || '—'} />
                </div>

                {/* 全文（分文件标签页） */}
                <Tabs defaultValue="draft">
                  <TabsList>
                    <TabsTrigger value="draft">{result.target?.file_path ?? t('cg.engineArtifact', { e: result.engine })}</TabsTrigger>
                    {activeVersion && <TabsTrigger value="active">{t('cg.tabActive', { no: activeVersion.version_no })}</TabsTrigger>}
                  </TabsList>
                  <TabsContent value="draft">
                    <div className="mb-1 flex items-center gap-2">
                      <p className="text-muted-foreground text-xs">{t('cg.draftFullNote')}</p>
                      <CopyButton text={result.content} className="ml-auto" />
                    </div>
                    <pre className="bg-background max-h-[420px] overflow-auto rounded-xl border p-3 text-xs leading-relaxed">{result.content}</pre>
                  </TabsContent>
                  {activeVersion && (
                    <TabsContent value="active">
                      <div className="mb-1 flex items-center gap-2">
                        <p className="text-muted-foreground text-xs">{t('cg.activeFullNote', { no: activeVersion.version_no, h: (activeVersion.content_hash ?? '').slice(0, 16) })}</p>
                        <CopyButton text={activeVersion.content} className="ml-auto" />
                      </div>
                      <pre className="bg-background max-h-[420px] overflow-auto rounded-xl border p-3 text-xs leading-relaxed">{activeVersion.content}</pre>
                    </TabsContent>
                  )}
                </Tabs>

                {/* 与生效版本并排 diff */}
                <div>
                  <p className="mb-1 text-sm font-medium">{t('cg.diffTitle')}</p>
                  {activeVersion ? (
                    <div className="grid gap-2 lg:grid-cols-2">
                      <div>
                        <p className="text-muted-foreground mb-1 text-xs">{t('cg.sideActive', { no: activeVersion.version_no })}</p>
                        <pre className="bg-background max-h-[360px] overflow-auto rounded-xl border p-3 text-xs leading-relaxed">{activeVersion.content}</pre>
                      </div>
                      <div>
                        <p className="text-muted-foreground mb-1 text-xs">{t('cg.sideDraft', { no: result.version?.version_no ?? '—' })}</p>
                        <pre className="bg-background max-h-[360px] overflow-auto rounded-xl border p-3 text-xs leading-relaxed">{result.content}</pre>
                      </div>
                    </div>
                  ) : (
                    <p className="text-muted-foreground text-xs">{t('cg.noActiveDiff')}</p>
                  )}
                  {diffInfo && (diffInfo.added_modules.length > 0 || diffInfo.removed_modules.length > 0 || diffInfo.changed_modules.length > 0) && (
                    <div className="text-muted-foreground mt-2 space-y-0.5 text-xs">
                      {diffInfo.added_modules.length > 0 && <div>{t('cg.diffAdded', { m: diffInfo.added_modules.join(lang === 'en' ? ', ' : '，') })}</div>}
                      {diffInfo.removed_modules.length > 0 && <div>{t('cg.diffRemoved', { m: diffInfo.removed_modules.join(lang === 'en' ? ', ' : '，') })}</div>}
                      {diffInfo.changed_modules.map((c) => (
                        <div key={c.module}>{t('cg.diffChanged', { mod: c.module, a: (c.added_oids ?? []).length, r: (c.removed_oids ?? []).length, d: (c.removed_oids ?? []).length > 0 ? t('cg.diffRemovedOids', { m: (c.removed_oids ?? []).join(lang === 'en' ? ', ' : '，') }) : '' })}</div>
                      ))}
                      {Object.keys(diffInfo.expected_sample_delta ?? {}).length > 0 && (
                        <div>{t('cg.sampleDelta', { d: Object.entries(diffInfo.expected_sample_delta).map(([k, v]) => `${k}=${v > 0 ? '+' : ''}${v}`).join(lang === 'en' ? ', ' : '，') })}</div>
                      )}
                      {diffInfo.stopped_note && <div className="text-[var(--state-warn-text)]">{t('cg.stoppedNote', { n: diffInfo.stopped_note })}</div>}
                    </div>
                  )}
                </div>

              </div>
              </RenderGuard>
              );
            })}
          </CardContent>
        </Card>
      )}

      {/* ⑧ 选承接配置文件的设备：与第②步「选需要抓取的设备」是两种不同的设备——这一步
          选的是运行采集/抓取组件、承接生成的配置文件落盘的主机。融合口径下承接由设备
          采集归属＋第⑥步确认关联派生（本步只复核展示）；非融合在此选定，改选与生成锚点
          不一致即作废草稿。选完直接在本步下发（沿用现行成对下发按钮与确认口径）。 */}
      {step === 7 && (
        <Card className="mb-4 gap-3 py-4">
          <CardHeader>
            <CardTitle className="flex items-center gap-1 text-sm">{t('cg.step.8')}<InfoTip>{t('cg.merge.policyNote')}</InfoTip></CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            {bundles.length === 0 && (
              <p className="text-sm text-[var(--state-warn-text)]">{t('cg.step8.needGenerate')}</p>
            )}
            {fused && collectorGroups.map((group) => {
              const exp = group.exporterInstance;
              const vmagentInst = vmagentAssoc[group.collectorId]?.selected != null
                ? instances.find((i) => i.id === vmagentAssoc[group.collectorId]!.selected) : null;
              return (
                <div key={group.collectorId} className="rounded-xl border p-3">
                  <p className="text-sm font-semibold">{t('cg.carrier.groupTitle', { host: exp?.host_name ?? '?', n: group.devices.length })}</p>
                  <p className="text-muted-foreground mt-0.5 text-xs">{group.devices.map((d) => d.name).join(lang === 'en' ? ', ' : '、')}</p>
                  <div className="mt-2 space-y-0.5 text-sm">
                    <p>{exp ? t('cg.carrier.hostLine', { name: exp.name || exp.component_key, host: exp.host_name }) : t('cg.carrier.selectedNone')}</p>
                    <p>{vmagentInst ? t('cg.carrier.hostLine', { name: vmagentInst.name || vmagentInst.component_key, host: vmagentInst.host_name }) : t('cg.carrier.selectedNone')}</p>
                  </div>
                  <div className="mt-2">
                    <p className="text-muted-foreground text-xs font-medium">{t('cg.carrier.targetsTitle')}</p>
                    <p className="text-muted-foreground mt-0.5 break-all font-mono text-xs">{group.devices.map((d) => deviceTargetAddr(d)).join(', ')}</p>
                  </div>
                </div>
              );
            })}
            {!fused && activeEngines.map((e) => {
              const cands = deployedCandidates(instances, ENGINE_COMPONENT[e]);
              return (
                <div key={e} className="rounded-xl border p-3">
                  <p className="flex items-center gap-1 text-sm font-medium">{t('cg.carrier.pickTitle', { k: ENGINE_COMPONENT[e] })}{e === 'categraf' && <InfoTip>{t('cg.carrier.categrafNote')}</InfoTip>}</p>
                  {cands.length === 0 ? (
                    <p className="text-destructive mt-2 text-sm">{t('cg.noDeployedInstance', { k: ENGINE_COMPONENT[e] })}</p>
                  ) : (
                    <div className="mt-2 space-y-1.5">
                      {cands.map((c) => (
                        <label key={c.id} className="flex cursor-pointer items-center gap-2 text-sm">
                          <input
                            type="radio"
                            name={`carrier-${e}`}
                            checked={carrierByEngine[e] === c.id}
                            disabled={readOnly}
                            onChange={() => {
                              const anchor = generatedAnchor[e];
                              setCarrierByEngine((prev) => ({ ...prev, [e]: c.id }));
                              if (bundles.length > 0 && anchor != null && anchor !== c.id) {
                                setBundles([]);
                                setNotice(t('cg.step8.carrierChanged'));
                              }
                            }}
                          />
                          <span>{t('cg.carrier.hostLine', { name: c.name || c.component_key, host: c.host_name })}</span>
                          <Badge variant="outline" className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]">{c.status}</Badge>
                        </label>
                      ))}
                    </div>
                  )}
                </div>
              );
            })}
            {bundles.length > 0 && (
              <div className="space-y-2 border-t pt-3">
                <p className="text-sm font-medium">{t('cg.step8.dispatchTitle')}</p>
                {bundles.map((bundle) => (
                  <div key={`${bundle.engine}-${bundle.groupLabel ?? ''}`} className="flex flex-wrap items-center gap-3">
                    <span className="text-sm">{bundle.groupLabel ? `${bundle.groupLabel} · ` : ''}{t(ENGINE_KEY[bundle.engine])}</span>
                    {bundle.result.version && <Badge variant="outline">{t('cg.versionBadge', { no: bundle.result.version.version_no, id: bundle.result.version.id, s: bundle.result.version.status })}</Badge>}
                    {(bundle.groupLabel || bundle.result.write_dest?.version) && bundle.result.version && (
                      <Button size="sm" disabled={groupBusy || readOnly} onClick={() => void doGroupDispatch(bundle)}>
                        {t('cg.groupDispatch')}
                      </Button>
                    )}
                  </div>
                ))}
                <div className="flex flex-wrap items-center gap-3">
                  <Link to="/deploy-center">
                    <Button variant="outline" size="sm">{t('cg.toDeploy')}</Button>
                  </Link>
                  <InfoTip>{t('cg.deployNote')}</InfoTip>
                </div>
              </div>
            )}
          </CardContent>
        </Card>
      )}

      {/* 步间导航 */}
      <div className="mb-4 flex items-center gap-2">
        <Button variant="outline" size="sm" disabled={step === 0} onClick={() => goStep(step - 1)}>
          <ArrowLeft /> {t('cg.prev')}
        </Button>
        <Button
          size="sm"
          disabled={step === 7 || !stepUnlocked(Math.min(step + 1, 7)) || (step === 4 && !step5GateOk) || (step === 5 && !linkGateOk) || (step === 6 && bundles.length === 0)}
          onClick={() => goStep(step + 1)}
        >
          {t('cg.next')} <ArrowRight />
        </Button>
        {step === 4 && !step5GateOk && gateMissing.length > 0 && (
          <span className="text-xs text-[var(--state-warn-text)]">{gateMissing.join(lang === 'en' ? '; ' : '；')}</span>
        )}
        {step === 4 && !step5GateOk && testSummary.untested === 0 && perDeviceModule.some((r) => !r.blocked && r.saved === 0) && (
          <Button size="sm" onClick={persistSelections} disabled={saving || testBusy || readOnly}>
            {saving ? t('cg.saving') : t('cg.saveSelectionShort')}
          </Button>
        )}
      </div>

      <Card className="gap-3 py-4">
        <CardHeader className="flex-row items-center justify-between px-6">
          <CardTitle className="text-sm">{t('cg.targetsTitle')}</CardTitle>
          <div className="flex items-center gap-3">
            <Button variant="outline" size="sm" onClick={() => void reload()}>
              <RefreshCw /> {t('cg.refresh')}
            </Button>
            <Link to="/deploy-center" className="text-primary text-xs hover:underline">{t('cg.viewInDeploy')}</Link>
          </div>
        </CardHeader>
        <CardContent>
          <DataTable<ConfigTargetOut>
            columns={targetColumns}
            data={targets}
            error={null}
            getRowId={(t) => String(t.id)}
            searchPlaceholder={t('cg.searchTargets')}
            emptyMessage={t('cg.empty')}
          />
        </CardContent>
      </Card>
    </div>
  );
}

function InfoRow({ k, v }: { k: string; v: React.ReactNode }) {
  return (
    <div className="flex gap-2">
      <span className="text-muted-foreground w-28 flex-none text-xs">{k}</span>
      <span className="min-w-0 flex-1 break-all">{v == null || v === '' ? '—' : v}</span>
    </div>
  );
}
