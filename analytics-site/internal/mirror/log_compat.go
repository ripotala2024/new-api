package mirror

import (
 "context"
 "database/sql"
 "encoding/json"
 "errors"
 "net/http"
 "net/url"
 "os"
 "sort"
 "strconv"
 "strings"
 "time"
)
type LogCompatConfig struct{Enabled bool;Auth SelfRankingConfig}
func readLogCompatConfig(mode,site string)(LogCompatConfig,error){return readLogCompatConfigFrom(os.Getenv,mode,site)}
func readLogCompatConfigFrom(get func(string)string,mode,site string)(c LogCompatConfig,err error){
 raw:=get("ANALYTICS_LOG_COMPAT_ENABLED");if raw==""||raw=="0"{return c,nil}
 if raw!="1"||mode!="mirror"||get("ANALYTICS_LOG_COMPAT_ACK")!="isolated-redacted-compatibility-test"{return c,errors.New("log compatibility requires explicit isolated redacted-detail acknowledgement")}
 c.Enabled=true
 a:=SelfRankingConfig{Enabled:true,AuthOrigin:get("ANALYTICS_LOG_COMPAT_AUTH_ORIGIN"),Location:tz,TrustedSites:[]string{site}}
 if _,e:=selfAuthURL(a.AuthOrigin);e!=nil{return c,e}
 from,e:=time.ParseInLocation("2006-01-02",get("ANALYTICS_LOG_COMPAT_SOURCE_FROM"),tz);if e!=nil||from.Unix()<946684800||from.After(time.Now()){return c,errors.New("log compatibility requires certified source retention floor YYYY-MM-DD")}
 a.SourceFrom=from.Unix();a.MaxLagSeconds,e=envIntFrom(get,"ANALYTICS_LOG_COMPAT_MAX_LAG_SECONDS",300,30,3600);if e!=nil{return c,e};c.Auth=a
 return c,nil
}
type logCompatRequest struct{Page,PageSize int;Start,End int64;RequestID,UpstreamID string;Filters map[string]string}
func parseLogCompat(v url.Values)(p logCompatRequest,err error){
 p.Page,_=strconv.Atoi(v.Get("p"));if p.Page<=0{p.Page=1}
 p.PageSize,_=strconv.Atoi(v.Get("page_size"))
 if p.PageSize==0{p.PageSize,_=strconv.Atoi(v.Get("ps"))};if p.PageSize==0{p.PageSize,_=strconv.Atoi(v.Get("size"))};if p.PageSize==0{p.PageSize=10}
 if p.PageSize>100{p.PageSize=100}
 if p.PageSize<1||int64(p.Page-1)>100000/int64(p.PageSize){return p,errors.New("invalid page")}
 p.RequestID,p.UpstreamID=v.Get("request_id"),v.Get("upstream_request_id")
 if p.RequestID==""&&p.UpstreamID==""{return p,errors.New("request_id or upstream_request_id required")}
 if len(p.RequestID)>256||len(p.UpstreamID)>512{return p,errors.New("request identity too long")}
 for key,dst:=range map[string]*int64{"start_timestamp":&p.Start,"end_timestamp":&p.End}{if v.Get(key)!=""{n,e:=strconv.ParseInt(v.Get(key),10,64);if e!=nil||n<0||n>4102444800{return p,errors.New("invalid timestamp")};*dst=n}}
 if p.End>0&&p.Start>p.End{return p,errors.New("invalid time range")}
 p.Filters=map[string]string{}
 for _,k:=range []string{"type","username","token_name","model_name","ip","stream_status"}{if val:=v.Get(k);val!=""{p.Filters[k]=val}}
 if val:=v.Get("channel");val!=""{p.Filters["channel_id"]=val}
 if val:=v.Get("group");val!=""{p.Filters["group_name"]=val}
 if p.UpstreamID!=""{p.Filters["upstream_request_id"]=p.UpstreamID}
 for _,v:=range p.Filters{if len(v)>512{return p,errors.New("filter too long")}}
 return p,nil
}
func logCompatWindow(c SelfRankingConfig,m Manifest,p logCompatRequest,now time.Time)(q Query,empty bool,err error){
 q=Query{Category:"common",SnapshotID:m.ID,Filters:p.Filters}
 if m.ID==""||m.Bulk!=nil||m.DataAsOf<=m.CoverageStart{return q,false,errSelfCoverage}
 start,end:=p.Start,p.End
 if start==0{
  start=c.SourceFrom
  if m.CoverageStart>start{start=m.CoverageStart}
 }else if start<c.SourceFrom{
  start=c.SourceFrom
 }
 if (end>0&&end<start)||start>now.Unix(){return q,true,nil}
 if end==0||end>=m.DataAsOf{
  if now.Unix()-m.DataAsOf>int64(c.MaxLagSeconds){
   if end==0||end>=now.Unix(){return q,false,errSelfStale}
   return q,false,errSelfCoverage
  }
  end=m.DataAsOf-1
 }
 if p.Start==0&&end>=start&&end-start>=366*86400{start=end-(366*86400-1)}
 if start<m.CoverageStart||end<start||end-start>=366*86400{return q,false,errSelfCoverage}
 q.Start,q.End=start,end+1
 if _,e:=plan(q);e!=nil{return q,false,e}
 return q,false,nil
}
type logCompatPage struct{Page int `json:"page"`;PageSize int `json:"page_size"`;Total int64 `json:"total"`;Items []Record `json:"items"`}
func legacyLogWire(r Record)Record{
 out:=Record{}
 for _,k:=range []string{"id","user_id","created_at","type","quota","prompt_tokens","completion_tokens","token_id"}{out[k]=intValue(r[k])}
 for _,k:=range []string{"username","token_name","model_name","channel_name","ip","site"}{out[k]=textValue(r[k])}
 out["channel"]=intValue(r["channel_id"]);out["group"]=textValue(r["group_name"]);out["use_time"]=intValue(r["use_time"]);out["is_stream"]=r["is_stream"]==true
 if v:=r["frt_ms"];v!=nil{out["frt_ms"]=v};if v:=r["stream_error"];v!=nil{out["stream_error"]=v}
 if v:=textValue(r["legacy_id"]);v!=""{out["request_id"]=v}
 if v:=textValue(r["upstream_request_id"]);v!=""{out["upstream_request_id"]=v}
 // The warehouse intentionally does not store unrestricted source content or
 // arbitrary Other JSON. Keep the legacy field types, emit only retained
 // redacted detail, and mark the HTTP response as redacted compatibility.
 d:=map[string]any{};dec:=json.NewDecoder(strings.NewReader(textValue(r["detail"])));dec.UseNumber();_ = dec.Decode(&d);if d==nil{d=map[string]any{}}
 out["content"]=textValue(d["content"]);delete(d,"content")
 if v:=textValue(d["usage_backfill_status"]);v!=""{out["usage_backfill_status"]=v}
 sourceID:=intValue(r["source_id"])
 if site,ok:=d["_log_wire_site"].(string);ok{out["site"]=site;if n,ok:=d["_log_wire_source_id"].(json.Number);ok{sourceID,_=n.Int64()}}
 if sourceID>0{out["source_id"]=sourceID}
 stream:=map[string]any{};for _,key:=range []string{"status","end_reason","error_count"}{if val,ok:=d["stream_"+key];ok{stream[key]=val}}
 if len(stream)>0{d["stream_status"]=stream}
 if val,ok:=d["route_channels"];ok{d["admin_info"]=map[string]any{"use_channel":val}}
 for k:=range d{if strings.HasPrefix(k,"_"){delete(d,k)}}
 raw,_:=json.Marshal(d);out["other"]=string(raw)
 return out
}
type logCompatIdentity struct{site string;sourceID int64}

