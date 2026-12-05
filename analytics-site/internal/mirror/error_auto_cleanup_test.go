package mirror

import (
 "context"
 "strings"
 "testing"
 "time"
 "github.com/stretchr/testify/require"
)

func testErrorAutoRule(t *testing.T)errorAutoRule{
 t.Helper()
 source,e:=(Source{DSN:"postgres://unused:unused@127.0.0.1:1/fixture?sslmode=disable",LocalSite:"local"}).Identity()
 require.NoError(t,e)
 fp:="status_code=503, No available providers"
 now:=time.Now().Unix()
 return errorAutoRule{ID:errorAutoRuleID(source,fp),Source:source,Fingerprint:fp,Enabled:true,EnabledBy:"standalone_admin",IntervalMinutes:10,Floor:now-7200,Cursor:now-3600,Created:now-7200,Updated:now-3600,NextRun:now}
}

func TestErrorAutoWatermarkAndFailurePolicy(t *testing.T){
 r:=testErrorAutoRule(t)
 now:=time.Now().Unix()
 require.True(t,validErrorAutoRule(r))
 require.False(t,validErrorAutoInterval(4))
 require.True(t,validErrorAutoInterval(10))
 require.False(t,validErrorAutoInterval(1441))
 unsafe:=r;unsafe.Fingerprint="[REDACTED]";unsafe.ID=errorAutoRuleID(unsafe.Source,unsafe.Fingerprint)
 require.False(t,validErrorAutoRule(unsafe))
 m:=Manifest{CoverageStart:r.Floor,DataAsOf:now};m.ID="fixture"
 start,end,reason:=errorAutoWindow(r,m,now)
 require.Empty(t,reason)
 require.Equal(t,r.Cursor-errorAutoOverlap,start)
 require.Equal(t,now-errorAutoGrace,end)
 m.CoverageStart=r.Cursor+1
 _,_,reason=errorAutoWindow(r,m,now)
 require.Equal(t,"ERROR_AUTO_COVERAGE_CHANGED",reason)
 m.CoverageStart=r.Floor;m.DataAsOf=r.Cursor
 _,_,reason=errorAutoWindow(r,m,now)
 require.Equal(t,"ERROR_AUTO_SYNC_WAIT",reason)
 g:=&errorGovernance{dir:t.TempDir(),autoRules:[]errorAutoRule{r}}
 rec:=errorCleanupRecord{RuleID:r.ID,State:"partial",End:r.Cursor+100,Deleted:3,Skipped:1}
 g.finishAutoRuleLocked(context.Background(),rec)
 require.Equal(t,r.Cursor,g.autoRules[0].Cursor)
 require.True(t,g.autoRules[0].Enabled)
 require.Equal(t,1,g.autoRules[0].ConsecutiveFailures)
 rec.State="success";rec.Skipped=0
 g.finishAutoRuleLocked(context.Background(),rec)
 require.Equal(t,rec.End,g.autoRules[0].Cursor)
 require.Zero(t,g.autoRules[0].ConsecutiveFailures)
 rec.State="failed"
 for i:=0;i<errorAutoFailureLimit;i++{g.finishAutoRuleLocked(context.Background(),rec)}
 require.False(t,g.autoRules[0].Enabled)
 require.Zero(t,g.autoRules[0].NextRun)
}

func TestErrorAutoRulesPersistAndInterruptedRunFailsClosed(t *testing.T){
 r:=testErrorAutoRule(t)
 dir:=t.TempDir()
 g:=&errorGovernance{dir:dir,autoRules:[]errorAutoRule{r}}
 require.NoError(t,g.persistAutoRulesLocked())
 loaded:=&errorGovernance{dir:dir};loaded.loadAutoRules()
 require.False(t,loaded.autoRulesBroken)
 require.Equal(t,r,loaded.autoRules[0])
 require.Equal(t,0,loaded.autoRuleDue(r.NextRun))
 loaded.autoRules[0].LastState="running"
 require.NoError(t,loaded.persistAutoRulesLocked())
 restarted:=&errorGovernance{dir:dir};restarted.loadAutoRules()
 require.False(t,restarted.autoRulesBroken)
 require.False(t,restarted.autoRules[0].Enabled)
 require.Equal(t,"ERROR_AUTO_RESTART_REVIEW",restarted.autoRules[0].LastReason)
 require.Equal(t,-1,restarted.autoRuleDue(time.Now().Unix()+86400))
 for i:=0;i<errorCleanupManualRetention;i++{restarted.prependCleanupRecord(errorCleanupRecord{ID:strings.Repeat("a",32)})}
 for i:=0;i<errorCleanupAutoRetention+10;i++{restarted.prependCleanupRecord(errorCleanupRecord{RuleID:r.ID})}
 require.Len(t,restarted.records,errorCleanupManualRetention+errorCleanupAutoRetention)
}

func TestErrorAutoCollectsOnlyLocalExactFingerprintWithoutPG(t *testing.T){
 r:=testErrorAutoRule(t)
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 store,e:=NewStore(t.TempDir(),400,r.Floor);require.NoError(t,e)
 stamp:=r.Cursor+1
 rows:=[]Row{
  {ID:1,CreatedAt:stamp,Type:5,Content:r.Fingerprint+" (cch_session_id: sess_one)"},
  {ID:2,CreatedAt:stamp,Type:5,Content:r.Fingerprint+" (cch_session_id: sess_two)"},
  {ID:3,CreatedAt:stamp,Type:2,Content:r.Fingerprint},
  {ID:4,CreatedAt:stamp,Type:5,Content:"status_code=503, Different error"},
  {ID:5,CreatedAt:stamp-1000,Type:5,Content:r.Fingerprint},
  {ID:6,CreatedAt:stamp,Type:5,Content:r.Fingerprint},
 }
 for i:=range rows{require.NoError(t,rows[i].Normalize("common","local",false))}
 rows[5].Detail="{}";rows[5].RowHash=strings.Repeat("a",64)
 m,e:=store.Apply(ctx,map[string][]Row{"common":rows},nil,stamp+60,nil);require.NoError(t,e)
 s:=&Server{store:store,errLogs:&errorGovernance{dir:t.TempDir()}}
 keys,e:=s.collectErrorAutoKeys(ctx,r,m,r.Cursor,stamp+60)
 require.NoError(t,e)
 require.ElementsMatch(t,[]errorLocalKey{{1,stamp},{2,stamp}},keys)
}
