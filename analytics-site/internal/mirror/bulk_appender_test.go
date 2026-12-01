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
