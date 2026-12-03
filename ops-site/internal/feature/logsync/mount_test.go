package logsync

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// muxRouter 复刻外壳 server.muxRouter 的前缀拼接（method+" "+prefix+pattern），
// 用真 ServeMux 验证 Mount 出来的路由能被真实请求命中——handler 直调的单测
// 覆盖不到路由模式写错、静态资源前缀不匹配这类问题。
type muxRouter struct {
	mux    *http.ServeMux
	prefix string
}

func (r muxRouter) Handle(method, pattern string, h http.HandlerFunc) {
	r.mux.HandleFunc(method+" "+r.prefix+pattern, h)
}

func mountForTest(t *testing.T, deps shell.Deps) (*http.ServeMux, *Feature) {
	t.Helper()
	mux := http.NewServeMux()
	f := NewFeature()
	f.Mount(muxRouter{mux: mux, prefix: "/f/logsync"}, deps)
	return mux, f
}

// mountWithDB 挂载带本地库与站点注册表的完整 feature。
func mountWithDB(t *testing.T) (*http.ServeMux, *Feature) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))

	reg := station.New([]station.Station{
		{ID: "biz1", Name: "业务站1"},
		{ID: "main1", Name: "主站1", IsMain: true},
	}, "biz1")
	return mountForTest(t, shell.Deps{
		LocalDB:  func(string) *sql.DB { return db },
		Stations: reg,
		Upstream: func(string) upstream.Upstream { return noopUpstream{} },
	})
}

// TestMountRedirectsPageToApp 页面已迁移为 SPA 原生页（web/src/features/logsync），
// 旧地址必须重定向到外壳并保留查询串。
func TestMountRedirectsPageToApp(t *testing.T) {
	mux, _ := mountWithDB(t)
	for _, tc := range []struct {
		target string
		want   string
	}{
		{"/f/logsync/", "/app/#%2Ff%2Flogsync%2F"},
		{"/f/logsync/?rule=3", "/app/#%2Ff%2Flogsync%2F%3Frule=3"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))
			require.Equal(t, http.StatusFound, rec.Code)
			assert.Equal(t, tc.want, rec.Header().Get("Location"))
		})
	}
}

// TestMountNoLongerServesLegacyAppJS 旧 UI 脚本路由已移除，不再返回 200 JS 资源。
func TestMountNoLongerServesLegacyAppJS(t *testing.T) {
	mux, _ := mountWithDB(t)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/logsync/ui/app.js", nil))
	assert.NotEqual(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Header().Get("Content-Type"), "javascript")
}

// 路由与 handler 的绑定要真能通：经真 mux 走一遍规则列表接口。
func TestMountRoutesReachHandlers(t *testing.T) {
	mux, _ := mountWithDB(t)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/logsync/api/rules", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "rules")

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/logsync/api/stations", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "main1")

	// 带 {id} 的路由须能解析路径参数（此处规则不存在，预期 404 而非 400/405）。
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/f/logsync/api/rules/7", nil))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

// 本地库不可用时页面仍重定向到 SPA 外壳，API 返回 503 而非 panic。
func TestMountDegradesWithoutLocalDB(t *testing.T) {
	mux, f := mountForTest(t, shell.Deps{LocalDB: func(string) *sql.DB { return nil }})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/logsync/", nil))
	assert.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/app/#%2Ff%2Flogsync%2F", rec.Header().Get("Location"))

	apiRec := httptest.NewRecorder()
	mux.ServeHTTP(apiRec, httptest.NewRequest(http.MethodGet, "/f/logsync/api/rules", nil))
	assert.Equal(t, http.StatusServiceUnavailable, apiRec.Code)
	assert.Contains(t, apiRec.Body.String(), "error")

	assert.Empty(t, f.Jobs())
}

// 无站点注册表时不注册同步任务（无站点无从拉取与投递），
// 且站点接口返回空数组而非 panic。
func TestMountWithoutStationsHasNoJobs(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))

	mux, f := mountForTest(t, shell.Deps{LocalDB: func(string) *sql.DB { return db }})
	assert.Empty(t, f.Jobs(), "无站点注册表时不应注册同步任务")

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/logsync/api/stations", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "[]")
}

// 有站点与上游工厂时须注册同步任务，否则功能形同禁用。
func TestMountRegistersSyncJob(t *testing.T) {
	_, f := mountWithDB(t)
	jobList := f.Jobs()
	require.Len(t, jobList, 1)
	assert.Equal(t, "logsync.sync", jobList[0].Name)
	assert.Positive(t, jobList[0].Interval)
}

// 迁移须在 feature 的 Migrations() 里暴露，否则外壳建不出表。
func TestFeatureExposesMigrations(t *testing.T) {
	f := NewFeature()
	assert.NotEmpty(t, f.Migrations())
	assert.Equal(t, "logsync", f.ID())
	assert.NotEmpty(t, f.Title())
}
