package dashboard

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// muxRouter 复刻外壳 server.muxRouter 的前缀拼接（method+" "+prefix+pattern），
// 用真 ServeMux 验证 Mount 出来的路由能被真实请求命中，覆盖页面重定向与 API 路由的优先级。
type muxRouter struct {
	mux    *http.ServeMux
	prefix string
}

func (r muxRouter) Handle(method, pattern string, h http.HandlerFunc) {
	r.mux.HandleFunc(method+" "+r.prefix+pattern, h)
}

// mountForTest 按外壳的方式挂载 feature，返回可直接发请求的 mux。
func mountForTest(t *testing.T, deps shell.Deps) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	NewFeature().Mount(muxRouter{mux: mux, prefix: "/f/dashboard"}, deps)
	return mux
}

func serve(mux *http.ServeMux, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

// TestMountRedirectsPageToApp 页面已迁移为 SPA 原生页（web/src/features/dashboard）：
// 旧地址（书签、侧栏旧链接）必须落到外壳中的同一页面。本地库可用与不可用两个 Mount 分支都要重定向，
// 同时页面重定向不能吞掉同前缀下的 API：
//   - 本地库可用：v2 接口照常由各自 handler 处理（无上游时 503 JSON，code=no_upstream）；
//   - 本地库不可用：接口仍是迁移前的 503 纯文本，页面据此显示错误，而不是拿到 SPA 的 HTML。
func TestMountRedirectsPageToApp(t *testing.T) {
	db := newTestDB(t)
	cases := []struct {
		name    string
		deps    shell.Deps
		apiCode int
		apiBody string
	}{
		{
			name:    "local db available",
			deps:    shell.Deps{LocalDB: func(string) *sql.DB { return db }},
			apiCode: http.StatusServiceUnavailable,
			apiBody: `"code":"no_upstream"`,
		},
		{
			name:    "local db unavailable",
			deps:    shell.Deps{LocalDB: func(string) *sql.DB { return nil }},
			apiCode: http.StatusServiceUnavailable,
			apiBody: "dashboard local db unavailable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := mountForTest(t, tc.deps)

			page := serve(mux, "/f/dashboard/")
			require.Equal(t, http.StatusFound, page.Code)
			assert.Equal(t, "/app/#%2Ff%2Fdashboard%2F", page.Header().Get("Location"))

			api := serve(mux, "/f/dashboard/api/kpi?station=cn&range=today&user_id=0")
			assert.Equal(t, tc.apiCode, api.Code)
			assert.Contains(t, api.Body.String(), tc.apiBody)
		})
	}
}
