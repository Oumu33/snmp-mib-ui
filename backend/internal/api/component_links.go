// component_links.go —— 组件一键关联（2026-11-25 用户亲点立项）：
// 配置里填对端地址的字段（向导 nexthop 类）改从已部署组件勾选——数据源就是
// component_instances 登记（主机/组件/版本/端口/状态），不另建一套；选中后平台
// 按 (源字段, 目标组件) 的地址模板拼 URL、改写配置全文（仍走编辑器→草稿→校验
// 的唯一写链）、关联落库喂链路图。护栏：仅 status=running 的实例可选；对端
// 端点与关联快照不一致即标 stale 明示，不许静默指旧地址。
package api

import (
	"fmt"
	"net/http"
	neturl "net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	dssvc "mibui-fusion/backend/internal/service/datasources"
)

// linkFieldSpec 一个可关联字段的规则：Targets=目标组件键→地址模板
// （{endpoint}=派生端点 host:port，{host}=主机 mgmt_ip）；Compose 决定
// 多个目标如何写进配置：single 单值替换 / csv 逗号拼接（storageNode）/
// block 段落复制（vmagent remote_write 每目标一段）。
type linkFieldSpec struct {
	Targets map[string]string
	Multi   bool
	Compose string
	// Preferred 推荐对端组件键：同类对端有多个时，平台口径里该走的那个
	// （如 remote_write 走集群入口 vmauth）。选项里命中且可选者标 recommended，
	// 前端置顶加「推荐」徽章，其余直连选项折叠——避免用户对着三个指向发懵。
	Preferred string
}

var linkSpecs = map[string]map[string]linkFieldSpec{
	// REWORK-ASSOC.md 口径一（硬规矩①：先定后端契约再写前端）：抓取指向——本主机
	// snmp-exporter 的数据由哪台 vmagent 抓取。语义上这是"谁抓我"（纯登记关系，不
	// 是地址填充），故 Targets 模板仍给出地址（{endpoint}=vmagent 的 host:port）只
	// 作为候选列表/已关联展示用的只读信息（rendered_url 给前端显示"关联到哪台
	// vmagent"），Compose=flag——不渲染任何文件、只落库，真消费方＝
	// configgen.checkScrapedByVMAgentAssocConflict（engine.go）：生成 vmagent 抓取
	// 配置时读这行关联校验冲突，不在这里拼目标机文件。
	"snmp-exporter": {
		"scraped_by_vmagent": {Multi: false, Compose: "flag", Targets: map[string]string{
			"vmagent": "{endpoint}",
		}},
	},
	"vmagent": {
		// remoteWrite 是启动旗标而非配置文件内容（vmagent 的 promscrape 解析器
		// 明确拒绝 remote_write 段，2026-11-25 真机实测）：关联只落库，
		// docker 渲染时由引擎按关联生成 -remoteWrite.url 旗标（Compose=flag）。
		"remote_write": {Multi: true, Compose: "flag", Preferred: "vmauth", Targets: map[string]string{
			"vmauth":           "http://{endpoint}/insert/0/prometheus",
			"victoria-metrics": "http://{endpoint}/api/v1/write",
			"vminsert":         "http://{endpoint}/insert/0/prometheus/api/v1/write",
		}},
	},
	"alloy": {
		"remote_write": {Multi: false, Compose: "single", Preferred: "vmauth", Targets: map[string]string{
			"vmauth":           "http://{endpoint}/insert/0/prometheus",
			"victoria-metrics": "http://{endpoint}/api/v1/write",
			"vminsert":         "http://{endpoint}/insert/0/prometheus/api/v1/write",
		}},
	},
	"telegraf": {
		"output_url": {Multi: false, Compose: "single", Preferred: "vmauth", Targets: map[string]string{
			"victoria-metrics": "http://{endpoint}/api/v1/write",
			"vmauth":           "http://{endpoint}/insert/0/prometheus",
		}},
	},
	"categraf": {
		// writer_url 写入指向（向导改造包 2026-12-05）：categraf 的 remote write
		// 在本体 config.toml 的 [[writers]] 段——关联只落库（Compose=flag），真
		// 消费方＝configgen 的 categraf 写入指向第二产物（按关联把 [[writers]]
		// url 渲染进本体 config.toml 新版本，预览可见、下发走本体 target）。
		"writer_url": {Multi: false, Compose: "flag", Preferred: "vmauth", Targets: map[string]string{
			"victoria-metrics": "http://{endpoint}/api/v1/write",
			"vmauth":           "http://{endpoint}/insert/0/prometheus",
			"vminsert":         "http://{endpoint}/insert/0/prometheus/api/v1/write",
		}},
	},
	"promtail": {
		"push_url": {Multi: false, Compose: "single", Targets: map[string]string{
			"loki":          "http://{endpoint}/loki/api/v1/push",
			"victoria-logs": "http://{endpoint}/insert/loki/api/v1/push",
		}},
	},
	"vmalert": {
		// 数据源同为启动旗标（-datasource.url）：关联只落库，docker 渲染时
		// 由引擎按关联覆盖旗标（Compose=flag，与 vmagent remoteWrite 同制）。
		// remoteWrite/remoteRead 仍走模板缺省（集群形态下状态回写应走
		// vminsert/vmauth 写入面、与查询面不是一个对端，不随数据源关联走）。
		"datasource_url": {Multi: false, Compose: "flag", Preferred: "vmauth", Targets: map[string]string{
			"vmauth":           "http://{endpoint}/select/0/prometheus",
			"vmselect":         "http://{endpoint}/select/0/prometheus",
			"victoria-metrics": "http://{endpoint}",
		}},
	},
	"grafana": {
		// 数据源关联（件⑩推广第二半）：grafana 数据源不在 grafana.ini 里，
		// 走 provisioning 文件——关联只落库（Compose=flag），部署渲染配置步时
		// 引擎按关联生成 provisioning/datasources/mibui.yaml 落盘（docker 通道
		// 另加 provisioning 目录 bind 挂载；systemd 通道 grafana.ini 的
		// provisioning 路径本就指向同一目录）。
		"ds_metrics_url": {Multi: false, Compose: "flag", Preferred: "vmauth", Targets: map[string]string{
			"vmauth":           "http://{endpoint}/select/0/prometheus",
			"vmselect":         "http://{endpoint}/select/0/prometheus",
			"victoria-metrics": "http://{endpoint}",
		}},
		"ds_logs_url": {Multi: false, Compose: "flag", Targets: map[string]string{
			"victoria-logs": "http://{endpoint}",
			"loki":          "http://{endpoint}",
		}},
	},
	"vminsert": {
		"storage_nodes": {Multi: true, Compose: "csv", Targets: map[string]string{
			"vmstorage": "{host}:8400",
		}},
	},
	"vmselect": {
		"storage_nodes": {Multi: true, Compose: "csv", Targets: map[string]string{
			"vmstorage": "{host}:8401",
		}},
	},
}

