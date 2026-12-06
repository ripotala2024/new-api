package mirror

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)
var usd = Currency{QuotaPerUnit:500000,Rate:1,Symbol:"$"}
func billingFixture(detail string)Record{
	return Record{"type":int64(2),"quota":int64(7623),"original_quota":float64(7623),"prompt_tokens":int64(8759),"completion_tokens":int64(937),"cache_tokens":int64(6043),"cache_creation_tokens":int64(0),"detail":detail}
}
const standardDetail=`{"model_ratio":2,"model_price":-1,"completion_ratio":4,"cache_ratio":0.1,"cache_tokens":6043,"group_ratio":1}`
func closeFloat(t *testing.T,got *float64,want float64){
	t.Helper();if got==nil||math.Abs(*got-want)>1e-8{t.Fatalf("got %v want %.9f",got,want)}
}
func TestBillingPreviewAndCSVParity(t *testing.T){
	r:=billingFixture(standardDetail)
	b:=explainBilling(r,usd)
	if b.RecordedDisplay!="$0.015246"||b.Status!="different"||b.Mode!="ratio"||*b.UncachedInput!=2716||len(b.Lines)!=4{t.Fatalf("%+v",b)}
	closeFloat(t,b.RecomputedUSD,0.0282732)
	closeFloat(t,b.RecomputedQuota,14136.6)
	closeFloat(t,b.DifferenceQuota,6513.6)
	row:=csvRow(r,usd)
	if row[12]!=b.RecordedDisplay||row[13]!="$0.010864"||row[14]!="$0.014992"||row[15]!="$0.002417"||row[17]!=b.RecomputedDisplay{t.Fatalf("%v",row)}
}
func TestBillingAnthropicSplitAndSpecialGroup(t *testing.T){
	r:=Record{"type":2,"quota":102,"prompt_tokens":100,"completion_tokens":10,"detail":`{"usage_semantic":"anthropic","model_ratio":1,"model_price":-1,"completion_ratio":2,"cache_tokens":40,"cache_ratio":0.1,"cache_creation_tokens":50,"cache_creation_tokens_5m":20,"cache_creation_tokens_1h":30,"cache_creation_ratio_5m":1.25,"cache_creation_ratio_1h":2,"group_ratio":1,"user_group_ratio":0.5}`}
	b:=explainBilling(r,usd)
	if b.UsageSemantic!="anthropic"||b.GroupSource!="user"||*b.UncachedInput!=100||*b.TotalInput!=190||len(b.Lines)!=5{t.Fatalf("%+v",b)}
	closeFloat(t,b.RecomputedQuota,104.5)
	free:=billingFixture(strings.Replace(standardDetail,`"group_ratio":1`,`"group_ratio":0`,1));f:=explainBilling(free,usd)
	closeFloat(t,f.RecomputedUSD,0);closeFloat(t,f.OriginalUSD,0.0282732)
}
func TestBillingMissingAndOtherModes(t *testing.T){
	cases:=[]struct{detail,mode,status string}{
		{`{}`,"unavailable","unavailable"},
		{`{"model_ratio":2,"model_price":-1,"cache_tokens":6043}`,"ratio","unavailable"},
		{`{"model_ratio":2,"model_price":-1,"cache_tokens":6043,"group_ratio":1,"completion_ratio":4}`,"ratio","unavailable"},
		{`{"model_price":0.01,"group_ratio":2}`,"per_call","partial"},
		{`{"model_price":-1,"model_ratio":2,"billing_mode":"tiered_expr","matched_tier":"standard"}`,"tiered","unavailable"},
		{strings.TrimSuffix(standardDetail,"}")+`,"web_search":true}`,"ratio","partial"},
		{strings.TrimSuffix(standardDetail,"}")+`,"audio":true,"audio_input":50}`,"ratio","partial"},
		{strings.TrimSuffix(standardDetail,"}")+`,"ws":true}`,"ratio","partial"},
	}
	for _,tc:=range cases{b:=explainBilling(billingFixture(tc.detail),usd);if b.Mode!=tc.mode||b.Status!=tc.status||b.DifferenceQuota!=nil{t.Fatalf("%+v",b)}}
	b:=explainBilling(billingFixture(strings.TrimSuffix(standardDetail,"}")+`,"billing_source":"subscription"}`),usd)
	if b.FundingSource!="subscription"||b.Mode!="ratio"{t.Fatalf("%+v",b)}
	r:=billingFixture(standardDetail);r["type"]=5
	if b:=explainBilling(r,usd);b.Status!="not_applicable"||len(b.Lines)!=0{t.Fatalf("%+v",b)}
}
func TestDetailNewFieldsAreExplicitlyBounded(t *testing.T){
	r:=Row{ID:1,CreatedAt:1795700000,Type:2,RawOther:`{"expr_b64":"dGllcigxKQ==","billing_mode":"tiered_expr","admin_info":{"use_channel":["1","2","not-a-channel"],"key":"SECRET_VALUE","reconciliation_pricing":{"OtherRatios":{"foo":2}}},"stream_status":{"status":"error","end_reason":"timeout","end_error":"Bearer secret"},"api_key":"SECRET_VALUE","web_search":true}`}
	if e:=r.Normalize("common","demo",false);e!=nil{t.Fatal(e)}
	if !strings.Contains(r.Detail,`"billing_expression":"tier(1)"`)||!strings.Contains(r.Detail,`"route_channels":[1,2]`)||!strings.Contains(r.Detail,`"stream_end_reason":"timeout"`)||strings.Contains(r.Detail,"SECRET_VALUE")||strings.Contains(r.Detail,"not-a-channel")||strings.Contains(r.Detail,"Bearer"){t.Fatal(r.Detail)}
}

