package mirror

import (
 "context"
 "encoding/json"
 "math"
 "reflect"
 "strings"
 "testing"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)
func overviewBoolPtr(v bool)*bool{return &v}
func overviewFloatPtr(v float64)*float64{return &v}
func equalOverview(t *testing.T,got,want Record){
 t.Helper()
 normalize:=func(v Record)map[string]any{
  b,e:=json.Marshal(v);if e!=nil{t.Fatal(e)}
  var out map[string]any;if e=json.Unmarshal(b,&out);e!=nil{t.Fatal(e)};return out
 }
 a,b:=normalize(got),normalize(want)
 if len(a)!=len(b){t.Fatalf("different metric keys: %+v %+v",a,b)}
 for key,expected:=range b{
  actual,ok:=a[key];if !ok{t.Fatal("missing "+key)}
  if x,ok:=expected.(float64);ok{
   y,ok:=actual.(float64);if !ok||math.Abs(x-y)>1e-8*(1+math.Abs(x)){t.Fatalf("%s: got %v want %v",key,actual,expected)}
  }else if !reflect.DeepEqual(actual,expected){t.Fatalf("%s: got %+v want %+v",key,actual,expected)}
 }
}
func TestOverviewExactAcrossFullBoundaryLegacyAndRevisions(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),120*time.Second);defer cancel()
 from:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 s,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 rows:=[]Row{
  {ID:1,CreatedAt:from+86399,Type:5,RequestID:"retry",Username:"a'lice",ChannelID:1,ModelName:"m",UseTime:overviewFloatPtr(.5),RawOther:"{\"status_code\":429}"},
  {ID:2,CreatedAt:from+86401,Type:2,RequestID:"retry",Username:"a'lice",ChannelID:2,ModelName:"m",Quota:12,PromptTokens:10,UseTime:overviewFloatPtr(1),FrtMS:overviewFloatPtr(100),IsStream:true},
  {ID:3,CreatedAt:from+86402,Type:2,RequestID:"same",Username:"a'lice",ChannelID:2,ModelName:"m",Quota:3,PromptTokens:2,UseTime:overviewFloatPtr(2),FrtMS:overviewFloatPtr(200),IsStream:true},
  {ID:4,CreatedAt:from+86403,Type:2,RequestID:"same",Username:"a'lice",ChannelID:2,ModelName:"m",Quota:4,PromptTokens:3,UseTime:overviewFloatPtr(2),FrtMS:overviewFloatPtr(200),IsStream:true},
  {ID:5,CreatedAt:from+86404,Type:5,RequestID:"retry",Username:"a'lice",ChannelID:1,ModelName:"m",RawOther:"{\"status_code\":429}"},
  {ID:6,CreatedAt:from+172801,Type:2,Username:"bob",ModelName:"other",Quota:7,UseTime:overviewFloatPtr(9)},
  {ID:7,CreatedAt:from+172802,Type:1,Username:"bob",Quota:2},
  {ID:8,CreatedAt:from+172803,Type:2,Username:"bob",ModelName:"other",Quota:8,UseTime:overviewFloatPtr(21),FrtMS:overviewFloatPtr(1900),IsStream:true,StreamError:overviewBoolPtr(true)},
 }
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=s.Apply(ctx,map[string][]Row{"common":rows},nil,from+172850,nil);if e!=nil{t.Fatal(e)}
 coverage:=derivedCoverage(m,from,m.DataAsOf)
 if coverage.FactDays!=3||coverage.RankDays!=3||coverage.OverviewDays!=3||len(coverage.Missing)!=0{t.Fatalf("%+v",coverage)}
 legacy:=m;legacy.Files=[]snapshot.File{}
 for _,f:=range m.Files{k,_,_:=pathKindDay(f.Path);if k!="overview-state"{legacy.Files=append(legacy.Files,f)}}
 for _,q:=range []Query{
  {Category:"common",Start:from,End:m.DataAsOf},
  {Category:"common",Start:from+86390,End:m.DataAsOf,Filters:map[string]string{"username":"a'lice"}},
  {Category:"common",Start:from+86401,End:from+86404,Filters:map[string]string{"model_name":"m"}},
  {Category:"common",Start:from,End:m.DataAsOf,Filters:map[string]string{"type":"5"}},
  {Category:"common",Start:from,End:m.DataAsOf,Filters:map[string]string{"stream_status":"error"}},
  {Category:"common",Start:from,End:m.DataAsOf,Filters:map[string]string{"username":"missing"}},
 }{
  want,e:=s.statisticsReference(ctx,m,q);if e!=nil{t.Fatal(e)}
  got,e:=s.Statistics(ctx,m,q);if e!=nil{t.Fatalf("mixed: %v",e)};equalOverview(t,got,want)
  raw,e:=s.Statistics(ctx,legacy,q);if e!=nil{t.Fatalf("legacy: %v",e)};equalOverview(t,raw,want)
 }
 changed:=rows[2];changed.Quota=99;if e=changed.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 dirty,e:=s.applyWithCoverage(ctx,map[string][]Row{"common":{changed}},m.Progress,m.DataAsOf,nil,nil,applyOptions{Budget:s.Budget(),DeferRank:true})
 if e!=nil{t.Fatal(e)}
 if hasDerivedDay(dirty,"overview-state",day(changed.CreatedAt))||hasDerivedDay(dirty,"rank-state",day(changed.CreatedAt)){t.Fatal("stale preaggregation remained visible")}
 q:=Query{Category:"common",Start:from,End:m.DataAsOf}
 want,e:=s.statisticsReference(ctx,dirty,q);if e!=nil{t.Fatal(e)}
 got,e:=s.Statistics(ctx,dirty,q);if e!=nil{t.Fatal(e)};equalOverview(t,got,want)
 repaired,e:=s.applyWithCoverage(ctx,nil,dirty.Progress,dirty.DataAsOf,nil,nil,applyOptions{Budget:s.Budget(),RebuildDay:day(changed.CreatedAt)})
 if e!=nil{t.Fatal(e)}
 if len(missingDerivedDays(repaired,from,m.DataAsOf))!=0{t.Fatal("missing state after local rebuild")}
 got,e=s.Statistics(ctx,repaired,q);if e!=nil{t.Fatal(e)};equalOverview(t,got,want)
 if repaired.DataAsOf!=m.DataAsOf||repaired.CoverageStart!=m.CoverageStart{t.Fatal("rebuild changed watermarks")}
}
func TestOverviewPredicateLiteral(t *testing.T){
 got,e:=bindOverviewPredicate("created_at >= ? AND username = ?",[]any{int64(123),"a' OR 1=1 -- ?"})
 if e!=nil||!strings.Contains(got,"username = 'a'' OR 1=1 -- ?'"){t.Fatalf("%s %v",got,e)}
 if _,e=bindOverviewPredicate("x=?",[]any{true});e==nil{t.Fatal("unsupported argument accepted")}
}

