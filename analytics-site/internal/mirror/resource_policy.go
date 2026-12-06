package mirror

import (
 "os"
 "runtime"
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
func memoryHardLimit(r ResourceSample)uint64{
 n,e:=strconv.ParseUint(r.MemoryMax,10,64)
 if e!=nil{return 0}
 return n
}

func managedReadBudget(b EngineBudget,r ResourceSample)(EngineBudget,error){
 return pressureAdjustedReadBudget(b,r,true)
}

// Stable retains its original small-task caps. Balanced and performance
// scale pressure caps with actual bounded pod capacity. Leave 1/8 of larger
// pods uncommitted. This is conservative admission, not a hard RSS limit
// or an atomic reservation across the two engine lanes.
func pressureAdjustedReadBudget(b EngineBudget,r ResourceSample,balanced bool)(EngineBudget,error){
 level:=memoryPressureLevel(r)
 if level>=4{return b,errResourcePressure}
 limit:=memoryHardLimit(r)
 if balanced&&limit>0&&limit<=1<<30{b.MemoryMB=min(b.MemoryMB,320)}
 scale:=min(max(limit,uint64(1<<30)),uint64(64<<30))
 capAt:=func(mb int)int{return int(uint64(mb)*scale/(1<<30))}
 switch level{
 case 1:b.MemoryMB=min(b.MemoryMB,capAt(320))
 case 2:b.MemoryMB=min(b.MemoryMB,capAt(256))
 case 3:b.MemoryMB=min(b.MemoryMB,capAt(192))
 }
 if limit>1<<30{
  used,_,_:=workingSet(r)
  if used==nil{
   // Never grant enlarged admission when the working set is unavailable.
   b.MemoryMB=min(b.MemoryMB,512)
   return b,nil
  }
  reserve:=limit/8
  if *used>=limit||limit-*used<=reserve{return b,errResourcePressure}
  freeMB:=(limit-*used-reserve)/1000000
  if freeMB<128{return b,errResourcePressure}
  b.MemoryMB=min(b.MemoryMB,int(min(freeMB,uint64(32768))))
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

// Keep the small-pod defaults. Larger explicitly bounded containers can
// use more Go-managed memory and scheduler threads. Neither setting is a
// hard cgroup memory limit.
func processResourceDefaults(r ResourceSample)(memory int64,procs int){
 memory=160<<20
 limit:=memoryHardLimit(r)
 if limit>=256<<20&&limit<=1<<30{memory=min(memory,int64(limit/4))}
 if limit>1<<30{memory=int64(min(max(limit/8,uint64(160<<20)),uint64(1024<<20)))}
 _,procs=budgetCeiling(r)
 return memory,min(procs,4)
}

// ConfigureProcessResources applies the same defaults to serve and offline
// commands. Explicit operator environment variables always take precedence.
func ConfigureProcessResources(){
 memory,procs:=processResourceDefaults(resourceSample())
 if os.Getenv("GOMEMLIMIT")==""{debug.SetMemoryLimit(memory)}
 if os.Getenv("GOMAXPROCS")==""{runtime.GOMAXPROCS(min(procs,runtime.NumCPU()))}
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
