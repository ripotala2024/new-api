package mirror

import (
 "errors"
 "testing"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

func TestRestoreTrustedPrefixRewindsEmptyScansAndDropsUntrustedTail(t *testing.T){
 from:=time.Date(2026,11,1,0,0,0,0,tz).Unix()
 cutoff:=time.Date(2026,11,28,0,0,0,0,tz).Unix()
 scanned:=cutoff+2*86400+3600
 m:=Manifest{Manifest:snapshot.Manifest{ID:newID(1),Files:[]snapshot.File{
  {Path:"immutable/"+newID(1)+"/common/2026-11-27/rows.parquet",Rows:10},
  {Path:"immutable/"+newID(1)+"/rank-state/2026-11-27/state.parquet",Rows:10},
  {Path:"immutable/"+newID(1)+"/common/2026-11-28/rows.parquet",Rows:5},
  {Path:"immutable/"+newID(1)+"/overview-state/2026-11-30/state.parquet",Rows:1},
  {Path:"immutable/"+newID(1)+"/task/2026-11-29/rows.parquet",Rows:1},
 }},CoverageStart:from,DataAsOf:scanned,Progress:map[string]Progress{}}
 for _,kind:=range kinds{m.Progress[kind]=Progress{New:Cursor{Stamp:scanned*specs[kind].Scale},AsOf:scanned}}
 next,e:=restoreTrustedPrefix(m,cutoff)
 if e!=nil{t.Fatal(e)}
 if next.DataAsOf!=cutoff||len(next.Files)!=2||len(m.Files)!=5||m.DataAsOf!=scanned{t.Fatalf("prefix/old manifest changed: %+v",next)}
 for _,kind:=range kinds{p:=next.Progress[kind];if p.AsOf!=cutoff||p.New!=(Cursor{Stamp:cutoff*specs[kind].Scale})||p.HandoffFrom!=cutoff{t.Fatalf("%s bad rewind %+v",kind,p)}}
 for _,bad:=range []int64{from,cutoff+1,scanned+86400}{if _,e:=restoreTrustedPrefix(m,bad);!errors.Is(e,errRestoreTrustInvalid){t.Fatalf("accepted invalid cutoff %d: %v",bad,e)}}
}
func TestPreRestoreVersionsCannotBeUsed(t *testing.T){
 old:=Manifest{Manifest:snapshot.Manifest{ID:"old"},Sequence:10}
 next:=Manifest{Manifest:snapshot.Manifest{ID:"new"},Sequence:20,RestoreFloorSequence:20}
 store:=&Store{active:next,versions:map[string]Manifest{"old":old,"new":next},verified:map[string]bool{"old":true,"new":true}}
 if _,e:=store.Version("old");e==nil{t.Fatal("untrusted parent still queryable or rollbackable")}
 if _,e:=store.Version("new");e!=nil{t.Fatal(e)}
}
