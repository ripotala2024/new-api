package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/config"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/server"
)

func TestFeaturePagesDoNotDisplayLiteralNewlines(t *testing.T) {
	handler, mgr := newFeaturePageServer(t)
	// 渠道健康、报错监控、延迟预警已迁移为 SPA 原生页，见 TestMigratedFeaturePagesRedirectToApp。
	paths := []string{"/f/channel/", "/f/datasource/", "/f/datasource/operate"}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: mgr.Sign("ops", time.Now().Add(time.Hour))})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Contains(t, rec.Header().Get("Content-Type"), "text/html")

			doc, err := html.Parse(rec.Body)
			require.NoError(t, err)
			// HTML 解析器会把 <head> 中误写的普通文本移入正文。
			for node := range doc.Descendants() {
				if node.Type == html.TextNode && node.Parent.Data == "body" {
					assert.NotEqual(t, `\n`, strings.TrimSpace(node.Data), `页面正文不应显示字面量 \n`)
				}
			}
		})
	}
}

// newFeaturePageServer 按 serve 的方式装配全部功能（本地库落在临时目录），返回外壳 handler。
func newFeaturePageServer(t *testing.T) (http.Handler, *auth.Manager) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("OPS_SECRET_KEY", testSecretKey)
	deps, store, err := buildDeps(&config.Config{}, featureMigrations())
	require.NoError(t, err)
	t.Cleanup(store.Close)

	mgr := auth.New([]byte(testSecretKey))
	return server.New(server.Options{Auth: mgr, AdminUser: "ops", AllFeatures: allFeatures(), Deps: deps}).Handler(), mgr
}

// 已迁移为 SPA 原生页的旧地址（书签、钉钉告警链接）经完整外壳（登录网关 + 功能挂载）
// 落到 /app/ 中的同一页面，查询串保留；未登录时先进登录页，重定向不绕过网关。
func TestMigratedFeaturePagesRedirectToApp(t *testing.T) {
	handler, mgr := newFeaturePageServer(t)
	cases := map[string]string{
		"/f/errmon/":                "/app/#%2Ff%2Ferrmon%2F",
		"/f/errmon/detail?event=42": "/app/#%2Ff%2Ferrmon%2Fdetail%3Fevent=42",
		"/f/latmon/":                "/app/#%2Ff%2Flatmon%2F",
		"/f/latmon/?event=7":        "/app/#%2Ff%2Flatmon%2F%3Fevent=7",
		"/f/userbalance/":           "/app/#%2Ff%2Fuserbalance%2F",
		"/f/datasource/monitor":     "/app/#%2Ff%2Fdatasource%2Fmonitor",
	}
	for target, want := range cases {
		t.Run(target, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: mgr.Sign("ops", time.Now().Add(time.Hour))})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			require.Equal(t, http.StatusFound, rec.Code)
			assert.Equal(t, want, rec.Header().Get("Location"))

			anonymous := httptest.NewRecorder()
			handler.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, target, nil))
			require.Equal(t, http.StatusFound, anonymous.Code)
			assert.True(t, strings.HasPrefix(anonymous.Header().Get("Location"), "/login?"), "未登录应先进登录页，实际 %s", anonymous.Header().Get("Location"))
		})
	}
}

func TestRetiredFeatureRoutesAreOffline(t *testing.T) {
	handler, mgr := newFeaturePageServer(t)
	for _, target := range []string{"/f/dashboard/", "/f/tokenaggr/", "/f/logaggr/"} {
		t.Run(target, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: mgr.Sign("ops", time.Now().Add(time.Hour))})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusNotFound, rec.Code)
		})
	}
}
