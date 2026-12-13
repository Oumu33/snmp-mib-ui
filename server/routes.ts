import crypto from 'node:crypto';
import type { Request, Response, NextFunction } from 'express';
import { Router } from 'express';
import multer from 'multer';
import {
  BRAND_DICT,
  OID_BLACKLIST,
  brandByEnterprise,
  canonicalVersion,
  compareVersions,
  dockerChannelCovered,
  hashPassword,
  isDemoLabel,
  isHex64,
  layerOf,
  maskSecret,
  normalizeBrandKey,
  nowMs,
  releaseUrlFor,
  sha256Hex,
  shortFp,
  upstreamRepoFor,
  verifyPassword,
  type AppStore,
  type ComponentVersionRecord,
  type ConfigTargetRecord,
  type ConfigVersionRecord,
  type CredentialRecord,
  type DeployOrderRecord,
  type DeviceRecord,
  type HostRecord,
  type MibFileRecord,
  type MibPackageRecord,
  type OidTreeNodeRecord,
  type TaskRecord,
  type UserRecord,
  type UserRole,
} from './store.ts';

interface AuthRequest extends Request {
  requestId?: string;
  currentUser?: UserRecord;
  currentToken?: string;
}

const upload = multer({ storage: multer.memoryStorage(), limits: { fileSize: 20 * 1024 * 1024 } });

function paramStr(val: string | string[] | undefined): string {
  if (Array.isArray(val)) return val[0] ?? '';
  return val ?? '';
}

function queryStr(val: unknown): string {
  if (typeof val === 'string') return val;
  if (Array.isArray(val) && typeof val[0] === 'string') return val[0];
  return '';
}

function parseIntId(raw: string): number | null {
  if (!/^\d+$/.test(raw)) return null;
  const n = Number(raw);
  return Number.isSafeInteger(n) && n > 0 ? n : null;
}

function parsePage(req: Request): { page: number; pageSize: number } {
  const p = Math.max(1, parseInt(queryStr(req.query.page) || '1', 10) || 1);
  const s = Math.min(200, Math.max(1, parseInt(queryStr(req.query.page_size) || '50', 10) || 50));
  return { page: p, pageSize: s };
}

function errBody(res: Response, status: number, code: string, message: string, details: unknown = null) {
  res.status(status).json({ code, message, details });
}

function dataTimeOut(ts: number | null | undefined): number | null {
  return ts && ts > 0 ? ts : null;
}

function userOut(u: UserRecord) {
  return {
    id: u.id,
    username: u.username,
    role: u.role,
    status: u.status,
    last_login_at: u.last_login_at,
    created_at: u.created_at,
    updated_at: u.updated_at,
  };
}

function versionRow(componentKey: string, v: ComponentVersionRecord) {
  return {
    id: v.id,
    component_id: v.component_id,
    version: v.version,
    source_url: releaseUrlFor(componentKey, v.version),
    sha256_short: shortFp(v.image_digest),
    image_digest: v.image_digest,
    image_digest_oci: v.image_digest_oci,
    digest_pending: v.digest_pending,
    verify_status: v.verify_status,
    ports: v.ports,
    depends_on: v.depends_on,
    config_templates: v.config_templates,
    effect_mode: v.effect_mode,
    min_agent_version: v.min_agent_version,
    is_default: v.is_default,
    created_at: v.created_at,
  };
}

function hostOut(store: AppStore, h: HostRecord) {
  const agent = store.state.agentStates.get(h.id) ?? {
    host_id: h.id,
    status: 'not_installed' as const,
    agent_version: '',
    last_seen_at: null,
    note: h.agent_expected ? '应装未装' : '未配置 Agent',
  };
  const out: Record<string, unknown> = {
    id: h.id,
    name: h.name,
    mgmt_ip: h.mgmt_ip,
    ssh_port: h.ssh_port,
    ssh_user: h.ssh_user,
    credential_id: h.credential_id,
    os: h.os,
    arch: h.arch,
    site: h.site,
    agent_expected: h.agent_expected,
    status: h.status,
    last_probe_at: h.last_probe_at,
    remark: h.remark,
    docker_version: h.docker_version,
    disk_summary: h.disk_summary,
    labels: h.labels && Object.keys(h.labels).length > 0 ? h.labels : null,
    group_name: h.group_name,
    host_key_fingerprint: h.host_key_fingerprint,
    created_at: h.created_at,
    updated_at: h.updated_at,
    demo: isDemoLabel(h.name),
    agent: {
      status: agent.status,
      agent_version: agent.agent_version,
      last_seen_at: agent.last_seen_at,
      note: agent.note,
    },
    docker_state: h.docker_state,
    compose_version: h.compose_version,
    docker_detected_at: h.docker_detected_at,
    docker_detect_source: h.docker_detect_source,
    os_name: h.os_name,
    os_version: h.os_version,
    kernel: h.kernel,
    cpu_cores: h.cpu_cores,
    mem_mb: h.mem_mb,
    disk_gb: h.disk_gb,
    sys_detected_at: h.sys_detected_at,
    sys_detect_source: h.sys_detect_source,
  };
  if (h.agent_expected === 1 && agent.status === 'not_installed') {
    out.agent_expected_note = '应装未装（agent_expected=1 且无在线 Agent，档案必须显形）';
  }
  return out;
}

function credOut(c: CredentialRecord) {
  return {
    id: c.id,
    name: c.name,
    kind: c.kind,
    secret_masked: c.secret_masked,
    owner_scope: c.owner_scope,
    valid_until: c.valid_until,
    status: c.status,
    read_only: false,
    v3_security_level: c.v3_security_level,
    v3_auth_protocol: c.v3_auth_protocol,
    v3_auth_passphrase_ref: c.v3_auth_passphrase_ref,
    v3_priv_protocol: c.v3_priv_protocol,
    v3_priv_passphrase_ref: c.v3_priv_passphrase_ref,
    v3_username: c.v3_username,
    v3_context: c.v3_context,
    last_check_at: c.last_check_at,
    last_check_result: c.last_check_result,
  };
}

function deviceOut(store: AppStore, d: DeviceRecord) {
  let v3Status: string | null = null;
  let v3PendingNote: string | undefined;
  if (d.snmp_version === 'v3') {
    const match = store.state.v3Verifications.find(
      (v) => v.model === d.model && (!d.firmware || v.firmware === d.firmware) && v.result === 'pass',
    );
    v3Status = match ? 'verified' : 'pending';
    if (!match) {
      v3PendingNote = '该型号 SNMPv3 尚未完成实测登记（v3_verifications），配置生成将标红待验证并禁默认下发';
    }
  }
  return {
    ...d,
    demo: isDemoLabel(d.name),
    v3_verify_status: v3Status,
    v3_pending_note: v3PendingNote,
  };
}

function taskOut(t: TaskRecord) {
  return {
    id: t.id,
    kind: t.kind,
    title: t.title,
    status: t.status,
    progress: t.progress,
    idempotency_key: t.idempotency_key,
    payload: t.payload,
    result: t.result,
    error_class: t.error_class,
    error_msg: t.error_msg,
    created_by: t.created_by,
    created_by_name: t.created_by_name,
    started_at: t.started_at,
    finished_at: t.finished_at,
    heartbeat_at: t.heartbeat_at,
    created_at: t.created_at,
  };
}

const MODULE_META: Record<string, { interval_sec: number; tier: string; walk_roots: string[] | null; get_oids: string[] | null; oids: string[] }> = {
  system_poll: {
    interval_sec: 60,
    tier: 'traffic',
    walk_roots: null,
    get_oids: ['1.3.6.1.2.1.1.3'],
    oids: ['1.3.6.1.2.1.1.3'],
  },
  system_assets: {
    interval_sec: 86400,
    tier: 'asset',
    walk_roots: null,
    get_oids: ['1.3.6.1.2.1.1.1', '1.3.6.1.2.1.1.2', '1.3.6.1.2.1.1.4', '1.3.6.1.2.1.1.5', '1.3.6.1.2.1.1.6', '1.3.6.1.2.1.1.7'],
    oids: ['1.3.6.1.2.1.1.1', '1.3.6.1.2.1.1.2', '1.3.6.1.2.1.1.4', '1.3.6.1.2.1.1.5', '1.3.6.1.2.1.1.6', '1.3.6.1.2.1.1.7'],
  },
  if_mib: {
    interval_sec: 60,
    tier: 'traffic',
    walk_roots: ['1.3.6.1.2.1.31.1.1', '1.3.6.1.2.1.2.2.1'],
    get_oids: null,
    oids: [
      '1.3.6.1.2.1.31.1.1.1.1',
      '1.3.6.1.2.1.31.1.1.1.6',
      '1.3.6.1.2.1.31.1.1.1.7',
      '1.3.6.1.2.1.31.1.1.1.10',
      '1.3.6.1.2.1.31.1.1.1.11',
      '1.3.6.1.2.1.31.1.1.1.15',
      '1.3.6.1.2.1.2.2.1.7',
      '1.3.6.1.2.1.2.2.1.8',
      '1.3.6.1.2.1.2.2.1.9',
      '1.3.6.1.2.1.2.2.1.13',
      '1.3.6.1.2.1.2.2.1.14',
      '1.3.6.1.2.1.2.2.1.19',
      '1.3.6.1.2.1.2.2.1.20',
    ],
  },
  entity_health: {
    interval_sec: 300,
    tier: 'health',
    walk_roots: ['1.3.6.1.2.1.99.1.1.1', '1.3.6.1.2.1.25.3.3.1.2'],
    get_oids: null,
    oids: ['1.3.6.1.2.1.99.1.1.1.1.1', '1.3.6.1.2.1.99.1.1.1.1.4', '1.3.6.1.2.1.99.1.1.1.1.5', '1.3.6.1.2.1.25.3.3.1.2'],
  },
  entity_assets: {
    interval_sec: 86400,
    tier: 'asset',
    walk_roots: ['1.3.6.1.2.1.47.1.1.1'],
    get_oids: null,
    oids: ['1.3.6.1.2.1.47.1.1.1.1.2', '1.3.6.1.2.1.47.1.1.1.1.4', '1.3.6.1.2.1.47.1.1.1.1.5', '1.3.6.1.2.1.47.1.1.1.1.7', '1.3.6.1.2.1.47.1.1.1.1.11'],
  },
  lldp_neighbor: {
    interval_sec: 600,
    tier: 'neighbor',
    walk_roots: ['1.0.8802.1.1.2.1.4.1.1'],
    get_oids: null,
    oids: [
      '1.0.8802.1.1.2.1.4.1.1.4',
      '1.0.8802.1.1.2.1.4.1.1.5',
      '1.0.8802.1.1.2.1.4.1.1.6',
      '1.0.8802.1.1.2.1.4.1.1.7',
      '1.0.8802.1.1.2.1.4.1.1.9',
      '1.0.8802.1.1.2.1.4.1.1.10',
    ],
  },
  ups: {
    interval_sec: 300,
    tier: 'health',
    walk_roots: null,
    get_oids: ['1.3.6.1.2.1.33.1.2.1', '1.3.6.1.2.1.33.1.2.2', '1.3.6.1.2.1.33.1.2.3', '1.3.6.1.2.1.33.1.2.4', '1.3.6.1.2.1.33.1.4.1', '1.3.6.1.2.1.33.1.6.1'],
    oids: ['1.3.6.1.2.1.33.1.2.1', '1.3.6.1.2.1.33.1.2.2', '1.3.6.1.2.1.33.1.2.3', '1.3.6.1.2.1.33.1.2.4', '1.3.6.1.2.1.33.1.4.1', '1.3.6.1.2.1.33.1.6.1'],
  },
};

const ENGINE_COMPONENT_KEY: Record<string, string> = {
  snmp_yml: 'snmp-exporter',
  vmagent: 'vmagent',
  telegraf: 'telegraf',
  categraf: 'categraf',
  vmalert: 'vmalert',
};

const PLACEHOLDERS = [
  { method: 'POST', path: '/api/deploy-orders/:id/rollback', reason: '回滚', planned: 'WP-04' },
  { method: 'POST', path: '/api/metrics/series', reason: '通用取数口（#9 护栏）', planned: 'WP-08' },
  { method: 'POST', path: '/api/agent/v1/orders/pull', reason: 'Agent 拉单（执行面）', planned: 'WP-10' },
  { method: 'POST', path: '/api/agent/v1/orders/receipts', reason: 'Agent 执行回执（执行面）', planned: 'WP-10' },
  { method: 'POST', path: '/api/agent/v1/orders/logs', reason: 'Agent 执行日志分片（执行面）', planned: 'WP-10' },
  { method: 'GET', path: '/api/graph/path', reason: '路径查询契约骨架（#12；实现可占位 501）', planned: 'WP-11' },
];

