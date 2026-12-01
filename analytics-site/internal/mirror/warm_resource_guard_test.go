package mirror

import(
 "testing"
 "time"
)

func TestWarmResourceGuardPressureAndRecovery(t *testing.T){
 now:=time.Unix(1700000000,0)
 g:=newWarmResourceGuard(t.TempDir(),now)
 good:=ResourceSample{MemoryCurrent:"700",MemoryMax:"1000",MemoryStat:"inactive_file 200",MemoryEvents:"oom 0\noom_kill 0"}
 g.observe(now,good,"idle")
 if g.blockReason(now)!="WARM_STARTUP_DELAY"{t.Fatal("startup not protected")}
 now=now.Add(21*time.Second)
 if g.blockReason(now)!=""{t.Fatal("reclaimable file cache counted as pressure")}
 finish,e:=g.begin(now,"fixture-day");if e!=nil{t.Fatal(e)}
 bad:=ResourceSample{MemoryCurrent:"920",MemoryMax:"1000",MemoryEvents:"oom 0\noom_kill 0"}
 if !g.observe(now.Add(time.Second),bad,"duckdb/read"){t.Fatal("critical pressure did not request cancellation")}
 finish(false,now.Add(2*time.Second))
 if g.blockReason(now.Add(2*time.Second))!="WARM_RESOURCE_PRESSURE"{t.Fatal("critical pressure admitted warm")}
 for i:=1;i<=4;i++{g.observe(now.Add(time.Duration(2+i*2)*time.Second),good,"idle");if g.blockReason(now.Add(time.Duration(2+i*2)*time.Second))==""{t.Fatal("resumed before stable recovery")}}
 g.observe(now.Add(12*time.Second),good,"idle")
 if g.blockReason(now.Add(12*time.Second))!=""{t.Fatal("did not recover after five healthy samples")}
}
func TestWarmGuardRestartCooldown(t *testing.T){
 root:=t.TempDir();now:=time.Unix(1700000000,0)
 g:=newWarmResourceGuard(root,now)
 g.observe(now,ResourceSample{MemoryCurrent:"400",MemoryMax:"1000"},"idle")
 if _,e:=g.begin(now.Add(21*time.Second),"interrupted-target");e!=nil{t.Fatal(e)}
 restarted:=newWarmResourceGuard(root,now.Add(22*time.Second))
 if restarted.previous==nil||!restarted.previous.Active||restarted.previous.Target!="interrupted-target"||restarted.current.Interruptions!=1{t.Fatalf("lost previous interruption %+v",restarted.previous)}
 if restarted.blockReason(now.Add(time.Minute))!="WARM_RESTART_COOLDOWN"{t.Fatal("restart loop not guarded")}
 if restarted.blockReason(now.Add(6*time.Minute))!=""{t.Fatal("cooldown never expires")}
}
func TestDailyWarmCheckpointResumesSameTargetAndPause(t *testing.T){
 root:=t.TempDir();var first dailyWarmControl;first.load(root)
 start:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 q:=Query{Category:"common",Start:start,End:start+86400}
 targets:=[]warmTarget{{q,overviewHistoryShape},{q,bundleWarmShape}}
 if !first.start("fixture",targets,1){t.Fatal("start")}
 first.mu.Lock();first.index=1;first.status.Done=2;first.status.State="running";first.saveLocked();first.mu.Unlock()
 var second dailyWarmControl;second.load(root)
 if second.status.State!="waiting"||second.index!=1||second.status.Done!=2||second.targets[1].shape!=bundleWarmShape{t.Fatalf("lost durable position %+v",second.status)}
 if !second.action("fixture","pause"){t.Fatal("pause")}
 var third dailyWarmControl;third.load(root)
 if third.status.State!="paused"||third.index!=1{t.Fatal("lost manual pause")}
}
