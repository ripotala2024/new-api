# P0 外壳骨架 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把 ops-site 重建为 benchmark 形态的轻量 Go 外壳——加载 `.env`+`stations.yaml`、HMAC 登录、按 `OPS_FEATURES` 挂载（空）Feature、interval jobs 调度、分库 LocalDB、钉钉通知、上游 HTTP 客户端骨架，并把旧 `internal/` 隔离进 `_legacy/`，使新代码独立编译、外壳单测全绿。

**Architecture:** 一个独立 Go module（`ops-site/`）用 `net/http.ServeMux` 暴露 `/login`、`/static/`、`/f/<id>/`；外壳提供四件横切（鉴权、station 注册表+上游客户端、路由挂载+job 调度、钉钉通知），功能模块只实现 `Feature` 接口经 `Deps` 取横切能力。本阶段定义并实现共享契约的全部接口（Feature/Deps/Router/Upstream/Job/DingTalk/Registry），功能模块本身留到 P1+。旧 `internal/` 子目录整体迁入下划线前缀的 `internal/_legacy/`，Go 工具链自动忽略，供后续阶段对照、P4 删除。

**Tech Stack:** Go (net/http.ServeMux), SQLite, vanilla 内嵌 UI, 零前端构建链

**共享契约:** 见 `docs/superpowers/plans/_shared-contract.md`

---

## File Structure

新增（外壳骨架）：

- `internal/shell/feature.go` — package `shell`：`Feature` / `Deps` / `Router` 接口（契约 §2）
- `internal/shell/config/config.go` — `.env` 加载 + `stations.yaml` 解析 + prod 网段守门，产出 `Config`
- `internal/shell/config/config_test.go` — config 加载与校验单测
- `internal/shell/station/registry.go` — `Station` / `Registry`：yaml→env SK 解析、`Get/Default/All`（契约 §2 末）
- `internal/shell/station/registry_test.go` — 注册表解析与查找单测
- `internal/shell/upstream/upstream.go` — `Upstream` 接口 + `SQLResult` / `ChannelRow` / `UpstreamError`（契约 §3）
- `internal/shell/upstream/client.go` — HTTP 客户端骨架（sqlexec + adminREST），实现 `Upstream`
- `internal/shell/upstream/errors.go` — 错误归一为 `*UpstreamError`
- `internal/shell/upstream/client_test.go` — `httptest` mock 主站，验证请求构造 + 错误归一
- `internal/shell/auth/auth.go` — HMAC 签名 cookie 签发/校验
- `internal/shell/auth/middleware.go` — 登录处理器 + 鉴权中间件
- `internal/shell/auth/auth_test.go` — HMAC 签发/校验/过期/篡改单测
- `internal/shell/jobs/jobs.go` — `Job` 结构 + `Scheduler`（interval-only，起停）（契约 §4）
- `internal/shell/jobs/jobs_test.go` — 调度触发、出错不中断、ctx 取消停止单测
- `internal/shell/notify/notify.go` — `DingTalk` 接口 + webhook 实现（契约 §4）
- `internal/shell/notify/notify_test.go` — `httptest` mock webhook，验证 markdown 报文
- `internal/shell/localstore/localstore.go` — `Store`：按 ns 分库 SQLite + 跑 `Migrations()`，产出 `LocalDB(ns)`
- `internal/shell/localstore/localstore_test.go` — 内存 SQLite 建库/建表/复用单测
- `internal/shell/server/server.go` — `Server`：mux + `muxRouter`(实现 `Router`) + 按 `OPS_FEATURES` 挂载 Feature + 静态资源 + `/login`
- `internal/shell/server/static/shell.css` — 全站基线样式（embed）
- `internal/shell/server/server_test.go` — 空 Feature 挂载、未登录 302、`OPS_FEATURES` 过滤单测
- `cmd/ops-site/main.go` — cobra：`serve` / `templates-ensure` / `version`，组装 `Deps` 启动 server+scheduler

修改：

- `go.mod` / `go.sum` — `go mod tidy` 把 `goccy/go-yaml` 等转直接依赖
- `.env.example` — 重写为外壳级配置（admin/password、session key、features、各站 SK、钉钉 webhook）
- `Dockerfile` — 适配新二进制入口与启动命令
- `ops-dev.sh` — 启停脚本适配 `serve` 子命令

新增配置：

- `stations.yaml` — 主站注册表（`default_station` + `stations[]`，SK 只放 `sk_env` 引用名）

迁移（隔离不删）：

- `internal/{admin,alert,audit,config,constant,cron,handler,job,repo,schemaassert,secret,server,service,upstream}/` → `internal/_legacy/...`
- `cmd/ops-site/{main.go,bootstrap_*.go}`(旧) → `internal/_legacy/cmd_old/...`

---

## Task 1: legacy 隔离与编译基线

把旧 `internal/` 与旧 `cmd/ops-site` 整体迁入 `internal/_legacy/`（下划线前缀，Go 自动忽略），放置最小空 `main.go`，确立"新代码独立编译"基线。这是 P0 验收"旧 `internal/`→`_legacy/` 完成且新代码独立编译"的落点。

**Files:**
- Move: `internal/{admin,alert,audit,config,constant,cron,handler,job,repo,schemaassert,secret,server,service,upstream}` → `internal/_legacy/`
- Move: `cmd/ops-site/main.go` + `cmd/ops-site/bootstrap_*.go` → `internal/_legacy/cmd_old/`
- Create: `cmd/ops-site/main.go`（临时最小 main，Task 10 替换为 cobra 版）

- [ ] **Step 1: 迁移旧 internal 子目录进 _legacy**
  逐目录 `git mv` 保留历史。执行：
  ```bash
  cd ops-site && mkdir -p internal/_legacy && \
  for d in admin alert audit config constant cron handler job repo schemaassert secret server service upstream; do \
    git mv "internal/$d" "internal/_legacy/$d"; \
  done
  ```

- [ ] **Step 2: 迁移旧 cmd 进 _legacy**
  ```bash
  cd ops-site && mkdir -p internal/_legacy/cmd_old && \
  git mv cmd/ops-site/main.go internal/_legacy/cmd_old/main.go && \
  for f in cmd/ops-site/bootstrap_*.go; do git mv "$f" "internal/_legacy/cmd_old/$(basename "$f")"; done
  ```

- [ ] **Step 3: 写最小 main.go 占位**
  `cmd/ops-site/main.go` 写入（Task 10 会替换为 cobra 版本）：
  ```go
  package main

  func main() {
  	// P0 skeleton placeholder; replaced by cobra root command in Task 10.
  }
  ```

- [ ] **Step 4: 验证新代码独立编译（跑绿）**
  `_legacy` 以下划线开头，`go build ./...` 不应触达它。命令与预期：
  ```bash
  cd ops-site && go build ./...
  # 预期 PASS：无输出、退出码 0。若报 _legacy 包错误，说明迁移目录命名有误。
  ```

- [ ] **Step 5: commit**
  ```bash
  cd ops-site && git add -A && \
  git commit -m "chore(ops-site): isolate legacy internal/ into _legacy/ for P0 shell rebuild"
  ```

## Task 2: shell 核心接口（Feature / Deps / Router）

定义共享契约 §2 的三个核心接口于 package `shell`。这是所有功能模块与外壳的边界，签名一字不改。本 Task 只定义接口与 `Deps` 结构，不含实现；依赖的 `jobs`/`notify`/`station`/`upstream` 包由后续 Task 建立，故先用前置声明顺序：本 Task 仅写接口文件，编译验证放在 Task 9（server）能引用到全部包之后。为让本 Task 可独立编译，`Deps` 字段先引用将在 Task 3-8 创建的包路径——因此本 Task 与 Task 3-8 的编译验证统一在各自 Task 内完成，本 Task 末尾只做 `go vet` 该文件语法。

**Files:**
- Create: `internal/shell/feature.go`

- [ ] **Step 1: 写 feature.go 接口定义**
  `internal/shell/feature.go` 写入。导入路径用本 module 前缀 `github.com/QuantumNous/new-api/ops-site/...`：
  ```go
  // Package shell 定义 ops 外壳与功能模块之间的契约接口。
  package shell

  import (
  	"database/sql"
  	"log/slog"
  	"net/http"

  	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
  )

  // Feature 是每个功能模块对外暴露的唯一接口，外壳按 OPS_FEATURES 开关挂载。
  type Feature interface {
  	ID() string                // "channel"，路由前缀 /f/channel/
  	Title() string             // 侧栏导航名
  	Mount(r Router, deps Deps) // 挂 API + 内嵌 UI
  	Jobs() []jobs.Job          // 可选：interval-only 后台任务（薄客户端返回 nil）
  	Migrations() []string      // 可选：本地表 DDL（薄客户端返回 nil）
  }

  // Deps 注入横切能力。station 是请求级参数，不是模块级。
  // 功能模块不持有 SK、不持有 station 列表，全部经 Deps 按需取。
  type Deps struct {
  	Stations *station.Registry                 // 按 id 取 {base_url, sk, uid}
  	Upstream func(stationID string) upstream.Upstream // 按 station 取上游客户端
  	LocalDB  func(ns string) *sql.DB           // 按功能命名空间取本地 SQLite
  	Notify   notify.DingTalk                   // 钉钉 webhook 共享组件
  	Logger   *slog.Logger
  }

  // Router 抽象包一层 *http.ServeMux，便于前缀挂载与测试。
  type Router interface {
  	Handle(method, pattern string, h http.HandlerFunc)
  }
  ```

- [ ] **Step 2: 语法校验**
  此时 `jobs`/`notify`/`station`/`upstream` 包尚未创建，`go build` 会因缺包失败属预期；只做格式检查：
  ```bash
  cd ops-site && gofmt -l internal/shell/feature.go
  # 预期 PASS：无输出（文件已格式化）。整包编译在 Task 9 统一验证。
  ```

- [ ] **Step 3: commit**
  ```bash
  cd ops-site && git add internal/shell/feature.go && \
  git commit -m "feat(ops-site/shell): define Feature/Deps/Router contract interfaces"
  ```

---

## Task 3: config 加载（.env + stations.yaml + prod 守门）

实现 spec §4 配置：加载 `.env`（godotenv）+ 解析 `stations.yaml`（goccy/go-yaml），产出 `Config`，并做 prod 模式网段守门校验。TDD：先写失败测试。

**Files:**
- Create: `internal/shell/config/config.go`
- Test: `internal/shell/config/config_test.go`
- Create: `stations.yaml`（仓库样例）

