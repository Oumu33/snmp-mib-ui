// lifecycle_exec.go —— 升级/卸载执行段（生命周期线 2026-11-01 返工书 4；同一引擎同一状态机，
// 步骤实现按 stage 分派——SPEC 10.3 禁第二套执行体系）：
//
//	upgrade：binary_backup（旧版二进制备份=恢复锚点）→ service_stop（停旧）→ binary_swap（投递
//	新版+哈希对账）→ start（进程在）→ health_probe（探活过）→ data_plane_sample（数据面按组件
//	性质抽验）；任一换制后步骤判败 → 引擎内恢复旧版（回拷锚点+哈希对账+重起，不经回滚端点）。
//	uninstall：service_stop（停服）→ unit_remove（disable+删 mibui-*.service+daemon-reload）→
//	file_clean（删平台托管目录；数据目录默认保留，purge_data 才删）。
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// lifecycleUnitName systemd 通道单元名（mibui-<key>.service）。
func lifecycleUnitName(key string) string { return "mibui-" + key + ".service" }

// stepBinaryBackup upgrade 恢复锚点：旧版二进制备份（cp -p 保权限）+ 新旧哈希留痕。
// 旧版二进制缺失=无恢复锚点——拒绝盲升级（判败将无法自动恢复，现场保留待人工）。
func (e *Engine) stepBinaryBackup(ctx context.Context, ch sshx.Channel, hr *model.HostRun, s *model.OrderStep) (json.RawMessage, error) {
	bin := fmt.Sprintf("%s/bin/%s/component-binary", e.cfg.DeployRoot, s.ComponentKey)
	prev := bin + ".prev"
	ex, err := ch.Run(ctx, "/usr/bin/test -f "+bin, sshx.RunOpts{Timeout: 5 * time.Second})
	// sshx.Run 非零退出回传 (result, err) 双值：非零退出=旧版二进制不在场；result 为 nil 才是通道级失败。
	// 原实现先判 err，「缺失拒盲升级」分支不可达（报错文本错位为通道故障）——存在性探测同款缺陷即修。
	if err != nil && (ex == nil || ex.ExitCode == 0) {
		return nil, fmt.Errorf("旧版二进制存在性探测失败: %w", err)
	}
	if ex == nil || ex.ExitCode != 0 {
		return nil, fmt.Errorf("旧版二进制缺失（%s）——升级无恢复锚点，拒绝盲升级（先核查现场或走 install）", bin)
	}
	oldHash, err := ch.RemoteHash(ctx, bin)
	if err != nil {
		return nil, fmt.Errorf("旧版二进制哈希读取失败: %w", err)
	}
	if oldHash == "" {
		return nil, fmt.Errorf("旧版二进制哈希为空——恢复锚点不可用，拒绝盲升级")
	}
	r, err := ch.Run(ctx, "/bin/cp -p "+bin+" "+prev, sshx.RunOpts{Timeout: 30 * time.Second})
	if err != nil || r.ExitCode != 0 {
		return nil, fmt.Errorf("旧版二进制备份失败: %s", runErrText(err))
	}
	bakHash, err := ch.RemoteHash(ctx, prev)
	if err != nil {
		return nil, fmt.Errorf("备份哈希对账失败: %w", err)
	}
	if bakHash != oldHash {
		return nil, fmt.Errorf("备份哈希与源不符（%s ≠ %s）——锚点不可信，拒绝继续升级", bakHash, oldHash)
	}
	return mustJSON(map[string]any{
		"backup_path": prev, "old_sha256": oldHash, "backup_sha256": bakHash,
		"note": "恢复锚点落位（旧版二进制 cp -p 备份+哈希对账；判败恢复源——引擎内恢复，不经回滚端点）",
	}), nil
}

// nightingaleCompanionDown 夜莺 systemd 伴生模式退役：伴生 MySQL/Redis compose 整组 down
// （compose 文件在场才执行；外接库模式无此文件、零动作）。
func (e *Engine) nightingaleCompanionDown(ctx context.Context, ch sshx.Channel, s *model.OrderStep) {
	if s.ComponentKey != "nightingale" {
		return
	}
	composePath := e.composeFilePath(s.ComponentKey)
	ex, err := ch.Run(ctx, "/usr/bin/test -f "+composePath, sshx.RunOpts{Timeout: 5 * time.Second})
	if err != nil || ex == nil || ex.ExitCode != 0 {
		return
	}
	_, _ = ch.Run(ctx, "/usr/bin/docker compose -p mibui-nightingale -f "+composePath+" down", sshx.RunOpts{Timeout: dockerComposeTimeout})
}

