package userbalance

import (
	"net/http"
	"net/http/httptest"
	"strings"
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

// TestMountServesIndexPage 功能页根路径必须返回内嵌 HTML。
// 依赖缺失时也要能打开页面（页内自行提示错误），不能整页 404/503。
func TestMountServesIndexPage(t *testing.T) {
	mux := mountForTest(t, shell.Deps{}) // 故意不给 LocalDB/Stations，走降级分支
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/userbalance/", nil))

	require.Equal(t, http.StatusOK, rec.Code, "依赖缺失时页面仍须可打开")
	assert.Contains(t, rec.Header().Get("Content-Type"), "text/html")
	body := rec.Body.String()
	assert.Contains(t, body, "用户余额监控")
	assert.Contains(t, body, `id="tableMount"`, "表格挂载点必须存在")
}

// TestMountServesAppJS app.js 走 /f/userbalance/ui/ 静态路由。
// index.html 里硬编码了这个 URL，若 StripPrefix 前缀写错会 404、整页 JS 失效，
// 而后端单测完全发现不了。
func TestMountServesAppJS(t *testing.T) {
	mux := mountForTest(t, shell.Deps{})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/userbalance/ui/app.js", nil))

	require.Equal(t, http.StatusOK, rec.Code, "app.js 必须能被 index.html 引用到")
	body := rec.Body.String()
	assert.Contains(t, body, "/f/userbalance/api", "app.js 应含 API 前缀常量")
	assert.NotEmpty(t, body)
}

// TestIndexHTMLReferencesServableAssets index.html 里引用的每个本功能静态资源
// 都必须真能取到——防止改了文件名却忘了同步 HTML。
func TestIndexHTMLReferencesServableAssets(t *testing.T) {
	mux := mountForTest(t, shell.Deps{})
	html := string(indexHTML)

	// 提取 src="/f/userbalance/..." 的引用
	const marker = `src="/f/userbalance/`
	var refs []string
	for rest := html; ; {
		i := strings.Index(rest, marker)
		if i < 0 {
			break
		}
		rest = rest[i+len(`src="`):]
		end := strings.IndexByte(rest, '"')
		require.Positive(t, end, "src 属性未闭合")
		refs = append(refs, rest[:end])
		rest = rest[end:]
	}
	require.NotEmpty(t, refs, "index.html 应至少引用一个本功能静态资源")

	for _, ref := range refs {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, ref, nil))
		assert.Equal(t, http.StatusOK, rec.Code, "index.html 引用的 %s 取不到", ref)
	}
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
