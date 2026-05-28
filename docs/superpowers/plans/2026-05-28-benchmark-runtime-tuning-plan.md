# benchmark 实时调档 (Workers + QPS) 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 benchmark 控制台 UI 上让用户改每个模型的 Workers / QPS，写回 `config.yaml`，运行中模型自动 Stop→Start 应用新档。

**Architecture:** 后端新增 `PATCH /api/models/{name}` + `internal/config/persist.go` 原子写；前端在每张模型卡片底部新增"调档行"，软上限触发自实现警告条，禁用浏览器原生 confirm/alert/toast。

**Tech Stack:** Go 1.22 / `gopkg.in/yaml.v3` / `golang.org/x/time/rate`（已存在）/ vanilla JS / 原生 CSS（仓库现有 design tokens）

**Source spec:** `docs/superpowers/specs/2026-05-28-benchmark-runtime-tuning-design.md`

---

## File Structure

新增文件：

- `benchmark/internal/config/persist.go` — `Persist(path, *Config) error` 原子写
- `benchmark/internal/config/persist_test.go` — round-trip / 原子性 / 排版形状
- `benchmark/internal/server/patch_test.go` — 10 个 PATCH handler 测试

修改文件：

- `benchmark/internal/server/server.go` — `Server.cfgPath`、`Options.CfgPath`、`patchModel` handler、路由
- `benchmark/cmd/benchmark/main.go` — `runServer` 把 `cfgPath` 透传给 `server.Options.CfgPath`
- `benchmark/internal/server/ui/console.js` — 调档区 DOM、PATCH 调用、软上限警告、轮询同步保护
- `benchmark/internal/server/ui/console.css` — `.tune / .tune-warn / .tune-toast / .btn.apply` 样式
- `benchmark/README.md` — 补"调档持久化（docker 用户）"段落

不动：`scheduler.go`、`worker.go`、`metrics.go`、`index.html`（DOM 由 JS 生成）

---

## Task 1: YAML 持久化层（TDD）

**Files:**
- Create: `benchmark/internal/config/persist.go`
- Test: `benchmark/internal/config/persist_test.go`

`Persist` 把 `*Config` 原子写回 YAML 路径。先写测试，再写实现。

- [ ] **Step 1.1: Write failing test (round-trip)**

写到 `benchmark/internal/config/persist_test.go`：

```go
package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPersist_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.yaml")
	cfg := &Config{
		HTTP: HTTP{Addr: ":8765"},
		Defaults: Defaults{
			BaseURL: "https://x", Timeout: 300 * time.Second, Stream: true,
			PromptTargetTokens: 8000, MaxTokens: 8000, Temperature: 0.7,
			Categories: []string{"qa"},
		},
		Models: []Model{
			{Name: "m1", Workers: 4, QPS: 2.0},
			{Name: "m2", Workers: 8, QPS: 16.0},
		},
		Storage: Storage{SQLitePath: "/x/b.sqlite", RetainDays: 7},
	}
	if err := Persist(path, cfg); err != nil {
		t.Fatalf("persist: %v", err)
	}
	t.Setenv("BENCHMARK_API_KEY", "sk-test")
	got, err := Load(path, "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Models[0].Workers != 4 || got.Models[1].Workers != 8 {
		t.Errorf("workers mismatch: %+v", got.Models)
	}
	if got.Models[1].QPS != 16.0 {
		t.Errorf("qps mismatch: %v", got.Models[1].QPS)
	}
}
```

- [ ] **Step 1.2: Run test to confirm it fails**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
go test ./benchmark/internal/config/ -run TestPersist_RoundTrip -v
```

Expected: FAIL — `undefined: Persist`

- [ ] **Step 1.3: Implement Persist**

写 `benchmark/internal/config/persist.go`：

```go
package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// Persist 原子地把 cfg 写回 path：先写到 path+".tmp" 再 os.Rename。
// 调用方负责并发同步；本函数不持锁。
// 注意：使用 yaml.Marshal 全量序列化，会丢失原文件的注释和空行排版；
// 后处理仅在每个 "- name:" 模型块前插入空行，让输出更易读。
func Persist(path string, cfg *Config) error {
	if path == "" {
		return fmt.Errorf("persist: empty path")
	}
	raw, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	pretty := prettify(raw)

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, pretty, 0o644); err != nil {
		return fmt.Errorf("write tmp: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename: %w", err)
	}
	// 兜底：丢弃可能残留的 .tmp（理论上 Rename 后不会有）
	_ = filepath.Walk(filepath.Dir(path), func(p string, info os.FileInfo, _ error) error {
		if info != nil && !info.IsDir() && p == tmp {
			_ = os.Remove(p)
		}
		return nil
	})
	return nil
}

