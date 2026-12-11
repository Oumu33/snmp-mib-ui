// nightingale.go —— 夜莺（n9e）成组部署（ 第 29 组件线 2026-11-27）：
// MySQL＋Redis 与夜莺成组一单部署——同单下发（单 compose 工程、三服务）、整组回滚
// （任一步失败整组回收，不留半成品）。
//
// 组语义落点（与任务书五项一一对应）：
//
//	① 同单下发：generateNightingaleGroupCompose 一份 compose 三服务（mysql/redis/nightingale），
//	   n9e 依赖两伴生服务端口（官方 compose-bridge 同口径：WAIT_HOSTS + depends_on），镜像逐件
//	   按锁定摘要拉取核验（禁浮动 tag）。
//	② 整组回滚：安装单 execute 判败 → nightingaleGroupRollback（compose down＋删组 compose 文件
//	   ＋删组数据目录）；退役单走既有 docker 通道卸载链（同一 compose 工程 down=整组停服）。
//	③ 首启自动建表：mysql 容器以官方镜像环境变量位建空库与专用账号（MYSQL_DATABASE/MYSQL_USER，
//	   不带任何 init SQL 挂载），n9e 首启自动迁移建表（官方能力）；生成物无任何人工 SQL 环节。
//	④ 默认口令强制改：stepVerifyNightingaleGroup 以官方默认口令登录→改密→验证旧口令失效→
//	   新口令可用；任一环失败即部署判败（未改不算部署完成）。
//	⑤ VM 数据源自动登记：以新口令登录后经夜莺 API upsert VictoriaMetrics 数据源（夜莺侧做真实
//	   连通性检查），不许人工在夜莺界面里配；登记失败部署判败。
//
// 凭据纪律：口令只经凭据档案引用（spec 内只存 credentials.id）；解密走 masterkey.DecryptWithAudit
// 且只驻内存；回执/日志/步骤 Detail 禁出现任何口令材料（只记布尔/计数/ID）。
package deploy

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"

	"net/http"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// boolResult 探活面结果视图。
func boolResult(ok bool) string {
	if ok {
		return "pass"
	}
	return "fail"
}

// runExitView TCP 探活退出码视图（通道层无回执记 -1）。
func runExitView(err error, r *sshx.RunResult) string {
	if err != nil && r == nil {
		return "-1"
	}
	if r == nil {
		return "-1"
	}
	return fmt.Sprintf("%d", r.ExitCode)
}

// ---- 组定版常量（官方发布物实物口径） ----

const (
	// NightingaleDefaultAdminPassword 夜莺官方默认管理员口令（v9.4.0 发布物 docker/initsql/a-n9e.sql
	// 第 29 行：insert users values(1,'root','Admin','root.2020',...)——发布物实物在案，非推断）。
	// 仅用于首启改密步的旧口令登录；改密后即失效，不进任何配置/回执。
	NightingaleDefaultAdminPassword = "root.2020"
	// nightingaleGroupProject 成组 compose 工程名（与既有 docker 通道 mibui-<key> 命名同构；
	// n9e 容器名=工程名，既有 compose down/inspect 链按此名操作）。
	nightingaleGroupProject = "mibui-nightingale"
	// n9eHTTPPort 夜莺 HTTP 口（官方 etc/config.toml [HTTP] Port=17000，注册表同口径）。
	n9eHTTPPort = 17000
	// 组伴生服务端口（官方 compose-bridge 实物：3306/6379；宿主侧仅 127.0.0.1 回环映射——
	// 供目标机健康探针 TCP 判活，不对网段开放）。
	n9eMySQLPort = 3306
	n9eRedisPort = 6379
	// n9eConfigContainerPath 配置容器内挂载点（官方镜像工作目录 /app，配置 ./etc/config.toml）。
	n9eConfigContainerPath = "/app/etc/config.toml"
	// mysqlEnvRemote 组内 mysql 服务专用环境文件（MYSQL_PASSWORD 位；0600 落盘，引擎在渲染配置步
	// 按凭据档案解密生成——口令不进 compose 正文/计划原文/回执）。
	mysqlEnvRemote = "/opt/mibui-testbed/etc/nightingale/mysql.env"
)

// mysqlEnvRemoteOf 组 mysql 环境文件路径（部署根前缀限定）。
func mysqlEnvRemoteOf(deployRoot string) string {
	if deployRoot == "" {
		return mysqlEnvRemote
	}
	return strings.TrimSuffix(deployRoot, "/") + "/etc/nightingale/mysql.env"
}

// stripRefTag 去掉镜像引用的 tag 段（最后一个 ':' 之后且不含 '/' 的部分）；
// 无 tag 或带注册表端口的引用原样返回。RepoDigests 比对专用。
func stripRefTag(ref string) string {
	i := strings.LastIndex(ref, ":")
	if i < 0 || strings.Contains(ref[i+1:], "/") {
		return ref
	}
	return ref[:i]
}

// nightingaleImage 成组伴生镜像锁定（digestfill 口径与组件版本库同规：无锁定摘要不许部署）。
type nightingaleImage struct {
	Ref       string // 官方镜像引用（含 tag：官方 compose-bridge 实物口径）
	DigestOCI string // manifest list 摘要（registry 实测登记；空=待 digestfill，部署拒绝）
}

// nightingaleGroupImages 组伴生镜像锁定台账（MySQL/Redis）：
// 官方 compose-bridge 实物 image= "mysql:8" / "redis:6.2"；摘要须 registry 实拉实测后回填
// （digestfill 线），未回填前成组部署拒绝（禁浮动 tag、禁编造摘要——SPEC 10.1.0 同口径）。
// 摘要回填（2026-11-28 专线 digestfill 实测）：Docker Hub registry API HEAD
// manifests 取 Docker-Content-Digest（manifest list），与 docker pull RepoDigests 同值口径。
var nightingaleGroupImages = map[string]nightingaleImage{
	"mysql": {Ref: "mysql:8", DigestOCI: "8c233bad33d520a7aae1c1e619c3a9775f4a1ba2d463d692fada04ec7f40be00"},
	"redis": {Ref: "redis:6.2", DigestOCI: "25e5c748e65892d29c2682a0f42d3b12765f9406cbe8eabe7acdc569f4708542"},
}

