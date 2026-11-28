package mirror

import (
 "context"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "time"

 "github.com/jackc/pgx/v5"
)

// The default image build and test suite must never run maintenance against
// an existing database. The disposable DB name and an independent opt-in
// are both checked before the first connection.
func TestPGMaintenanceDisposableFixture(t *testing.T){
 dsn:=os.Getenv("ANALYTICS_TEST_PG_MAINTENANCE_DSN")
 if dsn==""||os.Getenv("ANALYTICS_TEST_PG_MAINTENANCE_ACK")!="disposable-fixture"{t.Skip("explicit disposable PG fixture required")}
 cfg,e:=pgx.ParseConfig(dsn)
 if e!=nil||cfg.Database!="analytics_maintenance_fixture"{t.Fatal("maintenance integration requires the disposable fixture database")}
 user,password:=os.Getenv("ANALYTICS_TEST_PG_MAINTENANCE_USER"),os.Getenv("ANALYTICS_TEST_PG_MAINTENANCE_PASSWORD")
 systemID:=os.Getenv("ANALYTICS_TEST_PG_MAINTENANCE_SYSTEM_ID")
 if !validPGSystemID(systemID){t.Fatal("independently verify the disposable fixture system identifier")}
 if user==""||len(password)<16||user==cfg.User{t.Fatal("use distinct fixture identities and a strong temporary maintenance password")}
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 source:=Source{DSN:dsn,LocalSite:"disposable-maintenance-fixture"}
 identity,e:=source.Identity();if e!=nil{t.Fatal("fixture source identity failed")}
 target,e:=probePGMaintenanceSource(ctx,source,systemID)
 if e!=nil||target.Database!="analytics_maintenance_fixture"{t.Fatal("actual database does not match disposable fixture")}
 m:=&pgMaintenance{path:filepath.Join(t.TempDir(),pgMaintenanceFile),ledger:pgMaintenanceLedger{Version:1}}
 record:=pgMaintenanceRecord{ID:strings.Repeat("1",32),Action:"vacuum-analyze",State:"running",Phase:"preflight",SourceIdentity:identity,SourceSite:source.LocalSite,TargetSystemID:systemID,TargetFingerprint:target.fingerprint(),Database:target.Database,Started:time.Now().Unix()}
 if e=m.persist(pgMaintenanceLedger{Version:1,Hold:true,Records:[]pgMaintenanceRecord{record}});e!=nil{t.Fatal(e)}
 s:=&Server{opt:Options{Mode:"mirror",Source:source,PGMaintenance:pgMaintenanceConfig{Transport:"trusted-private-network"}},pgMaint:m}
 body:=pgMaintenanceRequest{Action:"vacuum-analyze",SourceIdentity:identity,TargetHost:cfg.Host,TargetPort:int(cfg.Port),TargetDatabase:cfg.Database,TargetSystemID:systemID,Environment:"test",User:user,Password:password,Confirmation:"MAINTAIN "+source.LocalSite,Stopped:true,Backup:true,Space:true}
 if e=s.executePGMaintenance(ctx,&body);e!=nil{t.Fatal(e)}
 got:=m.ledger.Records[0]
 if !got.VacuumComplete||!got.AnalyzeComplete||len(got.Before)==0||len(got.After)==0||got.TargetFingerprint!=target.fingerprint(){t.Fatal("incomplete maintenance verification")}
 if body.Password!=""{t.Fatal("request retained temporary password")}
 raw,e:=os.ReadFile(m.path);if e!=nil{t.Fatal(e)}
 if strings.Contains(string(raw),password)||strings.Contains(string(raw),"\"password\"")||strings.Contains(string(raw),"\"username\""){t.Fatal("maintenance credentials in audit")}
 if e=verifyPGMaintenanceStopped(ctx,source,got.TargetFingerprint,got.TargetSystemID);e!=nil{t.Fatal(e)}
 otherID:="1";if systemID==otherID{otherID="2"}
 if e=verifyPGMaintenanceStopped(ctx,source,got.TargetFingerprint,otherID);e==nil||e.Error()!="PG_MAINTENANCE_TARGET_MISMATCH"{t.Fatalf("review accepted wrong system: %v",e)}
 // Keep a cooperative maintenance lock on the correct fixture. Review
 // must not report completion until this original backend releases it.
 active,e:=source.connect(ctx);if e!=nil{t.Fatal("fixture review probe failed")}
 defer closePGMaintenanceConn(active)
 var locked bool
 if e=active.QueryRow(ctx,"SELECT pg_try_advisory_lock($1)",int64(761955330078911124)).Scan(&locked);e!=nil||!locked{t.Fatal("fixture lock not acquired")}
 if e=verifyPGMaintenanceStopped(ctx,source,got.TargetFingerprint,got.TargetSystemID);e==nil||e.Error()!="PG_MAINTENANCE_BACKEND_STILL_PRESENT"{t.Fatalf("review accepted live lock: %v",e)}
 closePGMaintenanceConn(active)
 if e=verifyPGMaintenanceStopped(ctx,source,got.TargetFingerprint,got.TargetSystemID);e!=nil{t.Fatal(e)}
}
