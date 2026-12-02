package mirror

import (
 "context"
 "errors"
 "sync"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/limits"
)

// An in-process lease, never persisted or used to override operator intent.
// A new process/job must earn the boost again.
type CatchupTuning struct {
 Scope string `json:"scope"`
 Stage string `json:"stage"`
 LagSeconds int64 `json:"lag_seconds"`
 Tier int `json:"tier"`
 RequestedRows int `json:"requested_rows"`
 BatchRows int `json:"batch_rows"`
 MemoryMB int `json:"memory_mb"`
 Admitted bool `json:"admitted"`
 Reason string `json:"reason"`
 UpdatedAt int64 `json:"updated_at"`
 epoch uint64
 key string
}
type catchupController struct {
 mu sync.Mutex
 key string
 tier,good int
 epoch uint64
 healthySince,lastSample,lastGood time.Time
 anchorValid bool
 anchorAnon,anchorWorking uint64
 last ResourceSample
}
const catchupHealthyWindow=10*time.Second
const catchupHealthyBatches=2
const catchupGrowthAllowance=32*1024*1024

func catchupLag(m Manifest,now int64)int64{
 if m.ID==""||m.DataAsOf<=0{return 0}
 return max(int64(0),now-m.DataAsOf)
}
func catchupLagTier(lag int64)int{
 if lag>=6*3600{return 2}
 if lag>=3600{return 1}
 return 0
}
func catchupHealth(r ResourceSample)(ratio *float64,known,healthy bool){
 _,_,ratio=workingSet(r)
 _,anonKnown:=counter(r.MemoryStat,"anon")
 psi:=pressureAvg10(r.MemoryPressure,"full")
 known=ratio!=nil&&anonKnown&&psi!=nil
 // No boost on missing finite limit, anonymous accounting, or memory PSI.
 return ratio,known,known&&*ratio<.40&&*psi<1
}
func(c *catchupController) resetLocked(){
 c.tier,c.good=0,0;c.epoch++;c.healthySince=time.Time{};c.lastGood=time.Time{};c.anchorValid=false
}
func(c *catchupController) reset(){c.mu.Lock();defer c.mu.Unlock();c.key="";c.resetLocked()}
func(c *catchupController) observeLocked(now time.Time,r ResourceSample){
 ratio,known,healthy:=catchupHealth(r)
 events:=memoryEventIncreased(c.last,r,"oom")||memoryEventIncreased(c.last,r,"oom_kill")||memoryEventIncreased(c.last,r,"max")
 c.last=r
 if events||!known||*ratio>=.50||memoryPressureLevel(r)>=1||above(pressureAvg10(r.MemoryPressure,"full"),1){
  c.resetLocked()
 }else if !healthy{
  c.healthySince=time.Time{};c.good=0;c.lastGood=time.Time{};c.anchorValid=false
 }
 if healthy&&!events{
  if c.healthySince.IsZero()||now.Sub(c.lastSample)>3*time.Second||now.Before(c.lastSample){
   // A sampling gap cannot demonstrate continuous headroom.
   c.resetLocked();c.healthySince=now
  }
 }
 c.lastSample=now
}
func(c *catchupController) observe(now time.Time,r ResourceSample){c.mu.Lock();defer c.mu.Unlock();c.observeLocked(now,r)}

