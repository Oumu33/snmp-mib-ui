package configgen

// categraf_write_dest_test.go —— 向导改造包（2026-12-05）：categraf 写入
// 指向第二产物——[[writers]] url 补丁纯函数（替换/插入/追加/空 URL 不动）
// 与按 writer_url 关联 mint 本体新版本（基线内容其余字节不动、幂等、
// 无关联不产产物）。

import (
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/repo"
)

const cgTomlBase = `# base
[global]
hostname = "rhel-host"

[[writers]]
url = "http://old:8428/api/v1/write"
batch = 100

[http]
enable = true
`

func TestPatchCategrafWriterURLReplace(t *testing.T) {
	got := patchCategrafWriterURL(cgTomlBase, "http://new:8428/api/v1/write")
	if !strings.Contains(got, `url = "http://new:8428/api/v1/write"`) || strings.Contains(got, "old:8428") {
		t.Fatalf("段内 url 应被替换: %s", got)
	}
	if !strings.Contains(got, "batch = 100") || !strings.Contains(got, "[http]") {
		t.Fatalf("其余内容不得动: %s", got)
	}
}

func TestPatchCategrafWriterURLInsertAndAppend(t *testing.T) {
	noURL := "[global]\nhostname = \"h\"\n\n[[writers]]\nbatch = 5\n"
	got := patchCategrafWriterURL(noURL, "http://x:8428/api/v1/write")
	if !strings.Contains(got, "[[writers]]\nurl = \"http://x:8428/api/v1/write\"\nbatch = 5") {
		t.Fatalf("无 url 行应在段头后插入: %q", got)
	}
	noSeg := "[global]\nhostname = \"h\"\n"
	got = patchCategrafWriterURL(noSeg, "http://x:8428/api/v1/write")
	if !strings.HasSuffix(got, "[[writers]]\nurl = \"http://x:8428/api/v1/write\"\n") {
		t.Fatalf("无 writers 段应文末追加: %q", got)
	}
	if patchCategrafWriterURL(cgTomlBase, "") != cgTomlBase {
		t.Fatalf("空 URL 必须原样返回")
	}
}

func cgWriteDestSeed(t *testing.T, svc *Service, withLink bool) *CategrafAnchor {
	t.Helper()
	ts := strconv.FormatInt(ts0Mint, 10)
	qs := []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(27,'categraf','categraf','seed','snmp','standard','restart','[]',` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(72,27,1,'categraf@golden','push',0,'running',` + ts + `,` + ts + `)`,
	}
	for _, q := range qs {
		if _, err := svc.DB.Exec(q); err != nil {
			t.Fatalf("cg 种子: %v", err)
		}
	}
	// 本体 target + 基线版本（经 repo 建 target 以保证列齐全）。
	instID := int64(72)
	tid, err := svc.DB.EnsureConfigTarget(&instID, "component_instance",
		"/opt/mibui-testbed/etc/categraf/config/config.toml", "toml")
	if err != nil {
		t.Fatalf("建本体 target: %v", err)
	}
	if _, _, err := svc.DB.CreateGeneratedVersion(tid, cgTomlBase, "categraf", nil,
		[]byte(`{"engine":"categraf","artifact":{"engine":"categraf"}}`), nil, repo.AuditActor{Name: "seed"}); err != nil {
		t.Fatalf("建基线版本: %v", err)
	}
	if withLink {
		q := `INSERT INTO component_links(id,source_host_id,source_component_key,source_instance_id,field_id,
		   target_instance_id,target_host_id,target_component_key,target_endpoint,rendered_url,prior_value,created_at,updated_at,target_kind)
		   VALUES(702,1,'categraf',72,'writer_url',8,3,'victoria-metrics','192.0.2.120:8428',
		   'http://192.0.2.120:8428/api/v1/write','',` + ts + `,` + ts + `,'instance')`
		if _, err := svc.DB.Exec(q); err != nil {
			t.Fatalf("cg 关联种子: %v", err)
		}
	}
	return &CategrafAnchor{InstanceID: 72, HostID: 1}
}

func TestGenerateCategrafWriteDestMint(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, "", nil)
	anchor := cgWriteDestSeed(t, svc, true)
	actor := repo.AuditActor{Name: "cg-test"}

	wd, err := svc.generateCategrafWriteDest(anchor, actor, false)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if wd == nil || wd.Version == nil || !wd.Created {
		t.Fatalf("有关联应产新版本: %+v", wd)
	}
	if !strings.Contains(wd.Content, `url = "http://192.0.2.120:8428/api/v1/write"`) {
		t.Fatalf("新版本 [[writers]] url 应为关联值: %s", wd.Content)
	}
	if !strings.Contains(wd.Content, `hostname = "rhel-host"`) {
		t.Fatalf("基线其余内容应保留")
	}
	wd2, err := svc.generateCategrafWriteDest(anchor, actor, false)
	if err != nil || wd2 == nil || wd2.Version == nil {
		t.Fatalf("二次 mint: %v %+v", err, wd2)
	}
	if wd2.Version.ID != wd.Version.ID || wd2.Created {
		t.Fatalf("同内容应幂等回既有版本: %d vs %d created=%v", wd.Version.ID, wd2.Version.ID, wd2.Created)
	}
}

// 锚=snmp-exporter（设备集采集归属）时，本体仍解析到同主机的 categraf 实例
// （设备 12 页面路径实证：此前按锚实例找 config.toml 恒落空、第二产物永不出）。
func TestGenerateCategrafWriteDestAnchorIsExporter(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, "", nil)
	cgWriteDestSeed(t, svc, true)
	ts := strconv.FormatInt(ts0Mint, 10)
	var expCompID int64
	if err := svc.DB.QueryRow(`SELECT id FROM components WHERE key='snmp-exporter'`).Scan(&expCompID); err != nil {
		t.Fatalf("查 exporter 组件: %v", err)
	}
	q := `INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(73,` + strconv.FormatInt(expCompID, 10) + `,1,'snmp-exporter@golden','pull',0,'running',` + ts + `,` + ts + `)`
	if _, err := svc.DB.Exec(q); err != nil {
		t.Fatalf("exporter 种子: %v", err)
	}
	anchor := &CategrafAnchor{InstanceID: 73, HostID: 1}
	wd, err := svc.generateCategrafWriteDest(anchor, repo.AuditActor{Name: "cg-test"}, false)
	if err != nil {
		t.Fatalf("mint via exporter anchor: %v", err)
	}
	if wd == nil || wd.Version == nil {
		t.Fatalf("锚为 exporter 时应照常产第二产物: %+v", wd)
	}
	if !strings.Contains(wd.Content, `url = "http://192.0.2.120:8428/api/v1/write"`) {
		t.Fatalf("第二产物 [[writers]] url 应为关联值: %s", wd.Content)
	}
}

func TestGenerateCategrafWriteDestNoLinkNil(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, "", nil)
	anchor := cgWriteDestSeed(t, svc, false)
	wd, err := svc.generateCategrafWriteDest(anchor, repo.AuditActor{Name: "cg-test"}, false)
	if err != nil {
		t.Fatalf("无关联不应报错: %v", err)
	}
	if wd != nil {
		t.Fatalf("无关联应不产第二产物，实得 %+v", wd)
	}
}
