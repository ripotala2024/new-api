# Plan C · 主站只读端点 + 全量纠偏复验 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在主站新增受护栏约束的只读 SQL 端点 `/api/sql/query`，ops-site sqltpl 页 query 类直发；随后用 agent-browser 对全量页面比对 mockup 纠偏；最后删除旧 benchmark 目录。

**Architecture:** 主站只读端点强制单语句 SELECT + 行数上限 + 审计，受独立开关 `SqlQueryPassthroughEnabled`（prod 默认关）控制；复用现有 `scanSqlRows`/`writeSqlAudit`。ops-site 经 `Deps.Upstream` 新增 `SQLQuery` 方法对接。纠偏阶段逐页 agent-browser 截图对比 mockup。

**Tech Stack:** Go 1.22+、Gin、GORM、ops-site upstream client、agent-browser。

**Spec:** `docs/superpowers/specs/2026-06-16-ops-site-ux-iteration-design.md` §3.6、§2.3、§4(Plan C)。

**前置依赖：** Plan A + Plan B 已完成。

**安全红线：**
- 端点强制 SELECT、拒绝写关键字与多语句、行数上限、全量审计入 `sql_exec_logs`。
- `SqlQueryPassthroughEnabled` prod 默认 false；仅 dev/受控环境开。
- 根 CLAUDE.md Rule 2：query 执行走 `model.DB`，三库兼容。
- 根 CLAUDE.md Rule 5：纠偏不触碰 new-api / QuantumNous 任何品牌标识。

---

## File Structure

- `controller/sql_query.go` — 新建：`ExecuteRawQuery` handler + SELECT 护栏。
- `controller/sql_query_test.go` — 新建：护栏拒绝写语句/多语句的回归测试。
- `setting/system_setting/sql_exec.go` — 修改：加 `SqlQueryPassthroughEnabled` + Sync 函数。
- `router/api-router.go:442` — 修改：sqlRoute 加 `POST /query`。
- `ops-site/internal/shell/upstream/{upstream.go,client.go}` — 修改：加 `SQLQuery` 方法。
- `ops-site/internal/feature/sqltpl/` — 修改：query 类直发，exec 类仍走模板登记。
- 各 Feature `ui/index.html` — 修改：纠偏对齐 mockup。
- `benchmark/`（仓库根）— 删除。

---

## Task 1: SELECT 护栏（纯函数 + 回归测试）

**Files:**
- Create: `controller/sql_query_guard.go`
- Test: `controller/sql_query_guard_test.go`

护栏先写成可单测的纯函数，与 HTTP 解耦。

- [ ] **Step 1: 写失败测试**

```go
package controller

import "testing"

func TestValidateReadOnlySQL(t *testing.T) {
	ok := []string{
		"SELECT * FROM users",
		"  select id from logs where id > 1 ",
		"WITH t AS (SELECT 1) SELECT * FROM t",
	}
	for _, q := range ok {
		if err := validateReadOnlySQL(q); err != nil {
			t.Errorf("应放行: %q, err=%v", q, err)
		}
	}
	bad := map[string]string{
		"INSERT INTO users VALUES(1)":      "写语句",
		"UPDATE users SET a=1":             "写语句",
		"DELETE FROM users":                "写语句",
		"DROP TABLE users":                 "DDL",
		"SELECT 1; DELETE FROM users":      "多语句",
		"SELECT 1; SELECT 2":               "多语句",
		"":                                 "空",
		"   ":                              "空",
		"TRUNCATE users":                   "写语句",
		"ALTER TABLE users ADD c INT":      "DDL",
	}
	for q, why := range bad {
		if err := validateReadOnlySQL(q); err == nil {
			t.Errorf("应拒绝(%s): %q", why, q)
		}
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./controller/ -run TestValidateReadOnlySQL -v`
Expected: FAIL，`undefined: validateReadOnlySQL`。

- [ ] **Step 3: 写 sql_query_guard.go**

