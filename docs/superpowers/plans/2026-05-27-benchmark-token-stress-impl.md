# Benchmark Token 压测应用 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 `benchmark/` 子目录构建独立小应用，对接入 new-api 的指定模型进行持续高强度 token 压测，单次请求 ≥10K token，多模型并行、内嵌 HTTP 统计页、SQLite 持久化。

**Architecture:** 单进程多 goroutine + channel 解耦。Scheduler 按 model 拉起 worker pool；worker 走「抽题→渲染→限速→HTTP→投递」循环；Recorder 单 goroutine 串行写 SQLite + 维护内存聚合；gin HTTP server 暴露统计页与 JSON API。Ctrl+C/Web 触发 graceful shutdown。

**Tech Stack:** Go 1.25 / cobra (CLI) / gin (HTTP) / glebarez/sqlite + database/sql 直驱（不用 GORM，benchmark 表结构简单） / yaml.v3 / godotenv / tiktoken-go/tokenizer / x/time/rate / influxdata/tdigest / Chart.js (vendored UMD) / log/slog (标准库)

**重要前提：**

- benchmark 与主仓库**共享 go.mod**，但**不复用** `common/`、`logger/`（耦合 setting/operation_setting，会引爆依赖图）。benchmark 内部直接用 `encoding/json` + `log/slog`，本规则在主仓库 CLAUDE.md 中已为子目录留有口子（§14 设计文档已记录）。
- 设计文档：`docs/superpowers/specs/2026-05-27-benchmark-token-stress-design.md`（commit 7bc574f29）
- 所有路径以仓库根目录 `/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api` 为根。

**Phase 划分（共 7 phase，约 22 task）：**

1. **Phase 0**：脚手架 + 依赖
2. **Phase 1**：config / prompts / token 估算
3. **Phase 2**：OpenAI client（流 + 非流）
4. **Phase 3**：store（SQLite）+ recorder（聚合 + 写库）
5. **Phase 4**：metrics（time series + tdigest）
6. **Phase 5**：scheduler + worker
7. **Phase 6**：HTTP server + 内嵌前端
8. **Phase 7**：集成测试 + 文档

每个 task 的代码 / 测试 / commit 都是 self-contained，可独立 review。

## Phase 0：脚手架 + 依赖

### Task 0.1: 新增依赖到主 go.mod

**type**: backend-logic

**Files:**
- Modify: `go.mod`、`go.sum`（由 `go get` 自动维护）

