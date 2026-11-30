package mirror

import (
 "context"
 "encoding/json"
 "errors"
 "testing"
 "time"
)
func awaitJob(t *testing.T,j *QueryJobs,id string,pred func(QueryJob)bool)QueryJob{
 t.Helper()
 end:=time.Now().Add(5*time.Second)
 for time.Now().Before(end){v,ok:=j.Get(id,true);if ok&&pred(v){return v};time.Sleep(10*time.Millisecond)}
 t.Fatalf("job not in expected state: %+v",j.List());return QueryJob{}
}
func TestQueryJobsDedupCancelAndWarmPreemption(t *testing.T){
 j:=NewQueryJobs()
 ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel()
 warm,cancelWarm:=context.WithCancel(ctx);defer cancelWarm()
 finish,ok:=j.beginWarm(warm,cancelWarm);if !ok{t.Fatal("warm not admitted")};defer finish()
 started:=make(chan struct{})
 run:=func(ctx context.Context)(json.RawMessage,error){close(started);reportQueryPhase(ctx,"prepare",1,3);<-ctx.Done();return nil,ctx.Err()}
 a,e:=j.Start(ctx,"same","statistics","snap",time.Minute,run);if e!=nil{t.Fatal(e)}
 b,e:=j.Start(ctx,"same","statistics","snap",time.Minute,run);if e!=nil||a.ID!=b.ID{t.Fatalf("not deduplicated: %+v %+v %v",a,b,e)}
 select{case <-warm.Done():case <-time.After(time.Second):t.Fatal("warm not preempted")}
 select{case <-started:case <-time.After(time.Second):t.Fatal("job not started")}
 awaitJob(t,j,a.ID,func(v QueryJob)bool{return v.Phase=="prepare"&&v.Done==1})
 if _,ok=j.Cancel(a.ID);!ok{t.Fatal("cannot cancel")}
 awaitJob(t,j,a.ID,func(v QueryJob)bool{return v.State=="canceled"})
 c,e:=j.Start(ctx,"same","statistics","snap",time.Minute,func(context.Context)(json.RawMessage,error){return json.RawMessage(`{"quota":10}`),nil})
 if e!=nil||c.ID==a.ID{t.Fatal("canceled job reused")}
 got:=awaitJob(t,j,c.ID,func(v QueryJob)bool{return v.State=="success"})
 if string(got.Result)!=`{"quota":10}`{t.Fatalf("%+v",got)}
 d,e:=j.Start(ctx,"same","statistics","snap",time.Minute,run)
 if e!=nil||d.ID!=c.ID||d.Result!=nil{t.Fatal("finished result not reused correctly")}
}
func TestQueryErrorClassification(t *testing.T){
 for _,v:=range []struct{e error;code string}{
  {context.DeadlineExceeded,"QUERY_TIMEOUT"},
  {errSpillSpace,"SPILL_DISK_LOW"},
  {errors.New("Out of Memory Error: failed to pin block"),"QUERY_MEMORY_LIMIT"},
  {errors.New("max_temp_directory_size exceeded"),"QUERY_SPILL_LIMIT"},
  {errors.New("Binder error contains private data"),"QUERY_EXECUTION_FAILED"},
 }{if got:=queryError(v.e);got!=v.code{t.Fatalf("%v -> %s",v.e,got)}}
}

