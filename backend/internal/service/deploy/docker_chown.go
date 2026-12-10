package deploy

import (
	"sort"

	"mibui-fusion/backend/internal/sshx"
)

// docker_chown.go —— docker 数据目录属主对齐（compose up 前 chown 到模板 user）的
// sudo 白名单装配。背景实证（2026-12-06，订单 607）：chown 此前以 SSH 用户身份
// 裸跑——root 通道主机没事，mibdeploy 通道主机（Rocky）必 EPERM，凡模板声明
// user 的 docker 组件（prometheus 65534、VM/grafana 1000 等）在 sudo 闸主机上
// 全部装不上。修法与 readerGIDWhitelist 同构：user 逐个来自模板登记、路径限定
// 部署根 data/+var/ 前缀，平台侧第一道闸收紧；目标机 sudoers 同批扩项留痕。

// dockerChownWhitelist 按 dockerTemplates 的全部模板 user 生成 chown 条目。
func dockerChownWhitelist(wl *sshx.SudoWhitelist, deployRoot string) *sshx.SudoWhitelist {
	if wl == nil || deployRoot == "" {
		return wl
	}
	users := map[string]bool{}
	for _, tpl := range dockerTemplates {
		if tpl.user != "" {
			users[tpl.user] = true
		}
	}
	sorted := make([]string, 0, len(users))
	for u := range users {
		sorted = append(sorted, u)
	}
	sort.Strings(sorted)
	entries := make([]sshx.SudoEntry, 0, len(sorted))
	for _, u := range sorted {
		entries = append(entries, sshx.SudoEntry{Cmd: "/bin/chown", Args: []string{"-R", u, deployRoot + "/data/*", deployRoot + "/var/*"}})
	}
	return wl.With(entries...)
}