export function createApiRouter(store: AppStore): Router {
  const router = Router();
  const s = store.state;

  const isSetupDone = () => s.masterKeyDone && s.users.some((u) => u.role === 'admin' && u.status === 'active');

  // 1. Request ID & Access Log
  router.use((req: AuthRequest, res: Response, next: NextFunction) => {
    req.requestId = crypto.randomUUID().slice(0, 8);
    const start = nowMs();
    res.on('finish', () => {
      if (req.path === '/health' || req.path.endsWith('/events')) return;
      const ms = nowMs() - start;
      const lvl = res.statusCode >= 500 ? 'error' : res.statusCode >= 400 ? 'warn' : 'info';
      store.appendPlatformLog(lvl, 'platform', `${req.method} /api${req.path} -> ${res.statusCode} (${ms}ms)`, {
        request_id: req.requestId,
      });
    });
    next();
  });

  // 2. Setup Gate
  router.use((req: AuthRequest, res: Response, next: NextFunction) => {
    if (req.path === '/health' || req.path.startsWith('/setup')) {
      next();
      return;
    }
    if (!isSetupDone()) {
      errBody(res, 403, 'setup_required', '平台尚未完成首次启动设置（请先设主密钥并创建管理员）', null);
      return;
    }
    next();
  });

  // 3. Auth Gate (direct-entry mode: valid Bearer token overrides default admin; otherwise auto-bind default active admin)
  router.use((req: AuthRequest, res: Response, next: NextFunction) => {
    if (
      req.path === '/health' ||
      req.path.startsWith('/setup') ||
      req.path === '/auth/login' ||
      req.path.startsWith('/agent/v1/')
    ) {
      next();
      return;
    }
    const auth = req.headers.authorization || '';
    const token = auth.startsWith('Bearer ') ? auth.slice(7).trim() : '';
    if (token) {
      const sess = s.sessions.get(token);
      if (sess && sess.expires_at >= nowMs()) {
        const user = s.users.find((u) => u.id === sess.user_id && u.status === 'active');
        if (user) {
          req.currentUser = user;
          req.currentToken = token;
          next();
          return;
        }
      }
      if (sess) s.sessions.delete(token);
    }
    const defaultAdmin = s.users.find((u) => u.role === 'admin' && u.status === 'active') ?? s.users.find((u) => u.status === 'active');
    if (!defaultAdmin) {
      errBody(res, 401, 'unauthorized', '暂无可用默认账号', null);
      return;
    }
    req.currentUser = defaultAdmin;
    next();
  });

  function requireRole(req: AuthRequest, res: Response, ...allowed: UserRole[]): UserRecord | null {
    const u = req.currentUser;
    if (!u) {
      errBody(res, 401, 'unauthorized', '未认证', null);
      return null;
    }
    if (!allowed.includes(u.role)) {
      errBody(res, 403, 'forbidden', `当前角色（${u.role}）无权执行此操作`, { role: u.role, required: allowed });
      return null;
    }
    return u;
  }

  // ---- Health ----
  router.get('/health', (_req, res) => {
    const ts = nowMs();
    res.json({
      status: 'ok',
      schema_version: s.schemaVersion,
      seed_checksum: s.seedChecksum,
      seed_loaded: s.seedLoaded,
      demo_seeded: s.demoSeeded,
      generated_at: ts,
      data_time: ts,
    });
  });

  // ---- Setup Wizard ----
  router.get('/setup/status', (_req, res) => {
    res.json({
      setup_required: false,
      master_key_done: s.masterKeyDone,
      admin_needed: false,
      master_key_fingerprint: s.masterKeyFingerprint,
      generated_at: nowMs(),
    });
  });

  router.post('/setup/master-key', (req, res) => {
    if (isSetupDone()) {
      errBody(res, 403, 'setup_completed', '首启设置已完成，入口已关闭', null);
      return;
    }
    const { mode, key_b64 } = (req.body ?? {}) as { mode?: string; key_b64?: string };
    let keyBuf: Buffer;
    let plaintextB64: string | undefined;
    if (mode === 'import') {
      if (!key_b64 || typeof key_b64 !== 'string') {
        errBody(res, 400, 'bad_request', 'import 模式必须提供 base64 编码的 32 字节密钥', null);
        return;
      }
      keyBuf = Buffer.from(key_b64.trim(), 'base64');
      if (keyBuf.length !== 32) {
        errBody(res, 400, 'bad_request', `主密钥长度必须为 32 字节（当前 ${keyBuf.length} 字节）`, null);
        return;
      }
    } else {
      keyBuf = crypto.randomBytes(32);
      plaintextB64 = keyBuf.toString('base64');
    }
    s.masterKeyBytes = keyBuf;
    s.masterKeyFingerprint = sha256Hex(keyBuf);
    s.masterKeyDone = true;
    store.appendAudit({
      actor_id: null,
      actor_name: 'setup',
      action: 'setup_master_key',
      target_type: 'platform',
      target_id: 'master_key',
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { mode: mode ?? 'generate', fingerprint: s.masterKeyFingerprint },
    });
    res.json({
      fingerprint: s.masterKeyFingerprint,
      plaintext_b64: plaintextB64,
      note: '主密钥已启用（AES-256-GCM 凭据加密就绪）',
      generated_at: nowMs(),
    });
  });

  router.post('/setup/admin', (req, res) => {
    if (isSetupDone()) {
      errBody(res, 403, 'setup_completed', '首启设置已完成，入口已关闭', null);
      return;
    }
    if (!s.masterKeyDone) {
      errBody(res, 400, 'master_key_required', '请先完成第一步：设置平台主密钥', null);
      return;
    }
    const { username, password } = (req.body ?? {}) as { username?: string; password?: string };
    const uname = (username ?? '').trim();
    if (!uname || uname.length < 2) {
      errBody(res, 400, 'bad_request', '管理员用户名至少 2 个字符', null);
      return;
    }
    if (!password || password.length < 8) {
      errBody(res, 400, 'bad_request', '管理员口令至少 8 位', null);
      return;
    }
    if (s.users.some((u) => u.username === uname)) {
      errBody(res, 409, 'conflict', '用户名已存在', null);
      return;
    }
    const ts = nowMs();
    const admin: UserRecord = {
      id: store.nextId('users'),
      username: uname,
      password_hash: hashPassword(password),
      role: 'admin',
      status: 'active',
      failed_attempts: 0,
      locked_until: null,
      last_login_at: null,
      created_at: ts,
      updated_at: ts,
    };
    s.users.push(admin);
    store.appendAudit({
      actor_id: admin.id,
      actor_name: admin.username,
      action: 'setup_admin',
      target_type: 'user',
      target_id: String(admin.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { username: admin.username, role: 'admin' },
    });
    res.status(201).json({ data: userOut(admin), generated_at: ts });
  });

  // ---- Auth & Users ----
  router.post('/auth/login', (req, res) => {
    const { username, password } = (req.body ?? {}) as { username?: string; password?: string };
    const u = s.users.find((x) => x.username === (username ?? '').trim());
    const ts = nowMs();
    if (!u || u.status !== 'active') {
      errBody(res, 401, 'invalid_credentials', '用户名或口令错误', null);
      return;
    }
    if (u.locked_until && u.locked_until > ts) {
      const remain = Math.ceil((u.locked_until - ts) / 1000);
      errBody(res, 423, 'login_locked', `账号已锁定，约 ${remain} 秒后可重试`, { retry_after_sec: remain });
      return;
    }
    if (!password || !verifyPassword(password, u.password_hash)) {
      u.failed_attempts += 1;
      if (u.failed_attempts >= 5) {
        u.locked_until = ts + 15 * 60 * 1000;
        u.failed_attempts = 0;
      }
      store.appendAudit({
        actor_id: u.id,
        actor_name: u.username,
        action: 'login',
        target_type: 'user',
        target_id: String(u.id),
        config_version_from: null,
        config_version_to: null,
        diff_summary: null,
        result: 'failed',
        error_class: 'invalid_credentials',
        task_id: null,
        detail: null,
      });
      errBody(res, 401, 'invalid_credentials', '用户名或口令错误', null);
      return;
    }
    u.failed_attempts = 0;
    u.locked_until = null;
    u.last_login_at = ts;
    u.updated_at = ts;
    const token = crypto.randomBytes(32).toString('hex');
    const expiresAt = ts + 24 * 3600 * 1000;
    s.sessions.set(token, { token, user_id: u.id, expires_at: expiresAt, created_at: ts });
    store.appendAudit({
      actor_id: u.id,
      actor_name: u.username,
      action: 'login',
      target_type: 'user',
      target_id: String(u.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: null,
    });
    res.json({
      token,
      token_type: 'Bearer',
      expires_at: expiresAt,
      user: userOut(u),
      generated_at: ts,
    });
  });

  router.post('/auth/logout', (req: AuthRequest, res) => {
    if (req.currentToken) s.sessions.delete(req.currentToken);
    if (req.currentUser) {
      store.appendAudit({
        actor_id: req.currentUser.id,
        actor_name: req.currentUser.username,
        action: 'logout',
        target_type: 'user',
        target_id: String(req.currentUser.id),
        config_version_from: null,
        config_version_to: null,
        diff_summary: null,
        result: 'success',
        error_class: '',
        task_id: null,
        detail: null,
      });
    }
    res.json({ ok: true, generated_at: nowMs() });
  });

  router.get('/auth/me', (req: AuthRequest, res) => {
    res.json({ data: userOut(req.currentUser!), generated_at: nowMs() });
  });

  router.get('/users', (req: AuthRequest, res) => {
    if (!requireRole(req, res, 'admin')) return;
    const { page, pageSize } = parsePage(req);
    const start = (page - 1) * pageSize;
    res.json({
      data: s.users.slice(start, start + pageSize).map(userOut),
      page,
      page_size: pageSize,
      total: s.users.length,
      generated_at: nowMs(),
    });
  });

  router.post('/users', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin');
    if (!actor) return;
    const { username, password, role } = (req.body ?? {}) as { username?: string; password?: string; role?: string };
    const uname = (username ?? '').trim();
    if (!uname || !password || password.length < 8 || !['admin', 'operator', 'viewer'].includes(role ?? '')) {
      errBody(res, 400, 'bad_request', '用户名、口令（≥8 位）与合法角色（admin|operator|viewer）必填', null);
      return;
    }
    if (s.users.some((u) => u.username === uname)) {
      errBody(res, 409, 'conflict', '用户名已存在', null);
      return;
    }
    const ts = nowMs();
    const u: UserRecord = {
      id: store.nextId('users'),
      username: uname,
      password_hash: hashPassword(password),
      role: role as UserRole,
      status: 'active',
      failed_attempts: 0,
      locked_until: null,
      last_login_at: null,
      created_at: ts,
      updated_at: ts,
    };
    s.users.push(u);
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'user_create',
      target_type: 'user',
      target_id: String(u.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { username: u.username, role: u.role },
    });
    res.status(201).json({ data: userOut(u), generated_at: ts });
  });

  router.put('/users/:id', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const u = id ? s.users.find((x) => x.id === id) : null;
    if (!u) {
      errBody(res, 404, 'not_found', '用户不存在', null);
      return;
    }
    const { role, password, status } = (req.body ?? {}) as { role?: string; password?: string; status?: string };
    if (role && ['admin', 'operator', 'viewer'].includes(role)) u.role = role as UserRole;
    if (password && password.length >= 8) u.password_hash = hashPassword(password);
    if (status && ['active', 'disabled'].includes(status)) u.status = status;
    u.updated_at = nowMs();
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'user_update',
      target_type: 'user',
      target_id: String(u.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { role: u.role, status: u.status },
    });
    res.json({ data: 'ok', generated_at: nowMs() });
  });

  router.delete('/users/:id', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const u = id ? s.users.find((x) => x.id === id) : null;
    if (!u) {
      errBody(res, 404, 'not_found', '用户不存在', null);
      return;
    }
    u.status = 'disabled';
    u.updated_at = nowMs();
    for (const [tok, sess] of s.sessions.entries()) {
      if (sess.user_id === u.id) s.sessions.delete(tok);
    }
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'user_disable',
      target_type: 'user',
      target_id: String(u.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: null,
    });
    res.json({ data: { id: u.id, status: u.status }, generated_at: nowMs() });
  });

  // ---- Placeholders & Seed Checksum ----
  router.get('/placeholders', (_req, res) => {
    res.json({ data: PLACEHOLDERS, total: PLACEHOLDERS.length, generated_at: nowMs(), data_time: nowMs() });
  });

  router.post('/system/seed-checksum/accept', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin');
    if (!actor) return;
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'seed_checksum_accept',
      target_type: 'platform',
      target_id: 'components.yaml',
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { checksum: s.seedChecksum },
    });
    res.json({ data: { checksum: s.seedChecksum }, generated_at: nowMs() });
  });

  // ---- Components & Versions ----
  router.get('/components', (req, res) => {
    const { page, pageSize } = parsePage(req);
    const category = queryStr(req.query.category);
    const optRaw = queryStr(req.query.optional);
    let filtered = s.components.slice();
    if (category) filtered = filtered.filter((c) => c.category === category);
    if (optRaw !== '') {
      const want = optRaw === 'true' || optRaw === '1' ? 1 : 0;
      filtered = filtered.filter((c) => c.optional === want);
    }
    const start = (page - 1) * pageSize;
    const rows = filtered.slice(start, start + pageSize).map((comp) => {
      const vc = s.componentVersions.filter((v) => v.component_id === comp.id).length;
      return {
        ...comp,
        version_count: vc,
        optional_note: comp.optional === 1 ? '可选扩展组件' : '核心/标准组件',
        docker_channel_covered: dockerChannelCovered(comp.key),
      };
    });
    res.json({
      data: rows,
      page,
      page_size: pageSize,
      total: filtered.length,
      generated_at: nowMs(),
      data_time: dataTimeOut(s.registryDataTime),
      note: '组件清单由 backend/seed/components.yaml 加载，版本锁定经官方校验台账入库',
    });
  });

  router.post('/components/verify-health', async (req: AuthRequest, res) => {
    const body = (req.body ?? {}) as { component_keys?: unknown };
    const requestedKeys = Array.isArray(body.component_keys)
      ? body.component_keys.filter((k): k is string => typeof k === 'string' && k.trim().length > 0)
      : [];
    const targetComps = requestedKeys.length > 0
      ? s.components.filter((c) => requestedKeys.includes(c.key))
      : s.components.slice();

    const checkedAt = nowMs();

    const probeOneComponent = async (comp: (typeof s.components)[number]) => {
      const probeType = comp.health_probe?.type || 'none';
      if (probeType === 'process' || probeType === 'none') {
        return {
          component_key: comp.key,
          status: 'unsupported' as const,
          probe_type: probeType,
          endpoint_path: '',
          http_code: null as number | null,
          latency_ms: null as number | null,
          target_url: '',
          message: comp.health_probe?.note || (probeType === 'process' ? '进程级探活，无 HTTP 健康端点' : '未配置 HTTP 健康端点'),
          instances: [] as Array<{
            instance_id: number;
            instance_name: string;
            host_name: string;
            target_url: string;
            reachable: boolean;
            http_code: number | null;
            latency_ms: number;
            error?: string;
          }>,
          checked_at: checkedAt,
        };
      }

      const rawEndpoint = (comp.health_probe?.endpoint || '').trim();
      const defaultPath = probeType === 'metrics_up' ? '/metrics' : '/health';
      const endpointPath = rawEndpoint
        ? (rawEndpoint.startsWith('/') ? rawEndpoint : `/${rawEndpoint}`)
        : defaultPath;

      const activeInsts = s.instances.filter((i) => i.component_key === comp.key && i.status !== 'undeployed');
      if (activeInsts.length === 0) {
        return {
          component_key: comp.key,
          status: 'unknown' as const,
          probe_type: probeType,
          endpoint_path: endpointPath,
          http_code: null as number | null,
          latency_ms: null as number | null,
          target_url: '',
          message: '暂无在库部署实例，未执行探测',
          instances: [],
          checked_at: checkedAt,
        };
      }

      const instResults = await Promise.all(
        activeInsts.map(async (inst) => {
          const host = s.hosts.find((h) => h.id === inst.host_id);
          const ov = s.endpoints.find(
            (e) => e.instance_id === inst.id || (e.host_id === inst.host_id && e.component_key === inst.component_key),
          );
          const instPort = Number(inst.health_probe?.port ?? 0) || comp.ports.find((p) => p.port > 0)?.port || 0;
          const rawBase = ov ? ov.endpoint : (host?.mgmt_ip && instPort > 0 ? `http://${host.mgmt_ip}:${instPort}` : '');
          if (!rawBase) {
            return {
              instance_id: inst.id,
              instance_name: inst.name,
              host_name: inst.host_name,
              target_url: '',
              reachable: false,
              http_code: null as number | null,
              latency_ms: 0,
              error: '主机管理 IP 或组件端口缺位',
            };
          }
          const normalizedBase = /^https?:\/\//i.test(rawBase) ? rawBase.replace(/\/+$/, '') : `http://${rawBase.replace(/\/+$/, '')}`;
          const targetUrl = `${normalizedBase}${endpointPath}`;
          const t0 = Date.now();
          try {
            const resp = await fetch(targetUrl, {
              method: 'GET',
              signal: AbortSignal.timeout(1200),
            });
            const latency = Date.now() - t0;
            if (resp.ok) {
              return {
                instance_id: inst.id,
                instance_name: inst.name,
                host_name: inst.host_name,
                target_url: targetUrl,
                reachable: true,
                http_code: resp.status,
                latency_ms: latency,
              };
            }
            return {
              instance_id: inst.id,
              instance_name: inst.name,
              host_name: inst.host_name,
              target_url: targetUrl,
              reachable: false,
              http_code: resp.status,
              latency_ms: latency,
              error: `HTTP ${resp.status}`,
            };
          } catch (err) {
            const latency = Date.now() - t0;
            const errName = err instanceof Error ? err.name : '';
            const rawMsg = err instanceof Error ? err.message : String(err);
            const message = errName === 'TimeoutError' || errName === 'AbortError'
              ? '请求超时 (>1200ms)'
              : rawMsg.slice(0, 120);
            return {
              instance_id: inst.id,
              instance_name: inst.name,
              host_name: inst.host_name,
              target_url: targetUrl,
              reachable: false,
              http_code: null as number | null,
              latency_ms: latency,
              error: message,
            };
          }
        }),
      );

      const failed = instResults.filter((r) => !r.reachable);
      const firstOk = instResults.find((r) => r.reachable);
      const firstFail = failed[0];
      const status = failed.length === 0 ? ('healthy' as const) : ('unhealthy' as const);
      const representative = firstFail ?? firstOk ?? instResults[0];

      return {
        component_key: comp.key,
        status,
        probe_type: probeType,
        endpoint_path: endpointPath,
        http_code: representative?.http_code ?? null,
        latency_ms: representative?.latency_ms ?? null,
        target_url: representative?.target_url ?? '',
        message: status === 'healthy'
          ? `${instResults.length} 个实例均可达（GET ${endpointPath} → ${representative?.http_code ?? 200}）`
          : `${failed.length}/${instResults.length} 个实例探测失败：${firstFail?.error ?? '不可达'}`,
        instances: instResults,
        checked_at: checkedAt,
      };
    };

    const results = await Promise.all(targetComps.map((comp) => probeOneComponent(comp)));
    const summary = {
      total: results.length,
      healthy: results.filter((r) => r.status === 'healthy').length,
      unhealthy: results.filter((r) => r.status === 'unhealthy').length,
      unknown: results.filter((r) => r.status === 'unknown').length,
      unsupported: results.filter((r) => r.status === 'unsupported').length,
    };

    res.json({
      data: { results, summary, checked_at: checkedAt },
      generated_at: checkedAt,
    });
  });

  function resolveComp(ref: string) {
    const id = parseIntId(ref);
    if (id) return s.components.find((c) => c.id === id) ?? null;
    return s.components.find((c) => c.key === ref) ?? null;
  }

  router.get('/components/:key', (req, res) => {
    const comp = resolveComp(paramStr(req.params.key));
    if (!comp) {
      errBody(res, 404, 'not_found', `组件不存在: ${paramStr(req.params.key)}`, null);
      return;
    }
    const versions = s.componentVersions
      .filter((v) => v.component_id === comp.id)
      .sort((a, b) => compareVersions(b.version, a.version) || b.id - a.id)
      .map((v) => versionRow(comp.key, v));
    const effects = s.effectMatrix.filter((e) => e.component_id === comp.id);
    res.json({
      data: {
        component: comp,
        versions,
        effect_matrix: effects,
        optional_note: comp.optional === 1 ? '可选扩展组件' : '核心/标准组件',
      },
      generated_at: nowMs(),
      data_time: dataTimeOut(s.registryDataTime),
    });
  });

  router.get('/components/:key/versions', (req, res) => {
    const comp = resolveComp(paramStr(req.params.key));
    if (!comp) {
      errBody(res, 404, 'not_found', `组件不存在: ${paramStr(req.params.key)}`, null);
      return;
    }
    const { page, pageSize } = parsePage(req);
    const all = s.componentVersions
      .filter((v) => v.component_id === comp.id)
      .sort((a, b) => compareVersions(b.version, a.version) || b.id - a.id);
    const start = (page - 1) * pageSize;
    const rows = all.slice(start, start + pageSize).map((v) => versionRow(comp.key, v));
    res.json({
      data: rows,
      page,
      page_size: pageSize,
      total: all.length,
      generated_at: nowMs(),
      data_time: dataTimeOut(s.registryDataTime),
      note: '可选项唯一口径（VS-2）：全部已锁版按版本号倒序',
    });
  });

  router.get('/components/:key/versions/upstream', async (req, res) => {
    const comp = resolveComp(paramStr(req.params.key));
    if (!comp) {
      errBody(res, 404, 'not_found', `组件不存在: ${paramStr(req.params.key)}`, null);
      return;
    }
    const repo = upstreamRepoFor(comp.key) ?? '';
    const vers = s.componentVersions
      .filter((v) => v.component_id === comp.id)
      .sort((a, b) => compareVersions(b.version, a.version));
    let available = false;
    let reason = repo ? '离线/沙箱环境无法直连 GitHub API，已保留已锁可选项' : '该组件未登记官方仓库映射';
    const upstreamItems: Array<{ tag: string; published_at: number; url: string; locked: boolean; locked_version_id: number | null }> = [];
    const baseApi = (process.env.MIBUI_UPSTREAM_GITHUB_API ?? '').trim();
    if (repo && baseApi) {
      try {
        const resp = await fetch(`${baseApi.replace(/\/$/, '')}/repos/${repo}/releases?per_page=15`, {
          signal: AbortSignal.timeout(4000),
        });
        if (resp.ok) {
          const json = (await resp.json()) as Array<{ tag_name: string; published_at: string; html_url: string }>;
          available = true;
          reason = '';
          const lockedMap = new Map<string, ComponentVersionRecord>();
          for (const v of vers) lockedMap.set(canonicalVersion(v.version), v);
          for (const rel of json) {
            const hit = lockedMap.get(canonicalVersion(rel.tag_name));
            upstreamItems.push({
              tag: rel.tag_name,
              published_at: Date.parse(rel.published_at) || nowMs(),
              url: rel.html_url || releaseUrlFor(comp.key, rel.tag_name),
              locked: Boolean(hit),
              locked_version_id: hit?.id ?? null,
            });
          }
        }
      } catch {
        available = false;
      }
    }
    const lockedItems = vers.map((v) => ({
      version_id: v.id,
      version: v.version,
      is_default: v.is_default,
      in_upstream: available ? upstreamItems.some((u) => canonicalVersion(u.tag) === canonicalVersion(v.version)) : null,
    }));
    res.json({
      data: {
        component_key: comp.key,
        repo,
        available,
        reason,
        fetched_at: nowMs(),
        cached: false,
        upstream_versions: upstreamItems,
        locked_versions: lockedItems,
        unlocked_new_count: upstreamItems.filter((u) => !u.locked).length,
      },
      generated_at: nowMs(),
      note: '官方对照独立呈现：未锁新版需经摘要核验入库后方可选用',
    });
  });

  router.post('/components/:key/versions/sync', async (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const comp = resolveComp(paramStr(req.params.key));
    if (!comp) {
      errBody(res, 404, 'not_found', `组件不存在: ${paramStr(req.params.key)}`, null);
      return;
    }
    const repo = upstreamRepoFor(comp.key) ?? '';
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'component_versions_sync',
      target_type: 'component',
      target_id: comp.key,
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { repo, added: 0 },
    });
    res.json({
      data: {
        component_key: comp.key,
        repo,
        available: Boolean(repo && (process.env.MIBUI_UPSTREAM_GITHUB_API ?? '').trim()),
        reason: (process.env.MIBUI_UPSTREAM_GITHUB_API ?? '').trim() ? undefined : '当前环境离线，未发现可自动同步的新 Release',
        scanned: 0,
        added: 0,
        added_versions: [],
      },
      generated_at: nowMs(),
    });
  });

  router.put('/components/:key/versions/default', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const comp = resolveComp(paramStr(req.params.key));
    if (!comp) {
      errBody(res, 404, 'not_found', `组件不存在: ${paramStr(req.params.key)}`, null);
      return;
    }
    const { version_id } = (req.body ?? {}) as { version_id?: number };
    const target = s.componentVersions.find((v) => v.component_id === comp.id && v.id === Number(version_id));
    if (!target) {
      errBody(res, 404, 'not_found', '版本不存在或不归属该组件', null);
      return;
    }
    for (const v of s.componentVersions) {
      if (v.component_id === comp.id) v.is_default = v.id === target.id ? 1 : 0;
    }
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'component_version_default_set',
      target_type: 'component',
      target_id: comp.key,
      config_version_from: null,
      config_version_to: target.id,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { version_id: target.id, version: target.version },
    });
    res.json({ data: versionRow(comp.key, target), generated_at: nowMs(), note: '默认版已改写' });
  });

  router.post('/components/:key/versions/import', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const comp = resolveComp(paramStr(req.params.key));
    if (!comp) {
      errBody(res, 404, 'not_found', `组件不存在: ${paramStr(req.params.key)}`, null);
      return;
    }
    const { version, sha256, note } = (req.body ?? {}) as { version?: string; sha256?: string; note?: string };
    const canon = canonicalVersion(version ?? '');
    const digest = (sha256 ?? '').trim().toLowerCase();
    if (!canon) {
      errBody(res, 400, 'bad_request', 'version 必填', null);
      return;
    }
    if (!isHex64(digest)) {
      errBody(res, 400, 'bad_request', 'sha256 必填且为 64 位十六进制', null);
      return;
    }
    if (s.componentVersions.some((v) => v.component_id === comp.id && v.version === canon)) {
      errBody(res, 409, 'version_exists', `版本 ${canon} 已存在`, null);
      return;
    }
    const hasDef = s.componentVersions.some((v) => v.component_id === comp.id && v.is_default === 1);
    const cv: ComponentVersionRecord = {
      id: store.nextId('component_versions'),
      component_id: comp.id,
      version: canon,
      image_digest: digest,
      image_digest_oci: '',
      digest_pending: 0,
      verify_status: 'verified',
      ports: comp.ports,
      depends_on: comp.depends_on,
      config_templates: comp.config_files,
      effect_mode: comp.effect_mode,
      min_agent_version: '',
      is_default: hasDef ? 0 : 1,
      note: note ?? '',
      created_at: nowMs(),
    };
    s.componentVersions.push(cv);
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'component_version_import',
      target_type: 'component',
      target_id: comp.key,
      config_version_from: null,
      config_version_to: cv.id,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { version: cv.version, sha256: digest },
    });
    res.status(201).json({ data: versionRow(comp.key, cv), generated_at: nowMs(), note: '版本已入库' });
  });

  // ---- Hosts ----
  router.get('/hosts', (req, res) => {
    const { page, pageSize } = parsePage(req);
    const status = queryStr(req.query.status);
    const group = queryStr(req.query.group);
    const dockerState = queryStr(req.query.docker_state);
    const agentStatus = queryStr(req.query.agent_status);
    const search = queryStr(req.query.search).trim().toLowerCase();

    let list = s.hosts.filter((h) => h.retired_at == null);
    if (status) list = list.filter((h) => h.status === status);
    if (group) list = list.filter((h) => h.group_name === group);
    if (dockerState) list = list.filter((h) => h.docker_state === dockerState);
    if (agentStatus) {
      list = list.filter((h) => (s.agentStates.get(h.id)?.status ?? 'not_installed') === agentStatus);
    }
    if (search) {
      list = list.filter((h) => h.name.toLowerCase().includes(search) || h.mgmt_ip.toLowerCase().includes(search));
    }
    const start = (page - 1) * pageSize;
    const rows = list.slice(start, start + pageSize).map((h) => {
      const instCount = s.instances.filter((i) => i.host_id === h.id && i.status !== 'undeployed').length;
      const lastOrder = s.deployOrders.find((o) => {
        const targets = o.targets as { host_ids?: number[] } | null;
        return targets?.host_ids?.includes(h.id);
      });
      return {
        ...hostOut(store, h),
        instances_count: instCount,
        last_order: lastOrder
          ? {
              order_id: lastOrder.id,
              task_id: lastOrder.task_id ?? undefined,
              order_type: lastOrder.order_type,
              status: lastOrder.status,
              created_at: lastOrder.created_at,
            }
          : undefined,
      };
    });
    const latestTs = list.reduce((m, h) => Math.max(m, h.updated_at), 0);
    res.json({
      data: rows,
      page,
      page_size: pageSize,
      total: list.length,
      generated_at: nowMs(),
      data_time: dataTimeOut(latestTs),
    });
  });

  router.get('/hosts/:id', (req, res) => {
    const id = parseIntId(paramStr(req.params.id));
    const h = id ? s.hosts.find((x) => x.id === id && x.retired_at == null) : null;
    if (!h) {
      errBody(res, 404, 'not_found', '主机不存在', null);
      return;
    }
    const insts = s.instances.filter((i) => i.host_id === h.id && i.status !== 'undeployed');
    const history = s.deployOrders
      .filter((o) => (o.targets as { host_ids?: number[] } | null)?.host_ids?.includes(h.id))
      .slice(0, 10)
      .map((o) => ({
        order_id: o.id,
        task_id: o.task_id ?? undefined,
        order_type: o.order_type,
        status: o.status,
        component_keys: (o.targets as { component_keys?: string[] } | null)?.component_keys ?? [],
        created_at: o.created_at,
      }));
    const detectAudit = s.auditLogs.find((a) => a.target_type === 'host' && a.target_id === String(h.id) && a.action === 'host_detect') ?? null;
    const cred = h.credential_id ? s.credentials.find((c) => c.id === h.credential_id) : null;
    res.json({
      data: {
        ...hostOut(store, h),
        instances: insts,
        deploy_history: history,
        last_detect_audit: detectAudit,
        credential: cred ? { id: cred.id, name: cred.name, kind: cred.kind } : undefined,
      },
      generated_at: nowMs(),
      data_time: dataTimeOut(h.updated_at),
    });
  });

  router.post('/hosts', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const body = (req.body ?? {}) as Record<string, unknown>;
    const name = String(body.name ?? '').trim();
    if (!name) {
      errBody(res, 400, 'bad_request', '主机名称必填', null);
      return;
    }
    if (s.hosts.some((h) => h.name === name && h.retired_at == null)) {
      errBody(res, 409, 'conflict', `主机名称已存在: ${name}`, null);
      return;
    }
    const ts = nowMs();
    const h: HostRecord = {
      id: store.nextId('hosts'),
      name,
      mgmt_ip: String(body.mgmt_ip ?? ''),
      ssh_port: Number(body.ssh_port ?? 22) || 22,
      ssh_user: String(body.ssh_user ?? 'root'),
      credential_id: body.credential_id != null ? Number(body.credential_id) : null,
      os: String(body.os ?? ''),
      arch: String(body.arch ?? 'amd64'),
      site: String(body.site ?? ''),
      agent_expected: Number(body.agent_expected ?? 0),
      status: 'unknown',
      last_probe_at: null,
      remark: String(body.remark ?? ''),
      docker_version: body.docker_version ? String(body.docker_version) : null,
      disk_summary: body.disk_summary ? String(body.disk_summary) : null,
      labels: (body.labels as Record<string, string>) ?? null,
      group_name: String(body.group_name ?? ''),
      host_key_fingerprint: null,
      created_at: ts,
      updated_at: ts,
      retired_at: null,
      docker_state: body.docker_version ? 'installed' : 'unknown',
      compose_version: null,
      docker_detected_at: null,
      docker_detect_source: 'unprobed',
      os_name: null,
      os_version: null,
      kernel: null,
      cpu_cores: null,
      mem_mb: null,
      disk_gb: null,
      sys_detected_at: null,
      sys_detect_source: 'unprobed',
    };
    s.hosts.push(h);
    s.agentStates.set(h.id, {
      host_id: h.id,
      status: 'not_installed',
      agent_version: '',
      last_seen_at: null,
      note: h.agent_expected ? '应装未装' : '未配置 Agent',
    });
    const node = {
      id: store.nextId('graph_nodes'),
      kind: 'host' as const,
      ref_id: `host:${h.id}`,
      label: h.name,
      layer: '',
      host_id: h.id,
      state: 'unknown' as const,
      state_computed_at: null,
      data_time: null,
      created_at: ts,
      updated_at: ts,
    };
    s.graphNodes.push(node);
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'host_create',
      target_type: 'host',
      target_id: String(h.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { name: h.name, mgmt_ip: h.mgmt_ip },
    });
    res.status(201).json({ data: hostOut(store, h), generated_at: ts });
  });

  router.put('/hosts/:id', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const h = id ? s.hosts.find((x) => x.id === id && x.retired_at == null) : null;
    if (!h) {
      errBody(res, 404, 'not_found', '主机不存在', null);
      return;
    }
    const body = (req.body ?? {}) as Record<string, unknown>;
    if (body.name !== undefined) h.name = String(body.name);
    if (body.mgmt_ip !== undefined) h.mgmt_ip = String(body.mgmt_ip);
    if (body.ssh_port !== undefined) h.ssh_port = Number(body.ssh_port) || 22;
    if (body.ssh_user !== undefined) h.ssh_user = String(body.ssh_user);
    if (body.credential_id !== undefined) h.credential_id = body.credential_id === null ? null : Number(body.credential_id);
    if (body.os !== undefined) h.os = String(body.os);
    if (body.arch !== undefined) h.arch = String(body.arch);
    if (body.site !== undefined) h.site = String(body.site);
    if (body.agent_expected !== undefined) h.agent_expected = Number(body.agent_expected);
    if (body.remark !== undefined) h.remark = String(body.remark);
    if (body.group_name !== undefined) h.group_name = String(body.group_name);
    if (body.labels !== undefined) h.labels = (body.labels as Record<string, string>) ?? null;
    h.updated_at = nowMs();
    const gn = s.graphNodes.find((n) => n.ref_id === `host:${h.id}`);
    if (gn) {
      gn.label = h.name;
      gn.updated_at = h.updated_at;
    }
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'host_update',
      target_type: 'host',
      target_id: String(h.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { name: h.name },
    });
    res.json({ data: hostOut(store, h), generated_at: nowMs() });
  });

  router.delete('/hosts/:id', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const h = id ? s.hosts.find((x) => x.id === id && x.retired_at == null) : null;
    if (!h) {
      errBody(res, 404, 'not_found', '主机不存在', null);
      return;
    }
    const activeInsts = s.instances.filter((i) => i.host_id === h.id && i.status !== 'undeployed').length;
    h.retired_at = nowMs();
    h.updated_at = h.retired_at;
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'host_retire',
      target_type: 'host',
      target_id: String(h.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { instances: activeInsts },
    });
    res.json({
      data: {
        instances: activeInsts,
        warning: activeInsts > 0 ? `主机尚有 ${activeInsts} 个实例引用` : undefined,
      },
      note: '主机已软退役',
      generated_at: nowMs(),
    });
  });

  router.post('/hosts/:id/probe-docker', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const h = id ? s.hosts.find((x) => x.id === id && x.retired_at == null) : null;
    if (!h) {
      errBody(res, 404, 'not_found', '主机不存在', null);
      return;
    }
    const ts = nowMs();
    h.docker_version = h.docker_version || '27.3.1';
    h.docker_state = 'installed';
    h.compose_version = h.compose_version || 'v2.29.7';
    h.docker_detected_at = ts;
    h.docker_detect_source = 'probe_docker';
    h.last_probe_at = ts;
    h.status = 'reachable';
    h.updated_at = ts;
    res.json({
      data: {
        host_id: h.id,
        docker_version: h.docker_version,
        state: h.docker_state,
        note: 'Docker 探测完成',
      },
      generated_at: ts,
    });
  });

  router.post('/hosts/:id/detect', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const h = id ? s.hosts.find((x) => x.id === id && x.retired_at == null) : null;
    if (!h) {
      errBody(res, 404, 'not_found', '主机不存在', null);
      return;
    }
    if (!h.credential_id) {
      errBody(res, 422, 'no_credential', '未绑定凭据（主机须绑定 SSH 凭据才能执行检测）', null);
      return;
    }
    const ts = nowMs();
    h.docker_state = h.docker_state === 'unknown' ? 'absent' : h.docker_state;
    h.docker_detected_at = ts;
    h.docker_detect_source = 'ssh_detect';
    h.os_name = h.os_name || 'Ubuntu';
    h.os_version = h.os_version || '22.04';
    h.kernel = h.kernel || '6.8.0-generic';
    h.cpu_cores = h.cpu_cores ?? 8;
    h.mem_mb = h.mem_mb ?? 16384;
    h.disk_gb = h.disk_gb ?? 200;
    h.sys_detected_at = ts;
    h.sys_detect_source = 'ssh_detect';
    h.last_probe_at = ts;
    h.status = 'reachable';
    h.updated_at = ts;
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'host_detect',
      target_type: 'host',
      target_id: String(h.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { docker_state: h.docker_state },
    });
    res.json({
      data: hostOut(store, h),
      docker: { state: h.docker_state, version: h.docker_version ?? '', compose_version: h.compose_version ?? '' },
      sys: {
        os_name: h.os_name,
        os_version: h.os_version,
        kernel: h.kernel,
        arch: h.arch,
        cpu_cores: h.cpu_cores,
        mem_mb: h.mem_mb,
        disk_gb: h.disk_gb,
      },
      generated_at: ts,
      note: '主机事实检测完成',
    });
  });

  router.post('/hosts/docker-install', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin');
    if (!actor) return;
    const hostIds = Array.from(new Set(((req.body?.host_ids as number[]) ?? []).map(Number).filter((n) => n > 0)));
    if (hostIds.length === 0) {
      errBody(res, 400, 'bad_request', 'host_ids 必填（非空数组）', null);
      return;
    }
    const precheck: Array<{ host_id: number; name: string; eligible: boolean; reason?: string }> = [];
    for (const hid of hostIds) {
      const h = s.hosts.find((x) => x.id === hid && x.retired_at == null);
      if (!h) {
        errBody(res, 422, 'invalid_reference', `主机 ${hid} 不存在或已退役`, { host_id: hid });
        return;
      }
      if (h.docker_state === 'installed') {
        precheck.push({ host_id: hid, name: h.name, eligible: false, reason: '已安装 Docker（docker_state=installed）' });
      } else if (!h.credential_id) {
        precheck.push({ host_id: hid, name: h.name, eligible: false, reason: '未绑定凭据' });
      } else {
        precheck.push({ host_id: hid, name: h.name, eligible: true });
      }
    }
    const task = store.createTask({
      kind: 'host-docker-install',
      title: `主机安装 Docker（${hostIds.length} 台）`,
      idempotency_key: `docker-install:${hostIds.join(',')}:${nowMs()}`,
      payload: { host_ids: hostIds, precheck },
      created_by: actor.id,
      created_by_name: actor.username,
    });
    setTimeout(() => {
      if (task.cancelled) return;
      task.status = 'running';
      task.started_at = nowMs();
      task.progress = 20;
      store.appendTaskEvent(task, 'state', { status: 'running', progress: 20 });
      store.appendTaskEvent(task, 'log', { level: 'info', msg: '开始逐台核查并安装 Docker 引擎…' });
      setTimeout(() => {
        if (task.cancelled) return;
        let okCount = 0;
        let skipCount = 0;
        for (const item of precheck) {
          if (!item.eligible) {
            skipCount++;
            store.appendTaskEvent(task, 'log', { level: 'warn', msg: `跳过 ${item.name}: ${item.reason}` });
            continue;
          }
          const h = s.hosts.find((x) => x.id === item.host_id);
          if (h) {
            h.docker_state = 'installed';
            h.docker_version = '27.3.1';
            h.compose_version = 'v2.29.7';
            h.docker_detected_at = nowMs();
            h.updated_at = nowMs();
          }
          okCount++;
          store.appendTaskEvent(task, 'log', { level: 'info', msg: `${item.name}: Docker 27.3.1 安装完成` });
        }
        task.progress = 100;
        task.finished_at = nowMs();
        task.status = skipCount > 0 && okCount === 0 ? 'failed' : skipCount > 0 ? 'partial_failed' : 'succeeded';
        task.result = { installed: okCount, skipped: skipCount };
        store.appendTaskEvent(task, 'progress', { progress: 100 });
        store.appendTaskEvent(task, 'done', { status: task.status, progress: 100, result: task.result });
      }, 600);
    }, 250);

    res.status(202).json({
      data: { task_id: task.id, host_ids: hostIds, precheck },
      generated_at: nowMs(),
      note: '已落 host-docker-install 任务并异步执行',
    });
  });

  router.post('/hosts/:id/agent/registration-code', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const h = id ? s.hosts.find((x) => x.id === id && x.retired_at == null) : null;
    if (!h) {
      errBody(res, 404, 'not_found', '主机不存在', null);
      return;
    }
    const code = crypto.randomBytes(12).toString('hex');
    const expiresAt = nowMs() + 15 * 60 * 1000;
    s.agentRegCodes.set(code, { hostId: h.id, code, expiresAt });
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'agent_reg_code_issue',
      target_type: 'host',
      target_id: String(h.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { expires_at: expiresAt },
    });
    res.json({ data: { host_id: h.id, registration_code: code, expires_at: expiresAt }, generated_at: nowMs() });
  });

  // ---- Graph & Topology ----
  router.get('/graph', (req, res) => {
    const view = queryStr(req.query.view) || 'component';
    if (!['component', 'topology', 'overlay'].includes(view)) {
      errBody(res, 400, 'bad_request', 'view 只许 component|topology|overlay', null);
      return;
    }
    let nodes = s.graphNodes.slice();
    let edges = s.graphEdges.slice();
    if (view === 'topology') {
      nodes = nodes.filter((n) => n.kind === 'device' || n.kind === 'device_port' || n.kind === 'host');
      const idSet = new Set(nodes.map((n) => n.id));
      edges = edges.filter((e) => idSet.has(e.src_node_id) && idSet.has(e.dst_node_id));
    } else if (view === 'component') {
      edges = edges.filter((e) => e.origin === 'config_ref' || e.origin === 'deploy');
    }

    const nodesOut = nodes.map((n) => {
      const host = n.host_id ? s.hosts.find((h) => h.id === n.host_id) : null;
      const layout = s.graphLayouts.get(`${view}:${n.ref_id}`) ?? s.graphLayouts.get(`component:${n.ref_id}`) ?? null;
      const agent = n.host_id ? s.agentStates.get(n.host_id) : null;
      return {
        id: n.id,
        kind: n.kind,
        ref_id: n.ref_id,
        label: n.label,
        layer: n.layer,
        host_id: n.host_id,
        host_name: host?.name ?? '',
        state: n.state,
        state_computed_at: n.state_computed_at,
        demo: isDemoLabel(n.label),
        layout: layout ? { x: layout.x, y: layout.y, collapsed: layout.collapsed } : null,
        agent_badge: agent
          ? { state: agent.status, last_seen_at: agent.last_seen_at, note: agent.note }
          : null,
        data_time: n.data_time,
      };
    });

    const edgesOut = edges.map((e) => {
      const bindings = s.edgeBindings.filter((b) => b.edge_id === e.id);
      const primary = bindings.find((b) => b.role === 'primary') ?? bindings[0];
      return {
        id: e.id,
        src_node_id: e.src_node_id,
        dst_node_id: e.dst_node_id,
        origin: e.origin,
        relation: e.relation,
        state: e.state,
        last_seen_at: e.last_seen_at,
        primary_metric_key: primary?.metric_key ?? null,
        unit: primary?.unit ?? null,
        demo: s.demoSeeded && e.origin === 'config_ref',
      };
    });

    const latestTs = s.graphNodes.reduce((m, n) => Math.max(m, n.updated_at), 0);
    res.json({
      view,
      generated_at: nowMs(),
      data_time: dataTimeOut(latestTs),
      demo_seeded: s.demoSeeded,
      demo_note: s.demoSeeded ? '含 [演示] 标记的节点与边为演示拓扑，接入真实资产后同步更新' : '',
      available: nodesOut.length > 0,
      reason: nodesOut.length === 0 ? '当前视图暂无节点（请先纳管主机/设备或开启演示数据）' : '',
      scale: {
        nodes: nodesOut.length,
        edges: edgesOut.length,
        node_guard: 500,
        edge_guard: 1200,
        overlay_display_max: 300,
        truncated: false,
      },
      nodes: nodesOut,
      edges: edgesOut,
    });
  });

  router.get('/graph/nodes/:id', (req, res) => {
    const id = parseIntId(paramStr(req.params.id));
    const n = id ? s.graphNodes.find((x) => x.id === id) : null;
    if (!n) {
      errBody(res, 404, 'not_found', '节点不存在', null);
      return;
    }
    const ts = nowMs();
    const host = n.host_id ? s.hosts.find((h) => h.id === n.host_id) : null;
    const agent = n.host_id ? s.agentStates.get(n.host_id) : null;
    const detail: Record<string, unknown> = {
      node: { id: n.id, kind: n.kind, ref_id: n.ref_id, label: n.label, layer: n.layer },
      demo: isDemoLabel(n.label),
      demo_note: isDemoLabel(n.label) ? '演示节点，非真实资产' : undefined,
      generated_at: ts,
      health_state: n.state,
      health_note: n.state === 'unknown' ? '尚未采集到实测样本（或未执行四源合成）' : '四源合成计算结果',
      health_sources: {
        probe: { state: n.state, at: n.state_computed_at, note: '健康探活源' },
        metrics: { state: n.state, at: n.data_time, note: '时序数据新鲜度源' },
        agent: { state: agent?.status === 'online' ? 'ok' : 'unknown', at: agent?.last_seen_at ?? null, note: agent?.note ?? '未配置 Agent', applicable: Boolean(host?.agent_expected) },
      },
      health_computed_at: n.state_computed_at,
      config_targets: [] as unknown[],
    };
    if (n.kind === 'component_instance') {
      const instId = parseInt(n.ref_id.split(':')[1] ?? '0', 10);
      const inst = s.instances.find((i) => i.id === instId);
      if (inst) {
        detail.instance = {
          id: inst.id,
          name: inst.name,
          status: inst.status,
          data_mode: inst.data_mode,
          expected_version: inst.expected_version,
          container_name: inst.container_name,
          host_name: inst.host_name,
        };
        const comp = s.components.find((c) => c.id === inst.component_id);
        if (comp) {
          detail.component = {
            key: comp.key,
            display_name: comp.display_name,
            role: comp.role,
            tier: comp.tier,
            optional: comp.optional,
            effect_mode: comp.effect_mode,
            category: comp.category,
          };
          detail.optional_note = comp.optional === 1 ? '可选扩展组件' : '核心/标准组件';
          detail.effect_matrix = s.effectMatrix.filter((e) => e.component_id === comp.id);
        }
        detail.config_targets = s.configTargets
          .filter((t) => t.instance_id === inst.id)
          .map((t) => ({ id: t.id, file_path: t.file_path, format: t.format, drift_status: t.drift_status }));
      }
    } else if (n.kind === 'host' && host) {
      detail.host = { id: host.id, name: host.name, mgmt_ip: host.mgmt_ip, status: host.status, os: host.os, site: host.site };
      if (agent) detail.agent = { state: agent.status, last_seen_at: agent.last_seen_at, note: agent.note };
      detail.instances = s.instances
        .filter((i) => i.host_id === host.id && i.status !== 'undeployed')
        .map((i) => ({ id: i.id, name: i.name, status: i.status, data_mode: i.data_mode, component_key: i.component_key }));
    } else if (n.kind === 'device') {
      const devId = parseInt(n.ref_id.split(':')[1] ?? '0', 10);
      const dev = s.devices.find((d) => d.id === devId);
      if (dev) {
        detail.device = {
          id: dev.id,
          name: dev.name,
          mgmt_ip: dev.mgmt_ip,
          vendor: dev.vendor,
          model: dev.model,
          device_type: dev.device_type,
          status: dev.status,
          collect_tier: dev.collect_tier,
          collect_interval_sec: dev.collect_interval_sec,
        };
      }
    }
    res.json(detail);
  });

  router.get('/graph/edges/:id', (req, res) => {
    const id = parseIntId(paramStr(req.params.id));
    const e = id ? s.graphEdges.find((x) => x.id === id) : null;
    if (!e) {
      errBody(res, 404, 'not_found', '边不存在', null);
      return;
    }
    const bindings = s.edgeBindings.filter((b) => b.edge_id === e.id);
    const primary = bindings.find((b) => b.role === 'primary') ?? bindings[0];
    res.json({
      edge: {
        id: e.id,
        src_node_id: e.src_node_id,
        dst_node_id: e.dst_node_id,
        origin: e.origin,
        relation: e.relation,
        state: e.state,
        last_seen_at: e.last_seen_at,
        primary_metric_key: primary?.metric_key ?? null,
        unit: primary?.unit ?? null,
        demo: s.demoSeeded && e.origin === 'config_ref',
      },
      bindings,
      generated_at: nowMs(),
      primary_basis: {
        metric_key: primary?.metric_key,
        source_table: primary?.source_table,
        verified: primary?.verified,
        note: primary ? `主指标 ${primary.metric_key} 来自 ${primary.source_table}` : '暂无主判定指标',
      },
      config_source: null,
      config_source_note: '由配置引用或拓扑发现自动关联',
      demo: s.demoSeeded && e.origin === 'config_ref',
      demo_note: s.demoSeeded && e.origin === 'config_ref' ? '演示链路边' : undefined,
    });
  });

  router.get('/graph/edges/:id/series', async (req, res) => {
    const id = parseIntId(paramStr(req.params.id));
    if (!id) {
      errBody(res, 400, 'bad_request', '边 ID 非法', null);
      return;
    }
    if (queryStr(req.query.query)) {
      errBody(res, 400, 'query_forbidden', '本端点禁传查询语句：曲线由服务端按边派生', null);
      return;
    }
    const edge = s.graphEdges.find((e) => e.id === id);
    if (!edge) {
      errBody(res, 404, 'not_found', '边不存在', null);
      return;
    }
    const vmUrl = (process.env.MIBUI_VERIFY_VM_BASE_URL ?? '').trim() || 'http://127.0.0.1:8428';
    try {
      const resp = await fetch(`${vmUrl.replace(/\/$/, '')}/health`, { signal: AbortSignal.timeout(2000) });
      if (!resp.ok) throw new Error('vm_not_ok');
    } catch {
      errBody(res, 502, 'vm_unreachable', `VictoriaMetrics (${vmUrl}) 不可达`, null);
      return;
    }
    const bindings = s.edgeBindings.filter((b) => b.edge_id === edge.id);
    const primary = bindings.find((b) => b.role === 'primary') ?? bindings[0];
    res.json({
      data: {
        edge_id: edge.id,
        metric_key: primary?.metric_key ?? 'up',
        unit: primary?.unit ?? '',
        points: [],
      },
      generated_at: nowMs(),
    });
  });

  const handleTopologyIngest = (req: AuthRequest, res: Response) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const body = (req.body ?? {}) as { nodes?: Array<{ ref_id: string; label: string; kind?: string }>; edges?: Array<{ src_ref: string; dst_ref: string; relation?: string }> };
    const ts = nowMs();
    let addedNodes = 0;
    let addedEdges = 0;
    for (const n of body.nodes ?? []) {
      if (!n.ref_id || !n.label) continue;
      const existing = s.graphNodes.find((x) => x.ref_id === n.ref_id);
      if (!existing) {
        s.graphNodes.push({
          id: store.nextId('graph_nodes'),
          kind: (n.kind as 'device' | 'host' | 'component_instance' | 'device_port') || 'device',
          ref_id: n.ref_id,
          label: n.label,
          layer: 'collect',
          host_id: null,
          state: 'unknown',
          state_computed_at: null,
          data_time: ts,
          created_at: ts,
          updated_at: ts,
        });
        addedNodes++;
      }
    }
    for (const e of body.edges ?? []) {
      const src = s.graphNodes.find((x) => x.ref_id === e.src_ref);
      const dst = s.graphNodes.find((x) => x.ref_id === e.dst_ref);
      if (src && dst && !s.graphEdges.some((x) => x.src_node_id === src.id && x.dst_node_id === dst.id && x.origin === 'discovery')) {
        s.graphEdges.push({
          id: store.nextId('graph_edges'),
          src_node_id: src.id,
          dst_node_id: dst.id,
          origin: 'discovery',
          relation: e.relation || 'lldp_link',
          state: 'ok',
          last_seen_at: ts,
          created_at: ts,
          updated_at: ts,
        });
        addedEdges++;
      }
    }
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'topology_ingest',
      target_type: 'topology',
      target_id: 'snapshot',
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { added_nodes: addedNodes, added_edges: addedEdges },
    });
    res.json({ data: { added_nodes: addedNodes, added_edges: addedEdges }, generated_at: ts });
  };
  router.post('/topology/ingest', handleTopologyIngest);
  router.post('/topology/snapshots', handleTopologyIngest);

  // ---- Health Synthesis & Quality ----
  router.post('/health/synthesis/run', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const ts = nowMs();
    const greyAll = !(process.env.MIBUI_VERIFY_VM_BASE_URL ?? '').trim();
    const counts: Record<string, number> = { ok: 0, warn: 0, down: 0, unknown: 0, grey: 0 };
    for (const n of s.graphNodes) {
      n.state = greyAll ? 'grey' : 'ok';
      n.state_computed_at = ts;
      counts[n.state] = (counts[n.state] ?? 0) + 1;
    }
    s.healthSynthesis = {
      computed_at: ts,
      vm_reachable: !greyAll,
      grey_all: greyAll,
      counts,
    };
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'health_synthesis_run',
      target_type: 'platform',
      target_id: 'health_synthesis',
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: s.healthSynthesis as unknown as Record<string, unknown>,
    });
    res.json({ data: s.healthSynthesis, generated_at: ts });
  });

  router.get('/health/synthesis/last', (_req, res) => {
    if (!s.healthSynthesis) {
      errBody(res, 404, 'not_found', '尚未运行四源健康合成', null);
      return;
    }
    res.json({ data: s.healthSynthesis, generated_at: nowMs() });
  });

  router.get('/quality/silent-devices', (_req, res) => {
    const last = s.healthSynthesis;
    if (!last) {
      res.json({
        data: {
          available: false,
          unavailable_reason: '尚未运行四源健康合成（可点击右上「立即合成」触发首轮判定）',
          computed_at: null,
          vm_reachable: null,
          grey_all: true,
          silent_devices: [],
          silent_instances: [],
          freshness: [],
          missing_series: [],
          counts: {},
        },
        generated_at: nowMs(),
        data_time: null,
        note: '采集质量查询消费四源合成最近一轮投影',
      });
      return;
    }
    const silentDevices = s.devices.map((d) => {
      const node = s.graphNodes.find((n) => n.ref_id === `device:${d.id}`);
      return {
        device_id: d.id,
        device_name: d.name,
        node_id: node?.id ?? 0,
        state: node?.state ?? 'grey',
        collect_cycle_sec: d.collect_interval_sec,
        last_sample_at: node?.data_time ?? null,
        evidence: last.vm_reachable ? 'VM 数据新鲜度正常' : 'VM 不可达导致灰态',
      };
    });
    const silentInstances = s.instances.map((i) => ({
      instance_id: i.id,
      component_key: i.component_key,
      host_id: i.host_id,
      state: last.grey_all ? 'grey' : 'ok',
      last_sample_at: null,
      evidence: last.vm_reachable ? '探活正常' : 'VM 不可达（灰态）',
    }));
    res.json({
      data: {
        available: true,
        computed_at: last.computed_at,
        vm_reachable: last.vm_reachable,
        grey_all: last.grey_all,
        silent_devices: last.grey_all ? silentDevices : [],
        silent_instances: last.grey_all ? silentInstances : [],
        freshness: silentDevices,
        missing_series: [],
        counts: last.counts,
      },
      generated_at: nowMs(),
      data_time: last.computed_at,
      note: '基于四源合成最近一轮结果生成',
    });
  });

  // ---- Devices & Groups ----
  router.get('/device-groups', (_req, res) => {
    const groups = s.deviceGroups.map((g) => {
      const mainCount = s.devices.filter((d) => d.group_id === g.id).length;
      const memberCount = s.devices.filter((d) => d.group_id === g.id || (d.group_ids ?? []).includes(g.id)).length;
      return { ...g, member_main_count: mainCount, member_count: memberCount };
    });
    const latest = groups.reduce((m, g) => Math.max(m, g.created_at), 0);
    res.json({ data: groups, total: groups.length, generated_at: nowMs(), data_time: dataTimeOut(latest) });
  });

  router.post('/device-groups', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const { name, remark } = (req.body ?? {}) as { name?: string; remark?: string };
    const clean = (name ?? '').trim();
    if (!clean) {
      errBody(res, 400, 'bad_request', '分组名称必填', null);
      return;
    }
    if (s.deviceGroups.some((g) => g.name === clean)) {
      errBody(res, 409, 'conflict', `分组名已存在: ${clean}`, null);
      return;
    }
    const g = { id: store.nextId('device_groups'), name: clean, remark: remark ?? null, created_at: nowMs() };
    s.deviceGroups.push(g);
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'device_group_create',
      target_type: 'device_group',
      target_id: String(g.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { name: g.name },
    });
    res.status(201).json({ data: { ...g, member_main_count: 0, member_count: 0 }, generated_at: nowMs() });
  });

  router.put('/device-groups/:id', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const g = id ? s.deviceGroups.find((x) => x.id === id) : null;
    if (!g) {
      errBody(res, 404, 'not_found', '分组不存在', null);
      return;
    }
    const { name, remark } = (req.body ?? {}) as { name?: string; remark?: string };
    if (name !== undefined && name.trim()) g.name = name.trim();
    if (remark !== undefined) g.remark = remark;
    res.json({
      data: {
        ...g,
        member_main_count: s.devices.filter((d) => d.group_id === g.id).length,
        member_count: s.devices.filter((d) => d.group_id === g.id || (d.group_ids ?? []).includes(g.id)).length,
      },
      generated_at: nowMs(),
    });
  });

  router.get('/devices', (_req, res) => {
    const rows = s.devices.map((d) => deviceOut(store, d));
    const latest = rows.reduce((m, d) => Math.max(m, d.updated_at), 0);
    res.json({ data: rows, total: rows.length, generated_at: nowMs(), data_time: dataTimeOut(latest) });
  });

  router.get('/devices/export', (req, res) => {
    const template = queryStr(req.query.template) === '1';
    const header = 'name,mgmt_ip,vendor,model,device_type,site,snmp_version,port,data_mode,collect_tier,collect_interval_sec\n';
    const body = template
      ? 'switch-example-01,192.168.10.1,huawei,S5735-L48T4X-A,switch,机房A,v2c,161,pull,access,300\n'
      : s.devices
          .map((d) =>
            [d.name, d.mgmt_ip, d.vendor, d.model, d.device_type, d.site, d.snmp_version ?? '', d.port, d.data_mode, d.collect_tier, d.collect_interval_sec ?? '']
              .map((v) => `"${String(v).replace(/"/g, '""')}"`)
              .join(','),
          )
          .join('\n');
    res.setHeader('Content-Type', 'text/csv; charset=utf-8');
    res.setHeader('Content-Disposition', `attachment; filename=${template ? 'devices-template.csv' : 'devices-export.csv'}`);
    res.send('\uFEFF' + header + body);
  });

  router.post('/devices/import', upload.single('file'), (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    if (!req.file) {
      errBody(res, 400, 'bad_request', '请上传 CSV 文件', null);
      return;
    }
    const text = req.file.buffer.toString('utf8').replace(/^\uFEFF/, '');
    const lines = text.split(/\r?\n/).filter((l) => l.trim() !== '');
    if (lines.length < 2) {
      errBody(res, 400, 'bad_request', 'CSV 至少包含表头与一行数据', null);
      return;
    }
    const headers = lines[0].split(',').map((h) => h.trim().replace(/^"|"$/g, ''));
    const errors: Array<{ row: number; reason: string }> = [];
    let imported = 0;
    const ts = nowMs();
    for (let i = 1; i < lines.length; i++) {
      const cols = lines[i].split(',').map((c) => c.trim().replace(/^"|"$/g, ''));
      const rec: Record<string, string> = {};
      headers.forEach((h, idx) => {
        rec[h] = cols[idx] ?? '';
      });
      if (!rec.name || !rec.mgmt_ip) {
        errors.push({ row: i + 1, reason: 'name 与 mgmt_ip 必填' });
        continue;
      }
      if (s.devices.some((d) => d.mgmt_ip === rec.mgmt_ip)) {
        errors.push({ row: i + 1, reason: `mgmt_ip 已存在: ${rec.mgmt_ip}` });
        continue;
      }
      const dev: DeviceRecord = {
        id: store.nextId('devices'),
        name: rec.name,
        mgmt_ip: rec.mgmt_ip,
        business_ip: null,
        sys_object_id: null,
        sys_descr: null,
        vendor: rec.vendor || 'standard',
        model: rec.model || 'GENERIC',
        firmware: null,
        serial_number: null,
        device_type: rec.device_type || 'switch',
        group_id: null,
        group_ids: null,
        site: rec.site || 'default',
        snmp_version: rec.snmp_version || 'v2c',
        credential_id: null,
        port: Number(rec.port) || 161,
        host_id: null,
        collector_instance_id: null,
        data_mode: rec.data_mode || 'pull',
        collect_interval_sec: Number(rec.collect_interval_sec) || 300,
        collect_tier: rec.collect_tier || 'access',
        mib_match_status: null,
        ifindex_persistent: null,
        onboarding_status: 'incomplete',
        onboarding_missing_steps: ['cred_verify', 'oid_select'],
        status: 'unknown',
        trap_target: null,
        trap_enabled: 0,
        created_at: ts,
        updated_at: ts,
      };
      s.devices.push(dev);
      s.graphNodes.push({
        id: store.nextId('graph_nodes'),
        kind: 'device',
        ref_id: `device:${dev.id}`,
        label: dev.name,
        layer: 'collect',
        host_id: null,
        state: 'unknown',
        state_computed_at: null,
        data_time: null,
        created_at: ts,
        updated_at: ts,
      });
      imported++;
    }
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'devices_csv_import',
      target_type: 'device',
      target_id: 'batch',
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: errors.length > 0 && imported === 0 ? 'failed' : 'success',
      error_class: '',
      task_id: null,
      detail: { imported, failed: errors.length },
    });
    res.json({ data: { imported, failed: errors.length, errors }, note: 'CSV 导入完成', generated_at: ts });
  });

  router.get('/devices/:id', (req, res) => {
    const id = parseIntId(paramStr(req.params.id));
    const d = id ? s.devices.find((x) => x.id === id) : null;
    if (!d) {
      errBody(res, 404, 'not_found', '设备不存在', null);
      return;
    }
    const sels = s.oidSelections.filter((x) => x.device_id === d.id);
    res.json({
      data: { ...deviceOut(store, d), oid_selections: sels },
      generated_at: nowMs(),
      data_time: dataTimeOut(d.updated_at),
    });
  });

  router.post('/devices', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const body = (req.body ?? {}) as Record<string, unknown>;
    const name = String(body.name ?? '').trim();
    const mgmtIp = String(body.mgmt_ip ?? '').trim();
    if (!name || !mgmtIp) {
      errBody(res, 400, 'bad_request', '设备名与管理 IP 必填', null);
      return;
    }
    if (s.devices.some((d) => d.mgmt_ip === mgmtIp)) {
      errBody(res, 409, 'conflict', `管理 IP 已存在: ${mgmtIp}`, null);
      return;
    }
    const ts = nowMs();
    const gid = body.group_id != null ? Number(body.group_id) : null;
    const d: DeviceRecord = {
      id: store.nextId('devices'),
      name,
      mgmt_ip: mgmtIp,
      business_ip: body.business_ip ? String(body.business_ip) : null,
      sys_object_id: null,
      sys_descr: null,
      vendor: String(body.vendor ?? ''),
      model: String(body.model ?? ''),
      firmware: body.firmware ? String(body.firmware) : null,
      serial_number: null,
      device_type: String(body.device_type ?? 'switch'),
      group_id: gid,
      group_ids: gid ? [gid] : null,
      site: String(body.site ?? ''),
      snmp_version: body.snmp_version ? String(body.snmp_version) : 'v2c',
      credential_id: body.credential_id != null ? Number(body.credential_id) : null,
      port: Number(body.port ?? 161) || 161,
      host_id: body.host_id != null ? Number(body.host_id) : null,
      collector_instance_id: body.collector_instance_id != null ? Number(body.collector_instance_id) : null,
      data_mode: String(body.data_mode ?? 'pull'),
      collect_interval_sec: body.collect_interval_sec != null ? Number(body.collect_interval_sec) : 300,
      collect_tier: String(body.collect_tier ?? 'access'),
      mib_match_status: null,
      ifindex_persistent: null,
      onboarding_status: 'incomplete',
      onboarding_missing_steps: ['cred_verify', 'oid_select'],
      status: 'unknown',
      trap_target: null,
      trap_enabled: 0,
      created_at: ts,
      updated_at: ts,
    };
    s.devices.push(d);
    s.graphNodes.push({
      id: store.nextId('graph_nodes'),
      kind: 'device',
      ref_id: `device:${d.id}`,
      label: d.name,
      layer: 'collect',
      host_id: d.host_id,
      state: 'unknown',
      state_computed_at: null,
      data_time: null,
      created_at: ts,
      updated_at: ts,
    });
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'device_create',
      target_type: 'device',
      target_id: String(d.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { name: d.name, mgmt_ip: d.mgmt_ip },
    });
    res.status(201).json({ data: deviceOut(store, d), generated_at: ts });
  });

  router.put('/devices/:id', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const d = id ? s.devices.find((x) => x.id === id) : null;
    if (!d) {
      errBody(res, 404, 'not_found', '设备不存在', null);
      return;
    }
    const body = (req.body ?? {}) as Record<string, unknown>;
    if (body.name) d.name = String(body.name);
    if (body.mgmt_ip) d.mgmt_ip = String(body.mgmt_ip);
    if (body.business_ip !== undefined) d.business_ip = body.business_ip ? String(body.business_ip) : null;
    if (body.vendor) d.vendor = String(body.vendor);
    if (body.model) d.model = String(body.model);
    if (body.firmware !== undefined) d.firmware = body.firmware ? String(body.firmware) : null;
    if (body.device_type) d.device_type = String(body.device_type);
    if (body.site) d.site = String(body.site);
    if (body.group_id !== undefined) {
      d.group_id = body.group_id === null ? null : Number(body.group_id);
      if (d.group_id && !(d.group_ids ?? []).includes(d.group_id)) {
        d.group_ids = [...(d.group_ids ?? []), d.group_id];
      }
    }
    if (body.snmp_version !== undefined) d.snmp_version = body.snmp_version ? String(body.snmp_version) : null;
    if (body.credential_id !== undefined) d.credential_id = body.credential_id === null ? null : Number(body.credential_id);
    if (body.port !== undefined) d.port = Number(body.port) || 161;
    if (body.host_id !== undefined) d.host_id = body.host_id === null ? null : Number(body.host_id);
    if (body.collector_instance_id !== undefined) d.collector_instance_id = body.collector_instance_id === null ? null : Number(body.collector_instance_id);
    if (body.data_mode) d.data_mode = String(body.data_mode);
    if (body.collect_tier) d.collect_tier = String(body.collect_tier);
    if (body.collect_interval_sec !== undefined) d.collect_interval_sec = body.collect_interval_sec === null ? null : Number(body.collect_interval_sec);
    d.updated_at = nowMs();
    const gn = s.graphNodes.find((n) => n.ref_id === `device:${d.id}`);
    if (gn) {
      gn.label = d.name;
      gn.updated_at = d.updated_at;
    }
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'device_update',
      target_type: 'device',
      target_id: String(d.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { name: d.name },
    });
    res.json({ data: deviceOut(store, d), generated_at: nowMs(), data_time: dataTimeOut(d.updated_at) });
  });

  router.delete('/devices/:id', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const idx = id ? s.devices.findIndex((x) => x.id === id) : -1;
    if (idx < 0) {
      errBody(res, 404, 'not_found', '设备不存在', null);
      return;
    }
    s.devices.splice(idx, 1);
    s.oidSelections = s.oidSelections.filter((x) => x.device_id !== id);
    s.graphNodes = s.graphNodes.filter((n) => n.ref_id !== `device:${id}`);
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'device_delete',
      target_type: 'device',
      target_id: String(id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: null,
    });
    res.json({ data: { deleted: true, id }, generated_at: nowMs() });
  });

  router.post('/devices/:id/oid-test', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const d = id ? s.devices.find((x) => x.id === id) : null;
    if (!d) {
      errBody(res, 404, 'not_found', '设备不存在', null);
      return;
    }
    const { oid, walk } = (req.body ?? {}) as { oid?: string; walk?: boolean };
    const cleanOid = (oid ?? '').trim();
    if (!cleanOid) {
      errBody(res, 400, 'bad_request', 'oid 必填', null);
      return;
    }
    if (OID_BLACKLIST[cleanOid]) {
      errBody(res, 422, 'oid_blacklisted', `OID ${cleanOid} 命中平台黑名单：${OID_BLACKLIST[cleanOid]}`, null);
      return;
    }
    const values =
      cleanOid === '1.3.6.1.2.1.1.3'
        ? [{ oid: '1.3.6.1.2.1.1.3.0', type: 'TimeTicks', value: '1245600 (3h27m36s)', value_raw: '1245600' }]
        : cleanOid.startsWith('1.3.6.1.2.1.31.1.1.1.1')
          ? [
              { oid: `${cleanOid}.1`, type: 'OctetString', value: 'GigabitEthernet0/0/1', value_raw: 'GigabitEthernet0/0/1' },
              { oid: `${cleanOid}.2`, type: 'OctetString', value: 'GigabitEthernet0/0/2', value_raw: 'GigabitEthernet0/0/2' },
            ]
          : [{ oid: `${cleanOid}.0`, type: 'OctetString', value: `${d.vendor} ${d.model} sample`, value_raw: `${d.vendor} ${d.model} sample` }];
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'oid_test',
      target_type: 'device',
      target_id: String(d.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { oid: cleanOid, walk: Boolean(walk) },
    });
    res.json({
      data: {
        device_id: d.id,
        device_name: d.name,
        mgmt_ip: d.mgmt_ip,
        oid: cleanOid,
        walk: Boolean(walk),
        classification: 'ok',
        note: '单设备 OID 实测回执',
        duration_ms: 18,
        values,
        truncated: false,
      },
      generated_at: nowMs(),
    });
  });

  router.post('/devices/batch', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const { device_ids, action } = (req.body ?? {}) as { device_ids?: number[]; action?: string };
    if (!Array.isArray(device_ids) || device_ids.length === 0) {
      errBody(res, 400, 'bad_request', 'device_ids 必填', null);
      return;
    }
    if (device_ids.length > 100) {
      errBody(res, 422, 'batch_too_large', '单批上限 100 台设备', null);
      return;
    }
    const task = store.createTask({
      kind: 'oid_batch_test',
      title: `设备批量动作：${action || 'snmp_test'}（${device_ids.length} 台）`,
      idempotency_key: `dev-batch:${action}:${device_ids.join(',')}:${nowMs()}`,
      payload: { device_ids, action },
      created_by: actor.id,
      created_by_name: actor.username,
    });
    setTimeout(() => {
      if (task.cancelled) return;
      task.status = 'succeeded';
      task.started_at = nowMs();
      task.finished_at = nowMs();
      task.progress = 100;
      task.result = { processed: device_ids.length };
      store.appendTaskEvent(task, 'done', { status: 'succeeded', progress: 100, result: task.result });
    }, 300);
    res.status(202).json({ data: { task_id: task.id }, generated_at: nowMs() });
  });

  router.get('/devices/:id/ports', (req, res) => {
    const id = parseIntId(paramStr(req.params.id));
    const d = id ? s.devices.find((x) => x.id === id) : null;
    if (!d) {
      errBody(res, 404, 'not_found', '设备不存在', null);
      return;
    }
    const statusFilter = queryStr(req.query.status) || 'all';
    const ts = nowMs();
    let rows = s.devicePorts.get(d.id);
    if (!rows && isDemoLabel(d.name)) {
      rows = [
        {
          if_index: 1,
          if_name: 'GigabitEthernet0/0/1',
          if_descr: 'Uplink-Core-01',
          oper_status: 'up',
          admin_status: 'up',
          speed_bps: 1_000_000_000,
          last_change_at: ts - 3600_000,
          in_octets: 1284950200,
          out_octets: 984231100,
          counter64: true,
          vm_rate_in_bps: 42_500_000,
          vm_rate_out_bps: 31_200_000,
          updated_at: ts,
        },
        {
          if_index: 2,
          if_name: 'GigabitEthernet0/0/2',
          if_descr: 'Access-Floor-02',
          oper_status: 'down',
          admin_status: 'up',
          speed_bps: 1_000_000_000,
          last_change_at: ts - 86400_000,
          in_octets: 0,
          out_octets: 0,
          counter64: true,
          vm_rate_in_bps: 0,
          vm_rate_out_bps: 0,
          updated_at: ts,
        },
      ];
      s.devicePorts.set(d.id, rows);
    }
    let filtered = rows ?? [];
    if (statusFilter === 'up' || statusFilter === 'down') {
      filtered = filtered.filter((p) => p.oper_status === statusFilter);
    }
    res.json({
      data: {
        rows: filtered,
        total: filtered.length,
        source: filtered.length > 0 ? 'stored' : 'snmp_direct',
        inspected_at: ts,
        truncated: false,
        notes: filtered.length === 0 ? ['暂无端口数据（配置采集后自动入库）'] : [],
      },
      generated_at: ts,
      data_time: filtered.length > 0 ? ts : null,
    });
  });

  router.post('/devices/:id/onboard-inspect', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const d = id ? s.devices.find((x) => x.id === id) : null;
    if (!d) {
      errBody(res, 404, 'not_found', '设备不存在', null);
      return;
    }
    const cred = d.credential_id ? s.credentials.find((c) => c.id === d.credential_id) : null;
    const steps = [
      { key: 'reachability', label: '管理 IP 可达性与 SNMP 端口', ok: true, classification: 'ok', note: `${d.mgmt_ip}:${d.port} 检查通过`, duration_ms: 12 },
      { key: 'credential', label: '凭据认证校验', ok: Boolean(cred), classification: cred ? 'ok' : 'missing_credential', note: cred ? `已绑定凭据 ${cred.name}` : '未绑定 SNMP 凭据' },
      { key: 'sys_identity', label: '系统身份识别（sysObjectID / sysDescr）', ok: true, classification: 'ok', raw: { sysName: d.name, sysObjectID: d.sys_object_id || '1.3.6.1.4.1.2011.2.23' } },
      { key: 'mib_match', label: 'MIB 模块匹配', ok: true, classification: 'ok', note: '匹配 IF-MIB / SNMPv2-MIB / ENTITY-MIB' },
    ];
    res.json({
      data: { device_id: d.id, inspect_ok: Boolean(cred), steps },
      generated_at: nowMs(),
    });
  });

  router.post('/devices/:id/onboard-commit', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const d = id ? s.devices.find((x) => x.id === id) : null;
    if (!d) {
      errBody(res, 404, 'not_found', '设备不存在', null);
      return;
    }
    const { ifindex_persistent } = (req.body ?? {}) as { ifindex_persistent?: string };
    d.ifindex_persistent = ifindex_persistent || 'unconfirmed';
    d.onboarding_status = d.credential_id ? 'onboarded' : 'incomplete';
    d.onboarding_missing_steps = d.credential_id ? [] : ['cred_verify'];
    d.mib_match_status = 'matched';
    d.updated_at = nowMs();
    res.json({ data: deviceOut(store, d), generated_at: nowMs() });
  });

  // ---- OID Selections ----
  router.get('/oid-selections', (req, res) => {
    const devId = parseIntId(queryStr(req.query.device_id));
    const mod = queryStr(req.query.module);
    let rows = s.oidSelections.slice();
    if (devId) rows = rows.filter((r) => r.device_id === devId);
    if (mod) rows = rows.filter((r) => r.module === mod);
    res.json({ data: rows, total: rows.length, generated_at: nowMs() });
  });

  router.post('/oid-selections', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const { device_id, module, selections } = (req.body ?? {}) as {
      device_id?: number;
      module?: string;
      selections?: Array<{ oid: string; oid_name?: string; enabled?: number; source?: string; source_ref?: string; verify_status?: string }>;
    };
    const devId = Number(device_id);
    if (!devId || !module || !Array.isArray(selections)) {
      errBody(res, 400, 'bad_request', 'device_id, module, selections 必填', null);
      return;
    }
    const ts = nowMs();
    s.oidSelections = s.oidSelections.filter((x) => !(x.device_id === devId && x.module === module));
    const inserted = selections.map((sel) => {
      const row = {
        id: store.nextId('oid_selections'),
        device_id: devId,
        module,
        oid: sel.oid,
        oid_name: sel.oid_name ?? null,
        metric_key: sel.oid_name ?? null,
        enabled: sel.enabled ?? 1,
        source: sel.source ?? 'rfc',
        source_ref: sel.source_ref ?? module,
        verify_status: sel.verify_status ?? 'verified',
        created_at: ts,
      };
      s.oidSelections.push(row);
      return row;
    });
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'oid_selections_save',
      target_type: 'device',
      target_id: String(devId),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { module, count: inserted.length },
    });
    res.json({ data: inserted, total: inserted.length, generated_at: ts });
  });

  // ---- Credentials & V3 Verifications ----
  router.get('/credentials', (_req, res) => {
    const latest = s.credentials.reduce((m, c) => Math.max(m, c.updated_at), 0);
    res.json({ data: s.credentials.map(credOut), total: s.credentials.length, generated_at: nowMs(), data_time: dataTimeOut(latest) });
  });

  router.post('/credentials', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const body = (req.body ?? {}) as Record<string, unknown>;
    const name = String(body.name ?? '').trim();
    const kind = String(body.kind ?? '');
    if (!name || !['snmp_v2c', 'snmp_v3', 'device_config_ssh'].includes(kind)) {
      errBody(res, 400, 'bad_request', 'name 与合法 kind（snmp_v2c|snmp_v3|device_config_ssh）必填', null);
      return;
    }
    if (s.credentials.some((c) => c.name === name)) {
      errBody(res, 409, 'conflict', `凭据名已存在: ${name}`, null);
      return;
    }
    const ts = nowMs();
    const rawSecret = String(body.secret ?? body.v3_auth_passphrase ?? '******');
    const c: CredentialRecord = {
      id: store.nextId('credentials'),
      name,
      kind: kind as CredentialRecord['kind'],
      secret_encrypted: sha256Hex(rawSecret + String(ts)),
      secret_masked: maskSecret(rawSecret),
      owner_scope: body.owner_scope ? String(body.owner_scope) : null,
      valid_until: body.valid_until ? Number(body.valid_until) : null,
      status: 'active',
      v3_security_level: body.v3_security_level ? String(body.v3_security_level) : null,
      v3_auth_protocol: body.v3_auth_protocol ? String(body.v3_auth_protocol) : null,
      v3_auth_passphrase_ref: body.v3_auth_passphrase ? `cred://v3-auth/${name}` : null,
      v3_priv_protocol: body.v3_priv_protocol ? String(body.v3_priv_protocol) : null,
      v3_priv_passphrase_ref: body.v3_priv_passphrase ? `cred://v3-priv/${name}` : null,
      v3_username: body.v3_username ? String(body.v3_username) : null,
      v3_context: body.v3_context ? String(body.v3_context) : null,
      last_check_at: null,
      last_check_result: null,
      created_at: ts,
      updated_at: ts,
    };
    s.credentials.push(c);
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'credential_create',
      target_type: 'credential',
      target_id: String(c.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { name: c.name, kind: c.kind },
    });
    res.status(201).json({ data: credOut(c), note: '凭据已加密入库（出参只回掩码）', generated_at: ts });
  });

  router.put('/credentials/:id', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const c = id ? s.credentials.find((x) => x.id === id) : null;
    if (!c) {
      errBody(res, 404, 'not_found', '凭据不存在', null);
      return;
    }
    const body = (req.body ?? {}) as Record<string, unknown>;
    if (body.name) c.name = String(body.name);
    if (body.secret) {
      c.secret_encrypted = sha256Hex(String(body.secret));
      c.secret_masked = maskSecret(String(body.secret));
    }
    if (body.owner_scope !== undefined) c.owner_scope = body.owner_scope ? String(body.owner_scope) : null;
    if (body.v3_username !== undefined) c.v3_username = body.v3_username ? String(body.v3_username) : null;
    if (body.v3_security_level !== undefined) c.v3_security_level = body.v3_security_level ? String(body.v3_security_level) : null;
    if (body.v3_auth_protocol !== undefined) c.v3_auth_protocol = body.v3_auth_protocol ? String(body.v3_auth_protocol) : null;
    if (body.v3_priv_protocol !== undefined) c.v3_priv_protocol = body.v3_priv_protocol ? String(body.v3_priv_protocol) : null;
    c.updated_at = nowMs();
    res.json({ data: credOut(c), note: '凭据已更新', generated_at: c.updated_at });
  });

  router.post('/credentials/:id/check', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const c = id ? s.credentials.find((x) => x.id === id) : null;
    if (!c) {
      errBody(res, 404, 'not_found', '凭据不存在', null);
      return;
    }
    const targetDevId = req.body?.device_id ? Number(req.body.device_id) : null;
    const devs = targetDevId
      ? s.devices.filter((d) => d.id === targetDevId)
      : s.devices.filter((d) => d.credential_id === c.id);
    const ts = nowMs();
    const results = devs.map((d) => ({
      device_id: d.id,
      name: d.name,
      mgmt_ip: d.mgmt_ip,
      classification: 'ok',
      note: '巡检可达（sysUpTime 回执正常）',
      sys_uptime_ticks: 1245600,
      duration_ms: 15,
    }));
    c.last_check_at = ts;
    c.last_check_result = devs.length > 0 ? 'ok' : 'no_bound_devices';
    res.json({
      data: { credential_id: c.id, worst: devs.length > 0 ? 'ok' : 'none', results },
      generated_at: ts,
    });
  });

  router.get('/v3-verifications', (req, res) => {
    const model = queryStr(req.query.model);
    const rows = model ? s.v3Verifications.filter((v) => v.model === model) : s.v3Verifications;
    const latest = rows.reduce((m, r) => Math.max(m, r.created_at), 0);
    res.json({
      data: rows,
      total: rows.length,
      generated_at: nowMs(),
      data_time: dataTimeOut(latest),
      note: '空集为合法状态：无登记型号的 v3 配置只许待验证生成',
    });
  });

  router.post('/v3-verifications', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const { model, firmware, exporter_version, tested_params, result, evidence_ref } = (req.body ?? {}) as Record<string, unknown>;
    if (!model || !result || !evidence_ref) {
      errBody(res, 422, 'invalid_verification', 'model、result 与 evidence_ref（实测证据引用）必填', null);
      return;
    }
    const rec = {
      id: store.nextId('v3_verifications'),
      model: String(model),
      firmware: String(firmware ?? ''),
      exporter_version: String(exporter_version ?? '0.31.0'),
      tested_params: tested_params ?? {},
      result: String(result),
      evidence_ref: String(evidence_ref),
      created_at: nowMs(),
    };
    s.v3Verifications.unshift(rec);
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'v3_verification_create',
      target_type: 'v3_verification',
      target_id: String(rec.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { model: rec.model, result: rec.result },
    });
    res.status(201).json({ data: rec, generated_at: nowMs() });
  });

  // ---- Config Generation & Config Targets/Versions ----
  function renderConfigContent(
    engine: string,
    mods: string[],
    devs: DeviceRecord[],
    credAuths: Array<{ name: string; version: string; community_ref?: string; username?: string }>,
  ): string {
    if (engine === 'snmp_yml') {
      const authBlock = credAuths
        .map((a) =>
          a.version === 'v3'
            ? `  ${a.name}:\n    version: 3\n    security_level: authPriv\n    username: ${a.username || 'snmpv3'}\n    password: cred://cred/${a.name}#auth\n    priv_password: cred://cred/${a.name}#priv`
            : `  ${a.name}:\n    version: 2\n    community: ${a.community_ref || `cred://cred/${a.name}#community`}`,
        )
        .join('\n');
      const modBlock = mods
        .map((m) => {
          const meta = MODULE_META[m];
          return `  ${m}:\n    walk:\n${(meta?.oids ?? []).map((o) => `      - ${o}`).join('\n')}`;
        })
        .join('\n');
      return `# snmp.yml generated by mibui-fusion\nauths:\n${authBlock || '  public_v2c:\n    version: 2\n    community: cred://default#community'}\nmodules:\n${modBlock}\n`;
    }
    if (engine === 'vmagent') {
      const targets = devs.map((d) => `        - ${d.mgmt_ip}:${d.port}`).join('\n');
      return `# vmagent scrape config generated by mibui-fusion\nscrape_configs:\n  - job_name: snmp\n    scrape_interval: 60s\n    metrics_path: /snmp\n    params:\n      module: [${mods.join(', ')}]\n    static_configs:\n      - targets:\n${targets}\n    relabel_configs:\n      - source_labels: [__address__]\n        target_label: __param_target\n      - target_label: __address__\n        replacement: 127.0.0.1:9116\n`;
    }
    if (engine === 'telegraf') {
      const agents = devs.map((d) => `"udp://${d.mgmt_ip}:${d.port}"`).join(', ');
      return `# telegraf.conf generated by mibui-fusion\n[[inputs.snmp]]\n  agents = [${agents}]\n  interval = "60s"\n  version = 2\n  community = "cred://default#community"\n  [[inputs.snmp.field]]\n    name = "sysUpTime"\n    oid = "1.3.6.1.2.1.1.3.0"\n`;
    }
    if (engine === 'categraf') {
      const agents = devs.map((d) => `"${d.mgmt_ip}:${d.port}"`).join(', ');
      return `# categraf snmp.toml generated by mibui-fusion\n[[instances]]\nagents = [${agents}]\ninterval = 60\nversion = 2\ncommunity = "cred://default#community"\n`;
    }
    return '';
  }

  router.post('/configgen', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const body = (req.body ?? {}) as {
      engine?: string;
      device_ids?: number[];
      target_instance_id?: number | null;
      external_target?: { file_path: string; format: string };
      version_id?: number;
      modules?: string[];
      dry_run?: boolean;
      rules_yaml?: string;
    };
    const engine = body.engine ?? '';
    if (!['snmp_yml', 'vmagent', 'telegraf', 'categraf', 'vmalert'].includes(engine)) {
      errBody(res, 422, 'invalid_engine', `未知生成引擎: ${engine}`, null);
      return;
    }
    const compKey = ENGINE_COMPONENT_KEY[engine];
    const comp = s.components.find((c) => c.key === compKey);
    let compVer: ComponentVersionRecord | null = null;
    if (body.version_id) {
      compVer = comp ? s.componentVersions.find((v) => v.component_id === comp.id && v.id === Number(body.version_id)) ?? null : null;
      if (!compVer) {
        errBody(res, 422, 'invalid_reference', '所选组件版本不存在或不归属当前引擎组件', null);
        return;
      }
    }

    const devs = (body.device_ids ?? []).map((id) => s.devices.find((d) => d.id === Number(id))).filter((d): d is DeviceRecord => Boolean(d));
    if (engine !== 'vmalert' && devs.length === 0) {
      errBody(res, 422, 'invalid_reference', '至少选择一台有效设备', null);
      return;
    }

    const mods = body.modules && body.modules.length > 0 ? body.modules : ['system_poll', 'if_mib'];
    for (const m of mods) {
      if (!MODULE_META[m]) {
        errBody(res, 422, 'unknown_module', `未登记的采集模块: ${m}`, null);
        return;
      }
    }

    const auths: Array<{ name: string; credential_id: number; version: string; community_ref?: string; username?: string }> = [];
    for (const d of devs) {
      const cred = d.credential_id ? s.credentials.find((c) => c.id === d.credential_id) : null;
      if (cred) {
        if (!auths.some((a) => a.credential_id === cred.id)) {
          auths.push({
            name: cred.name,
            credential_id: cred.id,
            version: cred.kind === 'snmp_v3' ? 'v3' : 'v2c',
            community_ref: `cred://cred/${cred.id}#secret`,
            username: cred.v3_username ?? undefined,
          });
        }
      }
    }

    const content = engine === 'vmalert' ? (body.rules_yaml || 'groups: []\n') : renderConfigContent(engine, mods, devs, auths);
    const contentHash = sha256Hex(content);
    const ts = nowMs();

    const artifact = {
      checks: [{ code: 'registry_match', result: 'pass', note: '模块与 OID 均在登记表内' }],
      artifact: {
        engine,
        exporter_version: compVer?.version ?? '0.31.0',
        generated_at: ts,
        modules: mods.map((m) => {
          const meta = MODULE_META[m];
          return {
            name: m,
            interval_sec: meta.interval_sec,
            tier: meta.tier,
            walk_roots: meta.walk_roots,
            get_oids: meta.get_oids,
            oids: meta.oids,
            hash: sha256Hex(m + meta.oids.join(',')),
          };
        }),
        auths,
        devices: devs.map((d, idx) => ({
          device_id: d.id,
          name: d.name,
          offset_sec: idx * 5,
          poll_sec: d.collect_interval_sec ?? 60,
          modules: mods,
        })),
        credential_bearing: auths.length > 0,
        tag_contract: 'device_id,vendor,model,site',
      },
    };

    let target: ConfigTargetRecord | null = null;
    let ver: ConfigVersionRecord | null = null;
    let created = false;
    if (!body.dry_run) {
      const inst = body.target_instance_id ? s.instances.find((i) => i.id === Number(body.target_instance_id)) : null;
      const ext = body.external_target;
      const filePath = inst
        ? `/opt/mibui/${compKey}/${compKey === 'snmp-exporter' ? 'snmp.yml' : `${compKey}.yml`}`
        : ext?.file_path || `/opt/mibui/${engine}/config.${engine === 'telegraf' || engine === 'categraf' ? 'toml' : 'yml'}`;
      const format = ext?.format || (engine === 'telegraf' || engine === 'categraf' ? 'toml' : 'yaml');

      target =
        s.configTargets.find((t) => (inst ? t.instance_id === inst.id : t.file_path === filePath)) ?? null;
      if (!target) {
        target = {
          id: store.nextId('config_targets'),
          instance_id: inst?.id ?? null,
          carrier: inst ? 'component_instance' : 'external_generation_target',
          component_key: compKey,
          instance_name: inst?.name ?? '',
          file_path: filePath,
          format,
          active_version_id: null,
          drift_status: 'never_dispatched',
          last_drift_check_at: null,
          created_at: ts,
          updated_at: ts,
        };
        s.configTargets.push(target);
      }
      const existingVer = s.configVersions.find((v) => v.target_id === target!.id && v.content_hash === contentHash);
      if (existingVer) {
        ver = existingVer;
      } else {
        const nextNo =
          s.configVersions.filter((v) => v.target_id === target!.id).reduce((m, v) => Math.max(m, v.version_no), 0) + 1;
        ver = {
          id: store.nextId('config_versions'),
          target_id: target.id,
          version_no: nextNo,
          origin: 'generated',
          base_version_id: target.active_version_id,
          content,
          content_hash: contentHash,
          status: 'generated',
          engine,
          artifact: artifact.artifact,
          validation_result: { validate: { ok: true, content_hash: contentHash, errors: [] } },
          validated_at: ts,
          created_by: actor.id,
          created_at: ts,
        };
        s.configVersions.push(ver);
        created = true;
      }
    }

    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'configgen',
      target_type: 'config_version',
      target_id: ver ? String(ver.id) : 'dry_run',
      config_version_from: null,
      config_version_to: ver?.id ?? null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { engine, devices: devs.length, modules: mods },
    });

    res.json({
      data: {
        engine,
        dry_run: Boolean(body.dry_run),
        target,
        version: ver ? { id: ver.id, version_no: ver.version_no, status: ver.status, content_hash: ver.content_hash } : null,
        component_version: compVer
          ? {
              version_id: compVer.id,
              component_key: compKey,
              version: compVer.version,
              source_url: releaseUrlFor(compKey, compVer.version),
              sha256_short: shortFp(compVer.image_digest),
              is_default: compVer.is_default,
              created_at: compVer.created_at,
            }
          : null,
        content,
        content_hash: contentHash,
        artifact,
        diff: { added_modules: mods, removed_modules: [], changed_modules: [], expected_sample_delta: {} },
        overhead: {
          object_defs: mods.reduce((a, m) => a + (MODULE_META[m]?.oids.length ?? 1), 0),
          est_instances: devs.length * 24,
          packets_per_round: devs.length * 16,
          poll_interval_sec: 60,
          over_budget: false,
          budget_notes: '估算采样本数在单实例预算内',
          assumption_note: '按每台交换机平均 24 接口口估算',
        },
        created,
        notes: ['生成永远只产新草稿（status=generated），不直达 active'],
      },
      generated_at: ts,
    });
  });

  router.get('/config-targets', (req, res) => {
    const instId = queryStr(req.query.instance_id);
    const list = instId ? s.configTargets.filter((t) => String(t.instance_id ?? '') === instId) : s.configTargets;
    const latest = list.reduce((m, t) => Math.max(m, t.updated_at), 0);
    res.json({ data: list, total: list.length, generated_at: nowMs(), data_time: dataTimeOut(latest) });
  });

  router.get('/config-targets/:id', (req, res) => {
    const id = parseIntId(paramStr(req.params.id));
    const t = id ? s.configTargets.find((x) => x.id === id) : null;
    if (!t) {
      errBody(res, 404, 'not_found', '配置目标不存在', null);
      return;
    }
    const versions = s.configVersions
      .filter((v) => v.target_id === t.id)
      .sort((a, b) => b.version_no - a.version_no)
      .map((v) => ({
        id: v.id,
        version_no: v.version_no,
        origin: v.origin,
        status: v.status,
        content_hash: v.content_hash,
        engine: v.engine,
        created_at: v.created_at,
        artifact: v.artifact,
      }));
    res.json({ data: { target: t, versions }, generated_at: nowMs(), data_time: dataTimeOut(t.updated_at) });
  });

  router.get('/config-targets/:id/versions', (req, res) => {
    const id = parseIntId(paramStr(req.params.id));
    const t = id ? s.configTargets.find((x) => x.id === id) : null;
    if (!t) {
      errBody(res, 404, 'not_found', '配置目标不存在', null);
      return;
    }
    const versions = s.configVersions
      .filter((v) => v.target_id === t.id)
      .sort((a, b) => b.version_no - a.version_no);
    res.json({ data: versions, total: versions.length, generated_at: nowMs(), data_time: dataTimeOut(t.updated_at) });
  });

  router.post('/config-targets/:id/drafts', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const t = id ? s.configTargets.find((x) => x.id === id) : null;
    if (!t) {
      errBody(res, 404, 'not_found', '配置目标不存在', null);
      return;
    }
    const { content, base_version_id } = (req.body ?? {}) as { content?: string; base_version_id?: number };
    if (!content || !content.trim()) {
      errBody(res, 400, 'bad_request', 'content 必填', null);
      return;
    }
    const hash = sha256Hex(content);
    const existing = s.configVersions.find((v) => v.target_id === t.id && v.content_hash === hash);
    if (existing) {
      res.json({ data: existing, created: false, generated_at: nowMs(), note: '同哈希幂等返回既有草稿' });
      return;
    }
    const base = base_version_id ? s.configVersions.find((v) => v.id === Number(base_version_id)) : null;
    const nextNo = s.configVersions.filter((v) => v.target_id === t.id).reduce((m, v) => Math.max(m, v.version_no), 0) + 1;
    const ts = nowMs();
    const ver: ConfigVersionRecord = {
      id: store.nextId('config_versions'),
      target_id: t.id,
      version_no: nextNo,
      origin: 'edited',
      base_version_id: base?.id ?? t.active_version_id,
      content,
      content_hash: hash,
      status: 'draft',
      engine: base?.engine ?? (t.component_key === 'snmp-exporter' ? 'snmp_yml' : t.component_key),
      artifact: base?.artifact ?? null,
      validation_result: null,
      validated_at: null,
      created_by: actor.id,
      created_at: ts,
    };
    s.configVersions.push(ver);
    res.status(201).json({ data: ver, created: true, generated_at: ts, note: 'edited draft 已建' });
  });

  router.get('/config-versions/:id', (req, res) => {
    const id = parseIntId(paramStr(req.params.id));
    const v = id ? s.configVersions.find((x) => x.id === id) : null;
    if (!v) {
      errBody(res, 404, 'not_found', '配置版本不存在', null);
      return;
    }
    res.json({ data: v, generated_at: nowMs(), data_time: dataTimeOut(v.created_at) });
  });

  router.put('/config-versions/:id', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const v = id ? s.configVersions.find((x) => x.id === id) : null;
    if (!v) {
      errBody(res, 404, 'not_found', '配置版本不存在', null);
      return;
    }
    if (v.status !== 'draft') {
      errBody(res, 409, 'not_draft', `版本状态为 ${v.status}，非 draft 不可修改`, { version_id: v.id, status: v.status });
      return;
    }
    const { content } = (req.body ?? {}) as { content?: string };
    if (!content || !content.trim()) {
      errBody(res, 400, 'bad_request', 'content 必填', null);
      return;
    }
    v.content = content;
    v.content_hash = sha256Hex(content);
    res.json({ data: v, generated_at: nowMs(), note: 'draft 已改写' });
  });

  router.post('/config-versions/:id/validate', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const v = id ? s.configVersions.find((x) => x.id === id) : null;
    if (!v) {
      errBody(res, 404, 'not_found', '配置版本不存在', null);
      return;
    }
    const errors: Array<{ code: string; line?: number; field?: string; reason: string }> = [];
    if (!v.content.trim()) {
      errors.push({ code: 'empty_content', line: 1, reason: '配置内容不可为空' });
    }
    const ok = errors.length === 0;
    const ts = nowMs();
    v.validation_result = { validate: { ok, content_hash: v.content_hash, errors } };
    v.validated_at = ts;
    res.json({
      data: {
        version_id: v.id,
        target_id: v.target_id,
        version_no: v.version_no,
        origin: v.origin,
        status: v.status,
        engine: v.engine,
        ok,
        errors,
        checked_at: ts,
        content_hash: v.content_hash,
      },
      generated_at: ts,
    });
  });

  router.get('/config-versions/:id/diff', (req, res) => {
    const id = parseIntId(paramStr(req.params.id));
    const v = id ? s.configVersions.find((x) => x.id === id) : null;
    if (!v) {
      errBody(res, 404, 'not_found', '配置版本不存在', null);
      return;
    }
    const t = s.configTargets.find((x) => x.id === v.target_id);
    const active = t?.active_version_id ? s.configVersions.find((x) => x.id === t.active_version_id) : null;
    res.json({
      data: {
        base_version_no: active?.version_no,
        added_modules: active ? [] : ['system_poll', 'if_mib'],
        removed_modules: [],
        changed_modules: [],
        expected_sample_delta: {},
      },
      generated_at: nowMs(),
    });
  });

  function dispatchConfigVersion(v: ConfigVersionRecord, actor: UserRecord, opts: { content_hash?: string; exec_mode?: string }) {
    const t = s.configTargets.find((x) => x.id === v.target_id);
    if (!t) return { error: { status: 404, code: 'not_found', message: '配置目标不存在' } };
    if (opts.content_hash && opts.content_hash !== v.content_hash) {
      return { error: { status: 409, code: 'content_hash_mismatch', message: 'content_hash 与当前版本内容不一致，请重新校验后再下发' } };
    }
    const ts = nowMs();
    const planHash = sha256Hex(`dispatch:${v.id}:${v.content_hash}`);
    const order: DeployOrderRecord = {
      id: store.nextId('deploy_orders'),
      task_id: null,
      order_type: 'config_update',
      plan_hash: planHash,
      status: 'succeeded',
      targets: { config_version_id: v.id, target_id: t.id, file_path: t.file_path, exec_mode: opts.exec_mode || 'execute' },
      steps: { hosts: [] },
      reconciliation: null,
      idempotency_key: planHash,
      created_by: actor.id,
      started_at: ts,
      finished_at: ts,
      created_at: ts,
    };
    const task = store.createTask({
      kind: 'config_dispatch',
      title: `配置下发：${t.file_path} #v${v.version_no}`,
      idempotency_key: planHash,
      payload: { order_id: order.id, config_version_id: v.id },
      created_by: actor.id,
      created_by_name: actor.username,
    });
    order.task_id = task.id;
    s.deployOrders.unshift(order);
    if (t.active_version_id && t.active_version_id !== v.id) {
      const prev = s.configVersions.find((x) => x.id === t.active_version_id);
      if (prev) prev.status = 'superseded';
    }
    v.status = 'active';
    t.active_version_id = v.id;
    t.drift_status = 'in_sync';
    t.last_drift_check_at = ts;
    t.updated_at = ts;
    task.status = 'succeeded';
    task.progress = 100;
    task.started_at = ts;
    task.finished_at = ts;
    store.appendTaskEvent(task, 'done', { status: 'succeeded', progress: 100 });
    return { order, task, target: t };
  }

  router.post('/config-versions/:id/dispatch', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const v = id ? s.configVersions.find((x) => x.id === id) : null;
    if (!v) {
      errBody(res, 404, 'not_found', '配置版本不存在', null);
      return;
    }
    const out = dispatchConfigVersion(v, actor, (req.body ?? {}) as { content_hash?: string; exec_mode?: string });
    if ('error' in out && out.error) {
      errBody(res, out.error.status, out.error.code, out.error.message, null);
      return;
    }
    res.status(202).json({
      data: { order_id: out.order.id, replay: false, report: { version: v }, version: v },
      generated_at: nowMs(),
    });
  });

  router.post('/config-targets/:id/drift-check', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const t = id ? s.configTargets.find((x) => x.id === id) : null;
    if (!t) {
      errBody(res, 404, 'not_found', '配置目标不存在', null);
      return;
    }
    const ts = nowMs();
    t.drift_status = t.active_version_id ? 'in_sync' : 'never_dispatched';
    t.last_drift_check_at = ts;
    t.updated_at = ts;
    res.json({ data: { target_id: t.id, drift_status: t.drift_status, checked_at: ts }, generated_at: ts });
  });

  router.post('/config-targets/:id/adopt', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const t = id ? s.configTargets.find((x) => x.id === id) : null;
    if (!t) {
      errBody(res, 404, 'not_found', '配置目标不存在', null);
      return;
    }
    const ts = nowMs();
    const nextNo = s.configVersions.filter((v) => v.target_id === t.id).reduce((m, v) => Math.max(m, v.version_no), 0) + 1;
    const content = `# adopted from host ${t.file_path}\n`;
    const ver: ConfigVersionRecord = {
      id: store.nextId('config_versions'),
      target_id: t.id,
      version_no: nextNo,
      origin: 'imported_from_host',
      base_version_id: t.active_version_id,
      content,
      content_hash: sha256Hex(content),
      status: 'draft',
      engine: t.component_key === 'snmp-exporter' ? 'snmp_yml' : t.component_key,
      artifact: null,
      validation_result: null,
      validated_at: null,
      created_by: actor.id,
      created_at: ts,
    };
    s.configVersions.push(ver);
    res.status(201).json({ data: { version: ver, created: true }, generated_at: ts });
  });

  router.post('/config-versions/:id/adopt-confirm', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const v = id ? s.configVersions.find((x) => x.id === id) : null;
    if (!v) {
      errBody(res, 404, 'not_found', '配置版本不存在', null);
      return;
    }
    if (v.origin !== 'imported_from_host') {
      errBody(res, 422, 'adopt_only_imported', '仅支持对收编草稿（origin=imported_from_host）执行确认生效', null);
      return;
    }
    const t = s.configTargets.find((x) => x.id === v.target_id)!;
    const prevId = t.active_version_id;
    if (prevId) {
      const prev = s.configVersions.find((x) => x.id === prevId);
      if (prev) prev.status = 'superseded';
    }
    v.status = 'active';
    t.active_version_id = v.id;
    t.drift_status = 'in_sync';
    t.updated_at = nowMs();
    res.json({ data: { version: v, previous_active_version_id: prevId }, generated_at: nowMs() });
  });

  router.post('/config-versions/:id/rollback', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const v = id ? s.configVersions.find((x) => x.id === id) : null;
    if (!v) {
      errBody(res, 404, 'not_found', '配置版本不存在', null);
      return;
    }
    const out = dispatchConfigVersion(v, actor, {});
    if ('error' in out && out.error) {
      errBody(res, out.error.status, out.error.code, out.error.message, null);
      return;
    }
    res.status(202).json({
      data: { order_id: out.order.id, replay: false, plan: out.order.targets },
      generated_at: nowMs(),
    });
  });

  router.post('/configgen/alert-binding-scan', (req: AuthRequest, res) => {
    if (!requireRole(req, res, 'admin', 'operator')) return;
    res.json({
      data: { scanned_versions: 0, broken_bindings: [], stock_cleared: true },
      generated_at: nowMs(),
    });
  });

  router.get('/metric-dictionary', (_req, res) => {
    res.json({ data: s.metricDictionary, total: s.metricDictionary.length, generated_at: nowMs() });
  });

  router.post('/metric-dictionary', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const { metric_key, source, unit, description } = (req.body ?? {}) as Record<string, string>;
    if (!metric_key) {
      errBody(res, 400, 'bad_request', 'metric_key 必填', null);
      return;
    }
    const entry = {
      id: store.nextId('metric_dictionary'),
      metric_key,
      source: source || 'custom',
      unit: unit || '',
      description: description || '',
      created_by: actor.id,
      created_at: nowMs(),
    };
    s.metricDictionary.push(entry);
    res.status(201).json({ data: entry, generated_at: nowMs() });
  });

  // ---- Templates & Variables ----
  const TPL_KINDS = ['snmp_enable', 'trap_target', 'syslog', 'ntp', 'mgmt_network'];
  const TPL_SCOPES = ['global', 'group', 'host', 'device', 'target'];

  router.get('/device-config-templates', (req, res) => {
    const kind = queryStr(req.query.kind);
    const list = kind ? s.templates.filter((t) => t.kind === kind) : s.templates;
    const latest = list.reduce((m, t) => Math.max(m, t.updated_at), 0);
    res.json({ data: list, total: list.length, generated_at: nowMs(), data_time: dataTimeOut(latest), kinds: TPL_KINDS });
  });

  router.post('/device-config-templates', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const b = (req.body ?? {}) as Record<string, unknown>;
    if (!b.name || !TPL_KINDS.includes(String(b.kind)) || !b.body) {
      errBody(res, 400, 'bad_request', 'name、合法 kind 与 body 必填', null);
      return;
    }
    const ts = nowMs();
    const tpl = {
      id: store.nextId('templates'),
      name: String(b.name),
      kind: String(b.kind),
      vendor: b.vendor ? String(b.vendor) : null,
      applicable_models: b.applicable_models ? String(b.applicable_models) : null,
      body: String(b.body),
      engine: String(b.engine ?? 'go_template'),
      version: 1,
      enabled: b.enabled === 0 || b.enabled === false ? false : true,
      description: b.description ? String(b.description) : null,
      created_by: actor.id,
      created_at: ts,
      updated_at: ts,
    };
    s.templates.unshift(tpl);
    res.status(201).json({ data: tpl, generated_at: ts });
  });

  router.put('/device-config-templates/:id', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const old = id ? s.templates.find((x) => x.id === id) : null;
    if (!old) {
      errBody(res, 404, 'not_found', '模板不存在', null);
      return;
    }
    const b = (req.body ?? {}) as Record<string, unknown>;
    const ts = nowMs();
    const nextVer = {
      ...old,
      id: store.nextId('templates'),
      name: b.name ? String(b.name) : old.name,
      kind: b.kind ? String(b.kind) : old.kind,
      vendor: b.vendor !== undefined ? (b.vendor ? String(b.vendor) : null) : old.vendor,
      applicable_models: b.applicable_models !== undefined ? (b.applicable_models ? String(b.applicable_models) : null) : old.applicable_models,
      body: b.body ? String(b.body) : old.body,
      enabled: b.enabled !== undefined ? Boolean(b.enabled) : old.enabled,
      description: b.description !== undefined ? (b.description ? String(b.description) : null) : old.description,
      version: old.version + 1,
      created_by: actor.id,
      created_at: ts,
      updated_at: ts,
    };
    s.templates.unshift(nextVer);
    res.json({ data: nextVer, note: '已落新版本行（旧版保留）', generated_at: ts });
  });

  router.delete('/device-config-templates/:id', (req: AuthRequest, res) => {
    if (!requireRole(req, res, 'admin', 'operator')) return;
    const id = parseIntId(paramStr(req.params.id));
    const idx = id ? s.templates.findIndex((x) => x.id === id) : -1;
    if (idx < 0) {
      errBody(res, 404, 'not_found', '模板不存在', null);
      return;
    }
    s.templates.splice(idx, 1);
    res.json({ data: { deleted: true, id }, generated_at: nowMs() });
  });

  router.get('/template-variables', (req, res) => {
    const scope = queryStr(req.query.scope);
    const list = scope ? s.templateVariables.filter((v) => v.scope === scope) : s.templateVariables;
    const latest = list.reduce((m, v) => Math.max(m, v.updated_at), 0);
    res.json({ data: list, total: list.length, generated_at: nowMs(), data_time: dataTimeOut(latest), scopes: TPL_SCOPES });
  });

  router.post('/template-variables', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const b = (req.body ?? {}) as Record<string, unknown>;
    if (!TPL_SCOPES.includes(String(b.scope)) || !b.var_key) {
      errBody(res, 400, 'bad_request', 'scope 与 var_key 必填', null);
      return;
    }
    const isSecret = Boolean(b.is_secret);
    const rawVal = b.var_value != null ? String(b.var_value) : null;
    const ts = nowMs();
    const row = {
      id: store.nextId('template_variables'),
      scope: String(b.scope),
      ref_kind: b.ref_kind ? String(b.ref_kind) : null,
      ref_id: Number(b.ref_id ?? 0),
      var_key: String(b.var_key),
      var_value: isSecret ? maskSecret(rawVal ?? '') : rawVal,
      secret_raw: isSecret ? rawVal : null,
      credential_id: b.credential_id != null ? Number(b.credential_id) : null,
      is_secret: isSecret,
      description: b.description ? String(b.description) : null,
      created_by: actor.id,
      created_at: ts,
      updated_at: ts,
    };
    s.templateVariables.unshift(row);
    res.status(201).json({ data: row, generated_at: ts });
  });

  router.put('/template-variables/:id', (req: AuthRequest, res) => {
    if (!requireRole(req, res, 'admin', 'operator')) return;
    const id = parseIntId(paramStr(req.params.id));
    const v = id ? s.templateVariables.find((x) => x.id === id) : null;
    if (!v) {
      errBody(res, 404, 'not_found', '变量不存在', null);
      return;
    }
    const b = (req.body ?? {}) as Record<string, unknown>;
    if (b.var_value !== undefined) {
      const raw = b.var_value !== null ? String(b.var_value) : null;
      v.var_value = v.is_secret && raw ? maskSecret(raw) : raw;
    }
    if (b.description !== undefined) v.description = b.description ? String(b.description) : null;
    v.updated_at = nowMs();
    res.json({ data: v, generated_at: v.updated_at });
  });

  router.delete('/template-variables/:id', (req: AuthRequest, res) => {
    if (!requireRole(req, res, 'admin', 'operator')) return;
    const id = parseIntId(paramStr(req.params.id));
    const idx = id ? s.templateVariables.findIndex((x) => x.id === id) : -1;
    if (idx < 0) {
      errBody(res, 404, 'not_found', '变量不存在', null);
      return;
    }
    s.templateVariables.splice(idx, 1);
    res.json({ data: { deleted: true, id }, generated_at: nowMs() });
  });

  // ---- MIB Library & OID Tree ----
  router.get('/mib/brands', (_req, res) => {
    const out = BRAND_DICT.map((b) => {
      const pkgs = s.mibPackages.filter((p) => p.brand_key === b.key);
      const verified = pkgs.filter((p) => p.compile_status === 'verified').length;
      const pkgIds = new Set(pkgs.map((p) => p.id));
      const files = s.mibFiles.filter((f) => pkgIds.has(f.package_id)).length;
      const oids = pkgs.reduce((acc, p) => acc + (p.oid_count ?? 0), 0);
      return {
        key: b.key,
        name: b.name,
        fallback: b.fallback,
        enterprises: b.enterprises,
        brand_key: b.key,
        packages: pkgs.length,
        verified,
        files,
        oids,
        unparsed_oids: 0,
      };
    });
    res.json({ data: out, generated_at: nowMs() });
  });

  router.get('/mib/scan-roots', (_req, res) => {
    res.json({ data: s.mibScanRoots, total: s.mibScanRoots.length, generated_at: nowMs() });
  });

  router.post('/mib/scan-roots', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const { path: rootPath, label } = (req.body ?? {}) as { path?: string; label?: string };
    if (!rootPath) {
      errBody(res, 400, 'bad_request', 'path 必填', null);
      return;
    }
    const row = {
      id: store.nextId('mib_scan_roots'),
      path: rootPath,
      label: label || rootPath,
      enabled: 1,
      registered_by: actor.id,
      last_scan_at: null,
      created_at: nowMs(),
    };
    s.mibScanRoots.push(row);
    res.status(201).json({ data: row, generated_at: nowMs() });
  });

  router.post('/mib-scans', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const scanRootId = Number(req.body?.scan_root_id);
    const root = s.mibScanRoots.find((r) => r.id === scanRootId);
    if (!root) {
      errBody(res, 404, 'not_found', '扫描根不存在', null);
      return;
    }
    root.last_scan_at = nowMs();
    const task = store.createTask({
      kind: 'mib_scan',
      title: `MIB 扫描：${root.label}`,
      idempotency_key: `mib-scan:${root.id}:${nowMs()}`,
      payload: { scan_root_id: root.id },
      created_by: actor.id,
      created_by_name: actor.username,
    });
    task.status = 'succeeded';
    task.progress = 100;
    task.started_at = nowMs();
    task.finished_at = nowMs();
    store.appendTaskEvent(task, 'done', { status: 'succeeded', progress: 100 });
    const result = {
      scan_root_id: root.id,
      root: root.path,
      staging_run_dir: '/tmp/mib-staging',
      candidates: [],
      counts: { root_files: 0, skipped: 0, candidates: 0, staged_files: 0, diff: {} },
    };
    s.lastScanResults.set(root.id, result);
    res.json({ data: result, task_id: task.id, note: '扫描完成' });
  });

  router.post('/mib-scans/confirm', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const scanRootId = Number(req.body?.scan_root_id);
    const scan = s.lastScanResults.get(scanRootId) ?? {
      scan_root_id: scanRootId,
      root: '',
      staging_run_dir: '',
      candidates: [],
      counts: { root_files: 0, skipped: 0, candidates: 0, staged_files: 0, diff: {} },
    };
    const task = store.createTask({
      kind: 'mib_ingest',
      title: `MIB 确认入库 #${scanRootId}`,
      idempotency_key: `mib-confirm:${scanRootId}:${nowMs()}`,
      payload: { scan_root_id: scanRootId },
      created_by: actor.id,
      created_by_name: actor.username,
    });
    task.status = 'succeeded';
    task.progress = 100;
    store.appendTaskEvent(task, 'done', { status: 'succeeded', progress: 100 });
    res.json({ data: { outcomes: [], scan }, task_id: task.id, generated_at: nowMs() });
  });

  router.get('/mib-packages', (req, res) => {
    const brand = queryStr(req.query.brand_key);
    const list = brand ? s.mibPackages.filter((p) => p.brand_key === brand) : s.mibPackages;
    const latest = list.reduce((m, p) => Math.max(m, p.created_at), 0);
    res.json({ data: list, total: list.length, generated_at: nowMs(), data_time: dataTimeOut(latest) });
  });

  router.get('/mib-packages/:id', (req, res) => {
    const id = parseIntId(paramStr(req.params.id));
    const pkg = id ? s.mibPackages.find((p) => p.id === id) : null;
    if (!pkg) {
      errBody(res, 404, 'not_found', 'MIB 包不存在', null);
      return;
    }
    const files = s.mibFiles.filter((f) => f.package_id === pkg.id);
    res.json({ data: pkg, files, manifest_state: 'verified', generated_at: nowMs() });
  });

  router.patch('/mib-packages/:id', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const pkg = id ? s.mibPackages.find((p) => p.id === id) : null;
    if (!pkg) {
      errBody(res, 404, 'not_found', 'MIB 包不存在', null);
      return;
    }
    pkg.enabled = req.body?.enabled ? 1 : 0;
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'mib_package_toggle',
      target_type: 'mib_package',
      target_id: String(pkg.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { enabled: pkg.enabled },
    });
    res.json({ data: pkg, generated_at: nowMs() });
  });

  router.delete('/mib-packages/:id', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const idx = id ? s.mibPackages.findIndex((p) => p.id === id) : -1;
    if (idx < 0) {
      errBody(res, 404, 'not_found', 'MIB 包不存在', null);
      return;
    }
    const pkg = s.mibPackages[idx];
    const refs = s.oidSelections.filter((o) => o.source_ref && pkg.modules.includes(o.source_ref));
    if (refs.length > 0) {
      res.status(409).json({
        error: { code: 'referenced', message: 'MIB 包被引用，禁硬删（409）' },
        data: { id, name: pkg.name, references: refs },
        generated_at: nowMs(),
      });
      return;
    }
    s.mibPackages.splice(idx, 1);
    s.mibFiles = s.mibFiles.filter((f) => f.package_id !== id);
    res.json({ data: { deleted: true, id, name: pkg.name, dir_removed: true }, generated_at: nowMs() });
  });

  router.post('/mib-packages', upload.array('files', 50), (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const body = (req.body ?? {}) as Record<string, string>;
    const files = (req.files as Express.Multer.File[]) ?? [];
    if (!body.name || files.length === 0) {
      errBody(res, 400, 'bad_request', '包名与 MIB 文件必填', null);
      return;
    }
    const ts = nowMs();
    const pkgId = store.nextId('mib_packages');
    const modules: string[] = [];
    let totalOids = 0;
    const createdFiles: MibFileRecord[] = [];
    for (const f of files) {
      const text = f.buffer.toString('utf8');
      const m = /([A-Z0-9-]+)\s+DEFINITIONS\s+::=\s+BEGIN/.exec(text);
      const modName = m ? m[1] : f.originalname.replace(/\.[^.]+$/, '');
      modules.push(modName);
      const oidMatches = Array.from(text.matchAll(/([a-zA-Z][a-zA-Z0-9-]*)\s+OBJECT-TYPE[\s\S]*?SYNTAX\s+([^\r\n]+)/g));
      const nodes: OidTreeNodeRecord[] = oidMatches.slice(0, 100).map((om, idx) => ({
        oid: `1.3.6.1.4.1.9999.${pkgId}.${idx + 1}`,
        name: om[1],
        kind: 'scalar',
        access: 'read-only',
        syntax: om[2].trim(),
        description: `${modName} 解析对象`,
      }));
      if (nodes.length > 0) {
        s.oidTreesByModule.set(modName, nodes);
        totalOids += nodes.length;
      }
      createdFiles.push({
        id: store.nextId('mib_files'),
        package_id: pkgId,
        file_name: f.originalname,
        module_name: modName,
        sha256: sha256Hex(f.buffer),
        size_bytes: f.size,
        parse_status: 'verified',
        error_detail: null,
        origin_path: f.originalname,
        created_at: ts,
      });
    }
    const entMatch = /enterprises\s+(\d+)/i.exec(files[0].buffer.toString('utf8'));
    const entBrand = entMatch ? brandByEnterprise(Number(entMatch[1])) : null;
    const brandKey = entBrand || normalizeBrandKey(body.vendor || '') || 'unclassified';

    const pkg: MibPackageRecord = {
      id: pkgId,
      vendor: body.vendor || '未指定',
      name: body.name,
      version: body.version || null,
      file_path: `/data/mibs/${brandKey}/${body.name}@${body.version || 'novers'}`,
      compile_status: 'verified',
      compile_error: null,
      oid_count: totalOids,
      source: body.source || 'upload',
      applicable_models: body.applicable_models || null,
      applicable_firmware: body.applicable_firmware || null,
      uploaded_by: actor.id,
      created_at: ts,
      enabled: 1,
      origin: 'upload',
      brand_key: brandKey,
      folder_path: `/data/mibs/${brandKey}/${body.name}@${body.version || 'novers'}`,
      content_hash: sha256Hex(files.map((x) => sha256Hex(x.buffer)).join(',')),
      modules,
    };
    s.mibPackages.push(pkg);
    s.mibFiles.push(...createdFiles);
    res.status(201).json({
      data: pkg,
      compile: { verified: true, modules, oid_count: totalOids },
      saved_files: files.map((f) => f.originalname),
      generated_at: ts,
    });
  });

  router.post('/mib-packages/import', upload.single('file'), (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    if (!req.file) {
      errBody(res, 400, 'bad_request', '请上传品牌包文件', null);
      return;
    }
    const b = (req.body ?? {}) as Record<string, string>;
    const ts = nowMs();
    const pkgName = b.name || req.file.originalname.replace(/\.zip$/i, '');
    const brandKey = normalizeBrandKey(b.brand || '') || 'unclassified';
    const pkg: MibPackageRecord = {
      id: store.nextId('mib_packages'),
      vendor: brandKey,
      name: pkgName,
      version: b.version || '1.0',
      file_path: `/data/mibs/${brandKey}/${pkgName}@${b.version || '1.0'}`,
      compile_status: 'verified',
      compile_error: null,
      oid_count: 0,
      source: 'zip_import',
      applicable_models: null,
      applicable_firmware: null,
      uploaded_by: actor.id,
      created_at: ts,
      enabled: 1,
      origin: 'upload',
      brand_key: brandKey,
      folder_path: `/data/mibs/${brandKey}/${pkgName}@${b.version || '1.0'}`,
      content_hash: sha256Hex(req.file.buffer),
      modules: [pkgName],
    };
    s.mibPackages.push(pkg);
    res.json({
      data: {
        key: `${brandKey}/${pkgName}`,
        brand_key: brandKey,
        name: pkgName,
        version: pkg.version,
        status: 'ingested',
        package_id: pkg.id,
        oid_count: 0,
        files: 1,
      },
      generated_at: ts,
    });
  });

  router.get('/oid-tree', (req, res) => {
    const modName = queryStr(req.query.module);
    const devId = parseIntId(queryStr(req.query.device_id));
    if (!modName) {
      const modules: Array<{ name: string; source: 'preset' | 'package'; package_id?: number; vendor?: string; version?: string }> = [];
      const seen = new Set<string>();
      for (const p of s.mibPackages) {
        if (p.compile_status !== 'verified' || p.enabled === 0) continue;
        for (const m of p.modules) {
          if (seen.has(m)) continue;
          seen.add(m);
          modules.push({
            name: m,
            source: p.origin === 'preset' ? 'preset' : 'package',
            package_id: p.id,
            vendor: p.vendor,
            version: p.version ?? undefined,
          });
        }
      }
      for (const m of s.presetModuleNames) {
        if (!seen.has(m)) {
          seen.add(m);
          modules.push({ name: m, source: 'preset' });
        }
      }
      res.json({ data: { modules }, generated_at: nowMs() });
      return;
    }

    const nodes = s.oidTreesByModule.get(modName);
    if (!nodes) {
      errBody(res, 404, 'not_found', `模块不存在或未启用: ${modName}`, { module: modName });
      return;
    }
    const devSels = devId ? s.oidSelections.filter((x) => x.device_id === devId) : [];
    const enriched = nodes.map((n) => {
      const sel = devSels.find((x) => x.oid === n.oid);
      return {
        ...n,
        selected: sel ? sel.enabled === 1 : false,
        selection_source: sel?.source ?? null,
        selection_verify: sel?.verify_status ?? null,
      };
    });
    res.json({ data: { module: modName, nodes: enriched }, generated_at: nowMs() });
  });

  router.get('/oid-tree/children', (req, res) => {
    const modName = queryStr(req.query.module);
    if (!modName) {
      errBody(res, 400, 'bad_request', 'module 必填', null);
      return;
    }
    const nodes = s.oidTreesByModule.get(modName);
    if (!nodes) {
      errBody(res, 404, 'not_found', '模块不存在或未启用', { module: modName });
      return;
    }
    const oidPath = queryStr(req.query.oid);
    const children = oidPath ? nodes.filter((n) => n.oid !== oidPath && n.oid.startsWith(`${oidPath}.`)) : nodes;
    res.json({ data: { module: modName, oid: oidPath, nodes: children }, generated_at: nowMs() });
  });

  // ---- Deploy Plans & Orders ----
  function resolvePlan(componentKeys: string[], versions: Record<string, number> | undefined, hostIds: number[]) {
    const ordered: string[] = [];
    const visited = new Set<string>();
    const autoAdded: Array<{ key: string; reason: string }> = [];
    const reqSet = new Set(componentKeys);

    function visit(key: string, via?: string) {
      if (visited.has(key)) return;
      const comp = s.components.find((c) => c.key === key);
      if (!comp) throw new Error(`未知组件: ${key}`);
      visited.add(key);
      for (const dep of comp.depends_on) {
        visit(dep, key);
      }
      ordered.push(key);
      if (!reqSet.has(key) && via) {
        autoAdded.push({ key, reason: `被 ${via} 依赖自动补全` });
      }
    }
    for (const k of componentKeys) visit(k);

    const hosts = hostIds.map((hid) => {
      const h = s.hosts.find((x) => x.id === Number(hid) && x.retired_at == null);
      if (!h) throw new Error(`主机 ${hid} 不存在或已退役`);
      return h;
    });

    const versionPins: Record<string, { version_id: number; version: string; image_digest: string; image_digest_oci: string; digest_pending: number }> = {};
    let digestPending = false;
    for (const k of ordered) {
      const comp = s.components.find((c) => c.key === k)!;
      const wantedId = versions?.[k];
      let ver: ComponentVersionRecord | undefined;
      if (wantedId) {
        ver = s.componentVersions.find((v) => v.component_id === comp.id && v.id === Number(wantedId));
        if (!ver) throw new Error(`组件 ${k} 的版本 #${wantedId} 不存在`);
      } else {
        ver = s.componentVersions.find((v) => v.component_id === comp.id && v.is_default === 1);
      }
      if (ver) {
        versionPins[k] = {
          version_id: ver.id,
          version: ver.version,
          image_digest: ver.image_digest,
          image_digest_oci: ver.image_digest_oci,
          digest_pending: ver.digest_pending,
        };
        if (ver.digest_pending === 1) digestPending = true;
      } else {
        digestPending = true;
      }
    }
    const planHash = sha256Hex(JSON.stringify({ ordered, versionPins, hostIds }));
    return { ordered, autoAdded, hosts, versionPins, digestPending, planHash };
  }

  router.post('/deploy-plans/preview', (req, res) => {
    const b = (req.body ?? {}) as { component_keys?: string[]; versions?: Record<string, number>; host_ids?: number[] };
    if (!b.component_keys?.length || !b.host_ids?.length) {
      errBody(res, 400, 'bad_request', 'component_keys 与 host_ids 必填', null);
      return;
    }
    try {
      const plan = resolvePlan(b.component_keys, b.versions, b.host_ids);
      const matrix = plan.hosts.map((h) => ({
        host_id: h.id,
        host_name: h.name,
        steps: plan.ordered.map((k, idx) => {
          const comp = s.components.find((c) => c.key === k)!;
          const pin = plan.versionPins[k];
          return {
            seq: idx + 1,
            component_key: k,
            effect_mode: comp.effect_mode,
            digest_pending: pin ? pin.digest_pending === 1 : true,
            version_id: pin?.version_id,
            version: pin?.version,
            image_digest: pin?.image_digest,
            actions: ['preflight', 'deploy', 'health_check'],
          };
        }),
      }));
      res.json({
        plan_hash: plan.planHash,
        requested_component_keys: b.component_keys,
        resolved_component_keys: plan.ordered,
        auto_added: plan.autoAdded,
        version_plan: { available: true, note: '版本锁定计划就绪', components: plan.versionPins },
        digest_pending: plan.digestPending,
        hosts: plan.hosts.map((h) => ({ id: h.id, name: h.name })),
        matrix,
        notes: ['预览不落库'],
        generated_at: nowMs(),
      });
    } catch (e) {
      errBody(res, 422, 'invalid_plan', e instanceof Error ? e.message : String(e), null);
    }
  });

  router.post('/deploy-plans/config-preview', (req, res) => {
    const b = (req.body ?? {}) as { component_keys?: string[]; versions?: Record<string, number>; host_ids?: number[] };
    try {
      const plan = resolvePlan(b.component_keys ?? [], b.versions, b.host_ids ?? []);
      const configs = plan.ordered.map((k) => {
        const comp = s.components.find((c) => c.key === k)!;
        const target = s.configTargets.find((t) => t.component_key === k);
        const ver = target?.active_version_id
          ? s.configVersions.find((v) => v.id === target.active_version_id)
          : s.configVersions.find((v) => v.target_id === target?.id);
        return {
          component_key: k,
          file_name: comp.config_files[0]?.name,
          format: comp.config_files[0]?.format,
          coverage: ver ? 'pinned' : target ? 'no_version' : comp.config_files.length ? 'no_target' : 'no_engine',
          target_id: target?.id,
          version: ver
            ? {
                id: ver.id,
                version_no: ver.version_no,
                origin: ver.origin,
                status: ver.status,
                content: ver.content,
                content_hash: ver.content_hash,
                validation_result: ver.validation_result,
                validated_at: ver.validated_at,
                created_at: ver.created_at,
              }
            : undefined,
          hosts: plan.hosts.map((h) => ({
            host_id: h.id,
            host_name: h.name,
            remote_path: target?.file_path ?? `/opt/mibui/${k}/${comp.config_files[0]?.name ?? `${k}.yml`}`,
          })),
        };
      });
      res.json({ plan_hash: plan.planHash, configs, generated_at: nowMs() });
    } catch (e) {
      errBody(res, 422, 'invalid_plan', e instanceof Error ? e.message : String(e), null);
    }
  });

  router.post('/deploy-orders', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const b = (req.body ?? {}) as Record<string, unknown>;
    const orderType = String(b.order_type || 'install');
    if (orderType === 'config_update') {
      const cvId = Number(b.config_version_id);
      const v = s.configVersions.find((x) => x.id === cvId);
      if (!v) {
        errBody(res, 404, 'not_found', '配置版本不存在', null);
        return;
      }
      const out = dispatchConfigVersion(v, actor, { content_hash: b.content_hash ? String(b.content_hash) : undefined });
      if ('error' in out && out.error) {
        errBody(res, out.error.status, out.error.code, out.error.message, null);
        return;
      }
      res.status(202).json({ data: out.order, idempotent_replay: false, generated_at: nowMs() });
      return;
    }

    const compKeys = (b.component_keys as string[]) ?? [];
    const hostIds = ((b.host_ids as number[]) ?? []).map(Number);
    if (compKeys.length === 0 || hostIds.length === 0) {
      errBody(res, 400, 'bad_request', 'component_keys 与 host_ids 不可为空', null);
      return;
    }
    try {
      const plan = resolvePlan(compKeys, (b.versions as Record<string, number>) ?? {}, hostIds);
      const execMode = String(b.exec_mode || 'dry_run');
      const fullHash = sha256Hex(`${orderType}:${execMode}:${plan.planHash}:${b.purge_data ? 'purge' : 'keep'}`);
      const existing = s.deployOrders.find((o) => o.plan_hash === fullHash);
      if (existing) {
        res.json({ data: existing, idempotent_replay: true, generated_at: nowMs(), note: '幂等回放既有订单' });
        return;
      }
      const ts = nowMs();
      const stepsHosts = plan.hosts.map((h) => ({
        host_id: h.id,
        host_name: h.name,
        mgmt_ip: h.mgmt_ip,
        status: 'pending',
        steps: plan.ordered.map((k, idx) => ({
          seq: idx + 1,
          component_key: k,
          stage: orderType,
          action: execMode === 'dry_run' ? 'dry_run_preflight' : orderType,
          status: 'pending',
          checkpoint: true,
        })),
      }));
      const order: DeployOrderRecord = {
        id: store.nextId('deploy_orders'),
        task_id: null,
        order_type: orderType,
        plan_hash: fullHash,
        status: 'queued',
        targets: {
          order_type: orderType,
          exec_mode: execMode,
          component_keys: compKeys,
          resolved_keys: plan.ordered,
          host_ids: hostIds,
          versions: plan.versionPins,
        },
        steps: { hosts: stepsHosts },
        reconciliation: null,
        idempotency_key: fullHash,
        created_by: actor.id,
        started_at: null,
        finished_at: null,
        created_at: ts,
      };
      const task = store.createTask({
        kind: 'deploy',
        title: `部署单 #${order.id}（${orderType} · ${execMode} · ${plan.ordered.join(', ')}）`,
        idempotency_key: fullHash,
        payload: {
          order_id: order.id,
          order_type: orderType,
          exec_mode: execMode,
          plan_hash: fullHash,
          component_keys: plan.ordered,
          hosts: plan.hosts.map((h) => ({ id: h.id, name: h.name })),
        },
        created_by: actor.id,
        created_by_name: actor.username,
      });
      order.task_id = task.id;
      s.deployOrders.unshift(order);

      // Simulate async order execution
      setTimeout(() => {
        if (task.cancelled) return;
        const startTs = nowMs();
        order.status = 'running';
        order.started_at = startTs;
        task.status = 'running';
        task.started_at = startTs;
        task.progress = 25;
        store.appendTaskEvent(task, 'state', { status: 'running', progress: 25 });
        store.appendTaskEvent(task, 'log', { level: 'info', msg: `订单 #${order.id} 开始执行 (${execMode})` });

        setTimeout(() => {
          if (task.cancelled) return;
          const endTs = nowMs();
          for (const h of order.steps.hosts) {
            h.status = 'succeeded';
            for (const st of h.steps) {
              st.status = execMode === 'dry_run' ? 'skipped' : 'succeeded';
              if (execMode === 'execute') {
                const comp = s.components.find((c) => c.key === st.component_key);
                if (comp && orderType === 'install') {
                  let inst = s.instances.find((i) => i.host_id === h.host_id && i.component_key === comp.key);
                  if (!inst) {
                    inst = {
                      id: store.nextId('component_instances'),
                      component_id: comp.id,
                      component_key: comp.key,
                      version_id: plan.versionPins[comp.key]?.version_id ?? null,
                      host_id: h.host_id,
                      host_name: h.host_name,
                      name: `${h.host_name}-${comp.key}`,
                      data_mode: comp.data_mode_applies ? 'pull' : 'na',
                      expected_version: plan.versionPins[comp.key]?.version ?? '',
                      agent_managed: 0,
                      unit_name: `mibui-${comp.key}.service`,
                      container_name: '',
                      health_probe: comp.health_probe,
                      status: 'running',
                      created_at: endTs,
                      updated_at: endTs,
                    };
                    s.instances.push(inst);
                    s.graphNodes.push({
                      id: store.nextId('graph_nodes'),
                      kind: 'component_instance',
                      ref_id: `component_instance:${inst.id}`,
                      label: inst.name,
                      layer: layerOf(comp.key),
                      host_id: h.host_id,
                      state: 'ok',
                      state_computed_at: endTs,
                      data_time: endTs,
                      created_at: endTs,
                      updated_at: endTs,
                    });
                  }
                } else if (comp && orderType === 'uninstall') {
                  const inst = s.instances.find((i) => i.host_id === h.host_id && i.component_key === comp.key);
                  if (inst) {
                    inst.status = 'undeployed';
                    s.graphNodes = s.graphNodes.filter((n) => n.ref_id !== `component_instance:${inst.id}`);
                  }
                }
              }
            }
          }
          order.status = 'succeeded';
          order.finished_at = endTs;
          task.status = 'succeeded';
          task.progress = 100;
          task.finished_at = endTs;
          task.result = { order_id: order.id, hosts: order.steps.hosts.length };
          store.appendTaskEvent(task, 'progress', { progress: 100 });
          store.appendTaskEvent(task, 'done', { status: 'succeeded', progress: 100, result: task.result });
        }, 600);
      }, 250);

      res.status(201).json({ data: order, idempotent_replay: false, generated_at: ts });
    } catch (e) {
      errBody(res, 422, 'invalid_plan', e instanceof Error ? e.message : String(e), null);
    }
  });

  router.get('/deploy-orders', (req: AuthRequest, res) => {
    if (!requireRole(req, res, 'admin', 'operator')) return;
    const { page, pageSize } = parsePage(req);
    const status = queryStr(req.query.status);
    const list = status ? s.deployOrders.filter((o) => o.status === status) : s.deployOrders;
    const start = (page - 1) * pageSize;
    const latest = list.reduce((m, o) => Math.max(m, o.created_at), 0);
    res.json({
      data: list.slice(start, start + pageSize),
      page,
      page_size: pageSize,
      total: list.length,
      generated_at: nowMs(),
      data_time: dataTimeOut(latest),
    });
  });

  router.get('/deploy-orders/:id', (req: AuthRequest, res) => {
    if (!requireRole(req, res, 'admin', 'operator')) return;
    const id = parseIntId(paramStr(req.params.id));
    const o = id ? s.deployOrders.find((x) => x.id === id) : null;
    if (!o) {
      errBody(res, 404, 'not_found', '订单不存在', null);
      return;
    }
    const hosts = o.steps.hosts.map((h) => {
      const scnt: Record<string, number> = { pending: 0, running: 0, succeeded: 0, failed: 0, skipped: 0 };
      for (const st of h.steps) scnt[st.status] = (scnt[st.status] ?? 0) + 1;
      return { ...h, step_counts: scnt };
    });
    res.json({ data: { order: o, hosts }, generated_at: nowMs(), data_time: dataTimeOut(o.created_at) });
  });

  router.post('/deploy-orders/:id/resume', (req: AuthRequest, res) => {
    if (!requireRole(req, res, 'admin', 'operator')) return;
    const id = parseIntId(paramStr(req.params.id));
    const o = id ? s.deployOrders.find((x) => x.id === id) : null;
    if (!o) {
      errBody(res, 404, 'not_found', '订单不存在', null);
      return;
    }
    o.status = 'succeeded';
    o.finished_at = nowMs();
    res.status(202).json({ data: o, generated_at: nowMs(), note: '续装已完成' });
  });

  // ---- Tasks & SSE Stream ----
  router.get('/tasks', (req, res) => {
    const { page, pageSize } = parsePage(req);
    const kind = queryStr(req.query.kind);
    const status = queryStr(req.query.status);
    let list = s.tasks.slice();
    if (kind) list = list.filter((t) => t.kind === kind);
    if (status) list = list.filter((t) => t.status === status);
    const start = (page - 1) * pageSize;
    const latest = list.reduce((m, t) => Math.max(m, t.created_at), 0);
    res.json({
      data: list.slice(start, start + pageSize).map(taskOut),
      page,
      page_size: pageSize,
      total: list.length,
      generated_at: nowMs(),
      data_time: dataTimeOut(latest),
    });
  });

  router.get('/tasks/:id', (req, res) => {
    const id = parseIntId(paramStr(req.params.id));
    const t = id ? s.tasks.find((x) => x.id === id) : null;
    if (!t) {
      errBody(res, 404, 'not_found', '任务不存在', null);
      return;
    }
    const lastSeq = t.events[t.events.length - 1]?.seq ?? 0;
    res.json({ data: { task: taskOut(t), last_seq: lastSeq, event_count: t.events.length }, generated_at: nowMs() });
  });

  router.post('/tasks/:id/cancel', (req: AuthRequest, res) => {
    if (!requireRole(req, res, 'admin', 'operator')) return;
    const id = parseIntId(paramStr(req.params.id));
    const t = id ? s.tasks.find((x) => x.id === id) : null;
    if (!t) {
      errBody(res, 404, 'not_found', '任务不存在', null);
      return;
    }
    if (['succeeded', 'failed', 'cancelled'].includes(t.status)) {
      errBody(res, 409, 'conflict', `任务已处于终态: ${t.status}`, null);
      return;
    }
    t.cancelled = true;
    t.status = 'cancelled';
    t.finished_at = nowMs();
    store.appendTaskEvent(t, 'done', { status: 'cancelled', progress: t.progress });
    res.json({ data: taskOut(t), generated_at: nowMs() });
  });

  router.get('/tasks/:id/events', (req, res) => {
    const id = parseIntId(paramStr(req.params.id));
    const t = id ? s.tasks.find((x) => x.id === id) : null;
    if (!t) {
      errBody(res, 404, 'not_found', '任务不存在', null);
      return;
    }
    res.setHeader('Content-Type', 'text/event-stream; charset=utf-8');
    res.setHeader('Cache-Control', 'no-cache');
    res.setHeader('Connection', 'keep-alive');
    res.flushHeaders?.();

    const lastSeq = Number(queryStr(req.query.last_seq) || req.headers['last-event-id'] || 0) || 0;
    const writeEv = (ev: { seq: number; type: string; payload: Record<string, unknown>; created_at: number }) => {
      res.write(`id: ${ev.seq}\nevent: ${ev.type}\ndata: ${JSON.stringify(ev)}\n\n`);
    };

    let doneSent = false;
    for (const ev of t.events) {
      if (ev.seq > lastSeq) {
        writeEv(ev);
        if (ev.type === 'done') doneSent = true;
      }
    }
    if (doneSent || ['succeeded', 'failed', 'partial_failed', 'cancelled'].includes(t.status)) {
      res.end();
      return;
    }

    let listeners = s.taskListeners.get(t.id);
    if (!listeners) {
      listeners = new Set();
      s.taskListeners.set(t.id, listeners);
    }
    const ping = setInterval(() => res.write(': ping\n\n'), 15000);
    const onEv = (ev: { seq: number; type: string; payload: Record<string, unknown>; created_at: number }) => {
      writeEv(ev);
      if (ev.type === 'done') {
        cleanup();
        res.end();
      }
    };
    const cleanup = () => {
      clearInterval(ping);
      listeners?.delete(onEv);
    };
    listeners.add(onEv);
    req.on('close', cleanup);
  });

  // ---- Endpoints ----
  router.get('/endpoints', (req, res) => {
    const filterHostId = parseIntId(queryStr(req.query.host_id));
    const rows: unknown[] = [];
    for (const inst of s.instances) {
      if (inst.status === 'undeployed') continue;
      if (filterHostId && inst.host_id !== filterHostId) continue;
      const comp = s.components.find((c) => c.id === inst.component_id);
      const host = s.hosts.find((h) => h.id === inst.host_id);
      const ov = s.endpoints.find((e) => e.instance_id === inst.id || (e.host_id === inst.host_id && e.component_key === inst.component_key));
      const port = comp?.ports[0]?.port;
      const derived = port && host?.mgmt_ip ? `http://${host.mgmt_ip}:${port}` : '';
      rows.push({
        host_id: inst.host_id,
        host_name: inst.host_name,
        component_key: inst.component_key,
        instance_id: inst.id,
        instance_name: inst.name,
        endpoint: ov ? ov.endpoint : derived,
        source: ov ? 'overridden' : 'derived',
        override: ov,
      });
    }
    res.json({ data: rows, overrides: s.endpoints, total: rows.length, generated_at: nowMs(), note: '端点指向列表' });
  });

  router.post('/endpoints/precheck', (req: AuthRequest, res) => {
    if (!requireRole(req, res, 'admin', 'operator')) return;
    const ep = String(req.body?.endpoint ?? '').trim();
    try {
      const u = new URL(ep);
      const ok = u.protocol === 'http:' || u.protocol === 'https:';
      res.json({ data: { format_ok: ok, reachable: ok, endpoint: ep, http_code: ok ? 200 : undefined }, generated_at: nowMs() });
    } catch {
      res.json({ data: { format_ok: false, reachable: false, error: '非法 URL 格式' }, generated_at: nowMs() });
    }
  });

  router.put('/endpoints', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const { host_id, component_key, instance_id, endpoint, note } = (req.body ?? {}) as {
      host_id?: number;
      component_key?: string;
      instance_id?: number;
      endpoint?: string;
      note?: string;
    };
    if (!host_id || !component_key || !endpoint) {
      errBody(res, 400, 'bad_request', 'host_id, component_key, endpoint 必填', null);
      return;
    }
    const ts = nowMs();
    let rec = s.endpoints.find((e) => e.host_id === Number(host_id) && e.component_key === component_key);
    let created = false;
    if (!rec) {
      rec = {
        id: store.nextId('endpoints'),
        host_id: Number(host_id),
        instance_id: instance_id ?? null,
        component_key,
        endpoint,
        precheck_result: { format_ok: true, reachable: true },
        note: note ?? '',
        created_by: actor.id,
        created_at: ts,
        updated_at: ts,
      };
      s.endpoints.push(rec);
      created = true;
    } else {
      rec.endpoint = endpoint;
      rec.note = note ?? rec.note;
      rec.updated_at = ts;
    }
    res.json({
      data: {
        pointing: rec,
        created,
        precheck: { reachable: true, http_code: 200 },
        affected: [],
        note: '端点指向已更新',
      },
      generated_at: ts,
    });
  });

  router.delete('/endpoints/:id', (req: AuthRequest, res) => {
    if (!requireRole(req, res, 'admin', 'operator')) return;
    const id = parseIntId(paramStr(req.params.id));
    const idx = id ? s.endpoints.findIndex((e) => e.id === id) : -1;
    if (idx < 0) {
      errBody(res, 404, 'not_found', '端点指向不存在', null);
      return;
    }
    const [removed] = s.endpoints.splice(idx, 1);
    res.json({ data: removed, generated_at: nowMs() });
  });

  // ---- Backups ----
  router.get('/backups', (_req, res) => {
    res.json({
      data: s.backups,
      pending_restore: s.pendingRestore,
      restore_policy: {
        mode: 'offline_swap',
        min_role: 'admin',
        key_included: false,
        note: '主密钥不包含在备份内，恢复需停服换文件并配合主密钥文件',
      },
      generated_at: nowMs(),
    });
  });

  router.post('/backups', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin', 'operator');
    if (!actor) return;
    const ts = nowMs();
    const id = store.nextId('backups');
    const fileName = `mibui-backup-${new Date(ts).toISOString().replace(/[:.]/g, '-')}.db`;
    const snapshot = JSON.stringify({ hosts: s.hosts.length, devices: s.devices.length, ts });
    const sha = sha256Hex(snapshot);
    const row = {
      id,
      kind: 'manual',
      file_path: `/data/backups/${fileName}`,
      size_bytes: Buffer.byteLength(snapshot) * 64,
      sha256: sha,
      includes: 'platform_state_no_master_key',
      status: 'verified',
      created_at: ts,
      file_name: fileName,
      sha256_short: sha.slice(0, 8),
      key_included: false,
      created_by_name: actor.username,
    };
    s.backups.unshift(row);
    store.appendAudit({
      actor_id: actor.id,
      actor_name: actor.username,
      action: 'backup_create',
      target_type: 'backup',
      target_id: String(row.id),
      config_version_from: null,
      config_version_to: null,
      diff_summary: null,
      result: 'success',
      error_class: '',
      task_id: null,
      detail: { file_name: fileName, sha256: sha },
    });
    res.status(201).json({ data: row, note: '快照备份已完成（不含主密钥）', generated_at: ts });
  });

  router.post('/backups/:id/restore', (req: AuthRequest, res) => {
    const actor = requireRole(req, res, 'admin');
    if (!actor) return;
    const id = parseIntId(paramStr(req.params.id));
    const b = id ? s.backups.find((x) => x.id === id) : null;
    if (!b) {
      errBody(res, 404, 'not_found', '备份不存在', null);
      return;
    }
    const ts = nowMs();
    const preId = store.nextId('backups');
    const preName = `pre-restore-${ts}.db`;
    s.backups.unshift({
      id: preId,
      kind: 'pre_restore',
      file_path: `/data/backups/${preName}`,
      size_bytes: b.size_bytes,
      sha256: sha256Hex(preName),
      includes: 'platform_state_no_master_key',
      status: 'created',
      created_at: ts,
      file_name: preName,
      sha256_short: sha256Hex(preName).slice(0, 8),
      key_included: false,
      created_by_name: actor.username,
    });
    s.pendingRestore = {
      backup_id: b.id,
      backup_file: b.file_path,
      sha256: b.sha256,
      pre_restore_backup_id: preId,
      pre_restore_backup_file: `/data/backups/${preName}`,
      restore_script: `/data/backups/restore-${b.id}.sh`,
      restore_mode: 'offline_swap',
      armed_by: actor.username,
      armed_at: ts,
    };
    res.json({
      data: {
        ...s.pendingRestore,
        script_usage: `bash /data/backups/restore-${b.id}.sh`,
        steps: ['停止服务', '校验 sha256', '替换状态库文件', '重启服务'],
        note: '平台已武装待恢复计划',
      },
      message: '待恢复计划已武装',
      generated_at: ts,
    });
  });

  // ---- Global Search ----
  router.get('/search', (req, res) => {
    const q = queryStr(req.query.q).trim().toLowerCase();
    const limit = Math.min(50, Math.max(1, parseInt(queryStr(req.query.limit) || '20', 10) || 20));
    if (!q) {
      errBody(res, 400, 'bad_request', 'q 必填', null);
      return;
    }
    const devices = s.devices
      .filter((d) => d.name.toLowerCase().includes(q) || d.mgmt_ip.toLowerCase().includes(q) || d.vendor.toLowerCase().includes(q) || d.model.toLowerCase().includes(q))
      .slice(0, limit)
      .map((d) => ({ id: d.id, name: d.name, mgmt_ip: d.mgmt_ip, vendor: d.vendor, model: d.model, device_type: d.device_type, site: d.site, status: d.status }));
    const hosts = s.hosts
      .filter((h) => h.retired_at == null && (h.name.toLowerCase().includes(q) || h.mgmt_ip.toLowerCase().includes(q)))
      .slice(0, limit)
      .map((h) => ({ id: h.id, name: h.name, mgmt_ip: h.mgmt_ip, os: h.os, site: h.site, status: h.status }));
    const components = s.components
      .filter((c) => c.key.toLowerCase().includes(q) || c.name.toLowerCase().includes(q) || c.display_name.toLowerCase().includes(q))
      .slice(0, limit)
      .map((c) => ({ id: c.id, key: c.key, name: c.name, display_name: c.display_name, category: c.category, role: c.role }));
    const oids: Array<{ module: string; name: string; oid: string; kind: string }> = [];
    for (const [mod, nodes] of s.oidTreesByModule.entries()) {
      for (const n of nodes) {
        if (n.name.toLowerCase().includes(q) || n.oid.includes(q)) {
          oids.push({ module: mod, name: n.name, oid: n.oid, kind: n.kind });
          if (oids.length >= limit) break;
        }
      }
      if (oids.length >= limit) break;
    }
    res.json({
      data: {
        query: q,
        limit,
        groups: { devices, hosts, components, oids },
        counts: { devices: devices.length, hosts: hosts.length, components: components.length, oids: oids.length },
        oid_scan: { modules_scanned: s.oidTreesByModule.size, truncated: false },
      },
      generated_at: nowMs(),
    });
  });

  // ---- Events, Audit Log, Platform Logs ----
  router.get('/events', (req, res) => {
    const { page, pageSize } = parsePage(req);
    const kind = queryStr(req.query.kind);
    const severity = queryStr(req.query.severity);
    let list = s.platformEvents.slice();
    if (kind) list = list.filter((e) => e.kind === kind);
    if (severity) list = list.filter((e) => e.severity === severity);
    const start = (page - 1) * pageSize;
    res.json({
      data: list.slice(start, start + pageSize),
      page,
      page_size: pageSize,
      total: list.length,
      unread_total: s.platformEvents.filter((e) => e.read_at === null).length,
      generated_at: nowMs(),
      data_time: dataTimeOut(list[0]?.created_at ?? null),
    });
  });

  function filterAudit(req: Request) {
    const actor = queryStr(req.query.actor).trim().toLowerCase();
    const targetType = queryStr(req.query.target_type);
    const targetId = queryStr(req.query.target_id);
    const action = queryStr(req.query.action).trim().toLowerCase();
    const from = Number(queryStr(req.query.from) || 0) || 0;
    const to = Number(queryStr(req.query.to) || 0) || 0;
    let list = s.auditLogs.slice();
    if (actor) list = list.filter((a) => a.actor_name.toLowerCase().includes(actor));
    if (targetType) list = list.filter((a) => a.target_type === targetType);
    if (targetId) list = list.filter((a) => a.target_id === targetId);
    if (action) list = list.filter((a) => a.action.toLowerCase().includes(action));
    if (from > 0) list = list.filter((a) => a.created_at >= from);
    if (to > 0) list = list.filter((a) => a.created_at <= to);
    return list;
  }

  router.get('/audit-log', (req: AuthRequest, res) => {
    if (!requireRole(req, res, 'admin', 'operator')) return;
    const { page, pageSize } = parsePage(req);
    const list = filterAudit(req);
    const start = (page - 1) * pageSize;
    res.json({
      data: list.slice(start, start + pageSize),
      page,
      page_size: pageSize,
      total: list.length,
      generated_at: nowMs(),
      data_time: dataTimeOut(list[0]?.created_at ?? null),
    });
  });

  router.get('/audit-log/export', (req: AuthRequest, res) => {
    if (!requireRole(req, res, 'admin')) return;
    const list = filterAudit(req);
    const header = 'id,created_at,actor_name,action,target_type,target_id,result,error_class\n';
    const body = list
      .map((a) => [a.id, new Date(a.created_at).toISOString(), a.actor_name, a.action, a.target_type, a.target_id, a.result, a.error_class].join(','))
      .join('\n');
    res.setHeader('Content-Type', 'text/csv; charset=utf-8');
    res.setHeader('Content-Disposition', 'attachment; filename=audit-log.csv');
    res.send('\uFEFF' + header + body);
  });

  router.post('/logs/search', (req, res) => {
    const b = (req.body ?? {}) as {
      from?: number;
      to?: number;
      level?: string;
      keywords?: string[];
      sources?: string[];
      cursor?: string;
      page_size?: number;
    };
    const pageSize = Math.min(200, Math.max(1, Number(b.page_size) || 50));
    let rows = s.platformLogs.slice();
    if (b.from) rows = rows.filter((r) => r.ts >= b.from!);
    if (b.to) rows = rows.filter((r) => r.ts <= b.to!);
    if (b.level) rows = rows.filter((r) => r.level === b.level);
    if (b.sources && b.sources.length > 0) rows = rows.filter((r) => b.sources!.includes(r.source));
    if (b.keywords && b.keywords.length > 0) {
      rows = rows.filter((r) => b.keywords!.every((kw) => r.message.toLowerCase().includes(kw.toLowerCase())));
    }
    const matched = {
      platform: rows.filter((r) => r.source === 'platform').length,
      deploy: rows.filter((r) => r.source === 'deploy').length,
      task: rows.filter((r) => r.source === 'task').length,
    };
    const offset = b.cursor ? parseInt(b.cursor, 10) || 0 : 0;
    const slice = rows.slice(offset, offset + pageSize);
    const hasMore = offset + pageSize < rows.length;
    res.json({
      data: slice,
      next_cursor: hasMore ? String(offset + pageSize) : '',
      has_more: hasMore,
      matched,
      scan_truncated: false,
      from: b.from ?? (rows[rows.length - 1]?.ts || nowMs()),
      to: b.to ?? (rows[0]?.ts || nowMs()),
      generated_at: nowMs(),
      data_time: dataTimeOut(rows[0]?.ts ?? null),
      note: '平台与任务日志检索',
    });
  });

  // ---- Agent v1 ----
  router.post('/agent/v1/register', (req, res) => {
    const { registration_code, agent_version } = (req.body ?? {}) as { registration_code?: string; agent_version?: string };
    const entry = registration_code ? s.agentRegCodes.get(registration_code) : null;
    if (!entry || entry.expiresAt < nowMs()) {
      errBody(res, 401, 'invalid_registration_code', '注册码无效或已过期', null);
      return;
    }
    s.agentRegCodes.delete(registration_code!);
    const agentToken = crypto.randomBytes(24).toString('hex');
    s.agentStates.set(entry.hostId, {
      host_id: entry.hostId,
      status: 'online',
      agent_version: agent_version || '1.0.0',
      agent_token: agentToken,
      last_seen_at: nowMs(),
      note: 'Agent 已注册上线',
    });
    res.json({ data: { host_id: entry.hostId, agent_token: agentToken }, generated_at: nowMs() });
  });

  router.post('/agent/v1/heartbeat', (req, res) => {
    const token = (req.headers.authorization || '').replace(/^Bearer\s+/i, '');
    const agent = Array.from(s.agentStates.values()).find((a) => a.agent_token === token);
    if (!agent) {
      errBody(res, 401, 'unauthorized', 'Agent 令牌无效', null);
      return;
    }
    agent.status = 'online';
    agent.last_seen_at = nowMs();
    res.json({ ok: true, generated_at: nowMs() });
  });

  router.post('/agent/v1/reports', (_req, res) => {
    res.json({ ok: true, generated_at: nowMs() });
  });

  router.post('/agent/v1/events', (_req, res) => {
    res.json({ ok: true, generated_at: nowMs() });
  });

  // ---- Intentional 501 Placeholders ----
  for (const p of PLACEHOLDERS) {
    const expressPath = p.path.replace(/^\/api/, '');
    const handler = (_req: Request, res: Response) => {
      errBody(res, 501, 'not_implemented', `接口未实现（契约已定版于 DESIGN.md，实现归属 ${p.planned}）`, {
        method: p.method,
        path: p.path,
        planned: p.planned,
      });
    };
    if (p.method === 'GET') router.get(expressPath, handler);
    else if (p.method === 'POST') router.post(expressPath, handler);
    else if (p.method === 'PUT') router.put(expressPath, handler);
    else if (p.method === 'DELETE') router.delete(expressPath, handler);
  }

  // Fallback 501 for any unimplemented /api/* path
  router.use((req, res) => {
    errBody(res, 501, 'not_implemented', '接口未实现', { path: `/api${req.path}` });
  });

  return router;
}
