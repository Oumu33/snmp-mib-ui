// retire_gate.go —— 退役/卸载回放面实机状态闸（，2026-11-29）：
//
// 缺陷形态（B.9 退役世系回放缺陷族，活平台实证）：deploy_orders 按 plan_hash 命中即无条件回放
// 历史终态单——组件明明在跑，退役单却被一份早已执行完的历史单短路（回放单、零执行、无新单）。
// 根因：幂等回放只看计划哈希，不看实机现状。
//
// 修复口径（回放以实机状态为闸）：
//   - 退役/卸载单回放命中历史终态单时，先核计划内每个（组件×主机）的实机账面现状；
//     实机仍在场 → 历史单不得回放，真建新单执行（幂等键=plan_hash#实机纪元）；
//     实机确已不在场 → 按已退役口径收口（回放最新历史单，回执显形「已退役、无新执行」）。
//   - 安装面同病同闸反向：历史 succeeded 安装单回放前核账面——实例已不在场（被退役）则不回放，
//     真建新单重装；实例仍在场（历史效果仍在）→ 幂等回放语义不变。
//   - 在途单（queued/running）幂等语义不变：回放命中在途单一律返回既有单（本闸不介入）。
//
//  补强（2026-11-30）：同（组件×主机）可有多行实例（基础行＋隔离落位 scoped 行，
//  起）——旧实现以 map[component_id] 单行覆盖读账面，落位行（id 较大）会盖掉在跑的
// 基础行，闸误判「不在场」回放历史单（ inst 19 活证：vmstorage 基础行 running、
// scoped 行 undeployed，单件退役回放旧单 435 冒充执行）。现行口径：逐对聚合全部行——
// 任一行在场即在场；裁决绑定具体实例化身（在场行 id 集＋其 updated_at 纪元），幂等键
// plan_hash#纪元#i<化身行 id 集>，换化身（重装/换行）必得新键真建新单。
//
// 实机判定源（报告已写明理由）：实例账面 component_instances——与建单前预检（precheck.go
// RunOrderPrecheck）的 live 集合同源：db.InstancesForHost 逐台读行、status != undeployed = 在场。
// 选账面不选 SSH 实测的理由：①本闸在建单回放判定点（API 层），同步 SSH 逐台实测会把建单口
// 变成网络操作（超时/通道未装配/连不上全要给未知口径，闸就挂了）；②退役/卸载执行面本就按
// 账面实例执行（无行/undeployed 行=停服未跑如实注记），账面与执行面同一事实源；③账面失真
// （实机进程漂移在场）方向安全——闸放行真建单真执行，执行面按既有口径幂等清场并如实注记，
// 不冒充；账面失真反方向（实机已清而账面在场）同样真执行、如实注记收口。SSH 实测口径
// 归执行期预检（RunPreflight）与建单预检（live 项），不在本闸重复第二套。
package deploy

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"sort"
	"strconv"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// BinaryVersion 运行中平台服务自身的构建版本（git 短 SHA，由启动时环境变量
// MIBUI_BUILD_SHA 注入；部署脚本在 tmux 启动行写 MIBUI_BUILD_SHA=$SHA。未注入
// （本地开发/旧启动方式）为空——此时二进制闸不生效，失败单维持既有续装语义。
// 用途：F-C1b——失败单在二进制版本变更后允许真建新单（旧失败步检查点不可复用）。
var BinaryVersion string

// BinaryVersionEpoch 二进制版本纪元：版本字符串的 FNV-1a 64 位哈希（确定性——
// 同一版本恒得同一纪元，不同版本几乎必得不同纪元）。进幂等键 plan_hash#bin-<epoch>
// 的数值部分，与实机纪元（updated_at 毫秒）同为 int64 纪元口径，调用方共用
// GatedIdempotencyKey 即可。
func BinaryVersionEpoch(binaryVersion string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(binaryVersion))
	return int64(h.Sum64())
}

