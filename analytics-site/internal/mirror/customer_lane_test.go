package mirror

import(
 "context"
 "testing"
 "time"
)
func TestCustomerLaneReservationAndIndependentGate(t *testing.T){
 main,e:=NewStore(t.TempDir(),400,0);if e!=nil{t.Fatal(e)}
 lane,e:=newCustomerReadLane(main,EngineBudget{MemoryMB:128,Threads:1,SpillMB:256});if e!=nil{t.Fatal(e)}
 cap,_:=budgetCeiling(resourceSample())
 if main.Budget().MemoryMB+lane.Budget().MemoryMB>cap{t.Fatal("aggregate budget exceeds ceiling")}
 if lane.Root!=main.Root||lane.workRoot()==main.workRoot(){t.Fatal("incorrect immutable root or scratch")}
 ctx,cancel:=context.WithTimeout(context.Background(),time.Second);defer cancel()
 if e=main.acquire(ctx);e!=nil{t.Fatal(e)};defer main.release()
 if e=lane.acquire(ctx);e!=nil{t.Fatal("customer waited on administrator gate:",e)};lane.release()
 if !customerMaintenance(SyncStatus{Running:true,Paused:true})||customerMaintenance(SyncStatus{Running:true}){t.Fatal("incorrect maintenance admission")}
}