func TestOverviewPrefixMergeRetainsCrossDayDistinctAndExactPercentiles(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 from:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 store,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 rows:=[]Row{
 {ID:1,CreatedAt:from+10,Type:5,RequestID:"retry",RawOther:"{\"status_code\":429}"},
 {ID:2,CreatedAt:from+20,Type:2,RequestID:"same",Quota:9,PromptTokens:100,UseTime:overviewFloatPtr(1),FrtMS:overviewFloatPtr(100),IsStream:true},
 {ID:3,CreatedAt:from+86401,Type:2,RequestID:"retry",Quota:7,PromptTokens:50,UseTime:overviewFloatPtr(5),FrtMS:overviewFloatPtr(400),IsStream:true},
 {ID:4,CreatedAt:from+86402,Type:2,RequestID:"same",Quota:3,UseTime:overviewFloatPtr(2)},
 }
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=store.Apply(ctx,map[string][]Row{"common":rows},nil,from+86410,nil);if e!=nil{t.Fatal(e)}
 cache:=map[string]overviewMergeState{};keys:=&ResultCache{prefix:"test:"};computations:=0
 run:=func(m Manifest,q Query)(Record,error){return store.statisticsHistoryWithPrefix(ctx,m,q,func(work context.Context,prefix Query,compute func(context.Context)(overviewMergeState,error))(overviewMergeState,error){
  key:=keys.key(adminCacheQuery(m,prefix,overviewPrefixShape),overviewPrefixShape)
  if state,ok:=cache[key];ok{return state,nil}
  computations++;state,e:=compute(work);if e==nil{cache[key]=state};return state,e
 })}
 q:=Query{SnapshotID:m.ID,Category:"common",Start:from,End:m.DataAsOf}
 got,e:=run(m,q);if e!=nil{t.Fatal(e)}
 want,e:=store.StatisticsHistory(ctx,m,q);if e!=nil{t.Fatal(e)};equalOverview(t,got,want)
 if computations!=1{t.Fatal("expected one prefix build")}
 extra:=Row{ID:5,CreatedAt:from+86411,Type:2,RequestID:"new",UseTime:overviewFloatPtr(10)}
 if e=extra.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 next,e:=store.Apply(ctx,map[string][]Row{"common":{extra}},nil,from+86420,nil);if e!=nil{t.Fatal(e)}
 q.SnapshotID=next.ID;q.End=next.DataAsOf
 got,e=run(next,q);if e!=nil{t.Fatal(e)}
 want,e=store.StatisticsHistory(ctx,next,q);if e!=nil{t.Fatal(e)};equalOverview(t,got,want)
 if computations!=1{t.Fatal("unchanged history rebuilt after current day update")}
 q.Filters=map[string]string{"type":"5"}
 got,e=run(next,q);if e!=nil{t.Fatal(e)}
 want,e=store.StatisticsHistory(ctx,next,q);if e!=nil{t.Fatal(e)};equalOverview(t,got,want)
 if computations!=2{t.Fatal("different filter reused prefix")}
}

