package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

func newTestServer(all []shell.Feature) *Server {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	return New(Options{
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:        m,
		AdminUser:   "ops",
		AdminPass:   "pw",
		AllFeatures: all,
		Deps:        shell.Deps{},
	})
}

func TestServer_MountsAllFeatures(t *testing.T) {
	chMounted, ptMounted := false, false
	all := []shell.Feature{
		fakeFeature{id: "channel", mounted: &chMounted},
		fakeFeature{id: "portal", mounted: &ptMounted},
	}
	srv := newTestServer(all)
	if !chMounted || !ptMounted {
		t.Fatalf("channel=%v portal=%v, want both true", chMounted, ptMounted)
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

func assertLoginRedirect(t *testing.T, resp *http.Response, returnTo string) {
	t.Helper()
	require.Equal(t, http.StatusFound, resp.StatusCode)
	location, err := url.Parse(resp.Header.Get("Location"))
	require.NoError(t, err)
	assert.Empty(t, location.Scheme)
	assert.Empty(t, location.Host)
	assert.Equal(t, "/login", location.Path)
	query := location.Query()
	assert.Equal(t, "1", query.Get("expired"))
	assert.Equal(t, returnTo, query.Get("return"))
}

func TestServer_UnauthedFeatureRedirects(t *testing.T) {
	srv := newTestServer([]shell.Feature{fakeFeature{id: "channel"}})
	const target = "/f/channel/ping"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	assertLoginRedirect(t, rec.Result(), target)
}

func TestServer_RetiredFeatureRoutesAreNotMounted(t *testing.T) {
	srv := newTestServer([]shell.Feature{fakeFeature{id: "dashboard"}})
	cookie := &http.Cookie{Name: auth.CookieName, Value: srv.opts.Auth.Sign("ops", time.Now().Add(time.Hour))}
	for _, path := range []string{"/f/logdegrade/", "/f/chquality/"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(cookie)
		srv.Handler().ServeHTTP(rec, req)
		require.Equalf(t, http.StatusNotFound, rec.Code, "retired route %s should not be mounted", path)
	}
}

func TestServer_LoginPageIsPublic(t *testing.T) {
	srv := newTestServer(nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("login code=%d, want 200", rec.Code)
	}
}
