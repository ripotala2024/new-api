package modeltest

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
)

// recordRouter 收集 Mount 注册的 handler，便于直接驱动。
type recordRouter struct {
	handlers map[string]http.HandlerFunc
}

func (rr *recordRouter) Handle(method, pattern string, h http.HandlerFunc) {
	rr.handlers[method+" "+pattern] = h
}

// TestNoSKPersistence 是零持久化硬门禁：
//  1. Mount 时注入会 panic 的 LocalDB 工厂 —— 若 feature 触碰本地库则测试崩溃；
//  2. Migrations() 必须为 nil（不建任何本地表）；
//  3. 跑一次真实 run，捕获 logger 输出，断言不含 SK/URL。
func TestNoSKPersistence(t *testing.T) {
	// 上游 stub：返回正常响应。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	f := NewFeature()
	rr := &recordRouter{handlers: map[string]http.HandlerFunc{}}
	deps := shell.Deps{
		Logger: logger,
		// LocalDB 被调用即 panic —— 证明零持久化。
		LocalDB: func(string) *sql.DB {
			panic("modeltest 触碰了 LocalDB —— 违反零持久化铁律！")
		},
	}
	f.Mount(rr, deps)

	// 断言：无本地表迁移。
	if mig := f.Migrations(); mig != nil {
		t.Fatalf("Migrations()=%v, want nil（零持久化不得建表）", mig)
	}
	if jobs := f.Jobs(); jobs != nil {
		t.Fatalf("Jobs()=%v, want nil", jobs)
	}

	// 驱动一次 run，使用敏感 SK/URL。
	runH := rr.handlers["POST /api/run"]
	if runH == nil {
		t.Fatal("run handler 未注册")
	}
	const secretSK = "sk-SUPER-SECRET-DO-NOT-LOG"
	body, _ := json.Marshal(runReq{
		URL: srv.URL + "/v1", SK: secretSK, Models: []string{"gpt-5.5"}, Prompt: "hi"})
	rec := httptest.NewRecorder()
	runH(rec, httptest.NewRequest(http.MethodPost, "/api/run", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("run code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 关键断言：日志中绝不出现 SK / 上游 URL。
	logs := logBuf.String()
	if strings.Contains(logs, secretSK) {
		t.Fatalf("日志泄露 SK！logs=%s", logs)
	}
	if strings.Contains(logs, srv.URL) {
		t.Fatalf("日志泄露 URL！logs=%s", logs)
	}
	// 日志应只含计数信息。
	if !strings.Contains(logs, "passed") {
		t.Errorf("期望日志含计数字段 passed，got=%s", logs)
	}
}