// stepServiceStop 停旧版（upgrade=service_stop_old / uninstall=service_stop 共用）：
// is-active 先读（未在跑=如实注记不冒充执行了 stop）→ 在跑才 sudo stop → is-active 复核非 active。
func (e *Engine) stepServiceStop(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, s *model.OrderStep) (json.RawMessage, error) {
	unit := lifecycleUnitName(PlanSlug(plan, s.ComponentKey))
	ar, err := ch.Run(ctx, "/usr/bin/systemctl is-active "+unit, sshx.RunOpts{Timeout: 10 * time.Second})
	if ar == nil {
		return nil, fmt.Errorf("is-active 执行失败: %s", runErrText(err))
	}
	was := trim(ar.Stdout)
	if was == "active" {
		r, err := ch.Run(ctx, "/usr/bin/systemctl stop "+unit, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 30 * time.Second})
		if err != nil {
			return nil, fmt.Errorf("停止执行失败: %w", err)
		}
		if r.ExitCode != 0 {
			jr, _ := ch.Run(ctx, "/usr/bin/journalctl -u "+unit+" -n 10 --no-pager -o cat", sshx.RunOpts{})
			logs := ""
			if jr != nil && jr.ExitCode == 0 {
				logs = jr.Stdout
			}
			return mustJSON(map[string]string{"unit": unit, "journal_tail": logs}),
				fmt.Errorf("systemctl stop 非零退出 %d", r.ExitCode)
		}
		after, _ := ch.Run(ctx, "/usr/bin/systemctl is-active "+unit, sshx.RunOpts{Timeout: 10 * time.Second})
		if after != nil && trim(after.Stdout) == "active" {
			return mustJSON(map[string]string{"unit": unit, "was_active": "active", "is_active": "active"}),
				fmt.Errorf("stop 后 is-active 仍 active——停旧未达成")
		}
		e.nightingaleCompanionDown(ctx, ch, s)
		return mustJSON(map[string]any{"unit": unit, "was_active": "active", "is_active": "inactive",
			"note": "旧版已停（is-active 复核非 active；sudo 白名单内 systemctl stop）"}), nil
	}
	e.nightingaleCompanionDown(ctx, ch, s)
	return mustJSON(map[string]any{"unit": unit, "was_active": was, "is_active": was,
		"note": "服务未在跑（is-active=" + was + "）——如实注记，不冒充执行了 stop；按停旧达成继续"}), nil
}

// stepUnitRemove 卸载单元（uninstall）：单元文件在场才 disable+rm（sudo 白名单内），
// daemon-reload 恒做（系统收编删除）；单元缺席=如实注记（托管目录仍清）。
func (e *Engine) stepUnitRemove(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, s *model.OrderStep) (json.RawMessage, error) {
	unit := lifecycleUnitName(PlanSlug(plan, s.ComponentKey))
	unitPath := "/etc/systemd/system/" + unit
	ex, err := ch.Run(ctx, "/usr/bin/test -f "+unitPath, sshx.RunOpts{Timeout: 5 * time.Second})
	// sshx.Run 非零退出回传 (result, err) 双值：非零退出=单元不在场（缺席路径=合法对账态，继续清托管目录）；
	// result 为 nil 才是通道级失败。原实现先判 err，「单元缺席如实注记」分支不可达（缺席会误判整单失败）
	// ——存在性探测同款缺陷即修。
	if err != nil && (ex == nil || ex.ExitCode == 0) {
		return nil, fmt.Errorf("单元文件存在性探测失败: %w", err)
	}
	disabled, removed := false, false
	if ex != nil && ex.ExitCode == 0 {
		r, err := ch.Run(ctx, "/usr/bin/systemctl disable "+unit, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 30 * time.Second})
		if err != nil {
			return nil, fmt.Errorf("disable 执行失败: %w", err)
		}
		if r.ExitCode != 0 {
			return nil, fmt.Errorf("systemctl disable 非零退出 %d", r.ExitCode)
		}
		disabled = true
		r, err = ch.Run(ctx, "/usr/bin/rm -f "+unitPath, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 15 * time.Second})
		if err != nil {
			return nil, fmt.Errorf("单元文件删除失败: %w", err)
		}
		if r.ExitCode != 0 {
			return nil, fmt.Errorf("rm 单元文件非零退出 %d", r.ExitCode)
		}
		removed = true
	} else {
		log.Printf("[deploy] 组件 %s 单元文件缺席（%s）——如实注记，跳过 disable/rm", s.ComponentKey, unitPath)
	}
	r, err := ch.Run(ctx, "/usr/bin/systemctl daemon-reload", sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 30 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("daemon-reload 执行失败: %w", err)
	}
	if r.ExitCode != 0 {
		return nil, fmt.Errorf("systemctl daemon-reload 非零退出 %d", r.ExitCode)
	}
	return mustJSON(map[string]any{
		"unit": unit, "unit_path": unitPath, "disabled": disabled, "removed": removed, "reloaded": true,
		"note": "disable+删单元+daemon-reload 完成（sudo 白名单内；单元缺席路径如实注记）",
	}), nil
}

