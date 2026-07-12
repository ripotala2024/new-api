package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
)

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
