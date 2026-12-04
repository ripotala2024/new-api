package mirror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// CCHSource is a read-only, bounded source for CC Hub's operational tables.
// It is intentionally separate from Source: New API logs and CCH logs have
// different facts, update semantics, and retention boundaries.
type CCHSource struct {
	DSN      string
	LocalSite string
}

type CCHRequestPage struct {
	Rows      []CCHRequestFact
	Attempts  []CCHProviderAttemptFact
	Next      CCHMirrorCursor
	Exhausted bool
	Bytes     int
	StopReason string
}

type CCHUsagePage struct {
	Rows      []CCHUsageFact
	Next      CCHMirrorCursor
	Exhausted bool
	Bytes     int
	StopReason string
}

func (s CCHSource) Validate() error {
	if strings.TrimSpace(s.DSN) == "" || strings.TrimSpace(s.LocalSite) == "" || len(s.LocalSite) > 64 {
		return errors.New("explicit CCH mirror DSN and stable local site required")
	}
	return nil
}

func (s CCHSource) connect(ctx context.Context) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(s.DSN)
	if err != nil {
		return nil, errors.New("invalid CCH mirror PG connection configuration")
	}
	cfg.ConnectTimeout = 5 * time.Second
	if cfg.RuntimeParams == nil {
		cfg.RuntimeParams = map[string]string{}
	}
	cfg.RuntimeParams["application_name"] = "analytics-site-cch-mirror-readonly"
	cfg.RuntimeParams["default_transaction_read_only"] = "on"
	cfg.RuntimeParams["statement_timeout"] = fmt.Sprint(sourceTimeoutSeconds(ctx) * 1000)
	cfg.RuntimeParams["lock_timeout"] = "750"
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("CCH mirror PG connection failed")
	}
	return conn, nil
}

func (s CCHSource) Inventory(ctx context.Context) (map[string]bool, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	conn, err := s.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close(context.Background())

	result := map[string]bool{}
	for _, table := range []string{"message_request", "usage_ledger"} {
		var ok bool
		if err := conn.QueryRow(ctx,
			"SELECT to_regclass($1) IS NOT NULL AND has_table_privilege(current_user, to_regclass($1), 'SELECT')",
			"public."+table,
		).Scan(&ok); err != nil {
			return nil, errors.New("CCH mirror schema inventory failed")
		}
		result[table] = ok
	}
	return result, nil
}

