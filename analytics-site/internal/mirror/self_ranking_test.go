package mirror

import (
 "context"
 "database/sql"
 "encoding/json"
 "errors"
 "fmt"
 "net/http"
 "net/http/httptest"
 "net/url"
 "os"
 "path/filepath"
 "reflect"
 "strconv"
 "strings"
 "testing"
 "testing/fstest"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/config"
 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

func TestSelfRankingLegacyParams(t *testing.T){
 now:=time.Date(2026,11,28,15,22,33,0,tz)
 for _,tc:=range []struct{query string;start,end int64;limit,page int;offset int64;models bool}{
  {"scope=token",todayStart(now),now.Unix(),50,0,0,false},
  {"scope=token&period=last30&limit=0&include_models=true",now.AddDate(0,0,-30).Unix(),now.Unix(),0,0,0,true},
  {"scope=group&period=all&include_models=true",0,0,50,0,0,false},
  {"scope=model&period=custom&start_date=bad&end_date=bad&limit=20",todayStart(now),now.Unix(),50,0,0,false},
  {"scope=token&page=3&page_size=500&start_date=2026-11-27&end_date=2026-11-28+00%3A00%3A00",todayStart(now)-86400,todayStart(now)-1,100,3,200,false},
  {"scope=model&page=1&start_date=2026-11-27&end_date=2026-11-27",todayStart(now)-86400,todayStart(now)-1,50,1,0,false},
  {"scope=model&period=custom&start_date=2026-11-27+09%3A00%3A00&end_date=2026-11-27+09%3A00%3A01",todayStart(now)-86400+9*3600,todayStart(now)-86400+9*3600+1,50,0,0,false},
 }{
  v,_:=url.ParseQuery(tc.query);p,e:=parseSelfRequest(v,now)
  if e!=nil||p.Start!=tc.start||p.End!=tc.end||p.Limit!=tc.limit||p.Page!=tc.page||p.Offset!=tc.offset||p.IncludeModels!=tc.models{t.Fatalf("%s: %+v %v",tc.query,p,e)}
 }
 for _,raw:=range []string{"scope=user","scope=channel","scope=token&page=1","scope=token&page=1&start_date=2026-11-27&end_date=2026-11-28","scope=token&page=1&start_date=2026-11-27+01%3A00%3A00&end_date=2026-11-27"}{
  v,_:=url.ParseQuery(raw);if _,e:=parseSelfRequest(v,now);e==nil{t.Fatalf("accepted %s",raw)}
 }
}
func TestSelfRankingCoverage(t *testing.T){
 now:=time.Date(2026,11,28,12,0,0,0,tz)
 start:=todayStart(now)
 cfg:=SelfRankingConfig{SourceFrom:start-2*86400,MaxLagSeconds:300}
 m:=Manifest{Manifest:snapshot.Manifest{ID:"snap"},CoverageStart:start-2*86400,DataAsOf:now.Unix()-120}
 p:=selfRequest{Start:start,End:now.Unix()}
 q,empty,e:=selfWindow(cfg,m,p,now);if e!=nil||empty||q.End!=m.DataAsOf||q.Start!=start{t.Fatalf("%+v %v %v",q,empty,e)}
 p=selfRequest{Start:start-86400,End:start-1}
 q,empty,e=selfWindow(cfg,m,p,now);if e!=nil||empty||q.End!=start{t.Fatalf("historical closed range: %+v %v",q,e)}
 partial:=m;partial.CoverageStart=start
 if _,_,e=selfWindow(cfg,partial,p,now);!errors.Is(e,errSelfCoverage){t.Fatalf("partial coverage: %v",e)}
 if _,_,e=selfWindow(cfg,partial,selfRequest{},now);!errors.Is(e,errSelfCoverage){t.Fatalf("all without floor: %v",e)}
 stale:=m;stale.DataAsOf=now.Unix()-301
 if _,_,e=selfWindow(cfg,stale,selfRequest{Start:start,End:now.Unix()},now);!errors.Is(e,errSelfStale){t.Fatalf("stale: %v",e)}
 if _,_,e=selfWindow(cfg,m,selfRequest{Start:start,End:now.Unix()-1},now);!errors.Is(e,errSelfCoverage){t.Fatalf("incomplete explicit window: %v",e)}
 m.Bulk=&BulkCheckpoint{}
 if _,_,e=selfWindow(cfg,m,p,now);!errors.Is(e,errSelfCoverage){t.Fatal("incomplete import exposed")}
}
func TestSelfRankingAuthFailsClosed(t *testing.T){
 for _,tc:=range []struct{name,body string;status int;wantID int64;wantCode int}{
  {"success",`{"success":true,"data":{"id":42,"role":1,"status":1,"email":"never-return@example.test"}}`,200,42,200},
  {"application-denied",`{"success":false,"message":"denied"}`,200,0,200},
  {"unauthorized",`{"success":false,"message":"not logged in"}`,401,0,401},
  {"mismatch",`{"success":true,"data":{"id":43,"role":1,"status":1}}`,200,0,401},
  {"disabled",`{"success":true,"data":{"id":42,"role":1,"status":2}}`,200,0,401},
  {"malformed",`{"success":true}`,200,0,401},
  {"bad-json","not json",200,0,503},
 }{
  t.Run(tc.name,func(t *testing.T){
   upstream:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
    if r.URL.Path!="/api/user/self"||r.Method!="GET"||r.URL.RawQuery!=""||r.Header.Get("New-Api-User")!="42"||r.Header.Get("Authorization")!="Bearer fixture"||r.Header.Get("Cookie")!="session=fixture"||r.Header.Get("X-Trusted-User")!=""{t.Errorf("incorrect credential forwarding")}
    w.Header().Set("Auth-Version","fixture")
    w.WriteHeader(tc.status);_,_=w.Write([]byte(tc.body))
   }));defer upstream.Close()
   a:=&selfRankingService{authURL:upstream.URL+"/api/user/self",client:upstream.Client()}
   r:=httptest.NewRequest("GET","/api/log/self/ranking?scope=token&user_id=99",nil)
   r.Header.Set("New-Api-User","42");r.Header.Set("Authorization","Bearer fixture");r.Header.Set("Cookie","session=fixture; analytics_session=admin");r.Header.Set("X-Trusted-User","99")
   w:=httptest.NewRecorder();id,ok:=a.authenticate(w,r)
   if id!=tc.wantID||ok!=(id>0)||w.Code!=tc.wantCode||strings.Contains(w.Body.String(),"never-return"){t.Fatalf("id=%d ok=%v code=%d body=%s",id,ok,w.Code,w.Body.String())}
  })
 }
 for _,raw:=range []string{"http://example.com/api/user/self","https://user:password@example.com","http://example.com/?x=1","file:///tmp"}{if _,e:=selfAuthURL(raw);e==nil{t.Fatalf("accepted origin %s",raw)}}
 // Redirects must not forward credentials to another host.
 var leaked bool
 target:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){leaked=true}));defer target.Close()
 redirect:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){http.Redirect(w,r,target.URL,302)}));defer redirect.Close()
 cfg:=SelfRankingConfig{Enabled:true,AuthOrigin:redirect.URL,Location:tz,SourceFrom:1700000000,TrustedSites:[]string{"local"},MaxLagSeconds:300}
 a,e:=newSelfRankingService(cfg,"mirror",Source{DSN:"postgres://fixture@localhost/fixture?sslmode=disable",LocalSite:"local"});if e!=nil{t.Fatal(e)}
 r:=httptest.NewRequest("GET","/api/log/self/ranking",nil);r.Header.Set("Authorization","Bearer fixture");r.Header.Set("New-Api-User","42")
 if _,ok:=a.authenticate(httptest.NewRecorder(),r);ok||leaked{t.Fatal("redirect authenticated or leaked credentials")}
}
func TestSelfRankingWireAndCacheScope(t *testing.T){
 r:=selfRankResult{Items:[]selfRankItem{{ID:9007199254740993,Name:"fixture",selfMetrics:selfMetrics{PromptTokens:9007199254740993},ModelDetails:[]selfModelDetail{{ModelName:"m"}}}},Total:1}
 p:=selfRequest{Scope:"token",Page:1,Limit:50,IncludeModels:true}
 b,e:=json.Marshal(selfEnvelope(r,p));if e!=nil{t.Fatal(e)}
 raw:=string(b)
 for _,needle:=range []string{`"id":9007199254740993`,`"prompt_tokens":9007199254740993`,`"total_pages":1`,`"model_details":[`}{if !strings.Contains(raw,needle){t.Fatalf("missing %s: %s",needle,raw)}}
 a:=&selfRankingService{identity:"source-a"}
 full,page:=a.cacheShapes(1,p);p.Offset=50
 full2,page2:=a.cacheShapes(1,p);other,_:=a.cacheShapes(2,p)
 if full!=full2||page==page2||full==other{t.Fatal("incorrect cache scoping")}
 a.identity="source-b";f3,_:=a.cacheShapes(1,p);if f3==full{t.Fatal("source not included")}
}

