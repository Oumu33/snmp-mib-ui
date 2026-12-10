// hosts_docker_agent_test.go —— round3：docker-install via=agent。
// 钉死：via 入参闸（非法 400 / 订单服务未装配 503 / 缺省 ssh 不变）；precheck（Agent 不在线、系统未知
// 均不签单）；签单内容（结构化 argv、apt 系装 docker.io）；终态汇总（无回执超时=failed、DONE=succeeded
// 且有 SSH 凭据时平台复测回写 docker_state）。零真实网络：订单状态由测试直接改库模拟 Agent 回执。
package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/agentorders"
	"mibui-fusion/backend/internal/sshx"
)

func agentInstallTestServer(t *testing.T, ch sshx.Channel) *Server {
	t.Helper()
	s := hostDockerTestServer(t, ch, nil)
	s.AgentOrders = agentorders.New(s.DB, filepath.Join(t.TempDir(), "keys"))
	ts := nowMs()
	if _, err := s.DB.Exec(`UPDATE hosts SET os_name='Ubuntu 24.04.1 LTS' WHERE id=7`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO agents(id,host_id,status,token_hash,machine_id,last_seq,created_at,updated_at)
	   VALUES(71,7,'online','th','mid-71',0,?,?)`, ts, ts); err != nil {
		t.Fatal(err)
	}
	oldPoll, oldWait := agentInstallPoll, agentInstallWait
	agentInstallPoll, agentInstallWait = 10*time.Millisecond, 400*time.Millisecond
	t.Cleanup(func() { agentInstallPoll, agentInstallWait = oldPoll, oldWait })
	return s
}

func installTaskID(t *testing.T, body []byte) int64 {
	t.Helper()
	var out struct {
		Data struct {
			TaskID   int64 `json:"task_id"`
			Precheck []struct {
				HostID   int64  `json:"host_id"`
				Eligible bool   `json:"eligible"`
				Reason   string `json:"reason"`
			} `json:"precheck"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Data.TaskID <= 0 {
		t.Fatalf("出参应含 task_id: %s", body)
	}
	return out.Data.TaskID
}

func waitTaskStatus(t *testing.T, s *Server, taskID int64, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st, _ := s.DB.TaskStatusOf(taskID); st == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	st, _ := s.DB.TaskStatusOf(taskID)
	t.Fatalf("任务 %d 应到 %s，实得 %s", taskID, want, st)
}

func waitOrderUID(t *testing.T, s *Server, hostID int64) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var uid string
		if err := s.DB.QueryRow(`SELECT order_uid FROM agent_orders WHERE host_id=? ORDER BY id DESC LIMIT 1`, hostID).Scan(&uid); err == nil {
			return uid
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("主机 %d 应已签发 Agent 订单", hostID)
	return ""
}

func TestDockerInstallViaInvalid400(t *testing.T) {
	s := agentInstallTestServer(t, nil)
	uid, role := adminUser()
	w := driveHostDocker(t, s, "POST", "/api/hosts/docker-install", `{"host_ids":[7],"via":"telnet"}`, uid, role)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("非法 via 应 400: %d %s", w.Code, w.Body.String())
	}
}

func TestDockerInstallViaAgentWithoutService503(t *testing.T) {
	s := hostDockerTestServer(t, nil, nil) // AgentOrders 未装配
	uid, role := adminUser()
	w := driveHostDocker(t, s, "POST", "/api/hosts/docker-install", `{"host_ids":[7],"via":"agent"}`, uid, role)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("订单服务未装配应 503: %d %s", w.Code, w.Body.String())
	}
}

func TestDockerInstallViaAgentPrecheckAndTimeout(t *testing.T) {
	s := agentInstallTestServer(t, nil)
	uid, role := adminUser()
	w := driveHostDocker(t, s, "POST", "/api/hosts/docker-install", `{"host_ids":[7,8],"via":"agent"}`, uid, role)
	if w.Code != http.StatusAccepted {
		t.Fatalf("应 202: %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `"via":"agent"`) || !strings.Contains(body, "Agent 不在线") {
		t.Fatalf("出参应回显 via=agent，且无 Agent 的主机 8 precheck 不通过: %s", body)
	}
	taskID := installTaskID(t, w.Body.Bytes())
	uidOrder := waitOrderUID(t, s, 7)
	var steps string
	if err := s.DB.QueryRow(`SELECT steps FROM agent_orders WHERE order_uid=?`, uidOrder).Scan(&steps); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(steps, "docker.io") || !strings.Contains(steps, `"run_validate"`) {
		t.Fatalf("ubuntu 主机应签 apt 系结构化步骤: %s", steps)
	}
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM agent_orders WHERE host_id=8`).Scan(&n)
	if n != 0 {
		t.Fatal("precheck 不通过的主机不许签单")
	}
	// 无 Agent 回执 → 等待超时 → 主机 7 failed、主机 8 skipped → 整单 failed
	waitTaskStatus(t, s, taskID, model.TaskStatusFailed)
	h, _ := s.DB.GetHost(7)
	if h.DockerState == model.DockerStateInstalled {
		t.Fatal("未经回执与实测不许写 installed")
	}
}

func TestDockerInstallViaAgentDoneRefreshesState(t *testing.T) {
	s := agentInstallTestServer(t, detectOKChannel())
	agentInstallWait = 5 * time.Second
	uid, role := adminUser()
	w := driveHostDocker(t, s, "POST", "/api/hosts/docker-install", `{"host_ids":[7],"via":"agent"}`, uid, role)
	if w.Code != http.StatusAccepted {
		t.Fatalf("应 202: %d %s", w.Code, w.Body.String())
	}
	taskID := installTaskID(t, w.Body.Bytes())
	uidOrder := waitOrderUID(t, s, 7)
	// 模拟 Agent 回执 DONE（投影状态 done）
	if _, err := s.DB.Exec(`UPDATE agent_orders SET status='done' WHERE order_uid=?`, uidOrder); err != nil {
		t.Fatal(err)
	}
	waitTaskStatus(t, s, taskID, model.TaskStatusSucceeded)
	h, _ := s.DB.GetHost(7)
	if h.DockerState != model.DockerStateInstalled {
		t.Fatalf("DONE 且有 SSH 凭据时应平台复测回写 installed, 得 %s", h.DockerState)
	}
}