// BinaryGatedIdempotencyKey 二进制闸开路新单的幂等键：plan_hash#bin-<epoch>。
// 同一二进制纪元内重复提交同键回放既有行（禁双单）；二进制变更得新键真建新单。
func BinaryGatedIdempotencyKey(planHash, binaryVersion string) string {
	return fmt.Sprintf("%s#bin-%d", planHash, BinaryVersionEpoch(binaryVersion))
}

// FailedOrderBinaryChanged 失败单二进制变更判定（F-C1b，install/lifecycle 两
// 路共用）：历史单为 failed 终态，且现行二进制版本非空、与该单建单时记录的版本
// 不同（记录为空=建单于版本记录功能上线之前，恒视为不同——该单必跑在旧二进制上）。
// 命中时旧失败步检查点不可复用（render_config 等「成功」步是旧二进制下的假成功，
// resume 只复跑失败步重建不出容器），须真建新单重跑全步。
func FailedOrderBinaryChanged(existing *model.DeployOrder) bool {
	if existing == nil || existing.Status != model.OrderFailed || BinaryVersion == "" {
		return false
	}
	var existPlan model.OrderTargetPlan
	if len(existing.Targets) == 0 || json.Unmarshal(existing.Targets, &existPlan) != nil {
		return true // 计划不可读=无版本记录，视为旧二进制产物
	}
	return existPlan.BinaryVersion != BinaryVersion
}

func sortIDs(ids []int64) {
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
}

// RetireGateVerdict 闸裁决。
type RetireGateVerdict struct {
	// Replay=true=实机账面与历史单效果一致，按既有幂等口径回放（退役面=已退役收口；安装面=效果仍在）。
	Replay bool
	// Reason 人话裁决依据（进建单回执 note，禁冒充）。
	Reason string
	// Epoch 实机纪元：裁决依据实例行的 updated_at 最大值（毫秒）。Replay=false 时作为真建新单
	// 幂等键 plan_hash#epoch 的确定性来源——同纪元重复提交回放既有行，禁双单。全无行可据时 0。
	Epoch int64
	// Pairs 逐（组件×主机）账面现状（随裁决给调用方留痕）。
	Pairs []RetirePairLive
	// BoundInstanceIDs 本裁决绑定的实例化身行 id 集（升序）：退役面=全部在场行；
	// 安装面=不在场待重装行。随纪元一并进幂等键。
	BoundInstanceIDs []int64
	// BinaryGate 本裁决由 F-C1b 二进制闸开出（非实机纪元闸）：调用方须用
	// BinaryGatedIdempotencyKey（plan_hash#bin-<epoch>）建新单幂等键，不用
	// GatedIdempotencyKey（其实机纪元口径会与 updated_at 毫秒纪元混键）。
	BinaryGate bool
}

// RetirePairLive 计划内单个（组件×主机）的实机账面现状。
type RetirePairLive struct {
	ComponentKey string `json:"component_key"`
	HostID       int64  `json:"host_id"`
	InstanceID   int64  `json:"instance_id"` // 0=无实例行
	Status       string `json:"status"`      // 行状态（无行=空）
	Live         bool   `json:"live"`        // 账面在场：任一行在且 status != undeployed（与 precheck live 集合同一口径， 聚合）
	UpdatedAt    int64  `json:"updated_at"`  // 主行更新时刻（实机纪元来源：有在场行取在场行最大 updated_at，否则取全行最大）
	// LiveInstanceIDs 本对全部在场行 id（升序，）；GoneInstanceIDs 全部 undeployed 行 id。
	LiveInstanceIDs []int64 `json:"live_instance_ids,omitempty"`
	GoneInstanceIDs []int64 `json:"gone_instance_ids,omitempty"`
}

