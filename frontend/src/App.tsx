// 整站导航与路由（redesign 第三轮）：淡紫薰衣草骨架（奶油色系作废）—— 悬浮式白色大圆角侧栏（5 组、收起态只留 5 个大目录
// 图标、展开态分组可折叠，状态存 localStorage）+ 白色顶栏（面包屑 / 全局搜索 / 头像区）。路由表与第二阶段逐条一致，未增删改。
// 健康状态四色图例不放侧栏（2026-11-25 定版）：收进 StateBadge 状态圆点的悬浮说明里。
// 路由形态=react-router-dom；DrillContext 仍以 URL query 承载，深链刷新不丢。
// 认证：前端登录已整体移除（无 /login 路由、无 LoginPage、无会话闸、无 401 跳登录、无登出）。
//       应用打开直接进入总览控制台；鉴权放开由后端另行处理。
// 首启向导闸（/setup，建管理员 + 主密钥两步强制）属于平台初始化而非登录，原样保留。
// 角色：仍调用既有 GET /api/auth/me（路径与请求形状不变）读取角色供各页做只读提示；读取失败时 role=null，
//       写操作最终以后端判定为准。
import { Suspense, lazy, useCallback, useEffect, useState } from 'react';
import { BrowserRouter, NavLink, Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom';
import {
  Bell,
  ChevronDown,
  PanelLeftClose,
  PanelLeftOpen,
  Binary,
  Boxes,
  FileCog,
  Gauge,
  KeyRound,
  LayoutDashboard,
  BarChart3,
  LibraryBig,
  ListChecks,
  Network,
  Router,
  Rocket,
  ScrollText,
  Server,
  Settings,
  SlidersHorizontal,
  Database,
  ShieldCheck,
  WandSparkles,
  type LucideIcon,
} from 'lucide-react';
// 按页懒加载（性能）：首屏只加载当前页；G6 画布 / 图表库随用到的页面按需下载。路由表不变。
const GraphPage = lazy(() => import('./pages/GraphPage'));
const OverviewPage = lazy(() => import('./pages/OverviewPage'));
const AuditPage = lazy(() => import('./pages/AuditPage'));
const EventsPage = lazy(() => import('./pages/EventsPage'));
const HostsPage = lazy(() => import('./pages/HostsPage'));
const HostDetailPage = lazy(() => import('./pages/HostDetailPage'));

const DevicesPage = lazy(() => import('./pages/DevicesPage'));
const DeployWizardPage = lazy(() => import('./pages/DeployWizardPage'));
const DeployCenterPage = lazy(() => import('./pages/DeployCenterPage'));
const ClusterDeployPage = lazy(() => import('./pages/ClusterDeployPage'));
const AIGenPage = lazy(() => import('./pages/AIGenPage'));
const ConfigGenPage = lazy(() => import('./pages/ConfigGenPage'));
const ConfigManagementPage = lazy(() => import('./pages/ConfigManagementPage'));
const DatasourcesPage = lazy(() => import('./pages/DatasourcesPage'));
const PanelBuilderPage = lazy(() => import('./pages/PanelBuilderPage').then((m) => ({ default: m.PanelBuilderPage })));
const MibOidPage = lazy(() => import('./pages/MibOidPage'));
const MibLibraryPage = lazy(() => import('./pages/MibLibraryPage'));
const CredentialsPage = lazy(() => import('./pages/CredentialsPage'));
const SettingsPage = lazy(() => import('./pages/SettingsPage'));
const FirstRunWizardPage = lazy(() => import('./pages/FirstRunWizardPage'));
const TasksPage = lazy(() => import('./pages/TasksPage'));
const TaskDetailPage = lazy(() => import('./pages/TaskDetailPage'));
const QualityPage = lazy(() => import('./pages/QualityPage'));
const LogsPage = lazy(() => import('./pages/LogsPage'));
import { getMe, getSetupStatus, type CurrentUserOut } from './api/client';
import GlobalSearch from './components/GlobalSearch';
import { LangProvider, LangSwitch, useI18n } from './i18n';
import type { MsgKey } from './i18n/zh';
import { Badge } from '@/components/ui/badge';
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip';
import { cn } from '@/lib/utils';

interface NavItem {
  key: string;
  to: string;
  ready: boolean;
  icon: LucideIcon;
}

interface NavGroup {
  items: NavItem[];
}

// 侧栏 5 组（第三轮任务书归置；路由一条不变）。collapsedDefault=分组默认折叠（运维、系统）。
// icon=分组（大目录）图标：侧栏收起态只显示这 5 个，一组一个（用户 2026-11-25 定版）。
const NAV_GROUPS: Array<NavGroup & { id: string; collapsedDefault: boolean; icon: LucideIcon }> = [
  {
    id: 'overview',
    icon: Network,
    collapsedDefault: false,
    items: [
      { key: 'graph', to: '/', ready: true, icon: Network },
      { key: 'overview', to: '/overview', ready: true, icon: LayoutDashboard },
    ],
  },
  {
    id: 'resource',
    icon: Server,
    collapsedDefault: true,
    items: [
      { key: 'devices', to: '/devices', ready: true, icon: Router },
      { key: 'hosts', to: '/hosts', ready: true, icon: Server },
      { key: 'miblib', to: '/mib-library', ready: true, icon: LibraryBig },
      { key: 'mib', to: '/mib', ready: true, icon: Binary },
    ],
  },
  {
    id: 'deploy',
    icon: Rocket,
    collapsedDefault: true,
    items: [
      { key: 'deploy-wizard', to: '/deploy-wizard', ready: true, icon: WandSparkles },
      { key: 'deploy-center', to: '/deploy-center', ready: true, icon: Rocket },
      { key: 'cluster-deploy', to: '/cluster-deploy', ready: true, icon: Boxes },
      { key: 'config', to: '/config', ready: true, icon: FileCog },
      { key: 'ai-gen', to: '/ai-gen', ready: true, icon: FileCog },
    ],
  },
  {
    id: 'ops',
    icon: ListChecks,
    collapsedDefault: true,
    items: [
      { key: 'tasks', to: '/tasks', ready: true, icon: ListChecks },
      { key: 'config-management', to: '/config-management', ready: true, icon: SlidersHorizontal },
      { key: 'datasources', to: '/datasources', ready: true, icon: Database },
      { key: 'panel-builder', to: '/panel-builder', ready: true, icon: BarChart3 },
      { key: 'quality', to: '/quality', ready: true, icon: Gauge },
      { key: 'logs', to: '/logs', ready: true, icon: ScrollText },
      { key: 'events', to: '/events', ready: true, icon: Bell },
      { key: 'audit', to: '/audit', ready: true, icon: ShieldCheck },
    ],
  },
  {
    id: 'system',
    icon: Settings,
    collapsedDefault: true,
    items: [
      { key: 'credentials', to: '/credentials', ready: true, icon: KeyRound },
      { key: 'settings', to: '/settings', ready: true, icon: Settings },
    ],
  },
];

// 侧栏偏好持久化（仅前端 localStorage，不碰后端）
const LS_SIDEBAR = 'mibui.sidebar.collapsed';
const LS_GROUPS = 'mibui.sidebar.groups';

function readJSON<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(key);
    return raw == null ? fallback : (JSON.parse(raw) as T);
  } catch {
    return fallback;
  }
}

