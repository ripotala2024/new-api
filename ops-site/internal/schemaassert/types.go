// Package schemaassert 在 ops-site 启动期对主站 PostgreSQL 被复用表做 schema 漂移断言。
//
// Dialect 范围：PostgreSQL only（reflect 类型映射、information_schema SQL、diff 算法均按 PG 行为编写）。
// MySQL / SQLite 主站不在本包范围。
package schemaassert

import "context"

// Diff 表示一处 schema 漂移。
type Diff struct {
	Table    string // channels / tokens / users / logs
	Kind     string // column_type | primary_key | unique_index
	Field    string
	Expected string
	Actual   string
}

// ColumnInfo 是 information_schema.columns 一行的归一化表示，由 SqlExecutor 提供。
type ColumnInfo struct {
	Name       string
	DataType   string
	IsPK       bool
	IsUnique   bool
	IsNullable bool
}

// SqlExecutor 是 schemaassert 对外部 SQL 通道的抽象。
// 本 story 由 MockExecutor 满足；Story 0.3 的 sqlexecclient 实现该接口完成端到端联调。
type SqlExecutor interface {
	QueryInformationSchema(ctx context.Context, table string) ([]ColumnInfo, error)
}

// ColumnSpec 描述期望的一列。
type ColumnSpec struct {
	Name    string // SQL 列名（snake_case，由 NamingStrategy 归一化）
	SQLType string // 归一化后的 PG data_type（bigint / text / character varying / boolean / ...）
}

// TableSpec 描述期望的一张表。
type TableSpec struct {
	TableName string
	Columns   []ColumnSpec
	PKFields  []string   // SQL 列名（snake_case）
	Uniques   [][]string // 一张表可能多个 unique 索引；每个由若干列名组成
}
