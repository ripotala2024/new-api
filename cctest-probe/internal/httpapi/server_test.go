package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/catalog"
	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/manualimg"
	"github.com/QuantumNous/new-api/cctest-probe/internal/scheduler"
	"github.com/QuantumNous/new-api/cctest-probe/internal/settings"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// fakeTrigger 记录手工触发调用，替代真实调度器。
type fakeTrigger struct {
	calls      []string
	err        error
	allErr     error
	batchState scheduler.BatchStatus
}

func (f *fakeTrigger) TriggerManual(ctx context.Context, tierID, model, depth string) error {
	f.calls = append(f.calls, tierID+"|"+model+"|"+depth)
	return f.err
}

func (f *fakeTrigger) StartBatch(depth, scopeID string) (scheduler.BatchStatus, error) {
	f.calls = append(f.calls, "ALL|"+depth+"|"+scopeID)
	if f.allErr != nil {
		return scheduler.BatchStatus{}, f.allErr
	}
	return scheduler.BatchStatus{ID: 1, Running: true, Total: 2, Queued: 2}, nil
}
func (f *fakeTrigger) BatchStatus() scheduler.BatchStatus {
	if f.batchState.ID != 0 {
		return f.batchState
	}
	return scheduler.BatchStatus{ID: 1, Running: true, Total: 2, Queued: 1, Active: 1}
}

type serverFixture struct {
	handler      http.Handler
	store        *store.Store
	trigger      *fakeTrigger
	availTrigger *fakeAvailTrigger
	catalog      *fakeCatalog
	auth         *Auth
	live         *settings.Live
	// images 指向测试专属的临时目录。人工实测的测试要直接往里塞文件，
	// 以及在「文件缺失」场景里把它删掉。
	images *manualimg.Store
}