// OverrideNightingaleGroupDigests 临时替换组伴生台账摘要，返回还原函数。
// 跨包闸门测试专用（api 包无法触及未导出台账，需在未锁定态下验闸；生产代码不调用）。
// 台账实值已于 digestfill 回填锁定（mysql/redis 均有摘要），恒态下闸门放行属实；
// 闸门本身的拒绝路径靠本钩子模拟未锁定态钉死，不随台账实值漂移（ 定性）。
func OverrideNightingaleGroupDigests(mysqlDigest, redisDigest string) func() {
	oldMySQL := nightingaleGroupImages["mysql"]
	oldRedis := nightingaleGroupImages["redis"]
	nightingaleGroupImages["mysql"] = nightingaleImage{Ref: oldMySQL.Ref, DigestOCI: mysqlDigest}
	nightingaleGroupImages["redis"] = nightingaleImage{Ref: oldRedis.Ref, DigestOCI: redisDigest}
	return func() {
		nightingaleGroupImages["mysql"] = oldMySQL
		nightingaleGroupImages["redis"] = oldRedis
	}
}

// NightingaleGroupImageLocksPending 成组伴生镜像摘要未锁定清单（API 建单闸用；空=通道可走）。
func NightingaleGroupImageLocksPending() []string {
	pending := []string{}
	for _, name := range []string{"mysql", "redis"} {
		if img := nightingaleGroupImages[name]; img.DigestOCI == "" {
			pending = append(pending, fmt.Sprintf("%s（%s）", name, img.Ref))
		}
	}
	return pending
}

// nightingaleGroupNeeded 计划是否为夜莺成组单（install 含 nightingale 且携组规格）。
func nightingaleGroupNeeded(plan *model.OrderTargetPlan) bool {
	if plan == nil || plan.NightingaleGroup == nil {
		return false
	}
	for _, k := range plan.ResolvedKeys {
		if k == "nightingale" {
			return true
		}
	}
	return false
}

// ---- ① 同单下发：成组 compose 生成（单工程三服务） ----

// generateNightingaleGroupCompose 生成夜莺成组 docker-compose.yml（引擎生成落盘位
// <deploy_root>/compose/nightingale/docker-compose.yml；禁手改）：
//   - 三服务 nightingale/nightingale-mysql/nightingale-redis 同一 compose 工程（compose down
//     即整组回收——整组回滚的载体）；容器名 mibui-nightingale[-mysql|-redis]；
//   - 镜像逐件按锁定摘要引用（n9e=计划钉定版本库摘要；mysql/redis=组伴生台账，未锁定拒绝）；
//   - mysql 环境变量位建空库 n9e 与专用账号（官方镜像能力，无 init SQL——首启自动建表落点），
//     口令经 env_file 0600 文件注入（引擎渲染步按凭据档案解密生成，不进 compose 正文）；
//   - n9e 依赖两伴生服务（depends_on + 官方镜像 WAIT_HOSTS 等待，compose-bridge 同口径）；
//     配置经 cred:// 回填后的 config.toml bind 挂载（与 systemd 通道同一落盘内容）；
//   - 端口：n9e 17000/20090 对宿主开放（注册表定版）；mysql/redis 仅 127.0.0.1 回环映射
//     （健康探针 TCP 判活用，不对网段开放——官方 compose 口径收紧）。
func generateNightingaleGroupCompose(plan *model.OrderTargetPlan, pin model.OrderVersionPin, configRemote, planHash, deployRoot string, imageOverrides map[string]string) (string, error) {
	comp, ok := plan.Components["nightingale"]
	if !ok {
		return "", fmt.Errorf("组件 nightingale 未在计划解析结果中")
	}
	companion := plan.NightingaleGroup != nil && plan.NightingaleGroup.Companion
	if !companion && comp.ImageRef == "" {
		return "", fmt.Errorf("组件 nightingale 注册表无 image_ref（非镜像形态组件，docker 通道拒绝）")
	}
	if !companion && pin.ImageDigestOCI == "" {
		return "", fmt.Errorf("组件 nightingale 所钉版本 %s 未锁定镜像摘要（image_digest_oci 空）——无锁定镜像不许部署", pin.Version)
	}
	for _, name := range []string{"mysql", "redis"} {
		img := nightingaleGroupImages[name]
		if img.DigestOCI == "" {
			return "", fmt.Errorf("组伴生镜像 %s（%s）摘要未锁定（digestfill 回填前禁浮动 tag 部署——SPEC 10.1.0）", name, img.Ref)
		}
	}
	var b strings.Builder
	b.WriteString("# docker-compose.yml —— mibui-fusion 部署引擎生成（夜莺成组部署 ；禁手改）\n")
	b.WriteString("# 一单三服务（MySQL＋Redis 与夜莺成组）：compose down 即整组回收；镜像逐件锁定摘要（禁浮动 tag）。\n")
	fmt.Fprintf(&b, "# 计划 %s / 组件 nightingale / 钉定版本 %s\n", shortHash(planHash), pin.Version)
	fmt.Fprintf(&b, "name: %s\n", nightingaleGroupProject)
	b.WriteString("services:\n")

	// mysql（组伴生；官方 compose-bridge 实物 image=mysql:8）
	mysql := nightingaleGroupImages["mysql"]
	mysqlRepo := mysql.Ref
	if ov := imageOverrides["mysql"]; ov != "" {
		mysqlRepo = ov
	}
	fmt.Fprintf(&b, "  nightingale-mysql:\n")
	fmt.Fprintf(&b, "    image: \"%s@sha256:%s\"\n", mysqlRepo, mysql.DigestOCI)
	b.WriteString("    container_name: mibui-nightingale-mysql\n")
	b.WriteString("    restart: unless-stopped\n")
	b.WriteString("    environment:\n")
	b.WriteString("      # 空库与专用账号由官方镜像环境变量位自动创建（首启自动建表前提；无 init SQL、无人工 MySQL 环节）\n")
	b.WriteString("      MYSQL_DATABASE: \"n9e\"\n")
	b.WriteString("      MYSQL_USER: \"n9e\"\n")
	b.WriteString("      # 口令经 env_file（0600）注入，禁明文入 compose 正文\n")
	fmt.Fprintf(&b, "      MYSQL_RANDOM_ROOT_PASSWORD: \"1\"\n")
	b.WriteString("      TZ: Asia/Shanghai\n")
	fmt.Fprintf(&b, "    env_file:\n      - %s\n", mysqlEnvRemoteOf(deployRoot))
	fmt.Fprintf(&b, "    volumes:\n      - \"%s/data/nightingale/mysql:/var/lib/mysql\"\n", deployRoot)
	fmt.Fprintf(&b, "    ports:\n      - \"127.0.0.1:%d:3306\"\n", n9eMySQLPort)

	// redis（组伴生；官方 compose-bridge 实物 image=redis:6.2）
	redis := nightingaleGroupImages["redis"]
	redisRepo := redis.Ref
	if ov := imageOverrides["redis"]; ov != "" {
		redisRepo = ov
	}
	fmt.Fprintf(&b, "  nightingale-redis:\n")
	fmt.Fprintf(&b, "    image: \"%s@sha256:%s\"\n", redisRepo, redis.DigestOCI)
	b.WriteString("    container_name: mibui-nightingale-redis\n")
	b.WriteString("    restart: unless-stopped\n")
	b.WriteString("    environment:\n")
	b.WriteString("      TZ: Asia/Shanghai\n")
	fmt.Fprintf(&b, "    ports:\n      - \"127.0.0.1:%d:6379\"\n", n9eRedisPort)

	if companion {
		return b.String(), nil // systemd 伴生模式：compose 只含隐藏伴生 MySQL/Redis，n9e 本体走 unit
	}
	// nightingale（本体；镜像=计划钉定版本库摘要）
	n9eRepo := comp.ImageRef
	if ov := imageOverrides["nightingale"]; ov != "" {
		n9eRepo = ov
	}
	fmt.Fprintf(&b, "  nightingale:\n")
	fmt.Fprintf(&b, "    image: %s@sha256:%s\n", n9eRepo, pin.ImageDigestOCI)
	b.WriteString("    container_name: mibui-nightingale\n")
	b.WriteString("    restart: unless-stopped\n")
	b.WriteString("    environment:\n")
	b.WriteString("      GIN_MODE: release\n")
	b.WriteString("      TZ: Asia/Shanghai\n")
	b.WriteString("      # 官方镜像入口等待伴生服务端口就绪（compose-bridge 同口径）\n")
	fmt.Fprintf(&b, "      WAIT_HOSTS: mibui-nightingale-mysql:%d, mibui-nightingale-redis:%d\n", n9eMySQLPort, n9eRedisPort)
	if configRemote != "" {
		fmt.Fprintf(&b, "    volumes:\n      - \"%s:%s:ro\"\n", configRemote, n9eConfigContainerPath)
	}
	fmt.Fprintf(&b, "    ports:\n")
	fmt.Fprintf(&b, "      - \"%d:%d\"\n", n9eHTTPPort, n9eHTTPPort)
	b.WriteString("      - \"20090:20090\"\n")
	b.WriteString("    depends_on:\n")
	b.WriteString("      - nightingale-mysql\n")
	b.WriteString("      - nightingale-redis\n")
	b.WriteString("    command:\n      - \"/app/n9e\"\n")
	return b.String(), nil
}

