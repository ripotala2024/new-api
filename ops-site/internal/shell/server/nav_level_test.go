package server

import (
	"database/sql"
	"encoding/json"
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
)

// navGroupsWithLevel 是解析 /api/nav 的辅助结构，携带 item 的 level。
type navGroupsWithLevel []struct {
	Group string `json:"group"`
	Items []struct {
		ID    string `json:"id"`
		Level string `json:"level"`
	} `json:"items"`
}

// decodeNav 发起带 cookie 的 /api/nav 请求并解析为分组结构。
func decodeNav(t *testing.T, ts *httptest.Server, m *auth.Manager, user string) navGroupsWithLevel {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/nav", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: m.Sign(user, time.Now().Add(time.Hour))})
	resp, err := (&http.Client{}).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var groups navGroupsWithLevel
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&groups))
	return groups
}

// levelOf 在解析结果里查某 feature id 的 level，找不到返回空串。
func levelOf(groups navGroupsWithLevel, id string) string {
	for _, g := range groups {
		for _, it := range g.Items {
			if it.ID == id {
				return it.Level
			}
		}
	}
	return ""
}

// newAuthzFixtureForLevel 建库 + 迁移，返回绑定 store。
func newAuthzFixtureForLevel(t *testing.T, featureIDs []string) (*authz.Store, *sql.DB) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range authz.Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	store, err := authz.NewStore(db, featureIDs)
	require.NoError(t, err)
	return store, db
}

// TestNavLevel_ReadonlyUser 只读用户可见项 level 应为 read。
func TestNavLevel_ReadonlyUser(t *testing.T) {
	store, _ := newAuthzFixtureForLevel(t, []string{"logaggr", "datasource"})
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

	groups := decodeNav(t, ts, m, "reader")
	// 日志归集已并入分析站日志查询，不再作为独立菜单项暴露。
	assert.Equal(t, "", levelOf(groups, "logaggr"))
	assert.Equal(t, authz.LevelRead, levelOf(groups, "datasource"))
	// 合并入口复用 datasource 的 level。
	assert.Equal(t, authz.LevelRead, levelOf(groups, "balance-monitor"))
}

// TestNavLevel_WriteUser 写用户可见项 level 应为 write。
func TestNavLevel_WriteUser(t *testing.T) {
	store, _ := newAuthzFixtureForLevel(t, []string{"datasource"})
	roleID, err := store.CreateRole("写入", []authz.Perm{{FeatureID: "datasource", Level: authz.LevelWrite}})
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("writer", "secret123", roleID))

	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw", Authz: store,
		AllFeatures:   []shell.Feature{fakeFeature{id: "datasource"}},
		AllFeatureIDs: []string{"datasource"},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	groups := decodeNav(t, ts, m, "writer")
	assert.Equal(t, authz.LevelWrite, levelOf(groups, "datasource"))
	assert.Equal(t, authz.LevelWrite, levelOf(groups, "balance-monitor"))
}

// TestNavLevel_SuperAdmin 超管所有项固定 write。
func TestNavLevel_SuperAdmin(t *testing.T) {
	store, _ := newAuthzFixtureForLevel(t, []string{"datasource"})
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw", Authz: store,
		AllFeatures:   []shell.Feature{fakeFeature{id: "datasource"}},
		AllFeatureIDs: []string{"datasource"},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	groups := decodeNav(t, ts, m, "ops")
	assert.Equal(t, authz.LevelWrite, levelOf(groups, "datasource"))
	assert.Equal(t, authz.LevelWrite, levelOf(groups, "balance-monitor"))
}

// TestNavLevel_NoAuthz 无 Authz（旧行为）时所有项固定 write。
func TestNavLevel_NoAuthz(t *testing.T) {
	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
	srv := New(Options{
		Auth: m, AdminUser: "ops", AdminPass: "pw",
		AllFeatures: []shell.Feature{fakeFeature{id: "datasource"}},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	groups := decodeNav(t, ts, m, "ops")
	assert.Equal(t, authz.LevelWrite, levelOf(groups, "datasource"))
}
