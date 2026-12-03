package mirror

import (
 "path/filepath"
 "strings"
)
const cacheUsageColumns="openai_input_tokens,openai_cache_read_tokens,anthropic_input_tokens,anthropic_cache_read_tokens,cache_usage_unknown_rows"

// Normalize the existing recorded usage semantic, never infer it from a
// model name. Legacy New API GenerateTextOtherInfo always emits cache_tokens
// and sets claude=true for Claude Messages. Unknown/malformed or inconsistent
// rows are counted rather than silently treated as zero cache hits.
func cacheUsageRows(base string)string{
 js:=func(k string)string{return "TRY(json_extract_string(detail,'$."+k+"'))"}
 num:=func(k string)string{return "TRY_CAST("+js(k)+" AS BIGINT)"}
 read:= "coalesce("+num("cache_tokens")+",CASE WHEN cache_tokens>0 THEN cache_tokens ELSE NULL END)"
 write:="greatest(coalesce(cache_creation_tokens,0),coalesce("+num("cache_creation_tokens")+",0),coalesce("+num("cache_write_tokens")+",0),coalesce("+num("cache_creation_tokens_5m")+",0)+coalesce("+num("cache_creation_tokens_1h")+",0))"
 semantic:="CASE WHEN "+js("usage_semantic")+"='anthropic' THEN 'anthropic' WHEN "+js("usage_semantic")+"='openai' THEN 'openai' WHEN coalesce("+js("usage_semantic")+",'')<>'' THEN 'unknown' WHEN "+js("claude")+"='true' THEN 'anthropic' WHEN "+js("cache_tokens")+" IS NOT NULL THEN 'openai' ELSE 'unknown' END"
 typed:="SELECT *,("+read+") AS usage_read,("+write+") AS usage_write,("+semantic+") AS usage_protocol,"+num("input_tokens_total")+" AS usage_recorded_total FROM "+base
 totals:="SELECT *,CASE WHEN usage_protocol='anthropic' THEN CAST(prompt_tokens AS HUGEINT)+usage_read+usage_write WHEN usage_protocol='openai' THEN CAST(prompt_tokens AS HUGEINT) ELSE NULL END AS usage_total FROM ("+typed+")"
 valid:="coalesce(type=2 AND usage_protocol IN ('anthropic','openai') AND prompt_tokens>=0 AND usage_read>=0 AND usage_write>=0 AND usage_total>=CAST(usage_read AS HUGEINT)+usage_write AND usage_total<=9223372036854775807 AND (usage_recorded_total IS NULL OR usage_recorded_total=usage_total),false)"
 checked:="SELECT *,("+valid+") AS usage_valid FROM ("+totals+")"
 return "(SELECT *,CAST(CASE WHEN usage_valid AND usage_protocol='openai' THEN usage_total ELSE 0 END AS BIGINT) AS openai_input_tokens,CAST(CASE WHEN usage_valid AND usage_protocol='openai' THEN usage_read ELSE 0 END AS BIGINT) AS openai_cache_read_tokens,CAST(CASE WHEN usage_valid AND usage_protocol='anthropic' THEN usage_total ELSE 0 END AS BIGINT) AS anthropic_input_tokens,CAST(CASE WHEN usage_valid AND usage_protocol='anthropic' THEN usage_read ELSE 0 END AS BIGINT) AS anthropic_cache_read_tokens,CAST(CASE WHEN type=2 AND NOT usage_valid THEN 1 ELSE 0 END AS BIGINT) AS cache_usage_unknown_rows FROM ("+checked+"))"
}
func cacheUsageSums(filter string)string{
 out:=[]string{}
 for _,k:=range strings.Split(cacheUsageColumns,","){out=append(out,"CAST(coalesce(sum("+k+")"+filter+",0) AS BIGINT) AS "+k)}
 return strings.Join(out,",")
}
func applyCacheRates(r Record){
 ratio:=func(read,total float64)any{if total<=0||read<0||read>total{return nil};return read/total}
 a,b:=floatValue(r["openai_cache_read_tokens"]),floatValue(r["openai_input_tokens"])
 c,d:=floatValue(r["anthropic_cache_read_tokens"]),floatValue(r["anthropic_input_tokens"])
 r["openai_cache_hit_rate"]=ratio(a,b);r["anthropic_cache_hit_rate"]=ratio(c,d)
 if intValue(r["cache_usage_unknown_rows"])>0{r["cache_hit_rate"]=nil}else{r["cache_hit_rate"]=ratio(a+c,b+d)}
}
func currentDerivedFile(kind,path string)bool{
 name:=filepath.Base(path)
 switch kind{case "rank-state":return strings.HasPrefix(name,"state-v3-");case "overview-state":return strings.HasPrefix(name,"state-v2-")}
 return false
}
func hasCurrentDerivedDay(m Manifest,kind,date string)bool{
 found:=false
 for _,f:=range m.Files{k,d,ok:=pathKindDay(f.Path);if !ok||k!=kind||d!=date{continue};if !currentDerivedFile(k,f.Path){return false};found=true}
 return found
}