// lifecycleManagedDirs 平台托管目录（卸载恒删）与数据目录（默认保留，purge_data 才删）。
// 口径随单明示（plan.Notes 同文）：托管=<deploy_root>/{bin,etc}/<key>；数据=<deploy_root>/{data,var}/<key>。
func lifecycleManagedDirs(deployRoot, key string) []string {
	return []string{deployRoot + "/bin/" + key, deployRoot + "/etc/" + key}
}

func lifecycleDataDirs(deployRoot, key string) []string {
	return []string{deployRoot + "/data/" + key, deployRoot + "/var/" + key}
}

// stepFileClean 清场（uninstall）：托管目录恒删（sudo 白名单内 deploy-root 前缀限定）；
// 数据目录按 purge_data 口径（默认保留并随单明示；删除路径逐条留痕）。
// 件4：连数据一并清（purge_data=true）真删后另落审计 deploy_uninstall_purge_data，逐条写明删掉的数据目录。
func (e *Engine) stepFileClean(ctx context.Context, ch sshx.Channel, o *model.DeployOrder, plan *model.OrderTargetPlan, s *model.OrderStep) (json.RawMessage, error) {
	removed := []string{}
	for _, dir := range lifecycleManagedDirs(e.cfg.DeployRoot, PlanSlug(plan, s.ComponentKey)) {
		r, err := ch.Run(ctx, "/usr/bin/rm -rf "+dir, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 60 * time.Second})
		if err != nil {
			return nil, fmt.Errorf("托管目录删除失败（%s）: %w", dir, err)
		}
		if r.ExitCode != 0 {
			return nil, fmt.Errorf("rm -rf %s 非零退出 %d（属主/占用类失败现场保留待人工）", dir, r.ExitCode)
		}
		removed = append(removed, dir)
	}
	dataState := map[string]any{}
	if plan.PurgeData {
		purged := []string{}
		for _, dir := range lifecycleDataDirs(e.cfg.DeployRoot, PlanSlug(plan, s.ComponentKey)) {
			r, err := ch.Run(ctx, "/usr/bin/rm -rf "+dir, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 60 * time.Second})
			if err != nil {
				return nil, fmt.Errorf("数据目录删除失败（%s）: %w", dir, err)
			}
			if r.ExitCode != 0 {
				return nil, fmt.Errorf("rm -rf %s 非零退出 %d（数据目录删除失败，现场保留）", dir, r.ExitCode)
			}
			purged = append(purged, dir)
		}
		dataState["purged"] = purged
		dataState["note"] = "连数据一并清（purge_data=true；删除不可逆）"
		if o != nil {
			_ = e.db.AppendAudit(repo.AuditEntry{
				ActorID: o.CreatedBy, ActorName: e.orderActor(o).Name, Action: AuditActionUninstallPurgeData,
				TargetType: model.AuditTargetDeployOrder, TargetID: fmt.Sprintf("%d", o.ID),
				Detail: mustJSON(map[string]any{
					"order_id": o.ID, "host_ids": plan.HostIDs, "component_key": s.ComponentKey, "purged_dirs": purged,
					"note": "卸载下线：按建单时的二次确认连数据目录一并删除（不可逆）",
				}),
			})
		}
	} else {
		dataState["kept"] = lifecycleDataDirs(e.cfg.DeployRoot, PlanSlug(plan, s.ComponentKey))
		dataState["note"] = "数据目录默认保留（purge_data=false；重装后数据仍在；需删除请再下卸载单并勾选连数据一并清）"
	}
	return mustJSON(map[string]any{
		"removed": removed, "data": dataState,
		"note": "平台托管目录已清（bin|etc；sudo 白名单内 deploy-root 前缀限定）；数据目录口径见 data 字段",
	}), nil
}

