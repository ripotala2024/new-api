package schemaassert

import (
	"context"
	"errors"
	"testing"
)

// baselineChannelsSpec 用作"全匹配"基线；和 baselineChannelsRows 一一对应。
func baselineChannelsSpec() TableSpec {
	return TableSpec{
		TableName: "channels",
		Columns: []ColumnSpec{
			{Name: "id", SQLType: "bigint"},
			{Name: "key", SQLType: "text"},
			{Name: "status", SQLType: "bigint"},
			{Name: "type", SQLType: "bigint"},
		},
		PKFields: []string{"id"},
		Uniques:  nil,
	}
}

func baselineChannelsRows() map[string][]ColumnInfo {
	return map[string][]ColumnInfo{
		"channels": {
			{Name: "id", DataType: "bigint", IsPK: true},
			{Name: "key", DataType: "text"},
			{Name: "status", DataType: "bigint"},
			{Name: "type", DataType: "bigint"},
		},
	}
}

// 用例 1：全匹配 → 0 diff。
func TestAssert_AllMatch_ZeroDiff(t *testing.T) {
	exec := &MockExecutor{Rows: baselineChannelsRows()}
	diffs, err := Assert(context.Background(), exec, []TableSpec{baselineChannelsSpec()})
	if err != nil {
		t.Fatalf("Assert: %v", err)
	}
	if len(diffs) != 0 {
		t.Fatalf("expect 0 diff, got %d: %+v", len(diffs), diffs)
	}
}

// 用例 2：字段类型不匹配 → 1 条 column_type diff。
func TestAssert_ColumnTypeMismatch(t *testing.T) {
	rows := baselineChannelsRows()
	rows["channels"][0].DataType = "text" // id: bigint → text
	exec := &MockExecutor{Rows: rows}
	diffs, err := Assert(context.Background(), exec, []TableSpec{baselineChannelsSpec()})
	if err != nil {
		t.Fatalf("Assert: %v", err)
	}
	if len(diffs) != 1 {
		t.Fatalf("expect 1 diff, got %d: %+v", len(diffs), diffs)
	}
	d := diffs[0]
	if d.Kind != "column_type" || d.Field != "id" || d.Expected != "bigint" || d.Actual != "text" {
		t.Fatalf("unexpected diff: %+v", d)
	}
}

// 用例 3：主键缺失 → 1 条 primary_key diff。
func TestAssert_PrimaryKeyMissing(t *testing.T) {
	rows := baselineChannelsRows()
	rows["channels"][0].IsPK = false
	exec := &MockExecutor{Rows: rows}
	diffs, err := Assert(context.Background(), exec, []TableSpec{baselineChannelsSpec()})
	if err != nil {
		t.Fatalf("Assert: %v", err)
	}
	if len(diffs) != 1 {
		t.Fatalf("expect 1 diff, got %d: %+v", len(diffs), diffs)
	}
	if diffs[0].Kind != "primary_key" || diffs[0].Field != "id" {
		t.Fatalf("unexpected diff: %+v", diffs[0])
	}
}

// 用例 4：唯一索引缺失 → 1 条 unique_index diff（用 tokens.key 模拟）。
func TestAssert_UniqueIndexMissing(t *testing.T) {
	spec := TableSpec{
		TableName: "tokens",
		Columns: []ColumnSpec{
			{Name: "id", SQLType: "bigint"},
			{Name: "key", SQLType: "character varying"},
		},
		PKFields: []string{"id"},
		Uniques:  [][]string{{"key"}},
	}
	rows := map[string][]ColumnInfo{
		"tokens": {
			{Name: "id", DataType: "bigint", IsPK: true},
			{Name: "key", DataType: "character varying", IsUnique: false}, // 故意缺失
		},
	}
	exec := &MockExecutor{Rows: rows}
	diffs, err := Assert(context.Background(), exec, []TableSpec{spec})
	if err != nil {
		t.Fatalf("Assert: %v", err)
	}
	if len(diffs) != 1 {
		t.Fatalf("expect 1 diff, got %d: %+v", len(diffs), diffs)
	}
	if diffs[0].Kind != "unique_index" || diffs[0].Field != "key" {
		t.Fatalf("unexpected diff: %+v", diffs[0])
	}
}

// 用例 5：exec 错误透传 → Assert 返回 error，diffs 为空。
func TestAssert_ExecutorError_PropagatesAsError(t *testing.T) {
	exec := &MockExecutor{Err: errors.New("upstream-down")}
	diffs, err := Assert(context.Background(), exec, []TableSpec{baselineChannelsSpec()})
	if err == nil {
		t.Fatalf("expect error, got nil; diffs=%+v", diffs)
	}
	if len(diffs) != 0 {
		t.Fatalf("expect empty diffs on error, got %+v", diffs)
	}
}

// 用例 6：nil executor → (nil, nil)（Story 0.3 未接入时的 dev 模式 skip 路径）。
func TestAssert_NilExecutor_ReturnsNilNil(t *testing.T) {
	diffs, err := Assert(context.Background(), nil, []TableSpec{baselineChannelsSpec()})
	if err != nil {
		t.Fatalf("expect nil err, got %v", err)
	}
	if diffs != nil {
		t.Fatalf("expect nil diffs, got %+v", diffs)
	}
}
