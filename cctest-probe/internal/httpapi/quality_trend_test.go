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
	// Only the newest seven completed checks are returned, oldest first.
	var expected []int64
	for i := 0; i < 10; i++ {
		expected = append(expected, seedCompletedRun(t, f.store, "tier1", "claude-opus-5-5", store.DepthDeep, now-6*86400+int64(i)*3600))
	}
	failed, err := f.store.CreateRun(context.Background(), &store.Run{
		TierID: "tier1", Model: "claude-opus-5-5", Depth: store.DepthDeep, StartedAt: now - 30,
	})
	require.NoError(t, err)
	require.NoError(t, f.store.FailRun(context.Background(), failed, store.FailureTarget, "sk-private-error", now))
	expected = append(expected, failed)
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
		for _, excluded := range []int64{old, shallow, other, future, pending} {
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
