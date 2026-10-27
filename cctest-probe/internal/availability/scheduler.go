package availability

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/settings"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// tickInterval 是调度器的基准节拍。cron 精度到分钟，故每分钟唤醒一次。
const tickInterval = time.Minute

// dedupeWindow 是手工触发的去重窗口。
//
// 比质量侧的 1 分钟短——探针免费且秒级，不该让运维等太久。但必须有：
// 并发闸门只限制同时在飞数，不限制总量，连点 20 次就是 20 次真实请求，
// 而探针在主站侧是完整计费业务请求（扣额度、写消费日志，见 spec §2.4.1）。
const dedupeWindow = 10 * time.Second

// ErrTriggerTooSoon 表示该组合在去重窗口内已被触发过。
//
// 做成哨兵错误是为了让 HTTP 层能映射成 409 而非 400——这不是请求有问题，
// 是时机冲突。
var ErrTriggerTooSoon = errors.New("该组合刚探测过，请稍后再试")

// ErrAvailabilityDisabled 表示可用性检测总开关已关闭。
//
// 手工触发时返回它而非静默成功：管理员点了按钮就该得到一个答案。
var ErrAvailabilityDisabled = errors.New("可用性检测已停用")

// ErrGroupDisabled 表示该分组（线路）已停用。
//
// 与 ErrAvailabilityDisabled 分开：两者的修复动作不同（打开总开关 vs
// 启用这条线路），而合并成一句"已停用"会让管理员去改错的那个开关。
var ErrGroupDisabled = errors.New("该线路已停用")

// ProbeExecutor 是调度器对探针的要求。抽成接口让调度逻辑（到点判定、
// 并发闸门、同轮判定）能脱离真实 HTTP 来测。
//
// 签名与 (*Prober).Probe 逐字相同，*Prober 隐式满足它。
type ProbeExecutor interface {
	Probe(ctx context.Context, g config.Group, model string, timeout time.Duration) (Result, error)
}

// SnapshotSource 提供当前生效配置。
//
// 刻意不复用 scheduler 包的同名接口：两个调度器之间没有依赖关系，共享一个
// 接口定义会在包图上造出一条假边。Go 的隐式满足让 *settings.Live 同时
// 服务两者。
type SnapshotSource interface {
	Current() *settings.Snapshot
}

// Scheduler 按各档位的可用性节奏派发探针。
//
// 与质量侧调度器的关键差别：以**轮**为单位工作。一轮的全部组合探完才落库，
// 因为"这一轮是否整体判为探针侧异常"要等全部结果出齐才能定
// （见 IsProbeSideRound）。质量侧每个组合完全独立，没有这个约束。
type Scheduler struct {
	exec   ProbeExecutor
	store  *store.Store
	live   SnapshotSource
	logger *slog.Logger

	// sem 是并发闸门。探针是真实 HTTP 请求，无闸门时一轮会把目标站打出
	// 一个尖峰。容量构造时固定（channel 容量不可变），故不开放运行时覆盖。
	sem chan struct{}

	// mu 保护 lastTrigger。定时派发不走去重（cron 自带节奏），
	// 只有手工触发需要。
	mu          sync.Mutex
	lastTrigger map[string]int64 // tier|model（或 allTriggerKey）→ 上次触发的 unix 秒

	// now 可注入，让去重窗口在测试中确定可控。
	now func() int64

	wg sync.WaitGroup
}

// allTriggerKey 是一键全探的去重键。与单组合分开：全探刚跑完不该挡住
// 对某个具体组合的复查。
const allTriggerKey = "\x00ALL"

// NewScheduler 构造可用性调度器。
func NewScheduler(exec ProbeExecutor, st *store.Store, live SnapshotSource, logger *slog.Logger) *Scheduler {
	conc := live.Current().Cfg.Availability.Concurrency
	if conc <= 0 {
		conc = 1
	}
	return &Scheduler{
		exec:        exec,
		store:       st,
		live:        live,
		logger:      logger,
		sem:         make(chan struct{}, conc),
		lastTrigger: map[string]int64{},
		now:         func() int64 { return time.Now().Unix() },
	}
}

