package errmon

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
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
			"/f/logaggr/api/trace", // Tab① 链路复用日志归集
			"/calls",               // Tab② 影响范围：全部调用，不再带 scope
			"/channels",            // Tab③ 渠道
			"openDetail(",          // 行点击打开日志详情抽屉
			"/logs/",               // 单条日志明细按需加载
		}},
		{"/f/errmon/ui/log-drawer.js", []string{
			"/f/logaggr/api/trace", // 抽屉内的请求链路卡片
			"detailDrawer",         // 抽屉容器
			"logsById",             // 行缓存
		}},
		{"/f/errmon/ui/errmon.css", []string{
			"em-card",     // 列表卡片
			"em-tabbar",   // 详情三视角 Tab
			"ops-drawer",  // 日志详情抽屉（自日志归集搬运）
			"ops-detail-", // 抽屉内的详情卡片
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

// TestUIScriptsHaveBalancedBraces 括号配平检查，兜住「删函数留下孤立 }」这类破损。
//
// 曾真实发生：移除手动回溯时删掉函数体但漏了收尾的 `}`，整个 app.js 解析失败，
// 页面所有脚本静默失效（站点下拉空、列表不加载），而 Go 侧测试全绿 ——
// 因为它们只断言文件内容含某些字符串，不解析 JS。
//
// 这不是完整的语法校验（Go 侧无 JS 引擎），但配平是最易被这类编辑破坏的不变量。
// 字符串与注释里的括号会被剔除，避免误判。
func TestUIScriptsHaveBalancedBraces(t *testing.T) {
	for _, name := range []string{"ui/app.js", "ui/detail.js", "ui/log-drawer.js"} {
		t.Run(path.Base(name), func(t *testing.T) {
			src, err := uiFS.ReadFile(name)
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
						"%s 第 %d 行出现多余的 }（可能是删函数时漏删收尾括号）", name, line)
				}
			}
			assert.Zero(t, depth, "%s 大括号未配平（差 %d 个）", name, depth)
		})
	}
}

// stripJSNoise 去掉字符串字面量、模板串与注释，只留代码结构供括号配平检查。
// 不做完整词法分析：正则字面量等边缘情况不处理，当前两个文件里没有。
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
		`id="tabbar"`, `id="panel-t1"`,
		`id="panel-t3"`, `id="panel-t4"`, `id="statGrid"`, `id="timeline"`,
		// 日志详情抽屉容器：log-drawer.js 按这两个 id 取节点，缺了整个抽屉打不开。
		`id="detailDrawer"`, `id="detailBody"`,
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

// TestDrawerRendersWithoutReferenceError 在 Node 里真正执行抽屉的卡片渲染，
// 兜住「搬运代码时漏带被引用的函数或模块级状态」。
//
// 曾两次漏项：pad2/timeColorClass/frtColorClass（函数）与 curCurrency（模块级 let），
// 两次都是点开详情即 ReferenceError，而 Go 侧测试全绿——之前的断言只检查文件
// 含某些字符串，既不解析 JS 也不执行，看不见符号引用。字符串检查治不了这类问题，
// 只有真跑一遍才能暴露，故这里执行而非匹配。
//
// 没有 node 时跳过（CI 镜像可能不带），不因环境缺失让构建失败。
func TestDrawerRendersWithoutReferenceError(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("未安装 node，跳过 JS 执行检查")
	}
	drawer, err := uiFS.ReadFile("ui/log-drawer.js")
	require.NoError(t, err)

	dir := t.TempDir()
	// 最小桩：抽屉依赖的宿主环境（DOM/共享工具/fetch）。
	// fetch 直接失败，验证货币配置拉取失败时仍能完成渲染（人民币位降级为 '-'）。
	harness := `
global.window = { logsById: {} };
global.document = { getElementById: () => null, querySelector: () => null };
global.OpsTable = { esc: (s) => String(s == null ? '' : s) };
const esc = global.OpsTable.esc; global.esc = esc;
global.OpsUI = { toast: () => {} };
global.fetch = () => Promise.reject(new Error('offline'));
`
	// 覆盖计费/性能/倍率各卡片会读到的字段，让尽量多的渲染分支被执行到。
	row := `{
  "src_log_id": 7788991, "station_id": "1", "created_at": 1787000000,
  "username": "u@example.com", "token_name": "tk-1", "ip": "10.0.0.1",
  "model_name": "claude-opus-4-8", "channel_name": "ch-A", "status_code": 500,
  "request_id": "rq-1", "upstream_request_id": "up-1",
  "content": "boom", "quota": 12345, "use_time": 7, "is_stream": true,
  "prompt_tokens": 100, "completion_tokens": 20,
  "parsed_other": {
    "model_ratio": 2.5, "completion_ratio": 3, "group_ratio": 1,
    "cache_ratio": 1.2, "reasoning_effort": "high", "frt": 1500,
    "is_model_mapped": true, "upstream_model_name": "claude-3",
    "billing_mode": "tokens", "admin_info": {"use_channel": ["1","2"]}
  }
}`
	script := harness + string(drawer) + `
(async () => {
  const row = ` + row + `;
  const po = row.parsed_other;
  // 逐个执行抽屉的卡片构造器：任一处引用未定义符号都会抛 ReferenceError。
  const parts = [
    buildBaseCard(row), buildBillingCard(row), buildTokensCard(row),
    buildIdsCard(row), buildTraceCardShell(row), buildRatioCard(po),
    buildAdminCard(po), buildOtherRestCard(po),
    buildRawCard('原始 content', row.content),
  ];
  // 走一遍 openDetail 依赖的货币加载（此处必然失败，验证降级不抛）。
  await loadCurrency(row.station_id);
  const html = parts.join('');
  if (!html.length) { console.error('EMPTY_RENDER'); process.exit(2); }
  console.log('RENDER_OK');
})().catch((e) => { console.error('THREW: ' + e.message); process.exit(1); });
`
	path := filepath.Join(dir, "check.js")
	require.NoError(t, os.WriteFile(path, []byte(script), 0o600))

	out, err := exec.Command("node", path).CombinedOutput()
	require.NoError(t, err, "抽屉渲染抛异常：%s", out)
	assert.Contains(t, string(out), "RENDER_OK")
}

