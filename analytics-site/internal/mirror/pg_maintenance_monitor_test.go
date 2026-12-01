package mirror
import "testing"
func TestOnlinePGBlockingIgnoresNormalActiveClients(t *testing.T){
 if pgOnlineBlocking(pgOnlineProgress{ActiveClients:200}){t.Fatal("normal activity treated as lock conflict")}
 if !pgOnlineBlocking(pgOnlineProgress{BlockedClients:1})||!pgOnlineBlocking(pgOnlineProgress{TargetDDLWaiters:1}){t.Fatal("missing protection")}
}
