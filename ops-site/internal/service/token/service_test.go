// ops-site/internal/service/token/service_test.go
package token

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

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
	lastNewQuota  int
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
func (f *fakeAdmin) UpdateTokenQuotaWithSnapshot(_ context.Context, _ int, newQuota int, before, after string) error {
	f.quotaCalls++
	f.lastNewQuota = newQuota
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
	if status, err := svc.DisableToken(context.Background(), 7); err != nil {
		t.Fatalf("unexpected: %v", err)
	} else if status != 2 {
		t.Errorf("expected new status=2, got %d", status)
	}
	if admin.disableCalls != 1 {
		t.Fatalf("expected 1 admin call, got %d", admin.disableCalls)
	}
	if !strings.Contains(admin.beforeCapture, `"key":"sk-a***5678"`) {
		t.Errorf("before missing masked key: %s", admin.beforeCapture)
	}
}

// C11: snapshot 失败时不调上游
func TestDisableToken_SnapshotMissing_SkipsAdmin(t *testing.T) {
	exec := &snapshotExec{seq: []*sqlexecclient.QueryResult{
		{Columns: []string{"id"}, Rows: nil}, // 空结果
	}}
	admin := &fakeAdmin{}
	svc := NewService(exec, admin)

	_, err := svc.DisableToken(context.Background(), 9999)
	if err == nil {
		t.Fatal("expected ErrTokenNotFound, got nil")
	}
	if !errors.Is(err, tokenhandler.ErrTokenNotFound) {
		t.Errorf("expected ErrTokenNotFound, got %v", err)
	}
	if admin.disableCalls != 0 {
		t.Errorf("admin must NOT be called when snapshot fails, got %d calls", admin.disableCalls)
	}
}

// C12: EnableToken before snapshot 含脱敏 key
func TestEnableToken_BeforeContainsMaskedKey(t *testing.T) {
	cols := []string{"id", "key", "status", "user_id"}
	row := []interface{}{float64(7), "sk-aaaaaaaaaa5678", float64(2), float64(42)}
	exec := &snapshotExec{seq: []*sqlexecclient.QueryResult{
		{Columns: cols, Rows: [][]interface{}{row}},
	}}
	admin := &fakeAdmin{}
	svc := NewService(exec, admin)

	if status, err := svc.EnableToken(context.Background(), 7); err != nil {
		t.Fatalf("EnableToken err=%v", err)
	} else if status != 1 {
		t.Errorf("expected new status=1, got %d", status)
	}
	if admin.enableCalls != 1 {
		t.Errorf("expected 1 enable call, got %d", admin.enableCalls)
	}
	if !strings.Contains(admin.beforeCapture, `"key":"sk-a***5678"`) {
		t.Errorf("before should contain masked key; got %s", admin.beforeCapture)
	}
}

// C5 回归: EnableToken 拒绝 status=3 (Expired)
func TestEnableToken_RejectsExpiredStatus(t *testing.T) {
	cols := []string{"id", "key", "status"}
	row := []interface{}{float64(7), "sk-aaaaaaaaaa5678", float64(3)}
	exec := &snapshotExec{seq: []*sqlexecclient.QueryResult{
		{Columns: cols, Rows: [][]interface{}{row}},
	}}
	admin := &fakeAdmin{}
	svc := NewService(exec, admin)

	_, err := svc.EnableToken(context.Background(), 7)
	if err == nil {
		t.Fatal("expected error for expired token, got nil")
	}
	if admin.enableCalls != 0 {
		t.Errorf("admin must NOT be called for expired token; got %d", admin.enableCalls)
	}
}

// C5 回归: EnableToken 拒绝 status=4 (Exhausted)
func TestEnableToken_RejectsExhaustedStatus(t *testing.T) {
	cols := []string{"id", "key", "status"}
	row := []interface{}{float64(7), "sk-aaaaaaaaaa5678", float64(4)}
	exec := &snapshotExec{seq: []*sqlexecclient.QueryResult{
		{Columns: cols, Rows: [][]interface{}{row}},
	}}
	admin := &fakeAdmin{}
	svc := NewService(exec, admin)

	_, err := svc.EnableToken(context.Background(), 7)
	if err == nil {
		t.Fatal("expected error for exhausted token, got nil")
	}
	if admin.enableCalls != 0 {
		t.Errorf("admin must NOT be called for exhausted token; got %d", admin.enableCalls)
	}
}

// C12b: UpdateQuota newQuota 透传
func TestUpdateQuota_NewQuotaPropagated(t *testing.T) {
	cols := []string{"id", "key", "quota"}
	row := []interface{}{float64(7), "sk-aaaaaaaaaa5678", float64(100)}
	exec := &snapshotExec{seq: []*sqlexecclient.QueryResult{
		{Columns: cols, Rows: [][]interface{}{row}},
	}}
	admin := &fakeAdmin{}
	svc := NewService(exec, admin)

	if newQ, err := svc.UpdateQuota(context.Background(), 7, 500); err != nil {
		t.Fatalf("UpdateQuota err=%v", err)
	} else if newQ != 500 {
		t.Errorf("expected returned quota=500, got %d", newQ)
	}
	if admin.quotaCalls != 1 {
		t.Errorf("expected 1 quota call, got %d", admin.quotaCalls)
	}
	if admin.lastNewQuota != 500 {
		t.Errorf("expected newQuota=500, got %d", admin.lastNewQuota)
	}
}

// C4: 不同 tokenID 的并发 lockToken 不应互相阻塞（per-ID 互斥而非全局互斥）。
func TestLockToken_DifferentIDsIndependent(t *testing.T) {
	svc := NewService(&snapshotExec{}, &fakeAdmin{})
	unlock1 := svc.lockToken(7)
	defer unlock1()

	done := make(chan struct{})
	go func() {
		unlock2 := svc.lockToken(8)
		unlock2()
		close(done)
	}()

	select {
	case <-done:
		// 不同 ID 可并发拿锁，OK
	case <-time.After(100 * time.Millisecond):
		t.Fatal("different tokenIDs blocked each other; lockToken must be per-ID")
	}
}
