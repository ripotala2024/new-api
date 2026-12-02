package datasource

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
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

type linkedProxyTestRouter struct{ mux *http.ServeMux }

func (r linkedProxyTestRouter) Handle(method, pattern string, h http.HandlerFunc) {
	r.mux.HandleFunc(method+" /f/datasource"+pattern, h)
}

// newProxyMux 用真实的关联站点路由构造 ServeMux，返回 mux 与站点 id。
func newProxyMux(t *testing.T, store *datasourcestore.Store, siteURL string) (*http.ServeMux, int64) {
	t.Helper()
	id, err := store.CreateLinked(datasourcestore.LinkedSite{Name: "t", URL: siteURL, Sort: 1})
	require.NoError(t, err)
	mux := http.NewServeMux()
	mountLinkedProxyRoutes(linkedProxyTestRouter{mux: mux}, newLinkedProxyHandler(store, nil))
	return mux, id
}

func proxyGet(t *testing.T, mux *http.ServeMux, id int64, tail string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, proxyMountPrefix+strconv.FormatInt(id, 10)+"/"+tail, nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	return rr.Result()
}

func TestProxy_HeadAndAuthStatusRoutes(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/assets/app.css" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Upstream-Method", r.Method)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)

	mux, id := newProxyMux(t, newLinkedTestStore(t), upstream.URL)
	base := "/f/datasource/proxy/" + strconv.FormatInt(id, 10)
	cases := []struct {
		method string
		path   string
		header string
		want   string
	}{
		{http.MethodHead, "/assets/app.css", "X-Upstream-Method", http.MethodHead},
		{http.MethodGet, "/__ops/auth-status", "Content-Type", "application/json; charset=utf-8"},
		{http.MethodHead, "/__ops/auth-status", "Content-Type", "application/json; charset=utf-8"},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(tc.method, base+tc.path, nil))
			require.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, tc.want, rec.Header().Get(tc.header))
		})
	}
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
	// 非 http/https 协议不得走反代，handler 应拒绝。
	mux, id := newProxyMux(t, store, "ftp://example.com")
	resp := proxyGet(t, mux, id, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

// TestProxy_RewritesStrictSecureCookieAndOrigin 回归：关联站点（如 new-api 主站）
// 下发 SameSite=Strict; Secure 的 session Cookie 时，经反代后 SameSite 必须降为 Lax，
// Secure 跟随客户端到 ops-site 的协议（本地 HTTP=false，HTTPS/X-Forwarded-Proto=https 时为 true）；
// 同时出站 Origin/Referer 还原为上游源，防止跨站策略或 WAF 拒收登录态。
func TestProxy_RewritesStrictSecureCookieAndOrigin(t *testing.T) {
	var gotOrigin, gotReferer string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotOrigin = r.Header.Get("Origin")
		gotReferer = r.Header.Get("Referer")
		http.SetCookie(w, &http.Cookie{
			Name:     "session",
			Value:    "tok-123",
			Path:     "/",
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteStrictMode,
		})
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)
	prefix := proxyMountPrefix + strconv.FormatInt(id, 10) + "/"
	cp := "__p" + strconv.FormatInt(id, 10) + "_"

	// 1. 本地 HTTP 客户端访问：Secure=false、SameSite=Lax，且 Origin/Referer 还原为上游。
	req := httptest.NewRequest(http.MethodPost, prefix+"api/user/login", nil)
	req.Header.Set("Origin", "http://localhost:3002")
	req.Header.Set("Referer", "http://localhost:3002"+prefix+"login?next=1")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, upstream.URL, gotOrigin)
	assert.Equal(t, upstream.URL+"/login?next=1", gotReferer)

	var sess *http.Cookie
	for _, c := range rr.Result().Cookies() {
		if c.Name == cp+"session" {
			sess = c
			break
		}
	}
	require.NotNil(t, sess)
	assert.Equal(t, http.SameSiteLaxMode, sess.SameSite)
	assert.False(t, sess.Secure)
	assert.Equal(t, prefix, sess.Path)

	// 2. HTTPS 反向代理入站（X-Forwarded-Proto: https）：Secure=true。
	httpsReq := httptest.NewRequest(http.MethodPost, prefix+"api/user/login", nil)
	httpsReq.Header.Set("X-Forwarded-Proto", "https")
	httpsRR := httptest.NewRecorder()
	mux.ServeHTTP(httpsRR, httpsReq)
	require.Equal(t, http.StatusOK, httpsRR.Code)
	sess = nil
	for _, c := range httpsRR.Result().Cookies() {
		if c.Name == cp+"session" {
			sess = c
			break
		}
	}
	require.NotNil(t, sess)
	assert.True(t, sess.Secure)
	assert.Equal(t, http.SameSiteLaxMode, sess.SameSite)
}