// stepDataPlaneSample upgrade 三步终判第三步：数据面按组件性质抽验。
//   - http 组件（登记 http 端口）：GET /metrics 要求 200 且响应体非空（样本存在性；字节量留痕）；
//   - process 组件（无 http 端口）：注册 TCP 端口逐个在听（ss 实测；收发位在场）；
//   - 两者皆缺：如实跳过（无抽验依据，不冒充验证）。
func (e *Engine) stepDataPlaneSample(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, s *model.OrderStep) (json.RawMessage, bool, error) {
	comp, ok := plan.Components[s.ComponentKey]
	if !ok {
		return nil, false, fmt.Errorf("组件 %s 未在计划解析结果中", s.ComponentKey)
	}
	if comp.HealthProbe.Type != "process" {
		if port := selectHealthProbePort(comp.Ports); port > 0 {
			r, err := ch.Run(ctx, fmt.Sprintf("/usr/bin/curl -fsS -m 5 http://127.0.0.1:%d/metrics", port), sshx.RunOpts{Timeout: 10 * time.Second, MaxOutputKB: 64})
			if r == nil {
				return nil, false, fmt.Errorf("采集数据抽验执行失败: %w", err)
			}
			if r.ExitCode != 0 || trim(r.Stdout) == "" {
				return mustJSON(map[string]any{"basis": "http /metrics 样本存在性", "http_port": port, "exit": r.ExitCode}),
					false, fmt.Errorf("采集数据抽验未过（exit=%d，样本体空=%v）——终判第三步判败", r.ExitCode, trim(r.Stdout) == "")
			}
			return mustJSON(map[string]any{
				"basis": "http /metrics 样本存在性（按组件性质抽验：http 组件拉样本）", "http_port": port,
				"bytes": len(r.Stdout), "note": "采集数据抽验通过（样本体非空；字节量留痕，内容不入回执）",
			}), false, nil
		}
	}
	// process 组件（或无 http 端口回落）：注册 TCP 端口在听抽验
	var tcpPorts []int
	for _, pe := range comp.Ports {
		if pe.Protocol != "udp" && pe.Port > 0 {
			tcpPorts = append(tcpPorts, pe.Port)
		}
	}
	if len(tcpPorts) == 0 {
		return mustJSON(map[string]string{
			"basis": "采集数据抽验（按组件性质）",
			"note":  "组件无 http 端口且无 TCP 端口登记——无抽验依据，如实跳过（进程级/探活级已由前两步承载）",
		}), true, nil
	}
	r, err := ch.Run(ctx, `/bin/sh -c "ss -ltn"`, sshx.RunOpts{Timeout: 10 * time.Second})
	if r == nil {
		return nil, false, fmt.Errorf("端口在听抽验执行失败: %w", err)
	}
	listening := parseSSPorts(r.Stdout)
	var missing []int
	for _, p := range tcpPorts {
		if _, ok := listening[p]; !ok {
			missing = append(missing, p)
		}
	}
	if len(missing) > 0 {
		return mustJSON(map[string]any{"basis": "注册 TCP 端口在听", "tcp_ports": tcpPorts, "missing": missing}),
			false, fmt.Errorf("采集数据抽验未过（端口 %v 未在听）——终判第三步判败", missing)
	}
	return mustJSON(map[string]any{
		"basis": "注册 TCP 端口在听（按组件性质抽验：process 组件查收发位）", "tcp_ports": tcpPorts,
		"note": "采集数据抽验通过（注册端口全部在听，ss 实测）",
	}), false, nil
}

