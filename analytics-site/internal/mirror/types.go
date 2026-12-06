// Package mirror implements the isolated, explicitly enabled mirror-test
// service. It never writes source PostgreSQL and has no New API integration.
package mirror

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"unicode"
	"unicode/utf8"
	"strings"
	"time"
)

const RuleVersion = "mirror-test-v1"
// Source page row cap; ordinary Once keeps its smaller 500/250/100 limits.
const MaxBatchRows = 10000
const MaxBatchBytes = 4_000_000
var kinds=[]string{"common","login","drawing","task"}
var tz = time.FixedZone("Asia/Shanghai",8*3600) // modern New API timestamps only

type Cursor struct {
	Stamp int64 `json:"stamp"`
	ID int64 `json:"id"`
}
type Progress struct {
	New Cursor `json:"new"`
	Repair Cursor `json:"repair"`
	RepairEnd int64 `json:"repair_end"`
	History Cursor `json:"history"`
	HistoryEnd int64 `json:"history_end"`
	HistoryCheckedAt int64 `json:"history_checked_at"`
	AsOf int64 `json:"as_of"`
	HandoffFrom int64 `json:"handoff_from,omitempty"`
 // Native exclusive cursor at the beginning of the observed empty suffix.
 EmptyTail Cursor `json:"empty_tail,omitempty"`
 LastCreatedAt int64 `json:"last_created_at,omitempty"`
}
type Row struct {
	ID int64 `json:"id"`
	Site string `json:"site"`
	SourceID int64 `json:"source_id"`
	CreatedAt int64 `json:"created_at"`
	SubmitTime int64 `json:"submit_time"`
	UpdatedAt int64 `json:"updated_at"`
	UserID int64 `json:"user_id"`
	Username string `json:"username"`
	TokenID int64 `json:"token_id"`
	TokenName string `json:"token_name"`
	GroupName string `json:"group_name"`
	ModelName string `json:"model_name"`
	ChannelID int64 `json:"channel_id"`
	ChannelName string `json:"channel_name"`
	Type int `json:"type"`
	Quota int64 `json:"quota"`
	PromptTokens int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	UseTime *float64 `json:"use_time"`
	FrtMS *float64 `json:"frt_ms"`
	IsStream bool `json:"is_stream"`
	StreamError *bool `json:"stream_error"`
	IP string `json:"ip"`
	RequestID string `json:"request_id"`
	UpstreamRequestID string `json:"upstream_request_id"`
	LoginMethod string `json:"login_method"`
	MjID string `json:"mj_id"`
	TaskID string `json:"task_id"`
	Platform string `json:"platform"`
	Status string `json:"status"`
	Action string `json:"action"`
	CacheTokens int64 `json:"cache_tokens"`
	CacheCreationTokens int64 `json:"cache_creation_tokens"`
	OriginalQuota float64 `json:"original_quota"`
	StatusCode *int `json:"status_code"`
	Detail string `json:"detail"`
	RowHash string `json:"row_hash"`
	RawOther string `json:"other,omitempty"`
	RawUsageBackfillStatus string `json:"usage_backfill_status,omitempty"`
	Content string `json:"content,omitempty"`
	RawDetail map[string]any `json:"raw_detail,omitempty"`
 // PG JSON null cannot be represented by the existing RequestID string.
 // This transient bit is consumed by Normalize before hashing.
 legacyRequestIDNull bool
 legacyLogSite string
 legacyLogSourceID int64
}

var secretPattern=regexp.MustCompile("(?i)(bearer[[:space:]]+[^[:space:]]+|sk-[A-Za-z0-9_-]{12,}|(api[_ -]?key|authorization|password|cookie|access[_ -]?token)[[:space:]]*[:=][[:space:]]*[^[:space:],;]+)")
func scrub(s string)string{
	s=secretPattern.ReplaceAllString(s,"[REDACTED]")
	if len([]rune(s))>4000{s=string([]rune(s)[:4000])+"…"}
	return s
}
func number(m map[string]any,k string)float64{
	if n,ok:=m[k].(float64);ok{return n}
	return 0
}
// Preserve bounded, explicitly named identification scalars. Never copy the
// client_headers map, arbitrary admin_info, session IDs or upstream credentials.
var clientDetailKeys = [...]string{"user_agent", "client_name", "client_version", "sdk_version"}