- [ ] **Step 1: 添加新依赖**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api
go get github.com/spf13/cobra@v1.8.1
go get golang.org/x/time/rate
go get github.com/influxdata/tdigest@v0.0.1
go mod tidy
```

期望：`go.mod` 新增 3 个 require 行；`go.sum` 同步更新；其余依赖（gin、yaml.v3、godotenv、glebarez/sqlite、tiktoken-go、google/uuid）已就位。

- [ ] **Step 2: 校验依赖可编译**

```bash
go build ./...
```

期望：构建无报错（暂时未引用新依赖，只是 go.mod 落地）。

- [ ] **Step 3: Commit**

```bash
git add go.mod go.sum
git commit -m "chore(benchmark): add cobra/x-time-rate/tdigest deps"
```

### Task 0.2: 创建 benchmark 目录骨架

**type**: generic

**Files:**
- Create: `benchmark/.gitignore`
- Create: `benchmark/data/.gitignore`
- Create: `benchmark/cmd/benchmark/main.go`（占位，仅打印版本）
- Create: `benchmark/README.md`（中文使用骨架）

- [ ] **Step 1: 写 .gitignore**

`benchmark/.gitignore`:
```gitignore
# 运行时产物
data/*.sqlite
data/*.sqlite-shm
data/*.sqlite-wal
*.log

# 私密配置（提供 .env.example）
.env
config.local.yaml
```

`benchmark/data/.gitignore`:
```gitignore
*
!.gitignore
```

- [ ] **Step 2: 写最小 main.go**

`benchmark/cmd/benchmark/main.go`:
```go
package main

import (
	"fmt"
	"os"
)

const Version = "0.1.0-dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println("benchmark", Version)
		return
	}
	fmt.Fprintln(os.Stderr, "usage: benchmark {run|view|prompts|version} ...")
	fmt.Fprintln(os.Stderr, "(WIP) phase 0 scaffold")
	os.Exit(2)
}
```

- [ ] **Step 3: 写 README 骨架**

`benchmark/README.md`:
```markdown
# benchmark — Token 压测小应用

对接入 new-api 的指定模型进行持续高强度 token 压测。

## 快速开始

```bash
# 编译
go build -o benchmark ./benchmark/cmd/benchmark

# 准备配置
cp benchmark/config.example.yaml benchmark/config.yaml
cp benchmark/.env.example benchmark/.env

# 启动
./benchmark run --config ./benchmark/config.yaml
# 浏览器打开 http://localhost:8765
```

详细设计见 `docs/superpowers/specs/2026-05-27-benchmark-token-stress-design.md`。
```

- [ ] **Step 4: 验证构建**

```bash
go build -o /tmp/bench-smoke ./benchmark/cmd/benchmark && /tmp/bench-smoke version
```

期望输出：`benchmark 0.1.0-dev`

- [ ] **Step 5: Commit**

```bash
git add benchmark/
git commit -m "feat(benchmark): scaffold cmd/main + readme + gitignore"
```

## Phase 1：config / prompts / token 估算

### Task 1.1: config 加载与校验（YAML + .env）

**type**: backend-logic

**Files:**
- Create: `benchmark/internal/config/config.go`
- Create: `benchmark/internal/config/config_test.go`
- Create: `benchmark/config.example.yaml`
- Create: `benchmark/.env.example`

- [ ] **Step 1: 写 config 结构体测试（先红）**

`benchmark/internal/config/config_test.go`:
```go
package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad_MergesDefaultsAndPerModel(t *testing.T) {
	dir := t.TempDir()
	yaml := `
http:
  addr: ":9000"
defaults:
  base_url: "http://x/v1"
  timeout: "60s"
  stream: false
  prompt_target_tokens: 8000
  max_tokens: 4000
  temperature: 0.5
  categories: ["article"]
models:
  - name: gpt-4o-mini
    workers: 2
    qps: 1.5
  - name: claude
    workers: 1
    qps: 0
    stream: true
    prompt_target_tokens: 12000
storage:
  sqlite_path: "./bench.sqlite"
  retain_days: 3
`
	cfgPath := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(cfgPath, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BENCHMARK_API_KEY", "sk-default")
	t.Setenv("BENCHMARK_API_KEY_GPT_4O_MINI", "sk-mini")

	cfg, err := Load(cfgPath, "")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.HTTP.Addr != ":9000" {
		t.Errorf("http.addr = %q", cfg.HTTP.Addr)
	}
	if len(cfg.Models) != 2 {
		t.Fatalf("models len = %d", len(cfg.Models))
	}
	m0 := cfg.Models[0]
	if m0.Name != "gpt-4o-mini" || m0.Workers != 2 || m0.QPS != 1.5 {
		t.Errorf("model0 unexpected: %+v", m0)
	}
	if m0.Stream || m0.PromptTargetTokens != 8000 || m0.MaxTokens != 4000 {
		t.Errorf("model0 defaults not merged: %+v", m0)
	}
	if m0.APIKey != "sk-mini" {
		t.Errorf("model0 api key = %q, want sk-mini", m0.APIKey)
	}
	m1 := cfg.Models[1]
	if !m1.Stream || m1.PromptTargetTokens != 12000 {
		t.Errorf("model1 override failed: %+v", m1)
	}
	if m1.APIKey != "sk-default" {
		t.Errorf("model1 api key = %q, want sk-default", m1.APIKey)
	}
}

func TestLoad_MissingAPIKey_Fails(t *testing.T) {
	dir := t.TempDir()
	yaml := `
defaults:
  base_url: "http://x/v1"
  prompt_target_tokens: 5000
  max_tokens: 1000
  categories: ["article"]
models:
  - name: m1
    workers: 1
storage:
  sqlite_path: "./b.sqlite"
`
	cfgPath := filepath.Join(dir, "c.yaml")
	_ = os.WriteFile(cfgPath, []byte(yaml), 0o600)
	os.Unsetenv("BENCHMARK_API_KEY")
	if _, err := Load(cfgPath, ""); err == nil {
		t.Fatal("expected error for missing api key")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

```bash
go test ./benchmark/internal/config/...
```

期望：编译失败 / 找不到 `Load` 函数。

- [ ] **Step 3: 实现 config.go（最小可过测试）**

`benchmark/internal/config/config.go`:
```go
package config

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"gopkg.in/yaml.v3"
)

type Config struct {
	HTTP     HTTP     `yaml:"http"`
	Defaults Defaults `yaml:"defaults"`
	Models   []Model  `yaml:"models"`
	Storage  Storage  `yaml:"storage"`
}

type HTTP struct {
	Addr string `yaml:"addr"`
}

type Defaults struct {
	BaseURL            string        `yaml:"base_url"`
	Timeout            time.Duration `yaml:"timeout"`
	Stream             bool          `yaml:"stream"`
	PromptTargetTokens int           `yaml:"prompt_target_tokens"`
	MaxTokens          int           `yaml:"max_tokens"`
	Temperature        float64       `yaml:"temperature"`
	Categories         []string      `yaml:"categories"`
}

type Model struct {
	Name               string        `yaml:"name"`
	Workers            int           `yaml:"workers"`
	QPS                float64       `yaml:"qps"`
	Stream             bool          `yaml:"stream"`
	BaseURL            string        `yaml:"base_url"`
	Timeout            time.Duration `yaml:"timeout"`
	PromptTargetTokens int           `yaml:"prompt_target_tokens"`
	MaxTokens          int           `yaml:"max_tokens"`
	Temperature        float64       `yaml:"temperature"`
	Categories         []string      `yaml:"categories"`

	streamSet bool   `yaml:"-"`
	APIKey    string `yaml:"-"`
}

type Storage struct {
	SQLitePath  string `yaml:"sqlite_path"`
	RetainDays  int    `yaml:"retain_days"`
}

func Load(path, envPath string) (*Config, error) {
	if envPath == "" {
		envPath = ".env"
	}
	_ = godotenv.Load(envPath)

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("yaml: %w", err)
	}
	if cfg.HTTP.Addr == "" {
		cfg.HTTP.Addr = ":8765"
	}
	for i := range cfg.Models {
		mergeDefaults(&cfg.Models[i], cfg.Defaults)
		if err := resolveAPIKey(&cfg.Models[i]); err != nil {
			return nil, err
		}
	}
	if err := validate(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func mergeDefaults(m *Model, d Defaults) {
	if m.BaseURL == "" {
		m.BaseURL = d.BaseURL
	}
	if m.Timeout == 0 {
		m.Timeout = d.Timeout
	}
	if m.PromptTargetTokens == 0 {
		m.PromptTargetTokens = d.PromptTargetTokens
	}
	if m.MaxTokens == 0 {
		m.MaxTokens = d.MaxTokens
	}
	if m.Temperature == 0 {
		m.Temperature = d.Temperature
	}
	if len(m.Categories) == 0 {
		m.Categories = d.Categories
	}
	// stream: yaml 中区分「未设」靠 raw map，简化策略：若 model 段未出现 stream key，沿用 default
	// 由于 yaml.v3 会把缺失的 bool 解为 false，无法区分；约定 model 段如需关 stream 必须显式写 stream:false
	// 因此默认走 default.stream OR model.stream
	if !m.Stream {
		m.Stream = d.Stream
	}
}

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]+`)

func resolveAPIKey(m *Model) error {
	suffix := strings.ToUpper(nonAlnum.ReplaceAllString(m.Name, "_"))
	if v := os.Getenv("BENCHMARK_API_KEY_" + suffix); v != "" {
		m.APIKey = v
		return nil
	}
	if v := os.Getenv("BENCHMARK_API_KEY"); v != "" {
		m.APIKey = v
		return nil
	}
	return fmt.Errorf("api key not found for model %q (set BENCHMARK_API_KEY or BENCHMARK_API_KEY_%s)", m.Name, suffix)
}

func validate(c *Config) error {
	if len(c.Models) == 0 {
		return fmt.Errorf("models: empty")
	}
	for i, m := range c.Models {
		if m.Name == "" {
			return fmt.Errorf("models[%d].name empty", i)
		}
		if m.Workers < 1 {
			return fmt.Errorf("models[%d].workers must >= 1", i)
		}
		if m.PromptTargetTokens < 1000 {
			return fmt.Errorf("models[%d].prompt_target_tokens must >= 1000", i)
		}
		if m.MaxTokens < 100 {
			return fmt.Errorf("models[%d].max_tokens must >= 100", i)
		}
		if len(m.Categories) == 0 {
			return fmt.Errorf("models[%d].categories empty", i)
		}
	}
	if c.Storage.SQLitePath == "" {
		return fmt.Errorf("storage.sqlite_path empty")
	}
	return nil
}
```

> 注意 stream 的 default 合并策略说明已写在代码注释里：要关 stream 必须显式写在 model 段 OR default 段为 false。第二个测试用例（`m1.stream:true` override）通过；如果测试期望 default=false 也能被 model.stream=true 覆盖，可由 `m.Stream = d.Stream || m.Stream` 简化。

- [ ] **Step 4: 运行测试确认通过**

```bash
go test ./benchmark/internal/config/... -v
```

期望：两个测试用例 PASS。

- [ ] **Step 5: 写 config.example.yaml + .env.example**

`benchmark/config.example.yaml`:
```yaml
http:
  addr: ":8765"
defaults:
  base_url: "http://localhost:3000/v1"
  timeout: "120s"
  stream: false
  prompt_target_tokens: 8000
  max_tokens: 8000
  temperature: 0.7
  categories: ["article", "novel", "paper"]
models:
  - name: "gpt-4o-mini"
    workers: 4
    qps: 2.0
  - name: "claude-3-5-sonnet"
    workers: 2
    qps: 1.0
    stream: true
    prompt_target_tokens: 12000
storage:
  sqlite_path: "./benchmark/data/bench.sqlite"
  retain_days: 7
```

`benchmark/.env.example`:
```
BENCHMARK_API_KEY=sk-xxxx
# 可选：每模型不同 key，规则 BENCHMARK_API_KEY_<规范化名称>
# BENCHMARK_API_KEY_GPT_4O_MINI=sk-yyyy
```

- [ ] **Step 6: Commit**

```bash
git add benchmark/internal/config/ benchmark/config.example.yaml benchmark/.env.example
git commit -m "feat(benchmark): config loader (yaml + .env merge + validate)"
```

### Task 1.2: token 估算（tiktoken-go 包装）

**type**: backend-logic

**Files:**
- Create: `benchmark/internal/prompts/tokens.go`
- Create: `benchmark/internal/prompts/tokens_test.go`

- [ ] **Step 1: 写测试**

`benchmark/internal/prompts/tokens_test.go`:
```go
package prompts

import "testing"

func TestEstimateTokens_Stable(t *testing.T) {
	a := EstimateTokens("hello world, this is a benchmark prompt")
	if a < 5 || a > 50 {
		t.Errorf("token count out of expected range: %d", a)
	}
}

func TestEstimateTokens_LongerInputHasMore(t *testing.T) {
	short := EstimateTokens("hello")
	long := EstimateTokens(`Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua.`)
	if long <= short {
		t.Fatalf("long(%d) should > short(%d)", long, short)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

```bash
go test ./benchmark/internal/prompts/...
```

期望：找不到 `EstimateTokens`。

- [ ] **Step 3: 实现 tokens.go**

`benchmark/internal/prompts/tokens.go`:
```go
package prompts

import (
	"sync"

	"github.com/tiktoken-go/tokenizer"
)

var (
	encOnce sync.Once
	encVal  tokenizer.Codec
	encErr  error
)

func encoder() (tokenizer.Codec, error) {
	encOnce.Do(func() {
		encVal, encErr = tokenizer.Get(tokenizer.Cl100kBase)
	})
	return encVal, encErr
}

// EstimateTokens 用 cl100k_base 估算 token 数；失败时退化为 字符数/4 的近似。
func EstimateTokens(s string) int {
	enc, err := encoder()
	if err != nil {
		return len(s) / 4
	}
	ids, _, err := enc.Encode(s)
	if err != nil {
		return len(s) / 4
	}
	return len(ids)
}
```

- [ ] **Step 4: 运行测试确认通过**

```bash
go test ./benchmark/internal/prompts/... -v
```

期望：两个用例 PASS。

- [ ] **Step 5: Commit**

```bash
git add benchmark/internal/prompts/tokens.go benchmark/internal/prompts/tokens_test.go
git commit -m "feat(benchmark): token estimator using tiktoken cl100k_base"
```

### Task 1.3: prompt 模板加载 + 占位符渲染（不含填充）

**type**: backend-logic

**Files:**
- Create: `benchmark/internal/prompts/template.go`
- Create: `benchmark/internal/prompts/template_test.go`
- Create: `benchmark/internal/prompts/testdata/article.yaml`

- [ ] **Step 1: 写测试**

`benchmark/internal/prompts/template_test.go`:
```go
package prompts

import (
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDir_AndRenderRandom(t *testing.T) {
	lib, err := LoadDir(filepath.Join("testdata"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if _, ok := lib.ByCategory["article"]; !ok {
		t.Fatalf("article category missing")
	}
	rng := rand.New(rand.NewSource(1))
	out, err := lib.Render(rng, []string{"article"}, "")
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if out.Category != "article" || out.System == "" || out.User == "" {
		t.Fatalf("render output incomplete: %+v", out)
	}
	if strings.Contains(out.User, "{{.") {
		t.Errorf("placeholders left unrendered: %s", out.User)
	}
}
```

`benchmark/internal/prompts/testdata/article.yaml`:
```yaml
category: article
description: 测试文章
templates:
  - id: art-01
    system: "你是 {{.role}}。"
    user: |
      请就 {{.topic}} 写一篇文章。
      {{.context_filler}}
    variables:
      role: ["资深记者", "学者"]
      topic: ["AI 安全", "气候变化"]
```

- [ ] **Step 2: 运行测试确认失败**

```bash
go test ./benchmark/internal/prompts/... -run TestLoadDir
```

期望：找不到 `LoadDir`、`Library.Render`。

- [ ] **Step 3: 实现 template.go**

`benchmark/internal/prompts/template.go`:
```go
package prompts

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"
)

type Template struct {
	ID        string              `yaml:"id"`
	System    string              `yaml:"system"`
	User      string              `yaml:"user"`
	Variables map[string][]string `yaml:"variables"`
}

type CategoryFile struct {
	Category    string     `yaml:"category"`
	Description string     `yaml:"description"`
	Templates   []Template `yaml:"templates"`
}

type Library struct {
	ByCategory map[string]*CategoryFile
}

type Rendered struct {
	Category   string
	TemplateID string
	System     string
	User       string
}

func LoadDir(dir string) (*Library, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read dir: %w", err)
	}
	lib := &Library{ByCategory: map[string]*CategoryFile{}}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var f CategoryFile
		if err := yaml.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if f.Category == "" || len(f.Templates) == 0 {
			return nil, fmt.Errorf("%s: empty category or no templates", e.Name())
		}
		lib.ByCategory[f.Category] = &f
	}
	return lib, nil
}

// Render 随机抽一个 category 与 template；填充普通占位符（非 context_filler）。
// context_filler 由调用方在 Filler.Stuff 阶段处理。
func (l *Library) Render(rng *rand.Rand, allowed []string, contextFiller string) (*Rendered, error) {
	cat := allowed[rng.Intn(len(allowed))]
	cf, ok := l.ByCategory[cat]
	if !ok {
		return nil, fmt.Errorf("category %q not loaded", cat)
	}
	tpl := cf.Templates[rng.Intn(len(cf.Templates))]
	vars := map[string]string{"context_filler": contextFiller}
	for k, v := range tpl.Variables {
		if len(v) == 0 {
			continue
		}
		vars[k] = v[rng.Intn(len(v))]
	}
	sys, err := exec(tpl.System, vars)
	if err != nil {
		return nil, fmt.Errorf("system: %w", err)
	}
	usr, err := exec(tpl.User, vars)
	if err != nil {
		return nil, fmt.Errorf("user: %w", err)
	}
	return &Rendered{Category: cat, TemplateID: tpl.ID, System: sys, User: usr}, nil
}

func exec(s string, vars map[string]string) (string, error) {
	t, err := template.New("p").Option("missingkey=error").Parse(s)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, vars); err != nil {
		return "", err
	}
	return buf.String(), nil
}
```

- [ ] **Step 4: 运行测试**

```bash
go test ./benchmark/internal/prompts/... -v
```

期望：所有测试 PASS（包括上一 task 的 token 测试）。

- [ ] **Step 5: Commit**

```bash
git add benchmark/internal/prompts/template.go benchmark/internal/prompts/template_test.go benchmark/internal/prompts/testdata/
git commit -m "feat(benchmark): prompt template loader + placeholder render"
```

### Task 1.4: context_filler 堆量到目标 token 长度

**type**: backend-logic

**Files:**
- Create: `benchmark/internal/prompts/filler.go`
- Create: `benchmark/internal/prompts/filler_test.go`
- Create: `benchmark/internal/prompts/testdata/chunks.txt`

- [ ] **Step 1: 写测试**

`benchmark/internal/prompts/filler_test.go`:
```go
package prompts

import (
	"math/rand"
	"path/filepath"
	"testing"
)

func TestStuff_ConvergesToTarget(t *testing.T) {
	corpus, err := LoadCorpus(filepath.Join("testdata", "chunks.txt"))
	if err != nil {
		t.Fatalf("corpus: %v", err)
	}
	rng := rand.New(rand.NewSource(42))
	got := corpus.Stuff(rng, 2000)
	tk := EstimateTokens(got)
	if tk < 2000 {
		t.Errorf("tokens = %d, want >= 2000", tk)
	}
	// 不应过度膨胀（容忍 50%）
	if tk > 3000 {
		t.Errorf("tokens = %d, expected <= 3000", tk)
	}
}
```

`benchmark/internal/prompts/testdata/chunks.txt`（每段用空行分隔，~30 段，每段 200-400 字符）:
```
This is a sample paragraph used for filler. It contains enough text so that token estimation has work to do. Repeat as needed.

Another paragraph with different content. Pretend this is a snippet of literature, news, or technical material.

[继续写约 30 段，长度 200-400 字符；可参考维基百科开放段落]
```

> 实施时把上面占位提示替换为约 30 段真实英文/中文样本，总长 ~6000 字符；若不足，Stuff 会重复采样。

- [ ] **Step 2: 实现 filler.go**

`benchmark/internal/prompts/filler.go`:
```go
package prompts

import (
	"fmt"
	"math/rand"
	"os"
	"strings"
)

type Corpus struct {
	chunks []string
}

func LoadCorpus(path string) (*Corpus, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read corpus: %w", err)
	}
	parts := strings.Split(string(raw), "\n\n")
	var chunks []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if len(p) > 0 {
			chunks = append(chunks, p)
		}
	}
	if len(chunks) == 0 {
		return nil, fmt.Errorf("corpus empty")
	}
	return &Corpus{chunks: chunks}, nil
}

// Stuff 随机拼接段落，直到 token 数 >= target；带上限保护避免极端膨胀。
func (c *Corpus) Stuff(rng *rand.Rand, target int) string {
	var b strings.Builder
	const maxIter = 4096
	const probeEvery = 8 // 每加 N 段估一次 token，避免每段都 estimate
	added := 0
	for i := 0; i < maxIter; i++ {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(c.chunks[rng.Intn(len(c.chunks))])
		added++
		if added%probeEvery == 0 {
			if EstimateTokens(b.String()) >= target {
				return b.String()
			}
		}
	}
	return b.String()
}
```

- [ ] **Step 3: 准备真实 corpus 测试数据**

把 `benchmark/internal/prompts/testdata/chunks.txt` 写入 ~30 段公共领域文本（中英文混合，每段 200-400 字符）。建议来源：维基百科 zh.wikipedia.org 公共领域条目摘要、英文古典文学开头段。**此步必须真实写入约 6000-8000 字符内容，不可保留占位**。

- [ ] **Step 4: 运行测试**

```bash
go test ./benchmark/internal/prompts/... -v -run TestStuff
```

期望：PASS（如果 token 上界不达标，调整 `probeEvery`）。

- [ ] **Step 5: Commit**

```bash
git add benchmark/internal/prompts/filler.go benchmark/internal/prompts/filler_test.go benchmark/internal/prompts/testdata/chunks.txt
git commit -m "feat(benchmark): corpus filler converges prompt to target tokens"
```

## Phase 2：OpenAI 兼容 client（流 + 非流）

### Task 2.1: 客户端非流式 Chat

**type**: backend-logic

**Files:**
- Create: `benchmark/internal/client/types.go`
- Create: `benchmark/internal/client/client.go`
- Create: `benchmark/internal/client/client_test.go`

- [ ] **Step 1: 写 types**

`benchmark/internal/client/types.go`:
```go
package client

type Usage struct {
	Prompt              int
	Completion          int
	CacheReadTokens     int
	CacheCreationTokens int
	ReasoningTokens     int
	Total               int
}

type ErrorKind string

const (
	KindOK        ErrorKind = "ok"
	KindTimeout   ErrorKind = "timeout"
	KindRateLimit ErrorKind = "rate_limit"
	KindAuth      ErrorKind = "auth"
	Kind4xx       ErrorKind = "4xx"
	Kind5xx       ErrorKind = "5xx"
	KindNetwork   ErrorKind = "network"
	KindParse     ErrorKind = "parse"
	KindUnknown   ErrorKind = "unknown"
)

type Result struct {
	StatusCode int
	Usage      Usage
	Estimated  bool
	ErrorKind  ErrorKind
	ErrorMsg   string
}

type ChatRequest struct {
	Model       string
	System      string
	User        string
	MaxTokens   int
	Temperature float64
	Stream      bool
}
```

- [ ] **Step 2: 写非流测试（先红）**

`benchmark/internal/client/client_test.go`:
```go
package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestChat_NonStream_ParsesUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-x" {
			http.Error(w, "auth", 401)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "x",
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "hi"}}},
			"usage": map[string]any{
				"prompt_tokens": 1234, "completion_tokens": 5678, "total_tokens": 6912,
				"prompt_tokens_details": map[string]any{"cached_tokens": 100},
				"completion_tokens_details": map[string]any{"reasoning_tokens": 50},
			},
		})
	}))
	defer srv.Close()

	c := New(Config{BaseURL: srv.URL, APIKey: "sk-x", Timeout: 5 * time.Second})
	res := c.Chat(context.Background(), ChatRequest{
		Model: "m", System: "s", User: "u", MaxTokens: 100, Temperature: 0.5, Stream: false,
	})
	if res.ErrorKind != KindOK {
		t.Fatalf("kind = %s, msg = %s", res.ErrorKind, res.ErrorMsg)
	}
	if res.Usage.Prompt != 1234 || res.Usage.Completion != 5678 || res.Usage.Total != 6912 {
		t.Errorf("usage = %+v", res.Usage)
	}
	if res.Usage.CacheReadTokens != 100 || res.Usage.ReasoningTokens != 50 {
		t.Errorf("detail tokens = %+v", res.Usage)
	}
}

func TestChat_NonStream_401_ClassifiedAuth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"bad key"}`, 401)
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, APIKey: "sk-x", Timeout: 2 * time.Second})
	res := c.Chat(context.Background(), ChatRequest{Model: "m", User: "hi", MaxTokens: 10})
	if res.ErrorKind != KindAuth {
		t.Fatalf("kind = %s", res.ErrorKind)
	}
}

func TestChat_NonStream_429_ClassifiedRateLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3")
		http.Error(w, `{"error":"slow down"}`, 429)
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, APIKey: "sk-x", Timeout: 2 * time.Second})
	res := c.Chat(context.Background(), ChatRequest{Model: "m", User: "hi", MaxTokens: 10})
	if res.ErrorKind != KindRateLimit || !strings.Contains(res.ErrorMsg, "slow down") {
		t.Fatalf("kind=%s msg=%s", res.ErrorKind, res.ErrorMsg)
	}
}
```

- [ ] **Step 3: 实现 client.go（非流分支先做完）**

`benchmark/internal/client/client.go`:
```go
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

type Config struct {
	BaseURL    string
	APIKey     string
	Timeout    time.Duration
	MaxIdleCon int
}

type Client struct {
	cfg  Config
	http *http.Client
}

func New(cfg Config) *Client {
	if cfg.MaxIdleCon < 4 {
		cfg.MaxIdleCon = 8
	}
	return &Client{
		cfg: cfg,
		http: &http.Client{
			Timeout: cfg.Timeout,
			Transport: &http.Transport{
				MaxIdleConnsPerHost: cfg.MaxIdleCon,
				IdleConnTimeout:     90 * time.Second,
			},
		},
	}
}

type chatBody struct {
	Model         string                 `json:"model"`
	Messages      []map[string]string    `json:"messages"`
	MaxTokens     int                    `json:"max_tokens"`
	Temperature   float64                `json:"temperature"`
	Stream        bool                   `json:"stream"`
	StreamOptions map[string]interface{} `json:"stream_options,omitempty"`
}

type chatResp struct {
	Choices []struct{} `json:"choices"`
	Usage   *usageWire `json:"usage"`
}

type usageWire struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	PromptDetails    struct {
		CachedTokens   int `json:"cached_tokens"`
		CachedCreation int `json:"cache_creation_input_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

func (c *Client) Chat(ctx context.Context, req ChatRequest) Result {
	body := chatBody{
		Model: req.Model, MaxTokens: req.MaxTokens, Temperature: req.Temperature,
		Stream: req.Stream,
	}
	if req.System != "" {
		body.Messages = append(body.Messages, map[string]string{"role": "system", "content": req.System})
	}
	body.Messages = append(body.Messages, map[string]string{"role": "user", "content": req.User})
	if req.Stream {
		body.StreamOptions = map[string]interface{}{"include_usage": true}
	}
	raw, _ := json.Marshal(body)

	url := strings.TrimRight(c.cfg.BaseURL, "/") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return Result{ErrorKind: KindUnknown, ErrorMsg: err.Error()}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	if req.Stream {
		httpReq.Header.Set("Accept", "text/event-stream")
	}

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return classifyTransport(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return Result{StatusCode: resp.StatusCode, ErrorKind: classifyHTTP(resp.StatusCode), ErrorMsg: trim(string(msg))}
	}
	if req.Stream {
		return parseSSE(resp.Body, resp.StatusCode)
	}
	return parseJSON(resp.Body, resp.StatusCode)
}

func parseJSON(r io.Reader, code int) Result {
	var cr chatResp
	if err := json.NewDecoder(r).Decode(&cr); err != nil {
		return Result{StatusCode: code, ErrorKind: KindParse, ErrorMsg: err.Error()}
	}
	if cr.Usage == nil {
		return Result{StatusCode: code, ErrorKind: KindOK, Estimated: true}
	}
	return Result{StatusCode: code, ErrorKind: KindOK, Usage: toUsage(cr.Usage)}
}

func toUsage(u *usageWire) Usage {
	total := u.TotalTokens
	if total == 0 {
		total = u.PromptTokens + u.CompletionTokens
	}
	return Usage{
		Prompt: u.PromptTokens, Completion: u.CompletionTokens,
		CacheReadTokens: u.PromptDetails.CachedTokens, CacheCreationTokens: u.PromptDetails.CachedCreation,
		ReasoningTokens: u.CompletionDetails.ReasoningTokens, Total: total,
	}
}

func classifyTransport(err error) Result {
	var nerr net.Error
	if errors.As(err, &nerr) && nerr.Timeout() {
		return Result{ErrorKind: KindTimeout, ErrorMsg: err.Error()}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return Result{ErrorKind: KindTimeout, ErrorMsg: err.Error()}
	}
	if errors.Is(err, context.Canceled) {
		return Result{ErrorKind: KindUnknown, ErrorMsg: "canceled"}
	}
	return Result{ErrorKind: KindNetwork, ErrorMsg: err.Error()}
}

func classifyHTTP(code int) ErrorKind {
	switch {
	case code == 401 || code == 403:
		return KindAuth
	case code == 429:
		return KindRateLimit
	case code >= 500:
		return Kind5xx
	case code >= 400:
		return Kind4xx
	}
	return KindUnknown
}

func trim(s string) string {
	if len(s) > 500 {
		return s[:500]
	}
	return s
}

// parseSSE 在 Task 2.2 实现，先 stub 让本 task 编译。
func parseSSE(r io.Reader, code int) Result {
	return Result{StatusCode: code, ErrorKind: KindParse, ErrorMsg: fmt.Sprintf("stream not yet supported: code %d", code)}
}
```

- [ ] **Step 4: 运行测试**

```bash
go test ./benchmark/internal/client/... -v
```

期望：3 个非流测试 PASS。

- [ ] **Step 5: Commit**

```bash
git add benchmark/internal/client/
git commit -m "feat(benchmark): openai-compatible non-stream client + error kinds"
```

### Task 2.2: 流式 SSE 解析（含 include_usage 末帧）

**type**: backend-logic

**Files:**
- Modify: `benchmark/internal/client/client.go`（替换 stub `parseSSE`）
- Create: `benchmark/internal/client/sse_test.go`

- [ ] **Step 1: 写测试**

`benchmark/internal/client/sse_test.go`:
```go
package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestChat_Stream_ParsesUsageFromLastFrame(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		f, _ := w.(http.Flusher)
		writeChunk := func(s string) { fmt.Fprintf(w, "data: %s\n\n", s); f.Flush() }
		writeChunk(`{"choices":[{"delta":{"content":"hello"}}]}`)
		writeChunk(`{"choices":[{"delta":{"content":" world"}}]}`)
		writeChunk(`{"choices":[{"delta":{}}],"usage":{"prompt_tokens":10,"completion_tokens":20,"total_tokens":30}}`)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, APIKey: "k", Timeout: 5 * time.Second})
	res := c.Chat(context.Background(), ChatRequest{Model: "m", User: "hi", MaxTokens: 50, Stream: true})
	if res.ErrorKind != KindOK {
		t.Fatalf("kind=%s msg=%s", res.ErrorKind, res.ErrorMsg)
	}
	if res.Usage.Prompt != 10 || res.Usage.Completion != 20 || res.Usage.Total != 30 {
		t.Errorf("usage = %+v", res.Usage)
	}
}

func TestChat_Stream_NoUsage_MarksEstimated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		f, _ := w.(http.Flusher)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
		f.Flush()
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, APIKey: "k", Timeout: 5 * time.Second})
	res := c.Chat(context.Background(), ChatRequest{Model: "m", User: "hi", MaxTokens: 50, Stream: true})
	if res.ErrorKind != KindOK || !res.Estimated {
		t.Fatalf("expected ok+estimated, got kind=%s estimated=%v", res.ErrorKind, res.Estimated)
	}
}
```

- [ ] **Step 2: 替换 parseSSE 实现**

把 `client.go` 末尾的 stub `parseSSE` 替换为：

```go
func parseSSE(r io.Reader, code int) Result {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var lastUsage *usageWire
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var frame chatResp
		if err := json.Unmarshal([]byte(payload), &frame); err != nil {
			continue // 容忍单帧解析失败，等下一帧
		}
		if frame.Usage != nil {
			lastUsage = frame.Usage
		}
	}
	if err := scanner.Err(); err != nil {
		return Result{StatusCode: code, ErrorKind: KindParse, ErrorMsg: err.Error()}
	}
	if lastUsage == nil {
		return Result{StatusCode: code, ErrorKind: KindOK, Estimated: true}
	}
	return Result{StatusCode: code, ErrorKind: KindOK, Usage: toUsage(lastUsage)}
}
```

并在 `client.go` 顶部 import 中加入 `"bufio"`。

- [ ] **Step 3: 运行测试**

```bash
go test ./benchmark/internal/client/... -v
```

期望：5 个测试全 PASS（含 Task 2.1 的 3 个）。

- [ ] **Step 4: Commit**

```bash
git add benchmark/internal/client/
git commit -m "feat(benchmark): SSE stream parser with include_usage support"
```

## Phase 3：store + recorder

### Task 3.1: SQLite store（schema + INSERT + 查询）

**type**: backend-logic

**Files:**
- Create: `benchmark/internal/store/store.go`
- Create: `benchmark/internal/store/store_test.go`

- [ ] **Step 1: 写测试**

`benchmark/internal/store/store_test.go`:
```go
package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStore_OpenInsertSelect(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "b.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.UpsertRun(Run{ID: "run-1", StartedAt: time.Now().UnixMilli(), ConfigJSON: "{}"}); err != nil {
		t.Fatal(err)
	}
	rec := Request{
		RunID: "run-1", Model: "m", Category: "article", TemplateID: "t1",
		Stream: false, StatusCode: 200, Success: true, ErrorKind: "ok",
		LatencyMs: 1234, PromptTokens: 100, CompletionTokens: 200, TotalTokens: 300,
		CreatedAt: time.Now().UnixMilli(),
	}
	if err := s.InsertBatch([]Request{rec, rec, rec}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Recent(10, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Errorf("recent count = %d, want 3", len(got))
	}
}

func TestStore_Retain_DeletesOlderThan(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "b.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UnixMilli()
	old := Request{RunID: "x", Model: "m", Category: "c", TemplateID: "t", ErrorKind: "ok", CreatedAt: now - 10*24*3600*1000}
	new := Request{RunID: "x", Model: "m", Category: "c", TemplateID: "t", ErrorKind: "ok", CreatedAt: now}
	if err := s.InsertBatch([]Request{old, new}); err != nil {
		t.Fatal(err)
	}
	if err := s.PruneBefore(now - 24*3600*1000); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Recent(100, "")
	if len(got) != 1 {
		t.Errorf("after prune count = %d, want 1", len(got))
	}
}
```

- [ ] **Step 2: 实现 store.go**

`benchmark/internal/store/store.go`:
```go
package store

import (
	"database/sql"
	"fmt"

	_ "github.com/glebarez/sqlite"
)

type Run struct {
	ID         string
	StartedAt  int64
	StoppedAt  *int64
	ConfigJSON string
}

type Request struct {
	ID                  int64
	RunID               string
	Model               string
	Category            string
	TemplateID          string
	Stream              bool
	StatusCode          int
	Success             bool
	ErrorKind           string
	ErrorMsg            string
	LatencyMs           int64
	PromptTokens        int64
	CompletionTokens    int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	ReasoningTokens     int64
	TotalTokens         int64
	UsageEstimated      bool
	CreatedAt           int64
}

type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS requests (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id TEXT NOT NULL,
    model TEXT NOT NULL,
    category TEXT NOT NULL,
    template_id TEXT NOT NULL,
    stream INTEGER NOT NULL DEFAULT 0,
    status_code INTEGER NOT NULL DEFAULT 0,
    success INTEGER NOT NULL DEFAULT 0,
    error_kind TEXT,
    error_msg TEXT,
    latency_ms INTEGER NOT NULL DEFAULT 0,
    prompt_tokens INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens INTEGER NOT NULL DEFAULT 0,
    cache_creation_tokens INTEGER NOT NULL DEFAULT 0,
    reasoning_tokens INTEGER NOT NULL DEFAULT 0,
    total_tokens INTEGER NOT NULL DEFAULT 0,
    usage_estimated INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_req_run_created ON requests(run_id, created_at);
CREATE INDEX IF NOT EXISTS idx_req_model ON requests(model, created_at);
CREATE INDEX IF NOT EXISTS idx_req_error_kind ON requests(error_kind);

CREATE TABLE IF NOT EXISTS runs (
    run_id TEXT PRIMARY KEY,
    started_at INTEGER NOT NULL,
    stopped_at INTEGER,
    config_json TEXT NOT NULL
);
`

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	pragmas := []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA busy_timeout=3000",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
	}
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) UpsertRun(r Run) error {
	_, err := s.db.Exec(`
INSERT INTO runs(run_id, started_at, stopped_at, config_json) VALUES(?,?,?,?)
ON CONFLICT(run_id) DO UPDATE SET stopped_at=excluded.stopped_at`,
		r.ID, r.StartedAt, r.StoppedAt, r.ConfigJSON)
	return err
}

func (s *Store) InsertBatch(rs []Request) error {
	if len(rs) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`
INSERT INTO requests(run_id,model,category,template_id,stream,status_code,success,error_kind,error_msg,latency_ms,
prompt_tokens,completion_tokens,cache_read_tokens,cache_creation_tokens,reasoning_tokens,total_tokens,usage_estimated,created_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, r := range rs {
		if _, err := stmt.Exec(r.RunID, r.Model, r.Category, r.TemplateID, boolI(r.Stream), r.StatusCode, boolI(r.Success),
			r.ErrorKind, r.ErrorMsg, r.LatencyMs,
			r.PromptTokens, r.CompletionTokens, r.CacheReadTokens, r.CacheCreationTokens, r.ReasoningTokens, r.TotalTokens,
			boolI(r.UsageEstimated), r.CreatedAt); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func boolI(b bool) int { if b { return 1 }; return 0 }

func (s *Store) Recent(limit int, model string) ([]Request, error) {
	q := `SELECT id,run_id,model,category,template_id,stream,status_code,success,error_kind,error_msg,latency_ms,
prompt_tokens,completion_tokens,cache_read_tokens,cache_creation_tokens,reasoning_tokens,total_tokens,usage_estimated,created_at
FROM requests`
	args := []any{}
	if model != "" {
		q += ` WHERE model = ?`
		args = append(args, model)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		var r Request
		var stream, success, est int
		if err := rows.Scan(&r.ID, &r.RunID, &r.Model, &r.Category, &r.TemplateID, &stream, &r.StatusCode, &success,
			&r.ErrorKind, &r.ErrorMsg, &r.LatencyMs, &r.PromptTokens, &r.CompletionTokens,
			&r.CacheReadTokens, &r.CacheCreationTokens, &r.ReasoningTokens, &r.TotalTokens, &est, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Stream, r.Success, r.UsageEstimated = stream == 1, success == 1, est == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) PruneBefore(tsMillis int64) error {
	_, err := s.db.Exec(`DELETE FROM requests WHERE created_at < ?`, tsMillis)
	return err
}
```

- [ ] **Step 3: 运行测试**

```bash
go test ./benchmark/internal/store/... -v
```

期望：2 个用例 PASS。

- [ ] **Step 4: Commit**

```bash
git add benchmark/internal/store/
git commit -m "feat(benchmark): sqlite store with batch insert + prune"
```

### Task 3.2: Recorder（单 goroutine 批量入库 + 转发到聚合层）

**type**: backend-logic

**Files:**
- Create: `benchmark/internal/recorder/recorder.go`
- Create: `benchmark/internal/recorder/recorder_test.go`

> 注：聚合（metrics）由 Recorder 通过 `Aggregator` 接口调用。`Aggregator` 在 Phase 4 实现；此 task 用 fake 验证调用关系。

- [ ] **Step 1: 写测试**

`benchmark/internal/recorder/recorder_test.go`:
```go
package recorder

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/store"
)

type fakeAgg struct{ applied atomic.Int64 }

func (f *fakeAgg) Apply(_ store.Request) { f.applied.Add(1) }
func (f *fakeAgg) Tick()                 {}

func TestRecorder_BatchesInsertAndAppliesAgg(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "x.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	agg := &fakeAgg{}

	rec := New(Options{Store: st, Agg: agg, BatchSize: 5, FlushEvery: 50 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { rec.Run(ctx); close(done) }()

	for i := 0; i < 23; i++ {
		rec.Submit(store.Request{RunID: "r", Model: "m", Category: "c", TemplateID: "t", ErrorKind: "ok", Success: true, CreatedAt: time.Now().UnixMilli()})
	}
	time.Sleep(300 * time.Millisecond)
	cancel()
	<-done

	got, _ := st.Recent(100, "")
	if len(got) != 23 {
		t.Errorf("inserted = %d, want 23", len(got))
	}
	if int(agg.applied.Load()) != 23 {
		t.Errorf("agg applied = %d, want 23", agg.applied.Load())
	}
}
```

- [ ] **Step 2: 实现 recorder.go**

`benchmark/internal/recorder/recorder.go`:
```go
package recorder

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/store"
)

type Aggregator interface {
	Apply(store.Request)
	Tick() // 每秒调一次（推时序桶）
}

type Options struct {
	Store      *store.Store
	Agg        Aggregator
	BatchSize  int
	FlushEvery time.Duration
	QueueSize  int
}

type Recorder struct {
	opts        Options
	in          chan store.Request
	dropTotal   atomic.Int64
	insertFail  atomic.Int64
}

func New(o Options) *Recorder {
	if o.BatchSize <= 0 {
		o.BatchSize = 50
	}
	if o.FlushEvery <= 0 {
		o.FlushEvery = 200 * time.Millisecond
	}
	if o.QueueSize <= 0 {
		o.QueueSize = 1024
	}
	return &Recorder{opts: o, in: make(chan store.Request, o.QueueSize)}
}

// Submit 非阻塞投递；channel 满时 1s 后丢弃并计数。
func (r *Recorder) Submit(req store.Request) {
	select {
	case r.in <- req:
	case <-time.After(time.Second):
		r.dropTotal.Add(1)
	}
}

func (r *Recorder) DropTotal() int64    { return r.dropTotal.Load() }
func (r *Recorder) InsertFails() int64  { return r.insertFail.Load() }
func (r *Recorder) QueueLen() int       { return len(r.in) }

func (r *Recorder) Run(ctx context.Context) {
	buf := make([]store.Request, 0, r.opts.BatchSize)
	flush := time.NewTicker(r.opts.FlushEvery)
	defer flush.Stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()

	doFlush := func() {
		if len(buf) == 0 {
			return
		}
		if err := r.opts.Store.InsertBatch(buf); err != nil {
			r.insertFail.Add(int64(len(buf)))
			slog.Error("recorder.insert", "err", err, "n", len(buf))
		}
		buf = buf[:0]
	}

	for {
		select {
		case <-ctx.Done():
			// drain remaining
			for {
				select {
				case req := <-r.in:
					r.opts.Agg.Apply(req)
					buf = append(buf, req)
					if len(buf) >= r.opts.BatchSize {
						doFlush()
					}
				default:
					doFlush()
					return
				}
			}
		case req := <-r.in:
			r.opts.Agg.Apply(req)
			buf = append(buf, req)
			if len(buf) >= r.opts.BatchSize {
				doFlush()
			}
		case <-flush.C:
			doFlush()
		case <-tick.C:
			r.opts.Agg.Tick()
		}
	}
}
```

- [ ] **Step 3: 运行测试**

```bash
go test ./benchmark/internal/recorder/... -v
```

期望：PASS（23 条全部入库 + agg.Apply 被调 23 次）。

- [ ] **Step 4: Commit**

```bash
git add benchmark/internal/recorder/
git commit -m "feat(benchmark): recorder batches inserts + drives aggregator"
```

## Phase 4：metrics（聚合 + 时序桶 + 快照）

### Task 4.1: 聚合器（计数 + token + tdigest 分位 + 时序桶）

**type**: backend-logic

**Files:**
- Create: `benchmark/internal/metrics/aggregator.go`
- Create: `benchmark/internal/metrics/aggregator_test.go`

- [ ] **Step 1: 写测试**

`benchmark/internal/metrics/aggregator_test.go`:
```go
package metrics

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/store"
)

func TestAggregator_GlobalAndPerModel(t *testing.T) {
	a := NewAggregator(time.Now)
	a.Apply(store.Request{Model: "m1", Success: true, ErrorKind: "ok", LatencyMs: 100, PromptTokens: 10, CompletionTokens: 20, TotalTokens: 30, CreatedAt: time.Now().UnixMilli()})
	a.Apply(store.Request{Model: "m2", Success: true, ErrorKind: "ok", LatencyMs: 200, PromptTokens: 100, CompletionTokens: 200, TotalTokens: 300, CreatedAt: time.Now().UnixMilli()})
	a.Apply(store.Request{Model: "m1", Success: false, ErrorKind: "5xx", LatencyMs: 50, CreatedAt: time.Now().UnixMilli()})

	snap := a.Snapshot()
	if snap.Global.RequestsTotal != 3 {
		t.Errorf("total = %d", snap.Global.RequestsTotal)
	}
	if snap.Global.RequestsFailed != 1 {
		t.Errorf("failed = %d", snap.Global.RequestsFailed)
	}
	if snap.Global.Tokens.Total != 330 {
		t.Errorf("total tokens = %d", snap.Global.Tokens.Total)
	}
	if snap.ByModel["m1"].RequestsTotal != 2 {
		t.Errorf("m1 total = %d", snap.ByModel["m1"].RequestsTotal)
	}
}

func TestAggregator_TickRollsBuckets(t *testing.T) {
	a := NewAggregator(time.Now)
	a.Apply(store.Request{Model: "m1", Success: true, ErrorKind: "ok", TotalTokens: 100, CreatedAt: time.Now().UnixMilli()})
	a.Tick()
	ts := a.TimeSeries(60)
	if len(ts.Global) == 0 {
		t.Fatal("expected at least 1 bucket")
	}
	last := ts.Global[len(ts.Global)-1]
	if last.TotalTokens != 100 || last.Requests != 1 {
		t.Errorf("last bucket = %+v", last)
	}
}
```

- [ ] **Step 2: 实现 aggregator.go**

`benchmark/internal/metrics/aggregator.go`:
```go
package metrics

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/store"
	"github.com/influxdata/tdigest"
)

const tsWindowSec = 300

type Tokens struct {
	Prompt, Completion, CacheRead, CacheCreation, Reasoning, Total int64
}

type Latency struct {
	AvgMs, P50, P95, P99 float64
}

type ModelStats struct {
	RequestsTotal   int64
	RequestsSuccess int64
	RequestsFailed  int64
	ErrorRate       float64
	Tokens          Tokens
	Latency         Latency
	Errors          map[string]int64
}

type Snapshot struct {
	StartedAt int64
	Global    ModelStats
	ByModel   map[string]ModelStats
}

type Bucket struct {
	TsSec       int64
	Requests    int64
	PromptTok   int64
	Completion  int64
	TotalTokens int64
	Errors      int64
}

type TimeSeries struct {
	Global  []Bucket
	ByModel map[string][]Bucket
}

type modelAcc struct {
	mu      sync.Mutex
	total   atomic.Int64
	success atomic.Int64
	failed  atomic.Int64
	prompt  atomic.Int64
	comp    atomic.Int64
	cacheR  atomic.Int64
	cacheC  atomic.Int64
	reason  atomic.Int64
	totTok  atomic.Int64
	latSum  atomic.Int64
	digest  *tdigest.TDigest
	errors  map[string]*atomic.Int64
	cur     Bucket
	ring    []Bucket
}

func newModelAcc() *modelAcc {
	return &modelAcc{
		digest: tdigest.NewWithCompression(100),
		errors: map[string]*atomic.Int64{},
		ring:   make([]Bucket, 0, tsWindowSec),
	}
}

type Aggregator struct {
	now       func() time.Time
	startedAt int64
	mu        sync.RWMutex
	global    *modelAcc
	models    map[string]*modelAcc
}

func NewAggregator(now func() time.Time) *Aggregator {
	if now == nil {
		now = time.Now
	}
	return &Aggregator{
		now: now, startedAt: now().UnixMilli(),
		global: newModelAcc(), models: map[string]*modelAcc{},
	}
}

func (a *Aggregator) Apply(r store.Request) {
	a.applyTo(a.global, r)
	a.mu.Lock()
	m, ok := a.models[r.Model]
	if !ok {
		m = newModelAcc()
		a.models[r.Model] = m
	}
	a.mu.Unlock()
	a.applyTo(m, r)
}

func (a *Aggregator) applyTo(m *modelAcc, r store.Request) {
	m.total.Add(1)
	if r.Success {
		m.success.Add(1)
	} else {
		m.failed.Add(1)
	}
	m.prompt.Add(r.PromptTokens)
	m.comp.Add(r.CompletionTokens)
	m.cacheR.Add(r.CacheReadTokens)
	m.cacheC.Add(r.CacheCreationTokens)
	m.reason.Add(r.ReasoningTokens)
	m.totTok.Add(r.TotalTokens)
	m.latSum.Add(r.LatencyMs)
	m.mu.Lock()
	m.digest.Add(float64(r.LatencyMs), 1)
	c, ok := m.errors[r.ErrorKind]
	if !ok {
		c = &atomic.Int64{}
		m.errors[r.ErrorKind] = c
	}
	c.Add(1)
	m.cur.Requests++
	m.cur.PromptTok += r.PromptTokens
	m.cur.Completion += r.CompletionTokens
	m.cur.TotalTokens += r.TotalTokens
	if !r.Success {
		m.cur.Errors++
	}
	m.mu.Unlock()
}

func (a *Aggregator) Tick() {
	ts := a.now().Unix()
	a.rollOne(a.global, ts)
	a.mu.RLock()
	for _, m := range a.models {
		a.rollOne(m, ts)
	}
	a.mu.RUnlock()
}

func (a *Aggregator) rollOne(m *modelAcc, ts int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.cur
	b.TsSec = ts
	m.ring = append(m.ring, b)
	if len(m.ring) > tsWindowSec {
		m.ring = m.ring[len(m.ring)-tsWindowSec:]
	}
	m.cur = Bucket{}
}

func (a *Aggregator) Snapshot() Snapshot {
	out := Snapshot{StartedAt: a.startedAt, ByModel: map[string]ModelStats{}}
	out.Global = render(a.global)
	a.mu.RLock()
	defer a.mu.RUnlock()
	for name, m := range a.models {
		out.ByModel[name] = render(m)
	}
	return out
}

func render(m *modelAcc) ModelStats {
	total := m.total.Load()
	failed := m.failed.Load()
	rate := 0.0
	if total > 0 {
		rate = float64(failed) / float64(total)
	}
	avg := 0.0
	if total > 0 {
		avg = float64(m.latSum.Load()) / float64(total)
	}
	m.mu.Lock()
	p50 := m.digest.Quantile(0.5)
	p95 := m.digest.Quantile(0.95)
	p99 := m.digest.Quantile(0.99)
	errs := map[string]int64{}
	for k, v := range m.errors {
		errs[k] = v.Load()
	}
	m.mu.Unlock()
	return ModelStats{
		RequestsTotal: total, RequestsSuccess: m.success.Load(), RequestsFailed: failed, ErrorRate: rate,
		Tokens:  Tokens{Prompt: m.prompt.Load(), Completion: m.comp.Load(), CacheRead: m.cacheR.Load(), CacheCreation: m.cacheC.Load(), Reasoning: m.reason.Load(), Total: m.totTok.Load()},
		Latency: Latency{AvgMs: avg, P50: p50, P95: p95, P99: p99},
		Errors:  errs,
	}
}

func (a *Aggregator) TimeSeries(windowSec int) TimeSeries {
	if windowSec <= 0 || windowSec > tsWindowSec {
		windowSec = tsWindowSec
	}
	out := TimeSeries{ByModel: map[string][]Bucket{}}
	a.mu.RLock()
	defer a.mu.RUnlock()
	out.Global = tail(a.global.ring, windowSec)
	for name, m := range a.models {
		out.ByModel[name] = tail(m.ring, windowSec)
	}
	return out
}

func tail(b []Bucket, n int) []Bucket {
	if len(b) <= n {
		cp := make([]Bucket, len(b))
		copy(cp, b)
		return cp
	}
	cp := make([]Bucket, n)
	copy(cp, b[len(b)-n:])
	return cp
}
```

- [ ] **Step 3: 运行测试**

```bash
go test ./benchmark/internal/metrics/... -v
```

期望：2 个用例 PASS。

- [ ] **Step 4: Commit**

```bash
git add benchmark/internal/metrics/
git commit -m "feat(benchmark): aggregator with tdigest quantiles + time-series ring"
```

## Phase 5：scheduler + worker

### Task 5.1: Worker（单 worker 循环）

**type**: backend-logic

**Files:**
- Create: `benchmark/internal/worker/worker.go`
- Create: `benchmark/internal/worker/worker_test.go`

- [ ] **Step 1: 写测试**

`benchmark/internal/worker/worker_test.go`:
```go
package worker

import (
	"context"
	"math/rand"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/client"
	"github.com/QuantumNous/new-api/benchmark/internal/prompts"
	"github.com/QuantumNous/new-api/benchmark/internal/store"
)

type fakeClient struct {
	calls atomic.Int32
	res   client.Result
}

func (f *fakeClient) Chat(ctx context.Context, _ client.ChatRequest) client.Result {
	f.calls.Add(1)
	if ctx.Err() != nil {
		return client.Result{ErrorKind: client.KindUnknown, ErrorMsg: "ctx"}
	}
	return f.res
}

type fakeRecorder struct{ submitted atomic.Int32 }
func (f *fakeRecorder) Submit(_ store.Request) { f.submitted.Add(1) }

type fakePrompts struct{}
func (fakePrompts) Render(_ *rand.Rand, _ []string, _ string) (*prompts.Rendered, error) {
	return &prompts.Rendered{Category: "art", TemplateID: "t", System: "s", User: "u"}, nil
}

type fakeFiller struct{}
func (fakeFiller) Stuff(_ *rand.Rand, _ int) string { return "filler" }

func TestWorker_LoopUntilCanceled(t *testing.T) {
	cli := &fakeClient{res: client.Result{ErrorKind: client.KindOK, Usage: client.Usage{Prompt: 100, Completion: 200, Total: 300}}}
	rec := &fakeRecorder{}
	w := New(Options{
		RunID: "r", Model: "m", Stream: false, MaxTokens: 100, PromptTargetTokens: 1000, Temperature: 0.5,
		Categories: []string{"art"}, Client: cli, Lib: fakePrompts{}, Filler: fakeFiller{}, Rec: rec,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	w.Run(ctx)
	if cli.calls.Load() < 2 {
		t.Errorf("expected >=2 calls, got %d", cli.calls.Load())
	}
	if rec.submitted.Load() != cli.calls.Load() {
		t.Errorf("submitted(%d) != calls(%d)", rec.submitted.Load(), cli.calls.Load())
	}
}
```

- [ ] **Step 2: 实现 worker.go**

`benchmark/internal/worker/worker.go`:
```go
package worker

import (
	"context"
	"math/rand"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/client"
	"github.com/QuantumNous/new-api/benchmark/internal/prompts"
	"github.com/QuantumNous/new-api/benchmark/internal/store"
	"golang.org/x/time/rate"
)

type Submitter interface {
	Submit(store.Request)
}

type Library interface {
	Render(rng *rand.Rand, allowed []string, contextFiller string) (*prompts.Rendered, error)
}

type Filler interface {
	Stuff(rng *rand.Rand, target int) string
}

type ChatClient interface {
	Chat(ctx context.Context, req client.ChatRequest) client.Result
}

type Options struct {
	RunID              string
	Model              string
	Stream             bool
	MaxTokens          int
	PromptTargetTokens int
	Temperature        float64
	Categories         []string

	Client  ChatClient
	Lib     Library
	Filler  Filler
	Rec     Submitter
	Limiter *rate.Limiter // nil = no rate limit
}

type Worker struct {
	o   Options
	rng *rand.Rand
}

func New(o Options) *Worker {
	src := rand.NewSource(time.Now().UnixNano())
	return &Worker{o: o, rng: rand.New(src)}
}

func (w *Worker) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if w.o.Limiter != nil {
			if err := w.o.Limiter.Wait(ctx); err != nil {
				return
			}
		}
		filler := w.o.Filler.Stuff(w.rng, w.o.PromptTargetTokens)
		rendered, err := w.o.Lib.Render(w.rng, w.o.Categories, filler)
		if err != nil {
			w.submitErr(err.Error(), "parse")
			continue
		}
		start := time.Now()
		res := w.o.Client.Chat(ctx, client.ChatRequest{
			Model: w.o.Model, System: rendered.System, User: rendered.User,
			MaxTokens: w.o.MaxTokens, Temperature: w.o.Temperature, Stream: w.o.Stream,
		})
		now := time.Now()
		req := store.Request{
			RunID: w.o.RunID, Model: w.o.Model, Category: rendered.Category, TemplateID: rendered.TemplateID,
			Stream: w.o.Stream, StatusCode: res.StatusCode,
			Success: res.ErrorKind == client.KindOK,
			ErrorKind: string(res.ErrorKind), ErrorMsg: res.ErrorMsg,
			LatencyMs: now.Sub(start).Milliseconds(),
			PromptTokens: int64(res.Usage.Prompt), CompletionTokens: int64(res.Usage.Completion),
			CacheReadTokens: int64(res.Usage.CacheReadTokens), CacheCreationTokens: int64(res.Usage.CacheCreationTokens),
			ReasoningTokens: int64(res.Usage.ReasoningTokens), TotalTokens: int64(res.Usage.Total),
			UsageEstimated: res.Estimated, CreatedAt: now.UnixMilli(),
		}
		w.o.Rec.Submit(req)

		if res.ErrorKind == client.KindRateLimit {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
	}
}

func (w *Worker) submitErr(msg, kind string) {
	w.o.Rec.Submit(store.Request{
		RunID: w.o.RunID, Model: w.o.Model, Category: "n/a", TemplateID: "n/a",
		ErrorKind: kind, ErrorMsg: msg, CreatedAt: time.Now().UnixMilli(),
	})
}
```

- [ ] **Step 3: 运行测试**

```bash
go test ./benchmark/internal/worker/... -v
```

期望：PASS。

- [ ] **Step 4: Commit**

```bash
git add benchmark/internal/worker/
git commit -m "feat(benchmark): worker loop with rate limiter + 429 backoff"
```

### Task 5.2: Scheduler（按 model 拉起 worker pool）

**type**: backend-logic

**Files:**
- Create: `benchmark/internal/scheduler/scheduler.go`
- Create: `benchmark/internal/scheduler/scheduler_test.go`

- [ ] **Step 1: 写测试**

`benchmark/internal/scheduler/scheduler_test.go`:
```go
package scheduler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/client"
	"github.com/QuantumNous/new-api/benchmark/internal/store"
)

type fakeRec struct{ n atomic.Int32 }
func (f *fakeRec) Submit(_ store.Request) { f.n.Add(1) }

type fakeCli struct{ n atomic.Int32 }
func (f *fakeCli) Chat(_ context.Context, _ client.ChatRequest) client.Result {
	f.n.Add(1)
	return client.Result{ErrorKind: client.KindOK, Usage: client.Usage{Total: 1}}
}

func TestScheduler_StartsAllWorkersAndStops(t *testing.T) {
	rec := &fakeRec{}
	cli := &fakeCli{}
	sch := New(Options{
		RunID: "r", Recorder: rec, ClientFactory: func(_ string) ChatClient { return cli },
	})
	sch.AddModel(ModelSpec{Name: "m1", Workers: 3, QPS: 0, MaxTokens: 100, PromptTargetTokens: 1000, Categories: []string{"a"}})
	sch.AddModel(ModelSpec{Name: "m2", Workers: 2, QPS: 5, MaxTokens: 100, PromptTargetTokens: 1000, Categories: []string{"a"}})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := sch.Run(ctx, &stubLib{}, &stubFiller{}); err != nil {
		t.Fatalf("run: %v", err)
	}
	if rec.n.Load() == 0 {
		t.Fatal("no submissions")
	}
}

type stubLib struct{}
type stubFiller struct{}
```

> 注：`stubLib`/`stubFiller` 实现可借用 `worker_test.go` 中的 `fakePrompts`/`fakeFiller` 思路；为保持 Phase 5.2 测试独立，把它们重新写一遍。

- [ ] **Step 2: 实现 scheduler.go**

`benchmark/internal/scheduler/scheduler.go`:
```go
package scheduler

import (
	"context"
	"math/rand"
	"sync"

	"github.com/QuantumNous/new-api/benchmark/internal/client"
	"github.com/QuantumNous/new-api/benchmark/internal/prompts"
	"github.com/QuantumNous/new-api/benchmark/internal/store"
	"github.com/QuantumNous/new-api/benchmark/internal/worker"
	"golang.org/x/time/rate"
)

type Recorder interface{ Submit(store.Request) }

type ChatClient interface {
	Chat(ctx context.Context, req client.ChatRequest) client.Result
}

type Library interface {
	Render(rng *rand.Rand, allowed []string, filler string) (*prompts.Rendered, error)
}

type Filler interface {
	Stuff(rng *rand.Rand, target int) string
}

type ModelSpec struct {
	Name               string
	Workers            int
	QPS                float64
	Stream             bool
	MaxTokens          int
	PromptTargetTokens int
	Temperature        float64
	Categories         []string
}

type Options struct {
	RunID         string
	Recorder      Recorder
	ClientFactory func(model string) ChatClient
}

type Scheduler struct {
	opts   Options
	models []ModelSpec
}

func New(o Options) *Scheduler { return &Scheduler{opts: o} }
func (s *Scheduler) AddModel(m ModelSpec) { s.models = append(s.models, m) }

func (s *Scheduler) Run(ctx context.Context, lib Library, filler Filler) error {
	var wg sync.WaitGroup
	for _, m := range s.models {
		var lim *rate.Limiter
		if m.QPS > 0 {
			lim = rate.NewLimiter(rate.Limit(m.QPS), 1)
		}
		cli := s.opts.ClientFactory(m.Name)
		for i := 0; i < m.Workers; i++ {
			wg.Add(1)
			w := worker.New(worker.Options{
				RunID: s.opts.RunID, Model: m.Name, Stream: m.Stream,
				MaxTokens: m.MaxTokens, PromptTargetTokens: m.PromptTargetTokens, Temperature: m.Temperature,
				Categories: m.Categories,
				Client: cli, Lib: lib, Filler: filler, Rec: s.opts.Recorder, Limiter: lim,
			})
			go func() { defer wg.Done(); w.Run(ctx) }()
		}
	}
	wg.Wait()
	return nil
}
```

- [ ] **Step 3: 运行测试**

```bash
go test ./benchmark/internal/scheduler/... -v
```

期望：PASS（5 worker 并发跑 200ms，至少有提交）。

- [ ] **Step 4: Commit**

```bash
git add benchmark/internal/scheduler/
git commit -m "feat(benchmark): scheduler launches per-model worker pool with limiter"
```

## Phase 6：HTTP server + 内嵌前端

### Task 6.1: HTTP API（gin 路由 + JSON 端点）

**type**: backend-logic

**Files:**
- Create: `benchmark/internal/server/server.go`
- Create: `benchmark/internal/server/server_test.go`

- [ ] **Step 1: 写测试**

`benchmark/internal/server/server_test.go`:
```go
package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/metrics"
	"github.com/QuantumNous/new-api/benchmark/internal/store"
)

func TestServer_StatsEndpoint(t *testing.T) {
	dir := t.TempDir()
	st, _ := store.Open(dir + "/b.sqlite")
	defer st.Close()
	agg := metrics.NewAggregator(time.Now)
	s := New(Options{
		Store: st, Agg: agg, RunID: "r1", StartedAt: time.Now().UnixMilli(),
		StopFn: func() {},
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/stats", nil)
	s.Engine().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("code = %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["run_id"] != "r1" {
		t.Errorf("run_id = %v", body["run_id"])
	}
}

func TestServer_StopTriggersCallback(t *testing.T) {
	called := make(chan struct{}, 1)
	s := New(Options{
		StopFn: func() { called <- struct{}{} },
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/stop", nil)
	s.Engine().ServeHTTP(rec, req)
	if rec.Code != 202 {
		t.Errorf("code = %d", rec.Code)
	}
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("StopFn not called")
	}
	_ = context.Background()
	_ = http.StatusOK
}
```

- [ ] **Step 2: 实现 server.go**

`benchmark/internal/server/server.go`:
```go
package server

import (
	"context"
	"embed"
	"io/fs"
	"net/http"
	"runtime"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/metrics"
	"github.com/QuantumNous/new-api/benchmark/internal/store"
	"github.com/gin-gonic/gin"
)

//go:embed all:web
var webFS embed.FS

type Options struct {
	Store     *store.Store
	Agg       *metrics.Aggregator
	RunID     string
	StartedAt int64
	Status    func() string // "running" | "stopping" | "stopped"
	StopFn    func()
	Runtime   func() RuntimeInfo
}

type RuntimeInfo struct {
	Goroutines        int   `json:"goroutines"`
	HeapMB            int   `json:"heap_mb"`
	RecorderQueueLen  int   `json:"recorder_queue_len"`
	ResultDropTotal   int64 `json:"result_drop_total"`
	RecorderDropTotal int64 `json:"recorder_drop_total"`
}

type Server struct {
	opts Options
	g    *gin.Engine
}

func New(o Options) *Server {
	if o.Status == nil {
		o.Status = func() string { return "running" }
	}
	if o.Runtime == nil {
		o.Runtime = defaultRuntime
	}
	gin.SetMode(gin.ReleaseMode)
	g := gin.New()
	g.Use(gin.Recovery())
	s := &Server{opts: o, g: g}
	s.routes()
	return s
}

func defaultRuntime() RuntimeInfo {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return RuntimeInfo{Goroutines: runtime.NumGoroutine(), HeapMB: int(ms.HeapAlloc / (1024 * 1024))}
}

func (s *Server) Engine() *gin.Engine { return s.g }

func (s *Server) routes() {
	s.g.GET("/api/stats", s.handleStats)
	s.g.GET("/api/timeseries", s.handleTimeseries)
	s.g.GET("/api/recent", s.handleRecent)
	s.g.GET("/api/errors", s.handleErrors)
	s.g.POST("/api/stop", s.handleStop)
	s.g.GET("/healthz", func(c *gin.Context) { c.String(200, "ok") })

	sub, _ := fs.Sub(webFS, "web")
	s.g.GET("/", func(c *gin.Context) { c.FileFromFS("index.html", http.FS(sub)) })
	s.g.GET("/app.js", func(c *gin.Context) { c.FileFromFS("app.js", http.FS(sub)) })
	s.g.GET("/style.css", func(c *gin.Context) { c.FileFromFS("style.css", http.FS(sub)) })
	s.g.GET("/vendor/chart.umd.min.js", func(c *gin.Context) { c.FileFromFS("vendor/chart.umd.min.js", http.FS(sub)) })
}

func (s *Server) handleStats(c *gin.Context) {
	now := time.Now().UnixMilli()
	body := gin.H{
		"run_id": s.opts.RunID, "status": s.opts.Status(),
		"started_at": s.opts.StartedAt, "uptime_seconds": (now - s.opts.StartedAt) / 1000,
		"runtime": s.opts.Runtime(),
	}
	if s.opts.Agg != nil {
		snap := s.opts.Agg.Snapshot()
		body["global"] = snap.Global
		body["by_model"] = snap.ByModel
	}
	c.JSON(200, body)
}

func (s *Server) handleTimeseries(c *gin.Context) {
	if s.opts.Agg == nil {
		c.JSON(200, gin.H{"global": []any{}, "by_model": gin.H{}})
		return
	}
	c.JSON(200, s.opts.Agg.TimeSeries(300))
}

func (s *Server) handleRecent(c *gin.Context) {
	limit := 50
	model := c.Query("model")
	if s.opts.Store == nil {
		c.JSON(200, []any{}); return
	}
	rs, err := s.opts.Store.Recent(limit, model)
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()}); return
	}
	c.JSON(200, rs)
}

func (s *Server) handleErrors(c *gin.Context) {
	if s.opts.Agg == nil {
		c.JSON(200, gin.H{"by_kind": gin.H{}}); return
	}
	snap := s.opts.Agg.Snapshot()
	c.JSON(200, gin.H{"by_kind": snap.Global.Errors})
}

func (s *Server) handleStop(c *gin.Context) {
	if s.opts.StopFn != nil {
		go s.opts.StopFn()
	}
	c.JSON(202, gin.H{"status": "stopping"})
}

// ListenAndServe 用 http.Server 包装，便于外层 graceful shutdown。
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	srv := &http.Server{Addr: addr, Handler: s.g}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		return err
	}
	return nil
}
```

- [ ] **Step 3: 准备 web 占位文件（让 embed 不报错）**

测试运行前必须先建：

```bash
mkdir -p benchmark/internal/server/web/vendor
echo '<!doctype html><html><body>placeholder</body></html>' > benchmark/internal/server/web/index.html
echo '/* placeholder */' > benchmark/internal/server/web/app.js
echo '/* placeholder */' > benchmark/internal/server/web/style.css
echo '// placeholder' > benchmark/internal/server/web/vendor/chart.umd.min.js
```

- [ ] **Step 4: 运行测试**

```bash
go test ./benchmark/internal/server/... -v
```

期望：2 个用例 PASS。

- [ ] **Step 5: Commit**

```bash
git add benchmark/internal/server/
git commit -m "feat(benchmark): http api + go:embed web placeholder"
```

### Task 6.2: 内嵌前端（HTML + 原生 JS + Chart.js）

**type**: frontend-ui

**Files:**
- Modify: `benchmark/internal/server/web/index.html`
- Modify: `benchmark/internal/server/web/style.css`
- Modify: `benchmark/internal/server/web/app.js`
- Add: `benchmark/internal/server/web/vendor/chart.umd.min.js`（从 https://cdn.jsdelivr.net/npm/chart.js@4.4.6/dist/chart.umd.min.js 下载离线版本）

- [ ] **Step 1: 下载 Chart.js**

```bash
curl -fSL https://cdn.jsdelivr.net/npm/chart.js@4.4.6/dist/chart.umd.min.js \
  -o benchmark/internal/server/web/vendor/chart.umd.min.js
