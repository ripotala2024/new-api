package mirror

import(
 "encoding/json"
 "math"
 "reflect"
 "testing"
)

func TestRankWirePreservesUnsafeIntegers(t *testing.T){
 row:=Record{
  "prompt_tokens":int64(9007199254740993),
  "completion_tokens":int64(9007199254740991),
  "cache_tokens":int64(math.MaxInt64),
  "cache_creation_tokens":int64(0),
  "quota":int64(math.MinInt64),
  "user_id":int64(9007199254740992),
  "token_id":"9007199254740993",
  "channel_id":int64(42),
  "request_count":int64(9007199254740993),
  "error_count":int64(0),
  "avg_use_time":1.25,
  "original_quota":12.5,
  "error_rate":0.01,
  "username":"9007199254740993",
 }
 page:=RankPage{Items:[]Record{row},Total:1}
 old,e:=json.Marshal(page);if e!=nil{t.Fatal(e)}
 wire,e:=rankWireJSON("ranking:user:50:0:",old);if e!=nil{t.Fatal(e)}
 fresh,e:=marshalCacheResult("ranking:user:50:0:",page);if e!=nil{t.Fatal(e)}
 if string(wire)!=string(fresh){t.Fatalf("legacy/fresh mismatch: %s vs %s",wire,fresh)}
 var got RankPage
 if e=json.Unmarshal(wire,&got);e!=nil{t.Fatal(e)}
 want:=Record{"prompt_tokens":"9007199254740993","completion_tokens":float64(9007199254740991),"cache_tokens":"9223372036854775807","cache_creation_tokens":float64(0),"quota":"-9223372036854775808","user_id":"9007199254740992","token_id":"9007199254740993","channel_id":float64(42),"request_count":"9007199254740993","error_count":float64(0),"avg_use_time":1.25,"original_quota":12.5,"error_rate":0.01,"username":"9007199254740993"}
 if got.Total!=1||len(got.Items)!=1||!reflect.DeepEqual(got.Items[0],want){t.Fatalf("got %+v want %+v",got,want)}
 if row["prompt_tokens"]!=int64(9007199254740993){t.Fatal("mutated ranking calculation")}
 again,e:=rankWireJSON("ranking:user:50:0:",wire);if e!=nil||string(again)!=string(wire){t.Fatalf("not idempotent: %s %v",again,e)}
 bundle:=map[string]RankPage{};for _,d:=range dimensions{bundle[d]=page}
 b,e:=marshalCacheResult("rankings::50:0:",bundle);if e!=nil{t.Fatal(e)}
 var views map[string]RankPage
 if e=json.Unmarshal(b,&views);e!=nil{t.Fatal(e)}
 for _,d:=range dimensions{if !reflect.DeepEqual(views[d].Items,got.Items){t.Fatalf("%s: %+v",d,views[d])}}
 same,e:=rankWireJSON("statistics",old);if e!=nil||string(same)!=string(old){t.Fatal("non-ranking result changed")}
}

func TestRankWireOrdinaryAndEmptyPages(t *testing.T){
 for _,raw:=range []string{
  `{"items":[],"total":0}`,
  `{"items":null,"total":0}`,
  `{"items":[{"prompt_tokens":123,"completion_tokens":9007199254740991,"cache_tokens":null,"cache_creation_tokens":0,"original_quota":12.25}],"total":1}`,
 }{
  b,e:=rankWireJSON("ranking:token:50:0:",[]byte(raw))
  if e!=nil||string(b)!=raw{t.Fatalf("%s: %s %v",raw,b,e)}
 }
 for _,raw:=range []string{`null`,`{}`,`{"items":{}}`,`{"items":[null]}`}{
  if _,e:=rankWireJSON("ranking:user:50:0:",[]byte(raw));e==nil{t.Fatalf("accepted malformed cache %s",raw)}
 }
}

func TestRankTokenIDExactRequest(t *testing.T){
 for _,raw:=range []string{`9007199254740993`,`"9007199254740993"`}{
  var id rankTokenID
  if e:=json.Unmarshal([]byte(raw),&id);e!=nil||int64(id)!=9007199254740993{t.Fatalf("%s: %d %v",raw,id,e)}
 }
 for _,raw:=range []string{`"9223372036854775808"`,`9.5`,`"bad"`,`true`}{
  var id rankTokenID
  if e:=json.Unmarshal([]byte(raw),&id);e==nil{t.Fatalf("accepted %s",raw)}
 }
}