function usePersistentState<T>(key: string, fallback: T): [T, (v: T | ((prev: T) => T)) => void] {
  const [v, setV] = useState<T>(() => readJSON(key, fallback));
  const set = useCallback(
    (nv: T | ((prev: T) => T)) => {
      setV((prev) => {
        const next = typeof nv === 'function' ? (nv as (p: T) => T)(prev) : nv;
        try {
          localStorage.setItem(key, JSON.stringify(next));
        } catch {
          /* 存储不可用时仅内存生效 */
        }
        return next;
      });
    },
    [key],
  );
  return [v, set];
}

// 第四包件一·7：骨架文案走词条（中英切换）；NAV_GROUPS 里的中文 label 只作词条缺位时的兜底。
const navGroupKey = (id: string) => `navgroup.${id}` as MsgKey;
const navItemKey = (key: string) => `nav.${key}` as MsgKey;

// 顶栏页面标题与所属分组（含详情页路由）：返回词条键
function pageMeta(pathname: string): { group: MsgKey; title: MsgKey } {
  for (const g of NAV_GROUPS) {
    for (const item of g.items) {
      if (item.to === pathname) return { group: navGroupKey(g.id), title: navItemKey(item.key) };
    }
  }
  if (/^\/hosts\/\d+/.test(pathname)) return { group: 'navgroup.resource', title: 'nav.host-detail' };
  if (/^\/tasks\/\d+/.test(pathname)) return { group: 'navgroup.ops', title: 'nav.task-detail' };
  if (pathname === '/setup') return { group: 'navgroup.platform', title: 'nav.setup' };
  return { group: 'navgroup.overview', title: 'nav.graph' };
}

