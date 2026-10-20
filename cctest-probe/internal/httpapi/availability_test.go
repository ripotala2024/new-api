package httpapi

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// seedProbe 插入一条探针记录。
func seedProbe(t *testing.T, s *store.Store, tier, model, outcome string, at int64) int64 {
	t.Helper()
	id, err := s.InsertProbe(context.Background(), &store.Probe{
		TierID: tier, Model: model, Provider: "codex",
		Outcome: outcome, HTTPStatus: 503, LatencyMs: 1200,
		ErrorMessage: "upstream rejected with sk-leaked-abcdef123",
		Source:       store.ProbeSourceScheduled, ProbedAt: at,
	})
	require.NoError(t, err)
	return id
}

func seedProbeState(t *testing.T, s *store.Store, tier, model, status string, fails int, at int64) {
	t.Helper()
	require.NoError(t, s.UpsertProbeState(context.Background(), &store.ProbeState{
		TierID: tier, Model: model, Status: status,
		ConsecutiveFails: fails, ChangedAt: at, UpdatedAt: at,
	}))
}

func TestSanitizeProbe_HidesAdminFieldsFromPublic(t *testing.T) {
	// 未登录时敏感字段的键要**整个消失**，而不是置零值。
	// 置零值的话前端拿到 http_status=0 会渲染出来，而"0"会被当成一个状态码。
	p := store.Probe{
		TierID: "tier1", Model: "gpt-6.1-sol", Provider: "codex",
		Outcome: store.OutcomeHTTPError, HTTPStatus: 503, LatencyMs: 1200,
		ErrorMessage: "no available channel", Source: store.ProbeSourceManual,
		ProbedAt: 1000,
	}

	raw, err := json.Marshal(SanitizeProbe(p, false))
	require.NoError(t, err)
	var keys map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &keys))

	for _, k := range []string{"http_status", "error_message", "provider", "source"} {
		assert.NotContains(t, keys, k, "未登录不该看到 %s", k)
	}
	// 公开面能看到的：组合、结果归类、延迟、时刻。
	assert.Contains(t, keys, "outcome")
	assert.Contains(t, keys, "latency_ms")
	assert.Contains(t, keys, "probed_at")
}

func TestSanitizeProbe_AdminSeesEverything(t *testing.T) {
	p := store.Probe{
		TierID: "tier1", Model: "gpt-6.1-sol", Provider: "codex",
		Outcome: store.OutcomeHTTPError, HTTPStatus: 503,
		ErrorMessage: "no available channel", Source: store.ProbeSourceManual,
		ProbedAt: 1000,
	}
	v := SanitizeProbe(p, true)
	require.NotNil(t, v.HTTPStatus)
	assert.Equal(t, 503, *v.HTTPStatus)
	require.NotNil(t, v.ErrorMessage)
	assert.Equal(t, "no available channel", *v.ErrorMessage)
	assert.Equal(t, "codex", v.Provider)
	assert.Equal(t, store.ProbeSourceManual, v.Source)
}

func TestSanitizeProbe_PublicOutcomeMerging(t *testing.T) {
	// 公开面只给三类。细分类型本身在泄漏架构信息：bad_response 告诉外人
	// 我们前面有个会改写响应的中间层，transport_error 暴露网络拓扑特征。
	cases := map[string]string{
		store.OutcomeOK:             ProbeClassOK,
		store.OutcomeHTTPError:      ProbeClassFailed,
		store.OutcomeBadResponse:    ProbeClassFailed,
		store.OutcomeTransportError: ProbeClassNoData,
	}
	for internal, public := range cases {
		v := SanitizeProbe(store.Probe{Outcome: internal}, false)
		assert.Equal(t, public, v.Outcome, "internal=%s", internal)
	}
}

func TestSanitizeProbe_TransportErrorIsNoDataNotFailed(t *testing.T) {
	// 单拎出来：transport_error 可能是我们自己的网络问题。
	// 对公开面报 failed 等于凭空指控自己的服务挂了。
	v := SanitizeProbe(store.Probe{Outcome: store.OutcomeTransportError}, false)
	assert.Equal(t, ProbeClassNoData, v.Outcome)
	assert.NotEqual(t, ProbeClassFailed, v.Outcome)
}

func TestSanitizeProbe_AdminKeepsRawOutcome(t *testing.T) {
	// 管理员要看到四态原值，否则排障时分不出"连不上"与"回了 503"。
	v := SanitizeProbe(store.Probe{Outcome: store.OutcomeTransportError}, true)
	assert.Equal(t, store.OutcomeTransportError, v.Outcome)
}

