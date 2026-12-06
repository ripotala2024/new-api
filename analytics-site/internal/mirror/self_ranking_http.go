package mirror

import(
 "context"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "net"
 "net/http"
 "sort"
 "strconv"
 "strings"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

const selfJobTimeout=25*time.Second
type selfRankingService struct{
 cfg SelfRankingConfig
 authURL,scopedAuthURL,identity string
 client *http.Client
 gate chan struct{}
 coldGate chan struct{}
}
func newSelfRankingService(c SelfRankingConfig,mode string,source Source)(*selfRankingService,error){
 if mode!="mirror"||c.Location==nil||c.SourceFrom<946684800||len(c.TrustedSites)==0||c.MaxLagSeconds<=0{return nil,errors.New("invalid self ranking configuration")}
 if c.HTTPConcurrency==0{c.HTTPConcurrency=16};if c.ColdConcurrency==0{c.ColdConcurrency=2};if c.TimeoutSeconds==0{c.TimeoutSeconds=int(selfJobTimeout/time.Second)}
 if c.HTTPConcurrency<1||c.HTTPConcurrency>64||c.ColdConcurrency<1||c.ColdConcurrency>4||c.ColdConcurrency>c.HTTPConcurrency||c.TimeoutSeconds<5||c.TimeoutSeconds>60{return nil,errors.New("invalid customer query limits")}
 endpoint,e:=selfAuthURL(c.AuthOrigin);if e!=nil{return nil,e}
 sourceID,e:=source.Identity();if e!=nil{return nil,e}
 // Separate all user-scoped keys from Portal keys, and from another source,
 // auth origin, timezone or trusted-site configuration.
 raw,_:=json.Marshal(struct{Source,Origin,Zone string;Floor int64;Sites []string}{sourceID,c.AuthOrigin,c.Location.String(),c.SourceFrom,c.TrustedSites})
 hash:=sha256.Sum256(raw)
 transport:=&http.Transport{Proxy:nil,DialContext:(&net.Dialer{Timeout:2*time.Second}).DialContext,TLSHandshakeTimeout:2*time.Second,ResponseHeaderTimeout:4*time.Second,IdleConnTimeout:45*time.Second,MaxIdleConnsPerHost:8,MaxConnsPerHost:8}
 return &selfRankingService{cfg:c,authURL:endpoint,scopedAuthURL:strings.TrimSuffix(endpoint,"/api/user/self")+"/api/analytics/auth/self-ranking",identity:hex.EncodeToString(hash[:]),client:&http.Client{Transport:transport,Timeout:5*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}},gate:make(chan struct{},c.HTTPConcurrency),coldGate:make(chan struct{},c.ColdConcurrency)},nil
}
type selfAuthResult struct{
 Success bool `json:"success"`
 Code string `json:"code"`
 Data struct{ID int64 `json:"id"`;Role int `json:"role"`;Status int `json:"status"`;Authorization string `json:"authorization"`} `json:"data"`
}
func selfFail(w http.ResponseWriter,status int,message string){
 if observed,ok:=w.(*customerAPIWriter);ok{observed.failed=true}
 writeJSON(w,status,map[string]any{"success":false,"message":message})
}
func(a *selfRankingService) authenticate(w http.ResponseWriter,r *http.Request)(int64,bool){return a.authenticateMinRole(w,r,1)}
func(a *selfRankingService) authenticateMinRole(w http.ResponseWriter,r *http.Request,minRole int)(int64,bool){
 w.Header().Set("Cache-Control","no-store")
 token:=logCompatAuthorization(r)
 if strings.HasPrefix(token,"nap_")&&minRole!=1{selfFail(w,403,"trace authorization receipt required");return 0,false}
 supplied:=strings.TrimSpace(r.Header.Get("New-Api-User"))
 // PATs must never be authorized by a profile:read check. Missing UID is
 // accepted only by the new authority endpoint, which returns live identity.
 scoped:=minRole==1&&(strings.HasPrefix(token,"nap_")||(token!=""&&supplied==""))
 endpoint:=a.authURL
 if scoped{endpoint=a.scopedAuthURL}
 req,e:=http.NewRequestWithContext(r.Context(),http.MethodGet,endpoint,nil)
 if e!=nil||endpoint==""{selfFail(w,503,"ranking authentication unavailable");return 0,false}
 for _,k:=range []string{"Authorization","New-Api-User","Accept-Language","X-Language"}{
  if v:=r.Header.Get(k);v!=""{req.Header.Set(k,v)}
 }
 // Preserve the certified old source cookie flow for non-PAT callers.
 // Never use it as a fallback if operation-specific authorization fails.
 if !scoped{if cookie,e:=r.Cookie("session");e==nil{req.AddCookie(cookie)}}
 resp,e:=a.client.Do(req)
 if e!=nil{selfFail(w,503,"ranking authentication unavailable");return 0,false}
 defer resp.Body.Close()
 raw,e:=io.ReadAll(io.LimitReader(resp.Body,256*1024+1))
 if e!=nil||len(raw)>256*1024{selfFail(w,503,"ranking authentication unavailable");return 0,false}
 var v selfAuthResult
 if e=json.Unmarshal(raw,&v);e!=nil{if resp.StatusCode==429{selfFail(w,429,"ranking query is busy, please try again later")}else{selfFail(w,503,"ranking authentication unavailable")};return 0,false}
 if !v.Success&&(resp.StatusCode==200||resp.StatusCode==401||resp.StatusCode==403||resp.StatusCode==429||resp.StatusCode==500){
  // Only known error codes cross the boundary, not arbitrary reflected
  // source messages containing credentials, URLs or profile data.
  code:=""
  switch v.Code{
  case "ACCESS_TOKEN_LEGACY_RETIRED","ACCESS_TOKEN_EXPIRED","ACCESS_TOKEN_SCOPE_DENIED","ACCESS_TOKEN_USER_MISMATCH","AUTH_UNAUTHORIZED","AUTH_USER_DISABLED","AUTH_INSUFFICIENT_PRIVILEGE","AUTH_SESSION_REVOKED","AUTH_TOKEN_EXPIRED":code=v.Code
  }
  if observed,ok:=w.(*customerAPIWriter);ok{observed.failed=true}
  writeJSON(w,resp.StatusCode,map[string]any{"success":false,"code":code,"message":"source authorization denied or unavailable"});return 0,false
 }
 if resp.StatusCode!=200||!v.Success||v.Data.ID<=0||v.Data.Status!=1||(v.Data.Role!=1&&v.Data.Role!=10&&v.Data.Role!=100)||(scoped&&v.Data.Authorization!="self-ranking:v1"){
  selfFail(w,401,"invalid ranking user identity");return 0,false
 }
 if supplied!=""||!scoped{
  requested,e:=strconv.ParseInt(supplied,10,64)
  if e!=nil||requested!=v.Data.ID{selfFail(w,401,"invalid ranking user identity");return 0,false}
 }
 if v.Data.Role<minRole{selfFail(w,403,"insufficient privilege");return 0,false}
 if version:=resp.Header.Get("Auth-Version");version!=""{w.Header().Set("Auth-Version",version)}
 return v.Data.ID,true
}
func(a *selfRankingService) cacheShapes(userID int64,p selfRequest)(full,page string){
 base:=fmt.Sprintf("self-ranking:v2:%s:%d:%s:%t",a.identity,userID,p.Scope,p.IncludeModels)
 return base+":full",fmt.Sprintf("%s:page:%d:%d",base,p.Limit,p.Offset)
}
// Hash the relevant immutable file inventory rather than the manifest ID.
// Unrelated snapshot updates must not invalidate fixed historical windows;
// any correction/rebuild affecting a requested day invalidates conservatively.
func selfCacheQuery(m Manifest,q Query)Query{
 files:=[]snapshot.File{}
 for _,file:=range m.Files{
  k,d,ok:=pathKindDay(file.Path)
  if ok&&(k=="common"||k=="rank-state")&&d>=day(q.Start)&&d<=day(q.End-1){files=append(files,file)}
 }
 sort.Slice(files,func(i,j int)bool{return files[i].Path<files[j].Path})
 raw,_:=json.Marshal(struct{Schema int;Rule,Zone string;Files []snapshot.File}{m.SchemaVersion,m.RuleVersion,m.Timezone,files})
 hash:=sha256.Sum256(raw)
 q.SnapshotID="self-window-"+hex.EncodeToString(hash[:])
 return q
}
func(s *Server) selfCached(ctx context.Context,q Query,full,page string,p selfRequest)(selfRankResult,bool){
 for i,shape:=range []string{full,page}{
  b,ok,_:=s.cache.getCached(ctx,q,shape);if !ok{continue}
  var result selfRankResult
  if json.Unmarshal(b,&result)!=nil||result.Total<0||int64(len(result.Items))>result.Total{continue}
  if i==0{if int64(len(result.Items))!=result.Total{continue};return selfPage(result,p),true}
  expected:=result.Total
  if p.Limit>0{
   expected-=p.Offset;if expected<0{expected=0};if expected>int64(p.Limit){expected=int64(p.Limit)}
  }
  if int64(len(result.Items))!=expected{continue}
  return result,true
 }
 return selfRankResult{},false
}
func(s *Server) selfCacheSet(ctx context.Context,q Query,shape string,result selfRankResult){
 raw,e:=json.Marshal(result);if e!=nil||len(raw)>maxCacheResultBytes-1024||ctx.Err()!=nil{return}
 if e=s.cache.client.Set(ctx,s.cache.key(q,shape),raw,time.Duration(s.cache.Policy().SelfTTL)*time.Second).Err();e!=nil{s.cache.failures.Add(1)}
}
func(s *Server) serveSelfRanking(w http.ResponseWriter,r *http.Request){
 a:=s.selfRanking
 if a==nil||r.Method!=http.MethodGet{selfFail(w,404,"not found");return}
 // Bound the number of authenticated HTTP waiters separately from the
 // shared heavy-query gate. This endpoint never opens a PG log connection.
 select{case a.gate<-struct{}{}:defer func(){<-a.gate}();default:selfFail(w,429,"ranking query is busy, please try again later");return}
 ctx,cancel:=context.WithTimeout(r.Context(),time.Duration(a.cfg.TimeoutSeconds+5)*time.Second);defer cancel()
 r=r.WithContext(ctx)
 userID,ok:=a.authenticate(w,r);if !ok{return}
 now:=time.Now().In(a.cfg.Location)
 p,e:=parseSelfRequest(r.URL.Query(),now);if e!=nil{selfFail(w,400,e.Error());return}
 m:=s.store.Current()
 q,empty,e:=selfWindow(a.cfg,m,p,now);if e!=nil{selfFail(w,200,e.Error());return}
 w.Header().Set("X-Analytics-Snapshot",m.ID)
 w.Header().Set("X-Analytics-Data-As-Of",strconv.FormatInt(m.DataAsOf,10))
 if empty{writeJSON(w,200,selfEnvelope(selfRankResult{},p));return}
 cacheQuery:=selfCacheQuery(m,q)
 fullShape,pageShape:=a.cacheShapes(userID,p)
 if result,ok:=s.selfCached(ctx,cacheQuery,fullShape,pageShape,p);ok{
  if observed,ok:=w.(*customerAPIWriter);ok{observed.cacheHit=true}
  writeJSON(w,200,selfEnvelope(result,p));return
 }
 st:=s.syncer.Status()
 if customerMaintenance(st){selfFail(w,429,"ranking query is busy, please try again later");return}
 // Keep at most two cold HTTP callers, so external traffic cannot fill
 // every shared pending slot. Cache hits are not subject to this gate.
 select{case a.coldGate<-struct{}{}:defer func(){<-a.coldGate}();default:selfFail(w,429,"ranking query is busy, please try again later");return}
 // Independent customer queue and immutable read-only DuckDB lane.
 // Cold queries yield during exclusive maintenance; cache hits need no engine.
 stopWarm:=s.jobs.beginForeground();defer stopWarm()
 job,e:=s.selfJobs.StartWaiting(s.jobContext,s.cache.key(cacheQuery,pageShape),"self-ranking",m.ID,time.Duration(a.cfg.TimeoutSeconds)*time.Second,func(work context.Context)(json.RawMessage,error){
  if result,ok:=s.selfCached(work,cacheQuery,fullShape,pageShape,p);ok{return json.Marshal(result)}
  st:=s.syncer.Status();if customerMaintenance(st){return nil,errBulkBusy}
  full,result,e:=s.selfStore.selfRank(work,m,q,userID,a.cfg.TrustedSites,p)
  if e!=nil{return nil,e}
  if work.Err()!=nil{return nil,work.Err()}
  if full!=nil{s.selfCacheSet(work,cacheQuery,fullShape,*full)}else{s.selfCacheSet(work,cacheQuery,pageShape,result)}
  return json.Marshal(result)
 })
 if e!=nil{selfFail(w,429,"ranking query is busy, please try again later");return}
 waiterID:=job.WaiterID
 defer s.selfJobs.Release(job.ID,waiterID)
 timer:=time.NewTicker(50*time.Millisecond);defer timer.Stop()
 for{
  if job.State=="success"&&job.Result!=nil{
   var result selfRankResult
   if e=json.Unmarshal(job.Result,&result);e!=nil{selfFail(w,200,"ranking query failed");return}
   writeJSON(w,200,selfEnvelope(result,p));return
  }
  if job.State=="failed"||job.State=="canceled"{
   msg:="ranking query failed, please try again later"
   switch job.Error{case "SELF_RANK_SITE":msg=errSelfSite.Error();case "SELF_RANK_IDENTITY_UNKNOWN":msg=errSelfIdentityUnknown.Error();case "QUERY_RESULT_LIMIT":msg=errSelfBudget.Error();case "QUERY_TIMEOUT":msg="ranking query timeout"}
   selfFail(w,200,msg);return
  }
  select{case <-ctx.Done():selfFail(w,200,"ranking query timeout");return;case <-timer.C:}
  job,ok=s.selfJobs.Poll(job.ID,waiterID)
  if !ok{selfFail(w,200,"ranking query failed, please try again later");return}
 }
}
