package errmon

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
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

// mountForTest 按外壳的方式挂载 feature，返回可直接发请求的 mux。
// deps 不给 LocalDB 时走降级分支（页面仍须可打开）。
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

// TestMountServesIndexPage 功能页根路径必须返回内嵌 HTML。
func TestMountServesIndexPage(t *testing.T) {
	mux := mountWithDB(t)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/errmon/", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "text/html")
	body := rec.Body.String()
	assert.Contains(t, body, "报错监控")
	assert.Contains(t, body, `id="listMount"`, "事件卡片挂载点必须存在")
}

// TestMountServesStaticAssets 静态资源走 /f/errmon/ui/ 路由。
// 两个页面的 HTML 里硬编码了这些 URL，若 StripPrefix 前缀写错会 404、整页失效，
// 而后端单测完全发现不了。同时校验各文件承载的关键职责没有跑丢。
func TestMountServesStaticAssets(t *testing.T) {
	mux := mountWithDB(t)
	cases := []struct {
		path  string
		musts []string
	}{
		{"/f/errmon/ui/app.js", []string{
			"/f/errmon/api/events",    // 列表
			"/f/errmon/api/overview",  // 统计区
			"/f/errmon/detail?event=", // 跳二级详情页
		}},
		{"/f/errmon/ui/detail.js", []string{
			"/f/logaggr/api/trace", // 链路复用日志归集
			"/calls?scope=same",    // Tab② 当前用户
			"/calls?scope=other",   // Tab③ 其他用户
			"/channels",            // Tab④ 渠道
		}},
		{"/f/errmon/ui/errmon.css", []string{
			"em-card",   // 列表卡片
			"em-tabbar", // 详情四视角 Tab
		}},
	}
	for _, tc := range cases {
		t.Run(path.Base(tc.path), func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			require.Equal(t, http.StatusOK, rec.Code, "%s 必须可取到", tc.path)
			for _, m := range tc.musts {
				assert.Contains(t, rec.Body.String(), m)
			}
		})
	}
}

// TestMountServesDetailPage 详情是独立二级页面（非抽屉），
// 承载四视角 Tab；URL 带 event 参数可直接分享。
func TestMountServesDetailPage(t *testing.T) {
	mux := mountWithDB(t)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/errmon/detail?event=1", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "text/html")
	body := rec.Body.String()
	for _, id := range []string{
		`id="tabbar"`, `id="panel-t1"`, `id="panel-t2"`,
		`id="panel-t3"`, `id="panel-t4"`, `id="statGrid"`, `id="timeline"`,
	} {
		assert.Contains(t, body, id, "详情页缺少 %s", id)
	}
}

// TestHTMLReferencesServableAssets 两个页面里 src/href 引用的每个本功能资源
// 都必须真能取到——防止改了文件名却忘了同步 HTML（CSS 现由两页共用，尤其易漏）。
func TestHTMLReferencesServableAssets(t *testing.T) {
	mux := mountWithDB(t)
	for name, html := range map[string]string{
		"index.html":  string(indexHTML),
		"detail.html": string(detailHTML),
	} {
		refs := extractLocalRefs(html)
		require.NotEmpty(t, refs, "%s 应至少引用一个本功能静态资源", name)
		for _, ref := range refs {
			t.Run(name+"→"+path.Base(ref), func(t *testing.T) {
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, ref, nil))
				assert.Equal(t, http.StatusOK, rec.Code, "%s 引用的 %s 必须可取到", name, ref)
			})
		}
	}
}

// extractLocalRefs 提取 HTML 中 src=/href= 指向本功能 /f/errmon/ui/ 的资源路径。
func extractLocalRefs(html string) []string {
	const prefix = `/f/errmon/ui/`
	refs := make([]string, 0, 3)
	for _, attr := range []string{`src="`, `href="`} {
		for rest := html; ; {
			i := strings.Index(rest, attr)
			if i < 0 {
				break
			}
			rest = rest[i+len(attr):]
			j := strings.IndexByte(rest, '"')
			if j < 0 {
				break
			}
			if v := rest[:j]; strings.HasPrefix(v, prefix) {
				refs = append(refs, v)
			}
			rest = rest[j:]
		}
	}
	return refs
}

// TestMountDegradesWithoutLocalDB 本地库不可用时页面返回 503 而非 panic。
func TestMountDegradesWithoutLocalDB(t *testing.T) {
	mux := mountForTest(t, shell.Deps{LocalDB: func(string) *sql.DB { return nil }})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/errmon/", nil))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

// TestMountWithoutStationsHasNoJobs 无站点注册表时不注册拉取任务，
// 且站点接口返回空数组（不 panic）。
func TestMountWithoutStationsHasNoJobs(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))

	mux := http.NewServeMux()
	f := NewFeature()
	f.Mount(muxRouter{mux: mux, prefix: "/f/errmon"},
		shell.Deps{LocalDB: func(string) *sql.DB { return db }})

	assert.Empty(t, f.Jobs(), "无站点注册表时不应注册拉取任务")

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/errmon/api/stations", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "[]", "无注册表时应返回空数组")
}
