package mirror

import (
 "net/http"
 "sync/atomic"
 "time"
)

// In-memory, process-lifetime aggregates only. No credentials, request
// identifiers, parameters, response bodies or per-user labels are retained.
type customerAPIMetrics struct {
 calls,failures,busy,hits,millis atomic.Uint64
 inFlight atomic.Int64
}
type customerAPIWriter struct {
 http.ResponseWriter
 status int
 failed,cacheHit bool
}
func(w *customerAPIWriter) WriteHeader(code int){
 if w.status==0{w.status=code}
 w.ResponseWriter.WriteHeader(code)
}
func(w *customerAPIWriter) Write(p []byte)(int,error){
 if w.status==0{w.status=http.StatusOK}
 return w.ResponseWriter.Write(p)
}
func(s *Server) observeCustomerAPI(index int,next http.HandlerFunc)http.HandlerFunc{
 return func(w http.ResponseWriter,r *http.Request){
  m:=&s.customerMetrics[index];m.calls.Add(1);m.inFlight.Add(1)
  start:=time.Now();out:=&customerAPIWriter{ResponseWriter:w}
  defer func(){
   m.inFlight.Add(-1);m.millis.Add(uint64(time.Since(start).Milliseconds()))
   if out.failed||out.status>=400{m.failures.Add(1)}
   if out.status==http.StatusTooManyRequests{m.busy.Add(1)}
   if out.cacheHit{m.hits.Add(1)}
  }()
  next(out,r)
 }
}
func(m *customerAPIMetrics) view()map[string]any{
 calls:=m.calls.Load();avg:=float64(0)
 completed:=int64(calls)-m.inFlight.Load()
 if completed>0{avg=float64(m.millis.Load())/float64(completed)}
 return map[string]any{"calls":calls,"failures":m.failures.Load(),"busy":m.busy.Load(),"direct_cache_hits":m.hits.Load(),"in_flight":m.inFlight.Load(),"average_ms":avg}
}
func(s *Server) customerAPIStatus(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"LOGIN_REQUIRED");return}
 m:=s.store.Current()
 writeJSON(w,200,map[string]any{
  "snapshot_id":m.ID,"coverage_start":m.CoverageStart,"data_as_of":m.DataAsOf,
  "lane":s.customerLaneStatus(m),
  "ranking":map[string]any{"enabled":s.selfRanking!=nil,"metrics":s.customerMetrics[0].view()},
  "log_detail":map[string]any{"enabled":s.logCompat!=nil,"metrics":s.customerMetrics[1].view(),"redacted":true},
  "counter_scope":"process-lifetime; direct ranking cache hits only",
 })
}
