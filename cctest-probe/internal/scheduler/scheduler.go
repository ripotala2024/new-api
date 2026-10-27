package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/cron"
	"github.com/QuantumNous/new-api/cctest-probe/internal/settings"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// ErrBatchRunning 表示上一轮一键全测还没跑完。做成哨兵错误是为了让
// HTTP 层能映射成 409 而非 400——这不是请求有问题，是时机冲突。
var ErrBatchRunning = errors.New("上一轮全量深测尚未完成，请等待其结束")

// dedupeWindow 是手工触发的去重窗口：同一 tier+model+depth 在此期间内
// 只接受一次。防的是运维手抖连点——每次点击都真实消耗 credit 和目标站 token。
const dedupeWindow = time.Minute

// tickInterval 是调度器的基准节拍。cron 精度到分钟，故每分钟唤醒一次。
const tickInterval = time.Minute

// Prober 是 Scheduler 对执行器的要求。抽成接口让调度逻辑可以脱离真实
// cctest 调用来测——否则测"并发峰值是否受限"就得真发 HTTP 请求。
type Prober interface {
	RunOnce(ctx context.Context, tierID, model, depth string) error
	Resume(ctx context.Context) error
}

// SnapshotSource 提供当前生效配置。管理员可在页面上改档位节奏与模型清单，
// 故配置不是构造时固定的，每次用前都要重新取。
type SnapshotSource interface {
	Current() *settings.Snapshot
}

// Scheduler 按 cron 节奏派发检测任务。深测的节奏按档位划分。
//
// 配置可在运行时被管理员改动，故本类型不缓存任何配置派生状态（档位列表、
// cron 解析结果）：缓存就要处理失效，而每个 tick 重新取一次快照的成本
// 是一次原子指针读。
type Scheduler struct {
	prober Prober
	live   SnapshotSource
	logger *slog.Logger

	shallow *cron.Schedule

	// sem 是并发闸门。定时派发与手工触发共用同一个：若手工触发另开通道，
	// 运维连点就能绕过闸门把目标站打满，读数也会互相干扰。
	//
	// 容量在构造时固定，不随配置热更新——channel 容量不可变，要热调就得
	// 换成可伸缩实现，为一个几乎不动的参数不值当。
	sem chan struct{}

	mu          sync.Mutex
	lastTrigger map[string]int64 // tier|model|depth → 上次触发的 unix 秒
	// batchRunning 是一键全测的单飞闸门。前端的按钮禁用只在当前页面有效，
	// 刷新页面或另开标签就绕过去了，所以必须在服务端拦：
	// 一整轮是 8 次真实付费深测，重入一次就白烧一轮 credit。
	batchRunning bool

	now func() int64
	wg  sync.WaitGroup
}

// NewScheduler 构造调度器。
//
// 浅测节奏在此解析（它是全局的，且已停用）；深测节奏由快照提供，因为管理员
// 可在运行时改各档 cron，解析结果必须跟着换。
func NewScheduler(p Prober, live SnapshotSource, logger *slog.Logger) (*Scheduler, error) {
	cfg := live.Current().Cfg
	s := &Scheduler{
		prober:      p,
		live:        live,
		logger:      logger,
		sem:         make(chan struct{}, max(cfg.Schedule.Concurrency, 1)),
		lastTrigger: map[string]int64{},
		now:         func() int64 { return time.Now().Unix() },
	}

	if cfg.Schedule.Shallow.Enabled {
		sc, err := cron.Parse(cfg.Schedule.Shallow.Cron)
		if err != nil {
			return nil, fmt.Errorf("schedule.shallow 的 cron 无效: %w", err)
		}
		s.shallow = sc
	}
	return s, nil
}