// upgradeRestore 判败恢复（引擎内恢复，不经回滚端点——用户红线）：停新版（尽力）→
// 回拷锚点旧版二进制 → 哈希对账 → 重起旧版。恢复自身失败不覆盖原始判败，如实留痕待人工。
// 返回恢复回执（并入失败步骤 Detail）。
func (e *Engine) upgradeRestore(ctx context.Context, ch sshx.Channel, o *model.DeployOrder, plan *model.OrderTargetPlan, hr *model.HostRun, failed *model.OrderStep) json.RawMessage {
	if plan != nil && ChannelFor(plan, failed.ComponentKey) == model.DeployModeDocker {
		return e.upgradeRestoreDocker(ctx, ch, o, plan, hr, failed)
	}
	in := upgradeRestoreInputOf(hr, failed.ComponentKey)
	if in == nil {
		e.auditRestore(o, failed, nil, nil, "无恢复锚点（binary_backup 步骤未成功留档）——不盲恢复，现场保留待人工")
		return mustJSON(map[string]string{
			"restore": "not_attempted", "reason": "无恢复锚点（binary_backup 未成功）——现场保留待人工",
		})
	}
	bin := fmt.Sprintf("%s/bin/%s/component-binary", e.cfg.DeployRoot, in.ComponentKey)
	unit := lifecycleUnitName(in.ComponentKey)
	receipt := map[string]any{"restore": "attempted", "backup_path": in.BackupPath, "old_sha256": in.OldSHA256}
	// ① 停新版（尽力——可能 crash-loop 中）
	if r, err := ch.Run(ctx, "/usr/bin/systemctl stop "+unit, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 30 * time.Second}); err != nil || r.ExitCode != 0 {
		receipt["stop"] = fmt.Sprintf("stop 未干净（exit=%d err=%v）——继续恢复", exitOf(r, err), err)
	} else {
		receipt["stop"] = "新版已停"
	}
	// ② 回拷锚点 + 哈希对账
	r, err := ch.Run(ctx, "/bin/cp -p "+in.BackupPath+" "+bin, sshx.RunOpts{Timeout: 30 * time.Second})
	if err != nil || r.ExitCode != 0 {
		receipt["copyback"] = "失败"
		e.auditRestore(o, failed, in, receipt, "旧版二进制回拷失败（恢复未达成）——现场保留待人工")
		return mustJSON(receipt)
	}
	receipt["copyback"] = "已回拷"
	hash, err := ch.RemoteHash(ctx, bin)
	if err != nil || hash != in.OldSHA256 {
		receipt["hash_check"] = fmt.Sprintf("不符（%s ≠ %s，err=%v）", hash, in.OldSHA256, err)
		e.auditRestore(o, failed, in, receipt, "恢复后哈希对账不符（恢复未达成）——现场保留待人工")
		return mustJSON(receipt)
	}
	receipt["hash_check"] = "一致（旧版逐位回位）"
	// ③ 重起旧版
	r, err = ch.Run(ctx, "/usr/bin/systemctl start "+unit, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 30 * time.Second})
	if err != nil || r.ExitCode != 0 {
		receipt["start"] = fmt.Sprintf("失败（exit=%d err=%v）", exitOf(r, err), err)
		e.auditRestore(o, failed, in, receipt, "旧版重起失败（恢复未达成）——现场保留待人工")
		return mustJSON(receipt)
	}
	ar, _ := ch.Run(ctx, "/usr/bin/systemctl is-active "+unit, sshx.RunOpts{Timeout: 10 * time.Second})
	state := ""
	if ar != nil {
		state = trim(ar.Stdout)
	}
	receipt["start"] = "旧版已起（is-active=" + state + "）"
	e.auditRestore(o, failed, in, receipt, "旧版二进制已恢复并重起（引擎内恢复达成；判败原因见步骤 Error——留痕不经回滚端点）")
	return mustJSON(receipt)
}

