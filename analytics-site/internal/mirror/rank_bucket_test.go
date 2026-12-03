package mirror

import(
 "context"
 "database/sql"
 "reflect"
 "testing"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)
func TestRankBucketsMatchReferenceAcrossDaysAndFilters(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),120*time.Second);defer cancel()
 start:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 s,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 rows:=[]Row{
  {ID:1,CreatedAt:start+1,Type:5,RequestID:"retry",UserID:1,Username:"alice",TokenID:1,TokenName:"t1",GroupName:"g",ChannelID:1,ModelName:"m"},
  {ID:2,CreatedAt:start+86401,Type:5,RequestID:"retry",UserID:1,Username:"alice",TokenID:2,TokenName:"t2",GroupName:"g",ChannelID:2,ModelName:"m"},
  {ID:3,CreatedAt:start+172801,Type:2,RequestID:"retry",UserID:1,Username:"alice",TokenID:2,TokenName:"t2",GroupName:"g",ChannelID:3,ModelName:"m2",Quota:15},
  {ID:4,CreatedAt:start+86402,Type:5,RequestID:"failed",UserID:2,Username:"bob",TokenID:2,TokenName:"t2",ChannelID:1,ModelName:"m"},
  {ID:5,CreatedAt:start+172802,Type:5,RequestID:"failed",UserID:2,Username:"bob",TokenID:3,TokenName:"t3",ChannelID:1,ModelName:"m"},
  {ID:6,CreatedAt:start+172803,Type:5,UserID:2,Username:"bob",TokenID:3,TokenName:"t3",ChannelID:2,ModelName:"m"},
  {ID:7,CreatedAt:start+172804,Type:2,RequestID:"retry",Site:"another",SourceID:1,UserID:3,Username:"carol",TokenID:3,TokenName:"t3",ChannelID:3,ModelName:"m",Quota:3},
  {ID:8,CreatedAt:start+86403,Type:2,RequestID:"unique",UserID:1,Username:"alice",TokenID:1,TokenName:"t1",GroupName:"g",ChannelID:1,ModelName:"m",Quota:9},
 }
 for i:=range rows{v:=float64(i+1)/3;rows[i].UseTime=&v;if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=s.Apply(ctx,map[string][]Row{"common":rows},nil,start+259200,nil);if e!=nil{t.Fatal(e)}
 legacy:=m;legacy.Files=[]snapshot.File{};for _,f:=range m.Files{k,_,_:=pathKindDay(f.Path);if k!="rank-state"{legacy.Files=append(legacy.Files,f)}}
 for _,c:=range []struct{m Manifest;q Query;b int}{
  {m,Query{Category:"common",Start:start,End:start+259200},4},
  {m,Query{Category:"common",Start:start+1,End:start+172805,Filters:map[string]string{"channel_id":"1"}},8},
  {legacy,Query{Category:"common",Start:start,End:start+259200,Filters:map[string]string{"username":"%ali%"}},4},
  {m,Query{Category:"common",Start:start,End:start+259200,Filters:map[string]string{"username":"nobody"}},4},
 }{
  want,e:=s.referenceRankBundle(ctx,c.m,c.q,200);if e!=nil{t.Fatal(e)}
  got,e:=s.rankBundleBuckets(ctx,c.m,c.q,200,c.b);if e!=nil{t.Fatal(e)}
  if !rankBundlesEqual(got,want){t.Fatalf("got %+v want %+v",got,want)}
 }
 q:=Query{Category:"common",Start:start,End:start+259200,Filters:map[string]string{"channel_id":"1"}}
 var want,got RankPage
 if e=s.Read(ctx,func(db *sql.DB)error{
  if e:=s.referenceRankingWindow(ctx,db,m,q);e!=nil{return e}
  var err error;want,err=referenceRankFromWindow(ctx,db,"token-model",200,0,2);return err
 });e!=nil{t.Fatal(e)}
 if e=s.Read(ctx,func(db *sql.DB)error{
  if e:=s.buildRankResults(ctx,db,m,q,[]string{"token-model"},2,4);e!=nil{return e}
  var err error;got,err=rankResultPage(ctx,db,"token-model",200,0);return err
 });e!=nil{t.Fatal(e)}
 if !rankPageEqual(got,want){t.Fatalf("token drilldown got %+v want %+v",got,want)}
 // Exercise the actual stable SQL path at reduced engine memory while
 // avoiding CI-runner ambient cgroup pressure as a test dependency.
 s.recovery=newMemoryRecovery(s.Root,strategyStable)
 budget:=s.Budget()
 for _,mb:=range []int{192,256,320}{
  budget.MemoryMB=mb;s.setBudget(budget)
  for _,c:=range []struct{m Manifest;q Query;b int}{
   {m,Query{Category:"common",Start:start,End:start+259200},4},
   {legacy,Query{Category:"common",Start:start+1,End:start+172805,Filters:map[string]string{"channel_id":"1"}},8},
  }{
   // Compute reference at original budget; query the exact same snapshot
   // with the stable profile and verify all fields in all five dimensions.
   refBudget:=budget;refBudget.MemoryMB=400;s.setBudget(refBudget)
   expected,e:=s.referenceRankBundle(ctx,c.m,c.q,200);if e!=nil{t.Fatal(e)}
   s.setBudget(budget)
   actual,e:=s.rankBundleBuckets(ctx,c.m,c.q,200,c.b);if e!=nil||!rankBundlesEqual(actual,expected){t.Fatalf("stable %d MB exact rank mismatch: %v",mb,e)}
  }
 }
}
func TestDailyLogPageMatchesReference(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 start:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 s,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 batches:=map[string][]Row{
 "common":{{ID:1,CreatedAt:start+86401,Type:2,Username:"alice"},{ID:2,CreatedAt:start+1,Type:2,Username:"alice"},{ID:3,CreatedAt:start+172801,Type:5,Username:"bob"},{ID:4,CreatedAt:start+86401,Type:2,Username:"alice"}},
 "login":{{ID:1,CreatedAt:start+86401,Username:"alice"},{ID:2,CreatedAt:start+1,Username:"bob"},{ID:3,CreatedAt:start+172801,Username:"alice"}},
 "drawing":{{ID:8,SubmitTime:(start+1)*1000},{ID:2,SubmitTime:(start+172801)*1000},{ID:5,SubmitTime:(start+86401)*1000}},
 "task":{{ID:8,SubmitTime:start+1},{ID:2,SubmitTime:start+172801},{ID:5,SubmitTime:start+86401}},
 }
 for k,rows:=range batches{for i:=range rows{if e=rows[i].Normalize(k,"local",false);e!=nil{t.Fatal(e)}}}
 m,e:=s.Apply(ctx,batches,nil,start+259200,nil);if e!=nil{t.Fatal(e)}
 changed:=Row{ID:1,CreatedAt:start+86401,Type:2,Username:"changed",Quota:100}
 if e=changed.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 m,e=s.Apply(ctx,map[string][]Row{"common":{changed}},nil,start+259200,nil);if e!=nil{t.Fatal(e)}
 for _,q:=range []Query{
  {Category:"common",Start:start,End:start+259200},
  {Category:"common",Start:start,End:start+259200,Filters:map[string]string{"username":"alice"}},
  {Category:"login",Start:start,End:start+259200},
  {Category:"drawing",Start:start,End:start+259200},
  {Category:"task",Start:start,End:start+259200},
 }{
  cursor:=""
  for {
   want,e:=s.referenceList(ctx,m,q,2,cursor);if e!=nil{t.Fatal(e)}
   got,e:=s.ListWithoutTotal(ctx,m,q,2,cursor);if e!=nil{t.Fatal(e)}
   if got.TotalKnown||!reflect.DeepEqual(got.Items,want.Items)||got.NextCursor!=want.NextCursor{t.Fatalf("page %s: got %+v want %+v",q.Category,got,want)}
   total,e:=s.CountLogs(ctx,m,q);if e!=nil||total!=want.Total{t.Fatalf("count %s: %d vs %d %v",q.Category,total,want.Total,e)}
   if got.NextCursor==""{break};cursor=got.NextCursor
  }
 }
}

