package mirror

import(
 "context"
 "database/sql"
 "errors"
 "fmt"
 "os"
 "path/filepath"
 "sort"
 "strings"
 "time"
 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)
const stateKeys="request_key,missing,user_id,username,token_id,token_name,group_name,model_name,channel_id,channel_name"
const stateMetrics="quota,original_quota,prompt_tokens,completion_tokens,cache_tokens,cache_creation_tokens,use_time_sum,use_time_count,local_errors,has_success"
const stateColumns=stateKeys+","+stateMetrics
const adminRankColumns=stateColumns+","+cacheUsageColumns
const storedRankColumns=legacyRankColumns+","+cacheUsageColumns
const rankProjection="site,source_id,created_at,request_id,user_id,username,token_id,token_name,group_name,model_name,channel_id,channel_name,type,quota,original_quota,prompt_tokens,completion_tokens,cache_tokens,cache_creation_tokens,use_time"

// The finest exact merge grain is request identity plus the complete dimension
// key. A request can change channel/model between attempts, so merging only
// precomputed counts or a single representative dimension would be incorrect.
func stateSelect(base,predicate string)string{
 return stateSelectWithKeys(base,predicate,"","")
}
func legacyStateSelect(base,predicate string)string{
 return stateSelectWithKeys(base,predicate,","+legacyRankKeys,","+legacyProjection)
}
func stateSelectWithKeys(base,predicate,extraKeys,extraProjection string)string{return stateSelectMetrics(base,predicate,extraKeys,extraProjection,false)}
func adminRankStateSelect(base,predicate string,legacy bool)string{
 if legacy{return stateSelectMetrics(cacheUsageRows(base),predicate,","+legacyRankKeys,","+legacyProjection,true)}
 return stateSelectMetrics(cacheUsageRows(base),predicate,"","",true)
}
func stateSelectMetrics(base,predicate,extraKeys,extraProjection string,includeCache bool)string{
 sums:=[]string{}
 for _,key:=range []string{"quota","prompt_tokens","completion_tokens","cache_tokens","cache_creation_tokens"}{
  expr:="sum("+key+")";if key=="quota"{expr+=" FILTER(WHERE type=2)"}
  sums=append(sums,"CAST(coalesce("+expr+",0) AS BIGINT) AS "+key)
 }
 if includeCache{sums=append(sums,cacheUsageSums(""))}
 return "SELECT "+stateKeys+extraKeys+","+strings.Join(sums,",")+",coalesce(sum(original_quota) FILTER(WHERE type=2),0) AS original_quota,coalesce(sum(use_time),0) AS use_time_sum,count(use_time) AS use_time_count,count(*) FILTER(WHERE type=5) AS local_errors,bool_or(type=2) AS has_success FROM (SELECT *,"+requestKey+" AS request_key,coalesce(trim(request_id),'')='' AS missing"+extraProjection+" FROM "+base+" WHERE type IN(2,5)"+predicate+") GROUP BY "+stateKeys+extraKeys
}
// Each event identity stays in one shard before revision selection. The
// ranking window already combines additive states and distinct request keys,
// so a request spanning shards (or days) still has exact request semantics.
func removeRankDay(m *Manifest,d string){
 kept:=make([]snapshot.File,0,len(m.Files))
 for _,f:=range m.Files{k,day,ok:=pathKindDay(f.Path);if !(ok&&k=="rank-state"&&day==d){kept=append(kept,f)}}
 m.Files=kept
}
func missingRankDays(m Manifest,from,to int64)[]string{
 facts,states:=map[string]bool{},map[string]bool{}
 for _,f:=range m.Files{k,d,ok:=pathKindDay(f.Path);if !ok||d<day(from)||d>day(to-1){continue};if k=="common"{facts[d]=true};if k=="rank-state"{states[d]=true}}
 out:=[]string{};for d:=range facts{if !states[d]{out=append(out,d)}};sort.Strings(out);return out
}
func(s *Store) buildDayState(ctx context.Context,db *sql.DB,m *Manifest,dayString string)error{
 var physical int64
 for _,f:=range m.Files{k,d,ok:=pathKindDay(f.Path);if ok&&k=="common"&&d==dayString{physical+=f.Rows}}
 return s.buildDayStateParts(ctx,db,m,dayString,segmentCount(physical,32768))
}
func(s *Store) buildDayStateParts(ctx context.Context,db *sql.DB,m *Manifest,dayString string,parts int)error{
 dt,e:=time.ParseInLocation("2006-01-02",dayString,tz);if e!=nil{return e}
 built:=[]snapshot.File{}
 var build func(int,int)error
 build=func(n,b int)error{
  if e:=ctx.Err();e!=nil{return e}
  if e:=checkFree(s.Root);e!=nil{return e}
  base:=s.projectedRelation(*m,"common",dt.Unix(),dt.AddDate(0,0,1).Unix(),false,n,b,rankProjection+",detail")
  rel:=filepath.Join("immutable",m.ID,"rank-state",dayString,fmt.Sprintf("state-v3-%04d-%04d.parquet",n,b))
  path:=filepath.Join(s.Root,rel)
  if e:=os.MkdirAll(filepath.Dir(path),0700);e!=nil{return e}
  write:=func()(snapshot.File,error){
   if _,e:=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE day_rank_state AS SELECT "+storedRankColumns+" FROM ("+adminRankStateSelect(base,"",true)+")");e!=nil{return snapshot.File{},e}
   var rows int64
   if e:=db.QueryRowContext(ctx,"SELECT count(*) FROM day_rank_state").Scan(&rows);e!=nil{return snapshot.File{},e}
   if _,e:=db.ExecContext(ctx,"COPY (SELECT * FROM day_rank_state ORDER BY request_key) TO "+quote(path)+" (FORMAT PARQUET, COMPRESSION ZSTD, ROW_GROUP_SIZE 16384)");e!=nil{return snapshot.File{},e}
   if e:=verifyParquet(ctx,db,"day_rank_state",path,storedRankColumns,stateKeys+","+legacyRankKeys,rows);e!=nil{return snapshot.File{},e}
   digest,e:=snapshot.Digest(path);if e!=nil{return snapshot.File{},e};return snapshot.File{Path:rel,SHA256:digest,Rows:rows},nil
  }
  file,err:=write()
  _,dropErr:=db.ExecContext(ctx,"DROP TABLE IF EXISTS day_rank_state")
  if err==nil{err=dropErr}
  if err==nil{built=append(built,file);return nil}
  if ctx.Err()!=nil{return ctx.Err()}
  if !resourceRetryable(err)||n>=maxValidationSegments{return fmt.Errorf("rank-state %s shard %d/%d: %w",dayString,b,n,err)}
  if dropErr!=nil{return fmt.Errorf("rank-state %s cleanup: %w (original: %v)",dayString,dropErr,err)}
  if e:=os.Remove(path);e!=nil&&!errors.Is(e,os.ErrNotExist){return e}
  if e:=build(n*2,b);e!=nil{return e};return build(n*2,b+n)
 }
 for b:=0;b<parts;b++{if e=build(parts,b);e!=nil{return e}}
 // Only publish a complete set of shards; never keep a stale rollup.
 removeRankDay(m,dayString);m.Files=append(m.Files,built...)
 return nil
}

