package latmon

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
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

// mountForTest 按外壳的方式挂载 feature，返回 mux 与 feature 本身。
func mountForTest(t *testing.T, deps shell.Deps) (*http.ServeMux, *Feature) {
	t.Helper()
	mux := http.NewServeMux()
	f := NewFeature()
	f.Mount(muxRouter{mux: mux, prefix: "/f/latmon"}, deps)
	return mux, f
}

// mountWithDB 挂载带本地库的完整 feature。
func mountWithDB(t *testing.T) *http.ServeMux {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))
	mux, _ := mountForTest(t, shell.Deps{
		LocalDB: func(string) *sql.DB { return db },
	})
	return mux
}

// TestMountServesIndexPage 功能页根路径必须返回内嵌 HTML。
func TestMountServesIndexPage(t *testing.T) {
	mux := mountWithDB(t)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/latmon/", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "延迟预警")
	assert.Contains(t, rec.Header().Get("Content-Type"), "text/html")
}

// TestHTMLReferencesServableAssets HTML 里引用的每个本功能静态资源都必须真能取到。
//
// 这道守卫针对 StripPrefix 前缀与 HTML 里硬编码路径不一致的问题：
// 一旦写歪，整页 JS 静默 404，Go 侧其他测试全绿但页面完全不能用。
func TestHTMLReferencesServableAssets(t *testing.T) {
	mux := mountWithDB(t)
	refs := extractLocalRefs(string(indexHTML))
	require.NotEmpty(t, refs, "index.html 应至少引用一个本功能静态资源")
	for _, ref := range refs {
		t.Run(path.Base(ref), func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, ref, nil))
			assert.Equal(t, http.StatusOK, rec.Code, "%s 必须可取到", ref)
		})
	}
}

// extractLocalRefs 提取 HTML 中 src=/href= 指向本功能 /f/latmon/ui/ 的资源路径。
func extractLocalRefs(html string) []string {
	const prefix = `/f/latmon/ui/`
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

// TestAPIRoutesAreReachable 每个 API 路由都能被真实请求命中并返回 200。
//
// 断言 200 而非「不是 404」：单事件与样本两条路由在空库上本来就会返回业务
// 404（事件不存在），那种断言分不出「路由没注册」和「路由通了但没数据」。
// 故先入一条真实事件，让所有路由都有数据可返回。
func TestAPIRoutesAreReachable(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))

	store := NewStore(db)
	eventID, _, err := store.IngestBreach(t.Context(), Breach{
		StationID: "main1", ChannelID: 7, ChannelName: "ch-7", ModelName: "gpt-4",
		ThresholdMs: 30000, RatioPct: 62, SampleTotal: 100, SampleHit: 62,
		Samples: []Sample{{
			StationID: "main1", SrcLogID: 1, CreatedAt: 1000,
			Username: "alice", ModelName: "gpt-4", ChannelID: 7, LatencyMs: 45000,
		}},
	}, 2000)
	require.NoError(t, err)
	require.Positive(t, eventID)

	mux, _ := mountForTest(t, shell.Deps{LocalDB: func(string) *sql.DB { return db }})
	for _, p := range []string{
		"/f/latmon/api/stations",
		"/f/latmon/api/config",
		"/f/latmon/api/overview",
		"/f/latmon/api/events",
		"/f/latmon/api/events/1",
		"/f/latmon/api/events/1/samples",
	} {
		t.Run(p, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
			assert.Equal(t, http.StatusOK, rec.Code, "响应体：%s", rec.Body.String())
		})
	}
}

