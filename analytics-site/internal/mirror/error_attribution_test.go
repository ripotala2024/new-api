package mirror

import (
 "context"
 "strings"
 "testing"
 "time"

 "github.com/stretchr/testify/require"
)

func TestErrorAttributionOverviewAndAlertWindows(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 end:=time.Now().Unix()/60*60-60
 start:=end-1200
 store,e:=NewStore(t.TempDir(),400,start);require.NoError(t,e)
 const fp="status_code=503, No available providers"
 code429:=429
 rows:=[]Row{
  {ID:1,CreatedAt:end-900,Type:5,Content:fp+" (cch_session_id: sess_old)"},
  {ID:2,CreatedAt:end-300,Type:5,Content:fp+" (cch_session_id: sess_a)"},
  {ID:3,CreatedAt:end-240,Type:5,Content:fp+" (cch_session_id: sess_b)"},
  {ID:4,CreatedAt:end-180,Type:5,Content:"status_code=503, Different failure"},
  {ID:5,CreatedAt:end-120,Type:5,StatusCode:&code429,Content:"rate limited"},
  {ID:6,CreatedAt:end-60,Type:5,Content:"unclassified"},
  {ID:7,CreatedAt:end-120,Type:2,Content:fp},
 }
 for i:=range rows{require.NoError(t,rows[i].Normalize("common","local",false))}
 m,e:=store.Apply(ctx,map[string][]Row{"common":rows},nil,end,nil);require.NoError(t,e)
 out,e:=store.errorAttributionOverview(ctx,m,start,end,nil);require.NoError(t,e)
 require.EqualValues(t,6,out.Total);require.EqualValues(t,1,out.Unknown)
 counts:=map[string]int64{};var bucketSum int64
 for _,g:=range out.Distribution{counts[g.Code]=g.Count}
 for _,g:=range out.Buckets{bucketSum+=g.Count}
 require.Equal(t,map[string]int64{"503":4,"429":1,"unknown":1},counts)
 require.EqualValues(t,out.Total,bucketSum)
 rules:=[]errorAlertRule{{TargetKind:"status",Target:"503",WindowMinutes:10},{TargetKind:"fingerprint",Target:fp,WindowMinutes:10}}
 values,e:=store.scanErrorAlertCounts(ctx,m,rules,end);require.NoError(t,e)
 require.Equal(t,[]errorAlertCounts{{Current:3,Previous:1},{Current:2,Previous:1}},values)
}

func TestErrorAttributionAlertCooldownAndRecovery(t *testing.T){
 r:=errorAlertRule{ID:strings.Repeat("1",32),TargetKind:"status",Target:"503",Mode:"increase",WindowMinutes:10,Threshold:100,CooldownMinutes:30,Enabled:true,NotifyRecovery:true,Revision:1}
 require.True(t,validErrorAlertRule(r))
 a:=newErrorAlertService(t.TempDir(),strings.Repeat("a",64))
 a.ledger.Rules=[]errorAlertRule{r}
 require.True(t,a.applyEvaluationLocked(r,errorAlertCounts{Current:200,Previous:50},1000,1000))
 require.Len(t,a.ledger.Events,1);require.Equal(t,"trigger",a.ledger.Events[0].Kind)
 require.True(t,a.applyEvaluationLocked(r,errorAlertCounts{Current:300,Previous:50},1060,1060))
 require.Len(t,a.ledger.Events,1)
 require.True(t,a.applyEvaluationLocked(r,errorAlertCounts{Current:60,Previous:50},1120,1120))
 require.Len(t,a.ledger.Events,2);require.Equal(t,"recovery",a.ledger.Events[1].Kind)
 require.True(t,a.applyEvaluationLocked(r,errorAlertCounts{Current:60,Previous:50},1120,1120))
 require.Len(t,a.ledger.Events,2)
 require.NoError(t,a.persistLocked())
 restored:=newErrorAlertService(t.TempDir(),strings.Repeat("a",64))
 require.False(t,restored.broken)
 require.False(t,validErrorAlertTarget("status","503 OR 1=1"))
}
