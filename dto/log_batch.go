package dto

// LogBatchItem 是一条待写入的归档日志，字段与 model.Log 对齐。
//
// 与 model.Log 的差异及原因：
//   - 不含 Id：目标库主键自增，与源站主键各自独立；源站主键另存 SourceId。
//   - 不含 ChannelName：该列在 model.Log 上是 gorm:"->" 只读投影，由 channel 表反查得出，不可写入。
//   - Site 必填：归档日志的来源站标识，参与幂等键。
type LogBatchItem struct {
	// SourceId 是该日志在源站的主键，与 Site 共同构成幂等键 (site, source_id)。
	//
	// 不能用 request_id 做幂等键：request_id 标识一次「客户端请求」而非一行日志，
	// 取自 gin context 且整个请求生命周期固定，故渠道降级/重试链上的每次尝试
	// 都共用同一个 request_id（见 model.RecordErrorLog）。以它去重会让一次
	// 三渠道降级的 4 行日志只落地 1 行，永久丢失「依次试了哪些渠道、各自如何失败」。
	//
	// 为 0 时目标站回落到 (site, request_id) 去重：源站日志库为 ClickHouse 时
	// GetAllLogs 返回的 id 是按页重排的展示序号而非真主键（见 model.assignDisplayLogIds），
	// 同步侧不得投递该值，否则跨页序号碰撞会误吞数据。
	SourceId          int64  `json:"source_id"`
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
