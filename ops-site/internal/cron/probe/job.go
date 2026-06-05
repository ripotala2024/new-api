// ops-site/internal/cron/probe/job.go
package probe

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/mainstation/channelcache"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb/models"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"
)

// ChannelCache 渠道缓存接口
type ChannelCache interface {
	GetEnabled(ctx context.Context) ([]*channelcache.Channel, error)
	// Invalidate 立即清空缓存，下次读取时强制回源（disabler/restore 写动作后调用）。
	Invalidate()
}

// ProbeRepo 探活仓储接口
type ProbeRepo interface {
	Insert(ctx context.Context, p *models.ProbeHistory) error
}

// ProbeJob 探活 cron 任务（Story 1.1 + 1.2 + 1.3）
type ProbeJob struct {
	cache        ChannelCache
	prober       Prober
	probeRepo    ProbeRepo
	concurrency  int64
	evaluator    *Evaluator
	lastRuleHits []RuleHit
	disabler     *Disabler
}

// NewProbeJob 创建探活任务（concurrency <= 0 时默认为 32）
func NewProbeJob(
	cache ChannelCache,
	prober Prober,
	probeRepo ProbeRepo,
	concurrency int,
	evaluator *Evaluator,
	disabler *Disabler,
) *ProbeJob {
	if concurrency <= 0 {
		concurrency = 32 // 默认值
	}
	return &ProbeJob{
		cache:       cache,
		prober:      prober,
		probeRepo:   probeRepo,
		concurrency: int64(concurrency),
		evaluator:   evaluator,
		disabler:    disabler,
	}
}

// Tick 执行一轮探活（cron 回调入口）
func (j *ProbeJob) Tick(ctx context.Context) error {
	// 1. 获取 enabled 渠道列表
	channels, err := j.cache.GetEnabled(ctx)
	if err != nil {
		return err
	}

	if len(channels) == 0 {
		return nil // 无渠道时直接返回
	}

	// 2. 并发探测（errgroup + semaphore 限流）
	sem := semaphore.NewWeighted(j.concurrency)
	g, gctx := errgroup.WithContext(ctx)

	// 创建结果 channel（有缓冲避免阻塞）
	resultsCh := make(chan *models.ProbeHistory, len(channels))

	// 收集 channelIDs 用于后续评估
	channelIDs := make([]int64, 0, len(channels))
	for _, ch := range channels {
		channelIDs = append(channelIDs, int64(ch.ID))
	}

	for _, ch := range channels {
		ch := ch // 捕获循环变量
		g.Go(func() error {
			// 获取信号量
			if err := sem.Acquire(gctx, 1); err != nil {
				return err
			}
			defer sem.Release(1)

			// 执行探活
			result := j.prober.Probe(gctx, ch)

			// 构造 ProbeHistory 记录
			record := &models.ProbeHistory{
				ChannelID:    ch.ID,
				Endpoint:     result.Endpoint,
				HTTPStatus:   result.HTTPStatus,
				ErrorMsg:     result.ErrorMsg,
				DurationMs:   result.DurationMs,
				TS:           time.Now().UTC(),
				Source:       "auto",
				MetadataJSON: result.MetadataJSON,
			}

			// 发送到结果 channel
			select {
			case resultsCh <- record:
			case <-gctx.Done():
				return gctx.Err()
			}

			return nil
		})
	}

	// 等待所有探测完成
	if err := g.Wait(); err != nil {
		close(resultsCh)
		return err
	}
	close(resultsCh)

	// 3. 串行写库（避免 SQLite 并发写冲突）
	for record := range resultsCh {
		if err := j.probeRepo.Insert(ctx, record); err != nil {
			// 单条失败不阻塞其他记录（continue 而非 return）
			// 可以在此记录 log，但不影响整体流程
			continue
		}
	}

	// 4. 探活完成后评估规则（Story 1.2）
	if j.evaluator != nil {
		hits, err := j.evaluator.EvaluateAll(ctx, channelIDs)
		if err != nil {
			// 评估失败不阻塞探活流程（故障隔离）
			// TODO: 添加日志框架后记录
			// log.Error("evaluate rules failed", "error", err)
		} else {
			j.lastRuleHits = hits
			// 5. 提交禁用任务到 Disabler（Story 1.3）
			if j.disabler != nil {
				for _, hit := range hits {
					if hit.Action == "disable" {
						if err := j.disabler.Submit(int(hit.ChannelID), hit); err != nil {
							// 队列满或已关闭，记录但不中断 Tick
							// TODO: 添加日志框架后记录
							// log.Warn("disabler submit failed", "channelID", hit.ChannelID, "error", err)
							_ = err
						}
					}
				}
			}
		}
	}

	return nil
}

// Disabler 返回 disabler 实例，用于 main.go 优雅关闭
func (j *ProbeJob) Disabler() *Disabler {
	return j.disabler
}
