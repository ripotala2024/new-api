package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

// TestFeaturesNavReflectsEnabled 验证 /api/features 仅含已启用 feature 的 {id,title}。
func TestFeaturesNavReflectsEnabled(t *testing.T) {
	all := []shell.Feature{
		fakeFeature{id: "channel"},
		fakeFeature{id: "report"},
		fakeFeature{id: "portal"},
	}
	srv := newTestServer([]string{"channel", "portal"}, all)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedReq(t, srv, "/api/features"))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d", rec.Code)
	}
	var out struct {
		Features []navItem `json:"features"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Features) != 2 {
		t.Fatalf("want 2 nav items, got %d (%+v)", len(out.Features), out.Features)
	}
	ids := out.Features[0].ID + "," + out.Features[1].ID
	if !strings.Contains(ids, "channel") || !strings.Contains(ids, "portal") {
		t.Errorf("nav ids=%q, want channel+portal", ids)
	}
	if strings.Contains(ids, "report") {
		t.Errorf("disabled report should not appear in nav")
	}
}

// TestHomePageRendersNav 验证首页渲染已启用 feature 链接。
func TestHomePageRendersNav(t *testing.T) {
	all := []shell.Feature{fakeFeature{id: "modeltest"}}
	srv := newTestServer([]string{"modeltest"}, all)

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, authedReq(t, srv, "/"))
	if rec.Code != http.StatusOK {
		t.Fatalf("home code=%d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `href="/f/modeltest/"`) {
		t.Errorf("home page missing modeltest nav link; body=%s", body)
	}
}
