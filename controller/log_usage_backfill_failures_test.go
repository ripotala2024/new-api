package controller

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFailedUsageBackfillLogsRequiresAdminAndLogScope(t *testing.T) {
	admin, legacy := setupAccessTokenAudit(t)
	now := time.Now().Unix()
	read, _ := createScopedAccessToken(t, admin.Id, now+3600, "log:read")
	unrelated, _ := createScopedAccessToken(t, admin.Id, now+3600, "profile:read")
	user := &model.User{Username: "backfill-ordinary", Password: "placeholder", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, AffCode: "backfill-ordinary"}
	require.NoError(t, model.DB.Create(user).Error)
	ordinary, _ := createScopedAccessToken(t, user.Id, now+3600, "log:read")
	require.NoError(t, model.LOG_DB.Create(&model.Log{RequestId: "failed-local", Type: model.LogTypeConsume, CreatedAt: now-1, UsageBackfillStatus: "failed", Other: `{"admin_info":{"usage_backfill":{"status":"failed"}},"root_info":{"fixture":"root-only-marker"}}`}).Error)
	require.NoError(t, model.LOG_DB.Create(&model.Log{RequestId: "failed-archived", Type: model.LogTypeConsume, CreatedAt: now-1, SourceId: 42, UsageBackfillStatus: "failed"}).Error)

	router := gin.New()
	router.Use(middleware.RequestId(), middleware.AccessTokenAudit())
	router.GET("/api/log/usage_backfill/failed", middleware.DisableCache(), middleware.AdminAuth(), GetFailedUsageBackfillLogs)
	path := fmt.Sprintf("/api/log/usage_backfill/failed?start_timestamp=%d&end_timestamp=%d&limit=10", now-60, now)
	for _, tc := range []struct {
		name, credential string
		want             bool
	}{
		{"anonymous", "", false},
		{"ordinary", ordinary, false},
		{"unrelated scope", unrelated, false},
		{"scoped admin", read, true},
		{"legacy admin", legacy, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := accessTokenRequest(router, http.MethodGet, path, tc.credential, "", "")
			var response struct {
				Success bool `json:"success"`
				Data struct {
					Items []model.Log `json:"items"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &response))
			assert.Equal(t, tc.want, response.Success, w.Body.String())
			if !tc.want {
				assert.Empty(t, response.Data.Items)
				return
			}
			require.Equal(t, http.StatusOK, w.Code)
			require.Len(t, response.Data.Items, 1)
			assert.Equal(t, "failed-local", response.Data.Items[0].RequestId)
			assert.Contains(t, response.Data.Items[0].Other, "usage_backfill")
			assert.NotContains(t, response.Data.Items[0].Other, "root-only-marker")
		})
	}
	w := accessTokenRequest(router, http.MethodGet, "/api/log/usage_backfill/failed?start_timestamp=1&end_timestamp=400", read, "", "")
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestUsageCorrectionRoutesRequireBillingWriteAndStayIdempotent(t *testing.T) {
	admin, legacy := setupAccessTokenAudit(t)
	oldBatch := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = false
	t.Cleanup(func() { common.BatchUpdateEnabled = oldBatch })
	now := time.Now().Unix()
	write, _ := createScopedAccessToken(t, admin.Id, now+3600, "billing:write")
	read, _ := createScopedAccessToken(t, admin.Id, now+3600, "log:read")
	ordinary := &model.User{Username:"correction-ordinary", Password:"placeholder", Role:common.RoleCommonUser, Status:common.UserStatusEnabled, Group:"default", AuthVersion:1, AffCode:"correction-ordinary"}
	require.NoError(t, model.DB.Create(ordinary).Error)
	ordinaryWrite, _ := createScopedAccessToken(t, ordinary.Id, now+3600, "billing:write")
	require.NoError(t, model.DB.AutoMigrate(&model.Token{}, &model.Channel{}, &model.TokenDept{}, &model.UsageReconciliation{}))
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", admin.Id).Updates(map[string]any{"quota":9000,"used_quota":1000,"request_count":1}).Error)
	require.NoError(t, model.DB.Create(&model.Token{Id:1, UserId:admin.Id, Key:"fixture-relay-key", RemainQuota:9000, UsedQuota:1000}).Error)
	require.NoError(t, model.DB.Create(&model.Channel{Id:1, Name:"fixture-channel", UsedQuota:1000}).Error)
	entry := &model.Log{RequestId:"correction-fixture", UserId:admin.Id, TokenId:1, ChannelId:1, Type:model.LogTypeConsume, Quota:1000, PromptTokens:100, CompletionTokens:8, Other:`{"billing_source":"wallet","usage_semantic":"openai","admin_info":{"billing_settlement_status":"settled","token_dept_id":0},"root_info":{"fixture":"not-for-admin"}}`}
	require.NoError(t, model.LOG_DB.Create(entry).Error)

	r := gin.New()
	r.Use(middleware.RequestId(), middleware.AccessTokenAudit())
	r.POST("/api/log/usage_backfill/reconcile", middleware.DisableCache(), middleware.AdminAuth(), ReconcileConsumeLogUsage)
	r.POST("/api/log/usage_adjustment", middleware.DisableCache(), middleware.AdminAuth(), AdjustConsumeLogUsage)
	body := `{"request_id":"correction-fixture","amount_usd":"0","input_tokens":20,"cache_tokens":0,"output_tokens":0}`
	for _, credential := range []string{"", ordinaryWrite, read} {
		for _, target := range []struct{path, body string}{
			{"/api/log/usage_adjustment",body},
			{"/api/log/usage_backfill/reconcile",`{"request_id":"correction-fixture"}`},
		} {
			w := accessTokenRequest(r,http.MethodPost,target.path,credential,"",target.body)
			assert.GreaterOrEqual(t,w.Code,400,w.Body.String())
		}
	}
	var count int64
	require.NoError(t, model.DB.Model(&model.UsageReconciliation{}).Count(&count).Error)
	assert.Zero(t,count)
	w := accessTokenRequest(r,http.MethodPost,"/api/log/usage_adjustment",write,"",body)
	require.Equal(t,http.StatusOK,w.Code,w.Body.String())
	var response struct {
		Success bool
		Data struct { AlreadyApplied bool `json:"already_applied"`; FinancialApplied bool `json:"financial_applied"` }
	}
	require.NoError(t,common.Unmarshal(w.Body.Bytes(),&response))
	require.True(t,response.Success)
	assert.True(t,response.Data.FinancialApplied)
	assert.False(t,response.Data.AlreadyApplied)
	assert.NotContains(t,w.Body.String(),"not-for-admin")
	// Both correction operations share the original request's durable receipt.
	w = accessTokenRequest(r,http.MethodPost,"/api/log/usage_backfill/reconcile",legacy,"",`{"request_id":"correction-fixture"}`)
	require.Equal(t,http.StatusOK,w.Code,w.Body.String())
	require.NoError(t,common.Unmarshal(w.Body.Bytes(),&response))
	assert.True(t,response.Data.AlreadyApplied)
	var user model.User
	require.NoError(t,model.DB.First(&user,admin.Id).Error)
	assert.Equal(t,10000,user.Quota)
	assert.Zero(t,user.UsedQuota)
	assert.Equal(t,1,user.RequestCount)
	var corrected model.Log
	require.NoError(t,model.LOG_DB.First(&corrected,entry.Id).Error)
	assert.Zero(t,corrected.Quota)
	assert.Zero(t,corrected.CompletionTokens)
}
