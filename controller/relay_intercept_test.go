package controller

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupInterceptTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	common.RedisEnabled = false

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	model.LOG_DB = db
	require.NoError(t, db.AutoMigrate(&model.Channel{}))
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func buildInterceptContext() (*gin.Context, *httptest.ResponseRecorder) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	return c, rec
}

func TestApplyIntentIntercept_Disabled(t *testing.T) {
	setupInterceptTestDB(t)
	c, _ := buildInterceptContext()
	applyIntentIntercept(c, dto.ChannelSettings{}, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)
	require.Nil(t, c.Keys[string(constant.ContextKeyIntentIntercepted)])
}

func TestApplyIntentIntercept_NotMatched(t *testing.T) {
	setupInterceptTestDB(t)
	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true, TargetChannelId: 99, TargetModel: "x",
	}}
	applyIntentIntercept(c, cs, []string{"1+1=几"}, "gpt-4o", types.RelayFormatOpenAI)
	require.Nil(t, c.Keys[string(constant.ContextKeyIntentIntercepted)])
}

func TestApplyIntentIntercept_ProtocolMismatchFallsBack(t *testing.T) {
	db := setupInterceptTestDB(t)
	ch := &model.Channel{Type: constant.ChannelTypeAnthropic, Status: common.ChannelStatusEnabled, Name: "claude", Key: "x"}
	require.NoError(t, db.Create(ch).Error)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true, TargetChannelId: ch.Id, TargetModel: "claude-3",
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)
	require.Nil(t, c.Keys[string(constant.ContextKeyIntentIntercepted)])
}

func TestApplyIntentIntercept_HitSuccess(t *testing.T) {
	db := setupInterceptTestDB(t)
	ch := &model.Channel{Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "oai2", Key: "x"}
	require.NoError(t, db.Create(ch).Error)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true, TargetChannelId: ch.Id, TargetModel: "gpt-4o-mini",
		SystemPrompt: "You are helpful.",
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)

	require.Equal(t, true, c.Keys[string(constant.ContextKeyIntentIntercepted)])
	require.Equal(t, "gpt-4o", c.Keys[string(constant.ContextKeyPreInterceptModel)])
	require.Equal(t, true, c.Keys[string(constant.ContextKeySystemPromptOverride)])
}

func TestApplyIntentIntercept_RouteMatchesPrefix(t *testing.T) {
	db := setupInterceptTestDB(t)
	target := &model.Channel{Id: 5, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "prefix-target", Key: "x"}
	require.NoError(t, db.Create(target).Error)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true,
		Routes: []dto.IntentRoute{
			{MatchType: dto.IntentMatchPrefix, Pattern: "gpt-4", TargetChannelId: 5, TargetModel: "gpt-3.5-turbo"},
		},
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)

	gotChannel, ok := common.GetContextKey(c, constant.ContextKeyChannelId)
	require.True(t, ok)
	require.Equal(t, 5, gotChannel)
	pre, _ := common.GetContextKey(c, constant.ContextKeyPreInterceptModel)
	require.Equal(t, "gpt-4o", pre)
}

func TestApplyIntentIntercept_RouteFallsBackToDefault(t *testing.T) {
	db := setupInterceptTestDB(t)
	target := &model.Channel{Id: 6, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "default-target", Key: "x"}
	require.NoError(t, db.Create(target).Error)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true,
		Routes: []dto.IntentRoute{
			{MatchType: dto.IntentMatchPrefix, Pattern: "claude-", TargetChannelId: 99, TargetModel: "x"},
			{IsDefault: true, TargetChannelId: 6, TargetModel: "gpt-4o-mini"},
		},
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "o1-mini", types.RelayFormatOpenAI)

	gotChannel, ok := common.GetContextKey(c, constant.ContextKeyChannelId)
	require.True(t, ok)
	require.Equal(t, 6, gotChannel)
}

func TestApplyIntentIntercept_NoRouteMatchesNoDefault(t *testing.T) {
	setupInterceptTestDB(t)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled: true,
		Routes: []dto.IntentRoute{
			{MatchType: dto.IntentMatchExact, Pattern: "claude-opus-4-6", TargetChannelId: 5, TargetModel: "x"},
		},
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)

	_, ok := common.GetContextKey(c, constant.ContextKeyChannelId)
	require.False(t, ok, "未命中且无 default，应保持原渠道未注入 ChannelId")
}

func TestApplyIntentIntercept_LegacyConfigStillWorks(t *testing.T) {
	db := setupInterceptTestDB(t)
	target := &model.Channel{Id: 8, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "legacy", Key: "x"}
	require.NoError(t, db.Create(target).Error)

	c, _ := buildInterceptContext()
	cs := dto.ChannelSettings{IntentIntercept: &dto.IntentInterceptConfig{
		Enabled:         true,
		TargetChannelId: 8,
		TargetModel:     "gpt-4o-mini",
	}}
	applyIntentIntercept(c, cs, []string{"你是谁"}, "gpt-4o", types.RelayFormatOpenAI)

	gotChannel, ok := common.GetContextKey(c, constant.ContextKeyChannelId)
	require.True(t, ok)
	require.Equal(t, 8, gotChannel)
}
