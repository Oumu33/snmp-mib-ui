package deploy

// dispatch_flags_docker.go —— ：旗标型配置（<key>.flags）在 docker 通道的真消费。
//
// 背景：vmstorage/vminsert/vmselect 是纯旗标组件——systemd 通道的 unit 以
// sh -c 读 flags 文件展开，改文件＋重启即生效；docker 通道的 args 在部署期
// 烘进 compose command，配置下发只 docker restart 换不了 args，纳管即假管。
// 本文件补齐 docker 消费：flags 目标下发（含回滚单恢复旧版）的生效步改为
// 「按已落盘的下发内容重写 compose 的 command → compose up -d 重建容器 →
// inspect 复核 Cmd 与下发旗标逐项一致」。镜像/端口/挂载/其余服务段一律不动
// （YAML 节点级改写，只换目标服务的 command 一项）。
//
// 边界（诚实登记）：部署/升级链重渲 compose 时仍按模板＋拓扑＋关联覆盖生成
// args，不读纳管 flags——重部署后与基线的漂移由既有 drift/复探面显形（
// 任务书口径），不在本件预改。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// parseFlagsArgs 旗标文件内容 → args（平台口径：一行一旗标，空行与 # 注释跳过——
// 与 systemd 通道 tr 展开、applyArgOverrides 的行语义一致）。
func parseFlagsArgs(content string) []string {
	out := []string{}
	for _, ln := range strings.Split(content, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		out = append(out, t)
	}
	return out
}

// composeCommandSwap compose YAML 节点级改写：只换 services.<service>.command
// 为 args 序列，其余节点（含注释与顺序）原样保留。服务不存在=显形错误。
func composeCommandSwap(composeYAML []byte, service string, args []string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(composeYAML, &doc); err != nil {
		return nil, fmt.Errorf("compose 解析失败: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, fmt.Errorf("compose 文档为空")
	}
	root := doc.Content[0]
	findMap := func(n *yaml.Node, key string) *yaml.Node {
		if n == nil || n.Kind != yaml.MappingNode {
			return nil
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == key {
				return n.Content[i+1]
			}
		}
		return nil
	}
	svc := findMap(findMap(root, "services"), service)
	if svc == nil || svc.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("compose 中无服务 %s", service)
	}
	cmd := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, a := range args {
		cmd.Content = append(cmd.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: a})
	}
	replaced := false
	for i := 0; i+1 < len(svc.Content); i += 2 {
		if svc.Content[i].Value == "command" {
			svc.Content[i+1] = cmd
			replaced = true
			break
		}
	}
	if !replaced {
		svc.Content = append(svc.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "command"}, cmd)
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, fmt.Errorf("compose 重组失败: %w", err)
	}
	return out, nil
}

// effectFlagsDockerRecreate flags 配置在 docker 实例的生效动作：
// compose command 按下发旗标重写 → up -d 重建 → inspect 两读复核
// （State.Running 且 Config.Cmd 与下发旗标逐项一致才算生效）。
func (e *Engine) effectFlagsDockerRecreate(ctx context.Context, ch sshx.Channel, plan *model.DispatchTargetPlan, sl *model.DispatchSlice) (json.RawMessage, error) {
	content, _, err := e.dispatchContent(plan)
	if err != nil {
		return nil, err
	}
	args := parseFlagsArgs(content)
	if len(args) == 0 {
		return nil, fmt.Errorf("下发旗标内容为空（%s）——无 args 可生效，显形失败不冒充", sl.FilePath)
	}
	slug := strings.TrimPrefix(sl.ContainerName, "mibui-")
	composePath := e.composeFilePath(slug)
	raw, err := ch.FetchFile(ctx, composePath, 1<<20)
	if err != nil {
		return nil, fmt.Errorf("读取现行 compose 失败（%s）: %w", composePath, err)
	}
	swapped, err := composeCommandSwap(raw, plan.ComponentKey, args)
	if err != nil {
		return nil, err
	}
	if err := ch.PutFile(ctx, composePath, swapped, 0o644); err != nil {
		return nil, fmt.Errorf("compose 回写失败: %w", err)
	}
	up := fmt.Sprintf("/usr/bin/docker compose -p mibui-%s -f %s up -d %s", slug, composePath, plan.ComponentKey)
	r, err := ch.Run(ctx, up, sshx.RunOpts{Timeout: 120 * time.Second})
	if err != nil || r.ExitCode != 0 {
		return nil, fmt.Errorf("compose 重建失败（退出码 %s）: %s", exitText(err, r), runErrText(err))
	}
	// 两读复核（间隔 settleStableGap）：Running＋Cmd 一致之外加稳定性面——
	// RestartCount/StartedAt 两读不变（settle 口径，见 settle.go；崩溃循环容器
	// 会在短暂存活瞬间骗过纯 Running 两读，订单 567 同族）。
	var cmdJSON string
	var firstRC, firstStarted string
	for i := 0; i < 2; i++ {
		if i > 0 {
			time.Sleep(settleStableGap)
		}
		ir, ierr := ch.Run(ctx, fmt.Sprintf("/usr/bin/docker inspect -f '{{.State.Running}}|{{.RestartCount}}|{{.State.StartedAt}}|{{json .Config.Cmd}}' %s", sl.ContainerName), sshx.RunOpts{Timeout: 10 * time.Second})
		if ierr != nil || ir.ExitCode != 0 {
			return nil, fmt.Errorf("重建后 inspect 复核失败: %s", runErrText(ierr))
		}
		parts := strings.SplitN(strings.TrimSpace(ir.Stdout), "|", 4)
		if len(parts) != 4 || parts[0] != "true" {
			return nil, fmt.Errorf("重建后容器未在运行（inspect=%s）", strings.TrimSpace(ir.Stdout))
		}
		if i == 0 {
			firstRC, firstStarted = parts[1], parts[2]
		} else if parts[1] != firstRC || parts[2] != firstStarted {
			return nil, fmt.Errorf("重建后容器不稳定（RestartCount %s→%s——疑似崩溃循环）——生效未达成，显形失败", firstRC, parts[1])
		}
		cmdJSON = parts[3]
	}
	var got []string
	if err := json.Unmarshal([]byte(cmdJSON), &got); err != nil {
		return nil, fmt.Errorf("重建后 Cmd 解析失败: %w", err)
	}
	if strings.Join(got, "\x00") != strings.Join(args, "\x00") {
		return nil, fmt.Errorf("重建后容器 Cmd 与下发旗标不一致（实跑 %d 项、下发 %d 项）——生效未达成，显形失败", len(got), len(args))
	}
	return mustJSON(map[string]any{
		"signal": "component_ack", "flags_applied": len(args),
		"note": "生效矩阵 restart 执行成功（docker 旗标通道，）：compose command 已按下发旗标重写并重建容器，inspect 两读 running 且 Cmd 与下发旗标逐项一致",
	}), nil
}

// exitText 退出码文本（Run 出错与非零退出两种形态归一）。
func exitText(err error, r *sshx.RunResult) string {
	if err != nil {
		return "ERR"
	}
	if r == nil {
		return "?"
	}
	return fmt.Sprintf("%d", r.ExitCode)
}
