package mirror

import (
 "testing"
 "time"
)

func TestManagedResourcePolicy(t *testing.T){
 b:=EngineBudget{MemoryMB:400,Threads:1,SpillMB:4096}
 for _,tc:=range []struct{current,inactive,psi string;level,budget,batch int}{
  {"950","500","",0,400,5000},
  {"600","0","",1,320,1000},
  {"700","0","",2,256,500},
  {"800","0","",3,192,250},
  {"900","0","",4,400,250},
  {"200","0","full avg10=10.00",4,400,250},
 }{
  r:=ResourceSample{MemoryCurrent:tc.current,MemoryMax:"1000",MemoryStat:"inactive_file "+tc.inactive,MemoryPressure:tc.psi}
  // This tiny synthetic limit also activates the bounded-pod budget cap.
  want:=tc.budget;if tc.level==0{want=320}
  got,e:=managedReadBudget(b,r)
  if memoryPressureLevel(r)!=tc.level||adaptiveSyncBatch(5000,tc.level)!=tc.batch||got.MemoryMB!=want||(e!=nil)!=(tc.level==4){t.Fatalf("unexpected resource policy for %+v: %+v %v",tc,got,e)}
 }
 if got,e:=managedReadBudget(b,ResourceSample{MemoryMax:"max"});e!=nil||got!=b{t.Fatalf("unknown limit changed budget: %+v %v",got,e)}
}

func TestWarmTargetCooldownSurvivesOtherSuccess(t *testing.T){
 root:=t.TempDir();now:=time.Unix(1700000000,0)
 g:=newWarmResourceGuard(root,now)
 g.observe(now,ResourceSample{MemoryCurrent:"400",MemoryMax:"1000"},"idle")
 if _,e:=g.begin(now.Add(21*time.Second),"interrupted-target");e!=nil{t.Fatal(e)}
 restarted:=newWarmResourceGuard(root,now.Add(22*time.Second))
 later:=now.Add(6*time.Minute)
 restarted.observe(later,ResourceSample{MemoryCurrent:"400",MemoryMax:"1000"},"idle")
 if _,e:=restarted.begin(later,"interrupted-target");e!=warmResourceError("WARM_TARGET_COOLDOWN"){t.Fatalf("interrupted target not fenced: %v",e)}
 end,e:=restarted.begin(later,"other-target");if e!=nil{t.Fatal(e)}
 end(true,later.Add(time.Second))
 again:=newWarmResourceGuard(root,later.Add(2*time.Second))
 if !again.targetCooling(later.Add(2*time.Second),"interrupted-target"){t.Fatal("another target success cleared cooldown")}
}
