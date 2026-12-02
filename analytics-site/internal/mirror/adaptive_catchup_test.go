package mirror

import (
 "testing"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/config"
)

func boostSample(current,anon string)ResourceSample{
 return ResourceSample{MemoryMax:"1073741824",MemoryCurrent:current,MemoryStat:"anon "+anon+"\ninactive_file 0",MemoryPressure:"full avg10=0.00",MemoryEvents:"max 0\noom 0\noom_kill 0"}
}
func TestCatchupGradualBoostAndPressureFence(t *testing.T){
 var c catchupController
 now:=time.Unix(1700000000,0)
 b:=EngineBudget{MemoryMB:400,Threads:1,SpillMB:4096}
 sample:=boostSample("200000000","150000000")
 plan:=func(key string,lag int64,rows int,r ResourceSample)CatchupTuning{return c.plan(now,key,"ordinary","scan",lag,rows,b,r)}
 p:=plan("ordinary",12*3600,5000,sample)
 if p.Tier!=0||p.MemoryMB!=256||p.BatchRows!=1000{t.Fatalf("initial boost: %+v",p)}
 good:=memoryObservationFrom(sample)
 for i:=1;i<=10;i++{now=now.Add(time.Second);c.observe(now,sample);if i==3||i==6{c.result(now,p,true,good,good)}}
 p=plan("ordinary",12*3600,5000,sample)
 if p.Tier!=1||p.MemoryMB!=288||p.BatchRows!=1500{t.Fatalf("first step: %+v",p)}
 if got:=plan("ordinary",12*3600,5000,sample);got.Tier!=1{t.Fatal("skipped evidence for second step")}
 for i:=1;i<=2;i++{now=now.Add(time.Second);c.observe(now,sample);c.result(now,p,true,good,good)}
 p=plan("ordinary",12*3600,5000,sample)
 if p.Tier!=2||p.MemoryMB!=320||p.BatchRows!=3000{t.Fatalf("second step: %+v",p)}
 // Pressure between planning and SQL admission invalidates the lease.
 now=now.Add(time.Second);c.observe(now,boostSample("600000000","550000000"))
 got,e:=c.admit(now,p,b,sample);if e!=nil||got.MemoryMB>256{t.Fatalf("stale lease admitted: %+v %v",got,e)}
 high:=boostSample("700000000","650000000")
 p=plan("ordinary",12*3600,5000,high)
 if p.MemoryMB!=192||p.BatchRows!=500||p.Tier!=0{t.Fatalf("no pressure downshift: %+v",p)}
 p=plan("ordinary",12*3600,5000,boostSample("800000000","780000000"))
 if p.BatchRows!=0||p.MemoryMB!=0{t.Fatalf("high pressure admitted: %+v",p)}
 if _,e=c.admit(now,p,b,boostSample("800000000","780000000"));e!=errResourcePressure{t.Fatal(e)}
 p=plan("quick:new",12*3600,17,sample)
 if p.BatchRows!=17||p.Tier!=0{t.Fatalf("new job inherited boost or exceeded request: %+v",p)}
 p=plan("ordinary",60,5000,sample)
 if p.MemoryMB!=256||p.BatchRows!=500||p.Tier!=0{t.Fatalf("caught up: %+v",p)}
}
func TestCatchupUnknownFailureAndCaps(t *testing.T){
 var c catchupController
 now:=time.Unix(1700000000,0);b:=EngineBudget{MemoryMB:224,Threads:1,SpillMB:256}
 unknown:=ResourceSample{MemoryMax:"max"}
 p:=c.plan(now,"quick:a","quick","scan",24*3600,5000,b,unknown)
 if p.MemoryMB!=224||p.Tier!=0||p.BatchRows!=500{t.Fatalf("unknown metrics: %+v",p)}
 goodSample:=boostSample("150000000","130000000");good:=memoryObservationFrom(goodSample)
 p=c.plan(now,"quick:a","quick","scan",24*3600,5000,b,goodSample)
 for i:=0;i<12;i++{now=now.Add(time.Second);c.observe(now,goodSample)}
 c.result(now,p,true,good,good);c.result(now,p,true,good,good)
 p=c.plan(now,"quick:a","quick","scan",24*3600,5000,b,goodSample)
 if p.MemoryMB!=224||p.Tier!=1{t.Fatalf("configured cap not respected: %+v",p)}
 bad:=memoryObservationFrom(boostSample("210000000","190000000"))
 c.result(now,p,true,good,bad)
 p=c.plan(now,"quick:a","quick","scan",24*3600,5000,b,goodSample)
 if p.Tier!=0{t.Fatalf("growth not fenced: %+v",p)}
 c.result(now,p,false,good,good)
 p=c.plan(now,"quick:a","quick","scan",24*3600,5000,b,goodSample)
 if p.Tier!=0{t.Fatalf("failure reused boost: %+v",p)}
 c.reset()
 p=c.plan(now,"quick:a","quick","scan",24*3600,5000,b,goodSample)
 if p.Tier!=0{t.Fatal("reset inherited boost")}
}

