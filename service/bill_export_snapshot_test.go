package service

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestBillExportBatchPreservesDayAndCursorBoundaries(t *testing.T) {
	db := setupBillExportTest(t)
	start := time.Date(2025, 1, 8, 0, 0, 0, 0, billLocation).Unix()
	end := start + 86400
	require.NoError(t, db.Create(&[]model.Log{
		{Id: 1, UserId: 7, CreatedAt: start, Type: model.LogTypeConsume},
		{Id: 2, UserId: 7, CreatedAt: start + 2, Type: model.LogTypeConsume},
		{Id: 3, UserId: 7, CreatedAt: end, Type: model.LogTypeConsume},
		{Id: 4, UserId: 7, CreatedAt: start + 1, Type: model.LogTypeRefund},
		{Id: 5, UserId: 7, CreatedAt: start + 1, Type: model.LogTypeConsume},
		{Id: 6, UserId: 7, CreatedAt: start + 1, Type: model.LogTypeTopup},
		{Id: 7, UserId: 8, CreatedAt: start + 2, Type: model.LogTypeConsume},
		{Id: 8, UserId: 7, CreatedAt: start - 1, Type: model.LogTypeConsume},
	}).Error)

	query := model.BillExportQuery{UserID: 7, DayStart: start, DayEnd: end, CursorAt: start - 2, BatchSize: 2}
	for _, want := range [][]int{{1, 4}, {5, 2}, {}} {
		page, err := model.QueryBillExportBatch(t.Context(), db, query)
		require.NoError(t, err)
		require.Len(t, page, len(want))
		got := make([]int, len(page))
		for i, row := range page {
			got[i] = row.Id
		}
		assert.Equal(t, want, got)
		if len(page) > 0 {
			last := page[len(page)-1]
			query.CursorAt, query.CursorID = last.CreatedAt, last.Id
		}
	}
}

func TestBillSnapshotQueriesInheritTaskDeadline(t *testing.T) {
	db := setupBillExportTest(t)
	require.NoError(t, db.AutoMigrate(&model.Channel{}))
	start := time.Date(2025, 1, 8, 0, 0, 0, 0, billLocation).Unix()
	require.NoError(t, db.Create(&model.Log{
		CreatedAt: start, ChannelId: 1, Type: model.LogTypeConsume, Quota: 10,
	}).Error)

	ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
	defer cancel()
	deadline, ok := ctx.Deadline()
	require.True(t, ok)
	bill, err := CreateBillExport(ctx, 7, BillExportRequest{StartDate: "2025-01-08", EndDate: "2025-01-08"})
	require.NoError(t, err)
	_, claimed, err := model.ClaimSystemTask(bill.Task.ID, model.SystemTaskTypeBillExport, "bill-context-test", time.Now().Add(time.Minute).Unix())
	require.NoError(t, err)
	require.True(t, claimed)

	seen := make(map[string]bool)
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:bill_query_deadline", func(tx *gorm.DB) {
		table := tx.Statement.Table
		if table != "logs" && table != "channels" {
			return
		}
		seen[table] = true
		got, ok := tx.Statement.Context.Deadline()
		if assert.True(t, ok, "%s 查询必须继承任务的截止时间", table) {
			assert.Equal(t, deadline, got, "%s 查询不应自行缩短任务的截止时间", table)
		}
	}))
	require.NoError(t, executeBillExport(ctx, bill, "bill-context-test"))
	assert.Equal(t, map[string]bool{"logs": true, "channels": true}, seen)
}
