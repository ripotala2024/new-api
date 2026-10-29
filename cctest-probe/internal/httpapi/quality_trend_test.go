package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

func TestQualityTrendLatestSevenAndPublicDetails(t *testing.T) {
	f := newServerFixture(t)
	now := time.Now().Unix()
	old := seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, now-8*86400)
	shallow := seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthShallow, now-3600)
	other := seedCompletedRun(t, f.store, "tier2", "claude-opus-5-5", store.DepthDeep, now-3600)
	future := seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, now+86400)
	pending, err := f.store.CreateRun(context.Background(), &store.Run{
		TierID: "tier1", Model: "claude-opus-5-5", Depth: store.DepthDeep, StartedAt: now - 60,
	})
	require.NoError(t, err)
	// Invalid records must not occupy any of the seven scored history slots.
	var expected []int64
	for i := 0; i < 10; i++ {
		expected = append(expected, seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, now-6*86400+int64(i)*3600))
	}
	failed := seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, now-30)
	require.NoError(t, f.store.FailRun(context.Background(), failed, store.FailureTarget, "sk-private-error", now))
	running, err := f.store.CreateRun(context.Background(), &store.Run{
		TierID: "tier1", Model: "claude-opus-5-5", Depth: store.DepthDeep, Status: store.StatusRunning, StartedAt: now - 20,
	})
	require.NoError(t, err)
	// An actual zero is a valid result; a completed record with no score is not.
	zero := seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, now-10)
	_, err = f.store.DB().Exec("UPDATE probe_runs SET total_score=0 WHERE id=?", zero)
	require.NoError(t, err)
	expected = append(expected, zero)
	noScore := seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, now-5)
	_, err = f.store.DB().Exec("UPDATE probe_runs SET total_score=NULL WHERE id=?", noScore)
	require.NoError(t, err)
	for _, admin := range []bool{false, true} {
		rec := f.do(t, http.MethodGet, "/api/quality/trend?tier=tier1&model=claude-opus-5-5", "", admin)
		require.Equal(t, http.StatusOK, rec.Code)
		var response struct {
			From int64     `json:"from"`
			To   int64     `json:"to"`
			Runs []RunView `json:"runs"`
		}
		require.NoError(t, json.NewDecoder(bytes.NewReader(rec.Body.Bytes())).Decode(&response))
		assert.GreaterOrEqual(t, response.To, now)
		var ids []int64
		for _, run := range response.Runs {
			ids = append(ids, run.ID)
		}
		assert.Equal(t, expected[len(expected)-7:], ids)
		require.NotEmpty(t, response.Runs)
		require.NotNil(t, response.Runs[len(response.Runs)-1].TotalScore)
		assert.Zero(t, *response.Runs[len(response.Runs)-1].TotalScore)
		for _, excluded := range []int64{old, shallow, other, future, pending, failed, running, noScore} {
			assert.NotContains(t, ids, excluded)
		}
		assert.Contains(t, rec.Body.String(), `"scores"`)
		assert.NotContains(t, rec.Body.String(), "sk-private-error")
		assert.NotContains(t, rec.Body.String(), "sk-leaked-in-raw-payload")
		if !admin {
			assert.NotContains(t, rec.Body.String(), `"response_model"`)
			assert.NotContains(t, rec.Body.String(), `"token_audit"`)
			assert.NotContains(t, rec.Body.String(), `"error_message"`)
		}
	}
}

func TestQualityTrendVisibility(t *testing.T) {
	f := newServerFixture(t, func(cfg *config.Config) { cfg.Public.Enabled = false })
	path := "/api/quality/trend?tier=tier1&model=claude-opus-5-5"
	assert.Equal(t, http.StatusNotFound, f.do(t, http.MethodGet, path, "", false).Code)
	assert.Equal(t, http.StatusOK, f.do(t, http.MethodGet, path, "", true).Code)
	assert.Equal(t, http.StatusNotFound, f.do(t, http.MethodGet, "/api/quality/trend?tier=missing&model=claude-opus-5-5", "", true).Code)
}

func TestQualityTrendUsesCheckCountAndRespectsPublicRetention(t *testing.T) {
	f := newServerFixture(t, func(cfg *config.Config) { cfg.Public.RetentionDays = 1 })
	now := time.Now().Unix()
	older := seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, now-21*86400)
	latest := seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, now-3600)
	for _, admin := range []bool{false, true} {
		rec := f.do(t, http.MethodGet, "/api/quality/trend?tier=tier1&model=claude-opus-5-5", "", admin)
		require.Equal(t, http.StatusOK, rec.Code)
		var response struct {
			Runs []RunView `json:"runs"`
		}
		require.NoError(t, json.NewDecoder(rec.Body).Decode(&response))
		var ids []int64
		for _, run := range response.Runs {
			ids = append(ids, run.ID)
		}
		if admin {
			assert.Equal(t, []int64{older, latest}, ids)
		} else {
			assert.Equal(t, []int64{latest}, ids)
		}
	}
}

func TestOverviewKeepsLastScoredDeepResult(t *testing.T) {
	f := newServerFixture(t)
	now := time.Now().Unix()
	ctx := context.Background()
	seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, now-600)
	latest := seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, now-600)
	seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthShallow, now-400)
	failed := seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, now-300)
	require.NoError(t, f.store.FailRun(ctx, failed, store.FailureTarget, "upstream failed", now-290))
	noScore := seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, now-200)
	_, err := f.store.DB().Exec("UPDATE probe_runs SET total_score=NULL WHERE id=?", noScore)
	require.NoError(t, err)
	_, err = f.store.CreateRun(ctx, &store.Run{TierID: "tier1", Model: "claude-opus-5-5", Depth: store.DepthDeep, StartedAt: now - 100})
	require.NoError(t, err)
	failedOnly, err := f.store.CreateRun(ctx, &store.Run{TierID: "tier1", Model: "gpt-6.1-sol", Depth: store.DepthDeep, StartedAt: now - 50})
	require.NoError(t, err)
	require.NoError(t, f.store.FailRun(ctx, failedOnly, store.FailureTarget, "upstream failed", now-40))
	for _, admin := range []bool{false, true} {
		rec := f.do(t, http.MethodGet, "/api/overview", "", admin)
		require.Equal(t, http.StatusOK, rec.Code)
		var response struct {
			Tiers []tierView `json:"tiers"`
		}
		require.NoError(t, json.NewDecoder(rec.Body).Decode(&response))
		require.NotEmpty(t, response.Tiers)
		models := response.Tiers[0].Models
		require.Len(t, models, 2)
		require.NotNil(t, models[0].Latest)
		assert.Equal(t, latest, models[0].Latest.ID)
		assert.Equal(t, now-600, models[0].Latest.StartedAt)
		assert.Equal(t, store.StatusDone, models[0].Latest.Status)
		require.NotNil(t, models[0].Latest.TotalScore)
		assert.Equal(t, 82, *models[0].Latest.TotalScore)
		assert.Nil(t, models[1].Latest, "没有有效评分时显示无数据，不能用失败记录顶替")
	}
	history, err := f.store.RunsByCombo(ctx, "tier1", "claude-opus-5-5", 50, 0, 0)
	require.NoError(t, err)
	var ids []int64
	for _, run := range history {
		ids = append(ids, run.ID)
	}
	assert.Contains(t, ids, failed, "历史记录仍保留失败，供管理员排查")
}
