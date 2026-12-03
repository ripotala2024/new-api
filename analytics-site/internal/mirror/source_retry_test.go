package mirror

import (
 "context"
 "errors"
 "strings"
 "testing"
 "time"

 "github.com/jackc/pgx/v5"
 "github.com/jackc/pgx/v5/pgconn"
 "github.com/QuantumNous/new-api/analytics-site/internal/config"
)
func TestSourceReadFailureClassification(t *testing.T){
 ctx:=context.Background()
 cases:=[]struct{err error;want error;retry bool}{
  {&pgconn.PgError{Code:"57014",Message:"canceling statement due to statement timeout",Detail:"secret-row"},errSourceStatementTimeout,true},
  {&pgconn.PgError{Code:"57014",Message:"canceling statement due to user request"},errSourceQueryCanceled,false},
  {&pgconn.PgError{Code:"55P03",Message:"canceling statement due to lock timeout"},errSourceLockTimeout,true},
  {context.DeadlineExceeded,errSourceReadDeadline,true},
  {pgx.ErrTxCommitRollback,errSourceReadRollback,true},
  {&pgconn.PgError{Code:"42703",Message:"secret-column"},nil,false},
 }
 for _,c:=range cases{
  got:=sourceReadFailure(ctx,"source read",c.err)
  if c.want!=nil&&!errors.Is(got,c.want)||retryableSourceRead(got)!=c.retry{t.Fatalf("classification: %v -> %v",c.err,got)}
  if strings.Contains(got.Error(),"secret"){t.Fatal("raw PG error leaked")}
 }
 canceled,cancel:=context.WithCancel(ctx);cancel()
 if e:=sourceReadFailure(canceled,"source read",cases[0].err);!errors.Is(e,context.Canceled)||retryableSourceRead(e){t.Fatal("operator cancellation retried")}
 if sourceTimeoutSeconds(ctx)!=5||bulkSourceTimeout(0)!=60||sourceTimeoutSeconds(context.WithValue(ctx,sourceTimeoutKey{},120))!=120||validBulkSourceTimeout(121){t.Fatal("timeout isolation or bounds")}
}
type timeoutFixture struct{
 *bulkFixture
 timeout int
 t *testing.T
}
func(f timeoutFixture) Pull(ctx context.Context,kind,mode string,after Cursor,cutoff int64,limit int)(Page,error){
 f.t.Helper()
 if sourceTimeoutSeconds(ctx)!=f.timeout{f.t.Fatalf("source timeout %d want %d",sourceTimeoutSeconds(ctx),f.timeout)}
 return f.bulkFixture.Pull(ctx,kind,mode,after,cutoff,limit)
}
func TestBulkSourceRetryPreservesCommittedCursorOnResume(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 from:=time.Date(2024,10,1,0,0,0,0,tz).Unix();to:=from+86400
 store,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 syncer:=NewSyncer(store,Source{},config.Config{},30);syncer.Pause(true)
 f:=&bulkFixture{rows:map[string][]bulkTestRow{"common":{fixtureRow(t,"common",from,1),fixtureRow(t,"common",from,2),fixtureRow(t,"common",from,3),fixtureRow(t,"common",from,4),fixtureRow(t,"common",from,5)}}}
 // First attempt simulates the already committed October prefix.
 f.onPull=func(kind,mode string,after Cursor,upper int64,limit int)error{
  if kind=="common"&&after.ID==2{return errors.New("nonretryable fixture failure")}
  return nil
 }
 n,e:=syncer.bulkImport(ctx,timeoutFixture{f,60,t},from,to,2)
 if e==nil||n!=2{t.Fatalf("initial import rows=%d err=%v",n,e)}
 cp:=store.Current().Bulk
 if cp==nil||cp.Rows!=2||cp.Pages!=1||cp.Cursor.ID!=2{t.Fatalf("checkpoint %+v",cp)}
 failedID:=store.Current().ID
 tries:=0
 f.onPull=func(kind,mode string,after Cursor,upper int64,limit int)error{
  if kind!="common"{return nil}
  if after.ID<2{t.Fatal("resume rescanned committed prefix")}
  if after.ID==2{
   tries++
   if store.Current().ID!=failedID{t.Fatal("failed PG read changed snapshot")}
   if tries==1{if limit!=4{t.Fatal("wrong initial batch")};return errSourceStatementTimeout}
   if tries==2{if limit!=2{t.Fatal("retry did not halve batch")};return nil}
   t.Fatal("unexpected repeated cursor")
  }
  return nil
 }
 n,e=syncer.bulkImport(ctx,timeoutFixture{f,90,t},from,to,4,bulkRunOptions{ResumeID:cp.ID,SourceTimeoutSeconds:90})
 if e!=nil||n!=5||tries!=2{t.Fatalf("resume rows=%d tries=%d err=%v",n,tries,e)}
 st:=syncer.Status().Bulk
 if st.SourceRetries!=1||st.Retries!=0||st.EffectiveBatch!=2||st.SourceTimeoutSeconds!=90||st.Pages!=3{t.Fatalf("wrong telemetry %+v",st)}
 m:=store.Current()
 count,e:=store.CountLogs(ctx,m,Query{Category:"common",Start:from,End:to})
 if e!=nil||count!=5||m.Bulk!=nil{t.Fatalf("logical count=%d err=%v",count,e)}
}
func TestBulkSourceRetryCancellationPreservesCheckpoint(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 from:=time.Date(2024,10,1,0,0,0,0,tz).Unix();to:=from+86400
 store,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 s:=NewSyncer(store,Source{},config.Config{},30)
 f:=&bulkFixture{rows:map[string][]bulkTestRow{"common":{fixtureRow(t,"common",from,1),fixtureRow(t,"common",from,2)}}}
 calls:=0
 f.onPull=func(kind,mode string,after Cursor,upper int64,limit int)error{
  calls++
  if after.ID==1{cancel();return errSourceStatementTimeout}
  return nil
 }
 n,e:=s.bulkImport(ctx,f,from,to,1)
 if !errors.Is(e,context.Canceled)||n!=1||calls!=2||store.Current().Bulk==nil||store.Current().Bulk.Rows!=1{t.Fatalf("canceled rows=%d calls=%d err=%v",n,calls,e)}
 if s.Status().Bulk.SourceRetries!=0{t.Fatal("cancellation retried")}
}
