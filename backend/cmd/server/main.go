// cmd/server —— 平台后端入口：装配、启动校验（schema 版本 + 种子校验和）、优雅退出（SPEC 3.2）。
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	"mibui-fusion/backend/internal/api"
	"mibui-fusion/backend/internal/logsink"
	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/seed"
	"mibui-fusion/backend/internal/service"
	"mibui-fusion/backend/internal/service/agentorders"
	agentup "mibui-fusion/backend/internal/service/agentup"
	"mibui-fusion/backend/internal/service/backupsvc"
	"mibui-fusion/backend/internal/service/credcheck"
	"mibui-fusion/backend/internal/service/datasources"
	deploysvc "mibui-fusion/backend/internal/service/deploy"
	"mibui-fusion/backend/internal/service/devprobe"
	"mibui-fusion/backend/internal/service/healthsynth"
	"mibui-fusion/backend/internal/service/hostinfo"
	"mibui-fusion/backend/internal/service/miblib"
	"mibui-fusion/backend/internal/service/mibsvc"
	"mibui-fusion/backend/internal/service/reconcile"
	"mibui-fusion/backend/internal/service/traprx"
	"mibui-fusion/backend/internal/service/upstream"
	"mibui-fusion/backend/internal/service/versionwatch"
	"mibui-fusion/backend/internal/sshx"
)

type config struct {
	Server struct {
		Addr string `yaml:"addr"`
	} `yaml:"server"`
	Database struct {
		Path        string `yaml:"path"`
		BackupsRoot string `yaml:"backups_root"` // 平台备份落盘根目录（task-fix-backups；缺省 data/backups）
	} `yaml:"database"`
	MasterKey struct {
		Path string `yaml:"master_key_path"` // 主密钥文件（0600；与备份分开保管——DESIGN §16 待定项默认值）
	} `yaml:"master_key"`
	Seed struct {
		ComponentsYAML string `yaml:"components_yaml"`
	} `yaml:"seed"`
	Deploy struct {
		ArtifactsRoot      string `yaml:"artifacts_root"`       // 平台侧产物根目录（防任意文件读护栏）
		DeployRoot         string `yaml:"deploy_root"`          // 目标机部署根目录（本机靶机口径）
		MaxHostConcurrency int    `yaml:"max_host_concurrency"` // 主机级并发上限（缺省 3，硬顶 5——SPEC 10.2.4）
		// VerifyVMBaseURL 三步终判证据源 VM 基址（R-19b/FT-4：缺省本机共置 127.0.0.1:8428，
		// 多机部署必须按实际 VM 取值覆盖；环境变量 MIBUI_VERIFY_VM_BASE_URL 可再覆盖）。
		VerifyVMBaseURL string `yaml:"verify_vm_base_url"`
	} `yaml:"deploy"`
	Mibs struct {
		Root    string `yaml:"root"`     // MIB 包落盘根目录（缺省 data/mibs；pkg-<name> 子目录）
		SeedDir string `yaml:"seed_dir"` // 平台预置标准 RFC MIB（缺省 seed/mibs，定版点 3）
	} `yaml:"mibs"`
	HealthSynth struct {
		// RouteMap 探活/VM 查询目标改写（"host:port=host:port" 逗号分隔）——SSH 隧道等受限网络
		// 通路承载（测试床口径）；缺省空=直连，生产零影响。
		RouteMap string `yaml:"route_map"`
		// Enabled 周期调度开关（指针：未配置=启用——SPEC 7.1 状态按周期批量计算是
		// 默认形态，只有显式 false 才退回纯手动触发）。
		Enabled *bool `yaml:"enabled"`
		// IntervalSec 调度周期秒（<=0 取缺省 60，与最快采集档对齐）。
		IntervalSec int `yaml:"interval_sec"`
	} `yaml:"healthsynth"`
	CredentialCheck struct {
		// Enabled 定时巡检开关（指针：未配置=启用——凭据检活是默认运维形态，
		// 只有显式 false 才退回纯手动巡检）。
		Enabled *bool `yaml:"enabled"`
		// IntervalSec 调度周期秒（<=0 取缺省 1800=30 分钟；首轮延迟 45s 错峰）。
		IntervalSec int `yaml:"interval_sec"`
	} `yaml:"credential_check"`
	DeviceProbe struct {
		// Enabled 设备周期探活开关（指针：未配置=启用；显式 false 才停，
		// 手动端点 POST /api/devices/:id/probe 仍可用）。
		Enabled *bool `yaml:"enabled"`
		// IntervalSec 无设备级周期时的全局缺省探活周期秒（<=0 取缺省 300）。
		IntervalSec int `yaml:"interval_sec"`
	} `yaml:"device_probe"`
	Upstream struct {
		// SyncEnabled 后台从 GitHub release 自动同步新版本（只新增 pending_verify 行，
		// 不覆盖已锁版本、不抢默认版）；SyncIntervalHours 缺省 6 小时。
		SyncEnabled       bool   `yaml:"sync_enabled"`
		SyncIntervalHours int    `yaml:"sync_interval_hours"`
		ProxyURL          string `yaml:"proxy_url"` // 可选：GitHub 抓取代理（如 http://proxy:2080）
	} `yaml:"upstream"`
	// Backup 件7 平台自身备份：计划定时备份 / 大动作前自动备份 / 一键恢复自重启。
	// 调度三项与大动作前两项只是「库内未存设置时」的缺省——设置页改过即以库内 seed_meta backup_schedule 为准。
	Backup struct {
		ScheduleEnabled  *bool `yaml:"schedule_enabled"`   // 未配置=启用
		IntervalHours    int   `yaml:"interval_hours"`     // <=0 取 24
		KeepScheduled    int   `yaml:"keep_scheduled"`     // <=0 取内置缺省 1
		PreActionEnabled *bool `yaml:"pre_action_enabled"` // 未配置=启用
		KeepPreAction    int   `yaml:"keep_pre_action"`    // <=0 取内置缺省 1
		// SelfRestartOnRestore 一键恢复后允许平台以退出码 75 自退出、由守护进程（交付单元 Restart=on-failure）拉起；
		// 缺省 false——无守护进程时自退出=平台停着，须人工启动。
		SelfRestartOnRestore bool `yaml:"self_restart_on_restore"`
	} `yaml:"backup"`
}