// Start 先恢复在途任务，再起每分钟节拍。非阻塞，用 Wait 等待收尾。
//
// 恢复必须在任何 cron 派发之前：否则重启后可能先发新任务再恢复旧任务，
// 同时加剧并发与花费。
func (s *Scheduler) Start(ctx context.Context) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()

		if err := s.prober.Resume(ctx); err != nil {
			s.logger.Warn("恢复在途检测失败", "err", err)
		}

		ticker := time.NewTicker(tickInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				s.tick(ctx, now)
			}
		}
	}()
}

// Wait 等调度协程与所有在跑的任务结束。
func (s *Scheduler) Wait() { s.wg.Wait() }

// tick 判定各节奏是否到点，到点则派发对应组合。
//
// 浅测（已停用，仅历史配置可能启用）是全局一个节奏；深测按档位各自判定，
// 因为各档重要度不同，查得勤不勤本就是档位属性。
func (s *Scheduler) tick(ctx context.Context, now time.Time) {
	// 每个 tick 取一次快照，整轮判定都用这一份：中途换配置会让
	// "哪些档位到点了"的判断前后不一致。
	snap := s.live.Current()

	var wg sync.WaitGroup
	if s.shallow != nil && s.shallow.Due(now) {
		for _, tier := range snap.Cfg.QualityScopes() {
			s.dispatchTier(ctx, &wg, snap, tier, store.DepthShallow)
		}
	}
	for _, tier := range snap.Cfg.QualityScopes() {
		if sched := snap.DeepSchedule(tier.ID); sched != nil && sched.Due(now) {
			s.dispatchTier(ctx, &wg, snap, tier, store.DepthDeep)
		}
	}
	wg.Wait()
}

// dispatchTier 派发单个档位的全部模型。
func (s *Scheduler) dispatchTier(ctx context.Context, wg *sync.WaitGroup,
	snap *settings.Snapshot, tier config.QualityScope, depth string) {
	for _, model := range tier.TestModels(snap.Cfg.DefaultModels) {
		wg.Add(1)
		go func(tierID, model string) {
			defer wg.Done()
			s.runGated(ctx, tierID, model, depth)
		}(tier.ID, model)
	}
}

// runGated 取并发令牌后执行检测。
func (s *Scheduler) runGated(ctx context.Context, tierID, model, depth string) {
	select {
	case s.sem <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-s.sem }()

	if err := s.prober.RunOnce(ctx, tierID, model, depth); err != nil {
		s.logger.Warn("检测失败", "tier", tierID, "model", model, "depth", depth, "err", err)
	}
}

// TriggerManual 供管理员手工发起一次检测。
//
// 受与定时派发相同的并发闸门约束，并额外做短窗去重。调用方必须已校验
// 管理员身份——本方法只校验 tier/model/depth 是否在配置中。
func (s *Scheduler) TriggerManual(ctx context.Context, tierID, model, depth string) error {
	if depth != store.DepthShallow && depth != store.DepthDeep {
		return fmt.Errorf("未知检测深度 %q", depth)
	}
	// 只允许检测配置里声明过的组合。否则这个端点等于一个用我们的 sk 和
	// credit 对任意模型发起检测的公开服务。
	if !s.isConfigured(tierID, model) {
		return fmt.Errorf("档位 %q 未配置模型 %q", tierID, model)
	}
	if err := s.claimTrigger(tierID, model, depth); err != nil {
		return err
	}

	// 同步执行：HTTP 调用方需要知道任务是否真被受理。异步返回 202 会让
	// 管理员无从判断"点了没反应"是排队中还是配置错了。
	// 并发闸门保证这不会压垮目标站；深测耗时较长，调用方应设足够的超时。
	s.wg.Add(1)
	defer s.wg.Done()
	s.runGated(ctx, tierID, model, depth)
	return nil
}