// prettify 在 marshal 输出里给每个模型块前插一个空行，便于人读。
func prettify(in []byte) []byte {
	var out bytes.Buffer
	lines := bytes.Split(in, []byte("\n"))
	for i, ln := range lines {
		if i > 0 && bytes.HasPrefix(ln, []byte("    - name:")) {
			out.WriteByte('\n')
		}
		out.Write(ln)
		if i < len(lines)-1 {
			out.WriteByte('\n')
		}
	}
	return out.Bytes()
}
```

- [ ] **Step 1.4: Run test to verify it passes**

```bash
go test ./benchmark/internal/config/ -run TestPersist_RoundTrip -v
```

Expected: PASS

- [ ] **Step 1.5: Add atomic + shape tests**

追加到 `persist_test.go`：

```go
func TestPersist_Atomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.yaml")
	cfg := &Config{Models: []Model{{Name: "m", Workers: 1}}}
	if err := Persist(path, cfg); err != nil {
		t.Fatalf("persist: %v", err)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Errorf("residual tmp file: %s", e.Name())
		}
	}
}

func TestPersist_ShapePreserved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.yaml")
	cfg := &Config{Models: []Model{
		{Name: "a", Workers: 1}, {Name: "b", Workers: 2},
	}}
	if err := Persist(path, cfg); err != nil {
		t.Fatalf("persist: %v", err)
	}
	raw, _ := os.ReadFile(path)
	// "- name: b" 前应有空行
	if !bytes.Contains(raw, []byte("\n\n    - name: b")) {
		t.Errorf("expected blank line before second model block, got:\n%s", raw)
	}
}
```

注意：`bytes` import 加入。

- [ ] **Step 1.6: Run all persist tests**

```bash
go test ./benchmark/internal/config/ -v
```

Expected: all PASS（包含原有的 config_test 用例 + 新增 3 个）

- [ ] **Step 1.7: Commit**

```bash
git add benchmark/internal/config/persist.go benchmark/internal/config/persist_test.go
git commit -m "feat(benchmark/config): 增加 Persist 原子写 YAML

- Persist(path, *Config) 写到 .tmp 后 os.Rename，避免半截文件
- prettify 在每个模型块前补空行，让 marshal 输出可读
- round-trip / atomic / shape 三个单测覆盖

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

## Task 2: server 接线（cfgPath 字段 + Options + 路由占位）

只加字段和路由挂载，handler 留空 stub，先让骨架编译过、回归测试不破。

**Files:**
- Modify: `benchmark/internal/server/server.go`

- [ ] **Step 2.1: Server struct 加 cfgPath 字段**

在 `server.go` 的 `type Server struct { ... }` 内加：

```go
	cfgPath  string
```

紧跟 `runID string` 一行下面。

- [ ] **Step 2.2: Options 加 CfgPath 字段**

在 `type Options struct { ... }` 内加：

```go
	CfgPath  string
```

紧跟 `RunID string` 一行下面。

- [ ] **Step 2.3: New 透传**

在 `func New(o Options) *Server` 里给 `cfgPath: o.CfgPath` 一行（紧跟 `runID: o.RunID,` 后）。

- [ ] **Step 2.4: 加路由 + stub handler**

在 `Routes()` 里 `mux.HandleFunc("/api/groups/stop", s.stopGroup)` 下一行加：

```go
	mux.HandleFunc("/api/models/", s.patchModel)
```

文件末尾加 stub（实际逻辑在 Task 3 之后填）：

```go
func (s *Server) patchModel(w http.ResponseWriter, r *http.Request) {
	writeErr(w, http.StatusNotImplemented, "not implemented")
}
```

- [ ] **Step 2.5: 验证编译 + 全量回归**

```bash
go build ./benchmark/...
go test ./benchmark/...
```

Expected: 全部 PASS（既有 25 测试 + 新加 3 个 persist 测试 = 28）

- [ ] **Step 2.6: Commit**

```bash
git add benchmark/internal/server/server.go
git commit -m "feat(benchmark/server): 预留 PATCH /api/models/ 路由与 cfgPath 字段

- Server.cfgPath / Options.CfgPath 透传启动路径
- patchModel handler 先 stub 501，下一步填实

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

## Task 3: PATCH handler 实现（TDD，单元测试驱动）

**Files:**
- Create: `benchmark/internal/server/patch_test.go`
- Modify: `benchmark/internal/server/server.go`

服务端核心逻辑：校验 → 持久化 → 改内存 → 重启。先写覆盖 10 个分支的测试，再实现。

- [ ] **Step 3.1: Write failing tests for OK & validation**

`benchmark/internal/server/patch_test.go`：

```go
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/benchmark/internal/client"
	"github.com/QuantumNous/new-api/benchmark/internal/config"
	"github.com/QuantumNous/new-api/benchmark/internal/prompts"
	"github.com/QuantumNous/new-api/benchmark/internal/worker"
)

func newPatchTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "c.yaml")
	cfg := &config.Config{
		HTTP: config.HTTP{Addr: ":0"},
		Models: []config.Model{
			{Name: "fake", Workers: 4, QPS: 2.0, MaxTokens: 100, PromptTargetTokens: 1500,
				Temperature: 0.5, Categories: []string{"qa"}, BaseURL: "http://x"},
		},
	}
	t.Setenv("BENCHMARK_API_KEY", "sk-x")
	if err := config.Persist(cfgPath, cfg); err != nil {
		t.Fatalf("seed: %v", err)
	}
	lib := &prompts.Library{}
	corpus := &prompts.Corpus{}
	sched := worker.NewScheduler("run-1", lib, corpus, nil)
	clients := map[string]*client.Client{
		"fake": client.New(client.Options{BaseURL: "http://x", APIKey: "sk-x"}),
	}
	srv := New(Options{
		Cfg: cfg, Sched: sched, Library: lib, Corpus: corpus,
		Clients: clients, RunID: "run-1", CfgPath: cfgPath,
	})
	return srv, cfgPath
}

