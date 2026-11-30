package mirror

import(
 "context"
 "errors"
 "testing"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/config"
 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)

func TestRestoreTailProbeRewindsOnlyAffectedKinds(t *testing.T){
 start:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 end:=start+3*86400
 m:=Manifest{Manifest:snapshot.Manifest{ID:"old"},CoverageStart:start,DataAsOf:end,Progress:map[string]Progress{}}
 for _,k:=range kinds{m.Progress[k]=Progress{New:Cursor{Stamp:end*specs[k].Scale},AsOf:end}}
 old:=fixtureRow(t,"common",start+100,1)
 missed:=fixtureRow(t,"common",start+86400+100,2)
 drawing:=fixtureRow(t,"drawing",start+2*86400+100,3)
 p:=m.Progress["common"];p.EmptyTail=old.cursor;p.LastCreatedAt=old.row.CreatedAt;m.Progress["common"]=p
 anchors:=[]restoreAnchor{{Kind:"common",ID:old.row.ID,CreatedAt:old.row.CreatedAt}}
 source:=&bulkFixture{rows:map[string][]bulkTestRow{"common":{old,missed},"drawing":{drawing}}}
 next,replay,e:=probeRestoreTails(context.Background(),m,source,anchors)
 if e!=nil{t.Fatal(e)}
 if len(replay)!=2||next.DataAsOf!=start{t.Fatalf("rewind %+v %+v",next.Progress,replay)}
 if next.Progress["common"].New!=(Cursor{Stamp:start+100})||next.Progress["drawing"].New!=(Cursor{Stamp:start*1000}){t.Fatal("native rewind incorrect")}
 for _,k:=range []string{"login","task"}{if next.Progress[k].AsOf!=end||next.Progress[k].New!=m.Progress[k].New{t.Fatalf("idle kind rewound: %s",k)}}
 if m.DataAsOf!=end||m.Progress["common"].New.Stamp!=end{t.Fatal("source manifest modified")}
 from,to,e:=catchupWindow(next,end+120)
 if e!=nil||from!=start||to<=end{t.Fatalf("catchup skipped rewound coverage: %d %d %v",from,to,e)}
}

func TestRestoreTailLegacyAndProbeFailure(t *testing.T){
 start:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 end:=start+86400
 m:=Manifest{Manifest:snapshot.Manifest{ID:"legacy"},CoverageStart:start,DataAsOf:end,Progress:map[string]Progress{}}
 for _,k:=range kinds{m.Progress[k]=Progress{New:Cursor{Stamp:end*specs[k].Scale},AsOf:end}}
 old:=fixtureRow(t,"common",start+10,1)
 missed:=fixtureRow(t,"common",start+20,2)
 // The first empty scan after an upgrade may start too late. The actual
 // local last record must remain the conservative earlier boundary.
 p:=m.Progress["common"];p.EmptyTail=Cursor{Stamp:end-100};m.Progress["common"]=p
 anchors:=[]restoreAnchor{{Kind:"common",ID:1,CreatedAt:old.row.CreatedAt}}
 src:=&bulkFixture{rows:map[string][]bulkTestRow{"common":{old}}}
 next,replay,e:=probeRestoreTails(context.Background(),m,src,anchors)
 if e!=nil||len(replay)!=0||next.DataAsOf!=end{t.Fatalf("real idle source rewound: %+v %v",replay,e)}
 src.rows["common"]=[]bulkTestRow{old,missed}
 next,replay,e=probeRestoreTails(context.Background(),m,src,anchors)
 if e!=nil||len(replay)!=1||next.DataAsOf!=start+10{t.Fatalf("legacy gap not found: %+v %v",replay,e)}
 src.onPull=func(string,string,Cursor,int64,int)error{return errors.New("PG unavailable")}
 next,replay,e=probeRestoreTails(context.Background(),m,src,anchors)
 if e==nil||len(replay)!=0||next.DataAsOf!=m.DataAsOf{t.Fatal("probe failure treated as confirmed empty")}
}

func TestRestoreTailReplayWritesMissingRowsExactlyOnce(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),120*time.Second);defer cancel()
 start:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 end:=start+3*86400
 store,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 old:=fixtureRow(t,"common",start+100,1)
 missed:=fixtureRow(t,"common",start+86400+100,2)
 progress:=map[string]Progress{}
 for _,k:=range kinds{progress[k]=Progress{New:Cursor{Stamp:end*specs[k].Scale},AsOf:end,HistoryCheckedAt:end}}
 m,e:=store.Apply(ctx,map[string][]Row{"common":{old.row}},progress,end,nil);if e!=nil{t.Fatal(e)}
 src:=&bulkFixture{rows:map[string][]bulkTestRow{"common":{old,missed}}}
 anchors,e:=store.restoreAnchors(ctx,m);if e!=nil{t.Fatal(e)}
 rewound,replay,e:=probeRestoreTails(ctx,m,src,anchors);if e!=nil||len(replay)!=1{t.Fatalf("probe %+v %v",replay,e)}
 if _,e=store.Apply(ctx,nil,rewound.Progress,rewound.DataAsOf,nil);e!=nil{t.Fatal(e)}
 cfg:=config.Config{SyncIntervalSeconds:120,CorrectionSeconds:300,IOBytesPerSecond:4000000,DuckDBMemoryMB:400,Threads:1,DuckDBSpillMB:256,Timezone:"Asia/Shanghai"}
 syncer:=NewSyncer(store,Source{},cfg,30)
 clock:=func()time.Time{return time.Unix(end+122,0)}
 for i:=0;i<2;i++{
  final,e:=syncer.once(ctx,src,clock);if e!=nil{t.Fatal(e)}
  n,e:=store.CountLogs(ctx,final,Query{Category:"common",Start:start,End:end})
  if e!=nil||n!=2||final.DataAsOf<end{t.Fatalf("replay %d: count=%d coverage=%d error=%v",i,n,final.DataAsOf,e)}
 }
}
