package dto

// LogBatchItem 是一条待写入的归档日志，字段与 model.Log 对齐。
//
// 与 model.Log 的差异及原因：
//   - 不含 Id：主键由目标库自增，源站主键无意义（源/目标库自增序列各自独立）。
//   - 不含 ChannelName：该列在 model.Log 上是 gorm:"->" 只读投影，由 channel 表反查得出，不可写入。
//   - Site 必填：归档日志的来源站标识，与 RequestId 共同构成幂等键。
type LogBatchItem struct {
	UserId            int    `json:"user_id"`
	CreatedAt         int64  `json:"created_at"`
	Type              int    `json:"type"`
	Content           string `json:"content"`
	Username          string `json:"username"`
	TokenName         string `json:"token_name"`
	ModelName         string `json:"model_name"`
	Quota             int    `json:"quota"`
	PromptTokens      int    `json:"prompt_tokens"`
	CompletionTokens  int    `json:"completion_tokens"`
	UseTime           int    `json:"use_time"`
	IsStream          bool   `json:"is_stream"`
	ChannelId         int    `json:"channel"`
	TokenId           int    `json:"token_id"`
	Group             string `json:"group"`
	Ip                string `json:"ip"`
	RequestId         string `json:"request_id"`
	UpstreamRequestId string `json:"upstream_request_id"`
	Other             string `json:"other"`
	Site              string `json:"site"`
}

// LogBatchRequest 是 POST /api/log/batch 的请求体。
type LogBatchRequest struct {
	Logs []LogBatchItem `json:"logs"`
}

// LogBatchResponse 汇报本批写入结果。Skipped 为按 (site, request_id) 判定已存在而跳过的条数，
// 同步侧靠重叠窗口重复投递保证不漏，故 Skipped > 0 是正常态而非异常。
type LogBatchResponse struct {
	Inserted int `json:"inserted"`
	Skipped  int `json:"skipped"`
}
