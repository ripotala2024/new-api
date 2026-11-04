// Package settings 维护"当前生效配置"这一可变状态。
//
// # 为什么是不可变快照 + 原子换指针
//
// 配置一旦可在运行时修改，就会被调度协程、HTTP handler 同时读。若在原地改
// Config 的字段，就是 data race：读方可能看到一半旧值一半新值，而 cron
// 表达式与它的解析结果不一致意味着某档按错误节奏触发或干脆不触发。
//
// 故此处永不原地修改。每次保存都构造一份全新的、cron 已解析完毕的 Snapshot，
// 再用 atomic.Pointer 整体换上。读方每次 Current() 拿到的都是自洽的一份，
// 读期间不会被改。
//
// # 为什么 cron 在快照里预解析
//
// 判定是否到点在每分钟的 tick 里对每个档位各做一次。若那时才解析表达式，
// 不仅做无用功，更要紧的是坏表达式会在运行时才暴露——而那时的表现是
// "该档静默不检测"，日志里什么都看不到。预解析让错误在保存时就被拒绝。
package settings

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/cctest-probe/internal/config"
	"github.com/QuantumNous/new-api/cctest-probe/internal/cron"
	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// Snapshot 是某一时刻生效的完整配置，构造后只读。
type Snapshot struct {
	// Cfg 是 yaml 基线叠加库覆盖后的结果。调用方只读，不得改动。
	Cfg *config.Config

	// Revision 是库里的配置版本号，0 表示没有任何覆盖（纯 yaml）。
	Revision int64
	// Note 与 UpdatedAt 来自该版本的保存记录。
	Note      string
	UpdatedAt int64

	// Override 是当前生效的覆盖项，供页面标注"哪些字段被改过"。
	Override *config.Override

	// OverrideError 记录库里的覆盖为何未能生效（通常是 yaml 改动后
	// 覆盖变得不合法）。非空时 Cfg 是纯 yaml 基线。
	//
	// 这个字段存在的理由：坏覆盖时服务必须能起来，但"你的页面设置没生效"
	// 必须看得见，否则运维会以为改动已经在跑。
	OverrideError string

	// deepByTier 是每档位预解析好的深测节奏。深测停用时为 nil map。
	deepByTier map[string]*cron.Schedule
	// availByTier 是每档位预解析好的可用性节奏。可用性停用时为 nil map。
	availByTier map[string]*cron.Schedule
}

// DeepSchedule 返回某档位的深测节奏。深测停用或档位不存在时返回 nil。
func (s *Snapshot) DeepSchedule(tierID string) *cron.Schedule {
	if s.deepByTier == nil {
		return nil
	}
	return s.deepByTier[tierID]
}

// AvailSchedule 返回某档位的可用性节奏。可用性停用或档位不存在时返回 nil。
//
// 清单为空的档位仍然返回节奏对象："要不要派发"由调度器按清单判断。
// 两处都判会让"为什么这档没探"有两个答案。
func (s *Snapshot) AvailSchedule(tierID string) *cron.Schedule {
	if s.availByTier == nil {
		return nil
	}
	return s.availByTier[tierID]
}

// AvailNextRun 返回某档位的下次可用性探测时刻。
//
// 页面必须显示这个：节奏一旦可在页面上改，就有"被改成永不触发"或"被关掉"
// 的可能，而挂着一个停止更新的绿灯是最坏的失效模式。
func (s *Snapshot) AvailNextRun(tierID string, from time.Time) (time.Time, bool) {
	sched := s.AvailSchedule(tierID)
	if sched == nil {
		return time.Time{}, false
	}
	return sched.Next(from)
}

// NextRun 返回某档位的下次深测时刻。
//
// 页面上必须显示这个：档位节奏一旦可改，就有"被改成永不触发"或"被关掉"的
// 可能。而公开页是信任背书，停了却还挂着旧的「官方」判定是最坏的失效模式。
func (s *Snapshot) NextRun(tierID string, from time.Time) (time.Time, bool) {
	sched := s.DeepSchedule(tierID)
	if sched == nil && s.Cfg.QualityByGroup {
		var earliest time.Time
		for _, scope := range s.Cfg.QualityScopes() {
			if scope.ParentTierID != tierID {
				continue
			}
			if schedule := s.DeepSchedule(scope.ID); schedule != nil {
				if next, ok := schedule.Next(from); ok && (earliest.IsZero() || next.Before(earliest)) {
					earliest = next
				}
			}
		}
		return earliest, !earliest.IsZero()
	}
	if sched == nil {
		return time.Time{}, false
	}
	return sched.Next(from)
}

// Live 持有当前快照，并负责保存新版本。
type Live struct {
	base   *config.Config // yaml 基线，恒为文件原样，用于渲染"初值 vs 当前"
	store  *store.Store
	logger *slog.Logger

	snap atomic.Pointer[Snapshot]

	// saveMu 串行化保存。并发保存会让两次 ApplyOverride 各自基于旧状态，
	// 后写的那次覆盖掉前一次——而两人都以为自己的改动生效了。
	saveMu sync.Mutex
}

