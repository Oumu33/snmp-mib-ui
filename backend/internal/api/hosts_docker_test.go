// hosts_docker_test.go —— 主机 Docker 检测/安装 API 单测（task-hostdocker）：
// 检测端点（未绑凭据 422 / 成功回写直测）、DK-4 建单闸三态直测、安装端点角色闸（viewer/operator
// 403、admin 202 落任务）与入参闸（空集 400、超顶 422、未知主机 422）。
// 直驱 handler（沿 agent_test 惯例）；通道经 hostinfo.ChanOpen fake（零真实网络）。
package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/hostinfo"
	"mibui-fusion/backend/internal/sshx"
)

func hostDockerTestServer(t *testing.T, ch sshx.Channel, chErr error) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "hostdocker-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	const ts = "1700000000000"
	// 凭据行（hosts.credential_id 外键依托；secret_enc 非空占位——fake 通道不触解密）
	for _, c := range []string{
		`INSERT INTO credentials(id,name,kind,secret_enc,created_at,updated_at)
		   VALUES(11,'host-ssh','device_config_ssh','x',` + ts + `,` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,credential_id,status,agent_expected,docker_state,created_at,updated_at)
		   VALUES(7,'testbed-host','192.0.2.120',22,'root',11,'unknown',1,'unknown',` + ts + `,` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,credential_id,status,agent_expected,docker_state,created_at,updated_at)
		   VALUES(8,'naked-host','192.0.2.121',22,'root',NULL,'unknown',0,'unknown',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(c); err != nil {
			t.Fatalf("夹具: %v\n%s", err, c)
		}
	}
	s := &Server{DB: db, HostInfo: &hostinfo.Service{DB: db, ChanOpen: func(context.Context, int64) (sshx.Channel, func(), error) {
		return ch, func() {}, chErr
	}}}
	return s
}

func driveHostDocker(t *testing.T, s *Server, method, path string, body string, userID int64, role string, params ...gin.Param) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	if len(params) > 0 {
		c.Params = params
	}
	if userID > 0 {
		c.Set("user", &model.UserAuth{User: model.User{ID: userID, Username: "tester", Role: role}})
	}
	switch {
	case strings.HasSuffix(path, "/detect"):
		s.handleDetectHost(c)
	case strings.HasSuffix(path, "docker-install"):
		s.handleDockerInstallBatch(c)
	default:
		t.Fatalf("未覆盖路径: %s", path)
	}
	return w
}

func adminUser() (int64, string) { return 1, model.RoleAdmin }

// 脚本化通道：检测脚本 → installed 全量输出（与 hostinfo 包夹具同文）。
func detectOKChannel() sshx.Channel {
	return &staticChannel{bySub: []subCase{
		{"###DOCKER", detectInstalledOut()},
	}}
}

type subCase struct {
	sub string
	out string
}

type staticChannel struct {
	bySub []subCase
}

func (c *staticChannel) Probe(context.Context) error { return nil }
func (c *staticChannel) Close() error                { return nil }
func (c *staticChannel) PutFile(context.Context, string, []byte, uint32) error {
	return nil
}
func (c *staticChannel) FetchFile(context.Context, string, int64) ([]byte, error) {
	return nil, nil
}
func (c *staticChannel) RemoteHash(context.Context, string) (string, error) { return "", nil }
func (c *staticChannel) Run(_ context.Context, cmd string, _ sshx.RunOpts) (*sshx.RunResult, error) {
	for _, sc := range c.bySub {
		if strings.Contains(cmd, sc.sub) {
			return &sshx.RunResult{ExitCode: 0, Stdout: sc.out}, nil
		}
	}
	return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
}

func detectInstalledOut() string {
	return `###OS
Ubuntu 24.04.1 LTS
###OSVER
24.04
###KERNEL
6.8.0-49-generic
###ARCH
x86_64
###CPU
8
###MEM
15942
###DISK
78
###DOCKER
Docker version 27.3.1, build 1220dc3
RC=0
###COMPOSE
Docker Compose version v2.39.0
RC=0
`
}

func TestDetectHostNoCredential422(t *testing.T) {
	s := hostDockerTestServer(t, nil, nil)
	uid, role := adminUser()
	w := driveHostDocker(t, s, "POST", "/api/hosts/8/detect", "{}", uid, role, gin.Param{Key: "id", Value: "8"})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "no_credential") {
		t.Fatalf("未绑凭据应 422 no_credential: %d %s", w.Code, w.Body.String())
	}
}

func TestDetectHostSuccessWritesState(t *testing.T) {
	s := hostDockerTestServer(t, detectOKChannel(), nil)
	uid, role := adminUser()
	w := driveHostDocker(t, s, "POST", "/api/hosts/7/detect", "{}", uid, role, gin.Param{Key: "id", Value: "7"})
	if w.Code != http.StatusOK {
		t.Fatalf("检测应 200: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"docker_state":"installed"`) || !strings.Contains(w.Body.String(), "27.3.1") {
		t.Fatalf("出参应含 installed 与版本: %s", w.Body.String())
	}
	h, _ := s.DB.GetHost(7)
	if h.DockerState != model.DockerStateInstalled || h.DockerVersion == nil || *h.DockerVersion != "27.3.1" {
		t.Fatalf("回写未生效: %+v", h)
	}
	if h.OSName == nil || *h.OSName != "Ubuntu 24.04.1 LTS" {
		t.Fatalf("系统信息未回写: %+v", h)
	}
	// 检测审计在案
	audit, _ := s.DB.LatestHostDetectAudit(7)
	if audit == nil || audit.Result != "success" {
		t.Fatalf("检测审计缺失: %+v", audit)
	}
}

