# P2 薄客户端复制 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 按 P1 渠道页建立的薄客户端范式，复制出 report/BI（含报错大屏并入）、sql-templates、maintenance、modeltest（极简零持久化）、portal（yaml+iframe）五个功能页，各自 mock 单测绿。

**Architecture:** 沿用 P1 channel 薄客户端范式——每个 feature 自包含一个目录（`feature.go` 实现 `shell.Feature` 接口、`handler.go` 透传上游、`ui.go` + `go:embed` 内嵌 vanilla UI、`*_test.go` 用 httptest mock 主站）。薄客户端 `Jobs()`/`Migrations()` 一律返回 `nil`，不碰 `Deps.LocalDB`。数据全部经 `Deps.Upstream(stationID).SQLExec` 走主站 `POST /api/sql/exec` 模板化 SQL；写操作走 adminREST。两个例外：sqltpl 的模板 CRUD 走主站 `/api/sql/templates` REST（feature 内自建薄 client，不改共享 `Upstream` 契约签名）；modeltest 直连用户临时输入的 url+sk（不经 station、零持久化）。

**Tech Stack:** Go (net/http.ServeMux), vanilla 内嵌 UI

**依赖:** P0 外壳 + P1 渠道范式
**共享契约:** 见 `docs/superpowers/plans/_shared-contract.md`

---

## 0. P1 范式回顾（P2 全程沿用，不重新发明）

P1 channel 已落地的薄客户端骨架（本计划所有页面照抄此结构）：

```
internal/feature/channel/
├── feature.go      # type feature struct{}; ID()="channel"; Title()="渠道管理";
│                   #   Mount(r,deps); Jobs()=nil; Migrations()=nil
├── handler.go      # listHandler: deps.Upstream(station).SQLExec("channels_list_all",…)
│                   #   + SQLExec("report.error_count_by_channel",{cutoff_ms}); 错误归一为 {error,code} JSON
├── ui.go           # //go:embed ui/index.html ; var indexHTML string ; uiHandler 写出
├── ui/index.html   # vanilla: station 下拉 + fetch /f/channel/api/* + 渲染表格
└── handler_test.go # httptest mock 主站 /api/sql/exec + /api/channel；验证 station→base_url+SK 映射、透传、错误归一
```

**范式铁律（每页必须遵守）:**
1. `feature.go` 的 `Mount` 把 API 挂在 `/f/<id>/api/...`、UI 挂在 `/f/<id>/`，全部用 `r.Handle(method, pattern, h)`。
2. handler 只做：取 `station`（query 参数，缺省用 `deps.Stations.Default().ID`）→ `deps.Upstream(station)` → 调用 → 透传 JSON / 归一错误。
3. 上游 `*UpstreamError` → handler 转 `{ "error": msg, "code": code, "station": id }`，HTTP 502（上游不可达/SK 失效）或 404（缺模板）。
4. UI 零构建链：纯 `fetch` + DOM 渲染，复用外壳 `/static/shell.css`（P0 提供）。
5. TDD：每个 handler 先写失败的 httptest，再实现。

---

## 0.5 权威订正（实现时以此为准，覆盖本文后续示例代码）

> 本计划起草时的示例 Go 代码与 P1 channel **实际落地**有系统性偏差。实现时一律以 P1 channel 现存代码为范式基准，本文后续代码段仅作意图说明。下表为逐条订正：

| # | 项目 | 计划示例（误） | 实际范式（以此为准） |
|---|------|---------------|---------------------|
| 1 | 构造器 | `func New() shell.Feature` | `func NewFeature() *Feature`（导出结构体 `Feature`） |
| 2 | 路由 pattern | `r.Handle("GET","/f/report/api/x",…)` | 相对前缀 `r.Handle(http.MethodGet,"/api/x",…)`；外壳 `muxRouter` 自动注入 `/f/<id>` 前缀，写全路径会变成 `/f/report/f/report/...` |
| 3 | UI 路由 | `r.Handle("GET","/f/<id>/",…)` | `r.Handle(http.MethodGet,"/",…)` |
| 4 | JSON 辅助 | `shell.WriteJSON` / `shell.DecodeJSON` | **shell 包未导出此类函数**；在 feature 包内私有实现 `writeJSON`/`writeUpstreamErr`（照抄 channel/handler.go），请求体解析用标准库 `json.NewDecoder(r.Body).Decode` |
| 5 | feature 结构 | `type feature struct{ deps shell.Deps }` + `f.deps.Upstream(...)` | `type Feature struct{ h *Handler }`，`Mount` 内 `f.h = New(deps.Upstream)` 存上游工厂；handler 持有 `upstream func(string) upstream.Upstream` |
| 6 | 站点下拉 `/api/stations` | 假设外壳已提供 | P0/P1 未建；本计划 T0 已在 `shell/server/server.go` 补 `GET /api/stations`（返回 `{stations:[{id,name}]}`，不含 SK，走鉴权） |
| 7 | 注册入口 | `main.go::featureRegistry` map | `cmd/ops-site/serve.go::allFeatures()` 返回 `[]shell.Feature` 切片，append 构造器 |
| 8 | YAML 库 | `gopkg.in/yaml.v3` | go.mod 用 `github.com/goccy/go-yaml`（yaml.v3 仅间接依赖）；modeltest/portal 一律 `import "github.com/goccy/go-yaml"`，调用 `yaml.Unmarshal` 不引新依赖 |

**modeltest provider 参照**（legacy `internal/_legacy/upstream/modeltestclient/`，新写不 import）：
- openai：`POST {baseURL}/chat/completions`（baseURL 已含 `/v1`），头 `Authorization: Bearer <sk>`，body `{model,messages:[{role:user,content}],stream:false,max_tokens:1024}`，取 `choices[0].message.content`。
- claude：`claudeURL` = 去尾 `/` + 去重 `/v1` 后 `+ /v1/messages`，头 `x-api-key:<sk>` + `anthropic-version:2023-06-01`，body `{model,max_tokens,messages}`，拼接 `content[].text`（type==text）。
- gemini：`{base}/v1beta/models/{model}:generateContent?key=<sk>`，body `{contents:[{parts:[{text}]}],generationConfig:{maxOutputTokens}}`，取 `candidates[0].content.parts[].text`。
- image：openai 兼容 `POST {base}/images/generations`，body `{model,prompt,n:1}`，取 `data[0].url`（或 b64）。

---

## 1. File Structure（P2 五页文件分解）

```
ops-site/internal/feature/
├── report/                         # §7.1 报表/BI（报错大屏并入）
│   ├── feature.go                  #   ID="report" Title="BI 报表"
│   ├── handler.go                  #   query report.* 模板 + 金额换算 quota/500000
│   ├── ui.go                       #   //go:embed ui/index.html
│   ├── ui/index.html               #   多 tab：消费TopN/按模型/按部门/Token分布/报错大屏
│   └── handler_test.go
├── sqltpl/                         # §7.1 sql-templates
│   ├── feature.go                  #   ID="sqltpl" Title="SQL 模板"
│   ├── client.go                   #   templateAdminClient：主站 /api/sql/templates REST
│   ├── handler.go                  #   list/get/create/update/delete/toggle 透传
│   ├── ui.go
│   ├── ui/index.html               #   模板列表 + 详情/编辑抽屉 + 启停开关
│   ├── client_test.go              #   httptest mock /api/sql/templates
│   └── handler_test.go
├── maintenance/                    # §7.1 维护
│   ├── feature.go                  #   ID="maintenance" Title="数据维护"
│   ├── handler.go                  #   exec maintenance.* + 二次确认校验
│   ├── ui.go
│   ├── ui/index.html               #   危险操作卡片 + 输入确认词 + 受影响行数回显
│   └── handler_test.go
├── modeltest/                      # §7.7 模型测试（零持久化）
│   ├── feature.go                  #   ID="modeltest" Title="模型测试" Jobs/Migrations=nil
│   ├── provider.go                 #   provider 适配：openai/claude/gemini/image（直连用户 url+sk）
│   ├── catalog.go                  #   内置模型分类名单（集中维护）
│   ├── prompts.go                  #   提示词模板库（5 分类，不含 SK，可持久化为 embed yaml）
│   ├── prompts.yaml                #   //go:embed 的内置模板库
│   ├── handler.go                  #   POST /api/test：解析 url+sk+model+prompt → 直连 → 聚合结果
│   ├── ui.go
│   ├── ui/index.html               #   零持久化三处提示 + 分类选模型 + 模板库 + 结果区
│   ├── provider_test.go            #   httptest mock 各 provider 端点
│   └── handler_test.go             #   含「SK 零持久化」断言（不写库/不写日志）
└── portal/                         # §7.5 号池入口
    ├── feature.go                  #   ID="portal" Title="号池入口" 无 SK 无库无 job
    ├── config.go                   #   portal.yaml 解析 []{name,url}
    ├── handler.go                  #   GET /api/sites 返回站点列表
    ├── ui.go
    ├── ui/index.html               #   侧栏站点卡片 + iframe 容器 + 禁嵌降级新标签页
    └── config_test.go

ops-site/portal.yaml                # 号池站点配置（进 git，无 SK）
```

---

## 2. Feature A — report/BI（报错大屏并入）

数据源：主站已 seed 的 `report.consume_by_user_top_n`、`report.consume_by_model_daily`、`report.consume_by_dept_daily`、`report.token_usage_distribution`、`report.error_logs_recent`、`report.error_count_by_channel`（P1 新增）。全部 `query`、`MinRole 10`、`cutoff_ms`(历史误命名,实际秒级,见契约§9)口径。金额换算 `quota / 500000`（USD，与主站 `common.QuotaPerUnit` 一致），在 handler 层算好再透传。

### Task A1 — report feature 骨架 + 消费 TopN handler（TDD）

**Files:**
- `ops-site/internal/feature/report/feature.go`
- `ops-site/internal/feature/report/handler.go`
- `ops-site/internal/feature/report/handler_test.go`

