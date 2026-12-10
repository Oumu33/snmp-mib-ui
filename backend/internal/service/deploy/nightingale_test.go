// nightingale_test.go —— 夜莺成组部署单元测试：
// 组 compose 生成（三服务/自动建表口径/摘要钉版）、组伴生摘要锁定闸、组健康、
// 强制改密＋VM 数据源登记（httptest 拟真夜莺 API）、判败整组回滚回执。
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// ---- 组 compose 生成 ----

// nightingaleGroupPlanFixture 成组计划夹具（测试内钉假摘要——仅单测夹具，不冒充生产锁定台账）。
func nightingaleGroupPlanFixture() (*model.OrderTargetPlan, model.OrderVersionPin) {
	plan := &model.OrderTargetPlan{
		OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"nightingale"}, ResolvedKeys: []string{"nightingale"},
		HostIDs:     []int64{1},
		DeployMode:  model.DeployModeDocker,
		DeployModes: map[string]string{},
		Components: map[string]model.Component{
			"nightingale": {Key: "nightingale", ID: 29, ImageRef: "flashcatcloud/nightingale",
				Ports: []model.PortEntry{
					{Port: 17000, Protocol: "http"},
					{Port: 20090, Protocol: "tcp"},
				}},
		},
		NightingaleGroup: &model.NightingaleGroupSpec{
			AdminUsername:             "root",
			AdminPasswordCredentialID: 11,
			MySQLCredentialID:         12,
			VMDataSourceID:            3,
			VMDataSourceName:          "victoria-metrics",
			VMDataSourceURL:           "http://192.0.2.10:8428",
		},
	}
	pin := model.OrderVersionPin{VersionID: 9, Version: "v9.4.0",
		ImageDigest:    "1111111111111111111111111111111111111111111111111111111111111111",
		ImageDigestOCI: "2222222222222222222222222222222222222222222222222222222222222222"}
	return plan, pin
}

// withLockedGroupImages 测试窗内给组伴生镜像上假摘要（用毕还原；仅单测夹具）。
func withLockedGroupImages(t *testing.T, mysqlDigest, redisDigest string) {
	t.Helper()
	oldMySQL := nightingaleGroupImages["mysql"]
	oldRedis := nightingaleGroupImages["redis"]
	nightingaleGroupImages["mysql"] = nightingaleImage{Ref: oldMySQL.Ref, DigestOCI: mysqlDigest}
	nightingaleGroupImages["redis"] = nightingaleImage{Ref: oldRedis.Ref, DigestOCI: redisDigest}
	t.Cleanup(func() {
		nightingaleGroupImages["mysql"] = oldMySQL
		nightingaleGroupImages["redis"] = oldRedis
	})
}

// TestNightingaleGroupComposeGroupForm 一单三服务成组形态（同单下发载体）。
func TestNightingaleGroupComposeGroupForm(t *testing.T) {
	withLockedGroupImages(t,
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	plan, pin := nightingaleGroupPlanFixture()
	out, err := generateNightingaleGroupCompose(plan, pin, "/opt/mibui-testbed/etc/nightingale/config.toml", "planhash", "/opt/mibui-testbed", nil)
	if err != nil {
		t.Fatalf("组 compose 生成失败: %v", err)
	}
	for _, want := range []string{
		"name: mibui-nightingale",
		"nightingale-mysql:", "nightingale-redis:", "  nightingale:",
		"container_name: mibui-nightingale-mysql", "container_name: mibui-nightingale-redis", "container_name: mibui-nightingale",
		"image: \"mysql:8@sha256:aaaa", "image: \"redis:6.2@sha256:bbbb",
		"image: flashcatcloud/nightingale@sha256:2222",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("组 compose 缺组形态要素 %q\n%s", want, out)
		}
	}
	// 浮动 tag 禁入（全部镜像 @sha256 钉定）
	if strings.Contains(out, "image: mysql:8\n") || strings.Contains(out, "image: redis:6.2\n") {
		t.Fatalf("组 compose 出现浮动 tag 引用\n%s", out)
	}
	// n9e 依赖两伴生服务 + 官方镜像 WAIT_HOSTS 等待（compose-bridge 同口径）
	for _, want := range []string{"depends_on:", "- nightingale-mysql", "- nightingale-redis", "WAIT_HOSTS: mibui-nightingale-mysql:3306, mibui-nightingale-redis:6379"} {
		if !strings.Contains(out, want) {
			t.Fatalf("组 compose 缺依赖要素 %q\n%s", want, out)
		}
	}
	// 配置挂载（cred:// 回填后的 config.toml bind ro）
	if !strings.Contains(out, "/opt/mibui-testbed/etc/nightingale/config.toml:/app/etc/config.toml:ro") {
		t.Fatalf("组 compose 缺配置挂载\n%s", out)
	}
}