func TestIsProxyableLinkedURL(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"https://api.lingmiaoai.com", true},
		{"http://39.105.49.169:30000/console", true},
		{"https://zyapi.xmsxb.com/", true},
		{"ftp://example.com", false},
		{"javascript:alert(1)", false},
		{"/relative/path", false},
	}
	for _, c := range cases {
		u, err := url.Parse(c.raw)
		require.NoError(t, err, c.raw)
		assert.Equal(t, c.want, isProxyableLinkedURL(u), c.raw)
	}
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

// TestProxy_UpstreamSetCookieIsolated 回归：上游（尤其同栈业务站）下发的 Set-Cookie
// 必须做命名空间隔离，不得覆盖 ops-site 外壳会话。核心 bug：业务站 iframe 登录后下发
// Path=/、名为 ops_session 的 cookie，原样透传会顶掉外壳会话 → 点链接回登录页。
func TestProxy_UpstreamSetCookieIsolated(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 业务站与外壳同名会话（最恶劣情况）+ 一个业务 token
		http.SetCookie(w, &http.Cookie{Name: "ops_session", Value: "biz_sess", Path: "/"})
		http.SetCookie(w, &http.Cookie{Name: "biz_token", Value: "t1", Path: "/api"})
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)
	prefix := proxyMountPrefix + strconv.FormatInt(id, 10) + "/"
	cp := "__p" + strconv.FormatInt(id, 10) + "_"

	resp := proxyGet(t, mux, id, "")
	byName := map[string]*http.Cookie{}
	for _, c := range resp.Cookies() {
		byName[c.Name] = c
	}

	// 外壳会话名 ops_session 不得出现在下发 cookie 中（否则覆盖外壳会话）
	_, leaked := byName["ops_session"]
	require.False(t, leaked, "上游 ops_session 未隔离，会覆盖外壳会话")

	// 上游 ops_session 被重写为带站点前缀、Path 收敛到代理前缀
	sess := byName[cp+"ops_session"]
	require.NotNil(t, sess, "上游 ops_session 应被重写为前缀名")
	assert.Equal(t, "biz_sess", sess.Value)
	assert.Equal(t, prefix, sess.Path)
	assert.Empty(t, sess.Domain)

	// 普通业务 cookie 同样加前缀、Path 收敛
	tok := byName[cp+"biz_token"]
	require.NotNil(t, tok)
	assert.Equal(t, "t1", tok.Value)
	assert.Equal(t, prefix, tok.Path)
}

// TestProxy_OutboundRestoresPrefixedCookie 回归：浏览器回传带本站点前缀的 cookie 时，
// 出站还原成上游真名（与 rewriteSetCookie 对称），保证业务站 iframe 内登录态可用；
// 他站点前缀 cookie 丢弃防串站；外壳 ops_session 不外泄。
func TestProxy_OutboundRestoresPrefixedCookie(t *testing.T) {
	var gotCookie string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)
	cp := "__p" + strconv.FormatInt(id, 10) + "_"

	req := httptest.NewRequest(http.MethodGet, proxyMountPrefix+strconv.FormatInt(id, 10)+"/", nil)
	// 本站点前缀会话 + 他站点前缀 + 外壳会话 + 普通 cookie
	req.Header.Set("Cookie", cp+"ops_session=biz_sess; __p999_x=other; ops_session=shell; plain=keep")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	assert.Contains(t, gotCookie, "ops_session=biz_sess", "本站点前缀应还原真名发上游")
	assert.NotContains(t, gotCookie, cp, "前缀不应泄露给上游")
	assert.NotContains(t, gotCookie, "__p999_", "他站点前缀 cookie 应丢弃")
	assert.NotContains(t, gotCookie, "shell", "外壳会话不外泄")
	assert.Contains(t, gotCookie, "plain=keep", "普通 cookie 透传")
}

