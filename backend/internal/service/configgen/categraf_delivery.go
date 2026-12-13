// categraf_delivery.go —— categraf SNMP 插件配置送达路径共享件（，2026-11-29）：
//
// external_generation_target 载体（0006 定版：instance_id 必空、file_path 全局定位）的版本
// 有两条平台正路把生成产物送达 categraf 实例：
//
//	① dispatch 下发链（config_update 订单）：归属解析=版本 artifact.anchor_instance_id
//	   （ 生成链落库的锚实例，即生成入参的 collector 实例）——有锚版本以下发目的地=
//	   该实例、落盘=插件主机路径（下方派生）、生效=restart（插件配置启动期加载，重启后
//	   local 提供方读取）；无锚版本（生成时无 collector 实例入参）仍被 no_instance_target
//	   拦截（TASK 验收 4 闸不拆）。
//	② docker 安装单随单送达（与 config.toml 同单）：存在该实例锚定的已生成版本时，
//	   建单时点自动携入 PluginConfigCarry（model/deploy.go）——部署期落盘主机路径＋
//	   compose 目录挂载进容器 conf 目录。
//
// 两路共用本文件派生落盘/挂载路径与归属读取，禁两套口径。
package configgen

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"
)

// CategrafConfContainerRoot categraf 容器内配置根（镜像 -configs 目录——dockerTemplates
// categraf 条目 2026-11-26 专线实拉 inspect 定版：entrypoint.sh exec categraf
// -configs=/etc/categraf/conf；插件配置 conf/<input.*>/ 落此目录即被加载）。
const CategrafConfContainerRoot = "/etc/categraf/conf"

// categrafConfRegisteredPrefix external 载体登记路径的配置根前缀（0006 登记口径
// "conf/input.snmp/snmp.toml"——首段即容器内配置根名 conf）。
const categrafConfRegisteredPrefix = "conf/"

// CategrafPluginRelOf external 载体登记路径 → 插件相对路径（配置根内路径）：去首段 conf/
// 前缀（无前缀原样返回——两种登记拼法归一到同一插件相对路径）。纯配置根名（"conf"）与
// 空路径=不可派生，返回空串（调用方拒——禁把配置根本身当插件文件挂载）。
func CategrafPluginRelOf(registeredPath string) string {
	p := strings.TrimPrefix(strings.Trim(path.Clean("/"+registeredPath), "/"), categrafConfRegisteredPrefix)
	// 绝对登记路径归一：/opt/.../etc/categraf/config/input.snmp/snmp.toml → input.snmp/snmp.toml
	// （单930实锤：绝对路径被当相对路径双拼落错位）。取最后一个 input. 段起。
	if idx := strings.LastIndex(p, "/input."); idx >= 0 {
		p = p[idx+1:]
	}
	if p == "" || p == "." || p == "conf" {
		return ""
	}
	return p
}

// CategrafPluginHostPath 主机侧落盘路径：<deploy_root>/etc/categraf/<插件相对路径>
// （与 docker 通道 config.toml 落盘 <deploy_root>/etc/categraf/config 同根 etc/categraf/）。
// 容器侧经 compose 目录挂载映射到 /etc/categraf/conf/<插件相对路径>（加载口径一致）。
func CategrafPluginHostPath(deployRoot, registeredPath string) string {
	rel := CategrafPluginRelOf(registeredPath)
	if rel == "" {
		return ""
	}
	return fmt.Sprintf("%s/etc/categraf/%s", deployRoot, rel)
}

// CategrafPluginContainerPath 容器侧路径：/etc/categraf/conf/<插件相对路径>（加载口径）。
func CategrafPluginContainerPath(registeredPath string) string {
	rel := CategrafPluginRelOf(registeredPath)
	if rel == "" {
		return ""
	}
	return CategrafConfContainerRoot + "/" + rel
}

// CategrafPluginMountDirVolume compose 挂载串（目录挂载，ro）：主机插件目录:容器插件目录:ro。
// 目录挂载纪律（不用单文件挂载）：落盘走临时文件+原子改名——rename 换 inode，单文件 bind
// mount 钉死旧 inode，容器重启也看不到新内容；目录挂载同目录内改名即时可见。
// CategrafPluginContainerDir 容器侧挂载目录：容器文件路径的父目录
// （/etc/categraf/conf/<插件目录>）。随单携入的 ContainerDir 唯一派生口——
// （2026-11-29）：api 层曾直填 CategrafPluginContainerPath（文件路径），
// compose 挂载目标因此多出文件名一段、目录挂载失效，执行段活证后收敛到此。
func CategrafPluginContainerDir(registeredPath string) string {
	p := CategrafPluginContainerPath(registeredPath)
	if p == "" {
		return ""
	}
	return path.Dir(p)
}

func CategrafPluginMountDirVolume(hostPath, registeredPath string) string {
	container := CategrafPluginContainerPath(registeredPath)
	if hostPath == "" || container == "" {
		return ""
	}
	return fmt.Sprintf("%s:%s:ro", path.Dir(hostPath), path.Dir(container))
}

// VersionAnchorInstanceID 版本 artifact 的生成锚实例 id（ 起 categraf 生成落
// anchor_instance_id 留痕；无该字段/旧版本/不可解析=0——锚不可证）。
func VersionAnchorInstanceID(art json.RawMessage) int64 {
	if len(art) == 0 {
		return 0
	}
	var a struct {
		AnchorInstanceID int64 `json:"anchor_instance_id"`
	}
	if json.Unmarshal(art, &a) == nil {
		return a.AnchorInstanceID
	}
	return 0
}

// VersionCategrafAttribution 版本 artifact 归属面读取（ 送达解析事实源：
// 生成锚实例 + credential_bearing 落盘权限判定）。
func VersionCategrafAttribution(art json.RawMessage) (anchorInstanceID int64, credentialBearing bool) {
	if len(art) == 0 {
		return 0, false
	}
	var a struct {
		AnchorInstanceID  int64 `json:"anchor_instance_id"`
		CredentialBearing bool  `json:"credential_bearing"`
	}
	if json.Unmarshal(art, &a) == nil {
		return a.AnchorInstanceID, a.CredentialBearing
	}
	return 0, false
}
