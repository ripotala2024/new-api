package dashboard

import (
	"context"
	"log/slog"
	"time"
)

// RollupJob 每日把昨天的 5min 快照汇总进 channel_daily，并按保留期清理两层表。
type RollupJob struct {
	store          *Store
	retain5minSec  int64 // 5min 表保留期(秒)
	retainDailySec int64 // 天表保留期(秒)
	logger         *slog.Logger
	now            func() int64 // 可注入，测试用
}

func (j *RollupJob) nowSec() int64 {
	if j.now != nil {
		return j.now()
	}
	return time.Now().Unix()
}

// dayStartLocal 返回 ts 所在本地自然日零点（与主站 logs.created_at 本地时区对齐）。
func dayStartLocal(ts int64) int64 {
	t := time.Unix(ts, 0)
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location()).Unix()
}

// runOnce 汇总昨天 + 清理。故障隔离：错误记日志不上抛。
func (j *RollupJob) runOnce(ctx context.Context) error {
	now := j.nowSec()
	todayStart := dayStartLocal(now)
	yStart := todayStart - 86400

	if err := j.store.RollupDaily(ctx, yStart, todayStart); err != nil {
		if j.logger != nil {
			j.logger.Error("dashboard: rollup daily failed", "err", err)
		}
		return nil
	}
	if j.retain5minSec > 0 {
		if _, err := j.store.PruneChannel5minBefore(ctx, now-j.retain5minSec); err != nil && j.logger != nil {
			j.logger.Warn("dashboard: prune 5min failed", "err", err)
		}
	}
	if j.retainDailySec > 0 {
		if _, err := j.store.PruneChannelDailyBefore(ctx, dayStartLocal(now-j.retainDailySec)); err != nil && j.logger != nil {
			j.logger.Warn("dashboard: prune daily failed", "err", err)
		}
	}
	return nil
}
