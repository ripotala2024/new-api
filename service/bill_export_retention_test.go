package service

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupBillRetentionTest(t *testing.T) *gorm.DB {
	t.Helper()
	dir := t.TempDir()
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "logs.db")), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(4)
	require.NoError(t, db.Exec("PRAGMA journal_mode = WAL").Error)
	require.NoError(t, db.AutoMigrate(&model.BillExport{}, &model.BillLogCoverage{}, &model.SystemTask{}, &model.SystemTaskLock{}, &model.Log{}))

	mainDB, logDB := model.DB, model.LOG_DB
	mainType, logType := common.MainDatabaseType(), common.LogDatabaseType()
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	model.InitCol()
	t.Cleanup(func() {
		model.DB, model.LOG_DB = mainDB, logDB
		common.SetDatabaseTypes(mainType, logType)
		model.InitCol()
		_ = pool.Close()
	})
	t.Setenv("BILL_EXPORT_DIR", t.TempDir())
	t.Setenv("BILL_EXPORT_SOURCE_KEY", "test-logs")
	t.Setenv("BILL_EXPORT_LOCAL_SITES", "")
	t.Setenv("BILL_EXPORT_COVERAGE_START", "")
	t.Setenv("BILL_EXPORT_RETENTION_DAYS", "")
	t.Setenv("BILL_EXPORT_MAX_BYTES", "")
	return db
}

func TestBillExportAllowsConfirmedRetainedLogs(t *testing.T) {
	db := setupBillRetentionTest(t)
	ctx := t.Context()
	start := time.Date(2025, 1, 8, 0, 0, 0, 0, billLocation)
	retained := start.Add(5 * time.Hour).Unix()
	require.NoError(t, model.PrepareBillLogCleanup(ctx, retained))
	req := BillExportRequest{StartDate: "2025-01-08", EndDate: "2025-01-08"}

	_, err := CreateBillExport(ctx, 7, req)
	var warning *BillCoverageWarning
	require.ErrorAs(t, err, &warning)
	assert.Equal(t, retained, warning.RetainedFrom)
	active, err := model.GetActiveBillExport(ctx)
	require.NoError(t, err)
	assert.Nil(t, active, "未确认时不得创建任务")

	// A cleanup between the first request and the confirmation must prompt again.
	advanced := retained + 3600
	require.NoError(t, model.PrepareBillLogCleanup(ctx, advanced))
	req.ConfirmRetainedFrom = retained
	_, err = CreateBillExport(ctx, 7, req)
	require.ErrorAs(t, err, &warning)
	assert.Equal(t, advanced, warning.IncompleteBefore)

	// The original period still applies. Some rows before the recorded boundary
	// may survive incomplete cleanup; a different historical site label is valid.
	rows := []model.Log{
		{CreatedAt: start.Add(time.Hour).Unix(), Type: model.LogTypeConsume, Quota: 10},
		{CreatedAt: start.Add(8 * time.Hour).Unix(), Type: model.LogTypeRefund, Quota: 2, Site: "previous-name"},
		{CreatedAt: start.Add(8 * time.Hour).Unix(), Type: model.LogTypeTopup, Quota: 100},
		{CreatedAt: start.Add(24 * time.Hour).Unix(), Type: model.LogTypeConsume, Quota: 100},
	}
	require.NoError(t, db.Create(&rows).Error)
	req.ConfirmRetainedFrom = advanced
	bill, err := CreateBillExport(ctx, 7, req)
	require.NoError(t, err)
	_, claimed, err := model.ClaimSystemTask(bill.Task.ID, model.SystemTaskTypeBillExport, "bill-test", time.Now().Add(time.Minute).Unix())
	require.NoError(t, err)
	require.True(t, claimed)
	require.NoError(t, executeBillExport(ctx, bill, "bill-test"))

	bill, err = model.GetBillExport(ctx, bill.ID)
	require.NoError(t, err)
	view, err := ViewBillExport(bill, time.Now())
	require.NoError(t, err)
	require.Equal(t, model.SystemTaskStatusSucceeded, view.Status)
	assert.Equal(t, req.StartDate, view.StartDate)
	assert.Equal(t, req.EndDate, view.EndDate)
	assert.Equal(t, advanced, view.IncompleteBefore)
	assert.Equal(t, int64(2), view.RowsProcessed)

	archive, err := zip.OpenReader(filepath.Join(os.Getenv("BILL_EXPORT_DIR"), bill.ID, bill.TaskID, "files", "bill.zip"))
	require.NoError(t, err)
	defer archive.Close()
	var foundManifest, foundReadme bool
	for _, file := range archive.File {
		if file.Name != "manifest.json" && file.Name != "说明.txt" {
			continue
		}
		input, err := file.Open()
		require.NoError(t, err)
		data, err := io.ReadAll(input)
		require.NoError(t, err)
		require.NoError(t, input.Close())
		if file.Name == "说明.txt" {
			foundReadme = true
			assert.Contains(t, string(data), "数据可能不完整")
			continue
		}
		foundManifest = true
		var manifest struct {
			Before int64             `json:"incomplete_before"`
			Totals map[string]string `json:"totals"`
		}
		require.NoError(t, common.Unmarshal(data, &manifest))
		assert.Equal(t, advanced, manifest.Before)
		assert.Equal(t, "10", manifest.Totals["consume_quota"])
		assert.Equal(t, "2", manifest.Totals["refund_quota"])
	}
	assert.True(t, foundReadme && foundManifest)
}

