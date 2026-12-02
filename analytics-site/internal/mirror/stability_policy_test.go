package mirror

import (
 "context"
 "database/sql"
 "errors"
 "fmt"
 "testing"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/config"
)

func TestStableResourceStrategies(t *testing.T){
 budget:=EngineBudget{MemoryMB:400,Threads:1,SpillMB:4096}
 sample:=func(current string)ResourceSample{return ResourceSample{MemoryMax:"1073741824",MemoryCurrent:current}}
 for _,tc:=range []struct{strategy resourceStrategy;current string;want int;blocked bool}{
  {strategyStable,"536870912",256,false},
  {strategyStable,"697932185",192,false},
  {strategyStable,"805306368",400,true},
  {strategyBalanced,"536870912",320,false},
  {strategyPerformance,"536870912",400,false},
  {strategyPerformance,"1006632960",400,true},
 }{
  got,e:=strategyReadBudget(tc.strategy,budget,sample(tc.current))
  if (e!=nil)!=tc.blocked||got.MemoryMB!=tc.want{t.Fatalf("%+v: %+v %v",tc,got,e)}
 }
 if mode,e:=parseResourceStrategy("");e!=nil||mode!=strategyStable{t.Fatal("default not stable",mode,e)}
 if _,e:=parseResourceStrategy("invalid");e==nil{t.Fatal("invalid strategy accepted")}
}

func TestStableSharedGateAndCancellation(t *testing.T){
 admin,e:=NewStore(t.TempDir(),256,0);if e!=nil{t.Fatal(e)}
 customer,e:=newCustomerReadLane(admin,EngineBudget{MemoryMB:128,Threads:1,SpillMB:256});if e!=nil{t.Fatal(e)}
 configureResourceStores(admin,customer,newMemoryRecovery(admin.Root,strategyStable))
 if e=admin.acquire(context.Background());e!=nil{t.Fatal(e)}
 ctx,cancel:=context.WithTimeout(context.Background(),30*time.Millisecond);defer cancel()
 e=customer.acquire(ctx)
 if !errors.Is(e,context.DeadlineExceeded){admin.release();t.Fatalf("customer bypassed shared gate: %v",e)}
 admin.release()
 if e=customer.acquire(context.Background());e!=nil{t.Fatal(e)};customer.release()
 if admin.waiterCount()!=0{t.Fatal("waiter leak")}
}

func TestStableReadContextAndAllocator(t *testing.T){
 s,e:=NewStore(t.TempDir(),256,0);if e!=nil{t.Fatal(e)}
 // Deliberately isolate SQL cancellation and allocator settings from the
 // CI runner's ambient cgroup pressure.
 s.recovery=newMemoryRecovery(s.Root,strategyStable)
 s.resourceLane="admin"
 ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second);defer cancel()
 e=s.ReadContext(ctx,func(work context.Context,db *sql.DB)error{
  status:=s.EngineStatus(s.Current())
  for _,key:=range []string{"allocator_background_threads","allocator_flush_threshold","allocator_bulk_deallocation_flush_threshold"}{
   ok,known:=status.AllocatorOptions[key];if !known{return fmt.Errorf("missing setting result: %s",key)}
   if ok{
    var setting string
    if e:=db.QueryRowContext(work,"SELECT CAST(current_setting('"+key+"') AS VARCHAR)").Scan(&setting);e!=nil||setting==""{return fmt.Errorf("allocator option readback %s: %v",key,e)}
   }
  }
  s.cancelReadForPressure()
  <-work.Done()
  return work.Err()
 })
 if !errors.Is(e,errResourcePressure){t.Fatalf("pressure cancellation not propagated: %v",e)}
 if len(s.gate)!=0{t.Fatal("shared slot leaked")}
 e=s.ReadContext(ctx,func(work context.Context,db *sql.DB)error{
  var value int
  if e:=db.QueryRowContext(work,"SELECT 42").Scan(&value);e!=nil{return e}
  if value!=42{return errors.New("incorrect result")}
  return nil
 })
 if e!=nil{t.Fatal(e)}
 if len(s.recovery.recent)!=2||s.recovery.recent[1].CloseOK==nil||!*s.recovery.recent[1].CloseOK{t.Fatalf("missing close/recovery evidence: %+v",s.recovery.recent)}
}
func TestMemoryRecoveryBoundedJournal(t *testing.T){
 root:=t.TempDir();r:=newMemoryRecovery(root,strategyStable)
 for i:=0;i<40;i++{
  r.lastPersist=time.Time{}
  r.record(memoryRecoveryRecord{Lane:"admin",Task:"read",Finished:int64(i+1)})
 }
 if len(r.recent)!=memoryRecoveryHistory||r.recent[0].Finished!=17{t.Fatalf("unbounded or wrong ring: %d",len(r.recent))}
 reopened:=newMemoryRecovery(root,strategyStable)
 if len(reopened.previous)!=memoryRecoveryHistory||reopened.previous[23].Finished!=40{t.Fatal("durable history missing")}
}

func TestStableBulkHoldsGateDuringSourcePull(t *testing.T){
 if memoryPressureLevel(resourceSample())>=2{t.Skip("ambient cgroup already above stable admission threshold")}
 from:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 store,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 syncer:=NewSyncer(store,Source{},config.Config{},30)
 syncer.Pause(true)
 configureResourceStores(store,nil,newMemoryRecovery(store.Root,strategyStable))
 ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
 stop:=errors.New("fixture stops before writing")
 calls:=0
 fixture:=&bulkFixture{rows:map[string][]bulkTestRow{}}
 fixture.onPull=func(kind,mode string,after Cursor,upper int64,limit int)error{
  calls++
  if len(store.gate)!=1{t.Error("bulk source read bypassed shared gate")}
  if limit>1000{t.Errorf("stable batch exceeded 1000 rows: %d",limit)}
  return stop
 }
 _,e=syncer.bulkImport(ctx,fixture,from,from+86400,5000)
 if !errors.Is(e,stop)||calls!=1{t.Fatalf("unexpected bulk result: calls=%d err=%v",calls,e)}
 if len(store.gate)!=0||store.waiterCount()!=0{t.Fatal("bulk source failure leaked shared gate")}
}
