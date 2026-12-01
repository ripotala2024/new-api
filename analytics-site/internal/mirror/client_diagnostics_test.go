package mirror

import (
 "context"
 "reflect"
 "strings"
 "testing"
 "time"
)

func TestClientDiagnosticAllowlist(t *testing.T) {
 r:=Row{ID:1,CreatedAt:1795700000,Type:2,RawUsageBackfillStatus:"warning",RawOther:`{"client_info":{"user_agent":"claude-cli/2.1.266","client_name":"claude-cli","client_version":"2.1.266","sdk_version":"0.112.1","client_headers":{"Session_id":"PRIVATE_VALUE","Authorization":"PRIVATE_VALUE"}},"user_agent":"legacy","request_conversion":["OpenAI Compatible","Claude Messages",42],"error_code":"rate_limit","stage":"relay","audio":true,"audio_input":123,"subscription_remain":42,"admin_info":{"user_agent":"fallback","multi_key_index":0,"is_multi_key":true,"local_count_tokens":false,"usage_backfill":{"status":"failed","reason":"upstream_stream_abnormal","attempts":2,"upstream_stream_status":"error","upstream_stream_end_reason":"scanner_error","key":"PRIVATE_VALUE"},"upstream_key_fingerprint":"PRIVATE_VALUE","usage_reconciliation":{"status":"applied","operator_id":9,"applied_at":1795700000,"original":{"quota":50,"prompt_tokens":100,"request_body":"PRIVATE_VALUE"},"new_quota":30,"delta":-20}},"stream_status":{"end_error":"PRIVATE_VALUE","errors":["PRIVATE_VALUE"]}}`}
 if err:=r.Normalize("common","fixture",false);err!=nil{t.Fatal(err)}
 d:=detailFields(Record{"detail":r.Detail})
 for key,want:=range map[string]any{"user_agent":"claude-cli/2.1.266","client_name":"claude-cli","client_version":"2.1.266","sdk_version":"0.112.1","usage_backfill_status":"warning","usage_backfill_reason":"upstream_stream_abnormal","usage_backfill_upstream_stream_end_reason":"scanner_error","multi_key_index":float64(0),"local_count_tokens":false,"audio_input":float64(123),"subscription_remain":float64(42),"error_code":"rate_limit","usage_reconciliation_old_quota":float64(50),"usage_reconciliation_new_quota":float64(30),"usage_reconciliation_delta":float64(-20)}{
  if !reflect.DeepEqual(d[key],want){t.Fatalf("%s: got %#v want %#v",key,d[key],want)}
 }
 if !reflect.DeepEqual(d["request_conversion"],[]any{"OpenAI Compatible","Claude Messages"}){t.Fatalf("chain: %#v",d)}
 if strings.Contains(r.Detail,"PRIVATE_VALUE")||r.RawUsageBackfillStatus!=""||r.RawOther!=""{t.Fatal(r.Detail)}
}
func TestClientMetadataLegacyAndBounds(t *testing.T) {
 for _,tc:=range []struct{kind,raw,want string}{
  {"login",`{"user_agent":"Mozilla/5.0"}`,"Mozilla/5.0"},
  {"common",`{"client_info":{"user_agent":42},"user_agent":"legacy"}`,"legacy"},
  {"common",`{"admin_info":{"user_agent":"curl/1.0 Bearer secret-token"}}`,"curl/1.0 [REDACTED]"},
 }{
  r:=Row{ID:1,CreatedAt:1795700000,Type:5,RawOther:tc.raw}
  if e:=r.Normalize(tc.kind,"local",false);e!=nil{t.Fatal(e)}
  if d:=detailFields(Record{"detail":r.Detail});d["user_agent"]!=tc.want{t.Fatalf("%s: %v",tc.kind,d)}
 }
 r:=Row{ID:1,CreatedAt:1795700000,Type:2,RawOther:`{"user_agent":"`+strings.Repeat("界",3000)+`"}`}
 if e:=r.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 if n:=len([]rune(detailFields(Record{"detail":r.Detail})["user_agent"].(string)));n!=2048{t.Fatal(n)}
 r=Row{ID:1,CreatedAt:1795700000,Type:2,RawOther:`{"client_info":`}
 if e:=r.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 if detailFields(Record{"detail":r.Detail})["other_metadata_unavailable"]!=true{t.Fatal(r.Detail)}
}
func TestClientMetadataReplayAndUpstreamID(t *testing.T) {
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 start:=int64(1795700000)
 s,e:=NewStore(t.TempDir(),400,start);if e!=nil{t.Fatal(e)}
 old:=Row{ID:1,CreatedAt:start+1,Type:2,RequestID:"local-1",UpstreamRequestID:"upstream-1"}
 if e=old.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 prior,e:=s.Apply(ctx,map[string][]Row{"common":{old}},nil,start+10,nil);if e!=nil{t.Fatal(e)}
 fresh:=Row{ID:1,CreatedAt:start+1,Type:2,RequestID:"local-1",UpstreamRequestID:"upstream-1",RawOther:`{"client_info":{"user_agent":"codex-cli/1.0","client_name":"codex-cli"}}`}
 if e=fresh.Normalize("common","local",false);e!=nil{t.Fatal(e)}
 if old.RowHash==fresh.RowHash{t.Fatal("client metadata must change row hash")}
 next,e:=s.Apply(ctx,map[string][]Row{"common":{fresh}},nil,start+10,nil);if e!=nil{t.Fatal(e)}
 q:=Query{Category:"common",Start:start,End:start+10,Filters:map[string]string{"upstream_request_id":"upstream-1"}}
 page,e:=s.List(ctx,next,q,10,"");if e!=nil||page.Total!=1||len(page.Items)!=1{t.Fatalf("%+v %v",page,e)}
 if page.Items[0]["user_agent"]!="codex-cli/1.0"||page.Items[0]["upstream_request_id"]!="upstream-1"{t.Fatal(page.Items)}
 if _,ok:=page.Items[0]["detail"];ok{t.Fatal("wide detail leaked to list")}
 detail,e:=s.Detail(ctx,next,q,1,"local",1);if e!=nil||detailFields(detail)["user_agent"]!="codex-cli/1.0"{t.Fatalf("%+v %v",detail,e)}
 page,e=s.List(ctx,prior,q,10,"");if e!=nil||len(page.Items)!=1||page.Items[0]["user_agent"]!=nil{t.Fatalf("old snapshot changed: %+v %v",page,e)}
}
