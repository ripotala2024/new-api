package erroraggr

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type mockSource struct {
	data []RawError
	err  error
}

func (m *mockSource) FetchSince(ctx context.Context, since, until time.Time) ([]RawError, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.data, nil
}

func setupJobTestDB(t *testing.T) *gorm.DB {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	err = db.AutoMigrate(&opsdb.ErrorAggregation{}, &opsdb.CronWatermark{})
	require.NoError(t, err)

	// 创建 UNIQUE 索引（ON CONFLICT 依赖）
	err = db.Exec(`CREATE UNIQUE INDEX idx_error_aggr_unique
		ON error_aggregation(channel_id, error_code, window_start, source)`).Error
	require.NoError(t, err)

	return db
}

func TestMainStationJob_Run_Success(t *testing.T) {
	db := setupJobTestDB(t)

	// 准备 mock 数据
	ts := time.Now()
	mockData := []RawError{
		{ChannelID: 90, ErrorCode: "timeout", Timestamp: ts, Sample: "err1", Source: "mainstation"},
		{ChannelID: 90, ErrorCode: "timeout", Timestamp: ts, Sample: "err2", Source: "mainstation"},
	}

	deps := Dependencies{
		DB:            db,
		Source:        &mockSource{data: mockData},
		WindowMinutes: 5,
		WatermarkRepo: opsdb.NewCronWatermarkRepo(db),
		ErrorRepo:     opsdb.NewErrorAggregationRepo(db),
	}

	job := NewMainStationJob(deps)
	err := job.Run(context.Background())
	require.NoError(t, err)

	// 验证聚合结果
	var count int64
	db.Model(&opsdb.ErrorAggregation{}).Count(&count)
	assert.Equal(t, int64(1), count)

	var agg opsdb.ErrorAggregation
	db.First(&agg)
	assert.Equal(t, int64(90), int64(agg.ChannelID))
	assert.Equal(t, "timeout", agg.ErrorCode)
	assert.Equal(t, "mainstation", agg.Source)
	assert.Equal(t, 2, agg.Count)

	// 验证 watermark 推进
	wm, err := deps.WatermarkRepo.Get(context.Background(), "mainstation_error_aggregation")
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now(), wm.LastTs, 2*time.Second)
}

func TestMainStationJob_Run_Idempotent(t *testing.T) {
	db := setupJobTestDB(t)

	ts := time.Now()
	mockData := []RawError{
		{ChannelID: 90, ErrorCode: "timeout", Timestamp: ts, Sample: "err1", Source: "mainstation"},
	}

	deps := Dependencies{
		DB:            db,
		Source:        &mockSource{data: mockData},
		WindowMinutes: 5,
		WatermarkRepo: opsdb.NewCronWatermarkRepo(db),
		ErrorRepo:     opsdb.NewErrorAggregationRepo(db),
	}

	job := NewMainStationJob(deps)

	// 第一次运行
	err := job.Run(context.Background())
	require.NoError(t, err)

	// 第二次运行（模拟重试）
	err = job.Run(context.Background())
	require.NoError(t, err)

	// 验证 count 累加，而非重复插入
	var agg opsdb.ErrorAggregation
	db.First(&agg)
	assert.Equal(t, 2, agg.Count) // 1 + 1 = 2
}