func linkSpecFor(sourceKey, fieldID string) (linkFieldSpec, bool) {
	byField, ok := linkSpecs[sourceKey]
	if !ok {
		return linkFieldSpec{}, false
	}
	spec, ok := byField[fieldID]
	return spec, ok
}

// deriveInstanceEndpoint 端点派生（与图服务同口径：端点指向覆盖 > mgmt_ip+注册表首端口）。
// 返回 endpoint(host:port)、hostIP；不可派生时 endpoint 为空。
func (s *Server) deriveInstanceEndpoint(inst *model.ComponentInstance) (string, string, error) {
	if p, err := s.DB.OverrideForInstance(inst.HostID, inst.ID, inst.ComponentKey); err != nil {
		return "", "", err
	} else if p != nil {
		host := p.Endpoint
		if i := strings.LastIndex(host, ":"); i > 0 {
			host = host[:i]
		}
		return p.Endpoint, host, nil
	}
	h, err := s.DB.GetHost(inst.HostID)
	if err != nil || h == nil {
		return "", "", err
	}
	comp, err := s.DB.GetComponentByKey(inst.ComponentKey)
	if err != nil || comp == nil {
		return "", h.MgmtIP, err
	}
	port := 0
	for _, pe := range comp.Ports {
		if pe.Port > 0 {
			port = pe.Port
			break
		}
	}
	if h.MgmtIP == "" || port == 0 {
		return "", h.MgmtIP, nil
	}
	return fmt.Sprintf("%s:%d", h.MgmtIP, port), h.MgmtIP, nil
}

func renderLinkURL(tpl, endpoint, hostIP string) string {
	return strings.NewReplacer("{endpoint}", endpoint, "{host}", hostIP).Replace(tpl)
}

// dsRoleFor 字段的数据源角色（0027 数据源统一）：write=写入面（选 write_url）、
// query=查询面（选 base_url）、logs=日志面（base_url）、push=日志推送（base+推送路径）。
// ok=false 表示该字段不接受数据源目标（如 storage_nodes 是集群内部面）。
func dsRoleFor(sourceKey, fieldID string) (string, bool) {
	switch sourceKey + "/" + fieldID {
	case "vmagent/remote_write", "alloy/remote_write", "telegraf/output_url", "categraf/writer_url":
		return "write", true
	case "vmalert/datasource_url", "grafana/ds_metrics_url":
		return "query", true
	case "grafana/ds_logs_url":
		return "logs", true
	case "promtail/push_url":
		return "push", true
	}
	return "", false
}

// dsRenderedURL 按角色从数据源派生该字段应写入/渲染的地址；不可派生返回空。
func dsRenderedURL(role string, ds *model.Datasource) string {
	switch role {
	case "write":
		return ds.WriteURL
	case "query", "logs":
		return ds.BaseURL
	case "push":
		switch ds.Kind {
		case model.DatasourceKindLoki:
			return strings.TrimRight(ds.BaseURL, "/") + "/loki/api/v1/push"
		case model.DatasourceKindVictoriaLogs:
			return strings.TrimRight(ds.BaseURL, "/") + "/insert/loki/api/v1/push"
		}
	}
	return ""
}

// dsEndpointOf 数据源的 host:port 快照口径（base 优先，写入面兜底）。
func dsEndpointOf(ds *model.Datasource) string {
	for _, raw := range []string{ds.BaseURL, ds.WriteURL} {
		if raw == "" {
			continue
		}
		if u, err := neturl.Parse(raw); err == nil && u.Host != "" {
			return u.Host
		}
	}
	return ""
}

// ----  集群入口守卫（2026-11-29 数据面口径）----

// clusterEntryGuardField 写入面字段的守卫触发面：write 角色（vmagent/alloy
// remote_write、telegraf output_url）——写入集群指标面的字段一律只许走 vmauth
// 入口。漏口②实测在 vmagent remote_write；alloy/telegraf 同为写入面、同口径
// 一并收口。查询面（vmalert/grafana ds_metrics_url）不在本件守卫面（ 只锁
// 写入面漏口；查询面收口建议另立件，见报告）。
func clusterEntryGuardField(sourceKey, fieldID string) bool {
	role, ok := dsRoleFor(sourceKey, fieldID)
	return ok && role == "write"
}

