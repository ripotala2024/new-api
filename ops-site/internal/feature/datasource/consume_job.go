package datasource

import (
	"context"
	"log/slog"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

const (
	consumeRetentionDays int64 = 35 // 消耗明细保留窗口，须 ≥ 当月最大天数
	// consumeWindowSecs 单次采集回溯窗口（秒）。上游 /api/data/self 硬性要求
	// end-start ≤ 2592000（30天，严格大于才拒绝），故取上限值，跨度恰好 2592000 通过。
	consumeWindowSecs int64 = 2592000
)

// ConsumeJob 采集上游真实消耗：每 target 拉 /api/data/self(按天) 与 /api/user/self(累计)，写本地缓存。
// 仅处理 enabled 且 site_type==new-api 的站点；单站失败隔离，不影响其余。
type ConsumeJob struct {
	store         *datasourcestore.Store
	dailyFn       consumeDailyFunc
	totalFn       consumeTotalFunc
	now           nowFunc
	logger        *slog.Logger
	retentionDays int64
}

func (j *ConsumeJob) nowSec() int64 {
	if j.now != nil {
		return j.now()
	}
	return nowSecUpstream()
}

// runOnce 采集全部启用站点，然后清理过期按天消耗。
func (j *ConsumeJob) runOnce(ctx context.Context) error {
	targets, err := j.store.ListEnabledUpstream(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		if t.SiteType != "new-api" {
			continue // 预留类型跳过，不发上游调用
		}
		j.collectTarget(ctx, t)
	}
	retention := j.retentionDays
	if retention <= 0 {
		retention = consumeRetentionDays
	}
	beforeDate := dayStringUpstream(j.nowSec() - retention*86400)
	if _, err := j.store.PurgeDailyConsumeBefore(ctx, beforeDate); err != nil && j.logger != nil {
		j.logger.Warn("purge daily consume failed", "err", err)
	}
	return nil
}

// PollByID 即时采集单站（新增/导入后触发）。未启用/非 new-api/不存在则静默跳过。
// 满足 upstreamHandler 的 upstreamPoller 接口。
func (j *ConsumeJob) PollByID(ctx context.Context, id int64) {
	t, err := j.store.GetUpstream(ctx, id)
	if err != nil {
		return
	}
	if !t.Enabled || t.SiteType != "new-api" {
		return
	}
	j.collectTarget(ctx, t)
}

// collectTarget 采集单站：拉按天消耗逐天 upsert + 拉累计总消耗 upsert。失败仅记日志。
func (j *ConsumeJob) collectTarget(ctx context.Context, t datasourcestore.UpstreamTarget) {
	now := j.nowSec()
	// 窗口以 now 为终点回溯满 30 天上限，跨度恰为 2592000，含今日；
	// 起点若从当天 0 点回溯会额外叠加「今天已过时间」导致越界被整窗拒绝。
	start := now - consumeWindowSecs
	days, err := j.dailyFn(ctx, t.BaseURL, t.SK, t.UserID, start, now)
	if err != nil {
		if j.logger != nil {
			j.logger.Warn("consume daily query failed", "target", t.Name, "err", err)
		}
	} else {
		for _, d := range days {
			if e := j.store.UpsertDailyConsume(ctx, t.ID, d.Date, d.QuotaUSD); e != nil && j.logger != nil {
				j.logger.Warn("upsert daily consume failed", "target", t.Name, "err", e)
			}
		}
	}
	total, err := j.totalFn(ctx, t.BaseURL, t.SK, t.UserID)
	if err != nil {
		if j.logger != nil {
			j.logger.Warn("consume total query failed", "target", t.Name, "err", err)
		}
		return
	}
	if e := j.store.UpsertConsumeTotal(ctx, t.ID, total, now); e != nil && j.logger != nil {
		j.logger.Warn("upsert consume total failed", "target", t.Name, "err", e)
	}
}
