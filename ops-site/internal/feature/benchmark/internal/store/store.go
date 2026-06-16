package store

import (
	"database/sql"
	"fmt"

	_ "github.com/glebarez/go-sqlite"
)

// SchemaStatements 是 benchmark 两表的建表 DDL（移植自原单体 benchmark store schema）。
// 表名加 bench_ 前缀（bench_runs / bench_requests），避免与其它 NS 库歧义。
// 已去掉原 schemaSQL 里的 PRAGMA（WAL 等由 ops-site localstore 统一管理）。
// 拆成独立语句切片，便于 localstore 逐条 Exec；migrations.go 直接复用此切片。
var SchemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS bench_runs (
  id TEXT PRIMARY KEY,
  started_at INTEGER NOT NULL,
  stopped_at INTEGER,
  config_json TEXT NOT NULL
)`,
	`CREATE TABLE IF NOT EXISTS bench_requests (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  run_id TEXT NOT NULL,
  model TEXT NOT NULL,
  category TEXT,
  template_id TEXT,
  stream INTEGER NOT NULL DEFAULT 0,
  status_code INTEGER,
  success INTEGER NOT NULL DEFAULT 0,
  error_kind TEXT,
  error_msg TEXT,
  latency_ms INTEGER,
  prompt_tokens INTEGER NOT NULL DEFAULT 0,
  completion_tokens INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens INTEGER NOT NULL DEFAULT 0,
  cache_creation_tokens INTEGER NOT NULL DEFAULT 0,
  reasoning_tokens INTEGER NOT NULL DEFAULT 0,
  total_tokens INTEGER NOT NULL DEFAULT 0,
  usage_estimated INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
)`,
	`CREATE INDEX IF NOT EXISTS idx_bench_req_run_time ON bench_requests(run_id, created_at)`,
	`CREATE INDEX IF NOT EXISTS idx_bench_req_model_time ON bench_requests(model, created_at)`,
	`CREATE INDEX IF NOT EXISTS idx_bench_req_created ON bench_requests(created_at)`,
}

type Store struct {
	db *sql.DB
}

type Run struct {
	ID         string
	StartedAt  int64
	StoppedAt  *int64
	ConfigJSON string
}

type Request struct {
	ID                  int64
	RunID               string
	Model               string
	Category            string
	TemplateID          string
	Stream              bool
	StatusCode          int
	Success             bool
	ErrorKind           string
	ErrorMsg            string
	LatencyMs           int64
	PromptTokens        int64
	CompletionTokens    int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	ReasoningTokens     int64
	TotalTokens         int64
	UsageEstimated      bool
	CreatedAt           int64
}

// NewStore 包装一个已建表的 *sql.DB（由 ops-site localstore.DB(NS) 提供，
// 建表与 PRAGMA 由 localstore 统一执行）。feature 走这条路径。
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// Open 自建库 + 建表，仅供单测使用（独立 sqlite 文件 + WAL）。
func Open(path string) (*Store, error) {
	dsn := path + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(3000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	db.SetMaxOpenConns(1)
	for _, ddl := range SchemaStatements {
		if _, err := db.Exec(ddl); err != nil {
			db.Close()
			return nil, fmt.Errorf("schema: %w", err)
		}
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) UpsertRun(r Run) error {
	_, err := s.db.Exec(`INSERT INTO bench_runs(id, started_at, stopped_at, config_json) VALUES(?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET stopped_at = excluded.stopped_at, config_json = excluded.config_json`,
		r.ID, r.StartedAt, r.StoppedAt, r.ConfigJSON)
	return err
}

func (s *Store) InsertBatch(rs []Request) error {
	if len(rs) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO bench_requests
		(run_id, model, category, template_id, stream, status_code, success, error_kind, error_msg, latency_ms,
		 prompt_tokens, completion_tokens, cache_read_tokens, cache_creation_tokens, reasoning_tokens, total_tokens,
		 usage_estimated, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rs {
		if _, err := stmt.Exec(
			r.RunID, r.Model, r.Category, r.TemplateID, boolInt(r.Stream),
			r.StatusCode, boolInt(r.Success), r.ErrorKind, r.ErrorMsg, r.LatencyMs,
			r.PromptTokens, r.CompletionTokens, r.CacheReadTokens, r.CacheCreationTokens,
			r.ReasoningTokens, r.TotalTokens, boolInt(r.UsageEstimated), r.CreatedAt,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Recent(limit int, model string) ([]Request, error) {
	q := `SELECT id, run_id, model, category, template_id, stream, status_code, success, error_kind, error_msg,
	  latency_ms, prompt_tokens, completion_tokens, cache_read_tokens, cache_creation_tokens, reasoning_tokens,
	  total_tokens, usage_estimated, created_at FROM bench_requests`
	args := []interface{}{}
	if model != "" {
		q += " WHERE model = ?"
		args = append(args, model)
	}
	q += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		var r Request
		var stream, success, est int
		if err := rows.Scan(&r.ID, &r.RunID, &r.Model, &r.Category, &r.TemplateID,
			&stream, &r.StatusCode, &success, &r.ErrorKind, &r.ErrorMsg,
			&r.LatencyMs, &r.PromptTokens, &r.CompletionTokens, &r.CacheReadTokens,
			&r.CacheCreationTokens, &r.ReasoningTokens, &r.TotalTokens, &est, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Stream = stream != 0
		r.Success = success != 0
		r.UsageEstimated = est != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) PruneBefore(tsMillis int64) error {
	_, err := s.db.Exec("DELETE FROM bench_requests WHERE created_at < ?", tsMillis)
	return err
}

// IterateRun 按 created_at 升序流式回放某个 run 的全部 requests。
// 用途：进程启动时回灌 Aggregator，重启不丢累计。
func (s *Store) IterateRun(runID string, fn func(Request) error) error {
	rows, err := s.db.Query(`SELECT id, run_id, model, category, template_id, stream, status_code, success, error_kind, error_msg,
	  latency_ms, prompt_tokens, completion_tokens, cache_read_tokens, cache_creation_tokens, reasoning_tokens,
	  total_tokens, usage_estimated, created_at FROM bench_requests WHERE run_id = ? ORDER BY id ASC`, runID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var r Request
		var stream, success, est int
		if err := rows.Scan(&r.ID, &r.RunID, &r.Model, &r.Category, &r.TemplateID,
			&stream, &r.StatusCode, &success, &r.ErrorKind, &r.ErrorMsg,
			&r.LatencyMs, &r.PromptTokens, &r.CompletionTokens, &r.CacheReadTokens,
			&r.CacheCreationTokens, &r.ReasoningTokens, &r.TotalTokens, &est, &r.CreatedAt); err != nil {
			return err
		}
		r.Stream = stream != 0
		r.Success = success != 0
		r.UsageEstimated = est != 0
		if err := fn(r); err != nil {
			return err
		}
	}
	return rows.Err()
}

func boolInt(b bool) int { if b { return 1 }; return 0 }