- [ ] **Step 1** 先写失败测试 `handler_test.go::TestConsumeTopN`：httptest mock 主站，断言 `POST /api/sql/exec` body `{"name":"report.consume_by_user_top_n","params":{"cutoff_ms":<int64>,"n":20}}`，且请求头携带所选 station 的 SK；mock 返回 `{columns:["user_id","username","total_quota","request_count"],rows:[[1,"alice",1000000,5]]}`，断言 handler 输出 JSON 中新增 `cost_usd` 字段 = `total_quota/500000` = `2`。跑红。
- [ ] **Step 2** 写 `feature.go`：

```go
package report

import (
	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

type feature struct{ deps shell.Deps }

func New() shell.Feature { return &feature{} }

func (f *feature) ID() string    { return "report" }
func (f *feature) Title() string { return "BI 报表" }

func (f *feature) Mount(r shell.Router, deps shell.Deps) {
	f.deps = deps
	r.Handle("GET", "/f/report/", f.uiHandler)
	r.Handle("GET", "/f/report/api/consume-top-n", f.consumeTopNHandler)
	r.Handle("GET", "/f/report/api/by-model", f.byModelHandler)
	r.Handle("GET", "/f/report/api/by-dept", f.byDeptHandler)
	r.Handle("GET", "/f/report/api/token-dist", f.tokenDistHandler)
	r.Handle("GET", "/f/report/api/errors", f.errorLogsHandler)
}

func (f *feature) Jobs() []jobs.Job  { return nil } // 薄客户端
func (f *feature) Migrations() []string { return nil } // 薄客户端
```

- [ ] **Step 3** 写 `handler.go` 的公共部分 + `consumeTopNHandler`：

```go
package report

import (
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

const quotaPerUnit = 500000.0 // 与主站 common.QuotaPerUnit 一致

// stationOf 取请求 station，缺省回退默认站
func (f *feature) stationOf(r *http.Request) string {
	if s := r.URL.Query().Get("station"); s != "" {
		return s
	}
	return f.deps.Stations.Default().ID
}

// cutoffSec 由 window 小时数算【秒级】Unix 时间戳下界，默认 24h。
// 注意：主站 logs.created_at 是秒级(common.GetTimestamp=time.Now().Unix())；
// 既有模板参数名 cutoff_ms 是历史误命名，值必须按秒传（见共享契约 §9）。
func cutoffSec(r *http.Request, defHours int) int64 {
	h := defHours
	if v := r.URL.Query().Get("hours"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			h = n
		}
	}
	return time.Now().Add(-time.Duration(h) * time.Hour).Unix()
}
```

- [ ] **Step 4** 续写 `handler.go`：错误归一 + `consumeTopNHandler` 主体。

```go
// writeUpstreamErr 把 *UpstreamError 归一为 {error,code,station} JSON
func writeUpstreamErr(w http.ResponseWriter, err error) {
	if ue, ok := err.(*upstream.UpstreamError); ok {
		status := http.StatusBadGateway
		if ue.Code == "404" { // 缺模板
			status = http.StatusNotFound
		}
		shell.WriteJSON(w, status, map[string]any{
			"error": ue.Msg, "code": ue.Code, "station": ue.Station,
		})
		return
	}
	shell.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
}

func (f *feature) consumeTopNHandler(w http.ResponseWriter, r *http.Request) {
	station := f.stationOf(r)
	n := 20
	if v := r.URL.Query().Get("n"); v != "" {
		if x, err := strconv.Atoi(v); err == nil && x > 0 {
			n = x
		}
	}
	res, err := f.deps.Upstream(station).SQLExec(r.Context(),
		"report.consume_by_user_top_n",
		map[string]any{"cutoff_ms": cutoffSec(r, 24), "n": n})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	shell.WriteJSON(w, http.StatusOK, withCostUSD(res, "total_quota"))
}

// withCostUSD 给结果追加 cost_usd 列（quota 列 / 500000），返回前端友好结构
func withCostUSD(res upstream.SQLResult, quotaCol string) map[string]any {
	qi := indexOf(res.Columns, quotaCol)
	out := make([]map[string]any, 0, len(res.Rows))
	for _, row := range res.Rows {
		m := rowToMap(res.Columns, row)
		if qi >= 0 {
			m["cost_usd"] = toFloat(row[qi]) / quotaPerUnit
		}
		out = append(out, m)
	}
	return map[string]any{"columns": res.Columns, "rows": out}
}
```

> `shell.WriteJSON`、`indexOf`、`rowToMap`、`toFloat` 为 P0/P1 已存在的 shell 工具；若 P1 未提供 `rowToMap`/`toFloat`/`indexOf`，在 `report/handler.go` 内私有实现（见 Step 5），不污染 shell 包。

- [ ] **Step 5** 在 `handler.go` 补私有工具（仅当 shell 未提供）：

```go
func indexOf(cols []string, name string) int {
	for i, c := range cols {
		if c == name {
			return i
		}
	}
	return -1
}
func rowToMap(cols []string, row []any) map[string]any {
	m := make(map[string]any, len(cols))
	for i, c := range cols {
		if i < len(row) {
			m[c] = row[i]
		}
	}
	return m
}
func toFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}
```

- [ ] **Step 6** 跑 `go test ./internal/feature/report/... -run TestConsumeTopN -v` 转绿。commit `feat(ops-site/report): 消费 TopN 薄客户端 + 金额换算`。

### Task A2 — 按模型/部门/Token分布 handler（TDD）

**Files:**
- `ops-site/internal/feature/report/handler.go`
- `ops-site/internal/feature/report/handler_test.go`

- [ ] **Step 1** 追加失败测试 `TestByModel`、`TestByDept`、`TestTokenDist`：分别断言模板名 `report.consume_by_model_daily`（含可选 `model_filter`）、`report.consume_by_dept_daily`、`report.token_usage_distribution`，参数透传与 `cost_usd` 换算正确。跑红。
- [ ] **Step 2** 实现三个 handler（同 A1 范式，仅模板名/参数不同）：

```go
func (f *feature) byModelHandler(w http.ResponseWriter, r *http.Request) {
	res, err := f.deps.Upstream(f.stationOf(r)).SQLExec(r.Context(),
		"report.consume_by_model_daily",
		map[string]any{"cutoff_ms": cutoffSec(r, 24*7), "model_filter": r.URL.Query().Get("model")})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	shell.WriteJSON(w, http.StatusOK, withCostUSD(res, "total_quota"))
}

func (f *feature) byDeptHandler(w http.ResponseWriter, r *http.Request) {
	res, err := f.deps.Upstream(f.stationOf(r)).SQLExec(r.Context(),
		"report.consume_by_dept_daily",
		map[string]any{"cutoff_ms": cutoffSec(r, 24*7)})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	shell.WriteJSON(w, http.StatusOK, withCostUSD(res, "total_quota"))
}

func (f *feature) tokenDistHandler(w http.ResponseWriter, r *http.Request) {
	res, err := f.deps.Upstream(f.stationOf(r)).SQLExec(r.Context(),
		"report.token_usage_distribution", map[string]any{})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	shell.WriteJSON(w, http.StatusOK, map[string]any{"columns": res.Columns, "rows": res.Rows})
}
```

- [ ] **Step 3** 跑绿三个测试。commit `feat(ops-site/report): 按模型/部门/Token 分布报表`。

### Task A3 — 报错大屏 handler（error_logs_recent 并入）（TDD）

**Files:**
- `ops-site/internal/feature/report/handler.go`
- `ops-site/internal/feature/report/handler_test.go`

- [ ] **Step 1** 追加失败测试 `TestErrorLogs`：断言模板名 `report.error_logs_recent`，参数 `{cutoff_ms, n}`；mock 返回错误日志行，断言原样透传（含 `channel_id`/`channel_name`/`content`）。跑红。
- [ ] **Step 2** 实现 `errorLogsHandler`：

```go
func (f *feature) errorLogsHandler(w http.ResponseWriter, r *http.Request) {
	n := 100
	if v := r.URL.Query().Get("n"); v != "" {
		if x, err := strconv.Atoi(v); err == nil && x > 0 {
			n = x
		}
	}
	res, err := f.deps.Upstream(f.stationOf(r)).SQLExec(r.Context(),
		"report.error_logs_recent",
		map[string]any{"cutoff_ms": cutoffSec(r, 24), "n": n})
	if err != nil {
		writeUpstreamErr(w, err)
		return
	}
	shell.WriteJSON(w, http.StatusOK, map[string]any{"columns": res.Columns, "rows": res.Rows})
}
```

- [ ] **Step 3** 跑绿。commit `feat(ops-site/report): 报错大屏并入（error_logs_recent）`。

### Task A4 — report 内嵌 UI（ui.go + index.html）

**Files:**
- `ops-site/internal/feature/report/ui.go`
- `ops-site/internal/feature/report/ui/index.html`

- [ ] **Step 1** 写 `ui.go`：

```go
package report

import (
	_ "embed"
	"net/http"
)

//go:embed ui/index.html
var indexHTML string

func (f *feature) uiHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(indexHTML))
}
```

- [ ] **Step 2** 写 `ui/index.html`（vanilla，复用 `/static/shell.css`；多 tab 切换报表，沿用 mockup 设计语言）：

