// Package store 持久化检测记录到本服务私有的 SQLite。
//
// # 为什么档位与模型不入库
//
// 配置在 probe.yaml，库里只有运行记录。代价是改档位要重启服务，换来的是
// 配置单一来源——不必维护"库里的档位"与"文件里的档位"的一致性，也不必为
// 配置做 CRUD 与并发控制。
//
// # 失败分类是核心语义
//
// platform_error（cctest 自身不可达）与 target_error（cctest 跑完并报告目标站
// 有问题）在页面上含义完全相反：前者是我们的监控失效，与服务质量无关；后者
// 正是我们要发现的问题。混淆两者会让异常被掩盖成"数据缺失"。
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "github.com/glebarez/go-sqlite" // 注册纯 Go sqlite driver（名为 "sqlite"）

	"github.com/QuantumNous/new-api/cctest-probe/internal/cctest"
)

// 任务状态。
const (
	StatusPending = "pending"
	StatusRunning = "running"
	StatusDone    = "done"
	StatusFailed  = "failed"
)

// 失败类型。见包注释说明为什么必须区分。
const (
	// FailurePlatform 是 cctest 平台侧失败：网络不通、5xx、401、credit 耗尽。
	// 我们的监控没跑成，不代表我们的服务有问题。
	FailurePlatform = "platform_error"
	// FailureTarget 是 cctest 跑完了但报告目标站返回错误。我们的服务有问题。
	FailureTarget = "target_error"
	// FailureTimeout 是任务超过 task_timeout 仍未终态。
	FailureTimeout = "timeout"
)

// 检测深度。
const (
	DepthShallow = "shallow"
	DepthDeep    = "deep"
)

// Run 是一条检测记录。
type Run struct {
	ID       int64
	TierID   string // Quality scope ID: legacy tier ID, or group ID in group mode.
	Model    string
	Depth    string
	Mode     string
	Provider string

	CCTestTaskID string
	Status       string
	FailureKind  string
	ErrorMessage string

	VerdictKey       string
	TotalScore       *int
	ResponseModel    string
	StreamChannel    string
	NonStreamChannel string
	LatencyMs        *int
	SwapSuspected    *bool

	ScoresJSON      json.RawMessage
	TokenAuditJSON  json.RawMessage
	AttributionJSON json.RawMessage
	RawJSON         json.RawMessage

	StartedAt  int64
	FinishedAt int64
}

// Store 封装 SQLite 读写。
type Store struct {
	db *sql.DB
}

// Open 打开（或创建）数据库并执行迁移。
func Open(dbPath string) (*Store, error) {
	// 纯 Go sqlite 不自建父目录，首次部署时 data/ 往往不存在。
	if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("创建数据目录 %s: %w", dir, err)
		}
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("打开数据库 %s: %w", dbPath, err)
	}
	if err := applyMigrations(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// Close 关闭数据库。
func (s *Store) Close() error { return s.db.Close() }

// DB 暴露底层句柄供同包的查询文件使用。
func (s *Store) DB() *sql.DB { return s.db }

func applyMigrations(db *sql.DB) error {
	for _, ddl := range Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			// ADD COLUMN 类增量迁移在旧库上重复执行会报 duplicate column，
			// 属幂等可忽略。
			if strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
				continue
			}
			return fmt.Errorf("执行迁移: %w", err)
		}
	}
	// 一次性清空必须在建表之后：它要 DROP 并重建 availability_state，
	// 而那张表的存在性由上面的 DDL 保证。
	return resetAvailabilityForV2(db)
}

// CreateRun 插入一条 pending 记录并回填 ID。
func (s *Store) CreateRun(ctx context.Context, r *Run) (int64, error) {
	if r.Status == "" {
		r.Status = StatusPending
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO probe_runs(tier_id, model, depth, provider, status, started_at)
		 VALUES(?,?,?,?,?,?)`,
		r.TierID, r.Model, r.Depth, r.Provider, r.Status, r.StartedAt)
	if err != nil {
		return 0, fmt.Errorf("插入检测记录: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("读取插入 id: %w", err)
	}
	r.ID = id
	return id, nil
}

// MarkRunning 记录 cctest 返回的 taskID 并转为 running。
//
// taskID 必须在这一步落库：重启恢复靠它继续轮询，而 credit 在 StartCheck
// 成功时已经扣掉，丢了 taskID 就等于白花一次。
func (s *Store) MarkRunning(ctx context.Context, id int64, taskID string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE probe_runs SET status=?, cctest_task_id=? WHERE id=?`,
		StatusRunning, taskID, id)
	if err != nil {
		return fmt.Errorf("标记运行中: %w", err)
	}
	return nil
}

