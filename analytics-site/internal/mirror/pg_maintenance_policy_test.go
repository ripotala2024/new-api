package mirror

import (
 "strings"
 "testing"

 "github.com/stretchr/testify/assert"
 "github.com/stretchr/testify/require"
)

func TestPGMaintenanceSwitchDefaultsOff(t *testing.T){
 for _,tc:=range []struct{
  name,mode,value string
  want bool
 }{
  {name:"未设置时关闭",mode:"mirror"},
  {name:"显式开启",mode:"mirror",value:"1",want:true},
  {name:"显式关闭",mode:"mirror",value:"0"},
  {name:"演示模式不开放",mode:"demo",value:"1"},
 }{
  t.Run(tc.name,func(t *testing.T){
   c,err:=readPGMaintenanceConfig(func(k string)string{if k=="ANALYTICS_PG_MAINTENANCE_ENABLED"{return tc.value};return ""},tc.mode)
   require.NoError(t,err)
   assert.Equal(t,tc.want,c.Enabled)
  })
 }
 _,err:=readPGMaintenanceConfig(func(string)string{return "true"},"mirror")
 require.EqualError(t,err,"invalid ANALYTICS_PG_MAINTENANCE_ENABLED")
}

func TestPGMaintenanceSQLAllowlist(t *testing.T){
 for _,v:=range []string{"VACUUM FULL","ALTER SYSTEM","select 1","vacuum;drop table public.logs",""}{
  assert.False(t,validPGMaintenanceAction(v),v)
  assert.Empty(t,pgMaintenanceCommands(v),v)
  assert.Empty(t,pgMaintenanceSQL(v),v)
 }
 assert.Equal(t,[]string{"vacuum","analyze"},pgMaintenanceCommands("vacuum-analyze"))
 vacuum,analyze:=pgMaintenanceSQL("vacuum"),pgMaintenanceSQL("analyze")
 require.Len(t,vacuum,5)
 assert.Equal(t,"VACUUM (PARALLEL 0, TRUNCATE FALSE) public.logs",vacuum[4])
 require.Len(t,analyze,4)
 assert.Equal(t,"ANALYZE public.logs (request_id)",analyze[3])
}

func TestPGMaintenanceRequestRequiresPasswordAndAcknowledgements(t *testing.T){
 req:=pgMaintenanceRequest{Action:"vacuum-analyze",SourceIdentity:strings.Repeat("a",64),Password:"test-secret",OnlineConfirmed:true,Backup:true,Space:true}
 require.True(t,req.valid(false))
 shared:=req;shared.Password=""
 assert.True(t,shared.valid(true))
 shared.Backup=false
 assert.False(t,shared.valid(true),"共用账号仍必须确认备份")
 for name,mutate:=range map[string]func(*pgMaintenanceRequest){
  "缺少密码":func(r *pgMaintenanceRequest){r.Password=""},
  "未确认在线维护":func(r *pgMaintenanceRequest){r.OnlineConfirmed=false},
  "未确认备份":func(r *pgMaintenanceRequest){r.Backup=false},
  "未确认磁盘余量":func(r *pgMaintenanceRequest){r.Space=false},
  "白名单外操作":func(r *pgMaintenanceRequest){r.Action="VACUUM FULL"},
  "来源指纹无效":func(r *pgMaintenanceRequest){r.SourceIdentity="abc"},
 }{
  bad:=req
  mutate(&bad)
  assert.False(t,bad.valid(false),name)
 }
}

func TestPGMaintenanceTargetFingerprint(t *testing.T){
 target:=pgMaintenanceTarget{Database:"fixture",DatabaseOID:"1",LogsOID:"2",Address:"127.0.0.1",PostmasterStarted:"1",Primary:true,RequestID:true,Version:150000,Port:5432}
 restarted:=target
 restarted.PostmasterStarted="2"
 assert.NotEqual(t,target,restarted,"同一维护连接上的复核包含 PG 启动代际")
 assert.Equal(t,target.fingerprint(),restarted.fingerprint(),"准入后 PG 在原地址正常重启仍视为同一库表")
 restarted.LogsOID="3"
 assert.NotEqual(t,target.fingerprint(),restarted.fingerprint(),"logs 表身份变化必须拦截")
}
