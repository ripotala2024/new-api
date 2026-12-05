package mirror

import (
 "context"
 "errors"
 "os"
 "path/filepath"
 "testing"

 "github.com/stretchr/testify/require"
)

func TestExportCheckpointRestoresSplitTreeAndReusesCompletedLeaf(t *testing.T){
 ctx:=context.Background()
 dir:=filepath.Join(t.TempDir(),"scan")
 manifest:=Manifest{}
 spec:=exportScanSpec{start:1,end:2,predicate:"TRUE"}
 budget:=&analyticsBillBudget{limit:32<<20}
 cp,e:=openExportCheckpoint(ctx,dir,manifest,spec,1,budget);require.NoError(t,e)
 set:=&exportRunSet{dir:dir,budget:budget}
 oom:=errors.New("Out of Memory Error: failed to allocate")
 _,e=cp.scan(ctx,set,func(n,b int,path string)(exportRun,error){
  if n==1{return exportRun{},oom}
  if b==1{return exportRun{},context.Canceled}
  return set.writePath(ctx,path,func(emit func(Record)error)error{
   return emit(Record{"id":int64(2),"site":"local","source_id":int64(2),"quota":int64(9007199254740993)})
  })
 })
 require.ErrorIs(t,e,context.Canceled)
 first:=exportLeafKey(2,0)
 require.True(t,cp.journal.Nodes[exportLeafKey(1,0)].Split)
 require.Equal(t,int64(1),cp.journal.Nodes[first].Rows)
 orphan:=filepath.Join(dir,exportLeafFile(exportLeafKey(2,1)))
 require.NoError(t,os.WriteFile(orphan,[]byte("partial"),0600))
 require.NoError(t,os.WriteFile(filepath.Join(dir,".checkpoint.tmp"),[]byte("incomplete"),0600))

 nextBudget:=&analyticsBillBudget{limit:32<<20}
 reopened,e:=openExportCheckpoint(ctx,dir,manifest,spec,4,nextBudget)
 require.NoError(t,e)
 require.Equal(t,1,reopened.journal.Parts)
 require.NoFileExists(t,orphan)
 next:=&exportRunSet{dir:dir,budget:nextBudget,held:reopened.held}
 calls:=0
 runs,e:=reopened.scan(ctx,next,func(n,b int,path string)(exportRun,error){
  calls++
  require.Equal(t,2,n)
  require.Equal(t,1,b)
  return next.writePath(ctx,path,func(emit func(Record)error)error{
   return emit(Record{"id":int64(1),"site":"local","source_id":int64(1),"quota":int64(7)})
  })
 })
 require.NoError(t,e)
 require.Equal(t,1,calls)
 var ids,quotas []int64
 require.NoError(t,mergeExportRuns(ctx,runs,false,func(r Record)error{
  ids=append(ids,intValue(r["id"]))
  quotas=append(quotas,intValue(r["quota"]))
  return nil
 }))
 require.Equal(t,[]int64{2,1},ids)
 require.Equal(t,[]int64{9007199254740993,7},quotas)
 require.Equal(t,2*exportCheckpointMaxBytes+reopened.held,nextBudget.used)

 different:=spec;different.predicate="FALSE"
 _,e=openExportCheckpoint(ctx,dir,manifest,different,1,&analyticsBillBudget{limit:32<<20})
 require.ErrorIs(t,e,errExportCheckpoint)
 path:=filepath.Join(dir,exportLeafFile(first))
 data,e:=os.ReadFile(path);require.NoError(t,e)
 data[0]^=1
 require.NoError(t,os.WriteFile(path,data,0600))
 _,e=openExportCheckpoint(ctx,dir,manifest,spec,1,&analyticsBillBudget{limit:32<<20})
 require.ErrorIs(t,e,errExportCheckpoint)
}