func TestSanitizeProbe_RedactsCredentialsForAdmin(t *testing.T) {
	// 即便是管理员也不该在页面上看到凭据。
	v := SanitizeProbe(store.Probe{
		Outcome:      store.OutcomeHTTPError,
		ErrorMessage: "rejected key sk-leaked-abcdef123456 by upstream",
	}, true)
	require.NotNil(t, v.ErrorMessage)
	assert.NotContains(t, *v.ErrorMessage, "sk-leaked-abcdef123456")
	assert.Contains(t, *v.ErrorMessage, "[已脱敏]")
}

func TestAvailabilityOverview_SkeletonIncludesNeverProbedCombos(t *testing.T) {
	// 以配置为骨架：从未探测过的组合也要出现。否则页面上"少一行"，
	// 看不出是没探还是没配。
	f := newServerFixture(t)
	rec := f.do(t, "GET", "/api/availability", "", false)
	require.Equal(t, 200, rec.Code)

	var resp struct {
		Enabled bool `json:"enabled"`
		Tiers   []struct {
			ID     string `json:"id"`
			Models []struct {
				Model  string          `json:"model"`
				Status string          `json:"status"`
				Latest json.RawMessage `json:"latest"`
				Uptime *float64        `json:"uptime_percent"`
			} `json:"models"`
		} `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))

	require.NotEmpty(t, resp.Tiers)
	found := false
	for _, tr := range resp.Tiers {
		for _, m := range tr.Models {
			found = true
			assert.Equal(t, store.StatusUnknown, m.Status, "没探过的组合是 unknown 而非 down")
			assert.Nil(t, m.Uptime, "没样本时可用率为 null，不是 0")
		}
	}
	assert.True(t, found, "骨架里应有组合")
}

func TestAvailabilityOverview_UnknownIsNotDown(t *testing.T) {
	// 这条是反目标的直接防线：服务刚部署、某档刚加模型、清理任务刚把老
	// 数据删光，都会产生 unknown。标成 down 就是凭空抹黑自己。
	f := newServerFixture(t)
	rec := f.do(t, "GET", "/api/availability", "", false)
	require.Equal(t, 200, rec.Code)
	assert.NotContains(t, rec.Body.String(), `"status":"down"`)
}

func TestAvailabilityOverview_ReportsStateAndUptime(t *testing.T) {
	f := newServerFixture(t)
	// 可用率按 24 小时窗口统计，故样本时刻要落在窗口内。
	now := time.Now().Unix()
	seedProbe(t, f.store, "tier1", "claude-opus-5-5", store.OutcomeOK, now-600)
	seedProbe(t, f.store, "tier1", "claude-opus-5-5", store.OutcomeHTTPError, now-300)
	seedProbeState(t, f.store, "tier1", "claude-opus-5-5", store.StatusDown, 2, now-300)

	rec := f.do(t, "GET", "/api/availability", "", true)
	require.Equal(t, 200, rec.Code)

	var resp struct {
		Tiers []struct {
			ID     string `json:"id"`
			Models []struct {
				Model            string   `json:"model"`
				Status           string   `json:"status"`
				ConsecutiveFails int      `json:"consecutive_fails"`
				Uptime           *float64 `json:"uptime_percent"`
			} `json:"models"`
		} `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))

	var got bool
	for _, tr := range resp.Tiers {
		for _, m := range tr.Models {
			if tr.ID == "tier1" && m.Model == "claude-opus-5-5" {
				got = true
				assert.Equal(t, store.StatusDown, m.Status)
				assert.Equal(t, 2, m.ConsecutiveFails)
				require.NotNil(t, m.Uptime)
				assert.InDelta(t, 50.0, *m.Uptime, 0.001, "2 条样本 1 条成功")
			}
		}
	}
	require.True(t, got, "应能找到被 seed 的组合")
}

func TestAvailabilityOverview_NextProbeExposed(t *testing.T) {
	// 节奏一旦可在页面上改，就有"被改成永不触发"或"被关掉"的可能，
	// 而挂着一个停止更新的绿灯是最坏的失效模式。
	f := newServerFixture(t)
	rec := f.do(t, "GET", "/api/availability", "", false)
	require.Equal(t, 200, rec.Code)
	assert.Contains(t, rec.Body.String(), "next_probe")
}