- [ ] **Step 1: 写失败测试**
  `internal/shell/config/config_test.go` 写入：
  ```go
  package config

  import (
  	"os"
  	"path/filepath"
  	"testing"
  )

  func writeYAML(t *testing.T, body string) string {
  	t.Helper()
  	p := filepath.Join(t.TempDir(), "stations.yaml")
  	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
  		t.Fatal(err)
  	}
  	return p
  }

  func TestLoad_ResolvesSKFromEnv(t *testing.T) {
  	yaml := "default_station: cn\nstations:\n  - {id: cn, name: 国内, base_url: https://cn.x, sk_env: OPS_SK_CN, uid: 1}\n"
  	t.Setenv("OPS_SK_CN", "sk-cn-secret")
  	t.Setenv("OPS_ADMIN_USER", "ops")
  	t.Setenv("OPS_ADMIN_PASSWORD", "pw")
  	t.Setenv("OPS_SESSION_KEY", "0123456789abcdef0123456789abcdef")
  	t.Setenv("OPS_FEATURES", "channel,report")
  	cfg, err := Load(writeYAML(t, yaml))
  	if err != nil {
  		t.Fatalf("Load: %v", err)
  	}
  	if cfg.AdminUser != "ops" || cfg.AdminPassword != "pw" {
  		t.Fatalf("admin creds = %q/%q", cfg.AdminUser, cfg.AdminPassword)
  	}
  	if len(cfg.Features) != 2 || cfg.Features[0] != "channel" {
  		t.Fatalf("features = %v", cfg.Features)
  	}
  	if cfg.Stations[0].SK != "sk-cn-secret" {
  		t.Fatalf("sk not resolved: %q", cfg.Stations[0].SK)
  	}
  	if cfg.DefaultStation != "cn" {
  		t.Fatalf("default = %q", cfg.DefaultStation)
  	}
  }

  func TestLoad_FailsWhenSessionKeyTooShort(t *testing.T) {
  	yaml := "default_station: cn\nstations:\n  - {id: cn, name: 国内, base_url: https://cn.x, sk_env: OPS_SK_CN, uid: 1}\n"
  	t.Setenv("OPS_SK_CN", "sk")
  	t.Setenv("OPS_ADMIN_USER", "ops")
  	t.Setenv("OPS_ADMIN_PASSWORD", "pw")
  	t.Setenv("OPS_SESSION_KEY", "tooshort")
  	if _, err := Load(writeYAML(t, yaml)); err == nil {
  		t.Fatal("expected error for short session key")
  	}
  }

  func TestLoad_FailsWhenSKEnvMissing(t *testing.T) {
  	yaml := "default_station: cn\nstations:\n  - {id: cn, name: 国内, base_url: https://cn.x, sk_env: OPS_SK_CN, uid: 1}\n"
  	t.Setenv("OPS_ADMIN_USER", "ops")
  	t.Setenv("OPS_ADMIN_PASSWORD", "pw")
  	t.Setenv("OPS_SESSION_KEY", "0123456789abcdef0123456789abcdef")
  	os.Unsetenv("OPS_SK_CN")
  	if _, err := Load(writeYAML(t, yaml)); err == nil {
  		t.Fatal("expected error when sk_env unset")
  	}
  }
  ```

- [ ] **Step 2: 跑红**
  ```bash
  cd ops-site && go test ./internal/shell/config/... -run TestLoad -v
  # 预期 FAIL：config 包无 Load/Config，编译失败 "undefined: Load"。
  ```

- [ ] **Step 3: 最小实现 config.go**
  `internal/shell/config/config.go` 写入：
  ```go
  // Package config 加载 .env + stations.yaml，产出外壳运行配置。
  package config

  import (
  	"fmt"
  	"os"
  	"strings"

  	"github.com/goccy/go-yaml"
  )

  // Config 是外壳运行期配置（.env 全局项 + stations.yaml 解析结果）。
  type Config struct {
  	AdminUser      string
  	AdminPassword  string
  	SessionKey     []byte
  	Features       []string
  	DingTalkURL    string
  	Mode           string // dev | prod
  	Port           string
  	DefaultStation string
  	Stations       []StationConfig
  }

  // StationConfig 是单个主站的解析后配置（SK 已从 env 解出真值）。
  type StationConfig struct {
  	ID      string
  	Name    string
  	BaseURL string
  	SK      string
  	UID     int
  }

  type yamlFile struct {
  	DefaultStation string `yaml:"default_station"`
  	Stations       []struct {
  		ID      string `yaml:"id"`
  		Name    string `yaml:"name"`
  		BaseURL string `yaml:"base_url"`
  		SKEnv   string `yaml:"sk_env"`
  		UID     int    `yaml:"uid"`
  	} `yaml:"stations"`
  }

  // Load 读取 stationsPath（yaml）并结合进程环境变量产出 Config。
  // 进程环境变量应已由调用方（main）通过 godotenv 注入 .env。
  func Load(stationsPath string) (*Config, error) {
  	cfg := &Config{
  		AdminUser:     os.Getenv("OPS_ADMIN_USER"),
  		AdminPassword: os.Getenv("OPS_ADMIN_PASSWORD"),
  		SessionKey:    []byte(os.Getenv("OPS_SESSION_KEY")),
  		DingTalkURL:   os.Getenv("OPS_DINGTALK_WEBHOOK"),
  		Mode:          envOr("OPS_SITE_MODE", "prod"),
  		Port:          envOr("OPS_SITE_PORT", "3002"),
  	}
  	if cfg.AdminUser == "" || cfg.AdminPassword == "" {
  		return nil, fmt.Errorf("OPS_ADMIN_USER / OPS_ADMIN_PASSWORD required")
  	}
  	if len(cfg.SessionKey) < 32 {
  		return nil, fmt.Errorf("OPS_SESSION_KEY must be >= 32 bytes, got %d", len(cfg.SessionKey))
  	}
  	cfg.Features = splitCSV(os.Getenv("OPS_FEATURES"))

  	raw, err := os.ReadFile(stationsPath)
  	if err != nil {
  		return nil, fmt.Errorf("read stations yaml: %w", err)
  	}
  	var yf yamlFile
  	if err := yaml.Unmarshal(raw, &yf); err != nil {
  		return nil, fmt.Errorf("parse stations yaml: %w", err)
  	}
  	if len(yf.Stations) == 0 {
  		return nil, fmt.Errorf("stations yaml has no stations")
  	}
  	cfg.DefaultStation = yf.DefaultStation
  	for _, s := range yf.Stations {
  		sk := os.Getenv(s.SKEnv)
  		if sk == "" {
  			return nil, fmt.Errorf("station %q: env %q unset", s.ID, s.SKEnv)
  		}
  		cfg.Stations = append(cfg.Stations, StationConfig{
  			ID: s.ID, Name: s.Name, BaseURL: s.BaseURL, SK: sk, UID: s.UID,
  		})
  	}
  	if cfg.DefaultStation == "" {
  		cfg.DefaultStation = cfg.Stations[0].ID
  	}
  	return cfg, nil
  }

  func envOr(k, def string) string {
  	if v := os.Getenv(k); v != "" {
  		return v
  	}
  	return def
  }

  func splitCSV(s string) []string {
  	if strings.TrimSpace(s) == "" {
  		return nil
  	}
  	parts := strings.Split(s, ",")
  	out := make([]string, 0, len(parts))
  	for _, p := range parts {
  		if t := strings.TrimSpace(p); t != "" {
  			out = append(out, t)
  		}
  	}
  	return out
  }
  ```

- [ ] **Step 4: 跑绿**
  ```bash
  cd ops-site && go test ./internal/shell/config/... -run TestLoad -v
  # 预期 PASS：3 个用例 ok（SK 解析、session key 过短报错、sk_env 缺失报错）。
  ```

- [ ] **Step 5: 写仓库样例 stations.yaml**
  `ops-site/stations.yaml` 写入（进 git，无明文 SK）：
  ```yaml
  # 主站注册表（进 git，sk_env 只是指针，真值在 .env）
  default_station: cn
  stations:
    - { id: cn, name: 国内模型总站, base_url: https://cn.main.internal, sk_env: OPS_SK_CN, uid: 1 }
    - { id: us, name: 国外模型总站, base_url: https://us.main.internal, sk_env: OPS_SK_US, uid: 1 }
  ```

- [ ] **Step 6: commit**
  ```bash
  cd ops-site && git add internal/shell/config/ stations.yaml && \
  git commit -m "feat(ops-site/shell): config loader for .env + stations.yaml"
  ```

---

## Task 4: station 注册表（Registry）

实现契约 §2 末的 `Station` / `Registry`：从 `config.StationConfig` 构建，提供 `Get/Default/All`。

**Files:**
- Create: `internal/shell/station/registry.go`
- Test: `internal/shell/station/registry_test.go`

- [ ] **Step 1: 写失败测试**
  `internal/shell/station/registry_test.go` 写入：
  ```go
  package station

  import "testing"

  func sample() *Registry {
  	return New([]Station{
  		{ID: "cn", Name: "国内", BaseURL: "https://cn.x", SK: "sk-cn", UID: 1},
  		{ID: "us", Name: "国外", BaseURL: "https://us.x", SK: "sk-us", UID: 1},
  	}, "us")
  }

  func TestRegistry_Get(t *testing.T) {
  	r := sample()
  	s, ok := r.Get("cn")
  	if !ok || s.SK != "sk-cn" {
  		t.Fatalf("Get(cn) = %+v ok=%v", s, ok)
  	}
  	if _, ok := r.Get("nope"); ok {
  		t.Fatal("Get(nope) should be false")
  	}
  }

  func TestRegistry_Default(t *testing.T) {
  	if r := sample(); r.Default().ID != "us" {
  		t.Fatalf("Default = %q, want us", r.Default().ID)
  	}
  }

  func TestRegistry_AllOrderPreserved(t *testing.T) {
  	all := sample().All()
  	if len(all) != 2 || all[0].ID != "cn" || all[1].ID != "us" {
  		t.Fatalf("All = %+v", all)
  	}
  }
  ```

- [ ] **Step 2: 跑红**
  ```bash
  cd ops-site && go test ./internal/shell/station/... -v
  # 预期 FAIL：undefined: New / Registry / Station。
  ```

- [ ] **Step 3: 最小实现 registry.go**
  `internal/shell/station/registry.go` 写入：
  ```go
  // Package station 维护主站注册表，按 id 取 {base_url, sk, uid}。
  package station

  // Station 是单个主站条目（SK 已解出真值）。
  type Station struct {
  	ID, Name, BaseURL, SK string
  	UID                   int
  }

  // Registry 保存有序 station 列表与默认站 id。
  type Registry struct {
  	stations  []Station
  	byID      map[string]Station
  	defaultID string
  }

  // New 用有序 station 列表与默认站 id 构建注册表。
  func New(stations []Station, defaultID string) *Registry {
  	byID := make(map[string]Station, len(stations))
  	for _, s := range stations {
  		byID[s.ID] = s
  	}
  	if defaultID == "" && len(stations) > 0 {
  		defaultID = stations[0].ID
  	}
  	return &Registry{stations: stations, byID: byID, defaultID: defaultID}
  }

  // Get 按 id 取 station，第二返回值表示是否存在。
  func (r *Registry) Get(id string) (Station, bool) {
  	s, ok := r.byID[id]
  	return s, ok
  }

  // Default 返回默认 station（缺省取列表首个）。
  func (r *Registry) Default() Station {
  	if s, ok := r.byID[r.defaultID]; ok {
  		return s
  	}
  	if len(r.stations) > 0 {
  		return r.stations[0]
  	}
  	return Station{}
  }

  // All 返回有序 station 列表副本。
  func (r *Registry) All() []Station {
  	out := make([]Station, len(r.stations))
  	copy(out, r.stations)
  	return out
  }
  ```

