package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	// 上游把 types 包迁到了 relaykit/types，我方用到的符号均在该包中。
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestProcessChannelErrorRecordsSelectedTokenGroup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousMainDBType, previousLogDBType := common.MainDatabaseType(), common.LogDatabaseType()
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	previousRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.User{}))

	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousErrorLogEnabled := constant.ErrorLogEnabled
	model.DB, model.LOG_DB = db, db
	constant.ErrorLogEnabled = true
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		constant.ErrorLogEnabled = previousErrorLogEnabled
		common.SetDatabaseTypes(previousMainDBType, previousLogDBType)
		common.RedisEnabled = previousRedisEnabled
		if sqlDB, dbErr := db.DB(); dbErr == nil {
			_ = sqlDB.Close()
		}
	})

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SetContextKey(ctx, constant.ContextKeyUserId, 1)
	common.SetContextKey(ctx, constant.ContextKeyUsingGroup, "token-primary-group")
	common.SetContextKey(ctx, constant.ContextKeyAutoGroup, "selected-fallback-group")
	common.SetContextKey(ctx, constant.ContextKeyRequestStartTime, time.Now())
	common.SetContextKey(ctx, constant.ContextKeyOriginalModel, "test-model")
	common.SetContextKey(ctx, constant.ContextKeyChannelId, 7)

	apiErr := types.NewErrorWithStatusCode(errors.New("upstream rejected request"), types.ErrorCodeBadResponse, http.StatusBadRequest)
	// 上游给 processChannelError 增加了 relayInfo 参数；本用例不涉及 relayInfo，传 nil
	// （service.ProcessChannelError 及其下游 Append* 辅助函数均对 nil 做了保护）。
	processChannelError(ctx, types.ChannelError{ChannelId: 7}, apiErr, nil)

	var log model.Log
	require.NoError(t, db.Where("type = ?", model.LogTypeError).First(&log).Error)
	require.Equal(t, "selected-fallback-group", log.Group)
}

func TestProcessChannelErrorUsesSnapshotWithoutLeakingChannelMetadata(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousRedisEnabled := common.RedisEnabled
	previousMainDatabaseType := common.MainDatabaseType()
	previousLogDatabaseType := common.LogDatabaseType()
	previousErrorLogEnabled := constant.ErrorLogEnabled

	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, database.AutoMigrate(&model.User{}, &model.Log{}))
	model.DB, model.LOG_DB = database, database
	common.RedisEnabled = false
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	constant.ErrorLogEnabled = true
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.RedisEnabled = previousRedisEnabled
		common.SetDatabaseTypes(previousMainDatabaseType, previousLogDatabaseType)
		constant.ErrorLogEnabled = previousErrorLogEnabled
		require.NoError(t, sqlDB.Close())
	})

	require.NoError(t, database.Create(&model.User{Id: 7, Username: "log-owner", Group: "default"}).Error)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Set("id", 7)
	ctx.Set("username", "log-owner")
	ctx.Set("token_name", "test-token")
	ctx.Set("token_id", 11)
	ctx.Set("original_model", "gpt-test")
	ctx.Set("group", "default")
	ctx.Set("channel_id", 202)
	ctx.Set("channel_name", "mutable-context-channel")
	ctx.Set("channel_type", 9)
	ctx.Set("use_channel", []string{"101"})
	common.SetContextKey(ctx, constant.ContextKeyRequestStartTime, time.Now().Add(-time.Second))

	channelSnapshot := types.ChannelError{
		ChannelId:   101,
		ChannelType: 1,
		ChannelName: "snapshot-channel",
		AutoBan:     false,
	}
	apiErr := types.NewOpenAIError(errors.New("upstream failed"), types.ErrorCodeBadResponseStatusCode, http.StatusBadGateway)

	processChannelError(ctx, channelSnapshot, apiErr, nil)

	var stored model.Log
	require.NoError(t, database.First(&stored).Error)
	assert.Equal(t, channelSnapshot.ChannelId, stored.ChannelId)
	storedOther, err := common.StrToMap(stored.Other)
	require.NoError(t, err)
	assert.Equal(t, float64(http.StatusBadGateway), storedOther["status_code"])
	for _, key := range []string{"channel_id", "channel_name", "channel_type"} {
		assert.NotContains(t, storedOther, key)
	}
	adminInfo, ok := storedOther["admin_info"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, []any{"101"}, adminInfo["use_channel"])

	logs, total, err := model.GetUserLogs(7, model.LogFilter{Type: model.LogTypeError}, 0, 10)
	require.NoError(t, err)
	require.Equal(t, int64(1), total)
	require.Len(t, logs, 1)
	assert.Equal(t, channelSnapshot.ChannelId, logs[0].ChannelId)
	assert.Empty(t, logs[0].ChannelName)
	userOther, err := common.StrToMap(logs[0].Other)
	require.NoError(t, err)
	assert.NotContains(t, userOther, "admin_info")
	for _, key := range []string{"channel_id", "channel_name", "channel_type"} {
		assert.NotContains(t, userOther, key)
	}
}

