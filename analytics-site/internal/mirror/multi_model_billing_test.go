package mirror

import (
 "encoding/json"
 "strings"
 "testing"
)

const multiModelFixture = `{"version":1,"status":"complete","settlement_status":"settled","advisor_calls":2,"executor_quota":100,"advisor_quota":201,"other_quota":5,"rounding_adjustment_quota":-1,"total_quota":305,"quota_per_unit":500000,"items":[{"type":"executor","item_id":"main","model":"sonnet","input_tokens":60,"output_tokens":20,"quota":100,"pricing":{"model_ratio":1,"private_key":"secret-in-pricing"}},{"type":"advisor","item_id":"adv1","model":"opus","input_tokens":30,"output_tokens":10,"quota":100,"served_model":"private-model","provider":"secret-provider"},{"type":"advisor","item_id":"adv2","model":"opus","input_tokens":40,"output_tokens":11,"quota":101},{"type":"other","item_id":"tools","quota":5}],"admin_info":{"api_key":"secret-in-admin"}}`

func TestMultiModelMirrorSanitizesAndExplainsWithoutDoubleCharging(t *testing.T){
 r:=Row{ID:1,CreatedAt:1795700000,Type:2,Quota:305,RawOther:`{"multi_model_billing":`+multiModelFixture+`}`}
 if err:=safeDetail(&r,false);err!=nil{t.Fatal(err)}
 for _,s:=range []string{"secret-in-pricing","private-model","secret-provider","secret-in-admin","served_model","admin_info"}{if strings.Contains(r.Detail,s){t.Fatalf("private field in detail: %s",s)}}
 b:=explainBilling(Record{"type":2,"quota":305,"detail":r.Detail},Currency{QuotaPerUnit:1000000,Rate:1,Symbol:"$"})
 if b.Mode!="multi_model"||b.Status!="matched"||b.QuotaPerUnit!=500000||b.RecordedUSD!=305.0/500000||b.RecomputedUSD!=nil||len(b.Lines)!=0{t.Fatalf("unexpected explanation: %+v",b)}
 input,output,read,write,original,_:=billingCSV(b,usd)
 if input!=""||output!=""||read!=""||write!=""||original!=""{t.Fatal("multi-model record exposed a misleading scalar CSV formula")}
}
func TestMultiModelMirrorUnknownAndPending(t *testing.T){
 for _,tc:=range []struct{raw,status string}{
  {`{"version":99}`,"unavailable"},
  {strings.Replace(multiModelFixture,`"settlement_status":"settled"`,`"settlement_status":"pending"`,1),"partial"},
  {strings.Replace(multiModelFixture,`"total_quota":305`,`"total_quota":306`,1),"different"},
 }{
  var raw any;if err:=json.Unmarshal([]byte(tc.raw),&raw);err!=nil{t.Fatal(err)}
  detail,err:=json.Marshal(map[string]any{multiModelKey:safeMultiModelDetail(raw),"model_ratio":2,"group_ratio":1});if err!=nil{t.Fatal(err)}
  b:=explainBilling(Record{"type":2,"quota":305,"detail":string(detail)},usd)
  if b.Mode!="multi_model"||b.Status!=tc.status||b.RecomputedUSD!=nil{t.Fatalf("want %s, got %+v",tc.status,b)}
 }
}
