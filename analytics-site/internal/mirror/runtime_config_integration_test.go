package mirror

import(
 "context"
 "encoding/base64"
 "encoding/json"
 "bytes"
 "path/filepath"
 "strings"
 "testing"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/config"
)
func TestRuntimeConfigMigrationAndTransactionalApply(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
 dir:=t.TempDir()
 key:=base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{42},32))
 c,e:=readRuntimeConfig(dir,runtimeTestLookup(runtimeTestEnv(key)));if e!=nil{t.Fatal(e)}
 root:=t.TempDir()
 cfg:=config.Config{SyncIntervalSeconds:180,CorrectionSeconds:300,IOBytesPerSecond:4000000,DuckDBMemoryMB:128,Timezone:"Asia/Shanghai",Threads:1,DuckDBSpillMB:256}
 if e=durableJSON(filepath.Join(root,"settings.json"),cfg);e!=nil{t.Fatal(e)}
 if e=durableJSON(filepath.Join(root,"currency.json"),displayCurrency{Rate:7.2});e!=nil{t.Fatal(e)}
 if e=c.migrateLegacy(root);e!=nil{t.Fatal(e)}
 if c.active["ANALYTICS_SYNC_INTERVAL_SECONDS"]!="180"||c.active["ANALYTICS_CURRENCY_RATE"]!="7.2"||c.activeVersion!=1{t.Fatal("legacy migration failed")}
 restored:=t.TempDir()
 cfg.SyncIntervalSeconds=900
 if e=durableJSON(filepath.Join(restored,"settings.json"),cfg);e!=nil{t.Fatal(e)}
 if e=c.migrateLegacy(restored);e!=nil||c.active["ANALYTICS_SYNC_INTERVAL_SECONDS"]!="180"{t.Fatal("restored legacy settings replaced local config",e)}
 o,cfg,e:=validateRuntimeValues(c.active);if e!=nil{t.Fatal(e)};o.Runtime=c
 store,e:=NewStore(root,cfg.DuckDBMemoryMB,0);if e!=nil{t.Fatal(e)}
 s:=&Server{opt:o,store:store,syncer:NewSyncer(store,o.Source,cfg,o.HistoryDays),cache:&ResultCache{},jobs:NewQueryJobs(),rate:o.Currency.Rate}
 apply:=func(changes map[string]*string)error{return s.commitRuntime(ctx,runtimeEdit{ExpectedVersion:c.state.Current.Version,Changes:changes,Confirm:true})}
 interval,rate,ttl,auto,days,history:="240","7.3","900","0","90","86400"
 if e=apply(map[string]*string{"ANALYTICS_SYNC_INTERVAL_SECONDS":&interval,"ANALYTICS_CURRENCY_RATE":&rate,"ANALYTICS_ROLLING_CACHE_TTL_SECONDS":&ttl,"ANALYTICS_AUTO_WARM_ENABLED":&auto,"ANALYTICS_HISTORY_WARM_DAYS":&days,"ANALYTICS_HISTORY_CACHE_TTL_SECONDS":&history});e!=nil{t.Fatal(e)}
 if s.syncer.Config().SyncIntervalSeconds!=240||s.currency().Rate!=7.3||s.cache.Policy().RollingTTL!=900||s.cache.Policy().AutoWarm||s.cache.Policy().WarmDays!=90||s.cache.Policy().HistoryTTL!=86400||c.hasPending(){t.Fatal("hot settings not applied together")}
 prior:=c.state.Current.Version
 secret,newRate:="fixture-new-administrator-password","7.4"
 if e=apply(map[string]*string{"ANALYTICS_ADMIN_PASSWORD":&secret,"ANALYTICS_CURRENCY_RATE":&newRate});e!=nil{t.Fatal(e)}
 if !c.hasPending()||s.currency().Rate!=7.3||s.opt.AdminPassword==secret||c.activeVersion!=prior{t.Fatal("restart group partially applied")}
 raw,e:=json.Marshal(c.view());if e!=nil||strings.Contains(string(raw),secret)||strings.Contains(string(raw),s.opt.AdminPassword)||strings.Contains(string(raw),key){t.Fatal("secret leaked in configuration response")}
 diff,e:=json.Marshal(c.diff(c.active,c.effective(c.state.Current.Values)));if e!=nil||strings.Contains(string(diff),secret){t.Fatal("secret leaked in configuration diff")}
 if e=s.commitRuntime(ctx,runtimeEdit{ExpectedVersion:c.state.Current.Version,RestoreVersion:&prior,Confirm:true});e!=nil{t.Fatal(e)}
 if c.hasPending()||s.currency().Rate!=7.3{t.Fatal("rollback failed to cancel staged changes")}
 s.syncer.mu.Lock();s.syncer.status.Running=true;s.syncer.mu.Unlock()
 blockedVersion:=c.state.Current.Version
 if e=apply(map[string]*string{"ANALYTICS_CURRENCY_RATE":&newRate});e==nil||c.state.Current.Version!=blockedVersion{t.Fatal("active writer allowed config save")}
}
