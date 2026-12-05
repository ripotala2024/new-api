package mirror

import (
 "errors"
 "fmt"
 "strconv"
 "strings"

 "github.com/QuantumNous/new-api/analytics-site/internal/config"
)

// MB is decimal, matching DuckDB SET memory_limit. cgroup values are bytes.
// Runtime limits are a conservative admission guard, not total RSS guarantees.
type EngineBudget struct{
 MemoryMB int `json:"memory_mb"`
 Threads int `json:"threads"`
 SpillMB int `json:"spill_mb"`
}
func configBudget(c config.Config)EngineBudget{c=c.WithDefaults();return EngineBudget{c.DuckDBMemoryMB,c.Threads,c.DuckDBSpillMB}}
func(s *Store) Budget()EngineBudget{
 s.budgetMu.RLock();b:=s.budget;s.budgetMu.RUnlock()
 if s.resourceManaged {
  ceiling,threads:=ordinaryBudgetCeiling(resourceSample(),s.reservedMemoryMB)
  b.MemoryMB=min(b.MemoryMB,ceiling);b.Threads=min(b.Threads,threads)
 }else if s.reservedMemoryMB>0{
  ceiling,_:=s.budgetCeiling(resourceSample());b.MemoryMB=min(b.MemoryMB,ceiling)
 }
 return b
}
func(s *Store) setBudget(b EngineBudget){s.budgetMu.Lock();s.budget=b;s.budgetMu.Unlock()}
func(s *Store) setActiveBudget(b EngineBudget){s.engineMu.Lock();s.engine.ActiveBudget=b;s.engineMu.Unlock()}
func budgetCeiling(r ResourceSample)(memory,threads int){
 memory,threads=512,1
 if v,e:=strconv.ParseUint(r.MemoryMax,10,64);e==nil&&v>0{
  n:=v/2/1000000;if n>config.MaxDuckDBMemoryMB{n=config.MaxDuckDBMemoryMB};memory=int(n)
 }
 p:=strings.Fields(r.CPU)
 if len(p)==2{a,e:=strconv.ParseUint(p[0],10,64);b,f:=strconv.ParseUint(p[1],10,64);if e==nil&&f==nil&&b>0{n:=a/b;if n<1{n=1};if n>16{n=16};threads=int(n)}}
 return
}
// Ordinary settings retain the original 512 MB cap on small or unknown
// containers; larger bounded containers use the aggregate half-memory ceiling.
func ordinaryBudgetCeiling(r ResourceSample,customerMB int)(memory,threads int){
 memory,threads=budgetCeiling(r)
 memory-=customerMB
 if memoryHardLimit(r)<=1<<30{memory=min(memory,512)}
 return memory,min(threads,4)
}
func validateOrdinaryBudget(b EngineBudget,r ResourceSample)error{
 if e:=validateEngineBudget(b,r);e!=nil{return e}
 memory,threads:=ordinaryBudgetCeiling(r,0)
 if b.MemoryMB>memory||b.Threads>threads{
  return fmt.Errorf("%w: ordinary memory 128..%d MB, threads 1..%d",errEngineBudget,memory,threads)
 }
 return nil
}
var errEngineBudget=errors.New("invalid or unsafe DuckDB resource budget")
var errSpillSpace=errors.New("insufficient free disk for DuckDB spill and reserve")
func validateEngineBudget(b EngineBudget,r ResourceSample)error{
 maxMem,maxThreads:=budgetCeiling(r)
 if b.MemoryMB<128||b.MemoryMB>maxMem||b.Threads<1||b.Threads>maxThreads||b.SpillMB<256||b.SpillMB>65536{return fmt.Errorf("%w: memory 128..%d MB, threads 1..%d, spill 256..65536 MB",errEngineBudget,maxMem,maxThreads)}
 return nil
}
func(s *Store) budgetCeiling(r ResourceSample)(memory,threads int){memory,threads=budgetCeiling(r);memory-=s.reservedMemoryMB;return}
func(s *Store) validateBudget(b EngineBudget,r ResourceSample)error{
 if e:=validateEngineBudget(b,r);e!=nil{return e};max,_:=s.budgetCeiling(r)
 if b.MemoryMB>max{return fmt.Errorf("%w: administrator memory budget exceeds %d MB after customer reservation",errEngineBudget,max)};return nil
}
func effectiveSpillMB(root string,requested int)(int,error){return effectiveSpillWithReserve(root,requested,0)}
func effectiveSpillWithReserve(root string,requested,peerMB int)(int,error){
 _,free,known:=storageCapacity(root)
 if !known{return requested,nil}
 reserve:=uint64(512*1024*1024)+uint64(peerMB)*1000000
 if free<=reserve+256*1000000{return 0,errSpillSpace}
 available:=(free-reserve)/1000000
 if uint64(requested)>available{return int(available),nil}
 return requested,nil
}
func(s *Store) maintenanceBudget()EngineBudget{
 b:=s.Budget()
 if s.stableResources(){b.MemoryMB=min(b.MemoryMB,256);b.Threads=1}
 // Disk-backed computation is the default maintenance tradeoff. The actual
 // per-connection cap is clamped by free space; normal settings are unchanged.
 if b.SpillMB<8192{b.SpillMB=8192}
 return b
}