// TestDefaultStatusPillMatchesJS 校验列表页默认状态在 HTML 与 JS 两处一致。
//
// 默认筛选状态是两份独立事实：index.html 里哪个胶囊带 active 类（决定高亮），
// app.js 的 DEFAULT_STATUS（决定实际查询条件，也是「重置」的目标）。
// 改一处忘另一处，页面会高亮「未处理」却查出全部，或反之——视觉与结果对不上。
func TestDefaultStatusPillMatchesJS(t *testing.T) {
	html, err := uiFS.ReadFile("ui/index.html")
	require.NoError(t, err)
	js, err := uiFS.ReadFile("ui/app.js")
	require.NoError(t, err)

	// HTML：带 active 的状态胶囊应恰好一个（组内单选）。
	const pillMark = `<div class="em-pill active" data-status="`
	page := string(html)
	assert.Equal(t, 1, strings.Count(page, pillMark),
		"应恰好一个胶囊带 active，多个或没有都会让默认高亮不确定")
	pi := strings.Index(page, pillMark)
	require.Greater(t, pi, 0, "未找到默认高亮的状态胶囊")
	rest := page[pi+len(pillMark):]
	pillStatus := rest[:strings.Index(rest, `"`)]

	// JS：DEFAULT_STATUS 常量。
	const jsMark = `const DEFAULT_STATUS = '`
	code := string(js)
	ji := strings.Index(code, jsMark)
	require.Greater(t, ji, 0, "app.js 未定义 DEFAULT_STATUS")
	rest = code[ji+len(jsMark):]
	jsStatus := rest[:strings.Index(rest, `'`)]

	assert.Equal(t, pillStatus, jsStatus,
		"默认高亮的胶囊是 %q 但 DEFAULT_STATUS 是 %q，高亮与实际筛选会不一致",
		pillStatus, jsStatus)
}