func TestSelfRankingHistoricalCacheIdentity(t *testing.T){
 start:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 q:=Query{Category:"common",SnapshotID:"first",Start:start,End:start+86400}
 fact:=snapshot.File{Path:"immutable/first/common/2024-10-01/part.parquet",SHA256:"fact",Rows:10}
 state:=snapshot.File{Path:"immutable/first/rank-state/2024-10-01/state.parquet",SHA256:"state",Rows:10}
 m:=Manifest{Manifest:snapshot.Manifest{ID:"first",SchemaVersion:1,RuleVersion:RuleVersion,Timezone:"Asia/Shanghai",Files:[]snapshot.File{fact,state}}}
 key:=selfCacheQuery(m,q).SnapshotID
 next:=m;next.ID="next";next.Files=[]snapshot.File{state,fact,{Path:"immutable/next/common/2024-10-02/part.parquet",SHA256:"new",Rows:1}}
 if selfCacheQuery(next,q).SnapshotID!=key{t.Fatal("unrelated day invalidated fixed history")}
 next.Files[1].SHA256="correction"
 if selfCacheQuery(next,q).SnapshotID==key{t.Fatal("corrected day did not invalidate")}
}

// Independent expected legacy values, including global success of another
// user's request ID, exact cross-day distincts, deleted tokens, group-specific
// details, and partial-day boundaries.
func TestSelfRankingLegacyEngine(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),120*time.Second);defer cancel()
 start:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 store,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 latency:=2.0
 rows:=[]Row{
  {ID:1,CreatedAt:start+1,Type:5,RequestID:"retry",UserID:1,Username:"alice",TokenID:8,TokenName:"t",GroupName:"g1",ModelName:"m1",UseTime:&latency},
  {ID:2,CreatedAt:start+86401,Type:2,RequestID:"retry",UserID:1,Username:"alice",TokenID:8,TokenName:"t",GroupName:"g1",ModelName:"m2",Quota:20,PromptTokens:100,CompletionTokens:10,UseTime:&latency,RawOther:`{"group_ratio":2,"cache_tokens":15,"cache_creation_tokens":5}`},
  {ID:3,CreatedAt:start+86402,Type:5,RequestID:"retry",UserID:1,Username:"alice",TokenID:8,TokenName:"t",GroupName:"g2",ModelName:"m1",UseTime:&latency},
  {ID:4,CreatedAt:start+86403,Type:5,RequestID:"global",UserID:1,Username:"alice",TokenID:8,TokenName:"t",GroupName:"g1",ModelName:"m1",UseTime:&latency},
  {ID:5,CreatedAt:start+86404,Type:2,RequestID:"global",UserID:2,Username:"bob",TokenID:7,TokenName:"private",GroupName:"g1",ModelName:"private",Quota:99999,Site:"remote:站",SourceID:5},
  {ID:6,CreatedAt:start+86405,Type:5,RequestID:"failed",UserID:1,Username:"alice",TokenID:0,TokenName:"deleted",GroupName:"g2",ModelName:"m1"},
  {ID:7,CreatedAt:start+86406,Type:5,RequestID:"failed",UserID:1,Username:"alice",TokenID:0,TokenName:"deleted",GroupName:"g2",ModelName:"m1"},
  {ID:8,CreatedAt:start+86407,Type:5,UserID:1,Username:"alice",TokenID:0,TokenName:"deleted",GroupName:"g2",ModelName:"m1"},
  {ID:9,CreatedAt:start+86408,Type:2,RequestID:"new",UserID:1,Username:"alice",TokenID:8,TokenName:"t",GroupName:"g2",ModelName:"m3",Quota:5},
  {ID:10,CreatedAt:start+86409,Type:2,RequestID:"outside",UserID:1,Username:"alice",TokenID:8,TokenName:"t",GroupName:"g2",ModelName:"m3",Quota:1000},
  {ID:11,CreatedAt:start+86403,Type:1,UserID:1,Username:"alice",Quota:1000000},
 }
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=store.Apply(ctx,map[string][]Row{"common":rows},nil,start+172800,nil);if e!=nil{t.Fatal(e)}
 q:=Query{Category:"common",SnapshotID:m.ID,Start:start,End:start+86409}
 p:=selfRequest{Scope:"token",Limit:0,IncludeModels:true}
 if _,_,e=store.selfRank(ctx,m,q,1,[]string{"local"},p);!errors.Is(e,errSelfSite){t.Fatalf("uncertified global success: %v",e)}
 full,got,e:=store.selfRank(ctx,m,q,1,[]string{"local","remote:站"},p);if e!=nil{t.Fatal(e)}
 if full==nil||got.Total!=3||len(got.Items)!=3{t.Fatalf("rank: %+v",got)}
 a,b,c:=got.Items[0],got.Items[1],got.Items[2]
 if a.ID!=8||a.Group!="g1"||a.Quota!=20||a.OriginalQuota!=10||a.TotalTokens!=130||a.RequestCount!=2||a.ErrorCount!=0||a.RetrySuccessCount!=2||a.AvgUseTime!=2{t.Fatalf("g1: %+v",a)}
 if b.ID!=8||b.Group!="g2"||b.Quota!=5||b.RequestCount!=2||b.RetrySuccessCount!=1||b.ErrorCount!=0{t.Fatalf("g2: %+v",b)}
 if c.ID!=0||c.RequestCount!=2||c.ErrorCount!=2||c.ErrorRate!=100||c.RetryFailedCount!=2||c.DirectErrorCount!=1{t.Fatalf("deleted: %+v",c)}
 if len(a.ModelDetails)!=2||a.ModelDetails[0].ModelName!="m2"||a.ModelDetails[1].ModelName!="m1"||a.ModelDetails[1].RetrySuccessCount!=2||len(b.ModelDetails)!=2||len(c.ModelDetails)!=1{t.Fatalf("details: %+v",got)}
 p.Limit=1;p.Offset=1;p.Page=2
 _,page,e:=store.selfRank(ctx,m,q,1,[]string{"local","remote:站"},p)
 if e!=nil||!reflect.DeepEqual(page,selfPage(got,p)){t.Fatalf("page %+v %v",page,e)}
 for _,scope:=range []string{"model","group"}{
  _,result,e:=store.selfRank(ctx,m,q,1,[]string{"local","remote:站"},selfRequest{Scope:scope,Limit:0})
  if e!=nil{t.Fatal(e)}
  var quota int64
  for _,item:=range result.Items{quota+=item.Quota;if item.ID!=0||item.Group!=""||item.UserName!=""||len(item.ModelDetails)>0{t.Fatalf("%s: %+v",scope,item)}}
  if quota!=25{t.Fatalf("%s quota %d",scope,quota)}
 }
 if _,_,e=store.selfRank(ctx,m,q,2,[]string{"local"},selfRequest{Scope:"model",Limit:50});!errors.Is(e,errSelfSite){t.Fatalf("uncertified site: %v",e)}
 // Full-day state and narrow-fact fallback must agree on identical window.
 q.End=start+172800
 _,ranked,e:=store.selfRank(ctx,m,q,1,[]string{"local","remote:站"},selfRequest{Scope:"token",Limit:0,IncludeModels:true});if e!=nil{t.Fatal(e)}
 legacy:=m;legacy.Files=nil
 for _,file:=range m.Files{k,_,_:=pathKindDay(file.Path);if k!="rank-state"{legacy.Files=append(legacy.Files,file)}}
 _,facts,e:=store.selfRank(ctx,legacy,q,1,[]string{"local","remote:站"},selfRequest{Scope:"token",Limit:0,IncludeModels:true})
 if e!=nil||!reflect.DeepEqual(ranked,facts){t.Fatalf("state/fact parity: %+v %+v %v",ranked,facts,e)}
}

