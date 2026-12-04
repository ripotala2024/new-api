package mirror

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "github.com/duckdb/duckdb-go/v2"
)

type CCHMirror struct {
	Source CCHSource
	Root string
	BatchSize int
	Interval time.Duration
	runMu sync.Mutex
	stateMu sync.RWMutex
	mu sync.RWMutex
	state CCHMirrorState
	status CCHMirrorStatus
}

type CCHMirrorState struct {
	Version int `json:"version"`
	RequestCursor CCHMirrorCursor `json:"request_cursor"`
	UsageCursor CCHMirrorCursor `json:"usage_cursor"`
	RequestFiles []string `json:"request_files,omitempty"`
	AttemptFiles []string `json:"attempt_files,omitempty"`
	UsageFiles []string `json:"usage_files,omitempty"`
	RequestRows int64 `json:"request_rows"`
	AttemptRows int64 `json:"attempt_rows"`
	UsageRows int64 `json:"usage_rows"`
	UpdatedAt int64 `json:"updated_at"`
}

type CCHMirrorStatus struct {
	Enabled bool `json:"enabled"`
	Running bool `json:"running"`
	LastStarted int64 `json:"last_started,omitempty"`
	LastFinished int64 `json:"last_finished,omitempty"`
	LastError string `json:"last_error,omitempty"`
	RequestRows int64 `json:"request_rows"`
	AttemptRows int64 `json:"attempt_rows"`
	UsageRows int64 `json:"usage_rows"`
	RequestCursor CCHMirrorCursor `json:"request_cursor"`
	UsageCursor CCHMirrorCursor `json:"usage_cursor"`
	DataAsOf int64 `json:"data_as_of,omitempty"`
	ObservedAt int64 `json:"observed_at"`
	Root string `json:"root,omitempty"`
}

const cchMirrorStateVersion = 1

// CCH corrections can arrive with the same PostgreSQL second and row ID as
// the persisted cursor. Re-read a bounded window each cycle and rely on
// published Parquet deduplication to keep the latest row visible.
const cchMirrorCorrectionWindow = 2 * time.Minute

func rewindCCHCursor(cursor CCHMirrorCursor) CCHMirrorCursor {
	window := int64(cchMirrorCorrectionWindow / time.Second)
	if cursor.Stamp <= window {
		return CCHMirrorCursor{}
	}
	return CCHMirrorCursor{Stamp: cursor.Stamp - window}
}

func cchCursorAfter(candidate, after CCHMirrorCursor) bool {
	return candidate.Stamp > after.Stamp || (candidate.Stamp == after.Stamp && candidate.ID > after.ID)
}

func NewCCHMirror(root string, source CCHSource, batchSize int, interval time.Duration) (*CCHMirror, error) {
	if err := source.Validate(); err != nil { return nil, err }
	if batchSize < 1 || batchSize > MaxBatchRows { return nil, errors.New("invalid CCH mirror batch size") }
	if interval < 10*time.Second || interval > time.Hour { return nil, errors.New("invalid CCH mirror interval") }
	root, err := filepath.Abs(filepath.Join(root, "cch"))
	if err != nil { return nil, err }
	for _, dir := range []string{root, filepath.Join(root, "requests"), filepath.Join(root, "attempts"), filepath.Join(root, "usage")} {
		if err := os.MkdirAll(dir, 0700); err != nil { return nil, err }
	}
	m := &CCHMirror{Source: source, Root: root, BatchSize: batchSize, Interval: interval}
	m.state.Version = cchMirrorStateVersion
	if data, err := os.ReadFile(filepath.Join(root, "state.json")); err == nil {
		if err := json.Unmarshal(data, &m.state); err != nil || m.state.Version != cchMirrorStateVersion {
			return nil, errors.New("invalid CCH mirror state")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	m.status = CCHMirrorStatus{Enabled:true, RequestRows:m.state.RequestRows, AttemptRows:m.state.AttemptRows, UsageRows:m.state.UsageRows, RequestCursor:m.state.RequestCursor, UsageCursor:m.state.UsageCursor, Root:root, ObservedAt:time.Now().Unix()}
	return m, nil
}

func (m *CCHMirror) Status() CCHMirrorStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := m.status
	m.stateMu.RLock()
	out.RequestCursor = m.state.RequestCursor
	out.UsageCursor = m.state.UsageCursor
	m.stateMu.RUnlock()
	out.ObservedAt = time.Now().Unix()
	out.Root = m.Root
	return out
}

func (m *CCHMirror) Run(ctx context.Context) {
	m.Once(ctx)
	ticker := time.NewTicker(m.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done(): return
		case <-ticker.C: m.Once(ctx)
		}
	}
}

