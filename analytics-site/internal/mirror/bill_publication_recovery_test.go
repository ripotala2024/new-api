package mirror

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Inject a fault after the final directory has been renamed. The service
// must reconcile that receipt in the same process without another query.
func TestBillWorkerReconcilesPublicationWithoutRestart(t *testing.T) {
	store,m,scope,_,_:=newBillResumeFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second)
	defer cancel()
	service,e:=NewAnalyticsBillService(store)
	require.NoError(t,e)
	job,_,e:=service.CreateOrReusePinned(scope,m)
	require.NoError(t,e)
	// A blocked DuckDB gate at the publication seam proves the recovery
	// only reads the receipt and files, not the original snapshot.
	acquired:=make(chan struct{})
	service.Runner.afterRename=func()error{
		store.gate<-struct{}{}
		close(acquired)
		return errors.New("injected terminal journal failure")
	}
	defer func(){
		e:=service.Close(ctx)
		select{case <-acquired:<-store.gate;default:}
		require.NoError(t,e)
	}()
	require.NoError(t,service.Start(ctx,job.ID))
	require.Eventually(t,func()bool{
		j,ok:=service.Jobs.Get(job.ID)
		return ok&&isAnalyticsBillTerminal(j.State)
	},30*time.Second,20*time.Millisecond)
	require.NoError(t,service.Close(ctx))
	got,ok:=service.Jobs.Get(job.ID)
	require.True(t,ok)
	require.Equal(t,analyticsBillStateSucceeded,got.State,got.Error)
	require.Equal(t,int64(630),got.Quota)
	require.Equal(t,int64(5),got.Rows)
	require.NotEmpty(t,got.Artifacts)
	for _,a:=range got.Artifacts{readBillResumeArtifact(t,store.Root,a)}
	require.NoDirExists(t,filepath.Join(store.Root,"exports","bills",job.ID,".resume"))
	require.False(t,service.blocksRestart())
}

// Simulate a pending publication left after a crash or a failed journal
// write. The original calculation deadline and recovery count must not
// prevent finalizing an already complete, verified bill. Exercise the
// manual receipt-only endpoint in the same process as well.
func TestBillPublicationRecoveryIgnoresCalculationExpiry(t *testing.T) {
	store,m,scope,_,_:=newBillResumeFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second)
	defer cancel()
	jobs,e:=NewAnalyticsBillJobStore(store.Root)
	require.NoError(t,e)
	job,_,e:=jobs.CreateOrReusePinned(scope,m)
	require.NoError(t,e)
	runner,e:=NewAnalyticsBillRunner(store,jobs)
	require.NoError(t,e)
	interrupted:=errors.New("injected post-rename loss")
	runner.afterRename=func()error{return interrupted}
	require.ErrorIs(t,runner.Run(ctx,job.ID),interrupted)
	require.NoError(t,jobs.Update(job.ID,func(j *AnalyticsBillJob)error{
		j.CreatedAt=time.Now().Add(-48*time.Hour).Unix()
		j.Restarts=maxBillResumeRestarts
		return nil
	}))
	service,e:=NewAnalyticsBillService(store)
	require.NoError(t,e)
	defer func(){require.NoError(t,service.Close(ctx))}()
	pending,ok:=service.Jobs.Get(job.ID)
	require.True(t,ok)
	require.True(t,billPublicationPending(pending))
	require.False(t,service.blocksRestart())
	require.ErrorIs(t,service.Cancel(job.ID),ErrAnalyticsBillInvalid)
	// A complete staged receipt may also need to retry the rename.
	final:=filepath.Join(store.Root,"exports","bills",job.ID)
	stage:=analyticsBillStagingDir(store.Root,job.ID)
	require.NoError(t,os.Rename(final,stage))
	store.gate<-struct{}{}
	defer func(){<-store.gate}()
	require.NoError(t,service.RecoverPublication(job.ID))
	require.Eventually(t,func()bool{
		j,ok:=service.Jobs.Get(job.ID)
		return ok&&isAnalyticsBillTerminal(j.State)
	},20*time.Second,20*time.Millisecond)
	require.NoError(t,service.Close(ctx))
	got,ok:=service.Jobs.Get(job.ID)
	require.True(t,ok)
	require.Equal(t,analyticsBillStateSucceeded,got.State,got.Error)
	require.Equal(t,int64(630),got.Quota)
	require.NoDirExists(t,stage)
	require.FileExists(t,filepath.Join(final,"bill.zip"))
	require.False(t,service.blocksRestart())
}

// An invalid final artifact may not be promoted to success even by a
// manual retry. Preserve the uncertain directory for diagnosis.
func TestBillPublicationRecoveryRejectsCorruptArtifact(t *testing.T){
	store,m,scope,_,_:=newBillResumeFixture(t)
	ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second)
	defer cancel()
	jobs,e:=NewAnalyticsBillJobStore(store.Root)
	require.NoError(t,e)
	job,_,e:=jobs.CreateOrReusePinned(scope,m)
	require.NoError(t,e)
	runner,e:=NewAnalyticsBillRunner(store,jobs)
	require.NoError(t,e)
	interrupted:=errors.New("injected post-rename loss")
	runner.afterRename=func()error{return interrupted}
	require.ErrorIs(t,runner.Run(ctx,job.ID),interrupted)
	final:=filepath.Join(store.Root,"exports","bills",job.ID)
	require.NoError(t,os.WriteFile(filepath.Join(final,"bill.zip"),[]byte("corrupt"),0600))
	require.ErrorIs(t,runner.RecoverPublication(ctx,job.ID),errBillResumeCheckpoint)
	got,ok:=jobs.Get(job.ID)
	require.True(t,ok)
	require.Equal(t,analyticsBillStateFailed,got.State)
	require.Empty(t,got.Artifacts)
	require.FileExists(t,filepath.Join(final,"bill.zip"))
}
