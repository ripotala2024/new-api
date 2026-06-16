package portal

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
)

type recordRouter struct {
	handlers map[string]http.HandlerFunc
}

func (rr *recordRouter) Handle(method, pattern string, h http.HandlerFunc) {
	rr.handlers[method+" "+pattern] = h
}

func TestMountRegistersRoutesNoLocalDB(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "portal.yaml")
	if err := os.WriteFile(path, []byte("sites:\n  - {name: A站, url: https://a.internal}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPS_PORTAL_CONFIG", path)

	f := NewFeature()
	rr := &recordRouter{handlers: map[string]http.HandlerFunc{}}
	deps := shell.Deps{
		LocalDB: func(string) *sql.DB { panic("portal 不应触碰 LocalDB！") },
	}
	f.Mount(rr, deps)

	if f.Migrations() != nil {
		t.Errorf("Migrations() should be nil for config-file-backed portal")
	}
	if f.Jobs() != nil {
		t.Errorf("Jobs() should be nil")
	}
	for _, route := range []string{"GET /api/sites", "POST /api/sites", "PUT /api/sites", "DELETE /api/sites"} {
		if rr.handlers[route] == nil {
			t.Errorf("route %q not registered", route)
		}
	}
}

func TestHandlerCRUDRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "portal.yaml")
	h := newHandler(path, nil)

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

	// Delete
	rec = httptest.NewRecorder()
	h.Delete(rec, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/api/sites?id=%d", created.ID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("Delete code=%d", rec.Code)
	}

	// 验证内存和磁盘均已清空
	rec = httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/sites", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Sites) != 0 {
		t.Fatalf("after delete sites=%+v", out.Sites)
	}
	onDisk, _ := loadPortalConfig(path)
	if len(onDisk) != 0 {
		t.Errorf("disk not cleared: %+v", onDisk)
	}
}

func TestHandlerRejectsBlankFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "portal.yaml")
	h := newHandler(path, nil)
	rec := httptest.NewRecorder()
	h.Create(rec, httptest.NewRequest(http.MethodPost, "/api/sites",
		strings.NewReader(`{"name":"","url":"https://x.example"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", rec.Code)
	}
}

func TestHandlerNilConfigPathDegrades(t *testing.T) {
	h := newHandler("", nil)
	rec := httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/sites", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("List code=%d", rec.Code)
	}
	var out struct {
		Sites []SiteRow `json:"sites"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Sites == nil {
		t.Error("sites should be non-nil empty array")
	}
}