```go
package controller

import (
	"errors"
	"strings"
)

// validateReadOnlySQL 校验 SQL 为单条只读 SELECT/WITH 查询。
// 护栏：非空、单语句（去尾分号后不得再含分号）、必须 SELECT 或 WITH 起始、
// 不得含写/DDL 关键字。
func validateReadOnlySQL(sql string) error {
	s := strings.TrimSpace(sql)
	if s == "" {
		return errors.New("SQL 为空")
	}
	// 去掉结尾单个分号；其余位置出现分号视为多语句。
	s = strings.TrimSuffix(s, ";")
	if strings.Contains(s, ";") {
		return errors.New("禁止多语句")
	}
	upper := strings.ToUpper(s)
	if !(strings.HasPrefix(upper, "SELECT") || strings.HasPrefix(upper, "WITH")) {
		return errors.New("只允许 SELECT / WITH 查询")
	}
	// 写/DDL 关键字黑名单（词边界匹配，避免误伤列名如 selected）。
	forbidden := []string{
		"INSERT", "UPDATE", "DELETE", "DROP", "ALTER", "CREATE",
		"TRUNCATE", "REPLACE", "GRANT", "REVOKE", "MERGE", "CALL",
		"ATTACH", "PRAGMA", "VACUUM",
	}
	for _, kw := range forbidden {
		if containsWord(upper, kw) {
			return errors.New("禁止写/DDL 关键字: " + kw)
		}
	}
	return nil
}

// containsWord 判断 upper 中是否含独立单词 word（前后为非字母数字下划线）。
func containsWord(upper, word string) bool {
	idx := 0
	for {
		i := strings.Index(upper[idx:], word)
		if i < 0 {
			return false
		}
		start := idx + i
		end := start + len(word)
		leftOK := start == 0 || !isWordChar(upper[start-1])
		rightOK := end == len(upper) || !isWordChar(upper[end])
		if leftOK && rightOK {
			return true
		}
		idx = end
	}
}

func isWordChar(b byte) bool {
	return b == '_' ||
		(b >= 'A' && b <= 'Z') ||
		(b >= 'a' && b <= 'z') ||
		(b >= '0' && b <= '9')
}
```

- [ ] **Step 4: 运行确认通过 + 提交**

Run: `go test ./controller/ -run TestValidateReadOnlySQL -v`
Expected: PASS。

```bash
git add controller/sql_query_guard.go controller/sql_query_guard_test.go
git commit -m "feat(sql): 只读 SQL 护栏（单语句 SELECT/WITH，拒绝写/DDL/多语句）"
```

## Task 2: 开关 `SqlQueryPassthroughEnabled`

**Files:**
- Modify: `setting/system_setting/sql_exec.go`

- [ ] **Step 1: 加变量 + Sync 函数**

在 `setting/system_setting/sql_exec.go` 的 var 块加（默认 false = prod 默认关）：

```go
	SqlQueryPassthroughEnabled = false // 只读 SQL 直发端点开关，prod 默认关
```

加 Sync 函数（与现有 `SyncSqlExecEnabled` 同模式）：

```go
// SyncSqlQueryPassthroughEnabled 由 model.updateOptionMap 调用。
func SyncSqlQueryPassthroughEnabled(val string) {
	SqlQueryPassthroughEnabled, _ = strconv.ParseBool(val)
}
```

- [ ] **Step 2: 注册 option 同步映射**

找到 `model` 包中 `updateOptionMap`（或 option → Sync 的映射表，grep `SyncSqlExecEnabled` 定位注册点），按相同模式注册键 `SqlQueryPassthroughEnabled` → `system_setting.SyncSqlQueryPassthroughEnabled`。

Run: `grep -rn "SyncSqlExecEnabled" model/ controller/`
据结果在同处加新键。

- [ ] **Step 3: 编译验证 + 提交**

Run: `go build ./...`
Expected: 通过。

```bash
git add setting/system_setting/sql_exec.go model/
git commit -m "feat(sql): 新增 SqlQueryPassthroughEnabled 开关（prod 默认关）"
```

---

## Task 3: 只读端点 `POST /api/sql/query`

**Files:**
- Create: `controller/sql_query.go`
- Test: `controller/sql_query_test.go`
- Modify: `router/api-router.go:446`（sqlRoute 加 query）

