package controller

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupChannelValidateTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	common.RedisEnabled = false

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	require.NoError(t, db.AutoMigrate(&model.Channel{}))
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
		model.DB = nil
	})
	return db
}

func TestValidateChannel_AcceptsValidIntentRoutes(t *testing.T) {
	db := setupChannelValidateTestDB(t)
	target := &model.Channel{Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "t", Key: "x"}
	require.NoError(t, db.Create(target).Error)

	settingStr := fmt.Sprintf(`{"intent_intercept":{"enabled":true,"routes":[{"match_type":"exact","pattern":"gpt-4o","target_channel_id":%d,"target_model":"gpt-3.5"}]}}`, target.Id)
	ch := &model.Channel{Type: constant.ChannelTypeOpenAI, Setting: &settingStr, Key: "x"}
	require.NoError(t, validateChannel(ch, true))
}

func TestValidateChannel_RejectsMultipleDefaults(t *testing.T) {
	db := setupChannelValidateTestDB(t)
	target := &model.Channel{Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "t", Key: "x"}
	require.NoError(t, db.Create(target).Error)

	settingStr := fmt.Sprintf(`{"intent_intercept":{"enabled":true,"routes":[{"is_default":true,"target_channel_id":%d,"target_model":"a"},{"is_default":true,"target_channel_id":%d,"target_model":"b"}]}}`, target.Id, target.Id)
	ch := &model.Channel{Type: constant.ChannelTypeOpenAI, Setting: &settingStr, Key: "x"}
	err := validateChannel(ch, true)
	require.Error(t, err)
	require.Contains(t, err.Error(), "default")
}

func TestValidateChannel_RejectsCrossFamilyTarget(t *testing.T) {
	db := setupChannelValidateTestDB(t)
	claudeTarget := &model.Channel{Type: constant.ChannelTypeAnthropic, Status: common.ChannelStatusEnabled, Name: "c", Key: "x"}
	require.NoError(t, db.Create(claudeTarget).Error)

	settingStr := fmt.Sprintf(`{"intent_intercept":{"enabled":true,"routes":[{"is_default":true,"target_channel_id":%d,"target_model":"x"}]}}`, claudeTarget.Id)
	ch := &model.Channel{Type: constant.ChannelTypeOpenAI, Setting: &settingStr, Key: "x"}
	err := validateChannel(ch, true)
	require.Error(t, err)
	require.Contains(t, err.Error(), "协议大类")
}

func TestValidateChannel_RejectsTargetDisabled(t *testing.T) {
	db := setupChannelValidateTestDB(t)
	disabled := &model.Channel{Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusManuallyDisabled, Name: "d", Key: "x"}
	require.NoError(t, db.Create(disabled).Error)

	settingStr := fmt.Sprintf(`{"intent_intercept":{"enabled":true,"routes":[{"is_default":true,"target_channel_id":%d,"target_model":"x"}]}}`, disabled.Id)
	ch := &model.Channel{Type: constant.ChannelTypeOpenAI, Setting: &settingStr, Key: "x"}
	err := validateChannel(ch, true)
	require.Error(t, err)
	require.Contains(t, err.Error(), "目标渠道")
}
