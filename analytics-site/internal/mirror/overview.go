package mirror

import (
 "context"
 "database/sql"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "sort"
 "strconv"
 "strings"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

// All filters accepted by commonFilters are preserved. Latency values remain
// exact (not sketches or daily percentile averages); repeated equal rows are
// collapsed with a multiplicity. No IP/detail/UA/receipt payload in this state.
const overviewKeys = "request_key,username,token_name,group_name,model_name,channel_id,type,is_stream,stream_error,status_code,use_time,frt_ms"
const overviewRawSums = "quota,prompt_tokens,completion_tokens,cache_tokens,cache_creation_tokens"
const overviewSums = overviewRawSums+","+cacheUsageColumns
const overviewColumns = overviewKeys+","+overviewSums+",samples"
const overviewProjection = "site,source_id,created_at,request_id,username,token_name,group_name,model_name,channel_id,type,is_stream,stream_error,status_code,use_time,frt_ms,"+overviewRawSums+",detail"
const overviewWindowColumns = "request_key,type,is_stream,stream_error,status_code,use_time,frt_ms,"+overviewSums+",samples"

func overviewSelect(base,predicate string)string{
 sums:=[]string{}
 for _,k:=range strings.Split(overviewSums,","){sums=append(sums,"CAST(coalesce(sum("+k+"),0) AS BIGINT) AS "+k)}
 return "SELECT "+overviewKeys+","+strings.Join(sums,",")+",count(*) AS samples FROM (SELECT *, "+requestKey+" AS request_key FROM "+cacheUsageRows(base)+" WHERE type<>7"+predicate+") GROUP BY "+overviewKeys
}

func removeOverviewDay(m *Manifest,d string){
 kept:=make([]snapshot.File,0,len(m.Files))
 for _,f:=range m.Files{k,dd,ok:=pathKindDay(f.Path);if !(ok&&k=="overview-state"&&dd==d){kept=append(kept,f)}}
 m.Files=kept
}
func hasDerivedDay(m Manifest,kind,d string)bool{
 for _,f:=range m.Files{k,dd,ok:=pathKindDay(f.Path);if ok&&k==kind&&dd==d{return true}}
 return false
}
type DerivedCoverage struct{
 FactDays int `json:"fact_days"`
 RankDays int `json:"rank_days"`
 OverviewDays int `json:"overview_days"`
 Missing []string `json:"missing_days"`
}
func derivedCoverage(m Manifest,from,to int64)DerivedCoverage{
 facts,rank,overview:=map[string]bool{},map[string]bool{},map[string]bool{}
 for _,f:=range m.Files{
  k,d,ok:=pathKindDay(f.Path);if !ok||d<day(from)||d>day(to-1){continue}
  switch k{case "common":facts[d]=true;case "rank-state":rank[d]=true;case "overview-state":overview[d]=true}
 }
 out:=DerivedCoverage{FactDays:len(facts),Missing:[]string{}}
 for d:=range facts{rank[d]=hasCurrentDerivedDay(m,"rank-state",d);overview[d]=hasCurrentDerivedDay(m,"overview-state",d);if rank[d]{out.RankDays++};if overview[d]{out.OverviewDays++};if !rank[d]||!overview[d]{out.Missing=append(out.Missing,d)}}
 sort.Strings(out.Missing)
 return out
}
func missingDerivedDays(m Manifest,from,to int64)[]string{return derivedCoverage(m,from,to).Missing}

func(s *Store) buildOverviewDay(ctx context.Context,db *sql.DB,m *Manifest,d string)error{
 dt,e:=time.ParseInLocation("2006-01-02",d,tz);if e!=nil{return e}
 var physical int64
 for _,f:=range m.Files{k,dd,ok:=pathKindDay(f.Path);if ok&&k=="common"&&dd==d{physical+=f.Rows}}
 built:=[]snapshot.File{}
 // Source identity shards are disjoint before revision selection. The
 // request identity may span several files, so merge distincts at query time.
 var build func(int,int)error
 build=func(n,b int)error{
  if e:=ctx.Err();e!=nil{return e}
  if e:=checkFree(s.Root);e!=nil{return e}
  base:=s.projectedRelation(*m,"common",dt.Unix(),dt.Unix()+86400,false,n,b,overviewProjection)
  rel:=filepath.Join("immutable",m.ID,"overview-state",d,fmt.Sprintf("state-v2-%04d-%04d.parquet",n,b))
  path:=filepath.Join(s.Root,rel)
  if e:=os.MkdirAll(filepath.Dir(path),0700);e!=nil{return e}
  write:=func()(snapshot.File,error){
   if _,e:=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE day_overview_state AS "+overviewSelect(base,""));e!=nil{return snapshot.File{},e}
   var rows int64
   if e:=db.QueryRowContext(ctx,"SELECT count(*) FROM day_overview_state").Scan(&rows);e!=nil{return snapshot.File{},e}
   if _,e:=db.ExecContext(ctx,"COPY (SELECT "+overviewColumns+" FROM day_overview_state ORDER BY request_key) TO "+quote(path)+" (FORMAT PARQUET, COMPRESSION ZSTD, ROW_GROUP_SIZE 16384)");e!=nil{return snapshot.File{},e}
   if e:=verifyParquet(ctx,db,"day_overview_state",path,overviewColumns,overviewKeys,rows);e!=nil{return snapshot.File{},e}
   digest,e:=snapshot.Digest(path);if e!=nil{return snapshot.File{},e}
   return snapshot.File{Path:rel,SHA256:digest,Rows:rows},nil
  }
  file,err:=write()
  _,dropErr:=db.ExecContext(ctx,"DROP TABLE IF EXISTS day_overview_state")
  if err==nil{err=dropErr}
  if err==nil{built=append(built,file);return nil}
  if ctx.Err()!=nil{return ctx.Err()}
  if !resourceRetryable(err)||n>=maxValidationSegments||dropErr!=nil{return fmt.Errorf("overview-state %s shard %d/%d: %w",d,b,n,err)}
  if e:=os.Remove(path);e!=nil&&!errors.Is(e,os.ErrNotExist){return e}
  if e:=build(n*2,b);e!=nil{return e}
  return build(n*2,b+n)
 }
 parts:=segmentCount(physical,32768)
 for b:=0;b<parts;b++{if e=build(parts,b);e!=nil{return e}}
 removeOverviewDay(m,d);m.Files=append(m.Files,built...)
 return nil
}

type overviewDay struct{day string;left,right int64;physical int64;paths []string}
func(s *Store) overviewDays(m Manifest,q Query)[]overviewDay{
 facts:=map[string]int64{};states:=map[string][]string{}
 for _,f:=range m.Files{
  k,d,ok:=pathKindDay(f.Path);if !ok||d<day(q.Start)||d>day(q.End-1){continue}
  if k=="common"{facts[d]+=f.Rows}else if k=="overview-state"{states[d]=append(states[d],quote(filepath.Join(s.Root,f.Path)))}
 }
 keys:=[]string{};for d:=range facts{keys=append(keys,d)};sort.Strings(keys)
 out:=[]overviewDay{}
 for _,d:=range keys{
  dt,e:=time.ParseInLocation("2006-01-02",d,tz);if e!=nil{continue}
  left,right:=dt.Unix(),dt.Unix()+86400
  v:=overviewDay{day:d,left:left,right:right,physical:facts[d]}
  if q.Start<=left&&q.End>=right&&hasCurrentDerivedDay(m,"overview-state",d){v.paths=states[d]}
  if q.Start>v.left{v.left=q.Start};if q.End<v.right{v.right=q.End}
  out=append(out,v)
 }
 return out
}

// DuckDB CREATE VIEW cannot bind prepared parameters. Only substitute the
// trusted plan's placeholders, encoding its typed values as SQL literals;
// no user text is ever accepted as a predicate or identifier.
func bindOverviewPredicate(predicate string,args []any)(string,error){
 parts:=strings.Split(predicate,"?")
 if len(parts)!=len(args)+1{return "",errors.New("invalid overview filter plan")}
 var out strings.Builder
 for i,v:=range args{
  out.WriteString(parts[i])
  switch x:=v.(type){case string:out.WriteString(quote(x));case int64:out.WriteString(strconv.FormatInt(x,10));default:return "",errors.New("invalid overview filter argument")}
 }
 out.WriteString(parts[len(parts)-1]);return out.String(),nil
}
// Materialize only the legacy/edge days, not the entire covered window.
// Complete preaggregated days are read through a narrow Parquet view with
// projection/predicate pushdown, avoiding a second multi-million-row copy.
func(s *Store) prepareOverview(ctx context.Context,db *sql.DB,m Manifest,q Query)error{
 p,e:=plan(commonFilters(q,false));if e!=nil{return e}
 if _,e=db.ExecContext(ctx,"CREATE TEMP TABLE overview_edges AS SELECT "+overviewWindowColumns+" FROM ("+overviewSelect("("+emptyRelation()+")","")+") WHERE FALSE");e!=nil{return e}
 days:=s.overviewDays(m,q)
 cached:=[]string{}
 for i,d:=range days{
  reportQueryPhase(ctx,"prepare",i,len(days))
  if e=ctx.Err();e!=nil{return e}
  // Use the trusted filter contract. created_at is a constant only AFTER
  // the exact day boundaries have been enforced by the input.
  insert:=func(input string)error{
   _,e:=db.ExecContext(ctx,"INSERT INTO overview_edges SELECT "+overviewWindowColumns+" FROM (SELECT *,? AS created_at FROM ("+input+")) WHERE "+p.Predicate,append([]any{q.Start},p.Args...)...)
   return e
  }
  if len(d.paths)>0{cached=append(cached,d.paths...);continue}
  // Bounded shards for a legacy/edge day. Do not retry a possibly partially
  // executed INSERT statement: the whole query is retried by the caller.
  parts:=segmentCount(d.physical,32768)
  for b:=0;b<parts;b++{
   base:=s.projectedRelation(m,"common",d.left,d.right,false,parts,b,overviewProjection)
   if e=insert(overviewSelect(base,fmt.Sprintf(" AND created_at >= %d AND created_at < %d",d.left,d.right)));e!=nil{return fmt.Errorf("overview fact day %s shard %d/%d: %w",d.day,b,parts,e)}
  }
 }
 view:="SELECT "+overviewWindowColumns+" FROM overview_edges"
 if len(cached)>0{
  pred,e:=bindOverviewPredicate(p.Predicate,p.Args);if e!=nil{return e}
  view+=" UNION ALL SELECT "+overviewWindowColumns+" FROM (SELECT "+overviewColumns+","+strconv.FormatInt(q.Start,10)+" AS created_at FROM read_parquet(["+strings.Join(cached,",")+"])) WHERE "+pred
 }
 if _,e=db.ExecContext(ctx,"CREATE TEMP VIEW overview_window AS "+view);e!=nil{return e}
 reportQueryPhase(ctx,"prepare",len(days),len(days))
 return nil
}

func(s *Store) Statistics(ctx context.Context,m Manifest,q Query)(Record,error){return s.statistics(ctx,m,q,true)}
func(s *Store) StatisticsHistory(ctx context.Context,m Manifest,q Query)(Record,error){return s.statistics(ctx,m,q,false)}
func(s *Store) statistics(ctx context.Context,m Manifest,q Query,includeRecent bool)(Record,error){
 return s.statisticsWithMerged(ctx,m,q,includeRecent,nil)
}
func overviewCondition(q Query)(string,error){
 typ:=2
 if v:=q.Filters["type"];v!=""&&v!="0"{n,e:=strconv.Atoi(v);if e!=nil||n<1||n>6{return "",errors.New("invalid type")};typ=n}
 cond:=fmt.Sprintf("type=%d",typ);if q.Filters["stream_status"]=="error"{cond+=" AND stream_error=TRUE"}
 return cond,nil
}
func overviewSumQuery(cond string)string{
 parts:=[]string{}
 for _,k:=range strings.Split(overviewSums,","){parts=append(parts,"CAST(coalesce(sum("+k+") FILTER(WHERE "+cond+"),0) AS BIGINT) AS "+k)}
 for _,v:=range []struct{key,filter string}{{"success_count","type=2"},{"unknown_count","type NOT IN(2,5)"},{"stream_error_count","type=2 AND is_stream AND stream_error"}}{
  parts=append(parts,"CAST(coalesce(sum(samples) FILTER(WHERE "+v.filter+"),0) AS BIGINT) AS "+v.key)
 }
 return "SELECT "+strings.Join(parts,",")+" FROM overview_window"
}
func(s *Store) statisticsWithMerged(ctx context.Context,m Manifest,q Query,includeRecent bool,merged Record)(out Record,err error){
 if q.Category!="common"{return nil,errors.New("common logs required")}
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{
  reportQueryPhase(ctx,"prepare",0,0)
  if e:=s.prepareOverview(ctx,db,m,q);e!=nil{return fmt.Errorf("overview prepare: %w",e)}
  cond,e:=overviewCondition(q);if e!=nil{return e}
  reportQueryPhase(ctx,"aggregate",0,0)
  if merged!=nil{out=merged}else{
   rows,e:=selectRecords(ctx,db,overviewSumQuery(cond),1);if e!=nil{return fmt.Errorf("overview sums: %w",e)}
   out=rows[0];applyCacheRates(out)
  }
  // Exact distincts across day and event shards. All instances of a request
  // hash into the same bucket. Adaptive splitting is only for resource errors.
  var count,total,failed int64
  if e=db.QueryRowContext(ctx,"SELECT count(*) FROM overview_window").Scan(&count);e!=nil{return e}
  codes:=map[int64]int64{}
  reportQueryPhase(ctx,"requests",0,0)
  if e=compareSegments(ctx,segmentCount(count,500000),func(n,b int)error{
   where:=" WHERE "+bucketPredicate("request_key",n,b)
   var t,f int64
   if e:=db.QueryRowContext(ctx,"SELECT count(DISTINCT request_key) FILTER(WHERE type IN(2,5)), count(DISTINCT request_key) FILTER(WHERE type=5) FROM overview_window"+where).Scan(&t,&f);e!=nil{return e}
   rr,e:=selectRecords(ctx,db,"SELECT status_code AS code,count(DISTINCT request_key) AS count FROM overview_window"+where+" AND type=5 AND status_code IS NOT NULL GROUP BY status_code",10000)
   if e!=nil{return e}
   total+=t;failed+=f;for _,r:=range rr{codes[intValue(r["code"])]+=intValue(r["count"])}
   return nil
  });e!=nil{return fmt.Errorf("overview request identities: %w",e)}
  out["total"]=total;out["failed_count"]=failed
  codeRows:=[]Record{};for code,n:=range codes{codeRows=append(codeRows,Record{"code":code,"count":n})}
  sort.Slice(codeRows,func(i,j int)bool{a,b:=intValue(codeRows[i]["count"]),intValue(codeRows[j]["count"]);if a==b{return intValue(codeRows[i]["code"])<intValue(codeRows[j]["code"])};return a>b})
  if len(codeRows)>5{codeRows=codeRows[:5]};out["error_codes"]=codeRows
  if merged==nil{for i,h:=range []struct{name,col,extra string;bounds []int}{{"use_time","use_time","",[]int{1,2,4,8,16,32,64}},{"frt","frt_ms"," AND is_stream",[]int{100,200,500,1000,2000,5000,10000}}}{
   reportQueryPhase(ctx,"latency",i,2)
   filter:=cond+h.extra+" AND "+h.col+" IS NOT NULL"
   if e=overviewLatency(ctx,db,out,h.name,h.col,filter,h.bounds);e!=nil{return fmt.Errorf("overview %s latency: %w",h.name,e)}
  }
  }
  if includeRecent{
   rr,e:=s.recentRates(ctx,db,m,q);if e!=nil{return e}
   out["rpm"]=rr["rpm"];out["tpm"]=rr["tpm"]
  }
  out["metric_contract"]="mirror-test-v1; site-isolated requests; parity pending"
  return nil
 })
 return out,err
}

