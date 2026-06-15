package cron

import (
	"context"
	"time"
)

// JobSpec 注册契约；Name 必须全局唯一，对齐 cron_run_history.job_id
type JobSpec struct {
	Name     string                      // 全局唯一 job 标识
	Schedule string                      // 标准 5 字段 cron 或 @every Xs
	Run      func(context.Context) error // job 执行函数，nil 会被拒绝
	OnError  JobErrorHandler             // 可选，失败回调（nil = 不处理）
	Timeout  time.Duration               // 可选，0 = 使用 cfg.CronJobDefaultTimeoutSec
}

// JobErrorHandler 失败时被异步调用（不阻塞下次调度）
type JobErrorHandler func(ctx context.Context, jobName string, err error)

// jobRecord 内部状态，不对外暴露
type jobRecord struct {
	Spec   JobSpec
	LastID int64 // 最近一次 history 行的 id
}

// JobSummary 对外导出的 job 摘要（用于 GET /api/cron-jobs）
type JobSummary struct {
	Name                string     `json:"name"`
	Schedule            string     `json:"schedule"`
	LastRunAt           *time.Time `json:"last_run_at"`
	LastStatus          string     `json:"last_status"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
}
