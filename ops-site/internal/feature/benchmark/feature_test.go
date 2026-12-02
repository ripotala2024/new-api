package benchmark

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	_ "github.com/glebarez/go-sqlite"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
)

// muxRouter 复刻外壳 server.muxRouter 的前缀拼接（method+" "+prefix+pattern），
// 用真实 ServeMux 验证重定向与 API 路由行为。
type muxRouter struct {
	mux    *http.ServeMux
	prefix string
}

func (r muxRouter) Handle(method, pattern string, h http.HandlerFunc) {
	r.mux.HandleFunc(method+" "+r.prefix+pattern, h)
}

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	for _, ddl := range Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatalf("migrate: %v", err)
		}
	}
	return db
}

func TestFeatureContract(t *testing.T) {
	var f shell.Feature = NewFeature()
	if f.ID() != "benchmark" {
		t.Errorf("ID = %q, want benchmark", f.ID())
	}
	if f.Title() == "" {
		t.Error("Title empty")
	}
	if f.Migrations() == nil {
		t.Error("有状态功能 Migrations() 不应为 nil")
	}
	if NS != "benchmark" {
		t.Errorf("NS = %q, want benchmark", NS)
	}
}

// recordRouter 记录注册路由 + 末次 handler，便于直接打 GetConfig。
type recordRouter struct {
	routes   []string
	handlers map[string]http.HandlerFunc
}

func (r *recordRouter) Handle(method, pattern string, h http.HandlerFunc) {
	r.routes = append(r.routes, method+" "+pattern)
	if r.handlers == nil {
		r.handlers = map[string]http.HandlerFunc{}
	}
	r.handlers[method+" "+pattern] = h
}

func TestFeatureMountRegistersRoutes(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	f := NewFeature()
	rr := &recordRouter{}
	t.Setenv("OPS_BENCH_SK", "") // 走降级路径，避免真实 relay 装配
	f.Mount(rr, shell.Deps{LocalDB: func(string) *sql.DB { return db }})

	want := []string{
		"GET /",
		"GET /api/config",
		"PUT /api/config",
		"POST /api/models",
		"PATCH /api/models/{name}",
		"DELETE /api/models/{name}",
		"GET /api/groups",
		"POST /api/groups/start",
		"POST /api/groups/stop",
		"POST /api/groups/start-all",
		"POST /api/groups/stop-all",
		"GET /api/metrics",
		"GET /api/timeseries",
		"GET /api/recent",
	}
	require.Equal(t, want, rr.routes)
}

// 页面已迁移为 SPA 原生页（web/src/features/benchmark）：旧地址重定向到 /app/#%2Ff%2Fbenchmark%2F。
func TestMountRedirectsPageToApp(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	t.Setenv("OPS_BENCH_SK", "")

	mux := http.NewServeMux()
	NewFeature().Mount(muxRouter{mux: mux, prefix: "/f/benchmark"}, shell.Deps{
		LocalDB: func(string) *sql.DB { return db },
	})

	for _, tc := range []struct {
		target string
		want   string
	}{
		{"/f/benchmark/", "/app/#%2Ff%2Fbenchmark%2F"},
		{"/f/benchmark/?model=claude-opus-4-8", "/app/#%2Ff%2Fbenchmark%2F%3Fmodel=claude-opus-4-8"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.target, nil))
			require.Equal(t, http.StatusFound, rec.Code)
			assert.Equal(t, tc.want, rec.Header().Get("Location"))
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		})
	}
}

// 本地库不可用时：旧地址照常重定向到 SPA 外壳，/api/* 回 503 JSON 错误而不落进重定向。
func TestMountDegradesWithoutLocalDB(t *testing.T) {
	t.Setenv("OPS_BENCH_SK", "")
	mux := http.NewServeMux()
	NewFeature().Mount(muxRouter{mux: mux, prefix: "/f/benchmark"}, shell.Deps{
		LocalDB: func(string) *sql.DB { return nil },
	})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/benchmark/", nil))
	require.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/app/#%2Ff%2Fbenchmark%2F", rec.Header().Get("Location"))

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/f/benchmark/api/config"},
		{http.MethodPost, "/f/benchmark/api/groups/start"},
	} {
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.Contains(t, rec.Body.String(), "benchmark local db unavailable")
	}
}

// 无 OPS_BENCH_SK 时：feature 不 panic，GetConfig 返回 ready=false + init_err。
func TestFeatureDegradesWithoutSK(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	f := NewFeature()
	rr := &recordRouter{}
	t.Setenv("OPS_BENCH_SK", "")
	f.Mount(rr, shell.Deps{LocalDB: func(string) *sql.DB { return db }})

	h := rr.handlers["GET /api/config"]
	if h == nil {
		t.Fatal("GET /api/config 未注册")
	}
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/config", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d", rec.Code)
	}
	var body struct {
		Ready   bool   `json:"ready"`
		InitErr string `json:"init_err"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Ready {
		t.Error("无 SK 时 ready 应为 false")
	}
	if body.InitErr == "" {
		t.Error("无 SK 时应附带 init_err")
	}
}

// SK 缺失时 Jobs() 仍应返回 prune 周期任务（清理与压测装配无关）。
func TestFeatureJobsHasPrune(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	f := NewFeature()
	t.Setenv("OPS_BENCH_SK", "")
	f.Mount(&recordRouter{}, shell.Deps{LocalDB: func(string) *sql.DB { return db }})

	js := f.Jobs()
	if len(js) != 1 {
		t.Fatalf("jobs = %d, want 1", len(js))
	}
	if js[0].Name != "benchmark.prune" {
		t.Errorf("job name = %q", js[0].Name)
	}
	if js[0].Interval <= 0 {
		t.Error("prune interval 应为正")
	}
}

// 有 SK 时：从 embed 资源装配成功（config/prompts/corpus 都能加载），ready=true。
// 这是移植里最易碎的一环——验证 embed 路径与 LoadBytes/LoadFS 接口对齐。
func TestFeatureReadyWithSK(t *testing.T) {
	db := newTestDB(t)
	defer db.Close()
	f := NewFeature()
	rr := &recordRouter{}
	t.Setenv("OPS_BENCH_SK", "sk-dummy-for-assembly")
	f.Mount(rr, shell.Deps{LocalDB: func(string) *sql.DB { return db }})

	h := rr.handlers["GET /api/config"]
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/config", nil))
	var body struct {
		Ready   bool             `json:"ready"`
		InitErr string           `json:"init_err"`
		RunID   string           `json:"run_id"`
		Models  []map[string]any `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Ready {
		t.Fatalf("ready 应为 true, init_err=%q", body.InitErr)
	}
	if body.RunID == "" {
		t.Error("ready 时应有 run_id")
	}
	if len(body.Models) == 0 {
		t.Error("ready 时 models 不应为空（embed config.yaml 应含模型）")
	}
}
