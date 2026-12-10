// resume_healthcheck_test.go —— R-19a（rocky-verify §6① 缺口 12）：resume 对
// health_check_failed 判败单死结的修复验证单测。
//
// 死结形态（真机测试床校验台账 §22.3 单 9）：首跑健康检查判败 → start_stop 已是成功检查点
// → 续装复位健康步重跑，但预检端口占用检查重跑时计划端口被本单启动的在跑服务持有
// → port_conflict 判败 → 主机在预检——判败类别被误分类为 env_preflight，健康步永无重跑机会
// → 判败单永不可 resume 过。
//
// 引擎闭环用例（execute 真值形态，通道 fake 零真实网络；库为临时库 migrations 真跑）：
//
//	① TestResumeFromHealthCheckFailedRecovers —— 修复证据：首跑通道注入 curl 500 判败
//	  （health_check_failed），续装通道 ss 回执如实含本单端口（服务在跑=死结触发形态），
//	  豁免扩展下预检 pass 带预期占用注记、健康检查对活进程出真值 → succeeded；
//	  start_stop 检查点不重跑（回执时刻不变）。
//	② TestResumeFromHealthCheckFailedStaysHonest —— 修复不停在掩盖：健康检查真不过
//	  （curl 恒 500）→ 续装后仍 health_check_failed 真实类别判败（不被预检误分类掩盖）；
//	  恢复的台按检查点语义成功 → partial_failed 聚合。
//
// 多主机错峰梯度沿用既有夹具手法归零（engine.go 错峰量纲缺陷已另行登记，不在本线修复范围）。
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// r19aArtifactBytes 测试产物字节（fake 通道 RemoteHash 对账回值同源）。
const r19aArtifactBytes = "r19a-artifact-bytes"

// r19aArtifactSHA 测试产物 sha256。
var r19aArtifactSHA = func() string {
	sum := sha256.Sum256([]byte(r19aArtifactBytes))
	return hex.EncodeToString(sum[:])
}()

// ---- R-19a 通道与订单夹具 ----

// resumeHealthChannel sshx.Channel 最小实现（R-19a 死结形态专用）。
type resumeHealthChannel struct {
	ssPort     int
	healthCode string
}

func (c *resumeHealthChannel) Probe(ctx context.Context) error {
	return nil
}

// runCanned 预检命令 canned 回执（df/ss/date/docker）。
func (c *resumeHealthChannel) runCanned(cmd string) *sshx.RunResult {
	dfOut := "/dev/mapper/test 40960 20480 34304 37% /\n"
	base := "LISTEN 0 128 0.0.0.0:22\n"
	if strings.HasPrefix(cmd, "/bin/df") {
		r := &sshx.RunResult{}
		r.ExitCode = 0
		r.Stdout = dfOut
		return r
	}
	if strings.HasPrefix(cmd, "/bin/sh -c") && strings.Contains(cmd, "ss ") {
		out := base
		if c.ssPort > 0 {
			out += fmt.Sprintf("LISTEN 0 128 0.0.0.0:%d\n", c.ssPort)
		}
		r := &sshx.RunResult{}
		r.ExitCode = 0
		r.Stdout = out
		return r
	}
	if strings.HasPrefix(cmd, "/bin/date") {
		r := &sshx.RunResult{}
		r.ExitCode = 0
		r.Stdout = fmt.Sprintf("%d", time.Now().UnixMilli())
		return r
	}
	if strings.HasPrefix(cmd, "/usr/bin/docker") {
		r := &sshx.RunResult{}
		r.ExitCode = 0
		r.Stdout = "29.1.3\n"
		return r
	}
	return nil
}

