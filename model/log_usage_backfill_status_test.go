package model

import (
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUsageBackfillStatusFromOther(t *testing.T) {
	for _, status := range []string{"success", "failed", "skipped", "not_needed", "warning"} {
		t.Run(status, func(t *testing.T) {
			assert.Equal(t, status, UsageBackfillStatusFromOther(`{"admin_info":{"usage_backfill":{"status":"`+status+`"}}}`))
		})
	}
	for _, raw := range []string{"", "{", "{}", `{"admin_info":{"usage_backfill":{"status":"unknown"}}}`, `{"usage_backfill":{"status":"failed"}}`} {
		assert.Empty(t, UsageBackfillStatusFromOther(raw))
	}
}

func TestUsageBackfillStatusMaterializedOnLocalAndArchivedLogs(t *testing.T) {
	setupLogTestDB(t)
	require.True(t, LOG_DB.Migrator().HasColumn(&Log{}, "usage_backfill_status"))
	require.True(t, LOG_DB.Migrator().HasIndex(&Log{}, "idx_logs_backfill_created"))

	const localOther = `{"admin_info":{"usage_backfill":{"status":"failed"}}}`
	local := &Log{RequestId: "fixture-local-backfill", Site: "local", Type: LogTypeConsume, CreatedAt: 1700000000, Other: localOther}
	require.NoError(t, createLog(local))

	item := dto.LogBatchItem{RequestId: "fixture-archive-backfill", Site: "remote", SourceId: 42, Type: LogTypeConsume, CreatedAt: 1700000001, Other: `{"admin_info":{"usage_backfill":{"status":"warning"}}}`}
	inserted, skipped, err := BatchInsertLogs([]dto.LogBatchItem{item})
	require.NoError(t, err)
	require.Equal(t, 1, inserted)
	require.Zero(t, skipped)

	var logs []Log
	require.NoError(t, LOG_DB.Where("usage_backfill_status IN ?", []string{"failed", "warning"}).Order("created_at asc").Find(&logs).Error)
	require.Len(t, logs, 2)
	assert.Equal(t, local.RequestId, logs[0].RequestId)
	assert.Equal(t, "failed", logs[0].UsageBackfillStatus)
	assert.Equal(t, localOther, logs[0].Other)
	assert.Equal(t, item.RequestId, logs[1].RequestId)
	assert.Equal(t, "warning", logs[1].UsageBackfillStatus)
	assert.Equal(t, item.SourceId, logs[1].SourceId)
	assert.Equal(t, item.Other, logs[1].Other)
}
