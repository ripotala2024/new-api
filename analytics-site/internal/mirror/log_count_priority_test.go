package mirror

import (
 "context"
 "encoding/json"
 "net/http"
 "net/http/httptest"
 "testing"
 "time"
)

// Exercise the actual DuckDB count path and HTTP pagination together.
// The phase reporter pauses each real count slice while its engine is held;
// old whole-window Read would prevent the next page until all days finish.
func TestBackgroundLogCountYieldsToPage(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 start:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 store,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 rows:=[]Row{{ID:1,CreatedAt:start+1,Type:2,Username:"alice"},{ID:2,CreatedAt:start+86401,Type:2,Username:"alice"},{ID:3,CreatedAt:start+2*86400+1,Type:2,Username:"alice"},{ID:4,CreatedAt:start+2*86400+2,Type:2,Username:"bob"}}
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=store.Apply(ctx,map[string][]Row{"common":rows},nil,start+3*86400,nil);if e!=nil{t.Fatal(e)}
 q,e:=Resolve(m,Query{Category:"common",Start:start,End:start+3*86400,Filters:map[string]string{"username":"alice"}});if e!=nil{t.Fatal(e)}
 first,e:=store.ListWithoutTotal(ctx,m,q,1,"");if e!=nil||first.NextCursor==""||len(first.Items)!=1{t.Fatalf("first page %+v %v",first,e)}
 srv:=&Server{store:store,jobs:NewQueryJobs(),queries:map[string]storedQuery{"fixture":{Q:q,Expires:time.Now().Add(time.Minute)}}}
 entered:=make(chan struct{});allowFirst:=make(chan struct{})
 second:=make(chan struct{});allowSecond:=make(chan struct{})
 countCtx:=context.WithValue(ctx,phaseKey{},phaseReporter(func(phase string,done,total int){
  if phase!="log_count"{return}
  switch done{
  case 0:select{case <-entered:default:close(entered);select{case <-allowFirst:case <-ctx.Done():}}
  case 1:select{case <-second:default:close(second);select{case <-allowSecond:case <-ctx.Done():}}
  }
 }))
 type result struct{n int64;e error}
 counted:=make(chan result,1)
 go func(){n,e:=store.CountLogs(countCtx,m,q);counted<-result{n,e}}()
 select{case <-entered:case <-ctx.Done():t.Fatal("count did not enter engine")}
 req:=httptest.NewRequest(http.MethodGet,"/queries/fixture/logs?include_total=0&limit=1&cursor="+first.NextCursor,nil).WithContext(ctx)
 req.SetPathValue("id","fixture");req.SetPathValue("operation","logs")
 w:=httptest.NewRecorder();pageDone:=make(chan struct{})
 go func(){srv.query(w,req);close(pageDone)}()
 deadline:=time.Now().Add(3*time.Second)
 for store.waiting.Load()==0&&time.Now().Before(deadline){time.Sleep(time.Millisecond)}
 if store.waiting.Load()==0{t.Fatal("page never waited on occupied engine")}
 close(allowFirst)
 select{
 case <-pageDone:
  if w.Code!=200{t.Fatalf("page blocked or failed: %d %s",w.Code,w.Body.String())}
 case <-time.After(6*time.Second):t.Fatal("count did not yield to the real page")
 }
 var response struct{Data LogPage `json:"data"`}
 if e=json.Unmarshal(w.Body.Bytes(),&response);e!=nil||len(response.Data.Items)!=1||intValue(response.Data.Items[0]["id"])!=2||response.Data.TotalKnown{t.Fatalf("incorrect next page %+v %v",response,e)}
 select{case <-second:case <-ctx.Done():t.Fatal("count did not resume")}
 select{case <-counted:t.Fatal("count unexpectedly finished before all days");default:}
 close(allowSecond)
 select{case got:=<-counted:if got.e!=nil||got.n!=3{t.Fatalf("exact count %+v",got)};case <-ctx.Done():t.Fatal("count did not finish")}
}
func TestCountSlicePrioritizesQueuedReaderAndCancellation(t *testing.T){
 store:=&Store{gate:make(chan struct{},1)}
 ctx,cancel:=context.WithTimeout(context.Background(),3*time.Second);defer cancel()
 if e:=store.acquire(ctx);e!=nil{t.Fatal(e)}
 foreground:=make(chan error,1);background:=make(chan error,1)
 go func(){foreground<-store.acquire(ctx)}()
 until:=time.Now().Add(time.Second)
 for store.waiting.Load()==0&&time.Now().Before(until){time.Sleep(time.Millisecond)}
 if store.waiting.Load()==0{t.Fatal("foreground did not enqueue")}
 go func(){background<-store.acquireCountSlice(ctx)}()
 store.release()
 select{case e:=<-foreground:if e!=nil{t.Fatal(e)};case <-background:t.Fatal("count bypassed foreground");case <-ctx.Done():t.Fatal(ctx.Err())}
 select{case <-background:t.Fatal("count overlapped foreground");default:}
 store.release()
 select{case e:=<-background:if e!=nil{t.Fatal(e)};case <-ctx.Done():t.Fatal(ctx.Err())}
 store.release()
 canceled,stop:=context.WithCancel(ctx);stop()
 if e:=store.acquireCountSlice(canceled);e!=context.Canceled||len(store.gate)!=0{t.Fatal("canceled count took slot",e)}
}

func TestLogCountDayLoaderReusesUnchangedHistory(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 start:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 store,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 rows:=[]Row{{ID:1,CreatedAt:start+1,Type:2,Username:"alice"},{ID:2,CreatedAt:start+86401,Type:2,Username:"alice"},{ID:3,CreatedAt:start+86402,Type:2,Username:"bob"}}
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=store.Apply(ctx,map[string][]Row{"common":rows},nil,start+86410,nil);if e!=nil{t.Fatal(e)}
 q:=Query{SnapshotID:m.ID,Category:"common",Start:start,End:m.DataAsOf,Filters:map[string]string{"username":"alice"}}
 cache:=map[string]int64{};keys:=&ResultCache{prefix:"fixture:"}
 scans:=0
 run:=func(m Manifest,q Query)(int64,error){return store.countLogsWithDays(ctx,m,q,func(work context.Context,daily Query,compute func(context.Context)(int64,error))(int64,error){
  key:=keys.key(adminCacheQuery(m,daily,logDayCountShape),logDayCountShape)
  if n,ok:=cache[key];ok{return n,nil}
  scans++;n,e:=compute(work);if e==nil&&daily.End-daily.Start==86400{cache[key]=n};return n,e
 })}
 n,e:=run(m,q);if e!=nil||n!=2||scans!=2{t.Fatalf("first=%d scans=%d err=%v",n,scans,e)}
 row:=Row{ID:4,CreatedAt:start+86415,Type:2,Username:"alice"}
 if e=row.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 next,e:=store.Apply(ctx,map[string][]Row{"common":{row}},nil,start+86420,nil);if e!=nil{t.Fatal(e)}
 q.SnapshotID=next.ID;q.End=next.DataAsOf
 n,e=run(next,q);if e!=nil||n!=3||scans!=3{t.Fatalf("second=%d scans=%d err=%v",n,scans,e)}
 want,e:=store.CountLogs(ctx,next,q);if e!=nil||want!=n{t.Fatalf("reference=%d cached=%d err=%v",want,n,e)}
}
