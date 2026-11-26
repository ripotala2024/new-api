package model

import (
	"context"
	"errors"

	"github.com/QuantumNous/new-api/common"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrBillExportBusy     = errors.New("当前日志源已有账单任务，请稍后再试")
	ErrBillExportCanceled = errors.New("账单任务已取消")
	ErrBillLogIncomplete  = errors.New("日志保留范围已变化，请重试并确认当前保留范围")
	ErrBillLogCleanupBusy = errors.New("账单正在读取该账期，暂不能清理这部分日志")
)

// SystemTask's status and lease are authoritative. A new SystemTask is created
// for each attempt; the bill keeps only the latest attempt and the committed snapshot.
type BillExport struct {
	ID              string `gorm:"type:varchar(64);primaryKey"`
	CreatorID       int    `gorm:"index:idx_bill_owner_condition,priority:1"`
	ConditionHash   string `gorm:"type:varchar(64);index:idx_bill_owner_condition,priority:2"`
	SourceKey       string `gorm:"type:varchar(64)"`
	SeriesID        string `gorm:"type:varchar(64);uniqueIndex:idx_bill_series_version,priority:1"`
	Version         int    `gorm:"uniqueIndex:idx_bill_series_version,priority:2"`
	StartAt         int64
	EndAt           int64
	CreatedAt       int64      `gorm:"index"`
	Scope           string     `gorm:"type:text"`
	TaskID          string     `gorm:"type:varchar(64);uniqueIndex"`
	Task            SystemTask `gorm:"foreignKey:TaskID;references:TaskID;-:migration"`
	CancelRequested bool
	SnapshotTaskID  string `gorm:"type:varchar(64)"`
	SnapshotAt      int64
	Artifacts       string `gorm:"type:text"`
	ExpiresAt       int64  `gorm:"index"`
}

// This watermark is advanced before application-driven log deletion. It must
// not be inferred from MIN(created_at): even an empty period may be complete.
type BillLogCoverage struct {
	ID           int `gorm:"primaryKey;autoIncrement:false"`
	RetainedFrom int64
}

type BillExportProgress struct {
	Phase         string `json:"phase"`
	CurrentDate   string `json:"current_date,omitempty"`
	DaysCompleted int    `json:"days_completed"`
	RowsProcessed int64  `json:"rows_processed"`
}

type BillExportTaskPayload struct {
	BillID string `json:"bill_id"`
}

func GetBillExport(ctx context.Context, id string) (*BillExport, error) {
	var bill BillExport
	if err := DB.WithContext(ctx).Preload("Task").First(&bill, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &bill, nil
}

func ListBillExports(ctx context.Context, owner int) ([]BillExport, error) {
	bills := make([]BillExport, 0)
	err := DB.WithContext(ctx).Preload("Task").Where("creator_id = ?", owner).
		Order("created_at DESC, version DESC, id DESC").Limit(50).Find(&bills).Error
	return bills, err
}

func FindReusableBillExport(ctx context.Context, owner int, condition string, now int64) (*BillExport, error) {
	var bill BillExport
	err := DB.WithContext(ctx).Preload("Task").
		Joins("JOIN system_tasks ON system_tasks.task_id = bill_exports.task_id").
		Where("bill_exports.creator_id = ? AND bill_exports.condition_hash = ? AND bill_exports.expires_at > ? AND system_tasks.status = ?", owner, condition, now, SystemTaskStatusSucceeded).
		Order("bill_exports.created_at DESC, bill_exports.version DESC").Take(&bill).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &bill, err
}

func GetActiveBillExport(ctx context.Context) (*BillExport, error) {
	var bill BillExport
	err := DB.WithContext(ctx).Preload("Task").
		Joins("JOIN system_tasks ON system_tasks.task_id = bill_exports.task_id").
		Where("system_tasks.type = ? AND system_tasks.status IN ?", SystemTaskTypeBillExport, activeSystemTaskStatuses()).Take(&bill).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &bill, err
}

// QueueBillExport commits the job and its scheduler row together. A retry CASes
// the previous attempt ID; regeneration gets a new bill ID in the same series.
func QueueBillExport(ctx context.Context, bill *BillExport, retryTaskID string) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		task, err := createSystemTask(tx, SystemTaskTypeBillExport, BillExportTaskPayload{BillID: bill.ID}, BillExportProgress{Phase: "pending"})
		if err != nil {
			return err
		}
		if retryTaskID != "" {
			result := tx.Model(&BillExport{}).Where("id = ? AND task_id = ?", bill.ID, retryTaskID).
				Updates(map[string]any{"task_id": task.TaskID, "cancel_requested": false, "scope": bill.Scope})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrBillExportBusy
			}
		} else {
			var version int
			if err := tx.Model(&BillExport{}).Where("series_id = ?", bill.SeriesID).Select("COALESCE(MAX(version), 0)").Scan(&version).Error; err != nil {
				return err
			}
			bill.TaskID = task.TaskID
			bill.Version = version + 1
			if err := tx.Omit("Task").Create(bill).Error; err != nil {
				return err
			}
		}
		bill.TaskID, bill.Task, bill.CancelRequested = task.TaskID, *task, false
		return nil
	})
}

