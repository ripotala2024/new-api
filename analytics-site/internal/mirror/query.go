package mirror

import(
 "context"
 "database/sql"
 "encoding/base64"
 "encoding/json"
 "errors"
 "fmt"
 "math/big"
 "strconv"
 "strings"
 "time"
 "github.com/QuantumNous/new-api/analytics-site/internal/logcontract"
)
type Query struct{
 SnapshotID string `json:"snapshot_id"`
 Category string `json:"category"`
 Start int64 `json:"start"`
 End int64 `json:"end_exclusive"`
 Filters map[string]string `json:"filters"`
 Preset string `json:"preset,omitempty"`
}
type QueryRequest=Query
type Record map[string]any
type LogPage struct{Items []Record `json:"items"`;Total int64 `json:"total"`;NextCursor string `json:"next_cursor,omitempty"`}
type RankPage struct{Items []Record `json:"items"`;Total int64 `json:"total"`}
var dimensions=[]string{"user","token","group","model","channel"}
var groupKeys=map[string]string{"user":"user_id,username","token":"token_id,token_name,username,group_name","group":"group_name","model":"model_name","channel":"channel_id,channel_name","token-model":"model_name"}
const requestKey="CASE WHEN trim(coalesce(request_id,''))<>'' THEN concat('R:',length(site),':',site,':',trim(request_id)) ELSE concat('M:',length(site),':',site,':',source_id) END"
const listColumns="id,site,source_id,created_at,submit_time,updated_at,user_id,username,token_id,token_name,group_name,model_name,channel_id,channel_name,type,quota,prompt_tokens,completion_tokens,use_time,frt_ms,is_stream,stream_error,ip,request_id,upstream_request_id,login_method,mj_id,task_id,platform,status,action,cache_tokens,cache_creation_tokens,original_quota,status_code"

