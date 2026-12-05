package mirror

import (
 "encoding/json"
 "os"
 "path/filepath"
 "runtime/debug"
 "strconv"
 "sync"
 "sync/atomic"
 "time"
)

const memoryRecoveryHistory = 24
const memoryRecoveryFile = "memory-recovery.json"

type memoryObservation struct{
 At int64 `json:"at"`
 Current *uint64 `json:"current_bytes,omitempty"`
 WorkingSet *uint64 `json:"working_set_bytes,omitempty"`
 Anonymous *uint64 `json:"anonymous_bytes,omitempty"`
 Limit *uint64 `json:"limit_bytes,omitempty"`
 Go goResourceMemory `json:"go"`
 Level int `json:"pressure_level"`
 Known bool `json:"pressure_known"`
}
func memoryObservationFrom(r ResourceSample)memoryObservation{
 used,limit,ratio:=workingSet(r)
 o:=memoryObservation{At:time.Now().UnixMilli(),WorkingSet:used,Limit:limit,Go:goResourceSample(),Level:memoryPressureLevel(r),Known:ratio!=nil||pressureAvg10(r.MemoryPressure,"full")!=nil}
 if n,e:=strconv.ParseUint(r.MemoryCurrent,10,64);e==nil{o.Current=&n}
 if n,ok:=counter(r.MemoryStat,"anon");ok{o.Anonymous=&n}
 return o
}
func observeMemory()memoryObservation{return memoryObservationFrom(resourceSample())}

type memoryRecoveryRecord struct{
 Lane string `json:"lane"`
 Task string `json:"task"`
 Trigger string `json:"trigger"`
 Started int64 `json:"started_at"`
 Finished int64 `json:"finished_at"`
 Before memoryObservation `json:"before"`
 AfterClose memoryObservation `json:"after_close"`
 After memoryObservation `json:"after"`
 Reclaimed bool `json:"forced_go_gc"`
 GCMillis int64 `json:"gc_ms"`
 CloseOK *bool `json:"close_ok,omitempty"`
}
type memoryRecoveryDisk struct{
 Recent []memoryRecoveryRecord `json:"recent"`
 GCCount uint64 `json:"gc_count"`
 LastGCAt int64 `json:"last_gc_at"`
}
type memoryRecovery struct{
 strategy resourceStrategy
 catchup catchupController
 path string
 waiters atomic.Int64
 gcMu sync.Mutex
 lastGC time.Time
 mu sync.Mutex
 lastPersist time.Time
 recent []memoryRecoveryRecord
 previous []memoryRecoveryRecord
 gcCount uint64
 lastGCAt int64
 storageError bool
}
func newMemoryRecovery(root string,strategy resourceStrategy)*memoryRecovery{
 r:=&memoryRecovery{strategy:strategy,path:filepath.Join(root,memoryRecoveryFile)}
 if st,e:=os.Lstat(r.path);e==nil&&st.Mode().IsRegular()&&st.Size()<=256*1024{
  if raw,e:=readSmallBackupFile(r.path,256*1024);e==nil{
   var prior memoryRecoveryDisk
   if json.Unmarshal(raw,&prior)==nil&&len(prior.Recent)<=memoryRecoveryHistory{r.previous=prior.Recent}
  }
 }
 return r
}

