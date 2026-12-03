package mirror

import (
 "context"
 "errors"
 "strings"
 "testing"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshotgc"
)

func TestSnapshotGCBulkReservationAndQueuedCancel(t *testing.T){
 g:=newSnapshotGCController(snapshotGCConfig{Mode:"manual"})
 plan:=&snapshotgc.Stats{Current:"mirror-preview",PlanSHA256:strings.Repeat("a",64),ExpiredManifests:17,UnreferencedParquet:38}
 g.state=snapshotGCState{Action:"preview",State:"success",Plan:plan}
 g.approval=(&snapshotgc.Plan{}).Authorize()
 req:=snapshotGCRequest{Action:"bulk",Current:plan.Current,PlanSHA256:strings.Repeat("b",64)}
 if got:=g.reserve(req);got!="STORAGE_GC_PLAN_CHANGED"{t.Fatalf("stale token: %s",got)}
 req.PlanSHA256=plan.PlanSHA256
 if got:=g.reserve(req);got!=""{t.Fatal(got)}
 if got:=g.reserve(req);got!="STORAGE_GC_BUSY"{t.Fatalf("duplicate job: %s",got)}
 queued:=g.view()
 if queued.JobID==""||queued.Bulk==nil||queued.Bulk.TotalParquet!=38{t.Fatalf("queued: %+v",queued)}
 if g.cancelBulk("wrong"){t.Fatal("stale cancellation accepted")}
 if !g.cancelBulk(queued.JobID){t.Fatal("queued cancellation rejected")}
 s:=&Server{snapshotGC:g}
 s.executeBulkSnapshotGC(context.Background(),<-g.requests)
 state:=g.view()
 if state.State!="canceled"||state.Bulk==nil||state.Bulk.Remaining!=55||state.Plan!=nil{t.Fatalf("canceled: %+v",state)}
 if g.cancelBulk(queued.JobID){t.Fatal("terminal job canceled again")}
 if got:=g.reserve(req);got!="STORAGE_GC_PLAN_CHANGED"{t.Fatalf("used approval reused: %s",got)}
}

func TestSnapshotGCBulkRetriesAndAggregates(t *testing.T){
 builds,sweeps,waits:=0,0,0
 build:=func(context.Context)(*snapshotgc.Plan,error){
  builds++
  if builds==1{return nil,snapshotgc.ErrRootsChanged}
  return &snapshotgc.Plan{},nil
 }
 sweep:=func(context.Context,*snapshotgc.Plan)(snapshotgc.Result,error){
  sweeps++
  if sweeps==1{return snapshotgc.Result{RemovedManifests:3,More:true},context.DeadlineExceeded}
  return snapshotgc.Result{RemovedParquet:6},nil
 }
 var last snapshotGCBulkProgress
 wait:=func(context.Context,time.Duration)error{waits++;return nil}
 p,e:=runSnapshotGCBulk(context.Background(),snapshotGCBulkProgress{TotalManifests:3,TotalParquet:8},build,sweep,func(p snapshotGCBulkProgress){last=p},wait)
 if e!=nil||builds!=3||sweeps!=2||waits!=2||p.Batches!=2||p.RemovedManifests!=3||p.RemovedParquet!=6||p.remaining()!=2||last.Remaining!=2{t.Fatalf("%+v err=%v builds=%d sweeps=%d waits=%d",p,e,builds,sweeps,waits)}
}
func TestSnapshotGCBulkStopAfterPartialBatch(t *testing.T){
 ctx,cancel:=context.WithCancel(context.Background());defer cancel()
 sweeps:=0
 build:=func(context.Context)(*snapshotgc.Plan,error){return &snapshotgc.Plan{},nil}
 sweep:=func(context.Context,*snapshotgc.Plan)(snapshotgc.Result,error){
  sweeps++;cancel()
  return snapshotgc.Result{RemovedManifests:2,More:true},context.Canceled
 }
 p,e:=runSnapshotGCBulk(ctx,snapshotGCBulkProgress{TotalManifests:7},build,sweep,func(snapshotGCBulkProgress){},gcBulkWait)
 if !errors.Is(e,context.Canceled)||p.RemovedManifests!=2||p.remaining()!=5||sweeps!=1{t.Fatalf("%+v %v sweeps=%d",p,e,sweeps)}
}
func TestSnapshotGCBulkStopsOnFatalOrRepeatedBusy(t *testing.T){
 fatal:=errors.New("invalid protected manifest")
 for _,err:=range []error{fatal,errSnapshotGCDeferred}{
  calls:=0
  build:=func(context.Context)(*snapshotgc.Plan,error){calls++;return nil,err}
  sweep:=func(context.Context,*snapshotgc.Plan)(snapshotgc.Result,error){t.Fatal("swept failed plan");return snapshotgc.Result{},nil}
  _,e:=runSnapshotGCBulk(context.Background(),snapshotGCBulkProgress{},build,sweep,func(snapshotGCBulkProgress){},func(context.Context,time.Duration)error{return nil})
  want:=1;if errors.Is(err,errSnapshotGCDeferred){want=snapshotGCBulkMaxStalls}
  if !errors.Is(e,err)||calls!=want{t.Fatalf("err=%v calls=%d want=%d",e,calls,want)}
 }
}