func TestCatchupCumulativeGrowthAndPageGuard(t *testing.T){
 var c catchupController
 now:=time.Unix(1700000000,0);b:=EngineBudget{MemoryMB:400,Threads:1,SpillMB:256}
 sample:=boostSample("150000000","130000000")
 p:=c.plan(now,"ordinary","ordinary","scan",12*3600,5000,b,sample)
 for i:=0;i<12;i++{now=now.Add(time.Second);c.observe(now,sample)}
 c.result(now,p,true,memoryObservationFrom(sample),memoryObservationFrom(boostSample("170000000","150000000")))
 p=c.plan(now,"ordinary","ordinary","scan",12*3600,5000,b,sample)
 c.result(now,p,true,memoryObservationFrom(boostSample("170000000","150000000")),memoryObservationFrom(boostSample("190000000","170000000")))
 p=c.plan(now,"ordinary","ordinary","scan",12*3600,5000,b,sample)
 if p.Tier!=0{t.Fatal("small cumulative increases incorrectly earned a boost")}
 p.BatchRows=3000
 rows,e:=c.restrictRows(now,p,3000,boostSample("600000000","550000000"))
 if e!=nil||rows>1000{t.Fatalf("headroom loss did not shrink subsequent page: %d %v",rows,e)}
 rows,e=c.restrictRows(now,p,rows,boostSample("700000000","650000000"))
 if e!=nil||rows>500{t.Fatalf("pressure did not shrink subsequent page: %d %v",rows,e)}
 if _,e=c.restrictRows(now,p,rows,boostSample("800000000","780000000"));e!=errResourcePressure{t.Fatal(e)}
}

func TestAdaptiveWarmPriorityHonorsPausedIntent(t *testing.T){
 store,e:=NewStore(t.TempDir(),400,0);if e!=nil{t.Fatal(e)}
 s:=NewSyncer(store,Source{},config.Config{},30)
 configureResourceStores(store,nil,newMemoryRecovery(store.Root,strategyStable))
 m:=store.Current();m.ID="fixture";m.DataAsOf=time.Now().Unix()-12*3600
 srv:=&Server{store:store,syncer:s}
 if srv.autoCatchupLag(m)<6*3600||srv.autoWarmBlockReason(m)!="WARM_CATCHUP_PRIORITY"{t.Fatal("severe active backlog did not defer automatic warm")}
 if !s.RequestPause(){t.Fatal("pause rejected")}
 if srv.autoCatchupLag(m)!=0{t.Fatal("paused service treated as automatically catching up")}
 m.DataAsOf=time.Now().Unix()-30
 if !s.Resume()||srv.autoCatchupLag(m)>=3600{t.Fatal("caught-up service still treated as severe backlog")}
}
