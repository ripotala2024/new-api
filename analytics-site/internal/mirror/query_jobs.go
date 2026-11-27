package mirror

import (
 "context"
 "crypto/rand"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "log"
 "net/http"
 "strconv"
 "strings"
 "sync"
 "time"
)

const maxPendingQueries=4
const maxRetainedQueries=8
const queryJobTTL=10*time.Minute

// Phase names are fixed, not raw SQL or user-provided values.
type phaseKey struct{}
type phaseReporter func(string,int,int)
func reportQueryPhase(ctx context.Context,stage string,done,total int){
 if fn,ok:=ctx.Value(phaseKey{}).(phaseReporter);ok{fn(stage,done,total)}
}
type QueryJob struct {
 ID string `json:"id"`
 Operation string `json:"operation"`
 SnapshotID string `json:"snapshot_id"`
 State string `json:"state"`
 Phase string `json:"phase"`
 Done int `json:"done"`
 Total int `json:"total"`
 Started int64 `json:"started"`
 Finished int64 `json:"finished,omitempty"`
 Error string `json:"error,omitempty"`
 Result json.RawMessage `json:"result,omitempty"`
}
type jobEntry struct {
 view QueryJob
 key string
 cancel context.CancelFunc
}
type QueryJobs struct {
 mu sync.Mutex
 entries map[string]*jobEntry
 byKey map[string]string
 gate chan struct{}
 warmCancel context.CancelFunc
 warmGeneration uint64
}
func NewQueryJobs()*QueryJobs{return &QueryJobs{entries:map[string]*jobEntry{},byKey:map[string]string{},gate:make(chan struct{},1)}}
func jobActive(s string)bool{return s=="queued"||s=="running"||s=="canceling"}
func(j *QueryJobs) pendingLocked()int{
 n:=0;for _,v:=range j.entries{if jobActive(v.view.State){n++}};return n
}
func(j *QueryJobs) Pending()int{j.mu.Lock();defer j.mu.Unlock();return j.pendingLocked()}
func(j *QueryJobs) removeLocked(id string){
 v:=j.entries[id];if v==nil{return};if j.byKey[v.key]==id{delete(j.byKey,v.key)};delete(j.entries,id)
}
func(j *QueryJobs) pruneLocked(){
 now:=time.Now().Unix()
 for id,v:=range j.entries{if !jobActive(v.view.State)&&now-v.view.Finished>=int64(queryJobTTL.Seconds()){j.removeLocked(id)}}
 for {
  n:=0;oldest:="";var stamp int64
  for id,v:=range j.entries{if jobActive(v.view.State){continue};n++;if oldest==""||v.view.Finished<stamp{oldest=id;stamp=v.view.Finished}}
  if n<=maxRetainedQueries{return};j.removeLocked(oldest)
 }
}
func(j *QueryJobs) beginWarm(ctx context.Context,cancel context.CancelFunc)(func(),bool){
 j.mu.Lock();defer j.mu.Unlock()
 if ctx.Err()!=nil||j.pendingLocked()>0||j.warmCancel!=nil{return nil,false}
 j.warmGeneration++;generation:=j.warmGeneration;j.warmCancel=cancel
 return func(){j.mu.Lock();defer j.mu.Unlock();if j.warmGeneration==generation{j.warmCancel=nil}},true
}
func(j *QueryJobs) stopWarm(){j.mu.Lock();defer j.mu.Unlock();if j.warmCancel!=nil{j.warmCancel()}}
var errJobQueueFull=errors.New("query job queue full")
func(j *QueryJobs) Start(parent context.Context,key,op,snapshot string,timeout time.Duration,run func(context.Context)(json.RawMessage,error))(QueryJob,error){
 j.mu.Lock()
 defer j.mu.Unlock()
 j.pruneLocked()
 if id:=j.byKey[key];id!=""{if v:=j.entries[id];v!=nil&&(v.view.State=="queued"||v.view.State=="running"||(v.view.State=="success"&&(op=="statistics"||op=="rankings"||op=="ranking"))){out:=v.view;out.Result=nil;return out,nil}}
 if j.pendingLocked()>=maxPendingQueries{return QueryJob{},errJobQueueFull}
 var token [16]byte;if _,e:=rand.Read(token[:]);e!=nil{return QueryJob{},e}
 id:=hex.EncodeToString(token[:]);ctx,cancel:=context.WithTimeout(parent,timeout)
 v:=&jobEntry{view:QueryJob{ID:id,Operation:op,SnapshotID:snapshot,State:"queued",Phase:"waiting",Started:time.Now().Unix()},key:key,cancel:cancel}
 j.entries[id]=v;j.byKey[key]=id
 if j.warmCancel!=nil{j.warmCancel()}
 initial:=v.view
 go func(){
  defer cancel()
  finish:=func(result json.RawMessage,err error){
   j.mu.Lock();defer j.mu.Unlock()
   v.view.Finished=time.Now().Unix()
   if err!=nil{
    if errors.Is(ctx.Err(),context.Canceled){v.view.State="canceled"}else{v.view.State="failed";if ctx.Err()!=nil{v.view.Error=queryError(ctx.Err())}else{v.view.Error=queryError(err)};log.Printf("analytics job %s snapshot=%s phase=%s failed: %s (%T)",op,snapshot,v.view.Phase,v.view.Error,err)}
   }else{v.view.State="success";v.view.Phase="done";v.view.Result=result}
   j.pruneLocked()
  }
  select{
  case j.gate<-struct{}{}:
   defer func(){<-j.gate}()
  case <-ctx.Done():finish(nil,ctx.Err());return
  }
  if e:=ctx.Err();e!=nil{finish(nil,e);return}
  j.mu.Lock();if v.view.State=="canceling"{j.mu.Unlock();finish(nil,context.Canceled);return};v.view.State="running";v.view.Phase="cache";j.mu.Unlock()
  ctx=context.WithValue(ctx,phaseKey{},phaseReporter(func(phase string,done,total int){
   j.mu.Lock();defer j.mu.Unlock();v.view.Phase=phase;v.view.Done=done;v.view.Total=total
  }))
  result,err:=run(ctx)
  if err==nil&&len(result)>2*1024*1024{err=errors.New("result exceeds cache response budget")}
  finish(result,err)
 }()
 return initial,nil
}
func(j *QueryJobs) Get(id string,includeResult bool)(QueryJob,bool){
 j.mu.Lock();defer j.mu.Unlock();j.pruneLocked()
 v,ok:=j.entries[id];if !ok{return QueryJob{},false};out:=v.view
 if !includeResult{out.Result=nil}
 return out,true
}
func(j *QueryJobs) List()[]QueryJob{
 j.mu.Lock();defer j.mu.Unlock();j.pruneLocked();out:=[]QueryJob{}
 for _,v:=range j.entries{r:=v.view;r.Result=nil;out=append(out,r)}
 return out
}
func(j *QueryJobs) Cancel(id string)(QueryJob,bool){
 j.mu.Lock();defer j.mu.Unlock()
 v,ok:=j.entries[id];if !ok{return QueryJob{},false}
 if jobActive(v.view.State){v.view.State="canceling";v.cancel()}
 out:=v.view;out.Result=nil;return out,true
}