func (s CCHSource) PullRequests(ctx context.Context, after CCHMirrorCursor, cutoffUnix int64, limit int) (CCHRequestPage, error) {
	if err := s.Validate(); err != nil {
		return CCHRequestPage{}, err
	}
	if limit < 1 || limit > MaxBatchRows || cutoffUnix <= 0 {
		return CCHRequestPage{}, errors.New("invalid CCH request page")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(sourceTimeoutSeconds(ctx)+10)*time.Second)
	defer cancel()

	conn, err := s.connect(ctx)
	if err != nil {
		return CCHRequestPage{}, sourceReadFailure(ctx, "CCH source connection", err)
	}
	defer conn.Close(context.Background())

	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return CCHRequestPage{}, sourceReadFailure(ctx, "CCH read-only transaction begin", err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()

	const projection = `
		id,
		extract(epoch from created_at)::bigint AS created_at,
		extract(epoch from COALESCE(updated_at, created_at))::bigint AS updated_at,
		cch_request_id,
		upstream_request_id,
		status_code,
		left(error_message, 4096) AS error_message,
		provider_chain,
		cost_usd::double precision AS cost_usd
	`
	query := fmt.Sprintf(`
		SELECT q.cursor_stamp, q.id, to_jsonb(q) - 'cursor_stamp'
		FROM (
			SELECT
				extract(epoch from COALESCE(t.updated_at, t.created_at))::bigint AS cursor_stamp,
				t.%s
			FROM public.message_request t
			WHERE t.deleted_at IS NULL
			  AND (extract(epoch from COALESCE(t.updated_at, t.created_at))::bigint, t.id) > ($1, $2)
			  AND extract(epoch from COALESCE(t.updated_at, t.created_at))::bigint < $3
			ORDER BY COALESCE(t.updated_at, t.created_at), t.id
			LIMIT $4
		) q
		ORDER BY q.cursor_stamp, q.id
	`, projection)

	rows, err := tx.Query(ctx, query, after.Stamp, after.ID, cutoffUnix, limit+1)
	if err != nil {
		return CCHRequestPage{}, sourceReadFailure(ctx, "CCH request projection", err)
	}
	defer rows.Close()

	page := CCHRequestPage{Next: after, Exhausted: true, StopReason: "exhausted"}
	maxBytes := sourceBatchBytes(ctx)
	for rows.Next() {
		if len(page.Rows) >= limit {
			page.Exhausted = false
			page.StopReason = "rows"
			break
		}
		var stamp, id int64
		var raw []byte
		if err := rows.Scan(&stamp, &id, &raw); err != nil {
			return CCHRequestPage{}, sourceReadFailure(ctx, "CCH request row decode", err)
		}
		if sourcePageExceedsBytes(page.Bytes, len(raw), maxBytes) {
			if len(page.Rows) == 0 {
				return CCHRequestPage{}, errors.New("single CCH request row exceeds batch byte limit")
			}
			page.Exhausted = false
			page.StopReason = "bytes"
			break
		}
		row, attempts, err := decodeCCHRequestRow(raw, s.LocalSite)
		if err != nil {
			return CCHRequestPage{}, err
		}
		row.UpdatedAt = stamp
		page.Rows = append(page.Rows, row)
		for i := range attempts {
			attempts[i].SourceSite = s.LocalSite
			attempts[i].CCHRequestID = row.CCHRequestID
		}
		page.Attempts = append(page.Attempts, attempts...)
		page.Next = CCHMirrorCursor{Stamp: stamp, ID: id}
		page.Bytes += len(raw)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return CCHRequestPage{}, sourceReadFailure(ctx, "CCH request read", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return CCHRequestPage{}, sourceReadFailure(ctx, "CCH request transaction commit", err)
	}
	if page.Exhausted {
		page.Next = CCHMirrorCursor{Stamp: cutoffUnix, ID: 0}
	}
	return page, nil
}

func (s CCHSource) PullUsage(ctx context.Context, after CCHMirrorCursor, cutoffUnix int64, limit int) (CCHUsagePage, error) {
	if err := s.Validate(); err != nil {
		return CCHUsagePage{}, err
	}
	if limit < 1 || limit > MaxBatchRows || cutoffUnix <= 0 {
		return CCHUsagePage{}, errors.New("invalid CCH usage page")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(sourceTimeoutSeconds(ctx)+10)*time.Second)
	defer cancel()

	conn, err := s.connect(ctx)
	if err != nil {
		return CCHUsagePage{}, sourceReadFailure(ctx, "CCH usage connection", err)
	}
	defer conn.Close(context.Background())

	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return CCHUsagePage{}, sourceReadFailure(ctx, "CCH usage transaction begin", err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()

	const projection = `
		 t.id,
		 t.request_id,
		 COALESCE(t.cch_request_id, '') AS cch_request_id,
		 t.status_code,
		 t.is_success,
		 t.input_tokens,
		 t.output_tokens,
		 t.cache_read_input_tokens,
		 t.cache_creation_input_tokens,
		 t.cache_creation_5m_input_tokens,
		 t.cache_creation_1h_input_tokens,
		 t.cost_usd::double precision AS cost_usd,
		 extract(epoch from t.created_at)::bigint AS created_at,
		 extract(epoch from COALESCE(m.updated_at, m.created_at, t.created_at))::bigint AS updated_at
	`
	query := fmt.Sprintf(`
		SELECT q.cursor_stamp, q.id, to_jsonb(q) - 'cursor_stamp'
		FROM (
			SELECT
				extract(epoch from GREATEST(COALESCE(m.updated_at, m.created_at), t.created_at))::bigint AS cursor_stamp,
				%s
			FROM public.usage_ledger t
			LEFT JOIN public.message_request m ON m.id = t.request_id
			WHERE (extract(epoch from GREATEST(COALESCE(m.updated_at, m.created_at), t.created_at))::bigint, t.id) > ($1, $2)
			  AND extract(epoch from GREATEST(COALESCE(m.updated_at, m.created_at), t.created_at))::bigint < $3
			ORDER BY GREATEST(COALESCE(m.updated_at, m.created_at), t.created_at), t.id
			LIMIT $4
		) q
		ORDER BY q.cursor_stamp, q.id
	`, projection)

	rows, err := tx.Query(ctx, query, after.Stamp, after.ID, cutoffUnix, limit+1)
	if err != nil {
		return CCHUsagePage{}, sourceReadFailure(ctx, "CCH usage projection", err)
	}
	defer rows.Close()

	page := CCHUsagePage{Next: after, Exhausted: true, StopReason: "exhausted"}
	maxBytes := sourceBatchBytes(ctx)
	for rows.Next() {
		if len(page.Rows) >= limit {
			page.Exhausted = false
			page.StopReason = "rows"
			break
		}
		var stamp, id int64
		var raw []byte
		if err := rows.Scan(&stamp, &id, &raw); err != nil {
			return CCHUsagePage{}, sourceReadFailure(ctx, "CCH usage row decode", err)
		}
		if sourcePageExceedsBytes(page.Bytes, len(raw), maxBytes) {
			if len(page.Rows) == 0 {
				return CCHUsagePage{}, errors.New("single CCH usage row exceeds batch byte limit")
			}
			page.Exhausted = false
			page.StopReason = "bytes"
			break
		}
		row, err := decodeCCHUsageRow(raw, s.LocalSite)
		if err != nil {
			return CCHUsagePage{}, err
		}
		page.Rows = append(page.Rows, row)
		page.Next = CCHMirrorCursor{Stamp: stamp, ID: id}
		page.Bytes += len(raw)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return CCHUsagePage{}, sourceReadFailure(ctx, "CCH usage read", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return CCHUsagePage{}, sourceReadFailure(ctx, "CCH usage transaction commit", err)
	}
	if page.Exhausted {
		page.Next = CCHMirrorCursor{Stamp: cutoffUnix, ID: 0}
	}
	return page, nil
}

func decodeCCHRequestRow(raw []byte, localSite string) (CCHRequestFact, []CCHProviderAttemptFact, error) {
	var value map[string]any
	if err := decodeJSONUseNumber(raw, &value); err != nil {
		return CCHRequestFact{}, nil, errors.New("invalid CCH request source row")
	}
	id := int64Value(value["id"])
	finalStatus := intPointer(value["status_code"])
	chain := jsonString(value["provider_chain"])
	diagnostics, attempts, err := ClassifyCCHFake200(stringValue(value["error_message"]), chain, finalStatus)
	if err != nil {
		return CCHRequestFact{}, nil, err
	}
	cchID := stringValue(value["cch_request_id"])
	if cchID == "" {
		cchID = fmt.Sprintf("cch-row:%d", id)
	}
	row := CCHRequestFact{
		SourceRowID:           id,
		SourceSite:            localSite,
		CCHRequestID:          cchID,
		UpstreamRequestID:     stringValue(value["upstream_request_id"]),
		CreatedAt:             int64Value(value["created_at"]),
		FinalStatusCode:       finalStatus,
		ErrorMessage:          stringValue(value["error_message"]),
		Fake200Detected:       diagnostics.Detected,
		Fake200Code:           diagnostics.Code,
		Fake200StatusInferred: diagnostics.StatusInferred,
		Fake200Evidence:       diagnostics.Evidence,
		FallbackSucceeded:     diagnostics.Fallback,
		TerminalFailure:       diagnostics.Terminal,
		CostUSD:               cchFloatValue(value["cost_usd"]),
		ProviderChainJSON:     chain,
	}
	row.EffectiveStatusCode = finalStatus
	return row, attempts, nil
}

func decodeCCHUsageRow(raw []byte, localSite string) (CCHUsageFact, error) {
	var value map[string]any
	if err := decodeJSONUseNumber(raw, &value); err != nil {
		return CCHUsageFact{}, errors.New("invalid CCH usage source row")
	}
	return CCHUsageFact{
		RequestID:           stringValue(value["request_id"]),
		SourceSite:          localSite,
		CCHRequestID:        stringValue(value["cch_request_id"]),
		UsageLedgerID:       int64Value(value["id"]),
		PromptTokens:        int64Value(value["input_tokens"]),
		CompletionTokens:    int64Value(value["output_tokens"]),
		CacheReadTokens:     int64Value(value["cache_read_input_tokens"]),
		CacheCreationTokens: int64Value(value["cache_creation_input_tokens"]),
		CacheCreation5mTokens: int64Value(value["cache_creation_5m_input_tokens"]),
		CacheCreation1hTokens: int64Value(value["cache_creation_1h_input_tokens"]),
		CostUSD:              cchFloatValue(value["cost_usd"]),
		StatusCode:          intPointer(value["status_code"]),
		IsSuccess:            boolValue(value["is_success"]),
		CreatedAt:            int64Value(value["created_at"]),
		UpdatedAt:            int64Value(value["updated_at"]),
	}, nil
}

func jsonString(value any) string {
	if value == nil {
		return ""
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(raw)
}

func int64Value(value any) int64 {
	switch typed := value.(type) {
	case float64:
		return int64(typed)
	case int64:
		return typed
	case json.Number:
		result, err := typed.Int64()
		if err == nil {
			return result
		}
		return 0
	case int:
		return int64(typed)
	case string:
		var result int64
		_, _ = fmt.Sscan(strings.TrimSpace(typed), &result)
		return result
	default:
		return 0
	}
}

func cchFloatValue(value any) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case int64:
		return float64(typed)
	case int:
		return float64(typed)
	case json.Number:
		result, err := typed.Float64()
		if err == nil {
			return result
		}
		return 0
	case string:
		var result float64
		_, _ = fmt.Sscan(strings.TrimSpace(typed), &result)
		return result
	default:
		return 0
	}
}
