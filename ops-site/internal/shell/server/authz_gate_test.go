package server

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/authz"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

func newGateFixture(t *testing.T) (*authz.Store, *auth.Manager) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	for _, ddl := range authz.Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	store, err := authz.NewStore(db, []string{"fake"})
	require.NoError(t, err)
	return store, auth.New([]byte("test-secret-test-secret-test-1234"))
}

type gateFeature struct{ id string }

func (f gateFeature) ID() string    { return f.id }
func (f gateFeature) Title() string { return f.id }
func (f gateFeature) Jobs() []jobs.Job { return nil }
func (f gateFeature) Migrations() []string { return nil }
func (f gateFeature) Mount(r shell.Router, _ shell.Deps) {
	r.Handle(http.MethodGet, "/api/x", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	r.Handle(http.MethodPost, "/api/x", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
}

func cookieFor(mgr *auth.Manager, user string) *http.Cookie {
	return &http.Cookie{
		Name:  auth.CookieName,
		Value: mgr.Sign(user, time.Now().Add(time.Hour)),
	}
}

func doGateReq(t *testing.T, h http.Handler, mgr *auth.Manager, method, path, user string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.AddCookie(cookieFor(mgr, user))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func newGateServer(store *authz.Store, mgr *auth.Manager, features []shell.Feature) *Server {
	return New(Options{
		Auth:          mgr,
		AdminUser:     "root",
		AdminPass:     "x",
		Authz:         store,
		AllFeatures:   features,
		AllFeatureIDs: []string{"fake"},
	})
}

func TestGate_ReadonlyUser(t *testing.T) {
	store, mgr := newGateFixture(t)
	roles, err := store.ListRoles()
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("reader", "secret123", roles[0].ID))

	h := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}}).Handler()
	assert.Equal(t, http.StatusOK, doGateReq(t, h, mgr, http.MethodGet, "/f/fake/api/x", "reader").Code)
	assert.Equal(t, http.StatusForbidden, doGateReq(t, h, mgr, http.MethodPost, "/f/fake/api/x", "reader").Code)
}

func TestGate_WriteUserAndAudit(t *testing.T) {
	store, mgr := newGateFixture(t)
	roleID, err := store.CreateRole("写入", []authz.Perm{{FeatureID: "fake", Level: authz.LevelWrite}})
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("writer", "secret123", roleID))

	h := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}}).Handler()
	rec := doGateReq(t, h, mgr, http.MethodPost, "/f/fake/api/x?station=cn", "writer")
	require.Equal(t, http.StatusOK, rec.Code)
	audit, err := store.ListAudit(authz.AuditFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, audit, 1)
	assert.Equal(t, "writer", audit[0].Username)
	assert.Equal(t, "fake", audit[0].FeatureID)
	assert.Equal(t, "cn", audit[0].Station)
	assert.Equal(t, http.StatusOK, audit[0].StatusCode)
}

// panicFeature 的写 handler 故意 panic，用于验证审计在下游 panic 时仍落库。
type panicFeature struct{ id string }

func (f panicFeature) ID() string           { return f.id }
func (f panicFeature) Title() string        { return f.id }
func (f panicFeature) Jobs() []jobs.Job     { return nil }
func (f panicFeature) Migrations() []string { return nil }
func (f panicFeature) Mount(r shell.Router, _ shell.Deps) {
	r.Handle(http.MethodPost, "/api/x", func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})
}

// TestGate_AuditWrittenOnHandlerPanic：放行的写请求即便 handler panic，审计也必须落库。
func TestGate_AuditWrittenOnHandlerPanic(t *testing.T) {
	store, mgr := newGateFixture(t)
	roleID, err := store.CreateRole("写入", []authz.Perm{{FeatureID: "fake", Level: authz.LevelWrite}})
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("writer", "secret123", roleID))

	h := newGateServer(store, mgr, []shell.Feature{panicFeature{id: "fake"}}).Handler()

	req := httptest.NewRequest(http.MethodPost, "/f/fake/api/x?station=cn", nil)
	req.AddCookie(cookieFor(mgr, "writer"))
	rec := httptest.NewRecorder()

	// 直接 ServeHTTP 不像标准库 conn.serve 那样 recover，panic 会传到这里；
	// serveWithAudit 保证 panic 前审计已写，这里捕获以完成断言。
	func() {
		defer func() {
			require.NotNil(t, recover(), "handler panic 应向上传播")
		}()
		h.ServeHTTP(rec, req)
	}()

	audit, err := store.ListAudit(authz.AuditFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, audit, 1, "handler panic 时审计仍应落库")
	assert.Equal(t, "writer", audit[0].Username)
	assert.Equal(t, "fake", audit[0].FeatureID)
	assert.Equal(t, "cn", audit[0].Station)
	assert.Equal(t, http.StatusInternalServerError, audit[0].StatusCode, "panic 未写响应头，审计记 500")
}

