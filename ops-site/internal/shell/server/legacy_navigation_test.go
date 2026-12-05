package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/mhome"
	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
)

func TestLegacyTopLevelNavigationRedirects(t *testing.T) {
	srv := newTestServer([]shell.Feature{mhome.NewFeature()})
	cases := []struct {
		path string
		want string
	}{
		{"/f", "/app/"},
		{"/f/", "/app/"},
		{"/f/channel", "/app/#%2Ff%2Fchannel%2F"},
		{"/f/errmon/detail?event=42", "/app/#%2Ff%2Ferrmon%2Fdetail%3Fevent=42"},
		{"/f/latmon/?event=7", "/app/#%2Ff%2Flatmon%2F%3Fevent=7"},
		{"/f/datasource/monitor?station=cn", "/app/#%2Ff%2Fdatasource%2Fmonitor%3Fstation=cn"},
		{"/f/datasource/view?id=12", "/app/#%2Ff%2Fdatasource%2Fview%3Fid=12"},
		{"/f/datasource/ops-view", "/app/#%2Ff%2Fdatasource%2Fops-view"},
		{"/f/mhome/", "/app/"},
		{"/f/mhome/monitor?kind=availability", "/app/#%2Ff%2Fmhome%2Fmonitor%3Fkind=availability"},
		{"/f/logaggr/?station=cn", "/app/#%2Fanalytics%2Fembed%3Fpage=logs&station=cn"},
		{"/f/dashboard/", "/app/"},
		{"/f/tokenaggr/", "/app/"},
		{"/f/unknown/old", "/app/"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("Sec-Fetch-Dest", "document")
			req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: srv.opts.Auth.Sign("ops", time.Now().Add(time.Hour))})
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)
			require.Equal(t, http.StatusFound, rec.Code)
			assert.Equal(t, tc.want, rec.Header().Get("Location"))
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))

			anonymous := httptest.NewRecorder()
			req.Header.Del("Cookie")
			srv.Handler().ServeHTTP(anonymous, req)
			assertLoginRedirect(t, anonymous.Result(), tc.path)
		})
	}
}

func TestLegacyNavigationLeavesInternalRequestsAlone(t *testing.T) {
	for _, tc := range []struct {
		method string
		path   string
		dest   string
	}{
		{http.MethodGet, "/f/datasource/view?id=12", "iframe"},
		{http.MethodGet, "/f/datasource/ops-view", "iframe"},
		{http.MethodGet, "/f/datasource/view?id=12", ""},
		{http.MethodGet, "/f/datasource/login?id=12", "document"},
		{http.MethodGet, "/f/datasource/proxy/12/path", "document"},
		{http.MethodGet, "/f/datasource/monitor-proxy/12/embed", "document"},
		{http.MethodGet, "/f/errmon/api/events", "document"},
		{http.MethodGet, "/f/userbalance/api/overview", "empty"},
		{http.MethodPost, "/f/channel/", "document"},
		{http.MethodGet, "/app/", "document"},
		{http.MethodGet, "/static/shell.css", "style"},
	} {
		t.Run(tc.method+" "+tc.path+" "+tc.dest, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("Sec-Fetch-Dest", tc.dest)
			req.Header.Set("Accept", "text/html")
			_, redirected := legacyNavigationTarget(req)
			assert.False(t, redirected)
		})
	}
}

func TestLegacyBareFeatureRootWithoutFetchMetadata(t *testing.T) {
	srv := newTestServer(nil)
	for _, path := range []string{"/f", "/f/"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: srv.opts.Auth.Sign("ops", time.Now().Add(time.Hour))})
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		require.Equal(t, http.StatusFound, rec.Code)
		assert.Equal(t, "/app/", rec.Header().Get("Location"))
	}
}
