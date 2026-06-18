package dashboard

import (
	"context"
	"log/slog"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// AggJob 周期聚合渠道健康并落库，附带保留期清理。
type AggJob struct {
	store     *Store
	up        upstream.Upstream
	windowSec int
	retainSec int64 // 快照保留期(秒)，超期清理；<=0 不清理
	logger    *slog.Logger
	now       func() int64 // 可注入，测试用
}

func (j *AggJob) nowSec() int64 {
	if j.now != nil {
		return j.now()
	}
	return time.Now().Unix()
}

// runOnce 聚合一次并落库；故障隔离：上游错误记日志但不向上抛（避免拖垮调度器）。
func (j *AggJob) runOnce(ctx context.Context) error {
	ts := j.nowSec()
	snap, err := Aggregate(ctx, j.up, j.windowSec, ts)
	if err != nil {
		if j.logger != nil {
			j.logger.Error("dashboard: aggregate failed", "err", err)
		}
		return nil
	}
	if _, err := j.store.InsertSnapshot(ctx, snap); err != nil {
		if j.logger != nil {
			j.logger.Error("dashboard: insert snapshot failed", "err", err)
		}
		return nil
	}
	if j.retainSec > 0 {
		if _, err := j.store.PruneBefore(ctx, ts-j.retainSec); err != nil && j.logger != nil {
			j.logger.Warn("dashboard: prune failed", "err", err)
		}
	}
	j.collectChannel5min(ctx, ts)
	return nil
}

// channelAggIntervalSec 是按渠道采集的增量窗口（5min）：5min 点存"本周期增量"，
// 使 RollupDaily 的 SUM 不会因窗口重叠翻倍。
const channelAggIntervalSec = 300

// collectChannel5min 按渠道拉 [ts-300, ts) 增量计数并写 5min 表。
// 故障隔离：失败仅记日志，不影响主健康快照。
func (j *AggJob) collectChannel5min(ctx context.Context, ts int64) {
	counts, err := AggregateChannelCounts(ctx, j.up, ts-channelAggIntervalSec, ts)
	if err != nil {
		if j.logger != nil {
			j.logger.Warn("dashboard: channel counts failed", "err", err)
		}
		return
	}
	if err := j.store.InsertChannel5min(ctx, ts, counts); err != nil && j.logger != nil {
		j.logger.Warn("dashboard: insert 5min failed", "err", err)
	}
}
