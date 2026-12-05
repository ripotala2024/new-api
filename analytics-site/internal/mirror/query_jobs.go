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
const queryWaiterTTL=45*time.Second
const maxQueryWaiters=64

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
 ErrorDetail string `json:"error_detail,omitempty"`
 Result json.RawMessage `json:"result,omitempty"`
 WaiterID string `json:"waiter_id,omitempty"`
 Waiters int `json:"waiters"`
}
type jobEntry struct {
 view QueryJob
 key string
 cancel context.CancelFunc
 // nil for administrator-owned maintenance tasks; a map for interactive jobs.
 waiters map[string]time.Time
}
type QueryJobs struct {
 mu sync.Mutex
 entries map[string]*jobEntry
 byKey map[string]string
 gate chan struct{}
 warmCancel context.CancelFunc
 warmGeneration uint64
 // Direct HTTP reads bypass the QueryJobs queue, but still need to exclude warming.
 foreground int
 gcScope func(string)func()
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
 if ctx.Err()!=nil||j.foreground>0||j.pendingLocked()>0||j.warmCancel!=nil{return nil,false}
 j.warmGeneration++;generation:=j.warmGeneration;j.warmCancel=cancel
 return func(){j.mu.Lock();defer j.mu.Unlock();if j.warmGeneration==generation{j.warmCancel=nil}},true
}
// Both automatic and administrator-triggered warming are best-effort reads.
// A rebuild is a maintenance writer and must never be preempted here.
// Keep canceling jobs active until their actual cleanup finishes.
func(j *QueryJobs) stopWarmLocked(){
 if j.warmCancel!=nil{j.warmCancel()}
 for _,v:=range j.entries{
  if v.view.Operation=="warm"&&(v.view.State=="queued"||v.view.State=="running"){
   v.view.State="canceling"
   v.view.Error="WARM_PREEMPTED"
   v.cancel()
  }
 }
}
func(j *QueryJobs) stopWarm(){j.mu.Lock();defer j.mu.Unlock();j.stopWarmLocked()}

// Reserve the full duration of a synchronous foreground read, including its
// engine wait and cleanup. Merely canceling the current warm leaves a race
// in which another warm starts before the foreground acquires Store.gate.
func(j *QueryJobs) beginForeground()func(){
 j.mu.Lock()
 j.foreground++
 j.stopWarmLocked()
 j.mu.Unlock()
 return func(){j.mu.Lock();defer j.mu.Unlock();j.foreground--}
}

