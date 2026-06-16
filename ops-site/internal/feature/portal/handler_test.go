package portal

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
)

type recordRouter struct {
	handlers map[string]http.HandlerFunc
}

func (rr *recordRouter) Handle(method, pattern string, h http.HandlerFunc) {
	rr.handlers[method+" "+pattern] = h
}

func TestSitesHandlerAndNoPersistence(t *testing.T) {
	f := NewFeature()
	rr := &recordRouter{handlers: map[string]http.HandlerFunc{}}
	// LocalDB 被触碰即 panic —— portal 无持久化。Upstream 留 nil，
	// 若 portal 误调用上游会 nil-panic，同样能暴露依赖越界。
	deps := shell.Deps{
		LocalDB: func(string) *sql.DB { panic("portal 触碰 LocalDB —— 违反无持久化约定！") },
	}
	f.Mount(rr, deps)

	if f.Migrations() != nil {
		t.Errorf("Migrations() should be nil")
	}
	if f.Jobs() != nil {
		t.Errorf("Jobs() should be nil")
	}

	h := rr.handlers["GET /api/sites"]
	if h == nil {
		t.Fatal("sites handler not registered at /api/sites")
	}
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/sites", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d", rec.Code)
	}
	var out struct {
		Sites []Site `json:"sites"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	// Mount 用默认 ./portal.yaml 重载了 sites；至少结构正确、可解析。
	if out.Sites == nil {
		t.Errorf("sites should be non-nil array")
	}
}
