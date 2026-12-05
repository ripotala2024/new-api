package mirror

import (
 "context"
 "errors"
 "net/http"
 "sync"
 "time"
)

// Each target reserves the ordinary low-priority read slot separately.
// Preemption preserves the plan; Redis hits survive service restarts.
type dailyWarmStatus struct {
 ID string `json:"id"`
 State string `json:"state"`
 Total int `json:"total"`
 Done int `json:"done"`
 Failed int `json:"failed"`
 Skipped int `json:"skipped"`
 Date string `json:"date,omitempty"`
 Shape string `json:"shape,omitempty"`
 Error string `json:"error,omitempty"`
 Started int64 `json:"started"`
 Updated int64 `json:"updated"`
 PersistenceError string `json:"persistence_error,omitempty"`
}
type autoWarmStatus struct{
 State string `json:"state"`
 Target string `json:"target,omitempty"`
 Error string `json:"error,omitempty"`
 Updated int64 `json:"updated"`
 LastError string `json:"last_error,omitempty"`
 LastErrorTarget string `json:"last_error_target,omitempty"`
 LastErrorAt int64 `json:"last_error_at,omitempty"`
}
type warmRetry struct{ attempts int; next time.Time }
type dailyWarmControl struct{
 mu sync.Mutex
 status dailyWarmStatus
 auto autoWarmStatus
 retries map[string]warmRetry
 targets []warmTarget
 index,attempts int
 cancel context.CancelFunc
 generation uint64
 checkpointPath string
 // Process-local execution marker for the exact Redis key, shared by
 // manual, scheduled hot-window and complete-day warming.
 activeKey string
 activeContext context.Context
 activeGeneration uint64
}
func(c *dailyWarmControl) beginActiveWarm(ctx context.Context,key string)func(){
 c.mu.Lock();c.activeGeneration++;generation:=c.activeGeneration;c.activeKey=key;c.activeContext=ctx;c.mu.Unlock()
 return func(){c.mu.Lock();defer c.mu.Unlock();if c.activeGeneration==generation{c.activeKey="";c.activeContext=nil}}
}
func(c *dailyWarmControl) activeWarmKey()string{
 c.mu.Lock();defer c.mu.Unlock()
 if c.activeContext==nil||c.activeContext.Err()!=nil{return ""}
 return c.activeKey
}
func(c *dailyWarmControl)view()dailyWarmStatus{c.mu.Lock();defer c.mu.Unlock();return c.status}
func(c *dailyWarmControl)autoView()autoWarmStatus{c.mu.Lock();defer c.mu.Unlock();return c.auto}
func(c *dailyWarmControl)recordAuto(state,target,code string){
 c.mu.Lock();defer c.mu.Unlock()
 c.recordAutoLocked(state,target,code)
}
func(c *dailyWarmControl)recordAutoLocked(state,target,code string){
 c.auto.State,c.auto.Target,c.auto.Error,c.auto.Updated=state,target,code,time.Now().Unix()
 if state=="failed"{c.auto.LastError,c.auto.LastErrorTarget,c.auto.LastErrorAt=code,target,c.auto.Updated}
}
func(c *dailyWarmControl)autoCooling(key string)bool{
 c.mu.Lock();defer c.mu.Unlock();return time.Now().Before(c.retries[key].next)
}
func(c *dailyWarmControl)autoResult(key,target string,e error){
 c.mu.Lock();defer c.mu.Unlock()
 if e==nil{delete(c.retries,key);c.recordAutoLocked("success",target,"");return}
 if c.retries==nil||len(c.retries)>=4096{c.retries=map[string]warmRetry{}}
 r:=c.retries[key];r.attempts++
 delays:=[]time.Duration{30*time.Second,2*time.Minute,10*time.Minute}
 i:=r.attempts-1;if i>=len(delays){i=len(delays)-1}
 r.next=time.Now().Add(delays[i]);c.retries[key]=r
 c.recordAutoLocked("failed",target,warmError(e))
}
func allHistoricalDayQueries(m Manifest)[]Query{
 if m.DataAsOf<=m.CoverageStart||m.CoverageStart<=0{return nil}
 return historicalDayQueriesLimit(m,int((m.DataAsOf-m.CoverageStart)/86400)+1)
}
func dailyWarmTargets(m Manifest,overview,ranking bool)[]warmTarget{
 out:=[]warmTarget{}
 for _,q:=range allHistoricalDayQueries(m){
  if overview{out=append(out,warmTarget{q,overviewHistoryShape})}
  if ranking{out=append(out,warmTarget{q,bundleWarmShape})}
 }
 return out
}
func warmError(e error)string{if errors.Is(e,errWarmCacheWrite){return "REDIS_CACHE_WRITE_FAILED"};return queryError(e)}
func(s *Server) fillWarmTarget(ctx context.Context,m Manifest,t warmTarget)(err error){
 ctx=withResourceTask(ctx,resourceWarm)
 finish,e:=s.warmGuard.begin(time.Now(),warmTargetLabel(t));if e!=nil{return e}
 completed:=false
 defer func(){finish(completed,time.Now())}()
 q:=adminCacheQuery(m,t.q,t.shape)
 var finishActive func()
 defer func(){if finishActive!=nil{finishActive()}}()
 err=s.cache.fillWarm(ctx,q,t.shape,func(work context.Context)(any,error){
  // fillWarm calls this only after a cache miss, with an admitted job.
  // Keep the marker until computation and the Redis write both finish.
  finishActive=s.warmControl.beginActiveWarm(work,s.cache.key(q,t.shape))
  switch t.shape{
  case overviewHistoryShape:return s.statisticsHistoryCached(work,m,t.q)
  case recentRateShape:return s.store.RecentRates(work,m,t.q)
  default:return s.store.RankingBundle(context.WithValue(work,rankWarmKey{},true),m,t.q,50)
  }
 })
 completed=err==nil;return err
}
func(c *dailyWarmControl) start(id string,targets []warmTarget,skipped int)bool{
 c.mu.Lock();defer c.mu.Unlock()
 if c.status.State=="running"||c.status.State=="waiting"||c.status.State=="paused"{return false}
 c.generation++;c.targets=targets;c.index=0;c.attempts=0
 now:=time.Now().Unix();c.status=dailyWarmStatus{ID:id,State:"waiting",Total:len(targets)+skipped,Done:skipped,Skipped:skipped,Started:now,Updated:now}
 if len(targets)==0{c.status.State="success"}
 c.saveLocked()
 return true
}
func(c *dailyWarmControl) action(id,action string)bool{
 c.mu.Lock();defer c.mu.Unlock()
 if id==""||id!=c.status.ID{return false}
 switch action{
 case "pause":if c.status.State!="running"&&c.status.State!="waiting"{return false};c.status.State="paused"
 case "resume":if c.status.State!="paused"{return false};c.status.State="waiting"
 case "stop":if c.status.State!="running"&&c.status.State!="waiting"&&c.status.State!="paused"{return false};c.status.State="canceled";c.targets=nil
 default:return false
 }
 c.generation++;if c.cancel!=nil{c.cancel();c.cancel=nil}
 c.status.Updated=time.Now().Unix();c.saveLocked();return true
}
func(s *Server) startDailyWarm(w http.ResponseWriter,r *http.Request){
 var body struct{Overview bool `json:"overview"`;Ranking bool `json:"ranking"`}
 if decode(w,r,&body)!=nil||!body.Overview&&!body.Ranking{fail(w,400,"INVALID_QUERY_JOB");return}
 m:=s.store.Current()
 if m.ID==""||m.Bulk!=nil||s.activationBlocked(){fail(w,409,"SYNC_BUSY");return}
 targets:=dailyWarmTargets(m,body.Overview,body.Ranking)
 // Existing keys need not consume one worker tick each. The worker still
 // checks the current fingerprint before generating each missing target.
 skipped:=0
 if len(targets)>0{
  ctx,cancel:=context.WithTimeout(r.Context(),5*time.Second);defer cancel()
  idx:=warmDayManifestIndex(m);pipe:=s.cache.client.Pipeline()
  checks:=make([]func()int64,len(targets))
  for i,t:=range targets{cmd:=pipe.Exists(ctx,s.cache.key(indexedWarmQuery(m,t,idx),t.shape));checks[i]=cmd.Val}
  if _,e:=pipe.Exec(ctx);e!=nil{fail(w,503,"REDIS_CACHE_WRITE_FAILED");return}
  if s.store.Current().ID!=m.ID{fail(w,409,"SNAPSHOT_CHANGED");return}
  missing:=make([]warmTarget,0,len(targets))
  for i,t:=range targets{if checks[i]()>0{skipped++}else{missing=append(missing,t)}}
  targets=missing
 }
 id:="daily-"+time.Now().UTC().Format("20060102T150405.000000000")
 if !s.warmControl.start(id,targets,skipped){fail(w,409,"DAILY_WARM_ACTIVE");return}
 s.jobs.mu.Lock();if s.jobs.warmCancel!=nil{s.jobs.warmCancel()};s.jobs.mu.Unlock()
 s.queueWarm(m)
 writeJSON(w,202,s.warmControl.view())
}
func(s *Server) controlDailyWarm(w http.ResponseWriter,r *http.Request){
 var body struct{ID string `json:"id"`;Action string `json:"action"`}
 if decode(w,r,&body)!=nil||!s.warmControl.action(body.ID,body.Action){fail(w,409,"DAILY_WARM_CHANGED");return}
 s.queueWarm(s.store.Current());writeJSON(w,200,s.warmControl.view())
}
func(s *Server) runDailyWarmStep(ctx context.Context,m Manifest)bool{
 c:=&s.warmControl
 c.mu.Lock()
 state:=c.status.State
 if state=="paused"{c.mu.Unlock();return true}
 if state!="waiting"&&state!="running"{c.mu.Unlock();return false}
 if c.index>=len(c.targets){c.mu.Unlock();return false}
 generation,index,t:=c.generation,c.index,c.targets[c.index]
 c.mu.Unlock()
 wait:=func(code string){c.mu.Lock();defer c.mu.Unlock();if c.generation==generation{changed:=c.status.State!="waiting"||c.status.Error!=code;c.status.State="waiting";c.status.Error=code;c.status.Updated=time.Now().Unix();if changed{c.saveLocked()}}}
 if reason:=s.warmBlockReason(m);reason!=""{wait(reason);return true}
 if t.q.Start<m.CoverageStart||t.q.End>m.DataAsOf{
  c.mu.Lock();if c.generation==generation{c.status.State="failed";c.status.Error="WINDOW_NOT_COVERED";c.targets=nil;c.saveLocked()};c.mu.Unlock();return true
 }
 t.q.SnapshotID=m.ID
 work,cancel:=context.WithTimeout(ctx,5*time.Minute)
 finish,ok:=s.jobs.beginWarm(work,cancel)
 if !ok{cancel();wait("WARM_DEFERRED");return true}
 defer finish();defer cancel()
 c.mu.Lock()
 if c.generation!=generation||c.index!=index{c.mu.Unlock();return true}
 c.cancel=cancel;c.status.State="running";c.status.Date=day(t.q.Start);c.status.Shape=t.shape;c.status.Error="";c.status.Updated=time.Now().Unix()
 c.saveLocked();c.mu.Unlock()
 var e error
 skipped:=false
 if reason:=s.warmBlockReason(m);reason!=""{wait(reason);e=context.Canceled}else{
  _,skipped,e=s.cache.getCached(work,adminCacheQuery(m,t.q,t.shape),t.shape)
  if e!=nil{e=errWarmCacheWrite}else if !skipped{e=s.fillWarmTarget(work,m,t)}
 }
 if e==nil{
  current:=s.store.Current()
  if current.ID!=m.ID&&s.cache.key(adminCacheQuery(current,t.q,t.shape),t.shape)!=s.cache.key(adminCacheQuery(m,t.q,t.shape),t.shape){wait("SNAPSHOT_CHANGED");return true}
 }
 c.mu.Lock();defer c.mu.Unlock()
 if c.generation!=generation||c.index!=index{return true}
 defer c.saveLocked()
 c.cancel=nil;c.status.Updated=time.Now().Unix()
 if errors.Is(work.Err(),context.Canceled)||errors.Is(e,context.Canceled){c.status.State="waiting";c.status.Error="WARM_PREEMPTED";return true}
 var guardErr warmResourceError;if errors.As(e,&guardErr){c.status.State="waiting";c.status.Error=string(guardErr);return true}
 if e!=nil{
  c.attempts++;c.status.Error=warmError(e)
  if c.attempts<3{c.status.State="waiting";return true}
  c.status.Failed++
 }else{
  if skipped{c.status.Skipped++}
  c.status.Done++
 }
 c.index++;c.attempts=0
 if c.index==len(c.targets){
  c.status.State="success";if c.status.Failed>0{c.status.State="failed"}
  c.targets=nil
 }else{c.status.State="waiting"}
 return true
}
