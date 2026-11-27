package router

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestUsageRecoveryRoutesRequireAdminAccessToken(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Log{}, &model.UsageReconciliation{}))
	oldDB, oldLogs, oldRedis := model.DB, model.LOG_DB, common.RedisEnabled
	model.DB, model.LOG_DB, common.RedisEnabled = db, db, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.RedisEnabled = oldDB, oldLogs, oldRedis
		_ = sqlDB.Close()
	})
	adminKey, userKey := "admin-system-token", "ordinary-system-token"
	require.NoError(t, db.Create(&model.User{Id: 1, Username: "admin", AffCode: "recovery-admin", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AccessToken: &adminKey}).Error)
	require.NoError(t, db.Create(&model.User{Id: 2, Username: "ordinary", AffCode: "recovery-user", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AccessToken: &userKey}).Error)
	require.NoError(t, db.Create(&model.Log{RequestId: "failed-log", Type: model.LogTypeConsume, CreatedAt: time.Now().Unix(), UsageBackfillStatus: "failed"}).Error)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(sessions.Sessions("session", cookie.NewStore([]byte("usage-recovery-test-session-secret"))))
	SetApiRouter(engine)
	for _, target := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/log/usage_backfill/failed", ""},
		{http.MethodPost, "/api/log/usage_backfill/reconcile", `{"request_id":"missing"}`},
		{http.MethodPost, "/api/log/usage_adjustment", `{"request_id":"missing","amount_usd":"1","input_tokens":1,"cache_tokens":1}`},
	} {
		for _, identity := range []struct {
			key string
			id  int
		}{{"", 0}, {userKey, 2}, {adminKey, 2}} {
			req := httptest.NewRequest(target.method, target.path, bytes.NewBufferString(target.body))
			req.Header.Set("Content-Type", "application/json")
			if identity.key != "" {
				req.Header.Set("Authorization", "Bearer "+identity.key)
				req.Header.Set("New-Api-User", fmt.Sprint(identity.id))
			}
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, req)
			var response struct {
				Success bool `json:"success"`
			}
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &response))
			assert.False(t, response.Success)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/api/log/usage_backfill/failed", nil)
	req.Header.Set("Authorization", "Bearer "+adminKey)
	req.Header.Set("New-Api-User", "1")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	assert.Equal(t, 200, w.Code)
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			Items []model.Log `json:"items"`
			Start int64       `json:"start_timestamp"`
			End   int64       `json:"end_timestamp"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &response))
	require.True(t, response.Success)
	require.Len(t, response.Data.Items, 1)
	assert.Equal(t, "failed-log", response.Data.Items[0].RequestId)
	assert.EqualValues(t, 60, response.Data.End-response.Data.Start)
	var count int64
	require.NoError(t, db.Model(&model.UsageReconciliation{}).Count(&count).Error)
	assert.Zero(t, count)

	require.NoError(t, db.Create(&model.Token{Id: 1, UserId: 1, Key: "relay-token"}).Error)
	entry := model.Log{UserId: 1, TokenId: 1, RequestId: "adjust-output", Type: model.LogTypeConsume,
		CompletionTokens: 8, Other: `{}`}
	require.NoError(t, db.Create(&entry).Error)
	for _, tc := range []struct {
		output string
		status int
	}{
		{"-1", http.StatusBadRequest},
		{"1.5", http.StatusBadRequest},
		{"0", http.StatusOK},
	} {
		body := fmt.Sprintf(`{"request_id":"adjust-output","amount_usd":"0","input_tokens":1,"cache_tokens":0,"output_tokens":%s}`, tc.output)
		req := httptest.NewRequest(http.MethodPost, "/api/log/usage_adjustment", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+adminKey)
		req.Header.Set("New-Api-User", "1")
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code, w.Body.String())
	}
	var corrected model.Log
	require.NoError(t, db.First(&corrected, entry.Id).Error)
	assert.Zero(t, corrected.CompletionTokens)
	assert.Contains(t, corrected.Other, `"new_output_tokens":0`)
}
