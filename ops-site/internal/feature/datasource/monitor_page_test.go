package datasource

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMountRedirectsMonitorPageToApp 渠道余额监控与数据源设置 5 个 Tab 已迁移为 SPA 原生页：
// 旧地址必须落到外壳中的同一页面。存储不可用时也一样，页面自行展示接口错误，不能整页 404/503。
func TestMountRedirectsMonitorPageToApp(t *testing.T) {
	mux := http.NewServeMux()
	// 故意不给本地库，走降级分支：页面路由与存储是否可用无关。
	deps := shell.Deps{LocalDB: func(string) *sql.DB { return nil }}
	NewFeature().Mount(linkedProxyTestRouter{mux: mux}, deps)

	cases := map[string]string{
		"/f/datasource/":              "/app/#%2Ff%2Fdatasource%2F",
		"/f/datasource/operate":       "/app/#%2Ff%2Fdatasource%2Foperate",
		"/f/datasource/upstream":      "/app/#%2Ff%2Fdatasource%2Fupstream",
		"/f/datasource/linked":        "/app/#%2Ff%2Fdatasource%2Flinked",
		"/f/datasource/ops-linked":    "/app/#%2Ff%2Fdatasource%2Fops-linked",
		"/f/datasource/monitor-sites": "/app/#%2Ff%2Fdatasource%2Fmonitor-sites",
		"/f/datasource/monitor":       "/app/#%2Ff%2Fdatasource%2Fmonitor",
	}
	for path, want := range cases {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusFound, rec.Code, "path=%s", path)
		assert.Equal(t, want, rec.Header().Get("Location"), "path=%s", path)
	}
}
