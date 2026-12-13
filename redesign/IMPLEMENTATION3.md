# 第三轮实施记录（IMPLEMENTATION3）

范围：任务一＝全站淡紫薰衣草重构＋四类页面骨架＋侧栏收起/分组折叠（奶油色系作废）；任务二＝H10 向导配置步右侧功能面板对接。
改前源码备份：`redesign/backup_phase3/src/`（整份 src 快照，可直接对比或回滚）。

## 红线核对

- 路由：`App.tsx` 中 `<Route>` 共 22 条（20 条业务路由＋`/setup`＋`*` 兜底），路径、元素、props 与改前逐条一致；只改了导航分组与壳样式。
- 接口：`src/api/client.ts` 只**新增**了 `WizardConfigField` / `WizardConfigFieldKind` 类型、`WizardConfigEntry.fields?` 字段、`applyDeployPlanConfigField()`（POST `/api/deploy-plans/config-apply-field`）。既有函数、路径、请求形状都没改。
- 数据流：各页的 load/save/校验/建单逻辑一行没改。新增的前端状态只有：侧栏收起、分组折叠、入口收藏/最近使用（localStorage），以及设置页当前选中的分组、组件库视图切换、H10 字段提交中/错误态。这些都不进后端，也不进落单判定。
- 状态色：四态令牌（ok 绿 / warn 黄 / down 红 / unknown 灰）保持原色相，unknown 只把灰调成冷灰 `#8E8C99`。所有 `state-*` 用法原样保留。组件库卡片的健康圆点映射为 healthy→绿、unhealthy→红、checking→紫（进行中，非四态）、其余→灰，**未知不涂绿**。演示琥珀 `--state-demo` 保留。
- 奶油色：`#FBF7EF / #8A5A3B / #3B3128 / #D6C3A6` 等在 `src/` 下已无引用（已全局检索确认）。

## 公共层

| 文件 | 改动 |
|---|---|
| `styles.css` | `.dark` 令牌整体换成薰衣草系（主色 `#6C5CE7`、白卡、淡紫边、`--shadow-soft`、渐变底 `--app-gradient`）。Tremor 两套令牌同步换色。新增组件层原语：`.module-card`、`.pill-bar/.pill/.pill-count`、`.stat-icon`、`.entry-card/.entry-icon`、`.toggle`、`.seg`、`.type-chip`、`.ledger-page`、`.workbench-page` |
| `lib/theme.ts` | 画布中性色与主强调色换成薰衣草系，状态色语义不变 |
| `ui/card.tsx` | 20px 圆角＋柔和淡紫阴影 |
| `ui/button.tsx` | 主按钮紫色实心＋紫色投影，次按钮（outline）白底紫字描边 |
| `ui/badge.tsx` | default 改淡紫底紫字 |
| `ui/tabs.tsx` | 胶囊风标签条（白底、选中淡紫填充紫字） |
| `ui/table.tsx` | 单元格 `py-3`（行高放宽） |
| `ui/sheet.tsx` | 遮罩与阴影换色 |
| `components/DataTable.tsx` | 外层改成台账白卡（工具条＋表格＋分页同卡），表头淡紫底，搜索框加宽。功能不变 |
| `components/StatBlock.tsx` | `StatCard` 新增可选 `icon`（左侧紫色渐变图标块），大数字 26/700。原 props 与点击联动不变 |
| 新增 `components/EntryGrid.tsx` | 类型A 原语：`PillTabs`、`EntryGroup`、`EntryCard`、`useEntryPrefs`（收藏/最近使用/常用，存 localStorage） |
| 新增 `components/ConfigFieldsPanel.tsx` | H10 右侧功能面板 |

## 壳（App.tsx）

- 侧栏是悬浮的白色大圆角卡（圆角 24px，外留 16px），内容区透出淡紫渐变底。
- 导航按任务书分 5 组：总览 / 资源 / 部署 / 运维 / 系统。凭据移到「系统」，组件库、MIB/OID 移到「资源」，事件中心、审计移到「运维」。
- 选中项：淡紫填充＋紫色图标＋左侧 3px 紫竖条。
- 收起/展开开关在侧栏底部。收起后是 72px 图标栏，悬停有 tooltip。状态存 `localStorage['mibui.sidebar.collapsed']`。
- 分组标题可点击折叠，运维、系统默认折叠。状态存 `localStorage['mibui.sidebar.groups']`。折叠的组里如果有当前页，标题旁会出紫点。
- 顶栏：面包屑（分组 › 标题）＋全局搜索＋头像区（渐变圆头像＋用户名＋角色）。详情页面包屑归到「资源」/「运维」。

## 逐页