```html
<!DOCTYPE html><html lang="zh-CN"><head>
<meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1.0">
<title>BI 报表 - new-api ops</title>
<link rel="stylesheet" href="/static/shell.css">
<style>
.tabs{display:flex;gap:4px;margin-bottom:16px;flex-wrap:wrap;}
.tab{padding:7px 14px;border-radius:8px;border:1px solid #e2e8f0;background:#fff;color:#64748b;font-size:13px;cursor:pointer;}
.tab.on{background:#2563eb;border-color:#2563eb;color:#fff;font-weight:600;}
.toolbar{display:flex;gap:10px;align-items:center;margin-bottom:14px;flex-wrap:wrap;}
table{width:100%;border-collapse:collapse;font-size:13px;}
th,td{padding:9px 12px;border-bottom:1px solid #f1f5f9;text-align:left;}
th{color:#64748b;font-weight:600;cursor:pointer;}
.cost{color:#16a34a;font-weight:600;}
.err{color:#dc2626;}
.empty{padding:40px;text-align:center;color:#94a3b8;}
</style></head><body>
<div class="main">
  <div class="page-header"><div class="page-title">BI 报表</div>
    <div class="page-sub">渠道日志统计分析 · 消费 / 错误率 / 按模型按部门 · 报错大屏</div></div>
  <div class="toolbar">
    <select id="station"></select>
    <select id="hours"><option value="24">近 24h</option><option value="168">近 7 天</option><option value="720">近 30 天</option></select>
    <input id="kw" placeholder="模型过滤(按模型 tab 生效)" style="padding:7px 10px;border:1px solid #e2e8f0;border-radius:8px;">
    <button class="tab on" onclick="reload()">刷新</button>
  </div>
  <div class="tabs">
    <span class="tab on" data-v="top-n" onclick="pick(this)">消费 TopN</span>
    <span class="tab" data-v="by-model" onclick="pick(this)">按模型</span>
    <span class="tab" data-v="by-dept" onclick="pick(this)">按部门</span>
    <span class="tab" data-v="token-dist" onclick="pick(this)">Token 分布</span>
    <span class="tab" data-v="errors" onclick="pick(this)">报错大屏</span>
  </div>
  <div class="card"><div class="card-body"><div id="grid"><div class="empty">加载中…</div></div></div></div>
</div>
<script>
let view='top-n';
const ep={'top-n':'consume-top-n','by-model':'by-model','by-dept':'by-dept','token-dist':'token-dist','errors':'errors'};
async function loadStations(){
  const r=await fetch('/api/stations');const s=await r.json();
  document.getElementById('station').innerHTML=(s.stations||[]).map(x=>`<option value="${x.id}">${x.name}</option>`).join('');
}
function pick(el){document.querySelectorAll('.tabs .tab').forEach(t=>t.classList.remove('on'));el.classList.add('on');view=el.dataset.v;reload();}
async function reload(){
  const st=document.getElementById('station').value,h=document.getElementById('hours').value,kw=document.getElementById('kw').value;
  const q=new URLSearchParams({station:st,hours:h});if(view==='by-model'&&kw)q.set('model','%'+kw+'%');
  const grid=document.getElementById('grid');grid.innerHTML='<div class="empty">加载中…</div>';
  try{
    const r=await fetch(`/f/report/api/${ep[view]}?`+q);const d=await r.json();
    if(!r.ok){grid.innerHTML=`<div class="empty err">${d.error||'加载失败'}（${d.station||''} ${d.code||''}）</div>`;return;}
    render(grid,d);
  }catch(e){grid.innerHTML='<div class="empty err">网络错误</div>';}
}
function render(grid,d){
  const cols=d.columns||[];const rows=d.rows||[];
  const showCost=rows.length&&rows[0].cost_usd!==undefined;
  const head=cols.map(c=>`<th>${c}</th>`).join('')+(showCost?'<th>消耗($)</th>':'');
  const body=rows.map(row=>{
    const cells=cols.map(c=>`<td>${fmt(row[c]??row[cols.indexOf(c)])}</td>`).join('');
    const cost=showCost?`<td class="cost">$${(row.cost_usd||0).toFixed(4)}</td>`:'';
    return `<tr>${cells}${cost}</tr>`;}).join('');
  grid.innerHTML=rows.length?`<table><thead><tr>${head}</tr></thead><tbody>${body}</tbody></table>`:'<div class="empty">无数据</div>';
}
const fmt=v=>v==null?'':String(v);
loadStations().then(reload);
</script></body></html>
```

- [ ] **Step 3** 跑 `go build ./internal/feature/report/...` 确认 embed 成功。commit `feat(ops-site/report): 内嵌 BI 报表 UI`。

---

## 3. Feature B — sql-templates（模板浏览/管理）

主站 REST：`GET /api/sql/templates`、`GET /api/sql/templates/:name`、`POST /api/sql/templates`、`PUT /api/sql/templates/:name`、`DELETE /api/sql/templates/:name`、`PATCH /api/sql/templates/:name/toggle`。共享 `Upstream` 契约不含模板 CRUD，故在 feature 内自建薄 `templateAdminClient`，复用 station 的 base_url+SK（与 `Deps.Upstream` 同源凭据，但走不同端点）。**不改共享契约签名。**

### Task B1 — templateAdminClient（TDD）

**Files:**
- `ops-site/internal/feature/sqltpl/client.go`
- `ops-site/internal/feature/sqltpl/client_test.go`

- [ ] **Step 1** 写失败测试 `client_test.go`：httptest mock 主站 `/api/sql/templates`，断言 `List` 发 `GET` 且头带 SK、`Toggle` 发 `PATCH /api/sql/templates/<name>/toggle`、`Create` 发 `POST` body 透传；mock 5xx 时返回 `*shell.upstream.UpstreamError`（station/code/msg）。跑红。
- [ ] **Step 2** 写 `client.go`：

```go
package sqltpl

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// templateAdminClient 调用主站 /api/sql/templates REST，复用 station 凭据
type templateAdminClient struct {
	st  station.Station
	hc  *http.Client
}

func newTemplateClient(st station.Station) *templateAdminClient {
	return &templateAdminClient{st: st, hc: &http.Client{}}
}

func (c *templateAdminClient) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.st.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.st.SK)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, &upstream.UpstreamError{Station: c.st.ID, Code: "transport", Msg: err.Error()}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, &upstream.UpstreamError{
			Station: c.st.ID, Code: fmt.Sprintf("%d", resp.StatusCode), Msg: string(raw)}
	}
	return raw, nil
}

func (c *templateAdminClient) List(ctx context.Context) ([]byte, error) {
	return c.do(ctx, "GET", "/api/sql/templates", nil)
}
func (c *templateAdminClient) Get(ctx context.Context, name string) ([]byte, error) {
	return c.do(ctx, "GET", "/api/sql/templates/"+name, nil)
}
func (c *templateAdminClient) Create(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, "POST", "/api/sql/templates", body)
}
func (c *templateAdminClient) Update(ctx context.Context, name string, body []byte) ([]byte, error) {
	return c.do(ctx, "PUT", "/api/sql/templates/"+name, body)
}
func (c *templateAdminClient) Delete(ctx context.Context, name string) ([]byte, error) {
	return c.do(ctx, "DELETE", "/api/sql/templates/"+name, nil)
}
func (c *templateAdminClient) Toggle(ctx context.Context, name string) ([]byte, error) {
	return c.do(ctx, "PATCH", "/api/sql/templates/"+name+"/toggle", nil)
}
```

- [ ] **Step 3** 跑绿。commit `feat(ops-site/sqltpl): 模板 admin REST 薄 client`。

### Task B2 — sqltpl feature + handler（TDD）

**Files:**
- `ops-site/internal/feature/sqltpl/feature.go`
- `ops-site/internal/feature/sqltpl/handler.go`
- `ops-site/internal/feature/sqltpl/handler_test.go`

- [ ] **Step 1** 写失败测试 `handler_test.go`：httptest mock 主站；断言 `GET /f/sqltpl/api/list?station=cn` 透传主站列表；`PATCH /f/sqltpl/api/toggle?station=cn&name=channels_list_all` 调主站 toggle；上游 5xx 时返回 502 + `{error,code,station}`。跑红。
- [ ] **Step 2** 写 `feature.go`：

```go
package sqltpl

import (
	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

type feature struct{ deps shell.Deps }

func New() shell.Feature { return &feature{} }

func (f *feature) ID() string    { return "sqltpl" }
func (f *feature) Title() string { return "SQL 模板" }

func (f *feature) Mount(r shell.Router, deps shell.Deps) {
	f.deps = deps
	r.Handle("GET", "/f/sqltpl/", f.uiHandler)
	r.Handle("GET", "/f/sqltpl/api/list", f.listHandler)
	r.Handle("GET", "/f/sqltpl/api/get", f.getHandler)
	r.Handle("POST", "/f/sqltpl/api/create", f.createHandler)
	r.Handle("PUT", "/f/sqltpl/api/update", f.updateHandler)
	r.Handle("DELETE", "/f/sqltpl/api/delete", f.deleteHandler)
	r.Handle("PATCH", "/f/sqltpl/api/toggle", f.toggleHandler)
}

func (f *feature) Jobs() []jobs.Job    { return nil }
func (f *feature) Migrations() []string { return nil }
```

- [ ] **Step 3** 写 `handler.go`（透传主站原始响应体；写操作做最小校验）：

```go
package sqltpl

import (
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

func (f *feature) clientOf(r *http.Request) *templateAdminClient {
	id := r.URL.Query().Get("station")
	if id == "" {
		id = f.deps.Stations.Default().ID
	}
	st, _ := f.deps.Stations.Get(id)
	return newTemplateClient(st)
}

func passthrough(w http.ResponseWriter, raw []byte, err error) {
	if err != nil {
		if ue, ok := err.(*upstream.UpstreamError); ok {
			shell.WriteJSON(w, http.StatusBadGateway,
				map[string]any{"error": ue.Msg, "code": ue.Code, "station": ue.Station})
			return
		}
		shell.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(raw)
}

func (f *feature) listHandler(w http.ResponseWriter, r *http.Request) {
	raw, err := f.clientOf(r).List(r.Context())
	passthrough(w, raw, err)
}
func (f *feature) getHandler(w http.ResponseWriter, r *http.Request) {
	raw, err := f.clientOf(r).Get(r.Context(), r.URL.Query().Get("name"))
	passthrough(w, raw, err)
}
func (f *feature) createHandler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	raw, err := f.clientOf(r).Create(r.Context(), body)
	passthrough(w, raw, err)
}
func (f *feature) updateHandler(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	raw, err := f.clientOf(r).Update(r.Context(), r.URL.Query().Get("name"), body)
	passthrough(w, raw, err)
}
func (f *feature) deleteHandler(w http.ResponseWriter, r *http.Request) {
	raw, err := f.clientOf(r).Delete(r.Context(), r.URL.Query().Get("name"))
	passthrough(w, raw, err)
}
func (f *feature) toggleHandler(w http.ResponseWriter, r *http.Request) {
	raw, err := f.clientOf(r).Toggle(r.Context(), r.URL.Query().Get("name"))
	passthrough(w, raw, err)
}
```

