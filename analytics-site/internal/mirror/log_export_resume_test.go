package mirror

import (
 "bytes"
 "context"
 "errors"
 "io"
 "os"
 "path/filepath"
 "testing"
 "time"

 "github.com/stretchr/testify/require"
)

func TestLogExportResumeUsesOriginalSnapshotAndSkipsCompletedSQL(t *testing.T){
 store,m,q,c:=newLogExportFixture(t)
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second)
 defer cancel()
 var expected bytes.Buffer
 _,e:=store.ExportPartitioned(ctx,m,q,&expected,c,t.TempDir())
 require.NoError(t,e)
 service,e:=NewLogExportService(store);require.NoError(t,e)
 hash,e:=exportFingerprint(m);require.NoError(t,e)
 now:=time.Now().Unix()
 job:=LogExportJob{ID:"log-000000000000000000000011",Query:q,Currency:c,State:"running",Phase:"scanning",CreatedAt:now,UpdatedAt:now,ResumeVersion:logExportResumeVersion,SnapshotHash:hash}
 service.jobs[job.ID]=job
 require.NoError(t,service.saveLocked())
 dir:=filepath.Join(service.root,job.ID)
 require.NoError(t,os.Mkdir(dir,0700))
 // Simulate a process loss after all SQL leaves were committed but before
 // final output was complete. No finished artifact may be exposed.
 interrupted:=errors.New("interrupted merge")
 checkpointCtx:=context.WithValue(ctx,exportCheckpointKey{},filepath.Join(dir,"scan"))
 e=store.exportRowsWithBudget(checkpointCtx,m,q,c,dir,&analyticsBillBudget{limit:64<<20},func([]string)error{return interrupted})
 require.ErrorIs(t,e,interrupted)
 require.NoError(t,os.WriteFile(filepath.Join(dir,"output.tmp"),[]byte("partial"),0600))
 var checkpoint exportCheckpointJournal
 require.NoError(t,readExportJSON(filepath.Join(dir,"scan","checkpoint.json"),exportCheckpointMaxBytes,&checkpoint))
 require.NotEmpty(t,checkpoint.Nodes)
 update:=Row{ID:1,Type:2,CreatedAt:q.Start+1,UserID:2,Username:"alice",ChannelID:43,Quota:999,RequestID:"new"}
 require.NoError(t,update.Normalize("common","local",false))
 _,e=store.Apply(ctx,map[string][]Row{"common":{update}},nil,q.End+60,nil);require.NoError(t,e)
 // The persisted receipt must work even when the original snapshot is no
 // longer in the bounded issued-version cache.
 store.mu.Lock();delete(store.versions,m.ID);delete(store.verified,m.ID);store.mu.Unlock()
 _,e=store.Version(m.ID);require.Error(t,e)
 reloaded,e:=NewLogExportService(store);require.NoError(t,e)
 queued,ok:=reloaded.Get(job.ID);require.True(t,ok)
 require.Equal(t,"recovering",queued.Phase)
 require.Equal(t,1,queued.Restarts)
 _,_,e=reloaded.Open(job.ID);require.ErrorIs(t,e,errLogExportState)
 // Any rerun of the completed SQL would block on this occupied gate.
 store.gate<-struct{}{}
 defer func(){<-store.gate}()
 require.NoError(t,reloaded.ResumeInterrupted(ctx,true))
 require.Eventually(t,func()bool{j,ok:=reloaded.Get(job.ID);return ok&&!logExportActive(j.State)&&!reloaded.Busy()},20*time.Second,20*time.Millisecond)
 ready,fd,e:=reloaded.Open(job.ID);require.NoError(t,e)
 raw,e:=io.ReadAll(fd);require.NoError(t,e);require.NoError(t,fd.Close())
 require.Equal(t,"succeeded",ready.State)
 require.Equal(t,int64(2),ready.Rows)
 require.Equal(t,expected.Bytes(),raw)
 require.Equal(t,digestBytes(raw),ready.SHA256)
 require.NoDirExists(t,filepath.Join(dir,"scan"))
 require.NoError(t,reloaded.Close(ctx))
}

func TestLogExportShutdownPreservesJobAndExplicitCancelDoesNotResume(t *testing.T){
 store,m,q,c:=newLogExportFixture(t)
 ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second)
 defer cancel()
 store.exportGateOnce.Do(func(){store.exportGate=make(chan struct{},1)})
 store.exportGate<-struct{}{}
 defer func(){<-store.exportGate}()
 service,e:=NewLogExportService(store);require.NoError(t,e)
 job,e:=service.Start(ctx,m,q,c);require.NoError(t,e)
 require.NoError(t,service.Close(ctx))
 paused,ok:=service.Get(job.ID);require.True(t,ok)
 require.Equal(t,"queued",paused.State);require.Equal(t,"recovering",paused.Phase)
 reloaded,e:=NewLogExportService(store);require.NoError(t,e)
 require.NoError(t,reloaded.ResumeInterrupted(ctx,true))
 _,e=reloaded.Cancel(job.ID);require.NoError(t,e)
 require.NoError(t,reloaded.Close(ctx))
 final,e:=NewLogExportService(store);require.NoError(t,e)
 got,ok:=final.Get(job.ID);require.True(t,ok)
 require.Equal(t,"canceled",got.State)
 require.NoDirExists(t,filepath.Join(final.root,job.ID))
}

func TestLogExportResumeRejectsChangedSnapshotFingerprint(t *testing.T){
 store,m,q,c:=newLogExportFixture(t)
 ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
 job:=LogExportJob{Query:q,Currency:c,SnapshotHash:digestBytes([]byte("wrong manifest"))}
 _,e:=store.loadPinnedLogManifest(ctx,job);require.ErrorIs(t,e,errLogExportSnapshot)
 hash,e:=exportFingerprint(m);require.NoError(t,e)
 job.SnapshotHash=hash
 restored,e:=store.loadPinnedLogManifest(ctx,job);require.NoError(t,e)
 require.Equal(t,m.ID,restored.ID)
}