func Resolve(m Manifest,r QueryRequest)(Query,error){
 if m.ID==""{return Query{},errors.New("SNAPSHOT_NOT_READY")}
 if !kindValid(r.Category){return Query{},errors.New("invalid category")}
 q:=r;q.SnapshotID=m.ID
 midnight:=todayStart(time.Unix(m.DataAsOf,0))
 switch q.Preset{
 case "today":q.Start=midnight;q.End=m.DataAsOf
 case "yesterday":q.Start=midnight-86400;q.End=midnight
 case "7d":q.Start=midnight-6*86400;q.End=m.DataAsOf
 case "30d":q.Start=midnight-29*86400;q.End=m.DataAsOf
 case "", "custom":
 default:return Query{},errors.New("invalid preset")
 }
 if q.Start<946684800||q.End>4102444800||q.End<=q.Start||q.End-q.Start>366*86400{return Query{},errors.New("invalid or oversized window")}
 if len(q.Filters)>16{return Query{},errors.New("too many filters")}
 for _,v:=range q.Filters{if len(v)>512{return Query{},errors.New("filter too long")}}
 if _,err:=plan(q);err!=nil{return Query{},err}
 return q,nil
}
func plan(q Query)(logcontract.Plan,error){return logcontract.Build(q.Category,logcontract.Scope{Role:"admin"},logcontract.Window{Start:q.Start,EndExclusive:q.End},q.Filters)}
func records(rows *sql.Rows,limit int)([]Record,error){
 defer rows.Close();cols,err:=rows.Columns();if err!=nil{return nil,err};out:=[]Record{}
 for rows.Next(){
  if len(out)>=limit{return nil,errors.New("response row budget exceeded")}
  vals:=make([]any,len(cols));dest:=make([]any,len(cols));for i:=range vals{dest[i]=&vals[i]}
  if err=rows.Scan(dest...);err!=nil{return nil,err}
  r:=Record{};for i,k:=range cols{switch v:=vals[i].(type){case []byte:r[k]=string(v);case *big.Int:r[k]=v.String();default:r[k]=v}}
  out=append(out,r)
 }
 return out,rows.Err()
}
func selectRecords(ctx context.Context,db *sql.DB,q string,limit int,args ...any)([]Record,error){
 rows,e:=db.QueryContext(ctx,q,args...);if e!=nil{return nil,e};return records(rows,limit)
}
func intValue(v any)int64{switch x:=v.(type){case int64:return x;case int32:return int64(x);case int:return int64(x);case float64:return int64(x);case string:n,_:=strconv.ParseInt(x,10,64);return n};return 0}
func floatValue(v any)float64{switch x:=v.(type){case float64:return x;case float32:return float64(x);case int64:return float64(x);case int32:return float64(x);case int:return float64(x);case string:n,_:=strconv.ParseFloat(x,64);return n};return 0}
func textValue(v any)string{if v==nil{return ""};if s,ok:=v.(string);ok{return s};if b,ok:=v.([]byte);ok{return string(b)};return fmt.Sprint(v)}
type pageCursor struct{ID int64;CreatedAt int64;Site string;SourceID int64}
func parseCursor(raw string)(pageCursor,error){
 var c pageCursor;if raw==""{return c,nil};if len(raw)>1024{return c,errors.New("invalid cursor")}
 b,e:=base64.RawURLEncoding.DecodeString(raw);if e!=nil{return c,errors.New("invalid cursor")}
 if e=json.Unmarshal(b,&c);e!=nil||c.ID<=0||c.SourceID<=0{return c,errors.New("invalid cursor")};return c,nil
}
func(s *Store) List(ctx context.Context,m Manifest,q Query,limit int,after string)(out LogPage,err error){
 if limit<1||limit>200{return out,errors.New("invalid page size")}
 p,err:=plan(q);if err!=nil{return out,err};cur,err:=parseCursor(after);if err!=nil{return out,err}
 err=s.Read(ctx,func(db *sql.DB)error{
  base:=s.relation(m,q.Category,q.Start,q.End,false)
  if e:=db.QueryRowContext(ctx,"SELECT count(*) FROM "+base+" WHERE "+p.Predicate,p.Args...).Scan(&out.Total);e!=nil{return e}
  pred:=p.Predicate;args:=append([]any{},p.Args...)
  if cur.ID>0{if q.Category=="common"||q.Category=="login"{pred+=" AND (created_at,id,site,source_id)<(?,?,?,?)";args=append(args,cur.CreatedAt,cur.ID,cur.Site,cur.SourceID)}else{pred+=" AND (id,site,source_id)<(?,?,?)";args=append(args,cur.ID,cur.Site,cur.SourceID)}}
  // Only the bounded log-list page gets detail metadata, not the
  // statistics/ranking projection or the existing CSV export contract.
  projection:=listColumns
  withClient:=q.Category=="common"||q.Category=="login"
  if withClient{projection+=",detail"}
  rows,e:=selectRecords(ctx,db,"SELECT "+projection+" FROM "+base+" WHERE "+pred+" ORDER BY "+p.Order+",site DESC,source_id DESC LIMIT ?",limit+1,append(args,limit+1)...)
  if e!=nil{return e}
  if len(rows)>limit{rows=rows[:limit];r:=rows[len(rows)-1];b,_:=json.Marshal(pageCursor{intValue(r["id"]),intValue(r["created_at"]),textValue(r["site"]),intValue(r["source_id"])});out.NextCursor=base64.RawURLEncoding.EncodeToString(b)}
  if withClient{for _,row:=range rows{
   d:=detailFields(row)
   for _,key:=range clientDetailKeys{if v,ok:=d[key].(string);ok&&v!=""{row[key]=v}}
   for _,key:=range []string{"usage_backfill_status","error_type","error_code"}{if v,ok:=d[key].(string);ok&&v!=""{row[key]=v}}
   delete(row,"detail")
  }}
  out.Items=rows;return nil
 });return out,err
}
func(s *Store) Detail(ctx context.Context,m Manifest,q Query,id int64,site string,sourceID int64)(Record,error){
 p,err:=plan(q);if err!=nil{return nil,err}
 return s.detailWithPlan(ctx,m,q,p,id,site,sourceID)
}
func(s *Store) detailWithPlan(ctx context.Context,m Manifest,q Query,p logcontract.Plan,id int64,site string,sourceID int64)(out Record,err error){
 if id<=0||sourceID<=0||site==""{return nil,errors.New("invalid event identity")}
 err=s.Read(ctx,func(db *sql.DB)error{
  rows,e:=selectRecords(ctx,db,"SELECT "+listColumns+",detail FROM "+s.relation(m,q.Category,q.Start,q.End,false)+" WHERE "+p.Predicate+" AND id=? AND site=? AND source_id=? LIMIT 1",1,append(append([]any{},p.Args...),id,site,sourceID)...)
  if e!=nil{return e};if len(rows)==0{return errors.New("event not found")};out=rows[0];return nil
 });return out,err
}

