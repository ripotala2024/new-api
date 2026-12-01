package mirror

import (
 "errors"
 "strings"
 "testing"
)
func TestRestorePrepareDiagnosticSafe(t *testing.T){
 cases:=[]struct{raw,phase,code string}{
  {"Binder Error: Referenced column secret-value not found","restore_anchor","RESTORE_SCHEMA_MISMATCH"},
  {"sql: Scan error: private-row","restore_anchor","RESTORE_COLUMN_DECODE_FAILED"},
  {"out of memory: secret-path","restore_anchor","QUERY_MEMORY_LIMIT"},
  {"IO Error: corrupted Parquet private-path","restore_anchor","RESTORE_PARQUET_READ_FAILED"},
  {"cannot open database secret-path","restore_anchor_open","RESTORE_ENGINE_OPEN_FAILED"},
  {"unknown private-row","restore_tail","RESTORE_TAIL_PROBE_FAILED"},
 }
 for _,v:=range cases{
  e:=&restorePrepareFailure{stage:v.phase,kind:"common",day:"2026-11-21",bucket:2,parts:8,cause:errors.New(v.raw)}
  code,detail:=restorePrepareDiagnostic(e,"engine")
  if code!=v.code||!strings.Contains(detail,"common / 2026-11-21 / bucket 3/8"){t.Fatalf("%s %s",code,detail)}
  if strings.Contains(detail,"secret")||strings.Contains(detail,"private"){t.Fatal("sensitive cause leaked")}
 }
 if code,_:=restorePrepareDiagnostic(&restorePrepareFailure{stage:"restore_target_anchor",cause:errRestoreAnchorMismatch},"engine");code!="RESTORE_ANCHOR_MISMATCH"{t.Fatal(code)}
}
func TestRestoreAnchorBucketRetryPreservesExactPartition(t *testing.T){
 // No raw errors exposed; wrapped resource causes still qualify for retry.
 e:=&restorePrepareFailure{stage:"restore_anchor",kind:"common",cause:errors.New("Out of Memory Error: failed to pin block")}
 if !resourceRetryable(e){t.Fatal("wrapped resource failure no longer retryable")}
}
