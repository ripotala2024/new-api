package userbalance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// handlerFixture 装配 handler + 多站上游，便于验证跨站聚合。
type handlerFixture struct {
	h     *Handler
	store *Store
}

func newHandlerFixture(t *testing.T, ups map[string]upstream.Upstream, sts []station.Station) *handlerFixture {
	t.Helper()
	store := newTestStore(t)
	reg := station.New(sts, sts[0].ID)
	c := newCollector(func(id string) upstream.Upstream { return ups[id] })
	gate := newAlertGate(store, nil)
	return &handlerFixture{h: NewHandler(store, reg, c, gate), store: store}
}

// doJSON 发一个请求并解出 JSON body。
func doJSON(t *testing.T, h http.HandlerFunc, method, target string, body string) (int, map[string]any) {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	w := httptest.NewRecorder()
	h(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// TestOverviewAggregatesAcrossStations 不带 station 参数时聚合全部站点，
// 每行带上所属站点标识——这是「数据源里有几个站就从几个站拿」的核心行为。
func TestOverviewAggregatesAcrossStations(t *testing.T) {
	f := newHandlerFixture(t,
		map[string]upstream.Upstream{
			"cn": &fakeUpstream{
				users:  []upstream.UserRow{{ID: 1, Username: "cn-user", Quota: poorQuota, Status: 1}},
				tokens: []upstream.TokenRow{{ID: 11, Name: "cn-tk", Username: "cn-user", ExpiredTime: neverExpire, Status: 1}}},
			"us": &fakeUpstream{
				users: []upstream.UserRow{{ID: 1, Username: "us-user", Quota: poorQuota, Status: 1}}},
		},
		[]station.Station{{ID: "cn", Name: "中国站"}, {ID: "us", Name: "美国站"}})

	code, body := doJSON(t, f.h.Overview, http.MethodGet, "/api/overview", "")
	require.Equal(t, http.StatusOK, code)

	items := body["items"].([]any)
	require.Len(t, items, 3, "2 个用户 + 1 个令牌，跨站合并")
	stationsSeen := map[string]bool{}
	for _, raw := range items {
		it := raw.(map[string]any)
		stationsSeen[it["station_id"].(string)] = true
		assert.NotEmpty(t, it["station_name"], "每行必须能看出来自哪个站")
	}
	assert.True(t, stationsSeen["cn"] && stationsSeen["us"])
	assert.Len(t, body["stations"].([]any), 2, "应回两个站的汇总卡")
}

// TestOverviewSingleStationFilter 指定 station 只取该站。
func TestOverviewSingleStationFilter(t *testing.T) {
	f := newHandlerFixture(t,
		map[string]upstream.Upstream{
			"cn": &fakeUpstream{
				users: []upstream.UserRow{{ID: 1, Username: "cn-user", Status: 1}}},
			"us": &fakeUpstream{
				users: []upstream.UserRow{{ID: 2, Username: "us-user", Status: 1}}},
		},
		[]station.Station{{ID: "cn", Name: "中国站"}, {ID: "us", Name: "美国站"}})

	_, body := doJSON(t, f.h.Overview, http.MethodGet, "/api/overview?station=us", "")
	items := body["items"].([]any)
	require.Len(t, items, 1)
	assert.Equal(t, "us", items[0].(map[string]any)["station_id"])
}

// TestOverviewPartialFailureDegrades 一个站挂掉时其余站数据照常返回，
// 失败信息进 errors 字段，整页不应 5xx——否则一个坏站会让整个看板不可用。
func TestOverviewPartialFailureDegrades(t *testing.T) {
	f := newHandlerFixture(t,
		map[string]upstream.Upstream{
			"cn":  &fakeUpstream{users: []upstream.UserRow{{ID: 1, Username: "ok", Status: 1}}},
			"bad": nil, // upFactory 返回 nil → collector 报「未配置」
		},
		[]station.Station{{ID: "cn", Name: "中国站"}, {ID: "bad", Name: "坏站"}})

	code, body := doJSON(t, f.h.Overview, http.MethodGet, "/api/overview", "")
	require.Equal(t, http.StatusOK, code, "局部失败不得整页报错")
	assert.Len(t, body["items"].([]any), 1)
	errs := body["errors"].([]any)
	require.Len(t, errs, 1)
	assert.Equal(t, "bad", errs[0].(map[string]any)["station_id"])
}

// TestOverviewMarksWatchedAndState 名单内对象应标记 watched 并按生效阈值给出 state。
func TestOverviewMarksWatchedAndState(t *testing.T) {
	f := newHandlerFixture(t,
		map[string]upstream.Upstream{"cn": &fakeUpstream{
			users: []upstream.UserRow{
				{ID: 1, Username: "poor", Quota: poorQuota, Status: 1},
				{ID: 2, Username: "rich", Quota: richQuota, Status: 1},
			}}},
		[]station.Station{{ID: "cn", Name: "中国站"}})

	ctx := context.Background()
	require.NoError(t, f.store.UpsertStationConfig(ctx, StationConfig{StationID: "cn", UserThreshold: thresholdQuota}))
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 1, Enabled: true})
	require.NoError(t, err)

	_, body := doJSON(t, f.h.Overview, http.MethodGet, "/api/overview", "")
	items := body["items"].([]any)
	require.Len(t, items, 2)

	byName := map[string]map[string]any{}
	for _, raw := range items {
		it := raw.(map[string]any)
		byName[it["name"].(string)] = it
	}
	assert.Equal(t, true, byName["poor"]["watched"])
	assert.Equal(t, stateBelow, byName["poor"]["state"])
	assert.Equal(t, false, byName["rich"]["watched"])
	assert.Equal(t, stateOK, byName["rich"]["state"])
	// 未入名单的对象也按站点默认试算阈值，让运维加监控前就能预判。
	assert.Equal(t, float64(thresholdQuota), byName["rich"]["effective_threshold"])
}