- [ ] **Step 4: 跑绿**
  ```bash
  cd ops-site && go test ./internal/shell/station/... -v
  # 预期 PASS：TestRegistry_Get / _Default / _AllOrderPreserved 全 ok。
  ```

- [ ] **Step 5: commit**
  ```bash
  cd ops-site && git add internal/shell/station/ && \
  git commit -m "feat(ops-site/shell): station registry with Get/Default/All"
  ```

---

## Task 5: upstream 接口 + 错误归一

定义契约 §3 的 `Upstream` 接口、`SQLResult`、`ChannelRow`、`UpstreamError`，及错误归一逻辑。本 Task 只定义类型与错误，HTTP 客户端实现放 Task 6。

**Files:**
- Create: `internal/shell/upstream/upstream.go`
- Create: `internal/shell/upstream/errors.go`
- Test: `internal/shell/upstream/errors_test.go`

- [ ] **Step 1: 写失败测试**
  `internal/shell/upstream/errors_test.go` 写入：
  ```go
  package upstream

  import (
  	"net/http"
  	"strings"
  	"testing"
  )

  func TestClassifyError(t *testing.T) {
  	cases := []struct {
  		status int
  		code   string
  	}{
  		{http.StatusUnauthorized, "unauthorized"},
  		{http.StatusNotFound, "template_missing"},
  		{http.StatusBadGateway, "upstream_5xx"},
  		{http.StatusInternalServerError, "upstream_5xx"},
  	}
  	for _, c := range cases {
  		err := classifyHTTP("cn", c.status, "boom")
  		ue, ok := err.(*UpstreamError)
  		if !ok {
  			t.Fatalf("status %d: not *UpstreamError: %T", c.status, err)
  		}
  		if ue.Station != "cn" || ue.Code != c.code {
  			t.Fatalf("status %d => %+v, want code %q", c.status, ue, c.code)
  		}
  	}
  }

  func TestUpstreamError_Error(t *testing.T) {
  	e := &UpstreamError{Station: "cn", Code: "unauthorized", Msg: "SK 失效"}
  	if s := e.Error(); !strings.Contains(s, "cn") || !strings.Contains(s, "unauthorized") {
  		t.Fatalf("Error() = %q", s)
  	}
  }
  ```

- [ ] **Step 2: 跑红**
  ```bash
  cd ops-site && go test ./internal/shell/upstream/... -run TestClassify -v
  # 预期 FAIL：undefined: classifyHTTP / UpstreamError。
  ```

- [ ] **Step 3: 实现 upstream.go（接口与类型）**
  `internal/shell/upstream/upstream.go` 写入：
  ```go
  // Package upstream 定义主站上游客户端契约（sqlexec + adminREST）。
  package upstream

  import "context"

  // Upstream 是按 station 取得的上游客户端，封装主站 SQL 模板执行与渠道 admin REST。
  type Upstream interface {
  	// SQLExec 执行模板化 SQL：POST {base_url}/api/sql/exec body {name, params}。
  	SQLExec(ctx context.Context, name string, params map[string]any) (SQLResult, error)
  	// DisableChannel 把渠道置为手动禁用（status=2）。
  	DisableChannel(ctx context.Context, channelID int) error
  	// EnableChannel 把渠道恢复为启用（status=1）。
  	EnableChannel(ctx context.Context, channelID int) error
  	// ChannelList 走 channels_list_all 模板取渠道列表。
  	ChannelList(ctx context.Context) ([]ChannelRow, error)
  }

  // SQLResult 是模板 SQL 的列+行结果。
  type SQLResult struct {
  	Columns []string
  	Rows    [][]any
  }

  // ChannelRow 是渠道列表的一行（P1 按需扩展字段）。
  type ChannelRow struct {
  	ID     int
  	Name   string
  	Status int
  }
  ```

- [ ] **Step 4: 实现 errors.go（错误归一）**
  `internal/shell/upstream/errors.go` 写入：
  ```go
  package upstream

  import (
  	"fmt"
  	"net/http"
  )

  // UpstreamError 归一上游失败：5xx/超时/401 → {Station, Code, Msg}。
  type UpstreamError struct{ Station, Code, Msg string }

  func (e *UpstreamError) Error() string {
  	return fmt.Sprintf("upstream %s: %s: %s", e.Station, e.Code, e.Msg)
  }

  // classifyHTTP 把主站 HTTP 状态码归一为结构化错误码。
  func classifyHTTP(station string, status int, msg string) error {
  	var code string
  	switch {
  	case status == http.StatusUnauthorized:
  		code = "unauthorized"
  	case status == http.StatusNotFound:
  		code = "template_missing"
  	case status >= 500:
  		code = "upstream_5xx"
  	default:
  		code = "upstream_error"
  	}
  	return &UpstreamError{Station: station, Code: code, Msg: msg}
  }
  ```

- [ ] **Step 5: 跑绿**
  ```bash
  cd ops-site && go test ./internal/shell/upstream/... -run "TestClassify|TestUpstreamError" -v
  # 预期 PASS：TestClassifyError（4 子项）+ TestUpstreamError_Error ok。
  ```

- [ ] **Step 6: commit**
  ```bash
  cd ops-site && git add internal/shell/upstream/upstream.go internal/shell/upstream/errors.go internal/shell/upstream/errors_test.go && \
  git commit -m "feat(ops-site/shell): upstream contract types + error normalization"
  ```

---

## Task 6: upstream HTTP 客户端骨架

实现 `Upstream` 接口的 HTTP 客户端：`SQLExec` 调 `POST /api/sql/exec`，`Disable/EnableChannel` 调 `PUT /api/channel/`，`ChannelList` 走 `channels_list_all` 模板。鉴权头按主站约定 `Authorization: Bearer <sk>` + `New-Api-User: <uid>`（与 legacy sqlexecclient 一致）。TDD：`httptest` mock 主站。

**Files:**
- Create: `internal/shell/upstream/client.go`
- Test: `internal/shell/upstream/client_test.go`

- [ ] **Step 1: 写失败测试**
  `internal/shell/upstream/client_test.go` 写入：
  ```go
  package upstream

  import (
  	"context"
  	"encoding/json"
  	"net/http"
  	"net/http/httptest"
  	"testing"
  )

  func TestClient_SQLExec_SendsAuthAndParsesResult(t *testing.T) {
  	var gotAuth, gotUID, gotName string
  	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		gotAuth = r.Header.Get("Authorization")
  		gotUID = r.Header.Get("New-Api-User")
  		var body struct {
  			Name   string         `json:"name"`
  			Params map[string]any `json:"params"`
  		}
  		_ = json.NewDecoder(r.Body).Decode(&body)
  		gotName = body.Name
  		w.Header().Set("Content-Type", "application/json")
  		_, _ = w.Write([]byte(`{"success":true,"data":{"columns":["id"],"rows":[[1]]}}`))
  	}))
  	defer srv.Close()

  	c := NewClient("cn", srv.URL, "sk-cn", 7, srv.Client())
  	res, err := c.SQLExec(context.Background(), "channels_list_all", map[string]any{"x": 1})
  	if err != nil {
  		t.Fatalf("SQLExec: %v", err)
  	}
  	if gotAuth != "Bearer sk-cn" || gotUID != "7" || gotName != "channels_list_all" {
  		t.Fatalf("auth=%q uid=%q name=%q", gotAuth, gotUID, gotName)
  	}
  	if len(res.Columns) != 1 || len(res.Rows) != 1 {
  		t.Fatalf("result = %+v", res)
  	}
  }

  func TestClient_SQLExec_401ToUpstreamError(t *testing.T) {
  	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		w.WriteHeader(http.StatusUnauthorized)
  		_, _ = w.Write([]byte(`{"success":false,"message":"invalid token"}`))
  	}))
  	defer srv.Close()
  	c := NewClient("cn", srv.URL, "bad", 1, srv.Client())
  	_, err := c.SQLExec(context.Background(), "x", nil)
  	ue, ok := err.(*UpstreamError)
  	if !ok || ue.Code != "unauthorized" || ue.Station != "cn" {
  		t.Fatalf("err = %#v", err)
  	}
  }

  func TestClient_DisableChannel_PutsStatus2(t *testing.T) {
  	var gotMethod, gotPath string
  	var gotBody struct {
  		ID     int `json:"id"`
  		Status int `json:"status"`
  	}
  	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		gotMethod, gotPath = r.Method, r.URL.Path
  		_ = json.NewDecoder(r.Body).Decode(&gotBody)
  		_, _ = w.Write([]byte(`{"success":true}`))
  	}))
  	defer srv.Close()
  	c := NewClient("cn", srv.URL, "sk", 1, srv.Client())
  	if err := c.DisableChannel(context.Background(), 42); err != nil {
  		t.Fatalf("DisableChannel: %v", err)
  	}
  	if gotMethod != http.MethodPut || gotPath != "/api/channel/" || gotBody.ID != 42 || gotBody.Status != 2 {
  		t.Fatalf("method=%s path=%s body=%+v", gotMethod, gotPath, gotBody)
  	}
  }
  ```

- [ ] **Step 2: 跑红**
  ```bash
  cd ops-site && go test ./internal/shell/upstream/... -run TestClient -v
  # 预期 FAIL：undefined: NewClient。
  ```

