// Package jobs 提供极简 interval-only 后台任务调度（无 cron 表达式）。
package jobs

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Job 是一个 interval-only 后台任务。Run 出错只记 log + 跳过本轮，不中断调度。
type Job struct {
	Name     string
	Interval time.Duration
	Run      func(ctx context.Context) error
}

// Scheduler 按 interval 跑已注册的 Job，每 job 一 goroutine + ticker。
type Scheduler struct {
	logger *slog.Logger
	jobs   []Job
	wg     sync.WaitGroup
}

// NewScheduler 构造调度器。
func NewScheduler(logger *slog.Logger) *Scheduler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Scheduler{logger: logger}
}

// Register 注册一个或多个 job（须在 Start 前调用）。
func (s *Scheduler) Register(jobs ...Job) {
	s.jobs = append(s.jobs, jobs...)
}

// Start 为每个 job 起一个 goroutine，直到 ctx 取消。
func (s *Scheduler) Start(ctx context.Context) {
	for _, j := range s.jobs {
		s.wg.Add(1)
		go s.run(ctx, j)
	}
}

// Wait 阻塞直到所有 job goroutine 退出。
func (s *Scheduler) Wait() { s.wg.Wait() }

func (s *Scheduler) run(ctx context.Context, j Job) {
	defer s.wg.Done()
	ticker := time.NewTicker(j.Interval)
	defer ticker.Stop()
	// 启动后立即跑一次，避免新导入/重启后干等一个完整周期才有数据。
	if err := j.Run(ctx); err != nil {
		s.logger.Warn("job run failed", "job", j.Name, "err", err)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := j.Run(ctx); err != nil {
				s.logger.Warn("job run failed", "job", j.Name, "err", err)
			}
		}
	}
}