// This is an isolated Redis+DuckDB HTTP test. Docker build skips it when
// no test Redis is supplied; P1 CI explicitly provides an isolated Redis.
func TestSelfRankingHTTPRedis(t *testing.T){
 redisURL:=os.Getenv("ANALYTICS_TEST_REDIS_URL")
 if redisURL==""{t.Skip("isolated test Redis not configured")}
 ctx,cancel:=context.WithTimeout(context.Background(),120*time.Second);defer cancel()
 start:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 store,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 rows:=[]Row{{ID:1,CreatedAt:start+1,Type:2,UserID:1,Username:"alice",TokenID:1,TokenName:"a",Quota:10,ModelName:"m",GroupName:"g"},{ID:2,CreatedAt:start+2,Type:2,UserID:1,Username:"alice",TokenID:2,TokenName:"b",Quota:5,ModelName:"m",GroupName:"g"},{ID:3,CreatedAt:start+3,Type:2,UserID:2,Username:"bob",TokenID:3,TokenName:"private",Quota:999,ModelName:"private"}}
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 if _,e=store.Apply(ctx,map[string][]Row{"common":rows},nil,start+86400,nil);e!=nil{t.Fatal(e)}
 upstream:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  id:=r.Header.Get("New-Api-User")
  if r.Header.Get("Authorization")!="Bearer fixture-"+id{writeJSON(w,200,map[string]any{"success":false,"message":"denied"});return}
  writeJSON(w,200,map[string]any{"success":true,"data":map[string]any{"id":json.Number(id),"role":1,"status":1}})
 }));defer upstream.Close()
 source:=Source{DSN:"postgres://fixture@localhost/fixture?sslmode=disable",LocalSite:"local"}
 cache,e:=NewResultCache(ctx,redisURL,fmt.Sprintf("self-ranking-test-%d",time.Now().UnixNano()));if e!=nil{t.Fatal(e)};defer cache.Close()
 syncer:=NewSyncer(store,source,config.Config{},30)
 o:=Options{Mode:"mirror",Source:source,SelfRanking:SelfRankingConfig{Enabled:true,AuthOrigin:upstream.URL,Location:tz,SourceFrom:start,TrustedSites:[]string{"local"},MaxLagSeconds:300}}
 srv,e:=NewServer(o,store,syncer,cache,fstest.MapFS{});if e!=nil{t.Fatal(e)}
 srv.jobContext=ctx
 call:=func(id,token,page string)*httptest.ResponseRecorder{
  r:=httptest.NewRequest("GET","/api/log/self/ranking?scope=token&include_models=true&start_date=2024-10-01&end_date=2024-10-01&page_size=1&page="+page+"&user_id=2",nil).WithContext(ctx)
  r.Header.Set("New-Api-User",id);r.Header.Set("Authorization","Bearer "+token)
  w:=httptest.NewRecorder();srv.ServeHTTP(w,r);return w
 }
 check:=func(w *httptest.ResponseRecorder,quota,total int64){t.Helper();var got selfResponse;if w.Code!=200||json.Unmarshal(w.Body.Bytes(),&got)!=nil||!got.Success||len(got.Data)!=1||got.Data[0].Quota!=quota||got.Pagination==nil||got.Pagination.Total!=total{t.Fatalf("HTTP: %d %s",w.Code,w.Body.String())}}
 check(call("1","fixture-1","1"),10,2)
 // Warm cache must bypass both scheduling gates; auth still runs first.
 if e=store.acquire(ctx);e!=nil{t.Fatal(e)}
 check(call("1","fixture-1","2"),5,2)
 denied:=call("1","wrong","1");if !strings.Contains(denied.Body.String(),`"success":false`){t.Fatal("cache bypassed authentication")}
 store.release()
 check(call("2","fixture-2","1"),999,1)
}


