package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/authz"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

type stubDatasourceFeature struct{}

func (stubDatasourceFeature) ID() string            { return "datasource" }
func (stubDatasourceFeature) Title() string         { return "数据源设置" }
func (stubDatasourceFeature) Jobs() []jobs.Job      { return nil }
func (stubDatasourceFeature) Migrations() []string  { return nil }
func (stubDatasourceFeature) Mount(r shell.Router, _ shell.Deps) {
	ok := func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}
	r.Handle(http.MethodGet, "/api/operate/stations", ok)
	r.Handle(http.MethodPost, "/api/operate/stations", ok)
	r.Handle(http.MethodGet, "/api/upstream/targets", ok)
	r.Handle(http.MethodGet, "/api/linked/sites", ok)
	r.Handle(http.MethodGet, "/api/monitor-sites", ok)
	r.Handle(http.MethodGet, "/view", ok)
	r.Handle(http.MethodGet, "/login", ok)
	r.Handle(http.MethodGet, "/ops-view", ok)
	r.Handle(http.MethodGet, "/proxy/{id}/{rest...}", ok)
	r.Handle(http.MethodPost, "/proxy/{id}/{rest...}", ok)
}
func (stubDatasourceFeature) MountRoot(r shell.Router, _ shell.Deps) {
	r.Handle(http.MethodGet, "/_next/{rest...}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("next-asset"))
	})
}

func newFineGrainedFixture(t *testing.T) (*Server, *authz.Store, *auth.Manager) {
	t.Helper()
	store, mgr := newGateFixture(t)

	dsDB, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = dsDB.Close() })
	_, err = dsDB.Exec(`CREATE TABLE ds_linked_sites (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		url TEXT NOT NULL,
		category TEXT NOT NULL DEFAULT 'linked',
		sort INTEGER NOT NULL DEFAULT 0,
		enabled INTEGER NOT NULL DEFAULT 1
	)`)
	require.NoError(t, err)
	_, err = dsDB.Exec(`INSERT INTO ds_linked_sites (id, name, url, category, sort, enabled) VALUES
		(1, '灵妙', 'https://lm.example', 'linked', 1, 1),
		(2, '智源', 'https://zy.example', 'linked', 2, 1),
		(11, '主站运维中心', 'https://ops1.example', 'ops', 1, 1),
		(12, '北美运维中心', 'https://ops2.example', 'ops', 2, 1)`)
	require.NoError(t, err)

	features := []shell.Feature{
		gateFeature{id: "channel"},
		gateFeature{id: "errmon"},
		gateFeature{id: "latmon"},
		gateFeature{id: "logaggr"},
		gateFeature{id: "userbalance"},
		gateFeature{id: "alert"},
		stubDatasourceFeature{},
	}
	ids := make([]string, len(features))
	for i, f := range features {
		ids[i] = f.ID()
	}

	srv := New(Options{
		Auth:          mgr,
		AdminUser:     "root",
		AdminPass:     "x",
		Authz:         store,
		AllFeatures:   features,
		AllFeatureIDs: ids,
		Deps: shell.Deps{
			LocalDB: func(ns string) *sql.DB {
				if ns == "datasource" {
					return dsDB
				}
				return nil
			},
		},
	})
	return srv, store, mgr
}