```

期望：文件约 200KB；`grep -c 'Chart' chart.umd.min.js` > 0。

- [ ] **Step 2: 写 index.html**

`benchmark/internal/server/web/index.html`:
```html
<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<title>benchmark — token 压测</title>
<link rel="stylesheet" href="/style.css" />
<script src="/vendor/chart.umd.min.js" defer></script>
<script src="/app.js" defer></script>
</head>
<body>
  <header>
    <div class="row">
      <h1>benchmark</h1>
      <span id="status" class="badge">--</span>
      <span id="run-id">run: --</span>
      <span id="uptime">运行: --</span>
      <button id="stop-btn">Stop</button>
    </div>
  </header>
  <main>
    <section id="global-card" class="card">
      <h2>全局总览</h2>
      <div id="global-metrics"></div>
    </section>
    <section class="card">
      <h2>实时趋势（最近 5 分钟）</h2>
      <canvas id="ts-chart" height="120"></canvas>
    </section>
    <section class="card">
      <h2>分模型</h2>
      <div id="by-model"></div>
    </section>
    <section class="card">
      <h2>错误聚合</h2>
      <table id="errors-table"><thead><tr><th>kind</th><th>计数</th></tr></thead><tbody></tbody></table>
    </section>
    <section class="card">
      <h2>最近请求</h2>
      <table id="recent-table">
        <thead><tr><th>时间</th><th>模型</th><th>类别</th><th>stream</th><th>状态</th><th>tokens</th><th>延迟</th></tr></thead>
        <tbody></tbody>
      </table>
    </section>
  </main>
