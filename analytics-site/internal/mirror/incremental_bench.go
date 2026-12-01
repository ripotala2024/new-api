package mirror

import(
 "bytes"
 "context"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "math"
 "os"
 "reflect"
 "time"
)
type incrementalBenchRun struct{
 SnapshotID string `json:"snapshot_id"`
 Stage string `json:"stage"`
 Operation string `json:"operation"`
 ElapsedMS int64 `json:"elapsed_ms"`
 OK bool `json:"ok"`
 Error string `json:"error,omitempty"`
 Sample rankBenchSample `json:"sample"`
 Rank *RankWorkMetrics `json:"rank,omitempty"`
 PrefixHits int `json:"prefix_hits,omitempty"`
 DayCountHits int `json:"day_count_hits,omitempty"`
}
func normalizeBenchValue(v any)(any,error){
 b,e:=json.Marshal(v);if e!=nil{return nil,e}
 d:=json.NewDecoder(bytes.NewReader(b));d.UseNumber()
 var out any;e=d.Decode(&out);return out,e
}
func benchValueEqual(a,b any)bool{
 switch x:=a.(type){
 case json.Number:
  y,ok:=b.(json.Number);if !ok{return false}
  i,ie:=x.Int64();j,je:=y.Int64()
  if ie==nil&&je==nil{return i==j}
  xf,e1:=x.Float64();yf,e2:=y.Float64()
  return e1==nil&&e2==nil&&math.Abs(xf-yf)<=1e-8*math.Max(1,math.Abs(yf))
 case map[string]any:
  y,ok:=b.(map[string]any);if !ok||len(x)!=len(y){return false}
  for k,v:=range x{w,ok:=y[k];if !ok||!benchValueEqual(v,w){return false}};return true
 case []any:
  y,ok:=b.([]any);if !ok||len(x)!=len(y){return false}
  for i,v:=range x{if !benchValueEqual(v,y[i]){return false}};return true
 default:return reflect.DeepEqual(a,b)
 }
}
func benchRecordEqual(a,b Record)bool{
 x,e:=normalizeBenchValue(a);if e!=nil{return false};y,e:=normalizeBenchValue(b);if e!=nil{return false}
 return benchValueEqual(x,y)
}
// Both snapshots must be available in the pinned ancestry of the read-only
// mirror. One process and one separate scratch root preserve cache state.
// Each reference uses the same pinned query and does not mutate cache state.
func runIncrementalBench(parent context.Context,s *Store,previous,current Manifest,q Query,scratch string,budget EngineBudget,buckets,limit int,timeout time.Duration,out io.Writer)error{
 midnight:=todayStart(time.Unix(q.End,0))
 if previous.ID==current.ID||previous.Sequence>=current.Sequence||previous.Bulk!=nil||current.Bulk!=nil||q.End<=previous.DataAsOf||q.End>current.DataAsOf||previous.DataAsOf<=midnight||todayStart(time.Unix(previous.DataAsOf,0))!=midnight||q.Start>=midnight||q.Start<previous.CoverageStart||q.Start<current.CoverageStart{return errors.New("incremental benchmark requires two covered snapshots with advancing same-day boundaries")}
 dir,e:=os.MkdirTemp(scratch,"analytics-incremental-bench-");if e!=nil{return e}
 defer os.RemoveAll(dir)
 s.WorkRoot=dir
 runs:=[]incrementalBenchRun{}
 parity:=map[string]bool{}
 prefixStates:=map[string]overviewMergeState{}
 dayCounts:=map[string]int64{}
 keyer:=&ResultCache{prefix:"bench:"}
 run:=func(m Manifest,stage,op string,work func(context.Context,*incrementalBenchRun)error)error{
  ctx,cancel:=context.WithTimeout(parent,timeout);defer cancel()
  r:=incrementalBenchRun{SnapshotID:m.ID,Stage:stage,Operation:op}
  stop:=make(chan struct{});samples:=make(chan rankBenchSample,1);go sampleRankBench(dir,stop,samples)
  started:=time.Now()
  e:=work(ctx,&r)
  r.ElapsedMS=time.Since(started).Milliseconds();close(stop);r.Sample=<-samples
  r.OK=e==nil;if e!=nil{r.Error=queryError(e)}
  if op=="rankings"&&stage!="reference"{r.Rank=s.EngineStatus(m).LastRank}
  runs=append(runs,r);return e
 }
 allOK:=true
 for _,m:=range []Manifest{previous,current}{
  window:=q;window.SnapshotID=m.ID;window.Preset=""
  stage:="old-cold";if m.ID==previous.ID{window.End=previous.DataAsOf}else{stage="new-warm"}
  var gotRank,wantRank map[string]RankPage
  var gotOverview,wantOverview Record
  var gotCount,wantCount int64
  a:=run(m,stage,"rankings",func(ctx context.Context,r *incrementalBenchRun)error{var e error;gotRank,e=s.rankBundleBuckets(ctx,m,window,limit,buckets);return e})
  b:=run(m,"reference","rankings",func(ctx context.Context,r *incrementalBenchRun)error{var e error;wantRank,e=s.referenceRankBundle(ctx,m,window,limit);return e})
  parity[stage+"/rankings"]=a==nil&&b==nil&&rankBundlesEqual(gotRank,wantRank)
  a=run(m,stage,"overview",func(ctx context.Context,r *incrementalBenchRun)error{
   var e error
   gotOverview,e=s.statisticsHistoryWithPrefix(ctx,m,window,func(work context.Context,prefix Query,compute func(context.Context)(overviewMergeState,error))(overviewMergeState,error){
    key:=keyer.key(adminCacheQuery(m,prefix,overviewPrefixShape),overviewPrefixShape)
    if state,ok:=prefixStates[key];ok{r.PrefixHits++;return state,nil}
    state,e:=compute(work);if e==nil{prefixStates[key]=state};return state,e
   });return e
  })
  b=run(m,"reference","overview",func(ctx context.Context,r *incrementalBenchRun)error{var e error;wantOverview,e=s.StatisticsHistory(ctx,m,window);return e})
  parity[stage+"/overview"]=a==nil&&b==nil&&benchRecordEqual(gotOverview,wantOverview)
  a=run(m,stage,"log-count",func(ctx context.Context,r *incrementalBenchRun)error{
   var e error
   gotCount,e=s.countLogsWithDays(ctx,m,window,func(work context.Context,daily Query,compute func(context.Context)(int64,error))(int64,error){
    key:=keyer.key(adminCacheQuery(m,daily,logDayCountShape),logDayCountShape)
    if v,ok:=dayCounts[key];ok{r.DayCountHits++;return v,nil}
    n,e:=compute(work);if e==nil&&daily.End-daily.Start==86400{dayCounts[key]=n};return n,e
   });return e
  })
  b=run(m,"reference","log-count",func(ctx context.Context,r *incrementalBenchRun)error{var e error;wantCount,e=s.CountLogs(ctx,m,window);return e})
  parity[stage+"/log-count"]=a==nil&&b==nil&&gotCount==wantCount
  if parent.Err()!=nil{break}
 }
 for _,ok:=range parity{allOK=allOK&&ok}
 allOK=allOK&&len(parity)==6
 report:=map[string]any{"previous_snapshot":previous.ID,"snapshot_id":current.ID,"start":q.Start,"previous_end":previous.DataAsOf,"end_exclusive":q.End,"budget":budget,"limit":limit,"runs":runs,"parity":parity,"ok":allOK,"notes":"Local cache only, no PG or Redis. Overview excludes live RPM/TPM. Ranking comparison covers all five first pages and group totals, not all export rows. Samples are not hard peaks; OS cache is not flushed."}
 enc:=json.NewEncoder(out);enc.SetIndent("","  ");if e=enc.Encode(report);e!=nil{return e}
 if !allOK{return fmt.Errorf("incremental benchmark failed; inspect JSON report")}
 return nil
}
