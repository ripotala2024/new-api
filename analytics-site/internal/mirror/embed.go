package mirror

import (
 "context"
 "crypto/hmac"
 "crypto/rand"
 "crypto/sha256"
 "encoding/base64"
 "encoding/hex"
 "encoding/json"
 "errors"
 "net"
 "net/http"
 "net/url"
 "strconv"
 "strings"
 "time"
)

// Retained only as a source compatibility type; former deployment signing
// secrets and parent origins are no longer used or accepted for authentication.
type EmbedConfig struct{Secret,ParentOrigin string}

const embedSessionHeader="X-Analytics-Embed-Session"
const embedFrameHeader="X-Analytics-Embed-Frame"
const embedSessionTTL=30*time.Minute
const embedTicketTTL=90*time.Second

type embedClaims struct {
 Page string `json:"page"`
 BillWrite bool `json:"bill_write,omitempty"`
 Parent string `json:"parent"`
 Nonce string `json:"nonce"`
 UserID int64 `json:"uid"`
 Expires int64 `json:"exp"`
}
const embedErrorGovernancePage="error-governance"
const embedErrorOverviewPage="error-overview"
const embedErrorAlertDeliveryPage="error-alert-delivery"
func embedPage(p string)bool{return p=="overview"||p=="logs"||p=="rank"||p=="bills"||p==embedErrorGovernancePage||p==embedErrorOverviewPage||p==embedErrorAlertDeliveryPage}

// Exact HTTPS origins and HTTP loopback origins only. No paths, credentials,
// wildcards, whitespace, or CSP delimiters in frame-ancestors.
func embedOrigin(raw string)(string,bool){
 if raw==""||len(raw)>512||strings.ContainsAny(raw," \t\r\n;,'\"*\\"){return "",false}
 u,e:=url.Parse(strings.TrimSuffix(raw,"/"))
 if e!=nil||u==nil||(u.Scheme!="https"&&u.Scheme!="http")||u.Hostname()==""||u.User!=nil||u.Path!=""||u.RawPath!=""||u.RawQuery!=""||u.ForceQuery||u.Fragment!=""||u.Opaque!=""{return "",false}
 host:=strings.ToLower(u.Hostname())
 ip:=net.ParseIP(host)
 if u.Scheme=="http"&&host!="localhost"&&(ip==nil||!ip.IsLoopback()){return "",false}
 if ip==nil{
  for _,c:=range host{if !(c>='a'&&c<='z'||c>='0'&&c<='9'||c=='.'||c=='-'){return "",false}}
 }else if strings.Contains(host,":"){host="["+host+"]"}
 port:=u.Port()
 if port!=""{n,e:=strconv.Atoi(port);if e!=nil||n<1||n>65535{return "",false};if !(u.Scheme=="https"&&n==443||u.Scheme=="http"&&n==80){host+=":"+strconv.Itoa(n)}}
 return u.Scheme+"://"+host,true
}
// InsecureHTTP configures only the standalone administrator cookie.
// Embed tickets use request headers, not cookies. TLS termination and
// local HTTP must not disable authentication against the fixed mirror PG.
func(s *Server) embedAvailable()bool{return s.opt.Mode=="mirror"}
func(s *Server) signEmbed(kind string,c embedClaims)(string,error){
 raw,e:=json.Marshal(c);if e!=nil{return "",e}
 body:=base64.RawURLEncoding.EncodeToString(raw)
 mac:=hmac.New(sha256.New,s.secret[:]);mac.Write([]byte("analytics-embed-v2|"+kind+"|"+body))
 return body+"."+base64.RawURLEncoding.EncodeToString(mac.Sum(nil)),nil
}
func(s *Server) verifyEmbed(kind,raw string,now time.Time)(c embedClaims,ok bool){
 if len(raw)>4096||raw==""{return c,false}
 body,sig,found:=strings.Cut(raw,".");if !found{return c,false}
 b,e:=base64.RawURLEncoding.DecodeString(sig);if e!=nil{return c,false}
 mac:=hmac.New(sha256.New,s.secret[:]);mac.Write([]byte("analytics-embed-v2|"+kind+"|"+body))
 if !hmac.Equal(b,mac.Sum(nil)){return c,false}
 data,e:=base64.RawURLEncoding.DecodeString(body);if e!=nil||json.Unmarshal(data,&c)!=nil{return c,false}
 parent,valid:=embedOrigin(c.Parent);nonce,nerr:=hex.DecodeString(c.Nonce)
 return c,valid&&parent==c.Parent&&nerr==nil&&len(nonce)==16&&c.UserID>0&&embedPage(c.Page)&&(!c.BillWrite||c.Page=="bills")&&c.Expires>now.Unix()
}
func sameEmbed(a,b embedClaims)bool{return a.Page==b.Page&&a.Parent==b.Parent&&a.Nonce==b.Nonce&&a.UserID==b.UserID&&a.BillWrite==b.BillWrite}

