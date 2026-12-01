package mirror

import (
 "errors"
 "fmt"
 "net/url"
 "os"
 "strconv"
 "strings"
 "time"
)

// Disabled unless the operator explicitly opts into a single-source isolated
// compatibility test. Neither this config nor a client header grants identity.
type SelfRankingConfig struct{
 Enabled bool
 AuthOrigin string
 SourceFrom int64
 TrustedSites []string
 Location *time.Location
 MaxLagSeconds int
 Budget EngineBudget
 HTTPConcurrency,ColdConcurrency,TimeoutSeconds int
}
func readSelfRankingConfig(mode,localSite string)(SelfRankingConfig,error){return readSelfRankingConfigFrom(os.Getenv,mode,localSite)}
func readSelfRankingConfigFrom(get func(string)string,mode,localSite string)(c SelfRankingConfig,err error){
 raw:=get("ANALYTICS_SELF_RANKING_ENABLED")
 if raw==""||raw=="0"{return c,nil}
 if raw!="1"||mode!="mirror"||get("ANALYTICS_SELF_RANKING_ACK")!="isolated-compatibility-test"{return c,errors.New("self ranking requires explicit isolated compatibility acknowledgement in mirror mode")}
 c.Enabled=true
 c.AuthOrigin=get("ANALYTICS_SELF_RANKING_AUTH_ORIGIN")
 if _,err=selfAuthURL(c.AuthOrigin);err!=nil{return c,err}
 zone:=get("ANALYTICS_SELF_RANKING_TIMEZONE");if zone==""{zone="Asia/Shanghai"}
 if c.Location,err=time.LoadLocation(zone);err!=nil{return c,errors.New("invalid self ranking source timezone")}
 from,err:=time.ParseInLocation("2006-01-02",get("ANALYTICS_SELF_RANKING_SOURCE_FROM"),c.Location)
 if err!=nil||from.Unix()<946684800||from.After(time.Now()){return c,errors.New("self ranking requires certified source retention floor YYYY-MM-DD")}
 c.SourceFrom=from.Unix()
 raw=get("ANALYTICS_SELF_RANKING_TRUSTED_SITES");if raw==""{raw=localSite}
 seen:=map[string]bool{}
 for _,site:=range strings.Split(raw,","){
  site=strings.TrimSpace(site)
  if site==""||len(site)>64{return c,errors.New("invalid self ranking trusted site")}
  if !seen[site]{seen[site]=true;c.TrustedSites=append(c.TrustedSites,site)}
 }
 if len(c.TrustedSites)>32{return c,errors.New("too many self ranking trusted sites")}
 c.MaxLagSeconds,err=envIntFrom(get,"ANALYTICS_SELF_RANKING_MAX_LAG_SECONDS",300,30,3600);if err!=nil{return c,err}
 c.Budget.MemoryMB,err=envIntFrom(get,"ANALYTICS_SELF_RANKING_MEMORY_MB",128,128,512);if err!=nil{return c,err}
 c.Budget.SpillMB,err=envIntFrom(get,"ANALYTICS_SELF_RANKING_SPILL_MB",256,256,8192);if err!=nil{return c,err}
 c.Budget.Threads=1
 c.HTTPConcurrency,err=envIntFrom(get,"ANALYTICS_SELF_RANKING_HTTP_CONCURRENCY",16,1,64);if err!=nil{return c,err}
 c.ColdConcurrency,err=envIntFrom(get,"ANALYTICS_SELF_RANKING_COLD_CONCURRENCY",2,1,4);if err!=nil{return c,err}
 c.TimeoutSeconds,err=envIntFrom(get,"ANALYTICS_SELF_RANKING_TIMEOUT_SECONDS",25,5,60);if err!=nil{return c,err}
 if c.ColdConcurrency>c.HTTPConcurrency{return c,errors.New("cold concurrency exceeds HTTP concurrency")}
 return c,nil
}
func selfAuthURL(origin string)(string,error){
 u,e:=url.Parse(origin)
 if e!=nil||u==nil||(u.Scheme!="http"&&u.Scheme!="https")||u.Hostname()==""||u.User!=nil||u.RawQuery!=""||u.ForceQuery||u.Fragment!=""||u.RawPath!=""||(u.Path!=""&&u.Path!="/"){return "",errors.New("self ranking auth origin must be a fixed http(s) origin")}
 u.Path="/api/user/self"
 return u.String(),nil
}
type selfRequest struct{
 Scope string
 Start,End int64 // old inclusive start/end; 0,0 means all
 Page,Limit int
 Offset int64
 IncludeModels bool
}
func selfParseDate(field,v string,loc *time.Location)(time.Time,bool,error){
 if t,e:=time.ParseInLocation("2006-01-02 15:04:05",v,loc);e==nil{return t,false,nil}
 if t,e:=time.ParseInLocation("2006-01-02",v,loc);e==nil{return t,true,nil}
 return time.Time{},false,fmt.Errorf("invalid %s: expected YYYY-MM-DD or YYYY-MM-DD HH:mm:ss",field)
}
// Match controller/ranking.go, including legacy invalid-limit defaults,
// custom-date fallback, and the one-day pagination boundary normalization.
func parseSelfRequest(v url.Values,now time.Time)(p selfRequest,err error){
 p.Scope=v.Get("scope")
 if p.Scope!="token"&&p.Scope!="group"&&p.Scope!="model"{return p,errors.New("invalid scope")}
 p.IncludeModels=p.Scope=="token"&&v.Get("include_models")=="true"
 p.Page,_=strconv.Atoi(v.Get("page"))
 if p.Page<0{p.Page=0}
 loc:=now.Location()
 midnight:=time.Date(now.Year(),now.Month(),now.Day(),0,0,0,0,loc)
 start,end:=midnight,now
 if p.Page>0{
  a,b:=strings.TrimSpace(v.Get("start_date")),strings.TrimSpace(v.Get("end_date"))
  if a==""||b==""{return p,errors.New("start_date and end_date are required when page is specified")}
  start,_,err=selfParseDate("start_date",a,loc);if err!=nil{return}
  var dateOnly bool;end,dateOnly,err=selfParseDate("end_date",b,loc);if err!=nil{return}
  dayStart:=time.Date(start.Year(),start.Month(),start.Day(),0,0,0,0,loc)
  if !start.Equal(dayStart){return p,errors.New("start_date must be at 00:00:00")}
  next:=dayStart.AddDate(0,0,1);dayEnd:=next.Add(-time.Second)
  if dateOnly{end=time.Date(end.Year(),end.Month(),end.Day(),23,59,59,0,loc)}else if end.Equal(next){end=dayEnd}
  if !end.After(start){return p,errors.New("end_date must be after start_date")}
  if end.After(dayEnd){return p,fmt.Errorf("time range must not exceed one day: use %s 00:00:00 to %s 23:59:59",dayStart.Format("2006-01-02"),dayStart.Format("2006-01-02"))}
  p.Limit,_=strconv.Atoi(v.Get("page_size"));if p.Limit<=0{p.Limit=50};if p.Limit>100{p.Limit=100}
  if int64(p.Page-1)>(int64(^uint64(0)>>1)-int64(p.Limit))/int64(p.Limit){return p,errors.New("invalid page")}
  p.Offset=int64(p.Page-1)*int64(p.Limit)
 }else{
  limit:=v.Get("limit");if !v.Has("limit"){limit="50"}
  p.Limit,_=strconv.Atoi(limit)
  switch p.Limit{case 0,50,100,200:default:p.Limit=50}
  switch v.Get("period"){
  case "week":weekday:=int(now.Weekday());if weekday==0{weekday=7};start=midnight.AddDate(0,0,1-weekday)
  case "month":start=time.Date(now.Year(),now.Month(),1,0,0,0,0,loc)
  case "last7":start=now.AddDate(0,0,-7)
  case "last30":start=now.AddDate(0,0,-30)
  case "last90":start=now.AddDate(0,0,-90)
  case "last180":start=now.AddDate(0,0,-180)
  case "all":return p,nil
  case "custom":
   if t,_,e:=selfParseDate("start_date",v.Get("start_date"),loc);e==nil{start=t}
   if t,only,e:=selfParseDate("end_date",v.Get("end_date"),loc);e==nil{end=t;if only{end=t.Add(24*time.Hour-time.Second)}}
  }
 }
 p.Start,p.End=start.Unix(),end.Unix()
 return p,nil
}
var errSelfCoverage=errors.New("ranking time range is not fully covered by analytics snapshot")
var errSelfStale=errors.New("ranking data is not up to date, please try again later")
var errSelfSite=errors.New("ranking source identity is not certified")
var errSelfIdentityUnknown=errors.New("ranking request identity provenance incomplete; replay the requested history before querying")
var errSelfBudget=errors.New("ranking result exceeds resource budget")