func(c *catchupController) plan(now time.Time,key,scope,stage string,lag int64,requested int,b EngineBudget,r ResourceSample)CatchupTuning{
 c.mu.Lock();defer c.mu.Unlock()
 if c.key!=key{c.key=key;c.resetLocked()}
 c.observeLocked(now,r)
 target:=catchupLagTier(lag)
 if c.tier>target{c.tier=target;c.good=0;c.epoch++}
 ratio,known,healthy:=catchupHealth(r)
 p:=CatchupTuning{Scope:scope,Stage:stage,LagSeconds:lag,RequestedRows:requested,MemoryMB:min(b.MemoryMB,256),Reason:"baseline",UpdatedAt:now.Unix(),key:key}
 rows:=500
 if target>0||scope=="quick"{rows=1000}
 switch{
 case memoryPressureLevel(r)>=2:
  c.resetLocked();rows=0;p.MemoryMB=0;p.Reason="pressure_wait"
 case memoryPressureLevel(r)>=1:
  c.resetLocked();rows=500;p.MemoryMB=min(b.MemoryMB,192);p.Reason="pressure_downshift"
 case !known:
  c.resetLocked();rows=500;p.Reason="metrics_unknown"
 case target==0:
  c.resetLocked();p.Reason="caught_up"
 case *ratio>=.50||above(pressureAvg10(r.MemoryPressure,"full"),1):
  c.resetLocked();rows=1000;p.Reason="headroom_limited"
 default:
  if !c.lastGood.IsZero()&&now.Sub(c.lastGood)>2*time.Minute{c.resetLocked()}
  if c.tier<target&&healthy&&!c.healthySince.IsZero()&&now.Sub(c.healthySince)>=catchupHealthyWindow&&c.good>=catchupHealthyBatches{
   c.tier++;c.good=0;c.epoch++;p.Reason="step_up"
  }else if c.tier==0{p.Reason="learning"}
  if c.tier>0{
   if p.Reason!="step_up"{p.Reason="boost"}
   p.MemoryMB=min(b.MemoryMB,288)
   if target==2{rows=1500}
   if c.tier==2{p.MemoryMB=min(b.MemoryMB,320);rows=3000}
  }
 }
 p.Tier=c.tier;p.epoch=c.epoch;p.BatchRows=min(requested,rows)
 return p
}

// Recheck the lease after source buffering and before opening DuckDB.
// A transient pressure excursion invalidates previously issued boosts.
func(c *catchupController) admit(now time.Time,p CatchupTuning,b EngineBudget,r ResourceSample)(EngineBudget,error){
 c.mu.Lock();defer c.mu.Unlock()
 c.observeLocked(now,r)
 if memoryPressureLevel(r)>=2||p.MemoryMB<=0{return b,errResourcePressure}
 b.MemoryMB=min(b.MemoryMB,p.MemoryMB);b.Threads=1
 if p.epoch!=c.epoch||p.key!=c.key||c.tier<p.Tier{b.MemoryMB=min(b.MemoryMB,256)}
 ratio,known,_:=catchupHealth(r)
 if !known||*ratio>=.50||above(pressureAvg10(r.MemoryPressure,"full"),1){b.MemoryMB=min(b.MemoryMB,256)}
 if memoryPressureLevel(r)>=1{b.MemoryMB=min(b.MemoryMB,192)}
 return b,nil
}
// Ordinary sync may collect several PG pages before one publication. Recheck
// the same lease before each page, only reducing (never enlarging) its cap.
func(c *catchupController) restrictRows(now time.Time,p CatchupTuning,rows int,r ResourceSample)(int,error){
 c.mu.Lock();defer c.mu.Unlock()
 c.observeLocked(now,r)
 level:=memoryPressureLevel(r)
 if level>=2{return 0,errResourcePressure}
 ratio,known,_:=catchupHealth(r)
 if !known||level>=1{return min(rows,500),nil}
 if p.epoch!=c.epoch||p.key!=c.key||c.tier<p.Tier||*ratio>=.50||above(pressureAvg10(r.MemoryPressure,"full"),1){return min(rows,1000),nil}
 return rows,nil
}
func(c *catchupController) result(now time.Time,p CatchupTuning,ok bool,before,after memoryObservation){
 c.mu.Lock();defer c.mu.Unlock()
 if p.key!=c.key||p.epoch!=c.epoch{return}
 // Require actual successful close and a bounded post-task working set AND
 // anonymous baseline. Accepted allocation settings alone prove nothing.
 healthy:=func(v memoryObservation)bool{return v.Known&&v.WorkingSet!=nil&&v.Limit!=nil&&*v.Limit>0&&v.Anonymous!=nil&&float64(*v.WorkingSet)/float64(*v.Limit)<.40&&v.Level==0}
 if !ok||!healthy(before)||!healthy(after)||memoryIncrease(before.Anonymous,after.Anonymous,catchupGrowthAllowance)||memoryIncrease(before.WorkingSet,after.WorkingSet,catchupGrowthAllowance){
  c.resetLocked();return
 }
 // Bound cumulative drift as well as a single task's retained memory.
 if !c.anchorValid{c.anchorAnon=*before.Anonymous;c.anchorWorking=*before.WorkingSet;c.anchorValid=true}
 if memoryIncrease(&c.anchorAnon,after.Anonymous,catchupGrowthAllowance)||memoryIncrease(&c.anchorWorking,after.WorkingSet,catchupGrowthAllowance){c.resetLocked();return}
 c.anchorAnon=min(c.anchorAnon,*after.Anonymous);c.anchorWorking=min(c.anchorWorking,*after.WorkingSet)
 c.good=min(c.good+1,catchupHealthyBatches);c.lastGood=now
}

