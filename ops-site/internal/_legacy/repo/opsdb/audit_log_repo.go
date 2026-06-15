package opsdb

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// InsertAuditLog 落一条 audit 行，GORM 自动回填 row.Id。
func InsertAuditLog(ctx context.Context, db *gorm.DB, row *AuditLog) error {
	return db.WithContext(ctx).Create(row).Error
}

// ListAuditLogsFilter 过滤参数，指针字段表示"未指定"。
type ListAuditLogsFilter struct {
	Actor      *string
	ActorKind  *string // "user" | "auto" | "system"
	ObjectType *string
	ObjectID   *string
	Action     *string
	From       *time.Time
	To         *time.Time
	Limit      int
	Offset     int
}

// ListAuditLogs 三维过滤分页查询，固定 ORDER BY ts DESC, id DESC。
func ListAuditLogs(ctx context.Context, db *gorm.DB, f ListAuditLogsFilter) (items []AuditLog, total int64, err error) {
	q := db.WithContext(ctx).Model(&AuditLog{})

	if f.Actor != nil {
		q = q.Where("actor = ?", *f.Actor)
	}
	if f.ActorKind != nil {
		switch *f.ActorKind {
		case "user":
			q = q.Where("actor LIKE ?", "ops-site:user:%")
		case "auto":
			q = q.Where("actor LIKE ?", "ops-site:auto%")
		case "system":
			q = q.Where("actor = ?", "ops-site:system")
		}
	}
	if f.ObjectType != nil {
		q = q.Where("object_type = ?", *f.ObjectType)
	}
	if f.ObjectID != nil {
		q = q.Where("object_id = ?", *f.ObjectID)
	}
	if f.Action != nil {
		q = q.Where("action = ?", *f.Action)
	}
	if f.From != nil {
		q = q.Where("ts >= ?", *f.From)
	}
	if f.To != nil {
		q = q.Where("ts <= ?", *f.To)
	}

	if err = q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	limit := f.Limit
	if limit <= 0 || limit > 50 {
		limit = 50
	}
	err = q.Order("ts DESC, id DESC").Limit(limit).Offset(f.Offset).Find(&items).Error
	return items, total, err
}
