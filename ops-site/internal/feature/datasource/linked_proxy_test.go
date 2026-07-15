package datasource

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// newProxyMux 用 store + 一个已登记站点构造带代理路由的 ServeMux，返回 mux 与站点 id。
// ServeMux 负责填充 {id}/{path...} 的 PathValue。
func newProxyMux(t *testing.T, store *datasourcestore.Store, siteURL string) (*http.ServeMux, int64) {
	t.Helper()
	id, err := store.CreateLinked(datasourcestore.LinkedSite{Name: "t", URL: siteURL, Sort: 1})
	require.NoError(t, err)
	ph := newLinkedProxyHandler(store, nil)
	mux := http.NewServeMux()
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodHead} {
		mux.HandleFunc(m+" "+proxyMountPrefix+"{id}/{path...}", ph.Serve)
	}
	return mux, id
}

func proxyGet(t *testing.T, mux *http.ServeMux, id int64, tail string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, proxyMountPrefix+strconv.FormatInt(id, 10)+"/"+tail, nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	return rr.Result()
}

func TestProxy_IPHTTPSite_ForwardsRootAndInjectsBase(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, `<html><head><title>UP</title><script src="/static/js/app.js"></script><link rel="icon" href="/logo.png"></head><body>home</body></html>`)
			return
		}
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL) // httptest 用 127.0.0.1，满足 http+IP
	prefix := proxyMountPrefix + strconv.FormatInt(id, 10) + "/"

	resp := proxyGet(t, mux, id, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	s := string(body)
	assert.Contains(t, s, "home")
	// 静态资源绝对路径被重写到代理前缀
	assert.Contains(t, s, `src="`+prefix+`static/js/app.js"`)
	assert.Contains(t, s, `href="`+prefix+`logo.png"`)
	// 注入了运行时 patch 脚本：public path + fetch patch（含前缀常量）
	assert.Contains(t, s, `__webpack_public_path__=`)
	assert.Contains(t, s, `window.fetch=`)
	assert.Contains(t, s, prefix)
	// patch setAttribute：拦 Next.js 动态插 <link>/<script> 的 el.setAttribute("href",..)
	assert.Contains(t, s, `Element.prototype.setAttribute=`)
	// fix 处理指向本页 origin 的完整 URL（turbopack 用 new URL('/_next/..',location.href).href）
	assert.Contains(t, s, `location.origin`)
}

func TestProxy_SubPath_Forwards(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/x" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)

	resp := proxyGet(t, mux, id, "api/x")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	assert.JSONEq(t, `{"ok":true}`, string(body))
}

func TestProxy_QueryStringForwarded(t *testing.T) {
	var gotQuery string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)

	req := httptest.NewRequest(http.MethodGet, proxyMountPrefix+strconv.FormatInt(id, 10)+"/search?q=hi&p=2", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Result().StatusCode)
	assert.Equal(t, "q=hi&p=2", gotQuery)
}

func TestProxy_StripsXFrameOptionsAndFrameAncestors(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)

	resp := proxyGet(t, mux, id, "")
	assert.Empty(t, resp.Header.Get("X-Frame-Options"))
	csp := resp.Header.Get("Content-Security-Policy")
	assert.NotContains(t, strings.ToLower(csp), "frame-ancestors")
	assert.Contains(t, csp, "default-src") // 其余指令保留
}