// ---- ① 同单下发：组镜像按锁定摘要拉取核验（三件逐件，禁浮动 tag） ----

// stepImageFetchNightingaleGroup image_fetch 阶段夜莺组分步：n9e（计划钉定摘要）＋mysql/redis
// （组伴生台账摘要）逐件 docker pull＋RepoDigests 核验；任一件不符判败（禁把未锁定镜像洗白）。
func (e *Engine) stepImageFetchNightingaleGroup(ctx context.Context, ch sshx.Channel, o *model.DeployOrder,
	plan *model.OrderTargetPlan, hr *model.HostRun, s *model.OrderStep) (json.RawMessage, error) {
	pin := plan.Versions[s.ComponentKey]
	comp := plan.Components[s.ComponentKey]
	companion := plan.NightingaleGroup != nil && plan.NightingaleGroup.Companion
	if !companion && (comp.ImageRef == "" || pin.ImageDigestOCI == "") {
		return nil, fmt.Errorf("组件 nightingale 无锁定镜像摘要（image_digest_oci 空）——无锁定镜像不许部署")
	}
	type imageTarget struct {
		name string
		ref  string
		oci  string
	}
	targets := []imageTarget{
		{"mysql", nightingaleGroupImages["mysql"].Ref, nightingaleGroupImages["mysql"].DigestOCI},
		{"redis", nightingaleGroupImages["redis"].Ref, nightingaleGroupImages["redis"].DigestOCI},
	}
	if !companion {
		targets = append([]imageTarget{{"nightingale", comp.ImageRef, pin.ImageDigestOCI}}, targets...)
	}
	images := []map[string]any{}
	for _, t := range targets {
		if t.oci == "" {
			return mustJSONRaw(map[string]any{"images": images}),
				fmt.Errorf("组伴生镜像 %s（%s）摘要未锁定（digestfill 回填前禁浮动 tag 部署）", t.name, t.ref)
		}
		out, perr := e.pullDigestImage(ctx, ch, o, hr, s, t.ref, t.oci)
		if perr != nil {
			return mustJSONRaw(map[string]any{"images": images}),
				fmt.Errorf("组镜像 %s 拉取/核验失败（锁定摘要 %s…）: %w", t.name, shortHash(t.oci), perr)
		}
		effImage := fmt.Sprintf("%s@sha256:%s", t.ref, t.oci)
		if out.ViaMirror {
			effImage = out.EffectiveRef
		}
		images = append(images, map[string]any{
			"name": t.name, "image": fmt.Sprintf("%s@sha256:%s", stripRefTag(t.ref), t.oci),
			"effective_image": effImage, "repo_digests": out.RepoDigests, "pulled": out.Pulled,
			"via_mirror": out.ViaMirror,
		})
	}
	return mustJSONRaw(map[string]any{
		"images": images, "version": pin.Version,
		"note": "夜莺成组：n9e＋mysql＋redis 三件逐件按锁定摘要拉取核验（禁浮动 tag）；组伴生摘要取自组伴生台账（digestfill 口径）",
	}), nil
}

// ---- ① 同单下发：配置落盘＋组 compose 落盘（render_config 阶段组分步） ----

// nightingaleEffectiveRepos 从本台已成功的组 image_fetch 步回执取三件实际
// 生效仓库形（镜像加速前缀时为前缀形；无记录回空 map=官方形渲染）。
func nightingaleEffectiveRepos(hr *model.HostRun) map[string]string {
	out := map[string]string{}
	for _, st := range hr.Steps {
		if st.Stage != model.StageImageFetch || st.ComponentKey != "nightingale" || st.Status != model.StepSucceeded {
			continue
		}
		var d struct {
			Images []struct {
				Name           string `json:"name"`
				EffectiveImage string `json:"effective_image"`
			} `json:"images"`
		}
		if json.Unmarshal(st.Detail, &d) != nil {
			return out
		}
		for _, im := range d.Images {
			if i := strings.Index(im.EffectiveImage, "@sha256:"); i > 0 {
				out[im.Name] = im.EffectiveImage[:i]
			}
		}
		return out
	}
	return out
}

