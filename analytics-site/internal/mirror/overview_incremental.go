package mirror

import (
 "context"
 "database/sql"
 "encoding/json"
 "errors"
 "math"
 "sort"
 "strings"
 "time"
)

const overviewPrefixShape="overview-prefix-exact-v1"
const overviewFreqLimit=10000
const overviewMaxInt=int64(1<<63-1)
var errOverviewPrefixLimit=errors.New("overview exact frequency cache budget exceeded")

type overviewFrequency struct{
 Value float64 `json:"v"`
 Count int64 `json:"n"`
}
type overviewMergeState struct{
 Sums map[string]int64 `json:"sums"`
 UseTime []overviewFrequency `json:"use_time"`
 FRT []overviewFrequency `json:"frt"`
}
func overviewSumKeys()[]string{return strings.Split(overviewSums+",success_count,unknown_count,stream_error_count",",")}
func(s *Store) readOverviewMergeState(ctx context.Context,m Manifest,q Query)(out overviewMergeState,err error){
 cond,e:=overviewCondition(q);if e!=nil{return out,e}
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{
  if e:=s.prepareOverview(ctx,db,m,q);e!=nil{return e}
  rows,e:=selectRecords(ctx,db,overviewSumQuery(cond),1);if e!=nil{return e}
  out.Sums=map[string]int64{}
  for _,key:=range overviewSumKeys(){out.Sums[key]=intValue(rows[0][key])}
  read:=func(column,extra string)([]overviewFrequency,error){
   rows,e:=db.QueryContext(ctx,"SELECT "+column+",CAST(sum(samples) AS BIGINT) FROM overview_window WHERE "+cond+extra+" AND "+column+" IS NOT NULL GROUP BY "+column+" LIMIT 10001")
   if e!=nil{return nil,e};defer rows.Close()
   freq:=[]overviewFrequency{}
   for rows.Next(){
    var f overviewFrequency
    if e=rows.Scan(&f.Value,&f.Count);e!=nil{return nil,e}
    if len(freq)>=overviewFreqLimit||f.Count<=0||math.IsInf(f.Value,0)||math.IsNaN(f.Value){return nil,errOverviewPrefixLimit}
    freq=append(freq,f)
   }
   return freq,rows.Err()
  }
  out.UseTime,e=read("use_time","");if e!=nil{return e}
  out.FRT,e=read("frt_ms"," AND is_stream");return e
 })
 return out,err
}
func overviewAdd(a,b int64)(int64,bool){
 if b>0&&a>overviewMaxInt-b||b<0&&a<(-overviewMaxInt-1)-b{return 0,false}
 return a+b,true
}
func mergeOverviewStates(a,b overviewMergeState)(Record,error){
 out:=Record{}
 for _,key:=range overviewSumKeys(){
  x,xok:=a.Sums[key];y,yok:=b.Sums[key]
  n,ok:=overviewAdd(x,y);if !xok||!yok||!ok{return nil,errOverviewPrefixLimit}
  out[key]=n
 }
 applyCacheRates(out)
 if e:=mergeOverviewFrequency(out,"use_time",[]int{1,2,4,8,16,32,64},a.UseTime,b.UseTime);e!=nil{return nil,e}
 if e:=mergeOverviewFrequency(out,"frt",[]int{100,200,500,1000,2000,5000,10000},a.FRT,b.FRT);e!=nil{return nil,e}
 return out,nil
}
func mergeOverviewFrequency(out Record,name string,bounds []int,a,b []overviewFrequency)error{
 if a==nil||b==nil||len(a)>overviewFreqLimit||len(b)>overviewFreqLimit{return errOverviewPrefixLimit}
 counts:=map[float64]int64{}
 var n int64
 for _,freq:=range [][]overviewFrequency{a,b}{
  for _,f:=range freq{
   if f.Count<=0||math.IsInf(f.Value,0)||math.IsNaN(f.Value){return errOverviewPrefixLimit}
   x,ok:=overviewAdd(counts[f.Value],f.Count);if !ok{return errOverviewPrefixLimit};counts[f.Value]=x
   n,ok=overviewAdd(n,f.Count);if !ok||n>overviewMaxInt/100{return errOverviewPrefixLimit}
  }
 }
 keys:=make([]float64,0,len(counts));for v:=range counts{keys=append(keys,v)}
 sort.Float64s(keys)
 hist:=make([]int64,len(bounds)+1)
 for _,k:=range []string{"avg","min","max","p50","p95","p99"}{out[name+"_"+k]=nil}
 var sum float64
 for _,v:=range keys{
  c:=counts[v];sum+=v*float64(c)
  i:=sort.Search(len(bounds),func(i int)bool{return v<float64(bounds[i])});hist[i]+=c
 }
 out[name+"_hist"]=hist
 if n==0{return nil}
 if math.IsNaN(sum)||math.IsInf(sum,0){return errOverviewPrefixLimit}
 out[name+"_avg"]=sum/float64(n);out[name+"_min"]=keys[0];out[name+"_max"]=keys[len(keys)-1]
 valueAt:=func(rank int64)float64{
  var cumulative int64
  for _,v:=range keys{cumulative+=counts[v];if cumulative>=rank{return v}}
  return keys[len(keys)-1]
 }
 for _,pct:=range []struct{key string;p int64}{{"p50",50},{"p95",95},{"p99",99}}{
  pos:=(n-1)*pct.p
  lo,hi:=valueAt(pos/100+1),valueAt((pos+99)/100+1)
  out[name+"_"+pct.key]=lo+(hi-lo)*float64(pos%100)/100
 }
 return nil
}

