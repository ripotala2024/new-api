package mirror

import (
 "context"
 "encoding/json"
 "net/http"
 "net/http/httptest"
 "testing"
 "time"
)

// Exercise the real log HTTP handler while a manual warm holds Store.gate.
// The warm's callback stands in for a cancellable DuckDB computation; the
// actual log page uses the normal Store.Read and pinned Parquet query path.
func TestLogHTTPPreemptsManualWarm(t *testing.T) {
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 start:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 store,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 row:=Row{ID:1,CreatedAt:start+1,Type:2,Username:"fixture"}
 if e=row.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 m,e:=store.Apply(ctx,map[string][]Row{"common":{row}},nil,start+10,nil);if e!=nil{t.Fatal(e)}
 q,e:=Resolve(m,Query{Category:"common",Start:start,End:start+10});if e!=nil{t.Fatal(e)}
 srv:=&Server{store:store,jobs:NewQueryJobs(),queries:map[string]storedQuery{"fixture":{Q:q,Expires:time.Now().Add(time.Minute)}}}
 entered:=make(chan struct{})
 interrupted:=make(chan struct{})
 warm,e:=srv.jobs.Start(ctx,"manual","warm",m.ID,time.Minute,func(ctx context.Context)(json.RawMessage,error){
  if e:=store.acquire(ctx);e!=nil{return nil,e}
  defer store.release()
  close(entered)
  <-ctx.Done()
  close(interrupted)
  return nil,ctx.Err()
 })
 if e!=nil{t.Fatal(e)}
 select{case <-entered:case <-ctx.Done():t.Fatal(ctx.Err())}
 request:=httptest.NewRequest(http.MethodGet,"/queries/fixture/logs?include_total=0",nil).WithContext(ctx)
 request.SetPathValue("id","fixture")
 request.SetPathValue("operation","logs")
 recorder:=httptest.NewRecorder()
 done:=make(chan struct{})
 go func(){srv.query(recorder,request);close(done)}()
 select{case <-interrupted:case <-time.After(2*time.Second):t.Fatal("log request did not cancel manual warm")}
 select{case <-done:case <-time.After(15*time.Second):t.Fatal("log request failed to obtain released engine slot")}
 if recorder.Code!=http.StatusOK{t.Fatalf("log HTTP %d: %s",recorder.Code,recorder.Body.String())}
 var response struct{Data LogPage `json:"data"`}
 if e=json.Unmarshal(recorder.Body.Bytes(),&response);e!=nil{t.Fatal(e)}
 if len(response.Data.Items)!=1||intValue(response.Data.Items[0]["id"])!=1||response.Data.TotalKnown{t.Fatalf("incorrect first page: %+v",response.Data)}
 job:=awaitJob(t,srv.jobs,warm.ID,func(v QueryJob)bool{return v.State=="canceled"})
 if job.Error!="WARM_PREEMPTED"{t.Fatalf("incorrect warm outcome: %+v",job)}
}
