// Package scheduler 负责"何时检测"与"单次检测的状态机"。
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/QuantumNous/new-api/cctest-probe/internal/cctest"
	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// backoffBase 是平台侧失败的退避基数，按指数增长。
//
// 必须有上限（由 MaxRetries 约束）：spec §2.4 明确不做预算熔断，
// 无限重试会把"某档 sk 失效"放大成持续烧 credit。
const backoffBase = time.Second

// Runner 执行单次检测的完整状态机：发起 → 轮询 → 落库。
//
// 这是个深模块：对外三个方法，内部承担异步两段式、退避重试、超时止损、
// 失败分类、以及"重启后绝不重发已付费任务"的全部复杂度。
type Runner struct {
	client *cctest.Client
	store  *store.Store
	live   SnapshotSource
	logger *slog.Logger

	// now 与 sleep 可注入，让超时与退避在测试中确定可控。
	now   func() int64
	sleep func(context.Context, time.Duration) error
}

// NewRunner 构造 Runner。
//
// 取 SnapshotSource 而非固定 Config：档位模型清单与 token 审计开关可被
// 管理员改动，一次检测要用发起那一刻的配置。
func NewRunner(c *cctest.Client, s *store.Store, live SnapshotSource, logger *slog.Logger) *Runner {
	return &Runner{
		client: c,
		store:  s,
		live:   live,
		logger: logger,
		now:    func() int64 { return time.Now().Unix() },
		sleep:  sleepCtx,
	}
}

// cfg 返回当前生效配置。
//
// 单次检测内多次调用会各自取快照，中途被改动的话参数可能不一致。实践上
// 可接受：这些参数（超时、轮询间隔、重试次数）都不在可覆盖范围内，
// 而可覆盖的那些（模型、节奏）在检测开始时就已取定。
func (r *Runner) cfg() *config.Config { return r.live.Current().Cfg }

func sleepCtx(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// RunOnce 执行一次完整检测。**会消耗 1 credit 与目标站的真实 token。**
func (r *Runner) RunOnce(ctx context.Context, tierID, model, depth string) error {
	tier, ok := r.findTier(tierID)
	if !ok {
		return fmt.Errorf("未知档位 %q", tierID)
	}
	// 在花钱之前定出 provider：无法归类说明配置有问题，此时发起检测
	// 只会得到按 claude 流程测 GPT 模型这种失真结果。
	provider, cleanModel, err := config.ResolveProvider(model)
	if err != nil {
		return fmt.Errorf("档位 %q: %w", tierID, err)
	}

	runID, err := r.store.CreateRun(ctx, &store.Run{
		TierID:    tierID,
		Model:     model,
		Depth:     depth,
		Provider:  provider,
		Status:    store.StatusPending,
		StartedAt: r.now(),
	})
	if err != nil {
		return err
	}

	taskID, err := r.startWithRetry(ctx, tier, cleanModel, provider, depth)
	if err != nil {
		// 发起失败属平台侧：我们的监控没跑成，与目标站质量无关。
		if ferr := r.store.FailRun(ctx, runID, store.FailurePlatform, err.Error(), r.now()); ferr != nil {
			r.logger.Error("记录发起失败时出错", "run_id", runID, "err", ferr)
		}
		return err
	}
	if err := r.store.MarkRunning(ctx, runID, taskID); err != nil {
		return err
	}

	return r.pollUntilTerminal(ctx, runID, taskID, r.now())
}

// startWithRetry 发起检测，平台侧失败按指数退避重试到 MaxRetries 次。
func (r *Runner) startWithRetry(ctx context.Context, tier config.Tier, model, provider, depth string) (string, error) {
	cfg := r.cfg()
	req := cctest.CheckRequest{
		URL:      cfg.TargetURL,
		APIKey:   tier.SK,
		Model:    model,
		Provider: provider,
	}
	switch depth {
	case store.DepthShallow:
		req.AttributionOnly = true
	case store.DepthDeep:
		// 跟随配置而非恒为 true：token 审计要多跑一轮请求，
		// 关掉时 cctest 不返回 tokenAudit，页面上倍率/缓存命中也不显示。
		req.CheckTokenUsage = cfg.Schedule.Deep.CheckTokenUsage
	default:
		return "", fmt.Errorf("未知检测深度 %q", depth)
	}

	var lastErr error
	for attempt := 0; attempt <= cfg.CCTest.MaxRetries; attempt++ {
		if attempt > 0 {
			if err := r.sleep(ctx, backoffBase<<uint(attempt-1)); err != nil {
				return "", err
			}
		}
		taskID, err := r.client.StartCheck(ctx, req)
		if err == nil {
			return taskID, nil
		}
		lastErr = err
		if !isRetryable(err) {
			break
		}
	}
	return "", fmt.Errorf("发起检测失败: %w", lastErr)
}

// isRetryable 判断平台侧错误是否值得重试。
// 4xx 是我们的请求有问题（key 错、参数错），重试不会变好，只会白等。
func isRetryable(err error) bool {
	var apiErr *cctest.APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode >= 500
	}
	// 传输层错误（网络抖动、超时）值得重试。
	return true
}

