package sqltpl

import (
	"database/sql"
	"reflect"
	"testing"
)

func mustFloat(v float64) *float64 { return &v }
func mustInt(v int) *int           { return &v }

func TestBindParams_HappyPath(t *testing.T) {
	specs := []ParamSpec{
		{Name: "days", Type: "int", Required: true, Min: mustFloat(1), Max: mustFloat(365)},
		{Name: "n", Type: "int", Required: false, Default: 20.0, Max: mustFloat(1000)},
	}
	args, redacted, err := BindParams(specs, map[string]interface{}{"days": 7.0})
	if err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
	if len(args) != 2 {
		t.Fatalf("want 2 args, got %d", len(args))
	}
	want := map[string]interface{}{"days": int64(7), "n": int64(20)}
	got := map[string]interface{}{}
	for _, a := range args {
		got[a.Name] = a.Value
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args mismatch: got %v want %v", got, want)
	}
	if redacted["days"] != int64(7) {
		t.Fatalf("redacted days mismatch: %v", redacted)
	}
}

func TestBindParams_MissingRequired(t *testing.T) {
	specs := []ParamSpec{{Name: "id", Type: "int", Required: true}}
	if _, _, err := BindParams(specs, map[string]interface{}{}); err == nil {
		t.Fatal("应报缺失必填")
	}
}

func TestBindParams_OutOfRange(t *testing.T) {
	specs := []ParamSpec{{Name: "n", Type: "int", Required: true, Max: mustFloat(10)}}
	if _, _, err := BindParams(specs, map[string]interface{}{"n": 100.0}); err == nil {
		t.Fatal("应报超出范围")
	}
}

func TestBindParams_StringMaxLength(t *testing.T) {
	specs := []ParamSpec{{Name: "s", Type: "string", Required: true, MaxLength: mustInt(3)}}
	if _, _, err := BindParams(specs, map[string]interface{}{"s": "abcd"}); err == nil {
		t.Fatal("应报超长")
	}
}

func TestBindParams_TypeMismatch(t *testing.T) {
	specs := []ParamSpec{{Name: "n", Type: "int", Required: true}}
	if _, _, err := BindParams(specs, map[string]interface{}{"n": "abc"}); err == nil {
		t.Fatal("应报类型不匹配")
	}
}

func TestBindParams_SensitiveRedaction(t *testing.T) {
	specs := []ParamSpec{{Name: "key", Type: "string", Required: true, Sensitive: true}}
	args, redacted, err := BindParams(specs, map[string]interface{}{"key": "sk-secret"})
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if args[0].Value.(string) != "sk-secret" {
		t.Fatalf("sql arg should keep real value, got %v", args[0].Value)
	}
	if redacted["key"] != "***" {
		t.Fatalf("redacted key should be ***, got %v", redacted["key"])
	}
}

func TestBindParams_UnknownFieldRejected(t *testing.T) {
	specs := []ParamSpec{{Name: "id", Type: "int", Required: true}}
	_, _, err := BindParams(specs, map[string]interface{}{"id": 1.0, "extra": "x"})
	if err == nil {
		t.Fatal("schema 外的字段应被拒绝")
	}
}

func TestBindParams_BoolType(t *testing.T) {
	specs := []ParamSpec{{Name: "enabled", Type: "bool", Required: true}}
	args, _, err := BindParams(specs, map[string]interface{}{"enabled": true})
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if args[0].Value.(bool) != true {
		t.Fatalf("want true, got %v", args[0].Value)
	}
	_ = sql.Named
}

func TestBindParams_TimestampType(t *testing.T) {
	specs := []ParamSpec{{Name: "t", Type: "timestamp", Required: true}}
	_, _, err := BindParams(specs, map[string]interface{}{"t": "2026-05-25T10:00:00Z"})
	if err != nil {
		t.Fatalf("expected ISO8601 to parse: %v", err)
	}
}

// 非 required 参数显式传 nil → bind 为 SQL NULL，让模板 WHERE 用
// (@x IS NULL OR col = @x) 短路实现可选过滤。Required 参数禁止 nil。
func TestBindParams_NilOptionalAsSQLNull(t *testing.T) {
	specs := []ParamSpec{
		{Name: "user_id", Type: "int", Required: false},
		{Name: "limit", Type: "int", Required: true},
	}
	args, redacted, err := BindParams(specs, map[string]interface{}{
		"user_id": nil,
		"limit":   10,
	})
	if err != nil {
		t.Fatalf("nil on optional should not error: %v", err)
	}
	if len(args) != 2 {
		t.Fatalf("want 2 args, got %d", len(args))
	}
	got := map[string]interface{}{}
	for _, a := range args {
		got[a.Name] = a.Value
	}
	if got["user_id"] != nil {
		t.Fatalf("user_id should be nil, got %v", got["user_id"])
	}
	if got["limit"].(int64) != 10 {
		t.Fatalf("limit want 10, got %v", got["limit"])
	}
	if redacted["user_id"] != nil {
		t.Fatalf("redacted user_id should be nil, got %v", redacted["user_id"])
	}
}

func TestBindParams_NilRequiredRejected(t *testing.T) {
	specs := []ParamSpec{{Name: "id", Type: "int", Required: true}}
	if _, _, err := BindParams(specs, map[string]interface{}{"id": nil}); err == nil {
		t.Fatalf("nil on required should error")
	}
}