// TestGate_SuperAdminAuditOnPanic：超管路径同样保证 panic 时审计落库。
func TestGate_SuperAdminAuditOnPanic(t *testing.T) {
	store, mgr := newGateFixture(t)
	h := newGateServer(store, mgr, []shell.Feature{panicFeature{id: "fake"}}).Handler()

	req := httptest.NewRequest(http.MethodPost, "/f/fake/api/x", nil)
	req.AddCookie(cookieFor(mgr, "root"))
	rec := httptest.NewRecorder()

	func() {
		defer func() { _ = recover() }()
		h.ServeHTTP(rec, req)
	}()

	audit, err := store.ListAudit(authz.AuditFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, audit, 1)
	assert.Equal(t, "root", audit[0].Username)
	assert.Equal(t, http.StatusInternalServerError, audit[0].StatusCode)
}

func TestGate_DeniesUnpermittedFeature(t *testing.T) {
	store, mgr := newGateFixture(t)
	roles, err := store.ListRoles()
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("reader", "secret123", roles[0].ID))

	h := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}}).Handler()
	assert.Equal(t, http.StatusForbidden, doGateReq(t, h, mgr, http.MethodGet, "/f/other/api/x", "reader").Code)
}

func TestGate_SuperAdmin(t *testing.T) {
	store, mgr := newGateFixture(t)
	h := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}}).Handler()

	assert.Equal(t, http.StatusOK, doGateReq(t, h, mgr, http.MethodPost, "/f/fake/api/x", "root").Code)
}

func TestGate_DisabledUserRedirects(t *testing.T) {
	store, mgr := newGateFixture(t)
	roles, err := store.ListRoles()
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("ghost", "secret123", roles[0].ID))
	users, err := store.ListUsers()
	require.NoError(t, err)
	require.NoError(t, store.SetUserStatus(users[0].ID, 0))

	h := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}}).Handler()
	rec := doGateReq(t, h, mgr, http.MethodGet, "/f/fake/api/x", "ghost")
	assert.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/login", rec.Header().Get("Location"))
}

func TestGate_FiltersNavigation(t *testing.T) {
	store, mgr := newGateFixture(t)
	roles, err := store.ListRoles()
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("reader", "secret123", roles[0].ID))

	srv := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}, gateFeature{id: "other"}})
	rec := doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/api/features", "reader")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"id":"fake"`)
	assert.NotContains(t, rec.Body.String(), `"id":"other"`)
}

func TestLoginHandler_AuthenticatesDatabaseUser(t *testing.T) {
	store, mgr := newGateFixture(t)
	roles, err := store.ListRoles()
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("reader", "secret123", roles[0].ID))

	srv := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}})
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("user=reader&password=secret123"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)

	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1)
	user, ok := mgr.Verify(cookies[0].Value)
	assert.True(t, ok)
	assert.Equal(t, "reader", user)
}

// TestGate_NonFeaturePathAllowed 验证 spec 第4条：非 /f/ 路径不经权限判断，
// 非超管用户访问 /api/nav 应正常返回（非 403）。
func TestGate_NonFeaturePathAllowed(t *testing.T) {
	store, mgr := newGateFixture(t)
	roles, err := store.ListRoles()
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("reader", "secret123", roles[0].ID))

	h := newGateServer(store, mgr, []shell.Feature{gateFeature{id: "fake"}}).Handler()
	// /api/nav 是非 /f/ 路径，非超管应放行，不得返回 403。
	rec := doGateReq(t, h, mgr, http.MethodGet, "/api/nav", "reader")
	assert.NotEqual(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, http.StatusOK, rec.Code)
}

// TestGate_AuthzNilFallback 验证 Authz==nil 降级：所有请求直接放行，无 panic。
func TestGate_AuthzNilFallback(t *testing.T) {
	_, mgr := newGateFixture(t)
	// 构造不传 Authz 的 Server（nil）。
	srv := New(Options{
		Auth:        mgr,
		AdminUser:   "root",
		AdminPass:   "x",
		Authz:       nil, // 明确 nil — 降级模式
		AllFeatures: []shell.Feature{gateFeature{id: "fake"}},
	})
	h := srv.Handler()

	// GET /f/fake/api/x 应放行（200）。
	recGet := doGateReq(t, h, mgr, http.MethodGet, "/f/fake/api/x", "root")
	assert.Equal(t, http.StatusOK, recGet.Code)

	// POST /f/fake/api/x 也应放行（200），无 panic。
	recPost := doGateReq(t, h, mgr, http.MethodPost, "/f/fake/api/x", "root")
	assert.Equal(t, http.StatusOK, recPost.Code)
}

// TestStatusRecorder_CapturesForbidden 验证 statusRecorder 能正确捕获
// handler 通过 http.Error（内部调 WriteHeader(403)）写入的 403 状态码。
func TestStatusRecorder_CapturesForbidden(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	})
	w := httptest.NewRecorder()
	rec := &statusRecorder{ResponseWriter: w}
	inner.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusForbidden, rec.statusCode())
	assert.Equal(t, http.StatusForbidden, w.Code)
}

// TestStatusRecorder_CapturesImplicit200 验证 handler 直接调 Write 不先 WriteHeader 时，
// statusRecorder 能正确捕获隐式 200。
func TestStatusRecorder_CapturesImplicit200(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	w := httptest.NewRecorder()
	rec := &statusRecorder{ResponseWriter: w}
	inner.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusOK, rec.statusCode())
}
