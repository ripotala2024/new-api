package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// newProbeEngine 构造一个最小 gin engine，覆盖三类典型路由：
//   - GET /health              → 200 "health"
//   - GET /static/*filepath    → 200 "static:<rest>"
//   - GET /api/v1/known        → 200 "api"
//   - NoRoute                  → 200 "<!doctype html>"（SPA 兜底）
//
// 这样能验证 StripBasePath 把 /ops/... 还原后，下游路由全部命中正确分支。
func newProbeEngine() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/health", func(c *gin.Context) { c.String(http.StatusOK, "health") })
	r.GET("/static/*filepath", func(c *gin.Context) {
		c.String(http.StatusOK, "static:"+c.Param("filepath"))
	})
	r.GET("/api/v1/known", func(c *gin.Context) { c.String(http.StatusOK, "api") })
	r.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.JSON(http.StatusNotFound, gin.H{"code": "route_not_found"})
			return
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte("<!doctype html>"))
	})
	return r
}

func TestStripBasePath_NoOpWhenEmpty(t *testing.T) {
	h := StripBasePath(newProbeEngine(), "")
	req := httptest.NewRequest(http.MethodGet, "/static/js/app.js", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Body.String() != "static:/js/app.js" {
		t.Fatalf("empty basePath should pass through, got code=%d body=%q", w.Code, w.Body.String())
	}
}

func TestStripBasePath_RewritesPrefixedPaths(t *testing.T) {
	h := StripBasePath(newProbeEngine(), "/ops")

	cases := []struct {
		name     string
		path     string
		wantCode int
		wantBody string
		wantCT   string
	}{
		{"static asset", "/ops/static/js/lib-react.7ebabd6b.js", 200, "static:/js/lib-react.7ebabd6b.js", "text/plain"},
		{"api known", "/ops/api/v1/known", 200, "api", "text/plain"},
		{"api unknown", "/ops/api/v1/missing", 404, "", "application/json"},
		{"spa route", "/ops/auth/login", 200, "<!doctype html>", "text/html"},
		{"base root no slash", "/ops", 200, "<!doctype html>", "text/html"},
		{"base root with slash", "/ops/", 200, "<!doctype html>", "text/html"},
		{"unprefixed health (nginx-stripped form)", "/health", 200, "health", "text/plain"},
		{"unprefixed static (nginx-stripped form)", "/static/css/x.css", 200, "static:/css/x.css", "text/plain"},
		{"foreign prefix not stripped", "/opsx/y", 200, "<!doctype html>", "text/html"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != tc.wantCode {
				t.Errorf("%s: code=%d want=%d body=%q", tc.path, w.Code, tc.wantCode, w.Body.String())
			}
			if tc.wantBody != "" && w.Body.String() != tc.wantBody {
				t.Errorf("%s: body=%q want=%q", tc.path, w.Body.String(), tc.wantBody)
			}
			if tc.wantCT != "" && !strings.Contains(w.Header().Get("Content-Type"), tc.wantCT) {
				t.Errorf("%s: content-type=%q want contains %q", tc.path, w.Header().Get("Content-Type"), tc.wantCT)
			}
		})
	}
}

// TestStripBasePath_TrailingSlashTolerant 防止 basePath="/ops/" 这种配置导致剥不掉。
func TestStripBasePath_TrailingSlashTolerant(t *testing.T) {
	h := StripBasePath(newProbeEngine(), "/ops/")
	req := httptest.NewRequest(http.MethodGet, "/ops/static/js/app.js", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || w.Body.String() != "static:/js/app.js" {
		t.Fatalf("trailing slash basePath should still strip, got code=%d body=%q", w.Code, w.Body.String())
	}
}