// TestNightingaleGroupComposeAutoSchema 自动建表口径：官方镜像环境变量位建空库/专用账号，
// 无 init SQL 挂载、无人工 MySQL 环节；口令走 env_file，禁明文入 compose 正文。
func TestNightingaleGroupComposeAutoSchema(t *testing.T) {
	withLockedGroupImages(t,
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	plan, pin := nightingaleGroupPlanFixture()
	out, err := generateNightingaleGroupCompose(plan, pin, "/opt/mibui-testbed/etc/nightingale/config.toml", "planhash", "/opt/mibui-testbed", nil)
	if err != nil {
		t.Fatalf("组 compose 生成失败: %v", err)
	}
	for _, want := range []string{
		"MYSQL_DATABASE: \"n9e\"", "MYSQL_USER: \"n9e\"",
		"MYSQL_RANDOM_ROOT_PASSWORD: \"1\"",
		"env_file:", "/opt/mibui-testbed/etc/nightingale/mysql.env",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("自动建表口径缺要素 %q\n%s", want, out)
		}
	}
	for _, banned := range []string{"MYSQL_ROOT_PASSWORD: \"", "docker-entrypoint-initdb", "init.sql", "CREATE TABLE", "n9e.sql"} {
		if strings.Contains(out, banned) {
			t.Fatalf("组 compose 出现禁用项 %q（自动建表=官方镜像环境变量位＋n9e 自动迁移，无 SQL 环节）\n%s", banned, out)
		}
	}
}

// TestNightingaleGroupComposeLoopbackPorts 组伴生端口回环映射（不对网段开放）＋n9e 端口开放。
func TestNightingaleGroupComposeLoopbackPorts(t *testing.T) {
	withLockedGroupImages(t,
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	plan, pin := nightingaleGroupPlanFixture()
	out, err := generateNightingaleGroupCompose(plan, pin, "/opt/mibui-testbed/etc/nightingale/config.toml", "planhash", "/opt/mibui-testbed", nil)
	if err != nil {
		t.Fatalf("组 compose 生成失败: %v", err)
	}
	for _, want := range []string{"127.0.0.1:3306:3306", "127.0.0.1:6379:6379", "\"17000:17000\"", "\"20090:20090\""} {
		if !strings.Contains(out, want) {
			t.Fatalf("端口映射缺 %q\n%s", want, out)
		}
	}
}

// TestNightingaleGroupComposeRefusesUnlockedDigests 组伴生摘要未锁定 → 生成拒绝（digestfill 回填前禁浮动 tag）。
func TestNightingaleGroupComposeRefusesUnlockedDigests(t *testing.T) {
	// 缺省台账 mysql/redis 摘要为空（本座位未 digestfill）——恢复原值再测拒绝路径。
	withLockedGroupImages(t, "", "")
	plan, pin := nightingaleGroupPlanFixture()
	_, err := generateNightingaleGroupCompose(plan, pin, "", "planhash", "/opt/mibui-testbed", nil)
	if err == nil {
		t.Fatalf("组伴生摘要未锁定应拒绝生成")
	}
	if !strings.Contains(err.Error(), "摘要未锁定") {
		t.Fatalf("拒绝原因应指明摘要未锁定: %v", err)
	}
	if pending := NightingaleGroupImageLocksPending(); len(pending) != 2 {
		t.Fatalf("组伴生锁定缺位清单应含 mysql/redis 两件，实得 %v", pending)
	}
}

// TestDockerChannelCoveredNightingale docker 通道覆盖登记（建单闸与向导置灰依据）。
func TestDockerChannelCoveredNightingale(t *testing.T) {
	if !DockerChannelCovered("nightingale") {
		t.Fatalf("nightingale 未被 docker 通道覆盖（dockerTemplates 未登记）")
	}
}

// ---- 组健康 ----

// TestNightingaleGroupHealthFaces 组健康三面命令面（mysql/redis TCP＋n9e /metrics fallback）。
func TestNightingaleGroupHealthFaces(t *testing.T) {
	plan, _ := nightingaleGroupPlanFixture()
	cmds := []string{}
	ch := &loggingFakeChannel{onRun: func(cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
		cmds = append(cmds, cmd)
		if strings.Contains(cmd, "/dev/tcp/") {
			return &sshx.RunResult{ExitCode: 0, Stdout: "exit=0\n"}, nil
		}
		if strings.Contains(cmd, "/metrics") {
			return &sshx.RunResult{ExitCode: 0, Stdout: "200"}, nil
		}
		return &sshx.RunResult{ExitCode: 0}, nil
	}}
	s := &model.OrderStep{Seq: 5, ComponentKey: "nightingale", Stage: model.StageHealthCheck}
	detail, err := (&Engine{}).stepHealthCheckNightingaleGroup(context.Background(), ch, plan, s)
	if err != nil {
		t.Fatalf("组健康三面应全过: %v", err)
	}
	var m map[string]any
	if json.Unmarshal(detail, &m) != nil {
		t.Fatalf("回执不可解析: %s", detail)
	}
	if faces, ok := m["faces"].([]any); !ok || len(faces) != 3 {
		t.Fatalf("组健康应三面（mysql/redis/nightingale），实得 %v", m["faces"])
	}
	joined := strings.Join(cmds, "\n")
	for _, want := range []string{"/dev/tcp/127.0.0.1/3306", "/dev/tcp/127.0.0.1/6379", ":17000/metrics"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("组健康缺探针 %q\n%s", want, joined)
		}
	}
}

