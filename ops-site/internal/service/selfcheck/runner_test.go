package selfcheck

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/alert/fallbackmail"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	_ "github.com/glebarez/go-sqlite"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ---------------------------------------------------------------------------
// 测试辅助：内存 GORM DB（包含 audit_log 表）
// ---------------------------------------------------------------------------

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	if err := db.AutoMigrate(&opsdb.AuditLog{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// ---------------------------------------------------------------------------
// 测试辅助：假 alert.Channel（支持 Send 返回固定 error）
// ---------------------------------------------------------------------------

// fakeChannel 已在 check_test.go 中定义（同 package），
// 这里不重复声明，使用同名类型即可。
// 若编译器报 duplicate，则将 check_test.go 中的定义改为 exported 或合并。
// 实际上两者在同一 package，只定义一次 — 此处改名为 stubChannel。

type stubChannel struct {
	name string
	err  error
}

func (s stubChannel) Name() string                    { return s.name }
func (s stubChannel) Send(_ context.Context, _ alert.Event) error { return s.err }

// ---------------------------------------------------------------------------
// 测试辅助：假 fallbackmail.Sender（用真实对象但不配置 SMTP）
// ---------------------------------------------------------------------------

func unconfiguredMailer() *fallbackmail.Sender {
	return fallbackmail.NewSender(fallbackmail.Config{})
}

func configuredMailer() *fallbackmail.Sender {
	// 配置看起来合法（不真正发送），仅让 Configured() == true。
	return fallbackmail.NewSender(fallbackmail.Config{
		Host: "smtp.example.com",
		Port: 587,
		User: "u",
		Pass: "p",
		From: "from@example.com",
		To:   "to@example.com",
	})
}

// ---------------------------------------------------------------------------
// 测试辅助：记录 alert.Send 调用的假 dispatcher（via 替换 globalDispatcher）
// ---------------------------------------------------------------------------

// capturedAlerts 收集被 alert.Send 路由到 generic dispatcher 的事件。
// 因 alert.globalDispatcher 是 package-private，我们用 fakeDispatcher
// 实现 alert.Dispatcher 并通过 alert.InitDispatcher 注入。
// 但 alert.InitDispatcher 也是 package-private，所以改用另一方案：
// 在测试里注入一个自定义 Runner，让 sendCriticalAlert 的 generic dispatcher
// 调用可以被断言（通过 audit_log 落库情况验证行为）。

// ---------------------------------------------------------------------------
// 测试辅助：创建有效归档文件
// ---------------------------------------------------------------------------

func createMockArchive(t *testing.T, dir, yyyymm string) {
	t.Helper()
	archiveDir := filepath.Join(dir, "archives")
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		t.Fatalf("mkdirAll: %v", err)
	}
	path := filepath.Join(archiveDir, "ops-site-archive-"+yyyymm+".db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE probe_history(id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
}

// ---------------------------------------------------------------------------
// 测试辅助：统计 audit_log 行数
// ---------------------------------------------------------------------------

func countAuditLogs(t *testing.T, db *gorm.DB, action string) int64 {
	t.Helper()
	var n int64
	db.Model(&opsdb.AuditLog{}).Where("action = ?", action).Count(&n)
	return n
}

// ---------------------------------------------------------------------------
// 测试辅助：构造一个全健康 Runner
// ---------------------------------------------------------------------------

type runnerFixture struct {
	db      *gorm.DB
	dataDir string
	now     time.Time
}

func newFixture(t *testing.T) runnerFixture {
	t.Helper()
	dir := t.TempDir()
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	// 创建上月（2026-05）归档
	createMockArchive(t, dir, "202605")
	return runnerFixture{db: newTestDB(t), dataDir: dir, now: now}
}

// ---------------------------------------------------------------------------
// T1: 健康路径 — 全 OK → SevHealthy
// ---------------------------------------------------------------------------

func TestRunner_Healthy(t *testing.T) {
	f := newFixture(t)
	r := NewRunner(
		f.db,
		fakeSQLClient{},      // OK
		fakeAdminPingClient{}, // OK
		unconfiguredMailer(),
		[]alert.Channel{
			stubChannel{name: "dingtalk", err: nil},
		},
		f.dataDir,
	)

	sev, err := r.Run(context.Background(), f.now)
	if sev != SevHealthy {
		t.Errorf("want SevHealthy, got %v", sev)
	}
	if err != nil {
		t.Errorf("want nil error, got %v", err)
	}
	// audit_log 不应有任何行
	if n := countAuditLogs(t, f.db, "degraded"); n != 0 {
		t.Errorf("unexpected degraded audit rows: %d", n)
	}
	if n := countAuditLogs(t, f.db, "critical"); n != 0 {
		t.Errorf("unexpected critical audit rows: %d", n)
	}
}

// ---------------------------------------------------------------------------
// T2: Degraded — 1 个渠道失败，其他全 OK → SevDegraded + audit_log
// ---------------------------------------------------------------------------

func TestRunner_Degraded_OneChannelFail(t *testing.T) {
	f := newFixture(t)
	r := NewRunner(
		f.db,
		fakeSQLClient{},      // PG OK
		fakeAdminPingClient{}, // Admin OK
		unconfiguredMailer(),
		[]alert.Channel{
			stubChannel{name: "dingtalk", err: errors.New("connect timeout")},
			stubChannel{name: "webhook", err: nil}, // 还有 OK 的渠道
		},
		f.dataDir, // archive OK
	)

	sev, err := r.Run(context.Background(), f.now)
	if sev != SevDegraded {
		t.Errorf("want SevDegraded, got %v", sev)
	}
	if err == nil {
		t.Error("want non-nil error for degraded")
	}
	// 应落一条 degraded audit_log
	if n := countAuditLogs(t, f.db, "degraded"); n != 1 {
		t.Errorf("want 1 degraded audit row, got %d", n)
	}
	// 不应触发 critical
	if n := countAuditLogs(t, f.db, "critical"); n != 0 {
		t.Errorf("unexpected critical audit rows: %d", n)
	}
}

// ---------------------------------------------------------------------------
// T3: Critical (PG fail) + fallback mail 已配置（但 SMTP 不通）
//     → SevCritical + critical audit_log + fallback mail 被尝试
// ---------------------------------------------------------------------------

func TestRunner_Critical_PGFail_FallbackMailConfigured(t *testing.T) {
	f := newFixture(t)

	// configuredMailer Configured() == true，但真正 Send 会因 SMTP 不通报错。
	// 测试重点：sev == Critical + audit_log critical 落库。
	// 忽略 Send 的 SMTP 错误（fallback 会降级到 generic dispatcher，globalDispatcher nil 时静默）。
	r := NewRunner(
		f.db,
		fakeSQLClient{err: errors.New("connection refused")}, // PG FAIL
		fakeAdminPingClient{},
		configuredMailer(),
		nil, // 无渠道
		f.dataDir,
	)

	sev, runErr := r.Run(context.Background(), f.now)
	if sev != SevCritical {
		t.Errorf("want SevCritical, got %v", sev)
	}
	if runErr == nil {
		t.Error("want non-nil error for critical")
	}
	// critical audit_log 必须落库
	if n := countAuditLogs(t, f.db, "critical"); n != 1 {
		t.Errorf("want 1 critical audit row, got %d", n)
	}
}

// ---------------------------------------------------------------------------
// T4: Critical + fallback mail 未配置 → 降级到 generic dispatcher
//     → SevCritical + critical audit_log
// ---------------------------------------------------------------------------

func TestRunner_Critical_FallbackMailUnconfigured(t *testing.T) {
	f := newFixture(t)

	// Admin API 失败 → Critical；fallback mail 未配置。
	r := NewRunner(
		f.db,
		fakeSQLClient{},
		fakeAdminPingClient{err: errors.New("401 unauthorized")}, // Admin FAIL
		unconfiguredMailer(), // Configured() == false
		nil,
		f.dataDir,
	)

	sev, runErr := r.Run(context.Background(), f.now)
	if sev != SevCritical {
		t.Errorf("want SevCritical, got %v", sev)
	}
	if runErr == nil {
		t.Error("want non-nil error for critical")
	}
	// critical audit_log 必须落库（即使 generic dispatcher 静默失败）
	if n := countAuditLogs(t, f.db, "critical"); n != 1 {
		t.Errorf("want 1 critical audit row, got %d", n)
	}
}

// ---------------------------------------------------------------------------
// T5: Critical — 所有 alert channel 都失败 → SevCritical
// ---------------------------------------------------------------------------

func TestRunner_Critical_AllChannelsFail(t *testing.T) {
	f := newFixture(t)
	r := NewRunner(
		f.db,
		fakeSQLClient{},      // PG OK
		fakeAdminPingClient{}, // Admin OK
		unconfiguredMailer(),
		[]alert.Channel{
			stubChannel{name: "dingtalk", err: errors.New("dingtalk error")},
			stubChannel{name: "webhook", err: errors.New("webhook error")},
		},
		f.dataDir, // archive OK
	)

	sev, runErr := r.Run(context.Background(), f.now)
	if sev != SevCritical {
		t.Errorf("want SevCritical, got %v", sev)
	}
	if runErr == nil {
		t.Error("want non-nil error for critical")
	}
	if n := countAuditLogs(t, f.db, "critical"); n != 1 {
		t.Errorf("want 1 critical audit row, got %d", n)
	}
}

// ---------------------------------------------------------------------------
// T6: classifySeverity 单元测试
// ---------------------------------------------------------------------------

func TestClassifySeverity(t *testing.T) {
	cases := []struct {
		name     string
		failures []CheckFailure
		want     Severity
	}{
		{"empty", nil, SevHealthy},
		{"one degraded", []CheckFailure{{Name: "ch", Critical: false, Err: errors.New("x")}}, SevDegraded},
		{"one critical", []CheckFailure{{Name: "pg", Critical: true, Err: errors.New("x")}}, SevCritical},
		{
			"mixed: degraded + critical",
			[]CheckFailure{
				{Name: "ch", Critical: false, Err: errors.New("x")},
				{Name: "pg", Critical: true, Err: errors.New("x")},
			},
			SevCritical,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := classifySeverity(c.failures)
			if got != c.want {
				t.Errorf("want %v, got %v", c.want, got)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// T7: aggregateChannelErrors 单元测试
// ---------------------------------------------------------------------------

func TestAggregateChannelErrors(t *testing.T) {
	t.Run("all ok", func(t *testing.T) {
		results := []ChannelResult{
			{Channel: "a", OK: true},
			{Channel: "b", OK: true},
		}
		if got := aggregateChannelErrors(results); got != nil {
			t.Errorf("want nil, got %v", got)
		}
	})

	t.Run("partial failure not critical", func(t *testing.T) {
		results := []ChannelResult{
			{Channel: "a", OK: false, Err: errors.New("err")},
			{Channel: "b", OK: true},
		}
		failures := aggregateChannelErrors(results)
		if len(failures) != 1 {
			t.Fatalf("want 1 failure, got %d", len(failures))
		}
		if failures[0].Critical {
			t.Error("partial failure should not be Critical")
		}
	})

	t.Run("all channels fail → critical", func(t *testing.T) {
		results := []ChannelResult{
			{Channel: "a", OK: false, Err: errors.New("err a")},
			{Channel: "b", OK: false, Err: errors.New("err b")},
		}
		failures := aggregateChannelErrors(results)
		if len(failures) != 2 {
			t.Fatalf("want 2 failures, got %d", len(failures))
		}
		for _, f := range failures {
			if !f.Critical {
				t.Errorf("all-fail: channel %s should be Critical", f.Name)
			}
		}
	})
}

// ---------------------------------------------------------------------------
// T8: buildFailureBody 格式检查
// ---------------------------------------------------------------------------

func TestBuildFailureBody(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	failures := []CheckFailure{
		{Name: "pg", Critical: true, Err: errors.New("refused")},
		{Name: "ch:dingtalk", Critical: false, Err: errors.New("timeout")},
	}
	body := buildFailureBody(failures, now)
	if !strings.Contains(body, "2026-06") {
		t.Error("body should contain month stamp")
	}
	if !strings.Contains(body, "critical") {
		t.Error("body should mention critical")
	}
	if !strings.Contains(body, "degraded") {
		t.Error("body should mention degraded label")
	}
	if !strings.Contains(body, "pg") {
		t.Error("body should mention check name")
	}
}

// ---------------------------------------------------------------------------
// 编译期确认：Severity 常量值符合预期
// ---------------------------------------------------------------------------

var _ = func() bool {
	if SevHealthy != "healthy" || SevDegraded != "degraded" || SevCritical != "critical" {
		panic(fmt.Sprintf("severity constants changed: %s %s %s", SevHealthy, SevDegraded, SevCritical))
	}
	return true
}()

// ---------------------------------------------------------------------------
// 竞态检测辅助：并发 Run 不应 panic
// ---------------------------------------------------------------------------

func TestRunner_ConcurrentRuns_NoPanic(t *testing.T) {
	f := newFixture(t)
	r := NewRunner(
		f.db,
		fakeSQLClient{},
		fakeAdminPingClient{},
		unconfiguredMailer(),
		nil,
		f.dataDir,
	)

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.Run(context.Background(), f.now) //nolint:errcheck
		}()
	}
	wg.Wait()
}
