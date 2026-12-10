package deploy

// verify_flags.go ——  旗标类组件终判派生（补遗 B.13，2026-11-30）：
// .flags 目标的版本产物无设备/module 清单，VM 数据面三步终判无证据面、
// 恒 D4 挂起、版本永停 verifying（ 单 480 实证：配置已实证生效、
// 版本不收敛）。本派生按  报告定口径以「生效复核」为证据面：
//   ① 文件对位：目标机 .flags 文件 sha256 == 下发版本 content_hash；
//   ② 进程对位（两读）：docker=inspect 两读 Running 且 Cmd 与版本旗标
//      逐项一致（与 effect 步 effectFlagsDockerRecreate 同判据）；
//      systemd=is-active 两读 active 且主进程 cmdline 含全部下发旗标
//      （MainPID + /proc/<pid>/cmdline，与 effectReload 对齐读法同源）。
// 证据不可得（版本不可读/旗标为空/通道读失败）→ 如实挂起（不判败、
// 不放行）；证据在手且对不上（hash 不符/进程不在/Cmd 不含新旗标）→
// 判败（与数据面终判同级，走既有判败回滚路径）。触发面严格受限：
// 终判输入派生退化（VerdictScope 空）且分片文件为 .flags——其余目标
// 的终判口径逐字不变。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// isFlagsVerdictCase 旗标终判派生触发判定（派生退化＋.flags 分片）。
func isFlagsVerdictCase(plan *model.DispatchTargetPlan, sl *model.DispatchSlice, in verifyInput) bool {
	return in.VerdictScope == "" && sl != nil && strings.HasSuffix(sl.FilePath, ".flags")
}

func flagsSuspended(detail string) verdict {
	return verdict{suspended: true, detail: mustJSON(map[string]any{
		"step": "flags_effect", "suspended": true, "variant": "flags_effect",
		"detail": detail,
		"note":   "已落地未验活（版本 verifying 持续；不推进 active、不涂绿——8.2 第 8 条）"})}
}

func flagsFailed(format string, args ...any) verdict {
	msg := fmt.Sprintf(format, args...)
	return verdict{err: fmt.Errorf("旗标终判判败: %s", msg), detail: mustJSON(map[string]any{
		"step": "flags_effect", "variant": "flags_effect", "detail": msg})}
}

// verifyFlagsEffect 旗标类终判（生效复核证据面；通道只读）。
func (e *Engine) verifyFlagsEffect(ctx context.Context, ch sshx.Channel, plan *model.DispatchTargetPlan, sl *model.DispatchSlice) verdict {
	ver, err := e.db.GetConfigVersion(plan.ConfigVersionID)
	if err != nil || ver == nil {
		return flagsSuspended("版本不可读——旗标期望集不可得，如实挂起（缺证据不是判败）")
	}
	args := parseFlagsArgs(string(ver.Content))
	if len(args) == 0 {
		return flagsSuspended("版本旗标内容为空——无旗标可核，如实挂起（缺证据不是判败）")
	}
	// ① 文件对位（远端哈希 vs 下发内容哈希）。
	rh, herr := ch.RemoteHash(ctx, sl.FilePath)
	if herr != nil {
		return flagsSuspended("目标机旗标文件哈希不可读（挂起）: " + herr.Error())
	}
	if !strings.EqualFold(strings.TrimSpace(rh), strings.TrimSpace(plan.ContentHash)) {
		return flagsFailed("旗标文件哈希与下发版本不一致（远端 %.12s… ≠ 版本 %.12s…）——落地内容已漂移", strings.TrimSpace(rh), strings.TrimSpace(plan.ContentHash))
	}
	// ② 进程对位（两读）。
	if sl.ContainerName != "" {
		return e.verifyFlagsDocker(ctx, ch, plan, sl, args)
	}
	return e.verifyFlagsSystemd(ctx, ch, plan, sl, args)
}