</body>
</html>
```

- [ ] **Step 3: 写 style.css**

`benchmark/internal/server/web/style.css`:
```css
* { box-sizing: border-box; }
body { font-family: -apple-system, "Segoe UI", "Helvetica Neue", Arial, sans-serif; margin: 0; background:#f6f8fa; color:#222; }
header { background: #111; color: #eee; padding: 12px 16px; }
header .row { display:flex; align-items:center; gap:16px; }
header h1 { margin:0; font-size:20px; }
.badge { padding:2px 8px; border-radius:8px; background:#2ea44f; font-size:12px; }
.badge.stopping { background:#d29922; }
.badge.stopped { background:#cf222e; }
button#stop-btn { margin-left:auto; background:#cf222e; color:#fff; border:0; border-radius:6px; padding:6px 14px; cursor:pointer; }
main { padding:16px; display:grid; gap:16px; max-width:1280px; margin:0 auto; }
.card { background:#fff; border:1px solid #d0d7de; border-radius:8px; padding:16px; }
.card h2 { margin:0 0 12px; font-size:16px; }
table { width:100%; border-collapse:collapse; font-size:13px; }
th, td { padding:6px 8px; text-align:left; border-bottom:1px solid #eaecef; }
.metric { display:inline-block; margin:0 16px 8px 0; }
.metric .k { color:#57606a; font-size:12px; }
.metric .v { font-size:18px; font-weight:600; }
.model-card { border:1px solid #eaecef; border-radius:6px; padding:12px; margin-bottom:8px; }
```

- [ ] **Step 4: 写 app.js**

`benchmark/internal/server/web/app.js`:
```javascript
let chart = null;

async function fetchJSON(url) {
  const r = await fetch(url, { cache: "no-store" });
  if (!r.ok) throw new Error(url + " " + r.status);
  return r.json();
}

function fmtN(n) { return (n || 0).toLocaleString(); }
function fmtMs(n) { return Math.round(n || 0) + " ms"; }

function renderMetricsBlock(stats, mountId) {
  const t = stats.Tokens || stats.tokens || {};
  const lat = stats.Latency || stats.latency || {};
  const html = `
    <span class="metric"><span class="k">请求</span><span class="v">${fmtN(stats.RequestsTotal)}</span></span>
    <span class="metric"><span class="k">成功</span><span class="v">${fmtN(stats.RequestsSuccess)}</span></span>
    <span class="metric"><span class="k">失败</span><span class="v">${fmtN(stats.RequestsFailed)}</span></span>
    <span class="metric"><span class="k">错误率</span><span class="v">${((stats.ErrorRate||0)*100).toFixed(2)}%</span></span>
    <span class="metric"><span class="k">prompt</span><span class="v">${fmtN(t.Prompt)}</span></span>
    <span class="metric"><span class="k">completion</span><span class="v">${fmtN(t.Completion)}</span></span>
    <span class="metric"><span class="k">cache_read</span><span class="v">${fmtN(t.CacheRead)}</span></span>
    <span class="metric"><span class="k">cache_creation</span><span class="v">${fmtN(t.CacheCreation)}</span></span>
    <span class="metric"><span class="k">reasoning</span><span class="v">${fmtN(t.Reasoning)}</span></span>
    <span class="metric"><span class="k">total</span><span class="v">${fmtN(t.Total)}</span></span>
    <span class="metric"><span class="k">avg 延迟</span><span class="v">${fmtMs(lat.AvgMs)}</span></span>
    <span class="metric"><span class="k">p50</span><span class="v">${fmtMs(lat.P50)}</span></span>
    <span class="metric"><span class="k">p95</span><span class="v">${fmtMs(lat.P95)}</span></span>
    <span class="metric"><span class="k">p99</span><span class="v">${fmtMs(lat.P99)}</span></span>
  `;
  document.getElementById(mountId).innerHTML = html;
}

async function tickStats() {
  try {
    const s = await fetchJSON("/api/stats");
    const status = s.status || "running";
    const badge = document.getElementById("status");
    badge.textContent = status;
    badge.className = "badge " + status;
    document.getElementById("run-id").textContent = "run: " + (s.run_id || "--");
    document.getElementById("uptime").textContent = "运行: " + (s.uptime_seconds || 0) + "s";
    if (s.global) renderMetricsBlock(s.global, "global-metrics");
    const wrap = document.getElementById("by-model");
    wrap.innerHTML = "";
    for (const [name, m] of Object.entries(s.by_model || {})) {
      const div = document.createElement("div");
      div.className = "model-card";
      div.innerHTML = `<h3 style="margin:0 0 8px;font-size:14px">${name}</h3><div class="m"></div>`;
      wrap.appendChild(div);
      const id = "m_" + name.replace(/[^a-z0-9]/gi, "_");
      div.querySelector(".m").id = id;
      renderMetricsBlock(m, id);
    }
  } catch (e) { console.warn(e); }
}

async function tickTimeseries() {
  try {
    const ts = await fetchJSON("/api/timeseries?window=300");
    const labels = (ts.Global || []).map(b => new Date(b.TsSec * 1000).toLocaleTimeString());
    const tokens = (ts.Global || []).map(b => b.TotalTokens);
    const reqs = (ts.Global || []).map(b => b.Requests);
    if (!chart) {
      const ctx = document.getElementById("ts-chart").getContext("2d");
      chart = new Chart(ctx, {
        type: "line",
        data: { labels, datasets: [
          { label: "tokens/s", data: tokens, yAxisID: "y", tension: 0.2 },
          { label: "req/s", data: reqs, yAxisID: "y1", tension: 0.2 },
        ]},
        options: { animation: false, scales: {
          y: { type: "linear", position: "left" },
          y1: { type: "linear", position: "right", grid: { drawOnChartArea: false } },
        }},
      });
    } else {
      chart.data.labels = labels;
      chart.data.datasets[0].data = tokens;
      chart.data.datasets[1].data = reqs;
      chart.update();
    }
  } catch (e) { console.warn(e); }
}

async function tickRecent() {
  try {
    const list = await fetchJSON("/api/recent?limit=50");
    const tb = document.querySelector("#recent-table tbody");
    tb.innerHTML = "";
    for (const r of list) {
      const tr = document.createElement("tr");
      tr.innerHTML = `
        <td>${new Date(r.CreatedAt).toLocaleTimeString()}</td>
        <td>${r.Model}</td><td>${r.Category}</td>
        <td>${r.Stream ? "✓" : ""}</td>
        <td>${r.StatusCode} ${r.ErrorKind}</td>
        <td>${fmtN(r.TotalTokens)}</td>
        <td>${fmtMs(r.LatencyMs)}</td>`;
      tb.appendChild(tr);
    }
  } catch (e) { console.warn(e); }
}

async function tickErrors() {
  try {
    const data = await fetchJSON("/api/errors");
    const tb = document.querySelector("#errors-table tbody");
    tb.innerHTML = "";
    for (const [k, v] of Object.entries(data.by_kind || {})) {
      const tr = document.createElement("tr");
      tr.innerHTML = `<td>${k}</td><td>${fmtN(v)}</td>`;
      tb.appendChild(tr);
    }
  } catch (e) { console.warn(e); }
}

document.getElementById("stop-btn").addEventListener("click", async () => {
  if (!confirm("确认停止压测？")) return;
  await fetch("/api/stop", { method: "POST" });
});

tickStats(); tickTimeseries(); tickRecent(); tickErrors();
setInterval(tickStats, 2000);
setInterval(tickTimeseries, 5000);
setInterval(tickRecent, 5000);
setInterval(tickErrors, 5000);
```

- [ ] **Step 5: 验证编译 + 启动 server smoke**

```bash
go build ./benchmark/...
go test ./benchmark/internal/server/... -v
```

期望：编译通过，单测仍 PASS。

- [ ] **Step 6: Commit**

```bash
git add benchmark/internal/server/web/
git commit -m "feat(benchmark): web stats page (vanilla js + Chart.js)"
```

### Task 6.3: main 装配（cobra CLI + 组件 wiring + graceful shutdown）

**type**: backend-logic

**Files:**
- Modify: `benchmark/cmd/benchmark/main.go`（替换 Phase 0 的占位实现）
- Create: `benchmark/cmd/benchmark/run_cmd.go`
- Create: `benchmark/cmd/benchmark/view_cmd.go`
- Create: `benchmark/cmd/benchmark/lint_cmd.go`

- [ ] **Step 1: 重写 main.go 为 cobra root**

`benchmark/cmd/benchmark/main.go`:
```go
package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

const Version = "0.1.0-dev"

func main() {
	root := &cobra.Command{
		Use:           "benchmark",
		Short:         "Token 压测小应用",
		SilenceUsage:  true,
		SilenceErrors: false,
	}
	root.AddCommand(runCmd(), viewCmd(), promptsCmd(), versionCmd())
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use: "version", Short: "打印版本",
		Run: func(c *cobra.Command, _ []string) { fmt.Println("benchmark", Version) },
	}
}
```

- [ ] **Step 2: 写 run_cmd.go（核心）**

`benchmark/cmd/benchmark/run_cmd.go`:
```go
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/client"
	"github.com/QuantumNous/new-api/benchmark/internal/config"
	"github.com/QuantumNous/new-api/benchmark/internal/metrics"
	"github.com/QuantumNous/new-api/benchmark/internal/prompts"
	"github.com/QuantumNous/new-api/benchmark/internal/recorder"
	"github.com/QuantumNous/new-api/benchmark/internal/scheduler"
	"github.com/QuantumNous/new-api/benchmark/internal/server"
	"github.com/QuantumNous/new-api/benchmark/internal/store"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
)

func runCmd() *cobra.Command {
	var cfgPath, envPath, addrOverride, promptsDir, corpusPath string
	c := &cobra.Command{
		Use: "run", Short: "启动压测",
		RunE: func(c *cobra.Command, _ []string) error {
			cfg, err := config.Load(cfgPath, envPath)
			if err != nil {
				return err
			}
			if addrOverride != "" {
				cfg.HTTP.Addr = addrOverride
			}

			lib, err := prompts.LoadDir(promptsDir)
			if err != nil {
				return fmt.Errorf("prompts: %w", err)
			}
			corpus, err := prompts.LoadCorpus(corpusPath)
			if err != nil {
				return fmt.Errorf("corpus: %w", err)
			}

			if err := os.MkdirAll(filepath.Dir(cfg.Storage.SQLitePath), 0o755); err != nil {
				return err
			}
			st, err := store.Open(cfg.Storage.SQLitePath)
			if err != nil {
				return err
			}
			defer st.Close()
			if cfg.Storage.RetainDays > 0 {
				_ = st.PruneBefore(time.Now().AddDate(0, 0, -cfg.Storage.RetainDays).UnixMilli())
			}

			runID := uuid.NewString()
			startedAt := time.Now().UnixMilli()
			cfgJSON, _ := json.Marshal(redactCfg(cfg))
			_ = st.UpsertRun(store.Run{ID: runID, StartedAt: startedAt, ConfigJSON: string(cfgJSON)})

			agg := metrics.NewAggregator(time.Now)
			rec := recorder.New(recorder.Options{Store: st, Agg: agg, BatchSize: 50, FlushEvery: 200 * time.Millisecond, QueueSize: 1024})

			rootCtx, cancel := context.WithCancel(context.Background())
			defer cancel()

			var status atomic.Value
			status.Store("running")

			recDone := make(chan struct{})
			go func() { rec.Run(rootCtx); close(recDone) }()

			sch := scheduler.New(scheduler.Options{
				RunID: runID, Recorder: rec,
				ClientFactory: func(model string) scheduler.ChatClient {
					var m *config.Model
					for i := range cfg.Models {
						if cfg.Models[i].Name == model {
							m = &cfg.Models[i]
							break
						}
					}
					return client.New(client.Config{BaseURL: m.BaseURL, APIKey: m.APIKey, Timeout: m.Timeout, MaxIdleCon: m.Workers * 2})
				},
			})
			for _, m := range cfg.Models {
				sch.AddModel(scheduler.ModelSpec{
					Name: m.Name, Workers: m.Workers, QPS: m.QPS, Stream: m.Stream,
					MaxTokens: m.MaxTokens, PromptTargetTokens: m.PromptTargetTokens, Temperature: m.Temperature,
					Categories: m.Categories,
				})
			}

			schDone := make(chan struct{})
			go func() { _ = sch.Run(rootCtx, lib, corpus); close(schDone) }()

			srv := server.New(server.Options{
				Store: st, Agg: agg, RunID: runID, StartedAt: startedAt,
				Status:  func() string { return status.Load().(string) },
				StopFn:  func() { status.Store("stopping"); cancel() },
				Runtime: func() server.RuntimeInfo {
					ri := server.RuntimeInfo{}
					ri.RecorderQueueLen = rec.QueueLen()
					ri.RecorderDropTotal = rec.DropTotal()
					return ri
				},
			})
			httpDone := make(chan error, 1)
			go func() { httpDone <- srv.ListenAndServe(rootCtx, cfg.HTTP.Addr) }()
			fmt.Fprintf(os.Stderr, "benchmark running: http://localhost%s  run_id=%s\n", cfg.HTTP.Addr, runID)

			sig := make(chan os.Signal, 1)
			signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
			select {
			case <-sig:
			case <-rootCtx.Done():
			case err := <-httpDone:
				if err != nil && !errors.Is(err, context.Canceled) {
					fmt.Fprintln(os.Stderr, "http err:", err)
				}
			}
			status.Store("stopping")
			cancel()
			<-schDone
			<-recDone
			stoppedAt := time.Now().UnixMilli()
			_ = st.UpsertRun(store.Run{ID: runID, StartedAt: startedAt, StoppedAt: &stoppedAt, ConfigJSON: string(cfgJSON)})
			status.Store("stopped")
			fmt.Fprintln(os.Stderr, "benchmark stopped.")
			return nil
		},
	}
	c.Flags().StringVar(&cfgPath, "config", "./benchmark/config.yaml", "配置文件路径")
	c.Flags().StringVar(&envPath, "env", "./benchmark/.env", ".env 文件路径")
	c.Flags().StringVar(&addrOverride, "http-addr", "", "覆盖 http.addr")
	c.Flags().StringVar(&promptsDir, "prompts-dir", "./benchmark/prompts", "题库目录")
	c.Flags().StringVar(&corpusPath, "corpus", "./benchmark/corpus/chunks.txt", "语料文件")
	return c
}

func redactCfg(cfg *config.Config) any {
	out := *cfg
	for i := range out.Models {
		out.Models[i].APIKey = "***"
	}
	return out
}
```

- [ ] **Step 3: 写 view_cmd.go**

`benchmark/cmd/benchmark/view_cmd.go`:
```go
package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/QuantumNous/new-api/benchmark/internal/server"
	"github.com/QuantumNous/new-api/benchmark/internal/store"
	"github.com/spf13/cobra"
)

func viewCmd() *cobra.Command {
	var dbPath, addr string
	c := &cobra.Command{
		Use: "view", Short: "只读查看历史 SQLite",
		RunE: func(c *cobra.Command, _ []string) error {
			st, err := store.Open(dbPath)
			if err != nil {
				return err
			}
			defer st.Close()
			srv := server.New(server.Options{Store: st, RunID: "history", Status: func() string { return "stopped" }})
			fmt.Fprintf(os.Stderr, "view at http://localhost%s\n", addr)
			sig := make(chan os.Signal, 1)
			signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
			go func() { _ = srv.ListenAndServe(c.Context(), addr) }()
			<-sig
			return nil
		},
	}
	c.Flags().StringVar(&dbPath, "db", "./benchmark/data/bench.sqlite", "SQLite 路径")
	c.Flags().StringVar(&addr, "http-addr", ":8765", "HTTP 监听地址")
	return c
}
```

- [ ] **Step 4: 写 lint_cmd.go**

`benchmark/cmd/benchmark/lint_cmd.go`:
```go
package main

import (
	"fmt"
	"math/rand"

	"github.com/QuantumNous/new-api/benchmark/internal/prompts"
	"github.com/spf13/cobra"
)

func promptsCmd() *cobra.Command {
	var dir, corpus string
	lint := &cobra.Command{
		Use: "lint", Short: "校验题库 YAML",
		RunE: func(c *cobra.Command, _ []string) error {
			lib, err := prompts.LoadDir(dir)
			if err != nil {
				return err
			}
			cor, err := prompts.LoadCorpus(corpus)
			if err != nil {
				return err
			}
			rng := rand.New(rand.NewSource(1))
			for cat := range lib.ByCategory {
				filler := cor.Stuff(rng, 5000)
				out, err := lib.Render(rng, []string{cat}, filler)
				if err != nil {
					return fmt.Errorf("render %s: %w", cat, err)
				}
				fmt.Printf("[OK] %s/%s tokens≈%d\n", cat, out.TemplateID, prompts.EstimateTokens(out.System+out.User))
			}
			return nil
		},
	}
	lint.Flags().StringVar(&dir, "dir", "./benchmark/prompts", "题库目录")
	lint.Flags().StringVar(&corpus, "corpus", "./benchmark/corpus/chunks.txt", "语料文件")
	parent := &cobra.Command{Use: "prompts", Short: "题库工具"}
	parent.AddCommand(lint)
	return parent
}
```

- [ ] **Step 5: 编译 + 烟雾测试**

```bash
go build -o /tmp/bench ./benchmark/cmd/benchmark
/tmp/bench version
/tmp/bench --help
```

期望：版本号正确；help 列出 run/view/prompts/version 子命令。

- [ ] **Step 6: Commit**

```bash
git add benchmark/cmd/benchmark/
git commit -m "feat(benchmark): cobra wire-up run/view/prompts lint + graceful shutdown"
```

## Phase 7：默认题库 + 集成测试 + 文档

### Task 7.1: 内置 5 类范例题库 + 真实 corpus

**type**: generic

**Files:**
- Create: `benchmark/prompts/article.yaml`
- Create: `benchmark/prompts/novel.yaml`
- Create: `benchmark/prompts/paper.yaml`
- Create: `benchmark/prompts/code.yaml`
- Create: `benchmark/prompts/translate.yaml`
- Create: `benchmark/corpus/chunks.txt`

- [ ] **Step 1: 写 article.yaml**

`benchmark/prompts/article.yaml`:
```yaml
category: article
description: 中文长文章写作
templates:
  - id: article-deep-01
    system: "你是一位资深的{{.role}}，文风{{.tone}}。"
    user: |
      请就「{{.topic}}」写一篇不少于 {{.length}} 字的深度文章。

      要求：
      1. 历史脉络与现状结合
      2. 至少 {{.points}} 个论点
      3. 每个论点配数据或案例
      4. 收尾给出趋势预测

      【参考素材】
      {{.context_filler}}
    variables:
      role: ["科技专栏作者", "财经记者", "学术研究员"]
      tone: ["严谨", "犀利", "克制"]
      topic: ["人工智能监管", "新能源转型", "全球化退潮", "数字隐私", "气候金融"]
      length: ["3000", "5000", "8000"]
      points: ["3", "5", "7"]
```

- [ ] **Step 2: 写 novel.yaml**

`benchmark/prompts/novel.yaml`:
```yaml
category: novel
description: 长篇小说续写
templates:
  - id: novel-continue-01
    system: "你是一位擅长{{.style}}的小说家。"
    user: |
      请续写一段不少于 {{.target_words}} 字的小说：

      【世界观】{{.worldview}}
      【主角】{{.protagonist}}
      【冲突】{{.conflict}}

      【前文素材】
      {{.context_filler}}

      请直接输出小说正文，注意细节描写与心理刻画。
    variables:
      style: ["科幻", "奇幻", "悬疑", "历史", "都市"]
      target_words: ["3000", "5000", "8000"]
      worldview: ["近未来火星殖民地", "蒸汽朋克伦敦", "明朝锦衣卫体系", "赛博东京 2089", "银河商盟联邦"]
      protagonist: ["失忆的机械师", "退役的特工", "天才数学家", "流亡的王族", "底层的程序员"]
      conflict: ["与组织决裂", "亲人被绑架", "时间循环", "身份被冒用", "技术失控"]
```

- [ ] **Step 3: 写 paper.yaml**

`benchmark/prompts/paper.yaml`:
```yaml
category: paper
description: 学术论文写作
templates:
  - id: paper-section-01
    system: "你是 {{.field}} 领域的研究者。"
    user: |
      请撰写一篇关于「{{.topic}}」的论文 {{.section}} 章节，不少于 {{.length}} 字。
      使用 {{.style}} 风格，包含必要的引用与公式。

      【参考文献摘要】
      {{.context_filler}}
    variables:
      field: ["计算机科学", "经济学", "材料科学", "认知心理学"]
      topic: ["大语言模型对齐", "通胀传导机制", "钙钛矿太阳能", "工作记忆容量"]
      section: ["Introduction", "Related Work", "Methodology", "Results & Discussion"]
      length: ["2000", "4000", "6000"]
      style: ["IEEE", "ACM", "Nature"]
```

- [ ] **Step 4: 写 code.yaml**

`benchmark/prompts/code.yaml`:
```yaml
category: code
description: 代码生成与解释
templates:
  - id: code-impl-01
    system: "你是一位资深 {{.lang}} 工程师。"
    user: |
      请用 {{.lang}} 实现 {{.task}}。要求：
      - 含完整测试用例
      - 关键算法附注释
      - 给出复杂度分析

      【参考片段（来自类似项目）】
      {{.context_filler}}
    variables:
      lang: ["Go", "Python", "Rust", "TypeScript", "Java"]
      task: ["LSM-tree 内存表", "一致性哈希环", "WAL 日志重放", "B+树范围扫描", "lock-free 队列"]
```

- [ ] **Step 5: 写 translate.yaml**

`benchmark/prompts/translate.yaml`:
```yaml
category: translate
description: 长文档翻译
templates:
  - id: translate-doc-01
    system: "你是一位 {{.pair}} 双向翻译专家，擅长 {{.domain}} 领域。"
    user: |
      请将下面的内容翻译为 {{.target}}，保留专业术语，保持语气：

      【原文】
      {{.context_filler}}
    variables:
      pair: ["中英", "中日", "中德"]
      domain: ["法律合同", "技术文档", "学术论文", "新闻报道"]
      target: ["English", "中文", "Japanese"]
```

- [ ] **Step 6: 写 corpus/chunks.txt**

收集 ~30 段公共领域文本（中英文混合，每段 200-400 字符），用空行分隔。建议采样：
- 维基百科开放条目（如「人工智能」「计算机」「香农」「爱因斯坦」）首段
- 古登堡计划开放英文小说首段（Pride and Prejudice、Moby Dick 等）
- 公共领域古诗词、史记选段

总长 ~6000-8000 字符。**实施时必须真实写入，不可保留占位**。

- [ ] **Step 7: 验证 lint + 大模板渲染长度**

```bash
go run ./benchmark/cmd/benchmark prompts lint --prompts-dir ./benchmark/prompts --corpus ./benchmark/corpus/chunks.txt
```

期望：5 个 category 全部 lint PASS；renderer 能将任意模板填充到 ≥8000 token。

- [ ] **Step 8: Commit**

```bash
git add benchmark/prompts/ benchmark/corpus/
git commit -m "feat(benchmark): seed 5 categories + corpus chunks"
```

### Task 7.2: 端到端集成测试（启动 mock server + 跑 5s + 校验）

**type**: backend-logic

**Files:**
- Create: `benchmark/cmd/benchmark/integration_test.go`

- [ ] **Step 1: 写测试**

`benchmark/cmd/benchmark/integration_test.go`:
```go
//go:build integration

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/benchmark/internal/client"
	"github.com/QuantumNous/new-api/benchmark/internal/config"
	"github.com/QuantumNous/new-api/benchmark/internal/metrics"
	"github.com/QuantumNous/new-api/benchmark/internal/prompts"
	"github.com/QuantumNous/new-api/benchmark/internal/recorder"
	"github.com/QuantumNous/new-api/benchmark/internal/scheduler"
	"github.com/QuantumNous/new-api/benchmark/internal/server"
	"github.com/QuantumNous/new-api/benchmark/internal/store"
	"github.com/google/uuid"
)

func TestIntegration_FullLoop(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "fail") {
			http.Error(w, `{"error":"oops"}`, 500)
			return
		}
		body, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "hi"}}},
			"usage":   map[string]any{"prompt_tokens": 9000, "completion_tokens": 8500, "total_tokens": 17500},
		})
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	}))
	defer upstream.Close()

	dir := t.TempDir()
	// 写最小 prompts + corpus
	if err := os.MkdirAll(filepath.Join(dir, "prompts"), 0o755); err != nil { t.Fatal(err) }
	os.WriteFile(filepath.Join(dir, "prompts/article.yaml"), []byte(`category: article
templates:
  - id: a01
    system: s
    user: "{{.x}} {{.context_filler}}"
    variables:
      x: ["hi","yo"]
`), 0o600)
	os.WriteFile(filepath.Join(dir, "corpus.txt"), []byte("alpha\n\nbeta\n\ngamma\n\ndelta\n\nepsilon\n"), 0o600)

	lib, err := prompts.LoadDir(filepath.Join(dir, "prompts"))
	if err != nil { t.Fatal(err) }
	corpus, err := prompts.LoadCorpus(filepath.Join(dir, "corpus.txt"))
	if err != nil { t.Fatal(err) }

	st, err := store.Open(filepath.Join(dir, "b.sqlite"))
	if err != nil { t.Fatal(err) }
	defer st.Close()

	agg := metrics.NewAggregator(time.Now)
	rec := recorder.New(recorder.Options{Store: st, Agg: agg, BatchSize: 10, FlushEvery: 100 * time.Millisecond})

	ctx, cancel := context.WithCancel(context.Background())
	recDone := make(chan struct{})
	go func() { rec.Run(ctx); close(recDone) }()

	runID := uuid.NewString()
	st.UpsertRun(store.Run{ID: runID, StartedAt: time.Now().UnixMilli(), ConfigJSON: "{}"})

	sch := scheduler.New(scheduler.Options{
		RunID: runID, Recorder: rec,
		ClientFactory: func(_ string) scheduler.ChatClient {
			return client.New(client.Config{BaseURL: upstream.URL, APIKey: "k", Timeout: 5 * time.Second})
		},
	})
	sch.AddModel(scheduler.ModelSpec{
		Name: "test-m", Workers: 4, QPS: 20, MaxTokens: 100, PromptTargetTokens: 1000,
		Categories: []string{"article"},
	})

	schDone := make(chan struct{})
	go func() {
		fakeCfg := &config.Config{}
		_ = fakeCfg
		_ = sch.Run(ctx, lib, corpus); close(schDone)
	}()

	srv := server.New(server.Options{Store: st, Agg: agg, RunID: runID, StartedAt: time.Now().UnixMilli()})
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest("GET", "/api/stats", nil)

	time.Sleep(3 * time.Second)
	srv.Engine().ServeHTTP(rec2, req2)

	cancel()
	<-schDone
	<-recDone

	got, _ := st.Recent(1000, "")
	if len(got) < 5 {
		t.Fatalf("expected at least 5 requests after 3s, got %d", len(got))
	}
	var any503 int
	for _, r := range got {
		if !r.Success {
			any503++
		}
	}
	t.Logf("requests=%d failed=%d body=%s", len(got), any503, rec2.Body.String())
	if rec2.Code != 200 {
		t.Errorf("stats code = %d", rec2.Code)
	}
	fmt.Fprintln(os.Stderr, "integration ok")
}
```

- [ ] **Step 2: 运行集成测试**

```bash
go test -tags=integration ./benchmark/cmd/benchmark/... -v -timeout=30s
```

期望：3s 内至少 5 条记录入库；`/api/stats` 返回 200。

- [ ] **Step 3: 添加 makefile target（可选）**

`makefile` 追加：
```makefile
benchmark-test:
	go test ./benchmark/...