func logCompatFilterColumns(q Query,hasRequestID bool)string{
 cols:=logFilterColumns(q)
 if hasRequestID&&q.Filters["request_id"]==""{cols+=",request_id"}
 return cols
}

func buildIdentityPredicate(ids []logCompatIdentity)string{
 bySite:=map[string][]string{}
 sites:=make([]string,0,4)
 for _,id:=range ids{
  if _,ok:=bySite[id.site];!ok{sites=append(sites,id.site)}
  bySite[id.site]=append(bySite[id.site],strconv.FormatInt(id.sourceID,10))
 }
 sort.Strings(sites)
 clauses:=make([]string,0,len(sites))
 for _,site:=range sites{
  clauses=append(clauses,"(site="+quote(site)+" AND source_id IN ("+strings.Join(bySite[site],",")+"))")
 }
 return strings.Join(clauses," OR ")
}

func(s *Store) logCompatDayIdentities(ctx context.Context,db *sql.DB,m Manifest,q Query,d logDayRange,narrowCols,candidate string,candArgs []any)([]logCompatIdentity,error){
 var collect func(int,int)([]logCompatIdentity,error)
 collect=func(parts,bucket int)([]logCompatIdentity,error){
  if e:=ctx.Err();e!=nil{return nil,e}
  narrow:=s.projectedRelation(m,"common",d.start,d.end,false,parts,bucket,narrowCols)
  rows,e:=db.QueryContext(ctx,"SELECT DISTINCT site,source_id FROM "+narrow+" WHERE "+candidate,candArgs...)
  if e==nil{
   defer rows.Close()
   var out []logCompatIdentity
   for rows.Next(){
    var id logCompatIdentity
    if scanErr:=rows.Scan(&id.site,&id.sourceID);scanErr!=nil{return nil,scanErr}
    out=append(out,id)
   }
   return out,rows.Err()
  }
  if ctx.Err()!=nil{return nil,ctx.Err()}
  if parts>=maxLogCountSegments||!resourceRetryable(e){return nil,e}
  left,e:=collect(parts*2,bucket);if e!=nil{return nil,e}
  right,e:=collect(parts*2,bucket+parts);if e!=nil{return nil,e}
  return append(left,right...),nil
 }
 raw,e:=collect(1,0);if e!=nil||len(raw)==0{return nil,e}
 sort.Slice(raw,func(i,j int)bool{
  if raw[i].site!=raw[j].site{return raw[i].site<raw[j].site}
  return raw[i].sourceID<raw[j].sourceID
 })
 dedup:=raw[:0]
 for _,id:=range raw{
  if len(dedup)==0||dedup[len(dedup)-1]!=id{dedup=append(dedup,id)}
 }
 return dedup,nil
}

