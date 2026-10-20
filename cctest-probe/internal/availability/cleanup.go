package availability

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/cctest-probe/internal/store"
)

// cleanupInterval 是清理的检查间隔。保留期是天级，没必要更勤。
const cleanupInterval = time.Hour

// Cleaner 按保留天数删除过期的探针记录。
//
// 只碰 availability_probes。质量检测历史（probe_runs）是付费产生的，
// 删掉不可恢复；探针数据删了下一分钟就重新攒上。两者的代价完全不对称，
// 故这个类型刻意只有一个删除入口，不接受表名参数。
type Cleaner struct {
	store  *store.Store
	live   SnapshotSource
	logger *slog.Logger

	wg sync.WaitGroup
}

// NewCleaner 构造清理器。
func NewCleaner(st *store.Store, live SnapshotSource, logger *slog.Logger) *Cleaner {
	return &Cleaner{store: st, live: live, logger: logger}
}

// Start 立刻跑一次，然后每小时一次。非阻塞，用 Wait 等待收尾。
//
// 先跑一次再起定时器：不这样做的话，重启频繁的环境里清理永远不发生，
// 而库会一直长。
func (c *Cleaner) Start(ctx context.Context) {
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()

		c.runLogged(ctx, time.Now())

		ticker := time.NewTicker(cleanupInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				c.runLogged(ctx, now)
			}
		}
	}()
}

// Wait 等清理协程结束。
func (c *Cleaner) Wait() { c.wg.Wait() }

func (c *Cleaner) runLogged(ctx context.Context, now time.Time) {
	n, err := c.RunOnce(ctx, now)
	if err != nil {
		c.logger.Warn("清理过期探针记录失败", "err", err)
		return
	}
	if n > 0 {
		c.logger.Info("已清理过期探针记录", "deleted", n)
	}
}

// RunOnce 执行一次清理，返回删除行数。
//
// 保留天数每次从快照现取：管理员可在配置页改它，缓存就意味着改完要重启。
// 取到 0 表示"不清理"（用户的明确意图，见 config 对指针字段的说明）。
func (c *Cleaner) RunOnce(ctx context.Context, now time.Time) (int64, error) {
	days := c.live.Current().Cfg.Availability.EffectiveRetentionDays()
	if days <= 0 {
		return 0, nil
	}
	cutoff := now.AddDate(0, 0, -days).Unix()
	return c.store.DeleteProbesBefore(ctx, cutoff)
}
