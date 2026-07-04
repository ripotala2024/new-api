package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupLogTestDB initializes an isolated in-memory SQLite DB and points
// LOG_DB/DB at it, migrating only the Log table needed by these tests.
func setupLogTestDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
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
