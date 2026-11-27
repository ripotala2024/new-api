package mirror
import("bytes";"context";"encoding/csv";"strings";"testing";"time")
func TestStoreQueryAndDelta(t *testing.T){
 start:=time.Date(2026,11,26,0,0,0,0,tz).Unix();ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 s,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 rows:=[]Row{{ID:1,CreatedAt:start+1,Type:5,RequestID:"r",UserID:1,Username:"alice",ChannelID:1,ModelName:"m",RawOther:"{\"status_code\":429}",IP:"192.0.2.1"},{ID:2,CreatedAt:start+86401,Type:2,RequestID:"r",UserID:1,Username:"alice",ChannelID:2,ModelName:"m",Quota:10,PromptTokens:100,RawOther:"{\"cache_tokens\":20,\"group_ratio\":2}"},{ID:3,CreatedAt:start+86402,Type:2,UserID:2,Username:"bob",ModelName:"m2",Quota:5},{ID:4,CreatedAt:start+86403,Type:1,UserID:1,Username:"alice"}}
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=s.Apply(ctx,map[string][]Row{"common":rows},map[string]Progress{},start+86410,nil);if e!=nil{t.Fatal(e)}
 q,e:=Resolve(m,Query{Category:"common",Start:start,End:start+86410});if e!=nil{t.Fatal(e)}
 page,e:=s.List(ctx,m,q,2,"");if e!=nil||page.Total!=4||len(page.Items)!=2||page.NextCursor==""{t.Fatalf("%+v %v",page,e)}
 next,e:=s.List(ctx,m,q,2,page.NextCursor);if e!=nil||len(next.Items)!=2||intValue(next.Items[0]["id"])!=2{t.Fatalf("%+v %v",next,e)}
 stats,e:=s.Statistics(ctx,m,q);if e!=nil||intValue(stats["quota"])!=15||intValue(stats["total"])!=2||intValue(stats["unknown_count"])!=1{t.Fatalf("%+v %v",stats,e)}
 bundle,e:=s.RankingBundle(ctx,m,q,20);if e!=nil{t.Fatal(e)};if len(bundle)!=5||intValue(bundle["user"].Items[0]["quota"])!=10||intValue(bundle["user"].Items[0]["error_count"])!=0{t.Fatalf("%+v",bundle)}
 ips,e:=s.ErrorIPs(ctx,m,q,"429");if e!=nil||len(ips)!=1{t.Fatalf("%+v %v",ips,e)}
 filtered:=q;filtered.Filters=map[string]string{"type":"2","request_id":"not-the-error"}
 errorRows,e:=s.ErrorLogs(ctx,m,filtered,"429","192.0.2.1");if e!=nil||len(errorRows)!=1{t.Fatalf("%+v %v",errorRows,e)}
 event,e:=s.ErrorDetail(ctx,m,filtered,"429","192.0.2.1",1,"local",1);if e!=nil||intValue(event["id"])!=1{t.Fatalf("%+v %v",event,e)}
 if _,e=s.ErrorDetail(ctx,m,filtered,"429","192.0.2.2",1,"local",1);e==nil{t.Fatal("error detail escaped selected IP")}
 if _,e=s.Detail(ctx,m,filtered,1,"local",1);e==nil{t.Fatal("normal list detail ignored filters")}
 var b bytes.Buffer;if e=s.Export(ctx,m,q,&b,Currency{QuotaPerUnit:500000,Rate:1,Symbol:"$"});e!=nil{t.Fatal(e)}
 out,e:=csv.NewReader(strings.NewReader(strings.TrimPrefix(b.String(),"\ufeff"))).ReadAll();if e!=nil||len(out)!=5||len(out[0])!=24{t.Fatalf("CSV: %v %v",out,e)}
 r:=Row{ID:2,CreatedAt:q.Start+86401,Type:2,RequestID:"r",UserID:1,Username:"alice",ChannelID:2,ModelName:"m",Quota:30};if e=r.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 newer,e:=s.Apply(ctx,map[string][]Row{"common":{r}},map[string]Progress{},m.DataAsOf+120,nil);if e!=nil{t.Fatal(e)}
 stats,e=s.Statistics(ctx,newer,q);if e!=nil||intValue(stats["quota"])!=35{t.Fatalf("%+v %v",stats,e)}
 old,e:=s.Statistics(ctx,m,q);if e!=nil||intValue(old["quota"])!=15{t.Fatalf("%+v %v",old,e)}
 reloaded,e:=NewStore(s.Root,400,q.Start);if e!=nil||reloaded.Current().ID!=newer.ID{t.Fatalf("reload: %v",e)}
}
func TestSanitization(t *testing.T){
 r:=Row{ID:1,CreatedAt:1795700000,Type:2,RawOther:"{\"api_key\":\"secret\",\"cache_tokens\":10,\"admin_info\":{\"key\":\"secret\"}}",Content:"Authorization: Bearer sk-abcdefghijklmno"}
 if e:=r.Normalize("common","local",true);e!=nil{t.Fatal(e)}
 if strings.Contains(r.Detail,"secret")||strings.Contains(r.Detail,"sk-")||r.RawOther!=""||r.Content!=""||r.CacheTokens!=10{t.Fatalf("%+v",r)}
}