| 页面 | 骨架 | 改动 |
|---|---|---|
| 组件库 /components | A | 顶部胶囊标签（全部/收藏/最近使用/常用，带计数）＋按 category 分组的卡片网格（图标块、名称、层级徽章、扩展标、key/版本数说明、健康圆点、右箭头、收藏星）。点卡片＝原详情抽屉。卡内保留「版本管理」，卡片视图工具条保留「核实健康状态」。右侧有卡片/列表切换，列表视图就是原 DataTable（全部列、汇总卡联动、搜索、核实按钮）。统计卡、类别下拉、版本管理面板、抽屉都保留 |
| MIB 库 /mib-library | A | 品牌分类树改成品牌胶囊行（计数、未归类标、企业号段保留）。下面是全部/收藏/最近使用/常用胶囊＋刷新，再下面是按品牌分组的版本包卡片（状态徽章、停用/未归类标、厂商·来源·OID 数·时间）。点卡片＝原「包详情」，卡内保留启停。包详情/文件、OID 树两张卡改为下方并排两栏。搜索、扫描面板、导入面板保持原样 |
| 设置 /settings | C | 页头卡（标题、服务状态、刷新、创建备份）。左侧 4 个设置项卡：运行状态 / 平台备份与恢复 / 账号与角色 / 契约边界；右侧显示对应详情面板。提示类 Alert 常驻右栏顶部。角色（枚举）改成选项卡式单选（新建、编辑两处），账号状态（布尔）改成紫色 toggle，active/disabled 取值不变。保存、创建、停用、恢复武装的调用一行没动。当前页没有可写的数值型字段，所以没有放滑杆 |
| 设备、主机、部署中心、审计、事件中心、日志、MIB/OID | B | 根容器加 `ledger-page`，原有统计卡、筛选、动作按钮保留；表格换成新台账白卡（DataTable 公共改造） |
| 凭据 | B | 新增统计卡：凭据档案数 / 类型数 / 只读档案数 / 设有效期数（取已加载的 rows） |
| 任务中心 | B | 新增统计卡：总数 / 排队+执行中 / 成功（绿点）/ 失败+部分失败（红点），未加载时显示 — |
| 模板资产 | B | 新增统计卡：模板版本行 / 启用中 / 类别数（/5）/ 模板变量数 |
| 集群部署 | B | 新增统计卡：集群组 / 档位模板 / 预置档位 / 可用主机 |
| 配置生成 | B | 新增统计卡：设备 / 配置目标 / 组件实例 / 六步链 |
| 部署向导 | D | 页头说明进白卡，步骤条改胶囊条（选中淡紫填充紫字），配置步每个组件卡改成白色大圆角卡＋阴影。H10 见下 |
| 主机详情、任务详情、采集质量 | D | 根容器加 `workbench-page`，Card 统一白色大圆角＋柔和阴影，按钮随公共层变紫 |
| 链路图 / | D | 布局没动，画布中性色随 `theme.ts` 换成薰衣草系，容器和按钮随公共层 |
| 首启 /setup | — | 全屏，没加骨架，只跟着令牌换色 |

## H10 右侧功能面板

- `client.ts`：新增 `WizardConfigField {id, kind, label, value, target_key?, target_status?, editable}`、`WizardConfigEntry.fields?`，以及 `applyDeployPlanConfigField(componentKey, content, fieldId, value): Promise<string>`。
- `DeployWizardPage.tsx` 配置步：只要 `fields` 非空，组件卡就变成左右两栏。左栏是原 Textarea 和原按钮行（存草稿并校验 / 还原生成原文 / 校验结果徽章 / 校验错误 / 请求错误），一个都没删。右栏是 `ConfigFieldsPanel`（`lg:w-[300px]`，窄屏落到下方），按 下一跳→采集目标→监听→路径→参数→说明 分组。
- 三态徽章：`in_plan` 紫色实心「在本单」、`existing` 紫色描边「已有实例」、`missing` 琥珀「⚠ 不在本单」，同时显示 `target_key`。
- 可编辑字段：回车或失焦、且值有变化时提交。调用 `applyField` 时以当前编辑器全文（没编辑过就用生成原文）请求，返回的 `content` 经 `setEdit(key, {text})` 写回。dirty 判定与 `entryReady`、建单逻辑都没变，仍须用户点「存草稿并校验」才落版。提交期间该输入框禁用并显示转圈（`fieldBusy`），失败时面板顶部红字显示（`fieldErr`）。同一组件一次只提交一个字段。
- `fields` 为空或缺失时不渲染右栏，回到原单栏布局。

## 自测说明

- 静态核对（已做）：
  - 路由条数对比，22 条与改前一致。
  - 新改文件逐个检查 import：没有重复、没有未用（对应 tsconfig 的 `noUnusedLocals`）、没有和本地声明重名。
  - 主要改造文件的 JSX `<div>` 开闭数量和改前对比一致。
  - `src/` 下已无奶油色色值。
- **构建：这次没能在本机跑通 `npm run build`。** 我的执行环境不允许启动外部进程（node/npm），只能读写文件。任务书写的 `C:\Users\evan\nodejs\PFiles64\nodejs` 也不存在，PATH 里的 Node 在 `D:\node.js\`。请双击项目根目录的 `一键构建.bat`，它会依次跑 `npm ci` 和 `npm run build`（`tsc -b && vite build`），日志写到 `redesign/build-log.txt`。如有报错，把日志发回来，我按报错修。
- 构建通过后的手工自测清单：
  1. 侧栏：收起/展开后刷新，状态保留；收起后悬停图标出名称；运维、系统默认折叠，展开后刷新也保留；20 个导航项都能进对应页。
  2. 组件库：卡片点开详情抽屉；星标收藏后「收藏」标签有计数；打开过的组件出现在「最近使用」，打开 2 次以上的出现在「常用」；「版本管理」能打开面板；列表视图里功能与原来一致。
  3. MIB 库：品牌胶囊切换、卡片点开包详情、启停、OID 树、扫描、导入都正常。
  4. 设置：4 个设置项切换正常；角色单选、状态开关改完后「保存账号变更」/「创建账号」的请求体与原来一致。
  5. 部署向导配置步：后端返回 `fields` 时出右栏；编辑字段回车后编辑器内容更新，徽章变「已修改」；没点「存草稿并校验」前「下一步」仍被拦；`fields` 为空时是单栏。
  6. 状态色：未检测、无数据的健康状态显示灰色，不显示绿色。
