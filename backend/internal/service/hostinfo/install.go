// install.go —— Docker 可选安装（task-hostdocker DK-5）：发行版适配的可审计分步命令
// （禁 curl|sh 一把梭——两系都用分步命令，命令清单进任务日志与审计）+ 装后回验三步
// （docker --version 有值 / systemctl is-active docker = active / docker compose version 有值），
// 回验全过才回写 docker_state=installed（source=manual-install）。
// 任务化：api 层落 tasks 行（kind=host-docker-install）后 goroutine 拉起 RunInstallTask——
// 逐台独立（单台失败不连坐）、整单汇总 succeeded|partial|failed 同部署单口径。
package hostinfo

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// 安装分步超时（apt/dnf 下载可慢；回验秒级）。
const (
	stepTimeoutUpdate  = 5 * time.Minute
	stepTimeoutInstall = 15 * time.Minute
	stepTimeoutQuick   = 60 * time.Second
	verifyTimeout      = 30 * time.Second
)

// InstallStep 单步留痕（命令+退出码+输出尾；命令清单全程可审计）。
type InstallStep struct {
	Desc     string `json:"desc"`
	Cmd      string `json:"cmd"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Output   string `json:"output,omitempty"`
	Err      string `json:"error,omitempty"`
}

// InstallHostResult 单台安装结果（逐台独立；skipped=前置条件不满足未执行任何命令）。
type InstallHostResult struct {
	HostID int64         `json:"host_id"`
	Name   string        `json:"name"`
	Status string        `json:"status"` // ok|failed|skipped
	Reason string        `json:"reason,omitempty"`
	Distro string        `json:"distro,omitempty"`
	Steps  []InstallStep `json:"steps,omitempty"`
	Verify []string      `json:"verify,omitempty"` // 回验三步结论行
}

// EmitFunc 任务日志出口（api 层包装成 task_events 追加；服务层不依赖任务中心）。
type EmitFunc func(line string)

// distroSpec 发行版适配（/etc/os-release ID 判别；命令清单=报告附录同源）。
type distroSpec struct {
	family string // apt|dnf
	id     string
	repoID string // apt 系 URL 段（ubuntu|debian）；dnf 系统一 centos 源
}

var aptDistros = map[string]bool{"ubuntu": true, "debian": true}
var dnfDistros = map[string]bool{"rocky": true, "rhel": true, "centos": true, "almalinux": true, "ol": true}

// InstallDocker 单台安装全流程：发行版识别 → 分步安装 → 回验三步 → installed 回写+审计。
// 任一步失败即停该台（保留现场与已执行步骤留痕），docker_state 不乱改。
func (s *Service) InstallDocker(ctx context.Context, hostID int64, actor repo.AuditActor, emit EmitFunc) (*InstallHostResult, error) {
	h, err := s.DB.GetHost(hostID)
	if err != nil || h == nil {
		return &InstallHostResult{HostID: hostID, Status: "failed", Reason: "主机不可读或不存在"}, err
	}
	res := &InstallHostResult{HostID: hostID, Name: h.Name}
	emitf := func(format string, args ...any) {
		if emit != nil {
			emit(fmt.Sprintf(format, args...))
		}
	}

	// 前置：docker_state=installed 拒装（防重复装；按钮侧已互斥，服务侧兜底）
	h2, _ := s.DB.GetHost(hostID)
	if h2 != nil && h2.DockerState == model.DockerStateInstalled {
		res.Status = "skipped"
		res.Reason = fmt.Sprintf("已安装 Docker（docker_state=installed，%s），无需安装", dockerVersionOrUnknown(h2))
		emitf("[%s] 跳过：%s", h2.Name, res.Reason)
		return res, nil
	}

	ch, closeCh, err := s.dial(ctx, hostID)
	if err != nil {
		res.Status = "failed"
		res.Reason = "通道不可用（凭据/指纹/网络）: " + err.Error()
		emitf("[%s] 失败：%s", h.Name, res.Reason)
		s.auditInstall(hostID, res, actor)
		return res, nil
	}
	defer closeCh()

	// 发行版识别
	spec, codename, derr := s.detectDistro(ctx, ch, res)
	res.Distro = spec.id + " " + spec.family
	emitf("[%s] 发行版识别：%s（%s 系）", h.Name, spec.id, spec.family)
	if derr != "" {
		res.Status = "failed"
		res.Reason = derr
		emitf("[%s] 失败：%s", h.Name, derr)
		s.auditInstall(hostID, res, actor)
		return res, nil
	}

	// 分步安装
	run := func(desc, cmd string, timeout time.Duration) bool {
		step := InstallStep{Desc: desc, Cmd: cmd}
		emitf("[%s] $ %s（%s）", h.Name, cmd, desc)
		r, err := ch.Run(ctx, cmd, sshx.RunOpts{Timeout: timeout})
		if r != nil {
			ec := r.ExitCode
			step.ExitCode = &ec
			step.Output = tail(r.Stdout, 400)
			if r.ExitCode != 0 {
				step.Err = tail(r.Stderr, 400)
			}
		}
		if err != nil {
			step.Err = err.Error()
		}
		res.Steps = append(res.Steps, step)
		ok := err == nil && r != nil && r.ExitCode == 0
		if !ok {
			emitf("[%s] 步骤失败：%s（保留现场，停止该台）", h.Name, desc)
		}
		return ok
	}

	var failed string
	if spec.family == "apt" {
		url := "https://download.docker.com/linux/" + spec.repoID
		if spec.repoID == "" || codename == "" {
			res.Status = "failed"
			res.Reason = "发行版参数不可得（VERSION_CODENAME 缺失）"
			emitf("[%s] 失败：%s", h.Name, res.Reason)
			s.auditInstall(hostID, res, actor)
			return res, nil
		}
		switch {
		case !run("apt 索引更新", "apt-get update", stepTimeoutUpdate):
			failed = "apt-get update 失败（源不可达/网络不通？）"
		case !run("安装前置包", "apt-get install -y ca-certificates curl", stepTimeoutInstall):
			failed = "前置包安装失败"
		case !run("建立 keyring 目录", "install -m 0755 -d /etc/apt/keyrings", stepTimeoutQuick):
			failed = "keyring 目录建立失败"
		case !run("拉取官方 GPG 公钥", "curl -fsSL "+url+"/gpg -o /etc/apt/keyrings/docker.asc", stepTimeoutQuick):
			failed = "官方 GPG 公钥拉取失败（出网不通？）"
		case !run("公钥放开读权限", "chmod a+r /etc/apt/keyrings/docker.asc", stepTimeoutQuick):
			failed = "公钥权限设置失败"
		case !run("登记 apt 官方源", fmt.Sprintf(`echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] %s %s stable" > /etc/apt/sources.list.d/docker.list`, url, codename), stepTimeoutQuick):
			failed = "apt 源登记失败"
		case !run("apt 索引刷新（含新源）", "apt-get update", stepTimeoutUpdate):
			failed = "apt 索引刷新失败（新源不可达？）"
		case !run("安装 docker-ce 与 compose 插件", "DEBIAN_FRONTEND=noninteractive apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin", stepTimeoutInstall):
			failed = "docker-ce 安装失败"
		case !run("启用并启动 docker 服务", "systemctl enable --now docker", stepTimeoutQuick):
			failed = "docker 服务启用失败"
		}
	} else {
		repoURL := "https://download.docker.com/linux/centos/docker-ce.repo"
		switch {
		case !run("安装 dnf 插件", "dnf -y install dnf-plugins-core", stepTimeoutInstall):
			failed = "dnf-plugins-core 安装失败"
		case !run("登记 docker-ce 官方源", "dnf config-manager --add-repo "+repoURL, stepTimeoutQuick) &&
			!run("登记 docker-ce 官方源（dnf5 语法兜底）", "dnf -y config-manager addrepo --from-repofile="+repoURL, stepTimeoutQuick):
			failed = "docker-ce 源登记失败"
		case !run("安装 docker-ce 与 compose 插件", "dnf -y install docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin", stepTimeoutInstall):
			failed = "docker-ce 安装失败"
		case !run("启用并启动 docker 服务", "systemctl enable --now docker", stepTimeoutQuick):
			failed = "docker 服务启用失败"
		}
	}
	if failed != "" {
		res.Status = "failed"
		res.Reason = failed
		s.auditInstall(hostID, res, actor)
		return res, nil
	}

	// 换源随装（与 Agent 通道同口径）：写 daemon.json 双源后重启 daemon 生效。
	// 失败即整单失败并给明原因——装完拉不动镜像等于没装完（缺陷 D1），不静默放行。
	daemonJSON := strings.TrimSpace(DockerDaemonJSON())
	switch {
	case !run("写入镜像加速源 daemon.json", fmt.Sprintf("mkdir -p /etc/docker && printf '%%s\\n' '%s' > /etc/docker/daemon.json", daemonJSON), stepTimeoutQuick):
		failed = "daemon.json 镜像源写入失败"
	case !run("重启 docker 使加速源生效", "systemctl restart docker", stepTimeoutQuick):
		failed = "docker 重启失败（加速源未生效）"
	}
	if failed != "" {
		res.Status = "failed"
		res.Reason = failed
		s.auditInstall(hostID, res, actor)
		return res, nil
	}

	// 回验三步（全过才回写 installed）
	verify, ok := s.verifyInstall(ctx, ch, res, emitf)
	if !ok {
		res.Status = "failed"
		res.Reason = "回验未全过（docker_state 保持原值不乱改）"
		s.auditInstall(hostID, res, actor)
		return res, nil
	}
	res.Status = "ok"
	res.Verify = verify

	// installed 回写（source=manual-install；老字段兼容映射同 DK-1）
	dv := parseVerFromVerify(verify, "docker_version")
	cv := parseVerFromVerify(verify, "compose_version")
	det := repo.HostDockerDetection{State: model.DockerStateInstalled, Source: model.DetectSourceManualInstall, Note: "平台安装 Docker 回验三步全过"}
	det.Version = &dv
	if cv != "" {
		det.ComposeVersion = &cv
	}
	if uerr := s.DB.UpdateHostDockerDetection(hostID, det, actor, true, ""); uerr != nil {
		s.logf("主机 %d installed 回写失败: %v", hostID, uerr)
	}
	emitf("[%s] 安装完成且回验三步全过：%s / compose %s", h.Name, dv, cv)
	s.auditInstall(hostID, res, actor)
	return res, nil
}

