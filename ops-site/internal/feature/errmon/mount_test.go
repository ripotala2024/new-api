package errmon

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
// 用真 ServeMux 验证 Mount 出来的路由能被真实请求命中——handler 直调的单测
// 覆盖不到路由模式写错这类问题。
type muxRouter struct {
	mux    *http.ServeMux
	prefix string
}

func (r muxRouter) Handle(method, pattern string, h http.HandlerFunc) {
	r.mux.HandleFunc(method+" "+r.prefix+pattern, h)
}

// mountForTest 按外壳的方式挂载 feature，返回可直接发请求的 mux。
// deps 的 LocalDB 返回 nil 时走降级分支。
func mountForTest(t *testing.T, deps shell.Deps) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	f := NewFeature()
	f.Mount(muxRouter{mux: mux, prefix: "/f/errmon"}, deps)
	return mux
}

// mountWithDB 挂载带本地库的完整 feature。
func mountWithDB(t *testing.T) *http.ServeMux {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))
	return mountForTest(t, shell.Deps{
		LocalDB: func(string) *sql.DB { return db },
	})
}

// TestMountRedirectsPagesToApp 列表与事件详情已迁移为 SPA 原生页：旧地址（书签、
// 钉钉告警里的 /f/errmon/detail?event=<id>）必须落到外壳中的同一页面，且保留 event 参数。
func TestMountRedirectsPagesToApp(t *testing.T) {
	cases := []struct {
		path     string
		location string
	}{
		{"/f/errmon/", "/app/#%2Ff%2Ferrmon%2F"},
		{"/f/errmon/detail?event=1", "/app/#%2Ff%2Ferrmon%2Fdetail%3Fevent=1"},
	}
	mux := mountWithDB(t)
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))

			require.Equal(t, http.StatusFound, rec.Code)
			assert.Equal(t, tc.location, rec.Header().Get("Location"))
		})
	}
}

// TestMountDegradesWithoutLocalDB 本地库不可用时页面照常重定向（页内展示接口错误），
// 接口返回 503 与可读原因而不是 panic。
func TestMountDegradesWithoutLocalDB(t *testing.T) {
	mux := mountForTest(t, shell.Deps{LocalDB: func(string) *sql.DB { return nil }})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/errmon/detail?event=7", nil))
	require.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/app/#%2Ff%2Ferrmon%2Fdetail%3Fevent=7", rec.Header().Get("Location"))

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/errmon/api/events?p=1", nil))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Contains(t, rec.Body.String(), "errmon local db unavailable")
}

// TestMountWithoutStationsHasNoJobs 无站点注册表时不注册拉取任务，
// 且站点接口返回空数组（不 panic）。
func TestMountWithoutStationsHasRetentionJob(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))

	mux := http.NewServeMux()
	f := NewFeature()
	f.Mount(muxRouter{mux: mux, prefix: "/f/errmon"},
		shell.Deps{LocalDB: func(string) *sql.DB { return db }})

	require.Len(t, f.Jobs(), 1)
	assert.Equal(t, "errmon.retention", f.Jobs()[0].Name)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/errmon/api/stations", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "[]", "无注册表时应返回空数组")
}