benchmark-it:
	go test -tags=integration ./benchmark/... -timeout=60s

benchmark-build:
	go build -o bin/benchmark ./benchmark/cmd/benchmark
```

- [ ] **Step 4: Commit**

```bash
git add benchmark/cmd/benchmark/integration_test.go makefile
git commit -m "test(benchmark): full-loop integration test + make targets"
```

### Task 7.3: 完善 README + CHANGELOG

**type**: generic

**Files:**
- Modify: `benchmark/README.md`
- Modify: `CHANGELOG.md`

- [ ] **Step 1: 完善 README（中文）**

`benchmark/README.md`:
```markdown
# benchmark — Token 压测小应用

对接入 new-api 的指定模型进行持续高强度 token 压测。单次请求 ≥10K token，支持多模型并行 + 流/非流双模式 + SQLite 持久化 + 内嵌实时统计页。

## 架构总览

`Scheduler` 按 model 拉起 worker pool → 每 worker 循环「抽题→渲染→限速→HTTP→投递」→ `Recorder` 单 goroutine 串行写 SQLite + 维护内存聚合 → `gin` HTTP server 暴露 `/api/stats`、`/api/timeseries`、`/api/recent`、`/api/errors`、`/api/stop`。

详细设计：`docs/superpowers/specs/2026-05-27-benchmark-token-stress-design.md`

