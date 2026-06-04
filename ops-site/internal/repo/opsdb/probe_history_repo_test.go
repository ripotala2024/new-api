package opsdb

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"github.com/stretchr/testify/assert"
)

// TestProbeHistoryRepo_LatestSuccessByChannel 测试查询指定渠道最近一次成功探活记录
func TestProbeHistoryRepo_LatestSuccessByChannel(t *testing.T) {
	db := openTestDB(t)
	if _, err := Migrate(db, MigrationsFS); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewProbeHistoryRepo(db)

	channelID := int64(123)
	ctx := context.Background()

	// 插入 3 条记录：1 条失败 + 2 条成功（不同时间）
	// 失败记录
	failure := models.ProbeHistory{
		ChannelID:  int(channelID),
		HTTPStatus: 500,
		TS:         time.Now().Add(-3 * time.Minute),
		Source:     "cron",
		ErrorMsg:   "connection timeout",
	}
	if err := db.Create(&failure).Error; err != nil {
		t.Fatalf("create failure record: %v", err)
	}

	// 最近的成功记录（预期返回这条）
	recent := models.ProbeHistory{
		ChannelID:  int(channelID),
		HTTPStatus: 200,
		TS:         time.Now().Add(-2 * time.Minute),
		Source:     "cron",
		DurationMs: 150,
	}
	if err := db.Create(&recent).Error; err != nil {
		t.Fatalf("create recent success: %v", err)
	}

	// 更早的成功记录
	older := models.ProbeHistory{
		ChannelID:  int(channelID),
		HTTPStatus: 200,
		TS:         time.Now().Add(-5 * time.Minute),
		Source:     "cron",
		DurationMs: 200,
	}
	if err := db.Create(&older).Error; err != nil {
		t.Fatalf("create older success: %v", err)
	}

	// 测试：查询最近成功记录
	result, err := repo.LatestSuccessByChannel(ctx, channelID)
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.Equal(t, recent.HTTPStatus, result.HTTPStatus)
	assert.True(t, result.Success())
	// 验证返回的是最近的记录（通过时间接近度判断）
	assert.WithinDuration(t, recent.TS, result.TS, time.Second)
}

// TestProbeHistoryRepo_LatestSuccessByChannel_NoSuccess 测试渠道无成功记录时返回 gorm.ErrRecordNotFound
func TestProbeHistoryRepo_LatestSuccessByChannel_NoSuccess(t *testing.T) {
	db := openTestDB(t)
	if _, err := Migrate(db, MigrationsFS); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	repo := NewProbeHistoryRepo(db)

	channelID := int64(456)
	ctx := context.Background()

	// 仅插入失败记录
	failure := models.ProbeHistory{
		ChannelID:  int(channelID),
		HTTPStatus: 500,
		TS:         time.Now(),
		Source:     "cron",
		ErrorMsg:   "connection refused",
	}
	if err := db.Create(&failure).Error; err != nil {
		t.Fatalf("create failure: %v", err)
	}

	// 测试：应返回 ErrRecordNotFound
	result, err := repo.LatestSuccessByChannel(ctx, channelID)
	assert.Error(t, err)
	assert.Nil(t, result)
}
