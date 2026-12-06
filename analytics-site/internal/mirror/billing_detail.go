package mirror

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// BillingDetail is a read-only explanation, never a second billing authority.
// The actual amount always comes from the persisted quota. The computed amount
// is the basic recorded-price formula shared with CSV, not a settlement replay.
type BillingDetail struct {
	Mode string `json:"mode"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	FundingSource string `json:"funding_source,omitempty"`
	QuotaPerUnit float64 `json:"quota_per_unit"`
	CurrencyRate float64 `json:"currency_rate"`
	CurrencySymbol string `json:"currency_symbol"`
	TokensMode bool `json:"tokens_mode"`
	RecordedQuota int64 `json:"recorded_quota"`
	RecordedUSD float64 `json:"recorded_usd"`
	RecordedDisplay string `json:"recorded_display"`
	RecordedOriginalQuota *float64 `json:"recorded_original_quota,omitempty"`
	GroupRatio *float64 `json:"group_ratio,omitempty"`
	GroupSource string `json:"group_source,omitempty"`
	ModelRatio *float64 `json:"model_ratio,omitempty"`
	CompletionRatio *float64 `json:"completion_ratio,omitempty"`
	CacheRatio *float64 `json:"cache_ratio,omitempty"`
	CacheCreationRatio *float64 `json:"cache_creation_ratio,omitempty"`
	ModelPrice *float64 `json:"model_price,omitempty"`
	MatchedTier string `json:"matched_tier,omitempty"`
	Expression string `json:"expression,omitempty"`
	UsageSemantic string `json:"usage_semantic"`
	PromptTokens *int64 `json:"prompt_tokens,omitempty"`
	CompletionTokens *int64 `json:"completion_tokens,omitempty"`
	UncachedInput *int64 `json:"uncached_input,omitempty"`
	TotalInput *int64 `json:"total_input,omitempty"`
	CacheRead *int64 `json:"cache_read,omitempty"`
	CacheWrite *int64 `json:"cache_write,omitempty"`
	Lines []BillingLine `json:"lines"`
	OriginalUSD *float64 `json:"original_usd,omitempty"`
	RecomputedUSD *float64 `json:"recomputed_usd,omitempty"`
	RecomputedDisplay string `json:"recomputed_display,omitempty"`
	RecomputedQuota *float64 `json:"recomputed_quota,omitempty"`
	DifferenceQuota *float64 `json:"difference_quota,omitempty"`
}

type BillingLine struct {
	Key string `json:"key"`
	Label string `json:"label"`
	Quantity int64 `json:"quantity"`
	Unit string `json:"unit"`
	UnitPriceUSD *float64 `json:"unit_price_usd,omitempty"`
	USD float64 `json:"usd"`
	Display string `json:"display"`
}

func detailFields(r Record) map[string]any {
	d := map[string]any{}
	if e := json.Unmarshal([]byte(textValue(r["detail"])), &d); e != nil || d == nil {
		return map[string]any{}
	}
	return d
}

// Numeric presence is significant: absent values must not be mistaken for 0,
// especially a genuinely free group or a free cache-read ratio.
func billingNumber(v any) (*float64, bool) {
	var n float64
	switch x := v.(type) {
	case float64: n=x
	case float32: n=float64(x)
	case int64: n=float64(x)
	case int32: n=float64(x)
	case int: n=float64(x)
	case json.Number: var e error; n,e=x.Float64(); if e!=nil{return nil,false}
	case string: var e error; n,e=strconv.ParseFloat(x,64);if e!=nil{return nil,false}
	default:return nil,false
	}
	if math.IsNaN(n)||math.IsInf(n,0){return nil,false}
	return &n,true
}
func nonnegative(v any)*float64{n,ok:=billingNumber(v);if !ok||*n<0{return nil};return n}
func tokenCount(v any)*int64{
	n:=nonnegative(v)
	if n==nil||*n>float64(1<<53)||math.Trunc(*n)!=*n{return nil}
	i:=int64(*n);return &i
}
func valueOf(n *int64)int64{if n==nil{return 0};return *n}
func ptrFloat(n float64)*float64{return &n}
func ptrInt(n int64)*int64{return &n}

func explainBilling(r Record,c Currency) BillingDetail {
	d:=detailFields(r)
	b:=BillingDetail{
		Mode:"unavailable",Status:"unavailable",Reason:"缺少可核实的历史计费参数。",
		QuotaPerUnit:c.QuotaPerUnit,CurrencyRate:c.Rate,CurrencySymbol:c.Symbol,TokensMode:c.Tokens,
		RecordedQuota:intValue(r["quota"]),Lines:[]BillingLine{},
		FundingSource:textValue(d["billing_source"]),MatchedTier:textValue(d["matched_tier"]),
		Expression:textValue(d["billing_expression"]),UsageSemantic:"inclusive",
	}
	if c.QuotaPerUnit<=0||c.Rate<=0||math.IsNaN(c.QuotaPerUnit)||math.IsInf(c.QuotaPerUnit,0)||math.IsNaN(c.Rate)||math.IsInf(c.Rate,0){b.Reason="当前额度换算配置无效。";return b}
	b.RecordedUSD=float64(b.RecordedQuota)/c.QuotaPerUnit
	b.RecordedDisplay=c.amount(b.RecordedUSD)
	if v,ok:=billingNumber(r["original_quota"]);ok{b.RecordedOriginalQuota=v}
	b.ModelRatio=nonnegative(d["model_ratio"])
	b.CompletionRatio=nonnegative(d["completion_ratio"])
	b.CacheRatio=nonnegative(d["cache_ratio"])
	b.CacheCreationRatio=nonnegative(d["cache_creation_ratio"])
	b.ModelPrice,_=billingNumber(d["model_price"])
	b.GroupRatio=nonnegative(d["group_ratio"]);if b.GroupRatio!=nil{b.GroupSource="group"}
	if v:=nonnegative(d["user_group_ratio"]);v!=nil&&*v>0{b.GroupRatio=v;b.GroupSource="user"}
	b.PromptTokens=tokenCount(r["prompt_tokens"])
	b.CompletionTokens=tokenCount(r["completion_tokens"])
	// The persisted numeric columns default to zero. Require positive values
	// or corresponding original field presence to distinguish old missing data.
	b.CacheRead=tokenCount(d["cache_tokens"]);if b.CacheRead==nil&&intValue(r["cache_tokens"])>0{b.CacheRead=tokenCount(r["cache_tokens"])}
	b.CacheWrite=tokenCount(d["cache_creation_tokens"]);if b.CacheWrite==nil&&intValue(r["cache_creation_tokens"])>0{b.CacheWrite=tokenCount(r["cache_creation_tokens"])}
	five,one:=tokenCount(d["cache_creation_tokens_5m"]),tokenCount(d["cache_creation_tokens_1h"])
	twelve := tokenCount(d["cache_creation_tokens_12h"])
	split := valueOf(five) + valueOf(one) + valueOf(twelve)
	write:=valueOf(b.CacheWrite)
	if split>write{write=split;b.CacheWrite=ptrInt(write)}
	if normalized:=tokenCount(d["cache_write_tokens"]);normalized!=nil&&*normalized>write{b.CacheWrite=normalized;write=*normalized}
	claude,_:=d["claude"].(bool)
	semantic:=textValue(d["usage_semantic"])
	if claude||semantic=="anthropic"{b.UsageSemantic="anthropic"}else if semantic!=""&&semantic!="openai"{b.UsageSemantic="unknown"}
	if b.PromptTokens!=nil&&b.UsageSemantic!="unknown" {
		prompt:=*b.PromptTokens;read:=valueOf(b.CacheRead)
		// Use legacy New API CSV convention if cache-write absent. The source
		// normally emits cache_tokens even at zero; do not assume missing reads.
		if b.CacheRead!=nil{
			if b.UsageSemantic=="anthropic"{b.UncachedInput=ptrInt(prompt);b.TotalInput=ptrInt(prompt+read+write)
			}else if prompt>=read+write{b.UncachedInput=ptrInt(prompt-read-write);b.TotalInput=ptrInt(prompt)}
		}
	}
	if total:=tokenCount(d["input_tokens_total"]);total!=nil&&b.TotalInput!=nil&&*total!=*b.TotalInput{b.UncachedInput=nil;b.TotalInput=nil}
	if intValue(r["type"])!=2 {b.Mode="not_consumption";b.Status="not_applicable";b.Reason="该日志不是消费结算记录。";return b}
	billingMode:=textValue(d["billing_mode"])
	if d["cache_creation_tokens_12h"] != nil && twelve == nil {
		b.Reason = "12 小时缓存创建用量无效，无法可靠重算。"
		return b
	}
	switch {
	case tokenCount(d["usage_adjustment_new_quota"]) != nil:
		b.Mode = "manual_adjustment"
		b.Status = "not_applicable"
		b.Reason = "本条日志已人工调账，费用以修正后的记录额度为准。"
		b.Expression, b.MatchedTier = "", ""
		return b
	case billingMode=="tiered_expr":
		b.Mode="tiered";b.Reason="按日志中记录的命中档位与表达式展示；缺少完整冻结的表达式执行上下文，不重算结算金额。";return b
	case billingMode!=""&&billingMode!="ratio":
		b.Mode="unavailable";b.Reason="不支持的历史计费模式："+billingMode;return b
	case b.ModelPrice!=nil&&*b.ModelPrice>=0:
		b.Mode="per_call"
		if b.GroupRatio==nil{b.Reason="缺少生效倍率，无法展示按次基础费用。";return b}
		price:=*b.ModelPrice
		b.Lines=append(b.Lines,BillingLine{Key:"call",Label:"按次基础费用",Quantity:1,Unit:"call",UnitPriceUSD:&price,USD:price**b.GroupRatio,Display:c.amount(price**b.GroupRatio)})
		b.finish(price,price**b.GroupRatio)
		b.Status="partial";b.DifferenceQuota=nil;b.Reason="仅展示已记录的按次基础价格 × 生效倍率；不包含未冻结的附加参数倍率、工具费或结算调整。"
		return b
	case b.ModelPrice!=nil&&*b.ModelPrice<0:
		b.Mode="ratio"
	default:return b
	}
	if b.ModelRatio==nil||*b.ModelRatio<=0||b.GroupRatio==nil||b.UncachedInput==nil||b.CompletionTokens==nil||b.CacheRead==nil {
		b.Reason="倍率、Token 语义或缓存输入数据不完整，无法可靠重算。";return b
	}
	if *b.CompletionTokens>0&&b.CompletionRatio==nil||*b.CacheRead>0&&b.CacheRatio==nil{
		b.Reason="缺少有实际用量的输出或缓存读取倍率。";return b
	}
	if (valueOf(five)+valueOf(one) > 0 && b.UsageSemantic != "anthropic") ||
		(valueOf(twelve) > 0 && b.UsageSemantic != "inclusive") {
		b.Reason = "存在分段缓存创建用量，但当前历史语义不支持可靠拆分。"
		return b
	}
	fiveRatio, oneRatio := nonnegative(d["cache_creation_ratio_5m"]), nonnegative(d["cache_creation_ratio_1h"])
	twelveRatio := nonnegative(d["cache_creation_ratio_12h"])
	if (write-split > 0 && b.CacheCreationRatio == nil) ||
		(valueOf(five) > 0 && fiveRatio == nil) ||
		(valueOf(one) > 0 && oneRatio == nil) ||
		(valueOf(twelve) > 0 && twelveRatio == nil) {
		b.Reason = "缺少有实际用量的缓存创建倍率。"
		return b
	}
	base:=*b.ModelRatio*2 // Existing New API CSV pricing convention, USD / 1M.
	if math.IsInf(base,0){return b}
	var pre,post float64
	add:=func(key,label string,n int64,ratio *float64){
		var price *float64;var cost float64
		if ratio!=nil{price=ptrFloat(base**ratio);cost=float64(n)* *price/1e6}
		total:=cost**b.GroupRatio
		pre+=cost;post+=total
		b.Lines=append(b.Lines,BillingLine{Key:key,Label:label,Quantity:n,Unit:"million_tokens",UnitPriceUSD:price,USD:total,Display:c.amount(total)})
	}
	add("input","非缓存输入",*b.UncachedInput,ptrFloat(1))
	add("output","输出",*b.CompletionTokens,b.CompletionRatio)
	add("cache_read","缓存读取",*b.CacheRead,b.CacheRatio)
	if write-split>0||split==0{add("cache_write","缓存创建",write-split,b.CacheCreationRatio)}
	if valueOf(five) > 0 {
		add("cache_write_5m", "缓存创建 · 5 分钟", *five, fiveRatio)
	}
	if valueOf(one) > 0 {
		add("cache_write_1h", "缓存创建 · 1 小时", *one, oneRatio)
	}
	if valueOf(twelve) > 0 {
		add("cache_write_12h", "缓存创建 · 12 小时", *twelve, twelveRatio)
	}
	if math.IsNaN(pre)||math.IsInf(pre,0)||math.IsNaN(post)||math.IsInf(post,0){
		b.Lines=[]BillingLine{};b.Reason="历史倍率超出可计算范围。";return b
	}
	b.finish(pre,post)
	// Tools/media/audio and additional ratios have their own settlement rules.
	// Don't turn an incomplete base-price sum into a claim of billing error.
	extras:=false
	for _,k:=range []string{"image","web_search","file_search","audio","ws","audio_input_seperate_price","image_generation_call","has_other_ratios","has_tool_surcharges","violation_fee"}{if v,_:=d[k].(bool);v{extras=true}}
	for _,k:=range []string{"audio_input","audio_output","fee_quota"}{if v,ok:=billingNumber(d[k]);ok&&*v>0{extras=true}}
	if extras{b.Status="partial";b.DifferenceQuota=nil;b.Reason="存在额外计费项目或附加倍率；以下为可核实的 Token 基础费用，不与实际结算强行对账。"}
	return b
}

func (b *BillingDetail)finish(pre,post float64){
	quota:=post*b.QuotaPerUnit
	if math.IsNaN(quota)||math.IsInf(quota,0)||math.IsNaN(pre)||math.IsInf(pre,0)||math.IsNaN(post)||math.IsInf(post,0){b.Lines=[]BillingLine{};b.Status="unavailable";b.Reason="计算值超出有效范围。";return}
	b.OriginalUSD=ptrFloat(pre);b.RecomputedUSD=ptrFloat(post);b.RecomputedQuota=ptrFloat(quota)
	b.RecomputedDisplay=Currency{QuotaPerUnit:b.QuotaPerUnit,Rate:b.CurrencyRate,Symbol:b.CurrencySymbol,Tokens:b.TokensMode}.amount(post)
	diff:=quota-float64(b.RecordedQuota);b.DifferenceQuota=ptrFloat(diff)
	b.Status="different";b.Reason="基础公式重算与记录额度不同；可能存在取整、补算、附加费用或其他计费规则，不代表实际扣费异常。"
	if math.Abs(diff)<=1{b.Status="matched";b.Reason="基础公式与记录额度在 1 quota 取整容差内。"}
}

// Keep original CSV fields empty for non-ratio/partial/unsupported logs. For
// supported ratio logs, aggregate split cache-write lines into the old column.
func billingCSV(b BillingDetail,c Currency)(input,output,read,write,original,ratio string){
	if b.GroupRatio!=nil&&*b.GroupRatio>0{ratio=fmt.Sprintf("%.2f",*b.GroupRatio)}
	if b.Mode!="ratio"||(b.Status!="matched"&&b.Status!="different")||b.OriginalUSD==nil{return}
	var cacheWrite float64;hasWrite:=false
	for _,l:=range b.Lines{
		switch l.Key{
		case "input":input=l.Display
		case "output":output=l.Display
		case "cache_read":if l.Quantity>0&&l.UnitPriceUSD!=nil&&*l.UnitPriceUSD>0{read=l.Display}
		default:if strings.HasPrefix(l.Key,"cache_write")&&l.Quantity>0&&l.UnitPriceUSD!=nil&&*l.UnitPriceUSD>0{cacheWrite+=l.USD;hasWrite=true}
		}
	}
	if hasWrite{write=c.amount(cacheWrite)}
	original=c.amount(*b.OriginalUSD)
	return
}