func boundedMeta(value any, maxRunes int) string {
	raw, ok := value.(string)
	if !ok { return "" }
	raw = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) { return ' ' }
		return r
	}, raw))
	raw = scrub(raw)
	if runes := []rune(raw); len(runes) > maxRunes { raw = string(runes[:maxRunes]) }
	return raw
}

func addClientDetail(dst, other map[string]any) {
	client, _ := other["client_info"].(map[string]any)
	admin, _ := other["admin_info"].(map[string]any)
	for _, key := range clientDetailKeys {
		maxRunes := 256
		if key == "user_agent" { maxRunes = 2048 }
		v := boundedMeta(client[key], maxRunes)
		if v == "" { v = boundedMeta(other[key], maxRunes) }
		if key == "user_agent" && v == "" { v = boundedMeta(admin[key], maxRunes) }
		if v != "" { dst[key] = v }
	}
}

// Selected diagnostic fields are scalar or bounded string arrays, not
// unrestricted copies of source structures. Free-form errors stay behind
// the existing text opt-in.
func addDiagnosticDetail(dst, other map[string]any, columnStatus string, includeText bool) {
	if chain, ok := other["request_conversion"].([]any); ok {
		out := []string{}
		for _, entry := range chain {
			if len(out) >= 16 { break }
			if v := boundedMeta(entry,128); v != "" { out = append(out,v) }
		}
		if len(out)>0 { dst["request_conversion"] = out }
	}
	admin, _ := other["admin_info"].(map[string]any)
	for _, key := range []string{"is_multi_key","multi_key_index","local_count_tokens","usage_backfilled_from_upstream","token_dept_id","auth_token_status","user_status","auth_department_status","reconciliation_quota_per_unit"} {
		switch v := admin[key].(type) {
		case bool,float64: dst[key] = v
		case string: if s:=boundedMeta(v,128);s!=""{dst[key]=s}
		}
	}
	if backfill,ok:=admin["usage_backfill"].(map[string]any);ok {
		for _,key:=range []string{"status","reason","source","attempts","elapsed_ms","checked_at","upstream_stream_abnormal","upstream_stream_status","upstream_stream_end_reason"} {
			switch v:=backfill[key].(type) {
			case bool,float64:dst["usage_backfill_"+key]=v
			case string:if s:=boundedMeta(v,256);s!=""{dst["usage_backfill_"+key]=s}
			}
		}
	}
	// Only accounting scalars from the source log audit, never original
	// receipt JSON or the full main-database reconciliation record.
	for _, audit := range []struct {name string; keys []string}{
		{"usage_reconciliation", []string{"status","operator_id","applied_at","new_quota","delta"}},
		{"usage_adjustment", []string{"operator_id","applied_at","amount_usd","quota_per_unit","old_quota","new_quota","old_input_tokens","new_input_tokens","old_cache_tokens","new_cache_tokens","old_cache_creation_tokens","new_cache_creation_tokens"}},
	} {
		if record,ok:=admin[audit.name].(map[string]any);ok {
			for _,key:=range audit.keys{
				switch v:=record[key].(type){
				case float64:dst[audit.name+"_"+key]=v
				case string:if s:=boundedMeta(v,128);s!=""{dst[audit.name+"_"+key]=s}
				}
			}
			if audit.name=="usage_reconciliation"{
				if original,ok:=record["original"].(map[string]any);ok{
					for _,key:=range []string{"quota","prompt_tokens","completion_tokens","cache_tokens","cache_creation_tokens"}{
						if v,ok:=original[key].(float64);ok{dst["usage_reconciliation_old_"+key]=v}
					}
				}
			}
		}
	}
	// The materialized source status is authoritative when present.
	if v:=boundedMeta(columnStatus,32);v!=""{dst["usage_backfill_status"]=v}
	if !includeText { return }
	if stream,ok:=other["stream_status"].(map[string]any);ok {
		if v:=boundedMeta(stream["end_error"],2048);v!=""{dst["stream_end_error"]=v}
		if errors,ok:=stream["errors"].([]any);ok{
			out:=[]string{}
			for _,item:=range errors{if len(out)>=8{break};if v:=boundedMeta(item,512);v!=""{out=append(out,v)}}
			if len(out)>0{dst["stream_errors"]=out}
		}
	}
	for _,key:=range []string{"reason","reject_reason"}{if v:=boundedMeta(other[key],1024);v!=""{dst[key]=v}}
}

