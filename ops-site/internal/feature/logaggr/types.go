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

// 链路节点种类。用于前端区分渲染样式与占位。
const (
	TraceKindLocal   = "local"   // 业务站（发起侧）日志，链路骨架
	TraceKindMain    = "main"    // 主站（接收侧）日志，挂在对应发起节点下
	TraceKindMissing = "missing" // 上游日志未获取的友好占位（查不到/超时/主站未标记）
)

// TraceNode 是请求链路时间线上的一个节点。
//
// 流向语义（不靠时间戳，靠 upstream_request_id 关联重建）：
//   - Depth=0 的 local 节点构成骨架，按业务站发起顺序排列（一次重试一条）。
//   - Depth=1 的 main 节点挂在「upstream_request_id 等于自己所属分组」的那条 local 节点之后，
//     表示该次发起打到主站后主站内部的渠道降级链（渠道1→2→3…）。
//   - Kind=missing 是占位：该次发起对应的上游日志未取到，友好提示而非报错。
type TraceNode struct {
	LogView
	StationID   string `json:"station_id"`   // 命中该日志的站点 id（占位节点为空）
	StationName string `json:"station_name"` // 站点展示名
	Source      string `json:"source"`       // 兼容旧字段，等同 Kind 的 local/main
	Kind        string `json:"kind"`         // local | main | missing
	Depth       int    `json:"depth"`        // 0=骨架发起节点；1=挂载的上游节点
	IsCurrent   bool   `json:"is_current"`   // 是否为用户点开的那一条
	// GroupUpstreamID：该节点所属的上游分组键（=业务站那次发起的 upstream_request_id）。
	// 骨架 local 节点填自己的 upstream_request_id；挂载的 main / 占位节点填所属分组的 id。
	GroupUpstreamID string `json:"group_upstream_id,omitempty"`
	// Note：占位或提示文案（Kind=missing 时说明为何未取到）。
	Note string `json:"note,omitempty"`
}

// TraceResult 是 /api/trace 的响应体：已按流向重建好顺序的链路节点 + 各站查询错误。
// Errors 记录哪些主站查询失败（不影响已命中的节点展示），前端可提示“部分主站不可达”。
type TraceResult struct {
	Nodes  []TraceNode  `json:"nodes"`
	Errors []TraceError `json:"errors,omitempty"`
}

// TraceError 是单个站点在链路查询中的失败记录。
type TraceError struct {
	StationID   string `json:"station_id"`
	StationName string `json:"station_name"`
	Source      string `json:"source"`
	Message     string `json:"message"`
}
