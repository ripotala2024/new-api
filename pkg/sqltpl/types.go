package sqltpl

// DbOp 模板的数据库操作类型
type DbOp string

const (
	DbOpQuery DbOp = "query"
	DbOpExec  DbOp = "exec"
)

// ParamSpec 单个参数声明
type ParamSpec struct {
	Name      string      `json:"name"`
	Type      string      `json:"type"`                 // int|int64|float|string|bool|timestamp
	Required  bool        `json:"required"`
	Default   interface{} `json:"default,omitempty"`
	Min       *float64    `json:"min,omitempty"`        // int/float 范围下限
	Max       *float64    `json:"max,omitempty"`        // int/float 范围上限
	MaxLength *int        `json:"max_length,omitempty"` // string 长度上限
	Sensitive bool        `json:"sensitive,omitempty"`
}

// Template 内存中的模板结构（与 model.SqlTemplate 解耦，便于纯函数测试）
type Template struct {
	Name        string
	DbOp        DbOp
	SQLText     string
	Params      []ParamSpec
	Description string
	MinRole     int
	AllowedIPs  []string
	Enabled     bool
	MaxRows     int
	TimeoutMs   int
}
