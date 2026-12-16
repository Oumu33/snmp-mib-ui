// 设置页：严格按后端已实现契约装配三类能力——
// 1) 平台只读运行状态（GET /api/health）；
// 2) B8 平台备份与恢复武装（GET/POST /api/backups + POST /api/backups/:id/restore，仅 admin 可武装，停服换文件口径）；
// 3) B1/B2 账号与角色管理（仅 admin 可见：GET/POST/PUT/DELETE /api/users）。
// 第三轮：类型C 设置中心——左侧设置项卡片列表（图标＋标题＋一行说明＋右箭头，选中淡紫描边）+ 右侧详情面板；
// 枚举设置（角色）=选项卡式单选，布尔设置（账号启用）=紫色 toggle；保存逻辑与接口调用一行未动。
// SPEC B15 全局配置项（阈值/并发/保留期编辑保存）、主密钥导出与 B19 定时备份在后端尚未实现，本页如实列为缺口，不设假表单。
import { useCallback, useEffect, useState } from 'react';
import {
  Activity,
  CheckCircle2,
  ChevronRight,
  DatabaseBackup,
  Eye,
  EyeOff,
  Info,
  Pencil,
  RefreshCw,
  RotateCcw,
  Save,
  ServerCog,
  ShieldAlert,
  UserPlus,
  Users,
} from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  listBackups,
  createBackup,
  restoreBackup,
  getDangerCode,
  setDangerCode,
  getPlatformHealth,
  getMe,
  listUsers,
  createUser,
  updateUser,
  disableUser,
  fmtTime,
  type BackupRow,
  type PendingRestoreInfo,
  type PlatformHealthOut,
  type RestorePlanOut,
  type UserOut,
} from '../api/client';
import { DataTable } from '../components/DataTable';
import { InfoTip } from '../components/InfoTip';
import { useI18n } from '../i18n';
import BackupScheduleCard from '../components/BackupScheduleCard';
import RegistryMirrorCard from '../components/RegistryMirrorCard';
import AIModelCard from '../components/AIModelCard';
import { backupKindLabel } from '../lib/backupSchedule';
import { StatCard, StatCardGrid } from '../components/StatBlock';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils';
import {
  backupStatusMeta,
  fmtBytes,
  formatOpsApiError,
  parseBackupIncludes,
  userStatusMeta,
  validateCreateUserForm,
  validateUpdateUserForm,
} from '../lib/opsPages';

const ROLE_VALUES: Array<'admin' | 'operator' | 'viewer'> = ['admin', 'operator', 'viewer'];

const USER_PAGE_SIZE = 20;

type SettingsSection = 'status' | 'backup' | 'users';

// 选项卡式单选（枚举设置）
function SegRadio<V extends string>({ value, onChange, options, label, disabled }: {
  value: V;
  onChange: (v: V) => void;
  options: Array<{ value: V; label: string }>;
  label: string;
  disabled?: boolean;
}) {
  return (
    <div className="seg flex-wrap" role="radiogroup" aria-label={label}>
      {options.map((o) => (
        <button key={o.value} type="button" role="radio" aria-checked={value === o.value} disabled={disabled} onClick={() => onChange(o.value)}>
          {o.label}
        </button>
      ))}
    </div>
  );
}

// 紫色 toggle（布尔设置）
function Toggle({ checked, onChange, label, disabled }: { checked: boolean; onChange: (v: boolean) => void; label: string; disabled?: boolean }) {
  return (
    <button type="button" role="switch" aria-checked={checked} aria-label={label} disabled={disabled} className="toggle" onClick={() => onChange(!checked)} />
  );
}

