# 第二阶段实施记账（IMPLEMENTATION.md）

> 日期：2026-11-22 · 工作目录：`C:\Users\evan\quick-work\mibui-ui-redesign\frontend`
> 改前备份：`redesign\backup_phase2\`（`src\` 全量 + `index.html`），可整目录还原。
> 依据：`redesign\DESIGN.md`（信息架构 / 导航 / 状态色铁律 / 组件规范）+ 第二阶段用户新决定：
> ① 前端完全去掉登录，后端鉴权由用户另行放开；② 视觉改为**奶油色系**（奶白/米色底、奶咖色柔和边框、大圆角、模块化卡片），**不沿用** prototype.html 的深色风。
> 说明：DESIGN.md §4.1 的深色色值被本阶段的奶油系令牌取代；信息架构、导航分组、四态铁律、组件规范其余条款照旧执行。

---

## 一、登录相关代码删除清单

| 文件 | 删除 / 改动 |
|---|---|
| `src/pages/LoginPage.tsx` | **整文件删除**（登录表单、失败锁定提示、`?next=` 回跳、首启跳转） |
| `src/App.tsx` | 删除 `/login` 路由与 `LoginPage` 导入；删除 `useAuth` 会话闸（`getMe` 校验 → 失败清 token → 跳 `/login?next=`）；删除 `mibui:unauthorized` 全局 401 监听；删除"会话校验中…/加载中…"闸态；删除顶栏用户下拉菜单与「登出」；删除 `pageTitle` 中的「登录」分支；删除 `getToken/clearToken/logout` 导入。`bypassPaths` 登录豁免逻辑移除 |
| `src/api/client.ts` | 删除 `TOKEN_KEY`、`getToken`、`setToken`、`clearToken`；删除 `request()` 中 `Authorization: Bearer` 注入；删除 401 → 清令牌 + 派发 `mibui:unauthorized`；删除 `LoginOut`、`login()`、`logout()`；删除 5 处文件上传/下载函数（审计 CSV 导出、设备 CSV 导入、设备 CSV 导出/模板、MIB 包上传、MIB zip 导入）中的令牌注入；删除 SSE 进度流 `connectTaskStream` 的令牌注入（保留 `Last-Event-ID` 头与 `?last_seq=` 补拉）。文件头注释改为"前端登录已移除" |
| `src/pages/TaskDetailPage.tsx` | `fetchOrderDetail` 删除 `localStorage.getItem('mibui_token')` 与 Bearer 头 |
| `src/pages/FirstRunWizardPage.tsx` | 首启完成后由 `navigate('/login')` 改为 `navigate('/')` 直进总览；提示文案"请用新账号登录"改为"直接进入总览控制台" |

**保持原样（按"API 路径与请求形状不变"）**：所有 `/api/*` 路径、HTTP 方法、请求体、查询参数、multipart 字段名均未改动。
**保留的身份读取**：`GET /api/auth/me` 仍被调用（App 读角色给各页做只读提示；设置页用于"不允许停用当前账号"防自锁）。失败时 `role=null`，不拦截、不跳转。`CurrentUserOut`、`getMe` 保留。
**保留的首启闸**：`/setup` 与 `getSetupStatus` 闸属于平台初始化（主密钥 + 管理员），不是登录，原样保留。

> ⚠ 后端未放开鉴权前，所有业务接口会返回 401，页面会显示各自既有的加载失败态（这是预期行为，前端已无登录入口）。

---

## 二、全局视觉（奶油色系）

| 文件 | 改动 |
|---|---|
| `index.html` | 首屏背景 `#0B0F14` → 奶白 `#FBF7EF`，`color-scheme: light`；`<html>` 保留 `dark` 类（作为既有 `dark:` 变体与 Tremor dark 家族的挂载点，色值已全部换成浅色）并加 `cream` 标记类 |
| `src/styles.css` | 整套令牌换为奶油系：底 `#FBF7EF`、卡片 `#FFFDF8`、米色悬停 `#F3EADB`、正文深咖 `#3B3128`、次文本 `#7D6E5F`；**奶咖色柔和边框** `--border #E8DCC8` / `--border-strong #D6C3A6`；主色可可棕 `#8A5A3B`（避开四态色相）；侧栏米色 `#F6EFE3`；图表色板改为暖中性色，不占用四态色。`--radius` 0.375rem → **0.75rem**（大圆角）；Tremor 圆角 0.25/0.375 → 0.5/1rem；卡片暖阴影；滚动条奶咖色。新增 `@layer components`：`.module-card`、`.page-head`、`.gap-note`（缺口说明条） |
| `src/lib/theme.ts` | G6 画布侧四态色同步为浅底可读版；节点描边/标签/标签底/分组容器底改为奶油系；演示琥珀 `#C27C2C`；主强调色改可可棕 |

### 状态色铁律落实
- 四态令牌：ok `#2F9E5B` 绿 / warn `#D4A20F` 黄 / down `#D2433A` 红 / unknown `#8E8A85` 灰，仅用于状态。
- `StateBadge`：新增形状冗余（● / ▲ / ■ / ◌ / ○）；**未登记的状态值一律回落 unknown（灰 + 虚线描边）**，不可能落到绿色；胶囊大圆角。
- 清除页面中散落的硬编码 Tailwind 色（emerald/amber/sky/zinc 等），统一改用状态令牌；见第四节逐页记录。
- 任务"执行中"原用黄色（占用 warn），改为中性主色；进度条"已取消"原用红色，改为灰（cancelled 不是 down）；"部分成功"进度条改黄。
- G6 节点 `STATE_COLOR[d.state] ?? STATE_COLOR.unknown`：未知回落灰，核对无误。

### 公共组件（`src/components`）
| 组件 | 改动 |
|---|---|
| `ui/card.tsx` | `rounded-lg` → `rounded-2xl`，加暖色柔和阴影（模块化卡片） |
| `ui/button.tsx` | 圆角 `rounded-xl`（sm `rounded-lg`）；悬停色由青蓝改为深可可棕/奶咖 |
| `ui/badge.tsx` | 胶囊形 `rounded-full` |
| `ui/input/select/textarea/dropdown-menu/alert/tabs/tooltip/skeleton/sheet` | 圆角放大（`rounded-md/[4-6px]` → `rounded-xl/lg`）；浮层阴影改暖色；抽屉遮罩由黑 60% 改深咖 25% + 轻模糊 |
| `ui/checkbox.tsx` | 保持小圆角 `rounded-md`（复选框不宜过圆） |
| `StateBadge.tsx` | 见上；`AgentBadgeChip` 胶囊化；`EmptyState` 圆角 |
| `DockerBadge.tsx` | 胶囊化；三态口径不变（未检测=灰，永不渲染成「无 Docker」） |
| `StatBlock.tsx` | KPI 卡 `rounded-2xl`；"筛选中"标胶囊化；`TaskProgress` 四态着色修正（见上） |
| `EndpointPointingsCard.tsx` | zinc → unknown 令牌；sky → 中性主色；成功反馈 emerald → ok 令牌 |
| `DevicePorts.tsx` | 截断提示 amber → warn 令牌 |
| `GlobalSearch.tsx` | 保留全部逻辑（防抖、序号守卫、四组跳转、截断提示）；浮层圆角与暖阴影 |
| `DataTable / DrillPanel / ComponentDetailDrawer / OnboardWizard / VersionPicker` | 仅圆角放大，逻辑零改动 |

---

## 三、骨架与导航（`src/App.tsx`）

- 布局改为**模块化浮动骨架**：左侧圆角侧栏卡片（240px，`m-3`，`rounded-2xl`），顶栏为独立圆角卡片，主区留 12px 外边距，页面内容以卡片模块排列。
- 导航分组**原样保留**：总览 / 资产管理 / 部署 / 配置 / 任务 + 系统（事件中心 / 审计 / 设置）；条目、图标、路径、`end` 精确匹配均不变。选中态改为白色卡片浮起 + 奶咖描边。
- 顶栏：面包屑「分组 / 页面标题」+ 全局搜索 + 当前身份胶囊（来自 `/api/auth/me`，取不到则不显示；无下拉、无登出）。
- 侧栏底部加四态图例（● 正常 ▲ 警告 ■ 异常 ◌ 未知）。
- 路由：**20 条业务路由 + `/setup` 首启**全部保留，`*` 兜底回 `/`；删去 `/login`。

---

## 四、逐页记录（20 条业务路由 + 首启）

所有页面：功能区、按钮、表单、过滤、分页、下钻链接、URL query 深链**零删减**；只改视觉（继承新令牌与圆角组件）及下表所列具体改动。各页 `role` 入参类型不变（`string | null`）。

| # | 路由 | 页面文件 | 本阶段改动 |
|---|---|---|---|
| 1 | `/` | GraphPage.tsx | 圆角；G6 画布色经 theme.ts 换为奶油系，节点未知回落灰（已核对）；视图/下钻/时间窗 URL query 逻辑不变 |
| 2 | `/events` | EventsPage.tsx | 圆角；逻辑不变 |
| 3 | `/audit` | AuditPage.tsx | Recharts 柱图：网格/坐标/提示框/柱色由深色硬编码改为奶油系（柱色可可棕，非状态色）；圆角；CSV 导出（仅 admin）不变 |
| 4 | `/settings` | SettingsPage.tsx | 圆角；`getMe` 用于防自锁保留；备份/武装恢复/账号管理逻辑不变 |
| 5 | `/hosts` | HostsPage.tsx | 继承新视觉；`?edit=` 深链、检测/安装 Docker、退役、批量安装不变 |
| 6 | `/hosts/:id` | HostDetailPage.tsx | docker 部署模式标由 sky 硬编码改中性主色；五区与深链不变 |
| 7 | `/components` | ComponentsPage.tsx | 继承新视觉；零部署入口原则不变 |
| 8 | `/devices` | DevicesPage.tsx | 继承新视觉；Tracker 四色（emerald/amber/red/zinc）对应四态，核对无误 |
| 9 | `/credentials` | CredentialsPage.tsx | 继承新视觉；明文不出参/巡检不变 |
| 10 | `/deploy-wizard` | DeployWizardPage.tsx | 「演示」标由 amber（易混 warn）改为演示琥珀令牌；其余 amber 提示改 warn 令牌；六步逻辑不变 |
| 11 | `/deploy-center` | DeployCenterPage.tsx | 圆角；逻辑不变 |
| 12 | `/cluster-deploy` | ClusterDeployPage.tsx | "状态未知节点…不涂绿"提示由 amber 改为 **unknown 灰**（未知用灰，铁律）；圆角 |
| 13 | `/config` | ConfigGenPage.tsx | 实测"有值/通过"由 emerald 改 ok 令牌；带病 OID / pending 提示框由 amber 改 warn 令牌并圆角；六步与第 5 步硬闸不变 |
| 14 | `/templates` | DeviceConfigTemplatesPage.tsx | 圆角；逻辑不变 |
| 15 | `/mib` | MibOidPage.tsx | 继承新视觉；`?module=` 深链不变 |
| 16 | `/mib-library` | MibLibraryPage.tsx | 圆角；逻辑不变 |
| 17 | `/tasks` | TasksPage.tsx | "执行中"徽标由 warn 黄改中性主色（不占四态）；其余不变 |
| 18 | `/tasks/:id` | TaskDetailPage.tsx | 删除订单详情请求的令牌注入（见第一节）；SSE 直播、取消任务不变；圆角 |
| 19 | `/quality` | QualityPage.tsx | 圆角；逻辑不变 |
| 20 | `/logs` | LogsPage.tsx | 圆角；逻辑不变 |
| — | `/setup` | FirstRunWizardPage.tsx | 完成后进 `/`（见第一节）；主密钥一次性明文提示 amber → warn 令牌 |

---

## 五、构建核对

- 本机 `frontend\` 下没有 `node_modules`，也没有 node 环境，**我无法在本机实跑 `tsc -b && vite build`**；以下为人工静态核对：
  - 已全局检索：`getToken / setToken / clearToken / logout / LoginOut / login( / mibui_token / mibui:unauthorized / LoginPage / Authorization` 在 `src/` 中**零引用**（只剩两处说明性注释）。
  - `App.tsx` 导入全部被使用（`noUnusedLocals` 通过）：移除了不再使用的 `LogOut`、`useCallback`、DropdownMenu 系列导入；`Tooltip` 仍用于 `ready=false` 分支。
  - 删除令牌注入后，各上传/下载函数中的 `const headers = new Headers()` 仍作为 `fetch` 的 `headers` 参数使用，不产生未使用变量。
  - Tremor `ProgressBar.color` 只用了其合法命名色（red / zinc / emerald / amber / cyan）。
  - 未新增任何依赖。
- 请在 `frontend\` 执行 `npm ci && npm run build` 验收；若有报错，请把报错原文发我。
