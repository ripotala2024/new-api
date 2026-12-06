package router

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUsageRecoveryRoutesRequireScopedAdminAccessToken(t *testing.T) {
	db, engine := newUsagePATRouteFixture(t)
	reader, _ := usageRoutePAT(t, 1, 0, "log:read")
	writer, _ := usageRoutePAT(t, 1, 0, "billing:write")
	ordinary, _ := usageRoutePAT(t, 2, 0, "log:read", "billing:write")
	rootReader, _ := usageRoutePAT(t, 3, 0, "log:read")
	unrelated, _ := usageRoutePAT(t, 1, 0, "profile:read")

	require.NoError(t, db.Create(&model.Token{Id: 1, UserId: 1, Key: "fixture-relay-token"}).Error)
	now := time.Now().Unix()
	entry := model.Log{UserId: 1, TokenId: 1, RequestId: "adjust-output", Type: model.LogTypeConsume,
		CompletionTokens: 8, Other: `{}`, CreatedAt: now}
	require.NoError(t, db.Create(&entry).Error)
	require.NoError(t, db.Create(&model.Log{RequestId: "failed-log", Type: model.LogTypeConsume, CreatedAt: now, UsageBackfillStatus: "failed"}).Error)

	const failedPath = "/api/log/usage_backfill/failed"
	const reconcilePath = "/api/log/usage_backfill/reconcile"
	const adjustPath = "/api/log/usage_adjustment"
	const adjustment = `{"request_id":"adjust-output","amount_usd":"0","input_tokens":1,"cache_tokens":0,"output_tokens":0}`

	for _, tc := range []struct {
		name, raw, uid, code string
		status int
	}{
		{"anonymous", "", "", "AUTH_UNAUTHORIZED", 401},
		{"ordinary role despite scopes", ordinary, "2", "AUTH_INSUFFICIENT_PRIVILEGE", 403},
		{"wrong UID", reader, "2", "ACCESS_TOKEN_USER_MISMATCH", 403},
		{"billing only", writer, "1", "ACCESS_TOKEN_SCOPE_DENIED", 403},
		{"unrelated scope", unrelated, "1", "ACCESS_TOKEN_SCOPE_DENIED", 403},
	} {
		t.Run("list/"+tc.name, func(t *testing.T) {
			assertUsagePATDenied(t, callUsagePATRoute(engine, http.MethodGet, failedPath, tc.raw, tc.uid, ""), tc.status, tc.code)
		})
	}
	for _, tc := range []struct {
		name, raw, uid, code string
		status int
	}{
		{"anonymous", "", "", "AUTH_UNAUTHORIZED", 401},
		{"ordinary role despite scopes", ordinary, "2", "AUTH_INSUFFICIENT_PRIVILEGE", 403},
		{"wrong UID", writer, "2", "ACCESS_TOKEN_USER_MISMATCH", 403},
		{"admin reader", reader, "1", "ACCESS_TOKEN_SCOPE_DENIED", 403},
		{"root reader", rootReader, "3", "ACCESS_TOKEN_SCOPE_DENIED", 403},
		{"unrelated scope", unrelated, "1", "ACCESS_TOKEN_SCOPE_DENIED", 403},
	} {
		t.Run("write/"+tc.name, func(t *testing.T) {
			// Valid adjustment against an existing record. A generic
			// handler validation failure is not evidence of authorization.
			assertUsagePATDenied(t, callUsagePATRoute(engine, http.MethodPost, adjustPath, tc.raw, tc.uid, adjustment), tc.status, tc.code)
			assertUsagePATDenied(t, callUsagePATRoute(engine, http.MethodPost, reconcilePath, tc.raw, tc.uid, `{"request_id":"adjust-output"}`), tc.status, tc.code)
		})
	}
	var count int64
	require.NoError(t, db.Model(&model.UsageReconciliation{}).Count(&count).Error)
	assert.Zero(t, count)
	var before model.Log
	require.NoError(t, db.First(&before, entry.Id).Error)
	assert.Equal(t, entry.CompletionTokens, before.CompletionTokens)
	assert.Equal(t, entry.Other, before.Other)

	for _, tc := range []struct{ raw, uid string }{{reader, "1"}, {rootReader, "3"}} {
		resp := callUsagePATRoute(engine, http.MethodGet, failedPath, tc.raw, tc.uid, "")
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		var result struct {
			Success bool `json:"success"`
			Data struct {
				Items []model.Log `json:"items"`
				Start int64 `json:"start_timestamp"`
				End int64 `json:"end_timestamp"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(resp.Body.Bytes(), &result))
		require.True(t, result.Success)
		require.Len(t, result.Data.Items, 1)
		assert.Equal(t, "failed-log", result.Data.Items[0].RequestId)
		assert.EqualValues(t, 60, result.Data.End-result.Data.Start)
	}

	// A billing-only PAT may reach the reconciliation handler; an unknown
	// request must fail without creating a receipt or contacting an upstream.
	resp := callUsagePATRoute(engine, http.MethodPost, reconcilePath, writer, "1", `{"request_id":"missing"}`)
	require.Equal(t, http.StatusNotFound, resp.Code, resp.Body.String())
	for _, output := range []string{"-1", "1.5"} {
		body := fmt.Sprintf(`{"request_id":"adjust-output","amount_usd":"0","input_tokens":1,"cache_tokens":0,"output_tokens":%s}`, output)
		resp := callUsagePATRoute(engine, http.MethodPost, adjustPath, writer, "1", body)
		require.Equal(t, http.StatusBadRequest, resp.Code, resp.Body.String())
	}
	require.NoError(t, db.Model(&model.UsageReconciliation{}).Count(&count).Error)
	assert.Zero(t, count)

	// Preserve the private regression for explicit zero output tokens, with
	// a positive authorization control and an idempotent replay.
	for range 2 {
		resp := callUsagePATRoute(engine, http.MethodPost, adjustPath, writer, "1", adjustment)
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		var result struct { Success bool `json:"success"` }
		require.NoError(t, common.Unmarshal(resp.Body.Bytes(), &result))
		require.True(t, result.Success)
	}
	var corrected model.Log
	require.NoError(t, db.First(&corrected, entry.Id).Error)
	assert.Zero(t, corrected.CompletionTokens)
	assert.Contains(t, corrected.Other, `"new_output_tokens":0`)
	require.NoError(t, db.Model(&model.UsageReconciliation{}).Count(&count).Error)
	assert.EqualValues(t, 1, count)
}
