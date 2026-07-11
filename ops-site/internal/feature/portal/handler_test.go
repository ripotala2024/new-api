package portal

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
)

type recordRouter struct {
	handlers map[string]http.HandlerFunc
}

func (rr *recordRouter) Handle(method, pattern string, h http.HandlerFunc) {
	rr.handlers[method+" "+pattern] = h
}

func TestMountRegistersRoutesWithLocalDB(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}

	f := NewFeature()
	rr := &recordRouter{handlers: map[string]http.HandlerFunc{}}
	deps := shell.Deps{
		LocalDB: func(string) *sql.DB { return db },
	}
	f.Mount(rr, deps)

	if f.Migrations() == nil {
		t.Errorf("Migrations() should not be nil for SQLite-backed portal")
	}
	if f.Jobs() != nil {
		t.Errorf("Jobs() should be nil")
	}
	for _, route := range []string{"GET /api/sites", "POST /api/sites", "PUT /api/sites", "DELETE /api/sites", "GET /"} {
		if rr.handlers[route] == nil {
			t.Errorf("route %q not registered", route)
		}
	}
}

func TestMountDegradesWithoutLocalDB(t *testing.T) {
	f := NewFeature()
	rr := &recordRouter{handlers: map[string]http.HandlerFunc{}}
	deps := shell.Deps{
		LocalDB: func(string) *sql.DB { return nil },
	}
	f.Mount(rr, deps)

	if rr.handlers["GET /"] == nil {
		t.Error("GET / (UI) should still be registered")
	}
	for _, route := range []string{"GET /api/sites", "POST /api/sites", "PUT /api/sites", "DELETE /api/sites"} {
		if rr.handlers[route] != nil {
			t.Errorf("route %q should NOT be registered without LocalDB", route)
		}
	}
}

func newTestHandler(t *testing.T) *handler {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	return newHandler(&portalStore{db: db})
}

func TestHandlerCRUDRoundTrip(t *testing.T) {
	h := newTestHandler(t)

	// Create
	rec := httptest.NewRecorder()
	h.Create(rec, httptest.NewRequest(http.MethodPost, "/api/sites",
		strings.NewReader(`{"name":"X","url":"https://x.example","sort":1}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("Create code=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.ID == 0 {
		t.Fatal("Create: id=0")
	}

	// List
	rec = httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/sites", nil))
	var out struct {
		Sites []SiteRow `json:"sites"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Sites) != 1 || out.Sites[0].Name != "X" {
		t.Fatalf("List=%+v", out.Sites)
	}

	// Update
	rec = httptest.NewRecorder()
	body := fmt.Sprintf(`{"id":%d,"name":"X2","url":"https://x2.example","sort":2}`, created.ID)
	h.Update(rec, httptest.NewRequest(http.MethodPut, "/api/sites", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("Update code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Update missing id -> 404
	rec = httptest.NewRecorder()
	h.Update(rec, httptest.NewRequest(http.MethodPut, "/api/sites",
		strings.NewReader(`{"id":999999,"name":"N","url":"https://n.example"}`)))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("Update missing id code=%d want 404", rec.Code)
	}

	// Delete
	rec = httptest.NewRecorder()
	h.Delete(rec, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/sites?id=%d", created.ID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("Delete code=%d", rec.Code)
	}

	// 验证已清空
	rec = httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/sites", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Sites) != 0 {
		t.Fatalf("after delete sites=%+v", out.Sites)
	}
}

func TestServeView(t *testing.T) {
	f := NewFeature()
	rec := httptest.NewRecorder()
	f.serveView(rec, httptest.NewRequest(http.MethodGet, "/view?id=1", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Header().Get("Content-Type"), "text/html")
	body := rec.Body.String()
	require.Contains(t, body, "<iframe", "承载页应含 iframe")
	require.Contains(t, body, "shell-nav.js", "承载页应引入外壳导航")
}

func TestMountRegistersViewRoute(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	f := NewFeature()
	rr := &recordRouter{handlers: map[string]http.HandlerFunc{}}
	f.Mount(rr, shell.Deps{LocalDB: func(string) *sql.DB { return db }})
	require.NotNil(t, rr.handlers["GET /view"], "有 DB 时应注册 /view")

	// 无 DB 降级分支同样注册 /view。
	rr2 := &recordRouter{handlers: map[string]http.HandlerFunc{}}
	NewFeature().Mount(rr2, shell.Deps{LocalDB: func(string) *sql.DB { return nil }})
	require.NotNil(t, rr2.handlers["GET /view"], "无 DB 降级时也应注册 /view")
}

func TestHandlerRejectsBlankFields(t *testing.T) {
	h := newTestHandler(t)
	rec := httptest.NewRecorder()
	h.Create(rec, httptest.NewRequest(http.MethodPost, "/api/sites",
		strings.NewReader(`{"name":"","url":"https://x.example"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", rec.Code)
	}
}