func TestBillingOpenAI12hWritesUseRecordedRate(t *testing.T) {
	raw := `{"usage_semantic":"openai","model_price":-1,"model_ratio":1,"group_ratio":1,"completion_ratio":2,"cache_tokens":100,"cache_ratio":0.1,"cache_creation_tokens":300,"cache_creation_ratio":1.25,"cache_creation_tokens_12h":200,"cache_creation_ratio_12h":2.5}`
	row := Row{ID: 1, CreatedAt: 1795700000, Type: 2, RawOther: raw}
	if err := row.Normalize("common", "demo", false); err != nil {
		t.Fatal(err)
	}
	record := Record{"type": 2, "quota": 1435, "prompt_tokens": 1000, "completion_tokens": 100, "detail": row.Detail}
	b := explainBilling(record, usd)
	require.Equal(t, "matched", b.Status)
	require.NotNil(t, b.RecomputedQuota)
	assert.Equal(t, 1435.0, *b.RecomputedQuota)
	require.Len(t, b.Lines, 5)
	assert.Equal(t, "cache_write_12h", b.Lines[4].Key)
	assert.EqualValues(t, 200, b.Lines[4].Quantity)
	require.NotNil(t, b.Lines[4].UnitPriceUSD)
	assert.Equal(t, 5.0, *b.Lines[4].UnitPriceUSD)
	_, _, _, cacheWrite, _, _ := billingCSV(b, usd)
	assert.Equal(t, "$0.001250", cacheWrite)

	record["detail"] = strings.Replace(row.Detail, `"cache_creation_ratio_12h":2.5,`, "", 1)
	b = explainBilling(record, usd)
	assert.Equal(t, "unavailable", b.Status)
	assert.Nil(t, b.RecomputedQuota)
}

func TestBillingPreviewRecognizesManualAdjustmentAndToolSurcharge(t *testing.T) {
	withSurcharge := strings.TrimSuffix(standardDetail, "}") + `,"tool_surcharges":[{"name":"TOOL_DATA_PRIVATE","count":2,"price":1}]}`
	row := Row{ID: 1, CreatedAt: 1795700000, Type: 2, RawOther: withSurcharge}
	require.NoError(t, row.Normalize("common", "demo", false))
	assert.Contains(t, row.Detail, `"has_tool_surcharges":true`)
	assert.NotContains(t, row.Detail, "TOOL_DATA_PRIVATE")
	b := explainBilling(billingFixture(row.Detail), usd)
	assert.Equal(t, "partial", b.Status)
	assert.Nil(t, b.DifferenceQuota)

	row.RawOther = `{"billing_mode":"tiered_expr","expr_b64":"dGllcigxKQ==","matched_tier":"original","admin_info":{"usage_adjustment":{"new_quota":0}}}`
	require.NoError(t, row.Normalize("common", "demo", false))
	record := billingFixture(row.Detail)
	record["quota"] = 0
	b = explainBilling(record, usd)
	assert.Equal(t, "manual_adjustment", b.Mode)
	assert.Equal(t, "not_applicable", b.Status)
	assert.Equal(t, "$0.000000", b.RecordedDisplay)
	assert.Empty(t, b.Expression)
	assert.Empty(t, b.Lines)
	assert.Nil(t, b.RecomputedQuota)
}