func TestBillExportQueuesWithoutKnownRetentionGap(t *testing.T) {
	setupBillRetentionTest(t)
	ctx := t.Context()
	bill, err := CreateBillExport(ctx, 7, BillExportRequest{StartDate: "2025-01-08", EndDate: "2025-01-09"})
	require.NoError(t, err)
	view, err := ViewBillExport(bill, time.Now())
	require.NoError(t, err)
	assert.Equal(t, model.SystemTaskStatusPending, view.Status)
	assert.Zero(t, view.IncompleteBefore)
}

func TestBillRetryConfirmsNewCleanupBoundary(t *testing.T) {
	setupBillRetentionTest(t)
	ctx := t.Context()
	bill, err := CreateBillExport(ctx, 7, BillExportRequest{StartDate: "2025-01-08", EndDate: "2025-01-09"})
	require.NoError(t, err)
	bill, err = UpdateBillExport(ctx, bill, "cancel", BillRetentionConfirmation{})
	require.NoError(t, err)
	require.Equal(t, model.SystemTaskStatusCanceled, bill.Task.Status)
	attempt := bill.TaskID

	retained := time.Date(2025, 1, 9, 0, 0, 0, 0, billLocation).Unix()
	require.NoError(t, model.PrepareBillLogCleanup(ctx, retained))
	_, err = UpdateBillExport(ctx, bill, "retry", BillRetentionConfirmation{})
	var warning *BillCoverageWarning
	require.ErrorAs(t, err, &warning)
	assert.Equal(t, retained, warning.RetainedFrom)
	unchanged, err := model.GetBillExport(ctx, bill.ID)
	require.NoError(t, err)
	assert.Equal(t, attempt, unchanged.TaskID)

	retry, err := UpdateBillExport(ctx, bill, "retry", BillRetentionConfirmation{ConfirmRetainedFrom: retained})
	require.NoError(t, err)
	assert.NotEqual(t, attempt, retry.TaskID)
	assert.Equal(t, bill.ID, retry.ID)
	retry, err = model.GetBillExport(ctx, retry.ID)
	require.NoError(t, err)
	view, err := ViewBillExport(retry, time.Now())
	require.NoError(t, err)
	assert.Equal(t, "2025-01-08", view.StartDate)
	assert.Equal(t, retained, view.IncompleteBefore)
}