// groupVMAuthInfo 源主机所属集群组及其 vmauth 入口（判定与展示序独立）。
type groupVMAuthInfo struct {
	GroupID     int64
	DsIDs       map[int64]bool // 组全部 vmauth 数据源行（多 auth 节点全收集）
	InstIDs     map[int64]bool // 组全部 vmauth 实例（0027 前旧式实例目标兼容面）
	DisplayName string         // 展示用数据源名（id 最小者，多入口时取序独立代表）
}

// groupVMAuthForHost 经集群组账反推源主机的集群归属与该组 vmauth 入口：
// ClusterMembership（组订单 targets 反推——回滚组除外、同键后建组胜出）里该
// 主机任一键有组 → 主机属集群；组内 vmauth 键的宿主 = 入口节点；入口实例的
// 平台数据源行 = 组 vmauth 数据源。
// ok=false（均不拦）：非集群主机（membership 无该主机任何键）；组无 vmauth
// 入口（存量模板无 auth 照常合法）；入口实例未落地（dispatched 未执行窗口）；
// 入口数据源行缺位（登记面未跑窗口）。归属/组账读取失败同样不拦（读路径
// 尽力而为口径）。窗口口径与零影响面见 内部台账。
func (s *Server) groupVMAuthForHost(hostID int64) (*groupVMAuthInfo, bool) {
	membership, err := s.DB.ClusterMembership()
	if err != nil {
		return nil, false
	}
	hostStr := strconv.FormatInt(hostID, 10)
	// 源主机的候选组（id 降序——与组账「后建组胜出」同向，多组归属取现行）
	gidSeen := map[int64]bool{}
	var gids []int64
	for k, gid := range membership {
		if hid, _, found := strings.Cut(k, "|"); found && hid == hostStr && !gidSeen[gid] {
			gidSeen[gid] = true
			gids = append(gids, gid)
		}
	}
	sort.Slice(gids, func(i, j int) bool { return gids[i] > gids[j] })
	for _, gid := range gids {
		// 组的 vmauth 入口宿主（多 auth 节点全收集，判定序独立）
		authHosts := map[int64]bool{}
		for k, v := range membership {
			if v != gid {
				continue
			}
			if h, key, found := strings.Cut(k, "|"); found && key == "vmauth" {
				if hid, perr := strconv.ParseInt(h, 10, 64); perr == nil {
					authHosts[hid] = true
				}
			}
		}
		if len(authHosts) == 0 {
			continue // 组无 vmauth 入口：口径触发条件不成立
		}
		g := &groupVMAuthInfo{GroupID: gid, DsIDs: map[int64]bool{}, InstIDs: map[int64]bool{}}
		minDsID := int64(0)
		for ah := range authHosts {
			inst, ierr := s.DB.InstanceByHostKey(ah, "vmauth")
			if ierr != nil || inst == nil {
				continue // 入口实例未落地（dispatched 未执行窗口）
			}
			g.InstIDs[inst.ID] = true
			if ds, derr := s.DB.GetDatasourceByInstance(inst.ID); derr == nil && ds != nil {
				g.DsIDs[ds.ID] = true
				if minDsID == 0 || ds.ID < minDsID {
					minDsID = ds.ID
					g.DisplayName = ds.Name
				}
			}
		}
		if len(g.DsIDs) == 0 {
			continue // 入口实例在而数据源行缺位（登记面未跑窗口）→ 不拦
		}
		return g, true
	}
	return nil, false
}

// enrichLink 读时派生关联状态：对端消失=broken；端点已变/对端非 running=stale 并给原因。
func (s *Server) enrichLink(l *model.ComponentLink) {
	if l.TargetKind == "datasource" && l.TargetDatasourceID != nil {
		s.enrichDatasourceLink(l)
		return
	}
	inst, err := s.DB.GetInstanceByID(l.TargetInstanceID)
	if err != nil || inst == nil {
		l.Status = model.LinkStatusBroken
		l.StaleReason = "对端实例已不存在（已卸载或登记被删除），请解绑或重新关联"
		return
	}
	l.TargetInstanceUp = inst.Status == "running"
	if h, herr := s.DB.GetHost(inst.HostID); herr == nil && h != nil {
		l.TargetHostName = h.Name
	}
	ep, _, derr := s.deriveInstanceEndpoint(inst)
	if derr == nil {
		l.CurrentEndpoint = ep
	}
	switch {
	case !l.TargetInstanceUp:
		l.Status = model.LinkStatusStale
		l.StaleReason = fmt.Sprintf("对端实例状态为 %s（非 running），数据可能无法送达", inst.Status)
	case ep != "" && ep != l.TargetEndpoint:
		l.Status = model.LinkStatusStale
		l.StaleReason = fmt.Sprintf("对端地址已变更：关联时 %s → 现行 %s，请重新保存关联以更新配置", l.TargetEndpoint, ep)
	default:
		l.Status = model.LinkStatusActive
	}
}

