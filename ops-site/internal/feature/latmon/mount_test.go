package latmon

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// muxRouter 复刻外壳 server.muxRouter 的前缀拼接（method+" "+prefix+pattern），
// 用真 ServeMux 验证 Mount 出来的路由能被真实请求命中——handler 直调的单测
// 覆盖不到路由模式写错、前缀不匹配这类问题。
type muxRouter struct {
	mux    *http.ServeMux
	prefix string
}

func (r muxRouter) Handle(method, pattern string, h http.HandlerFunc) {
	r.mux.HandleFunc(method+" "+r.prefix+pattern, h)
}

// mountForTest 按外壳的方式挂载 feature，返回 mux 与 feature 本身。
func mountForTest(t *testing.T, deps shell.Deps) (*http.ServeMux, *Feature) {
	t.Helper()
	mux := http.NewServeMux()
	f := NewFeature()
	f.Mount(muxRouter{mux: mux, prefix: "/f/latmon"}, deps)
	return mux, f
}

// mountWithDB 挂载带本地库的完整 feature。
func mountWithDB(t *testing.T) *http.ServeMux {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))
	mux, _ := mountForTest(t, shell.Deps{
		LocalDB: func(string) *sql.DB { return db },
	})
	return mux
}

// TestMountRedirectsPageToApp 页面已迁移为 SPA 原生页（web/src/features/latmon）：
// 旧地址（书签）与钉钉延迟告警的「查看详情」链接（poll_job.go 拼的 /f/latmon/?event=<id>）
// 必须落到外壳中的同一页面，event 参数随 hash 带过去，由页面打开该事件的样本抽屉。
func TestMountRedirectsPageToApp(t *testing.T) {
	mux := mountWithDB(t)
	for _, tc := range []struct {
		target string
		want   string
	}{
		{"/f/latmon/", "/app/#%2Ff%2Flatmon%2F"},
		{"/f/latmon/?event=12", "/app/#%2Ff%2Flatmon%2F%3Fevent=12"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))
			require.Equal(t, http.StatusFound, rec.Code)
			assert.Equal(t, tc.want, rec.Header().Get("Location"))
		})
	}
}

// TestAPIRoutesAreReachable 每个 API 路由都能被真实请求命中并返回 200。
//
// 断言 200 而非「不是 404」：单事件与样本两条路由在空库上本来就会返回业务
// 404（事件不存在），那种断言分不出「路由没注册」和「路由通了但没数据」。
// 故先入一条真实事件，让所有路由都有数据可返回。
func TestAPIRoutesAreReachable(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))

	store := NewStore(db)
	eventID, _, err := store.IngestBreach(t.Context(), Breach{
		StationID: "main1", ChannelID: 7, ChannelName: "ch-7", ModelName: "gpt-4",
		ThresholdMs: 30000, RatioPct: 62, SampleTotal: 100, SampleHit: 62,
		Samples: []Sample{{
			StationID: "main1", SrcLogID: 1, CreatedAt: 1000,
			Username: "alice", ModelName: "gpt-4", ChannelID: 7, LatencyMs: 45000,
		}},
	}, 2000)
	require.NoError(t, err)
	require.Positive(t, eventID)

	mux, _ := mountForTest(t, shell.Deps{LocalDB: func(string) *sql.DB { return db }})
	for _, p := range []string{
		"/f/latmon/api/stations",
		"/f/latmon/api/config",
		"/f/latmon/api/overview",
		"/f/latmon/api/events",
		"/f/latmon/api/events/1",
		"/f/latmon/api/events/1/samples",
	} {
		t.Run(p, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
			assert.Equal(t, http.StatusOK, rec.Code, "响应体：%s", rec.Body.String())
		})
	}
}