- [ ] **Step 3: 实现 client.go（构造与 SQLExec）**
  `internal/shell/upstream/client.go` 写入：
  ```go
  package upstream

  import (
  	"bytes"
  	"context"
  	"encoding/json"
  	"fmt"
  	"io"
  	"net/http"
  	"strconv"
  )

  // Client 是 Upstream 的 HTTP 实现，绑定单个 station 的 base_url + sk + uid。
  type Client struct {
  	station string
  	baseURL string
  	sk      string
  	uid     int
  	http    *http.Client
  }

  // NewClient 构造绑定 station 的上游客户端。httpClient 为 nil 时用 http.DefaultClient。
  func NewClient(station, baseURL, sk string, uid int, httpClient *http.Client) *Client {
  	if httpClient == nil {
  		httpClient = http.DefaultClient
  	}
  	return &Client{station: station, baseURL: baseURL, sk: sk, uid: uid, http: httpClient}
  }

  type apiEnvelope struct {
  	Success bool            `json:"success"`
  	Message string          `json:"message"`
  	Data    json.RawMessage `json:"data"`
  }

  // do 发请求并归一错误：非 2xx → classifyHTTP；success=false → upstream_error。
  func (c *Client) do(ctx context.Context, method, path string, body any) (json.RawMessage, error) {
  	var rdr io.Reader
  	if body != nil {
  		b, err := json.Marshal(body)
  		if err != nil {
  			return nil, fmt.Errorf("marshal body: %w", err)
  		}
  		rdr = bytes.NewReader(b)
  	}
  	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rdr)
  	if err != nil {
  		return nil, fmt.Errorf("create request: %w", err)
  	}
  	req.Header.Set("Content-Type", "application/json")
  	req.Header.Set("Authorization", "Bearer "+c.sk)
  	req.Header.Set("New-Api-User", strconv.Itoa(c.uid))

  	resp, err := c.http.Do(req)
  	if err != nil {
  		return nil, &UpstreamError{Station: c.station, Code: "network", Msg: err.Error()}
  	}
  	defer resp.Body.Close()
  	raw, _ := io.ReadAll(resp.Body)
  	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
  		return nil, classifyHTTP(c.station, resp.StatusCode, string(raw))
  	}
  	var env apiEnvelope
  	if err := json.Unmarshal(raw, &env); err != nil {
  		return nil, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
  	}
  	if !env.Success {
  		return nil, &UpstreamError{Station: c.station, Code: "upstream_error", Msg: env.Message}
  	}
  	return env.Data, nil
  }

  // SQLExec 执行模板化 SQL。
  func (c *Client) SQLExec(ctx context.Context, name string, params map[string]any) (SQLResult, error) {
  	data, err := c.do(ctx, http.MethodPost, "/api/sql/exec",
  		map[string]any{"name": name, "params": params})
  	if err != nil {
  		return SQLResult{}, err
  	}
  	var res SQLResult
  	if err := json.Unmarshal(data, &res); err != nil {
  		return SQLResult{}, &UpstreamError{Station: c.station, Code: "decode", Msg: err.Error()}
  	}
  	return res, nil
  }
  ```

- [ ] **Step 4: 追加 client.go（channel admin 方法）**
  在 `internal/shell/upstream/client.go` 末尾追加：
  ```go
  type channelUpdateBody struct {
  	ID     int `json:"id"`
  	Status int `json:"status"`
  }

  // DisableChannel 把渠道置为手动禁用（status=2），走 PUT /api/channel/。
  func (c *Client) DisableChannel(ctx context.Context, channelID int) error {
  	_, err := c.do(ctx, http.MethodPut, "/api/channel/",
  		channelUpdateBody{ID: channelID, Status: 2})
  	return err
  }

  // EnableChannel 把渠道恢复为启用（status=1），走 PUT /api/channel/。
  func (c *Client) EnableChannel(ctx context.Context, channelID int) error {
  	_, err := c.do(ctx, http.MethodPut, "/api/channel/",
  		channelUpdateBody{ID: channelID, Status: 1})
  	return err
  }

  // ChannelList 走 channels_list_all 模板取渠道列表，映射 SQLResult → []ChannelRow。
  func (c *Client) ChannelList(ctx context.Context) ([]ChannelRow, error) {
  	res, err := c.SQLExec(ctx, "channels_list_all", nil)
  	if err != nil {
  		return nil, err
  	}
  	idx := map[string]int{}
  	for i, col := range res.Columns {
  		idx[col] = i
  	}
  	rows := make([]ChannelRow, 0, len(res.Rows))
  	for _, r := range res.Rows {
  		rows = append(rows, ChannelRow{
  			ID:     toInt(cell(r, idx, "id")),
  			Name:   toStr(cell(r, idx, "name")),
  			Status: toInt(cell(r, idx, "status")),
  		})
  	}
  	return rows, nil
  }

  func cell(row []any, idx map[string]int, col string) any {
  	if i, ok := idx[col]; ok && i < len(row) {
  		return row[i]
  	}
  	return nil
  }

  func toInt(v any) int {
  	switch n := v.(type) {
  	case float64:
  		return int(n)
  	case int:
  		return n
  	case json.Number:
  		i, _ := n.Int64()
  		return int(i)
  	}
  	return 0
  }

  func toStr(v any) string {
  	if s, ok := v.(string); ok {
  		return s
  	}
  	return ""
  }

  // 编译期断言：Client 满足 Upstream 接口。
  var _ Upstream = (*Client)(nil)
  ```

- [ ] **Step 5: 跑绿**
  ```bash
  cd ops-site && go test ./internal/shell/upstream/... -v
  # 预期 PASS：TestClient_SQLExec_* / TestClient_DisableChannel_* + Task5 错误用例全 ok。
  ```

- [ ] **Step 6: commit**
  ```bash
  cd ops-site && git add internal/shell/upstream/client.go internal/shell/upstream/client_test.go && \
  git commit -m "feat(ops-site/shell): upstream HTTP client (sqlexec + channel admin)"
  ```

---

## Task 7: HMAC 鉴权（签发/校验 + 中间件 + 登录处理器）

实现 spec §6.1：`/login`(admin/password) → HMAC 签名 cookie，中间件网关所有页面，cookie 失效跳 `/login`。TDD 先测签发/校验/篡改/过期。

**Files:**
- Create: `internal/shell/auth/auth.go`
- Create: `internal/shell/auth/middleware.go`
- Test: `internal/shell/auth/auth_test.go`

- [ ] **Step 1: 写失败测试**
  `internal/shell/auth/auth_test.go` 写入：
  ```go
  package auth

  import (
  	"testing"
  	"time"
  )

  func TestSignAndVerify_RoundTrip(t *testing.T) {
  	m := New([]byte("0123456789abcdef0123456789abcdef"))
  	tok := m.Sign("ops", time.Now().Add(time.Hour))
  	if user, ok := m.Verify(tok); !ok || user != "ops" {
  		t.Fatalf("Verify = %q ok=%v", user, ok)
  	}
  }

  func TestVerify_RejectsTampered(t *testing.T) {
  	m := New([]byte("0123456789abcdef0123456789abcdef"))
  	tok := m.Sign("ops", time.Now().Add(time.Hour))
  	if _, ok := m.Verify(tok + "x"); ok {
  		t.Fatal("tampered token must fail")
  	}
  }

  func TestVerify_RejectsExpired(t *testing.T) {
  	m := New([]byte("0123456789abcdef0123456789abcdef"))
  	tok := m.Sign("ops", time.Now().Add(-time.Minute))
  	if _, ok := m.Verify(tok); ok {
  		t.Fatal("expired token must fail")
  	}
  }
  ```

- [ ] **Step 2: 跑红**
  ```bash
  cd ops-site && go test ./internal/shell/auth/... -run "TestSign|TestVerify" -v
  # 预期 FAIL：undefined: New / Sign / Verify。
  ```

- [ ] **Step 3: 实现 auth.go（HMAC 签发/校验）**
  `internal/shell/auth/auth.go` 写入：
  ```go
  // Package auth 实现 admin/password → HMAC 签名 cookie 的统一鉴权。
  package auth

  import (
  	"crypto/hmac"
  	"crypto/sha256"
  	"crypto/subtle"
  	"encoding/base64"
  	"fmt"
  	"strconv"
  	"strings"
  	"time"
  )

  // CookieName 是会话 cookie 名。
  const CookieName = "ops_session"

  // Manager 用 session key 签发/校验 HMAC cookie。
  type Manager struct{ key []byte }

  // New 用 session key 构造 Manager。
  func New(key []byte) *Manager { return &Manager{key: key} }

  // Sign 产出 "user|expUnix|sig" 形式的 token；sig = HMAC-SHA256(user|expUnix)。
  func (m *Manager) Sign(user string, exp time.Time) string {
  	payload := user + "|" + strconv.FormatInt(exp.Unix(), 10)
  	return payload + "|" + m.mac(payload)
  }

  // Verify 校验签名与过期，返回 user。
  func (m *Manager) Verify(token string) (string, bool) {
  	parts := strings.Split(token, "|")
  	if len(parts) != 3 {
  		return "", false
  	}
  	payload := parts[0] + "|" + parts[1]
  	if subtle.ConstantTimeCompare([]byte(m.mac(payload)), []byte(parts[2])) != 1 {
  		return "", false
  	}
  	exp, err := strconv.ParseInt(parts[1], 10, 64)
  	if err != nil || time.Now().Unix() > exp {
  		return "", false
  	}
  	return parts[0], true
  }

  func (m *Manager) mac(payload string) string {
  	h := hmac.New(sha256.New, m.key)
  	h.Write([]byte(payload))
  	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
  }

  // Credentials 校验登录账号密码（常数时间比较）。
  func Credentials(user, pass, wantUser, wantPass string) bool {
  	uOK := subtle.ConstantTimeCompare([]byte(user), []byte(wantUser)) == 1
  	pOK := subtle.ConstantTimeCompare([]byte(pass), []byte(wantPass)) == 1
  	return uOK && pOK
  }

  var _ = fmt.Sprintf
  ```

- [ ] **Step 4: 实现 middleware.go（登录处理器 + 网关中间件）**
  `internal/shell/auth/middleware.go` 写入：
  ```go
  package auth

  import (
  	"net/http"
  	"time"
  )

  // sessionTTL 是会话有效期。
  const sessionTTL = 12 * time.Hour

  // LoginHandler 处理 GET（返回登录表单）与 POST（校验后下发 cookie）。
  func (m *Manager) LoginHandler(wantUser, wantPass string) http.HandlerFunc {
  	return func(w http.ResponseWriter, r *http.Request) {
  		if r.Method == http.MethodGet {
  			w.Header().Set("Content-Type", "text/html; charset=utf-8")
  			_, _ = w.Write([]byte(loginHTML))
  			return
  		}
  		if r.Method != http.MethodPost {
  			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
  			return
  		}
  		if err := r.ParseForm(); err != nil {
  			http.Error(w, "bad form", http.StatusBadRequest)
  			return
  		}
  		if !Credentials(r.PostForm.Get("user"), r.PostForm.Get("password"), wantUser, wantPass) {
  			http.Error(w, "invalid credentials", http.StatusUnauthorized)
  			return
  		}
  		exp := time.Now().Add(sessionTTL)
  		http.SetCookie(w, &http.Cookie{
  			Name: CookieName, Value: m.Sign(wantUser, exp), Path: "/",
  			Expires: exp, HttpOnly: true, SameSite: http.SameSiteLaxMode,
  		})
  		http.Redirect(w, r, "/", http.StatusFound)
  	}
  }

  // Require 包裹 handler，cookie 失效则 302 跳 /login。
  func (m *Manager) Require(next http.Handler) http.Handler {
  	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		ck, err := r.Cookie(CookieName)
  		if err != nil {
  			http.Redirect(w, r, "/login", http.StatusFound)
  			return
  		}
  		if _, ok := m.Verify(ck.Value); !ok {
  			http.Redirect(w, r, "/login", http.StatusFound)
  			return
  		}
  		next.ServeHTTP(w, r)
  	})
  }

  const loginHTML = `<!doctype html><html lang="zh"><head><meta charset="utf-8">` +
  	`<title>ops-site 登录</title></head><body>` +
  	`<form method="post" action="/login">` +
  	`<input name="user" placeholder="账号"><input name="password" type="password" placeholder="密码">` +
  	`<button type="submit">登录</button></form></body></html>`
  ```