// Existing management access token, never an inference token. Check against
// this warehouse's fixed source using a parameterized, read-only query.
// Do not SELECT or return the token, do not mirror it, and suppress PG errors.
// Send only a domain-separated digest as the PG parameter, not the bearer token.
func(s Source) embedAdmin(ctx context.Context,uid int64,token string)(bool,error){
 return s.embedSourceAdmin(ctx,uid,token,false)
}
// Production log deletion is not an ordinary read/analysis permission. A
// dedicated error-governance page grant requires a source root (role 100)
// credential, even when the caller requests a ticket directly.
func(s Source) embedSourceAdmin(ctx context.Context,uid int64,token string,rootOnly bool)(bool,error){
 ctx,cancel:=context.WithTimeout(context.WithValue(ctx,sourceTimeoutKey{},5),5*time.Second);defer cancel()
 conn,e:=s.connect(ctx);if e!=nil{return false,errors.New("EMBED_SOURCE_AUTH_UNAVAILABLE")}
 defer conn.Close(context.Background())
 if strings.HasPrefix(token,"nap_")||strings.HasPrefix(token,"aeg_"){return false,nil}
 active,e:=legacyEmbedAllowed(ctx,conn)
 if e!=nil{return false,errors.New("EMBED_SOURCE_AUTH_UNAVAILABLE")}
 if !active{return false,nil}
 var ok bool
 digest:=sha256.Sum256([]byte("analytics-admin-sk-v1|"+token))
 e=conn.QueryRow(ctx,`SELECT EXISTS(SELECT 1 FROM public.users WHERE id=$1 AND sha256(convert_to('analytics-admin-sk-v1|' || access_token::text,'UTF8'))=$2 AND status=1 AND role IN (10,100) AND (NOT $3::boolean OR role=100) AND deleted_at IS NULL AND btrim(username)<>'')`,uid,digest[:],rootOnly).Scan(&ok)
 if e!=nil{return false,errors.New("EMBED_SOURCE_AUTH_UNAVAILABLE")}
 return ok,nil
}
func validEmbedCredential(raw,uidRaw string)(string,int64,bool){
 token:=strings.TrimPrefix(raw,"Bearer ")
 uid,e:=strconv.ParseInt(uidRaw,10,64)
 return token,uid,e==nil&&uid>0&&strings.HasPrefix(raw,"Bearer ")&&len(token)>=16&&len(token)<=256&&!strings.ContainsAny(token," \t\r\n")
}
func(s *Server) admitEmbedIssue(now time.Time)bool{
 s.embedIssueMu.Lock();defer s.embedIssueMu.Unlock()
 if s.embedIssueWindow.IsZero()||now.Sub(s.embedIssueWindow)>=time.Minute{s.embedIssueWindow=now;s.embedIssueCount=0}
 if s.embedIssueBusy||s.embedIssueCount>=60{return false}
 s.embedIssueBusy=true;s.embedIssueCount++;return true
}
func(s *Server) releaseEmbedIssue(){s.embedIssueMu.Lock();s.embedIssueBusy=false;s.embedIssueMu.Unlock()}

