package mirror

import (
 "encoding/json"
 "os"
 "path/filepath"
 "strings"
 "testing"
 "time"

 "github.com/stretchr/testify/require"
)

func TestCleanupAuditSevenDaysAndNoOpJournal(t *testing.T){
 now:=time.Now().Unix()
 g:=&errorGovernance{dir:t.TempDir()}
 require.NoError(t,g.loadCleanupAuditLocked(now))
 source:=strings.Repeat("a",64)
 done:=errorCleanupRecord{ID:strings.Repeat("1",32),Source:source,State:"success",Phase:"done",Created:now-100,Finished:now-60,Count:10,Processed:10,Deleted:10}
 require.NoError(t,g.archiveCleanupRecordLocked(done,now))
 require.NoError(t,g.archiveCleanupRecordLocked(done,now))
 zero:=done;zero.ID=strings.Repeat("2",32);zero.Count=0;zero.Processed=0;zero.Deleted=0
 g.prependCleanupRecord(zero);require.NoError(t,g.persistLocked())
 raw,e:=os.ReadFile(filepath.Join(g.dir,errorCleanupLedgerName));require.NoError(t,e)
 var journal []errorCleanupRecord;require.NoError(t,json.Unmarshal(raw,&journal));require.Empty(t,journal)
 require.Equal(t,zero.ID,g.current().ID,"current status remains available without audit")
 preview:=zero;preview.ID=strings.Repeat("3",32);preview.State="ready"
 g.prependCleanupRecord(preview);require.NoError(t,g.persistLocked())
 raw,e=os.ReadFile(filepath.Join(g.dir,errorCleanupLedgerName));require.NoError(t,e)
 require.NoError(t,json.Unmarshal(raw,&journal));require.Len(t,journal,1);require.Equal(t,"ready",journal[0].State)
 uncertain:=zero;uncertain.ID=strings.Repeat("4",32);uncertain.State="interrupted";uncertain.InFlight=true;uncertain.Finished=now
 require.NoError(t,g.archiveCleanupRecordLocked(uncertain,now))
 expired:=done;expired.ID=strings.Repeat("5",32);expired.Finished=now-errorCleanupAuditRetention-1
 require.NoError(t,g.archiveCleanupRecordLocked(expired,now))
 boundary:=done;boundary.ID=strings.Repeat("6",32);boundary.Finished=now-errorCleanupAuditRetention
 require.NoError(t,g.archiveCleanupRecordLocked(boundary,now))
 restored:=&errorGovernance{dir:g.dir}
 require.NoError(t,restored.loadCleanupAuditLocked(now))
 page,total,e:=restored.cleanupAuditPageLocked(now,0,1);require.NoError(t,e);require.Equal(t,3,total);require.Len(t,page,1);require.Equal(t,uncertain.ID,page[0].ID)
 page,total,e=restored.cleanupAuditPageLocked(now+1,1,50);require.NoError(t,e);require.Equal(t,2,total);require.Len(t,page,1);require.Equal(t,done.ID,page[0].ID)
 require.False(t,restored.auditIDs[boundary.ID]);require.False(t,restored.auditIDs[zero.ID])
 files,e:=os.ReadDir(restored.cleanupAuditRoot());require.NoError(t,e);require.Len(t,files,2)
}

func TestCleanupAuditRetainsLegacyProofUntilExpiry(t *testing.T){
 now:=time.Now().Unix()
 g:=&errorGovernance{dir:t.TempDir()}
 r:=errorCleanupRecord{ID:strings.Repeat("7",32),Source:strings.Repeat("a",64),State:"success",Created:now-10,Finished:now,Count:2,CandidateCount:2,Scanned:2,Processed:2,Deleted:2,PlanSHA256:strings.Repeat("b",64)}
 require.NoError(t,g.archiveCleanupRecordLocked(r,now))
 proof:=g.legacyCleanupProofRecordsLocked(now);require.Len(t,proof,1);require.Equal(t,r.ID,proof[0].ID)
 require.NoError(t,g.pruneCleanupAuditLocked(now+errorCleanupAuditRetention+1))
 require.Empty(t,g.legacyCleanupProofRecordsLocked(now+errorCleanupAuditRetention+1))
}