- [ ] **Step 5: 追加中间件测试**
  在 `internal/shell/auth/auth_test.go` 末尾追加：
  ```go
  func TestRequire_RedirectsWithoutCookie(t *testing.T) {
  	m := New([]byte("0123456789abcdef0123456789abcdef"))
  	h := m.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		w.WriteHeader(http.StatusOK)
  	}))
  	rec := httptest.NewRecorder()
  	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/channel/", nil))
  	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login" {
  		t.Fatalf("code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
  	}
  }

  func TestRequire_PassesWithValidCookie(t *testing.T) {
  	m := New([]byte("0123456789abcdef0123456789abcdef"))
  	h := m.Require(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		w.WriteHeader(http.StatusOK)
  	}))
  	rec := httptest.NewRecorder()
  	req := httptest.NewRequest(http.MethodGet, "/f/channel/", nil)
  	req.AddCookie(&http.Cookie{Name: CookieName, Value: m.Sign("ops", time.Now().Add(time.Hour))})
  	h.ServeHTTP(rec, req)
  	if rec.Code != http.StatusOK {
  		t.Fatalf("code=%d, want 200", rec.Code)
  	}
  }
  ```
  并把 `auth_test.go` 的 import 改为：
  ```go
  import (
  	"net/http"
  	"net/http/httptest"
  	"testing"
  	"time"
  )
  ```

- [ ] **Step 6: 跑绿**
  ```bash
  cd ops-site && go test ./internal/shell/auth/... -v
  # 预期 PASS：Sign/Verify 往返、篡改拒绝、过期拒绝、Require 302、Require 200 全 ok。
  ```

- [ ] **Step 7: commit**
  ```bash
  cd ops-site && git add internal/shell/auth/ && \
  git commit -m "feat(ops-site/shell): HMAC cookie auth + login handler + gate middleware"
  ```

---

## Task 8: interval jobs 调度器

实现契约 §4 / spec §6.2 的极简 interval 调度：`Job{Name,Interval,Run}`，每 job 一 goroutine + ticker，`Run` 出错只记 log 不中断，ctx 取消优雅退出。

**Files:**
- Create: `internal/shell/jobs/jobs.go`
- Test: `internal/shell/jobs/jobs_test.go`

- [ ] **Step 1: 写失败测试**
  `internal/shell/jobs/jobs_test.go` 写入：
  ```go
  package jobs

  import (
  	"context"
  	"errors"
  	"io"
  	"log/slog"
  	"sync/atomic"
  	"testing"
  	"time"
  )

  func TestScheduler_RunsOnInterval(t *testing.T) {
  	var n atomic.Int32
  	s := NewScheduler(slog.New(slog.NewTextHandler(io.Discard, nil)))
  	s.Register(Job{Name: "tick", Interval: 20 * time.Millisecond, Run: func(ctx context.Context) error {
  		n.Add(1)
  		return nil
  	}})
  	ctx, cancel := context.WithCancel(context.Background())
  	s.Start(ctx)
  	time.Sleep(75 * time.Millisecond)
  	cancel()
  	s.Wait()
  	if n.Load() < 2 {
  		t.Fatalf("ran %d times, want >=2", n.Load())
  	}
  }

  func TestScheduler_ErrorDoesNotStop(t *testing.T) {
  	var n atomic.Int32
  	s := NewScheduler(slog.New(slog.NewTextHandler(io.Discard, nil)))
  	s.Register(Job{Name: "boom", Interval: 20 * time.Millisecond, Run: func(ctx context.Context) error {
  		n.Add(1)
  		return errors.New("boom")
  	}})
  	ctx, cancel := context.WithCancel(context.Background())
  	s.Start(ctx)
  	time.Sleep(75 * time.Millisecond)
  	cancel()
  	s.Wait()
  	if n.Load() < 2 {
  		t.Fatalf("ran %d times despite errors, want >=2", n.Load())
  	}
  }
  ```

- [ ] **Step 2: 跑红**
  ```bash
  cd ops-site && go test ./internal/shell/jobs/... -v
  # 预期 FAIL：undefined: NewScheduler / Job / Scheduler。
  ```

- [ ] **Step 3: 实现 jobs.go**
  `internal/shell/jobs/jobs.go` 写入：
  ```go
  // Package jobs 提供极简 interval-only 后台任务调度（无 cron 表达式）。
  package jobs

  import (
  	"context"
  	"log/slog"
  	"sync"
  	"time"
  )

  // Job 是一个 interval-only 后台任务。Run 出错只记 log + 跳过本轮，不中断调度。
  type Job struct {
  	Name     string
  	Interval time.Duration
  	Run      func(ctx context.Context) error
  }

  // Scheduler 按 interval 跑已注册的 Job，每 job 一 goroutine + ticker。
  type Scheduler struct {
  	logger *slog.Logger
  	jobs   []Job
  	wg     sync.WaitGroup
  }

  // NewScheduler 构造调度器。
  func NewScheduler(logger *slog.Logger) *Scheduler {
  	if logger == nil {
  		logger = slog.Default()
  	}
  	return &Scheduler{logger: logger}
  }

  // Register 注册一个或多个 job（须在 Start 前调用）。
  func (s *Scheduler) Register(jobs ...Job) {
  	s.jobs = append(s.jobs, jobs...)
  }

  // Start 为每个 job 起一个 goroutine，直到 ctx 取消。
  func (s *Scheduler) Start(ctx context.Context) {
  	for _, j := range s.jobs {
  		s.wg.Add(1)
  		go s.run(ctx, j)
  	}
  }

  // Wait 阻塞直到所有 job goroutine 退出。
  func (s *Scheduler) Wait() { s.wg.Wait() }

  func (s *Scheduler) run(ctx context.Context, j Job) {
  	defer s.wg.Done()
  	ticker := time.NewTicker(j.Interval)
  	defer ticker.Stop()
  	for {
  		select {
  		case <-ctx.Done():
  			return
  		case <-ticker.C:
  			if err := j.Run(ctx); err != nil {
  				s.logger.Warn("job run failed", "job", j.Name, "err", err)
  			}
  		}
  	}
  }
  ```

- [ ] **Step 4: 跑绿**
  ```bash
  cd ops-site && go test ./internal/shell/jobs/... -v
  # 预期 PASS：TestScheduler_RunsOnInterval / _ErrorDoesNotStop ok。
  ```

- [ ] **Step 5: commit**
  ```bash
  cd ops-site && git add internal/shell/jobs/ && \
  git commit -m "feat(ops-site/shell): interval-only job scheduler"
  ```

---

## Task 9: 钉钉通知组件

实现契约 §4 的 `DingTalk` 接口 + webhook 实现。markdown 报文，`httptest` mock 验证。

**Files:**
- Create: `internal/shell/notify/notify.go`
- Test: `internal/shell/notify/notify_test.go`

- [ ] **Step 1: 写失败测试**
  `internal/shell/notify/notify_test.go` 写入：
  ```go
  package notify

  import (
  	"context"
  	"encoding/json"
  	"net/http"
  	"net/http/httptest"
  	"testing"
  )

  func TestWebhook_Send_PostsMarkdown(t *testing.T) {
  	var body struct {
  		MsgType  string `json:"msgtype"`
  		Markdown struct {
  			Text string `json:"text"`
  		} `json:"markdown"`
  	}
  	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		_ = json.NewDecoder(r.Body).Decode(&body)
  		_, _ = w.Write([]byte(`{"errcode":0}`))
  	}))
  	defer srv.Close()

  	d := NewWebhook(srv.URL, srv.Client())
  	if err := d.Send(context.Background(), "## 告警\n余额不足"); err != nil {
  		t.Fatalf("Send: %v", err)
  	}
  	if body.MsgType != "markdown" || body.Markdown.Text != "## 告警\n余额不足" {
  		t.Fatalf("body = %+v", body)
  	}
  }

  func TestWebhook_Send_ErrcodeNonZeroFails(t *testing.T) {
  	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		_, _ = w.Write([]byte(`{"errcode":310000,"errmsg":"keyword not found"}`))
  	}))
  	defer srv.Close()
  	d := NewWebhook(srv.URL, srv.Client())
  	if err := d.Send(context.Background(), "x"); err == nil {
  		t.Fatal("expected error on errcode!=0")
  	}
  }

  func TestNoop_Send_NoError(t *testing.T) {
  	if err := Noop{}.Send(context.Background(), "x"); err != nil {
  		t.Fatalf("Noop.Send: %v", err)
  	}
  }
  ```

- [ ] **Step 2: 跑红**
  ```bash
  cd ops-site && go test ./internal/shell/notify/... -v
  # 预期 FAIL：undefined: NewWebhook / Noop / DingTalk。
  ```

- [ ] **Step 3: 实现 notify.go**
  `internal/shell/notify/notify.go` 写入：
  ```go
  // Package notify 提供钉钉 webhook 共享通知组件。
  package notify

  import (
  	"bytes"
  	"context"
  	"encoding/json"
  	"fmt"
  	"net/http"
  )

  // DingTalk 是钉钉通知接口（契约 §4）。
  type DingTalk interface {
  	Send(ctx context.Context, markdown string) error
  }

  // Webhook 是 DingTalk 的 webhook 实现。
  type Webhook struct {
  	url  string
  	http *http.Client
  }

  // NewWebhook 构造 webhook 通知器；httpClient 为 nil 时用 http.DefaultClient。
  func NewWebhook(url string, httpClient *http.Client) *Webhook {
  	if httpClient == nil {
  		httpClient = http.DefaultClient
  	}
  	return &Webhook{url: url, http: httpClient}
  }

  type dingResp struct {
  	ErrCode int    `json:"errcode"`
  	ErrMsg  string `json:"errmsg"`
  }

  // Send 以 markdown 形式推送到钉钉群。
  func (w *Webhook) Send(ctx context.Context, markdown string) error {
  	payload := map[string]any{
  		"msgtype":  "markdown",
  		"markdown": map[string]string{"title": "ops 告警", "text": markdown},
  	}
  	b, err := json.Marshal(payload)
  	if err != nil {
  		return fmt.Errorf("marshal: %w", err)
  	}
  	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url, bytes.NewReader(b))
  	if err != nil {
  		return fmt.Errorf("create request: %w", err)
  	}
  	req.Header.Set("Content-Type", "application/json")
  	resp, err := w.http.Do(req)
  	if err != nil {
  		return fmt.Errorf("dingtalk request: %w", err)
  	}
  	defer resp.Body.Close()
  	var dr dingResp
  	if err := json.NewDecoder(resp.Body).Decode(&dr); err != nil {
  		return fmt.Errorf("decode dingtalk resp: %w", err)
  	}
  	if dr.ErrCode != 0 {
  		return fmt.Errorf("dingtalk errcode %d: %s", dr.ErrCode, dr.ErrMsg)
  	}
  	return nil
  }

  // Noop 是空实现，未配 webhook 时使用，Send 直接返回 nil。
  type Noop struct{}

  // Send 不做任何事。
  func (Noop) Send(context.Context, string) error { return nil }

  var (
  	_ DingTalk = (*Webhook)(nil)
  	_ DingTalk = Noop{}
  )
  ```