// RetireLiveState 逐（组件×主机）读实机账面现状。组件 ID 取自计划（Components 带 ID）；
// 主机逐台 InstancesForHost（与 precheck 同一读取面），component_id 对位。
func RetireLiveState(db *repo.DB, plan *model.OrderTargetPlan) ([]RetirePairLive, error) {
	pairs := make([]RetirePairLive, 0, len(plan.ResolvedKeys)*len(plan.HostIDs))
	for _, hid := range plan.HostIDs {
		insts, err := db.InstancesForHost(hid)
		if err != nil {
			return nil, err
		}
		byComp := map[int64][]model.ComponentInstance{}
		for _, inst := range insts {
			byComp[inst.ComponentID] = append(byComp[inst.ComponentID], inst)
		}
		for _, key := range plan.ResolvedKeys {
			comp, ok := plan.Components[key]
			if !ok {
				continue // 计划无此组件登记（不该到达：建单闸已核注册表）；闸只核计划内键
			}
			p := RetirePairLive{ComponentKey: key, HostID: hid}
			// ：同（组件×主机）多行聚合——任一行在场即在场；主行取在场行中
			// updated_at 最大者（无在场行时取全行最大者留痕），行 id 集全量留痕。
			var primary *model.ComponentInstance
			var gonePrimary *model.ComponentInstance
			for i := range byComp[comp.ID] {
				inst := &byComp[comp.ID][i]
				if inst.Status != model.InstanceUndeployed {
					p.Live = true
					p.LiveInstanceIDs = append(p.LiveInstanceIDs, inst.ID)
					if primary == nil || inst.UpdatedAt > primary.UpdatedAt {
						primary = inst
					}
				} else {
					p.GoneInstanceIDs = append(p.GoneInstanceIDs, inst.ID)
					if gonePrimary == nil || inst.UpdatedAt > gonePrimary.UpdatedAt {
						gonePrimary = inst
					}
				}
			}
			sortIDs(p.LiveInstanceIDs)
			sortIDs(p.GoneInstanceIDs)
			if primary == nil {
				primary = gonePrimary
			}
			if primary != nil {
				p.InstanceID, p.Status, p.UpdatedAt = primary.ID, primary.Status, primary.UpdatedAt
			}
			pairs = append(pairs, p)
		}
	}
	return pairs, nil
}

// RetireReplayGate 退役/卸载面实机状态闸：命中历史终态单后裁决「回放收口 vs 真建新单」。
//   - 任一（组件×主机）账面在场 → 不回放（Replay=false），真建新单真执行（纪元=在场行 updated_at 最大值）；
//   - 全部不在场（无行或 undeployed）→ 按已退役口径回放（Replay=true，与历史单效果一致）。
//
// 在途单（queued/running）不进本闸——调用方先按在途幂等语义返回既有单。
func RetireReplayGate(db *repo.DB, plan *model.OrderTargetPlan) (*RetireGateVerdict, error) {
	pairs, err := RetireLiveState(db, plan)
	if err != nil {
		return nil, err
	}
	v := &RetireGateVerdict{Pairs: pairs, Replay: true}
	liveEpoch := int64(0)
	for _, p := range pairs {
		if p.Live {
			v.Replay = false
			v.BoundInstanceIDs = append(v.BoundInstanceIDs, p.LiveInstanceIDs...)
			if p.UpdatedAt > liveEpoch {
				liveEpoch = p.UpdatedAt
			}
		}
	}
	if v.Replay {
		v.Epoch = 0
		v.Reason = "计划内组件×主机实例账面均不在场（无行或已置 undeployed），与历史退役单效果一致——按已退役口径收口回放，无新执行"
		return v, nil
	}
	sortIDs(v.BoundInstanceIDs)
	v.Epoch = liveEpoch
	v.Reason = "计划内存在账面在场实例（实机仍在部署/运行）——历史退役单不得回放，须真建新单执行"
	return v, nil
}