// Run sshx.Channel 接口实现：预检 canned → curl 按健康码 → systemctl start 置位服务在跑
// （仅记号，fake 通道 ss 态随 chanOpen 每轮重赋）→ is-active 回 active → 其余空回执。
func (c *resumeHealthChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	if r := c.runCanned(cmd); r != nil {
		return r, nil
	}
	if strings.HasPrefix(cmd, "/usr/bin/curl") {
		r := &sshx.RunResult{}
		r.ExitCode = 0
		r.Stdout = c.healthCode
		return r, nil
	}
	if strings.Contains(cmd, "systemctl start ") {
		r := &sshx.RunResult{}
		r.ExitCode = 0
		r.Stdout = ""
		return r, nil
	}
	if strings.Contains(cmd, "is-active") {
		r := &sshx.RunResult{}
		r.ExitCode = 0
		r.Stdout = "active"
		return r, nil
	}
	if strings.Contains(cmd, "is-enabled") {
		r := &sshx.RunResult{}
		r.ExitCode = 0
		r.Stdout = "enabled"
		return r, nil
	}
	r := &sshx.RunResult{}
	r.ExitCode = 0
	r.Stdout = ""
	return r, nil
}

func (c *resumeHealthChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	return nil
}

func (c *resumeHealthChannel) FetchFile(ctx context.Context, remotePath string, maxBytes int64) ([]byte, error) {
	return nil, nil
}

func (c *resumeHealthChannel) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	return r19aArtifactSHA, nil
}

func (c *resumeHealthChannel) Close() error {
	return nil
}

// ---- R-19a 订单夹具 ----

// buildResumeExecuteOrder execute 模式 install 单（组件登记端口与健康探针——R-19a 死结形态
// 的最小计划）。返回订单 id。
func buildResumeExecuteOrder(t *testing.T, db *repo.DB, planHash string, hostIDs []int64, healthPort int) int64 {
	t.Helper()
	artPath := filepath.Join(t.TempDir(), "artifact.bin")
	artBytes := []byte(r19aArtifactBytes)
	if err := os.WriteFile(artPath, artBytes, 0o644); err != nil {
		t.Fatalf("写产物: %v", err)
	}
	sum := sha256.Sum256(artBytes)
	verified := true
	comp := model.Component{
		Key:         "c1",
		ID:          1,
		Ports:       []model.PortEntry{{Port: healthPort, Protocol: "http", Exposure: "localhost", Note: "R-19a 测试组件登记口"}},
		HealthProbe: model.HealthProbe{Type: "http_endpoint", Verified: &verified, Endpoint: "/metrics"},
	}
	hosts := make([]model.Host, 0, len(hostIDs))
	for _, id := range hostIDs {
		h := model.Host{}
		h.ID = id
		h.Name = fmt.Sprintf("host-%d", id)
		h.MgmtIP = "127.0.0.1"
		hosts = append(hosts, h)
	}
	plan := model.OrderTargetPlan{
		OrderType:     model.OrderTypeInstall,
		ExecMode:      model.ExecModeExec,
		ComponentKeys: []string{"c1"},
		ResolvedKeys:  []string{"c1"},
		HostIDs:       hostIDs,
		Artifacts: map[string]model.ArtifactRef{
			"c1": {
				Source:    model.ArtifactSourceLocalFile,
				Path:      artPath,
				SHA256:    hex.EncodeToString(sum[:]),
				SizeBytes: int64(len(artBytes)),
			},
		},
		Components: map[string]model.Component{"c1": comp},
	}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(BuildOrderSteps(model.OrderTypeInstall, []string{"c1"}, hosts, nil))
	id, _, err := db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeInstall,
		PlanHash:  planHash,
		Targets:   targets,
		Steps:     steps,
		Actor:     repo.AuditActor{Name: "r19a-test"},
	})
	if err != nil {
		t.Fatalf("建测试订单: %v", err)
	}
	return id
}

// r19aStepByStage 按（stage, componentKey）取步骤指针（断言失败即 Fatal）。
func r19aStepByStage(t *testing.T, hr *model.HostRun, stage, compKey string) *model.OrderStep {
	t.Helper()
	for i := range hr.Steps {
		s := &hr.Steps[i]
		if s.Stage == stage && s.ComponentKey == compKey {
			return s
		}
	}
	t.Fatalf("步骤 %s/%s 不在步骤视图", stage, compKey)
	return nil
}

// r19aChannelFactory 通道工厂（按主机注入同款 fake 通道）。
func r19aChannelFactory(ssPort int, healthCode string) func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
	return func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		ch := &resumeHealthChannel{ssPort: ssPort, healthCode: healthCode}
		return ch, func() {}, nil
	}
}

// ---- ① 引擎闭环：失败态 resume 能推进 ----

