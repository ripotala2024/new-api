package channel

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

func TestFeatureContract(t *testing.T) {
	var f shell.Feature = NewFeature()
	if f.ID() != "channel" {
		t.Errorf("ID = %q, want channel", f.ID())
	}
	if f.Title() == "" {
		t.Error("Title empty")
	}
	if f.Jobs() != nil {
		t.Error("薄客户端 Jobs() 应为 nil")
	}
	if f.Migrations() != nil {
		t.Error("薄客户端 Migrations() 应为 nil")
	}
}

// recordRouter 记录注册的路由，验证 Mount 行为。
type recordRouter struct{ routes []string }

func (r *recordRouter) Handle(method, pattern string, _ http.HandlerFunc) {
	r.routes = append(r.routes, method+" "+pattern)
}

func TestFeatureMountRegistersRoutes(t *testing.T) {
	f := NewFeature()
	rr := &recordRouter{}
	f.Mount(rr, shell.Deps{Upstream: func(string) upstream.Upstream { return nil }})
	want := []string{
		"GET /api/list",
		"POST /api/disable",
		"POST /api/enable",
		"GET /",
	}
	if len(rr.routes) != len(want) {
		t.Fatalf("routes = %v, want %v", rr.routes, want)
	}
	for i, w := range want {
		if rr.routes[i] != w {
			t.Errorf("route[%d] = %q, want %q", i, rr.routes[i], w)
		}
	}
}
