// ops-site/internal/service/token/service_test.go
package token

import (
	"context"
	"strings"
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

// fakeAdmin 实现 AdminWriter
type fakeAdmin struct {
	disableCalls  int
	enableCalls   int
	quotaCalls    int
	beforeCapture string
	afterCapture  string
	err           error
}

func (f *fakeAdmin) DisableTokenWithSnapshot(_ context.Context, _ int, before, after, _ string) error {
	f.disableCalls++
	f.beforeCapture = before
	f.afterCapture = after
	return f.err
}
func (f *fakeAdmin) EnableTokenWithSnapshot(_ context.Context, _ int, before, after, _ string) error {
	f.enableCalls++
	f.beforeCapture = before
	f.afterCapture = after
	return f.err
}
func (f *fakeAdmin) UpdateTokenQuotaWithSnapshot(_ context.Context, _ int, _ int, before, after string) error {
	f.quotaCalls++
	f.beforeCapture = before
	f.afterCapture = after
	return f.err
}

// snapshotExec 按调用顺序返回预设结果
type snapshotExec struct {
	seq []*sqlexecclient.QueryResult
	i   int
}

func (s *snapshotExec) Exec(_ context.Context, _ string, _ map[string]any) (*sqlexecclient.QueryResult, error) {
	if s.i >= len(s.seq) {
		return nil, nil
	}
	r := s.seq[s.i]
	s.i++
	return r, nil
}

func TestDisableToken_BeforeContainsMaskedKey(t *testing.T) {
	cols := []string{"id", "key", "user_id", "status", "quota", "used_quota"}
	row := []interface{}{float64(7), "sk-abcd1234efgh5678", float64(10), float64(1), float64(100), float64(0)}
	exec := &snapshotExec{seq: []*sqlexecclient.QueryResult{
		{Columns: cols, Rows: [][]interface{}{row}},
	}}
	admin := &fakeAdmin{}
	svc := NewService(exec, admin)
	if err := svc.DisableToken(context.Background(), 7); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if admin.disableCalls != 1 {
		t.Fatalf("expected 1 admin call, got %d", admin.disableCalls)
	}
	if !strings.Contains(admin.beforeCapture, `"key":"sk-a***5678"`) {
		t.Errorf("before missing masked key: %s", admin.beforeCapture)
	}
}
