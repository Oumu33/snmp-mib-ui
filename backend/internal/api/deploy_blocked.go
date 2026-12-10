package api

// 部署封锁口径（2026-12-09 四席复判·老陆阻断项；2026-12-10 用户亲令改版）：
// 下列组件曾因产物未登记被封锁。封锁的解除不靠人工改名单——由平台单一
// 口径按库内事实派生：
//   - 建单闸（deployGateReason）：候选集内且尚无带摘要的版本行（正规产物
//     未登记）→ install 建单拒单。登记完成即自动放行建单，使真部署验证
//     有路可走。
//   - 呈现封锁（deployBlockedReason）：候选集内且未同时满足「正规登记＋
//     execute 部署单真部署成功记录」→ 列表仍呈「未登记 · 不可部署」。
//     两项事实齐备时自动摘除；任一事实消失（如版本行被删）自动恢复。
// 事实全部以库内记录为准（repo.HasVersionWithDigest /
// HasSucceededDeployment），不存在手工摘除通道。
var deployBlockedComponents = map[string]string{
	"topology":         "产物未登记：docker 通道按政策关账（无 OCI 镜像可钉），systemd 产物未登记",
	"redfish-exporter": "产物未登记：上游无官方镜像、不用第三方镜像顶替，systemd 产物未登记",
}

// DeployBlockedReason 返回组件的封锁候选原因（不在候选集返回空串）。
// 静态口径仅作候选集定义；线上判定一律走派生方法。
func DeployBlockedReason(componentKey string) string {
	return deployBlockedComponents[componentKey]
}

// componentRegistered 组件是否已有带摘要的版本行（正规产物登记事实）。
func (s *Server) componentRegistered(componentKey string) bool {
	if s.DB == nil {
		return false
	}
	comp, err := s.DB.GetComponentByKey(componentKey)
	if err != nil || comp == nil {
		return false
	}
	ok, err := s.DB.HasVersionWithDigest(comp.ID)
	return err == nil && ok
}

// deployGateReason 建单闸口径：未登记不可建单；登记后自动放行。
func (s *Server) deployGateReason(componentKey string) string {
	reason := deployBlockedComponents[componentKey]
	if reason == "" {
		return ""
	}
	if s.componentRegistered(componentKey) {
		return ""
	}
	return reason
}

// deployBlockedReason 呈现口径：登记＋真部署验证双事实齐备才摘封锁。
func (s *Server) deployBlockedReason(componentKey string) string {
	reason := deployBlockedComponents[componentKey]
	if reason == "" || s.DB == nil {
		return reason
	}
	if !s.componentRegistered(componentKey) {
		return reason
	}
	deployed, err := s.DB.HasSucceededDeployment(componentKey)
	if err != nil || !deployed {
		return reason
	}
	return ""
}
