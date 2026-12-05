package mirror

import (
 "archive/zip"
 "context"
 "encoding/json"
 "errors"
 "io"
 "os"
 "path/filepath"
 "testing"
 "time"

 "github.com/stretchr/testify/require"
)

func newBillResumeFixture(t *testing.T)(*Store,Manifest,AnalyticsBillScope,time.Time,time.Time){
 t.Helper()
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 start:=time.Date(2025,1,1,0,0,0,0,tz)
 end:=start.AddDate(0,0,3)
 store,e:=NewStore(t.TempDir(),128,start.Unix());require.NoError(t,e)
 rows:=[]Row{
  {ID:1,Type:2,CreatedAt:start.Unix()+1,UserID:2,Username:"alice",TokenID:3,TokenName:"令牌A",GroupName:"组1",ModelName:"m",Quota:100,PromptTokens:1000,CompletionTokens:50,RequestID:"a"},
  {ID:2,Type:2,CreatedAt:start.Unix()+2,UserID:2,Username:"alice",TokenID:3,TokenName:"令牌A",GroupName:"组1",ModelName:"m",Quota:200,PromptTokens:2000,RequestID:"b"},
  {ID:3,Type:6,CreatedAt:start.Unix()+3,UserID:2,Username:"alice",TokenID:3,TokenName:"令牌A",GroupName:"组1",ModelName:"m",Quota:30,PromptTokens:123,RequestID:"c"},
  {ID:4,Type:2,CreatedAt:start.AddDate(0,0,2).Unix()+1,UserID:2,Username:"alice",TokenID:4,TokenName:"令牌B",GroupName:"组2",ModelName:"n",Quota:400,PromptTokens:3000,CompletionTokens:70,RequestID:"d"},
  {ID:5,Type:6,CreatedAt:start.AddDate(0,0,2).Unix()+2,UserID:2,Username:"alice",TokenID:3,TokenName:"令牌A",GroupName:"组1",ModelName:"m",Quota:40,RequestID:"e"},
  {ID:6,Type:2,CreatedAt:start.Unix()+4,UserID:99,Quota:999,RequestID:"excluded"},
 }
 for i:=range rows{require.NoError(t,rows[i].Normalize("common","local",false))}
 m,e:=store.Apply(ctx,map[string][]Row{"common":rows},nil,end.Unix(),nil)
 require.NoError(t,e)
 scope:=AnalyticsBillScope{SnapshotID:m.ID,StartDate:"2025-01-01",EndDate:"2025-01-03",UserID:2,PreviewConfirmed:true,Currency:Currency{QuotaPerUnit:500000,Rate:6.9,Symbol:"¥"}}
 return store,m,scope,start,end
}

func readBillResumeArtifact(t *testing.T,root string,a AnalyticsBillArtifact)[]byte{
 t.Helper()
 raw,e:=os.ReadFile(filepath.Join(root,a.Path));require.NoError(t,e)
 require.Equal(t,a.Bytes,int64(len(raw)))
 require.Equal(t,a.SHA256,digestBytes(raw))
 return raw
}

