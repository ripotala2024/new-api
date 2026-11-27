// Package mirror implements the isolated, explicitly enabled mirror-test
// service. It never writes source PostgreSQL and has no New API integration.
package mirror

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const RuleVersion = "mirror-test-v1"
const MaxBatchRows = 1000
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
	Content string `json:"content,omitempty"`
	RawDetail map[string]any `json:"raw_detail,omitempty"`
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
func safeDetail(r *Row,includeText bool)error{
	m:=map[string]any{}
	var other map[string]any
	_ = json.Unmarshal([]byte(r.RawOther),&other)
	// Explicit scalar allowlist, not arbitrary request/response/headers/private_data.
	for _,k:=range []string{"cache_tokens","cache_creation_tokens","cache_creation_tokens_5m","cache_creation_tokens_1h","model_ratio","completion_ratio","group_ratio","user_group_ratio","cache_ratio","cache_creation_ratio","model_price","usage_semantic","claude","upstream_model_name","frt","billing_mode","billing_source","matched_tier","reasoning_effort","status_code","subscription_plan_title","subscription_id","subscription_consumed","request_path","usage_backfill_status"} {
		switch v:=other[k].(type){case float64,bool:m[k]=v;case string:m[k]=scrub(v)}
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
	r.RawOther="";r.Content="";r.RawDetail=nil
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
		r.Site=strings.TrimSpace(r.Site)
		if r.SourceID==0{r.SourceID=r.ID;if r.Site==""{r.Site=localSite}}
		if r.Site==""{return errors.New("archive site missing")}
	}else{r.Site=localSite;r.SourceID=r.ID}
	r.RequestID=strings.TrimSpace(r.RequestID)
	if err:=safeDetail(r,includeText);err!=nil{return err}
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
