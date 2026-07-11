// Package upstream 定义主站上游客户端契约。
//
// # API 优先原则
//
// 主站访问分两类：
//   - REST 方法（ChannelList、DeleteLogs 等）：走官方 REST API，优先使用。
//   - SQLExec / SQLQuery：仅用于官方 REST API 无法覆盖的场景（聚合统计、多维排行、
//     趋势序列、按 code 过滤错误日志、quota 清理等）。
//
// 新增主站读操作时，先确认官方是否有对应端点，有则必须走 REST，不得绕过走 SQLExec。
package upstream

import "context"

// Upstream 是按 station 取得的上游客户端。
type Upstream interface {
	// --- REST API 方法（官方端点，优先使用） ---

	// ChannelList 走 GET /api/channel/ 取全量渠道列表（分页自动抹平，上限 pageSize 条）。
	ChannelList(ctx context.Context) ([]ChannelRow, error)
	// DisableChannel 把渠道置为手动禁用（status=2），走 PUT /api/channel/。
	DisableChannel(ctx context.Context, channelID int) error
	// EnableChannel 把渠道恢复为启用（status=1），走 PUT /api/channel/。
	EnableChannel(ctx context.Context, channelID int) error
	// DeleteLogs 删除 targetSec 之前的历史日志，走 DELETE /api/log/?target_timestamp=。
	// 返回实际删除行数。
	DeleteLogs(ctx context.Context, targetSec int64) (int64, error)
	// ErrorLogList 走 GET /api/log/?type=5 拉最近错误日志（type=5=LogTypeError）。
	// channelID=0 不按渠道过滤；startSec 为秒级下限（created_at >=）；limit 为返回上限。
	// 分页自动抹平，按 created_at DESC 返回（与官方一致）。
	ErrorLogList(ctx context.Context, channelID int, startSec int64, limit int) ([]LogRow, error)

	// --- SQLExec / SQLQuery（仅用于官方 REST 无法覆盖的场景） ---

	// SQLExec 执行模板化 SQL：POST {base_url}/api/sql/exec body {name, params}。
	// 仅用于聚合统计、多维排行、趋势序列、quota 清理等
	// 官方 REST API 无对应端点的场景。
	SQLExec(ctx context.Context, name string, params map[string]any) (SQLResult, error)
	// SQLQuery 执行只读裸 SQL（POST {base_url}/api/sql/query body {sql, max_rows}）。
	// 受 SqlQueryPassthroughEnabled 开关约束，prod 默认关。
	SQLQuery(ctx context.Context, sql string, maxRows int) (SQLResult, error)
}

// SQLResult 是模板 SQL 的列+行结果。
type SQLResult struct {
	Columns  []string
	Rows     [][]any
	RowCount int `json:"row_count"`
}

// ChannelRow 是渠道列表的一行（对应官方 GET /api/channel/ 返回的渠道对象子集）。
type ChannelRow struct {
	ID       int
	Name     string
	Type     int
	Status   int
	BaseURL  string
	Models   string
	Priority int64
}

// LogRow 是错误日志的一行（对应官方 GET /api/log/ 返回的 Log 对象子集）。
// Other 承载 JSON 文本，可解析出 status_code 等（DB 端零 JSON 函数）。
type LogRow struct {
	ID          int64
	CreatedAt   int64
	ChannelID   int64
	ChannelName string
	Username    string
	ModelName   string
	Content     string
	Other       string
}