func newServerFixture(t *testing.T, tweaks ...func(*config.Config)) *serverFixture {
	t.Helper()

	st, err := store.Open(filepath.Join(t.TempDir(), "probe.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	cfg := &config.Config{
		TargetURL: "https://api.example.com",
		CCTest:    config.CCTestConfig{APIKey: "cct-secret-key-value", BaseURL: "https://cctest.ai"},
		Schedule: config.ScheduleConfig{
			Deep:        config.RhythmConfig{Cron: "0 */4 * * *", Enabled: true},
			Concurrency: 2,
		},
		DefaultModels: []string{"claude-opus-5-5", "gpt-6.1-sol"},
		Availability: config.AvailabilityConfig{
			BaseURL:      "https://zyapi.example.com",
			Enabled:      true,
			Cron:         "*/5 * * * *",
			ProbeTimeout: 30 * time.Second,
			Concurrency:  4,
			// tier1 刻意配两个分组且共享 claude-opus-5-5：分组隔离是这次
			// 改造的核心，fixture 必须能表达它。
			Groups: []config.Group{
				{ID: "tier1-g1", Tier: "tier1", Name: "1-Claude专属1-AWS直连",
					SK: "sk-avail-g1-secret", Models: []string{"claude-opus-5-5", "gpt-6.1-sol"}},
				{ID: "tier1-g2", Tier: "tier1", Name: "1-Claude专属1-Anthropic直连",
					SK: "sk-avail-g2-secret", Models: []string{"claude-opus-5-5"}},
				{ID: "tier2-g1", Tier: "tier2", Name: "1-Claude专属2-CC专用",
					SK: "sk-avail-g3-secret", ClientProfile: config.ClientProfileClaudeCode,
					Models: []string{"gpt-6.1-sol"}},
			},
		},
		// 质量侧两个档位都**不配** Models，走 DefaultModels 回落——
		// 这是原 fixture 的形状，多条既有测试依赖它（"档位应列出全部配置
		// 模型"断言每档 2 个）。可用性清单改挂分组后，质量侧不该受影响。
		Tiers: []config.Tier{
			{ID: "tier1", Name: "1 档", SK: "sk-tier1-secret-value"},
			{ID: "tier2", Name: "2 档", SK: "sk-tier2-secret-value"},
		},
		Public: config.PublicConfig{Enabled: true, RetentionDays: 90},
	}

	for _, tweak := range tweaks {
		tweak(cfg)
	}
	logger := slog.New(slog.DiscardHandler)
	live, err := settings.New(context.Background(), cfg, st, logger)
	require.NoError(t, err)

	trigger := &fakeTrigger{}
	availTrigger := &fakeAvailTrigger{}
	cat := &fakeCatalog{}
	auth := NewAuth(testPassword, logger)
	images := manualimg.New(filepath.Join(t.TempDir(), "manual-tests"))
	h := NewServer(live, st, trigger, availTrigger, cat, auth, images, logger)

	return &serverFixture{handler: h, store: st, trigger: trigger,
		availTrigger: availTrigger, catalog: cat, auth: auth, live: live,
		images: images}
}

// fakeCatalog 替掉真实的 /v1/models 拉取。
//
// 不走网络：这个端点值得测的是"失败也回 200"与鉴权，而不是 HTTP 客户端
// （那些在 internal/catalog 里测过了）。
type fakeCatalog struct {
	result      []catalog.TierModels
	groupResult []catalog.TierModels
	gotIDs      []string
}

func (f *fakeCatalog) Fetch(_ context.Context, tiers []config.Tier) []catalog.TierModels {
	f.gotIDs = nil
	for _, t := range tiers {
		f.gotIDs = append(f.gotIDs, t.ID)
	}
	return f.result
}

func (f *fakeCatalog) FetchGroups(_ context.Context, groups []config.Group) []catalog.TierModels {
	f.gotIDs = nil
	for _, g := range groups {
		f.gotIDs = append(f.gotIDs, g.ID)
	}
	return f.groupResult
}

// fakeAvailTrigger 记录可用性手工触发调用。
type fakeAvailTrigger struct {
	combos    []string
	comboErr  error
	allCalled bool
	allErr    error
}

func (f *fakeAvailTrigger) ProbeCombo(ctx context.Context, tierID, groupID, model string, at int64) error {
	f.combos = append(f.combos, store.ComboKey(tierID, groupID, model))
	return f.comboErr
}

func (f *fakeAvailTrigger) ProbeAll(ctx context.Context, at int64) error {
	f.allCalled = true
	return f.allErr
}

// disableAvailability 把可用性总开关关掉，模拟运维在配置页上的操作。
func (f *serverFixture) disableAvailability() error {
	enabled := false
	_, err := f.live.Save(context.Background(),
		&config.Override{AvailEnabled: &enabled}, "test: disable availability")
	return err
}

// seedCompletedRun 插入一条带全部敏感字段的完成记录。
func seedCompletedRun(t *testing.T, s *store.Store, tier, model, depth string, startedAt int64) int64 {
	t.Helper()
	ctx := context.Background()
	id, err := s.CreateRun(ctx, &store.Run{
		TierID: tier, Model: model, Depth: depth,
		Provider: "claude", Status: store.StatusPending, StartedAt: startedAt,
	})
	require.NoError(t, err)

	_, err = s.DB().ExecContext(ctx, `UPDATE probe_runs SET
		 status=?, mode=?, verdict_key=?, total_score=?, latency_ms=?,
		 response_model=?, stream_channel=?, scores_json=?, token_audit_json=?,
		 attribution_json=?, raw_json=?, finished_at=? WHERE id=?`,
		store.StatusDone, "full", "official_flawed", 82, 3400,
		"claude-opus-5-5", "anthropic",
		`{"signature_proto":4,"tag_check":10}`,
		`{"overallRatio":1.84,"totalCost":0.85}`,
		`{"prediction":"claude-sonnet-4-6","probability":61}`,
		`{"apiKey":"sk-leaked-in-raw-payload"}`,
		startedAt+10, id)
	require.NoError(t, err)
	return id
}

func (f *serverFixture) do(t *testing.T, method, target string, body string, asAdmin bool) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, r)
	req.RemoteAddr = "1.2.3.4:5555"
	if asAdmin {
		rec := httptest.NewRecorder()
		f.auth.Login(rec, loginRequest(testPassword, "1.2.3.4:5555"))
		for _, c := range rec.Result().Cookies() {
			req.AddCookie(c)
		}
	}
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func TestAdminOnlyEndpointsReturn401(t *testing.T) {
	f := newServerFixture(t)
	id := seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, 1000)

	cases := []struct {
		method, target, body string
	}{
		{http.MethodGet, "/api/history", ""},
		{http.MethodGet, "/api/runs/" + itoa(id) + "/raw", ""},
		{http.MethodPost, "/api/probe", `{"tier":"tier1","model":"claude-opus-5-5","depth":"deep"}`},
		{http.MethodPost, "/api/probe-all", ""},
	}

	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			rec := f.do(t, tc.method, tc.target, tc.body, false)
			assert.Equal(t, http.StatusUnauthorized, rec.Code)
			body := rec.Body.String()
			assert.NotContains(t, body, "signature_proto", "401 响应不该带业务数据")
			assert.NotContains(t, body, "overallRatio")
		})
	}
	assert.Empty(t, f.trigger.calls, "未鉴权不该触发检测")
}

