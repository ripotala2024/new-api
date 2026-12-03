package mirror

import (
 "context"
 "database/sql"
 "errors"
 "fmt"
 "path/filepath"
 "reflect"
 "strings"
 "testing"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/config"
)

func TestSegmentRetryOnlyOnResourceFailure(t *testing.T){
 ctx:=context.Background()
 calls:=[][2]int{}
 err:=compareSegments(ctx,1,func(n,b int)error{
  calls=append(calls,[2]int{n,b})
  if n<4{return errors.New("Out of Memory Error: failed to pin block")}
  return nil
 })
 if err!=nil||!reflect.DeepEqual(calls,[][2]int{{1,0},{2,0},{4,0},{4,2},{2,1},{4,1},{4,3}}){t.Fatalf("%v %v",calls,err)}
 for _,want:=range []error{errParquetMismatch,errors.New("IO Error: No space left on device"),errors.New("Binder Error: missing column"),context.Canceled}{
  attempts:=0
  e:=compareSegments(ctx,1,func(int,int)error{attempts++;return want})
  if attempts!=1||!errors.Is(e,want){t.Fatalf("%d %v",attempts,e)}
 }
 attempts:=0
 e:=compareSegments(ctx,maxValidationSegments,func(int,int)error{attempts++;return errors.New("Out of Memory Error")})
 if attempts!=1||e==nil{t.Fatal("unbounded retry")}
}
func TestExactParquetReadbackDetectsNullAndDuplicateMismatch(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 s,e:=NewStore(t.TempDir(),400,1700000000);if e!=nil{t.Fatal(e)}
 e=s.Read(ctx,func(db *sql.DB)error{
  if _,e:=db.ExecContext(ctx,"CREATE TEMP TABLE fixture AS SELECT 'x' AS site,i%97 AS source_id, CASE WHEN i%2=0 THEN NULL ELSE i END AS v FROM range(18000) t(i)");e!=nil{return e}
  path:=filepath.Join(s.Root,"verify.parquet")
  if _,e:=db.ExecContext(ctx,"COPY fixture TO "+quote(path)+" (FORMAT PARQUET)");e!=nil{return e}
  if e:=verifyParquet(ctx,db,"fixture",path,"site,source_id,v","site,source_id",18000);e!=nil{return e}
  if _,e:=db.ExecContext(ctx,"UPDATE fixture SET v=-1 WHERE v=3");e!=nil{return e}
  if e:=verifyParquet(ctx,db,"fixture",path,"site,source_id,v","site,source_id",18000);!errors.Is(e,errParquetMismatch){return fmt.Errorf("field mismatch not detected: %v",e)}
  if _,e:=db.ExecContext(ctx,"UPDATE fixture SET v=3 WHERE v=-1");e!=nil{return e}
  if _,e:=db.ExecContext(ctx,"UPDATE fixture SET source_id=98 WHERE v=5");e!=nil{return e}
  if e:=verifyParquet(ctx,db,"fixture",path,"site,source_id,v","site,source_id",18000);!errors.Is(e,errParquetMismatch){return fmt.Errorf("identity mismatch not detected: %v",e)}
  return nil
 });if e!=nil{t.Fatal(e)}
}
func TestBulkCheckpointResumeAfterRestart(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 from:=time.Date(2024,10,1,0,0,0,0,tz).Unix();to:=from+86400
 s,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 syncer:=NewSyncer(s,Source{},config.Config{},30)
 f:=&bulkFixture{rows:map[string][]bulkTestRow{
  "common":{fixtureRow(t,"common",from,1),fixtureRow(t,"common",from,2),fixtureRow(t,"common",from+1,3)},
  "drawing":{fixtureRow(t,"drawing",from+1,1)},
 }}
 f.onPull=func(kind,mode string,cursor Cursor,cutoff int64,limit int)error{
  if kind=="common"&&cursor.ID==2{return errors.New("synthetic failure")}
  return nil
 }
 n,e:=syncer.bulkImport(ctx,f,from,to,2)
 if e==nil||n!=2{t.Fatalf("%d %v",n,e)}
 m:=s.Current();cp:=m.Bulk
 if !validBulkCheckpoint(cp)||cp.Rows!=2||cp.Cursor.ID!=2||m.DataAsOf!=0||len(missingRankDays(m,from,to))!=1{t.Fatalf("%+v %+v",cp,m)}
 restarted,e:=NewStore(s.Root,400,from);if e!=nil{t.Fatal(e)}
 resumed:=NewSyncer(restarted,Source{},config.Config{},30)
 if st:=resumed.Status();!st.Paused||st.Bulk.State!="interrupted"||st.Checkpoint.ID!=cp.ID{t.Fatalf("%+v",st)}
 pulls:=0
 f.onPull=func(kind,mode string,cursor Cursor,cutoff int64,limit int)error{
  if kind=="common"{pulls++;if cursor.ID!=2{return errors.New("resumed from wrong cursor")}}
  return nil
 }
 b:=EngineBudget{MemoryMB:384,Threads:1,SpillMB:512}
 if _,e=resumed.startBulkImport(ctx,f,from,to,2,nil,bulkRunOptions{ResumeID:"stale",Budget:&b});!errors.Is(e,errBulkCheckpoint){t.Fatalf("stale resume: %v",e)}
 if _,e=resumed.startBulkImport(ctx,f,from,to,2,nil,bulkRunOptions{ResumeID:cp.ID,Budget:&b});e!=nil{t.Fatal(e)}
 if e=resumed.WaitBulk(ctx);e!=nil{t.Fatal(e)}
 st:=resumed.Status()
 if st.Bulk.State!="success"||st.Bulk.Rows!=4||st.Bulk.Pages!=3||st.Checkpoint!=nil||pulls!=1{t.Fatalf("%+v pulls=%d",st,pulls)}
 m=restarted.Current();if m.Bulk!=nil||m.DataAsOf!=to||len(missingRankDays(m,from,to))!=0{t.Fatalf("%+v",m)}
 if restarted.Budget().MemoryMB!=400||restarted.Budget().SpillMB!=256{t.Fatal("maintenance modified normal budget")}
}
func TestRankShardsPreserveCrossShardRequests(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 start:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 s,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 rows:=[]Row{}
 for i:=1;i<=16;i++{
  typ:=5;if i%2==0{typ=2}
  r:=Row{ID:int64(i),CreatedAt:start+int64(i),Type:typ,RequestID:"same-request",UserID:1,Username:"fixture",ChannelID:int64(i%3+1),ModelName:"m",Quota:3}
  if e=r.Normalize("common","local",false);e!=nil{t.Fatal(e)};rows=append(rows,r)
 }
 m,e:=s.Apply(ctx,map[string][]Row{"common":rows},nil,start+86400,nil);if e!=nil{t.Fatal(e)}
 q:=Query{Category:"common",Start:start,End:start+86400}
 want,e:=s.RankingBundle(ctx,m,q,50);if e!=nil{t.Fatal(e)}
 m.ID=newID(m.Sequence+1)
 if e=s.Read(ctx,func(db *sql.DB)error{return s.buildDayStateParts(ctx,db,&m,day(start),4)});e!=nil{t.Fatal(e)}
 count:=0;for _,f:=range m.Files{k,_,_:=pathKindDay(f.Path);if k=="rank-state"{count++}}
 if count!=4{t.Fatal(count)}
 got,e:=s.RankingBundle(ctx,m,q,50);if e!=nil||!reflect.DeepEqual(want,got){t.Fatalf("want %+v got %+v err %v",want,got,e)}
}
func TestMaintenanceBudgetSafety(t *testing.T){
 r:=ResourceSample{MemoryMax:"1073741824",CPU:"100000 100000"}
 if e:=validateEngineBudget(EngineBudget{512,1,8192},r);e!=nil{t.Fatal(e)}
 for _,b:=range []EngineBudget{{1024,1,8192},{512,2,8192},{512,1,65537}}{if e:=validateEngineBudget(b,r);!errors.Is(e,errEngineBudget){t.Fatalf("unsafe accepted: %+v %v",b,e)}}
 if e:=validateEngineBudget(EngineBudget{2048,2,8192},ResourceSample{MemoryMax:"4294967296",CPU:"400000 100000"});e!=nil{t.Fatal(e)}
 if e:=validateEngineBudget(EngineBudget{1024,1,8192},ResourceSample{});!errors.Is(e,errEngineBudget){t.Fatal(e)}
 if !strings.Contains(errSpillSpace.Error(),"disk"){t.Fatal(errSpillSpace)}
}
