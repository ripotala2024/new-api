package mirror

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func newLogExportFixture(t *testing.T)(*Store,Manifest,Query,Currency){
	t.Helper()
	ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second)
	defer cancel()
	start:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
	store,e:=NewStore(t.TempDir(),128,start)
	require.NoError(t,e)
	rows:=[]Row{
		{ID:1,Type:2,CreatedAt:start+1,UserID:2,Username:"alice",ChannelID:42,Quota:100,RequestID:"old"},
		{ID:2,Type:2,CreatedAt:start+2,UserID:2,Username:"alice",ChannelID:42,Quota:200,RequestID:"keep"},
		{ID:3,Type:6,CreatedAt:start+3,UserID:2,Username:"alice",ChannelID:43,Quota:30,RequestID:"excluded"},
	}
	for i:=range rows{require.NoError(t,rows[i].Normalize("common","local",false))}
	m,e:=store.Apply(ctx,map[string][]Row{"common":rows},nil,start+86400,nil)
	require.NoError(t,e)
	return store,m,Query{SnapshotID:m.ID,Category:"common",Start:start,End:start+86400,Filters:map[string]string{"channel_id":"42"}},Currency{QuotaPerUnit:500000,Rate:6.9,Symbol:"¥"}
}

func TestLogExportJobMatchesPinnedLegacyCSV(t *testing.T){
	store,m,q,c:=newLogExportFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
	var want bytes.Buffer
	archive,e:=store.ExportPartitioned(ctx,m,q,&want,c,t.TempDir())
	require.NoError(t,e);require.False(t,archive)
	s,e:=NewLogExportService(store);require.NoError(t,e)
	job,e:=s.Start(ctx,m,q,c);require.NoError(t,e)
	require.Equal(t,"queued",job.State)
	// Publish a correction while the worker holds its original manifest.
	update:=Row{ID:1,Type:2,CreatedAt:q.Start+1,UserID:2,Username:"alice",ChannelID:43,Quota:900,RequestID:"new"}
	require.NoError(t,update.Normalize("common","local",false))
	_,e=store.Apply(ctx,map[string][]Row{"common":{update}},nil,q.End+60,nil)
	require.NoError(t,e)
	require.Eventually(t,func()bool{j,ok:=s.Get(job.ID);return ok&&!logExportActive(j.State)},30*time.Second,20*time.Millisecond)
	ready,f,e:=s.Open(job.ID);require.NoError(t,e)
	raw,e:=io.ReadAll(f);require.NoError(t,e);require.NoError(t,f.Close())
	require.Equal(t,"succeeded",ready.State)
	require.Equal(t,int64(2),ready.Rows)
	require.Equal(t,int64(len(raw)),ready.Bytes)
	digest:=sha256.Sum256(raw);require.Equal(t,hex.EncodeToString(digest[:]),ready.SHA256)
	require.Equal(t,want.Bytes(),raw)
	require.NoError(t,s.Close(ctx))
	reopened,e:=NewLogExportService(store);require.NoError(t,e)
	got,fd,e:=reopened.Open(job.ID);require.NoError(t,e);require.NoError(t,fd.Close())
	require.Equal(t,ready,got)
	require.NoError(t,reopened.Delete(job.ID))
	require.Empty(t,reopened.List())
	_,e=os.Stat(filepath.Join(reopened.root,job.ID));require.True(t,os.IsNotExist(e))
}

func TestLogExportCancelAndDuplicateAdmission(t *testing.T){
	store,m,q,c:=newLogExportFixture(t)
	store.exportGateOnce.Do(func(){store.exportGate=make(chan struct{},1)})
	store.exportGate<-struct{}{}
	defer func(){<-store.exportGate}()
	s,e:=NewLogExportService(store);require.NoError(t,e)
	ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
	job,e:=s.Start(ctx,m,q,c);require.NoError(t,e)
	reused,e:=s.Start(ctx,m,q,c);require.NoError(t,e);require.Equal(t,job.ID,reused.ID)
	other:=q;other.Filters=map[string]string{"channel_id":"43"}
	_,e=s.Start(ctx,m,other,c);require.ErrorIs(t,e,errLogExportBusy)
	_,_,e=s.Open(job.ID);require.ErrorIs(t,e,errLogExportState)
	_,e=s.Cancel(job.ID);require.NoError(t,e)
	require.NoError(t,s.Close(ctx))
	got,ok:=s.Get(job.ID);require.True(t,ok);require.Equal(t,"canceled",got.State)
	_,e=os.Stat(filepath.Join(s.root,job.ID));require.True(t,os.IsNotExist(e))
	reopened,e:=NewLogExportService(store);require.NoError(t,e)
	got,ok=reopened.Get(job.ID);require.True(t,ok);require.Equal(t,"canceled",got.State)
}

func TestLogExportInterruptedRecoveryAndExpiry(t *testing.T){
	store,_,q,c:=newLogExportFixture(t)
	s,e:=NewLogExportService(store);require.NoError(t,e)
	now:=time.Now().Unix()
	interrupted:=LogExportJob{ID:"log-000000000000000000000001",Query:q,Currency:c,State:"running",Phase:"writing",Rows:20,CreatedAt:now,UpdatedAt:now}
	expired:=LogExportJob{ID:"log-000000000000000000000002",Query:q,Currency:c,State:"succeeded",Phase:"done",Name:"analytics-logs.csv",Bytes:1,SHA256:hex.EncodeToString(make([]byte,32)),ExpiresAt:now-1}
	for _,j:=range []LogExportJob{interrupted,expired}{
		s.jobs[j.ID]=j
		dir:=filepath.Join(s.root,j.ID)
		require.NoError(t,os.Mkdir(dir,0700))
		require.NoError(t,os.WriteFile(filepath.Join(dir,"analytics-logs.csv"),[]byte("x"),0600))
	}
	unrelated:=filepath.Join(s.root,"manual-note")
	require.NoError(t,os.WriteFile(unrelated,[]byte("keep"),0600))
	require.NoError(t,s.saveLocked())
	reopened,e:=NewLogExportService(store);require.NoError(t,e)
	got,ok:=reopened.Get(interrupted.ID);require.True(t,ok);require.Equal(t,"canceled",got.State);require.Equal(t,"LOG_EXPORT_INTERRUPTED",got.Error)
	_,ok=reopened.Get(expired.ID);require.False(t,ok)
	for _,j:=range []LogExportJob{interrupted,expired}{
		_,e=os.Stat(filepath.Join(s.root,j.ID));require.True(t,os.IsNotExist(e))
	}
	require.FileExists(t,unrelated)
}