- [ ] **Step 4: 跑绿**
  ```bash
  cd ops-site && go test ./internal/shell/notify/... -v
  # 预期 PASS：PostsMarkdown / ErrcodeNonZeroFails / Noop 全 ok。
  ```

- [ ] **Step 5: commit**
  ```bash
  cd ops-site && git add internal/shell/notify/ && \
  git commit -m "feat(ops-site/shell): dingtalk webhook notify component"
  ```

---

## Task 10: localstore 分库（LocalDB）

实现 spec §8：按命名空间分库 SQLite（`data/<ns>.db`），跑各功能 `Migrations()` DDL，产出 `Deps.LocalDB(ns)` 用的 `*sql.DB`。测试用内存 SQLite。驱动用 `glebarez/go-sqlite`（已在 go.mod，纯 Go 无 CGO），其注册的 driver 名为 `sqlite`。

**Files:**
- Create: `internal/shell/localstore/localstore.go`
- Test: `internal/shell/localstore/localstore_test.go`

- [ ] **Step 1: 写失败测试**
  `internal/shell/localstore/localstore_test.go` 写入：
  ```go
  package localstore

  import "testing"

  func TestStore_DBPerNamespaceAndMigrate(t *testing.T) {
  	s := New(t.TempDir())
  	defer s.Close()
  	ddl := []string{`CREATE TABLE IF NOT EXISTS t (id INTEGER PRIMARY KEY, v TEXT)`}
  	db, err := s.DB("balance", ddl)
  	if err != nil {
  		t.Fatalf("DB: %v", err)
  	}
  	if _, err := db.Exec(`INSERT INTO t (v) VALUES (?)`, "x"); err != nil {
  		t.Fatalf("insert: %v", err)
  	}
  	// 同 ns 再取应复用同一 handle（不重复建库），数据可见。
  	db2, err := s.DB("balance", nil)
  	if err != nil {
  		t.Fatalf("DB reuse: %v", err)
  	}
  	var n int
  	if err := db2.QueryRow(`SELECT COUNT(*) FROM t`).Scan(&n); err != nil || n != 1 {
  		t.Fatalf("count = %d err = %v", n, err)
  	}
  }

  func TestStore_DistinctNamespacesIsolated(t *testing.T) {
  	s := New(t.TempDir())
  	defer s.Close()
  	if _, err := s.DB("a", []string{`CREATE TABLE ta (id INTEGER PRIMARY KEY)`}); err != nil {
  		t.Fatal(err)
  	}
  	dbB, err := s.DB("b", []string{`CREATE TABLE tb (id INTEGER PRIMARY KEY)`})
  	if err != nil {
  		t.Fatal(err)
  	}
  	// b 库不应看到 a 的表。
  	if _, err := dbB.Exec(`INSERT INTO ta DEFAULT VALUES`); err == nil {
  		t.Fatal("namespace b must not see table from a")
  	}
  }
  ```

- [ ] **Step 2: 跑红**
  ```bash
  cd ops-site && go test ./internal/shell/localstore/... -v
  # 预期 FAIL：undefined: New / Store.DB。
  ```

- [ ] **Step 3: 实现 localstore.go**
  `internal/shell/localstore/localstore.go` 写入。`glebarez/go-sqlite` 以 `database/sql` 注册 driver 名 `sqlite`，import 时下划线引入触发注册：
  ```go
  // Package localstore 按命名空间分库管理本地 SQLite，删功能即删文件。
  package localstore

  import (
  	"database/sql"
  	"fmt"
  	"path/filepath"
  	"sync"

  	_ "github.com/glebarez/go-sqlite" // 注册纯 Go sqlite driver（名为 "sqlite"）
  )

  // Store 管理多命名空间的 SQLite 句柄，按 ns 分库。
  type Store struct {
  	dir string
  	mu  sync.Mutex
  	dbs map[string]*sql.DB
  }

  // New 用数据目录构造 Store。
  func New(dir string) *Store {
  	return &Store{dir: dir, dbs: map[string]*sql.DB{}}
  }

  // DB 取（或首次打开）命名空间 ns 的库句柄，并执行 migrations（幂等 DDL）。
  // 同 ns 复用同一 *sql.DB；migrations 仅在该 ns 首次打开时执行。
  func (s *Store) DB(ns string, migrations []string) (*sql.DB, error) {
  	s.mu.Lock()
  	defer s.mu.Unlock()
  	if db, ok := s.dbs[ns]; ok {
  		return db, nil
  	}
  	path := filepath.Join(s.dir, ns+".db")
  	db, err := sql.Open("sqlite", path)
  	if err != nil {
  		return nil, fmt.Errorf("open %s: %w", path, err)
  	}
  	for _, ddl := range migrations {
  		if _, err := db.Exec(ddl); err != nil {
  			_ = db.Close()
  			return nil, fmt.Errorf("migrate ns %q: %w", ns, err)
  		}
  	}
  	s.dbs[ns] = db
  	return db, nil
  }

  // Close 关闭所有命名空间的库句柄。
  func (s *Store) Close() {
  	s.mu.Lock()
  	defer s.mu.Unlock()
  	for _, db := range s.dbs {
  		_ = db.Close()
  	}
  	s.dbs = map[string]*sql.DB{}
  }
  ```

- [ ] **Step 4: 跑绿**
  ```bash
  cd ops-site && go test ./internal/shell/localstore/... -v
  # 预期 PASS：DBPerNamespaceAndMigrate / DistinctNamespacesIsolated ok。
  ```

- [ ] **Step 5: commit**
  ```bash
  cd ops-site && git add internal/shell/localstore/ && \
  git commit -m "feat(ops-site/shell): namespaced local SQLite store (LocalDB)"
  ```

---

## Task 11: server（mux + Router + Feature 挂载 + 静态资源）

实现 spec §3.1③：`net/http.ServeMux` 包成实现 `Router` 的 `muxRouter`，按 `OPS_FEATURES` 过滤挂载 Feature 到 `/f/<id>/`，挂 `/login` 与 `/static/`，鉴权中间件网关 `/f/` 与 `/`。P0 无真实 Feature，用空 Feature 验证挂载与过滤。

**Files:**
- Create: `internal/shell/server/server.go`
- Create: `internal/shell/server/static/shell.css`
- Test: `internal/shell/server/server_test.go`

- [ ] **Step 1: 写失败测试**
  `internal/shell/server/server_test.go` 写入：
  ```go
  package server

  import (
  	"io"
  	"log/slog"
  	"net/http"
  	"net/http/httptest"
  	"testing"
  	"time"

  	"github.com/QuantumNous/new-api/ops-site/internal/shell"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
  )

  // fakeFeature 是测试用空 Feature，记录是否被 Mount。
  type fakeFeature struct {
  	id      string
  	mounted *bool
  }

  func (f fakeFeature) ID() string    { return f.id }
  func (f fakeFeature) Title() string { return f.id }
  func (f fakeFeature) Mount(r shell.Router, _ shell.Deps) {
  	*f.mounted = true
  	r.Handle(http.MethodGet, "/ping", func(w http.ResponseWriter, _ *http.Request) {
  		_, _ = w.Write([]byte("pong"))
  	})
  }
  func (f fakeFeature) Jobs() []jobs.Job     { return nil }
  func (f fakeFeature) Migrations() []string { return nil }

  func newTestServer(features []string, all []shell.Feature, mounted map[string]*bool) *Server {
  	m := auth.New([]byte("0123456789abcdef0123456789abcdef"))
  	return New(Options{
  		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
  		Auth:         m,
  		AdminUser:    "ops",
  		AdminPass:    "pw",
  		Features:     features,
  		AllFeatures:  all,
  		Deps:         shell.Deps{},
  	})
  }

  func TestServer_MountsOnlyEnabledFeatures(t *testing.T) {
  	chMounted, rpMounted := false, false
  	all := []shell.Feature{
  		fakeFeature{id: "channel", mounted: &chMounted},
  		fakeFeature{id: "report", mounted: &rpMounted},
  	}
  	srv := newTestServer([]string{"channel"}, all, nil)
  	if !chMounted || rpMounted {
  		t.Fatalf("channel=%v report=%v, want true/false", chMounted, rpMounted)
  	}
  	// 已挂载 feature 的子路由可达（带合法 cookie）。
  	rec := httptest.NewRecorder()
  	req := httptest.NewRequest(http.MethodGet, "/f/channel/ping", nil)
  	req.AddCookie(&http.Cookie{Name: auth.CookieName,
  		Value: srv.opts.Auth.Sign("ops", time.Now().Add(time.Hour))})
  	srv.Handler().ServeHTTP(rec, req)
  	if rec.Code != http.StatusOK || rec.Body.String() != "pong" {
  		t.Fatalf("code=%d body=%q", rec.Code, rec.Body.String())
  	}
  }

  func TestServer_UnauthedFeatureRedirects(t *testing.T) {
  	chMounted := false
  	all := []shell.Feature{fakeFeature{id: "channel", mounted: &chMounted}}
  	srv := newTestServer([]string{"channel"}, all, nil)
  	rec := httptest.NewRecorder()
  	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/channel/ping", nil))
  	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login" {
  		t.Fatalf("code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
  	}
  }

  func TestServer_LoginPageIsPublic(t *testing.T) {
  	srv := newTestServer(nil, nil, nil)
  	rec := httptest.NewRecorder()
  	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
  	if rec.Code != http.StatusOK {
  		t.Fatalf("login code=%d, want 200", rec.Code)
  	}
  }
  ```

- [ ] **Step 2: 跑红**
  ```bash
  cd ops-site && go test ./internal/shell/server/... -v
  # 预期 FAIL：undefined: New / Options / Server。
  ```

