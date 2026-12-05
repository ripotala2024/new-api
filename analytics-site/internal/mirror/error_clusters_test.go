package mirror

import "testing"

func TestErrorFingerprint(t *testing.T){
 tests:=[]struct{raw,want string}{
  {"status_code=503, No available providers (cch_session_id: sess_mxafg45e_bdd24c29349b)","status_code=503, No available providers"},
  {"status_code=503, No available providers (cch_session_id: sess_other)","status_code=503, No available providers"},
  {"status_code=429, Rate limit 10","status_code=429, Rate limit 10"},
  {"status_code=429, Rate limit 100","status_code=429, Rate limit 100"},
  {"status_code=503, No available providers (tenant: production)","status_code=503, No available providers (tenant: production)"},
  {"status_code=503, No available providers (cch_session_id: sess_x) retry","status_code=503, No available providers (cch_session_id: sess_x) retry"},
 }
 for _,tt:=range tests{if got:=errorFingerprint(tt.raw);got!=tt.want{t.Errorf("fingerprint %q != %q",got,tt.want)}}
 if cleanableErrorFingerprint("token [REDACTED]")||cleanableErrorFingerprint("truncated…"){t.Fatal("unsafe fingerprint accepted")}
}
func TestErrorClusterCounts(t *testing.T){
 groups:=map[string]errorCluster{}
 for _,row:=range []struct{raw string;stamp int64}{{"status_code=503, No available providers (cch_session_id: sess_one)",20},{"status_code=503, No available providers (cch_session_id: sess_two)",10},{"status_code=429, Rate limit",30}}{
  if e:=addErrorCluster(groups,row.raw,row.stamp);e!=nil{t.Fatal(e)}
 }
 a:=groups["status_code=503, No available providers"]
 if len(groups)!=2||a.Count!=2||a.First!=10||a.Last!=20||a.Status!="503"||!a.Cleanable{t.Fatalf("wrong cluster: %+v",a)}
}
