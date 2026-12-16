// AIGenPage —— AI 辅助生成（独立页），五步：①组件与版本 → ②承接主机 → ③采集设备 → ④分组测试与勾选 → ⑤生成与 diff 确认。
// 监控项按所选设备类型从平台语义登记表动态列，分组折叠；整组/逐项实测，有值自动勾；推荐套餐一键并入。
// 生成只增不删：落勾选前先读设备既有勾选，同模块原有行原样保留再并入本次新增（勾选接口是设备×模块整组替换），
// 生成 modules=既有∪本次——diff 对现行版应零删除。AI 对话只补监控项（增量并入）。
// 不下发、不生效：生成只落草稿版本。目标实例取所选主机上已部署该组件的实例，取不到即明示缺口，不回退、不写死 ID。
import { useCallback, useEffect, useMemo, useState } from 'react';
import { Check, ChevronDown, ChevronRight, FlaskConical, Send, Wand2 } from 'lucide-react';
import {
  listDevices, listHosts, getHost, generateConfig, oidTest, listOIDSelections, saveOIDSelections, configGenNL,
  listConfigVersions, getConfigVersion, configVersionDiff,
  type DeviceOut, type InstanceOut, type GenEngine, type GenResult, type GenDiff, type OIDTestOut,
  type ComponentVersionOut, type OIDSelectionOut, type OIDSelectionWriteIn,
} from '../api/client';
import { useI18n } from '@/i18n';
import type { MsgKey } from '@/i18n/zh';
import { CONFIG_MODULES, applicableModuleKeys, checkableOIDs, moduleLabel, oidHelp, type CatalogModule } from '../lib/configModules';
import { lineDiff } from '../lib/configManagement';
import { VersionPicker } from '../components/VersionPicker';
import { InfoTip } from '../components/InfoTip';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Checkbox } from '@/components/ui/checkbox';

type AIEngine = Extract<GenEngine, 'snmp_yml' | 'telegraf' | 'categraf'>;
const ENGINES: AIEngine[] = ['snmp_yml', 'telegraf', 'categraf'];
const ENGINE_COMPONENT: Record<AIEngine, string> = { snmp_yml: 'snmp-exporter', telegraf: 'telegraf', categraf: 'categraf' };
// categraf 插件配置走 external_generation_target 载体（后端不接受 target_instance_id）；与配置生成页同一路径。
const CATEGRAF_TARGET = { file_path: 'conf/input.snmp/snmp.toml', format: 'toml' };

type OIDItem = ReturnType<typeof checkableOIDs>[number];
type TestCell = { pass: boolean; out?: OIDTestOut; error?: string };
type ChatMsg = { role: 'user' | 'ai' | 'err'; text: string };
type GenOutcome = { result: GenResult; diff: GenDiff | null; before: string | null };
type SensorKind = 'temp' | 'fan' | 'power';
// 展示分组（只是登记表对象的呈现切分，不改生成口径）：entity_health 拆 CPU / 温度 / 风扇 / 电源，另显内存缺口。
type Group = { id: string; label: string; module: CatalogModule; items: OIDItem[]; sensor?: SensorKind; gap?: boolean };

// ENTITY-SENSOR-MIB EntitySensorDataType：温度=celsius(8)；风扇=rpm(10)/cmm(11)；电源=voltsAC(3)/voltsDC(4)/amperes(5)/watts(6)
const SENSOR_CODES: Record<SensorKind, number[]> = { temp: [8], fan: [10, 11], power: [3, 4, 5, 6] };
const SENSOR_NAMES: Record<string, number> = { voltsac: 3, voltsdc: 4, amperes: 5, watts: 6, celsius: 8, rpm: 10, cmm: 11 };
const SENSOR_OBJS = ['entPhySensorType', 'entPhySensorValue', 'entPhySensorOperStatus'];
const SENSOR_TYPE_OBJ = 'entPhySensorType';
const CPU_OBJ = 'hrProcessorLoad';
// 推荐套餐（按对象名取当前可见项，登记表外/设备不适用的自动略过）
const PRESETS: Array<{ id: string; key: MsgKey; objs: string[] }> = [
  { id: 'basic', key: 'ai.preset.basic', objs: ['sysUpTime', 'ifHCInOctets', 'ifHCOutOctets', 'ifHighSpeed', 'ifOperStatus', 'ifInErrors', 'ifOutErrors', 'ifInDiscards', 'ifOutDiscards'] },
  { id: 'health', key: 'ai.preset.health', objs: [CPU_OBJ, ...SENSOR_OBJS] },
  { id: 'asset', key: 'ai.preset.asset', objs: ['sysDescr', 'sysObjectID', 'sysName', 'sysLocation', 'entPhysicalDescr', 'entPhysicalClass', 'entPhysicalName', 'entPhysicalSerialNum'] },
  { id: 'ups', key: 'ai.preset.ups', objs: ['upsBatteryStatus', 'upsSecondsOnBattery', 'upsEstimatedMinutesRemaining', 'upsEstimatedChargeRemaining', 'upsOutputSource', 'upsAlarmsPresent'] },
];

