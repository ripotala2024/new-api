package opsdb

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	err = db.AutoMigrate(&CronWatermark{})
	require.NoError(t, err)
	return db
}

func TestCronWatermarkRepo_Get_FirstRun(t *testing.T) {
	db := setupTestDB(t)
	repo := NewCronWatermarkRepo(db)
	ctx := context.Background()

	wm, err := repo.Get(ctx, "test_job")
	require.NoError(t, err)
	assert.Equal(t, "test_job", wm.JobName)
	// 验证初始值为 24 小时前（允许 1 秒误差）
	assert.WithinDuration(t, time.Now().Add(-24*time.Hour), wm.LastTs, time.Second)
}

func TestCronWatermarkRepo_UpdateInTx(t *testing.T) {
	db := setupTestDB(t)
	repo := NewCronWatermarkRepo(db)
	ctx := context.Background()

	newTs := time.Now()
	err := db.Transaction(func(tx *gorm.DB) error {
		return repo.UpdateInTx(tx, "test_job", newTs)
	})
	require.NoError(t, err)

	// 验证更新成功
	wm, err := repo.Get(ctx, "test_job")
	require.NoError(t, err)
	assert.WithinDuration(t, newTs, wm.LastTs, time.Second)
}
