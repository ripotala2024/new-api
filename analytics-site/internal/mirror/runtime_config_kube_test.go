package mirror
import "testing"

func TestKubeEffectiveRespectsExistingOverrideAndTakeover(t *testing.T){
 k:="ANALYTICS_SYNC_INTERVAL_SECONDS"
 c:=&runtimeConfig{fields:runtimeFieldMap(),base:map[string]string{k:"120",kubeLockKey:""},locked:map[string]bool{},state:runtimeState{Current:runtimeRevision{Values:map[string]string{k:"180"}}},active:map[string]string{k:"180",kubeLockKey:""}}
 m:=kubeConfigMap{Data:map[string]string{k:"120",kubeLockKey:""}}
 _,desired,locks:=kubeEffective(c,m)
 if desired[k]!="180"||locks[k]{t.Fatal("legacy override changed before migration")}
 m.Data[k]="240";m.Data[kubeLockKey]=k
 _,desired,locks=kubeEffective(c,m)
 if desired[k]!="240"||!locks[k]||kubeNeedsRestart(c,desired){t.Fatalf("hot takeover %+v",desired)}
 m.Data["ANALYTICS_PG_MAINTENANCE_ENABLED"]="1"
 _,desired,_=kubeEffective(c,m)
 if !kubeNeedsRestart(c,desired)||!c.pending(desired){t.Fatal("deployment flag must restart")}
 if c.state.Current.Values[k]!="180"||c.active[k]!="180"{t.Fatal("preview mutated runtime state")}
}