// Categorize resource failures without returning SQL, paths, filters, DSNs,
// or the raw database error to the browser. Preserve a stable actionable
// category and the separately tracked phase. Underlying error stays wrapped.
func queryError(e error)string{
 if e==nil{return ""}
 switch{
 case errors.Is(e,context.Canceled):return "QUERY_CANCELED"
 case errors.Is(e,context.DeadlineExceeded):return "QUERY_TIMEOUT"
 case errors.Is(e,errEngineBudget):return "UNSAFE_ENGINE_BUDGET"
 case errors.Is(e,errSpillSpace):return "SPILL_DISK_LOW"
 case errors.Is(e,errParquetMismatch):return "PARQUET_MISMATCH"
 case errors.Is(e,errBulkBusy):return "SYNC_BUSY"
 case errors.Is(e,errBulkPause):return "PAUSE_SYNC_AND_WAIT_FIRST"
 }
 raw:=strings.ToLower(e.Error())
 switch{
 case strings.Contains(raw,"max_temp_directory_size")||strings.Contains(raw,"no space left on device"):return "QUERY_SPILL_LIMIT"
 case resourceRetryable(e):return "QUERY_MEMORY_LIMIT"
 case strings.Contains(raw,"interrupt"):return "QUERY_INTERRUPTED"
 case strings.Contains(raw,"result exceeds")||strings.Contains(raw,"response row budget"):return "QUERY_RESULT_LIMIT"
 default:return "QUERY_EXECUTION_FAILED"
 }
}
type queryJobRequest struct{
 QueryID string `json:"query_id"`
 Operation string `json:"operation"`
 Dimension string `json:"dimension,omitempty"`
 Limit int `json:"limit,omitempty"`
 Offset int `json:"offset,omitempty"`
 TokenID int64 `json:"token_id,omitempty"`
}
func(r *queryJobRequest) validate()error{
 if r.Limit==0{r.Limit=50}
 if r.Limit<1||r.Limit>200||r.Offset<0||r.Offset>100000{return errors.New("invalid query page")}
 switch r.Operation{
 case "statistics","rankings":
  if r.Dimension!=""||r.Offset!=0||r.TokenID!=0{return errors.New("invalid bundle options")}
 case "ranking":
  if _,ok:=groupKeys[r.Dimension];!ok{return errors.New("invalid dimension")}
  if (r.Dimension=="token-model"&&r.TokenID<=0)||(r.Dimension!="token-model"&&r.TokenID!=0){return errors.New("invalid token scope")}
 default:return errors.New("invalid async operation")
 }
 return nil
}
func(r queryJobRequest) shape()string{
 if r.Operation=="statistics"{return "statistics"}
 token:="";if r.TokenID>0{token=strconv.FormatInt(r.TokenID,10)}
 return r.Operation+":"+r.Dimension+":"+strconv.Itoa(r.Limit)+":"+strconv.Itoa(r.Offset)+":"+token
}
func(s *Server) computeJob(ctx context.Context,m Manifest,q Query,r queryJobRequest)(json.RawMessage,error){
 return s.cache.getDirect(ctx,q,r.shape(),func(work context.Context)(any,error){
  // Do not run a cold multi-day query in parallel with an active history
  // import. Redis hits are served before this callback. The wait is bounded
  // by the job deadline and the administrator can cancel it.
  for {
   st:=s.syncer.Status()
   if st.Bulk.State!="running"&&st.Bulk.State!="stopping"{break}
   reportQueryPhase(work,"maintenance",0,0)
   timer:=time.NewTimer(time.Second)
   select{case <-work.Done():timer.Stop();return nil,work.Err();case <-timer.C:}
  }
  reportQueryPhase(work,"engine",0,0)
  switch r.Operation{
  case "statistics":return s.store.Statistics(work,m,q)
  case "rankings":return s.store.RankingBundle(work,m,q,r.Limit)
  default:return s.store.RankingPage(work,m,q,r.Dimension,r.Limit,r.Offset,r.TokenID)
  }
 })
}
func(s *Server) startQueryJob(w http.ResponseWriter,r *http.Request){
 var req queryJobRequest
 if decode(w,r,&req)!=nil||req.validate()!=nil{fail(w,400,"INVALID_QUERY_JOB");return}
 q,m,e:=s.lookup(req.QueryID);if e!=nil{fail(w,409,e.Error());return}
 if q.Category!="common"{fail(w,400,"INVALID_QUERY_JOB");return}
 job,e:=s.jobs.Start(s.jobContext,s.cache.key(q,req.shape()),req.Operation,m.ID,5*time.Minute,func(ctx context.Context)(json.RawMessage,error){return s.computeJob(ctx,m,q,req)})
 if e!=nil{fail(w,429,"QUERY_QUEUE_FULL");return};writeJSON(w,202,job)
}
func(s *Server) listQueryJobs(w http.ResponseWriter,r *http.Request){writeJSON(w,200,s.jobs.List())}
func(s *Server) getQueryJob(w http.ResponseWriter,r *http.Request){
 job,ok:=s.jobs.Get(r.PathValue("job"),true);if !ok{fail(w,404,"QUERY_JOB_EXPIRED");return};writeJSON(w,200,job)
}
func(s *Server) cancelQueryJob(w http.ResponseWriter,r *http.Request){
 job,ok:=s.jobs.Cancel(r.PathValue("job"));if !ok{fail(w,404,"QUERY_JOB_EXPIRED");return};writeJSON(w,202,job)
}
func(s *Server) canAutoWarm(m Manifest)bool{
 st:=s.syncer.Status()
 // Bulk completion can warm the newly committed snapshot once even while
 // ordinary sync is intentionally paused. Do not warm an unfinished import.
 return m.ID==s.store.Current().ID&&m.Bulk==nil&&!st.Running&&(!st.Paused||st.Bulk.State=="success")&&s.jobs.Pending()==0
}
var warmPresets=[]string{"today","yesterday","7d","30d","60d"}
func warmQuery(m Manifest,preset string)(Query,error){
 r:=Query{Category:"common",Preset:preset}
 if preset=="60d"{r.Preset="custom";r.Start=todayStart(time.Unix(m.DataAsOf,0))-59*86400;r.End=m.DataAsOf}
 q,e:=Resolve(m,r);if e!=nil{return q,e}
 if q.Start<m.CoverageStart{q.Start=m.CoverageStart}
 if q.End>m.DataAsOf{q.End=m.DataAsOf}
 if q.End<=q.Start{return q,errors.New("window not covered")}
 return q,nil
}
type WarmState struct{
 Preset string `json:"preset"`
 Overview *bool `json:"overview"`
 Ranking *bool `json:"ranking"`
}
func(s *Server) preaggregateStatus(w http.ResponseWriter,r *http.Request){
 m:=s.store.Current()
 coverage:=derivedCoverage(m,m.CoverageStart,m.DataAsOf)
 hot:=[]WarmState{}
 ctx,cancel:=context.WithTimeout(r.Context(),2*time.Second);defer cancel()
 for _,preset:=range warmPresets{
  row:=WarmState{Preset:preset}
  if q,e:=warmQuery(m,preset);e==nil{
   keys:=[]string{s.cache.key(q,"statistics"),s.cache.key(q,"rankings::50:0:")}
   pipe:=s.cache.client.Pipeline();a:=pipe.Exists(ctx,keys[0]);b:=pipe.Exists(ctx,keys[1])
   if _,e=pipe.Exec(ctx);e==nil{x,y:=a.Val()>0,b.Val()>0;row.Overview=&x;row.Ranking=&y}
  }
  hot=append(hot,row)
 }
 writeJSON(w,200,map[string]any{"snapshot":Info(m),"coverage":coverage,"hot":hot,"jobs":s.jobs.List()})
}
func(s *Server) startDerivedRebuild(w http.ResponseWriter,r *http.Request){
 var body struct{}
 if decode(w,r,&body)!=nil{fail(w,400,"INVALID_QUERY_JOB");return}
 m:=s.store.Current()
 st:=s.syncer.Status()
 if m.ID==""||!st.Paused||st.Running||m.Bulk!=nil{fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST");return}
 job,e:=s.jobs.Start(s.jobContext,"rebuild:"+m.ID,"rebuild",m.ID,2*time.Hour,func(ctx context.Context)(json.RawMessage,error){
  // Reserve the same writer flag as ordinary sync and history import.
  s.syncer.mu.Lock()
  if !s.syncer.status.Paused||s.syncer.status.Running||s.store.Current().ID!=m.ID||s.store.Current().Bulk!=nil{s.syncer.mu.Unlock();return nil,errBulkBusy}
  s.syncer.status.Running=true;s.syncer.derivedRebuilding=true;s.syncer.mu.Unlock()
  defer func(){s.syncer.mu.Lock();s.syncer.status.Running=false;s.syncer.derivedRebuilding=false;s.syncer.mu.Unlock()}()
  days:=missingDerivedDays(m,m.CoverageStart,m.DataAsOf)
  for i,d:=range days{
   if e:=ctx.Err();e!=nil{return nil,e}
   reportQueryPhase(ctx,"rebuild",i,len(days))
   old:=s.store.Current()
   _,e:=s.store.applyWithCoverage(ctx,nil,old.Progress,old.DataAsOf,nil,nil,applyOptions{Budget:s.store.maintenanceBudget(),RebuildDay:d})
   if e!=nil{return nil,fmt.Errorf("derived rebuild %s: %w",d,e)}
  }
  reportQueryPhase(ctx,"rebuild",len(days),len(days))
  current:=s.store.Current()
  return json.Marshal(derivedCoverage(current,current.CoverageStart,current.DataAsOf))
 })
 if e!=nil{fail(w,429,"QUERY_QUEUE_FULL");return};writeJSON(w,202,job)
}
func(s *Server) startManualWarm(w http.ResponseWriter,r *http.Request){
 var body struct{Preset string `json:"preset"`}
 if decode(w,r,&body)!=nil{fail(w,400,"INVALID_QUERY_JOB");return}
 valid:=false;for _,p:=range warmPresets{if p==body.Preset{valid=true}}
 m:=s.store.Current();st:=s.syncer.Status()
 if !valid{fail(w,400,"INVALID_QUERY_JOB");return}
 if m.Bulk!=nil||st.Running{fail(w,409,"SYNC_BUSY");return}
 q,e:=warmQuery(m,body.Preset);if e!=nil{fail(w,409,"WINDOW_NOT_COVERED");return}
 job,e:=s.jobs.Start(s.jobContext,"warm:"+m.ID+":"+body.Preset,"warm",m.ID,10*time.Minute,func(ctx context.Context)(json.RawMessage,error){
  for i,op:=range []string{"statistics","rankings"}{
   if s.store.Current().ID!=m.ID{return nil,errors.New("snapshot changed during warm")}
   st:=s.syncer.Status();if st.Running||s.store.Current().Bulk!=nil{return nil,errBulkBusy}
   reportQueryPhase(ctx,"warm",i,2)
   req:=queryJobRequest{Operation:op,Limit:50}
   if _,e:=s.computeJob(ctx,m,q,req);e!=nil{return nil,e}
  }
  return json.RawMessage(`{"ok":true}`),nil
 })
 if e!=nil{fail(w,429,"QUERY_QUEUE_FULL");return};writeJSON(w,202,job)
}
