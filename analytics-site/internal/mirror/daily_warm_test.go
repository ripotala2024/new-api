package mirror

import (
 "context"
 "testing"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

func TestManualDailyWarmAllCoveredAndIndependentSelection(t *testing.T){
 end:=time.Date(2026,11,30,12,0,0,0,tz).Unix()
 midnight:=todayStart(time.Unix(end,0))
 m:=Manifest{Manifest:snapshot.Manifest{ID:"restored"},CoverageStart:midnight-100*86400+1,DataAsOf:end}
 for _,test:=range []struct{overview,ranking bool;n int;shape string}{{true,false,99,overviewHistoryShape},{false,true,99,bundleWarmShape},{true,true,198,""},{false,false,0,""}}{
  targets:=dailyWarmTargets(m,test.overview,test.ranking)
  if len(targets)!=test.n{t.Fatalf("count=%d want=%d",len(targets),test.n)}
  for _,target:=range targets{if target.q.Start<m.CoverageStart||target.q.End>midnight||target.q.End-target.q.Start!=86400||test.shape!=""&&target.shape!=test.shape{t.Fatalf("invalid target %+v",target)}}
 }
 m.Bulk=&BulkCheckpoint{}
 if len(dailyWarmTargets(m,true,true))!=0{t.Fatal("unfinished import admitted")}
}
func TestDailyWarmControllerPauseResumeAndStaleID(t *testing.T){
 var c dailyWarmControl
 if !c.start("first",[]warmTarget{{},{},{}},5){t.Fatal("start refused")}
 if v:=c.view();v.Total!=8||v.Done!=5||v.Skipped!=5{t.Fatalf("incorrect initial progress %+v",v)}
 ctx,cancel:=context.WithCancel(context.Background());defer cancel()
 c.mu.Lock();c.cancel=cancel;c.status.State="running";c.mu.Unlock()
 if !c.action("first","pause")||ctx.Err()==nil||c.view().State!="paused"{t.Fatal("pause did not cancel only current work")}
 if c.start("second",nil,0)||c.action("stale","stop"){t.Fatal("active plan replaced")}
 if !c.action("first","resume")||c.view().State!="waiting"||c.view().Done!=5{t.Fatal("progress not retained")}
 if !c.action("first","stop")||c.view().State!="canceled"{t.Fatal("stop failed")}
 if !c.start("second",nil,8)||c.view().State!="success"||c.action("first","stop"){t.Fatal("all warm or stale ID handling failed")}
}
func TestRestoredPausedSnapshotAllowsWarmAndMaintenanceBlocks(t *testing.T){
 m:=Manifest{Manifest:snapshot.Manifest{ID:"restored"},CoverageStart:1700000000,DataAsOf:1700100000}
 store:=&Store{active:m}
 syncer:=&Syncer{Store:store,status:SyncStatus{Paused:true}}
 s:=&Server{store:store,syncer:syncer,cache:&ResultCache{},jobs:NewQueryJobs()}
 if !s.canAutoWarm(m){t.Fatal("paused restored snapshot must warm")}
 policy:=defaultRuntimeCachePolicy();policy.AutoWarm=false;s.cache.setPolicy(policy)
 if s.canAutoWarm(m)||s.warmBlockReason(m)!=""{t.Fatal("manual warm must be independent of auto switch")}
 syncer.status.Running=true
 if s.warmBlockReason(m)!="SYNC_BUSY"{t.Fatal("writer not protected")}
 syncer.status.Running=false;syncer.status.PGMaintenanceHold=true
 if s.warmBlockReason(m)!="SYNC_BUSY"{t.Fatal("PG maintenance not protected")}
}
func TestIndexedWarmFingerprintMatchesFullManifest(t *testing.T){
 start:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 m:=Manifest{Manifest:snapshot.Manifest{ID:"fixture",SchemaVersion:1,RuleVersion:RuleVersion,Timezone:"Asia/Shanghai",Files:[]snapshot.File{
 {Path:"immutable/"+newID(1)+"/common/2024-10-01/rows.parquet",Rows:1,SHA256:"fact"},
 {Path:"immutable/"+newID(1)+"/rank-state/2024-10-01/state-v2-a.parquet",Rows:1,SHA256:"rank"},
 {Path:"immutable/"+newID(1)+"/overview-state/2024-10-02/state.parquet",Rows:1,SHA256:"other"},
 }}}
 q:=Query{SnapshotID:m.ID,Category:"common",Start:start,End:start+86400}
 idx:=warmDayManifestIndex(m)
 for _,shape:=range []string{overviewHistoryShape,bundleWarmShape}{if indexedWarmQuery(m,warmTarget{q,shape},idx).SnapshotID!=adminCacheQuery(m,q,shape).SnapshotID{t.Fatalf("changed key for %s",shape)}}
}
func TestAutoWarmFailureBackoffAndVisibility(t *testing.T){
 var c dailyWarmControl
 c.autoResult("key","day",errWarmCacheWrite)
 if !c.autoCooling("key")||c.autoView().LastError!="REDIS_CACHE_WRITE_FAILED"{t.Fatal("missing failure cooldown")}
 c.autoResult("other","other-day",nil)
 if c.autoView().LastError!="REDIS_CACHE_WRITE_FAILED"{t.Fatal("unrelated success hid error")}
 c.autoResult("key","day",nil)
 if c.autoCooling("key"){t.Fatal("successful retry did not clear cooldown")}
}

func TestAutoWarmCoversEveryVisibleHotWindow(t *testing.T){
 end:=time.Date(2026,11,30,12,0,0,0,tz).Unix()
 m:=Manifest{Manifest:snapshot.Manifest{ID:"fixture",SchemaVersion:1,RuleVersion:RuleVersion,Timezone:"Asia/Shanghai"},CoverageStart:todayStart(time.Unix(end,0))-89*86400,DataAsOf:end}
 // Historical-day limit must not disable hotspot warming, even at zero.
 targets:=warmTargetsLimit(m,false,0)
 if len(targets)!=11{t.Fatalf("expected five windows x two shapes plus one recent rate, got %d",len(targets))}
 c:=&ResultCache{prefix:"test:"}
 keys:=map[string]bool{}
 for _,target:=range targets{keys[c.key(adminCacheQuery(m,target.q,target.shape),target.shape)]=true}
 for _,preset:=range []string{"today","yesterday","7d","30d","60d"}{
  q,e:=warmQuery(m,preset);if e!=nil{t.Fatal(e)}
  for _,shape:=range []string{overviewHistoryShape,bundleWarmShape}{
   if !keys[c.key(adminCacheQuery(m,q,shape),shape)]{t.Fatalf("missing automatic cache key for %s / %s",preset,shape)}
  }
 }
 if len(warmTargetsLimit(m,true,0))!=0{t.Fatal("zero days should still disable complete-day warm")}
}

func TestWarmCellOnlyShowsExactActiveUncachedKey(t *testing.T){
 var control dailyWarmControl
 ctx,cancel:=context.WithCancel(context.Background());defer cancel()
 cold,hot:=false,true
 stop:=control.beginActiveWarm(ctx,"30d-overview")
 r:=WarmState{Overview:&cold,Ranking:&cold}
 r.markWarming(control.activeWarmKey(),"30d-overview","30d-ranking")
 if !r.OverviewWarming||r.RankingWarming{t.Fatal("wrong warming shape")}
 r.markWarming(control.activeWarmKey(),"new-30d-overview","30d-ranking")
 if r.OverviewWarming||r.RankingWarming{t.Fatal("old snapshot mislabeled as current")}
 r.Overview=&hot
 r.markWarming(control.activeWarmKey(),"30d-overview","30d-ranking")
 if r.OverviewWarming{t.Fatal("valid cache must win over running marker")}
 r.Overview=&cold
 stop()
 r.markWarming(control.activeWarmKey(),"30d-overview","30d-ranking")
 if r.OverviewWarming||r.RankingWarming{t.Fatal("finished warm still active")}
 stopOld:=control.beginActiveWarm(ctx,"old")
 stopNew:=control.beginActiveWarm(ctx,"30d-ranking")
 stopOld()
 r.markWarming(control.activeWarmKey(),"30d-overview","30d-ranking")
 if r.OverviewWarming||!r.RankingWarming{t.Fatal("stale completion cleared the new target")}
 cancel()
 if control.activeWarmKey()!=""{t.Fatal("preempted warm still active")}
 stopNew()
 if control.activeWarmKey()!=""{t.Fatal("active key not cleared")}
}
