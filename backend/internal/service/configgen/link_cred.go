package configgen

import "mibui-fusion/backend/internal/model"

// link_cred.go ——  生成面写入凭据解析（只回凭据档案 id，永不解密）。
//
// 生成产物只落 cred://<id>#user / #pass 引用，明文由部署通道层在落盘瞬间
// 回填（deploy.ResolveCredRefs）。解析序与 repo.ResolveLinkWriteCredentialID
// 同口径（关联直挂 ＞ 目标数据源；集群 vmauth 数据源走组写入凭据）。

// writeCredIDForHostField 某主机某组件某字段的 active 关联集 → 首个可解析凭据 id。
func (s *Service) writeCredIDForHostField(hostID int64, compKey, field string) (int64, bool) {
	links, err := s.DB.ListLinksForField(hostID, compKey, field)
	if err != nil {
		return 0, false
	}
	for _, l := range links {
		if id, ok := s.DB.ResolveLinkWriteCredentialID(l); ok {
			return id, true
		}
	}
	return 0, false
}

// writeCredIDForInstanceHost 实例所在主机上 VM 入口（victoria-metrics/vmauth）
// 实例的数据源 → 写入凭据 id（telegraf push 覆盖端点与模板缺省端点的锚）。
func (s *Service) writeCredIDForInstanceHost(instanceID int64) (int64, bool) {
	inst, err := s.DB.GetInstanceByID(instanceID)
	if err != nil || inst == nil {
		return 0, false
	}
	for _, key := range []string{"victoria-metrics", "vmauth"} {
		pi, err := s.DB.InstanceByHostKey(inst.HostID, key)
		if err != nil || pi == nil {
			continue
		}
		ds, err := s.DB.GetDatasourceByInstance(pi.ID)
		if err != nil || ds == nil {
			continue
		}
		if id, ok := s.DB.ResolveDatasourceWriteCredentialID(ds); ok {
			return id, true
		}
	}
	return 0, false
}

// telegrafPushCredID telegraf push 模式写入凭据解析：
// 先 output_url 关联（显式接线优先），后同主机 VM 入口数据源。
func (s *Service) telegrafPushCredID(target *model.ConfigTarget) (int64, bool) {
	if target == nil || target.InstanceID == nil {
		return 0, false
	}
	inst, err := s.DB.GetInstanceByID(*target.InstanceID)
	if err != nil || inst == nil {
		return 0, false
	}
	if id, ok := s.writeCredIDForHostField(inst.HostID, "telegraf", "output_url"); ok {
		return id, true
	}
	return s.writeCredIDForInstanceHost(*target.InstanceID)
}