func TestManagedQueryWaitersReleaseIndependently(t *testing.T){
 j:=NewQueryJobs()
 ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel()
 entered:=make(chan struct{})
 run:=func(ctx context.Context)(json.RawMessage,error){close(entered);<-ctx.Done();return nil,ctx.Err()}
 a,e:=j.StartWaiting(ctx,"shared","statistics","snap",time.Minute,run);if e!=nil{t.Fatal(e)}
 b,e:=j.StartWaiting(ctx,"shared","statistics","snap",time.Minute,run);if e!=nil||a.ID!=b.ID||a.WaiterID==""||b.WaiterID==""||a.WaiterID==b.WaiterID{t.Fatalf("bad leases: %+v %+v %v",a,b,e)}
 select{case <-entered:case <-ctx.Done():t.Fatal(ctx.Err())}
 j.Release(a.ID,"invalid-token")
 if job,ok:=j.Poll(b.ID,b.WaiterID);!ok||job.Waiters!=2||job.WaiterID!=""{t.Fatalf("poll: %+v %v",job,ok)}
 j.Release(a.ID,a.WaiterID)
 j.Release(a.ID,a.WaiterID)
 if job,ok:=j.Poll(b.ID,b.WaiterID);!ok||job.Waiters!=1||job.State!="running"{t.Fatalf("other page canceled: %+v %v",job,ok)}
 if _,ok:=j.Poll(a.ID,a.WaiterID);ok{t.Fatal("released lease was renewed")}
 j.Release(b.ID,b.WaiterID)
 awaitJob(t,j,a.ID,func(v QueryJob)bool{return v.State=="canceled"})
 next,e:=j.StartWaiting(ctx,"next","rankings","snap",time.Minute,func(context.Context)(json.RawMessage,error){return json.RawMessage(`{"ok":true}`),nil})
 if e!=nil{t.Fatal(e)}
 awaitJob(t,j,next.ID,func(v QueryJob)bool{return v.State=="success"})
}
func TestManagedQueryLeaseExpiryAndQueuedRelease(t *testing.T){
 j:=NewQueryJobs();ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel()
 maintenance,e:=j.Start(ctx,"admin","rebuild","snap",time.Minute,func(ctx context.Context)(json.RawMessage,error){<-ctx.Done();return nil,ctx.Err()});if e!=nil{t.Fatal(e)}
 awaitJob(t,j,maintenance.ID,func(v QueryJob)bool{return v.State=="running"})
 ran:=make(chan struct{},1)
 run:=func(ctx context.Context)(json.RawMessage,error){ran<-struct{}{};return nil,ctx.Err()}
 queued,e:=j.StartWaiting(ctx,"queued","rankings","snap",time.Minute,run);if e!=nil{t.Fatal(e)}
 j.Release(queued.ID,queued.WaiterID)
 awaitJob(t,j,queued.ID,func(v QueryJob)bool{return v.State=="canceled"})
 select{case <-ran:t.Fatal("released queued job executed");default:}
 abandoned,e:=j.StartWaiting(ctx,"abandoned","statistics","snap",time.Minute,run);if e!=nil{t.Fatal(e)}
 j.mu.Lock();entry:=j.entries[abandoned.ID];entry.waiters[abandoned.WaiterID]=time.Now().Add(-time.Second);j.expireWaitersLocked(entry,time.Now());j.mu.Unlock()
 awaitJob(t,j,abandoned.ID,func(v QueryJob)bool{return v.State=="canceled"})
 if v,_:=j.Get(maintenance.ID,false);v.State!="running"{t.Fatalf("maintenance affected: %+v",v)}
 j.Cancel(maintenance.ID)
 awaitJob(t,j,maintenance.ID,func(v QueryJob)bool{return v.State=="canceled"})
}

func TestCompletedCacheJobIsInlineSuccess(t *testing.T){
 result:=json.RawMessage(`{"items":[{"name":"cached"}]}`)
 job:=completedCacheJob("rankings","snap-1",result)
 if len(job.ID)!=38||job.ID[:6]!="cache-"{t.Fatalf("unexpected cache job id: %+v",job)}
 if job.Operation!="rankings"||job.SnapshotID!="snap-1"||job.State!="success"||job.Phase!="done"{t.Fatalf("unexpected cache job state: %+v",job)}
 if string(job.Result)!=string(result){t.Fatalf("cache result changed: %s",job.Result)}
 if job.Started==0||job.Finished!=job.Started{t.Fatalf("cache job timestamps: %+v",job)}
 for _,op:=range []string{"statistics","rankings","ranking","log-count"}{
  if !cacheableQueryOperation(op){t.Fatalf("%s should bypass the query queue",op)}
 }
}