// TestResumeFromHealthCheckFailedRecovers R-19a 主证据链。
// 首跑在修复前后行为一致；续装段在未修复代码上必失败（ss 回执含本单端口 → 预检
// port_conflict 判败 → 死结复现）；豁免扩展后预检 pass 带预期占用注记、健康检查重跑
// 出真值 → succeeded。
func TestResumeFromHealthCheckFailedRecovers(t *testing.T) {
	db := engineTestDB(t)
	oid := buildResumeExecuteOrder(t, db, "hash-r19a-recover", []int64{101}, 9116)
	e := newTestEngine(db, &concurrencyProbe{})
	e.chanOpen = r19aChannelFactory(0, "500")
	e.Enqueue(oid)
	st := waitTerminal(t, db, oid, 30*time.Second)
	if st != model.OrderFailed {
		t.Fatalf("首跑应 failed: %s", st)
	}
	var first model.OrderSteps
	loadSteps(t, db, oid, &first)
	h0 := &first.Hosts[0]
	if h0.Status != model.HostRunFailed || h0.FailureClass != model.FailHealthCheck {
		t.Fatalf("首跑失败台应 health_check_failed: %s / %s", h0.Status, h0.FailureClass)
	}
	hc := r19aStepByStage(t, h0, model.StageHealthCheck, "c1")
	if hc.Status != model.StepFailed || hc.ErrorClass != model.FailHealthCheck {
		t.Fatalf("健康步应 failed 带真实分类: %+v", hc)
	}
	ss := r19aStepByStage(t, h0, model.StageStartStop, "c1")
	if ss.Status != model.StepSucceeded || !ss.Checkpoint {
		t.Fatalf("前置自证：start_stop 应为成功检查点: %+v", ss)
	}
	preResumeStopAt := *ss.FinishedAt
	// 续装通道：ss 回执如实含 9116（服务在跑=死结触发形态）、健康检查 curl 200
	waitOrderReleased(t, e, oid, 10*time.Second)
	e.chanOpen = r19aChannelFactory(9116, "200")
	resumeErr := e.Resume(oid, repo.AuditActor{Name: "r19a-test"})
	if resumeErr != nil {
		t.Fatalf("续装发起: %v", resumeErr)
	}
	waitOrderLeftStatus(t, db, oid, model.OrderFailed, 10*time.Second)
	st2 := waitTerminal(t, db, oid, 30*time.Second)
	if st2 != model.OrderSucceeded {
		t.Fatalf("续装应推进至 succeeded（R-19a 死结未修复时此处红：port_conflict 误判败）: %s", st2)
	}
	var after model.OrderSteps
	loadSteps(t, db, oid, &after)
	h := &after.Hosts[0]
	if h.Status != model.HostRunSucceeded {
		t.Fatalf("失败台应复跑成功: %s", h.Status)
	}
	hc2 := r19aStepByStage(t, h, model.StageHealthCheck, "c1")
	if hc2.Status != model.StepSucceeded {
		t.Fatalf("健康步应重跑成功: %+v", hc2)
	}
	ss2 := r19aStepByStage(t, h, model.StageStartStop, "c1")
	if ss2.Status != model.StepSucceeded || !ss2.Checkpoint {
		t.Fatalf("start_stop 检查点应保留: %+v", ss2)
	}
	if ss2.FinishedAt == nil || *ss2.FinishedAt != preResumeStopAt {
		t.Fatalf("start_stop 检查点不得重跑（回执时刻应不变）: %+v vs %d", ss2.FinishedAt, preResumeStopAt)
	}
	// 预检回执：port_conflict 应 pass 带续装豁免注记（豁免路径显形，不冒充「无占用」）
	portItemFound := false
	for _, it := range h.Preflight {
		if it.Check == "port_conflict" {
			portItemFound = true
			if it.Result != "pass" {
				t.Fatalf("续装预检 port_conflict 应 pass（预期占用注记）: %+v", it)
			}
			if !strings.Contains(it.Detail, "检查点续装") {
				t.Fatalf("port_conflict 注记应显形续装豁免来源: %s", it.Detail)
			}
		}
	}
	if !portItemFound {
		t.Fatalf("port_conflict 回执缺失: %+v", h.Preflight)
	}
}

// ---- ② 诚实失败对照组：真不过的健康检查在续装后仍真实显形 ----

