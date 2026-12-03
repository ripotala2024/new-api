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
type LogPage struct{Items []Record `json:"items"`;Total int64 `json:"total"`;TotalKnown bool `json:"total_known"`;NextCursor string `json:"next_cursor,omitempty"`}
type RankPage struct{Items []Record `json:"items"`;Total int64 `json:"total"`}
var dimensions=[]string{"user","token","group","model","channel"}
var groupKeys=map[string]string{"user":"user_id,username","token":"token_id,token_name,username,group_name","group":"group_name","model":"model_name","channel":"channel_id,channel_name","token-model":"model_name","group-model":"model_name","channel-model":"model_name"}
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
 case "60d":q.Start=midnight-59*86400;q.End=m.DataAsOf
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
func(s *Store) Detail(ctx context.Context,m Manifest,q Query,id int64,site string,sourceID int64)(Record,error){
 p,err:=plan(q);if err!=nil{return nil,err}
 return s.detailWithPlan(ctx,m,q,p,id,site,sourceID)
}
func(s *Store) detailWithPlan(ctx context.Context,m Manifest,q Query,p logcontract.Plan,id int64,site string,sourceID int64)(out Record,err error){
 if id<=0||sourceID<=0||site==""{return nil,errors.New("invalid event identity")}
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{
  identity:="site="+quote(site)+" AND source_id="+strconv.FormatInt(sourceID,10)
  base:=s.projectedIdentityRelation(m,q.Category,q.Start,q.End,false,1,0,listColumns+",detail",identity)
  rows,e:=selectRecords(ctx,db,"SELECT "+listColumns+",detail FROM "+base+" WHERE "+p.Predicate+" AND id=? AND site=? AND source_id=? LIMIT 1",1,append(append([]any{},p.Args...),id,site,sourceID)...)
  if e!=nil{return e};if len(rows)==0{return errors.New("event not found")};out=rows[0];return nil
 });return out,err
}

func commonFilters(q Query,includeType bool)Query{
 q.Category="common";f:=map[string]string{}
 for k,v:=range q.Filters{switch k{case "username","user_id","model_name","token_name","token_id","group_name","channel_id","channel_name":f[k]=v;case "type","stream_status":if includeType{f[k]=v}}}
 q.Filters=f;return q
}
func(s *Store) statWindow(ctx context.Context,db *sql.DB,m Manifest,q Query)error{
 p,e:=plan(commonFilters(q,false));if e!=nil{return e}
 _,e=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE stat_window AS SELECT "+listColumns+",detail,"+requestKey+" AS request_key FROM "+s.relation(m,"common",q.Start,q.End,false)+" WHERE "+p.Predicate,p.Args...);return e
}
func errorCond(code string)(string,[]any,error){
 if code=="stream_error"{return "type=2 AND is_stream AND stream_error",nil,nil}
 n,e:=strconv.Atoi(code);if e!=nil||n<0||n>9999{return "",nil,errors.New("invalid status code")};return "type=5 AND status_code=?",[]any{n},nil
}
func(s *Store) ErrorIPs(ctx context.Context,m Manifest,q Query,code string)(out []Record,err error){
 if q.Category!="common"{return nil,errors.New("common logs required")}
 cond,args,e:=errorCond(code);if e!=nil{return nil,e}
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{if e:=s.statWindow(ctx,db,m,q);e!=nil{return e};out,err=selectRecords(ctx,db,"SELECT ip,count(DISTINCT request_key) FILTER(WHERE "+cond+") AS error_count,count(*) FILTER(WHERE type=2) AS success_count FROM stat_window WHERE ip<>'' GROUP BY ip HAVING error_count>0 ORDER BY error_count DESC,ip LIMIT 50",50,args...);return err});return out,err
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
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{out,err=selectRecords(ctx,db,"SELECT "+listColumns+" FROM "+s.relation(m,"common",q.Start,q.End,false)+" WHERE "+p.Predicate+" ORDER BY created_at DESC,id DESC LIMIT 200",200,p.Args...);return err});return out,err
}
func(s *Store) ErrorDetail(ctx context.Context,m Manifest,q Query,code,ip string,id int64,site string,sourceID int64)(Record,error){
 p,e:=errorLogPlan(q,code,ip);if e!=nil{return nil,e}
 return s.detailWithPlan(ctx,m,q,p,id,site,sourceID)
}