// TestProxy_AuthStatusAndClear 验证代理站点的会话 Cookie 状态可见，并可由管理员清除。
func TestProxy_AuthStatusAndClear(t *testing.T) {
	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, "http://127.0.0.1:1/")
	prefix := "__p" + strconv.FormatInt(id, 10) + "_"

	statusPath := proxyMountPrefix + strconv.FormatInt(id, 10) + linkedAuthStatusPath
	req := httptest.NewRequest(http.MethodGet, statusPath, nil)
	req.AddCookie(&http.Cookie{Name: prefix + "ops_session", Value: "biz-sess"})
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	resp := rr.Result()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var before linkedAuthStatus
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&before))
	assert.True(t, before.Proxyable)
	assert.True(t, before.HasSession)
	assert.Equal(t, 1, before.CookieCount)

	clearPath := proxyMountPrefix + strconv.FormatInt(id, 10) + linkedAuthClearPath
	clearReq := httptest.NewRequest(http.MethodPost, clearPath, nil)
	clearReq.AddCookie(&http.Cookie{Name: prefix + "ops_session", Value: "biz-sess"})
	clearRR := httptest.NewRecorder()
	mux.ServeHTTP(clearRR, clearReq)
	clearResp := clearRR.Result()
	require.Equal(t, http.StatusOK, clearResp.StatusCode)

	var after linkedAuthStatus
	require.NoError(t, json.NewDecoder(clearResp.Body).Decode(&after))
	assert.True(t, after.Cleared)
	assert.False(t, after.HasSession)
	assert.Equal(t, 0, after.CookieCount)

	var deleted *http.Cookie
	for _, cookie := range clearResp.Cookies() {
		if cookie.Name == prefix+"ops_session" {
			deleted = cookie
			break
		}
	}
	require.NotNil(t, deleted)
	assert.Equal(t, -1, deleted.MaxAge)
	assert.Equal(t, proxyMountPrefix+strconv.FormatInt(id, 10)+"/", deleted.Path)
}

// TestProxy_InjectsStorageNamespace 回归：HTML 响应注入的运行时脚本必须含 Storage
// 命名空间隔离段，且 NS 常量为本站点前缀（__p{id}_）。多个 new-api 站走反代后同属
// ops-site origin，localStorage(uid/user/status) 若不隔离会切站互盖。
func TestProxy_InjectsStorageNamespace(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<html><head></head><body>home</body></html>`)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)
	cp := "__p" + strconv.FormatInt(id, 10) + "_"

	resp := proxyGet(t, mux, id, "")
	body, _ := io.ReadAll(resp.Body)
	s := string(body)

	// NS 常量为本站点前缀
	assert.Contains(t, s, `var NS="`+cp+`"`)
	// patch 了 Storage 原型的读写与枚举
	assert.Contains(t, s, `SP.getItem=function`)
	assert.Contains(t, s, `SP.setItem=function`)
	assert.Contains(t, s, `SP.removeItem=function`)
	assert.Contains(t, s, `SP.key=function`)
	assert.Contains(t, s, `SP.clear=function`)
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

// TestProxy_InjectsUpstreamHost 覆盖「站点前端硬编码上游绝对 URL」场景（如 CLI Proxy
// 管理页发 http://47.253.69.71:30817/v0/management/config）：这类 URL 既非根相对、也不
// 指向本页 origin，逃出 fix 前三形态，https 外壳下会被浏览器混合内容拦截。修复要求注入
// 脚本携带上游 host（UH 常量），fix 第四形态据此把上游绝对 URL 剥 scheme+host 后前缀化。
//
// 断言：注入脚本含 var UH="<upstreamHost>"（上游 host 已注入），且 fix 含第四形态改写分支。
func TestProxy_InjectsUpstreamHost(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<html><head></head><body>cpa</body></html>`)
	}))
	defer upstream.Close()

	// upstream.URL 形如 http://127.0.0.1:PORT，host 为 IP，符合反代条件。
	uh := strings.TrimPrefix(upstream.URL, "http://")

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)

	resp := proxyGet(t, mux, id, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	s := string(body)
	assert.Contains(t, s, `var UH="`+uh+`";`,
		"注入脚本应携带上游 host，供 fix 改写硬编码的上游绝对 URL")
	assert.Contains(t, s, `if(UH){var ui=u.indexOf("//"+UH+"/");`,
		"fix 应含指向上游 host 的绝对 URL 改写分支")
}