// stepRenderConfigNightingaleGroup 配置（cred:// 回填后 0600）＋组 mysql 环境文件（0600，按凭据档案
// 解密生成）＋组 compose 落盘；远端哈希逐件对账。回执不含任何口令材料。
func (e *Engine) stepRenderConfigNightingaleGroup(ctx context.Context, ch sshx.Channel, o *model.DeployOrder,
	plan *model.OrderTargetPlan, s *model.OrderStep, hr *model.HostRun) (json.RawMessage, error) {
	cfgReceipt, err := e.stepDeployConfig(ctx, ch, o, plan, s, hr.HostID)
	if err != nil {
		return nil, err
	}
	spec := plan.NightingaleGroup
	if spec == nil {
		return nil, fmt.Errorf("夜莺成组单缺组规格（nightingale_group）——建单闸应已拦截")
	}
	if spec.MySQLCredentialID <= 0 {
		return nil, fmt.Errorf("夜莺成组单缺 MySQL 口令凭据引用（mysql_password_credential_id=0）——禁空口令出组单")
	}
	// mysql.env（0600）：MYSQL_PASSWORD 位按凭据档案解密生成；口令不进回执。
	envReceipt, err := e.putNightingaleMySQLEnv(ctx, ch, o, spec.MySQLCredentialID, mysqlEnvRemoteOf(e.cfg.DeployRoot))
	if err != nil {
		return nil, err
	}
	configRemote := ""
	if ref, ok := plan.Configs[s.ComponentKey]; ok && ref.ConfigVersionID != 0 {
		configRemote = ref.FilePath
		if configRemote == "" {
			configRemote = fmt.Sprintf("%s/etc/%s/config", e.cfg.DeployRoot, s.ComponentKey)
		}
	}
	pin := plan.Versions[s.ComponentKey]
	composeContent, gerr := generateNightingaleGroupCompose(plan, pin, configRemote, o.PlanHash, e.cfg.DeployRoot, nightingaleEffectiveRepos(hr))
	if gerr != nil {
		return mustJSONRaw(map[string]any{"deploy_mode": model.DeployModeDocker, "mysql_env": envReceipt}), gerr
	}
	composePath := e.composeFilePath(s.ComponentKey)
	if err := ch.PutFile(ctx, composePath, []byte(composeContent), 0o644); err != nil {
		return nil, fmt.Errorf("compose 文件落盘失败: %w", err)
	}
	rh, err := ch.RemoteHash(ctx, composePath)
	if err != nil {
		return nil, fmt.Errorf("compose 远端哈希对账失败: %w", err)
	}
	sum := sha256Hex([]byte(composeContent))
	if rh != sum {
		return nil, fmt.Errorf("compose 远端哈希与本地不符（落地不完整）")
	}
	receipt := map[string]any{"deploy_mode": model.DeployModeDocker}
	if len(cfgReceipt) > 0 {
		_ = json.Unmarshal(cfgReceipt, &receipt)
	}
	receipt["mysql_env"] = envReceipt
	receipt["compose"] = map[string]any{
		"remote_path": composePath, "sha256": sum, "remote_sha256": rh,
		"services":   []string{"nightingale", "nightingale-mysql", "nightingale-redis"},
		"group_form": "一单三服务（MySQL＋Redis 与夜莺成组；compose down=整组回收）",
		"note":       "组 compose 引擎生成；mysql 空库与专用账号经官方镜像环境变量位自动创建（无 init SQL）；口令走 env_file 0600",
	}
	return mustJSONRaw(receipt), nil
}

// putNightingaleMySQLEnv 组 mysql 环境文件落盘（0600）：MYSQL_PASSWORD=凭据档案解密值。
// 回执只含路径/哈希/替换计数，禁口令材料。
func (e *Engine) putNightingaleMySQLEnv(ctx context.Context, ch sshx.Channel, o *model.DeployOrder,
	credID int64, remote string) (map[string]any, error) {
	if e.mk == nil {
		return nil, fmt.Errorf("主密钥未装配（mysql 口令凭据解密不可用）")
	}
	row, err := e.db.GetCredentialFullByID(credID)
	if err != nil || row == nil {
		return nil, fmt.Errorf("MySQL 口令凭据档案 %d 不可读", credID)
	}
	plain, err := e.mk.DecryptWithAudit(e.db, o.CreatedBy, "deploy-engine",
		model.AuditTargetCredential, fmt.Sprintf("%d", credID), row.SecretEnc)
	if err != nil {
		return nil, fmt.Errorf("MySQL 口令凭据解密失败: %w", err)
	}
	content := "MYSQL_PASSWORD=" + string(plain) + "\n"
	if err := ch.PutFile(ctx, remote, []byte(content), 0o600); err != nil {
		return nil, fmt.Errorf("mysql.env 落盘失败: %w", err)
	}
	rh, err := ch.RemoteHash(ctx, remote)
	if err != nil {
		return nil, fmt.Errorf("mysql.env 远端哈希对账失败: %w", err)
	}
	sum := sha256Hex([]byte(content))
	if rh != sum {
		return nil, fmt.Errorf("mysql.env 远端哈希与本地不符（落地不完整）")
	}
	return map[string]any{
		"remote_path": remote, "mode": "0600", "content_sha256": sum, "remote_sha256": rh,
		"credential_id": credID,
		"note":          "组 mysql 服务口令环境文件（0600；compose env_file 引用）；回执不含口令材料",
	}, nil
}

// ---- ① 同单下发：组启动（start_stop 阶段组分步） ----

