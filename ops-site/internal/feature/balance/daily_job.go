package balance

import (
	"context"
	"log/slog"
)

const defaultRetentionDays = 7

// DailyJob 日聚合：每小时把当日成功 history 聚合进 balance_daily（幂等 upsert），并清理过期 history。
// 决策 D-BAL-1：jobs 砍 cron，"每日聚合"用"每小时幂等 upsert 当日聚合"实现，等价且不丢实时性。
type DailyJob struct {
	store         *Store
	now           nowFunc
	logger        *slog.Logger
	retentionDays int64
}

// runOnce 跑一轮日聚合 + 清理。
func (j *DailyJob) runOnce(ctx context.Context) error {
	now := j.nowSec()
	today := dayString(now)
	// 当日 00:00 本地时区秒（用 dayString 反推：取今天起点）。
	dayStart := dayStartSec(now)

	targets, err := j.store.ListAllTargets(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		pts, err := j.store.HistorySince(ctx, t.ID, dayStart)
		if err != nil {
			if j.logger != nil {
				j.logger.Warn("daily history fetch failed", "target", t.Name, "err", err)
			}
			continue
		}
		if len(pts) == 0 {
			continue
		}
		balances := make([]float64, len(pts))
		for i, p := range pts {
			balances[i] = p.Balance
		}
		r := ComputeConsume(balances)
		if err := j.store.UpsertDaily(ctx, t.ID, today, r); err != nil && j.logger != nil {
			j.logger.Warn("daily upsert failed", "target", t.Name, "err", err)
		}
	}

	retention := j.retentionDays
	if retention <= 0 {
		retention = defaultRetentionDays
	}
	if _, err := j.store.PurgeHistoryBefore(ctx, now-retention*86400); err != nil && j.logger != nil {
		j.logger.Warn("purge history failed", "err", err)
	}
	return nil
}

func (j *DailyJob) nowSec() int64 {
	if j.now != nil {
		return j.now()
	}
	return nowSec()
}