// verifyFlagsDocker docker 通道旗标终判：inspect 两读 Running＋Cmd 逐项一致。
func (e *Engine) verifyFlagsDocker(ctx context.Context, ch sshx.Channel, plan *model.DispatchTargetPlan, sl *model.DispatchSlice, args []string) verdict {
	for read := 0; read < 2; read++ {
		if read > 0 {
			if serr := verifySettle(ctx, 1500*time.Millisecond); serr != nil {
				return flagsSuspended("两读间隔被取消——证据不完整，如实挂起")
			}
		}
		ir, ierr := ch.Run(ctx, fmt.Sprintf("/usr/bin/docker inspect -f '{{.State.Running}}|{{json .Config.Cmd}}' %s", sl.ContainerName), sshx.RunOpts{Timeout: 10 * time.Second})
		if ierr != nil || ir == nil || ir.ExitCode != 0 {
			return flagsSuspended(fmt.Sprintf("容器 inspect 不可读（第 %d 读，挂起）: %s", read+1, runErrText(ierr)))
		}
		parts := strings.SplitN(strings.TrimSpace(ir.Stdout), "|", 2)
		if len(parts) != 2 {
			return flagsSuspended(fmt.Sprintf("容器 inspect 输出不可解析（第 %d 读，挂起）: %s", read+1, strings.TrimSpace(ir.Stdout)))
		}
		if parts[0] != "true" {
			return flagsFailed("容器 %s 未在运行（inspect 第 %d 读 Running=%s）", sl.ContainerName, read+1, parts[0])
		}
		var got []string
		if jerr := json.Unmarshal([]byte(parts[1]), &got); jerr != nil {
			return flagsSuspended("容器 Cmd 解析失败（挂起）: " + jerr.Error())
		}
		if strings.Join(got, "\x00") != strings.Join(args, "\x00") {
			return flagsFailed("容器 Cmd 与下发旗标不一致（实跑 %d 项、下发 %d 项）——新旗标未生效", len(got), len(args))
		}
	}
	return verdict{pass: true, detail: mustJSON(map[string]any{
		"pass": true, "variant": "flags_effect", "channel": "docker",
		"flags": len(args), "container": sl.ContainerName,
		"detail": fmt.Sprintf("旗标终判全过（生效复核）：文件哈希与下发版本一致；容器 %s 两读 Running 且 Cmd 与下发旗标逐项一致（%d 项）", sl.ContainerName, len(args))})}
}

// verifyFlagsSystemd systemd 通道旗标终判：is-active 两读＋主进程 cmdline 含全部旗标。
func (e *Engine) verifyFlagsSystemd(ctx context.Context, ch sshx.Channel, plan *model.DispatchTargetPlan, sl *model.DispatchSlice, args []string) verdict {
	for read := 0; read < 2; read++ {
		if read > 0 {
			if serr := verifySettle(ctx, 1500*time.Millisecond); serr != nil {
				return flagsSuspended("两读间隔被取消——证据不完整，如实挂起")
			}
		}
		ar, aerr := ch.Run(ctx, "/usr/bin/systemctl is-active "+sl.UnitName, sshx.RunOpts{Timeout: 10 * time.Second})
		if aerr != nil || ar == nil {
			return flagsSuspended(fmt.Sprintf("单元状态不可读（第 %d 读，挂起）: %s", read+1, runErrText(aerr)))
		}
		if strings.TrimSpace(ar.Stdout) != "active" {
			return flagsFailed("单元 %s 未在运行（is-active 第 %d 读=%s）", sl.UnitName, read+1, strings.TrimSpace(ar.Stdout))
		}
	}
	pidOut, err := ch.Run(ctx, "/usr/bin/systemctl show -p MainPID --value "+sl.UnitName, sshx.RunOpts{Timeout: 10 * time.Second})
	if err != nil || pidOut == nil {
		return flagsSuspended("主进程 PID 不可读（挂起）: " + runErrText(err))
	}
	pid := strings.TrimSpace(pidOut.Stdout)
	if pid == "" || pid == "0" {
		return flagsSuspended(fmt.Sprintf("单元 %s 无运行中主进程（MainPID=%s）——证据不可得，如实挂起", sl.UnitName, pid))
	}
	cmdline, err := ch.Run(ctx, "/usr/bin/tr '\\0' '\\n' < /proc/"+pid+"/cmdline", sshx.RunOpts{Timeout: 10 * time.Second, MaxOutputKB: 16})
	if err != nil || cmdline == nil {
		return flagsSuspended("主进程 cmdline 不可读（挂起）: " + runErrText(err))
	}
	tokens := map[string]bool{}
	for _, tok := range strings.Split(cmdline.Stdout, "\n") {
		if t := strings.TrimSpace(tok); t != "" {
			tokens[t] = true
		}
	}
	var missing []string
	for _, a := range args {
		for _, tok := range strings.Fields(a) {
			if !tokens[tok] {
				missing = append(missing, tok)
			}
		}
	}
	if len(missing) > 0 {
		return flagsFailed("主进程 cmdline 缺下发旗标 %v——新旗标未生效", missing)
	}
	return verdict{pass: true, detail: mustJSON(map[string]any{
		"pass": true, "variant": "flags_effect", "channel": "systemd",
		"flags": len(args), "unit": sl.UnitName,
		"detail": fmt.Sprintf("旗标终判全过（生效复核）：文件哈希与下发版本一致；单元 %s 两读 active 且主进程 cmdline 含全部下发旗标（%d 项）", sl.UnitName, len(args))})}
}

// verifyFlagsReverify 复验链入口（reverify.go）：开只读通道跑同一生效复核；
// 通道不可得 → 如实挂起（复验链不写主机，与既有口径一致——本复核全只读）。
func (e *Engine) verifyFlagsReverify(ctx context.Context, hr *model.HostRun, plan *model.DispatchTargetPlan, sl *model.DispatchSlice) verdict {
	ch, closeCh, err := e.openChannel(ctx, hr)
	if err != nil {
		return flagsSuspended("复验通道不可用（挂起）: " + err.Error())
	}
	defer closeCh()
	return e.verifyFlagsEffect(ctx, ch, plan, sl)
}