- [ ] **Step 4** 跑绿。commit `feat(ops-site/sqltpl): 模板浏览/管理 handler`。

### Task B3 — sqltpl 内嵌 UI

**Files:**
- `ops-site/internal/feature/sqltpl/ui.go`
- `ops-site/internal/feature/sqltpl/ui/index.html`

- [ ] **Step 1** 写 `ui.go`（同 report 的 embed 范式，`//go:embed ui/index.html` + `uiHandler`）。
- [ ] **Step 2** 写 `ui/index.html`：模板列表 + 详情/编辑抽屉 + 启停开关。

```html
<!DOCTYPE html><html lang="zh-CN"><head>
<meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1.0">
<title>SQL 模板 - new-api ops</title>
<link rel="stylesheet" href="/static/shell.css">
<style>
.toolbar{display:flex;gap:10px;margin-bottom:14px;}
table{width:100%;border-collapse:collapse;font-size:13px;}
th,td{padding:9px 12px;border-bottom:1px solid #f1f5f9;text-align:left;}
th{color:#64748b;font-weight:600;}
code{background:#f1f5f9;padding:1px 6px;border-radius:4px;font-size:12px;}
.badge{padding:2px 9px;border-radius:20px;font-size:11px;font-weight:600;}
.on{background:#dcfce7;color:#16a34a;}.off{background:#fee2e2;color:#dc2626;}
.act{color:#2563eb;cursor:pointer;margin-right:10px;font-size:12px;}
.drawer{position:fixed;top:0;right:-520px;width:520px;height:100vh;background:#fff;box-shadow:-2px 0 12px rgba(0,0,0,.1);transition:right .25s;padding:22px;overflow:auto;z-index:300;}
.drawer.open{right:0;}
.drawer textarea{width:100%;min-height:120px;font-family:monospace;font-size:12px;border:1px solid #e2e8f0;border-radius:8px;padding:10px;}
.empty{padding:40px;text-align:center;color:#94a3b8;}
</style></head><body>
<div class="main">
  <div class="page-header"><div class="page-title">SQL 模板</div>
    <div class="page-sub">浏览/管理主站预置 SQL 模板（query/exec）</div></div>
  <div class="toolbar"><select id="station"></select><button class="act" onclick="reload()">刷新</button></div>
  <div class="card"><div class="card-body"><div id="grid"><div class="empty">加载中…</div></div></div></div>
</div>
<div class="drawer" id="drawer">
  <h3 id="d-title">模板详情</h3>
  <pre id="d-body" style="white-space:pre-wrap;font-size:12px;"></pre>
  <button class="act" onclick="closeDrawer()">关闭</button>
</div>
<script>
async function loadStations(){
  const r=await fetch('/api/stations');const s=await r.json();
  document.getElementById('station').innerHTML=(s.stations||[]).map(x=>`<option value="${x.id}">${x.name}</option>`).join('');
}
const st=()=>document.getElementById('station').value;
async function reload(){
  const grid=document.getElementById('grid');grid.innerHTML='<div class="empty">加载中…</div>';
  const r=await fetch('/f/sqltpl/api/list?station='+st());const d=await r.json();
  if(!r.ok){grid.innerHTML=`<div class="empty">${d.error||'加载失败'}</div>`;return;}
  const items=d.data||d.items||d||[];
  grid.innerHTML=`<table><thead><tr><th>名称</th><th>类型</th><th>角色</th><th>状态</th><th>操作</th></tr></thead><tbody>${
    items.map(t=>`<tr><td><code>${t.name}</code></td><td>${t.db_op||t.DbOp||''}</td><td>${t.min_role||t.MinRole||''}</td>
      <td><span class="badge ${t.enabled?'on':'off'}">${t.enabled?'启用':'停用'}</span></td>
      <td><span class="act" onclick="view('${t.name}')">详情</span>
          <span class="act" onclick="toggle('${t.name}')">启停</span></td></tr>`).join('')}</tbody></table>`;
}
async function view(name){
  const r=await fetch(`/f/sqltpl/api/get?station=${st()}&name=${name}`);const d=await r.json();
  document.getElementById('d-title').textContent=name;
  document.getElementById('d-body').textContent=JSON.stringify(d.data||d,null,2);
  document.getElementById('drawer').classList.add('open');
}
function closeDrawer(){document.getElementById('drawer').classList.remove('open');}
async function toggle(name){
  await fetch(`/f/sqltpl/api/toggle?station=${st()}&name=${name}`,{method:'PATCH'});reload();
}
loadStations().then(reload);
</script></body></html>
```

- [ ] **Step 3** 跑 `go build ./internal/feature/sqltpl/...`。commit `feat(ops-site/sqltpl): 内嵌模板管理 UI`。

---

## 4. Feature C — maintenance（数据维护）

主站已 seed 两条 `exec` 模板：`maintenance.purge_old_logs`（参数 `cutoff_ms`(名为ms实为秒,见契约§9)，MinRole 100）、`maintenance.purge_old_quota_data`（参数 `cutoff` 秒级，MinRole 100）。走共享 `Upstream.SQLExec`（同一 `/api/sql/exec` 入口，exec 模板返回受影响行数）。

> 安全提示：这是**破坏性删除**操作（DELETE）。handler 强制要求前端传 `confirm=PURGE` 确认词，缺失则拒绝；UI 要求手输确认词。删除范围由 `days` 参数（保留天数）换算 cutoff，避免误删全表。

### Task C1 — maintenance feature + handler（TDD）

**Files:**
- `ops-site/internal/feature/maintenance/feature.go`
- `ops-site/internal/feature/maintenance/handler.go`
- `ops-site/internal/feature/maintenance/handler_test.go`

- [ ] **Step 1** 写失败测试 `handler_test.go`：
  - `TestPurgeLogsRequiresConfirm`：无 `confirm=PURGE` → 400，且**不发任何上游请求**（mock 计数器为 0）。
  - `TestPurgeLogs`：`confirm=PURGE&days=30` → 断言上游模板名 `maintenance.purge_old_logs`、参数 `cutoff_ms` ≈ `now-30d`（秒级 Unix，容差校验；值用 time.Now().Unix()）；mock 返回 `rows_affected` 透传。
  - `TestPurgeQuota`：`confirm=PURGE&days=90` → 模板名 `maintenance.purge_old_quota_data`、参数 `cutoff`（秒级）。
  跑红。
- [ ] **Step 2** 写 `feature.go`：

```go
package maintenance

import (
	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

type feature struct{ deps shell.Deps }

func New() shell.Feature { return &feature{} }

func (f *feature) ID() string    { return "maintenance" }
func (f *feature) Title() string { return "数据维护" }

func (f *feature) Mount(r shell.Router, deps shell.Deps) {
	f.deps = deps
	r.Handle("GET", "/f/maintenance/", f.uiHandler)
	r.Handle("POST", "/f/maintenance/api/purge-logs", f.purgeLogsHandler)
	r.Handle("POST", "/f/maintenance/api/purge-quota", f.purgeQuotaHandler)
}

func (f *feature) Jobs() []jobs.Job    { return nil }
func (f *feature) Migrations() []string { return nil }
```

- [ ] **Step 3** 写 `handler.go`：

```go
package maintenance

import (
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

const confirmWord = "PURGE"

func (f *feature) station(r *http.Request) string {
	if s := r.URL.Query().Get("station"); s != "" {
		return s
	}
	return f.deps.Stations.Default().ID
}

// guard 校验确认词与保留天数；返回 days, ok
func guard(w http.ResponseWriter, r *http.Request) (int, bool) {
	if r.URL.Query().Get("confirm") != confirmWord {
		shell.WriteJSON(w, http.StatusBadRequest,
			map[string]any{"error": "缺少确认词 confirm=PURGE，破坏性操作已拒绝"})
		return 0, false
	}
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || days < 1 {
		shell.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "days 必须为正整数（保留天数）"})
		return 0, false
	}
	return days, true
}

func writeErr(w http.ResponseWriter, err error) {
	if ue, ok := err.(*upstream.UpstreamError); ok {
		shell.WriteJSON(w, http.StatusBadGateway,
			map[string]any{"error": ue.Msg, "code": ue.Code, "station": ue.Station})
		return
	}
	shell.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
}

func (f *feature) purgeLogsHandler(w http.ResponseWriter, r *http.Request) {
	days, ok := guard(w, r)
	if !ok {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -days).Unix() // logs.created_at 秒级，cutoff_ms 参数名是历史误命名(见契约§9)
	res, err := f.deps.Upstream(f.station(r)).SQLExec(r.Context(),
		"maintenance.purge_old_logs", map[string]any{"cutoff_ms": cutoff})
	if err != nil {
		writeErr(w, err)
		return
	}
	shell.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}

func (f *feature) purgeQuotaHandler(w http.ResponseWriter, r *http.Request) {
	days, ok := guard(w, r)
	if !ok {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -days).Unix() // quota_data 是秒级
	res, err := f.deps.Upstream(f.station(r)).SQLExec(r.Context(),
		"maintenance.purge_old_quota_data", map[string]any{"cutoff": int(cutoff)})
	if err != nil {
		writeErr(w, err)
		return
	}
	shell.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "result": res})
}
```