// TestResumeFromHealthCheckFailedStaysHonest 两台形态（单 9 同款单形态：一台可恢复、
// 一台健康真不过）。修复的核心红线：续装后真不过的台必须仍 health_check_failed 判败
// （真实类别），不得被预检 port_conflict/env_preflight 误分类掩盖；恢复的台按检查点语义
// 成功 → partial_failed 聚合。
func TestResumeFromHealthCheckFailedStaysHonest(t *testing.T) {
	db := engineTestDB(t)
	oid := buildResumeExecuteOrder(t, db, "hash-r19a-honest", []int64{201, 202}, 9116)
	e := newTestEngine(db, &concurrencyProbe{})
	// 错峰梯度归零（多主机单；engine.go 错峰量纲缺陷已另行登记）
	stash := hostStartGap
	hostStartGap = 0
	defer func() { hostStartGap = stash }()
	// 首跑：两台都健康检查判败（curl 500）→ failed
	e.chanOpen = r19aChannelFactory(0, "500")
	e.Enqueue(oid)
	st := waitTerminal(t, db, oid, 30*time.Second)
	if st != model.OrderFailed {
		t.Fatalf("首跑两台均健康判败应 failed: %s", st)
	}
	var first model.OrderSteps
	loadSteps(t, db, oid, &first)
	hA := &first.Hosts[0]
	hB := &first.Hosts[1]
	if hA.Status != model.HostRunFailed || hB.Status != model.HostRunFailed {
		t.Fatalf("前置自证：两台都应 failed: %s / %s", hA.Status, hB.Status)
	}
	// 续装：202 恢复（curl 200），201 真不过（curl 恒 500）
	waitOrderReleased(t, e, oid, 10*time.Second)
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		if hr.HostID == 202 {
			return r19aChannelFactory(9116, "200")(ctx, hr)
		}
		ch := &resumeHealthChannel{ssPort: 9116, healthCode: "500"}
		return ch, func() {}, nil
	}
	resumeErr := e.Resume(oid, repo.AuditActor{Name: "r19a-test"})
	if resumeErr != nil {
		t.Fatalf("续装发起: %v", resumeErr)
	}
	waitOrderLeftStatus(t, db, oid, model.OrderFailed, 10*time.Second)
	st2 := waitTerminal(t, db, oid, 30*time.Second)
	if st2 != model.OrderPartialFail {
		t.Fatalf("续装后应 partial_failed（202 恢复 201 真不过）: %s", st2)
	}
	var after model.OrderSteps
	loadSteps(t, db, oid, &after)
	hA2 := &after.Hosts[0]
	hB2 := &after.Hosts[1]
	if hA2.Status != model.HostRunFailed || hA2.FailureClass != model.FailHealthCheck {
		t.Fatalf("真不过的台应仍 health_check_failed（不被预检误分类掩盖）: %s / %s", hA2.Status, hA2.FailureClass)
	}
	hcA2 := r19aStepByStage(t, hA2, model.StageHealthCheck, "c1")
	if hcA2.Status != model.StepFailed || hcA2.ErrorClass != model.FailHealthCheck {
		t.Fatalf("201 健康步应 failed 带真实分类: %+v", hcA2)
	}
	if hB2.Status != model.HostRunSucceeded {
		t.Fatalf("恢复的台应成功: %s", hB2.Status)
	}
	hcB2 := r19aStepByStage(t, hB2, model.StageHealthCheck, "c1")
	if hcB2.Status != model.StepSucceeded {
		t.Fatalf("202 健康步应重跑成功: %+v", hcB2)
	}
	// 两台 start_stop 检查点保留（不重跑——SPEC 10.2.3）
	ssA2 := r19aStepByStage(t, hA2, model.StageStartStop, "c1")
	ssB2 := r19aStepByStage(t, hB2, model.StageStartStop, "c1")
	if ssA2.Status != model.StepSucceeded || !ssA2.Checkpoint {
		t.Fatalf("201 start_stop 检查点应保留: %+v", ssA2)
	}
	if ssB2.Status != model.StepSucceeded || !ssB2.Checkpoint {
		t.Fatalf("202 start_stop 检查点应保留: %+v", ssB2)
	}
}