func TestProxy_UnknownID_404(t *testing.T) {
	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, "http://127.0.0.1:1/")
	resp := proxyGet(t, mux, id+999, "")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestProxy_NonProxyableSite_400(t *testing.T) {
	store := newLinkedTestStore(t)
	// 登记一个 https 域名站点：不该走反代，handler 应拒绝。
	mux, id := newProxyMux(t, store, "https://example.com")
	resp := proxyGet(t, mux, id, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestProxy_RedirectRewrite(t *testing.T) {
	var upstreamURL string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			http.Redirect(w, r, upstreamURL+"/new?x=1", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	upstreamURL = upstream.URL

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)

	// 不自动跟随重定向：直接看 Location 头。
	req := httptest.NewRequest(http.MethodGet, proxyMountPrefix+strconv.FormatInt(id, 10)+"/old", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	resp := rr.Result()
	require.Equal(t, http.StatusFound, resp.StatusCode)
	loc := resp.Header.Get("Location")
	assert.Equal(t, proxyMountPrefix+strconv.FormatInt(id, 10)+"/new?x=1", loc)
}

// TestProxy_RelativeRedirectRewrite 覆盖上游返回相对路径重定向的场景（如 Next.js 的
// 307 -> /zh-CN/login?from=%2Fdashboard）。相对 Location 必须拼上代理前缀，否则跳转会脱代理。
func TestProxy_RelativeRedirectRewrite(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dashboard" {
			// 相对路径重定向（不含 host），Next.js 典型行为。
			w.Header().Set("Location", "/zh-CN/login?from=%2Fdashboard")
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)

	req := httptest.NewRequest(http.MethodGet, proxyMountPrefix+strconv.FormatInt(id, 10)+"/dashboard", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	resp := rr.Result()
	require.Equal(t, http.StatusTemporaryRedirect, resp.StatusCode)
	loc := resp.Header.Get("Location")
	assert.Equal(t, proxyMountPrefix+strconv.FormatInt(id, 10)+"/zh-CN/login?from=%2Fdashboard", loc)
}

func TestProxy_StripsOpsSessionCookie(t *testing.T) {
	var gotCookie string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)

	req := httptest.NewRequest(http.MethodGet, proxyMountPrefix+strconv.FormatInt(id, 10)+"/", nil)
	req.Header.Set("Cookie", "ops_session=secret; other=keep")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	assert.NotContains(t, gotCookie, "ops_session")
	assert.Contains(t, gotCookie, "other=keep")
}

func TestRewriteHTML_AbsPathAndProtocolRelative(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		// 混合：绝对路径 /a.js、协议相对 //cdn、外链 https、相对 rel.js
		_, _ = io.WriteString(w, `<head></head><body>`+
			`<script src="/a.js"></script>`+
			`<script src="//cdn.example.com/b.js"></script>`+
			`<script src="https://x.com/c.js"></script>`+
			`<img src="rel.png">`+
			`</body>`)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)
	prefix := proxyMountPrefix + strconv.FormatInt(id, 10) + "/"

	resp := proxyGet(t, mux, id, "")
	body, _ := io.ReadAll(resp.Body)
	s := string(body)
	assert.Contains(t, s, `src="`+prefix+`a.js"`)          // 绝对路径重写
	assert.Contains(t, s, `src="//cdn.example.com/b.js"`)  // 协议相对不动
	assert.Contains(t, s, `src="https://x.com/c.js"`)      // 外链不动
	assert.Contains(t, s, `src="rel.png"`)                 // 相对路径不动
}

// TestProxy_LinkHeaderPreloadRewrite 覆盖 Link 响应头预加载路径的改写语义：
// 普通绝对路径前缀化；/_next/ 保持裸路径（turbopack 硬编码，由根路由按 Referer 兜底）；外链原样。
func TestProxy_LinkHeaderPreloadRewrite(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Link", `</_next/static/chunks/x.css>; rel=preload; as="style"`)
		w.Header().Add("Link", `</assets/z.css>; rel=preload; as="style"`)
		w.Header().Add("Link", `<https://cdn.example.com/y.js>; rel=preload`) // 外链不动
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<head></head><body>ok</body>`)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)
	prefix := proxyMountPrefix + strconv.FormatInt(id, 10) + "/"

	resp := proxyGet(t, mux, id, "")
	links := resp.Header.Values("Link")
	joined := strings.Join(links, " | ")
	assert.Contains(t, joined, `</_next/static/chunks/x.css>`)   // /_next/ 保持裸路径
	assert.Contains(t, joined, `<`+prefix+`assets/z.css>`)       // 普通绝对路径前缀化
	assert.Contains(t, joined, `<https://cdn.example.com/y.js>`) // 外链原样
}

// TestRewriteHTML_NextPathExempt 覆盖 HTML 属性层的 /_next/ 豁免：
// turbopack 硬编码 /_next/ 做 DOM link 匹配，属性里的 /_next/ 路径必须保持裸路径。
func TestRewriteHTML_NextPathExempt(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<head></head><body>`+
			`<script src="/_next/static/chunks/a.js"></script>`+
			`<link href="/_next/static/chunks/b.css">`+
			`<img src="/logo.png">`+
			`</body>`)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)
	prefix := proxyMountPrefix + strconv.FormatInt(id, 10) + "/"

	resp := proxyGet(t, mux, id, "")
	body, _ := io.ReadAll(resp.Body)
	s := string(body)
	assert.Contains(t, s, `src="/_next/static/chunks/a.js"`)  // /_next/ 裸路径保持
	assert.Contains(t, s, `href="/_next/static/chunks/b.css"`) // /_next/ 裸路径保持
	assert.Contains(t, s, `src="`+prefix+`logo.png"`)          // 普通绝对路径前缀化
	// 注入脚本的 fix() 含 /_next/ 豁免
	assert.Contains(t, s, `"/_next/"`)
}

// TestProxy_RootNextByReferer 覆盖根路径 /_next/* 兜底路由：按 Referer 关联站点回源；
// 无 Referer 或 Referer 不含代理路径时 404。
func TestProxy_RootNextByReferer(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_next/static/chunks/x.css" {
			w.Header().Set("Content-Type", "text/css")
			_, _ = io.WriteString(w, ".a{}")
			return
		}
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	id, err := store.CreateLinked(datasourcestore.LinkedSite{Name: "t", URL: upstream.URL, Sort: 1})
	require.NoError(t, err)
	ph := newLinkedProxyHandler(store, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /_next/{path...}", ph.ServeRootNext)

	// 带代理页 Referer：关联到站点，回源成功。
	req := httptest.NewRequest(http.MethodGet, "/_next/static/chunks/x.css", nil)
	req.Header.Set("Referer", "http://localhost:3002"+proxyMountPrefix+strconv.FormatInt(id, 10)+"/zh-CN/login")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Result().StatusCode)
	b, _ := io.ReadAll(rr.Result().Body)
	assert.Equal(t, ".a{}", string(b))

	// view?id= 形式的 Referer 同样可关联。
	req2 := httptest.NewRequest(http.MethodGet, "/_next/static/chunks/x.css", nil)
	req2.Header.Set("Referer", "http://localhost:3002/f/datasource/view?id="+strconv.FormatInt(id, 10))
	rr2 := httptest.NewRecorder()
	mux.ServeHTTP(rr2, req2)
	assert.Equal(t, http.StatusOK, rr2.Result().StatusCode)

	// 无 Referer：404，不猜站点。
	req3 := httptest.NewRequest(http.MethodGet, "/_next/static/chunks/x.css", nil)
	rr3 := httptest.NewRecorder()
	mux.ServeHTTP(rr3, req3)
	assert.Equal(t, http.StatusNotFound, rr3.Result().StatusCode)

	// 无 Referer 但带 ops_linked_site cookie：兜底关联成功（SPA 客户端导航后
	// Referer 变裸路径的场景）。
	req4 := httptest.NewRequest(http.MethodGet, "/_next/static/chunks/x.css", nil)
	req4.AddCookie(&http.Cookie{Name: linkedSiteCookie, Value: strconv.FormatInt(id, 10)})
	rr4 := httptest.NewRecorder()
	mux.ServeHTTP(rr4, req4)
	assert.Equal(t, http.StatusOK, rr4.Result().StatusCode)
}

// TestProxy_SetsLinkedSiteCookie 验证经代理访问会种下站点关联 cookie（供裸 /_next/ 兜底）。
// 同时验证注入脚本不再 patch history.pushState——前缀化地址会令 SPA 路由器匹配失败
// （国际主站 TanStack Router 点击控制台无响应的回归根因）。
func TestProxy_SetsLinkedSiteCookieAndNoHistoryPatch(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html><head></head><body>ok</body></html>")
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)

	req := httptest.NewRequest(http.MethodGet, proxyMountPrefix+strconv.FormatInt(id, 10)+"/", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Result().StatusCode)

	var siteCookie *http.Cookie
	for _, c := range rr.Result().Cookies() {
		if c.Name == linkedSiteCookie {
			siteCookie = c
		}
	}
	require.NotNil(t, siteCookie, "代理响应应种下 %s cookie", linkedSiteCookie)
	assert.Equal(t, strconv.FormatInt(id, 10), siteCookie.Value)

	body, _ := io.ReadAll(rr.Result().Body)
	assert.NotContains(t, string(body), "history.pushState=", "注入脚本不得 patch pushState（SPA 路由匹配回归）")
}

func TestIsProxyableIPHTTP(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"http://39.105.49.169:30000", true},
		{"http://127.0.0.1", true},
		{"http://[::1]:8080", true},
		{"https://39.105.49.169:30000", false}, // https 不代理
		{"http://api.lingmiaoai.com", false},   // 域名不代理
		{"https://api.lingmiaoai.com", false},
	}
	for _, c := range cases {
		u, err := url.Parse(c.raw)
		require.NoError(t, err, c.raw)
		assert.Equal(t, c.want, isProxyableIPHTTP(u), c.raw)
	}
}

// TestProxy_SlotPath_InjectPrefixCarriesSlot 覆盖坑位面板场景：上游是 kiro 号池
// （/0/admin/~/9/admin/），其前端从 location.pathname 正则解析坑位号算 API baseURL 前缀，
// 认不出 ops-site 三段式代理前缀 /f/datasource/proxy/{id}/{slot}/admin/，于是发裸
// /api/admin 请求。注入脚本必须用「含坑位号」的前缀改写这些裸绝对路径，才能把 API
// 打到正确坑位（而非回落上游根 = 0 号）。
//
// 断言：坑位 HTML 响应里注入脚本的前缀常量 P 应为 {proxyPrefix}{slot}/（含坑位号），
// 而静态资源属性改写仍用不含坑位号的 {proxyPrefix}（服务端产物已含坑位号，见 ModifyResponse）。
func TestProxy_SlotPath_InjectPrefixCarriesSlot(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/3/admin/" {
			w.Header().Set("Content-Type", "text/html")
			// kiro vite base:'./' → 资源相对；API 绝对 /api/admin（运行时 axios baseURL 拼）。
			_, _ = io.WriteString(w, `<html><head></head><body>slot3<script src="assets/app.js"></script></body></html>`)
			return
		}
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)
	proxyPrefix := proxyMountPrefix + strconv.FormatInt(id, 10) + "/"
	slotPrefix := proxyPrefix + "3/"

	resp := proxyGet(t, mux, id, "3/admin/")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	s := string(body)
	assert.Contains(t, s, "slot3")
	// 注入脚本前缀常量必须含坑位号，裸 /api/admin 才会打到 3 号。
	assert.Contains(t, s, `var P="`+slotPrefix+`";`,
		"坑位路径下注入脚本前缀应含坑位号 %q", slotPrefix)
}

// TestProxy_NonSlotPath_InjectPrefixUnchanged 保证非坑位路径行为完全不变：
// 注入前缀仍为不含坑位号的 proxyPrefix（零回归）。
func TestProxy_NonSlotPath_InjectPrefixUnchanged(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<html><head></head><body>home</body></html>`)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)
	proxyPrefix := proxyMountPrefix + strconv.FormatInt(id, 10) + "/"

	resp := proxyGet(t, mux, id, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	assert.Contains(t, string(body), `var P="`+proxyPrefix+`";`,
		"非坑位路径注入前缀应等于 proxyPrefix，保持既有行为")
}

// TestSlotFromTail 单测坑位路径识别：仅 {0-9}/admin(/...) 命中，返回坑位段；其余为空。
func TestSlotFromTail(t *testing.T) {
	cases := []struct {
		tail string
		want string
	}{
		{"3/admin/", "3"},
		{"0/admin/", "0"},
		{"9/admin/overview", "9"},
		{"3/admin", "3"},
		{"", ""},
		{"admin/", ""},
		{"12/admin/", ""}, // 仅单位数坑位
		{"3/other/", ""},  // 非 admin
		{"api/admin", ""}, // 首段非数字
		{"/3/admin/", "3"}, // 容忍前导斜杠
	}
	for _, c := range cases {
		assert.Equal(t, c.want, slotFromTail(c.tail), c.tail)
	}
}
