package deploy

// categraf_mibs.go —— 缺陷 36 修复（2026-11-29）：categraf 部署供给标准 MIB 集。
//
// 缺陷：flashcatcloud/categraf 镜像 /usr/share/snmp/mibs 仅 LM-SENSORS-MIB 与
// NET-SNMP-AGENT-MIB 两件，input.snmp 引用的标准模块（IF-MIB 等）无处解析，
// 真容器内 input.snmp 初始化必败（宿主机挂全套 MIB 的 -test 实验台则全过——
// 507 复验实证）。平台部署通道此前无任何 MIB 供给。
//
// 修复：后端内嵌 net-snmp 发行标准 MIB 集（snmpmibs/，68 件，与发行版
// /usr/share/snmp/mibs 同源），部署/下发 categraf 时逐件落盘到主机
// <deploy_root>/etc/categraf/mibs/，compose 目录挂载到容器
// /root/.snmp/mibs:ro（categraf/gosmi 检索路径首位）。落盘幂等（同内容覆盖），
// 安装与配置下发两路都供给——存量实例经任一路径刷新即得。
//
// 残余口径（复审包登记）：发行集不含 ENTITY-MIB 等少数模块，引用这类模块的
// categraf 配置仍需平台 MIB 库补供——平台库当前亦无此件，属独立缺口。

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"sort"

	"mibui-fusion/backend/internal/sshx"
)

//go:embed snmpmibs
var snmpMIBAssets embed.FS

// CategrafMIBHostDir categraf MIB 供给目录（主机侧）。
func CategrafMIBHostDir(deployRoot string) string {
	return path.Join(deployRoot, "etc", "categraf", "mibs")
}

// categrafMIBMount categraf compose 的 MIB 挂载串（目录挂载 ro——同目录内
// 落盘原子改名即时可见，口径同插件配置目录挂载纪律）。
func categrafMIBMount(deployRoot string) string {
	return CategrafMIBHostDir(deployRoot) + ":/root/.snmp/mibs:ro"
}

// StandardSNMPMIBFiles 内嵌标准 MIB 集（文件名 → 内容），测试与投递共用。
func StandardSNMPMIBFiles() (map[string][]byte, error) {
	out := map[string][]byte{}
	err := fs.WalkDir(snmpMIBAssets, "snmpmibs", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		b, rerr := snmpMIBAssets.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		out[path.Base(p)] = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("内嵌标准 MIB 集为空（snmpmibs 资产缺失）")
	}
	return out, nil
}

// ensureCategrafMIBs 把内嵌标准 MIB 集逐件落盘到主机 MIB 目录（0644）。
// 返回落盘件数；任一件失败即上抛（禁半供给冒充完成）。
func (e *Engine) ensureCategrafMIBs(ctx context.Context, ch sshx.Channel) (int, error) {
	files, err := StandardSNMPMIBFiles()
	if err != nil {
		return 0, err
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	dir := CategrafMIBHostDir(e.cfg.DeployRoot)
	for _, n := range names {
		if err := ch.PutFile(ctx, dir+"/"+n, files[n], 0o644); err != nil {
			return 0, fmt.Errorf("MIB 文件 %s 落盘失败: %w", n, err)
		}
	}
	return len(names), nil
}