func doPatch(t *testing.T, srv *Server, name string, body string) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPatch, "/api/models/"+name, strings.NewReader(body))
	srv.Routes().ServeHTTP(rr, r)
	return rr
}

func TestPatchModel_OK(t *testing.T) {
	srv, cfgPath := newPatchTestServer(t)
	rr := doPatch(t, srv, "fake", `{"workers":8,"qps":16}`)
	if rr.Code != 200 {
		body, _ := io.ReadAll(rr.Body)
		t.Fatalf("code=%d body=%s", rr.Code, body)
	}
	var resp map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if resp["restarted"] != false {
		t.Errorf("restarted should be false (not running), got %v", resp["restarted"])
	}
	if srv.cfg.Models[0].Workers != 8 {
		t.Errorf("memory not updated: %+v", srv.cfg.Models[0])
	}
	// yaml round-trip
	got, err := config.Load(cfgPath, "")
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got.Models[0].Workers != 8 || got.Models[0].QPS != 16 {
		t.Errorf("yaml not persisted: %+v", got.Models[0])
	}
}
```

- [ ] **Step 3.2: Add validation / not-found / method tests**

继续追加到 `patch_test.go`：

```go
func TestPatchModel_NotFound(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	rr := doPatch(t, srv, "missing", `{"workers":4,"qps":2}`)
	if rr.Code != 404 {
		t.Errorf("code=%d", rr.Code)
	}
}

func TestPatchModel_InvalidWorkers(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	rr := doPatch(t, srv, "fake", `{"workers":0,"qps":2}`)
	if rr.Code != 400 {
		t.Errorf("code=%d", rr.Code)
	}
	if srv.cfg.Models[0].Workers != 4 {
		t.Error("memory mutated on invalid input")
	}
}

func TestPatchModel_InvalidQPS(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	rr := doPatch(t, srv, "fake", `{"workers":4,"qps":-1}`)
	if rr.Code != 400 {
		t.Errorf("code=%d", rr.Code)
	}
}

func TestPatchModel_QPSZeroAllowed(t *testing.T) {
	// QPS=0 表示不限速，应被接受
	srv, _ := newPatchTestServer(t)
	rr := doPatch(t, srv, "fake", `{"workers":4,"qps":0}`)
	if rr.Code != 200 {
		t.Errorf("code=%d body=%s", rr.Code, rr.Body.String())
	}
}

func TestPatchModel_InvalidJSON(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	rr := doPatch(t, srv, "fake", `{`)
	if rr.Code != 400 {
		t.Errorf("code=%d", rr.Code)
	}
}

func TestPatchModel_MethodNotAllowed(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/models/fake", nil)
	srv.Routes().ServeHTTP(rr, r)
	if rr.Code != 405 {
		t.Errorf("code=%d", rr.Code)
	}
}

func TestPatchModel_EmptyName(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	rr := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPatch, "/api/models/", bytes.NewReader([]byte(`{"workers":1,"qps":0}`)))
	srv.Routes().ServeHTTP(rr, r)
	if rr.Code != 404 {
		t.Errorf("code=%d", rr.Code)
	}
}

func TestPatchModel_Readonly(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	srv.cfg = nil // 模拟 view 模式
	rr := doPatch(t, srv, "fake", `{"workers":4,"qps":2}`)
	if rr.Code != 403 {
		t.Errorf("code=%d", rr.Code)
	}
}
```

- [ ] **Step 3.3: Add restart-when-running + persist-failure tests**

继续追加到 `patch_test.go`：

```go
func TestPatchModel_RestartWhenRunning(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	// 启动当前 model
	srv.sched.Start(context.Background(), srv.cfg.Models[0], srv.clients["fake"])
	if got := srv.sched.Info(); len(got) != 1 || got[0].Workers != 4 {
		t.Fatalf("pre-condition: %+v", got)
	}
	rr := doPatch(t, srv, "fake", `{"workers":8,"qps":16}`)
	if rr.Code != 200 {
		t.Fatalf("code=%d body=%s", rr.Code, rr.Body.String())
	}
	var resp map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if resp["restarted"] != true {
		t.Errorf("restarted should be true, got %v", resp["restarted"])
	}
	got := srv.sched.Info()
	if len(got) != 1 || got[0].Workers != 8 {
		t.Errorf("group not restarted with new workers: %+v", got)
	}
	srv.sched.StopAll()
}