// rankInput uses persisted request states for complete Shanghai business
// days, and exact narrow facts for partial days/legacy snapshots. Every
// partition is selected from the pinned manifest, never from a glob.
func(s *Store) rankInput(m Manifest,q Query)(string,int,int){
 factDays:=map[string]bool{};stateDays:=map[string][]string{}
 for _,f:=range m.Files{k,d,ok:=pathKindDay(f.Path);if !ok{continue};if k=="common"{factDays[d]=true};if k=="rank-state"{stateDays[d]=append(stateDays[d],f.Path)}}
 keys:=[]string{};for d:=range factDays{if d>=day(q.Start)&&d<=day(q.End-1){keys=append(keys,d)}};sort.Strings(keys)
 parts:=[]string{};rollupPaths:=[]string{};facts:=0
 for _,d:=range keys{
  dt,e:=time.ParseInLocation("2006-01-02",d,tz);if e!=nil{continue}
  left,right:=dt.Unix(),dt.AddDate(0,0,1).Unix()
  if q.Start<=left&&q.End>=right&&hasCurrentDerivedDay(m,"rank-state",d){for _,path:=range stateDays[d]{rollupPaths=append(rollupPaths,quote(filepath.Join(s.Root,path)))};continue}
  if q.Start>left{left=q.Start};if q.End<right{right=q.End}
  base:=s.relation(m,"common",left,right,false)
  parts=append(parts,"SELECT "+adminRankColumns+" FROM ("+adminRankStateSelect(base,fmt.Sprintf(" AND created_at >= %d AND created_at < %d",left,right),false)+")");facts++
 }
 if len(rollupPaths)>0{parts=append(parts,"SELECT "+adminRankColumns+" FROM read_parquet(["+strings.Join(rollupPaths,",")+"],union_by_name=true)")}
 if len(parts)==0{parts=append(parts,"SELECT "+adminRankColumns+" FROM ("+adminRankStateSelect("("+emptyRelation()+")","",false)+")")}
 fullDays:=0;for _,d:=range keys{dt,_:=time.ParseInLocation("2006-01-02",d,tz);if q.Start<=dt.Unix()&&q.End>=dt.AddDate(0,0,1).Unix()&&hasCurrentDerivedDay(m,"rank-state",d){fullDays++}}
 return strings.Join(parts," UNION ALL "),fullDays,facts
}
