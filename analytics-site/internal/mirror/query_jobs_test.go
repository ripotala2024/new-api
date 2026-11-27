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