// detectDistro 发行版识别（/etc/os-release ID/VERSION_CODENAME；不在支持清单=显式失败不猜）。
func (s *Service) detectDistro(ctx context.Context, ch sshx.Channel, res *InstallHostResult) (distroSpec, string, string) {
	spec := distroSpec{}
	r, err := ch.Run(ctx, `. /etc/os-release 2>/dev/null; echo "ID=$ID"; echo "CODENAME=$VERSION_CODENAME"`, sshx.RunOpts{Timeout: verifyTimeout})
	if err != nil {
		return spec, "", "发行版识别执行失败: " + errString(err, r)
	}
	var id, codename string
	for _, line := range strings.Split(r.Stdout, "\n") {
		if strings.HasPrefix(line, "ID=") {
			id = strings.TrimSpace(strings.TrimPrefix(line, "ID="))
		}
		if strings.HasPrefix(line, "CODENAME=") {
			codename = strings.TrimSpace(strings.TrimPrefix(line, "CODENAME="))
		}
	}
	id = strings.ToLower(id)
	switch {
	case aptDistros[id]:
		spec = distroSpec{family: "apt", id: id, repoID: id}
	case dnfDistros[id]:
		spec = distroSpec{family: "dnf", id: id, repoID: "centos"}
	default:
		return spec, "", fmt.Sprintf("发行版不在支持清单（只支持 apt 系 ubuntu/debian 与 dnf 系 rocky/rhel/centos/almalinux/ol，实测 ID=%q）", id)
	}
	// dnf 系无需 codename；apt 系需要 VERSION_CODENAME 定源 URL（缺省=识别失败不猜）
	if spec.family == "apt" && codename == "" {
		return spec, "", "apt 系发行版 VERSION_CODENAME 缺失（无法定源）"
	}
	if spec.family == "apt" {
		res.Distro = spec.id
		spec.id = codename // apt 系后续以 codename 定源
	}
	return spec, codename, ""
}

