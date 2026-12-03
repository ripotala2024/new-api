package mirror

import (
 "context"
 "errors"
 "testing"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/config"
)
func TestSourceBatchByteBudget(t *testing.T){
 ctx:=context.Background()
 if sourceBatchBytes(ctx)!=MaxBatchBytes||bulkSourceBatchMB(0)!=4{t.Fatal("legacy cap changed")}
 if sourceBatchBytes(context.WithValue(ctx,sourceBatchMBKey{},32))!=32000000{t.Fatal("explicit cap ignored")}
 if sourceBatchBytes(context.WithValue(ctx,sourceBatchMBKey{},128))!=MaxBatchBytes{t.Fatal("invalid cap accepted")}
 if !sourceBatchBudgetAllowed(32,EngineBudget{MemoryMB:400})||sourceBatchBudgetAllowed(64,EngineBudget{MemoryMB:400})||!sourceBatchBudgetAllowed(64,EngineBudget{MemoryMB:512}){t.Fatal("memory admission incorrect")}
 if sourcePageExceedsBytes(3000000,1000000,4000000)||!sourcePageExceedsBytes(3000000,1000001,4000000){t.Fatal("byte boundary incorrect")}
}
type sourceBatchFixture struct{*bulkFixture;want int;t *testing.T}
func(f sourceBatchFixture) Pull(ctx context.Context,kind,mode string,after Cursor,cutoff int64,limit int)(Page,error){
 f.t.Helper();if sourceBatchBytes(ctx)!=f.want{f.t.Fatalf("source bytes %d want %d",sourceBatchBytes(ctx),f.want)}
 return f.bulkFixture.Pull(ctx,kind,mode,after,cutoff,limit)
}
func TestHistoricalSourceBatchBudgetResume(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 from:=time.Date(2024,10,1,0,0,0,0,tz).Unix();to:=from+86400
 store,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 s:=NewSyncer(store,Source{},config.Config{},30);s.Pause(true)
 f:=&bulkFixture{rows:map[string][]bulkTestRow{"common":{fixtureRow(t,"common",from,1),fixtureRow(t,"common",from,2),fixtureRow(t,"common",from,3)}}}
 f.onPull=func(kind,mode string,after Cursor,upper int64,limit int)error{
  if kind=="common"&&after.ID==1{return errors.New("stop after first committed batch")};return nil
 }
 b:=EngineBudget{MemoryMB:256,Threads:1,SpillMB:8192}
 n,e:=s.bulkImport(ctx,sourceBatchFixture{f,MaxBatchBytes,t},from,to,1,bulkRunOptions{Budget:&b})
 if e==nil||n!=1{t.Fatalf("initial %d %v",n,e)}
 cp:=store.Current().Bulk
 if cp==nil||cp.Cursor.ID!=1||cp.SourceBatchMB!=4{t.Fatalf("checkpoint %+v",cp)}
 before:=store.Current().ID
 small:=EngineBudget{MemoryMB:128,Threads:1,SpillMB:8192}
 if _,_,e=s.reserveBulkState(ctx,from,to,1,true,bulkRunOptions{Budget:&small,ResumeID:cp.ID,SourceBatchMB:64});!errors.Is(e,errBulkSourceBatchBudget){t.Fatalf("unsafe byte cap accepted: %v",e)}
 if store.Current().ID!=before||s.Status().Running{t.Fatal("rejected budget altered writer")}
 f.onPull=func(kind,mode string,after Cursor,upper int64,limit int)error{
  if kind=="common"&&after.ID<1{t.Fatal("resume rescanned committed prefix")};return nil
 }
 n,e=s.bulkImport(ctx,sourceBatchFixture{f,32000000,t},from,to,2,bulkRunOptions{Budget:&b,ResumeID:cp.ID,SourceBatchMB:32})
 if e!=nil||n!=3||store.Current().Bulk!=nil{t.Fatalf("resume %d %v",n,e)}
 if st:=s.Status().Bulk;st.SourceBatchMB!=32||st.Pages!=2{t.Fatalf("telemetry %+v",st)}
}
