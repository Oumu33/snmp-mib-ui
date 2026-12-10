package configgen

import (
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// 第二包第 3 件：categraf 本体升格入注册表（组件行在册、有 pending 版本行）后，SNMP 插件
// 配置生成链行为不变——不传 version_id 照旧放行、注记写明不钉本体版本，载体仍是
// external_generation_target。
func TestCategrafGenerateWhenComponentRegistered(t *testing.T) {
	svc, db := categrafGenSvc(t)
	ts := strconv.FormatInt(1735488000, 10)
	if _, err := db.Exec(`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
	   VALUES(9,'categraf','categraf','platform_extension','scrape','extension','pending_verify',
	   '[{"port":20090,"protocol":"http","exposure":"t"}]',` + ts + `)`); err != nil {
		t.Fatalf("种子 categraf 组件行: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO component_versions(component_id,version,digest_pending,
	    ports,depends_on,config_templates,effect_mode,created_at)
	    VALUES(9,'v0.5.19',1,'[]','[]','[]','pending_verify',` + ts + `)`); err != nil {
		t.Fatalf("种子 categraf 版本行: %v", err)
	}
	res, err := svc.Generate(categrafGenReq(), repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("categraf 入册后无 version_id 生成应照旧放行: %v", err)
	}
	if res.Version == nil {
		t.Fatal("应落 draft 版本")
	}
	hit := false
	for _, n := range res.Notes {
		if strings.Contains(n, "不钉本体版本") && strings.Contains(n, model.BaselineCategrafVersion) {
			hit = true
		}
		if strings.Contains(n, "不在组件注册表") {
			t.Fatalf("组件已在册，注记不应再写「不在组件注册表」: %v", res.Notes)
		}
	}
	if !hit {
		t.Fatalf("应注记不钉本体版本与基准版本，notes=%v", res.Notes)
	}
}