// stepServiceStartNightingaleGroup compose up -d（单工程三服务整组起）＋逐容器 inspect 运行态复核
// （State.Running 三件全真才过；任一容器未运行=整组启动失败）。
func (e *Engine) stepServiceStartNightingaleGroup(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, s *model.OrderStep) (json.RawMessage, error) {
	composePath := e.composeFilePath(s.ComponentKey)
	base := "/usr/bin/docker compose -p " + nightingaleGroupProject + " -f " + composePath
	r, err := ch.Run(ctx, base+" up -d", sshx.RunOpts{Timeout: dockerComposeTimeout})
	if err != nil && (r == nil || sshx.KindOf(err) != sshx.ErrKindExit) {
		return nil, fmt.Errorf("compose up 失败: %w", err) // 通道层（连接/超时），非 compose 自身非零
	}
	if r != nil && r.ExitCode != 0 {
		lr, _ := ch.Run(ctx, base+" logs --tail 20", sshx.RunOpts{Timeout: 30 * time.Second})
		logs := ""
		if lr != nil && lr.ExitCode == 0 {
			logs = strings.TrimSpace(lr.Stdout)
		}
		return mustJSONRaw(map[string]string{"project": nightingaleGroupProject, "compose_file": composePath, "logs_tail": logs}),
			fmt.Errorf("docker compose up 非零退出 %d", r.ExitCode)
	}
	psOut := ""
	if pr, perr := ch.Run(ctx, base+" ps", sshx.RunOpts{Timeout: 30 * time.Second}); perr == nil && pr.ExitCode == 0 {
		psOut = strings.TrimSpace(pr.Stdout)
	}
	containers := []string{"mibui-nightingale-mysql", "mibui-nightingale-redis"}
	if plan.NightingaleGroup == nil || !plan.NightingaleGroup.Companion {
		containers = append([]string{"mibui-nightingale"}, containers...)
	}
	running := []string{}
	notRunning := []string{}
	for _, c := range containers {
		ir, ierr := ch.Run(ctx, "/usr/bin/docker inspect --format '{{.State.Running}} {{.State.Status}}' "+c, sshx.RunOpts{Timeout: 15 * time.Second})
		if ierr == nil && ir.ExitCode == 0 && strings.HasPrefix(strings.TrimSpace(ir.Stdout), "true") {
			running = append(running, c)
		} else {
			state := ""
			if ir != nil {
				state = strings.TrimSpace(ir.Stdout)
			}
			notRunning = append(notRunning, c+"（"+state+"）")
		}
	}
	if len(notRunning) > 0 {
		return mustJSONRaw(map[string]any{
			"project": nightingaleGroupProject, "compose_ps": psOut,
			"running": running, "not_running": notRunning,
		}), fmt.Errorf("组容器运行态复核未过（未在运行：%s）——整组不涂绿", strings.Join(notRunning, "、"))
	}
	return mustJSONRaw(map[string]any{
		"project": nightingaleGroupProject, "compose_file": composePath, "compose_ps": psOut,
		"running": running,
		"note":    "docker compose up -d（一单三服务整组起）；三容器 inspect State.Running 复核全过（=is-active 复核同位）",
	}), nil
}

// ---- 组健康（health_check 阶段组分步） ----

// stepHealthCheckNightingaleGroup 组健康三面判定（目标机侧真实探针）：
// mysql/redis 宿主回环 TCP 可达＋n9e HTTP 探活（注册口径 fallback=/metrics 200，verified=false
// 待实测回填——与 vminsert 等扩展条目同口径）；任一面未过=整组不涂绿。
func (e *Engine) stepHealthCheckNightingaleGroup(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, s *model.OrderStep) (json.RawMessage, error) {
	faces := []map[string]string{}
	// TCP 判活（bash /dev/tcp，目标机内置；timeout 有界）。重试窗 120s：MySQL 空库
	// 首启初始化（InnoDB 建表空间）常需数十秒才开 3306，窗内任一次通即过，窗尽
	// 仍不通如实判败不涂绿。
	// 探针命令教训（2026-11-28 夜莺三跑实锤，order 325/330/331 同因）：旧形
	// `timeout 3 </dev/null >/dev/tcp/...` 没有命令操作数——重定向由外层 shell
	// 施加于 timeout 进程本身，timeout 无程序可跑恒退出 125，探针在任何主机上
	// 都不可能成功（与 MySQL 启动快慢无关，mysqld 1 秒就绪时同样判败）。正形
	// 必须把 /dev/tcp 连接放进 timeout 辖下的子 bash：timeout 3 bash -c 'exec 3<>…'。
	type faceT struct{ name, addr string }
	facesList := []faceT{{"mysql", fmt.Sprintf("127.0.0.1:%d", n9eMySQLPort)}, {"redis", fmt.Sprintf("127.0.0.1:%d", n9eRedisPort)}}
	if plan.NightingaleGroup != nil && plan.NightingaleGroup.Mode == model.DeployModeSystemd {
		facesList = []faceT{{"mysql", plan.NightingaleGroup.MySQLAddr}, {"redis", plan.NightingaleGroup.RedisAddr}}
	}
	for _, face := range facesList {
		cmd := fmt.Sprintf("/bin/bash -c 'timeout 3 /bin/bash -c \"exec 3<>/dev/tcp/%s\"' 2>/dev/null; echo exit=$?", strings.Replace(face.addr, ":", "/", 1))
		deadline := time.Now().Add(120 * time.Second)
		var r *sshx.RunResult
		var err error
		ok := false
		attempts := 0
		for {
			attempts++
			r, err = ch.Run(ctx, cmd, sshx.RunOpts{Timeout: 10 * time.Second})
			if err == nil && r != nil && r.ExitCode == 0 && strings.Contains(r.Stdout, "exit=0") {
				ok = true
				break
			}
			if time.Now().After(deadline) || ctx.Err() != nil {
				break
			}
			time.Sleep(3 * time.Second)
		}
		faces = append(faces, map[string]string{
			"face": face.name, "probe": "tcp/" + face.addr,
			"result": boolResult(ok), "exit": runExitView(err, r),
			"attempts": fmt.Sprintf("%d", attempts),
		})
		if !ok {
			return mustJSONRaw(map[string]any{"faces": faces}),
				fmt.Errorf("组伴生服务 %s %s 探活未过（120s 重试窗耗尽）——整组不涂绿", face.name, face.addr)
		}
	}
	// n9e HTTP 探活（注册探活口径 verified=false → fallback /metrics 200；probe-verification 同口径）。
	// 预算 420s：n9e 首启建表期不开 HTTP 监听（vn2 实测 >120s 连接拒绝，
	// 2026-11-28 order 333/334 同因栽在默认 30s 窗）；窗内任一次 200 即过，
	// 窗尽如实判败不涂绿。
	cmd := fmt.Sprintf("/usr/bin/curl -fsS -m 5 -o /dev/null -w '%%{http_code}' http://127.0.0.1:%d/metrics", n9eHTTPPort)
	detail, err := e.runCurlHealthProbeBudget(ctx, ch, cmd, "nightingale health_probe verified=false → 已登记 fallback（TCP + GET /metrics 200）", 420*time.Second)
	if err != nil {
		return mustJSONRaw(map[string]any{"faces": faces, "n9e_probe": detail}),
			fmt.Errorf("夜莺 HTTP 探活未过：%w", err)
	}
	faces = append(faces, map[string]string{"face": "nightingale", "probe": fmt.Sprintf("http/127.0.0.1:%d/metrics", n9eHTTPPort), "result": "pass"})
	return mustJSONRaw(map[string]any{
		"faces": faces, "n9e_probe": detail,
		"note": "组健康三面（mysql/redis TCP＋n9e HTTP）全过；待实测回填后探活口径按注册端点收敛",
	}), nil
}

// ---- ④⑤ 部署完成闸：强制改密＋VM 数据源自动登记（data_verify 阶段组分步） ----