// pollUntilTerminal 轮询到任务终态，按 §5.3 分类落库。
func (r *Runner) pollUntilTerminal(ctx context.Context, runID int64, taskID string, startedAt int64) error {
	cfg := r.cfg()
	deadline := startedAt + int64(cfg.CCTest.TaskTimeout.Seconds())
	consecutiveErrs := 0

	for {
		if r.now() >= deadline {
			msg := fmt.Sprintf("任务 %s 超过 %s 未完成", taskID, cfg.CCTest.TaskTimeout)
			if err := r.store.FailRun(ctx, runID, store.FailureTimeout, msg, r.now()); err != nil {
				return err
			}
			return errors.New(msg)
		}

		res, err := r.client.GetResult(ctx, taskID)
		if err != nil {
			var apiErr *cctest.APIError
			// taskID 失效：cctest 侧已无此任务，继续轮询没有意义。
			// 收尾为平台错误，避免留下永久 running 的僵尸记录。
			if errors.As(err, &apiErr) && apiErr.IsNotFound() {
				return r.store.FailRun(ctx, runID, store.FailurePlatform,
					fmt.Sprintf("任务 %s 在 cctest 侧已不存在", taskID), r.now())
			}
			consecutiveErrs++
			if consecutiveErrs > cfg.CCTest.MaxRetries {
				return r.store.FailRun(ctx, runID, store.FailurePlatform, err.Error(), r.now())
			}
			if serr := r.sleep(ctx, backoffBase<<uint(consecutiveErrs-1)); serr != nil {
				return serr
			}
			continue
		}
		consecutiveErrs = 0

		if res.IsTerminal() {
			return r.store.CompleteRun(ctx, runID, res, r.now())
		}
		if err := r.sleep(ctx, cfg.CCTest.PollInterval); err != nil {
			return err
		}
	}
}

// Resume 重启后接管在途任务。
//
// 只轮询，绝不重发：credit 在 StartCheck 成功时就已经扣掉，重新发起等于
// 白花一次钱，而结果本来是能取回的。
func (r *Runner) Resume(ctx context.Context) error {
	// 先清上次进程被 kill 留下的悬挂记录，避免对它们做无意义的轮询。
	cutoff := r.now() - int64(r.cfg().CCTest.TaskTimeout.Seconds())
	staleIDs, err := r.store.StaleRunningIDs(ctx, cutoff)
	if err != nil {
		return err
	}
	stale := make(map[int64]bool, len(staleIDs))
	for _, id := range staleIDs {
		stale[id] = true
		if err := r.store.FailRun(ctx, id, store.FailureTimeout,
			"进程重启时发现该任务已超时", r.now()); err != nil {
			return err
		}
	}

	inFlight, err := r.store.ListInFlight(ctx)
	if err != nil {
		return err
	}
	for _, run := range inFlight {
		if stale[run.ID] {
			continue
		}
		// 没有 taskID 说明上次在 StartCheck 之前就崩了，没花 credit，
		// 直接收尾即可，等下一个 cron 周期重新发起。
		if run.CCTestTaskID == "" {
			if err := r.store.FailRun(ctx, run.ID, store.FailurePlatform,
				"进程重启时该任务尚未取得 taskId", r.now()); err != nil {
				return err
			}
			continue
		}
		r.logger.Info("恢复在途检测", "run_id", run.ID, "tier", run.TierID,
			"model", run.Model, "task_id", run.CCTestTaskID)
		if err := r.pollUntilTerminal(ctx, run.ID, run.CCTestTaskID, r.now()); err != nil {
			// 单条恢复失败不该阻断其余任务。
			r.logger.Warn("恢复检测失败", "run_id", run.ID, "err", err)
		}
	}
	return nil
}

func (r *Runner) findTier(tierID string) (config.Tier, bool) {
	for _, t := range r.cfg().Tiers {
		if t.ID == tierID {
			return t, true
		}
	}
	return config.Tier{}, false
}