// PG uses closed seconds. The snapshot certifies a half-open interval.
// SourceFrom is an operator-certified lower bound of the retained PG data,
// not simply the oldest imported day. Never silently treat absent history
// as zero. Live windows may end at the certified watermark if fresh enough.
func selfWindow(c SelfRankingConfig,m Manifest,p selfRequest,now time.Time)(q Query,empty bool,err error){
 q=Query{Category:"common",SnapshotID:m.ID}
 if m.ID==""||m.Bulk!=nil||m.DataAsOf<=m.CoverageStart{return q,false,errSelfCoverage}
 start,end:=p.Start,p.End
 if start<=0{start=c.SourceFrom;end=0}
 if start<c.SourceFrom{start=c.SourceFrom}
 if end>0&&end<start{return q,true,nil}
 if start>now.Unix(){return q,true,nil}
 if end==0||end>=now.Unix(){
  if now.Unix()-m.DataAsOf>int64(c.MaxLagSeconds){return q,false,errSelfStale}
  end=m.DataAsOf-1
 }else if end>=m.DataAsOf{return q,false,errSelfCoverage}
 if start<m.CoverageStart{return q,false,errSelfCoverage}
 if end<start{return q,false,errSelfCoverage}
 q.Start,q.End=start,end+1
 return q,false,nil
}