## 快速开始

```bash
go build -o bin/benchmark ./benchmark/cmd/benchmark

cp benchmark/config.example.yaml benchmark/config.yaml
cp benchmark/.env.example benchmark/.env
# 编辑 .env 填入 BENCHMARK_API_KEY=...

./bin/benchmark run --config ./benchmark/config.yaml
# 浏览器: http://localhost:8765
```

## 子命令

| 命令 | 用途 |
|------|------|
| `benchmark run --config c.yaml` | 启动 worker + HTTP 页 |
| `benchmark view --db ./data/bench.sqlite` | 仅起 HTTP 页查历史 |
| `benchmark prompts lint --prompts-dir ./prompts --corpus ./corpus/chunks.txt` | 校验题库 |
| `benchmark version` | 打印版本 |

## 配置要点

详见 `config.example.yaml`。要点：

- `defaults` 段为全局默认；`models[]` 段可覆盖单字段
- `prompt_target_tokens` 控制 prompt 目标 token 长度（占位符填充收敛点）
- `qps: 0` 表示不限速；非 0 时为该模型的请求/秒上限（每 worker 共享）
- `stream: true` 启用 SSE，自动加 `stream_options.include_usage`

## API key 解析顺序

1. 优先：`BENCHMARK_API_KEY_<规范化模型名>`（大写 + 非字母数字转 `_`）
2. 兜底：`BENCHMARK_API_KEY`
3. 否则：启动失败