// verifyInstall 回验三步（DK-5 定版）：版本有值 / 服务 active / compose 有值。
func (s *Service) verifyInstall(ctx context.Context, ch sshx.Channel, res *InstallHostResult, emitf func(string, ...any)) ([]string, bool) {
	var out []string
	ok := true

	r1, err1 := ch.Run(ctx, "docker --version", sshx.RunOpts{Timeout: verifyTimeout})
	v, vok := "", false
	if err1 == nil && r1 != nil && r1.ExitCode == 0 {
		v, vok = ParseDockerVersionOutput(r1.Stdout)
	}
	if vok {
		out = append(out, "docker_version="+v)
	} else {
		out = append(out, "docker_version=MISSING")
		ok = false
	}
	emitf("[%s] 回验①docker --version：%s", res.Name, out[len(out)-1])

	r2, err2 := ch.Run(ctx, "systemctl is-active docker", sshx.RunOpts{Timeout: verifyTimeout})
	active := err2 == nil && r2 != nil && r2.ExitCode == 0 && strings.TrimSpace(r2.Stdout) == "active"
	if active {
		out = append(out, "service_active=true")
	} else {
		out = append(out, "service_active=false")
		ok = false
	}
	emitf("[%s] 回验②systemctl is-active docker：%s", res.Name, out[len(out)-1])

	r3, err3 := ch.Run(ctx, "docker compose version", sshx.RunOpts{Timeout: verifyTimeout})
	cv, cvok := "", false
	if err3 == nil && r3 != nil && r3.ExitCode == 0 {
		cv, cvok = ParseComposeVersionOutput(r3.Stdout)
	}
	if cvok {
		out = append(out, "compose_version="+cv)
	} else {
		out = append(out, "compose_version=MISSING")
		ok = false
	}
	emitf("[%s] 回验③docker compose version：%s", res.Name, out[len(out)-1])
	return out, ok
}

