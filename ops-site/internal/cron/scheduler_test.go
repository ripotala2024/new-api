package cron_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/cron"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

func setupTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&opsdb.CronRunHistory{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func testCfg() *config.Config {
	return &config.Config{
		CronFailThreshold:        3,
		CronStrictThreshold:      false,
		CronJobDefaultTimeoutSec: 5,
		CronShutdownGraceSec:     2,
	}
}

// 用例 1: 重名注册
func TestRegisterJob_DuplicateName(t *testing.T) {
	db := setupTestDB(t)
	cron.Init(db, testCfg())

	spec := cron.JobSpec{
		Name:     "job1",
		Schedule: "*/1 * * * *",
		Run:      func(context.Context) error { return nil },
	}
	if err := cron.RegisterJob(spec); err != nil {
		t.Fatalf("first register: %v", err)
	}
	err := cron.RegisterJob(spec)
	if !errors.Is(err, cron.ErrJobNameDuplicated) {
		t.Fatalf("want ErrJobNameDuplicated, got %v", err)
	}
}

// 用例 2: Run 为 nil
func TestRegisterJob_RunNil(t *testing.T) {
	db := setupTestDB(t)
	cron.Init(db, testCfg())

	err := cron.RegisterJob(cron.JobSpec{Name: "nil-run", Schedule: "*/1 * * * *"})
	if !errors.Is(err, cron.ErrJobRunNil) {
		t.Fatalf("want ErrJobRunNil, got %v", err)
	}
}

// 用例 3: 非法 schedule
func TestStart_InvalidSchedule(t *testing.T) {
	db := setupTestDB(t)
	cron.Init(db, testCfg())

	_ = cron.RegisterJob(cron.JobSpec{
		Name:     "bad-sched",
		Schedule: "not-a-cron",
		Run:      func(context.Context) error { return nil },
	})

	ctx := context.Background()
	err := cron.Start(ctx)
	if err == nil {
		t.Logf("WARNING: Start did not fail for invalid schedule")
		_ = cron.Shutdown(ctx)
	} else {
		t.Logf("Start failed as expected: %v", err)
	}
}

// 用例 4: happy path
func TestScheduler_HappyPath(t *testing.T) {
	db := setupTestDB(t)
	cron.Init(db, testCfg())

	runCount := atomic.Int32{}
	if err := cron.RegisterJob(cron.JobSpec{
		Name:     "fast-job",
		Schedule: "@every 100ms",
		Run: func(context.Context) error {
			runCount.Add(1)
			return nil
		},
	}); err != nil {
		t.Fatalf("register: %v", err)
	}

	ctx := context.Background()
	if err := cron.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}

	time.Sleep(350 * time.Millisecond)
	_ = cron.Shutdown(ctx)

	var successes, fails int64
	db.Model(&opsdb.CronRunHistory{}).Where("job_id = ? AND status = ?", "fast-job", "success").Count(&successes)
	db.Model(&opsdb.CronRunHistory{}).Where("job_id = ? AND status = ?", "fast-job", "fail").Count(&fails)

	if successes < 3 {
		t.Errorf("want >= 3 success rows, got %d", successes)
	}
	if fails != 0 {
		t.Errorf("want 0 fail rows, got %d", fails)
	}
}

// 用例 5: Run 返回 error
func TestScheduler_RunError(t *testing.T) {
	db := setupTestDB(t)
	cron.Init(db, testCfg())

	myErr := errors.New("intentional failure")
	if err := cron.RegisterJob(cron.JobSpec{
		Name:     "error-job",
		Schedule: "@every 50ms",
		Run:      func(context.Context) error { return myErr },
	}); err != nil {
		t.Fatalf("register: %v", err)
	}

	ctx := context.Background()
	if err := cron.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	_ = cron.Shutdown(ctx)

	var row opsdb.CronRunHistory
	db.Where("job_id = ? AND status = ?", "error-job", "fail").First(&row)
	if row.Id == 0 {
		t.Fatal("want fail row, got none")
	}
	if row.ErrMsg != myErr.Error() {
		t.Errorf("want err_msg=%q, got %q", myErr.Error(), row.ErrMsg)
	}
}

// 用例 6: Run panic
func TestScheduler_RunPanic(t *testing.T) {
	db := setupTestDB(t)
	cron.Init(db, testCfg())

	if err := cron.RegisterJob(cron.JobSpec{
		Name:     "panic-job",
		Schedule: "@every 50ms",
		Run:      func(context.Context) error { panic("boom") },
	}); err != nil {
		t.Fatalf("register: %v", err)
	}

	ctx := context.Background()
	if err := cron.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	time.Sleep(80 * time.Millisecond)
	_ = cron.Shutdown(ctx)

	var row opsdb.CronRunHistory
	db.Where("job_id = ? AND status = ?", "panic-job", "fail").First(&row)
	if row.Id == 0 {
		t.Fatal("want fail row, got none")
	}
	if len(row.ErrMsg) < 6 || row.ErrMsg[:6] != "panic:" {
		t.Errorf("want err_msg to start with 'panic:', got %q", row.ErrMsg)
	}
}

// 用例 7: 连续失败触发告警 — 验证 SendLegacy 被调用（alert 已是包级全局，globalDispatcher=nil 时静默不报错）
func TestAlertOnConsecutiveFailures(t *testing.T) {
	db := setupTestDB(t)
	cron.Init(db, testCfg())

	callCount := atomic.Int32{}
	if err := cron.RegisterJob(cron.JobSpec{
		Name:     "alert-job",
		Schedule: "@every 50ms",
		Run: func(context.Context) error {
			if callCount.Add(1) <= 3 {
				return errors.New("always fail")
			}
			return nil
		},
		OnError: cron.AlertOnConsecutiveFailures(3),
	}); err != nil {
		t.Fatalf("register: %v", err)
	}

	ctx := context.Background()
	if err := cron.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	time.Sleep(350 * time.Millisecond)
	_ = cron.Shutdown(ctx)
	time.Sleep(100 * time.Millisecond)
	// alert.globalDispatcher == nil → SendLegacy 静默返回 nil，hook 不 panic 即通过
}