// TestOverviewOnlyBelowFilter only_below=1 只回告警行（含临期）。
func TestOverviewOnlyBelowFilter(t *testing.T) {
	f := newHandlerFixture(t,
		map[string]upstream.Upstream{"cn": &fakeUpstream{
			users: []upstream.UserRow{
				{ID: 1, Username: "poor", Quota: poorQuota, Status: 1},
				{ID: 2, Username: "rich", Quota: richQuota, Status: 1},
			}}},
		[]station.Station{{ID: "cn", Name: "中国站"}})
	require.NoError(t, f.store.UpsertStationConfig(context.Background(),
		StationConfig{StationID: "cn", UserThreshold: thresholdQuota}))

	_, body := doJSON(t, f.h.Overview, http.MethodGet, "/api/overview?only_below=1", "")
	items := body["items"].([]any)
	require.Len(t, items, 1)
	assert.Equal(t, "poor", items[0].(map[string]any)["name"])
}

// TestOverviewKindAndKeywordFilter kind 与 keyword 过滤生效；keyword 对令牌也匹配所属用户。
func TestOverviewKindAndKeywordFilter(t *testing.T) {
	f := newHandlerFixture(t,
		map[string]upstream.Upstream{"cn": &fakeUpstream{
			users: []upstream.UserRow{{ID: 1, Username: "alice", Status: 1}},
			tokens: []upstream.TokenRow{
				{ID: 11, Name: "tk-alice", Username: "alice", ExpiredTime: neverExpire, Status: 1},
				{ID: 12, Name: "tk-bob", Username: "bob", ExpiredTime: neverExpire, Status: 1},
			}}},
		[]station.Station{{ID: "cn", Name: "中国站"}})

	_, body := doJSON(t, f.h.Overview, http.MethodGet, "/api/overview?kind=token", "")
	assert.Len(t, body["items"].([]any), 2, "kind=token 应排除用户行")

	_, body = doJSON(t, f.h.Overview, http.MethodGet, "/api/overview?kind=token&keyword=bob", "")
	items := body["items"].([]any)
	require.Len(t, items, 1)
	assert.Equal(t, "tk-bob", items[0].(map[string]any)["name"])
}

// TestOverviewNoStationsReturns502 没有任何站点时明确报错，而不是回空列表让人以为没数据。
func TestOverviewNoStationsReturns502(t *testing.T) {
	store := newTestStore(t)
	h := NewHandler(store, station.New(nil, ""), newCollector(func(string) upstream.Upstream { return nil }), newAlertGate(store, nil))
	code, body := doJSON(t, h.Overview, http.MethodGet, "/api/overview", "")
	assert.Equal(t, http.StatusBadGateway, code)
	msg, _ := body["error"].(string)
	assert.Contains(t, msg, "站点")
}

// TestUpsertConfigRejectsUnknownStation 阈值只能配在真实存在的站点上。
func TestUpsertConfigRejectsUnknownStation(t *testing.T) {
	f := newHandlerFixture(t, map[string]upstream.Upstream{"cn": &fakeUpstream{}},
		[]station.Station{{ID: "cn", Name: "中国站"}})
	code, _ := doJSON(t, f.h.UpsertConfig, http.MethodPut, "/api/config",
		`{"station_id":"ghost","user_threshold":1}`)
	assert.Equal(t, http.StatusBadRequest, code)
}