func(s *Store) logCompatList(ctx context.Context,m Manifest,q Query,p logCompatRequest)(out logCompatPage,err error){
 out=logCompatPage{Page:p.Page,PageSize:p.PageSize}
 offset:=int64(p.Page-1)*int64(p.PageSize)
 narrowCols:=logCompatFilterColumns(q,p.RequestID!="")
 const identityBatchSize=200
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{
  for _,d:=range logDays(m,q){
   if e:=ctx.Err();e!=nil{return e}
   plan,e:=dayLogPlan(q,d);if e!=nil{return e}
   // The normalized key is only a candidate filter, never the exact
   // source identity. Unknown legacy provenance cannot be guessed.
   candidate:=plan.Predicate;args:=append([]any{},plan.Args...)
   match:="("+legacyKnownExpr+")";matchArgs:=[]any{}
   if p.RequestID!=""{
    candidate+=" AND request_id=?";args=append(args,strings.TrimSpace(p.RequestID))
    match+=" AND ("+legacyIDExpr+")=?";matchArgs=append(matchArgs,p.RequestID)
   }
   // Narrow scan avoids loading wide detail/content columns for non-matching rows.
   identities,e:=s.logCompatDayIdentities(ctx,db,m,q,d,narrowCols,candidate,args)
   if e!=nil{return e}
   if len(identities)==0{continue}
   // Filter candidate rows after latest revision selection, count unknown
   // provenance separately. Never return a misleading empty match.
   var dayCount int64
   countArgs:=append(append([]any{},matchArgs...),args...)
   for startIdx:=0;startIdx<len(identities);startIdx+=identityBatchSize{
    endIdx:=startIdx+identityBatchSize;if endIdx>len(identities){endIdx=len(identities)}
    base:=s.projectedIdentityRelation(m,"common",d.start,d.end,false,1,0,listColumns+",detail",buildIdentityPredicate(identities[startIdx:endIdx]))
    var unknown,chunkCount int64
    sqlText:="SELECT count(*) FILTER(WHERE NOT ("+legacyKnownExpr+")),count(*) FILTER(WHERE "+match+") FROM "+base+" WHERE "+candidate
    if e=db.QueryRowContext(ctx,sqlText,countArgs...).Scan(&unknown,&chunkCount);e!=nil{return e}
    if unknown>0{return errSelfIdentityUnknown}
    dayCount+=chunkCount
   }
   out.Total+=dayCount
   if offset>=dayCount{offset-=dayCount;continue}
   if len(out.Items)>=p.PageSize{continue}
   limit:=p.PageSize-len(out.Items)
   if len(identities)<=identityBatchSize{
    base:=s.projectedIdentityRelation(m,"common",d.start,d.end,false,1,0,listColumns+",detail",buildIdentityPredicate(identities))
    fetchArgs:=append(append([]any{},args...),matchArgs...)
    fetchArgs=append(fetchArgs,limit,offset)
    rows,e:=selectRecords(ctx,db,"SELECT "+listColumns+",detail,"+legacyIDExpr+" AS legacy_id FROM "+base+" WHERE "+candidate+" AND "+match+" ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?",limit,fetchArgs...)
    if e!=nil{return e}
    for _,r:=range rows{out.Items=append(out.Items,legacyLogWire(r))}
    offset=0
    continue
   }
   need:=int(offset)+limit
   var matched []Record
   for startIdx:=0;startIdx<len(identities);startIdx+=identityBatchSize{
    endIdx:=startIdx+identityBatchSize;if endIdx>len(identities){endIdx=len(identities)}
    base:=s.projectedIdentityRelation(m,"common",d.start,d.end,false,1,0,listColumns+",detail",buildIdentityPredicate(identities[startIdx:endIdx]))
    fetchArgs:=append(append([]any{},args...),matchArgs...)
    fetchArgs=append(fetchArgs,need)
    rows,e:=selectRecords(ctx,db,"SELECT "+listColumns+",detail,"+legacyIDExpr+" AS legacy_id FROM "+base+" WHERE "+candidate+" AND "+match+" ORDER BY created_at DESC,id DESC LIMIT ?",need,fetchArgs...)
    if e!=nil{return e}
    matched=append(matched,rows...)
   }
   sort.Slice(matched,func(i,j int)bool{
    ci,cj:=intValue(matched[i]["created_at"]),intValue(matched[j]["created_at"])
    if ci!=cj{return ci>cj}
    return intValue(matched[i]["id"])>intValue(matched[j]["id"])
   })
   startPos:=int(offset)
   endPos:=startPos+limit;if endPos>len(matched){endPos=len(matched)}
   for _,r:=range matched[startPos:endPos]{out.Items=append(out.Items,legacyLogWire(r))}
   offset=0
  }
  return nil
 });return
}
func(s *Server) serveLogCompat(w http.ResponseWriter,r *http.Request){
 a:=s.logCompat;if a==nil{selfFail(w,404,"not found");return}
 select{case a.gate<-struct{}{}:defer func(){<-a.gate}();default:selfFail(w,429,"log lookup busy");return}
 ctx,cancel:=context.WithTimeout(r.Context(),30*time.Second);defer cancel();r=r.WithContext(ctx)
 if _,ok:=a.authenticateMinRole(w,r,10);!ok{return}
 p,e:=parseLogCompat(r.URL.Query());if e!=nil{selfFail(w,400,e.Error());return}
 m:=s.store.Current();q,empty,e:=logCompatWindow(a.cfg,m,p,time.Now())
 if e!=nil{selfFail(w,200,e.Error());return}
 w.Header().Set("X-Analytics-Log-Detail","redacted")
 w.Header().Set("X-Analytics-Snapshot",m.ID);w.Header().Set("X-Analytics-Data-As-Of",strconv.FormatInt(m.DataAsOf,10))
 out:=logCompatPage{Page:p.Page,PageSize:p.PageSize}
 if !empty{
  if customerMaintenance(s.syncer.Status()){selfFail(w,429,"log lookup busy");return}
  select{case a.coldGate<-struct{}{}:defer func(){<-a.coldGate}();default:selfFail(w,429,"log lookup busy");return}
  // Operational trace lookups remain in the admin lane; they cannot
  // consume the reserved customer-ranking engine or queue.
  defer s.jobs.beginForeground()()
  out,e=s.store.logCompatList(ctx,m,q,p)
  if e!=nil{if errors.Is(e,errSelfIdentityUnknown){selfFail(w,200,"log identity provenance incomplete; replay requested history")}else{selfFail(w,200,"log lookup failed or exceeded resource budget")};return}
 }
 body,e:=json.Marshal(map[string]any{"success":true,"message":"","data":out})
 if e!=nil||len(body)>maxCacheResultBytes{selfFail(w,200,"log lookup result exceeds resource budget");return}
 w.Header().Set("Content-Type","application/json; charset=utf-8");w.Header().Set("Cache-Control","no-store");_,_=w.Write(body)
}
