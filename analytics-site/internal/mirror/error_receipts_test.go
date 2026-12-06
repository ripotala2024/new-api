package mirror

import (
 "bytes"
 "context"
 "crypto/sha256"
 "encoding/hex"
 "io"
 "os"
 "strings"
 "testing"
 "time"

 "github.com/stretchr/testify/require"
)

func TestErrorReceiptIndexAndFilterWithoutPG(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 store,e:=NewStore(t.TempDir(),400,time.Now().Unix()-3600);require.NoError(t,e)
 g:=&errorGovernance{dir:t.TempDir()}
 s:=&Server{store:store,errLogs:g}
 source:=strings.Repeat("a",64);scope:=strings.Repeat("b",64);otherScope:=strings.Repeat("c",64)
 path,e:=errorReceiptPath(g.dir,source);require.NoError(t,e)
 stamp:=time.Now().Unix()-60
 // Same ID with a different timestamp, and the same timestamp with a
 // different ID, are not interchangeable.
 keys:=[]errorLocalKey{{1,stamp},{2,stamp},{1,stamp+1},{3,stamp}}
 require.NoError(t,s.appendErrorReceipts(ctx,path,scope,[]errorLocalKey{keys[0],keys[1]}))
 found,e:=s.findErrorReceipts(ctx,path,scope,keys);require.NoError(t,e)
 require.Equal(t,map[errorLocalKey]bool{keys[0]:true,keys[1]:true},found)
 found,e=s.findErrorReceipts(ctx,path,otherScope,keys);require.NoError(t,e);require.Empty(t,found)
 var data bytes.Buffer;require.NoError(t,writeErrorReceiptKeys(&data,keys))
 rec:=errorCleanupRecord{ID:strings.Repeat("1",32),Source:source}
 g.records=[]errorCleanupRecord{rec}
 writer:=s.newErrorReceiptBuffer(rec,scope)
 filtered,skipped,e:=s.filterErrorReceipts(ctx,rec,errorReceiptIdentity{Scope:scope,PGStarted:stamp-100},bytes.NewReader(data.Bytes()),int64(len(keys)),writer)
 require.NoError(t,e);require.NotNil(t,filtered);defer os.Remove(filtered.Name());defer filtered.Close()
 require.EqualValues(t,2,skipped)
 got,e:=readErrorReceiptKeys(filtered,2);require.NoError(t,e);require.Equal(t,keys[2:],got)
 rest,e:=io.ReadAll(filtered);require.NoError(t,e);require.Empty(t,rest)
 // Forced recheck resets all cached evidence; no legacy fallback.
 require.NoError(t,s.resetErrorReceipts(ctx,path))
 rec.ForceRecheck=true
 filtered2,skipped,e:=s.filterErrorReceipts(ctx,rec,errorReceiptIdentity{Scope:scope},bytes.NewReader(data.Bytes()),4,writer)
 require.NoError(t,e);require.Nil(t,filtered2);require.Zero(t,skipped)
 found,e=s.findErrorReceipts(ctx,path,scope,keys);require.NoError(t,e);require.Empty(t,found)
 // New evidence for a new source incarnation must never reuse old keys.
 require.NoError(t,s.appendErrorReceipts(ctx,path,scope,keys[:2]))
 require.NoError(t,s.appendErrorReceipts(ctx,path,otherScope,keys[2:]))
 found,e=s.findErrorReceipts(ctx,path,scope,keys);require.NoError(t,e);require.Empty(t,found)
 found,e=s.findErrorReceipts(ctx,path,otherScope,keys);require.NoError(t,e);require.Len(t,found,2)
}

func TestLegacyErrorReceiptProofRequiresExactPlan(t *testing.T){
 rec:=errorCleanupRecord{ID:strings.Repeat("1",32),Source:strings.Repeat("a",64),Database:"fixture",Relation:100,Fingerprint:"status_code=503, No available providers",Start:10,End:20}
 var b bytes.Buffer
 require.NoError(t,writeErrorReceiptKeys(&b,[]errorLocalKey{{1,11},{2,12}}))
 sum:=sha256.Sum256(b.Bytes());digest:=hex.EncodeToString(sum[:])
 old:=rec;old.ID=strings.Repeat("2",32);old.State="success";old.Started=100;old.Finished=200;old.Count=2;old.CandidateCount=2;old.Scanned=2;old.Processed=2;old.Deleted=2;old.PlanSHA256=digest
 require.True(t,legacyErrorReceiptProof([]errorCleanupRecord{old},rec,2,digest,99))
 require.False(t,legacyErrorReceiptProof([]errorCleanupRecord{old},rec,2,digest,101))
 require.False(t,legacyErrorReceiptProof([]errorCleanupRecord{old},rec,2,strings.Repeat("b",64),99))
 bad:=old;bad.Skipped=1;require.False(t,legacyErrorReceiptProof([]errorCleanupRecord{bad},rec,2,digest,99))
 bad=old;bad.InFlight=true;require.False(t,legacyErrorReceiptProof([]errorCleanupRecord{bad},rec,2,digest,99))
 bad=old;bad.Relation++;require.False(t,legacyErrorReceiptProof([]errorCleanupRecord{bad},rec,2,digest,99))
 bad=old;bad.ReceiptScope=strings.Repeat("c",64);require.False(t,legacyErrorReceiptProof([]errorCleanupRecord{bad},rec,2,digest,99))
}