func TestPatchModel_PersistFailure(t *testing.T) {
	srv, _ := newPatchTestServer(t)
	// 把 cfgPath 改成不可写路径
	srv.cfgPath = "/proc/1/no-permission.yaml"
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere; skip")
	}
	rr := doPatch(t, srv, "fake", `{"workers":8,"qps":16}`)
	if rr.Code != 500 {
		t.Errorf("code=%d body=%s", rr.Code, rr.Body.String())
	}
	if srv.cfg.Models[0].Workers != 4 {
		t.Errorf("memory mutated despite persist failure: %+v", srv.cfg.Models[0])
	}
}
```

- [ ] **Step 3.4: Run tests to confirm they fail**

```bash
go test ./benchmark/internal/server/ -run TestPatchModel -v
```

Expected: 全部 FAIL（stub handler 返回 501）

- [ ] **Step 3.5: Implement patchModel handler**

替换 `server.go` 末尾的 stub `patchModel`：

```go
type patchReq struct {
	Workers int     `json:"workers"`
	QPS     float64 `json:"qps"`
}

func (s *Server) patchModel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/api/models/")
	if name == "" || strings.Contains(name, "/") {
		writeErr(w, http.StatusNotFound, "model not found")
		return
	}
	if s.cfg == nil {
		writeErr(w, http.StatusForbidden, "readonly mode")
		return
	}

	var req patchReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Workers < 1 {
		writeErr(w, http.StatusBadRequest, "workers must be >= 1")
		return
	}
	if req.QPS < 0 {
		writeErr(w, http.StatusBadRequest, "qps must be >= 0")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i := range s.cfg.Models {
		if s.cfg.Models[i].Name == name {
			idx = i
			break
		}
	}
	if idx < 0 {
		writeErr(w, http.StatusNotFound, "model not found")
		return
	}

	// 1) 校验通过 → 准备一份"目标 cfg"用于持久化（不直接改 s.cfg，失败时回滚零成本）
	staged := *s.cfg
	stagedModels := make([]config.Model, len(s.cfg.Models))
	copy(stagedModels, s.cfg.Models)
	stagedModels[idx].Workers = req.Workers
	stagedModels[idx].QPS = req.QPS
	staged.Models = stagedModels

	// 2) 写盘
	if err := config.Persist(s.cfgPath, &staged); err != nil {
		writeErr(w, http.StatusInternalServerError, "persist config: "+err.Error())
		return
	}

	// 3) 改内存
	s.cfg.Models[idx].Workers = req.Workers
	s.cfg.Models[idx].QPS = req.QPS

	// 4) 在跑则重启
	restarted := false
	running := false
	for _, g := range s.sched.Info() {
		if g.Model == name {
			running = true
			break
		}
	}
	if running {
		s.sched.Stop(name)
		c, ok := s.clients[name]
		if !ok {
			writeErr(w, http.StatusInternalServerError, "restart group: client missing")
			return
		}
		s.sched.Start(context.Background(), s.cfg.Models[idx], c)
		restarted = true
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"model":     name,
		"workers":   req.Workers,
		"qps":       req.QPS,
		"restarted": restarted,
	})
}
```

注意 imports：`strings`、`context`、`github.com/QuantumNous/new-api/benchmark/internal/config` 应已存在；如缺补上。

- [ ] **Step 3.6: Run all patch tests**

```bash
go test ./benchmark/internal/server/ -run TestPatchModel -v
```

Expected: 全部 PASS（10 个 cases）

- [ ] **Step 3.7: Run full benchmark regression**

```bash
go test ./benchmark/...
```

Expected: 全 PASS（既有 25 + persist 3 + patch 10 = 38）

- [ ] **Step 3.8: Commit**

```bash
git add benchmark/internal/server/server.go benchmark/internal/server/patch_test.go
git commit -m "feat(benchmark/server): PATCH /api/models/{name} 支持运行时调档

- 校验 workers>=1 / qps>=0；qps=0 表示不限速沿用现状
- 顺序：校验 → Persist → 改内存 → Stop+Start（仅在跑时）
- 任一步失败都不进入下一步，保证内存与 yaml 一致
- 10 个单测覆盖 OK/restart/404/400/403/405/persist 失败 等分支

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

## Task 4: main.go 把 cfgPath 透传给 server.Options

后端代码已经能用 `Options.CfgPath`，现在让 main 真把启动路径传进来。

**Files:**
- Modify: `benchmark/cmd/benchmark/main.go`

- [ ] **Step 4.1: 解析为绝对路径并传入 Options**

在 `runServer(...)` 内部，找到 `srv := server.New(server.Options{...})` 这一段，调整为：

```go
	absCfgPath, err := filepath.Abs(cfgPath)
	if err != nil {
		return fmt.Errorf("resolve config path: %w", err)
	}
	srv := server.New(server.Options{
		Cfg: cfg, Store: st, Rec: rec, Agg: agg, Sched: sched,
		Library: lib, Corpus: corpus, Clients: clients, RunID: runID,
		UIAssets: server.UIAssets(),
		CfgPath: absCfgPath,
	})
```

`filepath` 已是 main.go 的现有 import，无需新增。

- [ ] **Step 4.2: 验证编译 + 回归**

```bash
go build ./benchmark/...
go test ./benchmark/...
```

Expected: 全 PASS

