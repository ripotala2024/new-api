package mirror

import(
 "context"
 "database/sql"
 "encoding/json"
 "errors"
 "fmt"
 "path/filepath"
 "sort"
 "strconv"
 "strings"
 "time"
)

// Reuse immutable day states. The legacy API groups by raw (nonempty)
// request_id, unlike the Portal's site-qualified request identity. The
// normalized snapshot can reproduce the legacy result only on a certified
// source (no lost NULL/whitespace IDs, duplicate source events, etc).
const selfSiteLength="CAST(split_part(request_key,':',2) AS BIGINT)"
const selfSiteSQL="substring(request_key,4+length(split_part(request_key,':',2)),"+selfSiteLength+")"
const selfKeySQL="CASE WHEN missing THEN request_key ELSE concat('R:',substring(request_key,5+length(split_part(request_key,':',2))+"+selfSiteLength+")) END"
const selfStateFields="missing,token_id,token_name,username,group_name,model_name,quota,original_quota,prompt_tokens,completion_tokens,cache_tokens,cache_creation_tokens,use_time_sum,use_time_count,local_errors,has_success"
func selfStateProjection(input string)string{
 return "SELECT "+selfKeySQL+" AS legacy_key,"+selfSiteSQL+" AS origin_site,"+selfStateFields+" FROM ("+input+")"
}
type selfRankInput struct{target,success string}
func(s *Store) selfRankInputs(m Manifest,q Query,userID int64)[]selfRankInput{
 facts:=map[string]int64{};states:=map[string][]string{}
 for _,file:=range m.Files{
  k,d,ok:=pathKindDay(file.Path);if !ok||d<day(q.Start)||d>day(q.End-1){continue}
  if k=="common"{facts[d]+=file.Rows}else if k=="rank-state"{states[d]=append(states[d],quote(filepath.Join(s.Root,file.Path)))}
 }
 dates:=[]string{};for d:=range facts{dates=append(dates,d)};sort.Strings(dates)
 user:=strconv.FormatInt(userID,10)
 inputs:=[]selfRankInput{}
 for _,d:=range dates{
  dt,_:=time.ParseInLocation("2006-01-02",d,tz);left,right:=dt.Unix(),dt.AddDate(0,0,1).Unix()
  if q.Start<=left&&q.End>=right&&len(states[d])>0{
   paths:=states[d]
   for len(paths)>0{
    n:=len(paths);if n>128{n=128}
    relation:="read_parquet(["+strings.Join(paths[:n],",")+"])"
    inputs=append(inputs,selfRankInput{
     target:selfStateProjection("SELECT "+stateColumns+" FROM "+relation+" WHERE user_id="+user),
     success:"SELECT "+selfKeySQL+" AS legacy_key FROM "+relation+" WHERE has_success AND NOT missing",
    })
    paths=paths[n:]
   }
   continue
  }
  if left<q.Start{left=q.Start};if right>q.End{right=q.End}
  parts:=segmentCount(facts[d],32768)
  pred:=fmt.Sprintf(" AND created_at >= %d AND created_at < %d",left,right)
  for b:=0;b<parts;b++{
   // Resolve event revisions before user predicates. Do not resurrect an
   // old version belonging to this user if a correction changed ownership.
   base:=s.projectedRelation(m,"common",left,right,false,parts,b,rankProjection)
   narrow:=s.projectedRelation(m,"common",left,right,false,parts,b,"created_at,request_id,type")
   inputs=append(inputs,selfRankInput{
    target:selfStateProjection(stateSelect(base,pred+" AND user_id="+user)),
    success:"SELECT concat('R:',request_id) AS legacy_key FROM "+narrow+" WHERE type=2 AND request_id<>''"+pred,
   })
  }
 }
 return inputs
}

func(s *Store) prepareSelfRank(ctx context.Context,db *sql.DB,m Manifest,q Query,userID int64,sites []string)error{
 if userID<=0||len(sites)==0{return errSelfSite}
 empty:=selfStateProjection(stateSelect("("+emptyRelation()+")",""))
 if _,e:=db.ExecContext(ctx,"CREATE TEMP TABLE self_base AS "+empty);e!=nil{return e}
 chunks:=s.selfRankInputs(m,q,userID)
 for _,chunk:=range chunks{
  if e:=ctx.Err();e!=nil{return e}
  if _,e:=db.ExecContext(ctx,"INSERT INTO self_base "+chunk.target);e!=nil{return e}
 }
 allowed:=make([]string,len(sites));for i,site:=range sites{allowed[i]=quote(site)}
 var invalid int64
 if e:=db.QueryRowContext(ctx,"SELECT count(*) FROM self_base WHERE origin_site IS NULL OR origin_site NOT IN ("+strings.Join(allowed,",")+")").Scan(&invalid);e!=nil{return e}
 if invalid>0{return errSelfSite}
 // First resolve errors that succeeded in this user's own rows. Only look
 // up remaining error identities globally, as the old success CTE requires.
 for _,stmt:=range []string{
  "CREATE TEMP TABLE self_errors AS SELECT DISTINCT legacy_key FROM self_base WHERE local_errors>0 AND NOT missing",
  "CREATE TEMP TABLE self_success AS SELECT DISTINCT b.legacy_key FROM self_base b SEMI JOIN self_errors e USING(legacy_key) WHERE b.has_success AND NOT b.missing",
  "DELETE FROM self_errors WHERE legacy_key IN (SELECT legacy_key FROM self_success)",
 }{if _,e:=db.ExecContext(ctx,stmt);e!=nil{return e}}
 for _,chunk:=range chunks{
  var unresolved int64
  if e:=db.QueryRowContext(ctx,"SELECT count(*) FROM self_errors").Scan(&unresolved);e!=nil{return e}
  if unresolved==0{break}
  if _,e:=db.ExecContext(ctx,"INSERT INTO self_success SELECT DISTINCT b.legacy_key FROM ("+chunk.success+") b SEMI JOIN self_errors e USING(legacy_key)");e!=nil{return e}
  if _,e:=db.ExecContext(ctx,"DELETE FROM self_errors WHERE legacy_key IN (SELECT legacy_key FROM self_success)");e!=nil{return e}
 }
 return nil
}