// auditRestore 恢复留痕（审计 + 任务事件流——B4 观察面；不冒充通知）。
func (e *Engine) auditRestore(o *model.DeployOrder, failed *model.OrderStep, in *UpgradeRestoreInput, receipt map[string]any, note string) {
	detail := map[string]any{
		"order_id": o.ID, "component_key": failed.ComponentKey, "failed_stage": failed.Stage,
		"note": note,
	}
	if in != nil {
		detail["backup_path"] = in.BackupPath
		detail["old_sha256"] = in.OldSHA256
	}
	if receipt != nil {
		detail["receipt"] = receipt
	}
	_ = e.db.AppendAudit(repo.AuditEntry{
		ActorName: "deploy-engine", Action: "deploy_upgrade_restore",
		TargetType: model.AuditTargetDeployOrder, TargetID: fmt.Sprintf("%d", o.ID),
		Detail: mustJSON(detail),
	})
	e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
		"kind": "upgrade_restore", "component_key": failed.ComponentKey, "failed_stage": failed.Stage,
		"note": note,
	})
	log.Printf("[deploy] 订单 %d 组件 %s 判败恢复: %s", o.ID, failed.ComponentKey, note)
}

// writeBackUpgradeInstances 升级成功回写实例版本（version_id/expected_version=所钉版本）。
func (e *Engine) writeBackUpgradeInstances(plan *model.OrderTargetPlan, hr *model.HostRun) {
	for _, key := range plan.ResolvedKeys {
		pin, pinned := plan.Versions[key]
		comp, ok := plan.Components[key]
		if !pinned || !ok {
			continue
		}
		var err error
		if plan.ClusterBase > 0 && IsClusterComponentKey(key) {
			slug := PlanSlug(plan, key)
			err = e.db.UpdateInstanceVersionForUpgradeScoped(comp.ID, hr.HostID, pin.VersionID, pin.Version,
				"mibui-"+slug, "mibui-"+slug+".service")
		} else {
			err = e.db.UpdateInstanceVersionForUpgrade(comp.ID, hr.HostID, pin.VersionID, pin.Version)
		}
		if err != nil {
			log.Printf("[deploy] 升级实例版本回写失败（组件 %s 主机 %d）: %v", key, hr.HostID, err)
		}
	}
}

// writeBackUninstallInstances 卸载成功实例置态 + 图节点移除（行保留不断 config_targets 归属链；
// 节点+出入边删——拓扑真相=实例不在场）。件4：同处销配置纳管（config_targets 退出标记，历史保留）
// 并落销账审计 deploy_uninstall_writeoff（数据目录保留/删除口径随行写明）。只对该台执行成功的主机调用
// （runOrder 只把 succeeded 主机交进来）——失败台不销账。
func (e *Engine) writeBackUninstallInstances(o *model.DeployOrder, plan *model.OrderTargetPlan, hr *model.HostRun) {
	actor := e.orderActor(o)
	var orderID int64
	if o != nil {
		orderID = o.ID
	}
	for _, key := range plan.ResolvedKeys {
		comp, ok := plan.Components[key]
		if !ok {
			continue
		}
		instID, err := e.db.MarkInstanceUndeployed(comp.ID, hr.HostID)
		if err != nil {
			log.Printf("[deploy] 卸载实例置态失败（组件 %s 主机 %d）: %v", key, hr.HostID, err)
			continue
		}
		if err := e.db.RemoveGraphProjectionForInstance(instID); err != nil {
			log.Printf("[deploy] 卸载图节点移除失败（实例 %d）: %v", instID, err)
		}
		retired, err := e.db.RetireConfigTargetsForInstance(instID, orderID,
			fmt.Sprintf("卸载下线（订单 #%d）", orderID), actor)
		if err != nil {
			log.Printf("[deploy] 卸载配置纳管退出失败（实例 %d）: %v", instID, err)
		}
		dataNote := "数据目录保留（" + strings.Join(lifecycleDataDirs(e.cfg.DeployRoot, key), "、") + "）"
		if plan.PurgeData {
			dataNote = "数据目录已按二次确认删除（" + strings.Join(lifecycleDataDirs(e.cfg.DeployRoot, key), "、") + "）"
		}
		_ = e.db.AppendAudit(repo.AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: AuditActionUninstallWriteoff,
			TargetType: model.AuditTargetDeployOrder, TargetID: fmt.Sprintf("%d", orderID),
			Detail: mustJSON(map[string]any{
				"order_id": orderID, "host_id": hr.HostID, "component_key": key, "instance_id": instID,
				"channel": ChannelFor(plan, key), "purge_data": plan.PurgeData, "data": dataNote,
				"config_targets_retired": retired,
				"note":                   "卸载下线销账：实例置未部署、链路图节点与出入边移除、配置目标退出纳管（历史版本与审计保留）",
			}),
		})
		e.taskEvent(orderID, model.TaskEventLog, map[string]any{
			"kind": "uninstall_writeoff", "component_key": key, "host_id": hr.HostID,
			"config_targets_retired": len(retired), "data": dataNote,
		})
	}
}