// TestNightingaleGroupHealthFailsClosed 组伴生端口不通 → 判败（整组不涂绿）。
func TestNightingaleGroupHealthFailsClosed(t *testing.T) {
	plan, _ := nightingaleGroupPlanFixture()
	ch := &loggingFakeChannel{onRun: func(cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
		if strings.Contains(cmd, "/dev/tcp/") {
			return &sshx.RunResult{ExitCode: 1, Stdout: "exit=1\n"}, nil
		}
		return &sshx.RunResult{ExitCode: 0, Stdout: "200"}, nil
	}}
	s := &model.OrderStep{Seq: 5, ComponentKey: "nightingale", Stage: model.StageHealthCheck}
	_, err := (&Engine{}).stepHealthCheckNightingaleGroup(context.Background(), ch, plan, s)
	if err == nil {
		t.Fatalf("mysql/redis 探活未过应判败（整组不涂绿）")
	}
	if !strings.Contains(err.Error(), "整组不涂绿") {
		t.Fatalf("判败语义应显形整组不涂绿: %v", err)
	}
}

// ---- 强制改密＋VM 数据源自动登记（拟真夜莺 API） ----

// fakeN9e 拟真夜莺（v9.4.0 API 形状：POST /api-n9e/auth/login、PUT /api-n9e/self/password、
// POST /api-n9e/datasource/list、POST /api-n9e/datasource/upsert；Render 应答 {"err","data"}）。
type fakeN9e struct {
	mu              sync.Mutex
	passwordChanged bool
	datasources     []map[string]any
	upsertBodies    []map[string]any
}

func (f *fakeN9e) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/n9e/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Username, Password string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.mu.Lock()
		changed := f.passwordChanged
		f.mu.Unlock()
		switch {
		case in.Password == NightingaleDefaultAdminPassword && !changed:
			f.writeOKDat(w, map[string]any{"access_token": "token-default"})
		case in.Password == "NewPassw0rdStrong" && changed:
			f.writeOKDat(w, map[string]any{"access_token": "token-new"})
		default:
			f.writeErr(w, "Username or password invalid")
		}
	})
	mux.HandleFunc("/api/n9e/self/password", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token-default" {
			f.writeErr(w, "unauthorized")
			return
		}
		var in struct{ OldPass, NewPass string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.OldPass != NightingaleDefaultAdminPassword || in.NewPass == "" {
			f.writeErr(w, "old password mismatch")
			return
		}
		f.mu.Lock()
		f.passwordChanged = true
		f.mu.Unlock()
		f.writeOKDat(w, map[string]any{})
	})
	mux.HandleFunc("/api/n9e/datasource/list", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			f.writeErr(w, "unauthorized")
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.writeOK(w, f.datasources)
	})
	mux.HandleFunc("/api/n9e/datasource/upsert", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			f.writeErr(w, "unauthorized")
			return
		}
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		if hj, ok := in["http"].(map[string]any); ok {
			if u, _ := hj["url"].(string); strings.Contains(u, "unreachable") {
				f.writeErr(w, "request url failed: connection refused")
				return
			}
		}
		f.mu.Lock()
		id := len(f.datasources) + 1
		f.datasources = append(f.datasources, map[string]any{"id": id, "name": in["name"], "http": map[string]any{"url": in["http"].(map[string]any)["url"]}})
		f.upsertBodies = append(f.upsertBodies, in)
		f.mu.Unlock()
		f.writeOK(w, map[string]any{"id": id})
	})
	return mux
}

