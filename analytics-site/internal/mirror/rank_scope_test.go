package mirror

import(
 "context"
 "testing"
 "time"
)
func TestScopedModelRankingKeepsCrossGroupRetry(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 from:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 s,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 g:="group ' one";channel:="old channel"
 rows:=[]Row{
  {ID:1,CreatedAt:from+1,Type:5,UserID:1,RequestID:"retry",GroupName:g,ChannelID:7,ChannelName:channel,ModelName:"first"},
  {ID:2,CreatedAt:from+86401,Type:2,UserID:1,RequestID:"retry",GroupName:"other",ChannelID:8,ChannelName:"next",ModelName:"second",Quota:10},
  {ID:3,CreatedAt:from+86402,Type:2,UserID:1,RequestID:"different",GroupName:"other",ChannelID:7,ChannelName:"new channel name",ModelName:"third",Quota:20},
 }
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=s.Apply(ctx,map[string][]Row{"common":rows},nil,from+2*86400,nil);if e!=nil{t.Fatal(e)}
 q:=Query{Category:"common",Start:from,End:from+2*86400}
 for _,tc:=range []struct{dim string;scope rankScope}{{"group-model",rankScope{GroupName:&g}},{"channel-model",rankScope{ChannelID:7,ChannelName:&channel}}}{
  got,e:=s.RankingPageScoped(ctx,m,q,tc.dim,50,0,tc.scope);if e!=nil{t.Fatal(e)}
  if got.Total!=1||len(got.Items)!=1||got.Items[0]["model_name"]!="first"||intValue(got.Items[0]["retry_success_count"])!=1||intValue(got.Items[0]["error_count"])!=0{t.Fatalf("%s %+v",tc.dim,got)}
 }
 if _,e=s.RankingPageScoped(ctx,m,q,"channel-model",50,0,rankScope{ChannelID:7});e==nil{t.Fatal("missing exact channel name accepted")}
}
