package configgen

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// TestGenerateIdempotentAcrossSecondBoundary R-12 回归：同入参跨 UTC 秒边界重复
// Generate 必须逐字节幂等（同版本、created=false）。修复前产物页头嵌秒级
// 「生成时刻」→ 跨秒哈希失配（ 服务层直调复现 G1≠G2）；修复后产物头
// 不含墙钟时刻，本测试以等秒翻转确定性覆盖原失败条件。
func TestGenerateIdempotentAcrossSecondBoundary(t *testing.T) {
	db := goldenDB(t)
	ts := int64(1735488000)
	tss := strconv.FormatInt(ts, 10)
	for _, q := range []string{
		`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		   VALUES(1,'golden-v2c','snmp_v2c',x'00414243','gr●●●●n(len=7)','active',` + tss + `,` + tss + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(1,'testbed-switch-01','127.0.0.1','v2c',1,1,1,'pull','access','switch',161,'unknown','incomplete',
		   ` + tss + `,` + tss + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("种子设备/凭据: %v", err)
		}
	}
	svc := New(db, model.BaselineExporterVersion, nil)
	instID := int64(1)
	verID := seedLockedVersion(t, db, 1, model.BaselineExporterVersion)
	req := &Request{Engine: model.GenEngineSnmpYml, DeviceIDs: []int64{1}, TargetInstanceID: &instID, VersionID: &verID}
	res, err := svc.Generate(req, repo.AuditActor{Name: "r12-test"})
	mustOK(t, "Generate", err)
	if res.Version == nil || !res.Created {
		t.Fatalf("首次生成应落新版本（created=true），实得 version=%v created=%v", res.Version, res.Created)
	}
	// 等到下一个 UTC 秒边界之后再生成——复现  的跨秒条件。
	sec := time.Now().Unix()
	for time.Now().Unix() == sec {
		time.Sleep(20 * time.Millisecond)
	}
	res2, err := svc.Generate(req, repo.AuditActor{Name: "r12-test"})
	mustOK(t, "Generate 跨秒", err)
	if res2.Created || res2.Version.ID != res.Version.ID {
		t.Fatalf("跨秒同入参应幂等返回既有版本: created=%v id=%d vs %d", res2.Created, res2.Version.ID, res.Version.ID)
	}
	if res2.Version.ContentHash != res.Version.ContentHash {
		t.Fatalf("跨秒两次 content_hash 应一致: %s vs %s", res.Version.ContentHash, res2.Version.ContentHash)
	}
	if stripGeneratedAt(t, res.Artifact) != stripGeneratedAt(t, res2.Artifact) {
		t.Fatalf("跨秒两次产物（除 generated_at 元数据外）应逐字节一致")
	}
}

// stripGeneratedAt 解开 Generate 回执 JSON、递归删除 generated_at 元数据键后
// 重序列化（map 键序由 encoding/json 定序），供跨时刻逐字节比对产物本体。
func stripGeneratedAt(t *testing.T, raw []byte) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("回执 JSON 解析: %v", err)
	}
	var walk func(x any) any
	walk = func(x any) any {
		switch m := x.(type) {
		case map[string]any:
			delete(m, "generated_at")
			for k, val := range m {
				m[k] = walk(val)
			}
			return m
		case []any:
			for i, val := range m {
				m[i] = walk(val)
			}
			return m
		default:
			return x
		}
	}
	out, err := json.Marshal(walk(v))
	if err != nil {
		t.Fatalf("重序列化: %v", err)
	}
	return string(out)
}
