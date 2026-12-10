// cluster_verdict.go —— 集群级终判（M-03 缺口批 ③；任务书 CLUSTER-TEMPLATE-PACKAGE）。
// 整组健康合成——quorum 在线、分片覆盖完整、副本数达标三者齐备才判整组可用；
// 任一节点状态未知，整组不涂绿（承平台「状态未知不许涂绿」口径）。
//
//	条件A quorum_online：insert/select/storage 三角色各在线节点 ≥ 多数派 ceil(n/2)（服务能力底线）；
//	条件B shard_coverage：分片与 vmstorage 节点一一对应（分片数=storage 角色节点数，建档闸锁定），
//	  每个登记分片对应的 vmstorage 在线才算覆盖——任一分片失联即覆盖不完整（数据面该分片不可查）；
//	条件C replica_ok：在线 storage 节点数 ≥ 副本因子（写路径可满足 -replicationFactor 副本落点）。
//
// 探针三态：up=200；down=可判不健康（非 200 应答/连接拒绝——主机可达而服务不在）；
//
//	unknown=不可判定（超时/不可达/链路错误）——unknown 不冒充 down，逐节点显形并整组不涂绿。
package deploy

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"syscall"
	"time"

	"mibui-fusion/backend/internal/model"
)

// clusterProbePort 角色 → 终判探针端口（注册表定版 HTTP 管理口：8480/8481/8482/8427）。
var clusterProbePort = map[string]int{
	model.ClusterRoleInsert:  8480,
	model.ClusterRoleSelect:  8481,
	model.ClusterRoleStorage: 8482,
	model.ClusterRoleAuth:    8427,
}

// ClusterProber 终判探针源（单测注入 fake；生产缺省 HTTP 探针）。
type ClusterProber interface {
	Probe(ctx context.Context, url string) model.ClusterEndpointProbe
}

// HTTPClusterProber 缺省探针：GET /health，4s 超时；分类口径见包注释（unknown 不冒充 down）。
type HTTPClusterProber struct {
	Client *http.Client
}

func (p *HTTPClusterProber) client() *http.Client {
	if p != nil && p.Client != nil {
		return p.Client
	}
	return &http.Client{Timeout: 4 * time.Second}
}

func (p *HTTPClusterProber) Probe(ctx context.Context, url string) model.ClusterEndpointProbe {
	pr := model.ClusterEndpointProbe{URL: url, State: model.ClusterProbeUnknown}
	t0 := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		pr.Err = err.Error()
		pr.ElapsedMS = time.Since(t0).Milliseconds()
		return pr
	}
	resp, err := p.client().Do(req)
	pr.ElapsedMS = time.Since(t0).Milliseconds()
	if err != nil {
		// 分类：连接拒绝=主机可达而服务不在（down）；超时/不可达/其余链路错误=不可判定（unknown）。
		// ZV392 基线修复（可移植性）：Windows 上 Go 的 syscall.ECONNREFUSED 常量落在伪 POSIX
		// 空间（0x20000016），与 dial 实错误 Errno(10061)（WSAECONNREFUSED）不相等 → errors.Is
		// 恒 false，拒连误判 unknown（本包单测在 Windows 实证，探针实测 main 复现）；Linux
		// 目标机 errno 111 恒等、原判定不变。跨平台补 WSAECONNREFUSED(10061) 值域分支。
		if errors.Is(err, syscall.ECONNREFUSED) || isConnRefusedWin(err) {
			pr.State = model.ClusterProbeDown
			pr.Err = "connection refused"
		} else {
			pr.State = model.ClusterProbeUnknown
			pr.Err = err.Error()
		}
		return pr
	}
	defer func() { _ = resp.Body.Close() }()
	pr.HTTPStatus = resp.StatusCode
	if resp.StatusCode == http.StatusOK {
		pr.State = model.ClusterProbeUp
	} else {
		pr.State = model.ClusterProbeDown
		pr.Err = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	return pr
}

// RunClusterProbes 执行整组探针（每节点每角色一端点；URL=http://<mgmt_ip>:<port>/health）。
// hosts 与 spec.Nodes 按 host_id 对齐（缺失主机=unknown——状态未知不涂绿，不冒充 down）。
func RunClusterProbes(ctx context.Context, spec model.ClusterSpec, hosts []model.Host, prober ClusterProber, base int) []model.ClusterEndpointProbe {
	if prober == nil {
		prober = &HTTPClusterProber{}
	}
	hi := map[int64]model.Host{}
	for _, h := range hosts {
		hi[h.ID] = h
	}
	out := []model.ClusterEndpointProbe{}
	for i, n := range spec.Nodes {
		for _, role := range orderedRoles(n.Roles) {
			h, known := hi[n.HostID]
			url := ""
			if known {
				url = fmt.Sprintf("http://%s:%d/health", h.MgmtIP, ClusterPort(base, clusterProbePort[role]))
			}
			if !known || url == "" {
				out = append(out, model.ClusterEndpointProbe{
					NodeIndex: i, HostID: n.HostID, Role: role,
					Component: model.ClusterRoleComponent[role],
					State:     model.ClusterProbeUnknown, Err: "主机档案不可读（状态未知）",
				})
				continue
			}
			pr := prober.Probe(ctx, url)
			pr.NodeIndex, pr.HostID, pr.Role, pr.Component = i, n.HostID, role, model.ClusterRoleComponent[role]
			out = append(out, pr)
		}
	}
	return out
}