func TestHealthz_NoAuthAndChecksDB(t *testing.T) {
	// k8s 探针要用这个端点，三条硬要求：
	//   1. 免鉴权——探针不带 cookie
	//   2. 真查一次库——只回 200 而不碰依赖的探针，在库损坏时仍报健康
	//   3. 不泄漏任何配置
	f := newServerFixture(t)

	rec := f.do(t, http.MethodGet, "/api/healthz", "", false)
	require.Equal(t, http.StatusOK, rec.Code)

	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "ok", body["status"])

	text := rec.Body.String()
	for _, needle := range []string{"cct-", "sk-", "api.example.com"} {
		assert.NotContains(t, text, needle, "健康检查不得泄漏 %q", needle)
	}
}

func TestHealthz_FailsWhenStoreClosed(t *testing.T) {
	// 库不可用时必须报 503，否则 k8s 会把一个读不了数据的 Pod 留在
	// Service 后面继续接流量。
	f := newServerFixture(t)
	require.NoError(t, f.store.Close())

	rec := f.do(t, http.MethodGet, "/api/healthz", "", false)
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

func TestAllRunReturningEndpointsSanitize(t *testing.T) {
	// Review Focus #1 的端点级守卫：将来新增端点若忘记过 sanitize，这里会红。
	f := newServerFixture(t)
	seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, 1000)

	targets := []string{
		"/api/overview",
		"/api/detail?tier=tier1&model=claude-opus-5-5",
		"/api/runs?tier=tier1&model=claude-opus-5-5",
		"/api/config",
	}
	// scores 刻意不在禁列：维度得分是公开面解释分数的唯一依据。
	// 禁的是上游物证、错因原文与计费信息。
	forbidden := []string{
		"token_audit", "error_message",
		"response_model", "stream_channel", "non_stream_channel",
		"sk-", "cct-",
	}

	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			rec := f.do(t, http.MethodGet, target, "", false)
			require.Equal(t, http.StatusOK, rec.Code)
			body := rec.Body.String()
			for _, needle := range forbidden {
				assert.NotContains(t, body, needle,
					"未登录响应不得包含 %q", needle)
			}
		})
	}
}

func TestAdminSeesSensitiveFields(t *testing.T) {
	f := newServerFixture(t)
	seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, 1000)

	rec := f.do(t, http.MethodGet, "/api/detail?tier=tier1&model=claude-opus-5-5", "", true)
	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "signature_proto", "管理员应当看到 11 维明细")
	assert.Contains(t, body, "overallRatio", "管理员应当看到 tokenAudit")
	assert.NotContains(t, body, "sk-leaked-in-raw-payload", "raw 不随 detail 下发")
}

func TestOverview_GroupsByTierPreservingConfigOrder(t *testing.T) {
	f := newServerFixture(t)
	seedCompletedRun(t, f.store, "tier2", "claude-opus-5-5", store.DepthShallow, 1000)
	seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthShallow, 2000)

	rec := f.do(t, http.MethodGet, "/api/overview", "", false)
	require.Equal(t, http.StatusOK, rec.Code)

	var out struct {
		Tiers []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Models []struct {
				Model  string   `json:"model"`
				Latest *RunView `json:"latest"`
			} `json:"models"`
		} `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	require.Len(t, out.Tiers, 2)
	assert.Equal(t, "tier1", out.Tiers[0].ID, "顺序按 probe.yaml 而非字典序或插入序")
	assert.Equal(t, "tier2", out.Tiers[1].ID)
	assert.Equal(t, "1 档", out.Tiers[0].Name)
}

func TestOverview_IncludesCombosWithoutData(t *testing.T) {
	// 从未检测过的组合也要出现，否则页面"少一行"，
	// 看不出是没测还是没配。
	f := newServerFixture(t)
	seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthShallow, 1000)

	rec := f.do(t, http.MethodGet, "/api/overview", "", false)
	require.Equal(t, http.StatusOK, rec.Code)

	var out struct {
		Tiers []struct {
			ID     string `json:"id"`
			Models []struct {
				Model  string   `json:"model"`
				Latest *RunView `json:"latest"`
			} `json:"models"`
		} `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))

	for _, tier := range out.Tiers {
		assert.Len(t, tier.Models, 2, "档位 %s 应当列出全部配置模型", tier.ID)
	}
	// tier1/gpt-6.1-sol 没有数据，latest 应为 null
	var found bool
	for _, m := range out.Tiers[0].Models {
		if m.Model == "gpt-6.1-sol" {
			found = true
			assert.Nil(t, m.Latest, "无数据组合的 latest 为 null")
		}
	}
	assert.True(t, found)
}

