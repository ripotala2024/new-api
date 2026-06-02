package sqlexecclient

import (
	"fmt"
	"reflect"
	"strings"
	"time"
)

// ScanRows 将 QueryResult 反序列化到目标结构体 slice
// 返回 (truncated, error)，truncated 表示结果被主站截断
func ScanRows[T any](result *QueryResult, into *[]T) (bool, error) {
	if result == nil {
		return false, fmt.Errorf("result is nil")
	}
	if into == nil {
		return false, fmt.Errorf("into is nil")
	}

	// 1. 解析目标类型 T 的字段映射
	t := reflect.TypeOf((*T)(nil)).Elem()
	columnMap := make(map[string]int) // 列名 -> 字段索引

	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		colName := extractColumnName(field)
		columnMap[colName] = i
	}

	// 2. 构建列索引 -> 字段索引映射
	colToField := make([]int, len(result.Columns))
	for colIdx, colName := range result.Columns {
		if fieldIdx, ok := columnMap[colName]; ok {
			colToField[colIdx] = fieldIdx
		} else {
			colToField[colIdx] = -1 // 无对应字段
		}
	}

	// 3. 遍历 Rows 逐行反序列化
	*into = make([]T, 0, len(result.Rows))
	for rowIdx, row := range result.Rows {
		item := reflect.New(t).Elem()

		for colIdx, val := range row {
			fieldIdx := colToField[colIdx]
			if fieldIdx == -1 {
				continue // 跳过无对应字段的列
			}

			field := item.Field(fieldIdx)
			if err := setFieldValue(field, val); err != nil {
				return result.Truncated, fmt.Errorf("row %d col %s: %w", rowIdx, result.Columns[colIdx], err)
			}
		}

		*into = append(*into, item.Interface().(T))
	}

	return result.Truncated, nil
}

// extractColumnName 从 gorm tag 或 json tag 或字段名提取列名
func extractColumnName(field reflect.StructField) string {
	// 优先 gorm:"column:xxx"
	if tag := field.Tag.Get("gorm"); tag != "" {
		for _, part := range strings.Split(tag, ";") {
			if strings.HasPrefix(part, "column:") {
				return strings.TrimPrefix(part, "column:")
			}
		}
	}
	// 其次 json:"xxx"
	if tag := field.Tag.Get("json"); tag != "" {
		parts := strings.Split(tag, ",")
		if parts[0] != "" && parts[0] != "-" {
			return parts[0]
		}
	}
	// 最后 snake_case 字段名
	return toSnakeCase(field.Name)
}

// toSnakeCase 将 PascalCase 转为 snake_case
func toSnakeCase(s string) string {
	var result []rune
	for i, r := range s {
		if i > 0 && r >= 'A' && r <= 'Z' {
			result = append(result, '_')
		}
		result = append(result, r)
	}
	return strings.ToLower(string(result))
}

// setFieldValue 设置字段值（处理类型转换）
func setFieldValue(field reflect.Value, val interface{}) error {
	if val == nil {
		// nil 只能赋给指针字段
		if field.Kind() == reflect.Ptr {
			field.Set(reflect.Zero(field.Type()))
		}
		return nil
	}

	switch field.Kind() {
	case reflect.Int, reflect.Int64:
		// JSON 数字默认是 float64
		if f, ok := val.(float64); ok {
			field.SetInt(int64(f))
		} else {
			return fmt.Errorf("expected float64, got %T", val)
		}
	case reflect.Uint, reflect.Uint64:
		if f, ok := val.(float64); ok {
			field.SetUint(uint64(f))
		} else {
			return fmt.Errorf("expected float64, got %T", val)
		}
	case reflect.String:
		if s, ok := val.(string); ok {
			field.SetString(s)
		} else {
			return fmt.Errorf("expected string, got %T", val)
		}
	case reflect.Struct:
		// time.Time 特殊处理
		if field.Type() == reflect.TypeOf(time.Time{}) {
			s, ok := val.(string)
			if !ok {
				return fmt.Errorf("expected string for time.Time, got %T", val)
			}
			t, err := parseTime(s)
			if err != nil {
				return err
			}
			field.Set(reflect.ValueOf(t))
		}
	case reflect.Ptr:
		// 指针字段：递归设置
		if field.IsNil() {
			field.Set(reflect.New(field.Type().Elem()))
		}
		return setFieldValue(field.Elem(), val)
	default:
		return fmt.Errorf("unsupported field kind %s", field.Kind())
	}

	return nil
}

// parseTime 尝试两种时间格式
func parseTime(s string) (time.Time, error) {
	// 格式 1: 2006-01-02 15:04:05
	if t, err := time.Parse("2006-01-02 15:04:05", s); err == nil {
		return t, nil
	}
	// 格式 2: RFC3339
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("invalid time format: %s", s)
}
