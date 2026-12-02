package mirror

import (
 "context"
 "encoding/json"
 "os"
 "path/filepath"
 "strconv"
 "strings"
 "sync"
 "time"
)

// Resource pressure diagnostics and preemption for cache warming. Engine
// admission uses a fresh cgroup sample in resource_policy.go; neither is an
// assertion that cgroup working set equals DuckDB RSS.
type warmResourceError string
func(e warmResourceError)Error()string{return string(e)}

type warmGuardRecord struct {
 State string `json:"state"`
 Reason string `json:"reason,omitempty"`
 Sample ResourceSample `json:"sample"`
 UpdatedAt int64 `json:"updated_at"`
 WorkingSet *uint64 `json:"working_set_bytes,omitempty"`
 MemoryLimit *uint64 `json:"memory_limit_bytes,omitempty"`
 MemoryRatio *float64 `json:"memory_ratio,omitempty"`
 CPUSome *float64 `json:"cpu_some_avg10,omitempty"`
 IOFull *float64 `json:"io_full_avg10,omitempty"`
 MemoryFull *float64 `json:"memory_full_avg10,omitempty"`
 Target string `json:"target,omitempty"`
 Activity string `json:"activity,omitempty"`
 Active bool `json:"warm_active"`
 Outcome string `json:"outcome,omitempty"`
 Interruptions int `json:"consecutive_interruptions"`
 CooldownUntil int64 `json:"cooldown_until,omitempty"`
 NextWarmAt int64 `json:"next_warm_at,omitempty"`
 StorageError string `json:"storage_error,omitempty"`
 MemoryLevel int `json:"memory_level"`
 GoMemory goResourceMemory `json:"go_memory"`
}
type warmGuardDisk struct{
 Current warmGuardRecord `json:"current"`
 Previous *warmGuardRecord `json:"previous,omitempty"`
 TargetCooldowns map[string]int64 `json:"target_cooldowns,omitempty"`
}
type warmResourceGuard struct{
 mu sync.Mutex
 path string
 started,lastWrite time.Time
 current warmGuardRecord
 previous *warmGuardRecord
 recoverySamples int
 strategy resourceStrategy
 targetCooldowns map[string]int64
}
func newWarmResourceGuard(root string,now time.Time)*warmResourceGuard{
 g:=&warmResourceGuard{path:filepath.Join(root,"warm-resource.json"),started:now,current:warmGuardRecord{State:"unknown",UpdatedAt:now.Unix()},targetCooldowns:map[string]int64{}}
 if b,e:=os.ReadFile(g.path);e==nil&&len(b)<=256*1024{
  var prior warmGuardDisk
  if json.Unmarshal(b,&prior)==nil{
   g.previous=&prior.Current
   for target,until:=range prior.TargetCooldowns{if len(target)<=256&&until>now.Unix()&&until<=now.Add(24*time.Hour).Unix()&&len(g.targetCooldowns)<64{g.targetCooldowns[target]=until}}
   if !prior.Current.Active&&prior.Previous!=nil&&prior.Current.CooldownUntil>now.Unix(){g.previous=prior.Previous}
   g.current.Interruptions=max(0,min(6,prior.Current.Interruptions))
   g.current.CooldownUntil=prior.Current.CooldownUntil
   if prior.Current.Active{
    g.current.Interruptions=min(6,g.current.Interruptions+1)
    cooldown:=min(30*time.Minute,5*time.Minute*time.Duration(1<<(g.current.Interruptions-1)))
    g.current.CooldownUntil=now.Add(cooldown).Unix()
    if prior.Current.Target!=""{g.targetCooldowns[prior.Current.Target]=now.Add(time.Hour).Unix()}
   }else if prior.Current.State=="critical"{
    g.current.CooldownUntil=max(g.current.CooldownUntil,now.Add(2*time.Minute).Unix())
   }
  }
 }
 return g
}
func counter(raw,key string)(uint64,bool){
 for _,line:=range strings.Split(raw,"\n"){
  p:=strings.Fields(line);if len(p)==2&&p[0]==key{n,e:=strconv.ParseUint(p[1],10,64);return n,e==nil}
 }
 return 0,false
}
func pressureAvg10(raw,kind string)*float64{
 for _,line:=range strings.Split(raw,"\n"){
  p:=strings.Fields(line);if len(p)==0||p[0]!=kind{continue}
  for _,v:=range p[1:]{if a,ok:=strings.CutPrefix(v,"avg10=");ok{f,e:=strconv.ParseFloat(a,64);if e==nil&&f>=0&&f<=100{return &f}}}
 }
 return nil
}
func above(v *float64,n float64)bool{return v!=nil&&*v>=n}
func workingSet(r ResourceSample)(used,limit *uint64,ratio *float64){
 n,e:=strconv.ParseUint(r.MemoryCurrent,10,64);m,me:=strconv.ParseUint(r.MemoryMax,10,64)
 if e!=nil||me!=nil||m==0{return nil,nil,nil}
 if inactive,ok:=counter(r.MemoryStat,"inactive_file");ok{n-=min(n,inactive)}
 p:=float64(n)/float64(m);return &n,&m,&p
}
func memoryEventIncreased(old,now ResourceSample,key string)bool{
 a,ok:=counter(old.MemoryEvents,key);b,bok:=counter(now.MemoryEvents,key);return ok&&bok&&b>a
}
func(g *warmResourceGuard) blockReasonLocked(now time.Time)string{
 if g.current.StorageError!=""{return "WARM_GUARD_STORAGE_ERROR"}
 if now.Unix()<g.current.CooldownUntil{return "WARM_RESTART_COOLDOWN"}
 if now.Before(g.started.Add(20*time.Second)){return "WARM_STARTUP_DELAY"}
 if g.current.State=="critical"||g.current.State=="blocked"{return "WARM_RESOURCE_PRESSURE"}
 if g.current.State=="tight"&&now.Unix()<g.current.NextWarmAt{return "WARM_RESOURCE_THROTTLED"}
 return ""
}
func(g *warmResourceGuard) blockReason(now time.Time)string{
 if g==nil{return ""}
 g.mu.Lock();defer g.mu.Unlock();return g.blockReasonLocked(now)
}
func(g *warmResourceGuard) targetCooling(now time.Time,target string)bool{
 if g==nil{return false}
 g.mu.Lock();defer g.mu.Unlock()
 return g.targetCooldowns[target]>now.Unix()
}
func(g *warmResourceGuard) historicalAllowed()bool{
 if g==nil{return true}
 g.mu.Lock();defer g.mu.Unlock()
 return g.current.State=="normal"||(g.strategy!=strategyStable&&g.current.State=="unknown")
}
func(g *warmResourceGuard)view()any{
 if g==nil{return nil}
 g.mu.Lock();defer g.mu.Unlock()
 targets:=map[string]int64{}
 for k,v:=range g.targetCooldowns{if v>time.Now().Unix(){targets[k]=v}}
 return map[string]any{"current":g.current,"previous":g.previous,"blocked_reason":g.blockReasonLocked(time.Now()),"target_cooldowns":targets}
}
func(g *warmResourceGuard)saveLocked(now time.Time)error{
 // Do not turn a diagnostic disk error into a process startup failure.
 // Fail closed for further warming until the checkpoint can be written.
 g.current.StorageError=""
 for k,v:=range g.targetCooldowns{if v<=now.Unix(){delete(g.targetCooldowns,k)}}
 for len(g.targetCooldowns)>64{
  oldest:="";var expiry int64
  for k,v:=range g.targetCooldowns{if oldest==""||v<expiry{oldest,expiry=k,v}}
  delete(g.targetCooldowns,oldest)
 }
 e:=durableJSON(g.path,warmGuardDisk{Current:g.current,Previous:g.previous,TargetCooldowns:g.targetCooldowns})
 g.lastWrite=now
 if e!=nil{g.current.StorageError="WARM_GUARD_STORAGE_ERROR"}
 return e
}
func(g *warmResourceGuard)observe(now time.Time,r ResourceSample,activity string)bool{
 g.mu.Lock();defer g.mu.Unlock()
 oldState,oldReason,oldActivity:=g.current.State,g.current.Reason,g.current.Activity
 level:=memoryPressureLevel(r)
 used,limit,ratio:=workingSet(r)
 cpu,ioFull,memFull:=pressureAvg10(r.CPUPressure,"some"),pressureAvg10(r.IOPressure,"full"),pressureAvg10(r.MemoryPressure,"full")
 state,reason:="normal",""
 if ratio==nil&&cpu==nil&&ioFull==nil&&memFull==nil{state="unknown"}
 switch{
 case memoryEventIncreased(g.current.Sample,r,"oom")||memoryEventIncreased(g.current.Sample,r,"oom_kill"):state,reason="critical","memory_event"
 case level>=3||level>=2&&memoryEventIncreased(g.current.Sample,r,"max"):state,reason="critical","memory"
 case g.strategy==strategyStable&&level>=1:state,reason="blocked","memory"
 case level>=2:state,reason="blocked","memory"
 case above(ioFull,20):state,reason="blocked","io"
 case level>=1||g.strategy==strategyStable&&above(ratio,.50)||above(cpu,50)||above(ioFull,5):state,reason="tight","resource_pressure"
 }
 if (oldState=="blocked"||oldState=="critical")&&state!="critical"&&state!="blocked"{
  // Hysteresis: five two-second healthy samples; no immediate re-entry
  // into the failing target after canceling an expensive warm.
  threshold,samples:=.60,5
  if g.strategy==strategyStable{threshold,samples=.50,10}
  healthy:=state=="normal"&&(ratio==nil||*ratio<threshold)
  if healthy{g.recoverySamples++}else{g.recoverySamples=0}
  if g.recoverySamples<samples{state,reason=oldState,oldReason}else{g.recoverySamples=0}
 }else{g.recoverySamples=0}
 g.current.State,g.current.Reason,g.current.Activity=state,reason,activity
 g.current.Sample,g.current.UpdatedAt=r,now.Unix()
 g.current.MemoryLevel,g.current.GoMemory=level,goResourceSample()
 g.current.WorkingSet,g.current.MemoryLimit,g.current.MemoryRatio=used,limit,ratio
 g.current.CPUSome,g.current.IOFull,g.current.MemoryFull=cpu,ioFull,memFull
 if state!=oldState||reason!=oldReason||activity!=oldActivity||now.Sub(g.lastWrite)>=15*time.Second{_ = g.saveLocked(now)}
 return state=="critical"&&g.current.Active
}
func(g *warmResourceGuard)begin(now time.Time,target string)(func(bool,time.Time),error){
 if g==nil{return func(bool,time.Time){},nil}
 g.mu.Lock();defer g.mu.Unlock()
 if reason:=g.blockReasonLocked(now);reason!=""{return nil,warmResourceError(reason)}
 if g.targetCooldowns[target]>now.Unix(){return nil,warmResourceError("WARM_TARGET_COOLDOWN")}
 if g.current.Active{return nil,warmResourceError("WARM_DEFERRED")}
 g.current.Active=true;g.current.Target=target;g.current.Outcome="running";g.current.UpdatedAt=now.Unix()
 // Commit the in-flight marker BEFORE the expensive operation. If the
 // process vanishes, the next startup can defer the same class of work.
 if e:=g.saveLocked(now);e!=nil{
  g.current.Active=false;return nil,warmResourceError("WARM_GUARD_STORAGE_ERROR")
 }
 return func(ok bool,ended time.Time){
  g.mu.Lock();defer g.mu.Unlock()
  g.current.Active=false;g.current.UpdatedAt=ended.Unix()
  if ok{g.current.Outcome="success";g.current.Interruptions=0;g.current.CooldownUntil=0;delete(g.targetCooldowns,target)}else{
   g.current.Outcome="interrupted_or_failed"
   if g.current.State=="critical"{g.targetCooldowns[target]=ended.Add(10*time.Minute).Unix()}
  }
  if g.current.State=="tight"{g.current.NextWarmAt=ended.Add(30*time.Second).Unix()}
  _=g.saveLocked(ended)
 },nil
}
func(s *Server)runWarmGuard(ctx context.Context){
 interval:=2*time.Second;if s.store.stableResources(){interval=time.Second}
 ticker:=time.NewTicker(interval);defer ticker.Stop()
 for{
  s.syncer.mu.Lock();running,bulk:=s.syncer.status.Running,s.syncer.status.Bulk;s.syncer.mu.Unlock()
  s.store.engineMu.Lock();engine:=s.store.engine.ActiveJob;s.store.engineMu.Unlock()
  activity:="idle"
  if running{activity="sync";if bulk.State=="running"||bulk.State=="stopping"{activity="bulk/"+bulk.Phase+"/"+bulk.Kind}}else if engine!=""{activity="duckdb/"+engine}
  if s.selfStore!=nil{
    s.selfStore.engineMu.Lock();customer:=s.selfStore.engine.ActiveJob;s.selfStore.engineMu.Unlock()
    if customer!=""{activity+=" + customer/"+customer}
   }
   sample:=resourceSample()
   if s.store.stableResources(){s.store.recovery.catchup.observe(time.Now(),sample)}
   if s.warmGuard.observe(time.Now(),sample,activity){s.jobs.stopWarm()}
   if s.store.stableResources()&&memoryPressureLevel(sample)>=3{
    s.store.cancelReadForPressure()
    if s.selfStore!=nil{s.selfStore.cancelReadForPressure()}
   }
   s.store.tryIdleRecovery(sample)
  select{case <-ctx.Done():return;case <-ticker.C:}
 }
}

// Keep the resource guard error explicit and safe for query error reporting.
var _ error=warmResourceError("")
