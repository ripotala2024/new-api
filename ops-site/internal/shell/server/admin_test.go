package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/authz"
)

func TestAdmin_PageRedirectsToAppForSuperAdmin(t *testing.T) {
	store, mgr := newGateFixture(t)
	srv := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}})

	rec := doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/admin/", "root")
	require.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/app/#%2Fadmin%2F", rec.Header().Get("Location"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}

func TestAdmin_PageForbiddenForNonSuperAdmin(t *testing.T) {
	store, mgr := newGateFixture(t)
	roles, err := store.ListRoles()
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("plain", "secret123", roles[0].ID))

	srv := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}})
	rec := doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/admin/", "plain")
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestAdmin_PageRedirectsToLoginWhenUnauthenticated(t *testing.T) {
	store, mgr := newGateFixture(t)
	srv := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}})

	req := httptest.NewRequest(http.MethodGet, "/admin/", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	require.Equal(t, http.StatusFound, rec.Code)
	loc, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "/login", loc.Path)
}

func TestAdmin_NonSuperForbidden(t *testing.T) {
	store, mgr := newGateFixture(t)
	roles, err := store.ListRoles()
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("plain", "secret123", roles[0].ID))

	srv := New(Options{
		Auth:          mgr,
		AdminUser:     "root",
		AdminPass:     "x",
		Authz:         store,
		AllFeatures:   []shell.Feature{gateFeature{id: "fake"}},
		AllFeatureIDs: []string{"fake"},
	})

	rec := doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/admin/api/users", "plain")
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestAdmin_CreateUser(t *testing.T) {
	store, mgr := newGateFixture(t)
	srv := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}})

	req := httptest.NewRequest(http.MethodPost, "/admin/api/users", strings.NewReader(`{"username":"operator","password":"secret123","role_id":1}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookieFor(mgr, "root"))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	users, err := store.ListUsers()
	require.NoError(t, err)
	require.Len(t, users, 1)
	assert.Equal(t, "operator", users[0].Username)
	assert.NotContains(t, rec.Body.String(), "password_hash")
}

func TestAdmin_CreateUserRejectsEnvAdminName(t *testing.T) {
	store, mgr := newGateFixture(t)
	srv := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}})

	req := httptest.NewRequest(http.MethodPost, "/admin/api/users", strings.NewReader(`{"username":"root","password":"secret123","role_id":1}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookieFor(mgr, "root"))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "super admin")
}

func TestAdmin_CreateUserDuplicateName(t *testing.T) {
	store, mgr := newGateFixture(t)
	srv := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}})

	// 第一次建用户成功
	req1 := httptest.NewRequest(http.MethodPost, "/admin/api/users", strings.NewReader(`{"username":"operator","password":"secret123","role_id":1}`))
	req1.Header.Set("Content-Type", "application/json")
	req1.AddCookie(cookieFor(mgr, "root"))
	rec1 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec1, req1)
	require.Equal(t, http.StatusOK, rec1.Code)

	// 同名再建，期望 409
	req2 := httptest.NewRequest(http.MethodPost, "/admin/api/users", strings.NewReader(`{"username":"operator","password":"other456","role_id":1}`))
	req2.Header.Set("Content-Type", "application/json")
	req2.AddCookie(cookieFor(mgr, "root"))
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, req2)
	require.Equal(t, http.StatusConflict, rec2.Code)
	assert.Contains(t, rec2.Body.String(), "already exists")
}

// TestAdmin_CreateRoleMultiPerm 回归：前端以 snake_case (feature_id) 提交多 feature 权限，
// 必须正确解码为各自的 FeatureID 并全部落库。历史 bug：Perm 缺 json tag 导致 FeatureID 全空，
// 多条权限撞 UNIQUE(role_id, feature_id) 使建角色返回 500（但 ops_role 已写入）。
func TestAdmin_CreateRoleMultiPerm(t *testing.T) {
	store, mgr := newGateFixture(t)
	srv := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "channel"}, gateFeature{id: "logaggr"}})

	body := `{"name":"运维","perms":[{"feature_id":"channel","level":"write"},{"feature_id":"logaggr","level":"read"}]}`
	req := httptest.NewRequest(http.MethodPost, "/admin/api/roles", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookieFor(mgr, "root"))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	roles, err := store.ListRoles()
	require.NoError(t, err)
	var roleID int64
	for _, r := range roles {
		if r.Name == "运维" {
			roleID = r.ID
		}
	}
	require.NotZero(t, roleID)
	perms, err := store.RolePerms(roleID)
	require.NoError(t, err)
	assert.ElementsMatch(t, []authz.Perm{
		{FeatureID: "channel", Level: "write"},
		{FeatureID: "logaggr", Level: "read"},
	}, perms)
}

func TestAdmin_DeleteRoleInUse(t *testing.T) {
	store, mgr := newGateFixture(t)
	roles, err := store.ListRoles()
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("operator", "secret123", roles[0].ID))
	srv := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}})

	req := httptest.NewRequest(http.MethodPost, "/admin/api/roles/delete", strings.NewReader(`{"id":1}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookieFor(mgr, "root"))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	require.Equal(t, http.StatusConflict, rec.Code)
	assert.JSONEq(t, `{"in_use":1}`, rec.Body.String())
}