func recentRateQuery(m Manifest,q Query)Query{
 recent:=commonFilters(q,true)
 recent.Start=m.DataAsOf-60;recent.End=m.DataAsOf
 if recent.Filters["type"]==""||recent.Filters["type"]=="0"{recent.Filters["type"]="2"}
 recent.Preset=""
 return recent
}
func(s *Store) recentRates(ctx context.Context,db *sql.DB,m Manifest,q Query)(Record,error){
 reportQueryPhase(ctx,"recent",0,0)
 recent:=recentRateQuery(m,q)
 p,e:=plan(recent);if e!=nil{return nil,e}
 base:=s.projectedRelation(m,"common",recent.Start,recent.End,false,1,0,overviewProjection)
 rows,e:=selectRecords(ctx,db,"SELECT count(*) AS rpm,CAST(coalesce(sum(prompt_tokens+completion_tokens),0) AS BIGINT) AS tpm FROM "+base+" WHERE "+p.Predicate,1,p.Args...)
 if e!=nil{return nil,fmt.Errorf("overview recent rate: %w",e)}
 return rows[0],nil
}
func(s *Store) RecentRates(ctx context.Context,m Manifest,q Query)(out Record,err error){
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{var e error;out,e=s.recentRates(ctx,db,m,q);return e});return
}

