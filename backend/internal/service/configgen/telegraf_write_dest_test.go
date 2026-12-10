package configgen

// telegraf_write_dest_test.go —— 向导改造包（2026-12-05）：telegraf outputs
// 段的写入目的地由确认关联步的 output_url 关联渲染——push 模式 url 取关联
// rendered_url（优先于端点覆盖/占位）；pull 模式产物明示写入指向关联；
// 无关联时 push 的占位字面被如实标注、无关联 pull 明示未定。

import (
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

func tgWriteDestSeed(t *testing.T, svc *Service, withLink bool) *model.ConfigTarget {
	t.Helper()
	ts := strconv.FormatInt(ts0Mint, 10)
	qs := []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(12,'telegraf','telegraf','seed','snmp','standard','restart','[]',` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(71,12,1,'telegraf@golden','pull',0,'running',` + ts + `,` + ts + `)`,
	}
	if withLink {
		qs = append(qs, `INSERT INTO component_links(id,source_host_id,source_component_key,source_instance_id,field_id,
		   target_instance_id,target_host_id,target_component_key,target_endpoint,rendered_url,prior_value,created_at,updated_at,target_kind)
		   VALUES(701,1,'telegraf',71,'output_url',8,3,'victoria-metrics','192.0.2.120:8428',
		   'http://192.0.2.120:8428/api/v1/write','',`+ts+`,`+ts+`,'instance')`)
	}
	for _, q := range qs {
		if _, err := svc.DB.Exec(q); err != nil {
			t.Fatalf("tg 写入指向种子: %v\nSQL: %s", err, q)
		}
	}
	instID := int64(71)
	return &model.ConfigTarget{InstanceID: &instID}
}

func TestTelegrafWriteDestFromLink(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, model.BaselineExporterVersion, nil)
	target := tgWriteDestSeed(t, svc, true)

	push := goldenPlan(goldenDevice(2, "agg-switch-02", "192.168.10.9", model.DataModePush, 1), goldenAuthV3())
	content, _, err := svc.assembleTelegraf([]*DevicePlan{push}, target)
	if err != nil {
		t.Fatalf("push 装配: %v", err)
	}
	if !strings.Contains(content, `url = "http://192.0.2.120:8428/api/v1/write"`) {
		t.Fatalf("push url 应取写入指向关联: %s", content[strings.Index(content, "[[outputs.http]]"):])
	}
	if !strings.Contains(content, "url=写入指向关联") {
		t.Fatalf("push 产物应注记 url 来源为关联")
	}

	pull := goldenPlan(goldenDevice(1, "testbed-switch-01", "127.0.0.1", model.DataModePull, 1), goldenAuthV2c())
	content, _, err = svc.assembleTelegraf([]*DevicePlan{pull}, target)
	if err != nil {
		t.Fatalf("pull 装配: %v", err)
	}
	if !strings.Contains(content, "写入指向（确认关联步 output_url 关联）：数据经 vmagent 抓取后写入 http://192.0.2.120:8428/api/v1/write") {
		t.Fatalf("pull 产物应明示写入指向关联")
	}
}

func TestTelegrafWriteDestNoLinkHonestPlaceholder(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, model.BaselineExporterVersion, nil)
	target := tgWriteDestSeed(t, svc, false)

	push := goldenPlan(goldenDevice(2, "agg-switch-02", "192.168.10.9", model.DataModePush, 1), goldenAuthV3())
	content, _, err := svc.assembleTelegraf([]*DevicePlan{push}, target)
	if err != nil {
		t.Fatalf("push 装配: %v", err)
	}
	if !strings.Contains(content, "未选写入指向关联（output_url）且无端点覆盖——url 为占位字面") {
		t.Fatalf("无关联 push 应如实标注占位字面")
	}
}