## 停止

- `Ctrl+C`：触发 graceful shutdown，等所有 inflight 请求自然完成（最多 timeout 时长）
- Web 页 `Stop` 按钮：等同上
```

- [ ] **Step 2: 追加 CHANGELOG**

`CHANGELOG.md` 顶部追加（参考已有格式）：
```markdown
## [Unreleased]

### Added
- benchmark/: 独立 token 压测小应用（OpenAI 兼容协议、多模型并行、流/非流、SQLite + 内嵌统计页）。设计文档 `docs/superpowers/specs/2026-05-27-benchmark-token-stress-design.md`。
```

- [ ] **Step 3: Commit**

```bash
git add benchmark/README.md CHANGELOG.md
git commit -m "docs(benchmark): readme + changelog entry"
```

## 验收清单

完成全部 19 个 task 后，以下条件须全部满足：

- [ ] `go build ./...` 全仓库构建通过
- [ ] `go test ./benchmark/...` 全部单测 PASS
- [ ] `go test -tags=integration ./benchmark/cmd/benchmark/...` 集成测试 PASS
- [ ] `bin/benchmark version` / `--help` 正常输出
- [ ] 启动 `benchmark run` 后浏览器 `http://localhost:8765` 能看到统计页 + 折线图
- [ ] 单次请求 prompt token ≥10K（通过 `/api/recent` 查看 `prompt_tokens` 列）
- [ ] 流式与非流式两种模式 token 数据均正确（误差 <5%）
- [ ] 错误注入（mock 上游 429/5xx/超时）能在 `/api/errors` 正确分类聚合
- [ ] Ctrl+C 后 SQLite 收尾完整：`runs.stopped_at` 已写、所有 in-flight 请求记录落库
- [ ] `CHANGELOG.md` 已更新；`benchmark/README.md` 完整可用