复用现有 `scanSqlRows`/`normalizeSqlRow`/`writeSqlAudit`（同 controller 包）。

- [ ] **Step 1: 写 handler sql_query.go**

```go
package controller

import (
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

type sqlQueryRequest struct {
	SQL     string `json:"sql" binding:"required"`
	MaxRows int    `json:"max_rows"`
}

// ExecuteRawQuery 处理 POST /api/sql/query — 受控只读直发。
func ExecuteRawQuery(c *gin.Context) {
	startedAt := time.Now()
	if !system_setting.SqlExecEnabled || !system_setting.SqlQueryPassthroughEnabled {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "sql query passthrough disabled"})
		return
	}
	var req sqlQueryRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "bad json"})
		return
	}
	if err := validateReadOnlySQL(req.SQL); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	maxRows := req.MaxRows
	if maxRows <= 0 || maxRows > system_setting.SqlExecMaxRowsHardLimit {
		maxRows = system_setting.SqlExecMaxRowsHardLimit
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()

	rows, err := model.DB.WithContext(ctx).Raw(req.SQL).Rows()
	if err != nil {
		writeRawQueryAudit(c, req.SQL, model.SqlExecStatusError, 0, err.Error(), startedAt)
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
		return
	}
	defer rows.Close()
	cols, out, truncated, err := scanSqlRows(rows, maxRows)
	if err != nil {
		writeRawQueryAudit(c, req.SQL, model.SqlExecStatusError, 0, err.Error(), startedAt)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	durationMs := int(time.Since(startedAt).Milliseconds())
	writeRawQueryAudit(c, req.SQL, model.SqlExecStatusSuccess, len(out), "", startedAt)
	c.JSON(http.StatusOK, gin.H{
		"success": true, "message": "",
		"data": sqlExecQueryData{Columns: cols, Rows: out, RowCount: len(out), DurationMs: durationMs, Truncated: truncated},
	})
}
```

sql_query.go import 加 `"context"`。`writeRawQueryAudit` 包装现有审计入库（actor=当前 SK 服务账号），把裸 SQL 当作 template name 写入 `sql_exec_logs`（截断到合理长度）——参照 `writeSqlAudit` 的字段与调用方式实现，复用 `model.SqlExecStatusSuccess/Error`。

- [ ] **Step 2: 写回归测试 sql_query_test.go**

```go
package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

// TestExecuteRawQueryRejectsWriteAndDisabled 验证开关关闭 + 写语句均被拒。
func TestExecuteRawQueryRejectsWriteAndDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// 开关关闭：403。
	system_setting.SqlExecEnabled = true
	system_setting.SqlQueryPassthroughEnabled = false
	rec := doRawQuery(t, `SELECT 1`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("disabled code=%d, want 403", rec.Code)
	}

	// 开关开启 + 写语句：400（护栏拦截，不触达 DB）。
	system_setting.SqlQueryPassthroughEnabled = true
	rec = doRawQuery(t, `DELETE FROM users`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("write stmt code=%d, want 400", rec.Code)
	}
	// 多语句：400。
	rec = doRawQuery(t, `SELECT 1; DROP TABLE users`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("multi stmt code=%d, want 400", rec.Code)
	}
}

func doRawQuery(t *testing.T, sql string) *httptest.ResponseRecorder {
	t.Helper()
	r := gin.New()
	r.POST("/api/sql/query", ExecuteRawQuery)
	req := httptest.NewRequest(http.MethodPost, "/api/sql/query",
		strings.NewReader(`{"sql":`+jsonString(sql)+`}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func jsonString(s string) string {
	b, _ := common.Marshal(s)
	return string(b)
}
```

（`doRawQuery` 中写语句/多语句在触达 DB 前被护栏拦截，故无需真实 DB；`SELECT` 放行路径的 DB 行为留待 dev 集成验证。jsonString 用 `common.Marshal` 正确转义。）

- [ ] **Step 3: 运行确认通过**

Run: `go test ./controller/ -run TestExecuteRawQueryRejectsWriteAndDisabled -v`
Expected: PASS。

- [ ] **Step 4: 注册路由**

`router/api-router.go` 在 `sqlRoute.POST("/exec", ...)` 附近加：

```go
		sqlRoute.POST("/query", controller.ExecuteRawQuery)