// Preserve exact legacy wire field names, integer types, and optional
// token-only details. This is independent of the Portal rank-wire format.
type selfMetrics struct{
 Quota int64 `json:"quota"`
 PromptTokens int64 `json:"prompt_tokens"`
 CompletionTokens int64 `json:"completion_tokens"`
 CacheTokens int64 `json:"cache_tokens"`
 CacheCreationTokens int64 `json:"cache_creation_tokens"`
 TotalTokens int64 `json:"total_tokens"`
 RequestCount int64 `json:"request_count"`
 ErrorCount int64 `json:"error_count"`
 ErrorRate float64 `json:"error_rate"`
 AvgUseTime float64 `json:"avg_use_time"`
 RetrySuccessCount int64 `json:"retry_success_count"`
 RetryFailedCount int64 `json:"retry_failed_count"`
 DirectErrorCount int64 `json:"direct_error_count"`
}
type selfModelDetail struct{
 ModelName string `json:"model_name"`
 selfMetrics
}
type selfRankItem struct{
 ID int64 `json:"id"`
 Name string `json:"name"`
 UserName string `json:"user_name,omitempty"`
 Group string `json:"group,omitempty"`
 OriginalQuota float64 `json:"original_quota"`
 selfMetrics
 ModelDetails []selfModelDetail `json:"model_details,omitempty"`
}
type selfRankResult struct{
 Items []selfRankItem `json:"items"`
 Total int64 `json:"total"`
}
func selfPage(full selfRankResult,p selfRequest)selfRankResult{
 if p.Limit==0{return full}
 out:=selfRankResult{Total:full.Total}
 if p.Offset>=int64(len(full.Items)){return out}
 end:=p.Offset+int64(p.Limit);if end>int64(len(full.Items)){end=int64(len(full.Items))}
 out.Items=full.Items[int(p.Offset):int(end)]
 return out
}
type selfPagination struct{
 Page int `json:"page"`
 PageSize int `json:"page_size"`
 Total int64 `json:"total"`
 TotalPages int64 `json:"total_pages"`
}
type selfResponse struct{
 Success bool `json:"success"`
 Data []selfRankItem `json:"data"`
 Pagination *selfPagination `json:"pagination,omitempty"`
}
func selfEnvelope(result selfRankResult,p selfRequest)selfResponse{
 out:=selfResponse{Success:true,Data:result.Items}
 if p.Page>0{n:=int64(p.Limit);out.Pagination=&selfPagination{Page:p.Page,PageSize:p.Limit,Total:result.Total,TotalPages:(result.Total+n-1)/n}}
 return out
}