func TestRankStageReusesUnchangedDaysAndRetainsCrossDayRetry(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 start:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 store,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 rows:=[]Row{
 {ID:1,CreatedAt:start+10,Type:5,RequestID:"retry",UserID:1,Username:"alice",ChannelID:1},
 {ID:2,CreatedAt:start+86401,Type:2,RequestID:"retry",UserID:1,Username:"alice",ChannelID:2,Quota:20},
 }
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=store.Apply(ctx,map[string][]Row{"common":rows},nil,start+86410,nil);if e!=nil{t.Fatal(e)}
 q:=Query{Category:"common",Start:start,End:m.DataAsOf}
 got,e:=store.rankBundleBuckets(ctx,m,q,50,4);if e!=nil{t.Fatal(e)}
 want,e:=store.referenceRankBundle(ctx,m,q,50);if e!=nil||!rankBundlesEqual(got,want){t.Fatalf("cold mismatch: %v",e)}
 added:=Row{ID:3,CreatedAt:start+86411,Type:2,RequestID:"new",Quota:30}
 if e=added.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 next,e:=store.Apply(ctx,map[string][]Row{"common":{added}},nil,start+86420,nil);if e!=nil{t.Fatal(e)}
 q.End=next.DataAsOf
 got,e=store.rankBundleBuckets(ctx,next,q,50,4);if e!=nil{t.Fatal(e)}
 store.engineMu.Lock();metrics:=store.engine.LastRank;store.engineMu.Unlock()
 if metrics==nil||metrics.ReusedStageChunks<1||metrics.ReusedStageBytes<=0{t.Fatalf("history not reused: %+v",metrics)}
 want,e=store.referenceRankBundle(ctx,next,q,50);if e!=nil||!rankBundlesEqual(got,want){t.Fatalf("warm mismatch: %v",e)}
 corrected:=rows[0];corrected.Quota=9;corrected.ModelName="corrected"
 if e=corrected.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 next,e=store.Apply(ctx,map[string][]Row{"common":{corrected}},nil,next.DataAsOf,nil);if e!=nil{t.Fatal(e)}
 got,e=store.rankBundleBuckets(ctx,next,q,50,4);if e!=nil{t.Fatal(e)}
 store.engineMu.Lock();metrics=store.engine.LastRank;store.engineMu.Unlock()
 if metrics==nil||metrics.ReusedStageChunks!=0{t.Fatalf("changed day reused: %+v",metrics)}
 want,e=store.referenceRankBundle(ctx,next,q,50);if e!=nil||!rankBundlesEqual(got,want){t.Fatalf("correction mismatch: %v",e)}
}

