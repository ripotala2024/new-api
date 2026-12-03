package mirror
import("context";"reflect";"testing";"time";"github.com/QuantumNous/new-api/analytics-site/internal/snapshot")
func TestDailyStateAndBoundaryMerge(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),45*time.Second);defer cancel()
 start:=time.Date(2026,11,25,0,0,0,0,tz).Unix()
 s,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 rows:=[]Row{
 {ID:1,CreatedAt:start+86399,Type:5,RequestID:"r",UserID:1,Username:"alice",ChannelID:1,ModelName:"m"},
 {ID:2,CreatedAt:start+86401,Type:2,RequestID:"r",UserID:1,Username:"alice",ChannelID:2,ModelName:"m",Quota:12},
 {ID:3,CreatedAt:start+86402,Type:5,UserID:1,Username:"alice",ChannelID:3,ModelName:"m"},
 {ID:4,CreatedAt:start+172801,Type:2,UserID:2,Username:"bob",ChannelID:2,ModelName:"m",Quota:5},
 }
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=s.Apply(ctx,map[string][]Row{"common":rows},map[string]Progress{},start+172810,nil);if e!=nil{t.Fatal(e)}
 q:=Query{SnapshotID:m.ID,Category:"common",Start:start+86390,End:start+172810}
 _,days,boundary:=s.rankInput(m,q);if days!=1||boundary!=2{t.Fatalf("days=%d boundary=%d",days,boundary)}
 mixed,e:=s.RankingBundle(ctx,m,q,50);if e!=nil{t.Fatal(e)}
 legacy:=m;legacy.Files=[]snapshot.File{};for _,f:=range m.Files{k,_,_:=pathKindDay(f.Path);if k!="rank-state"{legacy.Files=append(legacy.Files,f)}}
 raw,e:=s.RankingBundle(ctx,legacy,q,50);if e!=nil{t.Fatal(e)}
 if !reflect.DeepEqual(mixed,raw){t.Fatalf("mixed %+v differs from raw %+v",mixed,raw)}
 if intValue(mixed["user"].Items[0]["request_count"])!=2||intValue(mixed["user"].Items[0]["error_count"])!=1{t.Fatalf("request state mismatch: %+v",mixed)}
 q.Filters=map[string]string{"channel_id":"1"}
 filtered,e:=s.RankingBundle(ctx,m,q,50);if e!=nil{t.Fatal(e)}
 if intValue(filtered["channel"].Items[0]["retry_success_count"])!=1{t.Fatalf("cross-channel state: %+v",filtered)}
}
