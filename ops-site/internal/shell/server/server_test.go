package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

// fakeFeature 是测试用空 Feature，记录是否被 Mount。
type fakeFeature struct {
	id      string
	mounted *bool
}

func (f fakeFeature) ID() string    { return f.id }
func (f fakeFeature) Title() string { return f.id }
func (f fakeFeature) Mount(r shell.Router, _ shell.Deps) {
	if f.mounted != nil {
		*f.mounted = true
	}
	r.Handle(http.MethodGet, "/ping", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("pong"))
	})
}
func (f fakeFeature) Jobs() []jobs.Job     { return nil }
func (f fakeFeature) Migrations() []string { return nil }

func newTestServer(features []string, all []shell.Feature) *Server {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	return New(Options{
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:        m,
		AdminUser:   "ops",
		AdminPass:   "pw",
		Features:    features,
		AllFeatures: all,
		Deps:        shell.Deps{},
	})
}

func TestServer_MountsOnlyEnabledFeatures(t *testing.T) {
	chMounted, rpMounted := false, false
	all := []shell.Feature{
		fakeFeature{id: "channel", mounted: &chMounted},
		fakeFeature{id: "report", mounted: &rpMounted},
	}
	srv := newTestServer([]string{"channel"}, all)
	if !chMounted || rpMounted {
		t.Fatalf("channel=%v report=%v, want true/false", chMounted, rpMounted)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/f/channel/ping", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName,
		Value: srv.opts.Auth.Sign("ops", time.Now().Add(time.Hour))})
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "pong" {
		t.Fatalf("code=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestServer_UnauthedFeatureRedirects(t *testing.T) {
	chMounted := false
	all := []shell.Feature{fakeFeature{id: "channel", mounted: &chMounted}}
	srv := newTestServer([]string{"channel"}, all)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/channel/ping", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login" {
		t.Fatalf("code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestServer_LoginPageIsPublic(t *testing.T) {
	srv := newTestServer(nil, nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("login code=%d, want 200", rec.Code)
	}
}