func commonFilters(q Query,includeType bool)Query{
 q.Category="common";f:=map[string]string{}
 for k,v:=range q.Filters{switch k{case "username","model_name","token_name","group_name","channel_id":f[k]=v;case "type","stream_status":if includeType{f[k]=v}}}
 q.Filters=f;return q
}
func(s *Store) statWindow(ctx context.Context,db *sql.DB,m Manifest,q Query)error{
 p,e:=plan(commonFilters(q,false));if e!=nil{return e}
 _,e=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE stat_window AS SELECT "+listColumns+","+requestKey+" AS request_key FROM "+s.relation(m,"common",q.Start,q.End,false)+" WHERE "+p.Predicate,p.Args...);return e
}
func(s *Store) Statistics(ctx context.Context,m Manifest,q Query)(out Record,err error){
 if q.Category!="common"{return nil,errors.New("common logs required")}
 err=s.Read(ctx,func(db *sql.DB)error{
  if e:=s.statWindow(ctx,db,m,q);e!=nil{return e}
  typ:=2;if v:=q.Filters["type"];v!=""&&v!="0"{n,e:=strconv.Atoi(v);if e!=nil||n<1||n>6{return errors.New("invalid type")};typ=n}
  cond:=fmt.Sprintf("type=%d",typ);if q.Filters["stream_status"]=="error"{cond+=" AND stream_error=TRUE"}
  parts:=[]string{}
  for _,k:=range []string{"quota","prompt_tokens","completion_tokens","cache_tokens","cache_creation_tokens"}{parts=append(parts,"CAST(coalesce(sum("+k+") FILTER(WHERE "+cond+"),0) AS BIGINT) AS "+k)}
  parts=append(parts,"count(DISTINCT request_key) FILTER(WHERE type IN(2,5)) AS total","count(*) FILTER(WHERE type=2) AS success_count","count(DISTINCT request_key) FILTER(WHERE type=5) AS failed_count","count(*) FILTER(WHERE type NOT IN(2,5)) AS unknown_count","count(*) FILTER(WHERE type=2 AND is_stream AND stream_error) AS stream_error_count")
  for _,v:=range []struct{col,name,extra string}{{"use_time","use_time",""},{"frt_ms","frt"," AND is_stream"}}{
   for _,agg:=range []string{"avg","min","max"}{parts=append(parts,fmt.Sprintf("%s(%s) FILTER(WHERE %s%s) AS %s_%s",agg,v.col,cond,v.extra,v.name,agg))}
   for _,pct:=range []int{50,95,99}{parts=append(parts,fmt.Sprintf("quantile_cont(%s,%.2f) FILTER(WHERE %s%s) AS %s_p%d",v.col,float64(pct)/100,cond,v.extra,v.name,pct))}
  }
  rows,e:=selectRecords(ctx,db,"SELECT "+strings.Join(parts,",")+" FROM stat_window",1);if e!=nil{return e};out=rows[0]
  codes,e:=selectRecords(ctx,db,"SELECT status_code AS code,count(DISTINCT request_key) AS count FROM stat_window WHERE type=5 AND status_code IS NOT NULL GROUP BY status_code ORDER BY count DESC,code LIMIT 5",5);if e!=nil{return e};out["error_codes"]=codes
  recent:=commonFilters(q,true);recent.Start=m.DataAsOf-60;recent.End=m.DataAsOf;recent.Filters["type"]=strconv.Itoa(typ)
  p,e:=plan(recent);if e!=nil{return e};rpm,e:=selectRecords(ctx,db,"SELECT count(*) AS rpm,CAST(coalesce(sum(prompt_tokens+completion_tokens),0) AS BIGINT) AS tpm FROM "+s.relation(m,"common",recent.Start,recent.End,false)+" WHERE "+p.Predicate,1,p.Args...);if e!=nil{return e};out["rpm"]=rpm[0]["rpm"];out["tpm"]=rpm[0]["tpm"]
  for _,h:=range []struct{name,col,extra string;bounds []int}{{"use_time_hist","use_time","",[]int{1,2,4,8,16,32,64}},{"frt_hist","frt_ms"," AND is_stream",[]int{100,200,500,1000,2000,5000,10000}}}{
   bins:=[]string{};for i:=0;i<=len(h.bounds);i++{c:=cond+h.extra+" AND "+h.col+" IS NOT NULL";if i>0{c+=fmt.Sprintf(" AND %s >= %d",h.col,h.bounds[i-1])};if i<len(h.bounds){c+=fmt.Sprintf(" AND %s < %d",h.col,h.bounds[i])};bins=append(bins,fmt.Sprintf("count(*) FILTER(WHERE %s) AS b%d",c,i))}
   rr,e:=selectRecords(ctx,db,"SELECT "+strings.Join(bins,",")+" FROM stat_window",1);if e!=nil{return e};v:=[]int64{};for i:=0;i<=len(h.bounds);i++{v=append(v,intValue(rr[0][fmt.Sprintf("b%d",i)]))};out[h.name]=v
  }
  out["metric_contract"]="mirror-test-v1; site-isolated requests; parity pending";return nil
 });return out,err
}
func(s *Store) rankingWindow(ctx context.Context,db *sql.DB,m Manifest,q Query)error{
 p,e:=plan(commonFilters(q,false));if e!=nil{return e}
 input,_,_:=s.rankInput(m,q)
 if _,e=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE ranking_base AS "+input);e!=nil{return e}
 if _,e=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE ranking_state AS SELECT request_key,bool_or(has_success) AS success_by_end FROM ranking_base GROUP BY request_key");e!=nil{return e}
 // Reuse the trusted filter builder; these constant fields only satisfy its
 // already-resolved time/type guards. Actual windows were applied to input.
 if _,e=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE ranking_filtered AS SELECT * FROM (SELECT *,? AS created_at,2 AS type FROM ranking_base) WHERE "+p.Predicate,append([]any{q.Start},p.Args...)...);e!=nil{return e}
 _,e=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE ranking_window AS SELECT f.*,s.success_by_end,sum(f.local_errors) OVER(PARTITION BY f.request_key) AS error_attempts FROM ranking_filtered f JOIN ranking_state s USING(request_key)")
 return e
}
const metricsSQL="CAST(coalesce(sum(quota),0) AS BIGINT) AS quota,coalesce(sum(original_quota),0) AS original_quota,CAST(coalesce(sum(prompt_tokens),0) AS BIGINT) AS prompt_tokens,CAST(coalesce(sum(completion_tokens),0) AS BIGINT) AS completion_tokens,CAST(coalesce(sum(cache_tokens),0) AS BIGINT) AS cache_tokens,CAST(coalesce(sum(cache_creation_tokens),0) AS BIGINT) AS cache_creation_tokens,count(DISTINCT request_key) AS request_count,count(DISTINCT request_key) FILTER(WHERE local_errors>0 AND NOT success_by_end) AS error_count,count(DISTINCT request_key) FILTER(WHERE local_errors>0 AND success_by_end) AS retry_success_request_count,count(DISTINCT request_key) FILTER(WHERE local_errors>0 AND NOT success_by_end) AS retry_failed_request_count,count(DISTINCT request_key) FILTER(WHERE local_errors>0 AND NOT success_by_end AND error_attempts=1) AS single_failure_request_count,CAST(coalesce(sum(local_errors) FILTER(WHERE NOT missing AND success_by_end),0) AS BIGINT) AS retry_success_count,CAST(coalesce(sum(local_errors) FILTER(WHERE NOT missing AND NOT success_by_end),0) AS BIGINT) AS retry_failed_count,CAST(coalesce(sum(local_errors) FILTER(WHERE missing),0) AS BIGINT) AS direct_error_count,CAST(coalesce(sum(local_errors),0) AS BIGINT) AS error_attempt_count,CAST(coalesce(sum(local_errors) FILTER(WHERE missing),0) AS BIGINT) AS missing_id_error_count,coalesce(sum(use_time_sum)/nullif(sum(use_time_count),0),0) AS avg_use_time"
func rankFromWindow(ctx context.Context,db *sql.DB,dim string,limit,offset int,tokenID int64)(RankPage,error){
 keys,ok:=groupKeys[dim];if !ok||limit<1||limit>200||offset<0||offset>100000{return RankPage{},errors.New("invalid ranking page")}
 where:="";args:=[]any{};if dim=="token-model"{if tokenID<=0{return RankPage{},errors.New("token id required")};where=" WHERE token_id=?";args=append(args,tokenID)}
 query:="SELECT *,count(*) OVER() AS total_rows FROM (SELECT "+keys+","+metricsSQL+" FROM ranking_window"+where+" GROUP BY "+keys+") ORDER BY quota DESC,"+keys+" LIMIT ? OFFSET ?"
 rows,e:=selectRecords(ctx,db,query,limit,append(args,limit,offset)...);if e!=nil{return RankPage{},e}
 result:=RankPage{Items:rows};if len(rows)>0{result.Total=intValue(rows[0]["total_rows"])}
 for _,r:=range rows{delete(r,"total_rows");n:=floatValue(r["request_count"]);r["error_rate"]=float64(0);if n>0{r["error_rate"]=floatValue(r["error_count"])/n}}
 return result,nil
}
func(s *Store) RankingBundle(ctx context.Context,m Manifest,q Query,limit int)(out map[string]RankPage,err error){
 if q.Category!="common"{return nil,errors.New("common logs required")}
 out=map[string]RankPage{};err=s.Read(ctx,func(db *sql.DB)error{if e:=s.rankingWindow(ctx,db,m,q);e!=nil{return e};for _,dim:=range dimensions{r,e:=rankFromWindow(ctx,db,dim,limit,0,0);if e!=nil{return e};out[dim]=r};return nil});return out,err
}
func(s *Store) RankingPage(ctx context.Context,m Manifest,q Query,dim string,limit,offset int,tokenID int64)(out RankPage,err error){
 if q.Category!="common"{return out,errors.New("common logs required")}
 err=s.Read(ctx,func(db *sql.DB)error{if e:=s.rankingWindow(ctx,db,m,q);e!=nil{return e};out,err=rankFromWindow(ctx,db,dim,limit,offset,tokenID);return err});return out,err
}
func errorCond(code string)(string,[]any,error){
 if code=="stream_error"{return "type=2 AND is_stream AND stream_error",nil,nil}
 n,e:=strconv.Atoi(code);if e!=nil||n<0||n>9999{return "",nil,errors.New("invalid status code")};return "type=5 AND status_code=?",[]any{n},nil
}
func(s *Store) ErrorIPs(ctx context.Context,m Manifest,q Query,code string)(out []Record,err error){
 if q.Category!="common"{return nil,errors.New("common logs required")}
 cond,args,e:=errorCond(code);if e!=nil{return nil,e}
 err=s.Read(ctx,func(db *sql.DB)error{if e:=s.statWindow(ctx,db,m,q);e!=nil{return e};out,err=selectRecords(ctx,db,"SELECT ip,count(DISTINCT request_key) FILTER(WHERE "+cond+") AS error_count,count(*) FILTER(WHERE type=2) AS success_count FROM stat_window WHERE ip<>'' GROUP BY ip HAVING error_count>0 ORDER BY error_count DESC,ip LIMIT 50",50,args...);return err});return out,err
}
// Error list and detail use the same pinned snapshot and deliberately
// independent statistics filter scope (e.g. not the main list's type filter).
func errorLogPlan(q Query,code,ip string)(logcontract.Plan,error){
 if q.Category!="common"||ip==""||len(ip)>128{return logcontract.Plan{},errors.New("invalid error detail")}
 cond,args,e:=errorCond(code);if e!=nil{return logcontract.Plan{},e}
 p,e:=plan(commonFilters(q,false));if e!=nil{return logcontract.Plan{},e}
 p.Predicate+=" AND "+cond+" AND ip=?";p.Args=append(append(p.Args,args...),ip)
 return p,nil
}
func(s *Store) ErrorLogs(ctx context.Context,m Manifest,q Query,code,ip string)(out []Record,err error){
 p,e:=errorLogPlan(q,code,ip);if e!=nil{return nil,e}
 err=s.Read(ctx,func(db *sql.DB)error{out,err=selectRecords(ctx,db,"SELECT "+listColumns+" FROM "+s.relation(m,"common",q.Start,q.End,false)+" WHERE "+p.Predicate+" ORDER BY created_at DESC,id DESC LIMIT 200",200,p.Args...);return err});return out,err
}
func(s *Store) ErrorDetail(ctx context.Context,m Manifest,q Query,code,ip string,id int64,site string,sourceID int64)(Record,error){
 p,e:=errorLogPlan(q,code,ip);if e!=nil{return nil,e}
 return s.detailWithPlan(ctx,m,q,p,id,site,sourceID)
}