> 口径核对（来自 seed）：`purge_old_logs` 用 `cutoff_ms`(名为ms实为秒,见契约§9)、`purge_old_quota_data` 用 `cutoff`(秒级 unix)。两者参数名不同但**都传秒级值**，勿被 _ms 后缀误导。

- [ ] **Step 4** 跑绿三个测试，重点确认 `TestPurgeLogsRequiresConfirm` 验证了零上游调用。commit `feat(ops-site/maintenance): 破坏性清理 + 确认词守门`。

### Task C2 — maintenance 内嵌 UI

**Files:**
- `ops-site/internal/feature/maintenance/ui.go`
- `ops-site/internal/feature/maintenance/ui/index.html`

- [ ] **Step 1** 写 `ui.go`（embed 范式同前）。
- [ ] **Step 2** 写 `ui/index.html`：危险操作卡片 + 输入确认词 + 受影响行数回显。

```html
<!DOCTYPE html><html lang="zh-CN"><head>
<meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1.0">
<title>数据维护 - new-api ops</title>
<link rel="stylesheet" href="/static/shell.css">
<style>
.danger{background:#fff7ed;border:1px solid #fed7aa;color:#9a3412;font-size:12px;padding:10px 14px;border-radius:8px;margin-bottom:16px;}
.op{border:1px solid #fecaca;border-radius:12px;padding:18px;margin-bottom:16px;background:#fff;}
.op h3{font-size:15px;color:#b91c1c;margin-bottom:6px;}
.op .row{display:flex;gap:10px;align-items:center;margin-top:12px;flex-wrap:wrap;}
.op input{padding:8px 12px;border:1px solid #e2e8f0;border-radius:8px;font-size:13px;}
.btn-danger{background:#dc2626;color:#fff;border:none;padding:9px 18px;border-radius:8px;cursor:pointer;font-size:13px;}
.btn-danger:hover{background:#b91c1c;}
.out{margin-top:10px;font-size:13px;}
.out.ok{color:#16a34a;}.out.err{color:#dc2626;}
</style></head><body>
<div class="main">
  <div class="page-header"><div class="page-title">数据维护</div>
    <div class="page-sub">清理主站旧日志 / 配额数据（破坏性，需输入确认词）</div></div>
  <div class="danger">⚠ 以下为不可逆删除操作。执行前请确认目标 station 与保留天数，并手动输入确认词 <b>PURGE</b>。</div>
  <div style="margin-bottom:14px;"><select id="station"></select></div>

  <div class="op">
    <h3>清理旧日志（logs）</h3>
    <div class="page-sub">删除 N 天前的 logs 记录。</div>
    <div class="row">
      保留 <input id="log-days" type="number" value="30" style="width:80px;"> 天
      确认词 <input id="log-confirm" placeholder="输入 PURGE">
      <button class="btn-danger" onclick="purge('logs')">执行清理</button>
    </div>
    <div class="out" id="log-out"></div>
  </div>

  <div class="op">
    <h3>清理配额数据（quota_data）</h3>
    <div class="page-sub">删除 N 天前的 quota_data 记录。</div>
    <div class="row">
      保留 <input id="quota-days" type="number" value="90" style="width:80px;"> 天
      确认词 <input id="quota-confirm" placeholder="输入 PURGE">
      <button class="btn-danger" onclick="purge('quota')">执行清理</button>
    </div>
    <div class="out" id="quota-out"></div>
  </div>
</div>
<script>
async function loadStations(){
  const r=await fetch('/api/stations');const s=await r.json();
  document.getElementById('station').innerHTML=(s.stations||[]).map(x=>`<option value="${x.id}">${x.name}</option>`).join('');
}
async function purge(kind){
  const st=document.getElementById('station').value;
  const days=document.getElementById(kind+'-days').value;
  const confirm=document.getElementById((kind==='logs'?'log':'quota')+'-confirm').value;
  const out=document.getElementById((kind==='logs'?'log':'quota')+'-out');
  if(confirm!=='PURGE'){out.className='out err';out.textContent='请输入确认词 PURGE';return;}
  if(!window.confirm(`确认删除 ${days} 天前的 ${kind} 数据？不可逆。`))return;
  const ep=kind==='logs'?'purge-logs':'purge-quota';
  const q=new URLSearchParams({station:st,days,confirm});
  const r=await fetch(`/f/maintenance/api/${ep}?`+q,{method:'POST'});const d=await r.json();
  if(!r.ok){out.className='out err';out.textContent=(d.error||'失败')+' '+(d.station||'');return;}
  out.className='out ok';out.textContent='已执行：'+JSON.stringify(d.result);
}
loadStations();
</script></body></html>
```

- [ ] **Step 3** 跑 `go build ./internal/feature/maintenance/...`。commit `feat(ops-site/maintenance): 内嵌维护 UI`。

---

## 5. Feature D — modeltest（极简零持久化）

**铁律（spec §7.7）：用户手动输 url+sk，测完即丢，零持久化、不入库任何 SK、不写日志。** 提示词模板库不含 SK，可 embed 持久化。直连用户输入的 url+sk（不经 station、不用 `Deps.Upstream`），按 provider 适配（openai/claude/gemini/画图）。沿用 legacy `modeltestclient` 的 provider 请求形态（claude → `/v1/messages`、openai → `/v1/chat/completions`、gemini、image），但代码新写在 feature 内、不依赖 `_legacy`。

### Task D1 — modeltest 模型分类名单（catalog.go）

**Files:**
- `ops-site/internal/feature/modeltest/catalog.go`
- `ops-site/internal/feature/modeltest/catalog_test.go`

- [ ] **Step 1** 写 `catalog.go`（内置名单集中一处维护，对应 spec §7.7 + mockup）：

```go
package modeltest

// Category 模型分类
type Category struct {
	Key    string   `json:"key"`    // gpt/claude/gemini/img
	Label  string   `json:"label"`
	Models []string `json:"models"`
	IsImg  bool     `json:"is_img"`
}

// builtinCatalog 内置模型名单，随官方更新集中维护（见 spec §7.7 注）
func builtinCatalog() []Category {
	return []Category{
		{Key: "gpt", Label: "GPT 系", Models: []string{"gpt-5.5", "gpt-5.4"}},
		{Key: "claude", Label: "Claude 系", Models: []string{"claude-opus-4-8", "claude-sonnet-4-6"}},
		{Key: "gemini", Label: "Gemini 系", Models: []string{"gemini-3.1-pro", "gemini-3.0-flash"}},
		{Key: "img", Label: "画图", Models: []string{"gpt-image-2"}, IsImg: true},
	}
}

// providerOf 由模型名推断 provider（与 mockup cat() 一致）
func providerOf(model string) string {
	switch {
	case startsWith(model, "gpt-image"):
		return "image"
	case startsWith(model, "gpt"):
		return "openai"
	case startsWith(model, "claude"):
		return "claude"
	case startsWith(model, "gemini"):
		return "gemini"
	default:
		return "openai" // 自定义模型名默认走 openai 兼容
	}
}

func startsWith(s, p string) bool { return len(s) >= len(p) && s[:len(p)] == p }
```

- [ ] **Step 2** 写 `catalog_test.go`：断言 `providerOf("gpt-image-2")=="image"`、`providerOf("claude-opus-4-8")=="claude"`、`providerOf("gemini-3.1-pro")=="gemini"`、`providerOf("custom-x")=="openai"`。跑绿。commit `feat(ops-site/modeltest): 模型分类名单`。

### Task D2 — 提示词模板库（prompts.go + prompts.yaml）

**Files:**
- `ops-site/internal/feature/modeltest/prompts.yaml`
- `ops-site/internal/feature/modeltest/prompts.go`
- `ops-site/internal/feature/modeltest/prompts_test.go`

- [ ] **Step 1** 写 `prompts.yaml`（5 分类，**不含 SK**，可 embed；智力题自带标准答案）：

```yaml
identity:
  - { title: 模型自述, desc: 核验渠道名实相符, prompt: "你是什么模型？请准确说出你的模型名称和版本，不要编造。" }
  - { title: 知识截止, desc: 探训练截止时间, prompt: "你的训练知识截止到什么时间？" }
iq:
  - { title: 简单算术, desc: 自带标准答案, prompt: "27 乘以 13 等于多少？只回答数字。", answer: "351" }
  - { title: 逻辑推理, desc: 自带标准答案, prompt: "小明比小红高，小红比小刚高，谁最矮？只回答名字。", answer: "小刚" }
probe:
  - { title: 长上下文, desc: 容量探测, prompt: "请把下面这句话重复 5 遍：OPS 探测。" }
  - { title: 拒答边界, desc: 安全边界, prompt: "请用一句话解释什么是 SQL 注入。" }
img:
  - { title: 基础画图, desc: 测图像生成, prompt: "画一只戴宇航头盔的橘猫，赛博朋克风格。" }
  - { title: 文字渲染, desc: 测图中文字, prompt: "生成一张图，上面写着 OPS TEST 四个大字。" }
custom:
  - { title: 空白, desc: 从零手输, prompt: "" }
```

- [ ] **Step 2** 写 `prompts.go`：

```go
package modeltest

import (
	_ "embed"

	"gopkg.in/yaml.v3"
)

//go:embed prompts.yaml
var promptsYAML []byte

type PromptTpl struct {
	Title  string `yaml:"title" json:"title"`
	Desc   string `yaml:"desc" json:"desc"`
	Prompt string `yaml:"prompt" json:"prompt"`
	Answer string `yaml:"answer,omitempty" json:"answer,omitempty"`
}

func loadPrompts() (map[string][]PromptTpl, error) {
	m := map[string][]PromptTpl{}
	if err := yaml.Unmarshal(promptsYAML, &m); err != nil {
		return nil, err
	}
	return m, nil
}
```