func main() {
	// 显式接受新种子器校验和子命令（修复残留 (a)）：老库升级新种子的显式步骤——
	// 先落库新校验和（含审计），再正常启动（SPEC 3.4 守卫按新值复核）。
	// 必须在 flag.Parse 前拦截：否则本参数会被当作未知位置参数静默忽略、平台直起。
	if len(os.Args) > 1 && os.Args[1] == "seed-accept-checksum" {
		seedAcceptChecksum()
		return
	}
	cfgPath := flag.String("config", "configs/server.yaml", "平台自身配置文件路径")
	flag.Parse()
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("配置加载失败: %v", err)
	}
	// GitHub 抓取代理（可选；受限网络下让 api.github.com / releases.atom 走代理）。
	if cfg.Upstream.ProxyURL != "" {
		os.Setenv("HTTPS_PROXY", cfg.Upstream.ProxyURL)
		os.Setenv("HTTP_PROXY", cfg.Upstream.ProxyURL)
		os.Setenv("MIBUI_UPSTREAM_PROXY", cfg.Upstream.ProxyURL)
		log.Printf("上游版本同步代理：%s", cfg.Upstream.ProxyURL)
	}
	// 终判证据源 VM 基址（R-19b/FT-4）：yaml 配置项之外允许环境变量覆盖（容器编排等
	// 不便改 yaml 的部署形态；MIBUI_ 前缀同 MIBUI_SEED_DEMO 惯例），覆盖时打启动日志留痕。
	if v := os.Getenv("MIBUI_VERIFY_VM_BASE_URL"); v != "" {
		cfg.Deploy.VerifyVMBaseURL = v
		log.Printf("终判证据源 VM 基址：环境变量 MIBUI_VERIFY_VM_BASE_URL 覆盖为 %s", v)
	}
	// 构建版本（F-C1b）：部署脚本在 tmux 启动行写 MIBUI_BUILD_SHA=$SHA（git 短 SHA）——
	// 建单时随计划固化，供失败单二进制变更闸判定（失败单在二进制版本变更后允许真建新单）。
	// 未注入（本地开发/旧启动方式）时为空，闸不生效。
	if v := os.Getenv("MIBUI_BUILD_SHA"); v != "" {
		deploysvc.BinaryVersion = v
		log.Printf("平台构建版本：MIBUI_BUILD_SHA=%s（F-C1b 失败单二进制闸已启用）", v)
	}
	// 免登录模式（2026-11-22 用户拍板去登录页）：开启必须在启动日志显形，禁静默生效。
	if api.AuthDisabled {
		log.Printf("警告：免登录模式已开启（MIBUI_AUTH_DISABLED=1），会话闸以本机 admin 身份放行")
		//  高危口二次确认闸状态显形（只报有无，绝不打印确认码本体）。
		if api.DangerConfirmCode != "" {
			log.Printf("高危口二次确认闸已启用：免登录下退役/回滚/恢复类写口须带确认码请求头")
		} else {
			log.Printf("警告：免登录模式下未配置 MIBUI_DANGER_CONFIRM_CODE——高危口（退役/回滚/恢复）将被二次确认闸全部拒绝（fail-closed）")
		}
	}

	// 件7 一键恢复：开机换库在打开平台库之前执行（此刻进程未持有库文件=停服态；无标记即跳过）
	backupsRoot := cfg.Database.BackupsRoot
	if backupsRoot == "" {
		backupsRoot = "data/backups"
	}
	bootRestore, bootErr := backupsvc.ApplyBootRestore(backupsRoot, cfg.Database.Path)
	if bootErr != nil {
		log.Printf("[backup] 一键恢复开机换库失败（当前库保持原样，继续启动）: %v", bootErr)
	} else if bootRestore != nil {
		log.Printf("[backup] 一键恢复开机换库：%s（backup #%d %s）", bootRestore.Status, bootRestore.Marker.BackupID, filepath.Base(bootRestore.Marker.BackupFile))
	}

	// 数据库
	db, err := repo.Open(cfg.Database.Path)
	if err != nil {
		log.Fatalf("数据库打开失败: %v", err)
	}
	defer db.Close()

	// 迁移（可重复执行不报错）
	applied, err := migrate.Run(db.DB, "migrations")
	if err != nil {
		log.Fatalf("迁移失败: %v", err)
	}
	if len(applied) > 0 {
		log.Printf("迁移已应用: %v", applied)
	}
	cur, _ := migrate.Current(db.DB)
	log.Printf("schema 版本: %d", cur)

	// 种子入库（components.yaml → DB；校验和不一致拒绝启动）
	seeded, checksum, err := seed.Load(db, cfg.Seed.ComponentsYAML)
	if err != nil {
		log.Fatalf("种子加载失败: %v", err)
	}
	log.Printf("组件种子: %d 条（components.yaml sha256 前 12 位 %s）", seeded, checksum[:min(12, len(checksum))])

	// 占位登记对账（placeholder_apis 表；《占位清单》文件见 docs/PLACEHOLDERS.md）。
	// 返工书 6 定版语义：每次启动与注册表对账（非冷启动专属）——已点亮接口清账、未点亮保留；
	// 对账前后行数落启动日志与平台自身日志（差异显形，禁静默漂移）。
	regBefore, regAfter, err := db.SyncPlaceholders(api.PlaceholderRegistry())
	if err != nil {
		log.Fatalf("占位登记对账失败: %v", err)
	}
	log.Printf("占位接口登记: %d 条（一律 501；库内对账 %d→%d，已点亮清账、未点亮保留）",
		len(api.PlaceholderRegistry()), regBefore, regAfter)

	// 平台自身日志通道（日志 L1，task-fix-placeholders）：HTTP 访问与启动/退出应用日志异步落库；
	// nil 安全——通道故障只降级为不落库，不影响请求路径。
	logSink := logsink.New(db)
	logSink.PruneRetention(time.Now())
	logSink.Log(0, logsink.LevelInfo, "app", fmt.Sprintf(
		"平台启动：schema v%d，种子 %d 条（sha256 前 12 位 %s），占位登记对账 %d→%d 条",
		cur, seeded, checksum[:min(12, len(checksum))], regBefore, regAfter), "")

	// HTTP 服务（主密钥管理器随装配注入：首启向导 B18 与 WP-03 凭据链共用；
	// 部署引擎 WP-04：SSH 连接池 + sudo 白名单 + 主机并发上限 3）
	mk := masterkey.New(cfg.MasterKey.Path)
	pool := sshx.NewPool()
	deployEngine := deploysvc.NewEngine(db, mk, pool, deploysvc.DefaultWhitelist(), deploysvc.EngineConfig{
		ArtifactsRoot:      cfg.Deploy.ArtifactsRoot,
		DeployRoot:         cfg.Deploy.DeployRoot,
		MaxHostConcurrency: cfg.Deploy.MaxHostConcurrency,
		VerifyVMBaseURL:    cfg.Deploy.VerifyVMBaseURL,
	})
	// 启动对账（10.4.4 会话中断语义）：上个进程遗留 queued/running 订单如实判失败，检查点保留可续装
	deployEngine.ReconcileInterrupted()
	// 件1 存量补纳管（启动时幂等执行一次：只补缺——已部署实例缺 config-target 的补上，已在册不重建；
	// 逐目标新建记 config_target_auto_manage 审计，有新建再记一条 config_target_backfill 汇总审计）
	if rep, err := deployEngine.BackfillConfigTargets(repo.AuditActor{Name: "system:startup"}, deploysvc.AutoManageTriggerStartup); err != nil {
		log.Printf("[config-management] 启动补纳管失败（不阻断启动，可在配置管理页手动补纳管）: %v", err)
	} else {
		log.Printf("[config-management] 启动补纳管：扫描实例 %d，新建目标 %d，已在册 %d，无受管文件 %d，跳过卸载 %d/演示 %d，错误 %d",
			rep.ScannedInstances, rep.CreatedTargets, rep.AlreadyManaged, rep.NoConfigFiles, rep.SkippedUndeployed, rep.SkippedDemo, len(rep.Errors))
	}
	// MIB 编译校验与 OID 树（WP-03：预设种子 + 包目录工作集；定版点 3 预设随平台版本管理）
	mibsRoot := cfg.Mibs.Root
	if mibsRoot == "" {
		mibsRoot = "data/mibs"
	}
	seedDir := cfg.Mibs.SeedDir
	if seedDir == "" {
		seedDir = "seed/mibs"
	}
	if err := os.MkdirAll(mibsRoot, 0o755); err != nil {
		log.Fatalf("MIB 包根目录创建失败: %v", err)
	}
	mibSvc := mibsvc.New(seedDir)
	// MIB 库域服务（change-017）：磁盘三区（library/quarantine/staging）+ 受控品牌字典 + 两段式入库；
	// 启动时受管库 verified 包目录重登记进 mibsvc 工作集（OID 树跨重启可见）。
	mibStore := miblib.NewStore(mibsRoot)
	if err := mibStore.EnsureZones(); err != nil {
		log.Fatalf("MIB 三区初始化失败: %v", err)
	}
	mibLib := miblib.New(db, mibSvc, mibStore)
	if verifiedPkgs, err := db.ListMibPackages(model.MibCompileVerified, "", ""); err == nil {
		registered := 0
		for _, p := range verifiedPkgs {
			if p.FilePath != nil && p.Enabled == 1 {
				mibSvc.AddPackageDir(*p.FilePath)
				registered++
			}
		}
		if registered > 0 {
			log.Printf("MIB 受管库工作集: verified 包目录重登记 %d 个", registered)
		}
	}
	// 健康四源合成引擎（SPEC 7.1）：探活器+VM 客户端默认直连；route_map 供受限网络（隧道）改写。
	synthEngine := &healthsynth.Engine{DB: db, Route: parseRouteMap(cfg.HealthSynth.RouteMap)}
	// 健康合成周期调度：状态按周期批量计算落库是 SPEC 7.1 默认形态，未配置=启用、
	// 周期缺省 60s；显式 enabled:false 才停（手动端点仍可用）。
	synthCtx, synthCancel := context.WithCancel(context.Background())
	if cfg.HealthSynth.Enabled == nil || *cfg.HealthSynth.Enabled {
		synthScheduler := &healthsynth.Scheduler{
			Runner:   synthEngine,
			Interval: time.Duration(cfg.HealthSynth.IntervalSec) * time.Second,
		}
		go synthScheduler.Run(synthCtx)
	} else {
		log.Printf("健康合成周期调度已按配置停用（POST /api/health/synthesis/run 手动触发仍可用）")
	}
	// 凭据定时自动巡检（H14）：未配置=启用、周期缺省 1800s；显式 enabled:false 才停
	// （手动端点 POST /api/credentials/:id/check 仍可用）。与健康合成共用进程生命周期。
	credCheckCtx, credCheckCancel := context.WithCancel(context.Background())
	if cfg.CredentialCheck.Enabled == nil || *cfg.CredentialCheck.Enabled {
		credScheduler := &credcheck.Scheduler{
			DB: db, MK: mk,
			Interval: time.Duration(cfg.CredentialCheck.IntervalSec) * time.Second,
		}
		go credScheduler.Run(credCheckCtx)
	} else {
		log.Printf("凭据定时巡检已按配置停用（手动巡检端点仍可用）")
	}
	// 设备周期性主动探活（H15）：未配置=启用、全局缺省周期 300s（设备级
	// collect_interval_sec 优先）；探活只落证据表，不改设备状态。
	devProbeCtx, devProbeCancel := context.WithCancel(context.Background())
	if cfg.DeviceProbe.Enabled == nil || *cfg.DeviceProbe.Enabled {
		devProbeScheduler := &devprobe.Scheduler{
			DB: db, MK: mk,
			DefaultInterval: time.Duration(cfg.DeviceProbe.IntervalSec) * time.Second,
		}
		go devProbeScheduler.Run(devProbeCtx)
	} else {
		log.Printf("设备周期探活已按配置停用（手动探活端点仍可用）")
	}
	// 数据源同步+探活（0027）：平台实例自动登记为数据源、全部数据源周期探活
	// 派生状态（unknown 留灰/up/down 如实）。周期 MIBUI_DATASOURCE_INTERVAL 缺省 2m。
	dsCtx, dsCancel := context.WithCancel(context.Background())
	defer dsCancel()
	go (&datasources.Scheduler{DB: db, MK: mk}).Run(dsCtx)
	// 实例状态复探对账（件13 整链装配）：手动端点与周期调度共用同一 Service
	// （Service.runMu 串行）；周期 MIBUI_RECONCILE_INTERVAL 缺省 5m，
	// off/0=关闭定期复探（手动端点 POST /api/reconcile/run 仍可用）。
	reconcileSvc := &reconcile.Service{DB: db, Pool: pool, MK: mk}
	if iv, enabled, note := reconcile.IntervalFromEnv(); enabled {
		if note != "" {
			log.Printf("实例状态复探：%s", note)
		}
		reconcileSvc.Interval = iv
		api.SetReconcileService(reconcileSvc)
		reconcileCtx, reconcileCancel := context.WithCancel(context.Background())
		defer reconcileCancel()
		go (&reconcile.Scheduler{Runner: reconcileSvc, Interval: iv}).Run(reconcileCtx)
	} else {
		api.SetReconcileService(reconcileSvc)
		log.Printf("实例状态复探周期调度已停用（%s；POST /api/reconcile/run 手动触发仍可用）", note)
	}
	// Agent 失联清扫（WP-05：online 超 3 个心跳周期 90s 设计值 → offline + agent_lost 事件；
	// 观测按缺失处理——Agent 永不是任何状态的唯一来源）
	agentSweeper := agentup.StartOfflineSweeper(db, 15*time.Second)
	// 主机事实检测与 Docker 可选安装（task-hostdocker：SSH 检测唯一实现+安装器；与部署引擎共用连接池）
	hostInfoSvc := &hostinfo.Service{DB: db, Pool: pool, MK: mk}
	// 组件官方版本对照（VS-3；github releases 15 条+缓存 90min+超时 5s；MIBUI_UPSTREAM_GITHUB_API 可覆盖基址）
	upstreamSvc := upstream.New("")
	// 上游版本自动同步（GitHub release → pending_verify 版本行；默认 6 小时一轮）
	versionSync := &versionwatch.Service{DB: db, Upstream: upstreamSvc,
		Interval: time.Duration(cfg.Upstream.SyncIntervalHours) * time.Hour}
	syncCtx, syncCancel := context.WithCancel(context.Background())
	if cfg.Upstream.SyncEnabled {
		go versionSync.Run(syncCtx)
		log.Printf("上游版本自动同步已启用（间隔 %s；只新增 pending_verify，不覆盖已锁版本）",
			func() time.Duration {
				if cfg.Upstream.SyncIntervalHours <= 0 {
					return 6 * time.Hour
				}
				return time.Duration(cfg.Upstream.SyncIntervalHours) * time.Hour
			}())
	}
	// 平台备份/恢复（task-fix-backups：B8 三接口；恢复走停服换文件，接口只武装不在线换文件）
	backupSvc := backupsvc.New(db, cfg.Database.Path, backupsRoot)
	// 件7：MIB 归档对象对齐到平台实际 MIB 根目录；调度缺省取 server.yaml backup 段；一键恢复自重启钩子
	backupSvc.MibsRoot = mibsRoot
	backupDefaults := backupsvc.DefaultScheduleSettings()
	if cfg.Backup.ScheduleEnabled != nil {
		backupDefaults.Enabled = *cfg.Backup.ScheduleEnabled
	}
	if cfg.Backup.IntervalHours > 0 {
		backupDefaults.IntervalHours = cfg.Backup.IntervalHours
	}
	if cfg.Backup.KeepScheduled > 0 {
		backupDefaults.KeepScheduled = cfg.Backup.KeepScheduled
	}
	if cfg.Backup.PreActionEnabled != nil {
		backupDefaults.PreActionEnabled = *cfg.Backup.PreActionEnabled
	}
	if cfg.Backup.KeepPreAction > 0 {
		backupDefaults.KeepPreAction = cfg.Backup.KeepPreAction
	}
	if err := backupDefaults.Validate(); err != nil {
		log.Printf("[backup] server.yaml backup 段越界，改用内置缺省: %v", err)
		backupDefaults = backupsvc.DefaultScheduleSettings()
	}
	backupSvc.ScheduleDefaults = backupDefaults
	restartCh := make(chan struct{}, 1)
	backupSvc.SelfRestart = cfg.Backup.SelfRestartOnRestore
	backupSvc.RequestRestart = func() {
		select {
		case restartCh <- struct{}{}:
		default:
		}
	}
	// 开机换库落痕（库已迁移：清待恢复标记、补登记快照后的备份文件、事件+审计）
	backupSvc.RecordBootRestore(bootRestore)
	// 备份目录独立性与可写实测（不阻断启动；不可写时设置页红显原因，计划/手动备份会如实失败）
	if root, err := backupSvc.CheckRoot(); err != nil {
		log.Printf("[backup] 备份目录校验失败（%s）: %v", root, err)
		logSink.Log(0, logsink.LevelWarn, "app", fmt.Sprintf("备份目录校验失败（%s）: %v", root, err), "")
	} else {
		log.Printf("[backup] 备份目录：%s（可写）", root)
	}
	backupCtx, backupCancel := context.WithCancel(context.Background())
	go backupSvc.RunScheduler(backupCtx, time.Minute)
	// 执行面订单服务（WP-10 缺口 A-1：pull/receipts/logs 三端点；签名密钥 data/keys/order_signing.key
	// 0600 首用生成——密钥对管理/轮换完备面归 C-1，此处置仅满足订单包签名交付）
	agentOrdersSvc := agentorders.New(db, filepath.Join(filepath.Dir(cfg.Database.Path), "keys"))
	if fp, err := agentOrdersSvc.PubkeyFingerprint(); err == nil {
		log.Printf("订单签名公钥指纹: %s（Agent 侧验签公钥分发归缺口 C-1）", fp)
	} else {
		log.Printf("订单签名密钥不可用（三端点将如实降级）: %v", err)
	}
	srv := &api.Server{DB: db, Graph: &service.GraphService{DB: db}, Topo: &service.TopologyService{DB: db}, MK: mk, Deploy: deployEngine, MIB: mibSvc, MibsRoot: mibsRoot, MibLib: mibLib, HealthSynth: synthEngine, HostInfo: hostInfoSvc, Upstream: upstreamSvc, VersionSync: versionSync, Backups: backupSvc, Logs: logSink, SeedYAML: cfg.Seed.ComponentsYAML, AgentOrders: agentOrdersSvc, VerifyVMBaseURL: cfg.Deploy.VerifyVMBaseURL}
	engine := api.NewRouter(srv)
	// 双配置联动时序机（P0-1）：等 vmagent 版本 active 后自动下发 snmp.yml。
	linkedCtx, linkedCancel := context.WithCancel(context.Background())
	defer linkedCancel()
	srv.StartLinkedDispatchWorker(linkedCtx)
	// ：集群组部署/回滚批次全成功后自动终判落标（20s 扫描，与手动终判同一实现）。
	autoVerdictCtx, autoVerdictCancel := context.WithCancel(context.Background())
	defer autoVerdictCancel()
	srv.StartClusterAutoVerdictWorker(autoVerdictCtx)
	srv.StartClusterUpgradeWorker(autoVerdictCtx)
	// MIB/OID 深挖⑤：SNMP Trap 接收（UDP 默认1162，MIBUI_TRAP_PORT 覆盖/0关闭；
	// 失败只记日志不拖死主服务）。
	trapRx, trapErr := traprx.Start(db, traprx.PortFromEnv())
	if trapErr != nil {
		log.Printf("[traprx] trap 接收启动失败（主服务不受影响）: %v", trapErr)
	}
	defer trapRx.Close()
	httpSrv := &http.Server{
		Addr:    cfg.Server.Addr,
		Handler: engine,
	}
	go func() {
		log.Printf("平台后端监听 %s", cfg.Server.Addr)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP 服务异常: %v", err)
		}
	}()

	// 优雅退出（件7：一键恢复自重启也走同一条优雅退出，最后以退出码 75 退出交守护进程拉起）
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	restartRequested := false
	select {
	case <-quit:
		log.Printf("收到退出信号，开始优雅退出…")
		logSink.Log(0, logsink.LevelInfo, "app", "平台退出：收到终止信号，优雅退出中", "")
	case <-restartCh:
		restartRequested = true
		log.Printf("一键恢复请求自重启，开始优雅退出…")
		logSink.Log(0, logsink.LevelInfo, "app", "平台退出：一键恢复请求自重启（退出码 75，由守护进程拉起后开机换库）", "")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(ctx); err != nil {
		log.Printf("优雅退出超时: %v", err)
	}
	syncCancel()
	synthCancel()
	credCheckCancel()
	devProbeCancel()
	backupCancel()
	deployEngine.Shutdown()
	agentSweeper.Stop()
	logSink.Close()
	log.Printf("已退出")
	if restartRequested {
		db.Close()
		os.Exit(backupsvc.RestartExitCode)
	}
}