type overviewPrefixLoader func(context.Context,Query,func(context.Context)(overviewMergeState,error))(overviewMergeState,error)

// Only small exact additive/frequency states are cached. The reference path
// remains the fallback for high-cardinality latency values or cache errors.
// Request IDs and error-code distincts are always recomputed over the full
// pinned window: daily distinct counts cannot be added.
func(s *Store) statisticsHistoryWithPrefix(ctx context.Context,m Manifest,q Query,load overviewPrefixLoader)(Record,error){
 midnight:=todayStart(time.Unix(q.End,0))
 if load==nil||q.Start>=midnight||q.End<=midnight{return s.StatisticsHistory(ctx,m,q)}
 prefix,edge:=q,q
 prefix.End=midnight;prefix.Preset=""
 edge.Start=midnight;edge.Preset=""
 historical,e:=load(ctx,prefix,func(work context.Context)(overviewMergeState,error){return s.readOverviewMergeState(work,m,prefix)})
 if e==nil{
  current,err:=s.readOverviewMergeState(ctx,m,edge)
  if err==nil{
   merged,err:=mergeOverviewStates(historical,current)
   if err==nil{
    distinct,deltaErr:=s.overviewRequestDelta(ctx,m,prefix,edge)
    if deltaErr==nil{
     for k,v:=range distinct{merged[k]=v}
     merged["metric_contract"]="mirror-test-v1; site-isolated requests; parity pending"
     return merged,nil
    }
    if ctx.Err()!=nil{return nil,ctx.Err()}
    return s.statisticsWithMerged(ctx,m,q,false,merged)
   }
  }
 }
 if e:=ctx.Err();e!=nil{return nil,e}
 return s.StatisticsHistory(ctx,m,q)
}
func(s *Server) statisticsHistoryCached(ctx context.Context,m Manifest,q Query)(Record,error){
 if s.cache==nil||s.cache.client==nil{return s.store.StatisticsHistory(ctx,m,q)}
 return s.store.statisticsHistoryWithPrefix(ctx,m,q,func(work context.Context,prefix Query,compute func(context.Context)(overviewMergeState,error))(overviewMergeState,error){
  var state overviewMergeState
  key:=adminCacheQuery(m,prefix,overviewPrefixShape)
  raw,e:=s.cache.getDirect(work,key,overviewPrefixShape,func(c context.Context)(any,error){return compute(c)})
  if e!=nil{return state,e}
  e=json.Unmarshal(raw,&state)
  return state,e
 })
}
