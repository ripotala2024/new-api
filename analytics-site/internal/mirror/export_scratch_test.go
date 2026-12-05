package mirror

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCleanupExportScratchKeepsPublishedAndUnrecognizedFiles(t *testing.T){
	root:=t.TempDir()
	exports:=filepath.Join(root,"exports")
	published:=filepath.Join(exports,"bills","bill-published")
	require.NoError(t,os.MkdirAll(published,0700))
	require.NoError(t,os.WriteFile(filepath.Join(published,"bill.zip"),[]byte("published"),0600))
	disposable,err:=os.MkdirTemp(root,".export-runs-")
	require.NoError(t,err)
	require.NoError(t,os.WriteFile(filepath.Join(disposable,"run.gob"),[]byte("scratch"),0600))
	files:=[]string{}
	for _,prefix:=range []string{"export-","log-export-part-"}{
		f,e:=os.CreateTemp(exports,prefix)
		require.NoError(t,e)
		files=append(files,f.Name())
		require.NoError(t,f.Close())
	}
	other:=filepath.Join(exports,"export-operator-note")
	require.NoError(t,os.WriteFile(other,[]byte("note"),0600))
	outside:=t.TempDir()
	require.NoError(t,os.WriteFile(filepath.Join(outside,"keep"),[]byte("keep"),0600))
	link:=filepath.Join(root,".export-runs-123")
	require.NoError(t,os.Symlink(outside,link))
	require.NoError(t,cleanupExportScratch(root))
	require.NoDirExists(t,disposable)
	for _,path:=range files{require.NoFileExists(t,path)}
	require.FileExists(t,filepath.Join(published,"bill.zip"))
	require.FileExists(t,other)
	require.FileExists(t,filepath.Join(outside,"keep"))
	_,err=os.Lstat(link)
	require.NoError(t,err)
}

func TestBillRecoveryCleansKnownTerminalStagingOnly(t *testing.T){
	root:=t.TempDir()
	jobs,e:=NewAnalyticsBillJobStore(root)
	require.NoError(t,e)
	job,_,e:=jobs.CreateOrReuse(testAnalyticsBillScope())
	require.NoError(t,e)
	require.NoError(t,jobs.Finish(job.ID,analyticsBillStateFailed,"failed","fixture",nil))
	stage:=analyticsBillStagingDir(root,job.ID)
	require.NoError(t,os.MkdirAll(stage,0700))
	require.NoError(t,os.WriteFile(filepath.Join(stage,"partial"),[]byte("partial"),0600))
	final:=filepath.Join(root,"exports","bills",job.ID)
	require.NoError(t,os.MkdirAll(final,0700))
	require.NoError(t,os.WriteFile(filepath.Join(final,"bill.zip"),[]byte("uncertain"),0600))
	require.NoError(t,recoverAnalyticsBillJobs(jobs))
	require.NoDirExists(t,stage)
	require.FileExists(t,filepath.Join(final,"bill.zip"))
}