export default function SettingsPage({ role }: { role: string | null }) {
  const { t } = useI18n();
  const canCreateBackup = role === 'admin' || role === 'operator';
  const isAdmin = role === 'admin';
  const [section, setSection] = useState<SettingsSection>('status');

  // 角色选项（渲染时取词，切语言随路由重挂载生效）
  const roleOptions = ROLE_VALUES.map((value) => ({
    value,
    label: t(`set.role.${value}` as Parameters<typeof t>[0]),
  }));

  // ---- 全局反馈 ----
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  // ----  高危操作确认码（只存 sessionStorage，关页即清） ----
  const [dangerInput, setDangerInput] = useState('');
  const [dangerSaved, setDangerSaved] = useState(() => getDangerCode() !== '');

  // ---- 1. 平台运行只读状态（GET /api/health） ----
  const [health, setHealth] = useState<PlatformHealthOut | null>(null);
  const [healthError, setHealthError] = useState<string | null>(null);

  // ---- 2. 平台备份与恢复（B8） ----
  const [backups, setBackups] = useState<BackupRow[]>([]);
  const [pendingRestore, setPendingRestore] = useState<PendingRestoreInfo | null>(null);
  const [restorePlan, setRestorePlan] = useState<RestorePlanOut | null>(null);
  const [backupsLoading, setBackupsLoading] = useState(true);
  const [backupBusy, setBackupBusy] = useState(false);
  const [expandedBackupId, setExpandedBackupId] = useState<number | null>(null);
  const [confirmRestoreId, setConfirmRestoreId] = useState<number | null>(null);
  const [restoringId, setRestoringId] = useState<number | null>(null);

  // ---- 3. 账号与角色管理（仅 admin，B1/B2） ----
  const [currentUserId, setCurrentUserId] = useState<number | null>(null);
  const [users, setUsers] = useState<UserOut[]>([]);
  const [userPage, setUserPage] = useState(1);
  const [userTotal, setUserTotal] = useState(0);
  const [usersLoading, setUsersLoading] = useState(false);
  const [usersError, setUsersError] = useState<string | null>(null);
  const [userBusy, setUserBusy] = useState(false);

  const [newUsername, setNewUsername] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [newRole, setNewRole] = useState<'admin' | 'operator' | 'viewer'>('operator');

  const [editingUser, setEditingUser] = useState<UserOut | null>(null);
  const [editRole, setEditRole] = useState<'admin' | 'operator' | 'viewer'>('operator');
  const [editStatus, setEditStatus] = useState<'active' | 'disabled'>('active');
  const [editPassword, setEditPassword] = useState('');
  const [confirmDisableUserId, setConfirmDisableUserId] = useState<number | null>(null);

  const loadHealthAndBackups = useCallback(async () => {
    setBackupsLoading(true);
    const [hRes, bRes] = await Promise.allSettled([getPlatformHealth(), listBackups()]);
    if (hRes.status === 'fulfilled') {
      setHealth(hRes.value);
      setHealthError(null);
    } else {
      setHealth(null);
      setHealthError(formatOpsApiError(hRes.reason, t('set.err.health')));
    }

    if (bRes.status === 'fulfilled') {
      setBackups(bRes.value.data ?? []);
      setPendingRestore(bRes.value.pending_restore ?? null);
      setError(null);
    } else {
      setError(formatOpsApiError(bRes.reason, t('set.err.backupList')));
    }
    setBackupsLoading(false);
  }, []);

  const loadUsers = useCallback(
    async (page = userPage) => {
      if (!isAdmin) return;
      setUsersLoading(true);
      setUsersError(null);
      try {
        const [meRes, uRes] = await Promise.all([
          getMe().catch(() => null),
          listUsers(`page=${page}&page_size=${USER_PAGE_SIZE}`),
        ]);
        if (meRes?.data) {
          setCurrentUserId(meRes.data.id);
        }
        setUsers(uRes.data ?? []);
        setUserTotal(uRes.total ?? 0);
        setUserPage(uRes.page ?? page);
      } catch (e) {
        setUsersError(formatOpsApiError(e, t('set.err.userList')));
      } finally {
        setUsersLoading(false);
      }
    },
    [isAdmin, userPage],
  );

  useEffect(() => {
    void loadHealthAndBackups();
  }, [loadHealthAndBackups]);

  useEffect(() => {
    if (isAdmin) {
      void loadUsers(userPage);
    }
  }, [isAdmin, userPage, loadUsers]);

  const handleRefreshAll = () => {
    void loadHealthAndBackups();
    if (isAdmin) void loadUsers(userPage);
  };

  const doCreateBackup = async () => {
    setBackupBusy(true);
    setError(null);
    setNotice(null);
    try {
      const r = await createBackup();
      setNotice(t('set.notice.backupCreated', { id: r.data.id, file: r.data.file_name, note: r.note }));
      await loadHealthAndBackups();
    } catch (e) {
      setError(formatOpsApiError(e, t('set.err.createBackup')));
    } finally {
      setBackupBusy(false);
    }
  };

  const doArmRestore = async (row: BackupRow) => {
    setRestoringId(row.id);
    setError(null);
    setNotice(null);
    try {
      const r = await restoreBackup(row.id);
      setRestorePlan(r.data);
      setConfirmRestoreId(null);
      setNotice(
        t('set.notice.armed', { id: row.id, file: row.file_name, msg: r.message }),
      );
      await loadHealthAndBackups();
    } catch (e) {
      setError(formatOpsApiError(e, t('set.err.armRestore', { id: row.id })));
    } finally {
      setRestoringId(null);
    }
  };

  const doCreateUser = async () => {
    const errMsg = validateCreateUserForm(newUsername, newPassword, newRole);
    if (errMsg) {
      setError(errMsg);
      setNotice(null);
      return;
    }
    setUserBusy(true);
    setError(null);
    setNotice(null);
    try {
      const out = await createUser(newUsername.trim(), newPassword, newRole);
      setNotice(t('set.notice.userCreated', { name: out.data.username, role: out.data.role }));
      setNewUsername('');
      setNewPassword('');
      setNewRole('operator');
      await loadUsers(1);
    } catch (e) {
      setError(formatOpsApiError(e, t('set.err.createUser')));
    } finally {
      setUserBusy(false);
    }
  };

  const doSaveUser = async () => {
    if (!editingUser) return;
    const patch: { role?: string; status?: string; password?: string } = {};
    if (editRole !== editingUser.role) patch.role = editRole;
    if (editStatus !== editingUser.status) patch.status = editStatus;
    if (editPassword !== '') patch.password = editPassword;

    const errMsg = validateUpdateUserForm(editingUser.id, currentUserId, patch);
    if (errMsg) {
      setError(errMsg);
      setNotice(null);
      return;
    }
    setUserBusy(true);
    setError(null);
    setNotice(null);
    try {
      await updateUser(editingUser.id, patch);
      setNotice(t('set.notice.userSaved', { name: editingUser.username }));
      setEditingUser(null);
      setEditPassword('');
      await loadUsers(userPage);
    } catch (e) {
      setError(formatOpsApiError(e, t('set.err.saveUser', { name: editingUser.username })));
    } finally {
      setUserBusy(false);
    }
  };

  const doDisableUser = async (u: UserOut) => {
    if (currentUserId != null && u.id === currentUserId) {
      setError(t('set.err.selfDisable'));
      setConfirmDisableUserId(null);
      return;
    }
    setUserBusy(true);
    setError(null);
    setNotice(null);
    try {
      const res = await disableUser(u.id);
      setConfirmDisableUserId(null);
      setNotice(
        t('set.notice.userDisabled', { name: u.username, note: res.note ? ` · ${res.note}` : '' }),
      );
      await loadUsers(userPage);
    } catch (e) {
      setError(formatOpsApiError(e, t('set.err.disableUser', { name: u.username })));
    } finally {
      setUserBusy(false);
    }
  };

  const backupColumns: ColumnDef<BackupRow>[] = [
    {
      accessorKey: 'file_name',
      header: t('set.col.backupFile'),
      cell: ({ row }) => (
        <div className="max-w-[230px]">
          <span
            className="block truncate font-mono text-xs text-foreground"
            title={row.original.file_name}
          >
            {row.original.file_name}
          </span>
          <span className="text-muted-foreground block truncate text-[11px]">
            {t('set.col.trigger', { v: row.original.created_by_name || '—' })}
          </span>
        </div>
      ),
    },
    {
      accessorKey: 'kind',
      header: t('cred.col.kind'),
      cell: ({ row }) => (
        <span className="text-xs whitespace-nowrap">
          {backupKindLabel(row.original.kind)}
        </span>
      ),
    },
    {
      accessorKey: 'created_at',
      header: t('set.col.createdAt'),
      cell: ({ row }) => (
        <span className="font-mono text-xs whitespace-nowrap tabular-nums">
          {fmtTime(row.original.created_at)}
        </span>
      ),
    },
    {
      accessorKey: 'size_bytes',
      header: t('set.col.size'),
      cell: ({ row }) => (
        <span className="text-xs whitespace-nowrap tabular-nums">
          {fmtBytes(row.original.size_bytes)}
        </span>
      ),
    },
    {
      accessorKey: 'sha256_short',
      header: 'sha256',
      cell: ({ row }) => (
        <code className="text-muted-foreground text-xs">{row.original.sha256_short || '—'}</code>
      ),
    },
    {
      accessorKey: 'key_included',
      header: t('set.col.masterKey'),
      cell: ({ row }) =>
        row.original.key_included ? (
          <Badge variant="outline" className="whitespace-nowrap">
            {t('set.badge.withKey')}
          </Badge>
        ) : (
          <Badge
            variant="outline"
            title={t('set.noKeyTip')}
            className="whitespace-nowrap border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]"
          >
            {t('set.badge.noKey')}
          </Badge>
        ),
    },
    {
      accessorKey: 'status',
      header: t('host.col.status'),
      cell: ({ row }) => {
        const meta = backupStatusMeta(row.original.status);
        return (
          <Badge variant="outline" className={`${meta.badgeClass} whitespace-nowrap`}>
            {meta.label}
          </Badge>
        );
      },
    },
    {
      id: 'actions',
      header: t('host.col.actions'),
      enableSorting: false,
      cell: ({ row }) => {
        const b = row.original;
        const isOpen = expandedBackupId === b.id;
        const isConfirming = confirmRestoreId === b.id;
        const isRestoring = restoringId === b.id;
        return (
          <div className="flex items-center gap-1 whitespace-nowrap">
            <Button
              variant={isOpen ? 'secondary' : 'outline'}
              size="sm"
              className="h-7 gap-1 px-2 text-xs"
              onClick={() => setExpandedBackupId(isOpen ? null : b.id)}
            >
              {isOpen ? <EyeOff className="size-3" /> : <Eye className="size-3" />}
              {isOpen ? t('cred.collapse') : t('host.details')}
            </Button>
            {isAdmin &&
              (isConfirming ? (
                <>
                  <Button
                    variant="destructive"
                    size="sm"
                    className="h-7 px-2 text-xs"
                    disabled={isRestoring}
                    onClick={() => void doArmRestore(b)}
                  >
                    {isRestoring ? t('set.arming') : t('set.armConfirm')}
                  </Button>
                  <Button
                    variant="ghost"
                    size="sm"
                    className="h-7 px-2 text-xs"
                    disabled={isRestoring}
                    onClick={() => setConfirmRestoreId(null)}
                  >
                    {t('host.cancel')}
                  </Button>
                </>
              ) : (
                <Button
                  variant="outline"
                  size="sm"
                  className="h-7 gap-1 px-2 text-xs"
                  disabled={backupBusy || isRestoring}
                  onClick={() => setConfirmRestoreId(b.id)}
                  title={t('set.armTip')}
                >
                  <RotateCcw className="size-3" />
                  {t('set.arm')}
                </Button>
              ))}
          </div>
        );
      },
    },
  ];

  const userColumns: ColumnDef<UserOut>[] = [
    {
      accessorKey: 'id',
      header: 'ID',
      cell: ({ getValue }) => (
        <span className="font-mono text-xs tabular-nums">#{getValue<number>()}</span>
      ),
    },
    {
      accessorKey: 'username',
      header: t('set.col.username'),
      cell: ({ row }) => (
        <span className="font-medium text-foreground">
          {row.original.username}
          {currentUserId === row.original.id && (
            <Badge variant="outline" className="ml-2 px-1 py-0 text-[10px]">
              {t('set.badge.currentAccount')}
            </Badge>
          )}
        </span>
      ),
    },
    {
      accessorKey: 'role',
      header: t('set.roleLabel'),
      cell: ({ getValue }) => <code className="text-xs">{getValue<string>()}</code>,
    },
    {
      accessorKey: 'status',
      header: t('host.col.status'),
      cell: ({ row }) => {
        const meta = userStatusMeta(row.original.status);
        return (
          <Badge variant="outline" className={meta.badgeClass}>
            {meta.label}
          </Badge>
        );
      },
    },
    {
      accessorKey: 'last_login_at',
      header: t('set.col.lastLogin'),
      cell: ({ getValue }) =>
        getValue<number | null>() ? (
          <span className="font-mono text-xs tabular-nums">
            {fmtTime(getValue<number>())}
          </span>
        ) : (
          t('set.col.neverLogin')
        ),
    },
    {
      accessorKey: 'updated_at',
      header: t('set.col.updatedAt'),
      cell: ({ getValue }) => (
        <span className="font-mono text-xs tabular-nums">
          {fmtTime(getValue<number>())}
        </span>
      ),
    },
    {
      id: 'actions',
      header: t('host.col.actions'),
      enableSorting: false,
      cell: ({ row }) => {
        const u = row.original;
        const isSelf = currentUserId === u.id;
        const isConfirming = confirmDisableUserId === u.id;
        return (
          <div className="flex items-center gap-1 whitespace-nowrap">
            <Button
              variant="outline"
              size="sm"
              className="h-7 gap-1 px-2 text-xs"
              disabled={userBusy}
              onClick={() => {
                setEditingUser(u);
                setEditRole(u.role);
                setEditStatus(u.status === 'disabled' ? 'disabled' : 'active');
                setEditPassword('');
                setConfirmDisableUserId(null);
              }}
            >
              <Pencil className="size-3" />
              {t('set.edit')}
            </Button>
            {u.status !== 'disabled' &&
              !isSelf &&
              (isConfirming ? (
                <>
                  <Button
                    variant="destructive"
                    size="sm"
                    className="h-7 px-2 text-xs"
                    disabled={userBusy}
                    onClick={() => void doDisableUser(u)}
                  >
                    {t('set.disableConfirm')}
                  </Button>
                  <Button
                    variant="ghost"
                    size="sm"
                    className="h-7 px-2 text-xs"
                    disabled={userBusy}
                    onClick={() => setConfirmDisableUserId(null)}
                  >
                    {t('host.cancel')}
                  </Button>
                </>
              ) : (
                <Button
                  variant="ghost"
                  size="sm"
                  className="h-7 px-2 text-xs"
                  disabled={userBusy}
                  onClick={() => setConfirmDisableUserId(u.id)}
                >
                  {t('set.disable')}
                </Button>
              ))}
          </div>
        );
      },
    },
  ];

  const healthBadgeClass = healthError
    ? 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]'
    : health?.status === 'ok'
      ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]'
      : 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]';

  const healthLabel = healthError
    ? t('set.health.error')
    : health?.status === 'ok'
      ? t('set.health.ok')
      : health?.status
        ? t('set.health.unknownFmt', { s: health.status })
        : t('set.health.unknown');

  return (
    <div className="flex-1 space-y-4 overflow-auto p-1" data-skeleton="settings-center">
      <div className="page-head items-center justify-between">
        <div className="flex flex-wrap items-center gap-2">
          <ServerCog className="size-5 text-[var(--accent-text)]" />
          <h1 className="text-lg font-semibold text-foreground">{t('set.title')}</h1>
          <Badge variant="outline" className={healthBadgeClass}>
            {t('set.healthBadge', { s: healthLabel })}
          </Badge>
        </div>
        <div className="flex items-center gap-2">
          <Button
            variant="outline"
            size="sm"
            disabled={backupsLoading || usersLoading}
            onClick={handleRefreshAll}
          >
            <RefreshCw
              className={`size-3.5 ${backupsLoading || usersLoading ? 'animate-spin' : ''}`}
            />
            {t('host.refresh')}
          </Button>
          {canCreateBackup && (
            <Button size="sm" onClick={() => void doCreateBackup()} disabled={backupBusy}>
              <DatabaseBackup className="size-3.5" />
              {backupBusy ? t('set.creating') : t('set.createBackup')}
            </Button>
          )}
        </div>
      </div>

      <div className="grid gap-4 lg:grid-cols-[300px_minmax(0,1fr)]">
        {/* 左：设置项卡片列表 */}
        <nav className="module-card h-fit space-y-1.5 p-3" aria-label={t('set.navLabel')}>
          <p className="px-2 pt-1 pb-1.5 text-[10px] font-bold tracking-[0.18em] text-[var(--accent-text)]">SETTINGS</p>
          {([
            { key: 'status', icon: Activity, title: t('set.nav.status'), desc: t('set.nav.statusDesc') },
            { key: 'backup', icon: DatabaseBackup, title: t('set.nav.backup'), desc: t('set.nav.backupDesc') },
            { key: 'users', icon: Users, title: t('set.nav.users'), desc: t('set.nav.usersDesc') },
          ] as Array<{ key: SettingsSection; icon: typeof Activity; title: string; desc: string }>).map((it) => (
            <button
              key={it.key}
              type="button"
              aria-current={section === it.key ? 'page' : undefined}
              onClick={() => setSection(it.key)}
              className={cn(
                'flex w-full cursor-pointer items-center gap-3 rounded-2xl border px-3 py-2.5 text-left transition-colors',
                section === it.key
                  ? 'border-primary/50 bg-[var(--surface-active)] ring-1 ring-primary/25'
                  : 'border-transparent hover:bg-[var(--surface-active)]/60',
              )}
            >
              <span className={cn('flex size-9 flex-none items-center justify-center rounded-xl', section === it.key ? 'bg-primary text-white' : 'bg-[var(--surface-active)] text-[var(--accent-text)]')}>
                <it.icon className="size-4" />
              </span>
              <span className="min-w-0 flex-1">
                <span className={cn('block text-[13px] font-semibold', section === it.key ? 'text-[var(--accent-text)]' : 'text-foreground')}>{it.title}</span>
                <span className="block truncate text-[11px] text-muted-foreground">{it.desc}</span>
              </span>
              <ChevronRight className="size-4 flex-none text-[var(--subtle-foreground)]" />
            </button>
          ))}
        </nav>

        {/* 右：详情面板 */}
        <div className="min-w-0 space-y-4">
      {section === 'status' && (
      <StatCardGrid className="lg:grid-cols-2">
        <StatCard
          label={t('set.stat.schemaVersion')}
          value={healthError || !health ? t('set.health.unknown') : `v${health.schema_version}`}
          sub={health?.generated_at ? t('set.stat.checkedAt', { t: fmtTime(health.generated_at) }) : '—'}
        />
        <StatCard
          label={t('set.stat.seedLib')}
          value={
            healthError || !health || health.seed_loaded == null
              ? t('set.health.unknown')
              : health.seed_loaded
                ? t('set.stat.loaded')
                : t('set.stat.notLoaded')
          }
          sub={
            health?.seed_checksum
              ? `sha256: ${health.seed_checksum.slice(0, 12)}…`
              : t('set.stat.checksumUnknown')
          }
        />
        <StatCard
          label={t('set.stat.backupCount')}
          value={error ? t('set.health.unknown') : backups.length}
          sub={pendingRestore ? t('set.stat.pendingRestore', { id: pendingRestore.backup_id }) : t('set.stat.noPending')}
          dot={pendingRestore ? 'var(--state-warn)' : 'var(--state-unknown)'}
        />
        <StatCard
          label={t('set.stat.currentRole')}
          value={role ?? t('set.health.unknown')}
          sub={isAdmin ? t('set.stat.userCount', { n: userTotal }) : t('set.stat.notAdmin')}
        />
      </StatCardGrid>
      )}

      {section === 'status' && (
      <Card className="gap-2 p-4">
        <CardHeader className="p-0">
          <CardTitle className="text-sm">{t('set.danger.title')}</CardTitle>
        </CardHeader>
        <CardContent className="space-y-2 p-0 text-xs">
          <div className="flex flex-wrap items-center gap-2">
            <Label htmlFor="danger-code" className="text-xs">{t('set.danger.label')}</Label>
            <Input
              id="danger-code"
              type="password"
              autoComplete="off"
              className="w-64"
              value={dangerInput}
              onChange={(e) => setDangerInput(e.target.value)}
              placeholder={dangerSaved ? t('set.danger.savedHint') : t('set.danger.emptyHint')}
            />
            <Button
              size="sm"
              variant="outline"
              disabled={dangerInput.trim() === ''}
              onClick={() => { setDangerCode(dangerInput.trim()); setDangerSaved(true); setDangerInput(''); }}
            >
              {t('set.danger.save')}
            </Button>
            {dangerSaved && (
              <Button
                size="sm"
                variant="ghost"
                onClick={() => { setDangerCode(''); setDangerSaved(false); }}
              >
                {t('set.danger.clear')}
              </Button>
            )}
            <span className="text-muted-foreground">{dangerSaved ? t('set.danger.stateSet') : t('set.danger.stateUnset')}</span>
          </div>
        </CardContent>
      </Card>
      )}

      {notice && (
        <Alert variant="success">
          <CheckCircle2 className="size-4" />
          <AlertTitle>{t('set.notice.done')}</AlertTitle>
          <AlertDescription>{notice}</AlertDescription>
        </Alert>
      )}
      {error && (
        <Alert variant="destructive">
          <AlertTitle>{t('set.notice.failed')}</AlertTitle>
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      {healthError && (
        <Alert variant="destructive">
          <AlertTitle>{t('set.healthFailed')}</AlertTitle>
          <AlertDescription>{healthError}</AlertDescription>
        </Alert>
      )}
      {pendingRestore && (
        <Alert variant="warning">
          <ShieldAlert className="size-4" />
          <AlertTitle>
            {t('set.pendingTitle', { id: pendingRestore.backup_id, time: fmtTime(pendingRestore.armed_at), by: pendingRestore.armed_by })}
          </AlertTitle>
          <AlertDescription>
            <p>
              {t('set.pendingPre')}{' '}
              <code className="text-xs">{pendingRestore.restore_script}</code>
              {t('set.pendingMid')}
              <code className="text-xs">{pendingRestore.pre_restore_backup_file}</code>
              {t('set.pendingPost')}
            </p>
          </AlertDescription>
        </Alert>
      )}

      {restorePlan && (
        <Card className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)]/40 gap-2 p-4">
          <CardHeader className="p-0">
            <CardTitle className="text-sm text-[var(--state-warn-text)]">
              {t('set.planTitle', { mode: restorePlan.restore_mode, id: restorePlan.pre_restore_backup_id })}
            </CardTitle>
          </CardHeader>
          <CardContent className="space-y-1.5 p-0 text-xs text-foreground">
            <p>
              {t('set.planCmd')}<code className="bg-background rounded px-1.5 py-0.5">{restorePlan.script_usage}</code>
            </p>
            <p className="text-muted-foreground">
              {t('set.planSteps', { steps: (restorePlan.steps ?? []).join(' → ') || t('set.planStepsFallback') })}
            </p>
            {restorePlan.note && <p className="text-muted-foreground">{restorePlan.note}</p>}
          </CardContent>
        </Card>
      )}

      {/* 件7 计划备份调度 / 大动作前备份 / 备份目录 */}
      {section === 'backup' && <BackupScheduleCard isAdmin={isAdmin} />}

      {/* 镜像拉取加速前缀（2026-12-10） */}
      {section === 'backup' && <RegistryMirrorCard isAdmin={isAdmin} />}
      <AIModelCard isAdmin={isAdmin} />

      {/* B8 平台备份与恢复武装 */}
      {section === 'backup' && (
      <Card className="gap-3 p-5">
        <CardHeader className="flex-row flex-wrap items-center justify-between gap-2 p-0">
          <CardTitle className="flex items-center gap-2 text-sm">
            <DatabaseBackup className="size-4 text-[var(--accent-text)]" />
            {t('set.nav.backup')}
          </CardTitle>
        </CardHeader>
        <CardContent className="p-0">
          <DataTable<BackupRow>
            columns={backupColumns}
            data={backups}
            loading={backupsLoading}
            error={null}
            searchPlaceholder={t('set.searchPh')}
            getRowId={(b) => String(b.id)}
            isExpanded={(b) => expandedBackupId === b.id}
            expandedContent={(b) => (
              <div className="space-y-2 whitespace-normal text-xs">
                <div className="flex flex-wrap gap-x-6 gap-y-1.5">
                  <div>
                    <span className="text-muted-foreground">{t('set.exp.backupId')}</span>
                    <span className="font-mono text-foreground">#{b.id}</span>
                  </div>
                  <div>
                    <span className="text-muted-foreground">{t('set.exp.trigger')}</span>
                    <span className="text-foreground">{b.created_by_name || '—'}</span>
                  </div>
                  <div>
                    <span className="text-muted-foreground">{t('set.exp.includes')}</span>
                    <span className="text-foreground">{parseBackupIncludes(b.includes)}</span>
                  </div>
                  <div>
                    <span className="text-muted-foreground">{t('set.exp.fullPath')}</span>
                    <code className="text-foreground">{b.file_path}</code>
                  </div>
                </div>
                <div>
                  <span className="text-muted-foreground">{t('set.exp.fullSha')}</span>
                  <code className="break-all text-foreground">{b.sha256 || '—'}</code>
                </div>
              </div>
            )}
            emptyMessage={t('set.backupEmpty')}
          />
        </CardContent>
      </Card>
      )}

      {/* B1/B2 账号与角色管理（仅 admin） */}
      {section === 'users' && (
      <Card className="gap-4 p-5">
        <CardHeader className="flex-row flex-wrap items-center justify-between gap-2 p-0">
          <CardTitle className="flex items-center gap-2 text-sm">
            <Users className="size-4 text-[var(--accent-text)]" />
            {t('set.usersTitle')}
            <InfoTip>{t('set.usersHint')}</InfoTip>
          </CardTitle>
        </CardHeader>
        <CardContent className="space-y-4 p-0">
          {!isAdmin ? (
            <Alert>
              <Info className="size-4" />
              <AlertDescription>
                {t('set.roleInfo1', { role: role ?? t('set.health.unknown') })}{' '}
                <code className="text-xs">admin</code>
                {t('set.roleInfo2')}
              </AlertDescription>
            </Alert>
          ) : (
            <>
              {usersError && (
                <Alert variant="destructive">
                  <AlertDescription>{usersError}</AlertDescription>
                </Alert>
              )}

              <DataTable<UserOut>
                columns={userColumns}
                data={users}
                loading={usersLoading}
                error={null}
                getRowId={(u) => String(u.id)}
                manual={{
                  pageIndex: userPage,
                  pageCount: Math.max(1, Math.ceil(userTotal / USER_PAGE_SIZE)),
                  total: userTotal,
                  onPageChange: setUserPage,
                }}
                emptyMessage={t('set.usersEmpty')}
              />

              {editingUser && (
                <div className="border-primary/40 bg-primary/5 space-y-3 rounded-2xl border p-4">
                  <div className="flex items-center justify-between">
                    <p className="text-sm font-medium text-foreground">
                      {t('set.editTitle', { name: editingUser.username, id: editingUser.id })}
                    </p>
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={userBusy}
                      onClick={() => {
                        setEditingUser(null);
                        setEditPassword('');
                      }}
                    >
                      {t('host.cancel')}
                    </Button>
                  </div>
                  <div className="grid gap-3 sm:grid-cols-3">
                    <div className="space-y-1">
                      <Label className="text-xs">{t('set.roleLabel')}</Label>
                      <SegRadio
                        label={t('set.editRoleLabel')}
                        value={editRole}
                        onChange={(v) => setEditRole(v)}
                        options={roleOptions}
                      />
                    </div>
                    <div className="space-y-1">
                      <Label className="text-xs">{t('host.col.status')}</Label>
                      <div className="flex h-8 items-center gap-2">
                        <Toggle
                          label={t('set.editStatusLabel')}
                          checked={editStatus === 'active'}
                          onChange={(on) => setEditStatus(on ? 'active' : 'disabled')}
                        />
                        <span className="text-xs text-muted-foreground">{editStatus === 'active' ? t('set.statusActive') : t('set.statusDisabled')}</span>
                      </div>
                    </div>
                    <div className="space-y-1">
                      <Label className="text-xs" htmlFor="edit-user-pwd">
                        {t('set.resetPwd')}
                      </Label>
                      <Input
                        id="edit-user-pwd"
                        type="password"
                        value={editPassword}
                        onChange={(e) => setEditPassword(e.target.value)}
                        placeholder={t('set.resetPwdPh')}
                      />
                    </div>
                  </div>
                  <Button size="sm" disabled={userBusy} onClick={() => void doSaveUser()}>
                    <Save className="size-3.5" />
                    {userBusy ? t('set.saving') : t('set.saveUser')}
                  </Button>
                </div>
              )}

              <div className="border-border bg-background/40 space-y-3 rounded-2xl border p-4">
                <p className="flex items-center gap-1.5 text-xs font-medium text-foreground">
                  <UserPlus className="size-3.5 text-[var(--accent-text)]" />
                  {t('set.newUserTitle')}
                </p>
                <div className="grid gap-3 sm:grid-cols-2 sm:items-end">
                  <div className="space-y-1">
                    <Label className="text-xs" htmlFor="new-username">{t('set.username')}</Label>
                    <Input
                      id="new-username"
                      value={newUsername}
                      onChange={(e) => setNewUsername(e.target.value)}
                      placeholder={t('set.usernamePh')}
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs" htmlFor="new-password">{t('set.initPwd')}</Label>
                    <Input
                      id="new-password"
                      type="password"
                      value={newPassword}
                      onChange={(e) => setNewPassword(e.target.value)}
                      placeholder={t('set.initPwdPh')}
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">{t('set.roleRequired')}</Label>
                    <SegRadio
                      label={t('set.newRoleLabel')}
                      value={newRole}
                      onChange={(v) => setNewRole(v)}
                      options={roleOptions}
                    />
                  </div>
                  <div>
                    <Button
                      size="sm"
                      className="w-full sm:w-auto"
                      disabled={userBusy}
                      onClick={() => void doCreateUser()}
                    >
                      <UserPlus className="size-3.5" />
                      {userBusy ? t('set.creating') : t('set.createAccount')}
                    </Button>
                  </div>
                </div>
              </div>
            </>
          )}
        </CardContent>
      </Card>
      )}

        </div>
      </div>
    </div>
  );
}
