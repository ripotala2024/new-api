package mirror

import (
 "context"
 "database/sql"
 "encoding/json"
 "errors"
 "net/http"
 "net/url"
 "os"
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
 if start==0||start<c.SourceFrom{start=c.SourceFrom}
 if (end>0&&end<start)||start>now.Unix(){return q,true,nil}
 if end==0||end>=now.Unix(){if now.Unix()-m.DataAsOf>int64(c.MaxLagSeconds){return q,false,errSelfStale};end=m.DataAsOf-1}else if end>=m.DataAsOf{return q,false,errSelfCoverage}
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
func(s *Store) logCompatList(ctx context.Context,m Manifest,q Query,p logCompatRequest)(out logCompatPage,err error){
 out=logCompatPage{Page:p.Page,PageSize:p.PageSize}
 offset:=int64(p.Page-1)*int64(p.PageSize)
 err=s.ReadContext(ctx,func(ctx context.Context,db *sql.DB)error{
  for _,d:=range logDays(m,q){
   if e:=ctx.Err();e!=nil{return e}
   plan,e:=dayLogPlan(q,d);if e!=nil{return e}
   base:=s.projectedRelation(m,"common",d.start,d.end,false,1,0,listColumns+",detail")
   // The normalized key is only a candidate filter, never the exact
   // source identity. Unknown legacy provenance cannot be guessed.
   candidate:=plan.Predicate;args:=append([]any{},plan.Args...)
   match:="("+legacyKnownExpr+")";matchArgs:=[]any{}
   if p.RequestID!=""{
    candidate+=" AND request_id=?";args=append(args,strings.TrimSpace(p.RequestID))
    match+=" AND ("+legacyIDExpr+")=?";matchArgs=append(matchArgs,p.RequestID)
   }
   // Filter candidate rows after latest revision selection, count unknown
   // provenance separately. Never return a misleading empty match.
   var unknown,count int64
   sqlText:="SELECT count(*) FILTER(WHERE NOT ("+legacyKnownExpr+")),count(*) FILTER(WHERE "+match+") FROM "+base+" WHERE "+candidate
   countArgs:=append(append([]any{},matchArgs...),args...)
   if e=db.QueryRowContext(ctx,sqlText,countArgs...).Scan(&unknown,&count);e!=nil{return e}
   if unknown>0{return errSelfIdentityUnknown}
   out.Total+=count
   if offset>=count{offset-=count;continue}
   if len(out.Items)>=p.PageSize{continue}
   limit:=p.PageSize-len(out.Items)
   args=append(args,matchArgs...);args=append(args,limit,offset)
   rows,e:=selectRecords(ctx,db,"SELECT "+listColumns+",detail,"+legacyIDExpr+" AS legacy_id FROM "+base+" WHERE "+candidate+" AND "+match+" ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?",limit,args...)
   if e!=nil{return e}
   for _,r:=range rows{out.Items=append(out.Items,legacyLogWire(r))}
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