func(s *Syncer) setCatchupTuning(p CatchupTuning){
 s.mu.Lock();defer s.mu.Unlock()
 copy:=p;s.status.CatchupTuning=&copy
}
func(s *Syncer) planCatchup(key,scope,stage string,lag int64,rows int,b EngineBudget,sample ResourceSample)(CatchupTuning,memoryObservation){
 ceiling,_:=s.Store.budgetCeiling(sample)
 b.MemoryMB=min(b.MemoryMB,s.Store.Budget().MemoryMB,ceiling,320)
 p:=s.Store.recovery.catchup.plan(time.Now(),key,scope,stage,lag,rows,b,sample)
 s.setCatchupTuning(p)
 return p,memoryObservationFrom(sample)
}
func(s *Syncer) tuneApply(opt applyOptions,p CatchupTuning)applyOptions{
 opt.Budget.MemoryMB=min(opt.Budget.MemoryMB,p.MemoryMB)
 opt.Budget.Threads=1
 opt.AdaptiveCatchup=&p
 opt.OnAdmitted=func(b EngineBudget){
  actual:=p
  if b.MemoryMB<p.MemoryMB{actual.Reason="pressure_downshift";actual.Tier=0}
  actual.MemoryMB=b.MemoryMB;actual.Admitted=true;actual.UpdatedAt=time.Now().Unix()
  s.setCatchupTuning(actual)
 }
 return opt
}
func(s *Syncer) finishCatchup(p CatchupTuning,before memoryObservation,err error){
 r:=s.Store.recovery
 r.mu.Lock()
 var last memoryRecoveryRecord
 if len(r.recent)>0{last=r.recent[len(r.recent)-1]}
 r.mu.Unlock()
 ok:=err==nil&&last.Lane=="admin"&&last.Task=="write"&&last.Trigger=="task_finished"&&last.Started>=before.At&&last.CloseOK!=nil&&*last.CloseOK
 r.catchup.result(time.Now(),p,ok,before,last.After)
 if err!=nil{
  s.mu.Lock()
  if current:=s.status.CatchupTuning;current!=nil&&current.key==p.key{
   copy:=*current;copy.Tier=0;copy.Reason="batch_failed"
   if errors.Is(err,errResourcePressure){copy.Reason="pressure_wait"}
   copy.UpdatedAt=time.Now().Unix();s.status.CatchupTuning=&copy
  }
  s.mu.Unlock()
 }
}

// Manual quick catch-up keeps its durable checkpoint and authorization.
// Only the per-stage budget is temporary.
func(s *Syncer) applyCatchupStage(ctx context.Context,cp *BulkCheckpoint,lag int64,stage string,batches map[string][]Row,progress map[string]Progress,asOf int64,pacer *limits.Limiter,coverage *int64,opt applyOptions)(m Manifest,err error){
 if !cp.Catchup||!s.Store.stableResources(){return s.Store.applyWithCoverage(ctx,batches,progress,asOf,pacer,coverage,opt)}
 if err=s.Store.acquire(ctx);err!=nil{return s.Store.Current(),err};defer s.Store.release()
 sample,e:=s.Store.awaitResourceAdmission(ctx)
 p,before:=s.planCatchup("quick:"+cp.ID,"quick",stage,lag,0,opt.Budget,sample)
 if e!=nil{return s.Store.Current(),e}
 defer func(){s.finishCatchup(p,before,err)}()
 return s.Store.applyWithCoverageHeld(ctx,batches,progress,asOf,pacer,coverage,s.tuneApply(opt,p))
}
func(s *Server) autoCatchupLag(m Manifest)int64{
 if s.store==nil||!s.store.stableResources()||s.syncer==nil||s.syncer.Status().Paused{return 0}
 return catchupLag(m,time.Now().Unix())
}
