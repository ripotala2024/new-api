package mirror

import (
 "context"
 "encoding/json"
 "math"
 "testing"
 "time"
)

func TestUsageLogSummaryExactFilteredRevisions(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 start:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 s,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 rows:=[]Row{
  {ID:1,CreatedAt:start+1,Type:2,Username:"alice",RequestID:"retry",Quota:100000},
  {ID:2,CreatedAt:start+2,Type:5,Username:"alice",RequestID:"retry",Quota:999000},
  {ID:3,CreatedAt:start+86401,Type:2,Username:"alice",Quota:200000},
  {ID:4,CreatedAt:start+86402,Type:6,Username:"alice",Quota:50000},
  {ID:5,CreatedAt:start+86403,Type:1,Username:"alice",Quota:900000},
  {ID:6,CreatedAt:start+86404,Type:2,Username:"bob",Quota:700000},
 }
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=s.Apply(ctx,map[string][]Row{"common":rows},nil,start+2*86400,nil);if e!=nil{t.Fatal(e)}
 q:=Query{SnapshotID:m.ID,Category:"common",Start:start,End:start+2*86400,Filters:map[string]string{"username":"alice"}}
 assertSummary:=func(m Manifest,q Query,want logQuerySummary){
  t.Helper()
  got,e:=s.summarizeLogsWithDays(ctx,m,q,true,nil);if e!=nil||got!=want{t.Fatalf("got=%+v want=%+v err=%v",got,want,e)}
  count,e:=s.CountLogs(ctx,m,q);if e!=nil||count!=want.Total{t.Fatalf("count parity: %d %v",count,e)}
 }
 assertSummary(m,q,logQuerySummary{Total:5,ConsumeQuota:300000})
 onlyErrors:=q;onlyErrors.Filters=map[string]string{"username":"alice","type":"5"}
 assertSummary(m,onlyErrors,logQuerySummary{Total:1})
 empty:=q;empty.Filters=map[string]string{"username":"nobody"}
 assertSummary(m,empty,logQuerySummary{})
 // A corrected event replaces its old physical revision, never adds its fee.
 changed:=rows[2];changed.Quota=350000
 if e=changed.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 next,e:=s.Apply(ctx,map[string][]Row{"common":{changed}},nil,m.DataAsOf+1,nil);if e!=nil{t.Fatal(e)}
 nextQ:=q;nextQ.SnapshotID=next.ID
 assertSummary(next,nextQ,logQuerySummary{Total:5,ConsumeQuota:450000})
 assertSummary(m,q,logQuerySummary{Total:5,ConsumeQuota:300000})
}
func TestUsageLogSummaryIntegerWireAndOverflow(t *testing.T){
 v:=logQuerySummary{Total:1,ConsumeQuota:9007199254740993}
 raw,e:=json.Marshal(v);if e!=nil||string(raw)!=`{"total":1,"consume_quota":"9007199254740993"}`{t.Fatalf("%s %v",raw,e)}
 if _,e=addLogSummary(logQuerySummary{ConsumeQuota:math.MaxInt64},logQuerySummary{ConsumeQuota:1});e==nil{t.Fatal("sum overflow accepted")}
 if _,e=addLogSummary(logQuerySummary{ConsumeQuota:math.MinInt64},logQuerySummary{ConsumeQuota:-1});e==nil{t.Fatal("sum underflow accepted")}
}
