package mirror

import(
 "context"
 "errors"
 "testing"
 "time"
)
func TestConsistencyRepairReplacesOnlyAuthorizedDay(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 from:=time.Date(2025,1,1,0,0,0,0,tz).Unix();to:=from+2*86400
 store,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 a:=fixtureRow(t,"common",from+1,1)
 b:=fixtureRow(t,"common",from+2,2)
 c:=fixtureRow(t,"common",from+3,3)
 other:=fixtureRow(t,"common",from+86401,4)
 m,e:=store.Apply(ctx,map[string][]Row{"common":{a.row,b.row,other.row}},nil,to,nil);if e!=nil{t.Fatal(e)}
 src:=&bulkFixture{rows:map[string][]bulkTestRow{"common":{a,c,other}}}
 report,e:=store.auditDataConsistency(ctx,m,src,from,to,nil);if e!=nil{t.Fatal(e)}
 d:=report.Days[0];if d.Missing!=1||d.LocalOnly!=1||d.PGRows!=2{t.Fatalf("audit %+v",d)}
 wrong:=d;wrong.PGRows++
 if _,e=store.repairConsistencyDay(ctx,m.ID,src,wrong,nil);!errors.Is(e,errConsistencyChanged){t.Fatalf("changed audit accepted: %v",e)}
 if store.Current().ID!=m.ID{t.Fatal("failed repair published")}
 // Same row counts and difference classes do not authorize a changed source.
 oldSource:=src.rows["common"]
 changed:=c;changed.row.RowHash="0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
 src.rows["common"]=[]bulkTestRow{a,changed,other}
 if _,e=store.repairConsistencyDay(ctx,m.ID,src,d,nil);!errors.Is(e,errConsistencyChanged){t.Fatalf("changed content accepted: %v",e)}
 if store.Current().ID!=m.ID{t.Fatal("changed source published")}
 src.rows["common"]=oldSource
 next,e:=store.repairConsistencyDay(ctx,m.ID,src,d,nil);if e!=nil{t.Fatal(e)}
 if next.ID==m.ID||next.DataAsOf!=m.DataAsOf||next.CoverageStart!=m.CoverageStart{t.Fatal("repair changed coverage or failed to publish")}
 report,e=store.auditDataConsistency(ctx,next,src,from,to,nil);if e!=nil||!report.AllMatched{t.Fatalf("post-repair %+v %v",report,e)}
 if _,e=store.Version(m.ID);e!=nil{t.Fatal("original rollback snapshot lost")}
 if _,e=store.repairConsistencyDay(ctx,m.ID,src,d,nil);!errors.Is(e,errConsistencyChanged){t.Fatalf("stale repair accepted: %v",e)}
}

func TestConsistencyJointRepairMovedIdentity(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),120*time.Second);defer cancel()
 from:=time.Date(2025,1,1,0,0,0,0,tz).Unix();to:=from+2*86400
 store,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 a:=fixtureRow(t,"common",from+1,1)
 b:=fixtureRow(t,"common",from+2,2)
 c:=fixtureRow(t,"common",from+86401,3)
 moved:=fixtureRow(t,"common",from+86402,1)
 m,e:=store.Apply(ctx,map[string][]Row{"common":{a.row,b.row,c.row}},nil,to,nil);if e!=nil{t.Fatal(e)}
 src:=&bulkFixture{rows:map[string][]bulkTestRow{"common":{b,c,moved}}}
 report,e:=store.auditDataConsistency(ctx,m,src,from,to,nil);if e!=nil{t.Fatal(e)}
 first,second:=report.Days[0],report.Days[len(kinds)]
 if _,e=store.repairConsistencyDay(ctx,m.ID,src,second,nil);!errors.Is(e,errConsistencyUnsafe){t.Fatalf("single-day move must fail: %v",e)}
 if store.Current().ID!=m.ID{t.Fatal("partial candidate published")}
 next,e:=store.repairConsistencyDays(ctx,m.ID,src,[]consistencyDay{first,second},nil);if e!=nil{t.Fatal(e)}
 report,e=store.auditDataConsistency(ctx,next,src,from,to,nil);if e!=nil||!report.AllMatched{t.Fatalf("joint repair %+v %v",report,e)}
}
