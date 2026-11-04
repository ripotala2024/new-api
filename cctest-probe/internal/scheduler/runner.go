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

// 整次检测收尾为 platform_error 之后的重发策略。
//
// # 与 startWithRetry 是两层不同的重试
//
// startWithRetry 只覆盖"发起这一个 HTTP 调用"，退避 1s/2s，失败后整次检测
// 收尾为 platform_error。这里覆盖的是"整次检测都没跑成"——包含发起耗尽、
// 拿到 taskID 后轮询连续失败、以及 cctest 侧 taskID 已不存在三种。
// 两层都要：秒级退避对付的是瞬时抖动，分钟级退避对付的是平台短时不可用。
//
// # 为什么从 30 秒起步
//
// 平台不可用通常不是毫秒级抖动，1-2 秒后重发大概率撞上同一个故障窗口，
// 只是把一次失败变成三次失败。30 秒是运维可接受的恢复等待下限。
//
// # 为什么重试已扣费的那类
//
// 用户知情选择：platform_error 一律重试，不按扣费状态分叉。轮询失败与
// 404 这两类在 StartCheck 成功时已经扣了 credit，重发等于再花一次钱，
// 故上限压到 3 次——单个组合最坏 4 次付费（约 $1.2 + 4 credit），
// 这是"宁可多花钱也要拿到数据"与"不做预算熔断"之间的折中。
const (
	// platformRetryBase 是首次重试前的等待。
	platformRetryBase = 30 * time.Second
	// platformRetryMax 是重试次数上限，不含首次尝试。
	// 总耗时上界约 30+60+120 = 3.5 分钟，远小于 task_timeout(15m)。
	platformRetryMax = 3
)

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

// RunOnce 执行一次完整检测，平台侧失败时按 30 秒起的指数退避重发。
// **每次尝试都会消耗 1 credit 与目标站的真实 token。**
//
// # 为什么只重试 platform_error
//
// 它是"我们的监控没跑成"，页面上显示「未测到（检测平台不可用）」——那是
// 一个数据空洞，而非一个结论。其余终态都不该重发：
//   - target_error 是 cctest 跑完并报告目标站有问题，这正是我们要发现的东西；
//   - timeout 是 cctest 跑了 15 分钟没出结果，重发大概率同样超时且每次扣费；
//   - 配置错误（未知档位、provider 归类不出）重试一万次也不会变好。
//
// # 为什么每次尝试各落一行
//
// 一次尝试就是一个独立的 cctest 任务：独立 taskID、独立扣费。复用同一行
// 会让"这个组合今天失败过 3 次"在历史上消失，而那恰恰是判断平台是否稳定
// 的依据；也会让已扣费的那几次在账上无痕。
func (r *Runner) RunOnce(ctx context.Context, tierID, model, depth string) error {
	var lastErr error
	for attempt := 0; attempt <= platformRetryMax; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if attempt > 0 {
			wait := platformRetryBase << uint(attempt-1)
			r.logger.Info("平台侧失败，等待后重新发起检测",
				"tier", tierID, "model", model, "depth", depth,
				"attempt", attempt, "max", platformRetryMax, "wait", wait)
			if err := r.sleep(ctx, wait); err != nil {
				// 关停打断重试：已落库的失败记录保持原样，不改写成别的。
				return err
			}
		}

		kind, err := r.runAttempt(ctx, tierID, model, depth)
		if kind != store.FailurePlatform {
			// 含成功、target_error、timeout 与配置错误：都是确定结论，
			// 不再重发。
			return err
		}
		lastErr = err
	}

	r.logger.Warn("平台侧失败且重试已用尽",
		"tier", tierID, "model", model, "depth", depth,
		"attempts", platformRetryMax+1, "err", lastErr)
	return lastErr
}

// runAttempt 执行单次检测，返回失败分类与错误。
//
// 返回的 kind 取 store.Failure* 之一，成功或配置错误时为空串——调用方据此
// 决定是否重发，而不是去解析错误文本。
func (r *Runner) runAttempt(ctx context.Context, tierID, model, depth string) (string, error) {
	tier, ok := r.findTier(tierID)
	if !ok {
		return "", fmt.Errorf("未知档位 %q", tierID)
	}
	if reason := tier.SkipReason(model); reason != "" {
		return "", fmt.Errorf("检测已跳过: %s", reason)
	}
	// 在花钱之前定出 provider：无法归类说明配置有问题，此时发起检测
	// 只会得到按 claude 流程测 GPT 模型这种失真结果。
	provider, cleanModel, err := config.ResolveProvider(model)
	if err != nil {
		return "", fmt.Errorf("档位 %q: %w", tierID, err)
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
		return "", err
	}

	taskID, err := r.startWithRetry(ctx, tier, cleanModel, provider, depth)
	if err != nil {
		// 发起失败属平台侧：我们的监控没跑成，与目标站质量无关。
		// 这一类**还没扣 credit**（credit 在 StartCheck 成功时才扣）。
		if ferr := r.store.FailRun(ctx, runID, store.FailurePlatform, err.Error(), r.now()); ferr != nil {
			r.logger.Error("记录发起失败时出错", "run_id", runID, "err", ferr)
		}
		return store.FailurePlatform, err
	}
	if err := r.store.MarkRunning(ctx, runID, taskID); err != nil {
		// 落库失败而非平台失败：credit 已扣且任务在跑，重发只会再花一次钱
		// 而拿不到这一次的结果。留给重启恢复（Resume 按 taskID 续轮询）。
		return "", err
	}

	return r.pollUntilTerminal(ctx, runID, taskID, r.now())
}

