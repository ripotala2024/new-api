package schemaassert

import (
	"context"
	"fmt"
)

// Assert 对每个 spec 调 SqlExecutor.QueryInformationSchema 拉取实际列信息，
// 然后做三类比对：column_type / primary_key / unique_index。
//
// nil exec 时（dev 模式 + Story 0.3 未接入）返回 (nil, nil) 让 main.go 走 skipped 路径。
//
// 返回值：
//   - ([]Diff{...}, nil)：成功拿到 information_schema 但有漂移；调用方按 AC-3 fail-fast。
//   - (nil, error)：HTTP / 解码失败；调用方走 [schema-assert-error] 日志前缀。
//   - (nil, nil)：exec==nil（skipped）或全匹配。
func Assert(ctx context.Context, exec SqlExecutor, specs []TableSpec) ([]Diff, error) {
	if exec == nil {
		return nil, nil
	}
	var diffs []Diff
	for _, spec := range specs {
		cols, err := exec.QueryInformationSchema(ctx, spec.TableName)
		if err != nil {
			return nil, fmt.Errorf("schemaassert: query %s: %w", spec.TableName, err)
		}
		actual := make(map[string]ColumnInfo, len(cols))
		for _, c := range cols {
			actual[c.Name] = c
		}

		// 1. column_type 比对
		for _, want := range spec.Columns {
			got, ok := actual[want.Name]
			if !ok {
				diffs = append(diffs, Diff{
					Table: spec.TableName, Kind: "column_type",
					Field: want.Name, Expected: want.SQLType, Actual: "",
				})
				continue
			}
			if got.DataType != want.SQLType {
				diffs = append(diffs, Diff{
					Table: spec.TableName, Kind: "column_type",
					Field: want.Name, Expected: want.SQLType, Actual: got.DataType,
				})
			}
		}

		// 2. primary_key 比对
		for _, pk := range spec.PKFields {
			got, ok := actual[pk]
			if !ok || !got.IsPK {
				diffs = append(diffs, Diff{
					Table: spec.TableName, Kind: "primary_key",
					Field: pk, Expected: "primary_key=true", Actual: "primary_key=false",
				})
			}
		}

		// 3. unique_index 比对：要求每组列里至少有一列 IsUnique==true（PG 多列 unique 索引中
		//    所有成员列都会被 information_schema 标记为属于 unique 约束的一部分）。
		for _, group := range spec.Uniques {
			for _, col := range group {
				got, ok := actual[col]
				if !ok || !got.IsUnique {
					diffs = append(diffs, Diff{
						Table: spec.TableName, Kind: "unique_index",
						Field: col, Expected: "unique=true", Actual: "unique=false",
					})
				}
			}
		}
	}
	return diffs, nil
}
