// cmd/graphfixture —— 链路图验收夹具（隔离实例专用，非生产路径）。
//
// 用途：在隔离平台实例（新端口新库）上，把 内部台账 事实表的 真机账
// 镜像进图域，供 /api/graph 两视图回填验收（内部台账）。三段职责：
//
//  1. 实例行：调 repo.UpsertInstanceForDeploy——部署成功回写实例的生产同一入口（status=running
//     与 真机 实况一致）；
//  2. 主机/组件实例图节点：按 repo/graph_projection.go（部署回写投影，主线在途改动）同语义写入
//     ——夹具自带 SQL 以免对在途符号的构建耦合，语义漂移须两处同批改；
//  3. 关系边不在此代拟：组件依赖 config_ref 边归部署回写通道（engine.writeBackInstances）在
//     真实部署时自建；五条真实关系边由拓扑快照导入通道（POST /api/topology/ingest）承载。
//
// 口径注记：syslog-ng 实例行按事实表 §3「真机在跑、平台账面缺失（数据错 R-1）」与 §4a
// 「+syslog-ng 后 16」补入——是夹具镜像 真机 实况，不是部署回写，也不代表本实例执行过部署。
package main

import (
	"flag"
	"fmt"
	"log"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func nowMs() int64 { return time.Now().UTC().UnixMilli() }

// fixtureInstance 夹具内的实例条目（不用主线在途的 repo.GraphProjectionInstance，免构建耦合）。
type fixtureInstance struct {
	id           int64
	componentKey string
}

// graphLayer 图层归属（与 repo/graph_projection.go layerOfComponent / seed layerOf 同表；
// 漂移须三处同批改）。
func graphLayer(key string) string {
	switch key {
	case "victoria-metrics":
		return "store"
	case "grafana":
		return "present"
	case "vmalert", "alertmanager":
		return "ingest"
	default:
		return "collect"
	}
}

func main() {
	dbPath := flag.String("db", "", "隔离实例 SQLite 路径（必填）")
	hostID := flag.Int64("host-id", 0, "主机 ID（必填）")
	hostName := flag.String("host-name", "", "主机名（host 节点 label）")
	instances := flag.String("instances", "", "逗号分隔组件键清单（事实表 §3 十五件 + syslog-ng）")
	deployRoot := flag.String("deploy-root", "/opt/mibui-testbed", "部署根目录（事实表口径）")
	flag.Parse()
	if *dbPath == "" || *hostID <= 0 || *hostName == "" || *instances == "" {
		log.Fatal("用法: graphfixture -db <路径> -host-id <ID> -host-name <名> -instances <键,键,…>")
	}
	db, err := repo.Open(*dbPath)
	if err != nil {
		log.Fatalf("开库失败: %v", err)
	}
	defer db.Close()

	// 1) 实例行（生产同款 UpsertInstanceForDeploy：同 (component_id, host_id) 幂等 upsert）
	insts := make([]fixtureInstance, 0, 16)
	for _, key := range strings.Split(*instances, ",") {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		comp, err := db.GetComponentByKey(key)
		if err != nil {
			log.Fatalf("组件 %s 读取失败: %v", key, err)
		}
		if comp == nil {
			log.Fatalf("组件 %s 不在注册表（夹具只镜像在册组件，不虚构）", key)
		}
		// 与 engine.writeBackInstances 同口径：数据面适用组件 pull，否则 na
		dataMode := "na"
		if comp.DataModeApplies == 1 {
			dataMode = model.DataModePull
		}
		instID, err := db.UpsertInstanceForDeploy(comp.ID, *hostID, dataMode,
			"mibui-"+key+".service", "", model.InstanceRunning, *deployRoot)
		if err != nil {
			log.Fatalf("实例回写失败（组件 %s）: %v", key, err)
		}
		insts = append(insts, fixtureInstance{id: instID, componentKey: key})
	}

	// 2) 主机/组件实例图节点（与 repo/graph_projection.go 同语义：ON CONFLICT(kind,ref_id) DO NOTHING，
	//    label=真实键名/主机名，无演示前缀；状态不落库——查询侧无 health_observations 一律 unknown）
	hostRef := fmt.Sprintf("host:%d", *hostID)
	if _, err := db.Exec(`INSERT INTO graph_nodes(kind,ref_id,label,layer,host_id,created_at,updated_at)
	    VALUES('host',?,?,NULL,?,?,?) ON CONFLICT(kind,ref_id) DO NOTHING`,
		hostRef, *hostName, *hostID, nowMs(), nowMs()); err != nil {
		log.Fatalf("host 节点写入失败: %v", err)
	}
	for _, in := range insts {
		ref := fmt.Sprintf("component_instance:%d", in.id)
		if _, err := db.Exec(`INSERT INTO graph_nodes(kind,ref_id,label,layer,host_id,created_at,updated_at)
		    VALUES('component_instance',?,?,?,?,?,?) ON CONFLICT(kind,ref_id) DO NOTHING`,
			ref, in.componentKey, graphLayer(in.componentKey), *hostID, nowMs(), nowMs()); err != nil {
			log.Fatalf("实例节点写入失败（%s）: %v", in.componentKey, err)
		}
	}

	// 3) 结果对账输出（实例行/节点计数如实打印，供验收留证）
	var nInst, nNodeHost, nNodeInst int
	if err := db.QueryRow(`SELECT COUNT(*) FROM component_instances WHERE host_id=?`, *hostID).Scan(&nInst); err != nil {
		log.Fatalf("实例计数失败: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM graph_nodes WHERE kind='host' AND ref_id=?`, hostRef).Scan(&nNodeHost); err != nil {
		log.Fatalf("host 节点计数失败: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM graph_nodes WHERE kind='component_instance' AND host_id=?`, *hostID).Scan(&nNodeInst); err != nil {
		log.Fatalf("实例节点计数失败: %v", err)
	}
	fmt.Printf("graphfixture 完成：实例行 %d（host_id=%d）、host 节点 %d、实例节点 %d（本批 %d 件：%s）\n",
		nInst, *hostID, nNodeHost, nNodeInst, len(insts), strings.Join(keysOf(insts), ","))
}

func keysOf(in []fixtureInstance) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		out = append(out, v.componentKey)
	}
	return out
}
