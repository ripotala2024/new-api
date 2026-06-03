package opsdb

import (
	"context"
	"time"

	"gorm.io/gorm"
)

type AlertHistoryRow struct {
	RuleId   int64
	Ts       time.Time
	Channel  string
	Payload  string
	OK       bool
	ErrMsg   string
	DedupKey string
}

func InsertAlertHistory(ctx context.Context, db *gorm.DB, row AlertHistoryRow) error {
	h := AlertHistory{
		RuleId:   row.RuleId,
		Ts:       row.Ts,
		Channel:  row.Channel,
		Payload:  row.Payload,
		OK:       row.OK,
		ErrMsg:   row.ErrMsg,
		DedupKey: row.DedupKey,
	}
	return db.WithContext(ctx).Create(&h).Error
}

func CountRecentOK(ctx context.Context, db *gorm.DB, dedupKey string, windowSec int) (int64, error) {
	since := time.Now().Add(-time.Duration(windowSec) * time.Second)
	var count int64
	err := db.WithContext(ctx).Model(&AlertHistory{}).
		Where("dedup_key = ? AND ts > ? AND ok = true", dedupKey, since).
		Count(&count).Error
	return count, err
}
