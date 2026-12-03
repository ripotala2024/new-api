package mirror

import (
 "context"
 "errors"
 "testing"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

func TestRestoreTrustedWindowCutsBothEnds(t *testing.T){
 from:=time.Date(2026,10,1,0,0,0,0,tz).Unix()
 start:=from+86400
 until:=time.Date(2026,11,22,0,0,0,0,tz).Unix()
 end:=time.Date(2026,11,30,0,0,0,0,tz).Unix()
 m:=Manifest{Manifest:snapshot.Manifest{ID:newID(1),Files:[]snapshot.File{
  {Path:"immutable/"+newID(1)+"/common/2026-10-01/rows.parquet",Rows:1},
  {Path:"immutable/"+newID(1)+"/common/2026-10-02/rows.parquet",Rows:1},
  {Path:"immutable/"+newID(1)+"/rank-state/2026-11-21/state.parquet",Rows:1},
  {Path:"immutable/"+newID(1)+"/task/2026-11-22/rows.parquet",Rows:1},
 }},CoverageStart:from,DataAsOf:end,Progress:map[string]Progress{}}
 n,e:=restoreTrustedRange(m,start,until)
 if e!=nil||n.CoverageStart!=start||n.DataAsOf!=until||len(n.Files)!=2||len(m.Files)!=4{t.Fatalf("crop %+v %v",n,e)}
 for _,kind:=range kinds{p:=n.Progress[kind];if p.New.Stamp!=until*specs[kind].Scale||p.AsOf!=until||p.HandoffFrom!=until{t.Fatalf("bad %s cursor %+v",kind,p)}}
 if _,e=restoreTrustedRange(m,start+1,until);!errors.Is(e,errRestoreTrustInvalid){t.Fatal("accepted partial start")}
 r:=[]restorePGRange{{Kind:"common",FirstNative:start+100,FirstSecond:start+100,LastSecond:end}}
 p:=restorePreflightView("/stage",m,"original","target",r)
 if p.SuggestedFromDate!="2026-10-02"||p.Ranges[0].BackupFirstDay!="2026-10-01"{t.Fatalf("preflight %+v",p)}
 r[0].FirstNative+=86400
 if p.RetentionToken==restoreRetentionToken(m.ID,"target",r){t.Fatal("retention change not detected")}
}
func TestRestoreWindowAnchorsExcludeExpiredPrefix(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 from:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 start:=from+86400;until:=from+4*86400
 store,e:=NewStore(t.TempDir(),256,from);if e!=nil{t.Fatal(e)}
 store.setBudget(EngineBudget{MemoryMB:256,Threads:1,SpillMB:8192})
 rows:=[]Row{fixtureRow(t,"common",from+1,1).row,fixtureRow(t,"common",start+1,2).row,fixtureRow(t,"common",start+86401,3).row,fixtureRow(t,"common",start+2*86400+1,4).row}
 progress:=map[string]Progress{}
 for _,k:=range kinds{progress[k]=Progress{New:Cursor{Stamp:until*specs[k].Scale},AsOf:until}}
 m,e:=store.applyWithCoverage(ctx,map[string][]Row{"common":rows},progress,until,nil,nil,applyOptions{Budget:store.Budget(),DeferRank:true});if e!=nil{t.Fatal(e)}
 ranges:=map[string]restorePGRange{"common":{Kind:"common",FirstSecond:start,FirstNative:start,LastSecond:until-1}}
 anchors,e:=store.restoreWindowAnchors(ctx,m,ranges)
 if e!=nil||len(anchors)<2{t.Fatalf("anchors %+v %v",anchors,e)}
 for _,a:=range anchors{if a.ID==1||a.CreatedAt<start{t.Fatal("expired anchor selected")}}
 if store.Current().ID!=m.ID{t.Fatal("anchor check modified snapshot")}
 ranges["common"]=restorePGRange{Kind:"common",Empty:true}
 if _,e=store.restoreWindowAnchors(ctx,m,ranges);!errors.Is(e,errRestoreNoOverlap){t.Fatalf("empty source accepted %v",e)}
}
