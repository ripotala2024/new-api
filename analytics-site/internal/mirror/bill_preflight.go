package mirror

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"
)

// AnalyticsBillPreflight is a read-only estimate bound to one immutable
// analytics snapshot. Amounts are persisted quota units, not currency values.
type AnalyticsBillPreflight struct {
	SnapshotID    string                 `json:"snapshot_id"`
	ScopeHash     string                 `json:"scope_hash"`
	Start         int64                  `json:"start"`
	EndExclusive  int64                 `json:"end_exclusive"`
	CoverageStart int64                 `json:"coverage_start"`
	DataAsOf      int64                  `json:"data_as_of"`
	Rows          int64                  `json:"rows"`
	Consume       int64                  `json:"consume"`
	Refund        int64                  `json:"refund"`
	Net           int64                  `json:"net"`
	Freshness     int64                  `json:"freshness"`
	Incomplete    bool                  `json:"incomplete"`
	Estimate      AnalyticsBillEstimate `json:"estimate"`
}

// AnalyticsBillEstimate is deliberately conservative and is only used to
// explain the expected export workload before a durable job is queued.
type AnalyticsBillEstimate struct {
	Rows    int64 `json:"rows"`
	Bytes   int64 `json:"bytes"`
	Seconds int64 `json:"seconds"`
}

func analyticsBillDateRange(startDate, endDate string) (int64, int64, error) {
	start, err := time.ParseInLocation(time.DateOnly, startDate, tz)
	if err != nil {
		return 0, 0, ErrAnalyticsBillInvalid
	}
	endDay, err := time.ParseInLocation(time.DateOnly, endDate, tz)
	if err != nil || endDay.Before(start) || endDay.Sub(start) >= 366*24*time.Hour {
		return 0, 0, ErrAnalyticsBillInvalid
	}
	return start.Unix(), endDay.AddDate(0, 0, 1).Unix(), nil
}

func analyticsBillEstimate(rows int64) AnalyticsBillEstimate {
	if rows < 0 {
		rows = 0
	}
	const bytesPerRow = int64(768)
	bytes := int64(0)
	if rows > math.MaxInt64/bytesPerRow {
		bytes = math.MaxInt64
	} else {
		bytes = rows * bytesPerRow
	}
	seconds := int64(1)
	if bytes > 0 {
		seconds = bytes / (8 << 20)
		if bytes%(8<<20) != 0 {
			seconds++
		}
	}
	rowSeconds := rows / 50000
	if rows%50000 != 0 {
		rowSeconds++
	}
	if rowSeconds > seconds {
		seconds = rowSeconds
	}
	return AnalyticsBillEstimate{Rows: rows, Bytes: bytes, Seconds: seconds}
}

// BillPreflight counts only consume and refund records in the selected
// half-open Beijing-time window. The query uses the requested snapshot's
// immutable Parquet files and never consults the live PostgreSQL source.
func (s *Store) BillPreflight(ctx context.Context, m Manifest, scope AnalyticsBillScope, now time.Time) (AnalyticsBillPreflight, error) {
	if err := validateAnalyticsBillScope(scope); err != nil {
		return AnalyticsBillPreflight{}, err
	}
	if scope.SnapshotID != m.ID {
		return AnalyticsBillPreflight{}, errors.New("bill snapshot mismatch")
	}
	start, end, err := analyticsBillDateRange(scope.StartDate, scope.EndDate)
	if err != nil {
		return AnalyticsBillPreflight{}, err
	}
	filters := map[string]string{}
	if scope.Group != "" {
		filters["group_name"] = scope.Group
	}
	queryPlan, err := plan(Query{Category: "common", Start: start, End: end, Filters: filters})
	if err != nil {
		return AnalyticsBillPreflight{}, err
	}
	predicate := queryPlan.Predicate
	args := append([]any(nil), queryPlan.Args...)
	if scope.UserID > 0 {
		predicate += " AND user_id = ?"
		args = append(args, scope.UserID)
	}
	if scope.TokenID > 0 {
		predicate += " AND token_id = ?"
		args = append(args, scope.TokenID)
	}
	scopeHash, err := analyticsBillScopeHash(scope)
	if err != nil {
		return AnalyticsBillPreflight{}, err
	}
	result := AnalyticsBillPreflight{
		SnapshotID: scope.SnapshotID, ScopeHash: scopeHash, Start: start, EndExclusive: end,
		CoverageStart: m.CoverageStart, DataAsOf: m.DataAsOf,
		Incomplete: m.CoverageStart <= 0 || start < m.CoverageStart || m.DataAsOf <= 0 || end > m.DataAsOf,
	}
	if m.DataAsOf > 0 && now.Unix() > m.DataAsOf {
		result.Freshness = now.Unix() - m.DataAsOf
	}
	err = s.Read(ctx, func(db *sql.DB) error {
		relation := s.relation(m, "common", start, end, false)
		const statement = `SELECT
			COUNT(*) FILTER (WHERE type IN (2, 6)),
			COALESCE(SUM(quota) FILTER (WHERE type = 2), 0),
			COALESCE(SUM(quota) FILTER (WHERE type = 6), 0)
			FROM `
		return db.QueryRowContext(ctx, statement+relation+" WHERE "+predicate, args...).Scan(&result.Rows, &result.Consume, &result.Refund)
	})
	if err != nil {
		return AnalyticsBillPreflight{}, err
	}
	if result.Refund < 0 {
		result.Refund = -result.Refund
	}
	if result.Consume > math.MaxInt64-result.Refund {
		result.Net = math.MaxInt64
	} else {
		result.Net = result.Consume - result.Refund
	}
	result.Estimate = analyticsBillEstimate(result.Rows)
	return result, nil
}
