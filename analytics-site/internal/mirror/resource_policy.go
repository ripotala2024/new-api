package mirror

import (
 "os"
 "runtime/debug"
 "runtime/metrics"
 "strconv"
)

// Use the reclaimable-file-adjusted working set and memory PSI. Raw memory
// current is still visible; near-full file cache alone is not an OOM signal.
func memoryPressureLevel(r ResourceSample) int {
 _,_,ratio:=workingSet(r)
 psi:=pressureAvg10(r.MemoryPressure,"full")
 switch{
 case above(ratio,.90)||above(psi,10):return 4
 case above(ratio,.80)||above(psi,5):return 3
 case above(ratio,.70):return 2
 case above(ratio,.60):return 1
 default:return 0
 }
}

// Runtime admission applies only at safe task boundaries, not while a
// snapshot is being published. Redis hits never open an engine. Preserve
// the configured budget and explicit maintenance budget in diagnostics.
func managedReadBudget(b EngineBudget,r ResourceSample)(EngineBudget,error){
 level:=memoryPressureLevel(r)
 if level>=4{return b,warmResourceError("RESOURCE_MEMORY_PRESSURE")}
 if n,e:=strconv.ParseUint(r.MemoryMax,10,64);e==nil&&n>0&&n<=1024*1024*1024{
  b.MemoryMB=min(b.MemoryMB,320)
 }
 switch level{
 case 1:b.MemoryMB=min(b.MemoryMB,320)
 case 2:b.MemoryMB=min(b.MemoryMB,256)
 case 3:b.MemoryMB=min(b.MemoryMB,192)
 }
 return b,nil
}

func adaptiveSyncBatch(n,level int)int{
 switch level{
 case 1:return min(n,1000)
 case 2:return min(n,500)
 case 3,4:return min(n,250)
 default:return n
 }
}

// A Go soft limit does not govern cgo/DuckDB allocations or page cache.
// Respect operator-supplied GOMEMLIMIT. Only auto-tune bounded small pods.
func configureManagedGoMemory(r ResourceSample){
 if os.Getenv("GOMEMLIMIT")!=""{return}
 n,e:=strconv.ParseUint(r.MemoryMax,10,64)
 if e!=nil||n<256*1024*1024||n>2*1024*1024*1024{return}
 debug.SetMemoryLimit(int64(n/4))
}

type goResourceMemory struct{
 HeapBytes *uint64 `json:"heap_bytes,omitempty"`
 ManagedBytes *uint64 `json:"managed_bytes,omitempty"`
 SoftLimitBytes *uint64 `json:"soft_limit_bytes,omitempty"`
 GCPercent *uint64 `json:"gc_percent,omitempty"`
}
func goResourceSample()goResourceMemory{
 samples:=[]metrics.Sample{
  {Name:"/memory/classes/heap/objects:bytes"},
  {Name:"/memory/classes/total:bytes"},
  {Name:"/memory/classes/heap/released:bytes"},
  {Name:"/gc/gomemlimit:bytes"},
  {Name:"/gc/gogc:percent"},
 }
 metrics.Read(samples)
 value:=func(i int)*uint64{
  if samples[i].Value.Kind()!=metrics.KindUint64{return nil}
  n:=samples[i].Value.Uint64();return &n
 }
 total,released:=value(1),value(2)
 var managed *uint64
 if total!=nil&&released!=nil&&*total>=*released{n:=*total-*released;managed=&n}
 return goResourceMemory{HeapBytes:value(0),ManagedBytes:managed,SoftLimitBytes:value(3),GCPercent:value(4)}
}
