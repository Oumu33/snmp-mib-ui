package configgen

// write_dest_mint_test.go —— 派单④：write-dest 独立 mint 单测（2026-12-05）。
// 无设备/无组件 job 的 vmagent 经 Generate 出不了旗标版本（零 job 闸），
// MintWriteDest 只按 remote_write 关联 mint：幂等、无关联显式留空、
// 未部署实例被  闸拦、非 vmagent 实例被组件匹配闸拦。

import (
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/repo"
)

func mintSeed(t *testing.T, svc *Service, instStatus string, withLink bool) {
	t.Helper()
	ts := strconv.FormatInt(ts0Mint, 10)
	qs := []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(17,'vmagent','vmagent','seed','snmp','standard','restart','[]',` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(70,17,1,'vmagent@golden','pull',0,'` + instStatus + `',` + ts + `,` + ts + `)`,
	}
	if withLink {
		qs = append(qs, `INSERT INTO component_links(id,source_host_id,source_component_key,source_instance_id,field_id,
		   target_instance_id,target_host_id,target_component_key,target_endpoint,rendered_url,prior_value,created_at,updated_at,target_kind)
		   VALUES(700,1,'vmagent',70,'remote_write',8,3,'victoria-metrics','192.0.2.120:8428',
		   'http://192.0.2.120:8428/api/v1/write','',`+ts+`,`+ts+`,'instance')`)
	}
	for _, q := range qs {
		if _, err := svc.DB.Exec(q); err != nil {
			t.Fatalf("mint 种子: %v\nSQL: %s", err, q)
		}
	}
}

const ts0Mint = int64(1735488000)

func TestMintWriteDestCreatesAndIdempotent(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, "", nil)
	mintSeed(t, svc, "running", true)
	actor := repo.AuditActor{Name: "mint-test"}

	wd, err := svc.MintWriteDest(70, actor)
	if err != nil {
		t.Fatalf("mint 应成功: %v", err)
	}
	if wd.Version == nil || wd.Missing {
		t.Fatalf("有关联应出带 URL 的版本: %+v", wd)
	}
	if len(wd.URLs) != 1 || wd.URLs[0] != "http://192.0.2.120:8428/api/v1/write" {
		t.Fatalf("URL 应取自关联 rendered_url: %v", wd.URLs)
	}
	if !wd.Created {
		t.Fatalf("首次 mint 应 created=true")
	}
	if !strings.Contains(wd.Content, "-remoteWrite.url=http://192.0.2.120:8428/api/v1/write") {
		t.Fatalf("产物内容应含旗标行: %q", wd.Content)
	}

	wd2, err := svc.MintWriteDest(70, actor)
	if err != nil {
		t.Fatalf("二次 mint 应成功: %v", err)
	}
	if wd2.Version == nil || wd2.Version.ID != wd.Version.ID || wd2.Created {
		t.Fatalf("同内容应幂等回既有版本: first=%d second=%+v", wd.Version.ID, wd2)
	}
}

func TestMintWriteDestNoLinkExplicitEmpty(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, "", nil)
	mintSeed(t, svc, "running", false)
	wd, err := svc.MintWriteDest(70, repo.AuditActor{Name: "mint-test"})
	if err != nil {
		t.Fatalf("无关联 mint 应成功（显式留空）: %v", err)
	}
	if wd.Version == nil || !wd.Missing {
		t.Fatalf("无关联应出 missing 显式留空版本: %+v", wd)
	}
}

func TestMintWriteDestUndeployedBlocked(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, "", nil)
	mintSeed(t, svc, "undeployed", true)
	_, err := svc.MintWriteDest(70, repo.AuditActor{Name: "mint-test"})
	ve, ok := err.(*ValidationError)
	if !ok || ve.Code != "instance_not_deployed" {
		t.Fatalf("未部署实例应被  闸拦 instance_not_deployed，实得 %v", err)
	}
}

func TestMintWriteDestNonVMAgentBlocked(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, "", nil)
	// goldenDB 自带 snmp-exporter 实例 1（component 1）——拿它 mint 应被组件匹配闸拦。
	_, err := svc.MintWriteDest(1, repo.AuditActor{Name: "mint-test"})
	ve, ok := err.(*ValidationError)
	if !ok || ve.Code != "instance_mismatch" {
		t.Fatalf("非 vmagent 实例应被 instance_mismatch 拦，实得 %v", err)
	}
}
