package alert

import (
	"context"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func IsSuppressed(ctx context.Context, db *gorm.DB, dedupKey string, windowSec int) (bool, error) {
	count, err := opsdb.CountRecentOK(ctx, db, dedupKey, windowSec)
	return count > 0, err
}