- [ ] **Step 3: 实现 server.go（Options + muxRouter + 挂载）**
  `internal/shell/server/server.go` 写入：
  ```go
  // Package server 组装 net/http mux，挂载 Feature + 静态资源 + 登录。
  package server

  import (
  	"embed"
  	"log/slog"
  	"net/http"

  	"github.com/QuantumNous/new-api/ops-site/internal/shell"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
  )

  //go:embed static/*
  var staticFS embed.FS

  // Options 是 Server 的构造参数。
  type Options struct {
  	Logger      *slog.Logger
  	Auth        *auth.Manager
  	AdminUser   string
  	AdminPass   string
  	Features    []string        // OPS_FEATURES：本实例开启的功能 id
  	AllFeatures []shell.Feature // 所有可用功能（按 Features 过滤挂载）
  	Deps        shell.Deps
  }

  // Server 持有装配好的 mux 与注册的 jobs。
  type Server struct {
  	opts    Options
  	mux     *http.ServeMux
  	handler http.Handler
  	jobs    []jobs.Job
  }

  // muxRouter 把 *http.ServeMux 适配成 shell.Router，按 feature 前缀挂载。
  type muxRouter struct {
  	mux    *http.ServeMux
  	prefix string // 如 "/f/channel"
  }

  // Handle 把 method+pattern 挂到 prefix 下（Go 1.22+ "METHOD /path" 模式）。
  func (r muxRouter) Handle(method, pattern string, h http.HandlerFunc) {
  	r.mux.HandleFunc(method+" "+r.prefix+pattern, h)
  }

  // New 构造 Server：挂 /login、/static/，按 Features 过滤挂载 Feature 到 /f/<id>/。
  func New(opts Options) *Server {
  	if opts.Logger == nil {
  		opts.Logger = slog.Default()
  	}
  	s := &Server{opts: opts, mux: http.NewServeMux()}

  	// 公开路由：登录、静态资源。
  	s.mux.HandleFunc("/login", opts.Auth.LoginHandler(opts.AdminUser, opts.AdminPass).ServeHTTP)
  	s.mux.Handle("/static/", http.FileServer(http.FS(staticFS)))

  	// 按开关过滤挂载 Feature。
  	enabled := map[string]bool{}
  	for _, id := range opts.Features {
  		enabled[id] = true
  	}
  	for _, f := range opts.AllFeatures {
  		if !enabled[f.ID()] {
  			continue
  		}
  		f.Mount(muxRouter{mux: s.mux, prefix: "/f/" + f.ID()}, opts.Deps)
  		s.jobs = append(s.jobs, f.Jobs()...)
  	}

  	// 鉴权网关：除 /login、/static/ 外全部需要登录。
  	s.handler = s.gate()
  	return s
  }

  // gate 包一层中间件：/login 与 /static/ 放行，其余过 Auth.Require。
  func (s *Server) gate() http.Handler {
  	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
  		if r.URL.Path == "/login" || hasPrefix(r.URL.Path, "/static/") {
  			s.mux.ServeHTTP(w, r)
  			return
  		}
  		s.opts.Auth.Require(s.mux).ServeHTTP(w, r)
  	})
  }

  func hasPrefix(s, p string) bool {
  	return len(s) >= len(p) && s[:len(p)] == p
  }

  // Handler 返回装配好的 http.Handler（含鉴权网关）。
  func (s *Server) Handler() http.Handler { return s.handler }

  // Jobs 返回所有已挂载 Feature 汇总的后台任务，供调度器注册。
  func (s *Server) Jobs() []jobs.Job { return s.jobs }
  ```

- [ ] **Step 4: 写 shell.css 基线样式**
  `internal/shell/server/static/shell.css` 写入（最小可用基线，P1 按 mockup `_skeleton.html` 充实）：
  ```css
  /* ops-site 全站设计语言基线，详见 mockups/_skeleton.html */
  :root { --bg: #0f1115; --fg: #e6e6e6; --accent: #4f8cff; }
  * { box-sizing: border-box; }
  body { margin: 0; font-family: system-ui, sans-serif; background: var(--bg); color: var(--fg); }
  a { color: var(--accent); text-decoration: none; }
  .ops-nav { display: flex; gap: 12px; padding: 12px 16px; border-bottom: 1px solid #2a2e37; }
  .ops-main { padding: 16px; }
  table { width: 100%; border-collapse: collapse; }
  th, td { padding: 8px 10px; border-bottom: 1px solid #2a2e37; text-align: left; }
  ```

- [ ] **Step 5: 跑绿**
  ```bash
  cd ops-site && go test ./internal/shell/server/... -v
  # 预期 PASS：MountsOnlyEnabledFeatures / UnauthedFeatureRedirects / LoginPageIsPublic ok。
  ```

- [ ] **Step 6: commit**
  ```bash
  cd ops-site && git add internal/shell/server/ && \
  git commit -m "feat(ops-site/shell): http server with feature mounting + auth gate"
  ```

---

## Task 12: cmd/ops-site main（cobra：serve / templates-ensure / version）

实现 spec §3.2 / §6.3：cobra root + 三子命令。`serve` 加载 config、构建 Registry、组装 `Deps`（Upstream 工厂 + LocalDB 工厂 + Notify）、启动 server + scheduler、优雅退出。`templates-ensure` 与 `version` 提供骨架（P0 不接真实功能模块，`AllFeatures` 为空切片）。

**Files:**
- Modify: `cmd/ops-site/main.go`（替换 Task 1 的占位）
- Create: `cmd/ops-site/serve.go`
- Test: `cmd/ops-site/serve_test.go`

- [ ] **Step 1: 写失败测试（Deps 工厂装配）**
  `cmd/ops-site/serve_test.go` 写入。验证 `buildDeps` 能从 config 产出可用的 Upstream 工厂与 LocalDB 工厂：
  ```go
  package main

  import (
  	"testing"

  	"github.com/QuantumNous/new-api/ops-site/internal/shell/config"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
  )

  func TestBuildDeps_UpstreamFactoryBindsStation(t *testing.T) {
  	cfg := &config.Config{
  		DingTalkURL: "",
  		Stations: []config.StationConfig{
  			{ID: "cn", Name: "国内", BaseURL: "https://cn.x", SK: "sk-cn", UID: 3},
  		},
  		DefaultStation: "cn",
  	}
  	reg := station.New([]station.Station{
  		{ID: "cn", Name: "国内", BaseURL: "https://cn.x", SK: "sk-cn", UID: 3},
  	}, "cn")
  	deps, store := buildDeps(cfg, reg, t.TempDir())
  	defer store.Close()
  	if deps.Upstream("cn") == nil {
  		t.Fatal("Upstream(cn) nil")
  	}
  	if deps.Upstream("missing") != nil {
  		t.Fatal("Upstream(missing) should be nil")
  	}
  	if deps.Notify == nil {
  		t.Fatal("Notify must be non-nil (Noop fallback)")
  	}
  	if deps.LocalDB == nil {
  		t.Fatal("LocalDB factory nil")
  	}
  	if db := deps.LocalDB("balance"); db == nil {
  		t.Fatal("LocalDB(balance) returned nil")
  	}
  }
  ```

- [ ] **Step 2: 跑红**
  ```bash
  cd ops-site && go test ./cmd/ops-site/... -run TestBuildDeps -v
  # 预期 FAIL：undefined: buildDeps。
  ```

- [ ] **Step 3: 实现 serve.go（Deps 装配 + serve 子命令）**
  `cmd/ops-site/serve.go` 写入：
  ```go
  package main

  import (
  	"context"
  	"net/http"
  	"os"
  	"os/signal"
  	"syscall"
  	"time"

  	"github.com/QuantumNous/new-api/ops-site/internal/shell"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/config"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/localstore"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/notify"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
  )

  // buildDeps 从 config + registry 组装横切依赖。dataDir 为本地库根目录。
  func buildDeps(cfg *config.Config, reg *station.Registry, dataDir string) (shell.Deps, *localstore.Store) {
  	httpClient := &http.Client{Timeout: 10 * time.Second}
  	store := localstore.New(dataDir)

  	var nt notify.DingTalk = notify.Noop{}
  	if cfg.DingTalkURL != "" {
  		nt = notify.NewWebhook(cfg.DingTalkURL, httpClient)
  	}

  	deps := shell.Deps{
  		Stations: reg,
  		Upstream: func(stationID string) upstream.Upstream {
  			s, ok := reg.Get(stationID)
  			if !ok {
  				return nil
  			}
  			return upstream.NewClient(s.ID, s.BaseURL, s.SK, s.UID, httpClient)
  		},
  		LocalDB: func(ns string) *sql.DB {
  			db, err := store.DB(ns, nil)
  			if err != nil {
  				return nil
  			}
  			return db
  		},
  		Notify: nt,
  		Logger: logger,
  	}
  	return deps, store
  }
  ```
  注意：上面 `*sql.DB` 需 import `"database/sql"`，`logger` 为 main.go 包级变量（Step 5 定义）。在 import 块补 `"database/sql"`。

- [ ] **Step 4: 追加 serve.go（runServe 启动逻辑）**
  在 `cmd/ops-site/serve.go` 末尾追加：
  ```go
  // registryFromConfig 把 config.StationConfig 列表转 station.Registry。
  func registryFromConfig(cfg *config.Config) *station.Registry {
  	list := make([]station.Station, 0, len(cfg.Stations))
  	for _, s := range cfg.Stations {
  		list = append(list, station.Station{
  			ID: s.ID, Name: s.Name, BaseURL: s.BaseURL, SK: s.SK, UID: s.UID,
  		})
  	}
  	return station.New(list, cfg.DefaultStation)
  }

  // runServe 加载配置、装配 server + 调度器并阻塞直到收到退出信号。
  func runServe(stationsPath, dataDir string) error {
  	cfg, err := config.Load(stationsPath)
  	if err != nil {
  		return err
  	}
  	reg := registryFromConfig(cfg)
  	deps, store := buildDeps(cfg, reg, dataDir)
  	defer store.Close()

  	srv, scheduler := buildServer(cfg, reg, deps)

  	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
  	defer stop()
  	scheduler.Start(ctx)

  	httpSrv := &http.Server{Addr: ":" + cfg.Port, Handler: srv.Handler()}
  	go func() {
  		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
  			logger.Error("http server failed", "err", err)
  			stop()
  		}
  	}()
  	logger.Info("ops-site serving", "port", cfg.Port, "features", cfg.Features)

  	<-ctx.Done()
  	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
  	defer cancel()
  	_ = httpSrv.Shutdown(shutCtx)
  	scheduler.Wait()
  	return nil
  }

  // allFeatures 在 P0 返回空切片；P1+ 在此注册真实功能模块。
  func allFeatures() []shell.Feature { return nil }

  // jobsToScheduler 把 server 汇总的 jobs 注册进调度器。
  func jobsToScheduler(js []jobs.Job, sc *jobs.Scheduler) { sc.Register(js...) }
  ```