const keyOf = (deviceId: number, oid: string) => `${deviceId}|${oid}`;
const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));
const norm = (x: string) => x.trim().toLowerCase();
// 语义短名：取登记表 help 首个括号/冒号/分号前的短语；无 help 退回对象名。
const semName = (help: string | undefined, name: string) => (help ? help.split(/[（(：:；;]/)[0].trim() || name : name);

function sensorCode(v: { value: string; value_raw: string }): number | null {
  for (const raw of [v.value_raw, v.value]) {
    const s = (raw ?? '').trim();
    if (/^\d+$/.test(s)) return Number(s);
    const m = s.match(/\((\d+)\)/);
    if (m) return Number(m[1]);
    const n = SENSOR_NAMES[s.toLowerCase().replace(/[^a-z]/g, '')];
    if (n) return n;
  }
  return null;
}

async function runPool<T>(items: T[], n: number, fn: (t: T) => Promise<void>) {
  let i = 0;
  await Promise.all(Array.from({ length: Math.max(1, Math.min(n, items.length)) }, async () => {
    while (i < items.length) await fn(items[i++]);
  }));
}

function moduleApplies(m: CatalogModule, d: DeviceOut): boolean {
  if (m.upsOnly) return d.device_type === 'ups';
  if (m.optIn) return true;
  return applicableModuleKeys(d.device_type).includes(m.key);
}

const toWrite = (r: OIDSelectionOut): OIDSelectionWriteIn => ({
  oid: r.oid, oid_name: r.oid_name ?? undefined, enabled: r.enabled,
  source: r.source ?? undefined, source_ref: r.source_ref ?? undefined, verify_status: r.verify_status ?? undefined,
});

export default function AIGenPage() {
  const { t, lang } = useI18n();
  const sep = lang === 'en' ? ', ' : '、';
  const [error, setError] = useState<string | null>(null);

  // ---- ① 组件与版本 ----
  const [engine, setEngine] = useState<AIEngine>('snmp_yml');
  const compKey = ENGINE_COMPONENT[engine];
  const [versionByEngine, setVersionByEngine] = useState<Record<AIEngine, number | null>>({ snmp_yml: null, telegraf: null, categraf: null });
  const [versionObj, setVersionObj] = useState<Record<AIEngine, ComponentVersionOut | undefined>>({ snmp_yml: undefined, telegraf: undefined, categraf: undefined });
  const [versionCount, setVersionCount] = useState<Record<AIEngine, number | null>>({ snmp_yml: null, telegraf: null, categraf: null });

  // ---- ②③ 主机/实例与设备 ----
  const [instances, setInstances] = useState<InstanceOut[]>([]);
  const [devices, setDevices] = useState<DeviceOut[]>([]);
  const [hostId, setHostId] = useState<number | null>(null);
  const [deviceIds, setDeviceIds] = useState<Set<number>>(new Set());
  const [checked, setChecked] = useState<Set<string>>(new Set()); // 本次新勾（键=OID）

  useEffect(() => {
    (async () => {
      try {
        const [d, h] = await Promise.all([listDevices(), listHosts()]);
        setDevices(d.data);
        const insts: InstanceOut[] = [];
        for (const host of h.data) {
          try {
            const hd = await getHost(host.id);
            for (const i of hd.data.instances ?? []) insts.push(i as InstanceOut);
          } catch { /* 单主机读取失败不阻断 */ }
        }
        setInstances(insts);
      } catch (e) {
        setError(t('ai.err.load', { e: errText(e) }));
      }
    })();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  const hostCands = useMemo(() => {
    const seen = new Map<number, InstanceOut>();
    for (const i of instances) {
      if (i.component_key === compKey && i.status !== 'undeployed' && !seen.has(i.host_id)) seen.set(i.host_id, i);
    }
    return Array.from(seen.values());
  }, [instances, compKey]);
  const carrier = hostCands.find((i) => i.host_id === hostId) ?? null;
  useEffect(() => {
    if (hostId != null && !hostCands.some((i) => i.host_id === hostId)) setHostId(null);
  }, [hostCands, hostId]);

  const blockReason = (d: DeviceOut): string | null => {
    const miss: string[] = [];
    if (!d.credential_id) miss.push(t('cg.blockNoCredential'));
    if (!d.snmp_version) miss.push(t('cg.blockNoSnmpVersion'));
    if (!['core', 'aggregation', 'access'].includes(d.collect_tier)) miss.push(t('cg.blockNoTier'));
    if (d.collector_instance_id == null) miss.push(t('cg.blockNoCollector'));
    return miss.length ? miss.join(sep) : null;
  };
  const selectedDevices = useMemo(() => devices.filter((d) => deviceIds.has(d.id)), [devices, deviceIds]);

  // ---- 设备既有勾选（只增不删的依据）----
  const [existing, setExisting] = useState<Record<number, OIDSelectionOut[] | 'err'>>({});
  const loadExisting = useCallback(async (ids: number[]) => {
    const out: Record<number, OIDSelectionOut[] | 'err'> = {};
    await Promise.all(ids.map(async (id) => {
      try { out[id] = (await listOIDSelections(id)).data; } catch { out[id] = 'err'; }
    }));
    setExisting((p) => ({ ...p, ...out }));
  }, []);
  useEffect(() => {
    const need = Array.from(deviceIds).filter((id) => existing[id] === undefined);
    if (need.length) void loadExisting(need);
  }, [deviceIds, existing, loadExisting]);
  const existingRows = (id: number): OIDSelectionOut[] => (Array.isArray(existing[id]) ? existing[id] as OIDSelectionOut[] : []);
  const hasExisting = (id: number, oid: string) => existingRows(id).some((r) => r.oid === oid && r.enabled === 1);

  // ---- ④ 监控项（按设备类型动态列）与展示分组 ----
  const visibleModules = useMemo(() => {
    if (selectedDevices.length === 0) return [];
    return CONFIG_MODULES.filter((m) => {
      if (m.optIn) return true;
      if (m.upsOnly) return selectedDevices.some((d) => d.device_type === 'ups');
      return selectedDevices.every((d) => applicableModuleKeys(d.device_type).includes(m.key));
    });
  }, [selectedDevices]);

  const groups = useMemo<Group[]>(() => {
    const out: Group[] = [];
    for (const m of visibleModules) {
      const items = checkableOIDs(m);
      if (m.key !== 'entity_health') { out.push({ id: m.key, label: moduleLabel(m), module: m, items }); continue; }
      const pick = (names: string[]) => items.filter((o) => names.includes(o.name));
      out.push({ id: 'health:cpu', label: t('ai.grp.cpu'), module: m, items: pick([CPU_OBJ]) });
      out.push({ id: 'health:mem', label: t('ai.grp.mem'), module: m, items: [], gap: true });
      for (const k of ['temp', 'fan', 'power'] as SensorKind[]) {
        out.push({ id: `health:${k}`, label: t(`ai.grp.${k}` as MsgKey), module: m, items: pick(SENSOR_OBJS), sensor: k });
      }
      const rest = items.filter((o) => o.name !== CPU_OBJ && !SENSOR_OBJS.includes(o.name));
      if (rest.length) out.push({ id: 'health:other', label: moduleLabel(m), module: m, items: rest });
    }
    return out;
  }, [visibleModules, t]);

  const visibleOIDs = useMemo(() => {
    const m = new Map<string, { name: string; sem: string; module: CatalogModule; lookup?: boolean; walk: boolean }>();
    for (const mod of visibleModules) for (const o of checkableOIDs(mod)) {
      m.set(o.oid, { name: o.name, sem: semName(oidHelp(o), o.name), module: mod, lookup: o.lookup, walk: o.kind === 'column' });
    }
    return m;
  }, [visibleModules]);
  const oidByName = useMemo(() => {
    const m = new Map<string, string>();
    for (const [oid, v] of visibleOIDs) if (!v.lookup) m.set(v.name, oid);
    return m;
  }, [visibleOIDs]);

  const appDevs = useCallback((m: CatalogModule) => selectedDevices.filter((d) => moduleApplies(m, d)), [selectedDevices]);
  // 已在用：适用设备在既有勾选里全部启用了该项（这些项本页不提供取消——只增不删）
  const inUseCount = (oid: string) => {
    const v = visibleOIDs.get(oid);
    if (!v) return { n: 0, m: 0 };
    const devs = appDevs(v.module);
    return { n: devs.filter((d) => hasExisting(d.id, oid)).length, m: devs.length };
  };
  const inUseAll = (oid: string) => { const c = inUseCount(oid); return c.m > 0 && c.n === c.m; };
  const isOn = (oid: string) => checked.has(oid) || inUseAll(oid);
  const selectedOIDs = useMemo(
    () => Array.from(visibleOIDs.keys()).filter((o) => !visibleOIDs.get(o)!.lookup && (checked.has(o) || inUseAll(o))),
    [visibleOIDs, checked, existing, selectedDevices], // eslint-disable-line react-hooks/exhaustive-deps
  );
  const newOIDs = selectedOIDs.filter((o) => checked.has(o) && !inUseAll(o)); // 实测/对话把已在用项塞进 checked 也不算新增，计数不漂移

  const setOIDs = (oids: string[], on: boolean) => setChecked((prev) => {
    const n = new Set(prev);
    for (const o of oids) { if (on) n.add(o); else n.delete(o); }
    return n;
  });

  // ---- 实测（整组 / 逐项 / 生成前补测共用；结果缓存按 设备|OID）----
  const [tests, setTests] = useState<Record<string, TestCell>>({});
  const [testing, setTesting] = useState<string | null>(null); // 正在测的分组 id 或 OID
  const runTests = async (jobs: Array<{ d: DeviceOut; oid: string; walk: boolean; rows?: number }>, onTick?: (d: number, n: number) => void) => {
    const cells: Record<string, TestCell> = {};
    let done = 0;
    await runPool(jobs, 3, async (j) => {
      try {
        const r = await oidTest(j.d.id, j.walk ? j.oid : `${j.oid}.0`, j.walk, j.rows ?? 20);
        cells[keyOf(j.d.id, j.oid)] = { pass: r.data.classification === 'ok' && r.data.values.some((v) => v.value !== ''), out: r.data };
      } catch (e) {
        cells[keyOf(j.d.id, j.oid)] = { pass: false, error: errText(e) };
      }
      done++;
      onTick?.(done, jobs.length);
    });
    setTests((p) => ({ ...p, ...cells }));
    return cells;
  };
  const sensorFound = (cells: Record<string, TestCell>, d: DeviceOut, kind: SensorKind) => {
    const typeOid = oidByName.get(SENSOR_TYPE_OBJ);
    const out = typeOid ? cells[keyOf(d.id, typeOid)]?.out : undefined;
    return !!out?.values.some((v) => { const c = sensorCode(v); return c != null && SENSOR_CODES[kind].includes(c); });
  };
  const testGroup = async (g: Group) => {
    const devs = appDevs(g.module);
    const items = g.items.filter((o) => !o.lookup);
    if (!devs.length || !items.length) return;
    setTesting(g.id);
    try {
      const cells = await runTests(devs.flatMap((d) => items.map((o) => ({ d, oid: o.oid, walk: o.kind === 'column', rows: o.name === SENSOR_TYPE_OBJ ? 100 : 20 }))));
      if (g.sensor) {
        if (devs.some((d) => sensorFound(cells, d, g.sensor!))) setOIDs(items.filter((o) => !inUseAll(o.oid) && devs.some((d) => cells[keyOf(d.id, o.oid)]?.pass)).map((o) => o.oid), true);
      } else {
        setOIDs(items.filter((o) => !inUseAll(o.oid) && devs.some((d) => cells[keyOf(d.id, o.oid)]?.pass)).map((o) => o.oid), true);
      }
    } finally {
      setTesting(null);
    }
  };
  const testItem = async (g: Group, o: OIDItem) => {
    const devs = appDevs(g.module);
    if (!devs.length) return;
    setTesting(o.oid);
    try {
      const cells = await runTests(devs.map((d) => ({ d, oid: o.oid, walk: o.kind === 'column', rows: o.name === SENSOR_TYPE_OBJ ? 100 : 20 })));
      if (!inUseAll(o.oid) && devs.some((d) => cells[keyOf(d.id, o.oid)]?.pass)) setOIDs([o.oid], true);
    } finally {
      setTesting(null);
    }
  };
  const itemStat = (m: CatalogModule, oid: string) => {
    const devs = appDevs(m);
    const tested = devs.filter((d) => tests[keyOf(d.id, oid)]);
    return tested.length ? { n: tested.filter((d) => tests[keyOf(d.id, oid)].pass).length, m: devs.length } : null;
  };

  const [open, setOpen] = useState<Set<string>>(new Set());
  const [q, setQ] = useState('');
  const toggleOpen = (id: string) => setOpen((p) => { const n = new Set(p); if (n.has(id)) n.delete(id); else n.add(id); return n; });

  const [presetNote, setPresetNote] = useState<string | null>(null);
  const applyPreset = (objs: string[]) => {
    const oids = objs.map((n) => oidByName.get(n)).filter((o): o is string => !!o && !isOn(o));
    setOIDs(oids, true);
    setPresetNote(oids.length ? t('ai.preset.added', { n: oids.length }) : t('ai.preset.none'));
  };
  const presetsShown = PRESETS.filter((p) => p.objs.some((n) => oidByName.has(n)));

  // ---- 门槛 ----
  const versionId = versionByEngine[engine];
  const vCount = versionCount[engine];
  const existErr = selectedDevices.filter((d) => existing[d.id] === 'err');
  const existLoading = selectedDevices.some((d) => existing[d.id] === undefined);
  const stepDone = [
    vCount != null && (vCount === 0 || versionId != null),
    !!carrier,
    selectedDevices.length > 0,
    selectedOIDs.length > 0,
  ];
  const missing: string[] = [];
  if (!stepDone[0]) missing.push(t('ai.need.version'));
  if (!stepDone[1]) missing.push(t('ai.need.host'));
  if (!stepDone[2]) missing.push(t('ai.need.devices'));
  if (!stepDone[3]) missing.push(t('ai.need.items'));
  if (existLoading) missing.push(t('ai.need.existing'));
  for (const d of existErr) missing.push(t('ai.err.existing', { d: d.name }));
  const defaultSetDevs = selectedDevices.filter((d) => Array.isArray(existing[d.id]) && (existing[d.id] as OIDSelectionOut[]).length === 0);

  // ---- ⑤ 生成：补测 → 合并落勾选（只增不删）→ 生成草稿 → 与现行版 diff ----
  const [genBusy, setGenBusy] = useState(false);
  const [progress, setProgress] = useState<string | null>(null);
  const [excluded, setExcluded] = useState<string[]>([]);
  const [outcome, setOutcome] = useState<GenOutcome | null>(null);

  const runGenerate = async () => {
    if (missing.length > 0 || !carrier) return;
    setGenBusy(true);
    setError(null);
    setOutcome(null);
    setExcluded([]);
    try {
      // 每台设备本次要新增的项（已在用的不重测、不重写）
      const wantOf = (d: DeviceOut) => newOIDs.filter((o) => moduleApplies(visibleOIDs.get(o)!.module, d) && !hasExisting(d.id, o));
      const untested = selectedDevices.flatMap((d) => wantOf(d).filter((o) => !tests[keyOf(d.id, o)]).map((o) => ({ d, oid: o, walk: visibleOIDs.get(o)!.walk })));
      const fresh: Record<string, TestCell> = untested.length ? await runTests(untested, (a, b) => setProgress(t('ai.gen.stageTest', { d: a, n: b }))) : {};
      const cells = { ...tests, ...fresh };

      setProgress(t('ai.gen.stageSave'));
      const skipped: string[] = [];
      const touched = new Set<string>();
      for (const d of selectedDevices) {
        const byModule = new Map<string, string[]>();
        for (const o of wantOf(d)) {
          const mk = visibleOIDs.get(o)!.module.key;
          byModule.set(mk, [...(byModule.get(mk) ?? []), o]);
        }
        for (const [mk, oids] of byModule) {
          const pass = oids.filter((o) => cells[keyOf(d.id, o)]?.pass);
          if (pass.length < oids.length) skipped.push(`${d.name}×${oids.filter((o) => !pass.includes(o)).map((o) => visibleOIDs.get(o)!.sem).join('/')}`);
          if (!pass.length) continue;
          const keep = existingRows(d.id).filter((r) => r.module === mk);
          const keepSet = new Set(keep.map((r) => r.oid));
          await saveOIDSelections({
            device_id: d.id, module: mk,
            selections: [
              ...keep.map(toWrite),
              ...pass.filter((o) => !keepSet.has(o)).map((o) => ({
                oid: o, oid_name: visibleOIDs.get(o)!.name, enabled: 1, source: 'measured', verify_status: 'verified',
                source_ref: `oid-test pass cls=ok dur=${cells[keyOf(d.id, o)].out?.duration_ms ?? 0}ms device=${d.mgmt_ip} (ai-gen)`,
              })),
            ],
          });
          touched.add(mk);
        }
      }
      setExcluded(skipped);
      // modules=既有启用勾选模块 ∪ 本次落的模块（不让本次生成把原有模块挤掉）
      const modules = new Set<string>(touched);
      for (const d of selectedDevices) for (const r of existingRows(d.id)) if (r.enabled === 1) modules.add(r.module);
      if (modules.size === 0) throw new Error(t('ai.gen.allFailed'));

      setProgress(t('ai.gen.stageGen'));
      const req: Parameters<typeof generateConfig>[0] = {
        engine, device_ids: selectedDevices.map((d) => d.id), modules: Array.from(modules).sort(),
        version_id: versionId ?? undefined,
      };
      if (engine === 'categraf') req.external_target = CATEGRAF_TARGET;
      else req.target_instance_id = carrier.id;
      const result = (await generateConfig(req)).data;

      let before: string | null = null;
      let diff: GenDiff | null = result.diff ?? null;
      if (result.target?.id != null) {
        const vers = await listConfigVersions(result.target.id);
        const active = vers.data.versions.find((v) => v.status === 'active');
        if (active) before = (await getConfigVersion(active.id)).data.content;
      }
      if (result.version) diff = (await configVersionDiff(result.version.id).catch(() => null))?.data ?? diff;
      setOutcome({ result, diff, before });
      setChecked(new Set()); // 新勾已落库，转入「已在用」
    } catch (e) {
      setError(errText(e)); // 失败只报错，不清已选
    } finally {
      await loadExisting(selectedDevices.map((d) => d.id));
      setGenBusy(false);
      setProgress(null);
    }
  };

  // ---- AI 对话：只补监控项，增量并入 ----
  const [chat, setChat] = useState<ChatMsg[]>([]);
  const [chatText, setChatText] = useState('');
  const [chatBusy, setChatBusy] = useState(false);

  const mapMetrics = useCallback((metrics: string[]) => {
    const hit = new Set<string>();
    const unmatched: string[] = [];
    for (const raw of metrics) {
      const x = norm(raw);
      const byOID = Array.from(visibleOIDs.entries()).filter(([oid, v]) => !v.lookup && (norm(v.name) === x || norm(v.sem) === x || oid === x.replace(/^\./, '')));
      if (byOID.length) { byOID.forEach(([oid]) => hit.add(oid)); continue; }
      const mod = visibleModules.find((m) => norm(m.key) === x || norm(moduleLabel(m)) === x);
      if (mod) { checkableOIDs(mod).filter((o) => !o.lookup).forEach((o) => hit.add(o.oid)); continue; }
      unmatched.push(raw);
    }
    return { hit, unmatched };
  }, [visibleOIDs, visibleModules]);

  const sendChat = async () => {
    const text = chatText.trim();
    if (!text || chatBusy) return;
    setChat((c) => [...c, { role: 'user', text }]);
    setChatText('');
    if (selectedDevices.length === 0) {
      setChat((c) => [...c, { role: 'err', text: t('ai.chat.needDevices') }]);
      return;
    }
    setChatBusy(true);
    try {
      const ctx = [
        `组件=${compKey}（engine 必须输出 ${engine}）`,
        `版本=${versionObj[engine]?.version ?? '未锁版'}`,
        `主机=${carrier?.host_name ?? '未选'}`,
        `设备=${selectedDevices.map((d) => `${d.name}(${d.device_type})`).join(',')}`,
        `可选监控项=${Array.from(visibleOIDs.values()).filter((v) => !v.lookup).map((v) => v.name).join(',')}`,
        `已勾选=${selectedOIDs.map((o) => visibleOIDs.get(o)?.name ?? o).join(',') || '无'}`,
        'metrics 只能取可选监控项里的名称，只列需要新增的',
      ].join('；');
      const r = await configGenNL({
        text, context: ctx, device_ids: selectedDevices.map((d) => d.id), version_id: versionId ?? undefined,
        target_instance_id: engine === 'categraf' ? undefined : carrier?.id,
        external_target: engine === 'categraf' ? CATEGRAF_TARGET : undefined,
      });
      const { hit, unmatched } = mapMetrics(r.data.intent?.metrics ?? []);
      const added = Array.from(hit).filter((o) => !isOn(o));
      setOIDs(Array.from(hit), true);
      const parts: string[] = [];
      parts.push(added.length ? t('ai.chat.added', { n: added.length, list: added.map((o) => visibleOIDs.get(o)?.sem ?? o).join(sep) }) : t('ai.chat.noneAdded'));
      if (unmatched.length) parts.push(t('ai.chat.unmatched', { list: unmatched.join(sep) }));
      setChat((c) => [...c, { role: 'ai', text: parts.join('\n') }]);
    } catch (e) {
      setChat((c) => [...c, { role: 'err', text: errText(e) }]);
    } finally {
      setChatBusy(false);
    }
  };

  const diffView = outcome ? lineDiff(outcome.before ?? '', outcome.result.content) : null;
  const adds = diffView?.lines.filter((l) => l.kind === 'add').length ?? 0;
  const dels = diffView?.lines.filter((l) => l.kind === 'del').length ?? 0;
  const testRows = useMemo(() => selectedDevices.flatMap((d) => selectedOIDs
    .filter((oid) => tests[keyOf(d.id, oid)])
    .map((oid) => ({ d, oid, name: visibleOIDs.get(oid)?.sem ?? oid, cell: tests[keyOf(d.id, oid)] }))), [selectedDevices, selectedOIDs, tests, visibleOIDs]);
  const mismatched = engine === 'snmp_yml' && carrier ? selectedDevices.filter((d) => d.collector_instance_id !== carrier.id) : [];

  const okCls = 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]';
  const warnCls = 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]';

  const StepTitle = ({ n, k, done, tip }: { n: number; k: MsgKey; done?: boolean; tip?: string }) => (
    <CardTitle className="flex items-center gap-2 text-sm">
      <span className={`inline-flex size-5 flex-none items-center justify-center rounded-full text-[11px] font-semibold ${done ? 'bg-primary text-primary-foreground' : 'border text-muted-foreground'}`}>
        {done ? <Check className="size-3" /> : n}
      </span>
      {t(k)}
      {tip && <InfoTip>{tip}</InfoTip>}
    </CardTitle>
  );

  return (
    <div className="ledger-page flex-1 overflow-auto p-1">
      <div className="mx-auto w-full max-w-6xl space-y-4">
        <h1 className="text-lg font-semibold">{t('ai.title')}</h1>
        {error && <Alert variant="destructive"><AlertDescription className="whitespace-pre-wrap">{error}</AlertDescription></Alert>}

        <div className="grid items-start gap-4 lg:grid-cols-[minmax(0,1fr)_320px]">
          <div className="min-w-0 space-y-4">
            {/* ① 组件与版本 */}
            <Card className="gap-3 py-4">
              <CardHeader><StepTitle n={1} k="ai.step.1" done={stepDone[0]} /></CardHeader>
              <CardContent className="space-y-3">
                <div className="flex flex-wrap gap-2">
                  {ENGINES.map((e) => (
                    <Button key={e} size="sm" variant={engine === e ? 'default' : 'outline'} onClick={() => setEngine(e)}>{ENGINE_COMPONENT[e]}</Button>
                  ))}
                </div>
                <VersionPicker
                  key={compKey}
                  componentKey={compKey}
                  value={versionId}
                  onChange={(id, v) => {
                    setVersionByEngine((p) => ({ ...p, [engine]: id }));
                    setVersionObj((p) => ({ ...p, [engine]: v }));
                  }}
                  onVersionsLoaded={(vs: ComponentVersionOut[]) => setVersionCount((p) => ({ ...p, [engine]: vs.length }))}
                  emptyHint={t('cg.versionEmptyHint')}
                />
              </CardContent>
            </Card>

            {/* ② 承接主机 */}
            <Card className="gap-3 py-4">
              <CardHeader><StepTitle n={2} k="ai.step.2" done={stepDone[1]} tip={t('ai.hostTip', { k: compKey })} /></CardHeader>
              <CardContent className="space-y-2">
                {hostCands.length === 0 ? (
                  <p className="text-sm text-[var(--state-warn-text)]">{t('ai.noHost', { k: compKey })}</p>
                ) : (
                  <div className="flex flex-wrap gap-2">
                    {hostCands.map((i) => (
                      <Button key={i.host_id} size="sm" variant={hostId === i.host_id ? 'default' : 'outline'} onClick={() => setHostId(i.host_id)}>
                        {i.host_name}<span className="text-xs opacity-70">· {i.name || i.component_key} · {i.status}</span>
                      </Button>
                    ))}
                  </div>
                )}
                {mismatched.length > 0 && (
                  <p className="text-xs text-[var(--state-warn-text)]">{t('ai.collectorMismatch', { list: mismatched.map((d) => d.name).join(sep) })}</p>
                )}
              </CardContent>
            </Card>

            {/* ③ 采集设备 */}
            <Card className="gap-3 py-4">
              <CardHeader><StepTitle n={3} k="ai.step.3" done={stepDone[2]} /></CardHeader>
              <CardContent>
                <div className="grid gap-1.5 sm:grid-cols-2">
                  {devices.map((d) => {
                    const blocked = blockReason(d);
                    return (
                      <label key={d.id} className={`flex items-start gap-2 rounded-lg border px-2.5 py-1.5 text-sm ${blocked ? 'opacity-50' : 'cursor-pointer'} ${deviceIds.has(d.id) ? 'border-primary bg-primary/5' : ''}`} title={blocked ?? undefined}>
                        <Checkbox
                          className="mt-0.5"
                          checked={deviceIds.has(d.id)}
                          disabled={!!blocked}
                          onCheckedChange={(v) => setDeviceIds((p) => { const n = new Set(p); if (v) n.add(d.id); else n.delete(d.id); return n; })}
                        />
                        <span className="min-w-0">
                          <span className="block truncate font-medium">{d.name}</span>
                          <span className="text-muted-foreground block truncate text-xs">{d.mgmt_ip} · {d.device_type}{blocked ? ` · ${blocked}` : ''}</span>
                        </span>
                      </label>
                    );
                  })}
                </div>
              </CardContent>
            </Card>

            {/* ④ 分组测试与勾选 */}
            <Card className="gap-3 py-4">
              <CardHeader><StepTitle n={4} k="ai.step.4" done={stepDone[3]} tip={t('ai.catalogTip')} /></CardHeader>
              <CardContent className="space-y-2">
                {groups.length === 0 && <p className="text-muted-foreground text-sm">{t('ai.devicesFirst')}</p>}
                {groups.length > 0 && <input className="border rounded px-2 py-1 text-sm w-full" placeholder="搜索监控项（风扇/温度/内存/CPU…）" value={q} onChange={(e) => setQ(e.target.value)} />}
                {presetsShown.length > 0 && (
                  <div className="flex flex-wrap items-center gap-2 pb-1">
                    <span className="text-muted-foreground text-xs">{t('ai.preset.title')}</span>
                    {presetsShown.map((p) => (
                      <Button key={p.id} size="sm" variant="outline" onClick={() => applyPreset(p.objs)}>{t(p.key)}</Button>
                    ))}
                    {presetNote && <span className="text-muted-foreground text-xs">{presetNote}</span>}
                  </div>
                )}
                {groups.filter((g) => !q || g.label.includes(q) || g.items.some((o) => o.name.toLowerCase().includes(q.toLowerCase()) || semName(oidHelp(o), o.name).includes(q))).map((g) => {
                  const pickable = g.items.filter((o) => !o.lookup);
                  const nOn = pickable.filter((o) => isOn(o.oid)).length;
                  const isOpen = open.has(g.id);
                  const devs = appDevs(g.module);
                  let summary: string | null = null;
                  if (g.sensor) {
                    const typeOid = oidByName.get(SENSOR_TYPE_OBJ);
                    const tested = typeOid ? devs.filter((d) => tests[keyOf(d.id, typeOid)]) : [];
                    if (tested.length) summary = t('ai.grp.typeFound', { n: tested.filter((d) => sensorFound(tests, d, g.sensor!)).length, m: devs.length });
                  } else if (pickable.some((o) => itemStat(g.module, o.oid))) {
                    summary = t('ai.grp.itemsHas', { n: pickable.filter((o) => (itemStat(g.module, o.oid)?.n ?? 0) > 0).length, m: pickable.length });
                  }
                  return (
                    <div key={g.id} className="rounded-xl border">
                      <div className="flex items-center gap-2 px-3 py-2">
                        <button type="button" className="text-muted-foreground" onClick={() => toggleOpen(g.id)} aria-expanded={isOpen} disabled={g.gap}>
                          {isOpen ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
                        </button>
                        {!g.gap && (
                          <Checkbox
                            checked={nOn > 0 && nOn === pickable.length}
                            disabled={pickable.length > 0 && pickable.every((o) => inUseAll(o.oid))}
                            onCheckedChange={(v) => setOIDs(pickable.filter((o) => !inUseAll(o.oid)).map((o) => o.oid), !!v)}
                          />
                        )}
                        <button type="button" className="min-w-0 flex-1 truncate text-left text-sm font-medium" onClick={() => !g.gap && toggleOpen(g.id)}>{g.label}</button>
                        {g.gap ? (
                          <span className="text-muted-foreground text-xs">{t('ai.grp.memGap')}</span>
                        ) : (
                          <>
                            {summary && <Badge variant="outline">{summary}</Badge>}
                            <Badge variant="outline">{nOn}/{pickable.length}</Badge>
                            <Button size="sm" variant="ghost" disabled={testing != null || !devs.length} onClick={() => void testGroup(g)}>
                              <FlaskConical /> {testing === g.id ? t('ai.grp.testing') : t('ai.grp.test')}
                            </Button>
                          </>
                        )}
                      </div>
                      {isOpen && !g.gap && (
                        <div className="space-y-1.5 border-t px-3 py-2">
                          {g.sensor && <p className="text-muted-foreground text-xs">{t('ai.grp.sharedSensor')}</p>}
                          <div className="grid gap-1.5 md:grid-cols-2">
                            {g.items.map((o) => {
                              const use = inUseCount(o.oid);
                              const all = use.m > 0 && use.n === use.m;
                              const st = itemStat(g.module, o.oid);
                              return (
                                <div key={o.oid} className={`flex items-start gap-2 text-sm ${o.lookup ? 'opacity-60' : ''}`}>
                                  <Checkbox className="mt-0.5" checked={o.lookup ? true : isOn(o.oid)} disabled={!!o.lookup || all} onCheckedChange={(v) => setOIDs([o.oid], !!v)} />
                                  <span className="min-w-0 flex-1">
                                    <span className="flex flex-wrap items-center gap-1 font-medium" title={oidHelp(o)}>
                                      {semName(oidHelp(o), o.name)}
                                      {o.lookup && <Badge variant="outline">{t('cg.lookup')}</Badge>}
                                      {all && <Badge variant="outline" className={okCls}>{t('ai.item.inUse')}</Badge>}
                                      {use.n > 0 && !all && <Badge variant="outline">{t('ai.item.inUsePart', { n: use.n, m: use.m })}</Badge>}
                                      {st && <Badge variant="outline" className={st.n > 0 ? okCls : warnCls}>{t('ai.item.val', { n: st.n, m: st.m })}</Badge>}
                                    </span>
                                    <code className="text-muted-foreground block break-all text-xs">{o.name} · {o.oid}</code>
                                  </span>
                                  {!o.lookup && (
                                    <Button size="sm" variant="ghost" className="flex-none" disabled={testing != null || !devs.length} onClick={() => void testItem(g, o)}>
                                      {testing === o.oid ? '…' : t('ai.item.test')}
                                    </Button>
                                  )}
                                </div>
                              );
                            })}
                          </div>
                        </div>
                      )}
                    </div>
                  );
                })}
              </CardContent>
            </Card>

            {/* ⑤ 生成与 diff 确认 */}
            <Card className="gap-3 py-4">
              <CardHeader><StepTitle n={5} k="ai.step.5" done={!!outcome} tip={t('ai.step5Tip')} /></CardHeader>
              <CardContent className="space-y-2">
                <div className="flex flex-wrap items-center gap-3">
                  <Button disabled={genBusy || missing.length > 0} onClick={() => void runGenerate()}>
                    <Wand2 /> {genBusy ? (progress ?? t('ai.gen.busy')) : t('ai.gen.btn')}
                  </Button>
                  <span className="text-muted-foreground text-xs">{t('ai.gen.count', { a: newOIDs.length, b: selectedOIDs.length - newOIDs.length })}</span>
                </div>
                {missing.length > 0 && <p className="text-muted-foreground text-xs">{t('ai.gen.need', { list: missing.join(sep) })}</p>}
                {defaultSetDevs.length > 0 && <p className="text-xs text-[var(--state-warn-text)]">{t('ai.gen.defaultSetWarn', { list: defaultSetDevs.map((d) => d.name).join(sep) })}</p>}
                {excluded.length > 0 && <p className="text-xs text-[var(--state-warn-text)]">{t('ai.gen.excluded', { list: excluded.join(sep) })}</p>}
              </CardContent>
            </Card>
          </div>

          {/* 常驻：已选摘要 + AI 对话 */}
          <aside className="space-y-4 lg:sticky lg:top-2">
            <Card className="gap-3 py-4">
              <CardHeader><CardTitle className="text-sm">{t('ai.sum.title')}</CardTitle></CardHeader>
              <CardContent className="space-y-1.5 text-sm">
                <SumRow k={t('ai.sum.component')} v={compKey} />
                <SumRow k={t('ai.sum.version')} v={versionObj[engine]?.version ?? (vCount === 0 ? t('ai.sum.zeroLock') : t('ai.sum.none'))} />
                <SumRow k={t('ai.sum.host')} v={carrier?.host_name ?? t('ai.sum.none')} />
                <SumRow k={t('ai.sum.devices')} v={selectedDevices.length ? selectedDevices.map((d) => d.name).join(sep) : t('ai.sum.none')} />
                <SumRow k={t('ai.sum.items')} v={t('ai.gen.count', { a: newOIDs.length, b: selectedOIDs.length - newOIDs.length })} />
              </CardContent>
            </Card>

            <Card className="gap-3 py-4">
              <CardHeader><CardTitle className="text-sm">{t('ai.chat.title')}</CardTitle></CardHeader>
              <CardContent className="space-y-2">
                {chat.length > 0 && (
                  <div className="max-h-64 space-y-1.5 overflow-auto">
                    {chat.map((m, i) => (
                      <div key={i} className={`whitespace-pre-wrap rounded-lg px-2.5 py-1.5 text-xs ${m.role === 'user' ? 'bg-primary/10 ml-6' : m.role === 'err' ? 'bg-[var(--state-warn-bg)] text-[var(--state-warn-text)] mr-6' : 'bg-muted mr-6'}`}>{m.text}</div>
                    ))}
                  </div>
                )}
                <div className="flex gap-2">
                  <textarea
                    rows={2}
                    className="border-input bg-background min-w-0 flex-1 resize-y rounded-md border px-2 py-1.5 text-sm"
                    placeholder={t('ai.chat.ph')}
                    value={chatText}
                    onChange={(e) => setChatText(e.target.value)}
                    onKeyDown={(e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) void sendChat(); }}
                  />
                  <Button size="icon" disabled={chatBusy || !chatText.trim()} onClick={() => void sendChat()} aria-label={t('ai.chat.send')}><Send /></Button>
                </div>
                {chatBusy && <p className="text-muted-foreground text-xs">{t('ai.chat.sending')}</p>}
              </CardContent>
            </Card>
          </aside>
        </div>

        {/* ⑤ 结果同屏三段：配置文件 / 与现行版 diff / 实测结果 */}
        {outcome && (
          <div className="grid gap-4 lg:grid-cols-2">
            <Card className="min-w-0 gap-3 py-4">
              <CardHeader className="flex-row flex-wrap items-center gap-2">
                <CardTitle className="text-sm">{t('ai.res.content')}</CardTitle>
                <code className="text-muted-foreground text-xs">{outcome.result.target?.file_path}</code>
                {outcome.result.version && <Badge variant="outline">{t('ai.res.draft', { no: outcome.result.version.version_no, id: outcome.result.version.id })}</Badge>}
                {!outcome.result.created && <Badge variant="outline">{t('cg.unchanged')}</Badge>}
              </CardHeader>
              <CardContent>
                <pre className="bg-background max-h-[60vh] overflow-auto rounded-lg border p-3 text-xs leading-relaxed">{outcome.result.content}</pre>
              </CardContent>
            </Card>
            <Card className="min-w-0 gap-3 py-4">
              <CardHeader className="flex-row flex-wrap items-center gap-2">
                <CardTitle className="text-sm">{t('ai.res.diff')}</CardTitle>
                <Badge variant="outline" className={dels === 0 ? okCls : warnCls}>+{adds} / −{dels}</Badge>
                <Badge variant="outline" className={dels === 0 ? okCls : warnCls}>{dels === 0 ? t('ai.res.zeroDel') : t('ai.res.delWarn', { n: dels })}</Badge>
                {outcome.before == null && <span className="text-muted-foreground text-xs">{t('ai.res.noActive')}</span>}
                {!outcome.result.created && <span className="text-xs text-[var(--state-warn-text)]">{t('ai.res.diffExisting')}</span>}
              </CardHeader>
              <CardContent className="space-y-2">
                {outcome.diff && (
                  <p className="text-xs">{t('cmgmt.modulesSummary', { a: outcome.diff.added_modules.join(sep) || '—', r: outcome.diff.removed_modules.join(sep) || '—', c: outcome.diff.changed_modules.map((c) => c.module).join(sep) || '—' })}</p>
                )}
                {diffView && (
                  <div className="max-h-[60vh] overflow-auto rounded-lg border font-mono text-xs">
                    {diffView.lines.map((l, i) => (
                      <div key={i} className={l.kind === 'add' ? 'bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]' : l.kind === 'del' ? 'bg-[var(--state-down-bg)] text-[var(--state-down-text)]' : ''}>
                        <span className="inline-block w-4 select-none">{l.kind === 'add' ? '+' : l.kind === 'del' ? '-' : ' '}</span>{l.text}
                      </div>
                    ))}
                    {diffView.truncated && <div className="text-muted-foreground p-1">{t('cmgmt.diffTruncated')}</div>}
                  </div>
                )}
              </CardContent>
            </Card>
          </div>
        )}
        {testRows.length > 0 && (
          <Card className="gap-3 py-4">
            <CardHeader><CardTitle className="text-sm">{t('ai.res.test')}</CardTitle></CardHeader>
            <CardContent>
              <div className="grid gap-1.5 md:grid-cols-2 xl:grid-cols-3">
                {testRows.map(({ d, oid, name, cell }) => (
                  <div key={keyOf(d.id, oid)} className="flex items-start justify-between gap-2 rounded-lg border px-2.5 py-1.5 text-xs">
                    <span className="min-w-0">
                      <span className="block font-medium">{d.name} · {name}</span>
                      <code className="text-muted-foreground block break-all">{oid}</code>
                      {cell.pass && cell.out?.values[0] && <span className="text-muted-foreground block break-all">= {cell.out.values[0].value}</span>}
                      {!cell.pass && <span className="block break-all text-[var(--state-warn-text)]">{cell.error ?? cell.out?.note ?? cell.out?.classification}</span>}
                    </span>
                    <Badge variant="outline" className={cell.pass ? okCls : warnCls}>{cell.pass ? t('ai.res.hasValue') : t('ai.res.noValue')}</Badge>
                  </div>
                ))}
              </div>
            </CardContent>
          </Card>
        )}
      </div>
    </div>
  );
}

function SumRow({ k, v }: { k: string; v: string }) {
  return (
    <div className="flex gap-2">
      <span className="text-muted-foreground w-16 flex-none text-xs">{k}</span>
      <span className="min-w-0 flex-1 break-all">{v}</span>
    </div>
  );
}