function PageLoading() {
  const { t } = useI18n();
  return <div className="text-muted-foreground flex flex-1 items-center justify-center py-16 text-sm">{t('app.loading')}</div>;
}

function Sidebar({ collapsed, onToggle, onExpand }: { collapsed: boolean; onToggle: () => void; onExpand: () => void }) {
  const location = useLocation();
  const { t } = useI18n();
  const gl = (g: { id: string }) => t(navGroupKey(g.id));
  const il = (it: { key: string }) => t(navItemKey(it.key));
  const defaults = Object.fromEntries(NAV_GROUPS.map((g) => [g.id, g.collapsedDefault])) as Record<string, boolean>;
  const [groupFolded, setGroupFolded] = usePersistentState<Record<string, boolean>>(LS_GROUPS, defaults);
  const isFolded = (id: string) => groupFolded[id] ?? defaults[id];
  const isActivePath = (to: string) => (to === '/' ? location.pathname === '/' : location.pathname === to || location.pathname.startsWith(`${to}/`));

  const itemCls = (isActive: boolean) =>
    cn(
      'relative flex items-center rounded-xl text-[13px] transition-colors',
      collapsed ? 'size-12 justify-center' : 'gap-2.5 px-3 py-2',
      isActive
        ? 'bg-[var(--surface-active)] font-semibold text-[var(--accent-text)] [&_svg]:text-primary before:absolute before:top-1.5 before:bottom-1.5 before:-left-3 before:w-[3px] before:rounded-full before:bg-primary'
        : 'text-muted-foreground hover:bg-[var(--surface-active)]/60 hover:text-foreground',
    );

  return (
    <aside
      data-collapsed={collapsed}
      className={cn(
        'm-4 mr-0 flex flex-none flex-col overflow-hidden rounded-[24px] border border-sidebar-border bg-sidebar shadow-[var(--shadow-soft)] transition-[width] duration-200',
        collapsed ? 'w-20' : 'w-60',
      )}
    >
      <div className={cn('flex h-16 flex-none items-center gap-2.5', collapsed ? 'justify-center px-2' : 'px-4')}>
        <div className="flex size-9 flex-none items-center justify-center rounded-xl bg-gradient-to-br from-[#8E7CF0] to-[#6C5CE7] text-white shadow-[0_4px_12px_rgba(108,92,231,0.3)]">
          <Network className="size-4" />
        </div>
        {!collapsed && (
          <div className="min-w-0 leading-tight">
            <div className="truncate text-[14px] font-bold tracking-tight text-foreground">{t('app.title')}</div>
            <div className="text-[11px] font-medium text-[var(--accent-text)]">{t('app.subtitle')}</div>
          </div>
        )}
      </div>
      <nav className={cn('flex-1 overflow-y-auto pb-3', collapsed ? 'space-y-3 px-4' : 'space-y-2 px-3')}>
        {collapsed ? (
          /* 收起态（用户 2026-11-25 定版）：只留 5 个大目录（分组）图标，一组一个，17 个小项一律不露；
             悬停出分组名；点分组图标→展开侧栏并展开该分组选具体页。 */
          <ul className="space-y-3">
            {NAV_GROUPS.map((group) => {
              const hasActive = group.items.some((it) => isActivePath(it.to));
              return (
                <li key={group.id}>
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <button
                        type="button"
                        aria-label={gl(group)}
                        aria-current={hasActive ? 'page' : undefined}
                        onClick={() => {
                          setGroupFolded((s) => ({ ...defaults, ...s, [group.id]: false }));
                          onExpand();
                        }}
                        className={cn(
                          'relative flex size-12 cursor-pointer items-center justify-center rounded-xl transition-colors',
                          hasActive
                            ? 'bg-[var(--surface-active)] font-semibold text-[var(--accent-text)] [&_svg]:text-primary'
                            : 'text-muted-foreground hover:bg-[var(--surface-active)]/60 hover:text-foreground',
                        )}
                      >
                        <group.icon className="size-5 shrink-0" />
                      </button>
                    </TooltipTrigger>
                    <TooltipContent side="right">{gl(group)}</TooltipContent>
                  </Tooltip>
                </li>
              );
            })}
          </ul>
        ) : (
          NAV_GROUPS.map((group) => {
            const folded = isFolded(group.id);
            const hasActive = group.items.some((it) => isActivePath(it.to));
            return (
              <div key={group.id}>
                <button
                  type="button"
                  className="flex w-full cursor-pointer items-center justify-between rounded-lg px-2.5 pt-1.5 pb-1 text-[11px] font-semibold tracking-wider text-[var(--subtle-foreground)] hover:text-muted-foreground"
                  aria-expanded={!folded}
                  onClick={() => setGroupFolded((s) => ({ ...defaults, ...s, [group.id]: !isFolded(group.id) }))}
                >
                  <span className="flex items-center gap-1.5">
                    {gl(group)}
                    {folded && hasActive && <span className="size-1.5 rounded-full bg-primary" aria-label={t('app.sidebar.hasActive')} />}
                  </span>
                  <ChevronDown className={cn('size-3.5 transition-transform', folded && '-rotate-90')} />
                </button>
                {!folded && (
                  <ul className="space-y-0.5">
                    {group.items.map((item) => (
                      <li key={item.key}>
                        <NavLink to={item.to} end={item.to === '/'} className={({ isActive }) => itemCls(isActive)}>
                          <item.icon className="size-[18px] shrink-0" />
                          {il(item)}
                        </NavLink>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            );
          })
        )}
      </nav>
      <div className={cn('flex flex-none border-t border-sidebar-border p-2', collapsed ? 'justify-center' : 'justify-end')}>
        <Tooltip>
          <TooltipTrigger asChild>
            <button
              type="button"
              onClick={onToggle}
              aria-label={collapsed ? t('app.sidebar.expand') : t('app.sidebar.collapse')}
              aria-pressed={collapsed}
              className="flex size-9 cursor-pointer items-center justify-center rounded-xl text-muted-foreground transition-colors hover:bg-[var(--surface-active)] hover:text-[var(--accent-text)]"
            >
              {collapsed ? <PanelLeftOpen className="size-[18px]" /> : <PanelLeftClose className="size-[18px]" />}
            </button>
          </TooltipTrigger>
          <TooltipContent side="right">{collapsed ? t('app.sidebar.expand') : t('app.sidebar.collapse')}</TooltipContent>
        </Tooltip>
      </div>
    </aside>
  );
}

function Topbar({ user }: { user: CurrentUserOut | null }) {
  const location = useLocation();
  const { t } = useI18n();
  const meta = pageMeta(location.pathname);
  const roleKey = user ? (`role.${user.role}` as MsgKey) : null;
  return (
    <header className="mx-4 mt-4 flex h-14 flex-none items-center gap-3 px-1">
      <span className="text-[13px] text-muted-foreground">{t(meta.group)}</span>
      <span className="text-xs text-[var(--subtle-foreground)]">›</span>
      <h1 className="text-[17px] font-bold tracking-tight text-foreground">{t(meta.title)}</h1>
      <div className="flex-1" />
      <GlobalSearch />
      <LangSwitch />
      {user && (
        <div className="flex items-center gap-2 rounded-2xl border border-border bg-card px-2.5 py-1.5 text-[13px] shadow-[var(--shadow-soft)]">
          <span className="flex size-7 items-center justify-center rounded-full bg-gradient-to-br from-[#8E7CF0] to-[#6C5CE7] text-xs font-semibold text-white">
            {user.username.slice(0, 1).toUpperCase()}
          </span>
          <span className="font-medium text-foreground/95">{user.username}</span>
          <Badge variant="secondary" className="px-1.5 py-0 text-[11px]">
            {roleKey && ['admin', 'operator', 'viewer'].includes(user.role) ? t(roleKey) : user.role}
          </Badge>
        </div>
      )}
    </header>
  );
}

// 当前身份（仅用于角色提示；无会话闸、失败不拦截、不跳转）
function useCurrentUser(): CurrentUserOut | null {
  const [user, setUser] = useState<CurrentUserOut | null>(null);
  useEffect(() => {
    let alive = true;
    getMe()
      .then((r) => {
        if (alive) setUser(r.data);
      })
      .catch(() => {
        if (alive) setUser(null);
      });
    return () => {
      alive = false;
    };
  }, []);
  return user;
}

function Shell() {
  const { lang } = useI18n();
  const user = useCurrentUser();
  const role = user?.role ?? null;
  const location = useLocation();
  const navigate = useNavigate();
  const [setupRequired, setSetupRequired] = useState<boolean | null>(null);
  const [sidebarCollapsed, setSidebarCollapsed] = usePersistentState<boolean>(LS_SIDEBAR, false);

  useEffect(() => {
    let alive = true;
    getSetupStatus()
      .then((s) => {
        if (alive) setSetupRequired(s.setup_required);
      })
      .catch(() => {
        if (alive) setSetupRequired(false);
      });
    return () => {
      alive = false;
    };
  }, []);

  useEffect(() => {
    if (setupRequired && location.pathname !== '/setup') {
      navigate('/setup', { replace: true });
    }
  }, [setupRequired, location.pathname, navigate]);

  // 首启：全屏呈现，不带全局骨架
  if (location.pathname === '/setup') {
    if (setupRequired === false) return <Navigate to="/" replace />;
    return (
      <Suspense fallback={<PageLoading />}>
        <Routes>
          <Route path="/setup" element={<FirstRunWizardPage />} />
        </Routes>
      </Suspense>
    );
  }
  if (setupRequired) {
    return <Navigate to="/setup" replace />;
  }

  return (
    <div className="flex h-full">
      <Sidebar
        collapsed={sidebarCollapsed}
        onToggle={() => setSidebarCollapsed((c) => !c)}
        onExpand={() => setSidebarCollapsed(false)}
      />
      <div className="flex min-w-0 flex-1 flex-col">
        <Topbar user={user} />
        <main className="flex min-h-0 flex-1 flex-col overflow-auto px-4 pt-2 pb-4">
          <div className="flex min-h-0 flex-1 flex-col">
            <Suspense fallback={<PageLoading />}>
            {/* key=lang：切语言时页面整体重挂载，页内 tr() 在渲染期重新求值（即时生效；页内未保存的输入会清空） */}
            <Routes key={lang}>
              <Route path="/" element={<GraphPage />} />
              <Route path="/overview" element={<OverviewPage />} />
              <Route path="/events" element={<EventsPage />} />
              <Route path="/audit" element={<AuditPage role={role} />} />
              <Route path="/settings" element={<SettingsPage role={role} />} />
              <Route path="/hosts" element={<HostsPage role={role} />} />
              <Route path="/hosts/:id" element={<HostDetailPage role={role} />} />
              <Route path="/components" element={<Navigate to="/deploy-wizard?open=registry" replace />} />
              <Route path="/devices" element={<DevicesPage role={role} />} />
              <Route path="/credentials" element={<CredentialsPage role={role} />} />
              <Route path="/deploy-wizard" element={<DeployWizardPage role={role} />} />
              <Route path="/deploy-center" element={<DeployCenterPage role={role} />} />
              <Route path="/cluster-deploy" element={<ClusterDeployPage role={role} />} />
              <Route path="/config" element={<ConfigGenPage role={role} />} />
              <Route path="/ai-gen" element={<AIGenPage />} />
              <Route path="/config-management" element={<ConfigManagementPage role={role} />} />
              <Route path="/datasources" element={<DatasourcesPage />} />
              <Route path="/panel-builder" element={<PanelBuilderPage />} />
              <Route path="/mib" element={<MibOidPage role={role} />} />
              <Route path="/mib-library" element={<MibLibraryPage role={role} />} />
              <Route path="/tasks" element={<TasksPage />} />
              <Route path="/tasks/:id" element={<TaskDetailPage role={role} />} />
              <Route path="/quality" element={<QualityPage role={role} />} />
              <Route path="/logs" element={<LogsPage />} />
              <Route path="*" element={<Navigate to="/" replace />} />
            </Routes>
            </Suspense>
          </div>
        </main>
      </div>
    </div>
  );
}

export default function App() {
  // 首屏载荷治理：G6 引擎 chunk 约 1.4MB，懒加载首次进入链路图要现下载+解析
  // （实测约 15s 白屏感）。首屏渲染后趁空闲预取 GraphPage chunk，进图时只剩
  // 数据请求（接口约 13ms）；预取失败静默（导航时仍可按需加载）。
  useEffect(() => {
    const prefetch = () => {
      import('./pages/GraphPage').catch(() => undefined);
    };
    const ric = (window as { requestIdleCallback?: (cb: () => void, opts?: { timeout: number }) => number }).requestIdleCallback;
    if (ric) {
      ric(prefetch, { timeout: 4000 });
    } else {
      const id = window.setTimeout(prefetch, 2500);
      return () => window.clearTimeout(id);
    }
  }, []);
  return (
    <LangProvider>
      <BrowserRouter>
        <div className="h-full">
          <Shell />
        </div>
      </BrowserRouter>
    </LangProvider>
  );
}