func TestDockerStateGate(t *testing.T) {
	s := hostDockerTestServer(t, nil, nil)
	// 无 docker 组件：直放行
	if got := s.dockerStateGate([]int64{7, 8}, false); len(got) != 0 {
		t.Fatalf("systemd 单不应被闸: %v", got)
	}
	// unknown 拦截（禁冒充 absent——原因里必须点名未检测）
	got := s.dockerStateGate([]int64{7}, true)
	if len(got) != 1 || !strings.Contains(got[0], "unknown") || strings.Contains(got[0], "absent：") {
		t.Fatalf("unknown 应拦且不冒充 absent: %v", got)
	}
	// 置 absent 后放行
	if err := s.DB.UpdateHostDockerDetection(7, repo.HostDockerDetection{State: model.DockerStateAbsent, Source: model.DetectSourceSSH}, repo.AuditActor{Name: "t"}, true, ""); err != nil {
		t.Fatalf("置 absent: %v", err)
	}
	if got := s.dockerStateGate([]int64{7}, true); len(got) != 1 || !strings.Contains(got[0], "absent") {
		t.Fatalf("absent 应拦: %v", got)
	}
	if err := s.DB.UpdateHostDockerDetection(7, repo.HostDockerDetection{State: model.DockerStateInstalled, Source: model.DetectSourceSSH, Version: strP("27.3.1")}, repo.AuditActor{Name: "t"}, true, ""); err != nil {
		t.Fatalf("置 installed: %v", err)
	}
	if got := s.dockerStateGate([]int64{7}, true); len(got) != 0 {
		t.Fatalf("installed 应放行: %v", got)
	}
}

func TestDockerInstallBatchRoles(t *testing.T) {
	s := hostDockerTestServer(t, nil, fmt.Errorf("refused"))
	// viewer / operator 都 403（仅 admin；非 admin 不显示入口且 API 层拦）
	for _, role := range []string{model.RoleViewer, model.RoleOperator} {
		w := driveHostDocker(t, s, "POST", "/api/hosts/docker-install", `{"host_ids":[7]}`, 2, role)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s 应 403: %d %s", role, w.Code, w.Body.String())
		}
	}
	// admin → 202 + 任务行
	uid, role := adminUser()
	w := driveHostDocker(t, s, "POST", "/api/hosts/docker-install", `{"host_ids":[7]}`, uid, role)
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), "task_id") {
		t.Fatalf("admin 应 202 带任务号: %d %s", w.Code, w.Body.String())
	}
	// 任务行 kind 正确（异步执行体可能已把它推进 failed——fake chErr 场景；只验 kind 与存在）
	var kind string
	if err := s.DB.QueryRow(`SELECT kind FROM tasks WHERE instr(CAST(payload AS TEXT),'install-docker')>0 ORDER BY id DESC LIMIT 1`).Scan(&kind); err != nil || kind != model.TaskKindHostDockerInstall {
		t.Fatalf("任务行缺失或 kind 错: %v %s", err, kind)
	}
}

func TestDockerInstallBatchInputGuards(t *testing.T) {
	s := hostDockerTestServer(t, nil, nil)
	uid, role := adminUser()
	// 空集 400
	if w := driveHostDocker(t, s, "POST", "/api/hosts/docker-install", `{"host_ids":[]}`, uid, role); w.Code != http.StatusBadRequest {
		t.Fatalf("空集应 400: %d", w.Code)
	}
	// 超顶 422
	ids := make([]string, 51)
	for i := range ids {
		ids[i] = fmt.Sprintf("%d", 1000+i)
	}
	body := `{"host_ids":[` + strings.Join(ids, ",") + `]}`
	if w := driveHostDocker(t, s, "POST", "/api/hosts/docker-install", body, uid, role); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("超顶应 422: %d %s", w.Code, w.Body.String())
	}
	// 未知主机 422
	if w := driveHostDocker(t, s, "POST", "/api/hosts/docker-install", `{"host_ids":[999]}`, uid, role); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("未知主机应 422: %d", w.Code)
	}
}

func TestDockerInstallBatchPrecheckNoteInPayload(t *testing.T) {
	s := hostDockerTestServer(t, nil, fmt.Errorf("refused"))
	uid, role := adminUser()
	// 主机 7 已装（预置）→ precheck 标 not eligible 且仍 202（单台失败不连坐口径：入任务被 skip）
	if err := s.DB.UpdateHostDockerDetection(7, repo.HostDockerDetection{State: model.DockerStateInstalled, Source: model.DetectSourceSSH, Version: strP("27.3.1")}, repo.AuditActor{Name: "t"}, true, ""); err != nil {
		t.Fatalf("预置: %v", err)
	}
	w := driveHostDocker(t, s, "POST", "/api/hosts/docker-install", `{"host_ids":[7,8]}`, uid, role)
	if w.Code != http.StatusAccepted {
		t.Fatalf("混合范围应仍 202: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"eligible":false`) || !strings.Contains(w.Body.String(), "已安装 Docker") {
		t.Fatalf("precheck 应点名已装主机: %s", w.Body.String())
	}
	// 等异步执行体收口（fake 通道 8 号机连接失败 → 任务 failed）
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var st string
		if err := s.DB.QueryRow(`SELECT status FROM tasks WHERE instr(CAST(payload AS TEXT),'install-docker')>0 ORDER BY id DESC LIMIT 1`).Scan(&st); err == nil {
			if st == model.TaskStatusFailed || st == model.TaskStatusPartial || st == model.TaskStatusSucceeded {
				return // 终态即算收口（7 skip + 8 失败 → failed）
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("任务未在时限内收口")
}

func strP(s string) *string { return &s }

func errRefused() error { return errRefusedErr }

var errRefusedErr = fmt.Errorf("refused")