func setupRelayErrorLogTest(t *testing.T) (*gorm.DB, *gin.Context) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previousMainDBType, previousLogDBType := common.MainDatabaseType(), common.LogDatabaseType()
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	previousRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.User{}))

	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousErrorLogEnabled := constant.ErrorLogEnabled
	model.DB, model.LOG_DB = db, db
	constant.ErrorLogEnabled = true
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		constant.ErrorLogEnabled = previousErrorLogEnabled
		common.SetDatabaseTypes(previousMainDBType, previousLogDBType)
		common.RedisEnabled = previousRedisEnabled
		if sqlDB, dbErr := db.DB(); dbErr == nil {
			_ = sqlDB.Close()
		}
	})

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Set(common.RequestIdKey, "rejection-test-request")
	return db, ctx
}

func TestRelayRejectionLoggingRecordsSuppressedErrorsWithoutDuplicates(t *testing.T) {
	for _, tc := range []struct {
		name              string
		status            int
		suppress, logsOff bool
	}{
		{"wallet_quota_suppressed", 403, true, false},
		{"upstream_forbidden_already_recorded", 403, false, false},
		{"upstream_unauthorized_already_recorded", 401, false, false},
		{"logging_disabled", 403, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, ctx := setupRelayErrorLogTest(t)
			constant.ErrorLogEnabled = !tc.logsOff
			common.SetContextKey(ctx, constant.ContextKeyUserId, 39)
			ctx.Set("token_id", 610)
			ctx.Set("token_name", "quota-token")
			ctx.Set(common.UpstreamRequestIdKey, "upstream-rejection-request")
			options := []types.NewAPIErrorOptions{}
			if tc.suppress {
				options = append(options, types.ErrOptionWithNoRecordErrorLog())
			}
			apiErr := types.NewErrorWithStatusCode(errors.New("用户额度不足"), types.ErrorCodeInsufficientUserQuota, tc.status, options...)
			processChannelError(ctx, types.ChannelError{ChannelId: 7}, apiErr, nil)
			params := model.RequestRejectionLogParams{StatusCode: tc.status, Message: apiErr.MaskSensitiveError(), Stage: "billing", ErrorCode: string(apiErr.GetErrorCode())}
			model.RecordRequestRejection(ctx, params)
			model.RecordRequestRejection(ctx, params)
			var logs []model.Log
			require.NoError(t, db.Find(&logs).Error)
			if tc.logsOff {
				require.Empty(t, logs)
				return
			}
			require.Len(t, logs, 1, "a terminal rejection must be stored once, including explicitly suppressed quota errors")
			require.Equal(t, 39, logs[0].UserId)
			require.Equal(t, 610, logs[0].TokenId)
			require.Equal(t, "rejection-test-request", logs[0].RequestId)
			require.Equal(t, "upstream-rejection-request", logs[0].UpstreamRequestId)
			var other map[string]interface{}
			require.NoError(t, common.UnmarshalJsonStr(logs[0].Other, &other))
			require.Equal(t, float64(tc.status), other["status_code"])
		})
	}
}