func TestOverviewExactRequestIndexReusesPrefix(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 from:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 s,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 rows:=[]Row{
 {ID:1,CreatedAt:from+10,Type:5,RequestID:"retry",RawOther:"{\"status_code\":429}"},
 {ID:2,CreatedAt:from+20,Type:2,RequestID:"same"},
 {ID:3,CreatedAt:from+86401,Type:2,RequestID:"retry"},
 {ID:4,CreatedAt:from+86402,Type:5,RequestID:"same",RawOther:"{\"status_code\":429}"},
 }
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=s.Apply(ctx,map[string][]Row{"common":rows},nil,from+86410,nil);if e!=nil{t.Fatal(e)}
 prefix:=Query{Category:"common",Start:from,End:from+86400}
 edge:=Query{Category:"common",Start:prefix.End,End:m.DataAsOf}
 check:=func(m Manifest){
  got,e:=s.overviewRequestDelta(ctx,m,prefix,edge);if e!=nil{t.Fatal(e)}
  q:=prefix;q.End=edge.End
  want,e:=s.StatisticsHistory(ctx,m,q);if e!=nil{t.Fatal(e)}
  equalOverview(t,got,Record{"total":want["total"],"failed_count":want["failed_count"],"error_codes":want["error_codes"]})
 }
 check(m);first:=s.overviewIndex
 extra:=Row{ID:5,CreatedAt:from+86411,Type:5,RequestID:"retry",RawOther:"{\"status_code\":429}"}
 if e=extra.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 next,e:=s.Apply(ctx,map[string][]Row{"common":{extra}},nil,from+86420,nil);if e!=nil{t.Fatal(e)}
 edge.End=next.DataAsOf;check(next)
 if s.overviewIndex!=first{t.Fatal("unchanged membership index rebuilt")}
 changed:=rows[0];changed.RequestID="changed";if e=changed.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 next,e=s.Apply(ctx,map[string][]Row{"common":{changed}},nil,next.DataAsOf,nil);if e!=nil{t.Fatal(e)}
 check(next);if s.overviewIndex==first{t.Fatal("historical correction reused index")}
}
