package sqlexecclient

import (
	"encoding/json"
)

// Config 客户端配置
//
// AdminToken 仅作为 dev/bootstrap 阶段的 fallback：当 secret store 中未灌入
// mainstation_admin_token 时启用。生产路径应让 secret store 命中（Story 0.4
// AC-7 "启动期 [sqlexecclient] WARNING 消失"）。
type Config struct {
	MainStationURL        string
	AdminToken            string
	AdminUserId           string
	SqlExecMaxConcurrency int
	SqlExecTimeoutMs      int
}

// Request 主站 SqlExecAPI 请求结构（严格匹配 controller/sql_exec.go#sqlExecRequest）
type Request struct {
	Name   string                 `json:"name"`
	Params map[string]interface{} `json:"params"`
}

// Response 主站 SqlExecAPI 响应结构
type Response struct {
	Success bool            `json:"success"`
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// QueryResult query 模式返回数据（严格匹配 controller/sql_exec.go#sqlExecQueryData）
type QueryResult struct {
	Columns    []string        `json:"columns"`
	Rows       [][]interface{} `json:"rows"`
	RowCount   int             `json:"row_count"`
	DurationMs int             `json:"duration_ms"`
	Truncated  bool            `json:"truncated"`
}

// ExecResult exec 模式返回数据（本 story 不用，为完整性保留）
type ExecResult struct {
	RowCount   int `json:"row_count"`
	DurationMs int `json:"duration_ms"`
}

// Option functional option 模式
type Option func(*Client)
