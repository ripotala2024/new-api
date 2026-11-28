package mirror

import (
 "encoding/json"
 "testing"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)
func TestAdminHistoricalCacheWindowIdentity(t *testing.T){
 start:=time.Date(2024,10,1,0,0,0,0,tz).Unix()
 m:=Manifest{Manifest:snapshot.Manifest{ID:newID(1),SchemaVersion:1,RuleVersion:RuleVersion,Timezone:"Asia/Shanghai",Files:[]snapshot.File{{Path:"immutable/"+newID(1)+"/common/2024-10-01/rows.parquet",Rows:1,SHA256:"fact"},{Path:"immutable/"+newID(1)+"/rank-state/2024-10-01/state-v2-a.parquet",Rows:1,SHA256:"state"}}},CoverageStart:start,DataAsOf:start+86400+100}
 q:=Query{SnapshotID:m.ID,Category:"common",Start:start,End:start+86400}
 c:=&ResultCache{prefix:"test:"}
 key:=func(m Manifest,shape string)string{return c.key(adminCacheQuery(m,q,shape),shape)}
 next:=m;next.ID=newID(2);next.DataAsOf+=120
 next.Files=append(append([]snapshot.File(nil),m.Files...),snapshot.File{Path:"immutable/"+next.ID+"/common/2024-10-02/rows.parquet",Rows:1,SHA256:"today"})
 for _,shape:=range []string{overviewHistoryShape,bundleWarmShape,"log-count"}{if key(m,shape)!=key(next,shape){t.Fatalf("unrelated date invalidated %s",shape)}}
 if key(m,recentRateShape)==key(next,recentRateShape){t.Fatal("live metrics did not advance")}
 next.Files[0].SHA256="correction"
 for _,shape:=range []string{overviewHistoryShape,bundleWarmShape,"log-count"}{if key(m,shape)==key(next,shape){t.Fatalf("affected day reused %s",shape)}}
 raw,e:=mergeOverviewJSON([]byte(`{"quota":9007199254740993,"total":1}`),[]byte(`{"rpm":7,"tpm":8}`));if e!=nil{t.Fatal(e)}
 var got map[string]json.RawMessage;if e=json.Unmarshal(raw,&got);e!=nil||string(got["quota"])!="9007199254740993"||string(got["rpm"])!="7"{t.Fatalf("merged %s %v",raw,e)}
}
func TestDailyWarmCompleteCoveredDates(t *testing.T){
 end:=time.Date(2024,11,1,12,0,0,0,tz).Unix()
 midnight:=todayStart(time.Unix(end,0))
 m:=Manifest{Manifest:snapshot.Manifest{ID:newID(1)},CoverageStart:midnight-61*86400+1,DataAsOf:end}
 days:=historicalDayQueries(m);if len(days)!=60||days[0].End!=midnight||days[59].Start!=midnight-60*86400{t.Fatalf("unexpected days %d",len(days))}
 m.CoverageStart=midnight-3*86400+1
 if len(historicalDayQueries(m))!=2{t.Fatal("partial date warmed")}
 m.Bulk=&BulkCheckpoint{};if len(historicalDayQueries(m))!=0{t.Fatal("unfinished import warmed")}
}
