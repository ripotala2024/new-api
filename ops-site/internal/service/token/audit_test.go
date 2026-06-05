// ops-site/internal/service/token/audit_test.go
package token

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

// fakeSnapshotExec 实现 SqlExecutor，用于 snapshotToken 测试。
type fakeSnapshotExec struct {
	rows [][]any
	cols []string
}

func (f *fakeSnapshotExec) Exec(_ context.Context, name string, _ map[string]any) (*sqlexecclient.QueryResult, error) {
	if name != "get_token_by_id" {
		return nil, nil
	}
	return &sqlexecclient.QueryResult{Columns: f.cols, Rows: f.rows}, nil
}

func TestSnapshotToken_SanitizesNaN(t *testing.T) {
	exec := &fakeSnapshotExec{
		cols: []string{"id", "key", "quota", "used_quota", "created_time"},
		rows: [][]any{
			{float64(1), "sk-abcd1234efgh5678", math.NaN(), float64(200), float64(1700000000)},
		},
	}
	svc := NewService(exec, nil)
	got, err := svc.snapshotToken(context.Background(), 1)
	if err != nil {
		t.Fatalf("expected NaN to be sanitized, got error: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(got), &parsed); err != nil {
		t.Fatalf("snapshot output is not valid JSON: %v", err)
	}
	if parsed["quota"] != nil {
		t.Errorf("expected quota=NaN to be sanitized to null, got %v", parsed["quota"])
	}
	if parsed["used_quota"] != float64(200) {
		t.Errorf("expected used_quota preserved, got %v", parsed["used_quota"])
	}
	if !strings.Contains(got, `"key":"sk-a***5678"`) {
		t.Errorf("expected key masked, got %s", got)
	}
}

func TestSnapshotToken_SanitizesPositiveInf(t *testing.T) {
	exec := &fakeSnapshotExec{
		cols: []string{"id", "key", "quota"},
		rows: [][]any{
			{float64(1), "sk-abcd1234efgh5678", math.Inf(1)},
		},
	}
	svc := NewService(exec, nil)
	got, err := svc.snapshotToken(context.Background(), 1)
	if err != nil {
		t.Fatalf("expected +Inf to be sanitized, got error: %v", err)
	}
	var parsed map[string]any
	_ = json.Unmarshal([]byte(got), &parsed)
	if parsed["quota"] != nil {
		t.Errorf("expected quota=+Inf to be null, got %v", parsed["quota"])
	}
}

func TestSnapshotToken_SanitizesNegativeInf(t *testing.T) {
	exec := &fakeSnapshotExec{
		cols: []string{"id", "key", "balance"},
		rows: [][]any{
			{float64(1), "sk-abcd1234efgh5678", math.Inf(-1)},
		},
	}
	svc := NewService(exec, nil)
	got, err := svc.snapshotToken(context.Background(), 1)
	if err != nil {
		t.Fatalf("expected -Inf to be sanitized, got error: %v", err)
	}
	var parsed map[string]any
	_ = json.Unmarshal([]byte(got), &parsed)
	if parsed["balance"] != nil {
		t.Errorf("expected balance=-Inf to be null, got %v", parsed["balance"])
	}
}

func TestSanitizeForJSON_Recursive(t *testing.T) {
	in := map[string]any{
		"a": math.NaN(),
		"b": float64(1.5),
		"c": []any{math.Inf(1), float64(2), "ok"},
		"d": map[string]any{"nested": math.NaN()},
	}
	out, ok := sanitizeForJSON(in).(map[string]any)
	if !ok {
		t.Fatalf("expected map[string]any output")
	}
	if out["a"] != nil {
		t.Errorf("nested NaN at a should be nil, got %v", out["a"])
	}
	if out["b"] != float64(1.5) {
		t.Errorf("normal float preserved expected 1.5, got %v", out["b"])
	}
	arr, _ := out["c"].([]any)
	if len(arr) != 3 || arr[0] != nil || arr[1] != float64(2) {
		t.Errorf("slice sanitize wrong: %v", arr)
	}
	nested, _ := out["d"].(map[string]any)
	if nested["nested"] != nil {
		t.Errorf("deep nested NaN should be nil, got %v", nested["nested"])
	}
}