func TestSelfRankingOriginalRequestIdentity(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 start:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 store,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 rows:=[]Row{}
 for i,raw:=range []string{"null",`""`,`" id "`,`"id"`,`" \t "`}{
  body:=fmt.Sprintf(`{"id":%d,"created_at":%d,"user_id":1,"username":"alice","model_name":"m","type":5,"request_id":%s}`,i+1,start+int64(i+1),raw)
  row,err:=decodeSourceRow([]byte(body),"common");if err!=nil{t.Fatal(err)}
  if e=row.Normalize("common","local",false);e!=nil{t.Fatal(e)}
  rows=append(rows,row)
 }
 success:=Row{ID:6,CreatedAt:start+6,UserID:1,Username:"alice",ModelName:"m",Type:2,RequestID:"id",Quota:10}
 if e=success.Normalize("common","local",false);e!=nil{t.Fatal(e)};rows=append(rows,success)
 m,e:=store.Apply(ctx,map[string][]Row{"common":rows},nil,start+86400,nil);if e!=nil{t.Fatal(e)}
 q:=Query{Category:"common",SnapshotID:m.ID,Start:start,End:start+86400}
 p:=selfRequest{Scope:"model",Limit:50}
 for _,end:=range []int64{start+86400,start+7}{
  q.End=end
  _,got,e:=store.selfRank(ctx,m,q,1,[]string{"local"},p)
  if e!=nil||len(got.Items)!=1{t.Fatalf("legacy raw identity: %+v %v",got,e)}
  item:=got.Items[0]
  // NULL counts as a request but not an error in the original SQL.
  // Empty is direct error; two whitespace-bearing IDs are distinct.
  if item.RequestCount!=5||item.ErrorCount!=3||item.DirectErrorCount!=1||item.RetryFailedCount!=2||item.RetrySuccessCount!=1||item.ErrorRate!=60{t.Fatalf("legacy raw counts: %+v",item)}
 }
 // An old normalized row without provenance is not silently accepted.
 old:=rows[0];old.ID=7;old.SourceID=7;old.Detail="{}";old.RowHash="old-normalized-no-provenance"
 m,e=store.Apply(ctx,map[string][]Row{"common":{old}},nil,start+86400,nil);if e!=nil{t.Fatal(e)}
 q.End=start+86400
 if _,_,e=store.selfRank(ctx,m,q,1,[]string{"local"},p);!errors.Is(e,errSelfIdentityUnknown){t.Fatalf("missing provenance: %v",e)}
 // Replaying the original source identity replaces only that event.
 fresh,e:=decodeSourceRow([]byte(fmt.Sprintf(`{"id":7,"created_at":%d,"user_id":1,"username":"alice","model_name":"m","type":5,"request_id":null}`,old.CreatedAt)),"common");if e!=nil{t.Fatal(e)}
 if e=fresh.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 m,e=store.Apply(ctx,map[string][]Row{"common":{fresh}},nil,start+86400,nil);if e!=nil{t.Fatal(e)}
 _,got,e:=store.selfRank(ctx,m,q,1,[]string{"local"},p);if e!=nil||got.Items[0].RequestCount!=6||got.Items[0].ErrorCount!=3{t.Fatalf("replay: %+v %v",got,e)}
}