// claimTrigger 在去重窗口内占用一个触发键，已被占用则返回 ErrTriggerTooSoon。
func (s *Scheduler) claimTrigger(key string) error {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if last, ok := s.lastTrigger[key]; ok && now-last < int64(dedupeWindow.Seconds()) {
		return fmt.Errorf("%w（%d 秒前刚触发）", ErrTriggerTooSoon, now-last)
	}
	s.lastTrigger[key] = now
	return nil
}

// Start 起每分钟节拍。非阻塞，用 Wait 等待收尾。
//
// 即便 availability.enabled 为 false 也照常启动：开关在 RunRound 里判，
// 这样运维在页面上打开开关后不必重启服务。
func (s *Scheduler) Start(ctx context.Context) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(tickInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				if err := s.Tick(ctx, now); err != nil {
					s.logger.Warn("可用性探测轮失败", "err", err)
				}
			}
		}
	}()
}

// Wait 等调度协程与在跑的探针结束。
func (s *Scheduler) Wait() { s.wg.Wait() }

// comboResult 是一个组合在本轮的探针结果。
type comboResult struct {
	group  config.Group
	model  string
	result Result
	// skipped 表示前置错误（请求构造失败），此时 result 无意义。
	// 这类组合不落库、不建状态、也不参与同轮判定——它根本没探成。
	skipped bool
}

// Tick 判定哪些档位到点，并对它们跑一轮。定时路径的入口。
//
// 与 RunRound 分开是因为两件事的失败模式不同：到点判定错会让某档静默
// 不探测（最难发现的那类 bug），而一轮执行错会在日志里留下痕迹。
// 分开也让 RunRound 的测试不必挑特定时间戳。
func (s *Scheduler) Tick(ctx context.Context, now time.Time) error {
	snap := s.live.Current()
	if !snap.Cfg.Availability.Enabled {
		return nil
	}

	due := map[string]bool{}
	for _, id := range dueTierIDs(snap, now) {
		due[id] = true
	}
	// 到点判定按档位，但派发单位是分组——分组归属档位，节奏跟档位走。
	// 停用的分组不在这里筛掉，统一由 probeAll 过滤（见那里的注释）。
	var groups []config.Group
	for _, g := range snap.Cfg.Availability.Groups {
		if due[g.Tier] {
			groups = append(groups, g)
		}
	}
	if len(groups) == 0 {
		return nil
	}
	return s.RunRound(ctx, groups, now.Unix(), store.ProbeSourceScheduled)
}

// RunRound 对给定档位跑一轮：并发探测其全部可用性组合，攒齐结果后统一落库。
//
// at 是本轮的逻辑时刻（Unix 秒），全部记录共用它，便于按轮聚合查询。
// source 区分定时与手工，两者都计入状态机（spec §7.1.1）。
//
// 攒齐再落库是硬要求：分组级判定（ProbeSideGroups）要全部结果才能定。
func (s *Scheduler) RunRound(ctx context.Context, groups []config.Group, at int64, source string) error {
	snap := s.live.Current()
	if !snap.Cfg.Availability.Enabled {
		return nil
	}

	results := s.probeAll(ctx, snap.Cfg, groups)
	if len(results) == 0 {
		return nil
	}
	return s.persistRound(ctx, snap.Cfg, results, at, source)
}

