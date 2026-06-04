package erroraggr

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"gorm.io/gorm"
)

// RawError 原始错误记录（从数据源提取）
type RawError struct {
	ChannelID int64
	ErrorCode string
	Timestamp time.Time
	Sample    string
	Source    string // 'mainstation' | 'probe'
}

// ErrorSource 错误数据源接口
type ErrorSource interface {
	FetchSince(ctx context.Context, since, until time.Time) ([]RawError, error)
}

// Dependencies job 依赖注入
type Dependencies struct {
	DB            *gorm.DB
	Source        ErrorSource
	// Aggregator    *Aggregator // TODO: uncomment when Aggregator is implemented
	WatermarkRepo *opsdb.CronWatermarkRepo
	// ErrorRepo     *opsdb.ErrorAggregationRepo // TODO: uncomment when ErrorAggregationRepo is implemented
}
