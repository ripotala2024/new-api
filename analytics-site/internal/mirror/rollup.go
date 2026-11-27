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

// The finest exact merge grain is request identity plus the complete dimension
// key. A request can change channel/model between attempts, so merging only
// precomputed counts or a single representative dimension would be incorrect.
func stateSelect(base,predicate string)string{
 sums:=[]string{}
 for _,key:=range []string{"quota","prompt_tokens","completion_tokens","cache_tokens","cache_creation_tokens"}{
  expr:="sum("+key+")";if key=="quota"{expr+=" FILTER(WHERE type=2)"}
  sums=append(sums,"CAST(coalesce("+expr+",0) AS BIGINT) AS "+key)
 }
 return "SELECT "+stateKeys+","+strings.Join(sums,",")+",coalesce(sum(original_quota) FILTER(WHERE type=2),0) AS original_quota,coalesce(sum(use_time),0) AS use_time_sum,count(use_time) AS use_time_count,count(*) FILTER(WHERE type=5) AS local_errors,bool_or(type=2) AS has_success FROM (SELECT *,"+requestKey+" AS request_key,coalesce(trim(request_id),'')='' AS missing FROM "+base+" WHERE type IN(2,5)"+predicate+") GROUP BY "+stateKeys
}
// buildDayState writes a complete day state only after the corresponding
// fact fragment is written and checked. The common fact and rank-state file
// are committed together. It still rebuilds the touched day; large hot-day
// microbatch rollup merging is a remaining performance optimization.
func(s *Store) buildDayState(ctx context.Context,db *sql.DB,m *Manifest,dayString string)error{
 dt,e:=time.ParseInLocation("2006-01-02",dayString,tz);if e!=nil{return e}
 base:=s.relation(*m,"common",dt.Unix(),dt.AddDate(0,0,1).Unix(),false)
 if _,e=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE day_rank_state AS SELECT "+stateColumns+" FROM ("+stateSelect(base,"")+")");e!=nil{return e}
 var n int64;if e=db.QueryRowContext(ctx,"SELECT count(*) FROM day_rank_state").Scan(&n);e!=nil{return e}
 rel:=filepath.Join("immutable",m.ID,"rank-state",dayString,"rows.parquet");path:=filepath.Join(s.Root,rel)
 if e=os.MkdirAll(filepath.Dir(path),0700);e!=nil{return e}
 if _,e=db.ExecContext(ctx,"COPY (SELECT * FROM day_rank_state ORDER BY request_key) TO "+quote(path)+" (FORMAT PARQUET, COMPRESSION ZSTD)");e!=nil{return e}
 var diff int64
 left:="SELECT "+stateColumns+" FROM day_rank_state";right:="SELECT "+stateColumns+" FROM read_parquet("+quote(path)+")"
 if e=db.QueryRowContext(ctx,"SELECT count(*) FROM (("+left+" EXCEPT ALL "+right+") UNION ALL ("+right+" EXCEPT ALL "+left+"))").Scan(&diff);e!=nil||diff!=0{return errors.New("rank-state Parquet validation failed")}
 hash,e:=snapshot.Digest(path);if e!=nil{return e}
 kept:=[]snapshot.File{};for _,f:=range m.Files{k,d,ok:=pathKindDay(f.Path);if !(ok&&k=="rank-state"&&d==dayString){kept=append(kept,f)}}
 m.Files=append(kept,snapshot.File{Path:rel,SHA256:hash,Rows:n})
 return nil
}

// rankInput uses persisted request states for complete Shanghai business
// days, and exact narrow facts for partial days/legacy snapshots. Every
// partition is selected from the pinned manifest, never from a glob.
func(s *Store) rankInput(m Manifest,q Query)(string,int,int){
 factDays:=map[string]bool{};stateDays:=map[string]string{}
 for _,f:=range m.Files{k,d,ok:=pathKindDay(f.Path);if !ok{continue};if k=="common"{factDays[d]=true};if k=="rank-state"{stateDays[d]=f.Path}}
 keys:=[]string{};for d:=range factDays{if d>=day(q.Start)&&d<=day(q.End-1){keys=append(keys,d)}};sort.Strings(keys)
 parts:=[]string{};rollupPaths:=[]string{};facts:=0
 for _,d:=range keys{
  dt,e:=time.ParseInLocation("2006-01-02",d,tz);if e!=nil{continue}
  left,right:=dt.Unix(),dt.AddDate(0,0,1).Unix()
  if q.Start<=left&&q.End>=right&&stateDays[d]!=""{rollupPaths=append(rollupPaths,quote(filepath.Join(s.Root,stateDays[d])));continue}
  if q.Start>left{left=q.Start};if q.End<right{right=q.End}
  base:=s.relation(m,"common",left,right,false)
  parts=append(parts,"SELECT "+stateColumns+" FROM ("+stateSelect(base,fmt.Sprintf(" AND created_at >= %d AND created_at < %d",left,right))+")");facts++
 }
 if len(rollupPaths)>0{parts=append(parts,"SELECT "+stateColumns+" FROM read_parquet(["+strings.Join(rollupPaths,",")+"])")}
 if len(parts)==0{parts=append(parts,"SELECT "+stateColumns+" FROM ("+stateSelect("("+emptyRelation()+")","")+")")}
 return strings.Join(parts," UNION ALL "),len(rollupPaths),facts
}
