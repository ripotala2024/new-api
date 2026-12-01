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

// TestMountRedirectsMonitorPageToApp 渠道余额监控已迁移为 SPA 原生页：旧地址（书签、
// 渠道健康卡片的「余额监控 →」链接）必须落到外壳中的同一页面。存储不可用时也一样，
// 页面自行展示接口错误，不能整页 404/503。
func TestMountRedirectsMonitorPageToApp(t *testing.T) {
	mux := http.NewServeMux()
	// 故意不给本地库，走降级分支：页面路由与存储是否可用无关。
	deps := shell.Deps{LocalDB: func(string) *sql.DB { return nil }}
	NewFeature().Mount(linkedProxyTestRouter{mux: mux}, deps)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/datasource/monitor", nil))

	require.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/app/#%2Ff%2Fdatasource%2Fmonitor", rec.Header().Get("Location"))
}
