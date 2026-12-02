package userbalance

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// muxRouter 复刻外壳 server.muxRouter 的前缀拼接（method+" "+prefix+pattern），
// 用真 ServeMux 验证 Mount 出来的路由能被真实请求命中——单测里 handler 直调
// 覆盖不到路由模式写错、静态资源前缀不匹配这类问题。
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
	f := NewFeature()
	f.Mount(muxRouter{mux: mux, prefix: "/f/userbalance"}, deps)
	return mux
}

// TestMountRedirectsPageToApp 页面已迁移为 SPA 原生页：旧地址（书签、其他页面的链接）
// 必须落到外壳中的同一页面。依赖缺失时也一样，页面自行展示接口错误，不能整页 404/503。
func TestMountRedirectsPageToApp(t *testing.T) {
	mux := mountForTest(t, shell.Deps{}) // 故意不给 LocalDB/Stations，走降级分支
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/userbalance/", nil))

	require.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/app/#%2Ff%2Fuserbalance%2F", rec.Header().Get("Location"))
}

// TestMountDegradesAPIsWhenDepsMissing 依赖缺失时 API 回 503 且带可读错误，
// 而不是 panic 或静默回空列表让人以为「没数据」。
func TestMountDegradesAPIsWhenDepsMissing(t *testing.T) {
	mux := mountForTest(t, shell.Deps{})
	for _, path := range []string{
		"/f/userbalance/api/overview",
		"/f/userbalance/api/stations",
		"/f/userbalance/api/watches",
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code, "path=%s", path)
		assert.Contains(t, rec.Body.String(), "error", "path=%s 应回结构化错误体", path)
	}
}

// TestFeatureMetadata ID 决定路由前缀与权限实体名，Title 是侧栏显示名，
// 改动会同时影响 group.go 映射、shell-nav 图标与 authz 权限记录，故锁定。
func TestFeatureMetadata(t *testing.T) {
	f := NewFeature()
	assert.Equal(t, "userbalance", f.ID())
	assert.Equal(t, "用户余额监控", f.Title())
	assert.NotEmpty(t, f.Migrations(), "有状态 feature 必须返回建表 DDL")
}

// TestJobsRegisteredOnlyWhenDepsPresent 依赖缺失时不得注册 job——
// 否则调度器会周期性调用一个持有 nil store 的 job 而 panic。
func TestJobsRegisteredOnlyWhenDepsPresent(t *testing.T) {
	f := NewFeature()
	f.Mount(muxRouter{mux: http.NewServeMux(), prefix: "/f/userbalance"}, shell.Deps{})
	assert.Empty(t, f.Jobs(), "依赖缺失时不应注册周期任务")
}
