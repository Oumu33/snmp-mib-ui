// incarnation.go ——  退役化身解析三面统一（第八轮复判阻塞项，2026-12-03）：
//
// 缺陷形态（2026-12-01 全下线实战实证，补遗 C.10）：同一（组件×主机）多行并存时，
// 三个退役入口对「哪一行是退役对象」口径不一——
//   - 单件退役闸（retire_gate.go， 已修）：逐对聚合全部行、任一行在场即在场；
//   - 批量退役守卫（api/batch_retire.go）：按（主机,组件）对级成员表拦截——隔离组
//     （base>0）的对也被拦，而该组化身是 -gN 落位行、基础行根本不是它的成员，
//     基础行被误判成员（inst 19 活证）；
//   - 整群回滚生成器（api/cluster_deploy.go）：按单个落位行解析——组化身行已退役
//     时报 rollback_no_orders，与批量守卫互指成死锁；成员对实为「已全部不在场」
//     却被记成 failure、组仍落 rolled_back（inst 33 形态）。
//
// 统一口径（本文件为共同事实源，三面同调）：
//   - 行集聚合：逐（组件×主机）读全部实例行，分在场（status != undeployed）与
//     已退役两集，与 precheck/退役闸同一在场定义；
//   - 化身归属按行身份：组隔离基 base>0 时本组化身 = slug == <key>-g<base> 的行；
//     base==0（存量组）时本组化身 = slug == <key> 的基础行。他组落位行、基础行
//     与隔离组互不冒充——成员判定与回滚覆盖都只认本组化身行。
package deploy

import (
	"fmt"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// PairRowSet （组件×主机）的全部实例行（id 升序）：Live=账面在场行，Gone=已退役行。
type PairRowSet struct {
	Live []model.ComponentInstance
	Gone []model.ComponentInstance
}

// ResolvePairRows 读（组件×主机）全行集：与 RetireLiveState 同一读取面
// （db.InstancesForHost 逐台读行后按 component_id 过滤）。
func ResolvePairRows(db *repo.DB, hostID, compID int64) (*PairRowSet, error) {
	insts, err := db.InstancesForHost(hostID)
	if err != nil {
		return nil, err
	}
	out := &PairRowSet{}
	for _, inst := range insts {
		if inst.ComponentID != compID {
			continue
		}
		if inst.Status == model.InstanceUndeployed {
			out.Gone = append(out.Gone, inst)
		} else {
			out.Live = append(out.Live, inst)
		}
	}
	return out, nil
}

// IncarnationSlug 某组在某组件上的化身落位 slug：base>0 → <key>-g<base>；
// base==0 → <key>（存量组与基础部署同落位）。
func IncarnationSlug(key string, base int) string {
	if base > 0 {
		return fmt.Sprintf("%s-g%d", key, base)
	}
	return key
}

// Incarnation 按组隔离基把行集划为本组化身（在场/已退役）与他行（在场）：
// 化身归属只认落位 slug 与本组隔离基的精确对应，他组落位行与（对隔离组而言的）
// 基础行都归 otherLive——回滚覆盖与成员判定不得冒充他行。
func (s *PairRowSet) Incarnation(key string, base int) (incLive, incGone, otherLive []model.ComponentInstance) {
	want := IncarnationSlug(key, base)
	for _, inst := range s.Live {
		if InstanceSlugOf(&inst, key) == want {
			incLive = append(incLive, inst)
		} else {
			otherLive = append(otherLive, inst)
		}
	}
	for _, inst := range s.Gone {
		if InstanceSlugOf(&inst, key) == want {
			incGone = append(incGone, inst)
		}
	}
	return incLive, incGone, otherLive
}

// InstanceIDsOf 行集 → id 集（留痕/点名用）。
func InstanceIDsOf(rows []model.ComponentInstance) []int64 {
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}
