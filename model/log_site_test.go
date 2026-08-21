package model

import (
	"fmt"
	"net/url"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupLogTestDB initializes an isolated in-memory SQLite DB and points
// LOG_DB/DB at it, migrating only the Log table needed by these tests.
//
// 用 shared cache 的命名内存库而非裸 ":memory:"：后者每条连接各自建一个独立空库，
// 被测代码一旦并行下发查询（如 SumUsedQuota 并行聚合），新连接会看不到已写入的表。
// 名字带测试名保证用例之间仍然互相隔离。
func setupLogTestDB(t *testing.T) {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", url.QueryEscape(t.Name()))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	// shared cache 下所有连接指向同一库，但库随最后一条连接关闭而销毁；
	// 保持单连接既能让并行查询看到同一份数据，也避免库被提前回收。
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&Log{}))

	prevLogDB, prevDB := LOG_DB, DB
	LOG_DB = db
	DB = db
	t.Cleanup(func() {
		LOG_DB = prevLogDB
		DB = prevDB
	})
}

func TestCreateLog_InjectsSiteWhenEmpty(t *testing.T) {
	setupLogTestDB(t)
	prevSiteName := common.SiteName
	common.SiteName = "zy-cn"
	t.Cleanup(func() { common.SiteName = prevSiteName })

	log := &Log{UserId: 1, Type: LogTypeConsume, ModelName: "gpt-4o"}
	require.NoError(t, createLog(log))

	var got Log
	require.NoError(t, LOG_DB.Where("request_id = ?", log.RequestId).First(&got).Error)
	require.Equal(t, "zy-cn", got.Site)
}

func TestCreateLog_KeepsExplicitSite(t *testing.T) {
	setupLogTestDB(t)
	prevSiteName := common.SiteName
	common.SiteName = "zy-cn"
	t.Cleanup(func() { common.SiteName = prevSiteName })

	log := &Log{UserId: 1, Type: LogTypeConsume, ModelName: "gpt-4o", Site: "lm"}
	require.NoError(t, createLog(log))

	var got Log
	require.NoError(t, LOG_DB.Where("request_id = ?", log.RequestId).First(&got).Error)
	require.Equal(t, "lm", got.Site, "已显式设置的 Site 不应被覆盖")
}