func TestBillResumeRestoresCommittedDaysAndExactRollups(t *testing.T){
 store,m,scope,start,end:=newBillResumeFixture(t)
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 jobs,e:=NewAnalyticsBillJobStore(store.Root);require.NoError(t,e)
 // An uninterrupted execution over the same immutable snapshot is the
 // reference. Use small part limits to exercise multi-part daily artifacts.
 legacy,_,e:=jobs.CreateOrReuse(scope);require.NoError(t,e)
 runner,e:=NewAnalyticsBillRunner(store,jobs);require.NoError(t,e)
 runner.detailPartRows=2
 require.NoError(t,runner.Run(ctx,legacy.ID))
 legacy,ok:=jobs.Get(legacy.ID);require.True(t,ok)
 require.Equal(t,analyticsBillStateSucceeded,legacy.State)
 expected:=map[string][]byte{}
 for _,a:=range legacy.Artifacts{
  if a.Kind=="detail"||a.Kind=="summary"||a.Kind==billGroupSummary||a.Kind==billTokenSummary{
   expected[a.Name]=readBillResumeArtifact(t,store.Root,a)
  }
 }
 require.NoError(t,jobs.Delete(legacy.ID))
 job,_,e:=jobs.CreateOrReusePinned(scope,m);require.NoError(t,e)
 require.True(t,billResumable(job))
 stage:=analyticsBillStagingDir(store.Root,job.ID)
 budget:=&analyticsBillBudget{limit:runner.maxBytes}
 cp,rollup,next,e:=openBillResume(ctx,stage,job,start,end,budget,false)
 require.NoError(t,e);require.Equal(t,start,next)
 var totals analyticsBillTotals
 details:=[]AnalyticsBillArtifact{}
 for d:=start;d.Before(start.AddDate(0,0,2));d=d.AddDate(0,0,1){
  current,parts,e:=runner.writeBillDay(ctx,job.ID,m,scope,d,d.AddDate(0,0,1),stage,budget,rollup,totals)
  require.NoError(t,e)
  for _,a:=range parts{a.Path=billCheckpointPath(job.ID,a.Name);a.ExpiresAt=time.Now().Add(time.Hour).Unix();details=append(details,a)}
  totals=current
  require.NoError(t,cp.commitDay(ctx,d.AddDate(0,0,1),totals,details,rollup))
 }
 require.Equal(t,"2025-01-03",cp.index.NextDate)
 require.Equal(t,analyticsBillTotals{Rows:3,ConsumeQuota:300,RefundQuota:30,NetQuota:270},cp.index.Totals)
 require.Len(t,details,2)
 // An uncommitted partial day, rollup and packaging output must not be reused.
 require.NoError(t,os.WriteFile(filepath.Join(stage,"2025-01-03.csv"),[]byte("partial"),0600))
 require.NoError(t,os.WriteFile(filepath.Join(cp.dir,"rollup-2025-01-04.jsonl"),[]byte("partial"),0600))
 require.NoError(t,os.WriteFile(filepath.Join(stage,"bill.zip"),[]byte("partial"),0600))
 require.NoError(t,jobs.SetProgress(job.ID,"generating",99,99999,"2025-01-03"))
 // A committed CSV's sentinel timestamp proves that it was not regenerated.
 stamp:=time.Unix(1000000000,0)
 for _,a:=range details{require.NoError(t,os.Chtimes(filepath.Join(stage,a.Name),stamp,stamp))}
 // Publish a correction on a completed day and evict the admitted version.
 update:=Row{ID:1,Type:2,CreatedAt:start.Unix()+1,UserID:99,Quota:999,RequestID:"changed"}
 require.NoError(t,update.Normalize("common","local",false))
 _,e=store.Apply(ctx,map[string][]Row{"common":{update}},nil,end.Unix()+60,nil);require.NoError(t,e)
 store.mu.Lock();delete(store.versions,m.ID);delete(store.verified,m.ID);store.mu.Unlock()
 _,e=store.Version(m.ID);require.Error(t,e)
 service,e:=NewAnalyticsBillService(store);require.NoError(t,e)
 recovering,ok:=service.Jobs.Get(job.ID);require.True(t,ok)
 require.Equal(t,"recovering",recovering.Phase);require.Equal(t,1,recovering.Restarts)
 service.Runner.detailPartRows=2
 require.NoError(t,service.ResumeInterrupted(ctx,true))
 require.Eventually(t,func()bool{j,ok:=service.Jobs.Get(job.ID);return ok&&isAnalyticsBillTerminal(j.State)},30*time.Second,20*time.Millisecond)
 require.NoError(t,service.Close(ctx))
 got,ok:=service.Jobs.Get(job.ID);require.True(t,ok)
 require.Equal(t,analyticsBillStateSucceeded,got.State,got.Error)
 require.Equal(t,int64(5),got.Rows);require.Equal(t,int64(630),got.Quota)
 require.Equal(t,legacy.Quota,got.Quota)
 final:=filepath.Join(store.Root,"exports","bills",job.ID)
 require.NoDirExists(t,stage)
 require.NoDirExists(t,filepath.Join(final,".resume"))
 actual:=map[string][]byte{}
 for _,a:=range got.Artifacts{
  if a.Kind=="detail"||a.Kind=="summary"||a.Kind==billGroupSummary||a.Kind==billTokenSummary{
   actual[a.Name]=readBillResumeArtifact(t,store.Root,a)
  }
  if a.Kind=="manifest"{
   var manifest analyticsBillManifest
   require.NoError(t,json.Unmarshal(readBillResumeArtifact(t,store.Root,a),&manifest))
   require.Equal(t,analyticsBillTotals{Rows:5,ConsumeQuota:700,RefundQuota:70,NetQuota:630},manifest.Totals)
  }
  if a.Kind=="archive"{
   z,e:=zip.OpenReader(filepath.Join(store.Root,a.Path));require.NoError(t,e)
   for name,want:=range expected{
    f,e:=z.Open(name);require.NoError(t,e)
    data,e:=io.ReadAll(f);require.NoError(t,e);require.NoError(t,f.Close())
    require.Equal(t,want,data,name)
   }
   require.NoError(t,z.Close())
  }
 }
 require.Equal(t,expected,actual)
 for _,a:=range details{st,e:=os.Stat(filepath.Join(final,a.Name));require.NoError(t,e);require.Equal(t,stamp.Unix(),st.ModTime().Unix())}
}

