package deploy

// snmp_merge.go —— snmp.yml 合并落盘（缺口①活验跟进修3，2026-12-05）：
// snmp.yml 与 vmagent 抓取配置是同族问题——生成按设备子集，落盘却整份替换。
// 订单 578 落 v272（设备 13）后回滚未恢复文件，订单 577 落 v258（设备 12）
// 也只含 cred_20 一个 auth；设备 15 的抓取要 auth public_v2，exporter 报
// "Unknown auth 'public_v2'"、up=0，订单 580 因此判败。根因：snmp.yml 无合并，
// 单设备版本落地即丢掉他设备的 auth/module 定义。
// 合并口径：auths/modules 两顶层映射按键取并集，同名以本次生成为准（凭据轮换、
// module 定义变更靠同名覆盖生效）；其余顶层键沿用现场文件。未被引用的定义是惰
// 性的（没人问就没人用），多留无害——故不分 full_scope，一律并集合并；真正清
// 除已撤设备定义的工作另案（显式清理），不在下发链上靠“缺失即删”猜。

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// isSnmpYmlFile 本次下发目标是否为 snmp-exporter 的 snmp.yml 正文。
func isSnmpYmlFile(plan *model.DispatchTargetPlan, sl *model.DispatchSlice) bool {
	return plan.ComponentKey == "snmp-exporter" && path.Base(sl.FilePath) == "snmp.yml"
}

func yamlMapValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func yamlMapSet(m *yaml.Node, key string, val *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = val
			return
		}
	}
	k := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
	m.Content = append(m.Content, k, val)
}

// mergeSnmpYml 合并两份 snmp.yml：generated 的 auths/modules 按键并入 existing，
// 同名覆盖；其余顶层键沿用 existing。任一侧解不出 YAML 映射＝报错拒绝合并。
func mergeSnmpYml(existing, generated string) (string, error) {
	if strings.TrimSpace(existing) == "" {
		return generated, nil
	}
	var exDoc, genDoc yaml.Node
	if err := yaml.Unmarshal([]byte(existing), &exDoc); err != nil {
		return "", fmt.Errorf("现场 snmp.yml 解不出 YAML: %w", err)
	}
	if err := yaml.Unmarshal([]byte(generated), &genDoc); err != nil {
		return "", fmt.Errorf("本次生成 snmp.yml 解不出 YAML: %w", err)
	}
	if len(exDoc.Content) == 0 || exDoc.Content[0].Kind != yaml.MappingNode {
		return "", fmt.Errorf("现场 snmp.yml 顶层不是映射，拒绝合并")
	}
	if len(genDoc.Content) == 0 || genDoc.Content[0].Kind != yaml.MappingNode {
		return "", fmt.Errorf("本次生成 snmp.yml 顶层不是映射，拒绝合并")
	}
	exRoot, genRoot := exDoc.Content[0], genDoc.Content[0]
	for _, section := range []string{"auths", "modules"} {
		genSec := yamlMapValue(genRoot, section)
		if genSec == nil || genSec.Kind != yaml.MappingNode {
			continue
		}
		exSec := yamlMapValue(exRoot, section)
		if exSec == nil {
			// 现场缺该节：整节搬入（键节点须新建，复用生成侧的键节点会共享同一指针——
			// 本函数内两份文档同进程只用一次，直接复用无碍，但为稳妥仍深拷值节点）。
			exSec = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			yamlMapSet(exRoot, section, exSec)
		}
		if exSec.Kind != yaml.MappingNode {
			return "", fmt.Errorf("现场 snmp.yml 的 %s 节不是映射，拒绝合并", section)
		}
		for i := 0; i+1 < len(genSec.Content); i += 2 {
			yamlMapSet(exSec, genSec.Content[i].Value, genSec.Content[i+1])
		}
	}
	var b strings.Builder
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(&exDoc); err != nil {
		return "", fmt.Errorf("合并后 snmp.yml 重编码失败: %w", err)
	}
	_ = enc.Close()
	return b.String(), nil
}

// mergeSnmpYmlOntoRemote 下发前读目标机现有 snmp.yml、与本次生成内容合并。
// 现场无此文件（首次下发）直接返回生成内容。
func (e *Engine) mergeSnmpYmlOntoRemote(ctx context.Context, ch sshx.Channel, sl *model.DispatchSlice, generated string) (string, error) {
	ex, err := ch.Run(ctx, "/usr/bin/test -f "+sl.FilePath, sshx.RunOpts{Timeout: 5 * time.Second})
	if err != nil && (ex == nil || ex.ExitCode == 0) {
		return "", fmt.Errorf("合并前现场文件存在性探测失败: %w", err)
	}
	if ex == nil || ex.ExitCode != 0 {
		return generated, nil // 首次下发，无旧文件可合并
	}
	existing, ferr := ch.FetchFile(ctx, sl.FilePath, 4<<20)
	if ferr != nil {
		return "", fmt.Errorf("合并前现场配置拉取失败: %w", ferr)
	}
	merged, merr := mergeSnmpYml(string(existing), generated)
	if merr != nil {
		return "", merr
	}
	return merged, nil
}
