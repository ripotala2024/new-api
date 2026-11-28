package mirror

import (
 "strings"
 "testing"
)
func TestPGMaintenanceConfigAndSQLAllowlist(t *testing.T){
 env:=map[string]string{}
 get:=func(k string)string{return env[k]}
 c,e:=readPGMaintenanceConfig(get,"mirror",true);if e!=nil||c.Enabled||c.Transport!="verify-full"{t.Fatalf("default config %+v %v",c,e)}
 env["ANALYTICS_PG_MAINTENANCE_ENABLED"]="1"
 if _,e=readPGMaintenanceConfig(get,"mirror",false);e==nil{t.Fatal("enabled without HTTPS origin")}
 env["ANALYTICS_PG_MAINTENANCE_ORIGIN"]="https://analytics.example.invalid"
 if _,e=readPGMaintenanceConfig(get,"mirror",true);e==nil{t.Fatal("enabled with insecure cookies")}
 if _,e=readPGMaintenanceConfig(get,"demo",false);e==nil{t.Fatal("enabled in demo")}
 if c,e=readPGMaintenanceConfig(get,"mirror",false);e!=nil||!c.Enabled{t.Fatalf("valid config %+v %v",c,e)}
 env["ANALYTICS_PG_MAINTENANCE_ORIGIN"]="https://analytics.example.invalid/path"
 if _,e=readPGMaintenanceConfig(get,"mirror",false);e==nil{t.Fatal("accepted non-origin URL")}
 for _,v:=range []string{"VACUUM FULL","ALTER SYSTEM","select 1","vacuum;drop table public.logs",""}{
  if validPGMaintenanceAction(v)||len(pgMaintenanceCommands(v))!=0||len(pgMaintenanceSQL(v))!=0{t.Fatal("unknown operation accepted")}
 }
 if got:=pgMaintenanceCommands("vacuum-analyze");len(got)!=2||got[0]!="vacuum"||got[1]!="analyze"{t.Fatal("invalid verified sequence",got)}
 vacuum:=pgMaintenanceSQL("vacuum");analyze:=pgMaintenanceSQL("analyze")
 if len(vacuum)!=5||vacuum[4]!="VACUUM (PARALLEL 0, TRUNCATE FALSE) public.logs"||len(analyze)!=4||analyze[3]!="ANALYZE public.logs (request_id)"{t.Fatal("maintenance SQL changed")}
 req:=pgMaintenanceRequest{Action:"vacuum-analyze",SourceIdentity:strings.Repeat("a",64),Confirmation:"MAINTAIN site",User:"maintenance",Password:"test-secret",Stopped:true,Backup:true,Space:true}
 if !req.valid("site"){t.Fatal("valid one-shot request rejected")}
 req.Stopped=false;if req.valid("site"){t.Fatal("accepted missing stop acknowledgement")}
}

func TestPGMaintenanceTargetReviewFingerprint(t *testing.T){
 target:=pgMaintenanceTarget{Database:"fixture",DatabaseOID:"1",LogsOID:"2",Address:"127.0.0.1",PostmasterStarted:"1",Primary:true,RequestID:true,Version:150000,Port:5432}
 restarted:=target;restarted.PostmasterStarted="2"
 if target==restarted||target.fingerprint()!=restarted.fingerprint(){t.Fatal("restart review fingerprint mismatch")}
 restarted.LogsOID="3";if target.fingerprint()==restarted.fingerprint(){t.Fatal("table identity change not fenced")}
}
