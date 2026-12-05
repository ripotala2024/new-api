package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
)

func authedReq(t *testing.T, srv *Server, path string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName,
		Value: srv.opts.Auth.Sign("ops", time.Now().Add(time.Hour))})
	return req
}

// TestFeaturesNavReflectsMounted 验证 /api/features 含所有已挂载可见 feature 以及超管分析站嵌入入口，且顺序符合菜单编排。
func TestFeaturesNavReflectsMounted(t *testing.T) {
	all := []shell.Feature{
		fakeFeature{id: "channel"},
		fakeFeature{id: "sqltpl"},
		fakeFeature{id: "portal"},
	}
	srv := newTestServer(all)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedReq(t, srv, "/api/features"))
	require.Equal(t, http.StatusOK, rec.Code)

	var out struct {
		Features []navItem `json:"features"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))

	gotIDs := make([]string, 0, len(out.Features))
	for _, item := range out.Features {
		gotIDs = append(gotIDs, item.ID)
	}
	assert.Equal(t, []string{
		"analytics-overview",
		"analytics-rank",
		"channel",
		"analytics-bills",
		"analytics-logs",
		"analytics-error-governance",
		"sqltpl",
		"portal",
	}, gotIDs)
}

// TestRootRedirectsWhenEnabled 验证 / 重定向到持久化 SPA 外壳。
func TestRootRedirectsWhenEnabled(t *testing.T) {
	all := []shell.Feature{fakeFeature{id: "modeltest"}}
	srv := newTestServer(all)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedReq(t, srv, "/"))
	if rec.Code != http.StatusFound {
		t.Fatalf("/ code=%d, want 302", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/app/" {
		t.Errorf("/ redirect=%q, want /app/", loc)
	}
}

// TestAppRouteServesEmbeddedSPA 验证 /app/ 返回已嵌入 Go 的 SPA 入口。
func TestAppRouteServesEmbeddedSPA(t *testing.T) {
	srv := newTestServer([]shell.Feature{fakeFeature{id: "modeltest"}})

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedReq(t, srv, "/app/"))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "id=\"root\"")
}

// TestSharedTailwindServesLegacyComponentStyles 验证旧页面共享样式层仍提供未迁移页面在用的
// 公共组件样式：日志归集、令牌归集的详情抽屉，数据源设置等页面的弹窗。
// 报错监控等已迁移为 SPA 原生页，其页面样式已从共享层移除。
func TestSharedTailwindServesLegacyComponentStyles(t *testing.T) {
	srv := newTestServer(nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/tailwind.css", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Header().Get("Content-Type"), "text/css")
	for _, selector := range []string{".ops-drawer", ".ops-detail-", ".ops-modal"} {
		assert.Contains(t, rec.Body.String(), selector)
	}
}

// TestNav_SuperAdminSeesAdminGroup 验证超管从 /api/nav 能看到「系统与运维」分组中的用户与角色。
func TestNav_SuperAdminSeesAdminGroup(t *testing.T) {
	st, mgr := newGateFixture(t)
	srv := New(Options{Auth: mgr, AdminUser: "root", AdminPass: "x", Authz: st,
		AllFeatures: []shell.Feature{fakeFeature{id: "fake"}}, AllFeatureIDs: []string{"fake"}})
	req := httptest.NewRequest("GET", "/api/nav", nil)
	req.AddCookie(cookieFor(mgr, "root"))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Contains(t, rec.Body.String(), "系统与运维")
	require.Contains(t, rec.Body.String(), "用户与角色")
	require.Contains(t, rec.Body.String(), "错误日志清理")
}

// TestNav_ReadonlyUserNoAdminGroup 验证只读用户不会看到用户与角色入口。
func TestNav_ReadonlyUserNoAdminGroup(t *testing.T) {
	st, mgr := newGateFixture(t)
	roles, _ := st.ListRoles()
	require.NoError(t, st.CreateUser("reader", "secret123", roles[0].ID))
	srv := New(Options{Auth: mgr, AdminUser: "root", AdminPass: "x", Authz: st,
		AllFeatures: []shell.Feature{fakeFeature{id: "fake"}}, AllFeatureIDs: []string{"fake"}})
	req := httptest.NewRequest("GET", "/api/nav", nil)
	req.AddCookie(cookieFor(mgr, "reader"))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.NotContains(t, rec.Body.String(), "用户与角色")
	require.NotContains(t, rec.Body.String(), "错误日志清理")
}
