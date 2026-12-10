// nightingale_group_test.go —— 夜莺成组部署 API 层测试：
// 裸 install 建单闸（夜莺须经成组端点）、口令闸（弱口令/默认口令拒）、VM 数据源解析闸
// （缺失/歧义/回环拒）、组伴生摘要锁定闸（digestfill 前整组拒）、向导配置模板形态。
package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

func nightingaleAPITestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "n9e-group.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	mk := masterkey.New(filepath.Join(t.TempDir(), "master.key"))
	if _, _, err := mk.Generate(); err != nil {
		t.Fatalf("主密钥: %v", err)
	}
	return &Server{DB: db, MK: mk, Deploy: deploy.NewEngine(db, mk, nil, nil, deploy.EngineConfig{})}
}

// seedNightingaleRegistryFixture 临时库注入夜莺注册面（组件行＋锁定版本行＋docker 就绪主机＋VM 数据源）。
func seedNightingaleRegistryFixture(t *testing.T, s *Server) (versionID int64) {
	t.Helper()
	ts := time.Now().UTC().UnixMilli()
	res, err := s.DB.Exec(`INSERT INTO components(key,name,display_name,role,origin,optional,tier,category,
	    description,image_ref,image_source_tag,digest_pending,data_mode_applies,health_probe,ports,
	    depends_on,config_files,effect_mode,scan_evidence,created_at)
	    VALUES('nightingale','nightingale','Nightingale','观测告警一体化平台','platform_extension',0,'extension','alert',
	    '观测告警一体化平台','flashcatcloud/nightingale','latest',1,0,'{}','[]','[]','[]','pending_verify','{}',?)`, ts)
	if err != nil {
		t.Fatalf("注入组件行: %v", err)
	}
	compID, _ := res.LastInsertId()
	ports := `[{"port":17000,"protocol":"http","exposure":"模板定版"},{"port":20090,"protocol":"tcp","exposure":"模板定版"}]`
	res, err = s.DB.Exec(`INSERT INTO component_versions(component_id,version,image_digest,image_digest_oci,digest_pending,
	    ports,depends_on,config_templates,effect_mode,verify_status,created_at)
	    VALUES(?,?,?,?,0,?,?,?,?,?,?)`,
		compID, "9.4.0", "1111111111111111111111111111111111111111111111111111111111111111",
		"2222222222222222222222222222222222222222222222222222222222222222",
		ports, "[]", "[]", "pending_verify", "pending_verify", ts)
	if err != nil {
		t.Fatalf("注入版本行: %v", err)
	}
	versionID, _ = res.LastInsertId()
	_, err = s.DB.Exec(`INSERT INTO hosts(name,mgmt_ip,ssh_port,ssh_user,os,arch,site,agent_expected,status,remark,created_at,updated_at)
	    VALUES('n9e-host','192.0.2.50',22,'root','Ubuntu 22.04','amd64','',0,'','',?,?)`, ts, ts)
	if err != nil {
		t.Fatalf("注入主机行: %v", err)
	}
	var hostID int64
	if err := s.DB.QueryRow(`SELECT id FROM hosts WHERE name='n9e-host'`).Scan(&hostID); err != nil {
		t.Fatalf("读主机: %v", err)
	}
	if _, err := s.DB.Exec(`UPDATE hosts SET docker_state='installed', docker_version='29.1.3' WHERE id=?`, hostID); err != nil {
		t.Fatalf("主机 docker 态: %v", err)
	}
	if err := s.DB.CreateDatasource(&model.Datasource{Name: "victoria-metrics", Kind: model.DatasourceKindVictoriaMetrics,
		BaseURL: "http://192.0.2.10:8428", Origin: model.DatasourceOriginPlatform, Status: model.DatasourceStatusUp}); err != nil {
		t.Fatalf("注入数据源行: %v", err)
	}
	return versionID
}

func nightingaleGroupCall(s *Server, body string) (int, string) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/nightingale-deploy-groups", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &model.UserAuth{User: model.User{ID: 1, Username: "tester", Role: model.RoleAdmin}})
	s.handleCreateNightingaleGroup(c)
	return w.Code, w.Body.String()
}

