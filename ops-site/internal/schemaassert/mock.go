package schemaassert

import "context"

// MockExecutor 是测试或本 story 主流程 (executor==nil 之外的 fallback 备选) 用的桩实现。
// Rows 按表名映射到 ColumnInfo 列表；Err 非空时所有 QueryInformationSchema 调用都返回该错误。
type MockExecutor struct {
	Rows map[string][]ColumnInfo
	Err  error
}

func (m *MockExecutor) QueryInformationSchema(_ context.Context, table string) ([]ColumnInfo, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	return m.Rows[table], nil
}