func TestAdmin_UserRealNameAndMeAPI(t *testing.T) {
	srv, store, mgr := newFineGrainedFixture(t)

	roleID, err := store.CreateRole("灵妙运营", []authz.Perm{
		{FeatureID: permAnalyticsOverview, Level: authz.LevelRead},
		{FeatureID: linkedSitePermID(1), Level: authz.LevelWrite},
		{FeatureID: opsSitePermID(11), Level: authz.LevelRead},
	})
	require.NoError(t, err)

	// 创建带真实姓名的用户
	createReq := httptest.NewRequest(http.MethodPost, "/admin/api/users", strings.NewReader(
		`{"username":"lisi","real_name":"李四","password":"secret123","role_id":`+jsonInt(roleID)+`}`,
	))
	createReq.Header.Set("Content-Type", "application/json")
	createReq.AddCookie(cookieFor(mgr, "root"))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, createReq)
	require.Equal(t, http.StatusOK, rec.Code)

	users, err := store.ListUsers()
	require.NoError(t, err)
	require.Len(t, users, 1)
	assert.Equal(t, "李四", users[0].RealName)

	// 修改真实姓名
	renameReq := httptest.NewRequest(http.MethodPost, "/admin/api/users/real-name", strings.NewReader(
		`{"id":`+jsonInt(users[0].ID)+`,"real_name":"李明"}`,
	))
	renameReq.Header.Set("Content-Type", "application/json")
	renameReq.AddCookie(cookieFor(mgr, "root"))
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, renameReq)
	require.Equal(t, http.StatusOK, rec2.Code)

	// /api/me 返回员工真实姓名、角色与细粒度权限
	meRec := doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/api/me", "lisi")
	require.Equal(t, http.StatusOK, meRec.Code)
	var me struct {
		Username       string            `json:"username"`
		RealName       string            `json:"real_name"`
		RoleName       string            `json:"role_name"`
		IsSuperAdmin   bool              `json:"is_super_admin"`
		Perms          map[string]string `json:"perms"`
		HasLinkedSites bool              `json:"has_linked_sites"`
		HasOpsSites    bool              `json:"has_ops_sites"`
	}
	require.NoError(t, json.Unmarshal(meRec.Body.Bytes(), &me))
	assert.Equal(t, "lisi", me.Username)
	assert.Equal(t, "李明", me.RealName)
	assert.Equal(t, "灵妙运营", me.RoleName)
	assert.False(t, me.IsSuperAdmin)
	assert.True(t, me.HasLinkedSites)
	assert.True(t, me.HasOpsSites)
	assert.Equal(t, authz.LevelRead, me.Perms[permAnalyticsOverview])
	assert.Equal(t, authz.LevelWrite, me.Perms["linked-site:1"])
	assert.Equal(t, authz.LevelRead, me.Perms["ops-site:11"])
	assert.Empty(t, me.Perms["linked-site:2"])
}