// stepVerifyNightingaleGroup 夜莺组部署完成闸（install 单 data_verify 位，不再设计性跳过）：
//
//	④ 默认口令强制改：官方默认口令登录→PUT /self/password 改密→旧口令必须登录失败→新口令登录可用。
//	   任一环失败部署判败（未改不算部署完成）。默认口令登录失败而新口令登录成功=上次执行已改密
//	   （续跑/重放场景），如实注记后续跑登记——不冒充本次改密。
//	⑤ VM 数据源自动登记：以可用口令登录后按组规格快照 upsert VictoriaMetrics 数据源（夜莺侧做
//	   真实连通性检查）；同名校验已指向同一 URL 时幂等注记。登记失败部署判败。
//
// 回执不含口令材料（布尔/ID/URL 面）。
func (e *Engine) stepVerifyNightingaleGroup(ctx context.Context, ch sshx.Channel, o *model.DeployOrder,
	plan *model.OrderTargetPlan, hr *model.HostRun, s *model.OrderStep) (json.RawMessage, error) {
	spec := plan.NightingaleGroup
	if spec == nil {
		return nil, fmt.Errorf("夜莺成组单缺组规格（nightingale_group）——建单闸应已拦截")
	}
	if spec.AdminPasswordCredentialID <= 0 {
		return nil, fmt.Errorf("夜莺成组单缺新管理员口令凭据引用（admin_password_credential_id=0）——未改默认口令不许出组单")
	}
	if e.mk == nil {
		return nil, fmt.Errorf("主密钥未装配（新管理员口令凭据解密不可用）")
	}
	row, err := e.db.GetCredentialFullByID(spec.AdminPasswordCredentialID)
	if err != nil || row == nil {
		return nil, fmt.Errorf("新管理员口令凭据档案 %d 不可读", spec.AdminPasswordCredentialID)
	}
	newPass, err := e.mk.DecryptWithAudit(e.db, o.CreatedBy, "deploy-engine",
		model.AuditTargetCredential, fmt.Sprintf("%d", spec.AdminPasswordCredentialID), row.SecretEnc)
	if err != nil {
		return nil, fmt.Errorf("新管理员口令凭据解密失败: %w", err)
	}
	base := fmt.Sprintf("http://%s:%d", hr.MgmtIP, n9eHTTPPort)
	admin := spec.AdminUsername
	if admin == "" {
		admin = "root"
	}
	receipt := map[string]any{"base_url": base, "admin_username": admin, "password_credential_id": spec.AdminPasswordCredentialID}

	// ④ 默认口令强制改
	defaultToken, defaultLoginErr := n9eLogin(base, admin, NightingaleDefaultAdminPassword)
	switch {
	case defaultLoginErr == nil:
		// 默认口令仍可用 → 本次执行改密
		if err := n9eChangeSelfPassword(base, defaultToken, NightingaleDefaultAdminPassword, string(newPass)); err != nil {
			receipt["password_change"] = "failed"
			return mustJSONRaw(receipt), fmt.Errorf("默认管理员口令修改失败（未改不算部署完成）: %w", err)
		}
		// 旧口令必须失效（改掉默认口令的真凭据）
		if tok, err := n9eLogin(base, admin, NightingaleDefaultAdminPassword); err == nil && tok != "" {
			receipt["password_change"] = "failed"
			return mustJSONRaw(receipt), fmt.Errorf("改密后默认口令仍可登录——默认口令未改掉（未改不算部署完成）")
		}
		receipt["password_change"] = "done"
		receipt["old_password_rejected"] = true
	default:
		// 默认口令登录失败：可能上次执行已改密（续跑）——以新口令登录核实；也失败=凭据/状态面异常，如实判败
		tok, newLoginErr := n9eLogin(base, admin, string(newPass))
		if newLoginErr != nil || tok == "" {
			receipt["password_change"] = "unverifiable"
			return mustJSONRaw(receipt), fmt.Errorf("默认口令与新口令均登录失败（口令状态面无法核实，不冒充已改密）: 默认口令登录失败=%v；新口令登录失败=%v",
				defaultLoginErr, newLoginErr)
		}
		receipt["password_change"] = "already_done_prev_run"
		receipt["old_password_rejected"] = true
	}
	// 新口令登录取执行令牌（改密分支也统一以新口令复登核实新凭据可用）
	token, err := n9eLogin(base, admin, string(newPass))
	if err != nil || token == "" {
		return mustJSONRaw(receipt), fmt.Errorf("新口令登录失败（改密面未闭环）: %w", err)
	}
	receipt["new_password_usable"] = true

	// ⑤ VM 数据源自动登记（幂等：同名且同 URL=已登记注记；否则 upsert——夜莺侧真实连通性检查）
	// 首启窗口有界重试（订单 610 实证）：夜莺首启数十秒内会话存储可能未稳——改密与
	// 清单都已过、upsert 却回 HTTP 401 应答不可解析；同序列对稳态夜莺实测全通。
	// 401/不可解析/传输类错误重登后重试（至多 4 次、间隔 6s），业务拒绝不重试。
	var existing []n9eDatasource
	var listErr error
	for attempt := 1; ; attempt++ {
		existing, listErr = n9eDatasourceListByName(base, token, "prometheus", spec.VMDataSourceName)
		if listErr == nil || attempt >= 4 || !n9eTransientErr(listErr) {
			break
		}
		time.Sleep(6 * time.Second)
		if tok2, lerr := n9eLogin(base, admin, string(newPass)); lerr == nil && tok2 != "" {
			token = tok2
		}
	}
	if listErr != nil {
		return mustJSONRaw(receipt), fmt.Errorf("夜莺数据源清单读取失败: %w", listErr)
	}
	for _, ds := range existing {
		if ds.Name == spec.VMDataSourceName {
			if ds.dsURL() == spec.VMDataSourceURL {
				receipt["vm_datasource"] = map[string]any{
					"id": ds.ID, "name": ds.Name, "url": ds.dsURL(), "result": "already_registered",
					"note": "同名数据源已指向同一 VM 地址（幂等注记）",
				}
				return mustJSONRaw(receipt), nil
			}
			return mustJSONRaw(receipt), fmt.Errorf("夜莺已存在同名数据源 %q 但 URL 不一致（%s ≠ %s）——不许静默错登记，请先处置夜莺侧数据源", ds.Name, ds.dsURL(), spec.VMDataSourceURL)
		}
	}
	var dsID int64
	var upsertErr error
	for attempt := 1; ; attempt++ {
		dsID, upsertErr = n9eDatasourceUpsert(base, token, spec.VMDataSourceName, spec.VMDataSourceURL)
		if upsertErr == nil || attempt >= 4 || !n9eTransientErr(upsertErr) {
			break
		}
		time.Sleep(6 * time.Second)
		if tok2, lerr := n9eLogin(base, admin, string(newPass)); lerr == nil && tok2 != "" {
			token = tok2
		}
	}
	if upsertErr != nil {
		receipt["vm_datasource"] = map[string]any{"result": "failed", "name": spec.VMDataSourceName, "url": spec.VMDataSourceURL}
		return mustJSONRaw(receipt), fmt.Errorf("VictoriaMetrics 数据源自动登记失败（夜莺侧连通性检查或保存未过）: %w", upsertErr)
	}
	receipt["vm_datasource"] = map[string]any{
		"id": dsID, "name": spec.VMDataSourceName, "url": spec.VMDataSourceURL, "result": "registered",
		"note": "部署完成后自动登记（夜莺侧真实连通性检查通过）；不许人工在夜莺界面里配",
	}
	receipt["note"] = "夜莺组部署完成闸全过：默认口令已改（旧口令失效+新口令可用）＋VM 数据源已自动登记"
	return mustJSONRaw(receipt), nil
}

