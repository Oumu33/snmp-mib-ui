// datasources.go —— 数据源统一服务（0027）：平台实例自动登记、探活派生状态。
// 同步器按实例现状维护 origin=platform 行（地址随端点派生走，与关联面同口径：
// 端点指向覆盖 > mgmt_ip+注册表首端口）；探活只认真实 HTTP 结果，未探/探不到
// 不许标 up——unknown 留灰、down 明示原因。
package datasources

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// componentKind 平台组件 → 数据源类型与登记资格。
// 2026-11-29 数据面口径收口：集群对外只留 vmauth 一个口——成员口
// （vmselect/vminsert/vmstorage，storage/insert/select 角色）不许成为可选数据源，
// 一律不登记；集群侧只登记 vmauth（auth 角色实例）。单机 victoria-metrics、
// prometheus、日志类（victoria-logs/loki）登记资格不变。
var componentKind = map[string]string{
	"vmauth":           model.DatasourceKindVictoriaMetrics,
	"victoria-metrics": model.DatasourceKindVictoriaMetrics,
	"prometheus":       model.DatasourceKindPrometheus,
	"victoria-logs":    model.DatasourceKindVictoriaLogs,
	"loki":             model.DatasourceKindLoki,
}

// ComponentKind 组件是否可登记为数据源及其类型。
func ComponentKind(componentKey string) (string, bool) {
	k, ok := componentKind[componentKey]
	return k, ok
}

// deriveEndpoint 与关联面同口径的端点派生（覆盖 > mgmt_ip+注册表首端口）。
func deriveEndpoint(db *repo.DB, inst *model.ComponentInstance) (string, error) {
	if p, err := db.OverrideForInstance(inst.HostID, inst.ID, inst.ComponentKey); err != nil {
		return "", err
	} else if p != nil {
		return p.Endpoint, nil
	}
	h, err := db.GetHost(inst.HostID)
	if err != nil || h == nil {
		return "", err
	}
	comp, err := db.GetComponentByKey(inst.ComponentKey)
	if err != nil || comp == nil {
		return "", err
	}
	port := 0
	for _, pe := range comp.Ports {
		if pe.Port > 0 {
			port = pe.Port
			break
		}
	}
	//  组隔离：实例落位名带 -g<base> 后缀（容器名/单元名）时端点端口按
	// 隔离基偏移——落位名是部署引擎按组隔离基写的，与 derive 同源同口径。
	if base := isolationBaseOfInstance(inst); base > 0 {
		port += base * 100
	}
	if h.MgmtIP == "" || port == 0 {
		return "", nil
	}
	return fmt.Sprintf("%s:%d", h.MgmtIP, port), nil
}