// InstallReplayGate 安装面实机状态闸（同病反向）：
//   - 历史 succeeded：计划内全部（组件×主机）账面在场 → 历史效果仍在，幂等回放
//     （既有语义不变）；任一不在场（被退役/行销态/无行）→ 不回放（Replay=false），
//     真建新单重装（纪元=不在场行 updated_at 最大值，无行贡献 0）。
//   - 历史 failed：F-C1b 二进制闸——执行二进制已变更（FailedOrderBinaryChanged）
//     时不回放（Replay=false），真建新单重跑全步（纪元=二进制版本哈希；幂等键
//     plan_hash#bin-<epoch>）。旧失败步检查点（含已「成功」的 render_config）是
//     旧二进制下的产物、resume 只复跑失败步重建不出容器（订单 614 实锤：清孤儿
//     容器后 resume 步 5 exit=7），必须真建新单。同二进制内失败单仍 Replay=true
//     （检查点续装通道不变，SPEC 10.2.3）。
//   - 历史 partial_failed 等其余终态：一律 Replay=true（本闸不介入）。
func InstallReplayGate(db *repo.DB, plan *model.OrderTargetPlan, existing *model.DeployOrder) (*RetireGateVerdict, error) {
	if existing == nil {
		return &RetireGateVerdict{Replay: true,
			Reason: "无历史单——维持既有回放语义"}, nil
	}
	if existing.Status == model.OrderFailed && FailedOrderBinaryChanged(existing) {
		v := &RetireGateVerdict{Pairs: nil, Replay: false, Epoch: BinaryVersionEpoch(BinaryVersion), BinaryGate: true}
		v.Reason = fmt.Sprintf("历史安装单为 failed 且执行二进制已变更（建单时版本与现行 %s 不同）——旧失败步检查点不可复用，须真建新单重跑全步（幂等键=计划哈希#bin-%d）",
			BinaryVersion, v.Epoch)
		return v, nil
	}
	if existing.Status != model.OrderSucceeded {
		return &RetireGateVerdict{Replay: true,
			Reason: "历史单非 succeeded 终态且二进制未变更——维持既有回放语义（失败单检查点续装通道不变）"}, nil
	}
	pairs, err := RetireLiveState(db, plan)
	if err != nil {
		return nil, err
	}
	v := &RetireGateVerdict{Pairs: pairs, Replay: true}
	goneEpoch := int64(0)
	for _, p := range pairs {
		if !p.Live {
			v.Replay = false
			v.BoundInstanceIDs = append(v.BoundInstanceIDs, p.GoneInstanceIDs...)
			if p.UpdatedAt > goneEpoch {
				goneEpoch = p.UpdatedAt
			}
		}
	}
	if v.Replay {
		v.Epoch = 0
		v.Reason = "计划内实例账面均在场，历史安装单效果仍在——按既有幂等口径回放"
		return v, nil
	}
	sortIDs(v.BoundInstanceIDs)
	v.Epoch = goneEpoch
	v.Reason = "历史安装单为 succeeded 但计划内存在账面不在场实例（组件已被退役）——不回放，须真建新单重装"
	return v, nil
}

// GatedIdempotencyKey 实机闸开路新单的幂等键：plan_hash#epoch#i<化身行 id 集>（ 绑化身）。
// epoch 来自账面实例行 updated_at（毫秒）——重装/退役回写必然推进行 updated_at，故同一实机
// 纪元重复提交同键回放既有行（禁双单），新纪元（新世界状态）得新键真建新单；化身行 id 集
// 再钉一层：同纪元内换了实例行（删行重建/落位行轮替）也必得新键。无绑定行时退化为
// plan_hash#epoch（与  旧形一致）。
func GatedIdempotencyKey(planHash string, epoch int64, boundIDs []int64) string {
	if len(boundIDs) == 0 {
		return fmt.Sprintf("%s#%d", planHash, epoch)
	}
	parts := make([]string, len(boundIDs))
	for i, id := range boundIDs {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return fmt.Sprintf("%s#%d#i%s", planHash, epoch, strings.Join(parts, "."))
}