const selfAggSums="sum(b.quota) AS quota,sum(b.original_quota) AS original_quota,sum(b.prompt_tokens) AS prompt_tokens,sum(b.completion_tokens) AS completion_tokens,sum(b.cache_tokens) AS cache_tokens,sum(b.cache_creation_tokens) AS cache_creation_tokens,sum(b.use_time_sum) AS latency_sum,sum(b.use_time_count) AS latency_count,sum(b.local_errors) AS local_errors"
const selfOutputMetrics="quota,original_quota,prompt_tokens,completion_tokens,cache_tokens,cache_creation_tokens,request_count,error_count,avg_use_time,retry_success_count,retry_failed_count,direct_error_count"
func selfAggregate(keys,where string)string{
 // A request can occur across several channels/models/days. Group by exact
 // legacy identity inside the selected dimension, not daily distinct counts.
 inner:="SELECT "+keys+",b.legacy_key,b.missing,"+selfAggSums+",bool_or(s.legacy_key IS NOT NULL) AS succeeded FROM self_base b LEFT JOIN self_success s USING(legacy_key) "+where+" GROUP BY "+keys+",b.legacy_key,b.missing"
 cols:=[]string{}
 for _,k:=range []string{"quota","prompt_tokens","completion_tokens","cache_tokens","cache_creation_tokens"}{cols=append(cols,"CAST(coalesce(sum("+k+"),0) AS BIGINT) AS "+k)}
 cols=append(cols,
  "coalesce(sum(original_quota),0) AS original_quota",
  "count(*) AS request_count",
  "count(*) FILTER(WHERE local_errors>0 AND NOT succeeded) AS error_count",
  "coalesce(sum(latency_sum)/nullif(sum(latency_count),0),0) AS avg_use_time",
  "CAST(coalesce(sum(local_errors) FILTER(WHERE NOT missing AND succeeded),0) AS BIGINT) AS retry_success_count",
  "CAST(coalesce(sum(local_errors) FILTER(WHERE NOT missing AND NOT succeeded),0) AS BIGINT) AS retry_failed_count",
  "CAST(coalesce(sum(local_errors) FILTER(WHERE missing),0) AS BIGINT) AS direct_error_count")
 return "SELECT "+keys+","+strings.Join(cols,",")+" FROM ("+inner+") GROUP BY "+keys
}
func selfMainSQL(scope string)(string,error){
 var keys,identity string
 switch scope{
 case "token":keys="token_id,token_name,username,group_name";identity="token_id AS id,token_name AS name,username AS user_name,group_name"
 case "group":keys="group_name";identity="CAST(0 AS BIGINT) AS id,group_name AS name,'' AS user_name,'' AS group_name"
 case "model":keys="model_name";identity="CAST(0 AS BIGINT) AS id,model_name AS name,'' AS user_name,'' AS group_name"
 default:return "",errors.New("invalid scope")
 }
 return "SELECT "+identity+","+selfOutputMetrics+" FROM ("+selfAggregate(keys,"")+")",nil
}
func selfSelection(limit int,offset int64)string{
 q:="SELECT * FROM self_groups ORDER BY quota DESC,id,name,user_name,group_name"
 if limit>0{q+=" LIMIT "+strconv.Itoa(limit)+" OFFSET "+strconv.FormatInt(offset,10)}
 return q
}
func scanSelfMetrics(m *selfMetrics,original *float64)[]any{
 return []any{&m.Quota,original,&m.PromptTokens,&m.CompletionTokens,&m.CacheTokens,&m.CacheCreationTokens,&m.RequestCount,&m.ErrorCount,&m.AvgUseTime,&m.RetrySuccessCount,&m.RetryFailedCount,&m.DirectErrorCount}
}
func(m *selfMetrics)finish(){
 m.TotalTokens=m.PromptTokens+m.CompletionTokens+m.CacheTokens+m.CacheCreationTokens
 if m.RequestCount>0{m.ErrorRate=float64(m.ErrorCount)/float64(m.RequestCount)*100}
}
const selfMaxRows=10000
const selfMaxDetailRows=20000
const selfFullCacheGroups=1000
type selfTokenGroup struct{ID int64;Group string}
func readSelfRows(ctx context.Context,db *sql.DB,total int64,p selfRequest,full bool)(out selfRankResult,err error){
 out.Total=total
 limit,offset:=p.Limit,p.Offset
 if full{limit,offset=0,0}
 if limit==0&&total>selfMaxRows{return out,errSelfBudget}
 if offset>=total{return out,nil}
 selection:=selfSelection(limit,offset)
 rows,e:=db.QueryContext(ctx,selection);if e!=nil{return out,e}
 encodedBytes:=128 // result envelope and commas
 for rows.Next(){
  var item selfRankItem
  if e=rows.Scan(append([]any{&item.ID,&item.Name,&item.UserName,&item.Group},scanSelfMetrics(&item.selfMetrics,&item.OriginalQuota)...)...);e!=nil{rows.Close();return out,e}
  item.finish()
  raw,e:=json.Marshal(item);if e!=nil{rows.Close();return out,e}
  encodedBytes+=len(raw)+1
  if encodedBytes>maxCacheResultBytes-1024{rows.Close();return out,errSelfBudget}
  out.Items=append(out.Items,item)
 }
 e=rows.Err();rows.Close();if e!=nil{return out,e}
 if p.IncludeModels&&len(out.Items)>0{
  // Exactly one model-detail aggregation for the requested token/group
  // pairs. Old semantics intentionally group by token_id and group, not
  // token name, and include token_id=0.
  detailSQL:=selfAggregate("token_id,group_name,model_name","WHERE EXISTS (SELECT 1 FROM ("+selection+") selected WHERE selected.id=b.token_id AND selected.group_name=b.group_name)")
  details,e:=db.QueryContext(ctx,"SELECT token_id,group_name,model_name,"+selfOutputMetrics+" FROM ("+detailSQL+") ORDER BY token_id,group_name,quota DESC,model_name")
  if e!=nil{return out,e}
  defer details.Close()
  groups:=map[selfTokenGroup][]selfModelDetail{};sizes:=map[selfTokenGroup]int{};n,detailBytes:=0,0
  for details.Next(){
   n++;if n>selfMaxDetailRows{return out,errSelfBudget}
   var k selfTokenGroup;var d selfModelDetail;var unused float64
   if e=details.Scan(append([]any{&k.ID,&k.Group,&d.ModelName},scanSelfMetrics(&d.selfMetrics,&unused)...)...);e!=nil{return out,e}
   d.finish()
   raw,e:=json.Marshal(d);if e!=nil{return out,e}
   sizes[k]+=len(raw)+1;detailBytes+=len(raw)+1
   if encodedBytes+detailBytes>maxCacheResultBytes-1024{return out,errSelfBudget}
   groups[k]=append(groups[k],d)
  }
  if e=details.Err();e!=nil{return out,e}
  for i:=range out.Items{
   item:=&out.Items[i];k:=selfTokenGroup{item.ID,item.Group}
   // The legacy API repeats details for different names of the same
   // token/group. Bound the serialized duplicates before marshaling.
   if len(groups[k])>0{encodedBytes+=sizes[k]+20}
   if encodedBytes>maxCacheResultBytes-1024{return out,errSelfBudget}
   item.ModelDetails=groups[k]
  }
 }
 raw,e:=json.Marshal(out);if e!=nil{return out,e}
 if len(raw)>maxCacheResultBytes-1024{return out,errSelfBudget}
 return out,nil
}