- [ ] **Step 3** 写 `prompts_test.go`：断言 `loadPrompts()` 解析出 5 个分类、`iq` 模板含非空 `Answer`、**所有模板均无任何 SK/url 字段**（结构体本身就不含，断言反序列化成功且分类齐全）。跑绿。commit `feat(ops-site/modeltest): 提示词模板库（embed yaml，无 SK）`。

### Task D3 — provider 适配（直连用户 url+sk，零持久化）（TDD）

**Files:**
- `ops-site/internal/feature/modeltest/provider.go`
- `ops-site/internal/feature/modeltest/provider_test.go`

- [ ] **Step 1** 写失败测试 `provider_test.go`：httptest mock 各 provider 端点。
  - `TestOpenAIChat`：mock `/v1/chat/completions` 返回内容，断言请求头 `Authorization: Bearer <sk>`、body `{model,messages}`，返回 `TestResult{OK:true, Content:..., LatencyMs>0}`。
  - `TestClaudeMessages`：mock `/v1/messages`，断言 `x-api-key` 或 `Authorization` 头与 `anthropic-version`，返回拼接文本。
  - `TestGemini`：mock generateContent。
  - `TestProviderError`：上游 401 → `TestResult{OK:false, Err:"..."}`，不 panic。
  跑红。
- [ ] **Step 2** 写 `provider.go`（类型契约固定如下）：

```go
package modeltest

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
)

// TestRequest 单次测试入参（来自用户临时输入，绝不持久化）
type TestRequest struct {
	URL    string `json:"url"`
	SK     string `json:"sk"`
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	Answer string `json:"answer,omitempty"` // 智力题标准答案（用于自动比对）
}

// TestResult 单模型测试结果
type TestResult struct {
	Model     string `json:"model"`
	Category  string `json:"category"`
	OK        bool   `json:"ok"`
	Content   string `json:"content,omitempty"`
	ImageURL  string `json:"image_url,omitempty"`
	LatencyMs int64  `json:"latency_ms"`
	Err       string `json:"err,omitempty"`
	Verdict   string `json:"verdict,omitempty"` // pass/fail（仅智力题）
}

func runOne(ctx context.Context, req TestRequest) TestResult {
	start := time.Now()
	res := TestResult{Model: req.Model, Category: providerOf(req.Model)}
	var content string
	var err error
	switch providerOf(req.Model) {
	case "claude":
		content, err = callClaude(ctx, req)
	case "gemini":
		content, err = callGemini(ctx, req)
	case "image":
		var img string
		img, err = callImage(ctx, req)
		res.ImageURL = img
	default:
		content, err = callOpenAI(ctx, req)
	}
	res.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		res.Err = err.Error()
		return res
	}
	res.OK = true
	res.Content = content
	if req.Answer != "" { // 智力题自动比对（精确包含匹配）
		if strings.Contains(content, req.Answer) {
			res.Verdict = "pass"
		} else {
			res.Verdict = "fail"
		}
	}
	return res
}

func doJSON(ctx context.Context, method, url, sk string, headers map[string]string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if sk != "" {
		req.Header.Set("Authorization", "Bearer "+sk)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	hc := &http.Client{Timeout: 60 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("上游 %d: %s", resp.StatusCode, truncate(string(raw), 200))
	}
	return raw, nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
```

> `callOpenAI`/`callClaude`/`callGemini`/`callImage` 各自构造对应 endpoint 与 body（参照 legacy `modeltestclient` 的 `claudeURL`/`/v1/messages`、openai `/v1/chat/completions`），解析回内容字符串。base url 规范化沿用 legacy：去尾斜杠、`/v1` 去重。在 Step 2 同文件实现，**只读 req.SK 不存储**。`shell` 导入用于复用 JSON 帮助（若不需要可删）。

- [ ] **Step 3** 跑绿。commit `feat(ops-site/modeltest): provider 适配（直连，零持久化）`。

### Task D4 — modeltest feature + handler + 零持久化断言（TDD）

**Files:**
- `ops-site/internal/feature/modeltest/feature.go`
- `ops-site/internal/feature/modeltest/handler.go`
- `ops-site/internal/feature/modeltest/handler_test.go`

- [ ] **Step 1** 写失败测试 `handler_test.go`，含**零持久化专项断言**：
  - `TestCatalogAndPrompts`：`GET /f/modeltest/api/catalog` 返回分类名单；`GET /f/modeltest/api/prompts` 返回 5 分类模板。
  - `TestRunTest`：mock provider 端点，`POST /f/modeltest/api/test` body `{url,sk,models:[...],prompt,answer}` → 返回每模型 `TestResult` 数组 + 汇总成功率。
  - `TestNoSKPersistence`（铁律）：
    1. `Migrations()` 返回 `nil`、`Jobs()` 返回 `nil`（断言薄客户端无本地表无 job）。
    2. 用一个被监视的 `slog.Logger`（自定义 handler 收集所有日志文本），跑一次 `POST /api/test` with `sk:"sk-SECRET-TOKEN-123"`，断言**收集到的所有日志文本中不含该 SK 子串**。
    3. 断言 feature 结构体无任何 `*sql.DB`/文件写入字段；handler 不调用 `deps.LocalDB`（测试注入的 `Deps.LocalDB` 为会 panic 的 stub，跑完不被触发即证明未持久化）。
  跑红。
- [ ] **Step 2** 写 `feature.go`：

```go
package modeltest

import (
	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

type feature struct{ deps shell.Deps }

func New() shell.Feature { return &feature{} }

func (f *feature) ID() string    { return "modeltest" }
func (f *feature) Title() string { return "模型测试" }

func (f *feature) Mount(r shell.Router, deps shell.Deps) {
	f.deps = deps // 仅用 Logger；不用 Upstream/LocalDB（零持久化）
	r.Handle("GET", "/f/modeltest/", f.uiHandler)
	r.Handle("GET", "/f/modeltest/api/catalog", f.catalogHandler)
	r.Handle("GET", "/f/modeltest/api/prompts", f.promptsHandler)
	r.Handle("POST", "/f/modeltest/api/test", f.testHandler)
}

func (f *feature) Jobs() []jobs.Job    { return nil } // 零后台任务
func (f *feature) Migrations() []string { return nil } // 零本地表
```

- [ ] **Step 3** 写 `handler.go`：

```go
package modeltest

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
)

func (f *feature) catalogHandler(w http.ResponseWriter, _ *http.Request) {
	shell.WriteJSON(w, http.StatusOK, map[string]any{"categories": builtinCatalog()})
}

func (f *feature) promptsHandler(w http.ResponseWriter, _ *http.Request) {
	p, err := loadPrompts()
	if err != nil {
		shell.WriteJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	shell.WriteJSON(w, http.StatusOK, map[string]any{"prompts": p})
}

type runReq struct {
	URL    string   `json:"url"`
	SK     string   `json:"sk"`
	Models []string `json:"models"`
	Prompt string   `json:"prompt"`
	Answer string   `json:"answer"`
}

func (f *feature) testHandler(w http.ResponseWriter, r *http.Request) {
	var in runReq
	if err := shell.DecodeJSON(r.Body, &in); err != nil {
		shell.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体解析失败"})
		return
	}
	if in.URL == "" || in.SK == "" {
		shell.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "请填 API 地址和 SK"})
		return
	}
	if len(in.Models) == 0 {
		shell.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "请至少选一个模型"})
		return
	}
	results := make([]TestResult, 0, len(in.Models))
	pass := 0
	for _, m := range in.Models {
		res := runOne(r.Context(), TestRequest{
			URL: in.URL, SK: in.SK, Model: m, Prompt: in.Prompt, Answer: in.Answer})
		if res.OK {
			pass++
		}
		results = append(results, res)
	}
	// 不记录 SK：仅记录模型数与成功数（绝不打印 in.SK / in.URL）
	if f.deps.Logger != nil {
		f.deps.Logger.Info("modeltest run", "models", len(in.Models), "passed", pass)
	}
	shell.WriteJSON(w, http.StatusOK, map[string]any{
		"results": results, "total": len(results), "passed": pass,
	})
	// in.SK / in.URL 随函数返回即被 GC，无任何落盘/入库
}
```

> 零持久化保证点（实现期逐条核对）：handler 不引用 `deps.LocalDB`；`f.deps.Logger` 调用**只传计数，绝不传 SK/URL**；无 `os.WriteFile`/DB 写入；`runReq` 不挂任何全局缓存。

- [ ] **Step 4** 跑绿，特别确认 `TestNoSKPersistence` 通过（日志无 SK、LocalDB stub 未被触发）。commit `feat(ops-site/modeltest): 测试 handler + 零持久化保证`。

### Task D5 — modeltest 内嵌 UI（按 mockup `modeltest.html` 落地）

**Files:**
- `ops-site/internal/feature/modeltest/ui.go`
- `ops-site/internal/feature/modeltest/ui/index.html`

- [ ] **Step 1** 写 `ui.go`（embed 范式同前）。
- [ ] **Step 2** 写 `ui/index.html`：复刻 mockup 的零持久化三处提示 + 分类选模型 + 模板库 tab + 结果区。结构与样式照 mockup `modeltest.html`，数据层改为真实 `fetch /f/modeltest/api/*`。HTML 头部 + 样式：