// 件4 卸载下线审计动作。
const (
	AuditActionUninstallWriteoff  = "deploy_uninstall_writeoff"
	AuditActionUninstallPurgeData = "deploy_uninstall_purge_data"
)

// composeDirOf docker 通道 compose 文件目录（与 composeFilePath 同根：<deploy_root>/compose/<key>）。
func (e *Engine) composeDirOf(key string) string {
	return e.cfg.DeployRoot + "/compose/" + key
}

// stepServiceStopDocker docker 通道卸载停服（件4）：compose 文件在场 → docker compose down；
// 缺席 → docker rm -f 按容器名兜底（容器本就不在=如实注记）；最后 inspect 复核容器已不在。
// docker 命令以 SSH 用户身份执行（与 compose up 同口径，不进 sudo 白名单）。
func (e *Engine) stepServiceStopDocker(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, s *model.OrderStep) (json.RawMessage, error) {
	composePath := e.composeFilePath(PlanSlug(plan, s.ComponentKey))
	project := "mibui-" + PlanSlug(plan, s.ComponentKey)
	ex, err := ch.Run(ctx, "/usr/bin/test -f "+composePath, sshx.RunOpts{Timeout: 5 * time.Second})
	if err != nil && (ex == nil || ex.ExitCode == 0) {
		return nil, fmt.Errorf("compose 文件存在性探测失败: %w", err)
	}
	receipt := map[string]any{"project": project, "compose_file": composePath}
	if ex != nil && ex.ExitCode == 0 {
		r, err := ch.Run(ctx, "/usr/bin/docker compose -p "+project+" -f "+composePath+" down", sshx.RunOpts{Timeout: dockerComposeTimeout})
		if err != nil && (r == nil || sshx.KindOf(err) != sshx.ErrKindExit) {
			return nil, fmt.Errorf("compose down 执行失败: %w", err)
		}
		if r != nil && r.ExitCode != 0 {
			return mustJSON(receipt), fmt.Errorf("docker compose down 非零退出 %d：%s", r.ExitCode, firstLineOf(r.Stderr))
		}
		receipt["down"] = "docker compose down 完成"
	} else {
		r, _ := ch.Run(ctx, "/usr/bin/docker rm -f "+project, sshx.RunOpts{Timeout: 60 * time.Second})
		if r != nil && r.ExitCode == 0 {
			receipt["down"] = "compose 文件缺席，按容器名 docker rm -f 已删容器"
		} else {
			receipt["down"] = "compose 文件缺席且容器不在（如实注记，按停服达成继续）"
		}
	}
	ir, _ := ch.Run(ctx, "/usr/bin/docker inspect --format '{{.State.Running}}' "+project, sshx.RunOpts{Timeout: 15 * time.Second})
	if ir != nil && ir.ExitCode == 0 {
		return mustJSON(receipt), fmt.Errorf("停服后容器 %s 仍在（inspect 成功）——停服未达成", project)
	}
	receipt["note"] = "容器已不在（inspect 复核非零退出）"
	return mustJSON(receipt), nil
}

// stepComposeRemove docker 通道卸载的删承载步（件4，占 unit_remove 阶段位）：删 compose 目录
// <deploy_root>/compose/<key>（引擎以 SSH 用户身份落盘，删除同身份，不经 sudo）。
func (e *Engine) stepComposeRemove(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, s *model.OrderStep) (json.RawMessage, error) {
	dir := e.composeDirOf(PlanSlug(plan, s.ComponentKey))
	r, err := ch.Run(ctx, "/usr/bin/rm -rf "+dir, sshx.RunOpts{Timeout: 30 * time.Second})
	if err != nil && (r == nil || sshx.KindOf(err) != sshx.ErrKindExit) {
		return nil, fmt.Errorf("compose 目录删除失败（%s）: %w", dir, err)
	}
	if r != nil && r.ExitCode != 0 {
		return nil, fmt.Errorf("rm -rf %s 非零退出 %d（属主/占用类失败现场保留待人工）", dir, r.ExitCode)
	}
	return mustJSON(map[string]any{"removed": []string{dir}, "note": "compose 文件目录已删（docker 通道无 systemd 单元）"}), nil
}