// isolationBaseOfInstance 从实例落位名解析组隔离基（mibui-<key>-g<base>/
// mibui-<key>-g<base>.service）；无后缀=0（存量口径）。
func isolationBaseOfInstance(inst *model.ComponentInstance) int {
	name := inst.ContainerName
	if name == "" {
		name = inst.UnitName
	}
	i := strings.LastIndex(name, "-g")
	if i < 0 {
		return 0
	}
	tail := strings.TrimSuffix(name[i+2:], ".service")
	n, err := strconv.Atoi(tail)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// DeriveURLs 按组件键从端点派生数据源的查询面/写入面地址。
// vminsert 只有写入面：base_url 留空，查询角色的选择器据此跳过。
func DeriveURLs(componentKey, endpoint string) (baseURL, writeURL string) {
	ep := "http://" + endpoint
	switch componentKey {
	case "vmauth":
		return ep + "/select/0/prometheus", ep + "/insert/0/prometheus/api/v1/write"
	case "vmselect":
		return ep + "/select/0/prometheus", ""
	case "vminsert":
		return "", ep + "/insert/0/prometheus/api/v1/write"
	case "victoria-metrics", "prometheus":
		return ep, ep + "/api/v1/write"
	default: // victoria-logs / loki
		return ep, ""
	}
}

// SyncPlatform 把可登记实例同步为 platform 数据源行；实例消失/变演示则摘除。
// 返回登记行数。地址每次按现行端点重派生——对端换址后数据源跟着变，
// 关联读时比对快照判 stale 的口径不变。
// 2026-11-29 口径：可登记集合收口为「集群只登记 vmauth 口」后，成员口
// 的存量 platform 行（审计实例：id 4/10/12）在本函数的摘除段按平台正路退出——
// 不许直连 DB 删行；摘除前置条件（关联占用检查等）见 内部台账。
func SyncPlatform(db *repo.DB, now int64) (int, error) {
	insts, err := db.ListInstances()
	if err != nil {
		return 0, err
	}
	seen := map[int64]bool{}
	count := 0
	for i := range insts {
		inst := insts[i]
		kind, ok := ComponentKind(inst.ComponentKey)
		if !ok {
			continue
		}
		if model.IsDemoLabel(inst.HostName) {
			continue // 演示实例不登记：演示数据不许冒充真实数据源
		}
		if inst.Status == model.InstanceUndeployed {
			continue // F-D3：已退役实例不登记——端点已失效，留行只会探 down；
			// 摘除段随后按平台正路清其存量 platform 行（ds 14 同形态）。
		}
		ep, derr := deriveEndpoint(db, &inst)
		if derr != nil || ep == "" {
			continue
		}
		base, write := DeriveURLs(inst.ComponentKey, ep)
		name := fmt.Sprintf("%s @ %s", inst.ComponentKey, inst.HostName)
		// F-D3：去重命名按组/端口推广到全部登记面——同名行被另一实例占用时
		// （无论本实例已有行还是新建）一律加实例号后缀；旧口径只在新建时查撞名，
		// 更新面会把已带后缀的行改回原名、撞 UNIQUE 致整轮同步中断（inst 90
		// 的 ds 21 每 30s 一次、366 次实锤，同步+探活全轮停摆）。
		if clash, _ := db.GetDatasourceByName(name); clash != nil && (clash.InstanceID == nil || *clash.InstanceID != inst.ID) {
			name = fmt.Sprintf("%s #%d", name, inst.ID)
		}
		ds := &model.Datasource{
			Name: name, Kind: kind, BaseURL: base, WriteURL: write,
			AuthType: "none", Origin: model.DatasourceOriginPlatform,
			InstanceID: &inst.ID, Status: model.DatasourceStatusUnknown,
			CreatedAt: now, UpdatedAt: now,
		}
		// ：集群组 vmauth 数据源自动挂组只读凭据（消费侧凭据单一事实源；
		// 已有行已挂凭据时不覆盖——人工改挂优先，组凭据轮换不自动跟随）。
		if inst.ComponentKey == "vmauth" {
			if membership, merr := db.ClusterMembership(); merr == nil {
				if gid, ok := membership[fmt.Sprintf("%d|vmauth", inst.HostID)]; ok {
					if g, gerr := db.GetClusterDeployGroup(gid); gerr == nil && g != nil {
						credID := g.AuthReadCredentialID
						if credID == nil {
							credID = g.AuthCredentialID // 旧组未分用户：组凭据即读写凭据
						}
						if credID != nil {
							if ex, _ := db.GetDatasourceByInstance(inst.ID); ex == nil || ex.CredentialID == nil {
								ds.AuthType = "basic"
								ds.CredentialID = credID
							}
						}
					}
				}
			}
		}
		if err := db.UpsertPlatformDatasource(ds); err != nil {
			return count, err
		}
		seen[inst.ID] = true
		count++
	}
	// 摘除：platform 行的实例已不在可登记集合
	all, err := db.ListDatasources()
	if err != nil {
		return count, err
	}
	for _, ds := range all {
		if ds.Origin == model.DatasourceOriginPlatform && ds.InstanceID != nil && !seen[*ds.InstanceID] {
			_ = db.DeleteDatasource(ds.ID)
		}
	}
	return count, nil
}

// probeURL 探活地址：指标类走即时查询 up；日志类走各自健康端点；
// 只有写入面的（vminsert）探其 /health。
func probeURL(ds *model.Datasource) string {
	switch {
	case model.IsMetricsKind(ds.Kind) && ds.BaseURL != "":
		return strings.TrimRight(ds.BaseURL, "/") + "/api/v1/query?query=up"
	case model.IsMetricsKind(ds.Kind):
		if u, err := url.Parse(ds.WriteURL); err == nil && u.Host != "" {
			return u.Scheme + "://" + u.Host + "/health"
		}
		return ""
	case ds.Kind == model.DatasourceKindLoki:
		return strings.TrimRight(ds.BaseURL, "/") + "/ready"
	default:
		return strings.TrimRight(ds.BaseURL, "/") + "/health"
	}
}

var probeClient = &http.Client{Timeout: 4 * time.Second}

// ProbeOne 真探一个数据源并回写状态。401 单独口径：端点活着但要认证，
// 探活未带凭据——状态留 unknown 并注明，不许冒充 down 也不许涂绿。
// ：数据源 auth_type=basic 且挂凭据时探活带 Basic Auth（mk 为 nil 或
// 解密失败时退回未带凭据口径并在注记里如实写明）。
func ProbeOne(ctx context.Context, db *repo.DB, mk *masterkey.Manager, ds *model.Datasource, now int64) {
	target := probeURL(ds)
	if target == "" {
		_ = db.UpdateDatasourceProbe(ds.ID, model.DatasourceStatusUnknown, "探活地址无从派生（地址缺位）", now)
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		_ = db.UpdateDatasourceProbe(ds.ID, model.DatasourceStatusDown, "探活地址非法："+err.Error(), now)
		return
	}
	authNote := ""
	if ds.AuthType == "basic" && ds.CredentialID != nil {
		switch {
		case mk == nil:
			authNote = "（数据源带凭据但探活无解密通道，未带凭据）"
		default:
			if full, gerr := db.GetCredentialFullByID(*ds.CredentialID); gerr == nil && full != nil {
				if plain, derr := mk.DecryptWithAudit(db, nil, "datasource-prober",
					model.AuditTargetCredential, fmt.Sprintf("%d", *ds.CredentialID), full.SecretEnc); derr == nil {
					if u, p, ok := strings.Cut(string(plain), ":"); ok {
						req.SetBasicAuth(u, p)
						authNote = "（已带数据源凭据）"
					}
				} else {
					authNote = "（数据源凭据解密失败，未带凭据）"
				}
			}
		}
	}
	resp, err := probeClient.Do(req)
	if err != nil {
		_ = db.UpdateDatasourceProbe(ds.ID, model.DatasourceStatusDown, "探活连接失败："+trimErr(err), now)
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		_ = db.UpdateDatasourceProbe(ds.ID, model.DatasourceStatusUnknown,
			fmt.Sprintf("端点要求认证（HTTP %d）%s——状态未定", resp.StatusCode, authNote), now)
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		_ = db.UpdateDatasourceProbe(ds.ID, model.DatasourceStatusUp, "", now)
	default:
		_ = db.UpdateDatasourceProbe(ds.ID, model.DatasourceStatusDown,
			fmt.Sprintf("探活 HTTP %d", resp.StatusCode), now)
	}
}

func trimErr(err error) string {
	s := err.Error()
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

// ProbeAll 同步平台行后全量探活（周期调度与手动刷新共用）。
func ProbeAll(ctx context.Context, db *repo.DB, mk *masterkey.Manager, now int64) error {
	if _, err := SyncPlatform(db, now); err != nil {
		return err
	}
	all, err := db.ListDatasources()
	if err != nil {
		return err
	}
	sem := make(chan struct{}, 8)
	done := make(chan struct{}, len(all))
	for i := range all {
		ds := all[i]
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; done <- struct{}{} }()
			ProbeOne(ctx, db, mk, &ds, now)
		}()
	}
	for range all {
		<-done
	}
	return nil
}
