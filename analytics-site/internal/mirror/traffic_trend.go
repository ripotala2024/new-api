package mirror

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Source-bound view of New API's existing hourly consumption aggregates.
const (
	trafficHours = 48
	trafficTopModels = 12
	trafficMaxBytes = 2 << 20
	trafficMaxRows = 20000
	trafficMaxCount int64 = 9007199254740991
	trafficTTL = 5*time.Minute
	trafficRetry = time.Minute
)

type trafficRow struct {
	Model string
	Timestamp int64
	Count int64
}

type trafficModel struct {
	Name string `json:"name"`
	Other bool `json:"other,omitempty"`
	Counts []int64 `json:"counts"`
}

type trafficBucket struct {
	Timestamp int64 `json:"timestamp"`
	Total int64 `json:"total"`
	Reported bool `json:"reported"`
	Partial bool `json:"partial"`
}

type trafficSnapshot struct {
	FetchedAt int64 `json:"fetched_at"`
	Buckets []trafficBucket `json:"buckets"`
	Models []trafficModel `json:"models"`
}

type trafficResponse struct {
	Status string `json:"status"`
	Error string `json:"error,omitempty"`
	Data *trafficSnapshot `json:"data,omitempty"`
}

var (
	errTrafficUnavailable = errors.New("TRAFFIC_SOURCE_UNAVAILABLE")
	errTrafficPermission = errors.New("TRAFFIC_SOURCE_PERMISSION")
	errTrafficSchema = errors.New("TRAFFIC_SOURCE_SCHEMA")
	errTrafficInvalid = errors.New("TRAFFIC_SOURCE_DATA_INVALID")
	errTrafficMaintenance = errors.New("TRAFFIC_SOURCE_MAINTENANCE")
)

// One cached 48-hour result per process. All users and time-range choices
// share it; only the first eligible request performs a read-only source query.
// Failed attempts never overwrite the last successful snapshot.
type trafficService struct {
	fetch func(context.Context,time.Time)(*trafficSnapshot,error)
	mu sync.Mutex
	last *trafficSnapshot
	lastAttempt time.Time
	lastError string
	inFlight bool
}

func newTrafficService(source Source) *trafficService {
	return &trafficService{fetch: source.readTrafficSnapshot}
}

func (s *trafficService) read(ctx context.Context, now time.Time) trafficResponse {
	if s == nil || s.fetch == nil {
		return trafficResponse{Status: "disabled"}
	}
	s.mu.Lock()
	if s.inFlight {
		out := trafficResponse{Status: "refreshing", Data: s.last, Error: s.lastError}
		if s.lastError != "" && s.last != nil { out.Status = "stale" }
		s.mu.Unlock()
		return out
	}
	ttl := trafficTTL
	if s.lastError != "" { ttl = trafficRetry }
	if !s.lastAttempt.IsZero() && now.Sub(s.lastAttempt) < ttl {
		out := s.responseLocked()
		s.mu.Unlock()
		return out
	}
	s.inFlight = true
	s.lastAttempt = now
	s.mu.Unlock()

	result, err := s.fetch(ctx, now)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.inFlight = false
	if err != nil {
		s.lastError = err.Error() // only fixed, redacted error codes
	} else {
		s.last = result
		s.lastError = ""
	}
	return s.responseLocked()
}

func (s *trafficService) responseLocked() trafficResponse {
	status := "ok"
	if s.lastError != "" {
		status = "unavailable"
		if s.last != nil { status = "stale" }
	}
	return trafficResponse{Status: status, Data: s.last, Error: s.lastError}
}

// Query exactly the source of New API's native /api/data/ chart. We never
// read admin credentials or logs, never use DuckDB, and never change the
// source database. A narrowly granted SELECT on these three columns suffices.
const trafficSourceSQL = `SELECT COALESCE(model_name,''), created_at, COALESCE(SUM(count),0)::bigint
FROM public.quota_data
WHERE created_at >= $1 AND created_at <= $2
GROUP BY model_name, created_at
LIMIT $3`

func trafficSourceError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "42501":
			return errTrafficPermission
		case "42P01", "42703":
			return errTrafficSchema
		}
	}
	return errTrafficUnavailable
}