// upgradeRestoredComponents 识别主机步骤视图里携恢复回执（upgradeRestore Detail 顶层
// "restore":"attempted"）的组件——判败恢复已触碰过的组件，其后置检查点不再可信（B2）。
func upgradeRestoredComponents(hr *model.HostRun) map[string]bool {
	out := map[string]bool{}
	for i := range hr.Steps {
		s := &hr.Steps[i]
		if s.Status != model.StepFailed || s.Detail == nil || s.ComponentKey == "" {
			continue
		}
		var d map[string]any
		if json.Unmarshal(s.Detail, &d) != nil {
			continue
		}
		if v, ok := d["restore"].(string); ok && v == "attempted" {
			out[s.ComponentKey] = true
		}
	}
	return out
}

// reseedRestoredUpgradeSteps 恢复后续装重播种（lifecycle 缺口清单 B2 修复，P1）：
// 判败恢复达成=旧版二进制回位并重起，恢复触点之后的检查点（service_stop「旧版已停」/
// binary_swap「新版已投」/start_stop「新版已起」）描述的是已被恢复动作回滚的状态，照检查点
// 语义保留会让 resume 只重跑终判步、对着旧版进程判过 → 订单 succeeded → 按 plan.Versions
// 回写未真跑的钉定版本（实例 expected_version 污染——B2 坐实序列）。
// 此处对携恢复回执的主机×组件把上述检查点复位 pending：续装=真重投钉定版再终判，订单
// 成功⇔钉定版真在场。binary_backup 检查点保留（.prev 锚点仍有效，再次判败恢复仍可回拷）。
// 返回复位步数（0=无恢复触点或无可复位检查点）。
func (e *Engine) reseedRestoredUpgradeSteps(orderID int64) (int, error) {
	o, err := e.db.GetOrder(orderID)
	if err != nil || o == nil {
		return 0, err
	}
	if o.OrderType != model.OrderTypeUpgrade && !IsDeployRollbackOrder(o) {
		return 0, nil
	}
	var steps model.OrderSteps
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		return 0, fmt.Errorf("订单 %d steps 解析失败: %w", orderID, err)
	}
	reset := 0
	for hi := range steps.Hosts {
		hr := &steps.Hosts[hi]
		if hr.Status == model.HostRunSucceeded {
			continue
		}
		restored := upgradeRestoredComponents(hr)
		if len(restored) == 0 {
			continue
		}
		for si := range hr.Steps {
			s := &hr.Steps[si]
			if !restored[s.ComponentKey] || s.Status != model.StepSucceeded {
				continue
			}
			switch s.Stage {
			case model.StageServiceStop, model.StageBinarySwap, model.StageRenderConfig, model.StageStartStop:
				s.Status = model.StepPending
				s.Checkpoint = false
				s.Error, s.ErrorClass = "", ""
				s.StartedAt, s.FinishedAt = nil, nil
				s.Detail = nil
				reset++
			}
		}
	}
	if reset == 0 {
		return 0, nil
	}
	b, err := json.Marshal(steps)
	if err != nil {
		return 0, err
	}
	if err := e.db.SaveOrderSteps(orderID, b); err != nil {
		return 0, err
	}
	log.Printf("[deploy] 订单 %d 恢复后续装重播种：恢复触点后检查点复位 %d 步（重投钉定版再终判——B2）", orderID, reset)
	_ = e.db.AppendAudit(repo.AuditEntry{
		ActorName: "deploy-engine", Action: "deploy_order_resume_reseed",
		TargetType: model.AuditTargetDeployOrder, TargetID: fmt.Sprintf("%d", orderID),
		Detail: mustJSON(map[string]any{"reset_steps": reset,
			"note": "判败恢复达成后续装重播种：service_stop/binary_swap/start_stop 检查点复位重跑（B2：续装=重投钉定版再终判，禁对旧版进程空转判成功）"}),
	})
	return reset, nil
}