// Called server-to-server by ops-site with a New API-issued scoped receipt
// (PAT stations), or the existing SK + UID during the legacy transition.
// No client-supplied authentication endpoint, no shared embed key.
func(s *Server) issueEmbed(w http.ResponseWriter,r *http.Request){
 if !s.embedAvailable(){fail(w,403,"EMBED_MIRROR_REQUIRED");return}
 if r.Header.Get("X-Analytics-Action")!="1"{fail(w,403,"ACTION_HEADER_REQUIRED");return}
 token,uid,valid:=validEmbedCredential(r.Header.Get("Authorization"),r.Header.Get("New-Api-User"))
 if !valid{fail(w,401,"EMBED_ADMIN_REQUIRED");return}
 var b struct{Page string `json:"page"`;ParentOrigin string `json:"parent_origin"`;BillWrite bool `json:"bill_write,omitempty"`}
 if decode(w,r,&b)!=nil||!embedPage(b.Page)||(b.BillWrite&&b.Page!="bills"){fail(w,400,"INVALID_EMBED_TICKET");return}
 parent,ok:=embedOrigin(b.ParentOrigin);if !ok{fail(w,400,"INVALID_EMBED_PARENT");return}
 if !s.admitEmbedIssue(time.Now()){fail(w,429,"EMBED_AUTH_BUSY");return};defer s.releaseEmbedIssue()
 // A source binding change requires an independently reviewed restart.
 if s.activationBlocked(){fail(w,503,"EMBED_SOURCE_AUTH_UNAVAILABLE");return}
 var allowed bool
 var e error
 sourceGrant:=strings.HasPrefix(token,"aeg_")
 if strings.HasPrefix(token,"nap_"){fail(w,403,"EMBED_PAT_GRANT_REQUIRED");return}
 if sourceGrant{
  if !validEmbedSourceGrant(token){fail(w,403,"EMBED_ADMIN_REQUIRED");return}
  allowed,e=s.opt.Source.embedSourceGrant(r.Context(),uid,token,b.Page,parent,b.BillWrite)
 }else{
  allowed,e=s.opt.Source.embedSourceAdmin(r.Context(),uid,token,b.Page==embedErrorGovernancePage||b.Page==embedErrorOverviewPage||b.Page==embedErrorAlertDeliveryPage)
 }
 if e!=nil{fail(w,503,"EMBED_SOURCE_AUTH_UNAVAILABLE");return}
 if !allowed{if b.Page==embedErrorGovernancePage||b.Page==embedErrorOverviewPage||b.Page==embedErrorAlertDeliveryPage{fail(w,403,"EMBED_ROOT_REQUIRED")}else{fail(w,403,"EMBED_ADMIN_REQUIRED")};return}
 if s.cache==nil||s.cache.client==nil{fail(w,503,"EMBED_AUTH_UNAVAILABLE");return}
 ctx,cancel:=context.WithTimeout(r.Context(),2*time.Second);defer cancel()
 if !s.cache.Health(ctx){fail(w,503,"EMBED_AUTH_UNAVAILABLE");return}
 // The source receipt is single-use, independently of the existing iframe
 // ticket nonce. The Redis marker outlives the receipt's entire 60s TTL.
 if sourceGrant{
  used,e:=s.cache.client.SetNX(ctx,s.cache.prefix+"embed-source-grant-v1:"+embedSourceGrantHash(token),"1",3*time.Minute).Result()
  if e!=nil{fail(w,503,"EMBED_AUTH_UNAVAILABLE");return}
  if !used{fail(w,401,"EMBED_SOURCE_GRANT_USED");return}
 }
 var nonce [16]byte;if _,e=rand.Read(nonce[:]);e!=nil{fail(w,503,"EMBED_AUTH_UNAVAILABLE");return}
 now:=time.Now()
 frame:=embedClaims{Page:b.Page,BillWrite:b.BillWrite,Parent:parent,Nonce:hex.EncodeToString(nonce[:]),UserID:uid,Expires:now.Add(embedSessionTTL+embedTicketTTL).Unix()}
 ticket:=frame;ticket.Expires=now.Add(embedTicketTTL).Unix()
 frameRaw,e:=s.signEmbed("frame",frame);if e!=nil{fail(w,503,"EMBED_AUTH_UNAVAILABLE");return}
 ticketRaw,e:=s.signEmbed("ticket",ticket);if e!=nil{fail(w,503,"EMBED_AUTH_UNAVAILABLE");return}
 writeJSON(w,200,map[string]string{"frame":frameRaw,"ticket":ticketRaw})
}

// Only a server-signed, scoped frame grant may relax frame-ancestors.
// The grant itself contains no data access credential and is safe in the URL.
func(s *Server) embedFrameParent(r *http.Request)string{
 if !s.embedAvailable()||(r.URL.Path!="/"&&r.URL.Path!="/index.html")||r.URL.Query().Get("embed")!="1"{return ""}
 frame,ok:=s.verifyEmbed("frame",r.URL.Query().Get("frame"),time.Now())
 if !ok||frame.Page==embedErrorAlertDeliveryPage||frame.Page!=r.URL.Query().Get("page"){return ""}
 return frame.Parent
}
func embeddedRequested(r *http.Request)bool{return r.Header.Get("X-Analytics-Embed")!=""||r.Header.Get(embedSessionHeader)!=""||r.Header.Get(embedFrameHeader)!=""}
func(s *Server) embeddedAuthenticated(r *http.Request)bool{
 if !s.embedAvailable(){return false}
 now:=time.Now()
 frame,ok:=s.verifyEmbed("frame",r.Header.Get(embedFrameHeader),now);if !ok{return false}
 session,ok:=s.verifyEmbed("session",r.Header.Get(embedSessionHeader),now)
 return ok&&sameEmbed(frame,session)&&session.Expires<=frame.Expires
}