// TestUpsertConfigRejectsNegative 负阈值/负天数无意义，必须挡在入口。
func TestUpsertConfigRejectsNegative(t *testing.T) {
	f := newHandlerFixture(t, map[string]upstream.Upstream{"cn": &fakeUpstream{}},
		[]station.Station{{ID: "cn", Name: "中国站"}})
	for _, body := range []string{
		`{"station_id":"cn","user_threshold":-1}`,
		`{"station_id":"cn","token_threshold":-1}`,
		`{"station_id":"cn","expiry_days":-1}`,
	} {
		code, _ := doJSON(t, f.h.UpsertConfig, http.MethodPut, "/api/config", body)
		assert.Equal(t, http.StatusBadRequest, code, "body=%s", body)
	}
}

// TestUpsertConfigPersists 阈值按显示货币填，后端转 quota 存。
// fake 返回零值 currency → USD 口径、默认基数 500000：填 $12.5 应存 6,250,000 quota。
func TestUpsertConfigPersists(t *testing.T) {
	f := newHandlerFixture(t, map[string]upstream.Upstream{"cn": &fakeUpstream{}},
		[]station.Station{{ID: "cn", Name: "中国站"}})
	code, _ := doJSON(t, f.h.UpsertConfig, http.MethodPut, "/api/config",
		`{"station_id":"cn","user_threshold":12.5,"token_threshold":3,"expiry_days":14}`)
	require.Equal(t, http.StatusOK, code)

	cfg, err := f.store.GetStationConfig(context.Background(), "cn")
	require.NoError(t, err)
	assert.Equal(t, int64(6_250_000), cfg.UserThreshold, "$12.5 × 500000")
	assert.Equal(t, int64(1_500_000), cfg.TokenThreshold, "$3 × 500000")
	assert.Equal(t, 14, cfg.ExpiryDays)
}

// TestStationsEndpointHidesSecrets 站点接口只能回 id/name/阈值，绝不能泄露 base_url 或 SK。
func TestStationsEndpointHidesSecrets(t *testing.T) {
	f := newHandlerFixture(t, map[string]upstream.Upstream{"cn": &fakeUpstream{}},
		[]station.Station{{ID: "cn", Name: "中国站", BaseURL: "https://secret.example.com", SK: "sk-topsecret"}})
	w := httptest.NewRecorder()
	f.h.Stations(w, httptest.NewRequest(http.MethodGet, "/api/stations", nil))
	raw := w.Body.String()
	assert.NotContains(t, raw, "sk-topsecret")
	assert.NotContains(t, raw, "secret.example.com")
	assert.Contains(t, raw, "中国站")
}

// TestCreateWatchValidatesInput 站点必须存在、object_id 必须为正、阈值不得为负。
func TestCreateWatchValidatesInput(t *testing.T) {
	f := newHandlerFixture(t, map[string]upstream.Upstream{"cn": &fakeUpstream{}},
		[]station.Station{{ID: "cn", Name: "中国站"}})
	cases := []string{
		`{"station_id":"ghost","kind":"user","object_id":1}`,
		`{"station_id":"cn","kind":"user","object_id":0}`,
		`{"station_id":"cn","kind":"user","object_id":-3}`,
		`{"station_id":"cn","kind":"user","object_id":1,"threshold":-1}`,
		`{"station_id":"cn","kind":"channel","object_id":1}`,
	}
	for _, body := range cases {
		code, _ := doJSON(t, f.h.CreateWatch, http.MethodPost, "/api/watches", body)
		assert.Equal(t, http.StatusBadRequest, code, "body=%s", body)
	}
}

func TestCreateWatchPersists(t *testing.T) {
	f := newHandlerFixture(t, map[string]upstream.Upstream{"cn": &fakeUpstream{}},
		[]station.Station{{ID: "cn", Name: "中国站"}})
	// 覆盖阈值 $5 按显示货币填，USD 口径 × 500000 = 2,500,000 quota。
	code, _ := doJSON(t, f.h.CreateWatch, http.MethodPost, "/api/watches",
		`{"station_id":"cn","kind":"token","object_id":9,"object_name":"tk","owner":"alice","threshold":5}`)
	require.Equal(t, http.StatusOK, code)

	ws, err := f.store.ListWatches(context.Background(), "cn")
	require.NoError(t, err)
	require.Len(t, ws, 1)
	assert.Equal(t, KindToken, ws[0].Kind)
	assert.Equal(t, "alice", ws[0].Owner)
	assert.Equal(t, int64(2_500_000), ws[0].Threshold, "$5 × 500000")
	assert.True(t, ws[0].Enabled, "新加入的名单默认启用")
}