func overviewLatency(ctx context.Context,db *sql.DB,out Record,name,col,filter string,bounds []int)error{
 // Aggregate the exact distribution, then use zero-based continuous
 // percentile positions (n-1)*p and interpolate between adjacent samples.
 if _,e:=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE latency_freq AS SELECT "+col+" AS v,CAST(sum(samples) AS BIGINT) AS n FROM overview_window WHERE "+filter+" GROUP BY "+col);e!=nil{return e}
 parts:=[]string{"CAST(coalesce(sum(n),0) AS BIGINT) AS n","sum(v*n)/nullif(sum(n),0) AS avg_v","min(v) AS min_v","max(v) AS max_v"}
 for i:=0;i<=len(bounds);i++{
  c:="TRUE";if i>0{c+=fmt.Sprintf(" AND v >= %d",bounds[i-1])};if i<len(bounds){c+=fmt.Sprintf(" AND v < %d",bounds[i])}
  parts=append(parts,fmt.Sprintf("CAST(coalesce(sum(n) FILTER(WHERE %s),0) AS BIGINT) AS b%d",c,i))
 }
 rows,e:=selectRecords(ctx,db,"SELECT "+strings.Join(parts,",")+" FROM latency_freq",1);if e!=nil{return e}
 r:=rows[0];for _,k:=range []string{"avg","min","max"}{out[name+"_"+k]=r[k+"_v"]}
 bins:=[]int64{};for i:=0;i<=len(bounds);i++{bins=append(bins,intValue(r[fmt.Sprintf("b%d",i)]))}
 if name=="frt"{out["frt_hist"]=bins}else{out["use_time_hist"]=bins}
 n:=intValue(r["n"])
 for _,pct:=range []int64{50,95,99}{out[fmt.Sprintf("%s_p%d",name,pct)]=nil}
 if n>0{
  // Exact integer rank arithmetic avoids float rounding at integral positions.
  selects:=[]string{}
  for _,pct:=range []int64{50,95,99}{
   pos:=(n-1)*pct;lo:=pos/100+1;hi:=(pos+99)/100+1
   selects=append(selects,fmt.Sprintf("min(v) FILTER(WHERE cumulative >= %d) AS lo%d",lo,pct),fmt.Sprintf("min(v) FILTER(WHERE cumulative >= %d) AS hi%d",hi,pct))
  }
  rr,e:=selectRecords(ctx,db,"SELECT "+strings.Join(selects,",")+" FROM (SELECT v,sum(n) OVER(ORDER BY v ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS cumulative FROM latency_freq)",1)
  if e!=nil{return e}
  for _,pct:=range []int64{50,95,99}{
   lo,hi:=floatValue(rr[0][fmt.Sprintf("lo%d",pct)]),floatValue(rr[0][fmt.Sprintf("hi%d",pct)])
   frac:=float64((n-1)*pct%100)/100
   out[fmt.Sprintf("%s_p%d",name,pct)]=lo+(hi-lo)*frac
  }
 }
 _,e=db.ExecContext(ctx,"DROP TABLE latency_freq")
 return e
}
