package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/model"

	"gorm.io/gorm"
)

type billSnapshotBatchLog struct {
	number, cursorID, returned, rowID, rowBytes int
	cursorAt, rowAt                             int64
	started                                     time.Time
	queryElapsed, channelsElapsed               time.Duration
	contextErr                                  error
}

func (p *billProgress) logFields() string {
	fields := fmt.Sprintf("task_id=%q bill_id=%q phase=%s step=%s date=%q days_completed=%d rows_processed=%d",
		p.taskID, p.billID, p.Phase, p.step, p.CurrentDate, p.DaysCompleted, p.RowsProcessed)
	if p.snapshotContextErr != nil {
		fields += fmt.Sprintf(" snapshot_context=%q", p.snapshotContextErr.Error())
	}
	b := p.batch
	if b.number > 0 {
		fields += fmt.Sprintf(" batch=%d cursor_at=%d cursor_id=%d returned=%d query_ms=%d channel_lookup_ms=%d batch_elapsed_ms=%d",
			b.number, b.cursorAt, b.cursorID, b.returned, b.queryElapsed.Milliseconds(), b.channelsElapsed.Milliseconds(), time.Since(b.started).Milliseconds())
		if b.rowID != 0 {
			fields += fmt.Sprintf(" row_id=%d row_at=%d row_bytes=%d", b.rowID, b.rowAt, b.rowBytes)
		}
		if b.contextErr != nil {
			fields += fmt.Sprintf(" batch_context=%q", b.contextErr.Error())
		}
	}
	return fields
}

// 驱动和文件错误的原文可能包含 SQL 参数、连接信息或路径。只记录安全的原因和错误码。
func billExportErrorFields(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "cause=deadline_exceeded"
	case errors.Is(err, context.Canceled), errors.Is(err, model.ErrBillExportCanceled):
		return "cause=canceled"
	case errors.Is(err, model.ErrSystemTaskLockLost):
		return "cause=task_lock_lost"
	case errors.Is(err, gorm.ErrRecordNotFound):
		return "cause=record_not_found"
	case errors.Is(err, sql.ErrTxDone):
		return "cause=transaction_closed"
	case errors.Is(err, errBillSnapshotRowTooLarge):
		return "cause=snapshot_row_too_large"
	case errors.Is(err, errBillDiskBudget):
		return "cause=disk_budget_exceeded"
	}
	for _, known := range []error{ErrBillExportUnavailable, model.ErrBillLogIncomplete, errBillSourceConflict, errBillUnsupportedSource, errBillAmountInvalid, ErrBillSnapshotInvalid} {
		if errors.Is(err, known) {
			return fmt.Sprintf("cause=%q", known.Error())
		}
	}
	var state interface{ SQLState() string }
	if errors.As(err, &state) {
		return fmt.Sprintf("cause=database_error sqlstate=%q error_type=%T", state.SQLState(), state)
	}
	var numbered interface{ Code() int }
	if errors.As(err, &numbered) {
		return fmt.Sprintf("cause=database_error db_code=%d error_type=%T", numbered.Code(), numbered)
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return fmt.Sprintf("cause=os_error errno=%d os_error=%q", errno, errno.Error())
	}
	for errors.Unwrap(err) != nil {
		err = errors.Unwrap(err)
	}
	return fmt.Sprintf("cause=unexpected_error error_type=%T", err)
}
