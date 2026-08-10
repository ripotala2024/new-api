package logsync

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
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

func TestMountServesIndexPage(t *testing.T) {
	mux, _ := mountWithDB(t)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/logsync/", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "text/html")
	body := rec.Body.String()
	assert.Contains(t, body, "日志同步")
	assert.Contains(t, body, `id="rule-rows"`, "规则表格挂载点必须存在")
	assert.Contains(t, body, `id="rule-modal"`, "新增/编辑弹窗必须存在")
}

// 静态资源走 /f/logsync/ui/ 路由。index.html 里硬编码了这些 URL，
// StripPrefix 前缀写错会 404、整页失效，而后端 handler 单测发现不了。
func TestMountServesStaticAssets(t *testing.T) {
	mux, _ := mountWithDB(t)
	cases := []struct {
		path  string
		musts []string
	}{
		{"/f/logsync/ui/app.js", []string{
			"/f/logsync/api",       // API 基址
			"/rules",               // 规则 CRUD
			"/run",                 // 立即同步
			"/reset",               // 重置位点
		}},
		{"/f/logsync/ui/logsync.css", []string{
			"ls-route",  // 同步方向列
			"ls-cursor", // 同步进度列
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

// index.html 里 src/href 引用的每个本功能资源都必须真能取到，
// 防止改了文件名却忘了同步 HTML。
func TestHTMLReferencesServableAssets(t *testing.T) {
	mux, _ := mountWithDB(t)
	refs := extractLocalRefs(string(indexHTML))
	require.NotEmpty(t, refs, "index.html 应至少引用一个本功能静态资源")
	for _, ref := range refs {
		t.Run(path.Base(ref), func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, ref, nil))
			assert.Equal(t, http.StatusOK, rec.Code, "index.html 引用的 %s 必须可取到", ref)
		})
	}
}

func extractLocalRefs(html string) []string {
	const prefix = `/f/logsync/ui/`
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

// 括号配平检查，兜住「删函数留下孤立 }」这类破损。
// Go 侧无 JS 引擎做完整语法校验，但配平是最易被编辑破坏的不变量：
// 一旦失衡整个 app.js 解析失败、页面所有脚本静默失效，而后端测试仍全绿。
//
// 已知局限：stripJSNoise 不识别正则字面量。若 app.js 里出现含引号的正则
// （如 /["']/），引号会被误判为字符串起始并使计数错乱。故 app.js 刻意避开了
// 这种写法（见其中 ESC_MAP 的注释），新增代码同样应避免。
func TestUIScriptHasBalancedBraces(t *testing.T) {
	src, err := uiFS.ReadFile("ui/app.js")
	require.NoError(t, err)

	depth, line := 0, 1
	for _, ch := range stripJSNoise(string(src)) {
		switch ch {
		case '\n':
			line++
		case '{':
			depth++
		case '}':
			depth--
			require.GreaterOrEqual(t, depth, 0,
				"app.js 第 %d 行出现多余的 }（可能是删函数时漏删收尾括号）", line)
		}
	}
	assert.Zero(t, depth, "app.js 大括号未配平（差 %d 个）", depth)
}

// stripJSNoise 去掉字符串字面量、模板串与注释，只留代码结构供括号配平检查。
func stripJSNoise(src string) string {
	var out strings.Builder
	const (
		code = iota
		lineComment
		blockComment
		sQuote
		dQuote
		tQuote
	)
	state := code
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch state {
		case code:
			switch {
			case c == '/' && i+1 < len(src) && src[i+1] == '/':
				state, i = lineComment, i+1
			case c == '/' && i+1 < len(src) && src[i+1] == '*':
				state, i = blockComment, i+1
			case c == '\'':
				state = sQuote
			case c == '"':
				state = dQuote
			case c == '`':
				state = tQuote
			default:
				out.WriteByte(c)
			}
		case lineComment:
			if c == '\n' {
				state = code
				out.WriteByte(c) // 保留换行，行号才准
			}
		case blockComment:
			if c == '*' && i+1 < len(src) && src[i+1] == '/' {
				state, i = code, i+1
			} else if c == '\n' {
				out.WriteByte(c)
			}
		case sQuote, dQuote, tQuote:
			if c == '\\' {
				i++ // 跳过转义字符，防 \" 提前结束
				continue
			}
			if (state == sQuote && c == '\'') ||
				(state == dQuote && c == '"') ||
				(state == tQuote && c == '`') {
				state = code
			} else if c == '\n' {
				out.WriteByte(c)
			}
		}
	}
	return out.String()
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

// 本地库不可用时页面返回 503 而非 panic。
func TestMountDegradesWithoutLocalDB(t *testing.T) {
	mux, f := mountForTest(t, shell.Deps{LocalDB: func(string) *sql.DB { return nil }})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/logsync/", nil))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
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
