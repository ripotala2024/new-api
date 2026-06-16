// Package upstream 定义主站上游客户端契约（sqlexec + adminREST）。
package upstream

import "context"

// Upstream 是按 station 取得的上游客户端，封装主站 SQL 模板执行与渠道 admin REST。
type Upstream interface {
	// SQLExec 执行模板化 SQL：POST {base_url}/api/sql/exec body {name, params}。
	SQLExec(ctx context.Context, name string, params map[string]any) (SQLResult, error)
	// SQLQuery 执行只读裸 SQL（POST {base_url}/api/sql/query body {sql, max_rows}）。
	SQLQuery(ctx context.Context, sql string, maxRows int) (SQLResult, error)
	// DisableChannel 把渠道置为手动禁用（status=2）。
	DisableChannel(ctx context.Context, channelID int) error
	// EnableChannel 把渠道恢复为启用（status=1）。
	EnableChannel(ctx context.Context, channelID int) error
	// ChannelList 走 channels_list_all 模板取渠道列表。
	ChannelList(ctx context.Context) ([]ChannelRow, error)
}

// SQLResult 是模板 SQL 的列+行结果。
type SQLResult struct {
	Columns  []string
	Rows     [][]any
	RowCount int `json:"row_count"`
}

// ChannelRow 是渠道列表的一行（P1 按需扩展字段）。
type ChannelRow struct {
	ID     int
	Name   string
	Status int
}