- [ ] **Step 4.3: 手测 — PATCH 真改文件**

```bash
# 启动 benchmark
./benchmark/benchmark.sh restart

# 复制当前 config 备份
cp benchmark/config.yaml /tmp/cfg.before.yaml

# 调一次 PATCH
curl -X PATCH http://localhost:8765/api/models/glm-5.1 \
  -H 'Content-Type: application/json' \
  -d '{"workers":12,"qps":24}'

# 看 yaml 是否被改写
diff /tmp/cfg.before.yaml benchmark/config.yaml

# 看 /api/config 同步
curl -s http://localhost:8765/api/config | python3 -m json.tool | head -30

# 还原
cp /tmp/cfg.before.yaml benchmark/config.yaml
./benchmark/benchmark.sh restart
```

Expected: diff 显示 glm-5.1 的 workers/qps 改了；/api/config 返回新值

- [ ] **Step 4.4: Commit**

```bash
git add benchmark/cmd/benchmark/main.go
git commit -m "feat(benchmark): main 把 --config 绝对路径透传给 server

server.patchModel 需要写回 yaml；这里把启动 flag 解析为绝对路径
传入 Options.CfgPath，避免 cwd 漂移导致写错位置。

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

## Task 5: 前端样式（CSS 先行，避免后续 JS 渲染没皮肤）

**Files:**
- Modify: `benchmark/internal/server/ui/console.css`

加调档区相关的 4 个 class，复用现有 design tokens。

- [ ] **Step 5.1: 追加 .tune / .tune-warn / .tune-toast / .btn.apply**

在 `console.css` 末尾追加（在 `@media (max-width: 720px)` 之前更稳；spec 里有 OVERVIEW 段落，紧跟其后追加）：

```css
/* ============ TUNING (per-card) ============ */
.tune {
  display: grid;
  grid-template-columns: 1fr 1fr auto;
  gap: 10px;
  align-items: end;
  padding: 10px 0 4px;
  border-top: 1px dashed var(--rule);
}
.tune label {
  display: flex; flex-direction: column; gap: 4px;
  font-size: 10px; color: var(--ink-dim); letter-spacing: 0.08em;
}
.tune input[type="number"] {
  appearance: textfield;
  -moz-appearance: textfield;
  background: var(--void-card);
  color: var(--ink);
  border: 1px solid var(--rule);
  padding: 6px 8px;
  font-family: 'JetBrains Mono', 'Noto Sans SC', monospace;
  font-size: 14px; font-weight: 700;
  font-variant-numeric: tabular-nums;
  outline: none;
  transition: border-color 0.15s ease;
}
.tune input[type="number"]::-webkit-outer-spin-button,
.tune input[type="number"]::-webkit-inner-spin-button {
  -webkit-appearance: none; margin: 0;
}
.tune input[type="number"]:focus { border-color: var(--cool); }
.tune input[type="number"]:disabled { opacity: 0.5; cursor: not-allowed; }

.btn.apply {
  background: transparent; color: var(--cool);
  border-color: var(--cool);
  padding: 7px 14px; align-self: end; min-width: 90px;
}
.btn.apply:hover:not(:disabled) {
  background: rgba(91, 200, 255, 0.08);
}
.btn.apply:disabled { color: var(--ink-mute); border-color: var(--rule); }

.tune-warn, .tune-toast {
  margin-top: 8px;
  padding: 8px 10px;
  font-size: 11px; line-height: 1.5;
  letter-spacing: 0.04em;
  border-radius: 1px;
}
.tune-warn {
  background: rgba(255, 181, 71, 0.08);
  border: 1px solid var(--amber);
  color: var(--amber);
  display: flex; flex-wrap: wrap; gap: 8px; align-items: center;
}
.tune-warn .msg { flex: 1; min-width: 200px; }
.tune-warn .btn {
  flex: 0 0 auto; padding: 4px 10px; font-size: 10px;
}
.tune-warn .btn.confirm { color: var(--amber); border-color: var(--amber); }
.tune-warn .btn.cancel { color: var(--ink-dim); border-color: var(--rule); }

.tune-toast {
  background: rgba(214, 255, 91, 0.06);
  border: 1px solid var(--hot);
  color: var(--hot);
  opacity: 1;
  transition: opacity 0.5s ease;
}
.tune-toast.fade { opacity: 0; }
```

注意检查 `--amber` 是否已定义；若未定义，在 `:root` 加：

```css
  --amber: #ffb547;
```

- [ ] **Step 5.2: 验证 CSS 不破现有页面**

```bash
./benchmark/benchmark.sh restart
# 浏览器打开 http://localhost:8765
# 强刷（Cmd+Shift+R），目测页面整体不变（卡片 / 总览仍然正常）
# DOM 还没渲染调档行，但 .tune 样式已就绪等待
curl -s http://localhost:8765/console.css | grep -E '\.tune|\.btn\.apply|tune-warn|tune-toast' | head
```

Expected: grep 命中 4 个 class

- [ ] **Step 5.3: Commit**

```bash
git add benchmark/internal/server/ui/console.css
git commit -m "style(benchmark/ui): 增加调档区 / 警告条 / 成功 toast 样式