func RequestBillExportCancel(ctx context.Context, bill *BillExport) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&SystemTask{}).Where("task_id = ? AND status = ?", bill.TaskID, SystemTaskStatusPending).
			Updates(map[string]any{"status": SystemTaskStatusCanceled, "active_key": nil, "updated_at": common.GetTimestamp()})
		if result.Error != nil || result.RowsAffected == 1 {
			return result.Error
		}
		// Keep the lease and active key until the worker actually closes its snapshot.
		return tx.Model(&BillExport{}).Where("id = ? AND task_id = ?", bill.ID, bill.TaskID).
			Where("EXISTS (SELECT 1 FROM system_tasks WHERE system_tasks.task_id = bill_exports.task_id AND system_tasks.status = ?)", SystemTaskStatusRunning).
			Update("cancel_requested", true).Error
	})
}

func BillExportCancelRequested(ctx context.Context, id, taskID string) (bool, error) {
	var bill BillExport
	err := DB.WithContext(ctx).Select("cancel_requested").Where("id = ? AND task_id = ?", id, taskID).Take(&bill).Error
	return bill.CancelRequested, err
}

func SaveBillExportSnapshot(ctx context.Context, id, taskID, runnerID string, at int64) error {
	result := DB.WithContext(ctx).Model(&BillExport{}).
		Where("id = ? AND task_id = ? AND cancel_requested = ?", id, taskID, false).
		Where("EXISTS (SELECT 1 FROM system_task_locks WHERE system_task_locks.task_id = bill_exports.task_id AND locked_by = ? AND locked_until >= ?)", runnerID, common.GetTimestamp()).
		Updates(map[string]any{"snapshot_task_id": taskID, "snapshot_at": at})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrSystemTaskLockLost
	}
	return nil
}

func PublishBillExport(id, taskID, runnerID string, artifacts string, expiresAt int64) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := finishSystemTask(tx, taskID, runnerID, SystemTaskStatusSucceeded, nil, ""); err != nil {
			return err
		}
		result := tx.Model(&BillExport{}).Where("id = ? AND task_id = ? AND cancel_requested = ?", id, taskID, false).
			Updates(map[string]any{"artifacts": artifacts, "expires_at": expiresAt})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrBillExportCanceled
		}
		return nil
	})
}

func BillLogRetainedFrom(ctx context.Context) (int64, error) {
	var coverage BillLogCoverage
	err := DB.WithContext(ctx).Take(&coverage, "id = ?", 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil
	}
	return coverage.RetainedFrom, err
}

func PrepareBillLogCleanup(ctx context.Context, target int64) error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return nil
	}
	active, err := GetActiveBillExport(ctx)
	if err != nil {
		return err
	}
	if active != nil && active.StartAt < target && active.SnapshotTaskID == "" {
		return ErrBillLogCleanupBusy
	}
	// If enqueue races this check, extraction also checks the watermark before
	// reading and after closing its snapshot. A deletion cannot silently truncate it.
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&BillLogCoverage{ID: 1, RetainedFrom: target}).Error; err != nil {
			return err
		}
		return tx.Model(&BillLogCoverage{}).Where("id = ? AND retained_from < ?", 1, target).Update("retained_from", target).Error
	})
}
