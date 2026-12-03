//go:build linux

package mirror

import(
 "context"
 "encoding/json"
 "net/http/httptest"
 "strings"
 "os"
 "path/filepath"
 "testing"
 "time"
)
func promotionFixture(t *testing.T,root string,source Source,id int64)(Manifest){
 t.Helper()
 start:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 s,e:=NewStore(root,400,start);if e!=nil{t.Fatal(e)}
 identity,e:=source.Identity();if e!=nil{t.Fatal(e)}
 if e=writeBootstrapText(filepath.Join(root,"MODE"),"mirror");e!=nil{t.Fatal(e)}
 if e=writeBootstrapText(filepath.Join(root,"SOURCE_IDENTITY"),identity);e!=nil{t.Fatal(e)}
 if e=persistSourceSite(root,source.LocalSite);e!=nil{t.Fatal(e)}
 r:=Row{ID:id,CreatedAt:start+id,Type:2,RequestID:"fixture"}
 if e=r.Normalize("common",source.LocalSite,false);e!=nil{t.Fatal(e)}
 m,e:=s.Apply(context.Background(),map[string][]Row{"common":{r}},nil,start+id+1,nil);if e!=nil{t.Fatal(e)}
 return m
}
func TestManagedActivationPaths(t *testing.T){
 base:=t.TempDir()
 source:=Source{DSN:"postgres://reader:fixture@localhost:5432/test?sslmode=disable",LocalSite:"fixture"}
 old:=promotionFixture(t,base,source,100)
 rel:=filepath.Join(".restore-staging","restore-fixture")
 next:=filepath.Join(base,rel)
 selected:=promotionFixture(t,next,source,1)
 if e:=os.MkdirAll(filepath.Join(base,".runtime-config"),0700);e!=nil{t.Fatal(e)}
 if e:=os.WriteFile(filepath.Join(base,".runtime-config","local"),[]byte("keep"),0600);e!=nil{t.Fatal(e)}
 if e:=writeDataActivation(base,rel,".");e!=nil{t.Fatal(e)}
 root,control,unlock,e:=openManagedDataRoot(base,base,source)
 if e!=nil{t.Fatal(e)}
 if root!=base||control!=base{t.Fatalf("selected %s %s",root,control)}
 current,e:=NewStore(root,400,0);if e!=nil||current.Current().ID!=selected.ID{t.Fatalf("wrong baseline %v",e)}
 a,found,e:=readDataActivation(base);if e!=nil||!found||a.Active!="."{t.Fatalf("activation %+v %v",a,e)}
 prior,e:=NewStore(filepath.Join(base,a.Previous),400,0);if e!=nil||prior.Current().ID!=old.ID{t.Fatalf("old baseline not isolated: %v",e)}
 if _,e=os.Stat(filepath.Join(next,"CURRENT"));!os.IsNotExist(e){t.Fatal("stage still appears active")}
 if _,e=os.Stat(filepath.Join(base,".runtime-config","local"));e!=nil{t.Fatal("local config moved")}
 if _,_,u,e:=openManagedDataRoot(base,base,source);e==nil{u();t.Fatal("second managed writer accepted")}
 unlock()
 for _,p:=range []string{"../escape","/tmp","","x/../y"}{if _,e:=managedRootPath(base,p,false);e==nil{t.Fatalf("accepted %q",p)}}
 if e:=os.Symlink(next,filepath.Join(base,"alias"));e!=nil{t.Fatal(e)}
 if _,e:=managedRootPath(base,"alias",true);e==nil{t.Fatal("symlink accepted")}
 if e:=os.Remove(filepath.Join(base,"CURRENT"));e!=nil{t.Fatal(e)}
 if _,_,u,e:=openManagedDataRoot(base,base,source);e==nil{u();t.Fatal("missing CURRENT silently initialized")}
}

func TestManagedPromotionResumesInterruptedRename(t *testing.T){
 base:=t.TempDir();source:=Source{DSN:"postgres://reader:fixture@localhost:5432/test?sslmode=disable",LocalSite:"fixture"}
 old:=promotionFixture(t,base,source,10)
 rel:=filepath.Join(".restore-staging","restore-fixture");src:=filepath.Join(base,rel)
 selected:=promotionFixture(t,src,source,1)
 if e:=writeDataActivation(base,rel,".");e!=nil{t.Fatal(e)}
 a,_,_:=readDataActivation(base)
 oldNames,e:=promotionInventory(base);if e!=nil{t.Fatal(e)}
 newNames,e:=promotionInventory(src);if e!=nil{t.Fatal(e)}
 archiveRel:=filepath.Join(previousDataDir,"activation-fixture")
 archive:=filepath.Join(base,archiveRel);if e=os.MkdirAll(archive,0700);e!=nil{t.Fatal(e)}
 identity,e:=source.Identity();if e!=nil{t.Fatal(e)}
 p:=rootPromotion{Version:1,Source:rel,Target:".",Archive:archiveRel,Previous:archiveRel,Snapshot:selected.ID,Identity:identity,Site:source.LocalSite,Phase:"archive",OldEntries:oldNames,NewEntries:newNames,RequestedAt:a.RequestedAt}
 if e=durableJSON(filepath.Join(base,rootPromotionFile),p);e!=nil{t.Fatal(e)}
 if e=movePromotionEntry(base,archive,oldNames[0]);e!=nil{t.Fatal(e)}
 root,_,u,e:=openManagedDataRoot(base,base,source);if e!=nil{t.Fatal(e)};defer u()
 current,e:=NewStore(root,400,0);if e!=nil||current.Current().ID!=selected.ID{t.Fatalf("resume wrong baseline %v",e)}
 prior,e:=NewStore(archive,400,0);if e!=nil||prior.Current().ID!=old.ID{t.Fatalf("archive invalid %v",e)}
 if _,e=os.Stat(filepath.Join(base,rootPromotionFile));!os.IsNotExist(e){t.Fatal("promotion journal remains")}
}

