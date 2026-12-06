package mirror

import (
 "context"
 "encoding/json"
 "net/http"
 "net/http/httptest"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "testing/fstest"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

func TestEmbedTicketAndReadOnlyRoutes(t *testing.T){
 s:=&Server{opt:Options{Mode:"mirror"}}
 now:=time.Now()
 frame:=embedClaims{Page:"rank",Parent:"https://ops.example.test",Nonce:strings.Repeat("a",32),UserID:42,Expires:now.Add(30*time.Minute).Unix()}
 f,e:=s.signEmbed("frame",frame);if e!=nil{t.Fatal(e)}
 ticket:=frame;ticket.Expires=now.Add(time.Minute).Unix()
 key,e:=s.signEmbed("ticket",ticket);if e!=nil{t.Fatal(e)}
 if _,ok:=s.verifyEmbed("ticket",key,now);!ok{t.Fatal("valid ticket rejected")}
 if _,ok:=s.verifyEmbed("ticket",key+"x",now);ok{t.Fatal("tampering accepted")}
 if _,ok:=s.verifyEmbed("ticket",key,now.Add(time.Minute));ok{t.Fatal("expired ticket accepted")}
 if _,ok:=s.verifyEmbed("ticket",f,now);ok{t.Fatal("frame grant used as ticket")}
 session,e:=s.signEmbed("session",frame);if e!=nil{t.Fatal(e)}
 r:=httptest.NewRequest("GET",apiPrefix+"/me",nil);r.Header.Set(embedFrameHeader,f);r.Header.Set(embedSessionHeader,session)
 if !s.embeddedAuthenticated(r)||s.authenticated(r){t.Fatal("embed and admin sessions not isolated")}
 other:=frame;other.Parent="https://another.example.test";otherFrame,_:=s.signEmbed("frame",other)
 r.Header.Set(embedFrameHeader,otherFrame)
 if s.embeddedAuthenticated(r){t.Fatal("different frame origin accepted")}
 for _,path:=range []string{"/admin/sync","/admin/backup","/query-jobs/123/cancel","/admin/settings","/logout","/bills"}{
  if embeddedRouteAllowed(httptest.NewRequest("POST",apiPrefix+path,nil)){t.Fatalf("mutation allowed %s",path)}
 }
 if !embeddedRouteAllowed(httptest.NewRequest("POST",apiPrefix+"/queries",nil)){t.Fatal("read query blocked")}
 r=httptest.NewRequest("POST",apiPrefix+"/admin/sync",nil);r.Header.Set(embedFrameHeader,f);r.Header.Set(embedSessionHeader,session);r.Header.Set("X-Analytics-Action","1")
 r.AddCookie(&http.Cookie{Name:"analytics_session",Value:s.session()})
 called:=false;w:=httptest.NewRecorder()
 s.auth(func(http.ResponseWriter,*http.Request){called=true})(w,r)
 if called||w.Code!=403{t.Fatal("admin cookie elevated embedded request")}
 for _,q:=range []string{"?embed=1&page=rank&frame="+f,"?embed=1&page=logs&frame="+f,"?embed=1&page=rank&frame=invalid",""}{
  parent:=s.embedFrameParent(httptest.NewRequest("GET","/"+q,nil))
  want:="";if strings.HasPrefix(q,"?embed=1&page=rank&frame="+f){want=frame.Parent}
  if parent!=want{t.Fatalf("frame ancestor %q want %q",parent,want)}
 }
 body,_:=json.Marshal(map[string]string{"skey":key,"frame":f,"page":"rank"})
 ex:=httptest.NewRequest("POST",apiPrefix+"/embed/session",strings.NewReader(string(body)));ex.Header.Set("X-Analytics-Action","1")
 w=httptest.NewRecorder();s.exchangeEmbed(w,ex)
 if w.Code!=503{t.Fatal("missing redis did not fail closed",w.Code)}
}
func TestEmbedOriginAndCredentialValidation(t *testing.T){
 for _,raw:=range []string{"http://ops.example","https://ops.example/a","https://user@ops.example","https://ops.example?x=y","https://*","https://ops.example;frame-ancestors","https://ops.example:0","https://ops.example:99999"}{
  if _,ok:=embedOrigin(raw);ok{t.Fatalf("unsafe origin accepted: %q",raw)}
 }
 if v,ok:=embedOrigin("https://OPS.Example:443/");!ok||v!="https://ops.example"{t.Fatal(v,ok)}
 if _,_,ok:=validEmbedCredential("Bearer "+strings.Repeat("a",32),"42");!ok{t.Fatal("valid credential syntax rejected")}
 if _,_,ok:=validEmbedCredential("Bearer "+strings.Repeat("a",32),"0");ok{t.Fatal("missing identity accepted")}
 for _,tc:=range []struct{raw,want string}{
  {"http://localhost:3002","http://localhost:3002"},
  {"http://127.0.0.1:80","http://127.0.0.1"},
  {"http://[::1]:3002","http://[::1]:3002"},
  {"https://localhost:3002","https://localhost:3002"},
 }{
  if v,ok:=embedOrigin(tc.raw);!ok||v!=tc.want{t.Fatalf("origin %q got %q %v",tc.raw,v,ok)}
 }
 for _,raw:=range []string{"http://localhost.evil.example","http://192.168.1.10","http://0.0.0.0","http://localhost:3002/path","http://localhost@evil.example"}{
  if _,ok:=embedOrigin(raw);ok{t.Fatalf("unsafe HTTP origin accepted: %q",raw)}
 }
 for _,insecure:=range []bool{false,true}{
  s:=&Server{opt:Options{Mode:"mirror",InsecureHTTP:insecure}}
  if !s.embedAvailable(){t.Fatal("standalone cookie policy disabled embedding")}
  r:=httptest.NewRequest("POST",apiPrefix+"/embed/ticket",nil);r.Header.Set("X-Analytics-Action","1")
  w:=httptest.NewRecorder();s.issueEmbed(w,r)
  if w.Code!=401||!strings.Contains(w.Body.String(),"EMBED_ADMIN_REQUIRED"){t.Fatal("missing admin credential not rejected",w.Code,w.Body.String())}
  frame:=embedClaims{Page:"overview",Parent:"http://localhost:3002",Nonce:strings.Repeat("c",32),UserID:42,Expires:time.Now().Add(time.Minute).Unix()}
  f,e:=s.signEmbed("frame",frame);if e!=nil{t.Fatal(e)}
  session,e:=s.signEmbed("session",frame);if e!=nil{t.Fatal(e)}
  r=httptest.NewRequest("GET",apiPrefix+"/me",nil);r.Header.Set(embedFrameHeader,f);r.Header.Set(embedSessionHeader,session)
  if !s.embeddedAuthenticated(r){t.Fatal("loopback frame auth failed")}
  if got:=s.embedFrameParent(httptest.NewRequest("GET","/?embed=1&page=overview&frame="+f,nil));got!=frame.Parent{t.Fatal("loopback parent CSP mismatch",got)}
 }
 s:=&Server{opt:Options{Mode:"demo",InsecureHTTP:true}}
 w:=httptest.NewRecorder();s.issueEmbed(w,httptest.NewRequest("POST",apiPrefix+"/embed/ticket",nil))
 if w.Code!=403||!strings.Contains(w.Body.String(),"EMBED_MIRROR_REQUIRED"){t.Fatal("demo mode accepted",w.Code,w.Body.String())}
}

// newTestEmbedHeaders produces an already-exchanged session using the same
// v2 signing contract as exchangeEmbed, without requiring PG or Redis in
// management-handler unit tests. Always prove the credentials pass /me so
// a 401 cannot masquerade as a successful authorization fence.
func newTestEmbedHeaders(t *testing.T,s *Server)http.Header{
 return newTestEmbedHeadersForPage(t,s,"overview")
}

func newTestEmbedHeadersForPage(t *testing.T,s *Server,page string)http.Header{
 t.Helper()
 now:=time.Now()
 frame:=embedClaims{Page:page,Parent:"https://ops.example.test",Nonce:strings.Repeat("b",32),UserID:42,Expires:now.Add(embedSessionTTL+embedTicketTTL).Unix()}
 session:=frame;session.Expires=now.Add(embedSessionTTL).Unix()
 f,e:=s.signEmbed("frame",frame);if e!=nil{t.Fatal(e)}
 value,e:=s.signEmbed("session",session);if e!=nil{t.Fatal(e)}
 h:=make(http.Header)
 h.Set("X-Analytics-Embed","1")
 h.Set(embedFrameHeader,f)
 h.Set(embedSessionHeader,value)
 r:=httptest.NewRequest("GET",apiPrefix+"/me",nil)
 r.Header=h.Clone()
 if !s.embeddedAuthenticated(r)||s.authenticated(r){t.Fatal("invalid test embed identity")}
 w:=httptest.NewRecorder();s.ServeHTTP(w,r)
 var me struct{Role string `json:"role"`}
 if w.Code!=http.StatusOK||json.Unmarshal(w.Body.Bytes(),&me)!=nil||me.Role!="embed-readonly"{t.Fatalf("test embed session must be authenticated: %d %s",w.Code,w.Body.String())}
 return h
}

func TestEmbedBillsReadOnlyPreviewAndDownload(t *testing.T){
 root:=t.TempDir()
 snapshotID:="mirror-20261203"
 start:=time.Date(2026,12,1,0,0,0,0,tz).Unix()
 manifest:=Manifest{
  Manifest:snapshot.Manifest{ID:snapshotID,SchemaVersion:1,RuleVersion:RuleVersion,Timezone:"Asia/Shanghai"},
  Sequence:1,DataAsOf:time.Now().Unix(),GeneratedAt:time.Now().Unix(),CoverageStart:start,Progress:map[string]Progress{},
 }
 store:=&Store{
  Root:root,MemoryMB:128,budget:EngineBudget{MemoryMB:128,Threads:1,SpillMB:256},
  active:manifest,versions:map[string]Manifest{snapshotID:manifest},verified:map[string]bool{snapshotID:true},gate:make(chan struct{},1),
 }
 billService,err:=NewAnalyticsBillService(store);if err!=nil{t.Fatal(err)}
 defer func(){
  ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
  if err:=billService.Close(ctx);err!=nil{t.Errorf("bill service close: %v",err)}
 }()
 s:=&Server{
  opt:Options{Mode:"mirror",Currency:Currency{QuotaPerUnit:500000,Rate:6.9,Symbol:"¥"}},
  rate:6.9,store:store,jobs:NewQueryJobs(),billService:billService,
  queries:map[string]storedQuery{},mux:http.NewServeMux(),jobContext:context.Background(),
 }
 s.routes(fstest.MapFS{})

 // 1. bills 页面票据签发前校验与 frame-ancestors CSP 放行
 if !embedPage("bills"){t.Fatal("bills page rejected by embedPage")}
 now:=time.Now()
 billFrame:=embedClaims{Page:"bills",Parent:"https://ops.example.test",Nonce:strings.Repeat("d",32),UserID:42,Expires:now.Add(embedSessionTTL).Unix()}
 frameRaw,err:=s.signEmbed("frame",billFrame);if err!=nil{t.Fatal(err)}
 if got:=s.embedFrameParent(httptest.NewRequest("GET","/?embed=1&page=bills&frame="+frameRaw,nil));got!=billFrame.Parent{
  t.Fatalf("bills frame ancestor %q want %q",got,billFrame.Parent)
 }
 embedded:=newTestEmbedHeadersForPage(t,s,"bills")
 adminCookie:=&http.Cookie{Name:"analytics_session",Value:s.session()}

 // 2. 已完成账单可只读查看、查详情及下载成品（即使同时带管理员 Cookie 也不可写）
 scope:=AnalyticsBillScope{SnapshotID:snapshotID,StartDate:"2026-12-01",EndDate:"2026-12-01",UserID:7,UserName:"客户甲",Currency:s.currency(),PreviewConfirmed:true}
 job,_,err:=billService.CreateOrReuse(scope);if err!=nil{t.Fatal(err)}
 relPath:=filepath.ToSlash(filepath.Join("exports","bills",job.ID,"bill.xlsx"))
 absPath:=filepath.Join(root,filepath.FromSlash(relPath))
 if err:=os.MkdirAll(filepath.Dir(absPath),0755);err!=nil{t.Fatal(err)}
 payload:=[]byte("xlsx-fixture-bytes")
 if err:=os.WriteFile(absPath,payload,0644);err!=nil{t.Fatal(err)}
 if err:=billService.Jobs.Finish(job.ID,analyticsBillStateSucceeded,"done","",[]AnalyticsBillArtifact{
  {ID:"excel",Kind:"excel",Name:"客户甲-账单.xlsx",Path:relPath,Bytes:int64(len(payload)),ExpiresAt:now.Add(time.Hour).Unix()},
 });err!=nil{t.Fatal(err)}

 do:=func(method,path,body string,withAction,withCookie bool)*httptest.ResponseRecorder{
  var r *http.Request
  if body!=""{r=httptest.NewRequest(method,apiPrefix+path,strings.NewReader(body))}else{r=httptest.NewRequest(method,apiPrefix+path,nil)}
  r.Header=embedded.Clone()
  if withAction{r.Header.Set("X-Analytics-Action","1")}
  if withCookie{r.AddCookie(adminCookie)}
  w:=httptest.NewRecorder();s.ServeHTTP(w,r);return w
 }

 if w:=do("GET","/bills","",false,false);w.Code!=200||!strings.Contains(w.Body.String(),job.ID){t.Fatalf("list bills failed: %d %s",w.Code,w.Body.String())}
 if w:=do("GET","/bills/"+job.ID,"",false,false);w.Code!=200||!strings.Contains(w.Body.String(),job.ID){t.Fatalf("get bill failed: %d %s",w.Code,w.Body.String())}
 if w:=do("GET","/bills/"+job.ID+"/artifacts/excel","",false,false);w.Code!=200||w.Body.String()!=string(payload)||!strings.Contains(w.Header().Get("Content-Disposition"),"attachment"){
  t.Fatalf("download bill artifact failed: %d %q %v",w.Code,w.Body.String(),w.Header())
 }

 // 3. 账单写操作全部拒绝，即使携带管理员 Cookie 也不得提权
 for _,tc:=range []struct{method,path,body string}{
  {"POST","/bills",`{"snapshot_id":"`+snapshotID+`","start_date":"2026-12-01","end_date":"2026-12-01","user_id":7,"confirm":true,"preview_confirmed":true}`},
  {"POST","/bills/"+job.ID+"/cancel","{}"},
  {"POST","/bills/"+job.ID+"/void","{}"},
  {"DELETE","/bills/"+job.ID,""},
 }{
  if w:=do(tc.method,tc.path,tc.body,true,true);w.Code!=403||!strings.Contains(w.Body.String(),"EMBED_READ_ONLY"){
   t.Fatalf("mutation %s %s not blocked: %d %s",tc.method,tc.path,w.Code,w.Body.String())
  }
 }

 // 4. 在线预览允许启动、轮询、释放 waiter，并支持无 waiter 读取已完成的复用预览任务
 previewBody:=`{"snapshot_id":"`+snapshotID+`","start_date":"2026-12-01","end_date":"2026-12-01","user_id":7}`
 if w:=do("POST","/bills/preview",previewBody,false,false);w.Code!=403||!strings.Contains(w.Body.String(),"ACTION_HEADER_REQUIRED"){
  t.Fatalf("missing action header allowed: %d %s",w.Code,w.Body.String())
 }
 if w:=do("POST","/bills/preflight",`{"snapshot_id":"`+snapshotID+`","start_date":"2026-12-01","end_date":"2026-12-01"}`,true,false);w.Code!=400||!strings.Contains(w.Body.String(),"BILL_SUBJECT_REQUIRED"){
  t.Fatalf("preflight blocked by auth instead of validation: %d %s",w.Code,w.Body.String())
 }
 w:=do("POST","/bills/preview",previewBody,true,false)
 if w.Code!=202{t.Fatalf("startBillPreview failed: %d %s",w.Code,w.Body.String())}
 var previewResp QueryJob
 if err:=json.Unmarshal(w.Body.Bytes(),&previewResp);err!=nil{t.Fatal(err)}
 if previewResp.WaiterID==""{t.Fatalf("expected waiter_id on new bill-preview job: %+v",previewResp)}
 if w:=do("GET","/query-jobs/"+previewResp.ID+"?waiter_id="+previewResp.WaiterID,"",false,false);w.Code!=200{
  t.Fatalf("poll bill-preview with waiter failed: %d %s",w.Code,w.Body.String())
 }
 // 构造一条已完成的可复用 bill-preview 任务，验证无 waiter_id 仍可读取结果
 scopeHash,err:=analyticsBillScopeHash(AnalyticsBillScope{SnapshotID:snapshotID,StartDate:"2026-12-02",EndDate:"2026-12-02",UserID:8,Currency:s.currency()})
 if err!=nil{t.Fatal(err)}
 donePreview,err:=s.jobs.StartWaiting(context.Background(),"bill-preview:"+scopeHash,"bill-preview",snapshotID,time.Minute,func(context.Context)(json.RawMessage,error){
  return json.RawMessage(`{"snapshot_id":"`+snapshotID+`","scope_hash":"`+scopeHash+`","rows":1}`),nil
 })
 if err!=nil{t.Fatal(err)}
 for deadline:=time.Now().Add(time.Second);time.Now().Before(deadline);{
  cur,ok:=s.jobs.Get(donePreview.ID,true)
  if ok&&cur.State=="success"{break}
  time.Sleep(5*time.Millisecond)
 }
 if w:=do("GET","/query-jobs/"+donePreview.ID,"",false,false);w.Code!=200||!strings.Contains(w.Body.String(),scopeHash){
  t.Fatalf("reused completed bill-preview without waiter_id failed: %d %s",w.Code,w.Body.String())
 }

 // 5. 隔离运维后台任务：禁止列出全部任务或读取非交互查询类任务（即使携带 waiter_id）
 adminJob,err:=s.jobs.Start(context.Background(),"rebuild:"+snapshotID,"rebuild",snapshotID,time.Minute,func(ctx context.Context)(json.RawMessage,error){
  <-ctx.Done();return nil,ctx.Err()
 })
 if err!=nil{t.Fatal(err)}
 defer s.jobs.Cancel(adminJob.ID)
 if w:=do("GET","/query-jobs","",false,false);w.Code!=403||!strings.Contains(w.Body.String(),"EMBED_READ_ONLY"){
  t.Fatalf("list query jobs allowed: %d %s",w.Code,w.Body.String())
 }
 for _,suffix:=range []string{"","?waiter_id="+strings.Repeat("a",32)}{
  if w:=do("GET","/query-jobs/"+adminJob.ID+suffix,"",false,false);w.Code!=403||!strings.Contains(w.Body.String(),"EMBED_READ_ONLY"){
   t.Fatalf("admin query job %q exposed to embed: %d %s",suffix,w.Code,w.Body.String())
  }
 }
 activeBillPreview,err:=s.jobs.StartWaiting(context.Background(),"bill-preview:active-check","bill-preview",snapshotID,time.Minute,func(ctx context.Context)(json.RawMessage,error){
  <-ctx.Done();return nil,ctx.Err()
 })
 if err!=nil{t.Fatal(err)}
 defer s.jobs.Cancel(activeBillPreview.ID)
 if w:=do("GET","/query-jobs/"+activeBillPreview.ID,"",false,false);w.Code!=403||!strings.Contains(w.Body.String(),"EMBED_READ_ONLY"){
  t.Fatalf("active bill-preview without waiter_id allowed: %d %s",w.Code,w.Body.String())
 }
}

func TestEmbedBillWriteGrant(t *testing.T){
 s:=&Server{opt:Options{Mode:"mirror"}}
 frame:=embedClaims{Page:"bills",Parent:"https://ops.example.test",Nonce:strings.Repeat("a",32),UserID:42,Expires:time.Now().Add(time.Minute).Unix(),BillWrite:true}
 f,_:=s.signEmbed("frame",frame)
 session,_:=s.signEmbed("session",frame)
 read:=frame;read.BillWrite=false
 readFrame,_:=s.signEmbed("frame",read)
 readSession,_:=s.signEmbed("session",read)
 rank:=read;rank.Page="rank"
 rankFrame,_:=s.signEmbed("frame",rank)
 rankSession,_:=s.signEmbed("session",rank)
 invalid:=rank;invalid.BillWrite=true
 invalidFrame,_:=s.signEmbed("frame",invalid)
 invalidSession,_:=s.signEmbed("session",invalid)
 for _,tc:=range []struct{method,path,frame,session string;action bool;want int}{
  {"POST","/bills",f,session,true,204},
  {"POST","/bills/job/cancel",f,session,true,204},
  {"POST","/bills/job/void",f,session,true,204},
  {"DELETE","/bills/job",f,session,true,204},
  {"POST","/bills",f,session,false,403},
  {"POST","/bills",readFrame,readSession,true,403},
  {"POST","/bills",rankFrame,rankSession,true,403},
  {"POST","/bills",readFrame,session,true,401},
  {"POST","/bills",invalidFrame,invalidSession,true,401},
  {"POST","/admin/sync",f,session,true,403},
  {"DELETE","/admin/config",f,session,true,403},
 }{
  r:=httptest.NewRequest(tc.method,apiPrefix+tc.path,nil)
  r.Header.Set(embedFrameHeader,tc.frame);r.Header.Set(embedSessionHeader,tc.session)
  r.AddCookie(&http.Cookie{Name:"analytics_session",Value:s.session()})
  if tc.action{r.Header.Set("X-Analytics-Action","1")}
  w:=httptest.NewRecorder()
  s.auth(func(w http.ResponseWriter,r *http.Request){w.WriteHeader(204)})(w,r)
  if w.Code!=tc.want{t.Errorf("%s %s: got %d want %d: %s",tc.method,tc.path,w.Code,tc.want,w.Body.String())}
 }
 if embedRole(frame)!="embed-bill-write"||embedRole(read)!="embed-readonly"{t.Fatal("incorrect grant role")}
}

func TestEmbedErrorGovernanceGrant(t *testing.T){
 s:=&Server{opt:Options{Mode:"mirror"},errLogs:&errorGovernance{cluster:errorClusterView{State:"idle"}}}
 now:=time.Now()
 root:=embedClaims{Page:embedErrorGovernancePage,Parent:"https://ops.example.test",Nonce:strings.Repeat("e",32),UserID:105,Expires:now.Add(time.Minute).Unix()}
 frame,_:=s.signEmbed("frame",root);session,_:=s.signEmbed("session",root)
 ordinary:=root;ordinary.Page="overview"
 ordinaryFrame,_:=s.signEmbed("frame",ordinary);ordinarySession,_:=s.signEmbed("session",ordinary)
 bill:=root;bill.Page="bills";bill.BillWrite=true
 billFrame,_:=s.signEmbed("frame",bill);billSession,_:=s.signEmbed("session",bill)
 if embedRole(root)!="embed-error-governance"{t.Fatal("incorrect error governance role")}
 if got:=s.embedFrameParent(httptest.NewRequest("GET","/?embed=1&page=error-governance&frame="+frame,nil));got!=root.Parent{t.Fatal("error frame parent",got)}
 cases:=[]struct{method,path,f,v string;action bool;want int}{
  {"GET","/me",frame,session,false,204},
  {"GET","/status",frame,session,false,204},
  {"GET","/admin/error-governance",frame,session,false,204},
  {"POST","/admin/error-governance/clusters",frame,session,true,204},
  {"POST","/admin/error-governance/clusters/control",frame,session,true,204},
  {"POST","/admin/error-governance/preview",frame,session,true,204},
  {"POST","/admin/error-governance/start",frame,session,true,204},
  {"POST","/admin/error-governance/control",frame,session,true,204},
  {"POST","/admin/error-governance/rules",frame,session,true,204},
  {"GET","/admin/error-governance/audit",frame,session,false,204},
  {"GET","/admin/error-governance/audit",ordinaryFrame,ordinarySession,true,403},
  {"POST","/admin/error-governance/drilldown",frame,session,true,204},
  {"POST","/admin/error-governance/drilldown",frame,session,false,403},
  {"POST","/admin/error-governance/drilldown",ordinaryFrame,ordinarySession,true,403},
  {"POST","/admin/error-governance/drilldown",billFrame,billSession,true,403},
  {"GET","/admin/error-governance/drilldown/11111111111111111111111111111111",frame,session,false,204},
  {"GET","/admin/error-governance/drilldown/arbitrary",frame,session,false,403},
  {"POST","/admin/error-governance/drilldown/11111111111111111111111111111111/release",frame,session,true,204},
  {"POST","/admin/error-governance/drilldown/11111111111111111111111111111111/cancel",frame,session,true,403},
  {"POST","/admin/error-governance/rules",frame,session,false,403},
  {"POST","/admin/error-governance/rules",ordinaryFrame,ordinarySession,true,403},
  {"POST","/admin/error-governance/rules",billFrame,billSession,true,403},
  {"POST","/admin/error-governance/start",frame,session,false,403},
  {"POST","/admin/error-governance/start",ordinaryFrame,ordinarySession,true,403},
  {"POST","/admin/error-governance/start",billFrame,billSession,true,403},
  {"GET","/admin/error-governance",ordinaryFrame,ordinarySession,true,403},
  {"GET","/admin/config",frame,session,false,403},
  {"POST","/admin/sync",frame,session,true,403},
  {"POST","/admin/pg-maintenance/start",frame,session,true,403},
  {"POST","/admin/error-governance/arbitrary",frame,session,true,403},
  {"DELETE","/admin/error-governance",frame,session,true,403},
  {"POST","/queries",frame,session,true,403},
  {"POST","/bills",frame,session,true,403},
  {"POST","/admin/error-governance/start",frame,ordinarySession,true,401},
 }
 for _,tc:=range cases{
  r:=httptest.NewRequest(tc.method,apiPrefix+tc.path,nil)
  r.Header.Set(embedFrameHeader,tc.f);r.Header.Set(embedSessionHeader,tc.v)
  r.AddCookie(&http.Cookie{Name:"analytics_session",Value:s.session()})
  if tc.action{r.Header.Set("X-Analytics-Action","1")}
  w:=httptest.NewRecorder()
  s.auth(func(w http.ResponseWriter,r *http.Request){w.WriteHeader(204)})(w,r)
  if w.Code!=tc.want{t.Errorf("%s %s got %d want %d: %s",tc.method,tc.path,w.Code,tc.want,w.Body.String())}
 }
 r:=httptest.NewRequest("GET",apiPrefix+"/admin/error-governance",nil)
 r.Header.Set(embedFrameHeader,frame);r.Header.Set(embedSessionHeader,session)
 if !s.errorGovernanceAuthenticated(r)||s.authenticated(r)||s.errorGovernanceOperator(r)!="embedded_source_root_uid:105"{t.Fatal("wrong scoped identity")}
 w:=httptest.NewRecorder();s.auth(s.errorGovernanceStatus)(w,r)
 if w.Code!=200||!strings.Contains(w.Body.String(),"duckdb"){t.Fatalf("actual status handler rejected embed %d %s",w.Code,w.Body.String())}
 r=httptest.NewRequest("POST",apiPrefix+"/admin/error-governance/start",strings.NewReader("{}"))
 r.Header.Set(embedFrameHeader,frame);r.Header.Set(embedSessionHeader,session);r.Header.Set("X-Analytics-Action","1")
 w=httptest.NewRecorder();s.auth(s.startErrorCleanup)(w,r)
 if w.Code!=409||!strings.Contains(w.Body.String(),"PG_MAINTENANCE_DISABLED"){t.Fatalf("embedded grant bypassed write gate: %d %s",w.Code,w.Body.String())}
}

func TestEmbedErrorOverviewGrant(t *testing.T){
 s:=&Server{opt:Options{Mode:"mirror"}}
 c:=embedClaims{Page:embedErrorOverviewPage,Parent:"https://ops.example.test",Nonce:strings.Repeat("a",32),UserID:105,Expires:time.Now().Add(time.Minute).Unix()}
 frame,_:=s.signEmbed("frame",c);session,_:=s.signEmbed("session",c)
 if embedRole(c)!="embed-error-overview"{t.Fatal("incorrect overview role")}
 if s.embedFrameParent(httptest.NewRequest("GET","/?embed=1&page=error-overview&frame="+frame,nil))!=c.Parent{t.Fatal("overview frame parent")}
 if s.embedFrameParent(httptest.NewRequest("GET","/?embed=1&page=error-governance&frame="+frame,nil))!=""{t.Fatal("overview grant used as governance frame")}
 cases:=[]struct{method,path string;action bool;want int}{
  {"GET","/me",false,204},{"GET","/status",false,204},
  {"GET","/admin/error-governance/overview",false,204},{"POST","/admin/error-governance/overview",true,204},
  {"POST","/admin/error-governance/overview",false,403},{"POST","/admin/error-governance/overview/cancel",true,403},
  {"POST","/admin/error-governance/drilldown",true,204},
  {"GET","/admin/error-governance/drilldown/11111111111111111111111111111111",false,204},
  {"POST","/admin/error-governance/drilldown/11111111111111111111111111111111/release",true,204},
  {"GET","/admin/error-governance",false,403},{"GET","/admin/error-governance/audit",false,403},
  {"GET","/admin/error-governance/alerts",false,403},{"POST","/admin/error-governance/alerts/rules",true,403},
  {"POST","/admin/error-governance/clusters",true,403},{"POST","/admin/error-governance/preview",true,403},
  {"POST","/admin/error-governance/start",true,403},{"POST","/admin/error-governance/control",true,403},
  {"POST","/admin/error-governance/rules",true,403},{"POST","/queries",true,403},{"GET","/admin/config",false,403},
 }
 for _,tc:=range cases{
  r:=httptest.NewRequest(tc.method,apiPrefix+tc.path,nil)
  r.Header.Set(embedFrameHeader,frame);r.Header.Set(embedSessionHeader,session)
  r.AddCookie(&http.Cookie{Name:"analytics_session",Value:s.session()})
  if tc.action{r.Header.Set("X-Analytics-Action","1")}
  w:=httptest.NewRecorder();s.auth(func(w http.ResponseWriter,r *http.Request){w.WriteHeader(204)})(w,r)
  if w.Code!=tc.want{t.Errorf("%s %s got %d want %d",tc.method,tc.path,w.Code,tc.want)}
 }
 r:=httptest.NewRequest("GET",apiPrefix+"/admin/error-governance/overview",nil)
 r.Header.Set(embedFrameHeader,frame);r.Header.Set(embedSessionHeader,session)
 if !s.errorOverviewAuthenticated(r)||s.errorGovernanceAuthenticated(r){t.Fatal("overview grant has wrong scope")}
 w:=httptest.NewRecorder();s.auth(s.errorAttributionStatus)(w,r)
 if w.Code!=200{t.Fatalf("overview handler rejected grant: %d %s",w.Code,w.Body.String())}
}