func embeddedQueryJobOperation(op string)bool{
 return op=="statistics"||op=="rankings"||op=="ranking"||op=="log-count"||op=="bill-preview"
}

// Embedded sessions keep operational read access. Only an explicitly signed
// bills-page write grant permits bill mutations; admin routes remain isolated.
func embeddedBillWrite(s *Server,r *http.Request)bool{
 // Called after embeddedAuthenticated; still verify the signed session.
 c,ok:=s.verifyEmbed("session",r.Header.Get(embedSessionHeader),time.Now())
 return ok&&c.Page=="bills"&&c.BillWrite
}
func embedRole(c embedClaims)string{if c.Page==embedErrorAlertDeliveryPage{return "embed-error-alert-delivery"};if c.Page==embedErrorGovernancePage{return "embed-error-governance"};if c.Page==embedErrorOverviewPage{return "embed-error-overview"};if c.Page=="bills"&&c.BillWrite{return "embed-bill-write"};return "embed-readonly"}

// The error-governance grant has its own closed route allowlist. It is
// neither a standalone admin session nor an ordinary embedded read grant.
func(s *Server) embeddedErrorGovernance(r *http.Request)bool{
 if !s.embeddedAuthenticated(r){return false}
 c,ok:=s.verifyEmbed("session",r.Header.Get(embedSessionHeader),time.Now())
 return ok&&c.Page==embedErrorGovernancePage
}
func embeddedErrorGovernanceRouteAllowed(r *http.Request)bool{
 if embeddedErrorDrilldownRouteAllowed(r){return true}
 p:=r.URL.Path
 switch r.Method{
 case http.MethodGet:
  return p==apiPrefix+"/me"||p==apiPrefix+"/status"||p==apiPrefix+"/admin/error-governance"||p==apiPrefix+"/admin/error-governance/audit"||p==apiPrefix+"/admin/error-governance/overview"||p==apiPrefix+"/admin/error-governance/alerts"
 case http.MethodPost:
  switch p{
  case apiPrefix+"/admin/error-governance/clusters",apiPrefix+"/admin/error-governance/clusters/control",apiPrefix+"/admin/error-governance/preview",apiPrefix+"/admin/error-governance/start",apiPrefix+"/admin/error-governance/control",apiPrefix+"/admin/error-governance/rules",apiPrefix+"/admin/error-governance/overview",apiPrefix+"/admin/error-governance/overview/cancel",apiPrefix+"/admin/error-governance/alerts/rules":return true
  }
 }
 return false
}
// An overview grant may start bounded local statistics and drilldown queries,
// but cannot manage shared jobs, alert rules, fingerprints, or cleanup.
func(s *Server) embeddedErrorOverview(r *http.Request)bool{
 if !s.embeddedAuthenticated(r){return false}
 c,ok:=s.verifyEmbed("session",r.Header.Get(embedSessionHeader),time.Now())
 return ok&&c.Page==embedErrorOverviewPage
}
func embeddedErrorOverviewRouteAllowed(r *http.Request)bool{
 if embeddedErrorDrilldownRouteAllowed(r){return true}
 p:=r.URL.Path
 if r.Method==http.MethodGet{return p==apiPrefix+"/me"||p==apiPrefix+"/status"||p==apiPrefix+"/admin/error-governance/overview"}
 return r.Method==http.MethodPost&&p==apiPrefix+"/admin/error-governance/overview"
}
func(s *Server) errorOverviewAuthenticated(r *http.Request)bool{
 if embeddedRequested(r){return s.embeddedErrorOverview(r)||s.embeddedErrorGovernance(r)}
 return s.authenticated(r)
}
// Delivery grants cannot access any browser, query, or cleanup endpoint.
func(s *Server) embeddedErrorAlertDelivery(r *http.Request)bool{
 if !s.embeddedAuthenticated(r){return false}
 c,ok:=s.verifyEmbed("session",r.Header.Get(embedSessionHeader),time.Now())
 return ok&&c.Page==embedErrorAlertDeliveryPage
}
func embeddedErrorAlertDeliveryRouteAllowed(r *http.Request)bool{
 return r.Method=="POST"&&(r.URL.Path==apiPrefix+"/error-alert-delivery/claim"||r.URL.Path==apiPrefix+"/error-alert-delivery/ack")
}
// Never allow a standalone cookie to elevate an explicitly embedded request.
func(s *Server) errorGovernanceAuthenticated(r *http.Request)bool{
 if embeddedRequested(r){return s.embeddedErrorGovernance(r)}
 return s.authenticated(r)
}
func(s *Server) errorGovernanceOperator(r *http.Request)string{
 if s.embeddedErrorGovernance(r){
  c,_:=s.verifyEmbed("session",r.Header.Get(embedSessionHeader),time.Now())
  return "embedded_source_root_uid:"+strconv.FormatInt(c.UserID,10)
 }
 return "standalone_admin"
}
func embeddedBillMutation(r *http.Request)bool{
 p:=r.URL.Path
 if !strings.HasPrefix(p,apiPrefix+"/"){return false}
 parts:=strings.Split(strings.TrimPrefix(p,apiPrefix+"/"),"/")
 if r.Method=="POST"{
  return p==apiPrefix+"/bills"||(len(parts)==3&&parts[0]=="bills"&&parts[1]!=""&&(parts[2]=="cancel"||parts[2]=="void"))
 }
 return r.Method=="DELETE"&&len(parts)==2&&parts[0]=="bills"&&parts[1]!=""
}
func embeddedRouteAllowed(r *http.Request)bool{
 p:=r.URL.Path
 parts:=strings.Split(strings.TrimPrefix(p,apiPrefix+"/"),"/")
 switch r.Method{
 case "GET":
  if p==apiPrefix+"/me"||p==apiPrefix+"/status"||p==apiPrefix+"/filter-options"||p==apiPrefix+"/traffic/trend"||p==apiPrefix+"/bills"{return true}
  if !strings.HasPrefix(p,apiPrefix+"/"){return false}
  return (len(parts)==3&&parts[0]=="queries"&&parts[1]!=""&&parts[2]!="")||
   (len(parts)==2&&parts[0]=="query-jobs"&&parts[1]!="")||
   (len(parts)==2&&parts[0]=="bills"&&parts[1]!="")||
   (len(parts)==4&&parts[0]=="bills"&&parts[1]!=""&&parts[2]=="artifacts"&&parts[3]!="")
 case "POST":
  if p==apiPrefix+"/queries"||p==apiPrefix+"/query-jobs"||p==apiPrefix+"/bills/preflight"||p==apiPrefix+"/bills/preview"{return true}
  return strings.HasPrefix(p,apiPrefix+"/")&&len(parts)==3&&parts[0]=="query-jobs"&&parts[1]!=""&&parts[2]=="release"
 }
 return false
}
func(s *Server) exchangeEmbed(w http.ResponseWriter,r *http.Request){
 if !s.embedAvailable(){fail(w,403,"EMBED_MIRROR_REQUIRED");return}
 if r.Header.Get("X-Analytics-Action")!="1"{fail(w,403,"ACTION_HEADER_REQUIRED");return}
 var b struct{SKey string `json:"skey"`;Frame string `json:"frame"`;Page string `json:"page"`}
 if decode(w,r,&b)!=nil{fail(w,400,"INVALID_EMBED_TICKET");return}
 now:=time.Now()
 frame,ok:=s.verifyEmbed("frame",b.Frame,now)
 ticket,valid:=s.verifyEmbed("ticket",b.SKey,now)
 if !ok||!valid||!sameEmbed(frame,ticket)||frame.Page!=b.Page||ticket.Expires>frame.Expires{fail(w,401,"INVALID_EMBED_TICKET");return}
 if s.cache==nil||s.cache.client==nil{fail(w,503,"EMBED_AUTH_UNAVAILABLE");return}
 // Redis is fail-closed; the ticket is single use, with a bounded TTL.
 ctx,cancel:=context.WithTimeout(r.Context(),2*time.Second);defer cancel()
 used,e:=s.cache.client.SetNX(ctx,s.cache.prefix+"embed-nonce-v2:"+ticket.Nonce,"1",3*time.Minute).Result()
 if e!=nil{fail(w,503,"EMBED_AUTH_UNAVAILABLE");return}
 if !used{fail(w,401,"EMBED_TICKET_USED");return}
 session:=frame;session.Expires=min(frame.Expires,now.Add(embedSessionTTL).Unix())
 value,e:=s.signEmbed("session",session);if e!=nil{fail(w,503,"EMBED_AUTH_UNAVAILABLE");return}
 // The short-lived scoped token lives in iframe JS memory, never in
 // cookies, storage, query parameters or the ops-site session.
 s.embedLastAccepted.Store(now.Unix())
 writeJSON(w,200,map[string]any{"role":embedRole(frame),"page":frame.Page,"session":value,"expires_in_seconds":session.Expires-now.Unix()})
}