```

（sqlRoute 已挂 `AdminAuth()` + `SqlIPWhitelist()` middleware，继承鉴权与 IP 白名单。）

- [ ] **Step 5: 编译 + 提交**

Run: `go build ./... && go test ./controller/ -v`
Expected: 全 PASS。

```bash
git add controller/sql_query.go controller/sql_query_test.go router/api-router.go
git commit -m "feat(sql): 新增 POST /api/sql/query 只读端点（护栏+审计+开关）"
```

## Task 4: ops-site upstream `SQLQuery` + sqltpl 直发

**Files:**
- Modify: `ops-site/internal/shell/upstream/upstream.go`（接口加 `SQLQuery`）
- Modify: `ops-site/internal/shell/upstream/client.go`（实现 `SQLQuery`）
- Test: `ops-site/internal/shell/upstream/client_test.go`
- Modify: `ops-site/internal/feature/sqltpl/`（query 类走 SQLQuery，exec 类不变）

- [ ] **Step 1: 接口加方法**

`upstream.go` 的 `Upstream` interface 加：

```go
	// SQLQuery 执行只读裸 SQL（POST {base_url}/api/sql/query body {sql, max_rows}）。
	SQLQuery(ctx context.Context, sql string, maxRows int) (SQLResult, error)
```

- [ ] **Step 2: 写失败测试 client_test.go**

```go
// TestSQLQueryPostsRawSQL 验证 SQLQuery 把裸 SQL POST 到 /api/sql/query。
func TestSQLQueryPostsRawSQL(t *testing.T) {
	var gotPath, gotBody string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		_, _ = w.Write([]byte(`{"success":true,"data":{"columns":["id"],"rows":[[1]],"row_count":1}}`))
	}))
	defer ts.Close()
	c := NewClient("cn", ts.URL, "sk-x", 1, ts.Client())
	res, err := c.SQLQuery(context.Background(), "SELECT id FROM users", 100)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/sql/query" {
		t.Errorf("path=%q", gotPath)
	}
	if !strings.Contains(gotBody, `"sql"`) || !strings.Contains(gotBody, `"max_rows"`) {
		t.Errorf("body=%q 缺 sql/max_rows", gotBody)
	}
	if res.RowCount != 1 {
		t.Errorf("rowCount=%d", res.RowCount)
	}
}
```

- [ ] **Step 3: 运行确认失败**

Run: `cd ops-site && go test ./internal/shell/upstream/ -run TestSQLQueryPostsRawSQL -v`
Expected: FAIL，`undefined: SQLQuery`。

- [ ] **Step 4: 实现 SQLQuery（client.go，仿 SQLExec）**

```go
// SQLQuery 执行只读裸 SQL（主站 /api/sql/query）。
func (c *Client) SQLQuery(ctx context.Context, sql string, maxRows int) (SQLResult, error) {
	data, err := c.do(ctx, http.MethodPost, "/api/sql/query",
		map[string]any{"sql": sql, "max_rows": maxRows})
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

- [ ] **Step 5: sqltpl 加 query 直发端点**

sqltpl handler 加 `Query` handler：接收 `{sql, station, max_rows}`，经 `deps.Upstream(station).SQLQuery(...)` 直发；feature.go 加路由 `POST /api/query`。exec 类的模板登记 List/Create/... 保持不变。注意：sqltpl 现仅持 `*station.Registry`，需改为能拿到 `Upstream`——参照 channel feature 如何从 deps 取 Upstream，注入到 handler。

- [ ] **Step 6: sqltpl UI 区分 query/exec**

`ui/index.html`：exec 类仍走"模板登记"区；新增"只读查询"区，textarea 输入 SELECT + 站点下拉 + 执行按钮 → `POST /f/sqltpl/api/query`，结果用 `shell-table.js` 渲染。UI 提示"仅 SELECT，需主站开启 SqlQueryPassthroughEnabled"。

- [ ] **Step 7: 测试 + 提交**

Run: `cd ops-site && go test ./internal/shell/upstream/ ./internal/feature/sqltpl/ -v`
Expected: 全 PASS。

```bash
git add ops-site/internal/shell/upstream/ ops-site/internal/feature/sqltpl/
git commit -m "feat(ops-site/sqltpl): query 类只读 SQL 直发主站 /api/sql/query"
```

## Task 5: 全量视觉纠偏（agent-browser 比对 mockup）

**Files:**
- Modify: 各 Feature `ui/index.html`（按偏差清单逐页修）

本任务无 Go 单测，靠 agent-browser 实地比对。每页一个独立子任务：截图 → 对比 mockup → 列偏差 → 修 → 复验。

- [ ] **Step 1: 起 dev 全量服务**

Run: `cd ops-site && python3 ops-dev.py restart`（确认 OPS_FEATURES 含全部 10+1 个 feature）。
Expected: 所有 feature 页可访问。

- [ ] **Step 2: 有 mockup 的页逐页比对（balance/channel/dashboard/logdegrade/modeltest）**

对每页：
1. agent-browser 打开 `http://localhost:<port>/f/<id>/`，截图。
2. 浏览器另开 `docs/superpowers/specs/mockups/<id>.html`（file:// 或临时 serve），截图。
3. 并排比对，记录偏差（布局/间距/配色/字号/组件结构/交互）。
4. 修 `ui/index.html` 对齐 mockup。
5. 复验截图，确认偏差消除。
6. 每页修完单独 commit：`fix(ops-site/<id>): UI 对齐 mockup`。

逐页 checkbox：
- [ ] balance 对齐 `mockups/balance.html`
- [ ] channel 对齐 `mockups/channel.html`（channel 是表格基线，重点确认其余页向它看齐后无回退）
- [ ] dashboard 对齐 `mockups/dashboard.html`
- [ ] logdegrade 对齐 `mockups/logdegrade.html`
- [ ] modeltest 对齐 `mockups/modeltest.html`（含新增的模板管理区，按 channel 风格补齐）

- [ ] **Step 3: 无 mockup 的页按 channel 基线补齐（report/sqltpl/maintenance/alert/portal/benchmark）**

无定稿 mockup，统一以 channel 页 + `shell-table.js` 为视觉基线：page-title/page-sub/filter-bar/ops-card/表格风格一致。逐页 checkbox：
- [ ] report
- [ ] sqltpl（含新增只读查询区）
- [ ] maintenance
- [ ] alert（含 webhook 输入框）
- [ ] portal（含站点 CRUD）
- [ ] benchmark（移植 UI 套外壳）

- [ ] **Step 4: 全量复验 + 提交**

agent-browser 逐页过一遍，确认：分组菜单（Plan A）、退出按钮、表格风格在所有页一致；无明显跑偏 mockup 的页。

```bash
git add ops-site/internal/feature/*/ui/
git commit -m "fix(ops-site): 全量页面对齐 mockup + 表格风格统一"
```

---

## Task 6: 删除旧 benchmark 目录

**Files:**
- Delete: `benchmark/`（仓库根）

确认 Plan B Task 9 的 benchmark Feature 已集成且 dev 验证无回归后执行。

- [ ] **Step 1: 确认无引用残留**

Run: `grep -rn "new-api/benchmark\|\"benchmark/" --include="*.go" . | grep -v ops-site/internal/feature/benchmark`
Expected: 无主仓代码 import 旧 benchmark module（CI/脚本若引用一并清理）。

- [ ] **Step 2: 检查 CI / 脚本 / compose 引用**

Run: `grep -rni "benchmark" docker-compose*.yml Makefile* .github/ scripts/ 2>/dev/null`
据结果清理对旧 `benchmark/` 的构建/启动引用（保留 ops-site 内的 benchmark feature）。

- [ ] **Step 3: 删除目录 + 提交**

```bash
git rm -r benchmark/
git commit -m "chore: 删除旧 benchmark 独立工具（已集成为 ops-site feature）"
```

注：这是删整目录的较大操作，删前确认 ops-site benchmark feature 已通过 dev 验证（Plan B Task 9 Step 7）。

---

## Task 7: 同步 ops-site/CLAUDE.md 铁律例外

**Files:**
- Modify: `ops-site/CLAUDE.md`（铁律7/铁律2、10/铁律8 + env 速查）
- Modify: `ops-site/CHANGELOG.md`

spec §6：两处突破铁律，必须同步更新 CLAUDE.md，否则后续 agent 按旧铁律拒 PR。本任务在功能落地后做（铁律文字反映已实现行为）。

- [ ] **Step 1: 改铁律7（relay 权限）**

`ops-site/CLAUDE.md` 铁律7 末尾加例外条款：

```
> 例外：benchmark feature 是 ops-site 中唯一依赖 relay 真实调用权限的功能，使用独立 OPS_BENCH_SK（绝不入 stations.yaml、不复用 station SK），仅用于压测。除此之外任何 feature 严禁依赖 relay 权限。
```

- [ ] **Step 2: 改铁律10（不写主站库 / 模板化 SQL）与铁律2相关处**

铁律10 / 配置速查中关于"主站只读统一经 SQLExec 模板化"处加例外：

```
> 例外：query（只读）类可经主站 POST /api/sql/query 直发裸 SELECT（受 SqlQueryPassthroughEnabled 开关 + SELECT 护栏 + 行数上限 + sql_exec_logs 审计四重约束，prod 默认关）。exec（写）类仍强制走 sql_template 登记，不得直发。
```

- [ ] **Step 3: 澄清铁律8（modeltest 零持久化）**

铁律8 措辞精确化：

```
8. modeltest 凭证零持久化：禁止入库任何 SK / token / url 等凭证（测完即丢）。模板体（name/category/prompt/params/expect，不含任何凭证）可入 modeltest 本地库以支持编辑。
```

- [ ] **Step 4: 更新 env 速查 + 关键 env 变量**

「关键 env 变量」块加：

```env
OPS_BENCH_SK=<benchmark 专用 relay SK，铁律7 例外，绝不入 stations.yaml>
```

主站侧开关在 spec 已记（`SqlQueryPassthroughEnabled` prod 默认关）。

- [ ] **Step 5: 更新 CHANGELOG + 提交**

`ops-site/CHANGELOG.md` 记本轮 9 项行为变更（菜单分组/退出/模板编辑/导入/webhook调试/benchmark集成/表格统一/SQL只读放行/纠偏）。

```bash
git add ops-site/CLAUDE.md ops-site/CHANGELOG.md
git commit -m "docs(ops-site): 同步铁律例外（benchmark relay / SQL 只读放行 / modeltest 模板可编辑）"
```

---

## Plan C 自检结果

- **Spec 覆盖**：⑧只读端点（Task 1+2+3）+ ops-site 对接（Task 4）；⑨全量纠偏（Task 5）；⑥旧目录删除（Task 6）；§6 铁律同步（Task 7）。
- **类型一致性**：`validateReadOnlySQL` 在 guard.go 定义、sql_query.go 调用、测试引用一致；`SQLQuery(ctx, sql, maxRows)` 签名在 upstream 接口/实现/测试一致；复用主站既有 `scanSqlRows`/`sqlExecQueryData`/`SqlExecMaxRowsHardLimit`。
- **安全护栏**：双开关（`SqlExecEnabled && SqlQueryPassthroughEnabled`）+ 护栏 + 审计 + 回归测试；prod 默认关。
- **无占位符**：除移植类与 UI 纠偏（本质需实地比对）外，护栏/端点/对接均含完整代码与命令。

## Plan C 完成判据

- `go build ./... && go test ./controller/ ./ops-site/... -v` 全 PASS。
- 主站 `/api/sql/query` 开关关时 403、写语句 400、SELECT 正常返回。
- ops-site sqltpl 页 query 直发可用；exec 仍走模板登记。
- agent-browser 全量页面无明显跑偏 mockup；菜单分组/退出/表格风格一致。
- 旧 `benchmark/` 已删除，主仓无残留引用。
- `ops-site/CLAUDE.md` 铁律例外已同步，后续 agent 不会按旧铁律误拒。