// enrichDatasourceLink 数据源目标的读时派生：数据源被删=broken；地址变/探活
// down/平台实例非 running=stale 给原因；探活 unknown 不动状态（数据源行本身
// 留灰显示，关联不冒充已验证也不冒充坏）。
func (s *Server) enrichDatasourceLink(l *model.ComponentLink) {
	ds, err := s.DB.GetDatasource(*l.TargetDatasourceID)
	if err != nil || ds == nil {
		l.Status = model.LinkStatusBroken
		l.StaleReason = "目标数据源已被删除，请解绑或重新关联"
		return
	}
	l.TargetName = ds.Name
	l.CurrentEndpoint = dsEndpointOf(ds)
	if ds.InstanceID != nil {
		if inst, ierr := s.DB.GetInstanceByID(*ds.InstanceID); ierr == nil && inst != nil {
			l.TargetInstanceUp = inst.Status == "running"
			if h, herr := s.DB.GetHost(inst.HostID); herr == nil && h != nil {
				l.TargetHostName = h.Name
			}
		}
	} else {
		l.TargetInstanceUp = ds.Status == model.DatasourceStatusUp
	}
	switch {
	case ds.InstanceID != nil && !l.TargetInstanceUp:
		l.Status = model.LinkStatusStale
		l.StaleReason = "数据源背后的平台实例非 running，数据可能无法送达"
	case l.CurrentEndpoint != "" && l.TargetEndpoint != "" && l.CurrentEndpoint != l.TargetEndpoint:
		l.Status = model.LinkStatusStale
		l.StaleReason = fmt.Sprintf("数据源地址已变更：关联时 %s → 现行 %s，请重新保存关联以更新配置", l.TargetEndpoint, l.CurrentEndpoint)
	case ds.Status == model.DatasourceStatusDown:
		l.Status = model.LinkStatusStale
		l.StaleReason = "数据源探活未通过：" + ds.LastError
	default:
		l.Status = model.LinkStatusActive
	}
}

func (s *Server) enrichLinks(links []model.ComponentLink) []model.ComponentLink {
	out := make([]model.ComponentLink, len(links))
	for i := range links {
		l := links[i]
		s.enrichLink(&l)
		out[i] = l
	}
	return out
}

// ---- 选项（已部署组件清单）----

