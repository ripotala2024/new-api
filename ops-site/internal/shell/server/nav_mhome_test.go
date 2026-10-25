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

// TestMobileHomeReachableByNonSuperAdmin 验证无 mhome 权限行的普通用户仍能打开移动端首页。
//
// mhome 被 navExcluded 排除出 /api/nav 与 /api/features，因此运维不会、也不该为它单独授权；
// 而 authzGate 对 /f/ 路径一律要求 PermLevel 非空，普通角色命中空 level → 403。
// 结果是本期的移动端入口对所有非超管账号不可用（含本分支之前就已存在的角色——
// NewStore 只在 ops_role 为空时播种权限，既有角色永远拿不到新 feature 的权限行）。
//
// mhome 自身不持数据、无写接口，页面内容由已过权限过滤的 /api/nav 决定，
// 故按「鉴权豁免」处理：登录仍必需（见 TestMobileHomeStillGuardedByAuth），但不要求权限行。
func TestMobileHomeReachableByNonSuperAdmin(t *testing.T) {
	db := newAuthzDB(t)
	// 刻意只对 channel 建权限，模拟「mhome 上线前就存在的角色」。
	store, err := authz.NewStore(db, []string{"channel"})
	require.NoError(t, err)
	roles, err := store.ListRoles()
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("reader", "secret123", roles[0].ID))

	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw", Authz: store,
		AllFeatures:   []shell.Feature{mhome.NewFeature(), fakeFeature{id: "channel"}},
		AllFeatureIDs: []string{"channel"},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	for _, path := range []string{"/f/mhome/", "/f/mhome/monitor"} {
		resp := authedGetAs(t, ts, m, "reader", path)
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode,
			"%s 对无 mhome 权限行的普通用户应 200，实际 %d body=%q", path, resp.StatusCode, string(body))
	}

	// 豁免不得扩散：没有 datasource 权限的同一用户，访问 datasource 仍须 403。
	resp := authedGetAs(t, ts, m, "reader", "/f/datasource/")
	defer resp.Body.Close()
	assert.NotEqual(t, http.StatusOK, resp.StatusCode, "豁免只对登记项生效，不得放行其它 feature")
}

// TestAuthzExemptOnlyCoversRegistered 锁住豁免名单的边界。
func TestAuthzExemptOnlyCoversRegistered(t *testing.T) {
	assert.True(t, authzExempt("mhome"), "mhome 须登记为鉴权豁免项")
	assert.False(t, authzExempt("channel"), "普通 feature 不得豁免鉴权")
	assert.False(t, authzExempt("datasource"), "普通 feature 不得豁免鉴权")
	assert.False(t, authzExempt(""), "空 id 不得豁免鉴权")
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

// TestNavFiltersByPermForMobileHome 验证首页网格赖以渲染的 /api/nav 在两种权限边界下的输出：
// 只读用户拿到的项带 level=read（网格据此正常可点，页面自己禁用写按钮）；
// 无任何权限的用户拿到 200 + 空分组而非 500 或 null——网格据此渲染空态而非白屏（Review Focus #2）。
func TestNavFiltersByPermForMobileHome(t *testing.T) {
	db := newAuthzDB(t)
	// NewStore 预置的「只读」角色对 allFeatureIDs 全授 read。
	store, err := authz.NewStore(db, []string{"channel", "logaggr"})
	require.NoError(t, err)
	roles, err := store.ListRoles()
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("reader", "secret123", roles[0].ID))

	// 无权角色：显式建一个零权限角色，其成员应拿到空 nav。
	noneRoleID, err := store.CreateRole("无权", nil)
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("nobody", "secret123", noneRoleID))

	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw", Authz: store,
		AllFeatures:   []shell.Feature{mhome.NewFeature(), fakeFeature{id: "channel"}, fakeFeature{id: "logaggr"}},
		AllFeatureIDs: []string{"channel", "logaggr"},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	t.Run("只读用户的项带 level=read", func(t *testing.T) {
		resp := authedGetAs(t, ts, m, "reader", "/api/nav")
		defer resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)
		var groups []navGroupView
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&groups))

		levels := map[string]string{}
		for _, g := range groups {
			for _, it := range g.Items {
				levels[it.ID] = it.Level
			}
		}
		assert.Equal(t, authz.LevelRead, levels["channel"], "只读用户的 channel 项应为 read")
		assert.Equal(t, authz.LevelRead, levels["logaggr"], "只读用户的 logaggr 项应为 read")
		assert.NotContains(t, levels, "mhome")
	})

	t.Run("无权用户拿到 200 + 空分组而非 500", func(t *testing.T) {
		resp := authedGetAs(t, ts, m, "nobody", "/api/nav")
		defer resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode, "无权用户不应触发 500")

		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		// 空数组而非 null：前端 `(await r.json()).forEach` 对 null 会抛错变白屏。
		assert.Equal(t, "[]", strings.TrimSpace(string(raw)), "无权用户应返回空数组而非 null")

		var groups []navGroupView
		require.NoError(t, json.Unmarshal(raw, &groups))
		assert.Empty(t, groups)
	})
}
