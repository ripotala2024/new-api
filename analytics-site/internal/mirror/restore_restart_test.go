package mirror

import(
 "path/filepath"
 "os"
 "time"
 "testing"
)
func TestMirrorRestoreControlLegacyOff(t *testing.T){
 root:=filepath.Join(t.TempDir(),"data")
 for _,raw:=range []string{"","off"}{if got:=mirrorRestoreControl(root,raw);got!=root{t.Fatalf("legacy %q: %s",raw,got)}}
 if got:=mirrorRestoreControl(root,"/explicit-control");got!="/explicit-control"{t.Fatal("explicit control changed")}
 for _,name:=range []string{".restore-staging",previousDataDir}{if got:=mirrorRestoreControl(filepath.Join(root,name,"legacy"),"off");got!="off"{t.Fatal("legacy manually selected root silently reinterpreted")}}
}
func TestKubeRestartOnlyAllowsExactPendingRestore(t *testing.T){
 snapshot:=newID(1234)
 a:=dataActivationStatus{Enabled:true,Pending:true,ExpectedSnapshot:snapshot,SelectedRoot:"/data/.restore-staging/restore-123"}
 req:=kubeRestartRequest{RestoreSnapshot:snapshot,RestoreDirectory:a.SelectedRoot}
 if !restartMatchesActivation(a,req){t.Fatal("confirmed restore rejected")}
 for _,bad:=range []kubeRestartRequest{{},{RestoreSnapshot:newID(99),RestoreDirectory:a.SelectedRoot},{RestoreSnapshot:snapshot,RestoreDirectory:"/wrong"}}{if restartMatchesActivation(a,bad){t.Fatal("unconfirmed pending restore accepted")}}
 a.Invalid=true;if restartMatchesActivation(a,req){t.Fatal("invalid journal accepted")}
 a.Invalid=false;a.Pending=false
 if !restartMatchesActivation(a,kubeRestartRequest{})||restartMatchesActivation(a,req){t.Fatal("stale restore restart accepted")}
}

func TestAutomaticRestoreControlDoesNotReplayOldPointer(t *testing.T){
 base:=t.TempDir()
 rel:=filepath.Join(".restore-staging","restore-old")
 if e:=os.MkdirAll(filepath.Join(base,rel),0700);e!=nil{t.Fatal(e)}
 if e:=writeDataActivation(base,rel,".");e!=nil{t.Fatal(e)}
 source:=Source{DSN:"postgres://reader:fixture@localhost:5432/test?sslmode=disable",LocalSite:"fixture"}
 root,control,u,e:=openManagedDataRoot(base,mirrorRestoreControl(base,"off"),source,true)
 if e!=nil{t.Fatal(e)}
 defer u()
 if root!=base||control!=base{t.Fatalf("legacy activation unexpectedly selected %q",root)}
 s:=&Server{opt:Options{RestoreControlDir:base,RestoreAutoControl:true},store:&Store{Root:base}}
 if a:=s.activationStatus();!a.Enabled||a.Pending{t.Fatalf("legacy activation is not an explicit new restore: %+v",a)}
 selected:=newID(123)
 if e=durableJSON(filepath.Join(base,activationFile),dataActivation{Version:1,Active:rel,Previous:".",RequestedAt:time.Now().Unix(),ExpectedSnapshot:selected,FixedRoot:true});e!=nil{t.Fatal(e)}
 if a:=s.activationStatus();!a.Pending||a.ExpectedSnapshot!=selected{t.Fatalf("new explicit restore not recognized: %+v",a)}
}