func TestManualWarmYieldsToColdQuery(t *testing.T){
 j:=NewQueryJobs()
 ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel()
 entered:=make(chan struct{})
 warm,e:=j.Start(ctx,"manual","warm","snap",time.Minute,func(ctx context.Context)(json.RawMessage,error){
  close(entered);<-ctx.Done();return nil,ctx.Err()
 })
 if e!=nil{t.Fatal(e)}
 select{case <-entered:case <-ctx.Done():t.Fatal(ctx.Err())}
 query,e:=j.StartWaiting(ctx,"cold","statistics","snap",time.Minute,func(context.Context)(json.RawMessage,error){
  return json.RawMessage(`{"ok":true}`),nil
 })
 if e!=nil{t.Fatal(e)}
 v:=awaitJob(t,j,warm.ID,func(v QueryJob)bool{return v.State=="canceled"})
 if v.Error!="WARM_PREEMPTED"{t.Fatalf("wrong reason: %+v",v)}
 awaitJob(t,j,query.ID,func(v QueryJob)bool{return v.State=="success"})
}

func TestQueuedManualWarmAndDirectReadAdmission(t *testing.T){
 j:=NewQueryJobs()
 ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel()
 // Simulate the queue slot still held during completion of earlier work.
 j.gate<-struct{}{}
 ran:=make(chan struct{},1)
 run:=func(context.Context)(json.RawMessage,error){ran<-struct{}{};return json.RawMessage(`{"ok":true}`),nil}
 warm,e:=j.Start(ctx,"manual","warm","snap",time.Minute,run);if e!=nil{t.Fatal(e)}
 finish:=j.beginForeground()
 v:=awaitJob(t,j,warm.ID,func(v QueryJob)bool{return v.State=="canceled"})
 if v.Error!="WARM_PREEMPTED"{t.Fatalf("wrong reason: %+v",v)}
 <-j.gate
 select{case <-ran:t.Fatal("queued warm executed");default:}
 second:=j.beginForeground()
 finish()
 if _,e=j.Start(ctx,"other","warm","snap",time.Minute,run);!errors.Is(e,errWarmDeferred){t.Fatalf("manual warm admitted during direct read: %v",e)}
 auto,cancelAuto:=context.WithCancel(ctx);defer cancelAuto()
 if end,ok:=j.beginWarm(auto,cancelAuto);ok{end();t.Fatal("automatic warm admitted during direct read")}
 second()
 again,e:=j.Start(ctx,"other","warm","snap",time.Minute,run);if e!=nil{t.Fatal(e)}
 awaitJob(t,j,again.ID,func(v QueryJob)bool{return v.State=="success"})
}

func TestForegroundDoesNotCancelMaintenance(t *testing.T){
 j:=NewQueryJobs()
 ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel()
 admin,e:=j.Start(ctx,"rebuild","rebuild","snap",time.Minute,func(ctx context.Context)(json.RawMessage,error){<-ctx.Done();return nil,ctx.Err()})
 if e!=nil{t.Fatal(e)}
 awaitJob(t,j,admin.ID,func(v QueryJob)bool{return v.State=="running"})
 end:=j.beginForeground();defer end()
 j.stopWarm()
 if v,_:=j.Get(admin.ID,false);v.State!="running"{t.Fatalf("maintenance was preempted: %+v",v)}
 if _,e=j.Start(ctx,"warm","warm","snap",time.Minute,func(context.Context)(json.RawMessage,error){return nil,nil});!errors.Is(e,errWarmDeferred){t.Fatalf("warm accepted during maintenance: %v",e)}
 j.Cancel(admin.ID)
 awaitJob(t,j,admin.ID,func(v QueryJob)bool{return v.State=="canceled"})
}

func TestCommittedConsistencyRepairLateCancelReportsSuccess(t *testing.T){
 j:=NewQueryJobs()
 ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel()
 committed:=make(chan struct{})
 job,e:=j.Start(ctx,"repair","data-consistency-repair","old",time.Minute,func(ctx context.Context)(json.RawMessage,error){
  close(committed);<-ctx.Done()
  return json.RawMessage(`{"snapshot_id":"new"}`),nil
 })
 if e!=nil{t.Fatal(e)}
 select{case <-committed:case <-ctx.Done():t.Fatal(ctx.Err())}
 j.Cancel(job.ID)
 got:=awaitJob(t,j,job.ID,func(v QueryJob)bool{return !jobActive(v.State)})
 if got.State!="success"||string(got.Result)!=`{"snapshot_id":"new"}`{t.Fatalf("lost committed repair result: %+v",got)}
}
