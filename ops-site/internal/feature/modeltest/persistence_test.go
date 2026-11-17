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

// TestNoSKPersistence 是 Run 零持久化硬门禁（铁律8）：
//  1. Mount 注入一个监视型 LocalDB —— 模板 CRUD 可用，但跑 run 期间该库不得被写；
//  2. 跑一次真实 run（带敏感 SK/URL），捕获 logger 输出，断言不含 SK/URL；
//  3. run 前后模板表行数必须为 0 —— 证明 Run 路径不入库任何凭证。
func TestNoSKPersistence(t *testing.T) {
	// 上游 stub：返回正常响应。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	// 内存库：模板表建出，供 CRUD；Run 路径绝不能写入它。
	db, _ := sql.Open("sqlite", ":memory:")
	defer db.Close()
	for _, ddl := range Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}

	f := NewFeature()
	rr := &recordRouter{handlers: map[string]http.HandlerFunc{}}
	deps := shell.Deps{
		Logger:  logger,
		LocalDB: func(string) *sql.DB { return db },
	}
	f.Mount(rr, deps)

	// 模板表迁移存在（仅模板体，无凭证列由 TestSchemaHasNoCredentialColumns 守）。
	if mig := f.Migrations(); len(mig) == 0 {
		t.Fatalf("Migrations()=%v, want 模板表 DDL", mig)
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
		URL: srv.URL + "/v1", SK: secretSK, Model: "gpt-5.5", Mode: modeText, Protocol: protocolOpenAIChat, Prompt: "hi"})
	rec := httptest.NewRecorder()
	runH(rec, httptest.NewRequest(http.MethodPost, "/api/run", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("run code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 关键断言1：日志中绝不出现 SK / 上游 URL。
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

	// 关键断言2：Run 路径绝不入库 —— 模板表行数应保持为 0。
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM modeltest_template`).Scan(&n); err != nil {
		t.Fatalf("count modeltest_template: %v", err)
	}
	if n != 0 {
		t.Fatalf("Run 后模板表有 %d 行 —— Run 路径不得入库（违反零持久化铁律）", n)
	}
}