// parseRouteMap "dst=local,dst=local" → RouteMap（健康合成探活/VM 查询通路改写；测试床隧道口径）。
func parseRouteMap(s string) healthsynth.RouteMap {
	out := healthsynth.RouteMap{}
	for _, pair := range strings.Split(strings.TrimSpace(s), ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		kv := strings.SplitN(pair, "=", 2)
		if len(kv) != 2 || strings.TrimSpace(kv[0]) == "" || strings.TrimSpace(kv[1]) == "" {
			log.Fatalf("healthsynth.route_map 配置非法: %q（应为 dst=local 逗号分隔）", pair)
		}
		out[strings.TrimSpace(kv[0])] = strings.TrimSpace(kv[1])
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func loadConfig(path string) (*config, error) {
	cfg := &config{}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// 缺省配置（开发用）
			cfg.Server.Addr = "127.0.0.1:8080"
			cfg.Database.Path = "data/platform.db"
			cfg.Seed.ComponentsYAML = "seed/components.yaml"
			return cfg, nil
		}
		return nil, err
	}
	if err := yaml.Unmarshal(b, cfg); err != nil {
		return nil, fmt.Errorf("解析配置 %s: %w", path, err)
	}
	if cfg.Server.Addr == "" {
		cfg.Server.Addr = "127.0.0.1:8080"
	}
	if cfg.Database.Path == "" {
		cfg.Database.Path = "data/platform.db"
	}
	if cfg.Seed.ComponentsYAML == "" {
		cfg.Seed.ComponentsYAML = "seed/components.yaml"
	}
	if cfg.MasterKey.Path == "" {
		cfg.MasterKey.Path = "data/master.key"
	}
	return cfg, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// seedAcceptChecksum 子命令：新种子器校验和显式接受（修复残留 (a)）。
// 用法：mibui-server seed-accept-checksum [-config <平台配置>] [-file <种子文件>] [-sha256 <对账值>]
// 读种子文件实算 sha256——所报对账值不符即拒（不许造假摘要）；
// 落库经 seed.AcceptChecksum（seed_meta upsert + 审计 action=seed_checksum_accept）。
// 本命令不碰启动守卫：接受后仍需正常启动流程按新值复核入库。
func seedAcceptChecksum() {
	fs := flag.NewFlagSet("seed-accept-checksum", flag.ExitOnError)
	cfgPath := fs.String("config", "configs/server.yaml", "平台自身配置文件路径")
	file := fs.String("file", "", "种子文件路径（缺省读配置 components_yaml）")
	sha := fs.String("sha256", "", "种子文件实算 sha256 对账值（可选；与文件实算不符即拒）")
	if err := fs.Parse(os.Args[2:]); err != nil {
		log.Fatalf("子命令参数解析失败: %v", err)
	}
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("配置加载失败: %v", err)
	}
	seedFile := *file
	if seedFile == "" {
		seedFile = cfg.Seed.ComponentsYAML
	}
	db, err := repo.Open(cfg.Database.Path)
	if err != nil {
		log.Fatalf("数据库打开失败: %v", err)
	}
	defer db.Close()
	if _, err := migrate.Run(db.DB, "migrations"); err != nil {
		log.Fatalf("迁移失败: %v", err)
	}
	old, new, err := seed.AcceptChecksum(db, seedFile, *sha, repo.AuditActor{Name: "cli"})
	if err != nil {
		log.Fatalf("种子校验和显式接受失败: %v", err)
	}
	log.Printf("种子校验和已显式接受：库内旧值 %s → 新值 %s（种子文件 %s sha256）",
		shortOr(old), shortOr(new), seedFile)
	log.Printf("审计 action=seed_checksum_accept 已落库；可正常启动（SPEC 3.4 守卫按新值复核）")
}

func shortOr(s string) string {
	if len(s) > 16 {
		return s[:16]
	}
	return s
}
