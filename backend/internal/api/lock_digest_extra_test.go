package api

//  补登镜像摘要端点测试：假仓库实拉 → 落行 → 二次调用幂等；
// 无镜像组件 422；仓库拉不到 502 且原行不动。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
)

const fakeOCIDigest = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"

// fakeRegistrySrv 极简假仓库：带任意 Bearer 即回固定摘要（挑战流程细节
// 由 versionwatch 包内测试覆盖，此处只验端点串联）。
func fakeRegistrySrv(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"token":"tok"}`)
	})
	var srv *httptest.Server
	mux.HandleFunc("/v2/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate",
				fmt.Sprintf(`Bearer realm="%s/token",service="s",scope="repository:x:pull"`, srv.URL))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Docker-Content-Digest", "sha256:"+fakeOCIDigest)
		w.WriteHeader(http.StatusOK)
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// seedVersionRow 种一个带 image_ref 的组件 + 一条未锁定版本行，返回版本 id。
func seedVersionRow(t *testing.T, s *Server, key, imageRef, version string) int64 {
	t.Helper()
	const ts = 1700000000000
	if _, err := s.DB.Exec(`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,depends_on,image_ref,created_at)
	   VALUES(9201,?,?, 'seed','probe','standard','restart','[]','[]',?,?)`, key, key, imageRef, ts); err != nil {
		t.Fatalf("种组件: %v", err)
	}
	res, err := s.DB.Exec(`INSERT INTO component_versions(component_id,version,image_digest,image_digest_oci,digest_pending,ports,depends_on,config_templates,effect_mode,is_default,verify_status,created_at)
	   VALUES(9201,?,'','',0,'[]','[]','[]','restart',1,'verified',?)`, version, ts)
	if err != nil {
		t.Fatalf("种版本行: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

func callLockDigest(t *testing.T, s *Server, key string, vid int64) *httptest.ResponseRecorder {
	t.Helper()
	return callEndpointParams(t, s, s.handleLockVersionDigest, model.RoleAdmin,
		http.MethodPost, "/api/components/"+key+"/versions/lock-digest",
		fmt.Sprintf(`{"version_id":%d}`, vid), gin.Params{{Key: "key", Value: key}})
}

func TestLockDigestEndpoint(t *testing.T) {
	srv := fakeRegistrySrv(t)
	t.Setenv("MIBUI_REGISTRY_BASE", srv.URL)
	s := gateAPITestServer(t)
	vid := seedVersionRow(t, s, "vmagent-x", "victoriametrics/vmagent", "1.155.0")

	w := callLockDigest(t, s, "vmagent-x", vid)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), fakeOCIDigest) {
		t.Fatalf("锁定应 200 且回摘要: %d %s", w.Code, w.Body.String())
	}
	v, err := s.DB.GetVersionByID(9201, vid)
	if err != nil || v == nil || v.ImageDigestOCI != fakeOCIDigest {
		t.Fatalf("落行不对: v=%+v err=%v", v, err)
	}
	var locks int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='component_version_digest_lock'`).Scan(&locks); err != nil || locks != 1 {
		t.Fatalf("审计应一条: n=%d err=%v", locks, err)
	}
	// 幂等：再锁一次仍 200、审计不增（已锁定不覆盖不重复记账）。
	w = callLockDigest(t, s, "vmagent-x", vid)
	if w.Code != http.StatusOK {
		t.Fatalf("二次锁定应幂等 200: %d %s", w.Code, w.Body.String())
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='component_version_digest_lock'`).Scan(&locks); err != nil || locks != 1 {
		t.Fatalf("二次锁定不应新增审计: n=%d err=%v", locks, err)
	}
}

func TestLockDigestNoImage(t *testing.T) {
	s := gateAPITestServer(t)
	vid := seedVersionRow(t, s, "noimg-x", "", "1.0.0")
	w := callLockDigest(t, s, "noimg-x", vid)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("无镜像组件应 422: %d %s", w.Code, w.Body.String())
	}
}

func TestLockDigestRegistryDown(t *testing.T) {
	srv := fakeRegistrySrv(t)
	t.Setenv("MIBUI_REGISTRY_BASE", srv.URL+"-dead")
	s := gateAPITestServer(t)
	vid := seedVersionRow(t, s, "vmagent-y", "victoriametrics/vmagent", "1.155.0")
	w := callLockDigest(t, s, "vmagent-y", vid)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("仓库不可达应 502: %d %s", w.Code, w.Body.String())
	}
	v, _ := s.DB.GetVersionByID(9201, vid)
	if v == nil || v.ImageDigestOCI != "" {
		t.Fatalf("失败后原行必须不动: %+v", v)
	}
}
