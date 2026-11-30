package mirror

import (
 "context"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "time"

 "github.com/jackc/pgx/v5"
 "github.com/stretchr/testify/assert"
 "github.com/stretchr/testify/require"
)

// The default image build and test suite must never run maintenance against
// an existing database. The disposable DB name and an independent opt-in
// are both checked before the first connection.
func TestPGMaintenanceDisposableFixture(t *testing.T){
 dsn:=os.Getenv("ANALYTICS_TEST_PG_MAINTENANCE_DSN")
 if dsn==""||os.Getenv("ANALYTICS_TEST_PG_MAINTENANCE_ACK")!="disposable-fixture"{t.Skip("explicit disposable PG fixture required")}
 cfg,err:=pgx.ParseConfig(dsn)
 require.NoError(t,err)
 require.Equal(t,"analytics_maintenance_fixture",cfg.Database,"maintenance integration requires the disposable fixture database")
 password:=os.Getenv("ANALYTICS_TEST_PG_MAINTENANCE_PASSWORD")
 require.GreaterOrEqual(t,len(password),16,"use a strong temporary password for the fixture's root account")
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second)
 defer cancel()
 source:=Source{DSN:dsn,LocalSite:"disposable-maintenance-fixture"}
 identity,err:=source.Identity()
 require.NoError(t,err)
 target,err:=probePGMaintenanceSource(ctx,source,"",nil)
 require.NoError(t,err)
 require.Equal(t,"analytics_maintenance_fixture",target.Database)

 m:=&pgMaintenance{path:filepath.Join(t.TempDir(),pgMaintenanceFile),ledger:pgMaintenanceLedger{Version:1}}
 record:=pgMaintenanceRecord{ID:strings.Repeat("1",32),Action:"vacuum-analyze",State:"running",Phase:"preflight",SourceIdentity:identity,SourceSite:source.LocalSite,TargetFingerprint:target.fingerprint(),Database:target.Database,Started:time.Now().Unix()}
 require.NoError(t,m.persist(pgMaintenanceLedger{Version:1,Hold:true,Records:[]pgMaintenanceRecord{record}}))
 s:=&Server{opt:Options{Mode:"mirror",Source:source},pgMaint:m}

 wrong:=pgMaintenanceRequest{Action:"vacuum-analyze",SourceIdentity:identity,Password:password+"-wrong",Stopped:true,Backup:true,Space:true}
 require.EqualError(t,s.executePGMaintenance(ctx,&wrong),"PG_MAINTENANCE_LOGIN_FAILED")
 assert.False(t,m.ledger.Records[0].VacuumComplete,"错误密码不能执行任何维护语句")

 // Hold an ordinary business-compatible RowExclusiveLock during both operations.
 business,err:=source.connect(ctx);require.NoError(t,err);defer closePGMaintenanceConn(business)
 tx,err:=business.BeginTx(ctx,pgx.TxOptions{AccessMode:pgx.ReadOnly});require.NoError(t,err);defer tx.Rollback(context.Background())
 _,err=tx.Exec(ctx,"SELECT 1 FROM public.logs LIMIT 1");require.NoError(t,err)
 body:=pgMaintenanceRequest{Action:"vacuum-analyze",SourceIdentity:identity,Password:password,OnlineConfirmed:true,Backup:true,Space:true}
 require.NoError(t,s.executePGMaintenance(ctx,&body))
 got:=m.ledger.Records[0]
 assert.True(t,got.VacuumComplete)
 assert.True(t,got.AnalyzeComplete)
 assert.NotEmpty(t,got.Before)
 assert.NotEmpty(t,got.After)
 assert.Empty(t,body.Password,"request retained temporary password")
 raw,err:=os.ReadFile(m.path)
 require.NoError(t,err)
 assert.NotContains(t,string(raw),password)
 assert.NotContains(t,string(raw),`"password"`)
}