func TestManagedPromotionRejectsChangedSelectedSnapshot(t *testing.T){
 base:=t.TempDir();source:=Source{DSN:"postgres://reader:fixture@localhost:5432/test?sslmode=disable",LocalSite:"fixture"}
 old:=promotionFixture(t,base,source,100)
 rel:=filepath.Join(".restore-staging","restore-fixture")
 selected:=promotionFixture(t,filepath.Join(base,rel),source,1)
 if selected.ID==old.ID{t.Fatal("fixture IDs must differ")}
 if e:=durableJSON(filepath.Join(base,activationFile),dataActivation{Version:1,Active:rel,Previous:".",RequestedAt:time.Now().Unix(),ExpectedSnapshot:old.ID});e!=nil{t.Fatal(e)}
 if _,_,u,e:=openManagedDataRoot(base,base,source);e==nil{u();t.Fatal("changed selected snapshot accepted")}
 store,e:=NewStore(base,400,0);if e!=nil||store.Current().ID!=old.ID{t.Fatalf("invalid restore changed fixed root %v",e)}
 if _,e=os.Stat(filepath.Join(base,rootPromotionFile));!os.IsNotExist(e){t.Fatal("invalid selection created promotion journal")}
}

func TestLegacyOffPreparedRestorePublishesFixedRoot(t *testing.T){
 base:=t.TempDir()
 source:=Source{DSN:"postgres://reader:fixture@localhost:5432/test?sslmode=disable",LocalSite:"fixture"}
 old:=promotionFixture(t,base,source,100)
 dir:="restore-existing"
 staged:=filepath.Join(base,".restore-staging",dir)
 selected:=promotionFixture(t,staged,source,1)
 identity,e:=source.Identity();if e!=nil{t.Fatal(e)}
 receipt:=restoreBinding{Result:restoreResult{Directory:staged,SnapshotID:selected.ID,SourceIdentity:identity,Prepared:true},OriginalSource:identity,TargetSource:identity}
 if e=durableJSON(filepath.Join(staged,"restore-binding.json"),receipt);e!=nil{t.Fatal(e)}
 store,e:=NewStore(base,400,0);if e!=nil{t.Fatal(e)}
 s:=&Server{opt:Options{Mode:"mirror",Source:source,RestoreControlDir:mirrorRestoreControl(base,"off"),RestoreAutoControl:true},store:store,syncer:&Syncer{Store:store,status:SyncStatus{Paused:true}},jobs:NewQueryJobs()}
 body,_:=json.Marshal(map[string]string{"directory":dir,"snapshot_id":selected.ID,"ack":"activate-on-restart"})
 w:=httptest.NewRecorder();r:=httptest.NewRequest("POST","/admin/backup/restore/activate",strings.NewReader(string(body)))
 s.scheduleRestoreActivation(w,r)
 if w.Code!=200{t.Fatalf("schedule status %d %s",w.Code,w.Body.String())}
 if store.Current().ID!=old.ID{t.Fatal("live warehouse was modified before restart")}
 if a:=s.activationStatus();!a.Pending||a.SelectedRoot!=staged||a.ExpectedSnapshot!=selected.ID{t.Fatalf("incorrect restore selection %+v",a)}
 root,_,u,e:=openManagedDataRoot(base,mirrorRestoreControl(base,"off"),source,true)
 if e!=nil{t.Fatal(e)}
 defer u()
 if root!=base{t.Fatal("active data root moved into staging")}
 current,e:=NewStore(root,400,0);if e!=nil||current.Current().ID!=selected.ID{t.Fatalf("selected baseline was not published: %v",e)}
 if current.Current().DataAsOf!=selected.DataAsOf{t.Fatal("old watermarks merged into restore")}
 s.store=current
 if a:=s.activationStatus();a.Pending||a.Invalid||!a.Enabled{t.Fatalf("restore not completed %+v",a)}
}