type linkOptionOut struct {
	InstanceID   int64  `json:"instance_id"`
	ComponentKey string `json:"component_key"`
	HostID       int64  `json:"host_id"`
	HostName     string `json:"host_name"`
	Endpoint     string `json:"endpoint"`
	RenderedURL  string `json:"rendered_url"`
	Status       string `json:"status"`
	Selectable   bool   `json:"selectable"`
	Recommended  bool   `json:"recommended,omitempty"`
	// Selected 现行关联标记（向导改造包缺陷 C，2026-12-05）：请求带
	// source_host_id 时，命中该主机该字段现行关联的选项置 true——前端据此
	// 默认勾选「现有关联」，不再靠文案声称默认带出（实查未勾上即此缺口）。
	Selected bool   `json:"selected,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// 数据源目标（0027）：DatasourceID 非空表示这是数据源选项（InstanceID 为
	// 平台数据源的背后实例、无则为 0）；Origin=platform/manual；Name=数据源名。
	DatasourceID *int64 `json:"datasource_id,omitempty"`
	Origin       string `json:"origin,omitempty"`
	Name         string `json:"name,omitempty"`
}

// linksHashView 关联视图（进计划哈希）：键=hostID/componentKey/fieldID，
// 值=该字段全部关联的 rendered_url 排序后逗号拼接。无关联返回空 map——
// 口径与 DeployModesView 同：空视图不进哈希原文，不动既有计划的幂等键。
// 作用：关联变更（旗标型字段如 vmagent remoteWrite 不改任何配置文件）
// 也必须形成新计划，不许被同计划幂等回放吞掉。遍历面=全部已登记可关联
// 字段的源组件（与预览/建单的组件集口径无关，保证两处哈希一致）。
func (s *Server) linksHashView(hostIDs []int64, _ []string) map[string]string {
	view := map[string]string{}
	sourceKeys := make([]string, 0, len(linkSpecs))
	for k := range linkSpecs {
		sourceKeys = append(sourceKeys, k)
	}
	sort.Strings(sourceKeys)
	for _, hid := range hostIDs {
		for _, key := range sourceKeys {
			links, err := s.DB.ListLinksForSource(hid, key)
			if err != nil {
				continue
			}
			byField := map[string][]string{}
			for _, l := range links {
				byField[l.FieldID] = append(byField[l.FieldID], l.RenderedURL)
			}
			for field, urls := range byField {
				sort.Strings(urls)
				view[fmt.Sprintf("%d/%s/%s", hid, key, field)] = strings.Join(urls, ",")
			}
		}
	}
	return view
}

// handleComponentLinkOptions GET /api/component-links/options?source_component_key&field_id
func (s *Server) handleComponentLinkOptions(c *gin.Context) {
	srcKey, fieldID := c.Query("source_component_key"), c.Query("field_id")
	spec, ok := linkSpecFor(srcKey, fieldID)
	if !ok {
		errBody(c, http.StatusBadRequest, "bad_request", "该字段未登记可关联目标", nil)
		return
	}
	// 有数据源角色的字段只列数据源（0027 统一口径：平台实例以其数据源行
	// 出现，不再双列）；无角色的字段（storage_nodes 等集群内部面）仍列实例。
	_, hasDSRole := dsRoleFor(srcKey, fieldID)
	out := []linkOptionOut{}
	insts, err := s.DB.ListInstances()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if hasDSRole {
		insts = nil // 走下方数据源分支
	}
	for i := range insts {
		inst := insts[i]
		tpl, allowed := spec.Targets[inst.ComponentKey]
		if !allowed {
			continue
		}
		if model.IsDemoLabel(inst.HostName) {
			continue // 演示实例不进真实关联选项：演示数据不许冒充真实对端
		}
		ep, hostIP, derr := s.deriveInstanceEndpoint(&inst)
		o := linkOptionOut{InstanceID: inst.ID, ComponentKey: inst.ComponentKey,
			HostID: inst.HostID, HostName: inst.HostName, Endpoint: ep, Status: inst.Status}
		switch {
		case derr != nil:
			o.Reason = "端点派生失败"
		case ep == "":
			o.Reason = "端点缺位（主机 mgmt_ip 或注册表端口缺位）"
		case inst.Status != "running":
			o.Reason = fmt.Sprintf("实例状态 %s（非 running），不可选", inst.Status)
		default:
			o.Selectable = true
			o.Recommended = spec.Preferred != "" && inst.ComponentKey == spec.Preferred
			o.RenderedURL = renderLinkURL(tpl, ep, hostIP)
		}
		out = append(out, o)
	}
	// 数据源选项（0027 统一）：该字段有数据源角色时，数据源清单一并入选——
	// 平台登记的与手动登记的同列，状态如实带出（unknown 留灰、down 给原因，
	// 均可选：选不选由用户定，状态不许涂绿也不许假拦）。
	if role, ok := dsRoleFor(srcKey, fieldID); ok {
		// 先同步一次平台登记，保证刚部署完的实例立刻可选（周期调度之外的主动面）
		_, _ = dssvc.SyncPlatform(s.DB, nowMs())
		dss, derr := s.DB.ListDatasources()
		if derr == nil {
			for i := range dss {
				ds := dss[i]
				rendered := dsRenderedURL(role, &ds)
				if rendered == "" {
					continue // 该面地址缺位（如 vmselect 无写入面）不入此角色选项
				}
				o := linkOptionOut{
					ComponentKey: ds.Kind, Endpoint: dsEndpointOf(&ds),
					RenderedURL: rendered, Status: ds.Status, Selectable: true,
					DatasourceID: &ds.ID, Origin: ds.Origin, HostName: ds.Name, Name: ds.Name,
				}
				if ds.InstanceID != nil {
					o.InstanceID = *ds.InstanceID
					if inst, ierr := s.DB.GetInstanceByID(*ds.InstanceID); ierr == nil && inst != nil {
						o.HostID = inst.HostID
						o.HostName = inst.HostName
						o.Recommended = spec.Preferred != "" && inst.ComponentKey == spec.Preferred && inst.Status == "running"
						if inst.Status != "running" {
							o.Reason = fmt.Sprintf("背后实例状态 %s（非 running）", inst.Status)
						}
					}
				}
				if ds.Status == model.DatasourceStatusDown {
					o.Reason = "探活未通过：" + ds.LastError
				} else if ds.Status == model.DatasourceStatusUnknown {
					o.Reason = "尚未探活确认"
				}
				out = append(out, o)
			}
		}
	}
	// 现行关联标记：带 source_host_id 的请求按该主机该字段的现行关联行命中
	//（实例目标按 target_instance_id、数据源目标按 target_datasource_id）。
	if srcHostID, perr := strconv.ParseInt(c.Query("source_host_id"), 10, 64); perr == nil && srcHostID > 0 {
		if links, lerr := s.DB.ListLinksForField(srcHostID, srcKey, fieldID); lerr == nil {
			selInst := map[int64]bool{}
			selDS := map[int64]bool{}
			for _, l := range links {
				if l.TargetInstanceID > 0 {
					selInst[l.TargetInstanceID] = true
				}
				if l.TargetDatasourceID != nil {
					selDS[*l.TargetDatasourceID] = true
				}
			}
			for i := range out {
				if selInst[out[i].InstanceID] || (out[i].DatasourceID != nil && selDS[*out[i].DatasourceID]) {
					out[i].Selected = true
				}
			}
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Recommended != out[b].Recommended {
			return out[a].Recommended
		}
		if out[a].Selectable != out[b].Selectable {
			return out[a].Selectable
		}
		if out[a].ComponentKey != out[b].ComponentKey {
			return out[a].ComponentKey < out[b].ComponentKey
		}
		return out[a].HostName < out[b].HostName
	})
	resp := gin.H{"data": out, "multi": spec.Multi}
	if role, ok := dsRoleFor(srcKey, fieldID); ok {
		resp["ds_role"] = role // 前端据此出「＋添加数据源」入口与类型面
	}
	c.JSON(http.StatusOK, resp)
}

// handleComponentLinksList GET /api/component-links?source_host_id&source_component_key
func (s *Server) handleComponentLinksList(c *gin.Context) {
	hostID, err := strconv.ParseInt(c.Query("source_host_id"), 10, 64)
	if err != nil || hostID <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "source_host_id 必填", nil)
		return
	}
	links, err := s.DB.ListLinksForSource(hostID, c.Query("source_component_key"))
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": s.enrichLinks(links)})
}

// ---- 配置改写 ----

var remoteWriteURLRe = regexp.MustCompile(`https?://\S+`)

// rewriteRemoteWriteSection vmagent remote_write 段落重写：以现内容首个条目为模，
// 每目标 URL 复制一段；段落缺席且 urls 非空时在文末新建段；urls 为空时整段删除
// （解绑全部且关联前无原值时的还原形态）。
func rewriteRemoteWriteSection(content string, urls []string) (string, bool) {
	lines := strings.Split(content, "\n")
	start := -1
	for i, ln := range lines {
		if strings.TrimSpace(ln) == "remote_write:" {
			start = i
			break
		}
	}
	if start < 0 {
		if len(urls) == 0 {
			return content, true
		}
		var b strings.Builder
		b.WriteString(strings.TrimRight(content, "\n"))
		b.WriteString("\nremote_write:\n")
		for _, u := range urls {
			b.WriteString("  - url: " + u + "\n")
		}
		return strings.TrimRight(b.String(), "\n"), true
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		ln := lines[i]
		if ln != "" && !strings.HasPrefix(ln, " ") && !strings.HasPrefix(ln, "\t") {
			end = i
			break
		}
	}
	if len(urls) == 0 {
		// 整段删除（标题行+段体一并去掉）
		out := append([]string{}, lines[:start]...)
		out = append(out, lines[end:]...)
		return strings.Join(out, "\n"), true
	}
	section := lines[start+1 : end]
	// 条目切分：以「缩进 + - 」起始行分界
	var entries [][]string
	for _, ln := range section {
		trimmed := strings.TrimLeft(ln, " \t")
		if strings.HasPrefix(trimmed, "- ") || trimmed == "-" {
			entries = append(entries, []string{ln})
		} else if len(entries) > 0 {
			entries[len(entries)-1] = append(entries[len(entries)-1], ln)
		}
	}
	if len(entries) == 0 {
		return "", false
	}
	mold := entries[0]
	// 去掉模末尾空行，避免段间空行累积
	for len(mold) > 0 && strings.TrimSpace(mold[len(mold)-1]) == "" {
		mold = mold[:len(mold)-1]
	}
	if !remoteWriteURLRe.MatchString(strings.Join(mold, "\n")) {
		return "", false
	}
	var newSection []string
	for _, u := range urls {
		for _, ln := range mold {
			newSection = append(newSection, remoteWriteURLRe.ReplaceAllString(ln, u))
		}
	}
	out := append([]string{}, lines[:start+1]...)
	out = append(out, newSection...)
	out = append(out, lines[end:]...)
	return strings.Join(out, "\n"), true
}

// composeLinkedContent 按 Compose 规则把目标 URL 集写进配置全文。
// Compose=flag 的字段不落配置文件（旗标型），内容原样返回——关联的生效面在
// 部署渲染（docker 引擎按 component_links 生成旗标）与计划哈希（关联入哈希）。
func composeLinkedContent(sourceKey, fieldID, compose, content string, urls []string) (string, bool) {
	switch compose {
	case "flag":
		return content, true
	case "block":
		return rewriteRemoteWriteSection(content, urls)
	case "csv":
		return applyWizardField(sourceKey, content, fieldID, strings.Join(urls, ","))
	default:
		if len(urls) != 1 {
			return "", false
		}
		if next, ok := applyWizardField(sourceKey, content, fieldID, urls[0]); ok {
			return next, true
		}
		// 字段在当前内容里真缺席（如 telegraf pull 形态的 telegraf.conf 没有
		// url 行——写入指向靠 vmagent 抓取 :9273 后由其 remote_write 落地，
		// 本文件不承载该字段）：关联行本身即状态（configgen 生成时按关联
		// 渲染），内容原样返回、不拦关联保存。字段在场却改写失败仍判败
		// （同模式提取得到值即属此列，applyWizardField 不会无故失败）。
		if extractFieldValue(sourceKey, fieldID, content) == "" {
			return content, true
		}
		return "", false
	}
}

// extractFieldValue 现内容里字段的当前值（block 取首段 URL）。
func extractFieldValue(sourceKey, fieldID, content string) string {
	for _, f := range extractWizardFields(sourceKey, content, nil, nil) {
		if f.ID == fieldID {
			return f.Value
		}
	}
	return ""
}

type linkApplyRequest struct {
	SourceHostID        int64   `json:"source_host_id"`
	SourceComponentKey  string  `json:"source_component_key"`
	FieldID             string  `json:"field_id"`
	Content             string  `json:"content"`
	TargetInstanceIDs   []int64 `json:"target_instance_ids"`
	TargetDatasourceIDs []int64 `json:"target_datasource_ids"`
	// CredentialID ：关联行直挂凭据（可空）——本字段全部关联行共享，
	// 渲染解析序中优先于目标数据源凭据（无数据源可依时的兜底事实源）。
	CredentialID *int64 `json:"credential_id"`
}

// handleComponentLinkApply POST /api/component-links/apply 勾选保存：
// 校验目标→拼地址→改写配置→落库→同步图边，返回新全文与关联清单。
func (s *Server) handleComponentLinkApply(c *gin.Context) {
	var req linkApplyRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.SourceHostID <= 0 || req.Content == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "请求体不合法（source_host_id/content 必填）", nil)
		return
	}
	spec, ok := linkSpecFor(req.SourceComponentKey, req.FieldID)
	if !ok {
		errBody(c, http.StatusBadRequest, "bad_request", "该字段未登记可关联目标", nil)
		return
	}
	if req.CredentialID != nil {
		cred, cerr := s.DB.GetCredentialFullByID(*req.CredentialID)
		if cerr != nil || cred == nil {
			errBody(c, http.StatusUnprocessableEntity, "credential_not_found",
				fmt.Sprintf("直挂凭据 %d 不存在", *req.CredentialID), nil)
			return
		}
	}
	total := len(req.TargetInstanceIDs) + len(req.TargetDatasourceIDs)
	if !spec.Multi && total > 1 {
		errBody(c, http.StatusBadRequest, "bad_request", "该字段只支持单选对端", nil)
		return
	}
	if total == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "至少选择一个对端（全部解绑请逐条解绑）", nil)
		return
	}
	// 目标校验：存在、组件在允许集、状态 running、端点可派生
	type resolved struct {
		inst     *model.ComponentInstance
		endpoint string
		url      string
		dsID     *int64 // 数据源目标时非空
		compKey  string // 数据源目标的展示键（平台=背后实例组件键；手动=数据源类型）
		hostID   int64
		label    string // 展示名（数据源名或组件@主机；守卫拦截语用）
	}
	targets := make([]resolved, 0, total)
	for _, id := range req.TargetInstanceIDs {
		inst, err := s.DB.GetInstanceByID(id)
		if err != nil || inst == nil {
			errBody(c, http.StatusConflict, "conflict", fmt.Sprintf("对端实例 %d 不存在", id), nil)
			return
		}
		tpl, allowed := spec.Targets[inst.ComponentKey]
		if !allowed {
			errBody(c, http.StatusConflict, "conflict", fmt.Sprintf("组件 %s 不是该字段的合法对端", inst.ComponentKey), nil)
			return
		}
		if inst.Status != "running" {
			errBody(c, http.StatusConflict, "conflict",
				fmt.Sprintf("对端 %s@%s 状态为 %s（非 running），不可关联", inst.ComponentKey, inst.HostName, inst.Status), nil)
			return
		}
		ep, hostIP, derr := s.deriveInstanceEndpoint(inst)
		if derr != nil || ep == "" {
			errBody(c, http.StatusConflict, "conflict",
				fmt.Sprintf("对端 %s@%s 端点缺位（mgmt_ip 或注册表端口缺位），不可关联", inst.ComponentKey, inst.HostName), nil)
			return
		}
		targets = append(targets, resolved{inst: inst, endpoint: ep, url: renderLinkURL(tpl, ep, hostIP), compKey: inst.ComponentKey, hostID: inst.HostID,
			label: fmt.Sprintf("%s@%s", inst.ComponentKey, inst.HostName)})
	}
	// 数据源目标（0027）：按字段角色校验类型面、渲染地址；状态如实——
	// down/unknown 不拦选择（用户拍板口径：状态留灰是显示口径，不是假拦），
	// 但平台数据源背后实例非 running 时与实例目标同规矩拦下。
	if len(req.TargetDatasourceIDs) > 0 {
		role, ok := dsRoleFor(req.SourceComponentKey, req.FieldID)
		if !ok {
			errBody(c, http.StatusBadRequest, "bad_request", "该字段不接受数据源目标", nil)
			return
		}
		for _, id := range req.TargetDatasourceIDs {
			ds, err := s.DB.GetDatasource(id)
			if err != nil || ds == nil {
				errBody(c, http.StatusConflict, "conflict", fmt.Sprintf("数据源 %d 不存在", id), nil)
				return
			}
			rendered := dsRenderedURL(role, ds)
			if rendered == "" {
				errBody(c, http.StatusConflict, "conflict",
					fmt.Sprintf("数据源「%s」没有该字段需要的地址面（类型 %s）", ds.Name, ds.Kind), nil)
				return
			}
			r := resolved{endpoint: dsEndpointOf(ds), url: rendered, dsID: &ds.ID, compKey: ds.Kind, label: ds.Name}
			if ds.InstanceID != nil {
				inst, ierr := s.DB.GetInstanceByID(*ds.InstanceID)
				if ierr != nil || inst == nil {
					errBody(c, http.StatusConflict, "conflict",
						fmt.Sprintf("数据源「%s」背后的平台实例已不存在", ds.Name), nil)
					return
				}
				if inst.Status != "running" {
					errBody(c, http.StatusConflict, "conflict",
						fmt.Sprintf("数据源「%s」背后实例状态为 %s（非 running），不可关联", ds.Name, inst.Status), nil)
					return
				}
				r.inst = inst
				r.compKey = inst.ComponentKey
				r.hostID = inst.HostID
			}
			targets = append(targets, r)
		}
	}
	//  集群入口守卫（2026-11-29 数据面口径：集群对外只留 vmauth 一个口）：
	// 集群成员主机的写入面关联，目标必须为本组 vmauth 数据源（实例目标=本组
	// vmauth 实例的 0027 前旧式兼容面），否则 apply 显式拦截——不许直连成员口、
	// 别组入口或单机版。裁决=显式拦截而非静默改指：关联面既有语义是「用户拍板」
	// （状态异常不假拦、地址变更 stale 明示不静默改），静默改指违背该语义；且组
	// 入口数据源行缺位时改指无从改起，拦截给出明确出路（改选组 vmauth 数据源）。
	// 非集群主机、组无 vmauth 入口、入口行未落地的过渡窗口均不触发（零影响面
	// 与窗口口径见 内部台账）。
	if clusterEntryGuardField(req.SourceComponentKey, req.FieldID) {
		if g, ok := s.groupVMAuthForHost(req.SourceHostID); ok {
			for i := range targets {
				t := &targets[i]
				if (t.dsID != nil && g.DsIDs[*t.dsID]) ||
					(t.dsID == nil && t.inst != nil && g.InstIDs[t.inst.ID]) {
					continue
				}
				errBody(c, http.StatusConflict, "cluster_entry_guard", fmt.Sprintf(
					"集群成员主机的写入面关联必须走本组 vmauth 入口：本主机属于集群组 #%d，"+
						"组 vmauth 数据源为「%s」；当前目标「%s」不是本组入口"+
						"（集群对外只留 vmauth 一个口，平台内任何组件接集群一律以 vmauth 为入口）予以拦截——"+
						"请在关联面改选组 vmauth 数据源后重新保存关联。",
					g.GroupID, g.DisplayName, t.label), nil)
				return
			}
		}
	}
	urls := make([]string, 0, len(targets))
	for _, t := range targets {
		urls = append(urls, t.url)
	}
	next, ok := composeLinkedContent(req.SourceComponentKey, req.FieldID, spec.Compose, req.Content, urls)
	if !ok {
		errBody(c, http.StatusBadRequest, "bad_request", "配置改写失败（字段模式未命中当前内容）", nil)
		return
	}
	// prior：已有联时沿用最初原值，不许被关联值覆盖
	prior := extractFieldValue(req.SourceComponentKey, req.FieldID, req.Content)
	existing, _ := s.DB.ListLinksForField(req.SourceHostID, req.SourceComponentKey, req.FieldID)
	if len(existing) > 0 && existing[0].PriorValue != "" {
		prior = existing[0].PriorValue
	}
	srcInst, _ := s.DB.InstanceByHostKey(req.SourceHostID, req.SourceComponentKey)
	var srcInstID *int64
	if srcInst != nil {
		srcInstID = &srcInst.ID
	}
	links := make([]model.ComponentLink, 0, len(targets))
	for _, t := range targets {
		l := model.ComponentLink{
			SourceHostID: req.SourceHostID, SourceComponentKey: req.SourceComponentKey,
			SourceInstanceID: srcInstID, FieldID: req.FieldID,
			TargetHostID: t.hostID, TargetComponentKey: t.compKey,
			TargetEndpoint: t.endpoint, RenderedURL: t.url, PriorValue: prior,
			CredentialID: req.CredentialID,
		}
		if t.dsID != nil {
			l.TargetKind = "datasource"
			l.TargetDatasourceID = t.dsID
			if t.inst != nil {
				l.TargetInstanceID = t.inst.ID // 平台数据源回指实例（图边/哈希兼容）
			}
		} else {
			l.TargetKind = "instance"
			l.TargetInstanceID = t.inst.ID
		}
		links = append(links, l)
	}
	if err := s.DB.ReplaceLinksForField(req.SourceHostID, req.SourceComponentKey, req.FieldID, links); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	// 图边同步：删已移除目标的边、补现集合的边（源实例未部署时留待部署回写补齐；
	// 手动数据源无背后实例、无边可画，不入图）
	if srcInst != nil {
		kept := map[int64]bool{}
		for _, t := range targets {
			if t.inst == nil {
				continue
			}
			kept[t.inst.ID] = true
			_ = s.DB.UpsertAssociationEdge(srcInst.ID, t.inst.ID, req.FieldID)
		}
		for _, old := range existing {
			if old.TargetInstanceID > 0 && !kept[old.TargetInstanceID] {
				_ = s.DB.DeleteAssociationEdge(srcInst.ID, old.TargetInstanceID, req.FieldID)
			}
		}
	}
	saved, _ := s.DB.ListLinksForField(req.SourceHostID, req.SourceComponentKey, req.FieldID)
	c.JSON(http.StatusOK, gin.H{"content": next, "links": s.enrichLinks(saved)})
}

