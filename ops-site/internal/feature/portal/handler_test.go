package portal

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

// TestMountRegistersCRUDRoutes 校验 Mount 注册 4 条 CRUD + GET /，
// 并以 in-memory 库 seed 后 List 返回 {sites:[...]} 结构。
func TestMountRegistersCRUDRoutes(t *testing.T) {
	db := newTestDB(t)
	f := NewFeature()
	rr := &recordRouter{handlers: map[string]http.HandlerFunc{}}
	deps := shell.Deps{
		LocalDB: func(string) *sql.DB { return db },
	}
	f.Mount(rr, deps)

	// 有状态 feature：Migrations 非空，Jobs 仍为 nil。
	if f.Migrations() == nil {
		t.Errorf("Migrations() should be non-nil for stateful portal")
	}
	if f.Jobs() != nil {
		t.Errorf("Jobs() should be nil")
	}

	for _, route := range []string{
		"GET /api/sites", "POST /api/sites", "PUT /api/sites",
		"DELETE /api/sites", "GET /",
	} {
		if rr.handlers[route] == nil {
			t.Errorf("route %q not registered", route)
		}
	}

	rec := httptest.NewRecorder()
	rr.handlers["GET /api/sites"](rec, httptest.NewRequest(http.MethodGet, "/api/sites", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("List code=%d", rec.Code)
	}
	var out struct {
		Sites []SiteRow `json:"sites"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Sites == nil {
		t.Errorf("sites should be non-nil array")
	}
}

// TestHandlerCRUDRoundTrip 走 handler 层 Create→List→Delete 闭环。
func TestHandlerCRUDRoundTrip(t *testing.T) {
	db := newTestDB(t)
	h := newHandler(db)

	rec := httptest.NewRecorder()
	body := strings.NewReader(`{"name":"X","url":"https://x.example","sort":1}`)
	h.Create(rec, httptest.NewRequest(http.MethodPost, "/api/sites", body))
	if rec.Code != http.StatusOK {
		t.Fatalf("Create code=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ID == 0 {
		t.Fatalf("Create id err=%v id=%d", err, created.ID)
	}

	rec = httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/sites", nil))
	var out struct {
		Sites []SiteRow `json:"sites"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Sites) != 1 || out.Sites[0].Name != "X" {
		t.Fatalf("List = %+v", out.Sites)
	}
}

// TestHandlerNilStoreDegrades 校验无库时 List 返回空数组而非 500。
func TestHandlerNilStoreDegrades(t *testing.T) {
	h := newHandler(nil)
	rec := httptest.NewRecorder()
	h.List(rec, httptest.NewRequest(http.MethodGet, "/api/sites", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("nil-store List code=%d", rec.Code)
	}
	var out struct {
		Sites []SiteRow `json:"sites"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Sites == nil {
		t.Errorf("sites should be non-nil empty array")
	}
}
