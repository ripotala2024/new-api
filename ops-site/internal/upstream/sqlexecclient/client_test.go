package sqlexecclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestExec_HappyPath(t *testing.T) {
	// mock 主站返回成功响应
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sql/exec" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Method != "POST" {
			t.Errorf("unexpected method: %s", r.Method)
		}

		// 验证 Authorization header
		if auth := r.Header.Get("Authorization"); auth != "Bearer test-token" {
			t.Errorf("unexpected auth: %s", auth)
		}

		// 返回 mock 数据
		resp := Response{
			Success: true,
			Data: json.RawMessage(`{
				"columns": ["id", "name"],
				"rows": [[1, "test"]],
				"row_count": 1,
				"duration_ms": 12,
				"truncated": false
			}`),
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client, err := New(&Config{
		MainStationURL:        server.URL,
		AdminToken:            "test-token",
		SqlExecMaxConcurrency: 4,
		SqlExecTimeoutMs:      5000,
	}, newFakeSecretMgrWithToken("test-token"))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	ctx := context.Background()
	result, err := client.Exec(ctx, "test_template", map[string]interface{}{"param": "value"})
	if err != nil {
		t.Fatalf("Exec failed: %v", err)
	}

	if result.RowCount != 1 {
		t.Errorf("expected RowCount=1, got %d", result.RowCount)
	}
	if result.Truncated {
		t.Errorf("expected Truncated=false, got true")
	}
	if len(result.Columns) != 2 || result.Columns[0] != "id" || result.Columns[1] != "name" {
		t.Errorf("unexpected columns: %v", result.Columns)
	}
}

func TestExec_ErrorCodeMapping(t *testing.T) {
	testCases := []struct {
		code        string
		expectedErr error
	}{
		{"feature_disabled", ErrFeatureDisabled},
		{"ip_forbidden", ErrIPForbidden},
		{"role_forbidden", ErrRoleForbidden},
		{"param_invalid", ErrParamInvalid},
		{"template_not_found", ErrTemplateNotFound},
		{"b64_decode_error", ErrB64DecodeError},
		{"sql_static_invalid", ErrSQLStaticInvalid},
		{"sql_timeout", ErrSQLTimeout},
		{"sql_exec_error", ErrSQLExec},
	}

	for _, tc := range testCases {
		t.Run(tc.code, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				resp := Response{
					Success: false,
					Code:    tc.code,
					Message: "mock error",
				}
				json.NewEncoder(w).Encode(resp)
			}))
			defer server.Close()

			client, _ := New(&Config{
				MainStationURL: server.URL,
				AdminToken:     "test-token",
			}, newFakeSecretMgrWithToken("test-token"))

			_, err := client.Exec(context.Background(), "test", nil)
			if !errors.Is(err, tc.expectedErr) {
				t.Errorf("expected error %v, got %v", tc.expectedErr, err)
			}
		})
	}
}

func TestExec_TruncatedTrue(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := Response{
			Success: true,
			Data: json.RawMessage(`{
				"columns": ["id"],
				"rows": [[1]],
				"row_count": 1,
				"duration_ms": 10,
				"truncated": true
			}`),
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	client, _ := New(&Config{
		MainStationURL: server.URL,
		AdminToken:     "test-token",
	}, newFakeSecretMgrWithToken("test-token"))

	result, err := client.Exec(context.Background(), "test", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.Truncated {
		t.Errorf("expected Truncated=true, got false")
	}
}

func TestExec_Timeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second) // 故意超时
		json.NewEncoder(w).Encode(Response{Success: true})
	}))
	defer server.Close()

	client, _ := New(&Config{
		MainStationURL:   server.URL,
		AdminToken:       "test-token",
		SqlExecTimeoutMs: 500, // 500ms 超时
	}, newFakeSecretMgrWithToken("test-token"))

	ctx := context.Background()
	_, err := client.Exec(ctx, "test", nil)

	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	// 验证是超时错误（可能是 context.DeadlineExceeded 或 http.Client timeout）
	if !errors.Is(err, context.DeadlineExceeded) && !isTimeoutError(err) {
		t.Errorf("expected timeout error, got: %v", err)
	}
}

// isTimeoutError 检查是否是网络超时错误
func isTimeoutError(err error) bool {
	type timeoutErr interface {
		Timeout() bool
	}
	if te, ok := err.(timeoutErr); ok {
		return te.Timeout()
	}
	return false
}

func TestExec_ConcurrencyCap(t *testing.T) {
	var inFlight int32
	var maxInFlight int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := atomic.AddInt32(&inFlight, 1)
		defer atomic.AddInt32(&inFlight, -1)

		// 更新最大并发数
		for {
			max := atomic.LoadInt32(&maxInFlight)
			if current <= max || atomic.CompareAndSwapInt32(&maxInFlight, max, current) {
				break
			}
		}

		time.Sleep(200 * time.Millisecond) // 模拟慢请求
		json.NewEncoder(w).Encode(Response{
			Success: true,
			Data:    json.RawMessage(`{"columns":[],"rows":[],"row_count":0,"duration_ms":1,"truncated":false}`),
		})
	}))
	defer server.Close()

	client, _ := New(&Config{
		MainStationURL:        server.URL,
		AdminToken:            "test-token",
		SqlExecMaxConcurrency: 4,
		SqlExecTimeoutMs:      10000,
	}, newFakeSecretMgrWithToken("test-token"))

	// 起 8 个 goroutine 并发调用
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			client.Exec(context.Background(), "test", nil)
		}()
	}

	wg.Wait()

	max := atomic.LoadInt32(&maxInFlight)
	if max > 4 {
		t.Errorf("expected max in-flight ≤ 4, got %d", max)
	}
	t.Logf("max concurrent requests: %d", max)
}