// ---- ② 整组回滚：安装判败整组回收（不留半成品） ----

// nightingaleGroupRollbackNeeded 安装单 execute 判败且为夜莺组单 → 整组回滚条件。
func nightingaleGroupRollbackNeeded(o *model.DeployOrder, plan *model.OrderTargetPlan) bool {
	return o != nil && o.OrderType == model.OrderTypeInstall &&
		plan != nil && plan.ExecMode == model.ExecModeExec && plan.NightingaleGroup != nil
}

// nightingaleGroupRollback 安装判败整组回滚（与 lifecycle 判败恢复同位：回执并入失败步骤 Detail，
// 不经回滚端点；订单状态仍为失败）。动作序＝compose down（整组停容器）→ inspect 复核容器不在 →
// 删组 compose 目录 → 删组数据目录（mysql/redis——首启未成，不留半初始化数据）。
// 每个动作尽力而为、逐项留痕；删除失败如实登记（现场保留待人工），不冒充已清。
func (e *Engine) nightingaleGroupRollback(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan,
	hr *model.HostRun, failed *model.OrderStep, prevDetail json.RawMessage) json.RawMessage {
	if ctx.Err() != nil {
		return appendRollbackNote(prevDetail, map[string]any{"rollback": "skipped", "reason": "任务取消（用户取消：执行器真停）"})
	}
	if plan.NightingaleGroup.Mode == model.DeployModeSystemd && !plan.NightingaleGroup.Companion {
		// systemd 二进制模式判败回滚：停 unit（外接 MySQL/Redis 不动——非平台伴生）。
		rollback := map[string]any{"rollback": "attempted", "trigger": "install_step_failed", "mode": "systemd"}
		if r, err := ch.Run(ctx, "/usr/bin/systemctl stop mibui-nightingale", sshx.RunOpts{Timeout: 60 * time.Second}); err == nil && r != nil && r.ExitCode == 0 {
			rollback["unit_stopped"] = true
		} else {
			rollback["unit_stopped"] = false
		}
		rollback["note"] = "夜莺 systemd 模式安装判败回滚：unit 已停；外接 MySQL/Redis 为用户已有服务不动"
		return appendRollbackNote(prevDetail, rollback)
	}
	if plan.NightingaleGroup.Companion {
		_, _ = ch.Run(ctx, "/usr/bin/systemctl stop mibui-nightingale", sshx.RunOpts{Timeout: 60 * time.Second})
	}
	rollback := map[string]any{"rollback": "attempted", "trigger": "install_step_failed", "actions": []any{}}
	actions := func(m map[string]any) {
		if arr, ok := rollback["actions"].([]any); ok {
			rollback["actions"] = append(arr, m)
		}
	}
	composePath := e.composeFilePath("nightingale")
	base := "/usr/bin/docker compose -p " + nightingaleGroupProject + " -f " + composePath
	ex, err := ch.Run(ctx, "/usr/bin/test -f "+composePath, sshx.RunOpts{Timeout: 5 * time.Second})
	composeExisted := err == nil && ex != nil && ex.ExitCode == 0
	if composeExisted {
		r, derr := ch.Run(ctx, base+" down", sshx.RunOpts{Timeout: dockerComposeTimeout})
		if derr == nil && r != nil && r.ExitCode == 0 {
			actions(map[string]any{"action": "compose_down", "result": "done"})
		} else {
			detail := ""
			if r != nil {
				detail = firstLineOf(r.Stderr)
			}
			actions(map[string]any{"action": "compose_down", "result": "failed", "detail": detail})
		}
	} else {
		// compose 未落盘（失败发生在更早步骤）：按容器名兜底回收已起容器
		for _, c := range []string{"mibui-nightingale", "mibui-nightingale-mysql", "mibui-nightingale-redis"} {
			r, rerr := ch.Run(ctx, "/usr/bin/docker rm -f "+c, sshx.RunOpts{Timeout: 60 * time.Second})
			if rerr == nil && r != nil && r.ExitCode == 0 {
				actions(map[string]any{"action": "docker_rm", "container": c, "result": "done"})
			}
		}
	}
	// inspect 复核：三容器均不可 inspect=回收达成
	leftover := []string{}
	for _, c := range []string{"mibui-nightingale", "mibui-nightingale-mysql", "mibui-nightingale-redis"} {
		if ir, ierr := ch.Run(ctx, "/usr/bin/docker inspect --format '{{.State.Running}}' "+c, sshx.RunOpts{Timeout: 15 * time.Second}); ierr == nil && ir != nil && ir.ExitCode == 0 {
			leftover = append(leftover, c)
		}
	}
	if len(leftover) == 0 {
		rollback["containers_gone"] = true
	} else {
		rollback["containers_gone"] = false
		rollback["leftover_containers"] = leftover
	}
	// 删组 compose 目录（compose 在场才删——失败发生在落盘前则无此物）
	if composeExisted {
		dir := e.composeDirOf("nightingale")
		if r, derr := ch.Run(ctx, "/usr/bin/rm -rf "+dir, sshx.RunOpts{Timeout: 30 * time.Second}); derr == nil && r != nil && r.ExitCode == 0 {
			actions(map[string]any{"action": "remove_compose_dir", "path": dir, "result": "done"})
		} else {
			actions(map[string]any{"action": "remove_compose_dir", "path": dir, "result": "failed"})
		}
	}
	// 删组数据目录（首启未成不留半初始化数据；rm 失败如实登记）
	dataDir := e.cfg.DeployRoot + "/data/nightingale"
	if r, derr := ch.Run(ctx, "/usr/bin/rm -rf "+dataDir, sshx.RunOpts{Timeout: 60 * time.Second}); derr == nil && r != nil && r.ExitCode == 0 {
		actions(map[string]any{"action": "remove_group_data", "path": dataDir, "result": "done"})
	} else {
		actions(map[string]any{"action": "remove_group_data", "path": dataDir, "result": "failed"})
	}
	rollback["note"] = "夜莺成组安装判败整组回滚（不留半成品）：容器/compose/组数据目录逐项回收留痕；删除失败项现场保留待人工"
	return appendRollbackNote(prevDetail, rollback)
}

