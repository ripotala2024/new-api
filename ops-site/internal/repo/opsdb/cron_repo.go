package opsdb

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// InsertRunning 插入一条 status=running 的记录，返回自增 id
func InsertRunning(ctx context.Context, db *gorm.DB, jobID string) (int64, error) {
	row := &CronRunHistory{
		JobId:     jobID,
		StartedAt: time.Now().UTC(),
		Status:    "running",
	}
	if err := db.WithContext(ctx).Create(row).Error; err != nil {
		return 0, err
	}
	return row.Id, nil
}

// MarkFinished 更新同一行的完成状态
func MarkFinished(ctx context.Context, db *gorm.DB, id int64, status, errMsg string) error {
	now := time.Now().UTC()
	return db.WithContext(ctx).Model(&CronRunHistory{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"finished_at": now,
			"status":      status,
			"err_msg":     errMsg,
		}).Error
}

// ReconcileOrphanRunning 启动期把所有 status=running 的孤儿行改为 fail，返回影响行数
func ReconcileOrphanRunning(ctx context.Context, db *gorm.DB) (int64, error) {
	result := db.WithContext(ctx).Model(&CronRunHistory{}).
		Where("status = ?", "running").
		Updates(map[string]any{
			"status":  "fail",
			"err_msg": "process exited before finish (reconciled)",
		})
	return result.RowsAffected, result.Error
}

// ListByJob 按 job_id 倒序分页查询历史记录
func ListByJob(ctx context.Context, db *gorm.DB, jobID string, limit, offset int) ([]CronRunHistory, int64, error) {
	var rows []CronRunHistory
	var total int64
	q := db.WithContext(ctx).Model(&CronRunHistory{})
	if jobID != "" {
		q = q.Where("job_id = ?", jobID)
	}
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := q.Order("started_at DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// LatestNByJob 查询某 job 最近 n 条记录的 status（用于判断连续失败）
func LatestNByJob(ctx context.Context, db *gorm.DB, jobID string, n int) ([]string, error) {
	var statuses []string
	err := db.WithContext(ctx).Model(&CronRunHistory{}).
		Where("job_id = ?", jobID).
		Order("started_at DESC").
		Limit(n).
		Pluck("status", &statuses).Error
	return statuses, err
}