func memoryIncrease(before,after *uint64,n uint64)bool{return before!=nil&&after!=nil&&*after>*before&&*after-*before>=n}
func shouldRecover(strategy resourceStrategy,obs memoryObservation,heavy bool)bool{
 switch strategy{
 case strategyStable:return obs.Level>=1||heavy||obs.Go.ManagedBytes!=nil&&*obs.Go.ManagedBytes>=128*1024*1024
 case strategyBalanced:return obs.Level>=2
 default:return obs.Level>=3
 }
}
func(r *memoryRecovery) reclaim(obs memoryObservation,heavy bool)(memoryObservation,bool,int64){
 if !shouldRecover(r.strategy,obs,heavy)||!r.gcMu.TryLock(){return obs,false,0}
 defer r.gcMu.Unlock()
 cooldown:=30*time.Second
 switch r.strategy{case strategyStable:cooldown=15*time.Second;case strategyPerformance:cooldown=60*time.Second}
 if obs.Level>=3{cooldown=5*time.Second}
 if !r.lastGC.IsZero()&&time.Since(r.lastGC)<cooldown{return obs,false,0}
 began:=time.Now()
 // Go GC/scavenger only. No claim that this releases DuckDB/cgo memory.
 debug.FreeOSMemory()
 r.lastGC=time.Now()
 return observeMemory(),true,time.Since(began).Milliseconds()
}
func(r *memoryRecovery) record(v memoryRecoveryRecord){
 r.mu.Lock();defer r.mu.Unlock()
 if v.Reclaimed{r.gcCount++;r.lastGCAt=v.Finished}
 r.recent=append(r.recent,v)
 if len(r.recent)>memoryRecoveryHistory{r.recent=append([]memoryRecoveryRecord(nil),r.recent[len(r.recent)-memoryRecoveryHistory:]...)}
 // Bounded process-local samples and durable periodic/high-pressure evidence.
 now:=time.Now()
 if r.lastPersist.IsZero()||now.Sub(r.lastPersist)>=15*time.Second&&(v.Reclaimed||v.AfterClose.Level>=1||now.Sub(r.lastPersist)>=60*time.Second){
  r.storageError=durableJSON(r.path,memoryRecoveryDisk{Recent:r.recent,GCCount:r.gcCount,LastGCAt:r.lastGCAt})!=nil
  r.lastPersist=now
 }
}
func(r *memoryRecovery) finish(lane,task string,start time.Time,before,afterClose memoryObservation,closeOK *bool){
 if r==nil{return}
 heavy:=time.Since(start)>=3*time.Second||memoryIncrease(before.Anonymous,afterClose.Anonymous,64*1024*1024)
 after,did,ms:=r.reclaim(afterClose,heavy)
 r.record(memoryRecoveryRecord{Lane:lane,Task:task,Trigger:"task_finished",Started:start.UnixMilli(),Finished:time.Now().UnixMilli(),Before:before,AfterClose:afterClose,After:after,Reclaimed:did,GCMillis:ms,CloseOK:closeOK})
}
func(r *memoryRecovery) tryRecover(trigger,lane,task string,obs memoryObservation,heavy bool){
 if r==nil{return}
 after,did,ms:=r.reclaim(obs,heavy)
 if !did{return}
 r.record(memoryRecoveryRecord{Lane:lane,Task:task,Trigger:trigger,Started:obs.At,Finished:time.Now().UnixMilli(),Before:obs,AfterClose:obs,After:after,Reclaimed:did,GCMillis:ms})
}
func(r *memoryRecovery) view()any{
 if r==nil{return nil}
 r.mu.Lock();defer r.mu.Unlock()
 return map[string]any{"strategy":r.strategy,"shared_engine_slot":r.strategy==strategyStable,"waiting":r.waiters.Load(),"gc_count":r.gcCount,"last_gc_at":r.lastGCAt,"storage_error":r.storageError,"recent":append([]memoryRecoveryRecord{},r.recent...),"previous":append([]memoryRecoveryRecord{},r.previous...)}
}

// Idle recovery competes for the same slot without passing queued work.
func(s *Store) tryIdleRecovery(sample ResourceSample){
 if !s.stableResources()||memoryPressureLevel(sample)<1||s.waiterCount()!=0{return}
 if !s.tryAcquireIdle(){return}
 defer s.release()
 if s.waiterCount()!=0{return}
 s.recovery.tryRecover("idle_pressure",s.resourceLane,"idle",observeMemory(),false)
}

// Report the next ordinary read's pressure-adjusted budget, not a promise
// that this much RSS is available or that a queued query has been admitted.
func(s *Store) memoryRecoveryStatus()any{
 if s.recovery==nil{return nil}
 view:=s.recovery.view().(map[string]any)
 budget,e:=strategyReadBudget(s.recovery.strategy,s.Budget(),resourceSample())
 view["admission_blocked"]=e!=nil
 if e==nil{view["next_admin_read_budget"]=budget}
 if s.governor!=nil{view["governor"]=s.governor.view(resourceSample())}
 return view
}
