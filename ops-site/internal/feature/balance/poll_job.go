package balance

import (
	"context"
	"log/slog"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
)

// queryFunc 查余额函数签名（poll_job 注入，便于测试替换 QueryBalance）。
type queryFunc func(ctx context.Context, baseURL, sk string, userID int64) (float64, error)

// nowFunc 取当前秒级时间（注入便于测试）。
type nowFunc func() int64

// PollJob 5min 采集：遍历 enabled target → 查余额 → 写 history → 状态边沿触发告警。
type PollJob struct {
	store   *Store
	notify  notify.DingTalk
	queryFn queryFunc
	now     nowFunc
	logger  *slog.Logger
}

// runOnce 跑一轮采集。故障隔离：单 target 失败写 ok=0 history 并继续，不影响其余。
func (j *PollJob) runOnce(ctx context.Context) error {
	targets, err := j.store.ListEnabledTargets(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		j.pollTarget(ctx, t)
	}
	return nil
}

// PollByID 即时采集单个 target（供新增/导入后触发，避免干等一个轮询周期）。
// 未启用或不存在则静默跳过。
func (j *PollJob) PollByID(ctx context.Context, id int64) {
	t, err := j.store.GetTarget(ctx, id)
	if err != nil {
		if j.logger != nil {
			j.logger.Warn("balance poll-by-id: target not found", "id", id, "err", err)
		}
		return
	}
	if !t.Enabled {
		return
	}
	j.pollTarget(ctx, t)
}

// pollTarget 采集单个 target：查余额 → 写 history → 状态边沿触发告警。
func (j *PollJob) pollTarget(ctx context.Context, t Target) {
	now := j.nowSec()
	// 取上一条成功点的状态作为 prev（边沿检测，对照 legacy Offset(1)）。
	var prevState string
	if last, ok, e := j.store.LastSuccess(ctx, t.ID); e == nil && ok {
		prevState = StateOf(last.Balance, t.Threshold)
	}

	bal, qErr := j.queryFn(ctx, t.BaseURL, t.SK, t.UserID)
	if qErr != nil {
		_ = j.store.InsertHistory(ctx, HistoryPoint{
			TargetID: t.ID, Balance: 0, OK: false, ErrMsg: qErr.Error(), CheckedAt: now,
		})
		if j.logger != nil {
			j.logger.Warn("balance query failed", "target", t.Name, "err", qErr)
		}
		return
	}
	if err := j.store.InsertHistory(ctx, HistoryPoint{
		TargetID: t.ID, Balance: bal, OK: true, CheckedAt: now,
	}); err != nil {
		if j.logger != nil {
			j.logger.Warn("balance insert history failed", "target", t.Name, "err", err)
		}
		return
	}

	cur := StateOf(bal, t.Threshold)
	if ShouldAlert(prevState, cur) && j.notify != nil {
		if err := j.notify.Send(ctx, alert.BalanceMarkdown(t.Name, bal, t.Threshold)); err != nil && j.logger != nil {
			j.logger.Warn("balance alert send failed", "target", t.Name, "err", err)
		}
	}
}

func (j *PollJob) nowSec() int64 {
	if j.now != nil {
		return j.now()
	}
	return nowSec()
}