// TestConfigRoundTripViaAPI 配置的 PUT → GET 走完整 HTTP 路径。
// 覆盖「页面能改规则」这条用户可见契约，包括 PUT 方法注册与校验拒绝非法值。
func TestConfigRoundTripViaAPI(t *testing.T) {
	mux := mountWithDB(t)

	body := `{"threshold_ms":45000,"ratio_pct":35,"window_sec":600,` +
		`"poll_sec":120,"min_samples":8,"retention_days":14,"operator":"bob"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/f/latmon/api/config", strings.NewReader(body))
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "响应体：%s", rec.Body.String())

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/latmon/api/config", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	got := rec.Body.String()
	assert.Contains(t, got, `"threshold_ms":45000`)
	assert.Contains(t, got, `"ratio_pct":35`)
	assert.Contains(t, got, `"min_samples":8`)
	assert.Contains(t, got, `"retention_days":14`)
	// Explicit zero must not be interpreted as a missing field.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/f/latmon/api/config",
		strings.NewReader(`{"threshold_ms":45000,"ratio_pct":35,"window_sec":600,"poll_sec":120,"min_samples":8,"retention_days":0}`)))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 非法占比必须被拒绝，不能落库。
	rec = httptest.NewRecorder()
	bad := `{"threshold_ms":45000,"ratio_pct":150,"window_sec":600,` +
		`"poll_sec":120,"min_samples":8}`
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut,
		"/f/latmon/api/config", strings.NewReader(bad)))
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

// TestMountDegradesWithoutLocalDB 本地库不可用时不 panic：旧地址照常进外壳，
// 接口回 503 与可读原因，由页面展示错误（而不是拿到外壳 HTML 报「不是 JSON」）。
func TestMountDegradesWithoutLocalDB(t *testing.T) {
	mux, _ := mountForTest(t, shell.Deps{LocalDB: func(string) *sql.DB { return nil }})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/latmon/", nil))
	require.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/app/#%2Ff%2Flatmon%2F", rec.Header().Get("Location"))

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/latmon/api/config", nil))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Contains(t, rec.Body.String(), "latmon local db unavailable")
}

// TestMountWithoutStationsHasNoJobs 无站点注册表时不注册判定任务，
// 且站点接口返回空数组（不 panic）。
func TestMountWithoutStationsHasRetentionJob(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))

	mux, f := mountForTest(t, shell.Deps{LocalDB: func(string) *sql.DB { return db }})
	require.Len(t, f.Jobs(), 1)
	assert.Equal(t, "latmon.retention", f.Jobs()[0].Name)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/latmon/api/stations", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "[]", "无注册表时应返回空数组")
}

// TestMountRegistersJobWithFixedTick 有上游与站点时注册任务，
// 且 Interval 用固定基准节拍（不是配置里的 poll_sec）。
//
// 这是有意的设计：调度器 Interval 在挂载时定死，而轮询周期是页面可配的，
// 真正的周期节流在 PollJob.Tick 内按配置做。若谁把 Interval 改成读配置，
// 页面改周期就会变成「必须重启才生效」，此断言会失败并提示原因。
func TestMountRegistersJobWithFixedTick(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))

	reg := station.New([]station.Station{{ID: "main1", IsMain: true}}, "")
	_, f := mountForTest(t, shell.Deps{
		LocalDB:  func(string) *sql.DB { return db },
		Stations: reg,
		Upstream: func(string) upstream.Upstream { return nil },
	})
	jobs := f.Jobs()
	require.Len(t, jobs, 2)
	assert.Equal(t, "latmon.retention", jobs[1].Name)
	assert.Equal(t, "latmon.poll", jobs[0].Name)
	assert.EqualValues(t, TickSec, int64(jobs[0].Interval.Seconds()),
		"Interval 必须是固定基准节拍；周期节流应在 Tick 内按配置做")
}

// TestOnlyMainStationsListed 站点接口只返回主站。
// 延迟观测的数据源就是主站，列出业务站会让人以为可以筛却永远筛不到数据。
func TestOnlyMainStationsListed(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, ApplyMigrations(db))

	reg := station.New([]station.Station{
		{ID: "main1", Name: "主站一", IsMain: true},
		{ID: "biz1", Name: "业务站一", IsMain: false},
	}, "")
	mux, _ := mountForTest(t, shell.Deps{
		LocalDB:  func(string) *sql.DB { return db },
		Stations: reg,
	})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/latmon/api/stations", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "main1")
	assert.NotContains(t, body, "biz1", "业务站不应出现在延迟预警的筛选列表里")
}
