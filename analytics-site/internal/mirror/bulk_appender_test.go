package mirror

import(
 "context"
 "testing"
 "strings"
 "time"
)

func TestHistoricalAppenderMatchesSQLIncludingNulls(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
 store,e:=NewStore(t.TempDir(),256,0);if e!=nil{t.Fatal(e)}
 db,e:=store.dbBudget(ctx,EngineBudget{MemoryMB:256,Threads:1,SpillMB:8192});if e!=nil{t.Fatal(e)};defer db.Close()
 if _,e=db.ExecContext(ctx,"CREATE TEMP TABLE incoming ("+schema+"); CREATE TEMP TABLE reference ("+schema+")");e!=nil{t.Fatal(e)}
 from:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 a:=fixtureRow(t,"common",from,1).row;b:=fixtureRow(t,"common",from+1,2).row
 duration:=1.25;frt:=0.0;stream:=false;status:=200
 b.UseTime=&duration;b.FrtMS=&frt;b.StreamError=&stream;b.StatusCode=&status
 rows:=[]Row{a,b}
 if e=appendHistoricalRows(ctx,db,rows,123);e!=nil{t.Fatal(e)}
 for _,r:=range rows{if _,e=db.ExecContext(ctx,"INSERT INTO reference VALUES ("+strings.TrimSuffix(strings.Repeat("?,",38),",")+")",rowArgs(r,123)...);e!=nil{t.Fatal(e)}}
 for _,q:=range []string{"SELECT count(*) FROM (SELECT * FROM incoming EXCEPT ALL SELECT * FROM reference)","SELECT count(*) FROM (SELECT * FROM reference EXCEPT ALL SELECT * FROM incoming)"}{
  var n int;if e=db.QueryRowContext(ctx,q).Scan(&n);e!=nil||n!=0{t.Fatalf("appender parity %d %v",n,e)}
 }
}

func TestBulkTimingSummary(t *testing.T){
 samples:=make([]bulkPageTiming,20)
 for i:=range samples{samples[i].StageMS=int64(i+1);samples[i].SourcePaceMS=10;samples[i].GateWaitMS=2;samples[i].finalize(time.Duration(i+18)*time.Millisecond)}
 summary:=summarizeBulkTimings(samples)
 if summary.Count!=20||summary.Mean.StageMS!=10||summary.P95.StageMS!=19||summary.P95.SourcePaceMS!=10||summary.Mean.OtherMS!=5{t.Fatalf("bad summary %+v",summary)}
 if summarizeBulkTimings(nil)!=nil{t.Fatal("empty samples invented measurements")}
}
func BenchmarkBulkStage(b *testing.B){
 ctx:=context.Background()
 rows:=make([]Row,1880)
 for i:=range rows{
  id:=int64(i+1)
  rows[i]=Row{ID:id,SourceID:id,Site:"fixture",CreatedAt:1730000000+id,Type:2,Username:"fixture",ModelName:"fixture-model",Detail:strings.Repeat("x",1900)}
 }
 for _,native:=range []bool{false,true}{
  name:="prepared-insert";if native{name="native-appender"}
  b.Run(name,func(b *testing.B){
   store,e:=NewStore(b.TempDir(),400,0);if e!=nil{b.Fatal(e)}
   db,e:=store.dbBudget(ctx,EngineBudget{MemoryMB:400,Threads:1,SpillMB:8192});if e!=nil{b.Fatal(e)};defer db.Close()
   b.ReportAllocs();b.ResetTimer()
   for i:=0;i<b.N;i++{
    if _,e=db.ExecContext(ctx,"CREATE OR REPLACE TEMP TABLE incoming ("+schema+")");e!=nil{b.Fatal(e)}
    if native{if e=appendHistoricalRows(ctx,db,rows,123);e!=nil{b.Fatal(e)}}else{
     tx,e:=db.BeginTx(ctx,nil);if e!=nil{b.Fatal(e)}
     stmt,e:=tx.PrepareContext(ctx,"INSERT INTO incoming VALUES ("+strings.TrimSuffix(strings.Repeat("?,",38),",")+")");if e!=nil{tx.Rollback();b.Fatal(e)}
     for _,r:=range rows{if _,e=stmt.ExecContext(ctx,rowArgs(r,123)...);e!=nil{stmt.Close();tx.Rollback();b.Fatal(e)}}
     stmt.Close();if e=tx.Commit();e!=nil{b.Fatal(e)}
    }
   }
   b.StopTimer()
   var count int;if e=db.QueryRowContext(ctx,"SELECT count(*) FROM incoming").Scan(&count);e!=nil||count!=len(rows){b.Fatalf("rows=%d err=%v",count,e)}
  })
 }
}
