package server

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/authz"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

// authedGet 带合法 cookie 发 GET，返回响应。
func authedGet(t *testing.T, ts *httptest.Server, m *auth.Manager, path string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: m.Sign("ops", time.Now().Add(time.Hour))})
	// 不自动跟随重定向，便于断言 302。
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestNavAPIGroupsFeatures(t *testing.T) {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw",
		AllFeatures: []shell.Feature{
			fakeFeature{id: "channel"},
			fakeFeature{id: "logaggr"},
			fakeFeature{id: "errmon"},
			fakeFeature{id: "datasource"},
		},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := authedGet(t, ts, m, "/api/nav")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/nav status = %d", resp.StatusCode)
	}
	var groups []struct {
		Group string `json:"group"`
		Order int    `json:"order"`
		Items []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			Path  string `json:"path"`
		} `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&groups); err != nil {
		t.Fatal(err)
	}
	// 旧 logaggr 隐藏；入口按产品信息架构固定排序。
	if len(groups) != 4 {
		t.Fatalf("groups len = %d, want 4", len(groups))
	}
	if groups[0].Group != "渠道与运营" || groups[0].Items[0].ID != "analytics-overview" {
		t.Errorf("groups[0] = %+v, want 渠道与运营/analytics-overview", groups[0])
	}
	if groups[1].Group != "日志与监控" || groups[1].Items[0].ID != "analytics-logs" {
		t.Errorf("groups[1] = %+v, want 日志与监控/analytics-logs", groups[1])
	}
	if groups[2].Group != "测试与监测" || groups[2].Items[0].ID != "probe-intelligence" {
		t.Errorf("groups[2] = %+v, want 测试与监测/probe-intelligence", groups[2])
	}
	if groups[3].Group != "系统与运维" || groups[3].Items[0].ID != "datasource" {
		t.Errorf("groups[3] = %+v, want 系统与运维/datasource", groups[3])
	}
	assert.Equal(t, []string{"analytics-overview", "analytics-rank", "channel", "analytics-bills"}, navIDs(groups[0].Items))
	assert.Equal(t, []string{"analytics-logs", "error-monitor", "analytics-error-governance", "balance-monitor"}, navIDs(groups[1].Items))
	assert.Equal(t, []string{"probe-intelligence", "probe-availability"}, navIDs(groups[2].Items))
}

func navIDs(items []struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Path  string `json:"path"`
}) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.ID)
	}
	return out
}

// TestNav_BalanceMonitorVirtualItemInMonitorGroup 验证 datasource 可见时，日志与监控组含余额监控入口。
func TestNav_BalanceMonitorVirtualItemInMonitorGroup(t *testing.T) {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw",
		AllFeatures: []shell.Feature{fakeFeature{id: "channel"}, fakeFeature{id: "logaggr"}, fakeFeature{id: "datasource"}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := authedGet(t, ts, m, "/api/nav")
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var groups []struct {
		Group string `json:"group"`
		Items []struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		} `json:"items"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&groups))

	var monitor *struct {
		Group string `json:"group"`
		Items []struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		} `json:"items"`
	}
	for i := range groups {
		if groups[i].Group == "日志与监控" {
			monitor = &groups[i]
		}
	}
	require.NotNil(t, monitor, "应有监控组")
	require.NotEmpty(t, monitor.Items)

	var found bool
	for _, it := range monitor.Items {
		if it.ID == "balance-monitor" {
			found = true
			assert.Equal(t, "/f/datasource/monitor", it.Path)
		}
	}
	assert.True(t, found, "监控组应含余额监控虚拟项")
}

// TestNav_BalanceMonitorVirtualItemHiddenWithoutDatasourcePerm 验证无 datasource 权限的用户，
// 监控组不出现余额监控虚拟项（虚拟项复用 datasource 的可见性判定）。
func TestNav_BalanceMonitorVirtualItemHiddenWithoutDatasourcePerm(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	defer db.Close()
	for _, ddl := range authz.Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	// 只读角色仅授 logaggr，不含 datasource。
	store, err := authz.NewStore(db, []string{"logaggr"})
	require.NoError(t, err)
	roles, err := store.ListRoles()
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("reader", "secret123", roles[0].ID))

	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw", Authz: store,
		AllFeatures:   []shell.Feature{fakeFeature{id: "logaggr"}, fakeFeature{id: "datasource"}},
		AllFeatureIDs: []string{"logaggr", "datasource"},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/nav", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: m.Sign("reader", time.Now().Add(time.Hour))})
	resp, err := (&http.Client{}).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.NotContains(t, string(body), "balance-monitor", "无 datasource 权限时不应出现余额监控虚拟项")
	assert.NotContains(t, string(body), `"id":"datasource"`, "无权用户不应看到 datasource 主项")
}

func TestStationsAPIListsStations(t *testing.T) {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	reg := station.New([]station.Station{
		{ID: "cn", Name: "国内总站"}, {ID: "us", Name: "国外总站"},
	}, "cn")
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw",
		AllFeatures: []shell.Feature{fakeFeature{id: "channel"}},
		Deps:        shell.Deps{Stations: reg},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := authedGet(t, ts, m, "/api/stations")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/stations status = %d", resp.StatusCode)
	}
	var out struct {
		Stations []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"stations"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Stations) != 2 || out.Stations[0].ID != "cn" || out.Stations[1].ID != "us" {
		t.Errorf("stations = %+v, want cn,us", out.Stations)
	}
}

func TestRootRedirectsToSPAShell(t *testing.T) {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw",
		AllFeatures: []shell.Feature{fakeFeature{id: "channel"}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := authedGet(t, ts, m, "/")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("/ status = %d, want 302", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/app/" {
		t.Errorf("/ redirect = %q, want /app/", loc)
	}
}
