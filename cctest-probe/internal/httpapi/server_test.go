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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// fakeTrigger 记录手工触发调用，替代真实调度器。
type fakeTrigger struct {
	calls []string
	err   error
}

func (f *fakeTrigger) TriggerManual(ctx context.Context, tierID, model, depth string) error {
	f.calls = append(f.calls, tierID+"|"+model+"|"+depth)
	return f.err
}

type serverFixture struct {
	handler http.Handler
	store   *store.Store
	trigger *fakeTrigger
	auth    *Auth
}

func newServerFixture(t *testing.T) *serverFixture {
	t.Helper()

	st, err := store.Open(filepath.Join(t.TempDir(), "probe.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	cfg := &config.Config{
		TargetURL:     "https://api.example.com",
		CCTest:        config.CCTestConfig{APIKey: "cct-secret-key-value", BaseURL: "https://cctest.ai"},
		DefaultModels: []string{"claude-opus-5-5", "gpt-6.1-sol"},
		Tiers: []config.Tier{
			{ID: "tier1", Name: "1 档", SK: "sk-tier1-secret-value"},
			{ID: "tier2", Name: "2 档", SK: "sk-tier2-secret-value"},
		},
		Public: config.PublicConfig{Enabled: true, RetentionDays: 90},
	}

	trigger := &fakeTrigger{}
	auth := NewAuth(testPassword, slog.New(slog.DiscardHandler))
	h := NewServer(cfg, st, trigger, auth, slog.New(slog.DiscardHandler))

	return &serverFixture{handler: h, store: st, trigger: trigger, auth: auth}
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
		{http.MethodPost, "/api/probe", `{"tier":"tier1","model":"claude-opus-5-5","depth":"shallow"}`},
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
	forbidden := []string{
		"scores", "token_audit", "error_message",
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
	body := `{"tier":"tier1","model":"claude-opus-5-5","depth":"shallow"}`

	rec := f.do(t, http.MethodPost, "/api/probe", body, false)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Empty(t, f.trigger.calls)

	rec = f.do(t, http.MethodPost, "/api/probe", body, true)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, []string{"tier1|claude-opus-5-5|shallow"}, f.trigger.calls)
}

func TestProbe_RejectsUnknownTierOrModel(t *testing.T) {
	// 不校验就等于把我们的 sk 和 credit 变成公开检测服务。
	f := newServerFixture(t)
	cases := []string{
		`{"tier":"nope","model":"claude-opus-5-5","depth":"shallow"}`,
		`{"tier":"tier1","model":"not-configured","depth":"shallow"}`,
		`{"tier":"tier1","model":"claude-opus-5-5","depth":"weird"}`,
		`{"tier":"","model":"","depth":""}`,
	}
	for _, body := range cases {
		rec := f.do(t, http.MethodPost, "/api/probe", body, true)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "body=%s", body)
	}
	assert.Empty(t, f.trigger.calls)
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