func (m *CCHMirror) Once(ctx context.Context) error {
	m.runMu.Lock()
	defer m.runMu.Unlock()
	if err := ctx.Err(); err != nil { return err }
	m.mu.Lock()
	m.status.Running = true
	m.status.LastStarted = time.Now().Unix()
	m.status.LastError = ""
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.status.Running = false
		m.status.LastFinished = time.Now().Unix()
		m.mu.Unlock()
	}()
	inventory, err := m.Source.Inventory(ctx)
	if err != nil { return m.finishError(err) }
	if !inventory["message_request"] || !inventory["usage_ledger"] {
		return m.finishError(errors.New("CCH mirror required table is unavailable"))
	}
	cutoff := time.Now().Unix() - 60
	if cutoff <= 0 { return nil }
	var requestRows, attemptRows, usageRows int64
	m.stateMu.RLock()
	requestCursor := m.state.RequestCursor
	m.stateMu.RUnlock()
	requestQueryCursor := rewindCCHCursor(requestCursor)
	for {
		page, err := m.Source.PullRequests(ctx, requestQueryCursor, cutoff, m.BatchSize)
		if err != nil { return m.finishError(err) }
		if len(page.Rows) > 0 {
			file, err := m.writeRequests(ctx, page.Rows)
			if err != nil { return m.finishError(err) }
			m.stateMu.Lock()
			m.state.RequestFiles = append(m.state.RequestFiles, file)
			m.stateMu.Unlock()
			requestRows += int64(len(page.Rows))
		}
		if len(page.Attempts) > 0 {
			file, err := m.writeAttempts(ctx, page.Attempts)
			if err != nil { return m.finishError(err) }
			m.stateMu.Lock()
			m.state.AttemptFiles = append(m.state.AttemptFiles, file)
			m.stateMu.Unlock()
			attemptRows += int64(len(page.Attempts))
		}
		if !page.Exhausted && page.Next == requestQueryCursor {
			return m.finishError(errors.New("CCH request cursor did not advance"))
		}
		m.stateMu.Lock()
		m.state.RequestCursor = page.Next
		m.stateMu.Unlock()
		if err := m.saveState(); err != nil { return m.finishError(err) }
		requestQueryCursor = page.Next
		if page.Exhausted { break }
	}
	m.stateMu.RLock()
	usageCursor := m.state.UsageCursor
	m.stateMu.RUnlock()
	usageQueryCursor := rewindCCHCursor(usageCursor)
	for {
		page, err := m.Source.PullUsage(ctx, usageQueryCursor, cutoff, m.BatchSize)
		if err != nil { return m.finishError(err) }
		if len(page.Rows) > 0 {
			file, err := m.writeUsage(ctx, page.Rows)
			if err != nil { return m.finishError(err) }
			m.stateMu.Lock()
			m.state.UsageFiles = append(m.state.UsageFiles, file)
			m.stateMu.Unlock()
			usageRows += int64(len(page.Rows))
		}
		if !page.Exhausted && page.Next == usageQueryCursor {
			return m.finishError(errors.New("CCH usage cursor did not advance"))
		}
		m.stateMu.Lock()
		m.state.UsageCursor = page.Next
		m.stateMu.Unlock()
		if err := m.saveState(); err != nil { return m.finishError(err) }
		usageQueryCursor = page.Next
		if page.Exhausted { break }
	}
	m.stateMu.Lock()
	m.state.RequestRows += requestRows
	m.state.AttemptRows += attemptRows
	m.state.UsageRows += usageRows
	m.state.UpdatedAt = time.Now().Unix()
	requestTotal, attemptTotal, usageTotal := m.state.RequestRows, m.state.AttemptRows, m.state.UsageRows
	requestCursor, usageCursor := m.state.RequestCursor, m.state.UsageCursor
	m.stateMu.Unlock()
	if err := m.saveState(); err != nil { return m.finishError(err) }
	m.mu.Lock()
	m.status.RequestRows = requestTotal
	m.status.AttemptRows = attemptTotal
	m.status.UsageRows = usageTotal
	m.status.RequestCursor = requestCursor
	m.status.UsageCursor = usageCursor
	m.status.DataAsOf = cutoff
	m.mu.Unlock()
	return nil
}

func (m *CCHMirror) finishError(err error) error {
	m.mu.Lock()
	m.status.LastError = err.Error()
	m.mu.Unlock()
	return err
}

func (m *CCHMirror) saveState() error {
	m.stateMu.RLock()
	state := m.state
	m.stateMu.RUnlock()
	state.Version = cchMirrorStateVersion
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil { return err }
	tmp := filepath.Join(m.Root, ".state.tmp")
	if err := os.WriteFile(tmp, append(data, '\n'), 0600); err != nil { return err }
	return os.Rename(tmp, filepath.Join(m.Root, "state.json"))
}