// TestNightingaleBareInstallGateRejected 裸 install 单含夜莺 → 422（须有成组端点出单）。
func TestNightingaleBareInstallGateRejected(t *testing.T) {
	s := nightingaleAPITestServer(t)
	seedNightingaleRegistryFixture(t, s)
	var hostID int64
	if err := s.DB.QueryRow(`SELECT id FROM hosts WHERE name='n9e-host'`).Scan(&hostID); err != nil {
		t.Fatalf("读主机: %v", err)
	}
	req := &createOrderRequest{
		OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeDryRun,
		ComponentKeys: []string{"nightingale"}, HostIDs: []int64{hostID},
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/deploy-orders", nil)
	s.createInstallOrder(c, &model.UserAuth{User: model.User{ID: 1, Username: "tester", Role: model.RoleAdmin}}, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("裸 install 单应 422，实得 %d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "nightingale_group_required") {
		t.Fatalf("应报 nightingale_group_required: %s", w.Body.String())
	}
}

// TestNightingaleGroupPasswordGates 口令闸：弱口令/官方默认口令拒绝。
func TestNightingaleGroupPasswordGates(t *testing.T) {
	s := nightingaleAPITestServer(t)
	vid := seedNightingaleRegistryFixture(t, s)
	var hostID int64
	if err := s.DB.QueryRow(`SELECT id FROM hosts WHERE name='n9e-host'`).Scan(&hostID); err != nil {
		t.Fatalf("读主机: %v", err)
	}
	// 弱口令（<8 位）→ 422 weak_password
	code, body := nightingaleGroupCall(s, `{"host_id":`+strconv.FormatInt(hostID, 10)+`,"version_id":`+strconv.FormatInt(vid, 10)+`,"admin_password":"short"}`)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "weak_password") {
		t.Fatalf("弱口令应 422 weak_password: %d %s", code, body)
	}
	// 官方默认口令 → 422 default_password_rejected
	code, body = nightingaleGroupCall(s, `{"host_id":`+strconv.FormatInt(hostID, 10)+`,"version_id":`+strconv.FormatInt(vid, 10)+`,"admin_password":"`+deploy.NightingaleDefaultAdminPassword+`"}`)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "default_password_rejected") {
		t.Fatalf("官方默认口令应 422 default_password_rejected: %d %s", code, body)
	}
}

// TestNightingaleGroupVMDatasourceGates VM 数据源闸：缺源/回环地址拒绝。
func TestNightingaleGroupVMDatasourceGates(t *testing.T) {
	s := nightingaleAPITestServer(t)
	vid := seedNightingaleRegistryFixture(t, s)
	var hostID int64
	if err := s.DB.QueryRow(`SELECT id FROM hosts WHERE name='n9e-host'`).Scan(&hostID); err != nil {
		t.Fatalf("读主机: %v", err)
	}
	// 清空数据源（无 VM 数据源行）→ 缺源拒绝
	if _, err := s.DB.Exec(`DELETE FROM datasources`); err != nil {
		t.Fatalf("清空数据源: %v", err)
	}
	code, body := nightingaleGroupCall(s, `{"host_id":`+strconv.FormatInt(hostID, 10)+`,"version_id":`+strconv.FormatInt(vid, 10)+`,"admin_password":"NewPassw0rdStrong"}`)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "vm_datasource_invalid") {
		t.Fatalf("无 VM 数据源应 422 vm_datasource_invalid: %d %s", code, body)
	}
	// 回环地址数据源 → 拒绝（夜莺侧不可达，建单期就拦）
	if err := s.DB.CreateDatasource(&model.Datasource{Name: "vm-loopback", Kind: model.DatasourceKindVictoriaMetrics,
		BaseURL: "http://127.0.0.1:8428", Origin: model.DatasourceOriginManual}); err != nil {
		t.Fatalf("注入回环数据源: %v", err)
	}
	code, body = nightingaleGroupCall(s, `{"host_id":`+strconv.FormatInt(hostID, 10)+`,"version_id":`+strconv.FormatInt(vid, 10)+`,"admin_password":"NewPassw0rdStrong"}`)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "vm_datasource_invalid") {
		t.Fatalf("回环数据源应 422: %d %s", code, body)
	}
}

// TestNightingaleGroupImageDigestGate 组伴生摘要锁定闸：伴生摘要未锁定整组拒绝。
// 台账实值已 digestfill 回填锁定（恒态 pending=0、闸门放行属实）；本测试经
// OverrideNightingaleGroupDigests 模拟未锁定态钉死拒绝路径，不再断言台账
// 恒为未锁定（原断言随回填落地失效， 定性修正）。
func TestNightingaleGroupImageDigestGate(t *testing.T) {
	defer deploy.OverrideNightingaleGroupDigests("", "")()
	if pending := deploy.NightingaleGroupImageLocksPending(); len(pending) != 2 {
		t.Fatalf("模拟未锁定态下组伴生摘要应 mysql/redis 两件待锁定，实得 %v", pending)
	}
	s := nightingaleAPITestServer(t)
	vid := seedNightingaleRegistryFixture(t, s)
	var hostID int64
	if err := s.DB.QueryRow(`SELECT id FROM hosts WHERE name='n9e-host'`).Scan(&hostID); err != nil {
		t.Fatalf("读主机: %v", err)
	}
	code, body := nightingaleGroupCall(s, `{"host_id":`+strconv.FormatInt(hostID, 10)+`,"version_id":`+strconv.FormatInt(vid, 10)+`,"admin_password":"NewPassw0rdStrong"}`)
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "group_image_digest_pending") {
		t.Fatalf("组伴生摘要未锁定应 422 group_image_digest_pending: %d %s", code, body)
	}
}

