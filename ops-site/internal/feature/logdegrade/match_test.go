package logdegrade

import "testing"

func TestMatchStatusCode(t *testing.T) {
	set := parseStatusCodes("429,500-502")
	if !matchStatusCode(set, 429) || !matchStatusCode(set, 501) {
		t.Fatal("应匹配 429 与 500-502")
	}
	if matchStatusCode(set, 503) {
		t.Fatal("503 不应匹配")
	}
	if !matchStatusCode(parseStatusCodes(""), 999) {
		t.Fatal("空码集=不限，应恒匹配")
	}
}

func TestEvaluateCodeRegexWindow(t *testing.T) {
	rule := Rule{ID: 1, Name: "429限速", Type: TypeCodeRegexWindow,
		StatusCodes: "429", WindowSec: 300, WindowCount: 3, Action: ActionDisableNotify}
	logs := []ErrorLog{
		{ID: 1, StatusCode: 429, Content: "rate"}, {ID: 2, StatusCode: 429, Content: "rate"},
		{ID: 3, StatusCode: 429, Content: "rate"}, {ID: 4, StatusCode: 503, Content: "x"},
	}
	hit, err := EvaluateCodeRegexWindow(rule, 42, logs)
	if err != nil {
		t.Fatal(err)
	}
	if hit == nil || hit.ActualValue != 3 {
		t.Fatalf("应命中累计3次: %+v", hit)
	}
}

func TestEvaluateCodeRegexWindow_RegexFilter(t *testing.T) {
	rule := Rule{ID: 2, Name: "503欠费", Type: TypeCodeRegexWindow,
		StatusCodes: "503", MessageRegex: "欠费|balance", WindowSec: 300, WindowCount: 1, Action: ActionDisableNotify}
	logs := []ErrorLog{{ID: 1, StatusCode: 503, Content: "账户欠费"}, {ID: 2, StatusCode: 503, Content: "其他"}}
	hit, _ := EvaluateCodeRegexWindow(rule, 42, logs)
	if hit == nil || hit.ActualValue != 1 {
		t.Fatalf("仅欠费那条匹配: %+v", hit)
	}
}