// TestWatchPathIDValidation 路由 {id} 非法时回 400，不能把 0 当合法 id 去删库。
func TestWatchPathIDValidation(t *testing.T) {
	f := newHandlerFixture(t, map[string]upstream.Upstream{"cn": &fakeUpstream{}},
		[]station.Station{{ID: "cn", Name: "中国站"}})
	for _, bad := range []string{"abc", "0", "-1", ""} {
		r := httptest.NewRequest(http.MethodDelete, "/api/watches/x", nil)
		r.SetPathValue("id", bad)
		w := httptest.NewRecorder()
		f.h.DeleteWatch(w, r)
		assert.Equal(t, http.StatusBadRequest, w.Code, "id=%q", bad)
	}
}

func TestDeleteWatchRemovesEntry(t *testing.T) {
	f := newHandlerFixture(t, map[string]upstream.Upstream{"cn": &fakeUpstream{}},
		[]station.Station{{ID: "cn", Name: "中国站"}})
	id, err := f.store.UpsertWatch(context.Background(),
		Watch{StationID: "cn", Kind: KindUser, ObjectID: 1, Enabled: true})
	require.NoError(t, err)

	r := httptest.NewRequest(http.MethodDelete, "/api/watches/1", nil)
	r.SetPathValue("id", strconv.FormatInt(id, 10))
	w := httptest.NewRecorder()
	f.h.DeleteWatch(w, r)
	require.Equal(t, http.StatusOK, w.Code)

	ws, err := f.store.ListWatches(context.Background(), "cn")
	require.NoError(t, err)
	assert.Empty(t, ws)
}

// TestListWatchesIncludesLastState 名单列表要带最近判定结果，供页面显示状态而不必等下一轮。
func TestListWatchesIncludesLastState(t *testing.T) {
	f := newHandlerFixture(t, map[string]upstream.Upstream{"cn": &fakeUpstream{}},
		[]station.Station{{ID: "cn", Name: "中国站"}})
	ctx := context.Background()
	_, err := f.store.UpsertWatch(ctx, Watch{StationID: "cn", Kind: KindUser, ObjectID: 1, Enabled: true})
	require.NoError(t, err)
	require.NoError(t, f.store.UpsertCheck(ctx, CheckResult{
		StationID: "cn", Kind: KindUser, ObjectID: 1,
		Balance: 1_500_000, State: stateBelow, CheckedAt: 999}))
	require.NoError(t, f.store.UpsertAlertState(ctx, AlertState{
		StationID: "cn", Kind: KindUser, ObjectID: 1, AlertType: AlertTypeBalance,
		FirstAt: 999, LastAt: 999, SentCount: 2, Detail: stateBelow}))

	_, body := doJSON(t, f.h.ListWatches, http.MethodGet, "/api/watches?station=cn", "")
	ws := body["watches"].([]any)
	require.Len(t, ws, 1)
	assert.Equal(t, stateBelow, ws[0].(map[string]any)["state"])
	assert.Equal(t, float64(1_500_000), ws[0].(map[string]any)["balance"])
	assert.Equal(t, 2.0, ws[0].(map[string]any)["alert_sent_count"], "应带出收敛次序供页面显示第 N/3 报")
	assert.Equal(t, false, ws[0].(map[string]any)["alert_acked"])
}

// TestOverviewExcludesDisabledTokens 已禁用令牌（status=2）不进列表也不进汇总计数：
// 它已经不能调用，余额高低和临期都不再需要处置，留着只会淹没真正要看的对象。
// 用户不做同样处理——被禁用的用户仍可能欠费需要跟进。
func TestOverviewExcludesDisabledTokens(t *testing.T) {
	f := newHandlerFixture(t,
		map[string]upstream.Upstream{"cn": &fakeUpstream{
			users: []upstream.UserRow{{ID: 1, Username: "banned-user", Status: 2, Quota: poorQuota}},
			tokens: []upstream.TokenRow{
				{ID: 11, Name: "tk-live", Username: "alice", Status: 1, RemainQuota: poorQuota},
				{ID: 12, Name: "tk-disabled", Username: "alice", Status: 2, RemainQuota: poorQuota},
				{ID: 13, Name: "tk-expired", Username: "bob", Status: 3, RemainQuota: poorQuota},
				{ID: 14, Name: "tk-exhausted", Username: "bob", Status: 4, RemainQuota: 0},
			}}},
		[]station.Station{{ID: "cn", Name: "中国站"}})

	_, body := doJSON(t, f.h.Overview, http.MethodGet, "/api/overview", "")
	names := map[string]bool{}
	for _, raw := range body["items"].([]any) {
		names[raw.(map[string]any)["name"].(string)] = true
	}
	assert.False(t, names["tk-disabled"], "禁用令牌不应出现在列表")
	assert.True(t, names["tk-live"], "启用令牌应保留")
	assert.True(t, names["tk-expired"], "已过期令牌仍需展示（要提醒运维延期）")
	assert.True(t, names["tk-exhausted"], "已耗尽令牌仍需展示（正是余额告警对象）")
	assert.True(t, names["banned-user"], "被禁用的用户仍需展示，可能仍需跟进欠费")

	sum := body["stations"].([]any)[0].(map[string]any)
	assert.Equal(t, float64(3), sum["token_count"], "汇总计数须与列表一致，排除禁用令牌")
}