// An old rank-state file can remain in the same manifest after upgrade.
// Admin's explicit original column projection must still work; self falls
// back to the immutable fact data instead of inferring missing raw IDs.
func TestSelfRankingMixedRankStateVersions(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 start:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 s,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 rows:=[]Row{
  {ID:1,CreatedAt:start+1,Type:5,UserID:1,Username:"alice",ModelName:"m",RequestID:"a"},
  {ID:2,CreatedAt:start+86401,Type:2,UserID:1,Username:"alice",ModelName:"m",RequestID:"a",Quota:10},
 }
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=s.Apply(ctx,map[string][]Row{"common":rows},nil,start+172800,nil);if e!=nil{t.Fatal(e)}
 q:=Query{Category:"common",SnapshotID:m.ID,Start:start,End:start+172800}
 admin,e:=s.RankingBundle(ctx,m,q,50);if e!=nil{t.Fatal(e)}
 p:=selfRequest{Scope:"model",Limit:50}
 _,original,e:=s.selfRank(ctx,m,q,1,[]string{"local"},p);if e!=nil{t.Fatal(e)}
 mixed:=m;mixed.Files=append([]snapshot.File(nil),m.Files...)
 converted:=0
 for i,file:=range mixed.Files{
  k,d,_:=pathKindDay(file.Path);if k!="rank-state"||d!=day(start){continue}
  oldPath:=filepath.Join(filepath.Dir(file.Path),"state-old-"+strconv.Itoa(i)+".parquet")
  if e=s.Read(ctx,func(db *sql.DB)error{
   _,err:=db.ExecContext(ctx,"COPY (SELECT "+stateColumns+" FROM read_parquet("+quote(filepath.Join(s.Root,file.Path))+")) TO "+quote(filepath.Join(s.Root,oldPath))+" (FORMAT PARQUET)")
   return err
  });e!=nil{t.Fatal(e)}
  file.Path=oldPath;file.SHA256,e=snapshot.Digest(filepath.Join(s.Root,oldPath));if e!=nil{t.Fatal(e)}
  mixed.Files[i]=file;converted++
 }
 if converted==0{t.Fatal("no old state fixture")}
 got,e:=s.RankingBundle(ctx,mixed,q,50);if e!=nil||!rankBundlesEqual(admin,got){t.Fatalf("admin mixed version mismatch %v",e)}
 _,self,e:=s.selfRank(ctx,mixed,q,1,[]string{"local"},p)
 if e!=nil||!reflect.DeepEqual(original,self){t.Fatalf("self fallback mismatch %+v %+v %v",original,self,e)}
}