// RunInstallTask 批量安装任务执行体（api 层 goroutine 拉起；任务行推进+日志事件+终态汇总）。
// 逐台独立：单台失败/跳过不连坐；整单全过=succeeded、部分=partial、全败=failed（同部署单口径）；
// 任务已取消（用户取消）则剩余台跳过且不改写 cancelled 终态。
func (s *Service) RunInstallTask(taskID int64, hostIDs []int64, actor repo.AuditActor) {
	ctx := context.Background()
	// 入场取消检查：cancelled 终态胜出——不许把已取消任务推回 running（UpdateBatchTask 无守卫，此处把关）
	if st, _ := s.taskStatus(taskID); st == model.TaskStatusCancelled {
		s.emitTask(taskID, "任务已取消（执行前）：所有主机跳过，不执行任何命令")
		return
	}
	_ = s.DB.UpdateBatchTask(taskID, model.TaskStatusRunning, nil, "", "")
	s.emitTask(taskID, fmt.Sprintf("安装任务启动：%d 台（逐台独立，单台失败不连坐）", len(hostIDs)))

	results := make([]InstallHostResult, 0, len(hostIDs))
	for i, hid := range hostIDs {
		// 取消语义：执行前查任务状态，cancelled 即停（真停：剩余台 skipped）
		if st, _ := s.taskStatus(taskID); st == model.TaskStatusCancelled {
			for _, rest := range hostIDs[i:] {
				results = append(results, InstallHostResult{HostID: rest, Status: "skipped", Reason: "任务已取消"})
			}
			s.emitTask(taskID, "任务已取消：剩余主机不再执行")
			break
		}
		res, err := s.InstallDocker(ctx, hid, actor, func(line string) { s.emitTask(taskID, line) })
		if err != nil || res == nil {
			res = &InstallHostResult{HostID: hid, Status: "failed", Reason: errString(err, nil)}
		}
		results = append(results, *res)
	}

	okN, failN, skipN := 0, 0, 0
	for _, r := range results {
		switch r.Status {
		case "ok":
			okN++
		case "skipped":
			skipN++
		default:
			failN++
		}
	}
	overall := model.TaskStatusSucceeded
	if failN > 0 && okN > 0 {
		overall = model.TaskStatusPartial
	} else if failN > 0 && okN == 0 {
		overall = model.TaskStatusFailed
	}
	summary := map[string]any{
		"hosts": results, "ok_count": okN, "failed_count": failN, "skipped_count": skipN,
		"note": "逐台独立（单台失败不连坐）；汇总口径同部署单 partial",
	}
	raw := jsonMarshal(summary)
	if st, _ := s.taskStatus(taskID); st == model.TaskStatusCancelled {
		// cancelled 终态胜出（UpdateBatchTask 会覆盖，这里不回写状态只补 result 面目）
		s.emitTask(taskID, fmt.Sprintf("任务保持 cancelled（已执行 %d 台：成功 %d / 失败 %d / 跳过 %d）", len(results)-skipN, okN, failN, skipN))
		return
	}
	if err := s.DB.UpdateBatchTask(taskID, overall, raw, "", ""); err != nil {
		s.logf("安装任务 %d 终态落账失败: %v", taskID, err)
	}
	s.emitTask(taskID, fmt.Sprintf("任务收口：%s（成功 %d / 失败 %d / 跳过 %d）", overall, okN, failN, skipN))
}

