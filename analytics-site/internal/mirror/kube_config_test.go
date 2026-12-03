package mirror

import (
 "context"
 "encoding/json"
 "errors"
 "net/http"
 "net/http/httptest"
 "os"
 "path/filepath"
 "testing"
)

func TestKubeConfigCandidateLocksAndRollback(t *testing.T){
 key:="ANALYTICS_START_PAUSED"
 m:=kubeConfigMap{Metadata:kubeMeta{ResourceVersion:"1"},Data:map[string]string{key:"1",kubeLockKey:"ANALYTICS_MIRROR_PG_DSN","ANALYTICS_LOCAL_SITE":"site","ANALYTICS_PG_MAINTENANCE_ENABLED":"0"}}
 change,e:=kubeCandidate(m,kubeEdit{Version:"1",Changes:map[string]string{key:"0","ANALYTICS_PG_MAINTENANCE_ENABLED":"1"}},runtimeFieldMap())
 if e!=nil{t.Fatal(e)}
 if !kubeLocks(change.After[kubeLockKey])[key]||!kubeLocks(change.After[kubeLockKey])["ANALYTICS_MIRROR_PG_DSN"]{t.Fatal("lost lock or override protection")}
 for _,bad:=range []kubeEdit{{Version:"0",Changes:map[string]string{key:"0"}},{Version:"1",Changes:map[string]string{"ANALYTICS_LOCAL_SITE":"evil"}},{Version:"1",Changes:map[string]string{key:"2"}},{Version:"1",Changes:map[string]string{kubeLockKey:""}}}{
  if _,e:=kubeCandidate(m,bad,runtimeFieldMap());e==nil{t.Fatal("accepted protected or stale change")}
 }
 h,_:=json.Marshal([]kubeChange{change});m.Metadata.Annotations=map[string]string{kubeConfigHistoryAnnotation:string(h)}
 for k,v:=range change.After{m.Data[k]=v}
 rollback,e:=kubeCandidate(m,kubeEdit{Version:"1",Rollback:true},runtimeFieldMap())
 if e!=nil||rollback.After[key]!="1"||rollback.After[kubeLockKey]!=change.Before[kubeLockKey]{t.Fatalf("rollback %+v %v",rollback,e)}
 m.Data[key]="externally-changed"
 if _,e=kubeCandidate(m,kubeEdit{Version:"1",Rollback:true},runtimeFieldMap());!errors.Is(e,errKubeConflict){t.Fatal("external edit not fenced")}
}

func TestKubeConfigAPIConditionalPatchAndPodUID(t *testing.T){
 ctx:=context.Background()
 token:=filepath.Join(t.TempDir(),"token");if e:=os.WriteFile(token,[]byte("fixture-token"),0600);e!=nil{t.Fatal(e)}
 m:=kubeConfigMap{Metadata:kubeMeta{Name:"analytics-site-config",Namespace:"test",ResourceVersion:"7"},Data:map[string]string{"ANALYTICS_START_PAUSED":"1",kubeLockKey:""}}
 patches,deletes:=0,0
 srv:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
  if r.Header.Get("Authorization")!="Bearer fixture-token"{t.Error("token missing");w.WriteHeader(403);return}
  switch r.Method+" "+r.URL.Path{
  case "GET /api/v1/namespaces/test/configmaps/analytics-site-config":json.NewEncoder(w).Encode(m)
  case "PATCH /api/v1/namespaces/test/configmaps/analytics-site-config":
   var patch struct{Metadata kubeMeta;Data map[string]string}
   if json.NewDecoder(r.Body).Decode(&patch)!=nil||patch.Metadata.ResourceVersion!="7"||patch.Data["ANALYTICS_START_PAUSED"]!="0"{t.Error("invalid patch");w.WriteHeader(409);return}
   if r.Header.Get("Content-Type")!="application/merge-patch+json"{t.Error("invalid content type")}
   patches++;m.Metadata.ResourceVersion="8";m.Metadata.Annotations=patch.Metadata.Annotations
   for k,v:=range patch.Data{m.Data[k]=v};json.NewEncoder(w).Encode(m)
  case "GET /api/v1/namespaces/test/pods/analytics-site-0":
   w.Write([]byte(`{"metadata":{"name":"analytics-site-0","namespace":"test","uid":"actual","ownerReferences":[{"kind":"StatefulSet","name":"analytics-site","controller":true}]}}`))
  case "DELETE /api/v1/namespaces/test/pods/analytics-site-0":
   var body struct{Preconditions map[string]string;GracePeriodSeconds *int64}
   if json.NewDecoder(r.Body).Decode(&body)!=nil||body.Preconditions["uid"]!="actual"||body.GracePeriodSeconds!=nil{t.Error("unsafe deletion")}
   deletes++;w.WriteHeader(202)
  default:t.Errorf("unexpected request %s %s",r.Method,r.URL.Path);w.WriteHeader(403)
  }
 }));defer srv.Close()
 k:=&kubeConfigClient{"test","analytics-site-config","analytics-site-0","stale",srv.URL,token,srv.Client()}
 current,e:=k.get(ctx);if e!=nil{t.Fatal(e)}
 change,e:=kubeCandidate(current,kubeEdit{Version:"7",Changes:map[string]string{"ANALYTICS_START_PAUSED":"0"}},runtimeFieldMap());if e!=nil{t.Fatal(e)}
 next,e:=k.patch(ctx,current,change);if e!=nil||next.Metadata.ResourceVersion!="8"||patches!=1{t.Fatalf("patch %v %v",next,e)}
 if e=k.restart(ctx);!errors.Is(e,errKubeConflict)||deletes!=0{t.Fatal("stale Pod deleted")}
 k.uid="actual";if e=k.restart(ctx);e!=nil||deletes!=1{t.Fatalf("restart %v",e)}
}