// TriggerAll 一键检测全部 tier×model 组合，并发执行并等全部结束。
//
// 与 TriggerManual 的差别：
//   - 不受去重窗口约束。一键检测是管理员的明确意图，若因某个组合刚被
//     单独触发过就整批拒绝，这个按钮会变得不可预期。
//   - 返回每个组合的结果而非首个错误：8 个里 1 个失败时，其余 7 个的
//     结果仍然有效，调用方需要知道具体是哪个失败了。
//
// 同步执行同 TriggerManual：调用方据此知道任务是否真被受理。
// 并发由 schedule.concurrency 闸门控制，当前配置为 8，即一次全开。
func (s *Scheduler) TriggerAll(ctx context.Context, depth string) ([]ComboResult, error) {
	if depth != store.DepthShallow && depth != store.DepthDeep {
		return nil, fmt.Errorf("未知检测深度 %q", depth)
	}

	snap := s.live.Current()
	type job struct{ tierID, model string }
	var jobs []job
	for _, tier := range snap.Cfg.QualityScopes() {
		for _, model := range tier.TestModels(snap.Cfg.DefaultModels) {
			jobs = append(jobs, job{tier.ID, model})
		}
	}
	if len(jobs) == 0 {
		return nil, fmt.Errorf("没有配置任何 tier×model 组合")
	}

	// 占闸门。上一轮没跑完就直接拒绝，而不是排队——排队等于把重复点击
	// 累积成好几轮，运维等的时候看不出自己已经排了三轮。
	if err := s.claimBatch(); err != nil {
		return nil, err
	}
	defer s.releaseBatch()

	results := make([]ComboResult, len(jobs))
	var wg sync.WaitGroup
	s.wg.Add(1)
	defer s.wg.Done()

	for i, j := range jobs {
		wg.Add(1)
		go func(idx int, tierID, model string) {
			defer wg.Done()
			results[idx] = ComboResult{TierID: tierID, Model: model}

			// 记入去重窗口：一键检测后紧接着点单卡触发会被正常拦下。
			s.markTriggered(tierID, model, depth)

			select {
			case s.sem <- struct{}{}:
			case <-ctx.Done():
				results[idx].Error = "已取消"
				return
			}
			defer func() { <-s.sem }()

			if err := s.prober.RunOnce(ctx, tierID, model, depth); err != nil {
				results[idx].Error = err.Error()
				s.logger.Warn("一键检测中单个组合失败",
					"tier", tierID, "model", model, "depth", depth, "err", err)
				return
			}
			results[idx].OK = true
		}(i, j.tierID, j.model)
	}
	wg.Wait()

	return results, nil
}

// ComboResult 是一键检测中单个组合的结果。
type ComboResult struct {
	TierID string `json:"tier_id"`
	Model  string `json:"model"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

// markTriggered 无条件记录触发时刻，不做窗口判断。
// claimBatch 占用一键全测的单飞闸门，已在跑则报错。
func (s *Scheduler) claimBatch() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.batchRunning {
		return ErrBatchRunning
	}
	s.batchRunning = true
	return nil
}

func (s *Scheduler) releaseBatch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batchRunning = false
}

func (s *Scheduler) markTriggered(tierID, model, depth string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastTrigger[tierID+"|"+model+"|"+depth] = s.now()
}

// claimTrigger 在去重窗口内占用一个组合，已被占用则报错。
func (s *Scheduler) claimTrigger(tierID, model, depth string) error {
	key := tierID + "|" + model + "|" + depth
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()
	if last, ok := s.lastTrigger[key]; ok && now-last < int64(dedupeWindow.Seconds()) {
		return fmt.Errorf("%s/%s 的%s检测刚在 %d 秒前触发过，请稍后再试",
			tierID, model, depth, now-last)
	}
	s.lastTrigger[key] = now
	return nil
}

func (s *Scheduler) isConfigured(tierID, model string) bool {
	cfg := s.live.Current().Cfg
	for _, t := range cfg.QualityScopes() {
		if t.ID != tierID {
			continue
		}
		for _, m := range t.TestModels(cfg.DefaultModels) {
			if m == model {
				return true
			}
		}
		return false
	}
	return false
}