// ProbeCombo 手工探一个 (档位, 分组, 模型) 组合。
//
// 单组合不适用分组级判定（见 ProbeSideGroups 的单组合边界）。
// 只允许配置里声明过的组合——不校验就等于把我们的 sk 变成一个任人调用的
// 探测服务。
func (s *Scheduler) ProbeCombo(ctx context.Context, tierID, groupID, model string, at int64) error {
	snap := s.live.Current()
	// 总开关关掉后手工触发也不该发请求，且要明确报错而非静默成功——
	// 管理员点了按钮就该得到一个答案。三个入口语义必须一致。
	if !snap.Cfg.Availability.Enabled {
		return ErrAvailabilityDisabled
	}

	g, ok := findGroup(snap.Cfg.Availability.Groups, groupID)
	if !ok {
		return fmt.Errorf("分组 %q 不存在", groupID)
	}
	// 停用的线路连手工探针也不发，理由同总开关：管理员点了按钮要得到一个
	// 答案，而静默成功会让人以为这条线路还在被监控。停用后 sk 可能已被
	// 回收，真发出去只会换来一串 401。
	if g.Disabled || g.TestingDisabled {
		return fmt.Errorf("%w：分组 %q", ErrGroupDisabled, groupID)
	}
	if reason := g.ProbeSkipReason(model); reason != "" {
		return fmt.Errorf("检测已跳过: %s", reason)
	}
	if g.Tier != tierID {
		return fmt.Errorf("分组 %q 不属于档位 %q", groupID, tierID)
	}
	if !containsModel(g.Models, model) {
		return fmt.Errorf("分组 %q 的模型清单中没有 %q", groupID, model)
	}
	// 去重键必须含 group：否则探了 g1 的 m 会挡住 g2 的 m，而那是两条
	// 不同线路上的两个独立组合。
	//
	// 去重在校验之后：无效请求不该占用窗口，否则打错一次组合名会把
	// 正确的那次也挡住。
	if err := s.claimTrigger(store.ComboKey(tierID, groupID, model)); err != nil {
		return err
	}

	res, err := s.probeOne(ctx, snap.Cfg, g, model)
	if err != nil {
		return err
	}
	return s.persistRound(ctx, snap.Cfg, []comboResult{res}, at, store.ProbeSourceManual)
}

// ProbeAll 手工探全部组合，走完整的一轮（含同轮判定）。
func (s *Scheduler) ProbeAll(ctx context.Context, at int64) error {
	snap := s.live.Current()
	if !snap.Cfg.Availability.Enabled {
		return ErrAvailabilityDisabled
	}
	if err := s.claimTrigger(allTriggerKey); err != nil {
		return err
	}
	return s.RunRound(ctx, snap.Cfg.Availability.ActiveGroups(), at, store.ProbeSourceManual)
}

// probeAll 并发探测给定分组的全部组合，受并发闸门约束。
func (s *Scheduler) probeAll(ctx context.Context, cfg *config.Config, groups []config.Group) []comboResult {
	type job struct {
		group config.Group
		model string
	}
	var jobs []job
	for _, g := range groups {
		// 停用的线路一律不派发。筛在这里而非各调用点：这是唯一的 job
		// 构造处，RunRound 的三条入口（定时 Tick、一键全探、测试）都经此，
		// 各自判一遍必然漏掉一条——而漏掉的表现是"停用了却还在打上游 sk"。
		if g.Disabled {
			continue
		}
		// 清单为空 = 该分组不做可用性检测。
		for _, m := range g.ProbeModels() {
			jobs = append(jobs, job{group: g, model: m})
		}
	}
	if len(jobs) == 0 {
		return nil
	}

	results := make([]comboResult, len(jobs))
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Add(1)
		go func(idx int, g config.Group, model string) {
			defer wg.Done()
			res, err := s.probeOne(ctx, cfg, g, model)
			if err != nil {
				s.logger.Warn("跳过探针", "group", g.ID, "model", model, "err", err)
				results[idx] = comboResult{group: g, model: model, skipped: true}
				return
			}
			results[idx] = res
		}(i, j.group, j.model)
	}
	wg.Wait()
	return results
}

// probeOne 取并发令牌后探一次。
//
// 返回 error 仅表示前置错误（请求构造失败）——那是配置问题，调用方
// 不该把它当成一次失败的探针落库。探针本身的失败在 Result.Outcome 里。
func (s *Scheduler) probeOne(ctx context.Context, cfg *config.Config, g config.Group, model string) (comboResult, error) {
	select {
	case s.sem <- struct{}{}:
	case <-ctx.Done():
		return comboResult{group: g, model: model, skipped: true}, nil
	}
	defer func() { <-s.sem }()

	res, err := s.exec.Probe(ctx, g, model, cfg.Availability.ProbeTimeout)
	if err != nil {
		return comboResult{}, fmt.Errorf("探测 %s/%s: %w", g.ID, model, err)
	}
	return comboResult{group: g, model: model, result: res}, nil
}