func TestClient_ImplementsSqlExecutor(t *testing.T) {
	// 编译期断言在 schemaassert_adapter.go 已有
	// 这里只验证实例化成功
	client, err := New(&Config{
		MainStationURL: "http://localhost",
		AdminToken:     "test",
	}, newFakeSecretMgrWithToken("test"))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if client == nil {
		t.Fatal("client is nil")
	}
	t.Log("Client implements SqlExecutor interface (verified at compile time)")
}

// Regression: probe_tick nil pointer panic when admin token absent
// Found by /qa on 2026-06-05
// Report: ops-site/.gstack/qa-reports/qa-report-localhost-3002-2026-06-05.md
//
// 当 OPS_SITE_ADMIN_TOKEN_BOOTSTRAP 缺失且 env fallback 也为空时，
// New 必须返回 (nil, ErrNoAdminToken)。cmd/ops-site/main.go 的 nil 守护
// 依赖此契约：client==nil → 跳过 probe_tick / disabler / selfcheck 注册。
// 若 New 误返回非 nil client，下游 channelcache.GetEnabled 会触发
// (*Client)(nil).Exec → nil pointer dereference panic（每分钟一次）。
func TestNew_NoTokenReturnsNilClient(t *testing.T) {
	// 确保 env fallback 也为空，避免 CI 环境污染
	t.Setenv("OPS_SITE_ADMIN_TOKEN_BOOTSTRAP", "")

	client, err := New(&Config{
		MainStationURL: "http://localhost",
		AdminToken:     "", // 显式留空
	}, newFakeSecretMgr()) // secret store 也为空

	if !errors.Is(err, ErrNoAdminToken) {
		t.Fatalf("expected ErrNoAdminToken, got: %v", err)
	}
	if client != nil {
		t.Fatalf("expected nil client when token absent, got: %#v", client)
	}
}

// TestExec_SecretStoreOverridesBootstrap：当 secret store 中存在 mainstation_admin_token
// 时，每次 Exec 都应优先使用 secret store 的值，而不是 cfg.AdminToken（铁律 5：每次取，
// 旋转后立即生效）。这是 Story 0.4 AC-7 "启动期 [sqlexecclient] WARNING 消失" 的契约。
func TestExec_SecretStoreOverridesBootstrap(t *testing.T) {
	t.Setenv("OPS_SITE_ADMIN_TOKEN_BOOTSTRAP", "")

	var seen string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization")
		json.NewEncoder(w).Encode(Response{
			Success: true,
			Data:    json.RawMessage(`{"columns":[],"rows":[],"row_count":0,"duration_ms":0,"truncated":false}`),
		})
	}))
	defer server.Close()

	mgr := newFakeSecretMgrWithToken("from-secret-store")

	client, err := New(&Config{
		MainStationURL: server.URL,
		AdminToken:     "from-bootstrap-cfg", // 故意不同，验证 secret store 胜出
	}, mgr)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := client.Exec(context.Background(), "test", nil); err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if seen != "Bearer from-secret-store" {
		t.Fatalf("expected secret-store token, got %q", seen)
	}

	// 旋转：覆盖 secret store 中的 token，下一次 Exec 立即生效
	_ = mgr.Set(context.Background(), "mainstation_admin_token", "rotated-token")
	if _, err := client.Exec(context.Background(), "test", nil); err != nil {
		t.Fatalf("Exec after rotate: %v", err)
	}
	if seen != "Bearer rotated-token" {
		t.Fatalf("expected rotated token, got %q", seen)
	}
}

// TestExec_BootstrapFallbackWhenSecretEmpty：secret store 未命中且 cfg.AdminToken / cfg.AdminUserId 提供时，
// New 仍可成功（dev/首次部署兜底），且 Exec 携带 bootstrap token + New-Api-User。
func TestExec_BootstrapFallbackWhenSecretEmpty(t *testing.T) {
	t.Setenv("OPS_SITE_ADMIN_TOKEN_BOOTSTRAP", "")
	t.Setenv("OPS_SITE_ADMIN_USER_ID", "")

	var seenAuth, seenUser string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		seenUser = r.Header.Get("New-Api-User")
		json.NewEncoder(w).Encode(Response{
			Success: true,
			Data:    json.RawMessage(`{"columns":[],"rows":[],"row_count":0,"duration_ms":0,"truncated":false}`),
		})
	}))
	defer server.Close()

	client, err := New(&Config{
		MainStationURL: server.URL,
		AdminToken:     "bootstrap-token",
		AdminUserId:    "42",
	}, newFakeSecretMgr())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := client.Exec(context.Background(), "test", nil); err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if seenAuth != "Bearer bootstrap-token" {
		t.Fatalf("expected bootstrap token, got %q", seenAuth)
	}
	if seenUser != "42" {
		t.Fatalf("expected New-Api-User=42, got %q", seenUser)
	}
}
