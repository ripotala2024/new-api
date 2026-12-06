package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupUsageAdjustmentControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.UsageReconciliation{}, &model.User{}, &model.Token{}, &model.Channel{}, &model.TokenDept{}, &model.AuditLog{}))
	oldDB, oldLogs, oldRedis := model.DB, model.LOG_DB, common.RedisEnabled
	model.DB, model.LOG_DB, common.RedisEnabled = db, db, false
	t.Cleanup(func() { model.DB, model.LOG_DB, common.RedisEnabled = oldDB, oldLogs, oldRedis })
	return db
}

func TestAdjustConsumeLogUsageCacheCreationTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupUsageAdjustmentControllerTestDB(t)
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "billed", Quota: 9000, UsedQuota: 1000, RequestCount: 1}).Error)
	require.NoError(t, db.Create(&model.Token{Id: 1, UserId: 1, Key: "token", RemainQuota: 9000, UsedQuota: 1000, DeptId: 1}).Error)
	require.NoError(t, db.Create(&model.Channel{Id: 1, Name: "upstream", UsedQuota: 1000}).Error)
	require.NoError(t, db.Create(&model.TokenDept{Id: 1, UserId: 1, Name: "dept", UsedQuota: 1000}).Error)

	other := map[string]any{
		"billing_source":        "wallet",
		"cache_tokens":          10,
		"cache_creation_tokens": 50,
		"admin_info":            map[string]any{"token_dept_id": 1, "billing_settlement_status": "settled"},
	}
	require.NoError(t, db.Create(&model.Log{
		UserId: 1, TokenId: 1, ChannelId: 1, RequestId: "ctrl-adj-1", Type: model.LogTypeConsume,
		PromptTokens: 100, CompletionTokens: 20, Quota: 1000, Other: common.GetJsonString(other),
	}).Error)
	require.NoError(t, db.Create(&model.Log{
		UserId: 1, TokenId: 1, ChannelId: 1, RequestId: "ctrl-adj-2", Type: model.LogTypeConsume,
		PromptTokens: 100, CompletionTokens: 20, Quota: 1000, Other: common.GetJsonString(other),
	}).Error)

	postAdjust := func(payload string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("id", 9)
		c.Set("username", "root")
		req := httptest.NewRequest(http.MethodPost, "/api/log/usage_adjustment", bytes.NewBufferString(payload))
		req.Header.Set("Content-Type", "application/json")
		c.Request = req
		AdjustConsumeLogUsage(c)
		return w
	}

	// Negative cache_creation_tokens must be rejected with 400.
	badResp := postAdjust(`{"request_id":"ctrl-adj-1","amount_usd":"0.001000","input_tokens":10,"cache_tokens":2,"cache_creation_tokens":-1}`)
	assert.Equal(t, http.StatusBadRequest, badResp.Code)

	// Explicit cache_creation_tokens updates log and response token snapshots.
	okResp := postAdjust(`{"request_id":"ctrl-adj-1","amount_usd":"0.001000","input_tokens":10,"cache_tokens":2,"cache_creation_tokens":77}`)
	require.Equal(t, http.StatusOK, okResp.Code, okResp.Body.String())
	var okBody struct {
		Success bool `json:"success"`
		Data    struct {
			OriginalTokens  map[string]int `json:"original_tokens"`
			CorrectedTokens map[string]int `json:"corrected_tokens"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(okResp.Body.Bytes(), &okBody))
	assert.True(t, okBody.Success)
	assert.Equal(t, 50, okBody.Data.OriginalTokens["cache_creation_tokens"])
	assert.Equal(t, 77, okBody.Data.CorrectedTokens["cache_creation_tokens"])

	// Omitting cache_creation_tokens keeps existing value intact for backward compatibility.
	legacyResp := postAdjust(`{"request_id":"ctrl-adj-2","amount_usd":"0.001000","input_tokens":12,"cache_tokens":4}`)
	require.Equal(t, http.StatusOK, legacyResp.Code, legacyResp.Body.String())
	require.NoError(t, json.Unmarshal(legacyResp.Body.Bytes(), &okBody))
	assert.Equal(t, 50, okBody.Data.OriginalTokens["cache_creation_tokens"])
	assert.Equal(t, 50, okBody.Data.CorrectedTokens["cache_creation_tokens"])
}
