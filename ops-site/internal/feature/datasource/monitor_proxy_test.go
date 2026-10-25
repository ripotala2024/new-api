package datasource

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// echoPathUpstream 回一个把请求路径写进 body 的上游，便于断言反代打到了哪个站。
func echoPathUpstream(t *testing.T, tag string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, tag+":"+r.URL.Path)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// 监控站点走自己的前缀反代，id 解析与回源都应正常（内部检测站多是 http + 内网 IP）。
func TestMonitorProxy_ForwardsToMonitorSite(t *testing.T) {
	up := echoPathUpstream(t, "monitor")
	store := newLinkedTestStore(t)
	id, err := store.CreateMonitorSite(datasourcestore.MonitorSite{
		Name: "智力·内部", URL: up.URL, Enabled: true,
	})
	require.NoError(t, err)

	ph := newLinkedProxyHandler(store, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+monitorProxyMountPrefix+"{id}/{path...}", ph.ServeMonitor)

	req := httptest.NewRequest(http.MethodGet,
		monitorProxyMountPrefix+strconv.FormatInt(id, 10)+"/check/status", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	require.Equal(t, http.StatusOK, rr.Code)
	body, _ := io.ReadAll(rr.Result().Body)
	assert.Equal(t, "monitor:/check/status", string(body))
}

// 两张表的 id 空间独立：monitor-proxy/1 与 proxy/1 必须打到各自表里的站，不能串。
// 这是分表后最容易出的错——共用一条 lookup 时 id 撞车会静默代理到错误的站点。
func TestProxy_TablesDoNotCrossTalk(t *testing.T) {
	linkedUp := echoPathUpstream(t, "linked")
	monitorUp := echoPathUpstream(t, "monitor")
	store := newLinkedTestStore(t)

	linkedID, err := store.CreateLinked(datasourcestore.LinkedSite{
		Name: "关联站", URL: linkedUp.URL, Category: "linked", Enabled: true,
	})
	require.NoError(t, err)
	monitorID, err := store.CreateMonitorSite(datasourcestore.MonitorSite{
		Name: "监控站", URL: monitorUp.URL, Enabled: true,
	})
	require.NoError(t, err)
	// 两表都是 AUTOINCREMENT 从 1 起，首行 id 必然相同——这正是要防的撞车场景。
	require.Equal(t, linkedID, monitorID, "夹具前提：两表首行同号")

	ph := newLinkedProxyHandler(store, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+proxyMountPrefix+"{id}/{path...}", ph.Serve)
	mux.HandleFunc("GET "+monitorProxyMountPrefix+"{id}/{path...}", ph.ServeMonitor)

	for _, c := range []struct{ path, want string }{
		{proxyMountPrefix + strconv.FormatInt(linkedID, 10) + "/a", "linked:/a"},
		{monitorProxyMountPrefix + strconv.FormatInt(monitorID, 10) + "/a", "monitor:/a"},
	} {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, c.path, nil))
		require.Equal(t, http.StatusOK, rr.Code, c.path)
		body, _ := io.ReadAll(rr.Result().Body)
		assert.Equal(t, c.want, string(body), "前缀 %s 打到了错误的表", c.path)
	}
}

// 不存在的监控站点 id 回 404，不回退去查关联站点表（否则同号关联站会被当成监控站代理）。
func TestMonitorProxy_UnknownIDDoesNotFallBackToLinked(t *testing.T) {
	linkedUp := echoPathUpstream(t, "linked")
	store := newLinkedTestStore(t)
	linkedID, err := store.CreateLinked(datasourcestore.LinkedSite{
		Name: "关联站", URL: linkedUp.URL, Category: "linked", Enabled: true,
	})
	require.NoError(t, err)

	ph := newLinkedProxyHandler(store, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+monitorProxyMountPrefix+"{id}/{path...}", ph.ServeMonitor)

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet,
		monitorProxyMountPrefix+strconv.FormatInt(linkedID, 10)+"/a", nil))
	assert.Equal(t, http.StatusNotFound, rr.Code)
}

// Cookie/Storage 命名空间必须带表标记，否则两表同号站点共用 __p1_ 互相覆盖登录态。
// 关联站点保持无标记的既有格式，存量浏览器里的 cookie 不失效。
func TestCookiePrefixSeparatesTables(t *testing.T) {
	assert.Equal(t, "__p1_", cookiePrefixFor("", 1), "关联站点格式不得变（存量 cookie 兼容）")
	assert.Equal(t, "__pm1_", cookiePrefixFor("m", 1))
	assert.NotEqual(t, cookiePrefixFor("", 1), cookiePrefixFor("m", 1))
}