- .tune 调档行（Workers + QPS 输入 + 应用按钮）
- .tune-warn 黄色软上限警告条（自实现，不用原生 confirm）
- .tune-toast 绿色成功提示（CSS transition 淡出）
- .btn.apply 复用 --cool 配色

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

## Task 6: 前端 JS（DOM 渲染 + 交互 + 轮询保护）

**Files:**
- Modify: `benchmark/internal/server/ui/console.js`

按四步分别落地：① 渲染调档区 → ② 应用按钮逻辑 → ③ 软上限警告 → ④ 轮询同步保护。

- [ ] **Step 6.1: 在 buildSkeleton 卡片 HTML 末尾插入调档区**

找到 `console.js` 里给每个 card 拼 `card.innerHTML = \`...\`` 的位置（卡片 HTML 模板，含 `.errs` 那段）。在 `<div class="errs"...>` 之后、`<div class="ctrl">` 之前插入：

```html
<div class="tune">
  <label>Workers <input type="number" min="1" step="1" data-tune-w></label>
  <label>QPS <input type="number" min="0" step="0.5" data-tune-q></label>
  <button class="btn apply" data-act="apply" data-model="${m.name}" disabled>应用</button>
</div>
<div class="tune-warn" data-tune-warn hidden></div>
<div class="tune-toast" data-tune-toast hidden></div>
```

同时在文件顶部常量区加：

```js
const SOFT_W = 32;
const SOFT_Q = 100;
```

- [ ] **Step 6.2: 在 refresh / renderCard 内同步输入框初值**

找到 `renderCard(card, m, group, stats)` 函数（处理单卡片更新逻辑），在末尾加：

```js
  // 同步调档输入框（仅在用户未编辑时）
  const tw = card.querySelector('[data-tune-w]');
  const tq = card.querySelector('[data-tune-q]');
  const apply = card.querySelector('[data-act="apply"]');
  const editing = document.activeElement === tw || document.activeElement === tq;
  if (!editing) {
    tw.value = m.workers;
    tq.value = m.qps;
  }
  // 应用按钮 enable 逻辑
  const dirty = (+tw.value !== m.workers) || (+tq.value !== m.qps);
  apply.disabled = !dirty;
  apply.textContent = group ? '应用并重启' : '应用';
```

注意：`m` 来自 `/api/config`，包含 workers/qps。已在现有响应字段中。

- [ ] **Step 6.3: 输入框 input 事件 → 实时控制 enable 状态 + 关闭警告条**

找到 `bindEvents()`（或文件中绑定按钮 click 的统一位置）。在该函数内追加：

```js
  document.querySelectorAll('[data-tune-w], [data-tune-q]').forEach(el => {
    el.addEventListener('input', () => {
      const card = el.closest('.ch');
      const apply = card.querySelector('[data-act="apply"]');
      // diff 检测使用最新轮询值（保存在 dataset）
      const w = +card.querySelector('[data-tune-w]').value;
      const q = +card.querySelector('[data-tune-q]').value;
      const w0 = +(card.dataset.cfgW || 0);
      const q0 = +(card.dataset.cfgQ || 0);
      apply.disabled = (w === w0 && q === q0);
      // 改变输入即收起警告条（如果展开了）
      const warn = card.querySelector('[data-tune-warn]');
      warn.hidden = true;
    });
  });
```

同时修改 Step 6.2 末尾：在同步输入框值时把 `m.workers / m.qps` 也写到 `card.dataset`：

```js
  card.dataset.cfgW = m.workers;
  card.dataset.cfgQ = m.qps;
```

- [ ] **Step 6.4: 应用按钮 click 处理（含软上限分支）**

继续在 `bindEvents()` 内（或在现有 start/stop 按钮的事件委托里）加：

```js
  document.addEventListener('click', async (ev) => {
    const t = ev.target.closest('[data-act="apply"]');
    if (!t) return;
    const card = t.closest('.ch');
    const model = t.dataset.model;
    const w = +card.querySelector('[data-tune-w]').value;
    const q = +card.querySelector('[data-tune-q]').value;
    if (w < 1) return; // 前端兜底
    if (q < 0) return;

    // 软上限：第一次点 → 展开警告，不发请求
    const warn = card.querySelector('[data-tune-warn]');
    const armed = warn.dataset.armed === '1';
    if (!armed && (w > SOFT_W || q > SOFT_Q)) {
      warn.hidden = false;
      warn.innerHTML = `
        <span class="msg">⚠ Workers=${w} / QPS=${q} 是高负载档位</span>
        <button class="btn cancel" data-warn-cancel>取消</button>
        <button class="btn confirm" data-warn-confirm>确认应用</button>
      `;
      warn.dataset.armed = '1';
      return;
    }

    // 真正发 PATCH
    await applyTune(card, model, w, q);
  });

  document.addEventListener('click', (ev) => {
    if (ev.target.matches('[data-warn-cancel]')) {
      const warn = ev.target.closest('[data-tune-warn]');
      warn.hidden = true;
      warn.dataset.armed = '0';
    }
    if (ev.target.matches('[data-warn-confirm]')) {
      const card = ev.target.closest('.ch');
      const warn = ev.target.closest('[data-tune-warn]');
      warn.hidden = true;
      warn.dataset.armed = '0';
      const model = card.querySelector('[data-act="apply"]').dataset.model;
      const w = +card.querySelector('[data-tune-w]').value;
      const q = +card.querySelector('[data-tune-q]').value;
      applyTune(card, model, w, q);
    }
  });
```