// TestResolveVMDataSourceAmbiguous 多源歧义显式拒绝（不猜）。
func TestResolveVMDataSourceAmbiguous(t *testing.T) {
	s := nightingaleAPITestServer(t)
	for _, name := range []string{"vm-a", "vm-b"} {
		if err := s.DB.CreateDatasource(&model.Datasource{Name: name, Kind: model.DatasourceKindVictoriaMetrics,
			BaseURL: "http://192.0.2.10:8428", Origin: model.DatasourceOriginManual}); err != nil {
			t.Fatalf("注入数据源: %v", err)
		}
	}
	if _, err := s.resolveVMDataSource(0); err == nil || !strings.Contains(err.Error(), "歧义") {
		t.Fatalf("多源应歧义拒绝: %v", err)
	}
}

// TestNightingaleWizardTemplate 向导配置模板形态（官方缺省可跑＋成组注记＋无凭据明文）。
func TestNightingaleWizardTemplate(t *testing.T) {
	d, ok := wizardDescriptorOf("nightingale")
	if !ok {
		t.Fatalf("nightingale 未登记向导配置模板")
	}
	if d.FileName != "nightingale-config.toml" || d.Format != "toml" {
		t.Fatalf("模板文件=%s/%s", d.FileName, d.Format)
	}
	out := d.Render(wizardTplCtx{Key: "nightingale", DeployRoot: "/opt/mibui-testbed"})
	for _, want := range []string{"Port = 17000", `DBType = "sqlite"`, `RedisType = "miniredis"`, "Enable = false", "成组"} {
		if !strings.Contains(out, want) {
			t.Fatalf("模板缺要素 %q\n%s", want, out)
		}
	}
	// 凭据纪律：模板不得含真实凭据/悬空 cred:// 引用
	if strings.Contains(out, "cred://") {
		t.Fatalf("向导模板禁 cred:// 悬空引用\n%s", out)
	}
}

// TestNightingaleDeployConfigRendering 成组部署配置渲染：MySQL DSN cred:// 引用＋组内 Redis＋内嵌 TSDB 关闭。
func TestNightingaleDeployConfigRendering(t *testing.T) {
	out := nightingaleDeployConfig(42, "host-1")
	for _, want := range []string{
		`DBType = "mysql"`,
		`DSN = "n9e:cred://42@tcp(mibui-nightingale-mysql:3306)/n9e?`,
		`Address = "mibui-nightingale-redis:6379"`,
		"首启自动建表",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("部署配置缺要素 %q\n%s", want, out)
		}
	}
}

// TestReuseNightingaleMySQLCredential F-B1：同组存量 MySQL 凭据按档名复用——
// 同名 active 行命中（重装不新生成口令）；异名/无存量不命中。
func TestReuseNightingaleMySQLCredential(t *testing.T) {
	s := nightingaleAPITestServer(t)
	actor := repo.AuditActor{Name: "test"}
	id, err := s.DB.CreateCredential(s.MK.Encrypt, model.CredentialWriteParams{
		Name: "nightingale-mysql-host-5", Kind: model.CredentialKindAPIToken, Secret: "OldPw12345678901234",
	}, actor)
	if err != nil {
		t.Fatalf("建存量凭据: %v", err)
	}
	if got, found := s.reuseNightingaleMySQLCredential("nightingale-mysql-host-5"); !found || got != id {
		t.Fatalf("同名存量凭据应命中 #%d，实得 #%d found=%v", id, got, found)
	}
	if _, found := s.reuseNightingaleMySQLCredential("nightingale-mysql-host-9"); found {
		t.Fatalf("异组名不应命中")
	}
	if _, found := s.reuseNightingaleMySQLCredential("nightingale-mysql-"); found {
		t.Fatalf("空组名不应命中")
	}
	// 吊销后不复用
	if _, err := s.DB.Exec(`UPDATE credentials SET status='revoked' WHERE id=?`, id); err != nil {
		t.Fatalf("吊销: %v", err)
	}
	if _, found := s.reuseNightingaleMySQLCredential("nightingale-mysql-host-5"); found {
		t.Fatalf("已吊销凭据不应复用")
	}
}