// TestCallsTableColumnsAligned 校验「全部报错调用」表的三处列数一致：
// detail.html 的表头、detail.js 的数据行 td、以及空态那行的 colspan。
//
// 加列时漏改任一处都会错位：表头与 td 不等会让整行内容串位（值挪到相邻列），
// colspan 不等则空态那行的边框宽度对不上表格。三者只有同时改才对。
func TestCallsTableColumnsAligned(t *testing.T) {
	html, err := uiFS.ReadFile("ui/detail.html")
	require.NoError(t, err)
	js, err := uiFS.ReadFile("ui/detail.js")
	require.NoError(t, err)

	// 表头：从「时间」列起到该表结束的空表头，跨两行书写。
	head := string(html)
	start := strings.Index(head, "<th>时间</th>")
	require.Greater(t, start, 0, "未找到报错调用表的表头")
	end := strings.Index(head[start:], "<th></th>")
	require.Greater(t, end, 0, "未找到报错调用表表头的末列")
	thCount := strings.Count(head[start:start+end+len("<th></th>")], "<th")

	// 数据行：openLogDetail 那个 tr 模板里的 td 个数。
	body := string(js)
	rs := strings.Index(body, `onclick="openLogDetail`)
	require.Greater(t, rs, 0, "未找到报错调用表的数据行模板")
	re := strings.Index(body[rs:], "</tr>")
	require.Greater(t, re, 0, "数据行模板未闭合")
	tdCount := strings.Count(body[rs:rs+re], "<td")

	assert.Equal(t, thCount, tdCount,
		"表头 %d 列但数据行 %d 个 td，整行内容会串位", thCount, tdCount)

	// 空态 colspan 必须等于列数，否则空提示那行宽度对不上。
	// 锚点用插值变量而非写死的文案：空态文案分「筛选无命中」与「本来没数据」
	// 两种，锚在具体文字上会随文案调整而失效。
	marker := "<div class=\"em-empty\">${empty}"
	mi := strings.Index(body, marker)
	require.Greater(t, mi, 0, "未找到报错调用表的空态")
	seg := body[:mi]
	ci := strings.LastIndex(seg, `colspan="`)
	require.Greater(t, ci, 0, "空态缺 colspan")
	rest := seg[ci+len(`colspan="`):]
	span := rest[:strings.Index(rest, `"`)]
	assert.Equal(t, strconv.Itoa(thCount), span,
		"表头 %d 列但空态 colspan=%s", thCount, span)
}

// TestDetailPageScriptsHaveNoNameCollision 禁止同页加载的两个脚本定义同名顶层符号。
//
// 曾真实发生：log-drawer.js 与 detail.js 各有一个 loadTrace，签名还不同
// （前者收 row 对象，后者收挂载点选择器）。两者在同一页的全局作用域里，
// 后加载的 detail.js 覆盖前者，抽屉点开就把 row 传进了收选择器的那个版本，
// querySelector('[object Object]') 直接抛异常、链路永远停在加载中。
//
// 只比较顶层（行首无缩进）声明：函数内的局部同名变量互不影响。
func TestDetailPageScriptsHaveNoNameCollision(t *testing.T) {
	drawer, err := uiFS.ReadFile("ui/log-drawer.js")
	require.NoError(t, err)
	detail, err := uiFS.ReadFile("ui/detail.js")
	require.NoError(t, err)

	topLevel := func(src string) map[string]bool {
		out := map[string]bool{}
		for _, line := range strings.Split(src, "\n") {
			// 行首即声明才是顶层；有缩进的都在某个块内。
			if line == "" || line[0] == ' ' || line[0] == '\t' {
				continue
			}
			for _, pre := range []string{"async function ", "function ", "const ", "let ", "var "} {
				if !strings.HasPrefix(line, pre) {
					continue
				}
				rest := line[len(pre):]
				end := strings.IndexAny(rest, "( =")
				if end > 0 {
					out[rest[:end]] = true
				}
				break
			}
		}
		return out
	}

	a, b := topLevel(string(drawer)), topLevel(string(detail))
	for name := range a {
		if b[name] {
			t.Errorf("log-drawer.js 与 detail.js 都定义了顶层 %s，"+
				"同页加载会互相覆盖（后加载的 detail.js 生效）", name)
		}
	}
}

// TestDrawerCSSHasNoDuplicateRules 兜住「合并 CSS 时与既有规则撞名」。
//
// 曾真实发生：搬运时把日志归集的 .ops-drawer-* / .ops-detail-grid 整段追加，
// 而 errmon.css 本就有同名规则，后者覆盖前者——其中 .ops-detail-grid 被覆盖成
// 无 gap 的单列，卡片全贴在一起。重复定义是这类覆盖的根因，直接禁掉。
//
// .ops-drawer-panel 是有意的例外：只补既有定义没有的入场过渡。
func TestDrawerCSSHasNoDuplicateRules(t *testing.T) {
	css, err := uiFS.ReadFile("ui/errmon.css")
	require.NoError(t, err)

	allowed := map[string]bool{".ops-drawer-panel": true}
	seen := map[string]int{}
	for _, line := range strings.Split(string(css), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, ".ops-") || !strings.Contains(line, "{") {
			continue
		}
		sel := strings.TrimSpace(line[:strings.Index(line, "{")])
		// 只看单一选择器行，逗号组合与嵌套不在此检查范围。
		if strings.ContainsAny(sel, ",:") {
			continue
		}
		seen[sel]++
	}
	for sel, n := range seen {
		if n > 1 && !allowed[sel] {
			t.Errorf("%s 被定义 %d 次，重复规则会互相覆盖（如卡片 gap 丢失）", sel, n)
		}
	}
}
