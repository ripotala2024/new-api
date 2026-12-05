package mirror

import (
 "context"
 "errors"
 "os"
 "runtime/debug"
 "time"
)

type resourceStrategy string
const (
 strategyStable resourceStrategy = "stable"
 strategyBalanced resourceStrategy = "balanced"
 strategyPerformance resourceStrategy = "performance"
)
const resourceStrategyKey = "ANALYTICS_RESOURCE_STRATEGY"
var errResourcePressure = warmResourceError("RESOURCE_MEMORY_PRESSURE")

func parseResourceStrategy(v string)(resourceStrategy,error){
 switch resourceStrategy(v){
 case "",strategyStable:return strategyStable,nil
 case strategyBalanced:return strategyBalanced,nil
 case strategyPerformance:return strategyPerformance,nil
 default:return "",errors.New("invalid "+resourceStrategyKey)
 }
}
func(s *Store) stableResources()bool{return s.recovery!=nil&&s.recovery.strategy==strategyStable}

func configureResourceStrategy(strategy resourceStrategy){
 // The image's existing 160MiB GOMEMLIMIT is intentionally retained.
 // Respect explicitly configured GOGC.
 if strategy==strategyStable&&os.Getenv("GOGC")==""{debug.SetGCPercent(50)}
}

func strategyReadBudget(strategy resourceStrategy,b EngineBudget,r ResourceSample)(EngineBudget,error){
 level:=memoryPressureLevel(r)
 if strategy==strategyStable{
  if level>=2{return b,errResourcePressure}
  b.MemoryMB=min(b.MemoryMB,256)
  if level>=1{b.MemoryMB=min(b.MemoryMB,192)}
  b.Threads=1
  return b,nil
 }
 if strategy==strategyPerformance{
  if level>=4{return b,errResourcePressure}
  switch level{case 1:b.MemoryMB=min(b.MemoryMB,320);case 2:b.MemoryMB=min(b.MemoryMB,256);case 3:b.MemoryMB=min(b.MemoryMB,192)}
  return b,nil
 }
 return managedReadBudget(b,r)
}

// Call with the heavy engine gate already held. Only a bounded wait is
// permitted; a full anonymous working set might not be reclaimable.
func(s *Store) awaitResourceAdmission(ctx context.Context)(ResourceSample,error){
 sample:=resourceSample()
 if !s.stableResources(){return sample,ctx.Err()}
 s.recovery.catchup.observe(time.Now(),sample)
 if memoryPressureLevel(sample)<2{return sample,ctx.Err()}
 s.recovery.tryRecover("admission",s.resourceLane,"waiting",memoryObservationFrom(sample),true)
 deadline:=time.NewTimer(5*time.Second);defer deadline.Stop()
 ticker:=time.NewTicker(250*time.Millisecond);defer ticker.Stop()
 for {
  sample=resourceSample()
  s.recovery.catchup.observe(time.Now(),sample)
  if memoryPressureLevel(sample)<2{return sample,ctx.Err()}
  select{
  case <-ctx.Done():return sample,ctx.Err()
  case <-deadline.C:return sample,errResourcePressure
  case <-ticker.C:
  }
 }
}

// Immutable gate wiring before any worker/HTTP handler starts.
func configureResourceStores(main,customer *Store,r *memoryRecovery){
 main.resourceManaged=true;main.recovery=r;main.resourceLane="admin"
 main.governor=newResourceGovernor()
 if customer!=nil{
  customer.resourceManaged=true;customer.recovery=r;customer.resourceLane="customer";customer.governor=main.governor
  if r.strategy==strategyStable{customer.gate=main.gate}
 }
}
func(s *Store) waiterCount()int64{
 if s.stableResources(){return s.recovery.waiters.Load()}
 return s.waiting.Load()
}
func(s *Store) cancelReadForPressure(){
 s.engineMu.Lock();cancel:=s.readCancel;s.engineMu.Unlock()
 if cancel!=nil{cancel(errResourcePressure)}
}

// Stop starting additional expensive write stages when the previous stage
// has driven the working set into critical pressure. No asynchronous
// cancellation of a writer: CURRENT publication is never interrupted here.
func(s *Store) checkWritePressure(ctx context.Context)error{
 if e:=ctx.Err();e!=nil{return e}
 if s.stableResources()&&memoryPressureLevel(resourceSample())>=3{return errResourcePressure}
 return nil
}
