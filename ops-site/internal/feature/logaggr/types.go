package logaggr

// 分页与类型标签常量。
const (
	defaultPageSize = 20
	maxPageSize     = 100
)

// logTypeNames 官方 log type → 可读名。0=全部不入表，仅 1..5。
var logTypeNames = map[int]string{
	1: "充值", 2: "消费", 3: "管理", 4: "系统", 5: "错误",
}

func logTypeName(t int) string {
	if n, ok := logTypeNames[t]; ok {
		return n
	}
	return "未知"
}

// LogView 是日志归集表格行的展示 DTO。表格行只用部分字段做精简预览，
// 详情滑窗消费全量字段 + ParsedOther（解析自 Other JSON 的倍率/管理员信息）。
type LogView struct {
	ID                int64          `json:"id"`
	Type              int            `json:"type"`
	TypeName          string         `json:"type_name"`
	CreatedAt         int64          `json:"created_at"`
	ChannelID         int64          `json:"channel_id"`
	ChannelName       string         `json:"channel_name"`
	Username          string         `json:"username"`
	TokenName         string         `json:"token_name"`
	TokenID           int64          `json:"token_id"`
	ModelName         string         `json:"model_name"`
	Quota             int64          `json:"quota"`
	PromptTokens      int64          `json:"prompt_tokens"`
	CompletionTokens  int64          `json:"completion_tokens"`
	UseTime           int64          `json:"use_time"`
	IsStream          bool           `json:"is_stream"`
	Group             string         `json:"group"`
	IP                string         `json:"ip"`
	RequestID         string         `json:"request_id"`
	UpstreamRequestID string         `json:"upstream_request_id"`
	Content           string         `json:"content"`
	Other             string         `json:"other"`
	ParsedOther       map[string]any `json:"parsed_other,omitempty"`
}

// QueryResult 是 /api/query 的响应体。
type QueryResult struct {
	Items    []LogView `json:"items"`
	Total    int64     `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"page_size"`
}