func TestDetail_SeparatesShallowAndDeepTrends(t *testing.T) {
	// 守 Global Constraints：两种深度的 total 不可比，必须分开下发。
	f := newServerFixture(t)
	seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthShallow, 1000)
	seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthShallow, 2000)
	seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, 1500)

	rec := f.do(t, http.MethodGet, "/api/detail?tier=tier1&model=claude-opus-5-5", "", false)
	require.Equal(t, http.StatusOK, rec.Code)

	var out struct {
		ShallowTrend []RunView `json:"shallow_trend"`
		DeepTrend    []RunView `json:"deep_trend"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	assert.Len(t, out.ShallowTrend, 2)
	assert.Len(t, out.DeepTrend, 1)
	for _, r := range out.ShallowTrend {
		assert.Equal(t, store.DepthShallow, r.Depth)
	}
}

func TestDetail_RejectsUnconfiguredCombo(t *testing.T) {
	f := newServerFixture(t)
	rec := f.do(t, http.MethodGet, "/api/detail?tier=nope&model=claude-opus-5-5", "", false)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestProbe_ManualTriggerRequiresAdmin(t *testing.T) {
	f := newServerFixture(t)
	body := `{"tier":"tier1","model":"claude-opus-5-5","depth":"deep"}`

	rec := f.do(t, http.MethodPost, "/api/probe", body, false)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Empty(t, f.trigger.calls)

	rec = f.do(t, http.MethodPost, "/api/probe", body, true)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, []string{"tier1|claude-opus-5-5|deep"}, f.trigger.calls)
}

// 不传 depth 时按深测处理：前端单卡触发只发 tier+model。
func TestProbe_DefaultsToDeep(t *testing.T) {
	f := newServerFixture(t)
	rec := f.do(t, http.MethodPost, "/api/probe",
		`{"tier":"tier1","model":"claude-opus-5-5"}`, true)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, []string{"tier1|claude-opus-5-5|deep"}, f.trigger.calls)
}

// 浅测已停用，显式请求要被拒而不是静默跑成深测——
// 否则调用方会以为自己花的是浅测的钱。
func TestProbe_RejectsShallow(t *testing.T) {
	f := newServerFixture(t)
	rec := f.do(t, http.MethodPost, "/api/probe",
		`{"tier":"tier1","model":"claude-opus-5-5","depth":"shallow"}`, true)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Empty(t, f.trigger.calls)
}

func TestProbe_RejectsUnknownTierOrModel(t *testing.T) {
	// 不校验就等于把我们的 sk 和 credit 变成公开检测服务。
	f := newServerFixture(t)
	cases := []string{
		`{"tier":"nope","model":"claude-opus-5-5","depth":"deep"}`,
		`{"tier":"tier1","model":"not-configured","depth":"deep"}`,
		`{"tier":"tier1","model":"claude-opus-5-5","depth":"weird"}`,
		`{"tier":"","model":"","depth":""}`,
	}
	for _, body := range cases {
		rec := f.do(t, http.MethodPost, "/api/probe", body, true)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "body=%s", body)
	}
	assert.Empty(t, f.trigger.calls)
}

func TestProbeAll_RequiresAdminAndReturnsAccepted(t *testing.T) {
	f := newServerFixture(t)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		rec := f.do(t, method, "/api/probe-all", "", false)
		require.Equal(t, http.StatusUnauthorized, rec.Code)
	}
	assert.Empty(t, f.trigger.calls)
	rec := f.do(t, http.MethodPost, "/api/probe-all", "", true)
	require.Equal(t, http.StatusAccepted, rec.Code)
	assert.Equal(t, []string{"ALL|deep|"}, f.trigger.calls)
	var got scheduler.BatchStatus
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.True(t, got.Running)
	assert.Equal(t, 2, got.Total)
	assert.Equal(t, 2, got.Queued)
}

// scope 参数必须原样透给调度器：看板上的批量检测只测当前 Tab，
// 丢掉它就变成全站一轮，多烧掉运维没打算付的 credit。
func TestProbeAll_PassesScopeThrough(t *testing.T) {
	f := newServerFixture(t)

	rec := f.do(t, http.MethodPost, "/api/probe-all?scope=tier1-g1", "", true)
	require.Equal(t, http.StatusAccepted, rec.Code)
	assert.Equal(t, []string{"ALL|deep|tier1-g1"}, f.trigger.calls)
}

func TestProbeAllStatusReportsProgressAndPartialFailures(t *testing.T) {
	f := newServerFixture(t)
	f.trigger.batchState = scheduler.BatchStatus{ID: 7, Total: 2, Completed: 2, Failed: 1, Jobs: []scheduler.BatchJob{
		{TierID: "tier1", Model: "claude-opus-5-5", State: "done"},
		{TierID: "tier1", Model: "gpt-6.1-sol", State: "failed"},
	}}
	rec := f.do(t, http.MethodGet, "/api/probe-all", "", true)
	require.Equal(t, http.StatusOK, rec.Code)
	var got scheduler.BatchStatus
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	assert.False(t, got.Running)
	assert.Equal(t, 2, got.Completed)
	assert.Equal(t, 1, got.Failed)
	require.Len(t, got.Jobs, 2)
	assert.Equal(t, "failed", got.Jobs[1].State)
	assert.Empty(t, f.trigger.calls, "status polling must never submit checks")
}

// "上一轮还在跑"要回 409 而不是 400：前端据此提示等待，
// 400 会被当成参数错误，运维看到的提示就对不上了。
func TestProbeAll_BatchRunningReturns409(t *testing.T) {
	f := newServerFixture(t)
	f.trigger.allErr = scheduler.ErrBatchRunning

	rec := f.do(t, http.MethodPost, "/api/probe-all", "", true)
	require.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "尚未完成")
}

func TestConfig_NeverExposesSK(t *testing.T) {
	f := newServerFixture(t)
	for _, asAdmin := range []bool{false, true} {
		rec := f.do(t, http.MethodGet, "/api/config", "", asAdmin)
		require.Equal(t, http.StatusOK, rec.Code)
		body := rec.Body.String()
		assert.NotContains(t, body, "sk-tier1-secret-value")
		assert.NotContains(t, body, "cct-secret-key-value")
		assert.NotContains(t, body, "\"sk\"")
		// 档位与模型清单本身要给，前端靠它渲染骨架
		assert.Contains(t, body, "tier1")
		assert.Contains(t, body, "claude-opus-5-5")
	}
}

func TestSession_ReportsAdminState(t *testing.T) {
	f := newServerFixture(t)

	rec := f.do(t, http.MethodGet, "/api/session", "", false)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "false")

	rec = f.do(t, http.MethodGet, "/api/session", "", true)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "true")
}

func TestRunsRaw_AdminGetsOriginalPayload(t *testing.T) {
	f := newServerFixture(t)
	id := seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, 1000)

	rec := f.do(t, http.MethodGet, "/api/runs/"+itoa(id)+"/raw", "", true)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "sk-leaked-in-raw-payload",
		"raw 端点就是给管理员看原文的，这里不脱敏是有意的")
}

func TestHistory_AdminSeesCrossTierRuns(t *testing.T) {
	f := newServerFixture(t)
	seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthShallow, 1000)
	seedCompletedRun(t, f.store, "tier2", "gpt-6.1-sol", store.DepthDeep, 2000)

	rec := f.do(t, http.MethodGet, "/api/history", "", true)
	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "tier1")
	assert.Contains(t, body, "tier2")
}

func TestUnknownAPIPathReturns404(t *testing.T) {
	f := newServerFixture(t)
	rec := f.do(t, http.MethodGet, "/api/nonexistent", "", true)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