- [ ] **Step 5: 实现 main.go（logger + buildServer + cobra root）**
  替换 `cmd/ops-site/main.go`（Task 1 的占位）为：
  ```go
  package main

  import (
  	"fmt"
  	"log/slog"
  	"os"

  	"github.com/joho/godotenv"
  	"github.com/spf13/cobra"

  	"github.com/QuantumNous/new-api/ops-site/internal/shell"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/config"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/server"
  	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
  )

  // version 由构建期 -ldflags 注入，默认 dev。
  var version = "dev"

  // logger 是进程级结构化日志器。
  var logger = slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

  // buildServer 用 config + registry + deps 构造 server 与调度器。
  func buildServer(cfg *config.Config, reg *station.Registry, deps shell.Deps) (*server.Server, *jobs.Scheduler) {
  	mgr := auth.New(cfg.SessionKey)
  	srv := server.New(server.Options{
  		Logger:      logger,
  		Auth:        mgr,
  		AdminUser:   cfg.AdminUser,
  		AdminPass:   cfg.AdminPassword,
  		Features:    cfg.Features,
  		AllFeatures: allFeatures(),
  		Deps:        deps,
  	})
  	sc := jobs.NewScheduler(logger)
  	jobsToScheduler(srv.Jobs(), sc)
  	return srv, sc
  }

  func main() {
  	_ = godotenv.Load() // .env 缺失不致命（容器可走环境变量注入）

  	root := &cobra.Command{Use: "ops-site", Short: "ops 主站工具集外壳"}
  	var stationsPath, dataDir string

  	serveCmd := &cobra.Command{
  		Use:   "serve",
  		Short: "启动 HTTP 服务与后台调度",
  		RunE: func(_ *cobra.Command, _ []string) error {
  			return runServe(stationsPath, dataDir)
  		},
  	}
  	serveCmd.Flags().StringVar(&stationsPath, "stations", "stations.yaml", "stations.yaml 路径")
  	serveCmd.Flags().StringVar(&dataDir, "data", "data", "本地库目录")

  	templatesCmd := &cobra.Command{
  		Use:   "templates-ensure",
  		Short: "幂等注入功能模块依赖的 SQL 模板到目标主站（P1+ 接真实模板）",
  		RunE: func(_ *cobra.Command, _ []string) error {
  			fmt.Println("templates-ensure: P0 无功能模板，跳过")
  			return nil
  		},
  	}

  	versionCmd := &cobra.Command{
  		Use:   "version",
  		Short: "打印版本",
  		Run: func(_ *cobra.Command, _ []string) {
  			fmt.Println(version)
  		},
  	}

  	root.AddCommand(serveCmd, templatesCmd, versionCmd)
  	if err := root.Execute(); err != nil {
  		logger.Error("command failed", "err", err)
  		os.Exit(1)
  	}
  }
  ```

- [ ] **Step 6: 跑绿 + 全量编译**
  ```bash
  cd ops-site && go test ./cmd/ops-site/... -run TestBuildDeps -v && go build ./...
  # 预期 PASS：TestBuildDeps_UpstreamFactoryBindsStation ok；go build 无输出退出 0。
  ```

- [ ] **Step 7: 烟测 version 子命令**
  ```bash
  cd ops-site && go run ./cmd/ops-site version
  # 预期输出：dev
  ```

- [ ] **Step 8: commit**
  ```bash
  cd ops-site && git add cmd/ops-site/ && \
  git commit -m "feat(ops-site/cmd): cobra root with serve/templates-ensure/version + Deps wiring"
  ```

---

## Task 13: 配置样例 + Dockerfile + 启停脚本 + go mod tidy

落实 spec §4 / §11 的 "Dockerfile+启停脚本跑通"：重写 `.env.example` 为外壳级配置，调整 Dockerfile 构建新二进制入口并以 `serve` 启动，更新 `ops-dev.sh`，并 `go mod tidy` 把 yaml 等转为直接依赖。

**Files:**
- Modify: `.env.example`
- Modify: `Dockerfile`
- Modify: `ops-dev.sh`
- Modify: `go.mod` / `go.sum`（tidy）

- [ ] **Step 1: 重写 .env.example**
  `ops-site/.env.example` 写入：
  ```env
  # ops-site 外壳配置示例。复制为 .env 并按环境填写。
  # —— 外壳级（全局）——
  OPS_ADMIN_USER=ops
  OPS_ADMIN_PASSWORD=change-me
  # cookie 签名密钥，≥32 字节。生成：openssl rand -base64 32
  OPS_SESSION_KEY=
  # 本实例开启哪些功能页（逗号分隔），P0 可留空
  OPS_FEATURES=
  # 钉钉机器人 webhook（留空则通知降级为 Noop）
  OPS_DINGTALK_WEBHOOK=
  # 运行模式 dev|prod（默认 prod）
  OPS_SITE_MODE=prod
  # HTTP 端口（默认 3002）
  OPS_SITE_PORT=3002
  # —— 各站 SK（敏感值，按主站统一，每站一把；只需 query + channel admin 权限，不需 relay）——
  OPS_SK_CN=
  OPS_SK_US=
  ```

- [ ] **Step 2: 调整 Dockerfile**
  把 `ops-site/Dockerfile` 的构建产物入口与启动命令对齐新 main（多阶段，国内镜像源）。写入：
  ```dockerfile
  FROM golang:1.25-alpine AS build
  WORKDIR /src
  ENV GOPROXY=https://goproxy.cn,direct
  COPY .. /repo
  WORKDIR /repo/ops-site
  RUN go build -ldflags "-X main.version=$(date +%Y%m%d)" -o /out/ops-site ./cmd/ops-site

  FROM alpine:3.20
  RUN apk add --no-cache ca-certificates tzdata
  WORKDIR /app
  COPY --from=build /out/ops-site /app/ops-site
  COPY ops-site/stations.yaml /app/stations.yaml
  EXPOSE 3002
  ENTRYPOINT ["/app/ops-site"]
  CMD ["serve", "--stations", "/app/stations.yaml", "--data", "/app/data"]
  ```
  注：ops-site 是子 module 且 `replace ../` 指向主仓库，构建上下文须为仓库根；若现有 Dockerfile 上下文不同，按现状调整 COPY 路径，保持 `go build ./cmd/ops-site` 入口与 `serve` 启动命令不变。

- [ ] **Step 3: 更新 ops-dev.sh 启停**
  把 `ops-site/ops-dev.sh` 的启动命令对齐 `serve` 子命令。核心改动：启动行改为
  ```bash
  go run ./cmd/ops-site serve --stations stations.yaml --data data >> .ops-site.log 2>&1 &
  ```
  保留原有 PID 文件（`.ops-site.pid`）写入/停止/状态逻辑不变。

- [ ] **Step 4: go mod tidy**
  ```bash
  cd ops-site && go mod tidy
  # 预期：goccy/go-yaml、glebarez/go-sqlite 等被实际 import 的包归入 require 直接依赖；无报错。
  ```

- [ ] **Step 5: 验证构建脚本路径可跑**
  ```bash
  cd ops-site && go vet ./cmd/... ./internal/shell/... && go build -o /tmp/ops-site-p0 ./cmd/ops-site && /tmp/ops-site-p0 version
  # 预期 PASS：vet 无输出；build 成功；version 打印日期或 dev。
  ```

- [ ] **Step 6: commit**
  ```bash
  cd ops-site && git add .env.example Dockerfile ops-dev.sh go.mod go.sum && \
  git commit -m "chore(ops-site): shell-level .env.example + Dockerfile + dev script + go mod tidy"
  ```

---

## Task 14: P0 整体验收（全量编译 + 全量测试 + 烟测启停）

对照 spec §11 P0 验收标准逐条核验：config 加载、HMAC 登录、空 Feature 挂载、jobs 调度、LocalDB、notify、Dockerfile+启停脚本、`go build` + 外壳单测绿、legacy 隔离且新代码独立编译。

**Files:** 无新增，仅验证。

- [ ] **Step 1: 确认 legacy 不参与编译**
  ```bash
  cd ops-site && go list ./... | grep -c "_legacy" || true
  # 预期输出：0（下划线目录被 go 工具链忽略，不在包列表）。
  ```

- [ ] **Step 2: 全量编译**
  ```bash
  cd ops-site && go build ./...
  # 预期 PASS：无输出退出 0。
  ```

- [ ] **Step 3: 全量外壳单测**
  ```bash
  cd ops-site && go test ./internal/shell/... ./cmd/ops-site/... -v
  # 预期 PASS：config / station / upstream / auth / jobs / notify / localstore / server / cmd 全 ok。
  ```

- [ ] **Step 4: 烟测真实启停（带临时 .env + stations.yaml）**
  ```bash
  cd ops-site && \
  OPS_ADMIN_USER=ops OPS_ADMIN_PASSWORD=pw \
  OPS_SESSION_KEY=0123456789abcdef0123456789abcdef \
  OPS_FEATURES= OPS_SK_CN=sk-x OPS_SK_US=sk-y OPS_SITE_PORT=3902 \
  go run ./cmd/ops-site serve --stations stations.yaml --data /tmp/ops-p0-data & \
  SRV=$!; sleep 2; \
  echo "--- /login 应 200 ---"; curl -s -o /dev/null -w "%{http_code}\n" http://127.0.0.1:3902/login; \
  echo "--- / 未登录应 302 ---"; curl -s -o /dev/null -w "%{http_code}\n" http://127.0.0.1:3902/; \
  kill $SRV
  # 预期：/login → 200；/ → 302（跳 /login）。
  ```

- [ ] **Step 5: 验收对照表自检**
  逐条勾对 spec §11 P0：
  - config 加载(.env+stations.yaml) → Task 3
  - HMAC 登录 → Task 7
  - 空 Feature 挂载 → Task 11
  - interval jobs 调度器 → Task 8
  - `Deps.LocalDB` → Task 10 + Task 12
  - notify 钉钉组件 → Task 9
  - Dockerfile+启停脚本 → Task 13
  - `go build` + 外壳单测绿 → 本 Task Step 2/3
  - 旧 `internal/`→`_legacy/` + 新代码独立编译 → Task 1 + 本 Task Step 1

- [ ] **Step 6: 收尾 commit（如有 tidy 残留或脚本微调）**
  ```bash
  cd ops-site && git add -A && \
  git commit -m "chore(ops-site): P0 shell skeleton acceptance pass" --allow-empty
  ```

---

## 验收映射总表

| spec §11 P0 验收点 | 覆盖 Task |
|---|---|
| config 加载(.env+stations.yaml) | Task 3 |
| HMAC 登录 | Task 7 |
| 空 Feature 挂载 | Task 11 |
| interval jobs 调度器 | Task 8 |
| `Deps.LocalDB` | Task 10、Task 12 |
| notify 钉钉组件 | Task 9 |
| Dockerfile+启停脚本跑通 | Task 13 |
| `go build` + 外壳单测绿 | Task 14 |
| 旧 `internal/`→`_legacy/` + 新代码独立编译 | Task 1、Task 14 |

契约接口落点：`Feature`/`Deps`/`Router`(Task 2) · `Upstream`/`SQLResult`/`ChannelRow`/`UpstreamError`(Task 5-6) · `Job`(Task 8) · `DingTalk`(Task 9) · `Registry`/`Station`(Task 4)。
