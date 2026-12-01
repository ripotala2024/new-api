package mirror

import (
 "context"
 "fmt"
 "testing"
 "time"
)

func TestSelfIdentityAuditReplayAndCoverage(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),120*time.Second);defer cancel()
 start:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 s,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 makeRow:=func(id,at,user int64,typ int,raw string)Row{
  t.Helper()
  row,err:=decodeSourceRow([]byte(fmt.Sprintf("{\"id\":%d,\"created_at\":%d,\"user_id\":%d,\"type\":%d,\"request_id\":%s}",id,at,user,typ,raw)),"common")
  if err!=nil{t.Fatal(err)}
  if err=row.Normalize("common","local",false);err!=nil{t.Fatal(err)}
  return row
 }
 nullRow:=makeRow(1,start+1,1,5,"null")
 emptyRow:=makeRow(2,start+2,1,5,"\"\"")
 rawRow:=makeRow(3,start+3,1,5,"\" id \"")
 restoredA:=makeRow(4,start+4,2,2,"\"a\"")
 restoredB:=makeRow(5,start+86401,3,5,"null")
 a,b:=restoredA,restoredB
 a.Detail="{}";a.RowHash="old-a";b.Detail="{}";b.RowHash="old-b"
 other:=makeRow(6,start+6,1,1,"null")
 end:=start+3*86400
 m,e:=s.Apply(ctx,map[string][]Row{"common":{nullRow,emptyRow,rawRow,a,b,other}},nil,end,nil);if e!=nil{t.Fatal(e)}
 probe:=func(_ context.Context, refs []selfIdentityRef)(int,error){
  n:=0
  for _,r:=range refs{if r.ID==4{n++}}
  return n,nil
 }
 first,e:=s.auditSelfIdentity(ctx,m,start,end,probe);if e!=nil{t.Fatal(e)}
 if first.Rows!=5||first.Unknown!=2||first.PGChecked!=2||first.PGMatched!=1||first.IdentityComplete||first.CutoverReady||!first.Covered||len(first.Days)!=3||first.Days[0].Unknown!=1||first.Days[1].Unknown!=1||first.Days[2].Rows!=0{t.Fatalf("initial audit: %+v",first)}
 if s.Current().ID!=m.ID{t.Fatal("read-only audit modified snapshot")}
 // Replay only the row available from the source. Missing source rows remain
 // in the mirror; neither a successful import nor a known NULL clears them.
 m,e=s.Apply(ctx,map[string][]Row{"common":{restoredA}},nil,end,nil);if e!=nil{t.Fatal(e)}
 next,e:=s.auditSelfIdentity(ctx,m,start,end,nil);if e!=nil{t.Fatal(e)}
 if next.Unknown!=1||next.IdentityComplete||next.PGChecked!=0||next.Days[0].Unknown!=0||next.Days[1].Unknown!=1{t.Fatalf("partial replay: %+v",next)}
 m,e=s.Apply(ctx,map[string][]Row{"common":{restoredB}},nil,end,nil);if e!=nil{t.Fatal(e)}
 complete,e:=s.auditSelfIdentity(ctx,m,start,end,nil);if e!=nil{t.Fatal(e)}
 if complete.Rows!=5||complete.Unknown!=0||!complete.IdentityComplete||complete.CutoverReady{t.Fatalf("completed identity audit: %+v",complete)}
 incomplete,e:=s.auditSelfIdentity(ctx,m,start,end+86400,nil);if e!=nil{t.Fatal(e)}
 if incomplete.Covered||incomplete.IdentityComplete||incomplete.Days[3].Covered{t.Fatalf("uncovered day certified: %+v",incomplete)}
 m.Bulk=&BulkCheckpoint{}
 if _,e=s.auditSelfIdentity(ctx,m,start,end,nil);e==nil{t.Fatal("incomplete import was auditable")}
}
