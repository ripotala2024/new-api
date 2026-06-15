package erroraggr

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/cron"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// MainStationJob 主站错误聚合 job
type MainStationJob struct {
	deps Dependencies
}

func NewMainStationJob(deps Dependencies) *MainStationJob {
	return &MainStationJob{deps: deps}
}

func (j *MainStationJob) Run(ctx context.Context) error {
	jobName := "mainstation_error_aggregation"

	// 1. 获取 watermark
	wm, err := j.deps.WatermarkRepo.Get(ctx, jobName)
	if err != nil {
		return fmt.Errorf("get watermark: %w", err)
	}

	now := time.Now()

	// 2. 拉取增量日志（主站 PG，不在事务内）
	rawErrors, err := j.deps.Source.FetchSince(ctx, wm.LastTs, now)
	if err != nil {
		return fmt.Errorf("fetch logs: %w", err)
	}

	// 无新数据，仍推进 watermark
	if len(rawErrors) == 0 {
		return j.deps.WatermarkRepo.UpdateInTx(j.deps.DB, jobName, now)
	}

	// 3. 聚合（内存操作）
	aggregated := Aggregate(rawErrors, j.deps.WindowMinutes)

	// 4. 事务写入本地 SQLite（upsert + watermark 更新）
	return j.deps.DB.Transaction(func(tx *gorm.DB) error {

		// 4.1 批量 upsert error_aggregation
		for _, agg := range aggregated {
			windowEnd := agg.WindowStart.Add(time.Duration(j.deps.WindowMinutes) * time.Minute)
			record := &opsdb.ErrorAggregation{
				ChannelID:   int(agg.ChannelID),
				ErrorCode:   agg.ErrorCode,
				WindowStart: agg.WindowStart,
				WindowEnd:   windowEnd,
				Count:       agg.Count,
				Sample:      agg.LatestSample,
				Source:      agg.Source,
			}
			if err := j.deps.ErrorRepo.UpsertInTx(tx, record); err != nil {
				return fmt.Errorf("upsert aggregation: %w", err)
			}
		}

		// 4.2 推进 watermark（和 upsert 在同一事务）
		return j.deps.WatermarkRepo.UpdateInTx(tx, jobName, now)
	})
}

// ProbeJob 探活错误聚合 job
type ProbeJob struct {
	deps Dependencies
}

func NewProbeJob(deps Dependencies) *ProbeJob {
	return &ProbeJob{deps: deps}
}

func (j *ProbeJob) Run(ctx context.Context) error {
	jobName := "probe_error_aggregation"

	// 逻辑与 MainStationJob 相同
	wm, err := j.deps.WatermarkRepo.Get(ctx, jobName)
	if err != nil {
		return fmt.Errorf("get watermark: %w", err)
	}

	now := time.Now()

	rawErrors, err := j.deps.Source.FetchSince(ctx, wm.LastTs, now)
	if err != nil {
		return fmt.Errorf("fetch probe errors: %w", err)
	}

	if len(rawErrors) == 0 {
		return j.deps.WatermarkRepo.UpdateInTx(j.deps.DB, jobName, now)
	}

	aggregated := Aggregate(rawErrors, j.deps.WindowMinutes)

	return j.deps.DB.Transaction(func(tx *gorm.DB) error {

		for _, agg := range aggregated {
			windowEnd := agg.WindowStart.Add(time.Duration(j.deps.WindowMinutes) * time.Minute)
			record := &opsdb.ErrorAggregation{
				ChannelID:   int(agg.ChannelID),
				ErrorCode:   agg.ErrorCode,
				WindowStart: agg.WindowStart,
				WindowEnd:   windowEnd,
				Count:       agg.Count,
				Sample:      agg.LatestSample,
				Source:      agg.Source,
			}
			if err := j.deps.ErrorRepo.UpsertInTx(tx, record); err != nil {
				return fmt.Errorf("upsert aggregation: %w", err)
			}
		}

		return j.deps.WatermarkRepo.UpdateInTx(tx, jobName, now)
	})
}

// RegisterMainStationErrorAggregationJob 注册主站错误聚合 job
func RegisterMainStationErrorAggregationJob(deps Dependencies) error {
	job := NewMainStationJob(deps)
	return cron.RegisterJob(cron.JobSpec{
		Name:     "mainstation_error_aggregation",
		Schedule: "*/5 * * * *", // 每 5 分钟
		Run:      job.Run,
		OnError:  cron.AlertOnConsecutiveFailures(3),
		Timeout:  120 * time.Second,
	})
}

// RegisterProbeErrorAggregationJob 注册探活错误聚合 job
func RegisterProbeErrorAggregationJob(deps Dependencies) error {
	job := NewProbeJob(deps)
	return cron.RegisterJob(cron.JobSpec{
		Name:     "probe_error_aggregation",
		Schedule: "*/5 * * * *",
		Run:      job.Run,
		OnError:  cron.AlertOnConsecutiveFailures(3),
		Timeout:  60 * time.Second,
	})
}