// orderedRoles 角色稳定定序（insert→select→storage→auth；防 map 遍历漂移）。
func orderedRoles(roles []string) []string {
	pri := map[string]int{model.ClusterRoleInsert: 0, model.ClusterRoleSelect: 1, model.ClusterRoleStorage: 2, model.ClusterRoleAuth: 3}
	type rp struct {
		r string
		p int
	}
	var arr []rp
	for _, r := range roles {
		arr = append(arr, rp{r, pri[r]})
	}
	sort.Slice(arr, func(i, j int) bool { return arr[i].p < arr[j].p })
	out := make([]string, 0, len(arr))
	for _, a := range arr {
		out = append(out, a.r)
	}
	return out
}

// EvaluateClusterVerdict 终判合成（纯函数；三条件逐项命名 + unknown 显形——单测锚点）。
func EvaluateClusterVerdict(spec model.ClusterSpec, probes []model.ClusterEndpointProbe) model.ClusterVerdict {
	// 逐角色在线计数（probe up 为唯一在线判据；down/unknown 都不计在线）
	total, online := map[string]int{}, map[string]int{}
	unknownHosts := map[int64]bool{}
	storageUp := map[int64]bool{} // host_id → storage 端点在线（分片覆盖/副本数判据）
	for _, pr := range probes {
		if pr.Role == "" {
			continue
		}
		total[pr.Role]++
		switch pr.State {
		case model.ClusterProbeUp:
			online[pr.Role]++
			if pr.Role == model.ClusterRoleStorage {
				storageUp[pr.HostID] = true
			}
		case model.ClusterProbeUnknown:
			unknownHosts[pr.HostID] = true
		}
	}
	v := model.ClusterVerdict{
		Conditions:   map[string]model.ClusterConditionResult{},
		UnknownNodes: []int64{},
		Probes:       probes,
		EvaluatedAt:  time.Now().UTC().UnixMilli(),
	}
	unknownHostsList := make([]int64, 0, len(unknownHosts))
	for hid := range unknownHosts {
		unknownHostsList = append(unknownHostsList, hid)
	}
	sort.Slice(unknownHostsList, func(i, j int) bool { return unknownHostsList[i] < unknownHostsList[j] })
	v.UnknownNodes = unknownHostsList

	// 条件A quorum 在线：每角色在线 ≥ ceil(n/2)
	condA := true
	detailA := []string{}
	for _, role := range []string{model.ClusterRoleInsert, model.ClusterRoleSelect, model.ClusterRoleStorage} {
		n := total[role]
		up := online[role]
		need := int(math.Ceil(float64(n) / 2))
		ok := up >= need && n > 0
		if !ok {
			condA = false
		}
		mark := "✗"
		if ok {
			mark = "✓"
		}
		detailA = append(detailA, fmt.Sprintf("%s 在线 %d/%d（多数派 %d）%s",
			model.ClusterRoleComponent[role], up, n, need, mark))
	}
	v.Conditions[model.ClusterCondQuorum] = model.ClusterConditionResult{OK: condA, Detail: strings.Join(detailA, "；")}

	// 条件B 分片覆盖完整：每个登记分片（=storage 角色节点，一一对应）对应 vmstorage 在线
	storageNodes := []int64{}
	for _, n := range spec.Nodes {
		for _, r := range n.Roles {
			if r == model.ClusterRoleStorage {
				storageNodes = append(storageNodes, n.HostID)
				break
			}
		}
	}
	sort.Slice(storageNodes, func(i, j int) bool { return storageNodes[i] < storageNodes[j] })
	missing := []int64{}
	for _, hid := range storageNodes {
		if !storageUp[hid] {
			missing = append(missing, hid)
		}
	}
	condB := len(missing) == 0 && len(storageNodes) == spec.Shards
	missingNote := ""
	if len(missing) > 0 {
		missingNote = fmt.Sprintf("；未覆盖分片 host_id=%v（该分片数据面不可查）", missing)
	}
	v.Conditions[model.ClusterCondShardCover] = model.ClusterConditionResult{
		OK: condB,
		Detail: fmt.Sprintf("分片 %d 个（storage 节点一一对应），在线覆盖 %d/%d%s",
			spec.Shards, len(storageNodes)-len(missing), len(storageNodes), missingNote)}

	// 条件C 副本数达标：在线 storage 节点 ≥ 副本因子（写路径可满足 rf 副本落点）
	onlineStorage := len(storageUp)
	condC := onlineStorage >= spec.ReplicationFactor
	cMark := "✗（写路径副本落点不足）"
	if condC {
		cMark = "✓"
	}
	v.Conditions[model.ClusterCondReplicaOK] = model.ClusterConditionResult{
		OK: condC,
		Detail: fmt.Sprintf("在线 storage %d 台 ≥ 副本因子 %d（-replicationFactor 在 vminsert 侧定）%s",
			onlineStorage, spec.ReplicationFactor, cMark)}

	green := condA && condB && condC && len(unknownHostsList) == 0
	if green {
		v.Overall = "green"
		v.Note = "整组可用（quorum 在线+分片覆盖完整+副本数达标三者齐备；无状态未知节点）"
	} else {
		v.Overall = "nongreen"
		note := "整组不涂绿（"
		reasons := []string{}
		if !condA {
			reasons = append(reasons, "quorum 在线未达标")
		}
		if !condB {
			reasons = append(reasons, "分片覆盖不完整")
		}
		if !condC {
			reasons = append(reasons, "副本数未达标")
		}
		if len(unknownHostsList) > 0 {
			reasons = append(reasons, fmt.Sprintf("节点状态未知 host_id=%v（状态未知不涂绿）", unknownHostsList))
		}
		note += strings.Join(reasons, "；") + "）"
		v.Note = note
	}
	return v
}

// isConnRefusedWin Windows 拒连判定：错误链携带 Errno(10061)（WSAECONNREFUSED）——Go 的
// Windows syscall.ECONNREFUSED 常量与实值不等（见上注释），按值域显式匹配。
func isConnRefusedWin(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && errno == 10061
}
