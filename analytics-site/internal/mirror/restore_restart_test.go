package mirror

import(
 "path/filepath"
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
