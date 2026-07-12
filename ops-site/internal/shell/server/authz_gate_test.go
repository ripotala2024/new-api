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
