package deploy

// reader_gid.go —— 配置文件读者组权限适配（telegraf 写盘 0600 缺陷的平台修复）。
//
// 缺陷实锤（订单 567，2026-12-05）：telegraf 官方镜像 entrypoint 以 root 起、读配置
// 前降权到 telegraf 用户（uid/gid 999）；平台落盘对凭据承载内容一律 0600（属主
// mibdeploy），容器进程读不到配置、重启循环，而 restart 型终判只看容器 Running
// 判过——配置从 install 期起从未真正生效。修复口径：模板声明 configReaderGID 的
// 组件，落盘链在 mode==0600 后补 sudo chgrp <gid> + chmod 0640——属主仍为部署
// 账号（平台回读/对账/回滚不受影响），组读放行给镜像运行用户；明文凭据不因此
// 暴露给组外任何人（0640 + 指定组）。mode==0644 本就可读、不动。
//
// sudo 白名单两侧同批：平台侧 readerGIDWhitelist（本文件，引擎装配期注入）＋
// 目标机 /etc/sudoers.d/mibui-testbed 授权行（chgrp <gid> 与 chmod 0640 各一条，
// 路径限定 <deploy_root>/etc/*）。

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"mibui-fusion/backend/internal/sshx"
)

// readerGIDWhitelist 读者组适配白名单装配（与 lifecycleWhitelist 同法）：组 ID
// 逐个来自模板登记（configReaderGID 去重），路径限定部署根 etc/ 前缀；chmod
// 只许 0640 一种形态。与目标机 sudoers 授权行同源，扩项须两处同批改。
func readerGIDWhitelist(wl *sshx.SudoWhitelist, deployRoot string) *sshx.SudoWhitelist {
	if wl == nil || deployRoot == "" {
		return wl
	}
	gids := map[int]bool{}
	for _, tpl := range dockerTemplates {
		if tpl.configReaderGID != 0 {
			gids[tpl.configReaderGID] = true
		}
	}
	sorted := make([]int, 0, len(gids))
	for g := range gids {
		sorted = append(sorted, g)
	}
	sort.Ints(sorted)
	entries := make([]sshx.SudoEntry, 0, len(sorted)+1)
	for _, g := range sorted {
		entries = append(entries, sshx.SudoEntry{Cmd: "/usr/bin/chgrp", Args: []string{fmt.Sprint(g), deployRoot + "/etc/*"}})
	}
	entries = append(entries, sshx.SudoEntry{Cmd: "/usr/bin/chmod", Args: []string{"0640", deployRoot + "/etc/*"}})
	return wl.With(entries...)
}

// applyConfigReaderGID 落盘后读者组适配：模板声明 configReaderGID 且本次落盘
// mode==0600 时补 chgrp+chmod 0640，返回留痕 detail（未适配返回 nil）。失败
// 显形报错——落一份进程读不到的配置比不落更糟（订单 567 教训：静默落地+
// 终判假绿）。目标机 sudoers 未同批扩项时 sudo -n 会非零退出、错误原文回显。
func (e *Engine) applyConfigReaderGID(ctx context.Context, ch sshx.Channel, componentKey, filePath string, mode uint32) (map[string]any, error) {
	tpl, ok := dockerTemplates[componentKey]
	if !ok || tpl.configReaderGID == 0 || mode != 0o600 {
		return nil, nil
	}
	gid := tpl.configReaderGID
	r, err := ch.Run(ctx, fmt.Sprintf("/usr/bin/chgrp %d %s", gid, filePath), sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 15 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("配置读者组适配失败（chgrp %d %s）: %w", gid, filePath, err)
	}
	if r.ExitCode != 0 {
		return nil, fmt.Errorf("配置读者组适配失败（chgrp %d %s 非零退出 %d）: %s", gid, filePath, r.ExitCode, strings.TrimSpace(r.Stderr))
	}
	r, err = ch.Run(ctx, "/usr/bin/chmod 0640 "+filePath, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 15 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("配置读者组适配失败（chmod 0640 %s）: %w", filePath, err)
	}
	if r.ExitCode != 0 {
		return nil, fmt.Errorf("配置读者组适配失败（chmod 0640 %s 非零退出 %d）: %s", filePath, r.ExitCode, strings.TrimSpace(r.Stderr))
	}
	return map[string]any{"reader_gid": gid, "mode_after": "0640",
		"note": "模板声明 configReaderGID：0600 落盘后 chgrp 读者组 + chmod 0640（属主仍为部署账号；组读放行给镜像降权用户，组外不可读）"}, nil
}