const cchRequestParquetSchema = `source_site_id VARCHAR,source_row_id BIGINT,cch_request_id VARCHAR,upstream_request_id VARCHAR,created_at BIGINT,updated_at BIGINT,final_status_code INTEGER,error_message VARCHAR,fake200_detected BOOLEAN,fake200_code VARCHAR,fake200_status_inferred BOOLEAN,fake200_evidence VARCHAR,effective_status_code INTEGER,fallback_succeeded BOOLEAN,terminal_failure BOOLEAN,cost_usd DOUBLE,provider_chain_json VARCHAR`
const cchAttemptParquetSchema = `source_site_id VARCHAR,cch_request_id VARCHAR,attempt_index INTEGER,upstream_request_id VARCHAR,status_code INTEGER,status_code_inferred BOOLEAN,fake200_detected BOOLEAN,fake200_code VARCHAR,error_message VARCHAR,retry_reason VARCHAR,is_final_attempt BOOLEAN`
const cchUsageParquetSchema = `source_site_id VARCHAR,request_id VARCHAR,cch_request_id VARCHAR,usage_ledger_id BIGINT,prompt_tokens BIGINT,completion_tokens BIGINT,cache_read_tokens BIGINT,cache_creation_tokens BIGINT,cache_creation_5m_tokens BIGINT,cache_creation_1h_tokens BIGINT,cost_usd DOUBLE,status_code INTEGER,is_success BOOLEAN,created_at BIGINT,updated_at BIGINT`

func (m *CCHMirror) writeRequests(ctx context.Context, rows []CCHRequestFact) (string, error) {
	rel := filepath.Join("requests", fmt.Sprintf("%020d.parquet", time.Now().UnixNano()))
	return m.writeParquet(ctx, rel, cchRequestParquetSchema, func(stmt *sql.Stmt) error {
		for _, r := range rows {
			if _, err := stmt.ExecContext(ctx, r.SourceSite,r.SourceRowID,r.CCHRequestID,r.UpstreamRequestID,r.CreatedAt,r.UpdatedAt,intPtrValue(r.FinalStatusCode),r.ErrorMessage,r.Fake200Detected,r.Fake200Code,r.Fake200StatusInferred,r.Fake200Evidence,intPtrValue(r.EffectiveStatusCode),r.FallbackSucceeded,r.TerminalFailure,r.CostUSD,r.ProviderChainJSON); err != nil { return err }
		}
		return nil
	})
}
func (m *CCHMirror) writeAttempts(ctx context.Context, rows []CCHProviderAttemptFact) (string, error) {
	rel := filepath.Join("attempts", fmt.Sprintf("%020d.parquet", time.Now().UnixNano()))
	return m.writeParquet(ctx, rel, cchAttemptParquetSchema, func(stmt *sql.Stmt) error {
		for _, r := range rows {
			if _, err := stmt.ExecContext(ctx, r.SourceSite,r.CCHRequestID,r.AttemptIndex,r.UpstreamRequestID,intPtrValue(r.StatusCode),r.StatusCodeInferred,r.Fake200Detected,r.Fake200Code,r.ErrorMessage,r.RetryReason,r.IsFinalAttempt); err != nil { return err }
		}
		return nil
	})
}
func (m *CCHMirror) writeUsage(ctx context.Context, rows []CCHUsageFact) (string, error) {
	rel := filepath.Join("usage", fmt.Sprintf("%020d.parquet", time.Now().UnixNano()))
	return m.writeParquet(ctx, rel, cchUsageParquetSchema, func(stmt *sql.Stmt) error {
		for _, r := range rows {
			if _, err := stmt.ExecContext(ctx, r.SourceSite,r.RequestID,r.CCHRequestID,r.UsageLedgerID,r.PromptTokens,r.CompletionTokens,r.CacheReadTokens,r.CacheCreationTokens,r.CacheCreation5mTokens,r.CacheCreation1hTokens,r.CostUSD,intPtrValue(r.StatusCode),r.IsSuccess,r.CreatedAt,r.UpdatedAt); err != nil { return err }
		}
		return nil
	})
}
func intPtrValue(value *int) any {
	if value == nil { return nil }
	return *value
}
func (m *CCHMirror) writeParquet(ctx context.Context, rel, schema string, insert func(*sql.Stmt) error) (string, error) {
	abs := filepath.Join(m.Root, rel)
	tmp := abs + ".tmp"
	if err := os.MkdirAll(filepath.Dir(abs), 0700); err != nil { return "", err }
	_ = os.Remove(tmp)
	db, err := sql.Open("duckdb", "")
	if err != nil { return "", err }
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.ExecContext(ctx, "CREATE TABLE fact ("+schema+")"); err != nil { db.Close(); return "", err }
	placeholders := "?"
	for i := 1; i < countFields(schema); i++ { placeholders += ",?" }
	stmt, err := db.PrepareContext(ctx, "INSERT INTO fact VALUES ("+placeholders+")")
	if err != nil { db.Close(); return "", err }
	if err := insert(stmt); err != nil { stmt.Close(); db.Close(); return "", err }
	if err := stmt.Close(); err != nil { db.Close(); return "", err }
	if _, err := db.ExecContext(ctx, "COPY fact TO "+quote(tmp)+" (FORMAT PARQUET, COMPRESSION ZSTD)"); err != nil { db.Close(); return "", err }
	if err := db.Close(); err != nil { return "", err }
	if err := os.Rename(tmp, abs); err != nil { return "", err }
	return rel, nil
}
func countFields(schema string) int {
	n := 1
	for _, ch := range schema { if ch == ',' { n++ } }
	return n
}
