package mirror

import(
 "context"
 "testing"
 "time"
)
func TestDataConsistencyDetectsEqualCountDifferentRows(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 from:=time.Date(2025,1,1,0,0,0,0,tz).Unix();to:=from+86400
 store,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 a:=fixtureRow(t,"common",from+1,1)
 b:=fixtureRow(t,"common",from+2,2)
 c:=fixtureRow(t,"common",from+3,3)
 changed:=fixtureRow(t,"common",from+1,1)
 changed.row.Quota=999
 // The fixture's row hash represents changed normalized source content.
 changed.row.RowHash="0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
 m,e:=store.Apply(ctx,map[string][]Row{"common":{a.row,b.row}},nil,to,nil);if e!=nil{t.Fatal(e)}
 src:=&bulkFixture{rows:map[string][]bulkTestRow{"common":{changed,c}}}
 result,e:=store.auditDataConsistency(ctx,m,src,from,to,nil);if e!=nil{t.Fatal(e)}
 if len(result.Days)!=4||result.AllMatched{t.Fatalf("unexpected result %+v",result)}
 d:=result.Days[0]
 if d.PGRows!=2||d.LocalRows!=2||d.Missing!=1||d.LocalOnly!=1||d.Changed!=1||!d.Covered{t.Fatalf("incorrect difference %+v",d)}
 if store.Current().ID!=m.ID{t.Fatal("audit mutated snapshot")}
 src.rows["common"]=[]bulkTestRow{a,b}
 result,e=store.auditDataConsistency(ctx,m,src,from,to,nil);if e!=nil||!result.AllMatched{t.Fatalf("expected match: %+v %v",result,e)}
}
