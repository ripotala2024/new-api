package service

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResponseText2Usage_RespectsChannelEstimateTokenBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("default enabled estimates output and keeps prompt", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		usage := ResponseText2Usage(c, "hello world from assistant", "gpt-4o", 42)
		require.NotNil(t, usage)
		assert.Equal(t, 42, usage.PromptTokens)
		assert.Greater(t, usage.CompletionTokens, 0)
		assert.Equal(t, usage.PromptTokens+usage.CompletionTokens, usage.TotalTokens)
		assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
	})

	t.Run("disabled returns all zeros and marks local count for backfill", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		common.SetContextKey(c, constant.ContextKeyChannelEstimateTokenBilling, false)

		usage := ResponseText2Usage(c, "hello world from assistant", "gpt-4o", 42)
		require.NotNil(t, usage)
		assert.Equal(t, 0, usage.PromptTokens)
		assert.Equal(t, 0, usage.CompletionTokens)
		assert.Equal(t, 0, usage.TotalTokens)
		assert.True(t, common.GetContextKeyBool(c, constant.ContextKeyLocalCountTokens))
	})
}

func TestPostTextConsumeQuota_EstimateTokenBillingDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.TokenDept{}, &model.Channel{}, &model.Log{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}))
	oldDB, oldLogs, oldRedis, oldBatch := model.DB, model.LOG_DB, common.RedisEnabled, common.BatchUpdateEnabled
	model.DB, model.LOG_DB, common.RedisEnabled, common.BatchUpdateEnabled = db, db, false, false
	t.Cleanup(func() { model.DB, model.LOG_DB, common.RedisEnabled, common.BatchUpdateEnabled = oldDB, oldLogs, oldRedis, oldBatch; _ = sqlDB.Close() })

	previousClient, previousWaits := httpClient, upstreamUsageBackfillWaits
	httpClient = &http.Client{Timeout: time.Second}
	upstreamUsageBackfillWaits = []time.Duration{0}
	t.Cleanup(func() { httpClient, upstreamUsageBackfillWaits = previousClient, previousWaits })

	cleanupTables := func(t *testing.T) {
		t.Helper()
		t.Cleanup(func() {
			model.DB.Exec("DELETE FROM logs")
			model.DB.Exec("DELETE FROM token_depts")
			model.DB.Exec("DELETE FROM tokens")
			model.DB.Exec("DELETE FROM channels")
			model.DB.Exec("DELETE FROM users")
		})
	}

	seedAccount := func(t *testing.T, id int, quota int) (*model.User, *model.Token, *model.TokenDept, *model.Channel) {
		t.Helper()
		user := &model.User{Id: id, Username: "u_est_" + string(rune('a'+id)), AffCode: "est-fixture-" + string(rune('a'+id)), Quota: quota, Status: common.UserStatusEnabled}
		require.NoError(t, model.DB.Create(user).Error)
		dept := &model.TokenDept{Id: id, UserId: id, Name: "dept", QuotaLimit: 100000, UsedQuota: 0, Status: common.TokenStatusEnabled}
		require.NoError(t, model.DB.Create(dept).Error)
		token := &model.Token{Id: id, UserId: id, DeptId: id, Name: "tok", Key: "key_est_" + string(rune('a'+id)), RemainQuota: quota, Status: common.TokenStatusEnabled, Group: "default", ExpiredTime: -1}
		require.NoError(t, model.DB.Create(token).Error)
		channel := &model.Channel{Id: id, Name: "ch", Type: 1, Key: "sk-up", Status: common.ChannelStatusEnabled, EstimateTokenBilling: common.GetPointer(false)}
		require.NoError(t, model.DB.Create(channel).Error)
		return user, token, dept, channel
	}

	t.Run("stream abnormal and backfill fails charges zero", func(t *testing.T) {
		cleanupTables(t)
		user, token, dept, channel := seedAccount(t, 9101, 50000)

		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		defer upstream.Close()

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Set(common.UpstreamRequestIdKey, "req-fail-zero")
		common.SetContextKey(c, constant.ContextKeyChannelEstimateTokenBilling, false)

		relayInfo := &relaycommon.RelayInfo{
			RequestId:                   "local-req-1",
			UserId:                      user.Id,
			TokenId:                     token.Id,
			TokenKey:                    token.Key,
			TokenDeptId:                 dept.Id,
			UsingGroup:                  "default",
			OriginModelName:             "gpt-4o",
			StartTime:                   time.Now(),
			DisableEstimateTokenBilling: true,
			DeferredTokenReservation: true,
			PriceData: types.PriceData{
				ModelRatio:      1,
				CompletionRatio: 2,
				GroupRatioInfo:  types.GroupRatioInfo{GroupRatio: 1},
			},
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:            channel.Id,
				ChannelBaseUrl:       upstream.URL,
				ApiKey:               "sk-up",
				UpstreamModelName:    "gpt-4o",
				EstimateTokenBilling: common.GetPointer(false),
			},
		}

		// Simulate stream fallback when upstream returned no usage
		fallbackUsage := ResponseText2Usage(c, "partial response text", "gpt-4o", relayInfo.GetEstimatePromptTokens())
		PostTextConsumeQuota(c, relayInfo, fallbackUsage, nil)

		var gotUser model.User
		require.NoError(t, model.DB.First(&gotUser, user.Id).Error)
		assert.Equal(t, 50000, gotUser.Quota)

		var gotToken model.Token
		require.NoError(t, model.DB.First(&gotToken, token.Id).Error)
		assert.Equal(t, 50000, gotToken.RemainQuota)

		var gotDept model.TokenDept
		require.NoError(t, model.DB.First(&gotDept, dept.Id).Error)
		assert.Equal(t, 0, gotDept.UsedQuota)
	})

	t.Run("stream abnormal and backfill succeeds charges real upstream usage without pre-consume", func(t *testing.T) {
		cleanupTables(t)
		user, token, dept, channel := seedAccount(t, 9102, 50000)

		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			data, err := common.Marshal(upstreamUsageResponse{
				Success: true,
				Data: upstreamUsageData{
					PromptTokens:     1000,
					CompletionTokens: 200,
				},
			})
			require.NoError(t, err)
			_, _ = w.Write(data)
		}))
		defer upstream.Close()

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Set(common.UpstreamRequestIdKey, "req-backfill-ok")
		common.SetContextKey(c, constant.ContextKeyChannelEstimateTokenBilling, false)

		relayInfo := &relaycommon.RelayInfo{
			RequestId:                   "local-req-2",
			UserId:                      user.Id,
			TokenId:                     token.Id,
			TokenKey:                    token.Key,
			TokenDeptId:                 dept.Id,
			UsingGroup:                  "default",
			OriginModelName:             "gpt-4o",
			StartTime:                   time.Now(),
			DisableEstimateTokenBilling: true,
			DeferredTokenReservation: true,
			PriceData: types.PriceData{
				ModelRatio:      1,
				CompletionRatio: 2,
				GroupRatioInfo:  types.GroupRatioInfo{GroupRatio: 1},
			},
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:            channel.Id,
				ChannelBaseUrl:       upstream.URL,
				ApiKey:               "sk-up",
				UpstreamModelName:    "gpt-4o",
				EstimateTokenBilling: common.GetPointer(false),
			},
		}

		// No pre-consume happened (Billing == nil), fallback produces 0 tokens, then backfill restores 1000 + 200*2 = 1400 quota
		fallbackUsage := ResponseText2Usage(c, "partial response text", "gpt-4o", relayInfo.GetEstimatePromptTokens())
		PostTextConsumeQuota(c, relayInfo, fallbackUsage, nil)

		var gotUser model.User
		require.NoError(t, model.DB.First(&gotUser, user.Id).Error)
		assert.Equal(t, 50000-1400, gotUser.Quota)

		var gotToken model.Token
		require.NoError(t, model.DB.First(&gotToken, token.Id).Error)
		assert.Equal(t, 50000-1400, gotToken.RemainQuota)

		// Verify dept quota is updated exactly once (no double counting)
		var gotDept model.TokenDept
		require.NoError(t, model.DB.First(&gotDept, dept.Id).Error)
		assert.Equal(t, 1400, gotDept.UsedQuota)
	})

	t.Run("normal upstream usage settles post-only without double counting dept quota", func(t *testing.T) {
		cleanupTables(t)
		user, token, dept, channel := seedAccount(t, 9103, 50000)

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		common.SetContextKey(c, constant.ContextKeyChannelEstimateTokenBilling, false)

		relayInfo := &relaycommon.RelayInfo{
			RequestId:                   "local-req-3",
			UserId:                      user.Id,
			TokenId:                     token.Id,
			TokenKey:                    token.Key,
			TokenDeptId:                 dept.Id,
			UsingGroup:                  "default",
			OriginModelName:             "gpt-4o",
			StartTime:                   time.Now(),
			DisableEstimateTokenBilling: true,
			DeferredTokenReservation: true,
			PriceData: types.PriceData{
				ModelRatio:      1,
				CompletionRatio: 2,
				GroupRatioInfo:  types.GroupRatioInfo{GroupRatio: 1},
			},
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:            channel.Id,
				UpstreamModelName:    "gpt-4o",
				EstimateTokenBilling: common.GetPointer(false),
			},
		}

		// 500 + 100*2 = 700
		PostTextConsumeQuota(c, relayInfo, &dto.Usage{PromptTokens: 500, CompletionTokens: 100, TotalTokens: 600}, nil)

		var gotUser model.User
		require.NoError(t, model.DB.First(&gotUser, user.Id).Error)
		assert.Equal(t, 50000-700, gotUser.Quota)

		var gotToken model.Token
		require.NoError(t, model.DB.First(&gotToken, token.Id).Error)
		assert.Equal(t, 50000-700, gotToken.RemainQuota)

		var gotDept model.TokenDept
		require.NoError(t, model.DB.First(&gotDept, dept.Id).Error)
		assert.Equal(t, 700, gotDept.UsedQuota)
	})
}

func TestDeferredEstimateReservationRetainsFixedPricingAndRetryChecks(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyChannelEstimateTokenBilling, false)
	info := &relaycommon.RelayInfo{DeferredTokenReservation: true, PriceData: types.PriceData{QuotaToPreConsume: 100}}
	require.Nil(t, PrepareTieredBillingForSelectedGroup(c, info))
	assert.Nil(t, info.Billing, "disabled channel must not reserve a local estimate")
	require.NotNil(t, ValidateDeferredTokenBilling(info, -1))
}