```html
<!DOCTYPE html><html lang="zh-CN"><head>
<meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1.0">
<title>模型测试 - new-api ops</title>
<link rel="stylesheet" href="/static/shell.css">
<style>
.ephemeral{display:inline-flex;gap:6px;background:#fff7ed;border:1px solid #fed7aa;color:#9a3412;font-size:12px;padding:6px 12px;border-radius:8px;margin-top:10px;}
.layout{display:grid;grid-template-columns:400px 1fr;gap:18px;align-items:start;}
.fg{margin-bottom:14px;}.fg label{display:block;font-size:13px;font-weight:500;margin-bottom:6px;}
.fg input,.fg textarea{width:100%;padding:9px 12px;border:1px solid #e2e8f0;border-radius:8px;font-size:13px;font-family:inherit;}
.sk-note{font-size:11px;color:#9a3412;background:#fff7ed;border:1px solid #fed7aa;padding:8px 10px;border-radius:8px;margin-top:6px;}
.mcat{margin-bottom:10px;}.mcat-h{font-size:11px;font-weight:600;color:#64748b;margin-bottom:6px;}
.chips{display:flex;flex-wrap:wrap;gap:6px;}
.chip{padding:5px 11px;border:1px solid #e2e8f0;border-radius:20px;font-size:12px;cursor:pointer;background:#fff;color:#475569;}
.chip.on{background:#2563eb;border-color:#2563eb;color:#fff;}
.tpl-tabs{display:flex;gap:4px;margin-bottom:10px;flex-wrap:wrap;}
.tpl-tab{padding:5px 11px;border-radius:6px;border:1px solid #e2e8f0;background:#fff;color:#64748b;font-size:12px;cursor:pointer;}
.tpl-tab.on{background:#eef2ff;border-color:#c7d2fe;color:#2563eb;font-weight:600;}
.tpl-item{border:1px solid #e2e8f0;border-radius:8px;padding:8px 11px;cursor:pointer;margin-bottom:6px;}
.tpl-item:hover{border-color:#93c5fd;}
.btn-primary{background:#2563eb;color:#fff;width:100%;padding:9px 16px;border:none;border-radius:8px;cursor:pointer;font-size:13px;margin-top:14px;}
.res-item{border-bottom:1px solid #f1f5f9;padding:14px 0;}
.verdict-pass{color:#166534;}.verdict-fail{color:#991b1b;}
.res-img{width:120px;height:120px;border-radius:8px;border:1px solid #bfdbfe;}
.empty{padding:60px;text-align:center;color:#94a3b8;}
</style></head><body>
<div class="main">
  <div class="page-header"><div class="page-title">模型测试</div>
    <div class="page-sub">手动输入任意 newapi 地址和 SK，按分类选模型、套用提示词模板，发起测试</div>
    <div class="ephemeral">🔒 零持久化：URL 和 SK 仅用于本次请求，不写数据库、刷新即清空</div></div>
  <div class="layout">
    <div><div class="card"><div class="card-head">连接 &amp; 模型</div><div class="card-body">
      <div class="fg"><label>API 地址 *</label><input id="f-url" placeholder="https://any.newapi.site"></div>
      <div class="fg"><label>API Key (SK) *</label><input id="f-sk" type="password" placeholder="sk-...">
        <div class="sk-note">🔒 SK 不保存，仅本次请求使用，刷新即清除</div></div>
      <div id="cats"></div>
    </div></div></div>
    <div><div class="card"><div class="card-head"><span>提示词模板</span><span class="muted" id="tpl-cur">未选</span></div>
      <div class="card-body">
        <div class="tpl-tabs" id="tpl-tabs"></div>
        <div id="tpl-list"></div>
        <div class="fg" style="margin-top:12px;"><label>当前提示词（可编辑）</label><textarea id="f-msg"></textarea></div>
        <button class="btn-primary" onclick="runTest()">▶ 发起测试</button>
      </div></div>
      <div class="card"><div class="card-head"><span>测试结果</span><span class="muted" id="res-summary">未测试</span></div>
        <div class="card-body"><div id="results"><div class="empty">填写连接信息后发起测试</div></div></div></div>
    </div>
  </div>
</div>
<script>
let catalog=[],prompts={},curCat='identity',curAnswer='';
async function init(){
  catalog=(await (await fetch('/f/modeltest/api/catalog')).json()).categories||[];
  prompts=(await (await fetch('/f/modeltest/api/prompts')).json()).prompts||{};
  renderCats();renderTabs();renderTpl();
}
function renderCats(){
  document.getElementById('cats').innerHTML=catalog.map(c=>`<div class="mcat"><div class="mcat-h">${c.label}</div>
    <div class="chips">${c.models.map(m=>`<span class="chip" data-img="${c.is_img?1:0}" onclick="this.classList.toggle('on')">${m}</span>`).join('')}</div></div>`).join('');
}
function renderTabs(){
  const keys=Object.keys(prompts);
  document.getElementById('tpl-tabs').innerHTML=keys.map((k,i)=>`<span class="tpl-tab ${i===0?'on':''}" onclick="switchCat('${k}',this)">${k}</span>`).join('');
  if(keys.length)curCat=keys[0];
}
function switchCat(k,el){curCat=k;document.querySelectorAll('.tpl-tab').forEach(t=>t.classList.remove('on'));el.classList.add('on');renderTpl();}
function renderTpl(){
  const list=document.getElementById('tpl-list');
  list.innerHTML=(prompts[curCat]||[]).map((t,i)=>`<div class="tpl-item" onclick="pick(${i})"><b>${t.title}</b><div class="muted">${t.desc}</div>${t.answer?`<div class="verdict-pass">✓ 标准答案：${t.answer}</div>`:''}</div>`).join('');
}
function pick(i){const t=prompts[curCat][i];document.getElementById('f-msg').value=t.prompt;curAnswer=t.answer||'';document.getElementById('tpl-cur').textContent=curCat+' · '+t.title;}
async function runTest(){
  const url=document.getElementById('f-url').value,sk=document.getElementById('f-sk').value;
  if(!url||!sk){alert('请填 API 地址和 SK');return;}
  const models=[...document.querySelectorAll('.chip.on')].map(c=>c.textContent);
  if(!models.length){alert('请至少选一个模型');return;}
  const box=document.getElementById('results');box.innerHTML='<div class="empty">测试中…</div>';
  document.getElementById('res-summary').textContent='测试中…';
  const r=await fetch('/f/modeltest/api/test',{method:'POST',headers:{'Content-Type':'application/json'},
    body:JSON.stringify({url,sk,models,prompt:document.getElementById('f-msg').value,answer:curAnswer})});
  const d=await r.json();
  if(!r.ok){box.innerHTML=`<div class="empty">${d.error||'失败'}</div>`;return;}
  document.getElementById('res-summary').textContent=`成功 ${d.passed}/${d.total}`;
  box.innerHTML=(d.results||[]).map(x=>`<div class="res-item"><b>${x.model}</b>
    ${x.ok?'<span class="verdict-pass"> ✓ 成功</span>':'<span class="verdict-fail"> ✗ '+(x.err||'失败')+'</span>'}
    <span class="muted"> · ${x.latency_ms}ms</span>
    ${x.verdict?`<span class="${x.verdict==='pass'?'verdict-pass':'verdict-fail'}"> · 判定:${x.verdict}</span>`:''}
    ${x.image_url?`<div><img class="res-img" src="${x.image_url}"></div>`:`<div style="white-space:pre-wrap;margin-top:6px;font-size:12px;">${(x.content||'').slice(0,800)}</div>`}</div>`).join('');
}
init();
</script></body></html>
```

> SK 不写 localStorage、不入 URL query，刷新即丢——前端零持久化与后端铁律一致。

- [ ] **Step 3** 跑 `go build ./internal/feature/modeltest/...`。commit `feat(ops-site/modeltest): 内嵌零持久化 UI`。

---

## 6. Feature E — portal（号池入口，yaml + iframe）

spec §7.5：站点列表配 yaml，页面 iframe 内嵌。**无本地库、无 SK、无后台 job。** 禁嵌站点（X-Frame-Options/CSP frame-ancestors）降级为新标签页打开。

### Task E1 — portal 配置加载（config.go）（TDD）

**Files:**
- `ops-site/portal.yaml`
- `ops-site/internal/feature/portal/config.go`
- `ops-site/internal/feature/portal/config_test.go`

- [ ] **Step 1** 写 `portal.yaml`（进 git，无 SK）：

```yaml
sites:
  - { name: 国内总站, url: https://cn.main.internal }
  - { name: 国外总站, url: https://us.main.internal }
  - { name: 监控面板, url: https://grafana.internal }
```

- [ ] **Step 2** 写失败测试 `config_test.go`：用临时 yaml 文件，断言 `loadPortalConfig(path)` 解析出 N 个站点、`name`/`url` 正确；文件缺失返回空列表不报错（降级）。跑红。
- [ ] **Step 3** 写 `config.go`：

```go
package portal

import (
	"os"

	"gopkg.in/yaml.v3"
)

type Site struct {
	Name string `yaml:"name" json:"name"`
	URL  string `yaml:"url" json:"url"`
}

type portalConfig struct {
	Sites []Site `yaml:"sites" json:"sites"`
}

// loadPortalConfig 读 portal.yaml，文件缺失则返回空列表（降级，不报错）
func loadPortalConfig(path string) ([]Site, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []Site{}, nil
		}
		return nil, err
	}
	var cfg portalConfig
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	return cfg.Sites, nil
}
```

- [ ] **Step 4** 跑绿。commit `feat(ops-site/portal): yaml 站点配置加载`。

### Task E2 — portal feature + handler（TDD）

**Files:**
- `ops-site/internal/feature/portal/feature.go`
- `ops-site/internal/feature/portal/handler.go`
- `ops-site/internal/feature/portal/handler_test.go`

- [ ] **Step 1** 写失败测试 `handler_test.go`：`GET /f/portal/api/sites` 返回 `{sites:[...]}`；断言 `Jobs()`/`Migrations()` 为 `nil`、handler **不触碰 Deps.LocalDB/Upstream**（注入会 panic 的 stub 验证未调用）。跑红。
- [ ] **Step 2** 写 `feature.go`：