func TestAvailabilityProbes_RejectsUnconfiguredCombo(t *testing.T) {
	// 不校验就等于一个可以枚举我们配置的公开接口。
	f := newServerFixture(t)
	rec := f.do(t, "GET", "/api/availability/probes?tier=tier1&model=gpt-not-configured", "", false)
	assert.Equal(t, 404, rec.Code)
}

func TestAvailabilityProbes_PublicGetsSanitizedList(t *testing.T) {
	f := newServerFixture(t)
	seedProbe(t, f.store, "tier1", "claude-opus-5-5", store.OutcomeHTTPError, 1000)

	rec := f.do(t, "GET", "/api/availability/probes?tier=tier1&model=claude-opus-5-5", "", false)
	require.Equal(t, 200, rec.Code)
	// 错因与状态码不下发，凭据更不可能泄漏。
	assert.NotContains(t, rec.Body.String(), "error_message")
	assert.NotContains(t, rec.Body.String(), "sk-leaked")
	assert.NotContains(t, rec.Body.String(), "http_status")
}

func TestAvailabilityProbes_AdminSeesErrorMessage(t *testing.T) {
	f := newServerFixture(t)
	seedProbe(t, f.store, "tier1", "claude-opus-5-5", store.OutcomeHTTPError, 1000)

	rec := f.do(t, "GET", "/api/availability/probes?tier=tier1&model=claude-opus-5-5", "", true)
	require.Equal(t, 200, rec.Code)
	assert.Contains(t, rec.Body.String(), "error_message")
	// 但凭据仍被抹掉。
	assert.NotContains(t, rec.Body.String(), "sk-leaked-abcdef123")
	assert.Contains(t, rec.Body.String(), "[已脱敏]")
}

func TestTriggerAvailProbe_RequiresAdmin(t *testing.T) {
	f := newServerFixture(t)
	rec := f.do(t, "POST", "/api/availability/probe",
		`{"tier":"tier1","model":"claude-opus-5-5"}`, false)
	assert.Equal(t, 401, rec.Code)
}

func TestTriggerAvailProbe_CallsScheduler(t *testing.T) {
	f := newServerFixture(t)
	rec := f.do(t, "POST", "/api/availability/probe",
		`{"tier":"tier1","model":"claude-opus-5-5"}`, true)
	require.Equal(t, 200, rec.Code)
	assert.Equal(t, []string{"tier1|claude-opus-5-5"}, f.availTrigger.combos)
}

func TestTriggerAvailProbe_PropagatesSchedulerRejection(t *testing.T) {
	// 调度器按可用性清单校验组合，拒绝时要回 400 而非 500——
	// 那是请求有问题，不是服务故障。
	f := newServerFixture(t)
	f.availTrigger.comboErr = assert.AnError
	rec := f.do(t, "POST", "/api/availability/probe",
		`{"tier":"tier1","model":"claude-opus-5-5"}`, true)
	assert.Equal(t, 400, rec.Code)
}

func TestTriggerAvailProbe_RejectsMalformedBody(t *testing.T) {
	f := newServerFixture(t)
	rec := f.do(t, "POST", "/api/availability/probe", `{`, true)
	assert.Equal(t, 400, rec.Code)
}

func TestTriggerAvailProbeAll_RequiresAdmin(t *testing.T) {
	f := newServerFixture(t)
	rec := f.do(t, "POST", "/api/availability/probe-all", "", false)
	assert.Equal(t, 401, rec.Code)
}

func TestTriggerAvailProbeAll_CallsScheduler(t *testing.T) {
	f := newServerFixture(t)
	rec := f.do(t, "POST", "/api/availability/probe-all", "", true)
	require.Equal(t, 200, rec.Code)
	assert.True(t, f.availTrigger.allCalled)
}

func TestAvailabilityOverview_DisabledStillReturnsSkeleton(t *testing.T) {
	// 总开关关掉后端点仍要可用，返回 enabled=false 的骨架而非 500。
	// 页面据此显示"已停用"，而不是一个加载失败。
	f := newServerFixture(t)
	require.NoError(t, f.disableAvailability())

	rec := f.do(t, "GET", "/api/availability", "", false)
	require.Equal(t, 200, rec.Code)

	var resp struct {
		Enabled bool `json:"enabled"`
		Tiers   []struct {
			Models []struct {
				NextProbe int64 `json:"next_probe"`
			} `json:"models"`
		} `json:"tiers"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.False(t, resp.Enabled)
	for _, tr := range resp.Tiers {
		for _, m := range tr.Models {
			assert.Zero(t, m.NextProbe, "停用时没有下次探测时刻")
		}
	}
}
