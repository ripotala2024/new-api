package scheduler

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/cron"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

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

// Scheduler 按两档 cron 节奏派发检测任务。
type Scheduler struct {
	prober Prober
	cfg    *config.Config
	logger *slog.Logger

	shallow *cron.Schedule
	deep    *cron.Schedule

	// sem 是并发闸门。定时派发与手工触发共用同一个：若手工触发另开通道，
	// 运维连点就能绕过闸门把目标站打满，读数也会互相干扰。
	sem chan struct{}

	mu          sync.Mutex
	lastTrigger map[string]int64 // tier|model|depth → 上次触发的 unix 秒

	now func() int64
	wg  sync.WaitGroup
}

// NewScheduler 构造调度器。cron 在此解析，表达式非法即报错——
// 不能等到运行时才发现某档永远不触发。
func NewScheduler(p Prober, cfg *config.Config, logger *slog.Logger) (*Scheduler, error) {
	s := &Scheduler{
		prober:      p,
		cfg:         cfg,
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
	if cfg.Schedule.Deep.Enabled {
		dc, err := cron.Parse(cfg.Schedule.Deep.Cron)
		if err != nil {
			return nil, fmt.Errorf("schedule.deep 的 cron 无效: %w", err)
		}
		s.deep = dc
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

// tick 判定两档节奏是否到点，到点则派发该档的全部组合。
func (s *Scheduler) tick(ctx context.Context, now time.Time) {
	var wg sync.WaitGroup
	if s.shallow != nil && s.shallow.Due(now) {
		s.dispatch(ctx, &wg, store.DepthShallow)
	}
	if s.deep != nil && s.deep.Due(now) {
		s.dispatch(ctx, &wg, store.DepthDeep)
	}
	wg.Wait()
}

// dispatch 为指定深度派发全部 tier×model 组合。
func (s *Scheduler) dispatch(ctx context.Context, wg *sync.WaitGroup, depth string) {
	for _, tier := range s.cfg.Tiers {
		for _, model := range tier.EffectiveModels(s.cfg.DefaultModels) {
			wg.Add(1)
			go func(tierID, model string) {
				defer wg.Done()
				s.runGated(ctx, tierID, model, depth)
			}(tier.ID, model)
		}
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
	for _, t := range s.cfg.Tiers {
		if t.ID != tierID {
			continue
		}
		for _, m := range t.EffectiveModels(s.cfg.DefaultModels) {
			if m == model {
				return true
			}
		}
		return false
	}
	return false
}
