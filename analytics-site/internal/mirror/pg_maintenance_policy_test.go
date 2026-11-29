package mirror

import (
 "strings"
 "testing"

 "github.com/stretchr/testify/require"
)
func TestPGMaintenanceConfigAndSQLAllowlist(t *testing.T){
 env:=map[string]string{}
 get:=func(k string)string{return env[k]}
 c,e:=readPGMaintenanceConfig(get,"mirror",true);if e!=nil||!c.Enabled||c.Transport!="verify-full"||c.secureEntry(true){t.Fatalf("default inspection config %+v %v",c,e)}
 env["ANALYTICS_PG_MAINTENANCE_ENABLED"]="0"
 if c,e=readPGMaintenanceConfig(get,"mirror",false);e!=nil||c.Enabled{t.Fatal("deployment emergency off ignored")}
 env["ANALYTICS_PG_MAINTENANCE_ENABLED"]="1"
 if c,e=readPGMaintenanceConfig(get,"mirror",false);e!=nil||!c.Enabled||c.secureEntry(false){t.Fatal("missing HTTPS origin should fence writes, not prevent startup")}
 env["ANALYTICS_PG_MAINTENANCE_ORIGIN"]="https://analytics.example.invalid"
 if c,e=readPGMaintenanceConfig(get,"mirror",true);e!=nil||c.secureEntry(true){t.Fatal("insecure cookies did not fence writes")}
 if c,e=readPGMaintenanceConfig(get,"demo",false);e!=nil||c.Enabled{t.Fatal("enabled in demo")}
 if c,e=readPGMaintenanceConfig(get,"mirror",false);e!=nil||!c.Enabled||!c.secureEntry(false){t.Fatalf("valid config %+v %v",c,e)}
 env["ANALYTICS_PG_MAINTENANCE_ORIGIN"]="https://analytics.example.invalid/path"
 if _,e=readPGMaintenanceConfig(get,"mirror",false);e==nil{t.Fatal("accepted non-origin URL")}
 for _,v:=range []string{"VACUUM FULL","ALTER SYSTEM","select 1","vacuum;drop table public.logs",""}{
  if validPGMaintenanceAction(v)||len(pgMaintenanceCommands(v))!=0||len(pgMaintenanceSQL(v))!=0{t.Fatal("unknown operation accepted")}
 }
 if got:=pgMaintenanceCommands("vacuum-analyze");len(got)!=2||got[0]!="vacuum"||got[1]!="analyze"{t.Fatal("invalid verified sequence",got)}
 vacuum:=pgMaintenanceSQL("vacuum");analyze:=pgMaintenanceSQL("analyze")
 if len(vacuum)!=5||vacuum[4]!="VACUUM (PARALLEL 0, TRUNCATE FALSE) public.logs"||len(analyze)!=4||analyze[3]!="ANALYZE public.logs (request_id)"{t.Fatal("maintenance SQL changed")}
 req:=pgMaintenanceRequest{Action:"vacuum-analyze",SourceIdentity:strings.Repeat("a",64),Confirmation:"MAINTAIN site",TargetHost:"postgres",TargetPort:5432,TargetDatabase:"fixture",TargetSystemID:"12345678901234567890",Environment:"test",User:"maintenance",Password:"test-secret",Stopped:true,Backup:true,Space:true}
 if !req.valid("site"){t.Fatal("valid one-shot request rejected")}
 if !req.matchesEndpoint("postgres",5432,"fixture")||req.matchesEndpoint("other",5432,"fixture")||req.matchesEndpoint("postgres",5433,"fixture")||req.matchesEndpoint("postgres",5432,"production"){t.Fatal("endpoint match failed")}
 if !req.matchesSystem("12345678901234567890")||req.matchesSystem("12345678901234567891")||req.matchesSystem(""){t.Fatal("physical system match failed")}
 for _,value:=range []string{"","0","-1","01","18446744073709551616"," 123"}{bad:=req;bad.TargetSystemID=value;if bad.valid("site"){t.Fatalf("invalid system ID %q",value)}}
 bad:=req;bad.Environment="";if bad.valid("site"){t.Fatal("missing operator environment declaration accepted")}
 req.Stopped=false;if req.valid("site"){t.Fatal("accepted missing stop acknowledgement")}
}

func TestPGMaintenanceTargetReviewFingerprint(t *testing.T){
 target:=pgMaintenanceTarget{Database:"fixture",DatabaseOID:"1",LogsOID:"2",Address:"127.0.0.1",PostmasterStarted:"1",Primary:true,RequestID:true,Version:150000,Port:5432}
 restarted:=target;restarted.PostmasterStarted="2"
 if target==restarted||target.fingerprint()!=restarted.fingerprint(){t.Fatal("restart review fingerprint mismatch")}
 restarted.LogsOID="3";if target.fingerprint()==restarted.fingerprint(){t.Fatal("table identity change not fenced")}
}

func TestPGMaintenanceReviewRequiresOriginalSystem(t *testing.T){
 id:="12345678901234567890"
 fingerprint:=strings.Repeat("a",64)
 for _,tc:=range []struct{name,wantID,wantFP,gotID,gotFP,code string}{
  {"same system",id,fingerprint,id,fingerprint,""},
  {"different system identical fingerprint",id,fingerprint,"12345678901234567891",fingerprint,"PG_MAINTENANCE_TARGET_MISMATCH"},
  {"permission or missing value",id,fingerprint,"",fingerprint,"PG_MAINTENANCE_SYSTEM_ID_UNAVAILABLE"},
  {"legacy record missing system ID","",fingerprint,id,fingerprint,"PG_MAINTENANCE_REVIEW_ID_MISSING"},
  {"legacy record missing fingerprint",id,"",id,fingerprint,"PG_MAINTENANCE_REVIEW_ID_MISSING"},
  {"changed table or database",id,fingerprint,id,strings.Repeat("b",64),"PG_MAINTENANCE_SOURCE_CHANGED"},
 }{
  t.Run(tc.name,func(t *testing.T){
   e:=checkPGMaintenanceReviewIdentity(tc.wantID,tc.wantFP,tc.gotID,tc.gotFP)
   if tc.code==""{if e!=nil{t.Fatal(e)};return}
   if e==nil||e.Error()!=tc.code{t.Fatalf("got %v want %s",e,tc.code)}
  })
 }
}

func TestPGMaintenanceSourceRoleRequiresExplicitSecureOptIn(t *testing.T) {
 env:=map[string]string{"ANALYTICS_PG_MAINTENANCE_ORIGIN":"https://analytics.example.invalid","ANALYTICS_PG_MAINTENANCE_ALLOW_SOURCE_ROLE":"1"}
 get:=func(k string)string{return env[k]}
 _,err:=readPGMaintenanceConfig(get,"mirror",false)
 require.Error(t,err)
 env["ANALYTICS_PG_MAINTENANCE_ENABLED"]="1"
 _,err=readPGMaintenanceConfig(get,"mirror",true)
 require.Error(t,err)
 c,err:=readPGMaintenanceConfig(get,"mirror",false)
 require.NoError(t,err)
 require.True(t,c.permitsSourceRole("test"))
 require.False(t,c.permitsSourceRole("production"))
 env["ANALYTICS_PG_MAINTENANCE_ENABLED"]="0"
 c,err=readPGMaintenanceConfig(get,"mirror",false)
 require.NoError(t,err)
 require.False(t,c.permitsSourceRole("test"))
}
