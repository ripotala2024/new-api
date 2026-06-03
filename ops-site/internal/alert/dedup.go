package alert

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func IsSuppressed(ctx context.Context, db *gorm.DB, dedupKey string, windowSec int) (bool, error) {
	since := time.Now().Add(-time.Duration(windowSec) * time.Second)
	var count int64
	err := db.WithContext(ctx).Model(&opsdb.AlertHistory{}).
		Where("dedup_key = ? AND ts > ? AND ok = true", dedupKey, since).
		Count(&count).Error
	return count > 0, err
}