func TestBillResumeRecoversPostRenameReceiptWithoutSQL(t *testing.T){
 store,m,scope,_,_:=newBillResumeFixture(t)
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 jobs,e:=NewAnalyticsBillJobStore(store.Root);require.NoError(t,e)
 job,_,e:=jobs.CreateOrReusePinned(scope,m);require.NoError(t,e)
 runner,e:=NewAnalyticsBillRunner(store,jobs);require.NoError(t,e)
 crashed:=errors.New("injected post-rename interruption")
 runner.afterRename=func()error{return crashed}
 require.ErrorIs(t,runner.Run(ctx,job.ID),crashed)
 running,ok:=jobs.Get(job.ID);require.True(t,ok)
 require.Equal(t,"publishing",running.Phase)
 final:=filepath.Join(store.Root,"exports","bills",job.ID)
 require.FileExists(t,filepath.Join(final,".resume","checkpoint.json"))
 require.Empty(t,running.Artifacts)
 // Recovery must not require a DuckDB connection once publication is ready.
 store.gate<-struct{}{};defer func(){<-store.gate}()
 service,e:=NewAnalyticsBillService(store);require.NoError(t,e)
 require.NoError(t,service.ResumeInterrupted(ctx,true))
 require.Eventually(t,func()bool{j,ok:=service.Jobs.Get(job.ID);return ok&&isAnalyticsBillTerminal(j.State)},20*time.Second,20*time.Millisecond)
 require.NoError(t,service.Close(ctx))
 got,ok:=service.Jobs.Get(job.ID);require.True(t,ok)
 require.Equal(t,analyticsBillStateSucceeded,got.State,got.Error)
 require.Equal(t,int64(630),got.Quota)
 require.NotEmpty(t,got.Artifacts)
 for _,a:=range got.Artifacts{readBillResumeArtifact(t,store.Root,a)}
 require.NoDirExists(t,filepath.Join(final,".resume"))
}

func TestBillResumeRejectsCorruptedRollupAndDoesNotPublish(t *testing.T){
 store,m,scope,start,end:=newBillResumeFixture(t)
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 jobs,e:=NewAnalyticsBillJobStore(store.Root);require.NoError(t,e)
 job,_,e:=jobs.CreateOrReusePinned(scope,m);require.NoError(t,e)
 runner,e:=NewAnalyticsBillRunner(store,jobs);require.NoError(t,e)
 require.NoError(t,os.MkdirAll(filepath.Join(store.Root,"exports","bills"),0700))
 stage:=analyticsBillStagingDir(store.Root,job.ID)
 budget:=&analyticsBillBudget{limit:runner.maxBytes}
 cp,b,_,e:=openBillResume(ctx,stage,job,start,end,budget,false);require.NoError(t,e)
 totals,parts,e:=runner.writeBillDay(ctx,job.ID,m,scope,start,start.AddDate(0,0,1),stage,budget,b,analyticsBillTotals{});require.NoError(t,e)
 for i:=range parts{parts[i].Path=billCheckpointPath(job.ID,parts[i].Name)}
 require.NoError(t,cp.commitDay(ctx,start.AddDate(0,0,1),totals,parts,b))
 path:=filepath.Join(cp.dir,cp.index.Rollup.Name)
 data,e:=os.ReadFile(path);require.NoError(t,e)
 data[0]^=1
 require.NoError(t,os.WriteFile(path,data,0600))
 require.ErrorIs(t,runner.Run(ctx,job.ID),errExportCheckpoint)
 got,ok:=jobs.Get(job.ID);require.True(t,ok)
 require.Equal(t,analyticsBillStateFailed,got.State)
 require.Empty(t,got.Artifacts)
 require.NoDirExists(t,stage)
 require.NoDirExists(t,filepath.Join(store.Root,"exports","bills",job.ID))
}

func TestBillResumeShutdownAndUserCancelIntent(t *testing.T){
 store,m,scope,_,_:=newBillResumeFixture(t)
 ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
 store.exportGateOnce.Do(func(){store.exportGate=make(chan struct{},1)})
 store.exportGate<-struct{}{}
 defer func(){<-store.exportGate}()
 service,e:=NewAnalyticsBillService(store);require.NoError(t,e)
 job,_,e:=service.CreateOrReusePinned(scope,m);require.NoError(t,e)
 require.NoError(t,service.Start(ctx,job.ID))
 require.NoError(t,service.Close(ctx))
 stopped,ok:=service.Jobs.Get(job.ID);require.True(t,ok)
 require.False(t,isAnalyticsBillTerminal(stopped.State))
 require.Equal(t,"recovering",stopped.Phase)
 reloaded,e:=NewAnalyticsBillService(store);require.NoError(t,e)
 require.NoError(t,reloaded.ResumeInterrupted(ctx,true))
 require.NoError(t,reloaded.Cancel(job.ID))
 require.NoError(t,reloaded.Close(ctx))
 final,e:=NewAnalyticsBillService(store);require.NoError(t,e)
 got,ok:=final.Jobs.Get(job.ID);require.True(t,ok)
 require.True(t,got.CancelRequested)
 require.Equal(t,analyticsBillStateCanceled,got.State)
 require.NoDirExists(t,analyticsBillStagingDir(store.Root,job.ID))
 require.NoError(t,final.Close(ctx))
}