// startWithRetry 发起检测，平台侧失败按指数退避重试到 MaxRetries 次。
func (r *Runner) startWithRetry(ctx context.Context, tier config.QualityScope, model, provider, depth string) (string, error) {
	cfg := r.cfg()
	req := cctest.CheckRequest{
		URL:      tier.TargetURL,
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
//
// 返回失败分类与错误，供 RunOnce 判断是否重发。空串表示不该重发——既包含
// 正常完成，也包含 target_error（cctest 报告目标站有问题，那是结论而非
// 数据空洞）与 timeout（重发大概率同样超时且每次扣费）。
//
// 这里的 platform_error 与发起阶段的不同：**credit 已经扣了**。重发是再
// 花一次钱，由用户知情选择（见 platformRetryMax 的注释）。
func (r *Runner) pollUntilTerminal(ctx context.Context, runID int64, taskID string, startedAt int64) (string, error) {
	cfg := r.cfg()
	deadline := startedAt + int64(cfg.CCTest.TaskTimeout.Seconds())
	consecutiveErrs := 0

	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if r.now() >= deadline {
			msg := fmt.Sprintf("任务 %s 超过 %s 未完成", taskID, cfg.CCTest.TaskTimeout)
			if err := r.store.FailRun(ctx, runID, store.FailureTimeout, msg, r.now()); err != nil {
				return "", err
			}
			return store.FailureTimeout, errors.New(msg)
		}

		res, err := r.client.GetResult(ctx, taskID)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			var apiErr *cctest.APIError
			// taskID 失效：cctest 侧已无此任务，继续轮询没有意义。
			// 收尾为平台错误，避免留下永久 running 的僵尸记录。
			if errors.As(err, &apiErr) && apiErr.IsNotFound() {
				msg := fmt.Sprintf("任务 %s 在 cctest 侧已不存在", taskID)
				if ferr := r.store.FailRun(ctx, runID, store.FailurePlatform, msg, r.now()); ferr != nil {
					return "", ferr
				}
				return store.FailurePlatform, errors.New(msg)
			}
			consecutiveErrs++
			if consecutiveErrs > cfg.CCTest.MaxRetries {
				if ferr := r.store.FailRun(ctx, runID, store.FailurePlatform, err.Error(), r.now()); ferr != nil {
					return "", ferr
				}
				return store.FailurePlatform, err
			}
			if serr := r.sleep(ctx, backoffBase<<uint(consecutiveErrs-1)); serr != nil {
				return "", serr
			}
			continue
		}
		consecutiveErrs = 0

		if res.IsTerminal() {
			// target_error 也走这里落库，但**不返回 platform_error**：
			// cctest 跑完并报告目标站有问题，那是我们要发现的结论。
			return "", r.store.CompleteRun(ctx, runID, res, r.now())
		}
		if err := r.sleep(ctx, cfg.CCTest.PollInterval); err != nil {
			return "", err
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
		// 恢复刻意**不重发**：credit 在 StartCheck 时已扣，这里只是把结果
		// 取回来。取不回来就按平台失败收尾，等下一个 cron 周期自然重跑——
		// 在启动路径上为每条在途任务叠一轮 3.5 分钟的重试会让服务迟迟
		// 进不了正常节奏。
		if _, err := r.pollUntilTerminal(ctx, run.ID, run.CCTestTaskID, r.now()); err != nil {
			// 单条恢复失败不该阻断其余任务。
			r.logger.Warn("恢复检测失败", "run_id", run.ID, "err", err)
		}
	}
	return nil
}

func (r *Runner) findTier(tierID string) (config.QualityScope, bool) {
	for _, t := range r.cfg().QualityScopes() {
		if t.ID == tierID {
			return t, true
		}
	}
	return config.QualityScope{}, false
}
