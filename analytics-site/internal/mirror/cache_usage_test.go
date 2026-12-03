package mirror

import(
 "context"
 "math"
 "testing"
 "time"
)
func TestProtocolCacheRatesAndLegacyFactFallback(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 from:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 s,e:=NewStore(t.TempDir(),400,from);if e!=nil{t.Fatal(e)}
 rows:=[]Row{
  {ID:1,CreatedAt:from+1,Type:2,UserID:1,ModelName:"open",PromptTokens:100,RawOther:`{"usage_semantic":"openai","cache_tokens":60}`},
  {ID:2,CreatedAt:from+2,Type:2,UserID:1,ModelName:"claude",PromptTokens:20,RawOther:`{"claude":true,"cache_tokens":70,"cache_creation_tokens":10}`},
  {ID:3,CreatedAt:from+3,Type:5,UserID:1,ModelName:"claude",PromptTokens:1000,RawOther:`{"claude":true,"cache_tokens":10}`},
 }
 for i:=range rows{if e=rows[i].Normalize("common","local",false);e!=nil{t.Fatal(e)}}
 m,e:=s.Apply(ctx,map[string][]Row{"common":rows},nil,from+86400,nil);if e!=nil{t.Fatal(e)}
 q:=Query{Category:"common",Start:from,End:from+86400}
 check:=func(r Record){t.Helper();for k,w:=range map[string]float64{"openai_cache_hit_rate":.6,"anthropic_cache_hit_rate":.7,"cache_hit_rate":.65}{if r[k]==nil||math.Abs(floatValue(r[k])-w)>1e-9{t.Fatalf("%s %+v",k,r)}}}
 overview,e:=s.StatisticsHistory(ctx,m,q);if e!=nil{t.Fatal(e)};check(overview)
 rank,e:=s.RankingBundle(ctx,m,q,50);if e!=nil{t.Fatal(e)};check(rank["user"].Items[0])
 unknown:=Row{ID:4,CreatedAt:from+4,Type:2,UserID:1,PromptTokens:10,ModelName:"unknown"}
 if e=unknown.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 m,e=s.Apply(ctx,map[string][]Row{"common":{unknown}},nil,from+86400,nil);if e!=nil{t.Fatal(e)}
 got,e:=s.StatisticsHistory(ctx,m,q);if e!=nil{t.Fatal(e)}
 if got["cache_hit_rate"]!=nil||intValue(got["cache_usage_unknown_rows"])!=1{t.Fatalf("unknown usage silently treated as known %+v",got)}
}
