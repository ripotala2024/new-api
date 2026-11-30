package mirror
import("context";"testing";"time"; "github.com/stretchr/testify/require")
func TestFilterOptionsLiteralSubstring(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 from:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 s,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 rows:=[]Row{{ID:1,CreatedAt:from+1,Type:2,UserID:12,Username:"Alice",TokenID:23,TokenName:"Token_A",ChannelID:42,ChannelName:"Claude Direct"},{ID:2,CreatedAt:from+2,Type:2,TokenName:"TokenBA"},{ID:3,CreatedAt:from+86401,Type:2,UserID:12,Username:"Alice",TokenID:23,TokenName:"Token_A"}}
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=s.Apply(ctx,map[string][]Row{"common":rows},nil,from+2*86400,nil);if e!=nil{t.Fatal(e)}
 q:=Query{Category:"common",Start:from,End:m.DataAsOf}
 out,e:=s.filterOptions(ctx,m,q,"token_name","token_");if e!=nil{t.Fatal(e)}
 if len(out.Items)!=1||out.Items[0]!="Token_A"{t.Fatalf("literal fuzzy result %+v",out)}
 if _,e=s.filterOptions(ctx,m,q,"ip","");e==nil{t.Fatal("unapproved suggestion column")}
 out,e=s.filterOptions(ctx,m,q,"user_id","ali")
 require.NoError(t,e)
 require.Equal(t,[]filterChoice{{Value:"12",Label:"Alice · ID 12"}},out.Choices)
 out,e=s.filterOptions(ctx,m,q,"token_id","23")
 require.NoError(t,e)
 require.Equal(t,[]filterChoice{{Value:"23",Label:"Token_A · ID 23"}},out.Choices)
 for _,term:=range []string{"42","claude"}{
  out,e=s.filterOptions(ctx,m,q,"channel_id",term)
  require.NoError(t,e)
  require.Equal(t,[]filterChoice{{Value:"42",Label:"Claude Direct · ID 42"}},out.Choices)
 }
}