// persistRound 落库一轮结果：先判同轮判定，再逐条写记录与状态。
//
// 同轮判定必须在落库前做，且只看真正探成的组合——前置错误（skipped）既
// 不是成功也不是传输失败，是根本没探，把它算进"全部 transport_error"
// 会让一个配错的模型名把整轮染成探针侧异常。
func (s *Scheduler) persistRound(ctx context.Context, cfg *config.Config, results []comboResult, at int64, source string) error {
	// 按分组分片：豁免的粒度是分组而非整轮。一轮 349 个组合跨 23 个分组，
	// 而故障的实际边界是分组——渠道按分组配置，一个分组的上游挂了只影响
	// 它自己。整轮判定在 63.9% 的成功率下几乎永不触发，等于失效。
	byGroup := map[string][]Outcome{}
	any := false
	for _, r := range results {
		if r.skipped {
			continue
		}
		byGroup[r.group.ID] = append(byGroup[r.group.ID], r.result.Outcome)
		any = true
	}
	if !any {
		return nil
	}
	probeSideGroups := ProbeSideGroups(byGroup)

	failT := cfg.Availability.EffectiveFailThreshold()
	recoverT := cfg.Availability.EffectiveRecoverThreshold()

	for _, r := range results {
		if r.skipped {
			continue
		}
		if err := s.persistOne(ctx, r, at, source,
			probeSideGroups[r.group.ID], failT, recoverT); err != nil {
			// 单条失败不该让整轮丢掉，其余组合的结果仍然有效。
			s.logger.Error("落库探针结果失败",
				"group", r.group.ID, "model", r.model, "err", err)
		}
	}
	return nil
}

// persistOne 落库单条探针结果并更新状态。
//
// probeSide 同时落进 round_verdict 列并传给状态机：前者让"这次失败是
// 我们的还是他们的"在历史数据上可回答（可用率统计与公开面归并都靠它），
// 后者决定本次是否计入连败。
//
// outcome 一律按实际结果落库，不因 probeSide 改写——留痕要如实。
func (s *Scheduler) persistOne(ctx context.Context, r comboResult, at int64,
	source string, probeSide bool, failT, recoverT int) error {
	verdict := ""
	if probeSide {
		verdict = store.RoundProbeSide
	}

	if _, err := s.store.InsertProbe(ctx, &store.Probe{
		TierID:  r.group.Tier,
		GroupID: r.group.ID,
		Model:   r.model,
		// provider 记的是**实际用成的**探针协议，不是按模型名重算的首选
		// 协议——回退过的组合（responses → chat_completions）重算会记成
		// 一个对该模型失败过的协议，而它在管理员气泡里看得到。
		//
		// 也不再是 cctest 的 provider 分类：后者对这个站上 75 个模型都
		// 归类不出（契约 §2.3）。
		Provider:     r.result.Proto.String(),
		Outcome:      string(r.result.Outcome),
		HTTPStatus:   r.result.HTTPStatus,
		LatencyMs:    r.result.LatencyMs,
		ErrorMessage: r.result.ErrorMessage,
		Source:       source,
		RoundVerdict: verdict,
		ProbedAt:     at,
	}); err != nil {
		return err
	}

	prevStored, err := s.store.ProbeState(ctx, r.group.Tier, r.group.ID, r.model)
	if err != nil {
		return err
	}

	next := ApplyProbe(FromStore(prevStored), r.result.Outcome, at, probeSide, failT, recoverT)
	return s.store.UpsertProbeState(ctx, next.ToStore(r.group.Tier, r.group.ID, r.model))
}

// dueTierIDs 返回在 now 这一刻到点的档位 id。
func dueTierIDs(snap *settings.Snapshot, now time.Time) []string {
	var out []string
	for _, t := range snap.Cfg.Tiers {
		sched := snap.AvailSchedule(t.ID)
		if sched != nil && sched.Due(now) {
			out = append(out, t.ID)
		}
	}
	return out
}

func findGroup(groups []config.Group, id string) (config.Group, bool) {
	for _, g := range groups {
		if g.ID == id {
			return g, true
		}
	}
	return config.Group{}, false
}

func containsModel(models []string, model string) bool {
	for _, m := range models {
		if m == model {
			return true
		}
	}
	return false
}