// newSubPathProxyMux 构造代理 mux，站点 URL 为 upstreamURL+subPath（子路径部署场景）。
// 与 newProxyMux 的区别：显式带子路径入口（如 /admin），复现 Vite base:'./' 相对资源站点。
func newSubPathProxyMux(t *testing.T, store *datasourcestore.Store, upstreamURL, subPath string) (*http.ServeMux, int64) {
	t.Helper()
	id, err := store.CreateLinked(datasourcestore.LinkedSite{Name: "sub", URL: upstreamURL + subPath, Sort: 1})
	require.NoError(t, err)
	ph := newLinkedProxyHandler(store, nil)
	mux := http.NewServeMux()
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodHead} {
		mux.HandleFunc(m+" "+proxyMountPrefix+"{id}/{path...}", ph.Serve)
	}
	return mux, id
}

// TestProxy_SubPathSPA_InjectsBaseHref 复现「上游 SPA 部署在子路径 + Vite base:'./'
// 相对资源引用」缺陷（国产号池 http://IP:PORT/admin，HTML 用 ./assets/x.js、无 <base>）。
//
// 数据流断点：入口页 /proxy/{id}/（tail="") → 上游 /admin/ 返回 HTML；HTML 里 ./assets/x
// 被浏览器按当前页 /proxy/{id}/ 解析 → /proxy/{id}/assets/x（丢了 /admin 段）→ 反代拼上游
// 根 /assets/x → 404。修复：入口 HTML 注入 <base href="{pubPrefix}{subPath}/">，使相对
// 资源解析回 /proxy/{id}/admin/assets/x → 反代拼上游 /admin/assets/x。
//
// 断言注入的 base href 含子路径段，且资源能经代理正确回源到子路径。
func TestProxy_SubPathSPA_InjectsBaseHref(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/admin", "/admin/":
			w.Header().Set("Content-Type", "text/html")
			// Vite base:'./' 产物：相对资源、无 <base>。
			_, _ = io.WriteString(w, `<html><head><title>号池</title><script src="./assets/index.js"></script><link rel="stylesheet" href="./assets/index.css"></head><body>domestic</body></html>`)
		case "/admin/assets/index.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = io.WriteString(w, `console.log("ok")`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newSubPathProxyMux(t, store, upstream.URL, "/admin")
	prefix := proxyMountPrefix + strconv.FormatInt(id, 10) + "/"

	// 1) 入口页应注入 <base href="{prefix}admin/">，令相对资源解析带上子路径段。
	resp := proxyGet(t, mux, id, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	s := string(body)
	assert.Contains(t, s, "domestic")
	assert.Contains(t, s, `<base href="`+prefix+`admin/">`,
		"子路径站点入口页应注入含子路径段的 <base>，否则相对资源丢失子路径段而 404")

	// 2) 模拟浏览器据 <base> 解析后发出的资源请求 → 反代应拼回上游 /admin/assets/index.js。
	resp2 := proxyGet(t, mux, id, "admin/assets/index.js")
	require.Equal(t, http.StatusOK, resp2.StatusCode,
		"经 base 解析后的资源请求应能回源到上游子路径")
	b2, _ := io.ReadAll(resp2.Body)
	assert.Contains(t, string(b2), "ok")
}

// TestProxy_RootSPA_NoBaseHref 保证根部署站点（无子路径）不注入 <base>，零回归。
func TestProxy_RootSPA_NoBaseHref(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<html><head></head><body>root</body></html>`)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL) // 无子路径
	resp := proxyGet(t, mux, id, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	assert.NotContains(t, string(body), "<base ",
		"根部署站点不应注入 <base>，保持既有行为")
}

// TestRuntimePatchScript_UpstreamHostForm 直接单测注入脚本生成：给定上游 host 与代理前缀，
// 校验脚本文本包含关键常量与第四形态改写逻辑；上游 host 为空时该分支的常量为空串（不改写）。
func TestRuntimePatchScript_UpstreamHostForm(t *testing.T) {
	const prefix = "/f/datasource/proxy/7/"
	withHost := runtimePatchScript(prefix, "", "47.253.69.71:30817")
	assert.Contains(t, withHost, `var UH="47.253.69.71:30817";`)
	assert.Contains(t, withHost, `if(UH){var ui=u.indexOf("//"+UH+"/");`)

	// 空上游 host：UH 为空串，运行时 if(UH) 短路，第四形态不生效（行为不变）。
	noHost := runtimePatchScript(prefix, "", "")
	assert.Contains(t, noHost, `var UH="";`)
}

func TestRefererSiteIDReOpsView(t *testing.T) {
	cases := map[string]string{
		"https://ops/f/datasource/proxy/12/admin": "12",
		"https://ops/f/datasource/view?id=34":     "34",
		"https://ops/f/datasource/ops-view?id=56":  "56",
	}
	for ref, want := range cases {
		m := refererSiteIDRe.FindStringSubmatch(ref)
		require.NotNil(t, m, "ref=%s", ref)
		got := m[1]
		if got == "" {
			got = m[2]
		}
		assert.Equal(t, want, got, "ref=%s", ref)
	}
}

// TestProxy_AcceptEncodingOnlyStrippedForHTML 契约：HTML 请求必须把压缩协商交给
// http.Transport 接管，静态资源必须透传客户端原始 Accept-Encoding。
//
// Go Transport 语义（本测试的断言依据）：请求不带 Accept-Encoding 时，Transport 自动
// 补 "gzip" 并对响应做透明解压（同时移除 Content-Encoding）；请求自带 Accept-Encoding
// 时 Transport 不介入，压缩响应体原样交给 ReverseProxy。
//
// 因此：
//   - HTML 请求删掉客户端值 → 上游收到 Transport 补的 "gzip" → 响应到 rewriteHTML
//     手上已是明文，<base> 与 patch 脚本才能正确注入；
//   - 非 HTML 请求透传 "gzip, br" → 压缩体原样回程到浏览器由浏览器解压，省掉
//     ops-site 解压后以明文回传的带宽。
func TestProxy_AcceptEncodingOnlyStrippedForHTML(t *testing.T) {
	cases := []struct {
		name       string
		accept     string
		wantAccEnc string // 上游实际收到的 Accept-Encoding
	}{
		// "gzip" = 客户端值已被删除、由 Transport 补上（透明解压生效）
		{name: "html 文档请求：交给 Transport", accept: "text/html,application/xhtml+xml,*/*;q=0.8", wantAccEnc: "gzip"},
		// "gzip, br" = 客户端原值透传（Transport 不介入，压缩体原样回程）
		{name: "css 资源请求：透传", accept: "text/css,*/*;q=0.1", wantAccEnc: "gzip, br"},
		{name: "通配 Accept：透传", accept: "*/*", wantAccEnc: "gzip, br"},
		{name: "空 Accept：透传", accept: "", wantAccEnc: "gzip, br"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotAccEnc string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAccEnc = r.Header.Get("Accept-Encoding")
				w.WriteHeader(http.StatusOK)
			}))
			defer upstream.Close()

			store := newLinkedTestStore(t)
			mux, id := newProxyMux(t, store, upstream.URL)

			req := httptest.NewRequest(http.MethodGet, proxyMountPrefix+strconv.FormatInt(id, 10)+"/a.css", nil)
			req.Header.Set("Accept-Encoding", "gzip, br")
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, req)

			require.Equal(t, http.StatusOK, rr.Result().StatusCode)
			assert.Equal(t, tc.wantAccEnc, gotAccEnc)
		})
	}
}

// TestProxy_GzippedHTMLNotCorrupted 回归防线：Accept-Encoding 透传后，非 HTML 意图的
// 请求（Accept: */*）仍可能拿到 Content-Type: text/html 的 gzip 响应。此时 rewriteHTML
// 若对压缩字节做正则改写，会产出既非合法 gzip 也非合法 HTML 的垃圾，浏览器直接白屏。
// 契约：rewriteHTML 必须跳过带 Content-Encoding 的响应，原样透传由浏览器解压。
func TestProxy_GzippedHTMLNotCorrupted(t *testing.T) {
	var raw bytes.Buffer
	zw := gzip.NewWriter(&raw)
	_, err := zw.Write([]byte(`<html><head></head><body><img src="/logo.png"></body></html>`))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	want := raw.Bytes()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(want)
	}))
	defer upstream.Close()

	store := newLinkedTestStore(t)
	mux, id := newProxyMux(t, store, upstream.URL)

	req := httptest.NewRequest(http.MethodGet, proxyMountPrefix+strconv.FormatInt(id, 10)+"/", nil)
	req.Header.Set("Accept", "*/*") // 非 HTML 意图 → Accept-Encoding 被透传
	req.Header.Set("Accept-Encoding", "gzip")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	resp := rr.Result()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	// 压缩体必须原样透传：能被 gzip 解开，且未被注入改写。
	assert.Equal(t, "gzip", resp.Header.Get("Content-Encoding"))
	zr, err := gzip.NewReader(bytes.NewReader(body))
	require.NoError(t, err, "响应体已不是合法 gzip，说明被 rewriteHTML 破坏")
	plain, err := io.ReadAll(zr)
	require.NoError(t, err)
	assert.Contains(t, string(plain), `src="/logo.png"`)
}