// auditInstall 单台安装审计（DK-5：操作者/主机/命令清单/回验结论全程审计；Detail 无凭据材料）。
func (s *Service) auditInstall(hostID int64, res *InstallHostResult, actor repo.AuditActor) {
	raw := jsonMarshal(res)
	result := "success"
	errMsg := ""
	if res.Status != "ok" {
		result = "failed"
		errMsg = res.Reason
	}
	var actorID *int64
	actorID = actor.ID
	entry := repo.AuditEntry{
		ActorID: actorID, ActorName: actor.Name, Action: model.AuditActionHostDockerInstall,
		TargetType: model.AuditTargetHost, TargetID: fmt.Sprintf("%d", hostID),
		Result: result, ErrorClass: errMsg, Detail: raw,
	}
	_ = s.DB.AppendAudit(entry)
}

// emitTask 任务日志事件追加（type=log；payload.kind=install_log，前端任务详情渲染）。
func (s *Service) emitTask(taskID int64, line string) {
	raw := jsonMarshal(map[string]any{"kind": "install_log", "line": line})
	if err := s.DB.AppendTaskEvents(taskID, []repo.TaskEventIn{{Type: model.TaskEventLog, Payload: raw}}); err != nil {
		s.logf("任务 %d 日志事件追加失败: %v", taskID, err)
	}
}

func (s *Service) taskStatus(taskID int64) (string, error) {
	return s.DB.TaskStatusOf(taskID)
}

func dockerVersionOrUnknown(h *model.Host) string {
	if h.DockerVersion != nil && *h.DockerVersion != "" {
		return "版本 " + *h.DockerVersion
	}
	return "版本未知"
}

func errString(err error, r *sshx.RunResult) string {
	if err != nil {
		return err.Error()
	}
	if r != nil {
		return fmt.Sprintf("rc=%d %s", r.ExitCode, tail(r.Stderr, 200))
	}
	return "未知错误"
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

func parseVerFromVerify(verify []string, key string) string {
	for _, line := range verify {
		if strings.HasPrefix(line, key+"=") {
			return strings.TrimPrefix(line, key+"=")
		}
	}
	return ""
}

// jsonMarshal 审计/事件载荷序列化（失败落 null——审计宁可留 null 不许阻断主流程）。
func jsonMarshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("null")
	}
	return b
}