// ServeRootNext 的兜底关联必须分表：监控站点的 Referer 要查监控表，
// 关联站点的裸 cookie（无 "m:" 前缀）要按老语义查关联表。
func TestServeRootNext_RoutesByTable(t *testing.T) {
	linkedUp := echoPathUpstream(t, "linked")
	monitorUp := echoPathUpstream(t, "monitor")
	store := newLinkedTestStore(t)
	linkedID, err := store.CreateLinked(datasourcestore.LinkedSite{
		Name: "关联站", URL: linkedUp.URL, Category: "linked", Enabled: true,
	})
	require.NoError(t, err)
	monitorID, err := store.CreateMonitorSite(datasourcestore.MonitorSite{
		Name: "监控站", URL: monitorUp.URL, Enabled: true,
	})
	require.NoError(t, err)
	require.Equal(t, linkedID, monitorID)

	ph := newLinkedProxyHandler(store, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /_next/{path...}", ph.ServeRootNext)

	get := func(setup func(*http.Request)) string {
		req := httptest.NewRequest(http.MethodGet, "/_next/x.css", nil)
		setup(req)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)
		body, _ := io.ReadAll(rr.Result().Body)
		return string(body)
	}

	idStr := strconv.FormatInt(monitorID, 10)
	assert.Equal(t, "monitor:/_next/x.css", get(func(r *http.Request) {
		r.Header.Set("Referer", "http://localhost:3002"+monitorProxyMountPrefix+idStr+"/panel")
	}), "监控前缀的 Referer 必须查监控表")

	assert.Equal(t, "linked:/_next/x.css", get(func(r *http.Request) {
		r.Header.Set("Referer", "http://localhost:3002"+proxyMountPrefix+idStr+"/panel")
	}), "关联前缀的 Referer 必须查关联表")

	assert.Equal(t, "monitor:/_next/x.css", get(func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: linkedSiteCookie, Value: monitorCookieMarker + idStr})
	}), "带 m: 标记的 cookie 兜底必须查监控表")

	assert.Equal(t, "linked:/_next/x.css", get(func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: linkedSiteCookie, Value: idStr})
	}), "裸数字 cookie 保持老语义（升级后存量 cookie 不失效）")
}

// serveProxy 种的 cookie 要带表标记，否则 SPA 导航后的裸 /_next/ 请求会按错的表回源。
func TestMonitorProxySetsTaggedCookie(t *testing.T) {
	up := echoPathUpstream(t, "monitor")
	store := newLinkedTestStore(t)
	id, err := store.CreateMonitorSite(datasourcestore.MonitorSite{Name: "监控站", URL: up.URL, Enabled: true})
	require.NoError(t, err)

	ph := newLinkedProxyHandler(store, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+monitorProxyMountPrefix+"{id}/{path...}", ph.ServeMonitor)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet,
		monitorProxyMountPrefix+strconv.FormatInt(id, 10)+"/", nil))
	require.Equal(t, http.StatusOK, rr.Code)

	var got string
	for _, c := range rr.Result().Cookies() {
		if c.Name == linkedSiteCookie {
			got = c.Value
		}
	}
	assert.Equal(t, monitorCookieMarker+strconv.FormatInt(id, 10), got)
}

// 非 http+IP 的站点不得走反代（纵深防御，与关联站点同一条规则）。
// 监控站点的 https 外站由前端直接 iframe，走到反代说明前端判定被绕过。
func TestMonitorProxy_RejectsNonIPHTTP(t *testing.T) {
	store := newLinkedTestStore(t)
	id, err := store.CreateMonitorSite(datasourcestore.MonitorSite{
		Name: "外部站", URL: "https://cctest.example.com", Enabled: true,
	})
	require.NoError(t, err)

	ph := newLinkedProxyHandler(store, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+monitorProxyMountPrefix+"{id}/{path...}", ph.ServeMonitor)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet,
		monitorProxyMountPrefix+strconv.FormatInt(id, 10)+"/", nil))
	assert.Equal(t, http.StatusBadRequest, rr.Code)
}
