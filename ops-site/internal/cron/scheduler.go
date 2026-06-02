package cron

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	gocron "github.com/go-co-op/gocron/v2"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

var (
	mu           sync.Mutex
	pendingSpecs []JobSpec
	records      []jobRecord
	started      atomic.Bool
	sched        gocron.Scheduler
	deps         dependencies
)

type dependencies struct {
	db      *gorm.DB
	alerter alert.Alerter
	cfg     *config.Config
}

// Init 装配调度器依赖，必须在 RegisterJob 之前调用。
func Init(db *gorm.DB, alerter alert.Alerter, cfg *config.Config) {
	mu.Lock()
	defer mu.Unlock()
	deps = dependencies{db: db, alerter: alerter, cfg: cfg}
	// 重置全局状态（便于测试）
	pendingSpecs = nil
	records = nil
	started.Store(false)
}

// RegisterJob 注册一个 job；Start 之前调用进入 pending 队列。
func RegisterJob(spec JobSpec) error {
	if spec.Run == nil {
		return ErrJobRunNil
	}
	mu.Lock()
	defer mu.Unlock()
	for _, r := range records {
		if r.Spec.Name == spec.Name {
			return ErrJobNameDuplicated
		}
	}
	for _, p := range pendingSpecs {
		if p.Name == spec.Name {
			return ErrJobNameDuplicated
		}
	}
	pendingSpecs = append(pendingSpecs, spec)
	return nil
}

// Start 启动调度器：reconcile → 创建 scheduler → 注册所有 pending jobs → 启动。
func Start(ctx context.Context) error {
	if !started.CompareAndSwap(false, true) {
		return ErrSchedulerAlreadyStarted
	}

	// 启动期 reconcile：清理所有 running 孤儿行
	reconciled, err := opsdb.ReconcileOrphanRunning(ctx, deps.db)
	if err != nil {
		return fmt.Errorf("cron reconcile failed: %w", err)
	}
	log.Printf("[cron] reconciled %d orphan running rows", reconciled)

	defaultTimeout := time.Duration(deps.cfg.CronJobDefaultTimeoutSec) * time.Second

	s, err := gocron.NewScheduler(
		gocron.WithLocation(time.UTC),
	)
	if err != nil {
		return fmt.Errorf("create scheduler: %w", err)
	}
	sched = s

	mu.Lock()
	for _, spec := range pendingSpecs {
		wrapped := wrappedRun(deps.db, spec, defaultTimeout)
		var jobDef gocron.JobDefinition
		if strings.HasPrefix(spec.Schedule, "@every ") {
			dur, parseErr := time.ParseDuration(strings.TrimPrefix(spec.Schedule, "@every "))
			if parseErr != nil {
				mu.Unlock()
				return fmt.Errorf("register job %s: %w", spec.Name, ErrJobScheduleInvalid)
			}
			jobDef = gocron.DurationJob(dur)
		} else {
			jobDef = gocron.CronJob(spec.Schedule, false)
		}
		_, jobErr := sched.NewJob(jobDef, gocron.NewTask(wrapped))
		if jobErr != nil {
			mu.Unlock()
			return fmt.Errorf("register job %s: %w", spec.Name, ErrJobScheduleInvalid)
		}
		records = append(records, jobRecord{Spec: spec})
	}
	pendingSpecs = nil
	mu.Unlock()

	sched.Start()
	log.Printf("[cron] scheduler started, jobs=%d, reconciled=%d", len(records), reconciled)
	return nil
}

// Shutdown 优雅关闭调度器，等待 in-flight job 完成。
func Shutdown(ctx context.Context) error {
	if sched == nil {
		return nil
	}
	graceSec := time.Duration(deps.cfg.CronShutdownGraceSec) * time.Second
	done := make(chan error, 1)
	go func() {
		done <- sched.Shutdown()
	}()
	select {
	case err := <-done:
		log.Printf("[cron] scheduler shutdown complete")
		return err
	case <-time.After(graceSec):
		log.Printf("[cron] shutdown grace period (%s) exceeded, forcing", graceSec)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Snapshot 返回所有已注册 job 的 JobSpec 副本（不含函数指针），供 service 层拼 schedule。
func Snapshot() []JobSpec {
	mu.Lock()
	defer mu.Unlock()
	out := make([]JobSpec, len(records))
	for i, r := range records {
		out[i] = JobSpec{Name: r.Spec.Name, Schedule: r.Spec.Schedule}
	}
	return out
}