var errJobQueueFull=errors.New("query job queue full")
var errWarmDeferred=errors.New("foreground or maintenance work active; retry warming when idle")
func(j *QueryJobs) Start(parent context.Context,key,op,snapshot string,timeout time.Duration,run func(context.Context)(json.RawMessage,error))(QueryJob,error){
 return j.start(parent,key,op,snapshot,timeout,run,false)
}
func(j *QueryJobs) StartWaiting(parent context.Context,key,op,snapshot string,timeout time.Duration,run func(context.Context)(json.RawMessage,error))(QueryJob,error){
 return j.start(parent,key,op,snapshot,timeout,run,true)
}
func(j *QueryJobs) expireWaitersLocked(v *jobEntry,now time.Time){
 if v.waiters==nil{return}
 for id,until:=range v.waiters{if !now.Before(until){delete(v.waiters,id)}}
 v.view.Waiters=len(v.waiters)
 if len(v.waiters)==0&&(v.view.State=="queued"||v.view.State=="running"){v.view.State="canceling";v.cancel()}
}
func(j *QueryJobs) attachLocked(v *jobEntry)(QueryJob,error){
 out:=v.view;out.Result=nil
 if v.waiters==nil||!jobActive(v.view.State){return out,nil}
 if len(v.waiters)>=maxQueryWaiters{return QueryJob{},errJobQueueFull}
 var token [16]byte;if _,e:=rand.Read(token[:]);e!=nil{return QueryJob{},e}
 id:=hex.EncodeToString(token[:])
 v.waiters[id]=time.Now().Add(queryWaiterTTL)
 v.view.Waiters=len(v.waiters)
 out=v.view;out.WaiterID=id;out.Result=nil
 return out,nil
}
func(j *QueryJobs) watchWaiters(ctx context.Context,v *jobEntry){
 timer:=time.NewTicker(5*time.Second);defer timer.Stop()
 for{select{
 case <-ctx.Done():return
 case now:=<-timer.C:
  j.mu.Lock();j.expireWaitersLocked(v,now);done:=!jobActive(v.view.State);j.mu.Unlock()
  if done{return}
 }}
}
// Polling renews only this waiter, never the leases of another page/tab.
func(j *QueryJobs) Poll(id,waiter string)(QueryJob,bool){
 j.mu.Lock();defer j.mu.Unlock();j.pruneLocked()
 v,ok:=j.entries[id];if !ok{return QueryJob{},false}
 if waiter!=""&&v.waiters!=nil&&jobActive(v.view.State){
  j.expireWaitersLocked(v,time.Now())
  if _,ok=v.waiters[waiter];!ok{return QueryJob{},false}
  v.waiters[waiter]=time.Now().Add(queryWaiterTTL)
 }
 out:=v.view;return out,true
}
func(j *QueryJobs) Release(id,waiter string){
 j.mu.Lock();defer j.mu.Unlock()
 v:=j.entries[id];if v==nil||v.waiters==nil{return}
 if _,ok:=v.waiters[waiter];!ok{return}
 delete(v.waiters,waiter);j.expireWaitersLocked(v,time.Now())
}
func(j *QueryJobs) start(parent context.Context,key,op,snapshot string,timeout time.Duration,run func(context.Context)(json.RawMessage,error),managed bool)(QueryJob,error){
 j.mu.Lock()
 defer j.mu.Unlock()
 j.pruneLocked()
 if id:=j.byKey[key];id!=""{
  if v:=j.entries[id];v!=nil{
   j.expireWaitersLocked(v,time.Now())
   if (v.waiters!=nil)==managed&&(v.view.State=="queued"||v.view.State=="running"||(v.view.State=="success"&&(op=="statistics"||op=="rankings"||op=="ranking"||op=="log-count"||op=="bill-preview"))){return j.attachLocked(v)}
  }
 }
 // A manual trigger requests a best-effort warm, not a priority override.
 // Deduplication above is still allowed for the same active warm.
 if op=="warm"&&(j.foreground>0||j.pendingLocked()>0){return QueryJob{},errWarmDeferred}
 if j.pendingLocked()>=maxPendingQueries{return QueryJob{},errJobQueueFull}
 var token [16]byte;if _,e:=rand.Read(token[:]);e!=nil{return QueryJob{},e}
 id:=hex.EncodeToString(token[:]);ctx,cancel:=context.WithTimeout(parent,timeout)
 v:=&jobEntry{view:QueryJob{ID:id,Operation:op,SnapshotID:snapshot,State:"queued",Phase:"waiting",Started:time.Now().Unix()},key:key,cancel:cancel}
 if managed{v.waiters=map[string]time.Time{}}
 initial,e:=j.attachLocked(v);if e!=nil{cancel();return QueryJob{},e}
 j.entries[id]=v;j.byKey[key]=id
 if op=="warm"{
  // Prefer the requested window over an automatic warm, but do not let
  // it overlap foreground work or another manual warm.
  if j.warmCancel!=nil{j.warmCancel()}
 }else{j.stopWarmLocked()}
 releaseSnapshot:=func(){}
 if j.gcScope!=nil{releaseSnapshot=j.gcScope(snapshot)}
 if managed{go j.watchWaiters(ctx,v)}
 go func(){
  defer releaseSnapshot()
  defer cancel()
  finish:=func(result json.RawMessage,err error){
   j.mu.Lock();defer j.mu.Unlock()
   v.view.Finished=time.Now().Unix()
   if v.waiters!=nil{clear(v.waiters);v.view.Waiters=0}
   // A repair only returns a nonempty success receipt AFTER CURRENT has
   // committed. A late cancellation must not describe committed data as undone.
   committedRepair:=op=="data-consistency-repair"&&err==nil&&len(result)>0
   if err==nil&&ctx.Err()!=nil&&!committedRepair{err=ctx.Err()}
   if err!=nil{
    if errors.Is(ctx.Err(),context.Canceled){v.view.State="canceled"}else{v.view.State="failed";if ctx.Err()!=nil{v.view.Error=queryError(ctx.Err())}else{v.view.Error=queryError(err);if op=="backup-prepare"||op=="backup-preflight"{v.view.Error,v.view.ErrorDetail=restorePrepareDiagnostic(err,v.view.Phase)}};log.Printf("analytics job %s snapshot=%s phase=%s failed: %s (%T) detail=%s",op,snapshot,v.view.Phase,v.view.Error,err,v.view.ErrorDetail)}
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
 var guardErr warmResourceError;if errors.As(e,&guardErr){return string(guardErr)}
 switch{
 case errors.Is(e,context.Canceled):return "QUERY_CANCELED"
 case errors.Is(e,context.DeadlineExceeded):return "QUERY_TIMEOUT"
 case errors.Is(e,errEngineBudget):return "UNSAFE_ENGINE_BUDGET"
 case errors.Is(e,errSpillSpace):return "SPILL_DISK_LOW"
 case errors.Is(e,errBackupDisk):return "BACKUP_DISK_BUDGET"
 case errors.Is(e,errBackupArchiveLimit):return "BACKUP_ARCHIVE_LIMIT"
 case errors.Is(e,errParquetMismatch):return "PARQUET_MISMATCH"
 case errors.Is(e,errRestoreTrustRequired):return "RESTORE_TRUST_REQUIRED"
 case errors.Is(e,errRestoreTrustInvalid):return "RESTORE_TRUST_INVALID"
 case errors.Is(e,errRestoreNoOverlap):return "RESTORE_NO_OVERLAP"
 case errors.Is(e,errRestoreTooFewAnchors):return "RESTORE_TOO_FEW_ANCHORS"
 case errors.Is(e,errRestorePreflightChanged):return "RESTORE_PREFLIGHT_CHANGED"
 case errors.Is(e,errWarmCacheWrite):return "REDIS_CACHE_WRITE_FAILED"
 case errors.Is(e,errConsistencyChanged):return "CONSISTENCY_CHANGED"
 case errors.Is(e,errConsistencyUnsafe):return "CONSISTENCY_UNSAFE_REPAIR"
 case errors.Is(e,errBulkBusy):return "SYNC_BUSY"
 case errors.Is(e,errSelfSite):return "SELF_RANK_SITE"
 case errors.Is(e,errSelfIdentityUnknown):return "SELF_RANK_IDENTITY_UNKNOWN"
 case errors.Is(e,errSelfBudget):return "QUERY_RESULT_LIMIT"
 case errors.Is(e,errBulkPause):return "PAUSE_SYNC_AND_WAIT_FIRST"
 }
 raw:=strings.ToLower(e.Error())
 switch{
 case errors.Is(e,errRankScratch)||strings.Contains(raw,"max_temp_directory_size")||strings.Contains(raw,"no space left on device"):return "QUERY_SPILL_LIMIT"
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
 TokenID rankTokenID `json:"token_id,omitempty"`
 GroupName *string `json:"group_name,omitempty"`
 ChannelID rankTokenID `json:"channel_id,omitempty"`
 ChannelName *string `json:"channel_name,omitempty"`
}
func(r queryJobRequest) scope()rankScope{return rankScope{TokenID:int64(r.TokenID),GroupName:r.GroupName,ChannelID:int64(r.ChannelID),ChannelName:r.ChannelName}}
func(r *queryJobRequest) validate()error{
 if r.Limit==0{r.Limit=50}
 if r.Limit<1||r.Limit>200||r.Offset<0||r.Offset>100000{return errors.New("invalid query page")}
 switch r.Operation{
 case "statistics","rankings","log-count":
  if r.Dimension!=""||r.Offset!=0||r.scope().validate("")!=nil{return errors.New("invalid bundle options")}
 case "ranking":
  if _,ok:=groupKeys[r.Dimension];!ok{return errors.New("invalid dimension")}
  if e:=r.scope().validate(r.Dimension);e!=nil{return e}
 default:return errors.New("invalid async operation")
 }
 return nil
}
func(r queryJobRequest) shape()string{
 if r.Operation=="statistics"||r.Operation=="log-count"{return r.Operation}
 return r.Operation+":"+r.Dimension+":"+strconv.Itoa(r.Limit)+":"+strconv.Itoa(r.Offset)+":"+r.scope().cacheSuffix(r.Dimension)
}
func cacheableQueryOperation(op string)bool{return op=="statistics"||op=="rankings"||op=="ranking"||op=="log-count"}
func completedCacheJob(operation,snapshot string,result json.RawMessage)QueryJob{
 var token [16]byte
 _,_ = rand.Read(token[:])
 now:=time.Now().Unix()
 return QueryJob{ID:"cache-"+hex.EncodeToString(token[:]),Operation:operation,SnapshotID:snapshot,State:"success",Phase:"done",Started:now,Finished:now,Result:result}
}
func(s *Server) computeJob(ctx context.Context,m Manifest,q Query,r queryJobRequest)(json.RawMessage,error){
 return s.computeAdminResult(ctx,m,q,r.shape(),s.cache.getDirect,func(work context.Context)(any,error){
  if e:=s.waitAdminMaintenance(work);e!=nil{return nil,e}
  reportQueryPhase(work,"engine",0,0)
  switch r.Operation{
  case "statistics":return s.statisticsHistoryCached(work,m,q)
  case "log-count":n,e:=s.countLogsCachedDays(work,m,q);return map[string]int64{"total":n},e
  case "rankings":return s.store.RankingBundle(work,m,q,r.Limit)
  default:return s.store.RankingPageScoped(work,m,q,r.Dimension,r.Limit,r.Offset,r.scope())
  }
 })
}
func(s *Server) startQueryJob(w http.ResponseWriter,r *http.Request){
 var req queryJobRequest
 if decode(w,r,&req)!=nil||req.validate()!=nil{fail(w,400,"INVALID_QUERY_JOB");return}
 q,m,e:=s.lookup(req.QueryID);if e!=nil{fail(w,409,e.Error());return}
 if req.Operation!="log-count"&&q.Category!="common"{fail(w,400,"INVALID_QUERY_JOB");return}
 // A warm result is already complete work.  Resolve it before entering the
 // bounded QueryJobs queue; otherwise a cache hit still waits behind a warm
 // task or another DuckDB query and defeats prewarming's purpose.
 if cacheableQueryOperation(req.Operation){
  if result,ok,e:=s.cachedAdminResult(r.Context(),m,q,req.shape());e==nil&&ok{
   writeJSON(w,200,completedCacheJob(req.Operation,m.ID,result))
   return
  }
 }
 job,e:=s.jobs.StartWaiting(s.jobContext,s.cache.key(q,req.shape()),req.Operation,m.ID,5*time.Minute,func(ctx context.Context)(json.RawMessage,error){return s.computeJob(ctx,m,q,req)})
 if e!=nil{fail(w,429,"QUERY_QUEUE_FULL");return};writeJSON(w,202,job)
}
func(s *Server) listQueryJobs(w http.ResponseWriter,r *http.Request){writeJSON(w,200,s.jobs.List())}
func(s *Server) getQueryJob(w http.ResponseWriter,r *http.Request){
 id:=r.PathValue("job")
 waiter:=r.URL.Query().Get("waiter_id")
 if embeddedRequested(r){
  meta,ok:=s.jobs.Get(id,false)
  if !ok{fail(w,404,"QUERY_JOB_EXPIRED");return}
  if !embeddedQueryJobOperation(meta.Operation)||(jobActive(meta.State)&&waiter==""){fail(w,403,"EMBED_READ_ONLY");return}
 }
 job,ok:=s.jobs.Poll(id,waiter);if !ok{fail(w,404,"QUERY_JOB_EXPIRED");return};writeJSON(w,200,job)
}
func(s *Server) releaseQueryWaiter(w http.ResponseWriter,r *http.Request){
 var body struct{WaiterID string `json:"waiter_id"`}
 if decode(w,r,&body)!=nil||len(body.WaiterID)!=32{fail(w,400,"INVALID_QUERY_JOB");return}
 s.jobs.Release(r.PathValue("job"),body.WaiterID)
 writeJSON(w,200,map[string]bool{"released":true})
}
// Explicit global cancellation is retained ONLY for the management page.
func(s *Server) cancelQueryJob(w http.ResponseWriter,r *http.Request){
 job,ok:=s.jobs.Cancel(r.PathValue("job"));if !ok{fail(w,404,"QUERY_JOB_EXPIRED");return};writeJSON(w,202,job)
}
func(s *Server) warmBlockReason(m Manifest)string{
 st:=s.syncer.Status()
 if m.ID==""{return "SNAPSHOT_NOT_READY"}
 if reason:=s.warmGuard.blockReason(time.Now());reason!=""{return reason}
 if m.Bulk!=nil||st.Running||st.PGMaintenanceHold||s.activationBlocked(){return "SYNC_BUSY"}
 if m.ID!=s.store.Current().ID{return "SNAPSHOT_CHANGED"}
 if s.jobs.Pending()>0||(s.selfJobs!=nil&&s.selfJobs.Pending()>0){return "WARM_DEFERRED"}
 return ""
}
func(s *Server) canAutoWarm(m Manifest)bool{
 return s.cache.Policy().AutoWarm&&s.autoWarmBlockReason(m)==""
}
func(s *Server) autoWarmBlockReason(m Manifest)string{
 if s.autoCatchupLag(m)>=6*3600{return "WARM_CATCHUP_PRIORITY"}
 return s.warmBlockReason(m)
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
 OverviewWarming bool `json:"overview_warming"`
 RankingWarming bool `json:"ranking_warming"`
}
func(r *WarmState) markWarming(active,overview,ranking string){
 // A completed Redis result wins over an in-flight marker. A snapshot
 // change must never label a different cache key as actively warming.
 r.OverviewWarming=active!=""&&active==overview&&(r.Overview==nil||!*r.Overview)
 r.RankingWarming=active!=""&&active==ranking&&(r.Ranking==nil||!*r.Ranking)
}
func(s *Server) preaggregateStatus(w http.ResponseWriter,r *http.Request){
 m:=s.store.Current()
 coverage:=derivedCoverage(m,m.CoverageStart,m.DataAsOf)
 hot:=[]WarmState{}
 ctx,cancel:=context.WithTimeout(r.Context(),2*time.Second);defer cancel()
 activeKey:=s.warmControl.activeWarmKey()
 for _,preset:=range warmPresets{
  row:=WarmState{Preset:preset}
  if q,e:=warmQuery(m,preset);e==nil{
   keys:=[]string{s.cache.key(adminCacheQuery(m,q,overviewHistoryShape),overviewHistoryShape),s.cache.key(adminCacheQuery(m,q,bundleWarmShape),bundleWarmShape)}
   pipe:=s.cache.client.Pipeline();a:=pipe.Exists(ctx,keys[0]);b:=pipe.Exists(ctx,keys[1])
   if _,e=pipe.Exec(ctx);e==nil{x,y:=a.Val()>0,b.Val()>0;row.Overview=&x;row.Ranking=&y}
   row.markWarming(activeKey,keys[0],keys[1])
  }
  hot=append(hot,row)
 }
 writeJSON(w,200,map[string]any{"snapshot":Info(m),"coverage":coverage,"hot":hot,"daily_hot":s.warmDailyStatus(ctx,m,activeKey),"jobs":s.jobs.List(),"warm_policy":map[string]any{"auto_enabled":s.cache.Policy().AutoWarm,"days":s.cache.Policy().WarmDays,"history_ttl":s.cache.Policy().HistoryTTL,"rolling_ttl":s.cache.Policy().RollingTTL,"blocked_reason":s.autoWarmBlockReason(m),"history_deferred":s.autoCatchupLag(m)>=3600},"daily_warm":s.warmControl.view(),"auto_warm":s.warmControl.autoView()})
}
func(s *Server) startDerivedRebuild(w http.ResponseWriter,r *http.Request){
 if s.activationBlocked(){fail(w,409,"RESTORE_RESTART_REQUIRED");return}
 var body struct{}
 if decode(w,r,&body)!=nil{fail(w,400,"INVALID_QUERY_JOB");return}
 m:=s.store.Current()
 st:=s.syncer.Status()
 if m.ID==""||!st.Paused||st.Running||m.Bulk!=nil{fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST");return}
 job,e:=s.jobs.Start(s.jobContext,"rebuild:"+m.ID,"rebuild",m.ID,2*time.Hour,func(ctx context.Context)(json.RawMessage,error){
  // Reserve the same writer flag as ordinary sync and history import.
  s.syncer.mu.Lock()
  if !s.syncer.status.Paused||s.syncer.status.Running||s.syncer.status.PGMaintenanceHold||s.store.Current().ID!=m.ID||s.store.Current().Bulk!=nil{s.syncer.mu.Unlock();return nil,errBulkBusy}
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
 if s.activationBlocked(){fail(w,409,"RESTORE_RESTART_REQUIRED");return}
 var body struct{Preset string `json:"preset"`}
 if decode(w,r,&body)!=nil{fail(w,400,"INVALID_QUERY_JOB");return}
 valid:=false;for _,p:=range warmPresets{if p==body.Preset{valid=true}}
 m:=s.store.Current();st:=s.syncer.Status()
 if !valid{fail(w,400,"INVALID_QUERY_JOB");return}
 if reason:=s.warmGuard.blockReason(time.Now());reason!=""{fail(w,409,reason);return}
 if m.Bulk!=nil||st.Running||st.PGMaintenanceHold{fail(w,409,"SYNC_BUSY");return}
 q,e:=warmQuery(m,body.Preset);if e!=nil{fail(w,409,"WINDOW_NOT_COVERED");return}
 job,e:=s.jobs.Start(s.jobContext,"warm:"+m.ID+":"+body.Preset,"warm",m.ID,10*time.Minute,func(ctx context.Context)(json.RawMessage,error){
  targets:=[]warmTarget{{q,overviewHistoryShape},{q,bundleWarmShape},{q,recentRateShape}}
  for i,t:=range targets{
   if s.store.Current().ID!=m.ID{return nil,errors.New("snapshot changed during warm")}
   st:=s.syncer.Status();if st.Running||st.PGMaintenanceHold||s.store.Current().Bulk!=nil{return nil,errBulkBusy}
   reportQueryPhase(ctx,"warm",i,len(targets))
   if e:=s.fillWarmTarget(ctx,m,t);e!=nil{return nil,e}
  }
  reportQueryPhase(ctx,"warm",len(targets),len(targets))
  return json.RawMessage(`{"ok":true}`),nil
 })
 if errors.Is(e,errWarmDeferred){fail(w,409,"WARM_DEFERRED");return}
 if e!=nil{fail(w,429,"QUERY_QUEUE_FULL");return};writeJSON(w,202,job)
}
