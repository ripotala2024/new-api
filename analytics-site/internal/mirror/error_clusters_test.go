package mirror

import (
 "encoding/json"
 "net/http"
 "net/http/httptest"
 "strings"
 "testing"
 "time"
)

func TestErrorFingerprint(t *testing.T){
 tests:=[]struct{raw,want string}{
  {"status_code=503, No available providers (cch_session_id: sess_mxafg45e_bdd24c29349b)","status_code=503, No available providers"},
  {"status_code=503, No available providers (cch_session_id: sess_other)","status_code=503, No available providers"},
  {"status_code=429, Rate limit 10","status_code=429, Rate limit 10"},
  {"status_code=429, Rate limit 100","status_code=429, Rate limit 100"},
  {"status_code=503, No available providers (tenant: production)","status_code=503, No available providers (tenant: production)"},
  {"status_code=503, No available providers (cch_session_id: sess_x) retry","status_code=503, No available providers (cch_session_id: sess_x) retry"},
 }
 for _,tt:=range tests{if got:=errorFingerprint(tt.raw);got!=tt.want{t.Errorf("fingerprint %q != %q",got,tt.want)}}
 if cleanableErrorFingerprint("token [REDACTED]")||cleanableErrorFingerprint("truncated…"){t.Fatal("unsafe fingerprint accepted")}
}
func TestErrorClusterCounts(t *testing.T){
 groups:=map[string]errorCluster{}
 for _,row:=range []struct{raw string;stamp int64}{{"status_code=503, No available providers (cch_session_id: sess_one)",20},{"status_code=503, No available providers (cch_session_id: sess_two)",10},{"status_code=429, Rate limit",30}}{
  if e:=addErrorCluster(groups,row.raw,row.stamp);e!=nil{t.Fatal(e)}
 }
 a:=groups["status_code=503, No available providers"]
 if len(groups)!=2||a.Count!=2||a.First!=10||a.Last!=20||a.Status!="503"||!a.Cleanable{t.Fatalf("wrong cluster: %+v",a)}
}

func TestErrorClusterRawPGTextIsScrubbedAndNotCleanable(t *testing.T){
 groups:=map[string]errorCluster{}
 for _,raw:=range []string{"status_code=401, api_key=sk-firstSecretValue12345","status_code=401, api_key=sk-secondSecretValue12345","status_code=503, "+strings.Repeat("中",2500),"status_code=503, line\nfeed"}{
  if e:=addErrorCluster(groups,raw,20);e!=nil{t.Fatal(e)}
 }
 if len(groups)!=3{t.Fatalf("expected three display groups, got %d",len(groups))}
 raw,e:=json.Marshal(groups);if e!=nil{t.Fatal(e)}
 for _,secret:=range []string{"firstSecretValue","secondSecretValue"}{if strings.Contains(string(raw),secret){t.Fatal("raw credential was retained")}}
 for key,item:=range groups{
  if item.Cleanable||len(key)>4096{t.Fatalf("unsafe display is cleanable or too long: %+v",item)}
 }
 if cleanableErrorFingerprint("status_code=503, line\nfeed"){t.Fatal("control characters accepted")}
}
func TestErrorGovernanceStatusDoesNotRequireArchiveTextOrSnapshot(t *testing.T){
 s:=&Server{opt:Options{Mode:"mirror",Source:Source{IncludeText:false}},errLogs:&errorGovernance{cluster:errorClusterView{State:"idle"}}}
 r:=httptest.NewRequest(http.MethodGet,"/api/analytics/v1/admin/error-governance",nil)
 r.AddCookie(&http.Cookie{Name:"analytics_session",Value:s.session()})
 w:=httptest.NewRecorder()
 s.errorGovernanceStatus(w,r)
 if w.Code!=http.StatusOK{t.Fatalf("status %d: %s",w.Code,w.Body.String())}
 var view map[string]any
 if e:=json.Unmarshal(w.Body.Bytes(),&view);e!=nil{t.Fatal(e)}
 if view["cluster_source"]!="postgresql"||view["available"]!=true||view["now"].(float64)<=0{t.Fatalf("invalid PG status: %v",view)}
 if _,ok:=view["text_enabled"];ok{t.Fatal("archive text must not gate PG clustering")}
}
func TestErrorCleanupPreviewRequiresCurrentCleanableCluster(t *testing.T){
 end:=time.Now().Unix()-60
 g:=&errorGovernance{cluster:errorClusterView{ID:"current",State:"ready",Start:end-60,End:end,Items:[]errorCluster{{Fingerprint:"status_code=503, busy",Cleanable:false}}}}
 s:=&Server{errLogs:g}
 for _,tt:=range []struct{id string;status int;code string}{{"old",409,"ERROR_CLUSTER_RESCAN_REQUIRED"},{"current",400,"ERROR_CLEANUP_INVALID_TARGET"}}{
  body,_:=json.Marshal(map[string]any{"cluster_id":tt.id,"fingerprint":"status_code=503, busy","start":end-60,"end":end})
  r:=httptest.NewRequest(http.MethodPost,"/api/analytics/v1/admin/error-governance/preview",strings.NewReader(string(body)))
  r.Header.Set("Content-Type","application/json")
  r.AddCookie(&http.Cookie{Name:"analytics_session",Value:s.session()})
  w:=httptest.NewRecorder();s.previewErrorCleanup(w,r)
  if w.Code!=tt.status||!strings.Contains(w.Body.String(),tt.code){t.Fatalf("wrong response: %d %s",w.Code,w.Body.String())}
 }
}