func TestSelfRankingScopedPATNeverFallsBackToProfile(t *testing.T){
 for _,tc:=range []struct{name,credential,body,uid string;status,want int;allowed bool}{
  {"usage-only","Bearer nap_usage",`{"success":true,"data":{"id":42,"role":1,"status":1,"authorization":"self-ranking:v1"}}`,"42",200,200,true},
  {"usage-only-without-uid","nap_usage",`{"success":true,"data":{"id":42,"role":1,"status":1,"authorization":"self-ranking:v1"}}`,"",200,200,true},
  {"profile-only","bearer nap_profile",`{"success":false,"code":"ACCESS_TOKEN_SCOPE_DENIED","message":"do not reflect nap_profile"}`,"42",403,403,false},
  {"old-source","Bearer nap_usage",`{"success":false,"message":"missing route"}`,"42",404,401,false},
  {"profile-envelope","Bearer nap_profile",`{"success":true,"data":{"id":42,"role":100,"status":1}}`,"42",200,401,false},
  {"wrong-uid","Bearer nap_usage",`{"success":true,"data":{"id":43,"role":1,"status":1,"authorization":"self-ranking:v1"}}`,"42",200,401,false},
 }{
  t.Run(tc.name,func(t *testing.T){
   calls:=0
   upstream:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
    calls++
    if r.URL.Path!="/api/analytics/auth/self-ranking"||r.URL.RawQuery!=""||r.Header.Get("Authorization")!=tc.credential||r.Header.Get("Cookie")!=""{t.Errorf("incorrect auth request")}
    w.WriteHeader(tc.status);_,_=w.Write([]byte(tc.body))
   }));defer upstream.Close()
   a:=&selfRankingService{authURL:upstream.URL+"/api/user/self",scopedAuthURL:upstream.URL+"/api/analytics/auth/self-ranking",client:upstream.Client()}
   r:=httptest.NewRequest("GET","/api/log/self/ranking?user_id=999",nil)
   r.Header.Set("Authorization",tc.credential);r.Header.Set("New-Api-User",tc.uid);r.Header.Set("Cookie","session=fixture; analytics_session=admin")
   w:=httptest.NewRecorder();id,ok:=a.authenticate(w,r)
   if calls!=1||ok!=tc.allowed||w.Code!=tc.want||(ok&&id!=42)||strings.Contains(w.Body.String(),"nap_profile"){t.Fatalf("calls=%d id=%d ok=%v status=%d",calls,id,ok,w.Code)}
   if tc.name=="profile-only"&&!strings.Contains(w.Body.String(),"ACCESS_TOKEN_SCOPE_DENIED"){t.Fatal("scope denial code lost")}
  })
 }
}
