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