// TestConfigRoundTripViaAPI 配置的 PUT → GET 走完整 HTTP 路径。
// 覆盖「页面能改规则」这条用户可见契约，包括 PUT 方法注册与校验拒绝非法值。
func TestConfigRoundTripViaAPI(t *testing.T) {
	mux := mountWithDB(t)

	body := `{"threshold_ms":45000,"ratio_pct":35,"window_sec":600,` +
		`"poll_sec":120,"min_samples":8,"operator":"bob"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/f/latmon/api/config", strings.NewReader(body))
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "响应体：%s", rec.Body.String())

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/latmon/api/config", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	got := rec.Body.String()
	assert.Contains(t, got, `"threshold_ms":45000`)
	assert.Contains(t, got, `"ratio_pct":35`)
	assert.Contains(t, got, `"min_samples":8`)

	// 非法占比必须被拒绝，不能落库。
	rec = httptest.NewRecorder()
	bad := `{"threshold_ms":45000,"ratio_pct":150,"window_sec":600,` +
		`"poll_sec":120,"min_samples":8}`
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut,
		"/f/latmon/api/config", strings.NewReader(bad)))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

// TestMountDegradesWithoutLocalDB 本地库不可用时页面返回 503 而非 panic。
func TestMountDegradesWithoutLocalDB(t *testing.T) {
	mux, _ := mountForTest(t, shell.Deps{LocalDB: func(string) *sql.DB { return nil }})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/latmon/", nil))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

// TestMountWithoutStationsHasNoJobs 无站点注册表时不注册判定任务，
// 且站点接口返回空数组（不 panic）。
func TestMountWithoutStationsHasNoJobs(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))

	mux, f := mountForTest(t, shell.Deps{LocalDB: func(string) *sql.DB { return db }})
	assert.Empty(t, f.Jobs(), "无站点注册表时不应注册判定任务")

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/latmon/api/stations", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "[]", "无注册表时应返回空数组")
}

// TestMountRegistersJobWithFixedTick 有上游与站点时注册任务，
// 且 Interval 用固定基准节拍（不是配置里的 poll_sec）。
//
// 这是有意的设计：调度器 Interval 在挂载时定死，而轮询周期是页面可配的，
// 真正的周期节流在 PollJob.Tick 内按配置做。若谁把 Interval 改成读配置，
// 页面改周期就会变成「必须重启才生效」，此断言会失败并提示原因。
func TestMountRegistersJobWithFixedTick(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))

	reg := station.New([]station.Station{{ID: "main1", IsMain: true}}, "")
	_, f := mountForTest(t, shell.Deps{
		LocalDB:  func(string) *sql.DB { return db },
		Stations: reg,
		Upstream: func(string) upstream.Upstream { return nil },
	})
	jobs := f.Jobs()
	require.Len(t, jobs, 1)
	assert.Equal(t, "latmon.poll", jobs[0].Name)
	assert.EqualValues(t, TickSec, int64(jobs[0].Interval.Seconds()),
		"Interval 必须是固定基准节拍；周期节流应在 Tick 内按配置做")
}

// TestOnlyMainStationsListed 站点接口只返回主站。
// 延迟观测的数据源就是主站，列出业务站会让人以为可以筛却永远筛不到数据。
func TestOnlyMainStationsListed(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))

	reg := station.New([]station.Station{
		{ID: "main1", Name: "主站一", IsMain: true},
		{ID: "biz1", Name: "业务站一", IsMain: false},
	}, "")
	mux, _ := mountForTest(t, shell.Deps{
		LocalDB:  func(string) *sql.DB { return db },
		Stations: reg,
	})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/latmon/api/stations", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "main1")
	assert.NotContains(t, body, "biz1", "业务站不应出现在延迟预警的筛选列表里")
}

// TestUIScriptHasBalancedBraces app.js 括号平衡。
// 分块写文件时最容易出的错就是结构没闭合，而 Go 侧不解析 JS，
// 缺一个右括号照样编译通过、测试全绿，但页面整个 JS 失效。
func TestUIScriptHasBalancedBraces(t *testing.T) {
	src := mustReadUI(t, "app.js")
	for _, pair := range []struct {
		name       string
		open, clos rune
	}{
		{"花括号", '{', '}'},
		{"圆括号", '(', ')'},
		{"方括号", '[', ']'},
	} {
		assert.Equal(t, strings.Count(src, string(pair.open)),
			strings.Count(src, string(pair.clos)),
			"%s 数量不平衡", pair.name)
	}
}

// TestUIScriptParsesInNode 用 node --check 真正解析 app.js。
//
// 括号计数只能抓到明显的结构缺失，抓不到语法错误（如多余的逗号、
// 非法的赋值目标）。node 不可用时跳过，不阻塞 CI。
func TestUIScriptParsesInNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node 不可用，跳过 JS 语法检查")
	}
	f := path.Join(t.TempDir(), "app.js")
	require.NoError(t, os.WriteFile(f, []byte(mustReadUI(t, "app.js")), 0o600))
	out, err := exec.Command(node, "--check", f).CombinedOutput()
	assert.NoError(t, err, "app.js 语法错误：%s", out)
}

// mustReadUI 从内嵌 FS 读一个 ui/ 下的资源。用内嵌 FS 而非磁盘路径，
// 保证测的就是实际会被服务出去的那份内容。
func mustReadUI(t *testing.T, name string) string {
	t.Helper()
	b, err := uiFS.ReadFile("ui/" + name)
	require.NoError(t, err, "读取内嵌资源 ui/%s 失败", name)
	return string(b)
}

// extractQuoted 提取 src 中所有以 open 起始、以 closer 结束的片段内容。
func extractQuoted(src, open string, closer byte) []string {
	var out []string
	for rest := src; ; {
		i := strings.Index(rest, open)
		if i < 0 {
			return out
		}
		rest = rest[i+len(open):]
		j := strings.IndexByte(rest, closer)
		if j < 0 {
			return out
		}
		out = append(out, rest[:j])
		rest = rest[j:]
	}
}

// extractClassTokens 提取 src 里出现的所有 lm-* 类名 token。
// 同时覆盖 HTML 的 class="..." 与 JS 里拼接的类名字符串。
func extractClassTokens(src string) []string {
	var out []string
	for rest := src; ; {
		i := strings.Index(rest, "lm-")
		if i < 0 {
			return out
		}
		rest = rest[i:]
		end := 0
		for end < len(rest) && (rest[end] == '-' ||
			(rest[end] >= 'a' && rest[end] <= 'z') ||
			(rest[end] >= '0' && rest[end] <= '9')) {
			end++
		}
		out = append(out, strings.TrimRight(rest[:end], "-"))
		rest = rest[end:]
	}
}

// TestUIReferencedIDsExistInHTML app.js 里 getElementById 的每个 id 都必须存在于 HTML。
//
// 这类不一致是纯运行时错误：Go 侧编译测试全过，但页面上对应控件永远
// 拿不到、事件绑不上，且浏览器只在控制台报一次 null 引用，很容易漏掉。
func TestUIReferencedIDsExistInHTML(t *testing.T) {
	js := mustReadUI(t, "app.js")
	html := string(indexHTML)
	ids := extractQuoted(js, `getElementById('`, '\'')
	require.NotEmpty(t, ids, "app.js 应至少引用一个 DOM id")
	for _, id := range ids {
		assert.Contains(t, html, `id="`+id+`"`,
			"app.js 引用了 id=%q，但 index.html 里没有这个元素", id)
	}
}

// TestUICSSClassesAreDefined app.js 与 HTML 用到的 lm-* 类都必须在 latmon.css 里有定义，
// 排除纯作为事件委托钩子的 lm-act-* 类（它们不需要样式）。
func TestUICSSClassesAreDefined(t *testing.T) {
	css := mustReadUI(t, "latmon.css")
	used := map[string]bool{}
	for _, src := range []string{mustReadUI(t, "app.js"), string(indexHTML)} {
		for _, c := range extractClassTokens(src) {
			if strings.HasPrefix(c, "lm-act-") {
				continue // 事件委托钩子，无样式
			}
			used[c] = true
		}
	}
	require.NotEmpty(t, used)
	for c := range used {
		assert.Contains(t, css, "."+c, "类 %q 未在 latmon.css 中定义", c)
	}
}
