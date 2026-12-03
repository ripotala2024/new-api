package mirror

import(
 "context"
 "database/sql"
 "encoding/base64"
 "encoding/json"
 "errors"
 "fmt"
 "math"
 "sort"
 "strconv"
 "strings"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/logcontract"
)

type logDayRange struct{start,end int64}
func logDays(m Manifest,q Query)[]logDayRange{
 seen:=map[string]bool{}
 for _,f:=range m.Files{k,d,ok:=pathKindDay(f.Path);if ok&&k==q.Category&&d>=day(q.Start)&&d<=day(q.End-1){seen[d]=true}}
 out:=[]logDayRange{}
 for left:=todayStart(time.Unix(q.Start,0));left<q.End;left+=86400{
  if !seen[day(left)]{continue}
  start,end:=left,left+86400
  if start<q.Start{start=q.Start};if end>q.End{end=q.End}
  out=append(out,logDayRange{start,end})
 }
 // Newest first. Drawing/task still use their original global ID ordering.
 for l,r:=0,len(out)-1;l<r;l,r=l+1,r-1{out[l],out[r]=out[r],out[l]}
 return out
}
// Projection for revision selection and filtering, with no wide detail/UA
// columns and no mutable predicate pushed below revision deduplication.
func logFilterColumns(q Query)string{
 cols:=[]string{"id","site","source_id","created_at"};seen:=map[string]bool{"id":true,"site":true,"source_id":true,"created_at":true}
 add:=func(c string){if !seen[c]{cols=append(cols,c);seen[c]=true}}
 if q.Category=="common"{add("type")}
 if q.Category=="drawing"||q.Category=="task"{add("submit_time")}
 for _,k:=range []string{"username","model_name","token_name","group_name","channel_id","request_id","upstream_request_id","ip","type","login_method","mj_id","task_id","platform","status","action"}{
  if q.Filters[k]!=""{add(k)}
 }
 if q.Filters["stream_status"]!=""{add("stream_error")}
 return strings.Join(cols,",")
}
func dayLogPlan(q Query,d logDayRange)(logcontract.Plan,error){q.Start=d.start;q.End=d.end;return plan(q)}
func(s *Store) countLogDays(ctx context.Context,db *sql.DB,m Manifest,q Query)(int64,error){
 if _,e:=plan(q);e!=nil{return 0,e}
 days:=logDays(m,q);var total int64
 projection:=logFilterColumns(q)
 for i,d:=range days{
  reportQueryPhase(ctx,"log_count",i,len(days))
  if e:=ctx.Err();e!=nil{return 0,e}
  p,e:=dayLogPlan(q,d);if e!=nil{return 0,e}
  base:=s.projectedRelation(m,q.Category,d.start,d.end,false,1,0,projection)
  var n int64
  if e=db.QueryRowContext(ctx,"SELECT count(*) FROM "+base+" WHERE "+p.Predicate,p.Args...).Scan(&n);e!=nil{return 0,fmt.Errorf("count logs %s: %w",day(d.start),e)}
  total+=n
 }
 reportQueryPhase(ctx,"log_count",len(days),len(days))
 return total,nil
}
// The asynchronous exact count retains the immutable Manifest, not a live
// connection. Each day (or smaller identity shard) closes its engine before
// admitting the next slice. A page request can run between any two slices.
// Count the exact latest revision per identity, before applying filters.
const maxLogCountSegments=64
type logDayCountLoader func(context.Context,Query,func(context.Context)(int64,error))(int64,error)
func(s *Store) CountLogs(ctx context.Context,m Manifest,q Query)(int64,error){return s.countLogsWithDays(ctx,m,q,nil)}
// Log summaries count exact latest event revisions (not request identities).
// ConsumeQuota uses original quota units, including only type=2 consumption.
// A decimal string preserves the integral amount across JSON transport.
type logQuerySummary struct{
 Total int64 `json:"total"`
 ConsumeQuota int64 `json:"consume_quota,string"`
}
type logDaySummaryLoader func(context.Context,Query,func(context.Context)(logQuerySummary,error))(logQuerySummary,error)
func addLogSummary(a,b logQuerySummary)(logQuerySummary,error){
 add:=func(x,y int64)(int64,error){
  if y>0&&x>math.MaxInt64-y||y<0&&x<math.MinInt64-y{return 0,errors.New("log summary exceeds integer range")}
  return x+y,nil
 }
 count,e:=add(a.Total,b.Total);if e!=nil{return logQuerySummary{},e}
 quota,e:=add(a.ConsumeQuota,b.ConsumeQuota);if e!=nil{return logQuerySummary{},e}
 return logQuerySummary{Total:count,ConsumeQuota:quota},nil
}
func(s *Store) countLogsWithDays(ctx context.Context,m Manifest,q Query,load logDayCountLoader)(int64,error){
 var adapter logDaySummaryLoader
 if load!=nil{
  adapter=func(work context.Context,daily Query,compute func(context.Context)(logQuerySummary,error))(logQuerySummary,error){
   n,e:=load(work,daily,func(slice context.Context)(int64,error){v,e:=compute(slice);return v.Total,e})
   return logQuerySummary{Total:n},e
  }
 }
 v,e:=s.summarizeLogsWithDays(ctx,m,q,false,adapter)
 return v.Total,e
}
func(s *Store) summarizeLogsWithDays(ctx context.Context,m Manifest,q Query,amount bool,load logDaySummaryLoader)(logQuerySummary,error){
 if _,e:=plan(q);e!=nil{return logQuerySummary{},e}
 days:=logDays(m,q);var total logQuerySummary
 projection:=logFilterColumns(q)
 if amount{projection+=",quota"}
 for i,d:=range days{
  p,e:=dayLogPlan(q,d);if e!=nil{return logQuerySummary{},e}
  var count func(int,int)(logQuerySummary,error)
  count=func(parts,bucket int)(logQuerySummary,error){
   if e:=ctx.Err();e!=nil{return logQuerySummary{},e}
   var n logQuerySummary
   e:=s.readCountSlice(ctx,func(work context.Context,db *sql.DB)error{
    reportQueryPhase(work,"log_count",i,len(days))
    base:=s.projectedRelation(m,q.Category,d.start,d.end,false,parts,bucket,projection)
    if amount{
     return db.QueryRowContext(work,"SELECT count(*),CAST(coalesce(sum(quota) FILTER(WHERE type=2),0) AS BIGINT) FROM "+base+" WHERE "+p.Predicate,p.Args...).Scan(&n.Total,&n.ConsumeQuota)
    }
    return db.QueryRowContext(work,"SELECT count(*) FROM "+base+" WHERE "+p.Predicate,p.Args...).Scan(&n.Total)
   })
   if e==nil{return n,nil}
   if ctx.Err()!=nil{return logQuerySummary{},ctx.Err()}
   if parts>=maxLogCountSegments||(!errors.Is(e,context.DeadlineExceeded)&&!resourceRetryable(e)){return logQuerySummary{},e}
   // A particularly dense day should not monopolize the engine. Split
   // only the failed shard; hash(site,source_id) mod N keeps every revision
   // of an identity in one bucket. Never double-count a successful shard.
   a,e:=count(parts*2,bucket);if e!=nil{return logQuerySummary{},e}
   b,e:=count(parts*2,bucket+parts);if e!=nil{return logQuerySummary{},e}
   return addLogSummary(a,b)
  }
  var n logQuerySummary
  if load!=nil{
   daily:=q;daily.Start,daily.End,daily.Preset=d.start,d.end,""
   n,e=load(ctx,daily,func(work context.Context)(logQuerySummary,error){if err:=work.Err();err!=nil{return logQuerySummary{},err};return count(1,0)})
  }else{n,e=count(1,0)}
  if e!=nil{return logQuerySummary{},fmt.Errorf("count logs %s: %w",day(d.start),e)}
  total,e=addLogSummary(total,n);if e!=nil{return logQuerySummary{},e}
 }
 if e:=ctx.Err();e!=nil{return logQuerySummary{},e}
 reportQueryPhase(ctx,"log_count",len(days),len(days))
 return total,nil
}
func cursorOf(row Record)pageCursor{return pageCursor{intValue(row["id"]),intValue(row["created_at"]),textValue(row["site"]),intValue(row["source_id"])}}
func cursorBefore(a,b pageCursor,timeOrdered bool)bool{
 if timeOrdered&&a.CreatedAt!=b.CreatedAt{return a.CreatedAt>b.CreatedAt}
 if a.ID!=b.ID{return a.ID>b.ID};if a.Site!=b.Site{return a.Site>b.Site};return a.SourceID>b.SourceID
}
type eventIdentity struct{Site string;SourceID int64}
func logIdentityPredicate(ids []pageCursor)string{
 parts:=make([]string,len(ids))
 for i,id:=range ids{parts[i]="(site="+quote(id.Site)+" AND source_id="+strconv.FormatInt(id.SourceID,10)+")"}
 if len(parts)==0{return "FALSE"};return strings.Join(parts," OR ")
}
func(s *Store) listLogDays(ctx context.Context,db *sql.DB,m Manifest,q Query,limit int,cur pageCursor)(out LogPage,err error){
 out.Items=[]Record{}
 timeOrdered:=q.Category=="common"||q.Category=="login"
 if _,err=plan(q);err!=nil{return}
 days:=logDays(m,q);projection:=logFilterColumns(q)
 selected:=[]pageCursor{}
 for _,d:=range days{
  if e:=ctx.Err();e!=nil{return out,e}
  if timeOrdered&&cur.ID>0&&d.start>cur.CreatedAt{continue}
  p,e:=dayLogPlan(q,d);if e!=nil{return out,e}
  pred,args:=p.Predicate,append([]any{},p.Args...)
  if cur.ID>0{
   if timeOrdered{pred+=" AND (created_at,id,site,source_id)<(?,?,?,?)";args=append(args,cur.CreatedAt,cur.ID,cur.Site,cur.SourceID)}else{pred+=" AND (id,site,source_id)<(?,?,?)";args=append(args,cur.ID,cur.Site,cur.SourceID)}
  }
  n:=limit+1;if timeOrdered{n-=len(selected)}
  if n<=0{break}
  base:=s.projectedRelation(m,q.Category,d.start,d.end,false,1,0,projection)
  rows,e:=selectRecords(ctx,db,"SELECT id,created_at,site,source_id FROM "+base+" WHERE "+pred+" ORDER BY "+p.Order+",site DESC,source_id DESC LIMIT ?",n,append(args,n)...)
  if e!=nil{return out,fmt.Errorf("log identities %s: %w",day(d.start),e)}
  for _,row:=range rows{selected=append(selected,cursorOf(row))}
  if timeOrdered{if len(selected)>=limit+1{break}}else{
   // ID ordering is independent of day for task/drawing; keep the exact
   // global top N from each day's top N with a bounded Go merge.
   sort.Slice(selected,func(i,j int)bool{return cursorBefore(selected[i],selected[j],false)})
   if len(selected)>limit+1{selected=selected[:limit+1]}
  }
 }
 if len(selected)>limit{
  selected=selected[:limit];raw,e:=json.Marshal(selected[len(selected)-1]);if e!=nil{return out,e}
  out.NextCursor=base64.RawURLEncoding.EncodeToString(raw)
 }
 if len(selected)==0{return out,nil}
 byDay:=map[string][]pageCursor{}
 for _,id:=range selected{d:=day(id.CreatedAt);byDay[d]=append(byDay[d],id)}
 withClient:=timeOrdered
 wide:=listColumns;if withClient{wide+=",detail"}
 hydrated:=map[eventIdentity]Record{}
 for _,d:=range days{
  ids:=byDay[day(d.start)];if len(ids)==0{continue}
  p,e:=dayLogPlan(q,d);if e!=nil{return out,e}
  base:=s.projectedIdentityRelation(m,q.Category,d.start,d.end,false,1,0,wide,logIdentityPredicate(ids))
  rows,e:=selectRecords(ctx,db,"SELECT "+wide+" FROM "+base+" WHERE "+p.Predicate,len(ids),p.Args...)
  if e!=nil{return out,fmt.Errorf("hydrate log identities %s: %w",day(d.start),e)}
  for _,r:=range rows{
   id:=eventIdentity{textValue(r["site"]),intValue(r["source_id"])}
   if withClient{
    info:=detailFields(r)
    for _,k:=range clientDetailKeys{if v,ok:=info[k].(string);ok&&v!=""{r[k]=v}}
    for _,k:=range []string{"usage_backfill_status","error_type","error_code"}{if v,ok:=info[k].(string);ok&&v!=""{r[k]=v}}
    delete(r,"detail")
   }
   hydrated[id]=r
  }
 }
 for _,id:=range selected{
  row,ok:=hydrated[eventIdentity{id.Site,id.SourceID}];if !ok{return out,errors.New("pinned log identity hydration mismatch")}
  out.Items=append(out.Items,row)
 }
 return out,nil
}
func(s *Store) listLogs(ctx context.Context,m Manifest,q Query,limit int,after string,includeTotal bool)(out LogPage,err error){
 if limit<1||limit>200{return out,errors.New("invalid page size")}
 cur,e:=parseCursor(after);if e!=nil{return out,e}
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{
  out,err=s.listLogDays(ctx,db,m,q,limit,cur);if err!=nil{return err}
  if includeTotal{out.Total,err=s.countLogDays(ctx,db,m,q);out.TotalKnown=err==nil}
  return err
 });return
}
func(s *Store) List(ctx context.Context,m Manifest,q Query,limit int,after string)(LogPage,error){return s.listLogs(ctx,m,q,limit,after,true)}
func(s *Store) ListWithoutTotal(ctx context.Context,m Manifest,q Query,limit int,after string)(LogPage,error){return s.listLogs(ctx,m,q,limit,after,false)}