func safeDetail(r *Row,includeText bool,legacy ...string)error{
	m:=map[string]any{}
 if len(legacy)>0{
  addLegacyRequestIdentity(m,r,legacy[0])
  m["_log_wire_site"]=r.legacyLogSite;m["_log_wire_source_id"]=r.legacyLogSourceID
 }
	var other map[string]any
	if err:=json.Unmarshal([]byte(r.RawOther),&other);err!=nil && strings.TrimSpace(r.RawOther)!=""{
		// Source other is deliberately bounded. A truncated/invalid JSON
		// record must not silently look like complete metadata.
		other=nil
		m["other_metadata_unavailable"]=true
	}
	addClientDetail(m,other)
	// Explicit scalar allowlist, not arbitrary request/response/headers/private_data.
	for _,k:=range []string{"cache_tokens","cache_creation_tokens","cache_creation_tokens_5m","cache_creation_tokens_1h","cache_creation_tokens_12h","cache_creation_ratio_5m","cache_creation_ratio_1h","cache_creation_ratio_12h","cache_write_tokens","input_tokens_total","upstream_input_usage","model_ratio","completion_ratio","group_ratio","user_group_ratio","cache_ratio","cache_creation_ratio","model_price","usage_semantic","claude","upstream_model_name","frt","billing_mode","billing_source","matched_tier","reasoning_effort","status_code","subscription_plan_title","subscription_id","subscription_consumed","subscription_pre_consumed","subscription_post_delta","wallet_quota_deducted","request_path","request_method","usage_backfill_status","error_type","error_code","stage","channel_type","is_model_mapped","is_system_prompt_overwritten","is_task","task_id","pre_consumed_quota","actual_quota","billing_preference","subscription_plan_id","subscription_total","subscription_used","subscription_remain","ws","audio","audio_input","audio_output","text_input","text_output","audio_ratio","audio_completion_ratio","violation_fee","violation_fee_code","violation_fee_marker","fee_quota","image","image_ratio","image_output","web_search","web_search_call_count","web_search_price","file_search","file_search_call_count","file_search_price","audio_input_seperate_price","audio_input_token_count","audio_input_price","image_generation_call","image_generation_call_price"} {
		switch v:=other[k].(type){case float64,bool:m[k]=v;case string:m[k]=scrub(v)}
	}
	addDiagnosticDetail(m,other,r.RawUsageBackfillStatus,includeText)
	if surcharges, ok := other["tool_surcharges"].([]any); ok && len(surcharges) > 0 {
		m["has_tool_surcharges"] = true
	}
	// Preserve only narrowly scoped diagnostic and pricing metadata. Never
	// persist arbitrary admin_info, upstream key data, headers or stream errors.
	if other["billing_mode"]=="tiered_expr" {
		if raw,ok:=other["expr_b64"].(string);ok&&len(raw)<=8192{
			if decoded,e:=base64.StdEncoding.DecodeString(raw);e==nil&&utf8.Valid(decoded){m["billing_expression"]=scrub(string(decoded))}
		}
	}
	if admin,ok:=other["admin_info"].(map[string]any);ok{
		if route,ok:=admin["use_channel"].([]any);ok{
			ids:=[]int64{}
			for _,entry:=range route{
				if len(ids)>=32{break}
				switch v:=entry.(type){
				case string:if n,e:=strconv.ParseInt(v,10,64);e==nil&&n>0{ids=append(ids,n)}
				case float64:if n:=tokenCount(v);n!=nil&&*n>0{ids=append(ids,*n)}
				}
			}
			if len(ids)>0{m["route_channels"]=ids}
		}
		if pricing,ok:=admin["reconciliation_pricing"].(map[string]any);ok{
			for _,key:=range []string{"OtherRatios","other_ratios"}{if ratios,ok:=pricing[key].(map[string]any);ok&&len(ratios)>0{m["has_other_ratios"]=true}}
		}
		if v,ok:=admin["billing_settlement_status"].(string);ok{m["billing_settlement_status"]=scrub(v)}
	}
	if stream,ok:=other["stream_status"].(map[string]any);ok{
		for _,key:=range []string{"status","end_reason"}{if v,ok:=stream[key].(string);ok{m["stream_"+key]=scrub(v)}}
		if v,ok:=stream["error_count"].(float64);ok{m["stream_error_count"]=v}
	}
	for _,k:=range []string{"progress","code","submit_time","start_time","finish_time","status","state","action","platform","fail_reason","upstream_model_name","origin_model_name","image_url","video_url","prompt","description"}{
		switch v:=r.RawDetail[k].(type){
		case float64,bool:m[k]=v
		case string:
			if k=="prompt"||k=="description"||k=="fail_reason" {if includeText{m[k]=scrub(v)};continue}
			// Media URLs may embed credentials; do not persist or proxy them in this beta.
			if k=="image_url"||k=="video_url"{m[k+"_available"]=v!="";continue}
			m[k]=scrub(v)
		}
	}
	if len(legacy)>0&&r.Type==5{addArchivedErrorMetadata(m,r)}
	if includeText && r.Content!=""{m["content"]=scrub(r.Content)}
	r.CacheTokens=int64(number(other,"cache_tokens"))
	r.CacheCreationTokens=int64(number(other,"cache_creation_tokens"))
	r.OriginalQuota=0
	if r.Type==2 {
		r.OriginalQuota=float64(r.Quota)
		ratio:=number(other,"user_group_ratio")
		if ratio<=0{ratio=number(other,"group_ratio")}
		if ratio>0{r.OriginalQuota=float64(r.Quota)/ratio}
	}
	if v,ok:=other["status_code"].(float64);ok{n:=int(v);r.StatusCode=&n}
	detail,err:=json.Marshal(m);if err!=nil{return err}
	r.Detail=string(detail)
	r.RawOther="";r.RawUsageBackfillStatus="";r.Content="";r.RawDetail=nil
	return nil
}
func (r *Row) Normalize(kind,localSite string,includeText bool)error{
	if r.ID<=0||r.UserID<0||r.SourceID<0{return errors.New("invalid row identity")}
	if kind=="drawing"{
		// Source classic drawing API uses millisecond submit_time.
		r.SubmitTime/=1000
		r.CreatedAt=r.SubmitTime
	}else if kind=="task"{r.CreatedAt=r.SubmitTime}
	if r.CreatedAt<946684800||r.CreatedAt>4102444800{return errors.New("source timestamp outside supported modern epoch range")}
	if kind=="common"{
		if r.Type==7{return errors.New("legacy login type excluded")}
  r.legacyLogSite=r.Site;r.legacyLogSourceID=r.SourceID
		r.Site=strings.TrimSpace(r.Site)
		if r.SourceID==0{r.SourceID=r.ID;if r.Site==""{r.Site=localSite}}
		if r.Site==""{return errors.New("archive site missing")}
	}else{r.Site=localSite;r.SourceID=r.ID}
	// Capture the original identity before normalizing it for the Portal.
 rawID:=r.RequestID
 r.RequestID=strings.TrimSpace(rawID)
 if kind=="common"{
  if err:=safeDetail(r,includeText,rawID);err!=nil{return err}
 }else if err:=safeDetail(r,includeText);err!=nil{return err}
 r.legacyRequestIDNull=false
 r.RowHash=""
	data,err:=json.Marshal(r);if err!=nil{return err}
	hash:=sha256.Sum256(data);r.RowHash=hex.EncodeToString(hash[:])
	return nil
}

func day(epoch int64)string{return time.Unix(epoch,0).In(tz).Format("2006-01-02")}
func todayStart(now time.Time)int64{n:=now.In(tz);return time.Date(n.Year(),n.Month(),n.Day(),0,0,0,0,tz).Unix()}
func kindValid(kind string)bool{for _,k:=range kinds{if k==kind{return true}};return false}
func quote(s string)string{return "'"+strings.ReplaceAll(s,"'","''")+"'"}
func newID(seq int64)string{return fmt.Sprintf("mirror-%019d",seq)}
