// ops-site/internal/service/token/service_test.go
package token

import (
	"context"
	"testing"

	tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

// fakeSqlExec 实现 SqlExecutor 接口（service 层只依赖该接口）
type fakeSqlExec struct {
	listResult  *sqlexecclient.QueryResult
	countResult *sqlexecclient.QueryResult
	listErr     error
	countErr    error
	calls       []string
}

func (f *fakeSqlExec) Exec(ctx context.Context, name string, params map[string]any) (*sqlexecclient.QueryResult, error) {
	f.calls = append(f.calls, name)
	if name == "list_tokens" {
		return f.listResult, f.listErr
	}
	if name == "count_tokens" {
		return f.countResult, f.countErr
	}
	return nil, nil
}

func TestListTokens_Success(t *testing.T) {
	fake := &fakeSqlExec{
		listResult: &sqlexecclient.QueryResult{
			Columns: []string{"id", "key", "user_id", "username", "status", "quota", "used_quota", "created_time", "expired_time"},
			Rows: [][]interface{}{
				{
					float64(1),
					"sk-abcd1234efgh5678",
					float64(10),
					"alice",
					float64(1),
					float64(1000),
					float64(200),
					float64(1700000000),
					nil,
				},
			},
		},
		countResult: &sqlexecclient.QueryResult{
			Columns: []string{"total"},
			Rows:    [][]interface{}{{float64(1)}},
		},
	}
	svc := NewService(fake, nil)
	out, err := svc.ListTokens(context.Background(), tokenhandler.TokenQueryParams{Page: 1, PageSize: 50})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Total != 1 || len(out.Data) != 1 {
		t.Fatalf("expected 1 row, got total=%d len=%d", out.Total, len(out.Data))
	}
	if out.Data[0].Key != "sk-a***5678" {
		t.Errorf("expected masked key, got %q", out.Data[0].Key)
	}
}