// writeOKDat auth/self 面信封：真夜莺 Render 口径为 {"dat":..., "err":""}
// （order 336 实锤，客户端 n9eResp 按 dat 解析）；数据源面另用 writeOK 的
// {data, error} 形状，两面不可混（ 定性修正：fake 曾全用 data 致登录恒空）。
func (f *fakeN9e) writeOKDat(w http.ResponseWriter, data any) {
	b, _ := json.Marshal(map[string]any{"err": "", "dat": data})
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

func (f *fakeN9e) writeOK(w http.ResponseWriter, data any) {
	b, _ := json.Marshal(map[string]any{"err": "", "data": data})
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

func (f *fakeN9e) writeErr(w http.ResponseWriter, msg string) {
	b, _ := json.Marshal(map[string]any{"err": msg, "data": nil})
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

// TestN9eClientPasswordFlow 改密链客户端面：默认口令登录→改密→旧口令必须失效→新口令可用。
func TestN9eClientPasswordFlow(t *testing.T) {
	f := &fakeN9e{}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()

	tok, err := n9eLogin(srv.URL, "root", NightingaleDefaultAdminPassword)
	if err != nil || tok == "" {
		t.Fatalf("默认口令首登应成功: %v", err)
	}
	if err := n9eChangeSelfPassword(srv.URL, tok, NightingaleDefaultAdminPassword, "NewPassw0rdStrong"); err != nil {
		t.Fatalf("改密应成功: %v", err)
	}
	if tok2, err := n9eLogin(srv.URL, "root", NightingaleDefaultAdminPassword); err == nil || tok2 != "" {
		t.Fatalf("改密后默认口令必须登录失败（旧口令未失效=未改掉）")
	}
	tok3, err := n9eLogin(srv.URL, "root", "NewPassw0rdStrong")
	if err != nil || tok3 == "" {
		t.Fatalf("新口令登录应可用: %v", err)
	}
}

// TestN9eClientDatasourceRegistration VM 数据源登记客户端面（真实 body 形状＋夜莺侧连通性失败如实报错）。
func TestN9eClientDatasourceRegistration(t *testing.T) {
	f := &fakeN9e{}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()

	tok, err := n9eLogin(srv.URL, "root", NightingaleDefaultAdminPassword)
	if err != nil {
		t.Fatalf("登录: %v", err)
	}
	list, err := n9eDatasourceListByName(srv.URL, tok, "prometheus", "victoria-metrics")
	if err != nil || len(list) != 0 {
		t.Fatalf("空清单应可读: %v %v", list, err)
	}
	id, err := n9eDatasourceUpsert(srv.URL, tok, "victoria-metrics", "http://192.0.2.10:8428")
	if err != nil || id != 1 {
		t.Fatalf("登记应成功 id=1: %v %v", id, err)
	}
	if len(f.upsertBodies) != 1 || f.upsertBodies[0]["plugin_type"] != "prometheus" {
		t.Fatalf("upsert body 形状不符: %v", f.upsertBodies)
	}
	list2, _ := n9eDatasourceListByName(srv.URL, tok, "prometheus", "victoria-metrics")
	if len(list2) != 1 || list2[0].dsURL() != "http://192.0.2.10:8428" {
		t.Fatalf("登记后清单应含同 URL 数据源: %+v", list2)
	}
	// 夜莺侧连通性检查失败 → 如实报错（登记以真实数据面为据，不涂绿）
	if _, err := n9eDatasourceUpsert(srv.URL, tok, "bad", "http://unreachable.invalid:8428"); err == nil {
		t.Fatalf("连通性检查失败应报错")
	}
}

// ---- 判败整组回滚 ----

// TestNightingaleGroupRollbackReceipts 安装判败整组回滚：compose down＋删组 compose 目录＋
// 删组数据目录逐项留痕；回执并入失败步骤 Detail；回执不含口令材料。
func TestNightingaleGroupRollbackReceipts(t *testing.T) {
	withLockedGroupImages(t, "", "")
	plan, _ := nightingaleGroupPlanFixture()
	cmds := []string{}
	ch := &loggingFakeChannel{onRun: func(cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
		cmds = append(cmds, cmd)
		if strings.Contains(cmd, "docker inspect") {
			return &sshx.RunResult{ExitCode: 1}, nil // 容器已不在（inspect 非零）
		}
		return &sshx.RunResult{ExitCode: 0}, nil
	}}
	e := &Engine{cfg: EngineConfig{DeployRoot: "/opt/mibui-testbed"}}
	hr := &model.HostRun{HostID: 1}
	failed := &model.OrderStep{Seq: 3, ComponentKey: "nightingale", Stage: model.StageStartStop,
		Detail: mustJSONRaw(map[string]string{"project": "mibui-nightingale"})}
	detail := e.nightingaleGroupRollback(context.Background(), ch, plan, hr, failed, failed.Detail)
	var m map[string]any
	if json.Unmarshal(detail, &m) != nil {
		t.Fatalf("回执不可解析: %s", detail)
	}
	rb, ok := m["nightingale_group_rollback"].(map[string]any)
	if !ok || rb["rollback"] != "attempted" {
		t.Fatalf("回滚回执缺位: %v", m)
	}
	if rb["containers_gone"] != true {
		t.Fatalf("回收复核应确认容器不在: %v", rb)
	}
	joined := strings.Join(cmds, "\n")
	for _, want := range []string{
		"docker compose -p mibui-nightingale -f /opt/mibui-testbed/compose/nightingale/docker-compose.yml down",
		"rm -rf /opt/mibui-testbed/compose/nightingale",
		"rm -rf /opt/mibui-testbed/data/nightingale",
		"docker inspect",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("整组回滚缺动作 %q\n%s", want, joined)
		}
	}
	// 回执零口令材料（凭据纪律）
	if strings.Contains(string(detail), "root.2020") || strings.Contains(string(detail), "NewPassw0rdStrong") {
		t.Fatalf("回滚回执不得含口令材料: %s", detail)
	}
}

// TestNightingaleGroupRollbackNeeded 触发条件（install+execute+组规格；dry-run 不触发）。
func TestNightingaleGroupRollbackNeeded(t *testing.T) {
	plan, _ := nightingaleGroupPlanFixture()
	o := &model.DeployOrder{OrderType: model.OrderTypeInstall}
	if !nightingaleGroupRollbackNeeded(o, plan) {
		t.Fatalf("execute 安装单判败应触发整组回滚")
	}
	planDry, _ := nightingaleGroupPlanFixture()
	planDry.ExecMode = model.ExecModeDryRun
	if nightingaleGroupRollbackNeeded(o, planDry) {
		t.Fatalf("dry-run 无副作用不触发回滚")
	}
	planNoGroup, _ := nightingaleGroupPlanFixture()
	planNoGroup.NightingaleGroup = nil
	if nightingaleGroupRollbackNeeded(o, planNoGroup) {
		t.Fatalf("非组单不触发")
	}
}

// ---- 支撑 ----

// loggingFakeChannel 命令记录假通道（回执可控；PutFile/RemoteHash 记录供断言）。
type loggingFakeChannel struct {
	onRun    func(cmd string, opts sshx.RunOpts) (*sshx.RunResult, error)
	putFiles []string
	hashes   []string
}

func (c *loggingFakeChannel) Probe(ctx context.Context) error { return nil }
func (c *loggingFakeChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	if c.onRun != nil {
		return c.onRun(cmd, opts)
	}
	return &sshx.RunResult{ExitCode: 0}, nil
}
func (c *loggingFakeChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	c.putFiles = append(c.putFiles, remotePath)
	return nil
}
func (c *loggingFakeChannel) FetchFile(ctx context.Context, remotePath string, maxBytes int64) ([]byte, error) {
	return nil, nil
}
func (c *loggingFakeChannel) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	c.hashes = append(c.hashes, remotePath)
	return fmt.Sprintf("hash-%s", remotePath), nil
}
func (c *loggingFakeChannel) Close() error { return nil }