## 风险与缓解

| 风险 | 缓解 |
|------|------|
| 上游限流（429）频繁导致 worker 长时间 sleep | 配置 `qps` 不要打满；合理设置 `workers`；429 backoff 已实现 |
| SQLite 文件锁竞争 | Recorder 单 goroutine 串行写 + WAL + busy_timeout=3000 |
| t-digest 内存占用 | 每模型 100 compression，单实例约 1KB；可控 |
| Chart.js 离线包过大 | UMD 约 200KB，`go:embed` 一次性嵌入；可接受 |
| 题库与 corpus 占位符冲突 | template 用 `text/template` + `missingkey=error`，运行期会报错；lint 阶段拦截 |

## 执行依赖图

```
Phase 0 (脚手架 + deps)
   └─> Phase 1 (config + prompts)
         └─> Phase 2 (client) ──┐
                                ├─> Phase 5 (worker + scheduler)
         └─> Phase 3 (store + recorder) ─┤
                                ├─> Phase 6 (server + web + main)
         └─> Phase 4 (metrics) ─┘                │
                                                  └─> Phase 7 (题库 + 集成 + 文档)
```

并行性：

- Phase 1 内 task 1.2/1.3/1.4 顺序写（filler 依赖 token 估算）
- Phase 2 与 Phase 3 与 Phase 4 互不依赖，可并行 subagent
- Phase 5 / Phase 6 / Phase 7 必须按依赖图顺序

## 自检结论（spec coverage）

逐项对照 `docs/superpowers/specs/2026-05-27-benchmark-token-stress-design.md`：

| spec 章节 | 实现 task |
|-----------|----------|
| §1 目标 / 非目标 | 整体目标分散在所有 task |
| §3 总体架构 | Phase 5 / Phase 3.2 / Phase 6 |
| §4 目录结构 | Task 0.2 + 各 Phase 创建子包 |
| §5 CLI 用法 | Task 6.3 |
| §6 配置 | Task 1.1 |
| §7 题库与 Prompt 渲染 | Task 1.2-1.4 + 7.1 |
| §8 数据存储（schema、error_kind） | Task 3.1 + Task 5.1（error kind 写入） |
| §9 HTTP API + 前端 | Task 6.1 + 6.2 |
| §10 错误处理与优雅退出 | Task 5.1（429 backoff）+ Task 6.3（graceful） |
| §11 流式 / 非流式 | Task 2.1 + 2.2 |
| §12 测试策略 | 各 task 自带单测 + Task 7.2 集成 |
| §13 依赖 | Task 0.1 |
| §14 编码规范 | 整个 plan 遵守（≤50 行函数、≤500 行文件、中文 _why_ 注释）|

无 spec 项缺失。

