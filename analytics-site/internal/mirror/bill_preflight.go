package mirror

import (
	"context"
	"database/sql"
	"errors"
	"math"
 "sort"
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
 Models []AnalyticsBillModel `json:"models"`
 Currency Currency `json:"currency"`
 ConsumeAmount string `json:"consume_amount"`
 RefundAmount string `json:"refund_amount"`
 NetAmount string `json:"net_amount"`
}

// Model preview uses recorded request model and raw token fields, not
// recomputed prices. Quota remains the authoritative billing quantity.
type AnalyticsBillModel struct{
 Name string `json:"name"`
 Rows int64 `json:"rows"`
 Consume int64 `json:"consume"`
 Refund int64 `json:"refund"`
 Prompt int64 `json:"prompt_tokens"`
 Completion int64 `json:"completion_tokens"`
 CacheRead int64 `json:"cache_tokens"`
 CacheWrite int64 `json:"cache_creation_tokens"`
}
const maxBillPreviewModels=2000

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
		CoverageStart: m.CoverageStart, DataAsOf: m.DataAsOf, Currency:scope.Currency, Models:[]AnalyticsBillModel{},
		Incomplete: m.CoverageStart <= 0 || start < m.CoverageStart || m.DataAsOf <= 0 || end > m.DataAsOf,
	}
	if m.DataAsOf > 0 && now.Unix() > m.DataAsOf {
		result.Freshness = now.Unix() - m.DataAsOf
	}
 // Each immutable day releases the engine slot. Foreground log pages
 // remain prioritized. A very dense day fails closed at its slice budget;
 // no partial preview or silently truncated model totals is returned.
 q:=Query{Category:"common",Start:start,End:end,Filters:filters}
 days:=logDays(m,q)
 totals:=map[string]AnalyticsBillModel{}
 add:=func(dst *int64,v int64)error{
  if v<0||*dst>math.MaxInt64-v{return ErrAnalyticsBillInvalid}
  *dst+=v;return nil
 }
 for i,d:=range days{
  err=s.readCountSlice(ctx,func(work context.Context,db *sql.DB)error{
   reportQueryPhase(work,"bill_preview",i,len(days))
   base:=s.projectedRelation(m,"common",d.start,d.end,false,1,0,"model_name,type,quota,prompt_tokens,completion_tokens,cache_tokens,cache_creation_tokens,created_at,user_id,token_id,group_name")
   rows,e:=db.QueryContext(work,`SELECT coalesce(model_name,''),count(*),
    coalesce(sum(quota) FILTER(WHERE type=2),0),coalesce(sum(quota) FILTER(WHERE type=6),0),
    coalesce(sum(prompt_tokens) FILTER(WHERE type=2),0),coalesce(sum(completion_tokens) FILTER(WHERE type=2),0),
    coalesce(sum(cache_tokens) FILTER(WHERE type=2),0),coalesce(sum(cache_creation_tokens) FILTER(WHERE type=2),0),
    count(*) FILTER(WHERE quota<0)
    FROM `+base+" WHERE "+predicate+" AND type IN (2,6) GROUP BY 1 LIMIT 2001",args...)
   if e!=nil{return e};defer rows.Close()
   for rows.Next(){
    var v AnalyticsBillModel;var negative int64
    if e=rows.Scan(&v.Name,&v.Rows,&v.Consume,&v.Refund,&v.Prompt,&v.Completion,&v.CacheRead,&v.CacheWrite,&negative);e!=nil{return e}
    if negative>0||len(v.Name)>1024{return ErrAnalyticsBillInvalid}
    prev:=totals[v.Name];prev.Name=v.Name
    for _,pair:=range []struct{dst *int64;value int64}{{&prev.Rows,v.Rows},{&prev.Consume,v.Consume},{&prev.Refund,v.Refund},{&prev.Prompt,v.Prompt},{&prev.Completion,v.Completion},{&prev.CacheRead,v.CacheRead},{&prev.CacheWrite,v.CacheWrite}}{
     if e=add(pair.dst,pair.value);e!=nil{return e}
    }
    totals[v.Name]=prev
    if len(totals)>maxBillPreviewModels{return errors.New("bill model preview exceeds limit")}
   }
   return rows.Err()
  })
  if err!=nil{return AnalyticsBillPreflight{},err}
 }
 for _,v:=range totals{
  if err=add(&result.Rows,v.Rows);err!=nil{return AnalyticsBillPreflight{},err}
  if err=add(&result.Consume,v.Consume);err!=nil{return AnalyticsBillPreflight{},err}
  if err=add(&result.Refund,v.Refund);err!=nil{return AnalyticsBillPreflight{},err}
  result.Models=append(result.Models,v)
 }
 sort.Slice(result.Models,func(i,j int)bool{
  a,b:=result.Models[i],result.Models[j]
  if a.Consume-a.Refund!=b.Consume-b.Refund{return a.Consume-a.Refund>b.Consume-b.Refund}
  return a.Name<b.Name
 })
 result.Net=result.Consume-result.Refund
 result.ConsumeAmount=scope.Currency.amount(float64(result.Consume)/scope.Currency.QuotaPerUnit)
 result.RefundAmount=scope.Currency.amount(float64(result.Refund)/scope.Currency.QuotaPerUnit)
 result.NetAmount=scope.Currency.amount(float64(result.Net)/scope.Currency.QuotaPerUnit)
 reportQueryPhase(ctx,"bill_preview",len(days),len(days))
	result.Estimate = analyticsBillEstimate(result.Rows)
	return result, nil
}
