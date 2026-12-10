// sudo_whitelist.go —— sudo 命令级白名单（SPEC 10.4.2：白名单按部署动作逐项列命令，
// 禁 `ALL=(ALL) ALL`；SSH 与 Agent 两通道共用同一份定义，不许任一通道另开更宽的）。
//
// 白名单形态：精确前缀匹配（命令首 token + 参数前缀），与目标机 /etc/sudoers.d 上的
// 授权行同源维护（本机靶机授权行见 PROGRESS WP-04 T6 登记）。任何不在表内的命令提权请求
// 一律拒绝——拒绝发生在平台侧（发出前），目标机 sudoers 是第二道闸。
package sshx

import (
	"fmt"
	"strings"
)

// SudoEntry 单条白名单：Cmd=绝对路径命令；Args=允许的参数模式（每个元素为参数前缀；
// 空 Args=只许裸命令；元素 "mibui-*" 形态按前缀通配尾段）。
type SudoEntry struct {
	Cmd  string
	Args []string
}

// SudoWhitelist 部署动作白名单（一份定义；014.1 禁自由 shell 的命令面同源）。
type SudoWhitelist struct {
	entries []SudoEntry
}

// NewSudoWhitelist 构建白名单（引擎装配时注入，禁在通道层散写）。
func NewSudoWhitelist(entries ...SudoEntry) *SudoWhitelist {
	return &SudoWhitelist{entries: entries}
}

// With 追加表项返回新白名单（原表不可变——生命周期线在引擎装配期按 DeployRoot 注入
// 清场 rm 前缀项；通道层不散写）。
func (w *SudoWhitelist) With(entries ...SudoEntry) *SudoWhitelist {
	merged := make([]SudoEntry, 0, len(w.entries)+len(entries))
	merged = append(merged, w.entries...)
	merged = append(merged, entries...)
	return &SudoWhitelist{entries: merged}
}

// Check 校验命令是否在白名单内；返回提权形态的完整命令行。
// 校验规则：命令须绝对路径且与表项精确一致；参数逐一前缀匹配（参数个数不得超出表项）。
func (w *SudoWhitelist) Check(cmd string) (string, error) {
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return "", fmt.Errorf("sudo 白名单拒绝：空命令")
	}
	if !strings.HasPrefix(fields[0], "/") {
		return "", fmt.Errorf("sudo 白名单拒绝：命令须为绝对路径（实得 %s）", fields[0])
	}
	for _, e := range w.entries {
		if e.Cmd != fields[0] {
			continue
		}
		args := fields[1:]
		if len(args) > len(e.Args) {
			continue // 参数超出表项声明
		}
		ok := true
		for i, a := range args {
			if !argMatch(e.Args[i], a) {
				ok = false
				break
			}
		}
		if ok {
			return cmd, nil
		}
	}
	return "", fmt.Errorf("sudo 白名单拒绝：%s（10.4.2 命令级白名单，禁 ALL）", cmd)
}

// argMatch 参数匹配：表项以 * 结尾按前缀通配，否则精确一致。
func argMatch(pattern, arg string) bool {
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(arg, strings.TrimSuffix(pattern, "*"))
	}
	return pattern == arg
}