func TestWatchSummaryReadsSavedResultsWithoutUpstream(t *testing.T) {
	t.Setenv("OPS_USERBALANCE_POLL_SEC", "300")
	f := newHandlerFixture(t, nil, []station.Station{{ID: "cn", Name: "中国站"}, {ID: "us", Name: "美国站"}})
	ctx := context.Background()
	now := time.Now().Unix()
	for _, watch := range []Watch{
		{StationID: "cn", Kind: KindUser, ObjectID: 1, Enabled: true, CreatedAt: now - 2000},
		{StationID: "cn", Kind: KindToken, ObjectID: 2, Enabled: true, CreatedAt: now - 2000},
		{StationID: "cn", Kind: KindUser, ObjectID: 3, Enabled: true, CreatedAt: now - 2000},
		{StationID: "cn", Kind: KindUser, ObjectID: 4, Enabled: false, CreatedAt: now - 2000},
		{StationID: "us", Kind: KindUser, ObjectID: 1, Enabled: true, CreatedAt: now - 2000},
	} {
		_, err := f.store.UpsertWatch(ctx, watch)
		require.NoError(t, err)
	}
	for _, check := range []CheckResult{
		{StationID: "cn", Kind: KindUser, ObjectID: 1, State: stateBelow, CheckedAt: now - 10},
		{StationID: "cn", Kind: KindToken, ObjectID: 2, State: stateOK, CheckedAt: now - 1000},
		{StationID: "cn", Kind: KindUser, ObjectID: 4, State: stateBelow, CheckedAt: now - 10},
	} {
		require.NoError(t, f.store.UpsertCheck(ctx, check))
	}
	require.NoError(t, f.store.UpsertAlertState(ctx, AlertState{
		StationID: "cn", Kind: KindToken, ObjectID: 2, AlertType: AlertTypeExpiry,
		FirstAt: now - 1000, LastAt: now - 1000, SentCount: 1, Detail: expirySoon,
	}))
	// UpsertWatch may set its own creation time; read the actual values and use checks
	// after creation in the freshness test below.
	watches, err := f.store.ListWatches(ctx, "cn")
	require.NoError(t, err)
	for _, watch := range watches {
		if watch.ObjectID == 1 || watch.ObjectID == 2 {
			checkedAt := now - 10
			if watch.ObjectID == 2 {
				checkedAt = now - 1000
			}
			// Preserve the historical watch's creation time explicitly in the fixture.
			_, err := f.store.db.ExecContext(ctx, "UPDATE ub_watch SET created_at=? WHERE id=?", now-2000, watch.ID)
			require.NoError(t, err)
			require.Greater(t, checkedAt, now-2000)
		}
	}
	code, body := doJSON(t, f.h.WatchSummary, http.MethodGet, "/api/watch-summary?station=cn", "")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "enabled_watches", body["scope"])
	rows := body["stations"].([]any)
	require.Len(t, rows, 1)
	row := rows[0].(map[string]any)
	assert.Equal(t, float64(2), row["watched_users"])
	assert.Equal(t, float64(1), row["watched_tokens"])
	assert.Equal(t, float64(1), row["below_count"])
	assert.Equal(t, float64(1), row["expiry_count"])
	assert.Equal(t, float64(1), row["unchecked_count"])
	assert.Equal(t, float64(1), row["stale_count"])
	assert.Equal(t, float64(now-10), row["latest_checked_at"])
	code, _ = doJSON(t, f.h.WatchSummary, http.MethodGet, "/api/watch-summary?station=ghost", "")
	require.Equal(t, http.StatusBadRequest, code)
}