func TestRankPrefixDeltaExactAffectedRequests(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),120*time.Second);defer cancel()
 start:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 s,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 // Enable a cache reserve for the tiny forced-bucket fixture.
 budget:=s.Budget();budget.SpillMB=1024;s.setBudget(budget)
 rows:=[]Row{
 {ID:1,CreatedAt:start+10,Type:5,RequestID:"retry",UserID:1,Username:"alice",ChannelID:1},
 {ID:2,CreatedAt:start+11,Type:2,RequestID:"stable",UserID:2,Username:"bob",ChannelID:1,Quota:100},
 {ID:3,CreatedAt:start+86401,Type:2,RequestID:"retry",UserID:1,Username:"alice",ChannelID:2,Quota:7},
 {ID:4,CreatedAt:start+86402,Type:5,RequestID:"new",UserID:3,Username:"carol",ChannelID:1},
 }
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=s.Apply(ctx,map[string][]Row{"common":rows},nil,start+86410,nil);if e!=nil{t.Fatal(e)}
 q:=Query{Category:"common",Start:start,End:m.DataAsOf,Filters:map[string]string{"channel_id":"1"}}
 compare:=func(m Manifest){
  got,e:=s.rankBundleBuckets(ctx,m,q,50,4);if e!=nil{t.Fatal(e)}
  want,e:=s.referenceRankBundle(ctx,m,q,50);if e!=nil||!rankBundlesEqual(got,want){t.Fatalf("delta mismatch: %+v %+v %v",got,want,e)}
 }
 compare(m)
 if s.EngineStatus(m).LastRank.DeltaBuckets==0{t.Fatal("prefix delta not exercised")}
 extra:=Row{ID:5,CreatedAt:start+86411,Type:2,RequestID:"new",UserID:3,Username:"carol",ChannelID:2,Quota:15}
 if e=extra.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 next,e:=s.Apply(ctx,map[string][]Row{"common":{extra}},nil,start+86420,nil);if e!=nil{t.Fatal(e)}
 q.End=next.DataAsOf;compare(next)
 if s.EngineStatus(next).LastRank.ReusedPrefixBuckets==0{t.Fatal("prefix partials not reused")}
 changed:=rows[0];changed.RequestID="changed";if e=changed.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 next,e=s.Apply(ctx,map[string][]Row{"common":{changed}},nil,next.DataAsOf,nil);if e!=nil{t.Fatal(e)}
 compare(next);if s.EngineStatus(next).LastRank.ReusedPrefixBuckets!=0{t.Fatal("changed prefix reused")}
}
