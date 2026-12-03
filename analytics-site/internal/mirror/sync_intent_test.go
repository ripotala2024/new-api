package mirror

import (
 "os"
 "path/filepath"
 "testing"

 "github.com/QuantumNous/new-api/analytics-site/internal/config"
)

func TestManagedSyncIntentRestart(t *testing.T) {
 store,e:=NewStore(t.TempDir(),400,0);if e!=nil{t.Fatal(e)}
 fresh:=func(identity,activation string)*Syncer{
  s:=NewSyncer(store,Source{},config.Config{},30)
  s.initializeSyncIntent(identity,activation,false)
  return s
 }
 s:=fresh("source-a","")
 if !s.Status().Paused{t.Fatal("first install started sync")}
 if e=s.requestResume();e!=nil{t.Fatal(e)}
 s=fresh("source-a","")
 if st:=s.Status();st.Paused||!st.Intent.Enabled||st.Intent.RecoveredAt==0{t.Fatalf("lost enabled intent: %+v",st)}
 if e=s.requestPause();e!=nil{t.Fatal(e)}
 if !fresh("source-a","").Status().Paused{t.Fatal("operator pause lost")}
 s=fresh("source-a","");if e=s.requestResume();e!=nil{t.Fatal(e)}
 if st:=fresh("source-a","new-activation").Status();!st.Paused||st.Intent.Error!="SYNC_INTENT_BINDING_CHANGED"{t.Fatalf("restore was not fenced: %+v",st)}
 if !fresh("source-b","").Status().Paused{t.Fatal("changed source resumed")}
 if e=os.WriteFile(filepath.Join(store.Root,syncIntentFile),[]byte("{"),0600);e!=nil{t.Fatal(e)}
 if st:=fresh("source-a","").Status();!st.Paused||st.Intent.Error!="SYNC_INTENT_INVALID"{t.Fatalf("invalid intent resumed: %+v",st)}
}

func TestManagedSyncIntentWriteFailure(t *testing.T) {
 store,e:=NewStore(t.TempDir(),400,0);if e!=nil{t.Fatal(e)}
 s:=NewSyncer(store,Source{},config.Config{},30)
 s.initializeSyncIntent("source-a","",false)
 s.intentPath=filepath.Join(store.Root,"missing-parent",syncIntentFile)
 if e=s.requestResume();e!=errSyncIntentWrite{t.Fatalf("unexpected error %v",e)}
 if !s.Status().Paused{t.Fatal("failed write enabled sync")}
}

func TestManagedSyncIntentInterruptedBulk(t *testing.T) {
 store,e:=NewStore(t.TempDir(),400,0);if e!=nil{t.Fatal(e)}
 s:=NewSyncer(store,Source{},config.Config{},30)
 s.initializeSyncIntent("source-a","",false)
 if e=s.requestResume();e!=nil{t.Fatal(e)}
 // The durable intent must not override an interrupted historical operation.
 store.active.Bulk=&BulkCheckpoint{}
 recovered:=NewSyncer(store,Source{},config.Config{},30)
 recovered.initializeSyncIntent("source-a","",false)
 if !recovered.Status().Paused{t.Fatal("interrupted bulk operation auto-resumed ordinary sync")}
}
