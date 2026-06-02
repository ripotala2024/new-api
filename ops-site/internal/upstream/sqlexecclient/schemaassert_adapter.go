package sqlexecclient

import (
	"context"
	"fmt"

	"github.com/QuantumNous/new-api/ops-site/internal/schemaassert"
)

// 编译期接口断言
var _ schemaassert.SqlExecutor = (*Client)(nil)

// QueryInformationSchema 实现 schemaassert.SqlExecutor 接口
// 调用两个模板：information_schema + constraints，合并为 []ColumnInfo
func (c *Client) QueryInformationSchema(ctx context.Context, table string) ([]schemaassert.ColumnInfo, error) {
	// 1. 查询列元数据
	columnsResult, err := c.Exec(ctx, "schemaassert_information_schema", map[string]interface{}{
		"table_name": table,
	})
	if err != nil {
		return nil, fmt.Errorf("query columns: %w", err)
	}

	// 2. 查询约束（PK/UNIQUE）
	constraintsResult, err := c.Exec(ctx, "schemaassert_constraints", map[string]interface{}{
		"table_name": table,
	})
	if err != nil {
		return nil, fmt.Errorf("query constraints: %w", err)
	}

	// 3. 构建约束映射：列名 -> 约束类型集合
	constraintMap := make(map[string]map[string]bool) // column -> {constraint_type: true}
	for _, row := range constraintsResult.Rows {
		if len(row) < 2 {
			continue
		}
		constraintType, ok1 := row[0].(string)
		columnName, ok2 := row[1].(string)
		if !ok1 || !ok2 {
			continue
		}
		if constraintMap[columnName] == nil {
			constraintMap[columnName] = make(map[string]bool)
		}
		constraintMap[columnName][constraintType] = true
	}

	// 4. 合并为 ColumnInfo slice
	var columns []schemaassert.ColumnInfo
	for _, row := range columnsResult.Rows {
		if len(row) < 4 {
			continue
		}

		columnName, _ := row[0].(string)
		dataType, _ := row[1].(string)
		isNullable, _ := row[2].(string)

		isPrimaryKey := constraintMap[columnName]["PRIMARY KEY"]
		isUnique := constraintMap[columnName]["UNIQUE"]

		columns = append(columns, schemaassert.ColumnInfo{
			Name:       columnName,
			DataType:   dataType,
			IsNullable: isNullable == "YES",
			IsPK:       isPrimaryKey,
			IsUnique:   isUnique,
		})
	}

	return columns, nil
}