// For ordinary users cache the full sorted grouping once, then slice pages.
// Large result sets are not silently truncated: bounded page computation is
// used instead; an oversized unlimited request fails explicitly.
func(s *Store) selfRank(ctx context.Context,m Manifest,q Query,userID int64,sites []string,p selfRequest)(full *selfRankResult,page selfRankResult,err error){
 if p.Limit<0||p.Offset<0||p.Limit>200{return nil,page,errors.New("invalid rank page")}
 err=s.Read(ctx,func(db *sql.DB)error{
  if e:=s.prepareSelfRank(ctx,db,m,q,userID,sites);e!=nil{return e}
  stmt,e:=selfMainSQL(p.Scope);if e!=nil{return e}
  if _,e=db.ExecContext(ctx,"CREATE TEMP TABLE self_groups AS "+stmt);e!=nil{return e}
  var total int64
  if e=db.QueryRowContext(ctx,"SELECT count(*) FROM self_groups").Scan(&total);e!=nil{return e}
  if total<=selfFullCacheGroups||p.Limit==0{
   all,e:=readSelfRows(ctx,db,total,p,true)
   if e==nil{full=&all;page=selfPage(all,p);return nil}
   if p.Limit==0||!errors.Is(e,errSelfBudget){return e}
  }
  page,e=readSelfRows(ctx,db,total,p,false)
  return e
 })
 return
}