- [ ] **Step 6.5: applyTune 函数（PATCH + 反馈 + 按钮编排）**

在 `console.js` 的工具函数区（`api(...)` 附近）加：

```js
async function applyTune(card, model, workers, qps) {
  const apply = card.querySelector('[data-act="apply"]');
  const start = card.querySelector('[data-act="start"]');
  const stop  = card.querySelector('[data-act="stop"]');
  const toast = card.querySelector('[data-tune-toast]');
  const tw = card.querySelector('[data-tune-w]');
  const tq = card.querySelector('[data-tune-q]');

  apply.disabled = true; start.disabled = true; stop.disabled = true;
  tw.disabled = true; tq.disabled = true;
  const oldLabel = apply.textContent;
  apply.textContent = '应用中…';

  try {
    const res = await api('/api/models/' + encodeURIComponent(model), {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ workers, qps }),
    });
    const fromW = +card.dataset.cfgW;
    const fromQ = +card.dataset.cfgQ;
    toast.hidden = false;
    toast.classList.remove('fade');
    toast.textContent = `✓ 已应用：Workers ${fromW}→${workers}，QPS ${fromQ}→${qps}` +
      (res.restarted ? '（已重启）' : '');
    setTimeout(() => toast.classList.add('fade'), 1500);
    setTimeout(() => { toast.hidden = true; toast.classList.remove('fade'); }, 2200);
    // 立刻把 dataset 同步到新值，避免下一拍轮询前按钮又被点亮
    card.dataset.cfgW = workers;
    card.dataset.cfgQ = qps;
  } catch (e) {
    showError('调档失败 · ' + (e.message || '请求出错'));
  } finally {
    apply.textContent = oldLabel;
    apply.disabled = true; // 应用完应当 disabled，等输入再变
    start.disabled = false; stop.disabled = false;
    tw.disabled = false; tq.disabled = false;
  }
}
```

注意：`api()` 现有签名只接受 path（看 `console.js` 上下文），可能要扩展支持第二个 `init` 参数。先 grep 确认：

```bash
grep -n 'function api' benchmark/internal/server/ui/console.js
```

若现有 `api(path)` 不支持第二参数，扩展它：

```js
async function api(path, init) {
  const r = await fetch(path, init);
  if (!r.ok) {
    const body = await r.text().catch(() => '');
    throw new Error(`${r.status} ${body}`);
  }
  return r.json();
}
```

- [ ] **Step 6.6: 资源校验（embed FS 是否会自动 pick up）**

`benchmark/internal/server/ui/*` 是 `//go:embed` 进二进制的，改 JS 后必须重编 + 重启服务才生效（不像 dev server 热更新）。验证：

```bash
go build -o ./benchmark/bin/benchmark ./benchmark/cmd/benchmark
./benchmark/benchmark.sh restart
curl -s http://localhost:8765/console.js | grep -E 'applyTune|SOFT_W|data-tune-w' | head
```

Expected: 命中 3 个关键标识

- [ ] **Step 6.7: 浏览器手测**

打开 `http://localhost:8765`，强刷（Cmd+Shift+R），按以下顺序逐项验证：

1. 卡片底部出现"调档"行 + 输入框 + 应用按钮（disabled）
2. 把 Workers 改成 6 → 按钮亮起，文案"应用"（未跑）；点 → 看到绿色"已应用：W 4→6，QPS x→x"，2s 后淡出；config.yaml diff 确认 workers=6
3. 启动该模型 → "应用并重启" 文案出现
4. 跑动状态再调 Workers=10 → 点应用 → 卡片状态闪一次"未运行"再回"运行中"，inflight 重新爬升
5. Workers=33 → 点应用 → 不发请求，黄底警告条出现，"取消"和"确认应用"两按钮
6. 点取消 → 警告条消失；改输入回 8 → 警告条也消失
7. Workers=64 / QPS=200 → 警告条；点确认应用 → 真发请求，正常生效
8. PATCH 失败模拟（临时把 config.yaml 设 chmod 444）→ 红色 errBanner 出现 "调档失败 · 500 ..."；输入框值保留

- [ ] **Step 6.8: Commit**

```bash
git add benchmark/internal/server/ui/console.js
git commit -m "feat(benchmark/ui): 卡片底部增加 Workers/QPS 调档行

- 渲染调档区 DOM（buildSkeleton 卡片模板）
- 输入差异检测 → 应用按钮 enable / disable
- 软上限 Workers>32 或 QPS>100 → 黄色 inline 警告条 + 二次确认
- PATCH 调用 + 绿色 toast（成功）+ 红色 errBanner（失败）
- 轮询同步：focus 中的输入框不被覆写
- 应用期间所有按钮 disable 防双击

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

## Task 7: README 补充（docker 部署调档持久化指引）

**Files:**
- Modify: `benchmark/README.md`

- [ ] **Step 7.1: 在 "Docker 部署" 章节加调档说明**

找到 README 里 "Docker 部署" 章节内"常见操作"小节，追加：

```markdown
### UI 调档持久化（Docker 用户）

