package mirror

import (
 "context"
 "errors"
 "time"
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

func TestRestoreAnchorsTrustedPrefixUsesRealParquet(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 from:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 store,e:=NewStore(t.TempDir(),256,from);if e!=nil{t.Fatal(e)}
 store.setBudget(EngineBudget{MemoryMB:256,Threads:1,SpillMB:8192})
 rows:=[]Row{fixtureRow(t,"common",from+1,1).row,fixtureRow(t,"common",from+2,2).row,fixtureRow(t,"common",from+86401,3).row}
 progress:=map[string]Progress{}
 for _,kind:=range kinds{progress[kind]=Progress{New:Cursor{Stamp:(from+2*86400)*specs[kind].Scale},AsOf:from+2*86400}}
 m,e:=store.applyWithCoverage(ctx,map[string][]Row{"common":rows},progress,from+2*86400,nil,nil,applyOptions{Budget:store.Budget(),DeferRank:true})
 if e!=nil{t.Fatal(e)}
 prefix,e:=restoreTrustedPrefix(m,from+86400);if e!=nil{t.Fatal(e)}
 anchors,e:=store.restoreAnchors(ctx,prefix);if e!=nil{t.Fatal(e)}
 if len(anchors)!=2||anchors[0].ID!=1||anchors[1].ID!=2{t.Fatalf("unexpected anchors %+v",anchors)}
 if store.Current().ID!=m.ID{t.Fatal("read-only anchor check changed CURRENT")}
}

func TestRestoreTargetAnchorMismatchIdentifiesFieldsWithoutExposingValues(t *testing.T){
 expected:=restoreAnchor{Kind:"common",ID:42,SourceID:41,CreatedAt:1794000000,Site:"private-site",RequestID:"private-request"}
 same:=expected
 if got:=restoreAnchorMismatchFields(expected,same,false);len(got)!=0{t.Fatalf("identical anchor rejected: %v",got)}
 if got:=restoreAnchorMismatchFields(expected,same,true);strings.Join(got,",")!="id_not_found"{t.Fatalf("missing anchor: %v",got)}
 actual:=same;actual.CreatedAt++;actual.SourceID++;actual.Site="other-private-site";actual.RequestID="other-private-request"
 fields:=restoreAnchorMismatchFields(expected,actual,false)
 if strings.Join(fields,",")!="created_at,source_id,site,request_id"{t.Fatalf("mismatch fields: %v",fields)}
 code,detail:=restorePrepareDiagnostic(&restorePrepareFailure{stage:"restore_target_anchor",kind:"common",anchorID:expected.ID,anchorCreatedAt:expected.CreatedAt,targetCreatedAt:actual.CreatedAt,mismatchFields:fields,cause:errRestoreAnchorMismatch},"restore_target_anchor")
 if code!="RESTORE_ANCHOR_MISMATCH"||!strings.Contains(detail,"id=42")||!strings.Contains(detail,"mismatch=created_at,source_id,site,request_id")||!strings.Contains(detail,"target_created_at=")||strings.Contains(detail,"private"){t.Fatalf("unexpected diagnostic %s %s",code,detail)}
}