// New 读取库里的覆盖项并构造首个快照。
//
// 库里的覆盖不合法时不报错：回落到 yaml 基线并把原因记在快照里。启动失败的
// 唯一修复手段是手工改库，代价远高于"带着一条醒目的错误先跑起来"。
func New(ctx context.Context, base *config.Config, st *store.Store, logger *slog.Logger) (*Live, error) {
	l := &Live{base: base, store: st, logger: logger}

	rev, err := st.LatestSettings(ctx)
	if err != nil {
		return nil, err
	}

	snap, err := l.build(rev)
	if err != nil {
		// 走到这里说明连纯 yaml 基线都解析不出 cron，而那在 config.Load
		// 时已经校验过，属不该发生的情况。
		return nil, err
	}
	if snap.OverrideError != "" {
		logger.Error("库中的配置覆盖未生效，已回落到 probe.yaml 初值",
			"revision", rev.ID, "err", snap.OverrideError)
	}
	l.snap.Store(snap)
	return l, nil
}

// Current 返回当前快照。每次使用前调用一次，不要长期持有。
func (l *Live) Current() *Snapshot { return l.snap.Load() }

// Base 返回 yaml 基线配置，供页面对比"初值 vs 当前"。只读。
func (l *Live) Base() *config.Config { return l.base }

// Save 校验覆盖项、落库、换上新快照。任一步失败则现用配置不受影响。
//
// 顺序是先校验再落库：反过来会在库里留下一份服务器下次启动会拒绝的配置。
func (l *Live) Save(ctx context.Context, ov *config.Override, note string) (*store.SettingsRevision, error) {
	l.saveMu.Lock()
	defer l.saveMu.Unlock()

	// 先构造一次，把非法覆盖挡在落库之前。
	if _, err := l.compose(ov); err != nil {
		return nil, err
	}

	payload, err := ov.Encode()
	if err != nil {
		return nil, err
	}
	rev, err := l.store.SaveSettings(ctx, payload, note, time.Now().Unix())
	if err != nil {
		return nil, err
	}

	snap, err := l.build(rev)
	if err != nil {
		return nil, err
	}
	l.snap.Store(snap)
	l.logger.Info("配置已更新", "revision", rev.ID, "note", note)
	return rev, nil
}

// build 由一个库版本（可为 nil）构造快照。覆盖不合法时回落基线并记录原因。
func (l *Live) build(rev *store.SettingsRevision) (*Snapshot, error) {
	if rev == nil {
		cfg, err := l.compose(nil)
		if err != nil {
			return nil, err
		}
		return Static(cfg), nil
	}

	ov, err := config.ParseOverride(rev.PayloadJSON)
	if err == nil {
		var cfg *config.Config
		cfg, err = l.compose(ov)
		if err == nil {
			return newSnapshot(cfg, rev.ID, rev.Note, rev.CreatedAt, ov, ""), nil
		}
	}

	fallback, ferr := l.compose(nil)
	if ferr != nil {
		return nil, ferr
	}
	return newSnapshot(fallback, rev.ID, rev.Note, rev.CreatedAt, nil, err.Error()), nil
}

// compose 叠加覆盖，得到一份已完成启动校验的配置。
func (l *Live) compose(ov *config.Override) (*config.Config, error) {
	return config.ApplyOverride(l.base, ov)
}

// Static 构造一个没有任何库覆盖的快照，直接以传入配置为生效配置。
//
// 用于两处：Live 发现库里没有覆盖记录时，以及测试里需要一个固定配置而不想
// 搭一整套库的时候。
func Static(cfg *config.Config) *Snapshot {
	return newSnapshot(cfg, 0, "", 0, nil, "")
}

// newSnapshot 组装快照并预解析 cron。
//
// cron 在此必定可解析：ApplyOverride 与 config.Load 都已校验过。
// 万一仍然失败（表达式来源有第三条路径），宁可让该档没有节奏并留下日志，
// 也不要让整个快照构造失败——那会导致服务起不来或保存接口永久报错。
func newSnapshot(cfg *config.Config, revision int64, note string, updatedAt int64,
	ov *config.Override, overrideErr string) *Snapshot {
	s := &Snapshot{
		Cfg:           cfg,
		Revision:      revision,
		Note:          note,
		UpdatedAt:     updatedAt,
		Override:      ov,
		OverrideError: overrideErr,
	}
	s.parseDeepSchedules(cfg)
	s.parseAvailSchedules(cfg)
	return s
}

func (s *Snapshot) parseDeepSchedules(cfg *config.Config) {
	if !cfg.Schedule.Deep.Enabled {
		return
	}
	s.deepByTier = make(map[string]*cron.Schedule, len(cfg.Tiers))
	for _, tier := range cfg.QualityScopes() {
		if len(tier.TestModels(cfg.DefaultModels)) == 0 {
			continue
		}
		expr := tier.EffectiveCron(cfg.Schedule.Deep.Cron)
		sched, err := cron.Parse(expr)
		if err != nil {
			continue
		}
		s.deepByTier[tier.ID] = sched
	}
}

// parseAvailSchedules 预解析各档位的可用性节奏，理由同 deepByTier：
// 每分钟 tick 里对每个档位现解析不仅做无用功，更要紧的是坏表达式会在
// 运行时才暴露，而那时的表现是"该档静默不探测"。
func (s *Snapshot) parseAvailSchedules(cfg *config.Config) {
	if !cfg.Availability.Enabled {
		return
	}
	s.availByTier = make(map[string]*cron.Schedule, len(cfg.Tiers))
	for _, tier := range cfg.Tiers {
		expr := cfg.EffectiveAvailabilityCron(tier.ID)
		sched, err := cron.Parse(expr)
		if err != nil {
			continue
		}
		s.availByTier[tier.ID] = sched
	}
}