type linkUnbindRequest struct {
	LinkID  int64  `json:"link_id"`
	Content string `json:"content"`
}

// handleComponentLinkUnbind POST /api/component-links/unbind 解绑一条：
// 剩余目标重组配置；无剩余时回到关联前的原值（prior）。返回新全文。
func (s *Server) handleComponentLinkUnbind(c *gin.Context) {
	var req linkUnbindRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.LinkID <= 0 || req.Content == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "请求体不合法（link_id/content 必填）", nil)
		return
	}
	link, err := s.DB.GetLink(req.LinkID)
	if err != nil || link == nil {
		errBody(c, http.StatusNotFound, "not_found", "关联不存在", nil)
		return
	}
	spec, _ := linkSpecFor(link.SourceComponentKey, link.FieldID)
	siblings, _ := s.DB.ListLinksForField(link.SourceHostID, link.SourceComponentKey, link.FieldID)
	remaining := make([]model.ComponentLink, 0, len(siblings))
	for _, sib := range siblings {
		if sib.ID != link.ID {
			remaining = append(remaining, sib)
		}
	}
	var next string
	var ok bool
	if spec.Compose == "flag" {
		next, ok = req.Content, true // 旗标型字段不落配置文件，解绑只删关联
	} else if len(remaining) > 0 {
		urls := make([]string, 0, len(remaining))
		for _, r := range remaining {
			urls = append(urls, r.RenderedURL)
		}
		next, ok = composeLinkedContent(link.SourceComponentKey, link.FieldID, spec.Compose, req.Content, urls)
	} else if spec.Compose == "block" {
		if link.PriorValue == "" {
			next, ok = rewriteRemoteWriteSection(req.Content, nil)
		} else {
			next, ok = rewriteRemoteWriteSection(req.Content, []string{link.PriorValue})
		}
	} else if link.PriorValue == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "关联前该字段无原值，解绑后无缺省可回，请先手动处理该字段再解绑", nil)
		return
	} else {
		next, ok = applyWizardField(link.SourceComponentKey, req.Content, link.FieldID, link.PriorValue)
	}
	if !ok {
		errBody(c, http.StatusBadRequest, "bad_request", "解绑回写失败（字段模式未命中当前内容）", nil)
		return
	}
	if err := s.DB.DeleteLink(link.ID); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if srcInst, _ := s.DB.InstanceByHostKey(link.SourceHostID, link.SourceComponentKey); srcInst != nil {
		_ = s.DB.DeleteAssociationEdge(srcInst.ID, link.TargetInstanceID, link.FieldID)
	}
	saved, _ := s.DB.ListLinksForField(link.SourceHostID, link.SourceComponentKey, link.FieldID)
	c.JSON(http.StatusOK, gin.H{"content": next, "links": s.enrichLinks(saved)})
}