func TestFineGrainedMenuAnalyticsAndSubRouteIsolation(t *testing.T) {
	srv, store, mgr := newFineGrainedFixture(t)
	srv.opts.Deps.Stations = station.New([]station.Station{
		{ID: "s1", Name: "主站", BaseURL: "https://api.example.com", SK: "sk-admin-duty-test", UID: 1, AnalyticsURL: "https://analytics.example.com"},
	}, "s1")
	srv.analyticsClient = newMockAnalyticsClient(func(_ *http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"frame":"framebody01234567.framesig890","ticket":"ticketbody0123456.ticketsig890"}`), nil
	})
	roleID, err := store.CreateRole("排障值班", []authz.Perm{
		{FeatureID: permAnalyticsOverview, Level: authz.LevelRead},
		{FeatureID: "errmon", Level: authz.LevelRead},
		{FeatureID: permAnalyticsErrorGovernance, Level: authz.LevelWrite}, // legacy/manual permission must not grant root-only access
		{FeatureID: permDatasourceOperate, Level: authz.LevelRead},
	})
	require.NoError(t, err)
	require.NoError(t, store.CreateUserWithRealName("duty", "值班员", "pass1234", roleID))

	// /api/nav 仅暴露有权菜单项
	navRec := doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/api/nav", "duty")
	require.Equal(t, http.StatusOK, navRec.Code)
	var groups []navGroup
	require.NoError(t, json.Unmarshal(navRec.Body.Bytes(), &groups))
	navByID := map[string]navItem{}
	for _, g := range groups {
		for _, it := range g.Items {
			navByID[it.ID] = it
		}
	}
	assert.Contains(t, navByID, permAnalyticsOverview)
	assert.NotContains(t, navByID, permAnalyticsRank)
	assert.NotContains(t, navByID, permAnalyticsErrorGovernance)
	assert.Contains(t, navByID, "error-monitor")
	assert.Equal(t, "/f/errmon/", navByID["error-monitor"].Path)
	assert.Contains(t, navByID, "datasource")
	assert.NotContains(t, navByID, "ops-sites")

	// 分析站按页鉴权：overview 放行签票（303），rank 被拒（403）
	ovRec := doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/analytics/embed?page=overview", "duty")
	assert.Equal(t, http.StatusSeeOther, ovRec.Code)
	rkRec := doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/analytics/embed?page=rank", "duty")
	assert.Equal(t, http.StatusForbidden, rkRec.Code)
	for _, suffix := range []string{"", "&describe=1"} {
		assert.Equal(t, http.StatusForbidden, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/analytics/embed?page=error-governance"+suffix, "duty").Code)
	}
	assert.Equal(t, http.StatusBadRequest, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/analytics/embed?page=error-governance", "root").Code)
	rootRec := doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/analytics/embed?page=error-governance&station=s1", "root")
	require.Equal(t, http.StatusSeeOther, rootRec.Code)
	assert.Contains(t, rootRec.Header().Get("Location"), "page=error-governance")
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/analytics/embed?page=error-governance&station=s1&describe=1", "root").Code)
	// Read-only errmon operators may query overview, but not governance.
	dutyOverview := doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/analytics/embed?page=error-overview&station=s1", "duty")
	require.Equal(t, http.StatusSeeOther, dutyOverview.Code)
	assert.Contains(t, dutyOverview.Header().Get("Location"), "page=error-overview")
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/analytics/embed?page=error-overview&station=s1&describe=1", "duty").Code)
	assert.Equal(t, http.StatusBadRequest, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/analytics/embed?page=error-overview", "duty").Code)
	otherRole, err := store.CreateRole("仅延迟监控", []authz.Perm{
		{FeatureID: "latmon", Level: authz.LevelRead},
		{FeatureID: permAnalyticsErrorGovernance, Level: authz.LevelWrite}, // forged legacy grant must not authorize either scope
	})
	require.NoError(t, err)
	require.NoError(t, store.CreateUserWithRealName("latencyonly", "延迟值班员", "pass1234", otherRole))
	for _, page := range []string{"error-overview", "error-governance"} {
		for _, suffix := range []string{"", "&describe=1"} {
			assert.Equal(t, http.StatusForbidden, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/analytics/embed?page="+page+"&station=s1"+suffix, "latencyonly").Code)
		}
	}
	assert.Equal(t, http.StatusBadRequest, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/analytics/embed?page=error-overview", "root").Code)
	mobileRec := doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/analytics/embed?page=error-overview&station=s1", "root")
	require.Equal(t, http.StatusSeeOther, mobileRec.Code)
	assert.Contains(t, mobileRec.Header().Get("Location"), "page=error-overview")
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/analytics/embed?page=error-overview&station=s1&describe=1", "root").Code)
	meRec := doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/api/me", "duty")
	assert.NotContains(t, meRec.Body.String(), permAnalyticsErrorGovernance)

	// errmon 放行本体及 logaggr 只读（详情抽屉 trace），拒绝 latmon 与 logaggr 写操作
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/errmon/api/x", "duty").Code)
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/logaggr/api/x", "duty").Code)
	assert.Equal(t, http.StatusForbidden, doGateReq(t, srv.Handler(), mgr, http.MethodPost, "/f/logaggr/api/x", "duty").Code)
	assert.Equal(t, http.StatusForbidden, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/latmon/api/x", "duty").Code)

	// datasource 细粒度隔离：operate 只读允许，operate 写拒绝，upstream 读拒绝
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/api/operate/stations", "duty").Code)
	assert.Equal(t, http.StatusForbidden, doGateReq(t, srv.Handler(), mgr, http.MethodPost, "/f/datasource/api/operate/stations", "duty").Code)
	assert.Equal(t, http.StatusForbidden, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/api/upstream/targets", "duty").Code)
}

func TestLinkedAndOpsSiteDelegationAndNextAssetGuard(t *testing.T) {
	srv, store, mgr := newFineGrainedFixture(t)
	roleID, err := store.CreateRole("单站专员", []authz.Perm{
		{FeatureID: linkedSitePermID(1), Level: authz.LevelWrite},
		{FeatureID: opsSitePermID(11), Level: authz.LevelRead},
	})
	require.NoError(t, err)
	require.NoError(t, store.CreateUserWithRealName("siteop", "小王", "pass1234", roleID))

	// 站点 1 允许访问、登录、反代读写；站点 2 全部 403
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/view?id=1", "siteop").Code)
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/login?id=1", "siteop").Code)
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/proxy/1/app", "siteop").Code)
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodPost, "/f/datasource/proxy/1/api", "siteop").Code)

	assert.Equal(t, http.StatusForbidden, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/view?id=2", "siteop").Code)
	assert.Equal(t, http.StatusForbidden, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/login?id=2", "siteop").Code)
	assert.Equal(t, http.StatusForbidden, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/proxy/2/app", "siteop").Code)

	// scope=manage 无 datasource-linked 管理权限必须 403
	assert.Equal(t, http.StatusForbidden, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/api/linked/sites?category=linked&scope=manage", "siteop").Code)
	// 门户视角允许放行（由 linkedHandler 二次过滤站点列表）
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/api/linked/sites?category=linked", "siteop").Code)
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/ops-view", "siteop").Code)

	// /_next/* 防跨站旁路：站点 1 放行，站点 2 或无来源一律 403
	reqOK := httptest.NewRequest(http.MethodGet, "/_next/static/chunk.js", nil)
	reqOK.AddCookie(cookieFor(mgr, "siteop"))
	reqOK.AddCookie(&http.Cookie{Name: "ops_linked_site", Value: "1"})
	recOK := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recOK, reqOK)
	assert.Equal(t, http.StatusOK, recOK.Code)

	reqBadCookie := httptest.NewRequest(http.MethodGet, "/_next/static/chunk.js", nil)
	reqBadCookie.AddCookie(cookieFor(mgr, "siteop"))
	reqBadCookie.AddCookie(&http.Cookie{Name: "ops_linked_site", Value: "2"})
	recBadCookie := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recBadCookie, reqBadCookie)
	assert.Equal(t, http.StatusForbidden, recBadCookie.Code)

	reqBadRef := httptest.NewRequest(http.MethodGet, "/_next/static/chunk.js", nil)
	reqBadRef.AddCookie(cookieFor(mgr, "siteop"))
	reqBadRef.Header.Set("Referer", "https://ops.example/f/datasource/proxy/2/dashboard")
	recBadRef := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recBadRef, reqBadRef)
	assert.Equal(t, http.StatusForbidden, recBadRef.Code)
}

func TestLegacyDatasourceRoleBackwardCompatibility(t *testing.T) {
	srv, store, mgr := newFineGrainedFixture(t)
	roleID, err := store.CreateRole("旧版只读", []authz.Perm{
		{FeatureID: "datasource", Level: authz.LevelRead},
	})
	require.NoError(t, err)
	require.NoError(t, store.CreateUser("legacy", "pass1234", roleID))

	// 旧 datasource 只读仍可读运营站点、关联站点、监控站点，写操作 403
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/api/operate/stations", "legacy").Code)
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/api/monitor-sites", "legacy").Code)
	assert.Equal(t, http.StatusOK, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/view?id=1", "legacy").Code)
	assert.Equal(t, http.StatusForbidden, doGateReq(t, srv.Handler(), mgr, http.MethodPost, "/f/datasource/api/operate/stations", "legacy").Code)
	// 登录关联站点需要 write，只读角色拒绝
	assert.Equal(t, http.StatusForbidden, doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/f/datasource/login?id=1", "legacy").Code)
}

func TestAdminFeaturesCatalogIncludesMenusAndDynamicSites(t *testing.T) {
	srv, _, mgr := newFineGrainedFixture(t)
	rec := doGateReq(t, srv.Handler(), mgr, http.MethodGet, "/admin/api/features", "root")
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Features []featureView `json:"features"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	byID := map[string]featureView{}
	for _, f := range resp.Features {
		byID[f.ID] = f
	}
	assert.Contains(t, byID, permAnalyticsOverview)
	assert.Equal(t, "渠道与运营", byID[permAnalyticsOverview].Group)
	assert.Contains(t, byID, permDatasourceOperate)
	assert.Equal(t, "系统与运维", byID[permDatasourceOperate].Group)
	assert.Contains(t, byID, "linked-site:1")
	assert.Equal(t, "关联系统", byID["linked-site:1"].Group)
	assert.Equal(t, "灵妙", byID["linked-site:1"].Title)
	assert.Contains(t, byID, "ops-site:11")
	assert.Equal(t, "运维系统", byID["ops-site:11"].Group)
	assert.Equal(t, "主站运维中心", byID["ops-site:11"].Title)
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
