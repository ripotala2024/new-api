package server

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/mhome"
	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/authz"
)

// newAuthzDB 建一个已跑完 authz migrations 的内存库。
func newAuthzDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range authz.Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	return db
}

// authedGetAs 以指定用户名签发 cookie 发 GET（authedGet 固定用 "ops" 超管）。
func authedGetAs(t *testing.T, ts *httptest.Server, m *auth.Manager, user, path string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: m.Sign(user, time.Now().Add(time.Hour))})
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	require.NoError(t, err)
	return resp
}

// navGroupView 是 /api/nav 响应的最小解码形状（本文件内复用）。
type navGroupView struct {
	Group string `json:"group"`
	Items []struct {
		ID    string `json:"id"`
		Path  string `json:"path"`
		Level string `json:"level"`
	} `json:"items"`
}

// TestNavExcludesMobileHome 验证 mhome 已挂载但不出现在 /api/nav 与 /api/features。
// mhome 是移动端入口页，混进 PC 侧栏会多一项无意义导航（Review Focus #1）。
func TestNavExcludesMobileHome(t *testing.T) {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw",
		AllFeatures: []shell.Feature{mhome.NewFeature(), fakeFeature{id: "channel"}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := authedGet(t, ts, m, "/api/nav")
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var groups []navGroupView
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&groups))

	var ids []string
	for _, g := range groups {
		for _, it := range g.Items {
			ids = append(ids, it.ID)
		}
	}
	assert.NotContains(t, ids, "mhome", "mhome 不应出现在 /api/nav")
	assert.Contains(t, ids, "channel", "普通 feature 仍应在 nav 中（排除机制不得误伤）")

	fresp := authedGet(t, ts, m, "/api/features")
	defer fresp.Body.Close()
	require.Equal(t, http.StatusOK, fresp.StatusCode)
	fbody, err := io.ReadAll(fresp.Body)
	require.NoError(t, err)
	assert.NotContains(t, string(fbody), `"id":"mhome"`, "mhome 不应出现在 /api/features")
	assert.Contains(t, string(fbody), `"id":"channel"`, "channel 仍应在 /api/features 中")

	// 排除只影响 nav 列表，不影响路由挂载。
	presp := authedGet(t, ts, m, "/f/mhome/")
	defer presp.Body.Close()
	assert.Equal(t, http.StatusOK, presp.StatusCode, "/f/mhome/ 路由仍须可达")
}

// TestMobileHomeMounted 验证 mhome 路由可达且返回 HTML。
func TestMobileHomeMounted(t *testing.T) {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw",
		AllFeatures: []shell.Feature{mhome.NewFeature()},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := authedGet(t, ts, m, "/f/mhome/")
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "text/html")

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), "<!DOCTYPE html>", "应返回完整 HTML 文档")
	assert.Contains(t, string(body), `window.OPS_ACTIVE`, "须设 OPS_ACTIVE 供外壳高亮当前位置")
}

// TestMobileHomeStillGuardedByAuth 验证 nav 排除没有顺手把 mhome 排除出鉴权——
// 未登录请求必须 302 到 /login，否则移动端首页成了免登入口。
func TestMobileHomeStillGuardedByAuth(t *testing.T) {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw",
		AllFeatures: []shell.Feature{mhome.NewFeature()},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Get(ts.URL + "/f/mhome/")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusFound, resp.StatusCode, "未登录访问 /f/mhome/ 应 302")
	assert.Equal(t, "/login", resp.Header.Get("Location"))
}

// TestMobileHomeGroupedWhenNotExcluded 锁住排除机制本身的语义：
// navExcluded 只对登记项为真，未登记的 feature 一律不受影响。
func TestMobileHomeNavExcludedOnlyCoversRegistered(t *testing.T) {
	assert.True(t, navExcluded("mhome"), "mhome 须登记为 nav 排除项")
	assert.False(t, navExcluded("channel"), "普通 feature 不得被排除")
	assert.False(t, navExcluded(""), "空 id 不得被排除")
}

// TestMobileHomeHiddenFromReadOnlyUserNav 验证非超管用户的 nav 同样不含 mhome。
// visibleNav 对普通用户走 PermLevel 分支，排除必须在两条分支上都生效。
func TestMobileHomeHiddenFromReadOnlyUserNav(t *testing.T) {
	db := newAuthzDB(t)
	store, err := authz.NewStore(db, []string{"mhome", "channel"})
	require.NoError(t, err)
	roles, err := store.ListRoles()
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("reader", "secret123", roles[0].ID))

	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw", Authz: store,
		AllFeatures:   []shell.Feature{mhome.NewFeature(), fakeFeature{id: "channel"}},
		AllFeatureIDs: []string{"mhome", "channel"},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := authedGetAs(t, ts, m, "reader", "/api/nav")
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.NotContains(t, string(body), `"id":"mhome"`, "普通用户 nav 同样不应含 mhome")
	assert.True(t, strings.Contains(string(body), `"id":"channel"`), "普通用户应看到有权限的 channel")
}
