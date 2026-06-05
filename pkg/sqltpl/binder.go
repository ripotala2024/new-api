package sqltpl

import (
	"database/sql"
	"fmt"
	"time"
)

// BindParams 校验并绑定参数。
// 返回：
//   - args: GORM 可直接展开的 sql.NamedArg 列表
//   - redacted: 脱敏后的 map（敏感字段值替换为 "***"），用于审计日志
//   - err: 校验失败原因
func BindParams(specs []ParamSpec, raw map[string]interface{}) ([]sql.NamedArg, map[string]interface{}, error) {
	known := map[string]struct{}{}
	for _, s := range specs {
		known[s.Name] = struct{}{}
	}
	for k := range raw {
		if _, ok := known[k]; !ok {
			return nil, nil, fmt.Errorf("unknown parameter: %s", k)
		}
	}

	args := make([]sql.NamedArg, 0, len(specs))
	redacted := make(map[string]interface{}, len(specs))

	for _, s := range specs {
		v, present := raw[s.Name]
		if !present {
			if s.Required {
				return nil, nil, fmt.Errorf("missing required parameter: %s", s.Name)
			}
			if s.Default == nil {
				continue
			}
			v = s.Default
		}

		// nil 值（caller 显式传 nil 表示"不过滤"）：
		// - required 参数禁止 nil
		// - 非 required 参数：bind 成 SQL NULL，模板 WHERE 用
		//   `(@x IS NULL OR col = @x)` 短路实现可选过滤
		if v == nil {
			if s.Required {
				return nil, nil, fmt.Errorf("missing required parameter: %s", s.Name)
			}
			args = append(args, sql.Named(s.Name, nil))
			redacted[s.Name] = nil
			continue
		}

		converted, err := coerceValue(s, v)
		if err != nil {
			return nil, nil, fmt.Errorf("param %q: %v", s.Name, err)
		}

		args = append(args, sql.Named(s.Name, converted))
		if s.Sensitive {
			redacted[s.Name] = "***"
		} else {
			redacted[s.Name] = converted
		}
	}

	return args, redacted, nil
}

// coerceValue 把 JSON 反序列化后的 interface{} 强类型转换并校验范围。
func coerceValue(s ParamSpec, v interface{}) (interface{}, error) {
	switch s.Type {
	case "int", "int64":
		f, ok := toFloat(v)
		if !ok {
			return nil, fmt.Errorf("expected int, got %T", v)
		}
		if f != float64(int64(f)) {
			return nil, fmt.Errorf("expected integer, got %v", v)
		}
		if err := checkRange(s, f); err != nil {
			return nil, err
		}
		return int64(f), nil
	case "float":
		f, ok := toFloat(v)
		if !ok {
			return nil, fmt.Errorf("expected float, got %T", v)
		}
		if err := checkRange(s, f); err != nil {
			return nil, err
		}
		return f, nil
	case "string":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("expected string, got %T", v)
		}
		if s.MaxLength != nil && len(str) > *s.MaxLength {
			return nil, fmt.Errorf("string too long: %d > %d", len(str), *s.MaxLength)
		}
		return str, nil
	case "bool":
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("expected bool, got %T", v)
		}
		return b, nil
	case "timestamp":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("expected ISO8601 string, got %T", v)
		}
		t, err := time.Parse(time.RFC3339, str)
		if err != nil {
			return nil, fmt.Errorf("invalid timestamp: %v", err)
		}
		return t, nil
	default:
		return nil, fmt.Errorf("unknown type: %s", s.Type)
	}
}

func toFloat(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	}
	return 0, false
}

func checkRange(s ParamSpec, f float64) error {
	if s.Min != nil && f < *s.Min {
		return fmt.Errorf("value %v below min %v", f, *s.Min)
	}
	if s.Max != nil && f > *s.Max {
		return fmt.Errorf("value %v above max %v", f, *s.Max)
	}
	return nil
}
