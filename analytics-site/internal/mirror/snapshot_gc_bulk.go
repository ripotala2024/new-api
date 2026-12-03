package mirror

import (
 "context"
 "errors"
 "log"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshotgc"
)

const (
 snapshotGCBulkTimeout = 30*time.Minute
 snapshotGCBulkRetry = 2*time.Second
 snapshotGCBulkYield = time.Second
 snapshotGCBulkMaxStalls = 30
)

type snapshotGCBulkProgress struct {
 Phase string `json:"phase"`
 TotalManifests int `json:"total_manifests"`
 TotalParquet int `json:"total_parquet"`
 RemovedManifests int `json:"removed_manifests"`
 RemovedParquet int `json:"removed_parquet"`
 RemovedDirs int `json:"removed_dirs"`
 Batches int `json:"batches"`
 Remaining int `json:"remaining"`
}
func(p snapshotGCBulkProgress) remaining()int{
 return max(0,p.TotalManifests+p.TotalParquet-p.RemovedManifests-p.RemovedParquet)
}
func(p snapshotGCBulkProgress) result()snapshotgc.Result{
 return snapshotgc.Result{RemovedManifests:p.RemovedManifests,RemovedParquet:p.RemovedParquet,RemovedDirs:p.RemovedDirs,More:p.remaining()>0}
}
func gcBulkTransient(err error)bool{
 return errors.Is(err,errSnapshotGCDeferred)||errors.Is(err,snapshotgc.ErrRootsChanged)||errors.Is(err,context.DeadlineExceeded)
}
func gcBulkWait(ctx context.Context,d time.Duration)error{
 timer:=time.NewTimer(d);defer timer.Stop()
 select{case <-ctx.Done():return ctx.Err();case <-timer.C:return nil}
}

// Every pass rebuilds reachability against the same authorized preview. A
// fresh plan may only shrink that authority; it cannot select a new file.
// No publication/lease lock is held across scans, retries or yields.
func runSnapshotGCBulk(ctx context.Context,p snapshotGCBulkProgress,
 build func(context.Context)(*snapshotgc.Plan,error),
 sweep func(context.Context,*snapshotgc.Plan)(snapshotgc.Result,error),
 publish func(snapshotGCBulkProgress),wait func(context.Context,time.Duration)error,
)(snapshotGCBulkProgress,error){
 stalls:=0
 report:=func(phase string){p.Phase=phase;p.Remaining=p.remaining();publish(p)}
 for{
  if err:=ctx.Err();err!=nil{return p,err}
  report("scanning")
  plan,err:=build(ctx)
  var r snapshotgc.Result
  if err==nil{
   if plan==nil{return p,errors.New("snapshot GC bulk plan missing")}
   report("sweeping")
   r,err=sweep(ctx,plan)
   p.RemovedManifests+=r.RemovedManifests
   p.RemovedParquet+=r.RemovedParquet
   p.RemovedDirs+=r.RemovedDirs
   if r.RemovedManifests+r.RemovedParquet+r.RemovedDirs>0{p.Batches++;stalls=0}
   // Publish even partial progress before reporting a cancellation or error.
   report("sweeping")
  }
  if ctx.Err()!=nil{return p,ctx.Err()}
  if err!=nil{
   if !gcBulkTransient(err){return p,err}
   stalls++
   if stalls>=snapshotGCBulkMaxStalls{return p,errSnapshotGCDeferred}
   report("waiting")
   if e:=wait(ctx,snapshotGCBulkRetry);e!=nil{return p,e}
   continue
  }
  if !r.More{return p,nil}
  if r.RemovedManifests+r.RemovedParquet+r.RemovedDirs==0{
   stalls++
   if stalls>=snapshotGCBulkMaxStalls{return p,errSnapshotGCDeferred}
   report("waiting")
   if e:=wait(ctx,snapshotGCBulkRetry);e!=nil{return p,e}
   continue
  }
  report("yielding")
  if e:=wait(ctx,snapshotGCBulkYield);e!=nil{return p,e}
 }
}

func(s *Server) executeBulkSnapshotGC(parent context.Context,req snapshotGCRequest){
 g:=s.snapshotGC
 ctx,cancel:=context.WithTimeout(parent,snapshotGCBulkTimeout);defer cancel()
 g.mu.Lock()
 // Cancellation can arrive before the queue worker takes the job.
 if g.state.JobID!=req.JobID||g.state.Bulk==nil{g.mu.Unlock();return}
 p:=*g.state.Bulk
 g.cancel=cancel
 if g.state.State=="canceling"{cancel()}else{g.state.State="running"}
 g.state.StartedAt=time.Now().Unix()
 g.mu.Unlock()
 publish:=func(v snapshotGCBulkProgress){
  g.mu.Lock();defer g.mu.Unlock()
  previous:=g.state.Bulk
  g.state.Bulk=&v
  result:=v.result();g.state.Result=&result
  if previous!=nil&&v.Batches>previous.Batches{g.state.LastApplyAt=time.Now().Unix();g.state.LastApply=&result}
 }
 build:=func(ctx context.Context)(*snapshotgc.Plan,error){
  if !s.gcEligible()||s.store.waiting.Load()>0{return nil,errSnapshotGCDeferred}
  roots:=s.store.gcRoots()
  work,stop:=context.WithTimeout(ctx,20*time.Second);defer stop()
  plan,err:=snapshotgc.BuildAuthorized(work,s.store.Root,roots,time.Now(),req.authorization)
  if err!=nil&&s.store.Current().ID!=roots.Current{return nil,errSnapshotGCDeferred}
  return plan,err
 }
 p,err:=runSnapshotGCBulk(ctx,p,build,s.gcSweep,publish,gcBulkWait)
 g.mu.Lock()
 g.cancel=nil
 g.state.FinishedAt=time.Now().Unix()
 // The pre-run preview is no longer a current inventory. Preserve the
 // cumulative job receipt and require a fresh preview for a new approval.
 g.state.Plan=nil
 g.state.Error=""
 switch{
 case errors.Is(err,context.Canceled)||g.state.State=="canceling":
  g.state.State="canceled";p.Phase="canceled"
 case errors.Is(err,context.DeadlineExceeded)||errors.Is(err,errSnapshotGCDeferred):
  g.state.State="deferred";p.Phase="deferred";g.state.Error="snapshot GC bulk time or safe-window budget reached; preview again to continue"
 case err!=nil:
  g.state.State="failed";p.Phase="failed";g.state.Error=scrub(err.Error())
 default:
  g.state.State="success";p.Phase="finished"
 }
 p.Remaining=p.remaining()
 result:=p.result()
 g.state.Bulk=&p;g.state.Result=&result
 if p.Batches>0{g.state.LastApply=&result}
 state:=g.state;g.mu.Unlock()
 log.Printf("analytics snapshot GC bulk job=%s state=%s batches=%d removed_manifests=%d removed_parquet=%d remaining=%d error=%s",req.JobID,state.State,p.Batches,p.RemovedManifests,p.RemovedParquet,p.Remaining,state.Error)
}
