package mirror

import (
 "math"
)

// Retain only the public v1 fields. A malformed/unsupported extension is
// deliberately retained as an unavailable sentinel, never interpreted as
// a legacy single-model charge. No admin_info or provider identity is copied.
const multiModelKey = "multi_model_billing"
const maxMultiModelItems = 128
const maxExactJSONInteger = 9007199254740991

func multiInteger(v any, signed bool) (int64,bool) {
 n,ok:=v.(float64)
 if !ok||math.IsNaN(n)||math.IsInf(n,0)||math.Trunc(n)!=n||math.Abs(n)>maxExactJSONInteger||(!signed&&n<0){return 0,false}
 return int64(n),true
}
func multiNumber(v any)(float64,bool){
 n,ok:=v.(float64);return n,ok&&!math.IsNaN(n)&&!math.IsInf(n,0)&&n>=0
}
func multiText(dst,src map[string]any,keys ...string){
 for _,k:=range keys{if s:=boundedMeta(src[k],4000);s!=""{dst[k]=s}}
}
func multiNumbers(dst,src map[string]any,keys ...string){
 for _,k:=range keys{if n,ok:=multiNumber(src[k]);ok{dst[k]=n}}
}
func safeMultiModelDetail(raw any) map[string]any {
 invalid:=func()map[string]any{return map[string]any{"version":0,"status":"unavailable"}}
 b,ok:=raw.(map[string]any);if !ok{return invalid()}
 if v,ok:=multiInteger(b["version"],false);!ok||v!=1{return invalid()}
 out:=map[string]any{"version":1}
 for _,key:=range []string{"advisor_calls","executor_quota","advisor_quota","other_quota","rounding_adjustment_quota","total_quota"}{
  n,ok:=multiInteger(b[key],key=="rounding_adjustment_quota");if !ok{return invalid()};out[key]=n
 }
 if n:=out["advisor_calls"].(int64);n>maxMultiModelItems{return invalid()}
 unit,ok:=multiNumber(b["quota_per_unit"]);if !ok||unit<=0{return invalid()};out["quota_per_unit"]=unit
 multiText(out,b,"status","settlement_status")
 if reasons,ok:=b["reason_codes"].([]any);ok{
  values:=[]string{};for _,raw:=range reasons{if len(values)>=32{break};if s:=boundedMeta(raw,128);s!=""{values=append(values,s)}};out["reason_codes"]=values
 }
 rows,ok:=b["items"].([]any);if !ok||len(rows)>maxMultiModelItems{return invalid()}
 items:=make([]map[string]any,0,len(rows));ids:=map[string]bool{}
 for _,row:=range rows{
  src,ok:=row.(map[string]any);if !ok{return invalid()}
  item:=map[string]any{};multiText(item,src,"type","item_id","model","billing_mode","matched_tier","usage_source","pricing_status")
  kind,id:=textValue(item["type"]),textValue(item["item_id"])
  if (kind!="executor"&&kind!="advisor"&&kind!="other")||id==""||ids[id]{return invalid()};ids[id]=true
  for _,key:=range []string{"iteration_index","input_tokens","output_tokens","cache_read_input_tokens","cache_creation_input_tokens","cache_creation_5m_input_tokens","cache_creation_1h_input_tokens","quota"}{
   if v,present:=src[key];present&&v!=nil{n,ok:=multiInteger(v,false);if !ok{return invalid()};item[key]=n}
  }
  if p,ok:=src["pricing"].(map[string]any);ok{
   price:=map[string]any{};multiNumbers(price,p,"model_ratio","completion_ratio","cache_ratio","cache_creation_ratio","cache_creation_ratio_5m","cache_creation_ratio_1h","model_price","group_ratio")
   multiText(price,p,"expression")
   if extra,ok:=p["other_ratios"].(map[string]any);ok&&len(extra)<=32{
    factors:=map[string]any{};for k,v:=range extra{if n,ok:=multiNumber(v);ok{if label:=boundedMeta(k,128);label!=""{factors[label]=n}}};if len(factors)>0{price["other_ratios"]=factors}
   }
   item["pricing"]=price
  }
  if p,ok:=src["dynamic_pricing"].(map[string]any);ok{
   tier:=map[string]any{};multiNumbers(tier,p,"tier_index","lower_bound","input_ratio","output_ratio")
   if v,ok:=multiInteger(p["upper_bound"],true);ok{tier["upper_bound"]=v}
   if v,ok:=p["overflow"].(bool);ok{tier["overflow"]=v};item["dynamic_pricing"]=tier
  }
  items=append(items,item)
 }
 out["items"]=items
 return out
}

// Validate the persisted detail against the one authoritative request row.
// "matched" means recorded amounts conserve, not that upstream cost was
// independently verified. Missing item amounts are allowed only for pending
// usage; they never become evidence of a zero-priced call.
func explainMultiModelBilling(b *BillingDetail, raw any, c Currency) {
 b.Mode="multi_model";b.Status="unavailable";b.Reason="多模型明细缺失、损坏或版本不支持；仅展示记录金额。"
 m,ok:=raw.(map[string]any);if !ok{return}
 version,ok:=multiInteger(m["version"],false);if !ok||version!=1{return}
 unit,ok:=multiNumber(m["quota_per_unit"]);if !ok||unit<=0{return}
 total,ok:=multiInteger(m["total_quota"],false);if !ok{return}
 b.QuotaPerUnit=unit;c.QuotaPerUnit=unit;b.RecordedUSD=float64(b.RecordedQuota)/unit;b.RecordedDisplay=c.amount(b.RecordedUSD)
 b.Status="partial";b.Reason="多模型用量或结算尚待确认；不使用单模型公式重算总费用。"
 items,ok:=m["items"].([]any);if !ok||len(items)>maxMultiModelItems{return}
 var executor,advisor,other,count,executors int64;allPriced:=true
 for _,raw:=range items{
  it,ok:=raw.(map[string]any);if !ok{return}
  q,ok:=multiInteger(it["quota"],false);if !ok{allPriced=false;q=0}
  switch textValue(it["type"]){case "executor":executor+=q;executors++;case "advisor":advisor+=q;count++;case "other":other+=q;default:return}
  if executor>maxExactJSONInteger||advisor>maxExactJSONInteger||other>maxExactJSONInteger{return}
 }
 round,rOK:=multiInteger(m["rounding_adjustment_quota"],true)
 eq,eOK:=multiInteger(m["executor_quota"],false);aq,aOK:=multiInteger(m["advisor_quota"],false);oq,oOK:=multiInteger(m["other_quota"],false);calls,cOK:=multiInteger(m["advisor_calls"],false)
 if !rOK||!eOK||!aOK||!oOK||!cOK{return}
 if executors!=1||count!=calls||executor!=eq||advisor!=aq||other!=oq||executor+advisor+other+round!=total||total!=b.RecordedQuota{
  b.Status="different";b.Reason="分项额度、取整差额与主日志不一致，需管理员核对。";return
 }
 if allPriced&&m["status"]=="complete"&&m["settlement_status"]=="settled"{
  b.Status="matched";b.Reason="记录的多模型分项额度与主日志守恒；不代表上游账单已核验。"
 }
}