UI 上改 Workers / QPS 会写回 `/app/config.yaml`。默认部署里这个文件
是镜像内基线（容器重建丢失）。要让调档跨重启保留，把宿主 `config.yaml`
挂成可写：

```yaml
# docker-compose.yml
services:
  benchmark:
    volumes:
      - bench-data:/app/data
      - ./config.yaml:/app/config.yaml      # 注意：不要加 :ro
```

挂成 `:ro` 时 PATCH 会返回 500 `persist config: ... read-only file system`，
这是预期行为。
```

- [ ] **Step 7.2: 验证 markdown 渲染**

```bash
# 一目验证：能找到新增段落即可
grep -A 6 "UI 调档持久化" benchmark/README.md
```

Expected: 命中

- [ ] **Step 7.3: Commit**

```bash
git add benchmark/README.md
git commit -m "docs(benchmark): README 补充 UI 调档持久化的 docker 挂载建议

挂 ./config.yaml:/app/config.yaml（去 :ro），让 UI 调出的
workers/qps 跨容器重启保留。

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

## Task 8: 验收 + 全量回归

**Files:** （无新改动）

- [ ] **Step 8.1: 全量测试**

```bash
go test ./benchmark/...
```

Expected: 全 PASS（应有 38+ 个用例）

- [ ] **Step 8.2: 端到端手测清单**

启动：

```bash
./benchmark/benchmark.sh restart
open http://localhost:8765    # macOS；其他系统手动浏览
```

按以下逐项过（spec §8.2 的 8 条 + 边界）：

- [ ] 输入与 cfg 相同 → 按钮 disabled
- [ ] 输入与 cfg 不同 → 按钮 enable，文案随运行状态切换（应用 / 应用并重启）
- [ ] Workers=33 或 QPS=101 → 警告条展开
- [ ] 警告条：取消、改值、确认应用 三路径都生效
- [ ] PATCH 成功（未跑）→ 绿色 toast + 卡片头部 conf 行更新
- [ ] PATCH 成功（在跑）→ 状态先 "未运行" 再 "运行中"，inflight 归零再起
- [ ] PATCH 失败（chmod 444 config.yaml）→ 红色 errBanner，输入框值保留；记得改回 644
- [ ] 编辑中（输入框 focus）→ 1.5s 轮询不覆写
- [ ] 启动 / 停止 / 应用 三按钮在请求进行中互斥 disable
- [ ] config.yaml 实际内容确实被改写（diff 验证）

- [ ] **Step 8.3: docker 验证（跳过 — 服务器侧）**

如果当前机器没起 docker daemon，跳过。在服务器侧第一次 `docker compose up -d --build` 时再验。

- [ ] **Step 8.4: 收尾**

```bash
git log --oneline -10
git status         # 应该 clean
```

Expected: 7 个 commit（Task 1-7 各一个）+ 工作区干净。

---

## Verification Summary

| 维度 | 验证手段 |
|---|---|
| 编译 | `go build ./benchmark/...` |
| 单测 | `go test ./benchmark/...` 全 PASS（38+ 用例） |
| API | curl PATCH 命中 200 / 400 / 404 / 405 / 500 各分支 |
| YAML | diff 前后 config.yaml；reload 验证字段值 |
| UI | 8.2 清单 10 项手测全过 |
| 回归 | 既有启动/停止/总览/曲线全部不受影响 |

## Risk Notes

- **YAML 字段膨胀**：`mergeDefaults` 会把每个 model 从 defaults 拷出 `BaseURL/Timeout/Stream/MaxTokens/Temperature/Categories`，marshal 后每个 model 块会包含这些字段（即使原 yaml 里只写了 `name/workers/qps`）。用户已接受"格式变化"，但要注意：**不会影响行为**，Load 仍然能正确读回。
- **API Key 不会被写出**：`Model.APIKey` 标了 `yaml:"-"`，marshal 时跳过，安全。
- **lock 顺序**：`s.mu.Lock` → `sched.Stop()`/`sched.Start()`。scheduler 内部有 `sched.mu`，但其方法不回调 server，无环路，不死锁。spec §4.3 已说明。
- **docker 只读 mount**：用户挂 `:ro` 时 PATCH 失败属预期，README 已说明。
- **embed 资产更新**：JS/CSS 改完必须 `go build` 重编再重启，否则浏览器拿到的还是旧资源。这是 `//go:embed` 的固有特性。

## Out of Scope

下列事项**本计划不做**（spec §11 已记录为后续候选）：

- 调 `max_tokens / stream / temperature / prompt_target_tokens` 等其他字段
- "预设档位"快捷切换
- 调档历史记录与归因
- 热调（动态增减 goroutine、不停服）
- 保留 yaml 注释（AST 改写方案）



