func (s Source) readTrafficSnapshot(ctx context.Context, now time.Time) (*trafficSnapshot,error) {
	hour := now.Unix()/3600*3600
	start := hour-(trafficHours-1)*3600
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	conn, err := s.connect(ctx)
	if err != nil { return nil, errTrafficUnavailable }
	defer func(){cleanup,cancel:=context.WithTimeout(context.Background(),time.Second);defer cancel();_ = conn.Close(cleanup)}()
	tx,err:=conn.BeginTx(ctx,pgx.TxOptions{AccessMode:pgx.ReadOnly})
	if err != nil { return nil, trafficSourceError(err) }
	defer func(){cleanup,cancel:=context.WithTimeout(context.Background(),time.Second);defer cancel();_ = tx.Rollback(cleanup)}()
	// Source.connect already enforces statement_timeout and lock_timeout.
	// Keep this small periodic GROUP BY from using a large source work_mem
	// or spawning parallel PostgreSQL workers.
	if _,err=tx.Exec(ctx,"SET LOCAL work_mem = '4MB'");err!=nil{return nil,trafficSourceError(err)}
	if _,err=tx.Exec(ctx,"SET LOCAL max_parallel_workers_per_gather = 0");err!=nil{return nil,trafficSourceError(err)}
	rows,err:=tx.Query(ctx,trafficSourceSQL,start,now.Unix(),trafficMaxRows+1)
	if err!=nil{return nil,trafficSourceError(err)}
	defer rows.Close()
	var result []trafficRow
	var bytes int
	for rows.Next(){
		var row trafficRow
		if err=rows.Scan(&row.Model,&row.Timestamp,&row.Count);err!=nil{return nil,trafficSourceError(err)}
		bytes+=len(row.Model)+64
		if len(result)>=trafficMaxRows||bytes>trafficMaxBytes{return nil,errTrafficInvalid}
		result=append(result,row)
	}
	rows.Close()
	if err=rows.Err();err!=nil{return nil,trafficSourceError(err)}
	if err=tx.Commit(ctx);err!=nil{return nil,trafficSourceError(err)}
	return buildTrafficSnapshot(result,now.Unix(),start)
}

// Never present the last cached result as fresh during source maintenance.
func (s *trafficService) maintenance() trafficResponse {
	if s==nil{return trafficResponse{Status:"disabled"}}
	s.mu.Lock()
	defer s.mu.Unlock()
	status:="unavailable"
	if s.last!=nil{status="stale"}
	return trafficResponse{Status:status,Error:errTrafficMaintenance.Error(),Data:s.last}
}

func buildTrafficSnapshot(rows []trafficRow, now, start int64) (*trafficSnapshot, error) {
	out := &trafficSnapshot{FetchedAt: now, Buckets: make([]trafficBucket, trafficHours), Models: []trafficModel{}}
	for i := range out.Buckets {
		out.Buckets[i] = trafficBucket{Timestamp: start + int64(i)*3600, Partial: i == trafficHours-1}
	}
	totals := make(map[string]int64)
	var grandTotal int64
	for _, row := range rows {
		if len(row.Model) > 1024 ||
			row.Timestamp < start || row.Timestamp >= start+trafficHours*3600 || (row.Timestamp-start)%3600 != 0 ||
			row.Count < 0 || row.Count > trafficMaxCount-grandTotal {
			return nil, errTrafficInvalid
		}
		i := int((row.Timestamp-start)/3600)
		out.Buckets[i].Reported = true
		out.Buckets[i].Total += row.Count
		grandTotal += row.Count
		totals[row.Model] += row.Count
	}
	names := make([]string, 0, len(totals))
	for name := range totals { names = append(names, name) }
	sort.Slice(names, func(i,j int) bool {
		if totals[names[i]] == totals[names[j]] { return names[i] < names[j] }
		return totals[names[i]] > totals[names[j]]
	})
	index := make(map[string]int)
	for i, name := range names {
		if i >= trafficTopModels { break }
		index[name] = i
		out.Models = append(out.Models, trafficModel{Name:name, Counts:make([]int64, trafficHours)})
	}
	otherIndex := -1
	if len(names) > trafficTopModels {
		otherIndex = len(out.Models)
		out.Models = append(out.Models, trafficModel{Name:"其他模型", Other:true, Counts:make([]int64, trafficHours)})
	}
	for _, row := range rows {
		i, ok := index[row.Model]
		if !ok { i = otherIndex }
		out.Models[i].Counts[int((row.Timestamp-start)/3600)] += row.Count
	}
	return out, nil
}

func (s *Server) trafficTrend(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.syncer!=nil&&s.syncer.Status().PGMaintenanceHold{writeJSON(w,http.StatusOK,s.traffic.maintenance());return}
	writeJSON(w, http.StatusOK, s.traffic.read(r.Context(), time.Now()))
}