// CompleteRun 按 cctest 的终态响应落库。
//
// 分类规则（spec §5.3）：status=done → done；status=error → failed +
// target_error。平台侧失败不走这里，由 FailRun 以 platform_error 记录。
func (s *Store) CompleteRun(ctx context.Context, id int64, res *cctest.CheckResult, finishedAt int64) error {
	status, failureKind := StatusDone, ""
	if res.Status == cctest.StatusError {
		status, failureKind = StatusFailed, FailureTarget
	}

	var attributionJSON []byte
	var swapSuspected *bool
	if res.Attribution != nil {
		raw, err := json.Marshal(res.Attribution)
		if err != nil {
			return fmt.Errorf("序列化归因结论: %w", err)
		}
		attributionJSON = raw
		swap := res.Attribution.SwapSuspected
		swapSuspected = &swap
	}

	var scoresJSON []byte
	if len(res.Scores) > 0 {
		raw, err := json.Marshal(res.Scores)
		if err != nil {
			return fmt.Errorf("序列化维度评分: %w", err)
		}
		scoresJSON = raw
	}

	// 失败的任务没有判定与总分，留空而非写 0——0 分在 cctest 的语义里
	// 是 not_claude，与"没测出来"完全不同。
	var totalScore, latencyMs *int
	if status == StatusDone {
		total := res.Total
		totalScore = &total
		if res.LatencyMs > 0 {
			lat := res.LatencyMs
			latencyMs = &lat
		}
	}

	_, err := s.db.ExecContext(ctx,
		`UPDATE probe_runs SET
		   status=?, failure_kind=?, error_message=?, mode=?,
		   verdict_key=?, total_score=?, response_model=?,
		   stream_channel=?, non_stream_channel=?, latency_ms=?,
		   swap_suspected=?, scores_json=?, token_audit_json=?,
		   attribution_json=?, raw_json=?, finished_at=?
		 WHERE id=?`,
		// DisplayMode 而非裸 Mode：深测响应不含 mode 字段，
		// 裸存会在历史表留空白格
		status, failureKind, res.Error, res.DisplayMode(),
		verdictOf(status, res.VerdictKey), totalScore, res.ResponseModel,
		res.StreamChannel, res.NonStreamChannel, latencyMs,
		swapSuspected, string(scoresJSON), string(res.TokenAudit),
		string(attributionJSON), string(res.Raw), finishedAt,
		id)
	if err != nil {
		return fmt.Errorf("写入检测结果: %w", err)
	}
	return nil
}

// verdictOf 在失败时抹掉判定：cctest 在 status=error 时不给 verdictKey，
// 但防御性地确保失败记录不带判定，避免展示层把失败画成某种结论。
func verdictOf(status, verdictKey string) string {
	if status != StatusDone {
		return ""
	}
	return verdictKey
}

// FailRun 记录平台侧失败或超时。
func (s *Store) FailRun(ctx context.Context, id int64, kind, msg string, finishedAt int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE probe_runs SET status=?, failure_kind=?, error_message=?, finished_at=?
		 WHERE id=?`,
		StatusFailed, kind, msg, finishedAt, id)
	if err != nil {
		return fmt.Errorf("标记失败: %w", err)
	}
	return nil
}

// ListInFlight 返回尚未终态的记录，供重启恢复继续轮询。
func (s *Store) ListInFlight(ctx context.Context) ([]Run, error) {
	rows, err := s.db.QueryContext(ctx,
		runSelectColumns+` FROM probe_runs WHERE status IN (?,?) ORDER BY started_at`,
		StatusPending, StatusRunning)
	if err != nil {
		return nil, fmt.Errorf("查询在途任务: %w", err)
	}
	defer func() { _ = rows.Close() }()
	return scanRuns(rows)
}

// StaleRunningIDs 返回 started_at 早于 before 且仍在 running 的记录 id。
// 这些是上次进程被 kill 留下的僵尸，启动时要清理成 failed。
func (s *Store) StaleRunningIDs(ctx context.Context, before int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id FROM probe_runs WHERE status IN (?,?) AND started_at < ?`,
		StatusPending, StatusRunning, before)
	if err != nil {
		return nil, fmt.Errorf("查询僵尸任务: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("扫描僵尸任务 id: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RunByID 按 id 取单条记录。
func (s *Store) RunByID(ctx context.Context, id int64) (*Run, error) {
	rows, err := s.db.QueryContext(ctx,
		runSelectColumns+` FROM probe_runs WHERE id=?`, id)
	if err != nil {
		return nil, fmt.Errorf("查询检测记录: %w", err)
	}
	defer func() { _ = rows.Close() }()

	runs, err := scanRuns(rows)
	if err != nil {
		return nil, err
	}
	if len(runs) == 0 {
		return nil, fmt.Errorf("检测记录 %d 不存在", id)
	}
	return &runs[0], nil
}

// runSelectColumns 是所有读取路径共用的列清单，保证 scanRuns 的顺序一致。
const runSelectColumns = `SELECT
	id, tier_id, model, depth, mode, provider,
	cctest_task_id, status, failure_kind, error_message,
	verdict_key, total_score, response_model,
	stream_channel, non_stream_channel, latency_ms, swap_suspected,
	scores_json, token_audit_json, attribution_json, raw_json,
	started_at, finished_at`

func scanRuns(rows *sql.Rows) ([]Run, error) {
	var out []Run
	for rows.Next() {
		var r Run
		var scores, tokenAudit, attribution, raw string
		var swap sql.NullBool
		if err := rows.Scan(
			&r.ID, &r.TierID, &r.Model, &r.Depth, &r.Mode, &r.Provider,
			&r.CCTestTaskID, &r.Status, &r.FailureKind, &r.ErrorMessage,
			&r.VerdictKey, &r.TotalScore, &r.ResponseModel,
			&r.StreamChannel, &r.NonStreamChannel, &r.LatencyMs, &swap,
			&scores, &tokenAudit, &attribution, &raw,
			&r.StartedAt, &r.FinishedAt,
		); err != nil {
			return nil, fmt.Errorf("扫描检测记录: %w", err)
		}
		if swap.Valid {
			v := swap.Bool
			r.SwapSuspected = &v
		}
		r.ScoresJSON = rawOrNil(scores)
		r.TokenAuditJSON = rawOrNil(tokenAudit)
		r.AttributionJSON = rawOrNil(attribution)
		r.RawJSON = rawOrNil(raw)
		out = append(out, r)
	}
	return out, rows.Err()
}

// rawOrNil 把空字符串转成 nil，让"没有这个字段"与"字段是空 JSON"可区分。
func rawOrNil(s string) json.RawMessage {
	if s == "" {
		return nil
	}
	return json.RawMessage(s)
}
