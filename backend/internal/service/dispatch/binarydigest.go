// binarydigest.go —— config_update 下发链组件二进制 digest 复核（P5 修复线 2026-11-06；
// expert-review §6 P5/B2 G-B2-2）。原链缺口：config_update 建单五项校验不复核目标机组件
// 二进制 digest——真机实部署官方 v0.31.0 二进制（8b21e6f5…）≠ 种子注册表登记值
// （T14 构建物 2158a94d…，pending_verify）只能靠部署线人工预检发现。本闸在建单前试加载
// 同通道实算目标机二进制 sha256，与版本注册表默认版锁定值比对：
//
//	不一致 → 拦截（component_binary_mismatch）；二进制不可读 → 拦截（component_binary_unreadable，
//	校验环境坏了就停单报错，禁降级放行——11.13.15 同款纪律）；
//	注册表无锁定值可比（组件未注册/无默认版/digest 空/digest_pending）→ 如实注记不冒充一致
//	（p0_oid_face_not_applicable 同款「不适用」行——无登记值时本闸无判定对象，不许编造比对基线）；
//	一致 → pass 行如实回显登记版本与验态（verify_status=pending_verify 时如实示出，不涂绿）。
//
// 边界如实登记：本闸在建单前对主分片主机复核（与试加载同主机同通道）；扩展分片主机在执行期
// 由引擎逐片推进，其目标机二进制 digest 不在本闸面内（灰度分片与主分片同一部署约定同组件，
// 跨机漂移面属执行链预检范围——不在本批扩面，如实登记不涂绿）。
package dispatch

import (
	"context"
	"fmt"
	"time"

	"mibui-fusion/backend/internal/sshx"
)

// verifyComponentBinaryDigest 组件二进制 digest 复核（trialLoadOnTarget 同通道前置步）。
func (s *Service) verifyComponentBinaryDigest(ctx *planCtx, ch sshx.Channel, bin string) error {
	key := ctx.target.ComponentKey
	comp, err := s.db.GetComponentByKey(key)
	if err != nil {
		return err
	}
	if comp == nil {
		ctx.report.append(CheckResult{Code: "component_binary_digest", Result: "pass",
			Detail: fmt.Sprintf("组件 %s 未注册（无 components 行）——组件二进制 digest 复核不适用（注册表无登记值可比对，不冒充一致）", key)})
		return nil
	}
	v, err := s.db.DefaultVersion(comp.ID)
	if err != nil {
		return err
	}
	if v == nil || v.ImageDigest == "" || v.DigestPending != 0 {
		ctx.report.append(CheckResult{Code: "component_binary_digest", Result: "pass",
			Detail: fmt.Sprintf("组件 %s 默认版无锁定 digest（无默认版/digest 空/digest_pending）——组件二进制 digest 复核不适用（注册表无登记值可比对，不冒充一致）", key)})
		return nil
	}
	hctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	got, err := ch.RemoteHash(hctx, bin)
	if err != nil {
		return &GateError{Code: "component_binary_unreadable", HTTP: 422,
			Message: "组件二进制 digest 复核不可执行：目标机二进制 sha256sum 不可读（文件缺失/通道失败）——校验环境坏了就停单报错，禁降级放行（G-B2-2/P5；11.13.15 同款纪律）",
			Details: []string{fmt.Sprintf("二进制 %s: %v", bin, err)}}
	}
	if got != v.ImageDigest {
		return &GateError{Code: "component_binary_mismatch", HTTP: 422,
			Message: fmt.Sprintf("组件二进制 digest 复核未过：目标机实算 %s ≠ 注册表锁定 %s——不一致即阻断（G-B2-2/P5；登记版本 %s verify_status=%s）",
				shortDigest(got), shortDigest(v.ImageDigest), v.Version, v.VerifyStatus),
			Details: []string{
				fmt.Sprintf("got=%s（目标机实算 %s）", got, bin),
				fmt.Sprintf("want=%s（版本注册表 component_versions 默认版 version=%s verify_status=%s）", v.ImageDigest, v.Version, v.VerifyStatus),
			}}
	}
	ctx.report.append(CheckResult{Code: "component_binary_digest", Result: "pass",
		Detail: fmt.Sprintf("组件二进制 digest 复核一致（目标机 %s 实算=%s 注册表锁定值；登记版本 %s verify_status=%s）",
			bin, shortDigest(v.ImageDigest), v.Version, v.VerifyStatus)})
	return nil
}

// shortDigest 拦截文案摘要（前 8 位；完整值随 Details 回显）。
func shortDigest(s string) string {
	if len(s) > 8 {
		return s[:8] + "…"
	}
	return s
}
