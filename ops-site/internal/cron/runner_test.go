package cron_test

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/cron"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// 超时路径测试
func TestRunner_Timeout(t *testing.T) {
	db := setupTestDB(t)
	cron.Init(db, alert.New(), testCfg())

	if err := cron.RegisterJob(cron.JobSpec{
		Name:     "slow-job",
		Schedule: "@every 50ms",
		Timeout:  100 * time.Millisecond,
		Run: func(ctx context.Context) error {
			select {
			case <-time.After(5 * time.Second):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}); err != nil {
		t.Fatalf("register: %v", err)
	}

	ctx := context.Background()
	if err := cron.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	_ = cron.Shutdown(ctx)

	var row opsdb.CronRunHistory
	db.Where("job_id = ? AND status = ?", "slow-job", "fail").First(&row)
	if row.Id == 0 {
		t.Fatal("want fail row from timeout, got none")
	}
}