// appendRollbackNote 把回滚回执并入失败步骤 Detail（既有回执键不动）。
func appendRollbackNote(prev json.RawMessage, rollback map[string]any) json.RawMessage {
	m := map[string]any{}
	if len(prev) > 0 {
		_ = json.Unmarshal(prev, &m)
	}
	m["nightingale_group_rollback"] = rollback
	b, err := json.Marshal(m)
	if err != nil {
		return prev
	}
	return b
}

// ---- 夜莺 API 客户端（纯函数面；测试直打，引擎步只做参数装配） ----

// n9eResp 夜莺统一应答（Render 口径：HTTP 200 + {"err":..., "data":...}；err 非空=业务失败）。
type n9eResp struct {
	Err  string          `json:"err"`
	Data json.RawMessage `json:"dat"` // 夜莺应答信封字段是 dat 不是 data（order 336 实锤：登录 HTTP 200 而 data 恒空、access_token 取不到）
}

type n9eDatasource struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	HTTP struct {
		URL string `json:"url"`
	} `json:"http"`
}

// dsURL 数据源 URL 视图（list 行的 http.url）。
func (d n9eDatasource) dsURL() string { return d.HTTP.URL }

// n9eTransientErr 瞬时错误判定（数据源登记有界重试的闸）：HTTP 401、应答不可
// 解析、传输类错误视为首启未稳可重试；带业务文案的拒绝（「被拒（…）」）是
// 夜莺的确定性答复，不重试。
func n9eTransientErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	if strings.Contains(msg, "被拒") {
		return false
	}
	for _, m := range []string{"HTTP 401", "不可解析", "connection refused", "connection reset", "EOF", "Timeout", "timeout", "no such host"} {
		if strings.Contains(msg, m) {
			return true
		}
	}
	return false
}

// n9eLogin 登录取 JWT（POST /api/n9e/auth/login）；失败返回错误（含夜莺侧原因）。
func n9eLogin(base, username, password string) (string, error) {
	client := &http.Client{Timeout: 12 * time.Second}
	body := fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
	req, err := http.NewRequest(http.MethodPost, base+"/api/n9e/auth/login", strings.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out n9eResp
	if json.Unmarshal(raw, &out) != nil {
		return "", fmt.Errorf("登录应答不可解析（HTTP %d）", resp.StatusCode)
	}
	if out.Err != "" {
		return "", fmt.Errorf("登录被拒（%s）", out.Err)
	}
	var data struct {
		AccessToken string `json:"access_token"`
	}
	if json.Unmarshal(out.Data, &data) != nil || data.AccessToken == "" {
		return "", fmt.Errorf("登录应答无 access_token（HTTP %d）", resp.StatusCode)
	}
	return data.AccessToken, nil
}

// n9eChangeSelfPassword PUT /api/n9e/self/password（官方 selfPasswordForm：oldpass/newpass）。
func n9eChangeSelfPassword(base, token, oldPass, newPass string) error {
	client := &http.Client{Timeout: 12 * time.Second}
	body := fmt.Sprintf(`{"oldpass":%q,"newpass":%q}`, oldPass, newPass)
	req, err := http.NewRequest(http.MethodPut, base+"/api/n9e/self/password", strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out n9eResp
	if json.Unmarshal(raw, &out) != nil {
		return fmt.Errorf("改密应答不可解析（HTTP %d）", resp.StatusCode)
	}
	if out.Err != "" {
		return fmt.Errorf("改密被拒（%s）", out.Err)
	}
	return nil
}

// n9eRespData 数据源面应答信封：与 auth 面不同——{data, error}（v9.4.0 探针实测：
// list 回 {"data":[...],"error":""}、upsert 回 {"data":{"id":N,...},"error":""}；
// 用 auth 面 {dat, err} 解析恒为空，order 338 即栽于此）。
type n9eRespData struct {
	Error string          `json:"error"`
	Data  json.RawMessage `json:"data"`
}

// n9eDatasourceListByName POST /api/n9e/datasource/list。服务端过滤键与预期不符
// （{type,name} 实测恒空、{} 才回全量——探针实证），故拉全量由调用方按名过滤。
func n9eDatasourceListByName(base, token, dsType, name string) ([]n9eDatasource, error) {
	client := &http.Client{Timeout: 12 * time.Second}
	body := `{}`
	req, err := http.NewRequest(http.MethodPost, base+"/api/n9e/datasource/list", strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out n9eRespData
	if json.Unmarshal(raw, &out) != nil {
		return nil, fmt.Errorf("数据源清单应答不可解析（HTTP %d）", resp.StatusCode)
	}
	if out.Error != "" {
		return nil, fmt.Errorf("数据源清单被拒（%s）", out.Error)
	}
	var list []n9eDatasource
	if len(out.Data) > 0 {
		if err := json.Unmarshal(out.Data, &list); err != nil {
			return nil, fmt.Errorf("数据源清单不可解析: %w", err)
		}
	}
	return list, nil
}

// n9eDatasourceUpsert POST /api/n9e/datasource/upsert（plugin_type=prometheus；夜莺侧做真实
// 连通性检查——不可达/查询失败即报错，登记以真实数据面为据）。返回登记后的数据源 ID。
func n9eDatasourceUpsert(base, token, name, url string) (int64, error) {
	client := &http.Client{Timeout: 15 * time.Second}
	body := fmt.Sprintf(`{"name":%q,"plugin_type":"prometheus","http":{"url":%q}}`, name, url)
	req, err := http.NewRequest(http.MethodPost, base+"/api/n9e/datasource/upsert", strings.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out n9eRespData
	if json.Unmarshal(raw, &out) != nil {
		return 0, fmt.Errorf("数据源登记应答不可解析（HTTP %d）", resp.StatusCode)
	}
	if out.Error != "" {
		return 0, fmt.Errorf("数据源登记被拒（%s）", out.Error)
	}
	var data struct {
		ID int64 `json:"id"`
	}
	if json.Unmarshal(out.Data, &data) != nil || data.ID == 0 {
		return 0, fmt.Errorf("数据源登记应答无 id（HTTP %d）", resp.StatusCode)
	}
	return data.ID, nil
}

// nightingaleMetricsYAML 官方 v9.4.0 包内 etc/metrics.yaml（systemd 二进制模式
// -configs 目录须含此件；docker 模式镜像自带）。
//
//go:embed assets/nightingale-metrics.yaml
var nightingaleMetricsYAML []byte