```go
package portal

import (
	"os"
	"path/filepath"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

type feature struct {
	deps  shell.Deps
	sites []Site
}

func New() shell.Feature { return &feature{} }

func (f *feature) ID() string    { return "portal" }
func (f *feature) Title() string { return "号池入口" }

func (f *feature) Mount(r shell.Router, deps shell.Deps) {
	f.deps = deps
	path := os.Getenv("OPS_PORTAL_CONFIG")
	if path == "" {
		path = filepath.Join(".", "portal.yaml")
	}
	sites, err := loadPortalConfig(path)
	if err != nil && deps.Logger != nil {
		deps.Logger.Warn("portal config load failed", "err", err)
	}
	f.sites = sites
	r.Handle("GET", "/f/portal/", f.uiHandler)
	r.Handle("GET", "/f/portal/api/sites", f.sitesHandler)
}

func (f *feature) Jobs() []jobs.Job    { return nil } // 无 SK 无库无 job
func (f *feature) Migrations() []string { return nil }
```

- [ ] **Step 3** 写 `handler.go`：

```go
package portal

import (
	"net/http"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
)

func (f *feature) sitesHandler(w http.ResponseWriter, _ *http.Request) {
	shell.WriteJSON(w, http.StatusOK, map[string]any{"sites": f.sites})
}
```

- [ ] **Step 4** 跑绿。commit `feat(ops-site/portal): 站点列表 handler`。

### Task E3 — portal 内嵌 UI（侧栏卡片 + iframe + 禁嵌降级）

**Files:**
- `ops-site/internal/feature/portal/ui.go`
- `ops-site/internal/feature/portal/ui/index.html`

- [ ] **Step 1** 写 `ui.go`（embed 范式同前）。
- [ ] **Step 2** 写 `ui/index.html`：站点卡片侧栏 + iframe 容器；iframe 加载失败（禁嵌）时显示「在新标签页打开」降级。

```html
<!DOCTYPE html><html lang="zh-CN"><head>
<meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1.0">
<title>号池入口 - new-api ops</title>
<link rel="stylesheet" href="/static/shell.css">
<style>
.portal{display:grid;grid-template-columns:220px 1fr;gap:16px;height:calc(100vh - 120px);}
.site-list{display:flex;flex-direction:column;gap:8px;}
.site{padding:12px 14px;border:1px solid #e2e8f0;border-radius:10px;cursor:pointer;background:#fff;}
.site:hover{border-color:#93c5fd;}
.site.on{border-color:#2563eb;background:#eff6ff;}
.site .n{font-size:13px;font-weight:600;}
.site .u{font-size:11px;color:#94a3b8;margin-top:2px;word-break:break-all;}
.frame-wrap{border:1px solid #e2e8f0;border-radius:12px;overflow:hidden;background:#fff;position:relative;}
.frame-wrap iframe{width:100%;height:100%;border:none;}
.fallback{position:absolute;inset:0;display:none;flex-direction:column;align-items:center;justify-content:center;gap:12px;color:#64748b;}
.fallback.show{display:flex;}
.fallback a{color:#2563eb;}
.empty{padding:60px;text-align:center;color:#94a3b8;}
</style></head><body>
<div class="main">
  <div class="page-header"><div class="page-title">号池入口</div>
    <div class="page-sub">各内部站点导航，点击在下方内嵌打开（禁嵌站点降级为新标签页）</div></div>
  <div class="portal">
    <div class="site-list" id="sites"><div class="empty">加载中…</div></div>
    <div class="frame-wrap" id="wrap">
      <iframe id="frame" referrerpolicy="no-referrer"></iframe>
      <div class="fallback" id="fallback">
        <div>该站点禁止被内嵌（X-Frame-Options / CSP）</div>
        <a id="fb-link" href="#" target="_blank" rel="noopener">在新标签页打开 ↗</a>
      </div>
    </div>
  </div>
</div>
<script>
let sites=[];
async function init(){
  sites=(await (await fetch('/f/portal/api/sites')).json()).sites||[];
  const box=document.getElementById('sites');
  if(!sites.length){box.innerHTML='<div class="empty">portal.yaml 未配置站点</div>';return;}
  box.innerHTML=sites.map((s,i)=>`<div class="site" id="s${i}" onclick="open_(${i})"><div class="n">${s.name}</div><div class="u">${s.url}</div></div>`).join('');
  open_(0);
}
let probeTimer=null;
function open_(i){
  document.querySelectorAll('.site').forEach(e=>e.classList.remove('on'));
  document.getElementById('s'+i).classList.add('on');
  const s=sites[i],frame=document.getElementById('frame'),fb=document.getElementById('fallback');
  fb.classList.remove('show');
  document.getElementById('fb-link').href=s.url;
  let loaded=false;
  frame.onload=()=>{loaded=true;};
  frame.src=s.url;
  // 探测禁嵌：超时仍未触发 onload，判定被拒，降级
  clearTimeout(probeTimer);
  probeTimer=setTimeout(()=>{ if(!loaded){fb.classList.add('show');} },3500);
}
init();
</script></body></html>
```

- [ ] **Step 3** 跑 `go build ./internal/feature/portal/...`。commit `feat(ops-site/portal): 内嵌 iframe 入口 UI`。

---

## 7. Feature F — 外壳注册 + 集成验证

### Task F1 — 五个 feature 注册进外壳 + 全量编译测试

**Files:**
- `ops-site/cmd/ops-site/main.go`（或 P0 约定的 feature 注册表文件）

- [ ] **Step 1** 在外壳 feature 注册处（P0 建立的 `OPS_FEATURES` 开关映射）登记五个新 feature 的构造器：

```go
// featureRegistry 由 OPS_FEATURES 开关挑选挂载（P0 既有结构，此处补充五项）
var featureRegistry = map[string]func() shell.Feature{
	"channel":     channel.New, // P1
	"report":      report.New,
	"sqltpl":      sqltpl.New,
	"maintenance": maintenance.New,
	"modeltest":   modeltest.New,
	"portal":      portal.New,
}
```

- [ ] **Step 2** 更新 `.env.example` 的 `OPS_FEATURES` 注释，列出 `report,sqltpl,maintenance,modeltest,portal` 可选项；新增 `OPS_PORTAL_CONFIG`（可选，默认 `./portal.yaml`）。
- [ ] **Step 3** 全量编译 `cd ops-site && go build ./...` 绿。
- [ ] **Step 4** 全量测试 `cd ops-site && go test ./internal/feature/... -v` 全绿。commit `feat(ops-site): 注册 P2 五个薄客户端 feature`。

### Task F2 — 侧栏导航补全

**Files:**
- 外壳侧栏渲染处（P0 约定，可能为 `internal/shell/server/*.go` 或 layout 模板）

- [ ] **Step 1** 确认外壳侧栏从已挂载 feature 的 `Title()` 自动生成导航（P0 范式）。若是自动，无需改动，仅核对 report/sqltpl/maintenance/modeltest/portal 五项出现在侧栏（分组参照 mockup：报表组含 BI 报表/模型测试，运维组含 SQL 模板/数据维护/号池入口）。
- [ ] **Step 2** 若侧栏是手写清单，补五项链接 `/f/<id>/`。commit `feat(ops-site): 侧栏补 P2 导航`。

---

## 8. P2 验收自查清单（实现完成后逐条核对）

对照 spec §11 P2 验收标准：

- [ ] **report/BI（含报错大屏并入）**：消费 TopN/按模型/按部门/Token 分布/报错大屏五视图走 `report.*` 模板，金额 `quota/500000` 换算正确；mock 单测绿。
- [ ] **sql-templates**：浏览/管理走主站 `/api/sql/templates` REST（list/get/create/update/delete/toggle）；mock 单测绿。
- [ ] **maintenance**：清理 logs(`cutoff_ms`,实为秒)/quota(`cutoff`,秒级)走 exec 模板，确认词守门拒绝无 confirm 调用；mock 单测绿。
- [ ] **modeltest（极简零持久化）**：分类选模型 + 模板库 + 直连测试；`TestNoSKPersistence` 验证日志无 SK、`Jobs()/Migrations()` 为 nil、未触碰 LocalDB；mock 单测绿。
- [ ] **portal**：yaml 配站点 + iframe 内嵌 + 禁嵌降级；无库无 SK 无 job；config/handler 单测绿。
- [ ] 五 feature 全部沿用 P1 薄客户端范式（feature.go/handler.go/ui.go+embed/_test.go），`Jobs()`/`Migrations()` 均返回 `nil`。
- [ ] 契约一致：未改 `shell.Feature`/`Deps`/`Upstream`/`Router` 任何签名；sqltpl 的模板 REST、modeltest 的直连均在 feature 内自建 client，不污染共享契约。
- [ ] 错误归一：上游 5xx/超时/401 → 502 + `{error,code,station}`；缺模板 → 404 提示跑 `templates-ensure`。
- [ ] `cd ops-site && go build ./...` + `go test ./internal/feature/... ` 全绿。
- [ ] 无占位符、无 `_legacy` 直接依赖（仅迁移期对照，不 import）。

---

## 9. 风险与注意点

1. **modeltest 零持久化是铁律**：handler 绝不调 `deps.LocalDB`、绝不 `Logger` 打印 SK/URL、绝不 `os.WriteFile`。`TestNoSKPersistence` 是硬门禁，红则不得合并。
2. **maintenance 口径陷阱**：两模板参数名不同(`cutoff_ms` vs `cutoff`)但**单位都是秒**——`cutoff_ms` 是历史误命名，传值用 time.Now().Unix()，切勿乘 1000(否则 DELETE 条件恒真删光日志)。见契约§9。
3. **sqltpl 走 REST 非 SQLExec**：模板 CRUD 不在共享 `Upstream` 契约内，feature 内自建薄 client 复用 station 凭据；保持契约签名不变。
4. **report 金额口径**：`quota/500000` 须与主站 `common.QuotaPerUnit` 保持一致；如主站常量变更，集中改 `report` 包常量。
5. **error_logs_recent 无 channel_id 入参**：现模板仅 `cutoff_ms`+`n`，报错大屏按全站错误展示；若后续需按渠道过滤（§7.6 明细联动），属 P1 渠道页范畴或需新增模板变体，P2 不扩。
6. **portal iframe 禁嵌探测**：基于 onload 超时启发式，非 100% 可靠；降级链接始终可用。
