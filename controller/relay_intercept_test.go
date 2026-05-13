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
