package cronservice

import (
	"context"

	"gorm.io/gorm"

	icron "github.com/QuantumNous/new-api/ops-site/internal/cron"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

type Service struct{ db *gorm.DB }

func New(db *gorm.DB) *Service { return &Service{db: db} }

// ListRuns 分页查询 cron_run_history
func (s *Service) ListRuns(ctx context.Context, jobID string, limit, offset int) ([]opsdb.CronRunHistory, int64, error) {
	return opsdb.ListByJob(ctx, s.db, jobID, limit, offset)
}

// ListJobs 返回所有已注册 job 的摘要（schedule 来自 cron.Snapshot）
func (s *Service) ListJobs(ctx context.Context) ([]icron.JobSummary, error) {
	specs := icron.Snapshot()
	summaries := make([]icron.JobSummary, 0, len(specs))
	for _, spec := range specs {
		rows, _, err := opsdb.ListByJob(ctx, s.db, spec.Name, 1, 0)
		if err != nil {
			return nil, err
		}
		summary := icron.JobSummary{
			Name:     spec.Name,
			Schedule: spec.Schedule,
		}
		if len(rows) > 0 {
			summary.LastRunAt = &rows[0].StartedAt
			summary.LastStatus = rows[0].Status
		}
		// 计算连续失败次数（倒序找第一个非 fail 之前的 fail 数）
		statuses, err := opsdb.LatestNByJob(ctx, s.db, spec.Name, 10)
		if err != nil {
			return nil, err
		}
		for _, st := range statuses {
			if st == "fail" {
				summary.ConsecutiveFailures++
			} else {
				break
			}
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}
