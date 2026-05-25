# Admin SQL Template Executor Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 new-api 上新增管理 SQL 模板执行接口（`/api/sql/exec` + `/api/sql/templates/*` + `/api/sql/logs`），允许管理员在 IP 白名单 + 命名 SQL 模板 + 命名参数的强约束下执行报表查询和受控写操作，模板支持热更新（Redis pub/sub 广播）。

**Architecture:** 设计文档：`docs/superpowers/specs/2026-05-25-admin-sql-template-executor-design.md`。模板存数据库（`sql_templates`）、内存 map 缓存、Redis pub/sub 多实例失效广播 + 60s 兜底全量 reload。所有 SQL 走 GORM `db.Raw` / `db.Exec` 配合命名占位符，三库由 driver 自适配。审计单独表 `sql_exec_logs`，敏感参数脱敏。

**Tech Stack:** Go 1.22+ / Gin / GORM v2 / go-redis / SQLite/MySQL/PostgreSQL 三库兼容 / `common.RDB`、`common.SysLog`、`common.GetTimestamp`、`gopool.Go`、`common.IsIpInCIDRList`、`middleware.AdminAuth/RootAuth/CriticalRateLimit`。

**关键约束（来自 CLAUDE.md）：**
- Rule 1：JSON 必须用 `common.Marshal` / `common.Unmarshal`，不直接调 `encoding/json`
- Rule 2：三库兼容（避免 `JSONB`、`STRING_AGG` 等单库特性）
- Rule 5：保护 `nеw-аρi` 与 `QuаntumΝоuѕ` 标识，不得删改
- Rule 6：可选请求字段用指针 + `omitempty` 保留显式零值

---

## File Structure

**新增文件**：
- `pkg/sqltpl/validator.go` — SQL 静态校验（首关键字 + 黑名单 + 多语句 + 注释），纯函数
- `pkg/sqltpl/validator_test.go`
- `pkg/sqltpl/binder.go` — 参数 schema 校验 + sql.Named 转换 + 脱敏副本，纯函数
- `pkg/sqltpl/binder_test.go`
- `pkg/sqltpl/types.go` — `Template` / `ParamSpec` / `DbOp` 等共享类型
- `model/sql_template.go` — `SqlTemplate` GORM 模型 + CRUD 函数
- `model/sql_exec_log.go` — `SqlExecLog` 模型 + 写入 / 清理函数
- `model/sql_template_seed.go` — 8 条预置模板的 `FirstOrCreate`
- `service/sql_template.go` — 模板内存缓存 + Redis pub/sub 广播 + 60s 兜底 reload
- `controller/sql_exec.go` — HTTP 入口（执行 + 模板 CRUD + 审计日志查询）
- `controller/sql_exec_test.go` — 集成测试
- `middleware/sql_ip_whitelist.go` — 全局 IP 白名单中间件
- `setting/system_setting/sql_exec.go` — 总开关 + 全局白名单等 option

**修改文件**：
- `router/api-router.go` — 注册 `/api/sql/*` 路由组
- `model/main.go:266` — `AutoMigrate` 加入两个新模型；末尾调 `SeedSqlTemplates()`；`InitOptionMap` 增条目
- `model/option.go` — `InitOptionMap` 注册新 option key
- `README.md`、`CHANGELOG.md` — 文档增量

---

## Task 1: 共享类型定义

**type**: backend-logic
**Files:**
- Create: `pkg/sqltpl/types.go`

- [ ] **Step 1: 创建 `pkg/sqltpl/types.go`**

```go
package sqltpl

// DbOp 模板的数据库操作类型
type DbOp string

const (
	DbOpQuery DbOp = "query"
	DbOpExec  DbOp = "exec"
)

// ParamSpec 单个参数声明
type ParamSpec struct {
	Name      string      `json:"name"`
	Type      string      `json:"type"`               // int|int64|float|string|bool|timestamp
	Required  bool        `json:"required"`
	Default   interface{} `json:"default,omitempty"`
	Min       *float64    `json:"min,omitempty"`      // int/float 范围下限
	Max       *float64    `json:"max,omitempty"`      // int/float 范围上限
	MaxLength *int        `json:"max_length,omitempty"` // string 长度上限
	Sensitive bool        `json:"sensitive,omitempty"`
}

// Template 内存中的模板结构（与 model.SqlTemplate 解耦，便于纯函数测试）
type Template struct {
	Name        string
	DbOp        DbOp
	SQLText     string
	Params      []ParamSpec
	Description string
	MinRole     int
	AllowedIPs  []string
	Enabled     bool
	MaxRows     int
	TimeoutMs   int
}
```

- [ ] **Step 2: 提交**

```bash
git add pkg/sqltpl/types.go
git commit -m "feat(sqltpl): 共享类型定义 Template/ParamSpec/DbOp"
```

---

## Task 2: Spike 验证 — GORM 命名占位符在三库的真实行为

**type**: backend-logic
**Files:**
- Create: `pkg/sqltpl/spike_test.go`（一次性验证脚本，验证后保留为回归测试）

**目的：** 设计文档 §7.3 提到必须先验证 `db.Raw("SELECT @x AS v", sql.Named("x", 42))` 在三库 driver 行为一致。这是后续所有任务的前置；若失败，binder 需自实现 `@name` → `?` 重写。

- [ ] **Step 1: 写 spike 测试 `pkg/sqltpl/spike_test.go`**

```go
package sqltpl

import (
	"database/sql"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// TestSpike_GormNamedPlaceholderSQLite 验证 SQLite driver 接受 @name
// MySQL/PostgreSQL 由集成测试在 Task 14 覆盖（CI matrix）
func TestSpike_GormNamedPlaceholderSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	var got int
	if err := db.Raw("SELECT @x", sql.Named("x", 42)).Scan(&got).Error; err != nil {
		t.Fatalf("named placeholder query failed: %v", err)
	}
	if got != 42 {
		t.Fatalf("got %d, want 42", got)
	}
}
```

- [ ] **Step 2: 运行 spike**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./pkg/sqltpl/ -run TestSpike_GormNamedPlaceholderSQLite -v`

Expected: PASS。如果失败，记录失败信息并改方案：在 Task 4 的 `binder.go` 中实现 `@name` → `?` + 顺序参数的预处理函数，对外仍暴露 `BindParams(template, raw) (sqlText, args, redacted, error)` 接口。

- [ ] **Step 3: 提交**

```bash
git add pkg/sqltpl/spike_test.go go.mod go.sum
git commit -m "test(sqltpl): spike 验证 GORM 命名占位符在 SQLite 行为"
```

---

## Task 3: SQL 静态校验器（validator.go）

**type**: backend-logic
**Files:**
- Create: `pkg/sqltpl/validator.go`
- Create: `pkg/sqltpl/validator_test.go`

实现 spec §7.2：首关键字白名单 + 永久关键字黑名单 + 多语句拒绝 + 注释拒绝。

- [ ] **Step 1: 写测试用例（先红）**

```go
// pkg/sqltpl/validator_test.go
package sqltpl

import "testing"

func TestValidate_QueryAcceptsSelect(t *testing.T) {
	if err := Validate("SELECT * FROM users WHERE id = @id", DbOpQuery); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}

func TestValidate_QueryAcceptsWith(t *testing.T) {
	if err := Validate("WITH t AS (SELECT 1) SELECT * FROM t", DbOpQuery); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}

func TestValidate_QueryRejectsInsert(t *testing.T) {
	if err := Validate("INSERT INTO users VALUES (1)", DbOpQuery); err == nil {
		t.Fatal("query 模板不应接受 INSERT")
	}
}

func TestValidate_ExecAcceptsInsertUpdateDelete(t *testing.T) {
	cases := []string{
		"INSERT INTO logs VALUES (1)",
		"UPDATE users SET name = @n WHERE id = @id",
		"DELETE FROM logs WHERE id < @id",
	}
	for _, sql := range cases {
		if err := Validate(sql, DbOpExec); err != nil {
			t.Fatalf("exec 模板应接受 %q: %v", sql, err)
		}
	}
}

func TestValidate_ExecRejectsSelect(t *testing.T) {
	if err := Validate("SELECT * FROM users", DbOpExec); err == nil {
		t.Fatal("exec 模板不应接受 SELECT")
	}
}

func TestValidate_RejectsBlacklist(t *testing.T) {
	black := []string{
		"DROP TABLE users",
		"TRUNCATE TABLE logs",
		"ALTER TABLE x ADD COLUMN y INT",
		"CREATE TABLE x (id INT)",
		"GRANT ALL ON x TO y",
		"REVOKE ALL ON x FROM y",
		"ATTACH DATABASE 'x' AS x",
		"DETACH DATABASE x",
		"SELECT load_file('/etc/passwd')",
		"SELECT * INTO OUTFILE '/tmp/x' FROM users",
		"SELECT pg_read_file('/etc/passwd')",
		"COPY users TO '/tmp/x'",
	}
	for _, s := range black {
		// 多数关键字本身已让首关键字校验失败，但即使首关键字过了也要拦
		if err := Validate(s, DbOpQuery); err == nil {
			if err2 := Validate(s, DbOpExec); err2 == nil {
				t.Fatalf("应拒绝 %q", s)
			}
		}
	}
}

func TestValidate_RejectsMultiStatement(t *testing.T) {
	if err := Validate("SELECT 1; DELETE FROM users", DbOpQuery); err == nil {
		t.Fatal("应拒绝多语句")
	}
}

func TestValidate_AcceptsTrailingSemicolon(t *testing.T) {
	if err := Validate("SELECT 1;", DbOpQuery); err != nil {
		t.Fatalf("末尾分号应被接受: %v", err)
	}
}

func TestValidate_RejectsLineComment(t *testing.T) {
	if err := Validate("SELECT 1 -- DROP TABLE x", DbOpQuery); err == nil {
		t.Fatal("应拒绝行注释")
	}
}

func TestValidate_RejectsBlockComment(t *testing.T) {
	if err := Validate("SELECT /* x */ 1", DbOpQuery); err == nil {
		t.Fatal("应拒绝块注释")
	}
}

func TestValidate_KeywordInsideStringLiteralAllowed(t *testing.T) {
	// 'DROP' 在字符串字面量里不应触发黑名单
	if err := Validate("SELECT 'DROP TABLE' AS msg", DbOpQuery); err != nil {
		t.Fatalf("字符串字面量内关键字不应触发黑名单: %v", err)
	}
}

func TestValidate_KeywordAsColumnNameAllowed(t *testing.T) {
	// 列名 dropped_at 不应被 DROP 关键字误伤
	if err := Validate("SELECT dropped_at FROM users", DbOpQuery); err != nil {
		t.Fatalf("列名包含 'drop' 子串不应触发黑名单: %v", err)
	}
}
```

- [ ] **Step 2: 运行测试，确认全部 FAIL（函数未定义）**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./pkg/sqltpl/ -run TestValidate -v`
Expected: 编译失败 `undefined: Validate`

- [ ] **Step 3: 实现 `pkg/sqltpl/validator.go`**

```go
package sqltpl

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	// 块注释 / 行注释（在字符串字面量提取后扫描）
	reBlockComment = regexp.MustCompile(`/\*[\s\S]*?\*/`)
	reLineComment  = regexp.MustCompile(`(?m)--[^\n]*`)

	// 黑名单关键字（按 token 边界匹配，避免误伤 dropped_at 这种列名）
	blacklistRe = regexp.MustCompile(`(?i)\b(DROP|TRUNCATE|ALTER|CREATE|RENAME|GRANT|REVOKE|ATTACH|DETACH|LOAD_FILE|OUTFILE|DUMPFILE|COPY|PG_READ_FILE|PG_LS_DIR|LO_IMPORT|LO_EXPORT)\b`)

	// 首关键字
	firstKwRe = regexp.MustCompile(`(?i)^\s*([A-Z]+)`)
)

// Validate 对模板 SQL 做静态安全校验
func Validate(sqlText string, op DbOp) error {
	if strings.TrimSpace(sqlText) == "" {
		return errors.New("sql_text is empty")
	}

	// 1) 注释拒绝（在做其他扫描前先检查；字符串字面量内的 -- /* 不视为注释，
	//    所以先剥离字符串字面量再扫注释）
	stripped := stripStringLiterals(sqlText)
	if reBlockComment.MatchString(stripped) {
		return errors.New("block comments (/* */) are not allowed in templates")
	}
	if reLineComment.MatchString(stripped) {
		return errors.New("line comments (--) are not allowed in templates")
	}

	// 2) 黑名单（在剥离字符串字面量后的文本上扫描）
	if m := blacklistRe.FindString(stripped); m != "" {
		return fmt.Errorf("forbidden keyword: %s", strings.ToUpper(m))
	}

	// 3) 首关键字白名单
	first := strings.ToUpper(firstKwRe.FindStringSubmatch(stripped)[1])
	switch op {
	case DbOpQuery:
		if first != "SELECT" && first != "WITH" {
			return fmt.Errorf("query template must start with SELECT or WITH, got %s", first)
		}
	case DbOpExec:
		if first != "INSERT" && first != "UPDATE" && first != "DELETE" {
			return fmt.Errorf("exec template must start with INSERT/UPDATE/DELETE, got %s", first)
		}
	default:
		return fmt.Errorf("unknown db_op: %s", op)
	}

	// 4) 多语句拒绝（去掉末尾分号后，剩余文本中不能再出现非空白后跟分号的情况）
	body := strings.TrimRight(strings.TrimSpace(stripped), ";")
	if strings.Contains(body, ";") {
		return errors.New("multiple statements are not allowed")
	}

	return nil
}

// stripStringLiterals 把 '...' 和 "..." 字符串字面量替换为空字符串，
// 便于注释/关键字扫描不被字面量内容误伤。简单状态机，支持 '' 转义。
func stripStringLiterals(s string) string {
	var b strings.Builder
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inSingle:
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++ // SQL 字符串内 '' 转义
					continue
				}
				inSingle = false
				b.WriteByte('\'')
				b.WriteByte('\'')
			}
		case inDouble:
			if c == '"' {
				inDouble = false
				b.WriteByte('"')
				b.WriteByte('"')
			}
		default:
			if c == '\'' {
				inSingle = true
				b.WriteByte('\'')
				b.WriteByte('\'')
			} else if c == '"' {
				inDouble = true
				b.WriteByte('"')
				b.WriteByte('"')
			} else {
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}
```

- [ ] **Step 4: 运行测试，确认全部 PASS**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./pkg/sqltpl/ -run TestValidate -v`
Expected: 全部 PASS

- [ ] **Step 5: 提交**

```bash
git add pkg/sqltpl/validator.go pkg/sqltpl/validator_test.go
git commit -m "feat(sqltpl): SQL 静态校验器（首关键字+黑名单+多语句+注释）"
```

---

## Task 4: 参数 schema 校验 + 命名参数绑定（binder.go）

**type**: backend-logic
**Files:**
- Create: `pkg/sqltpl/binder.go`
- Create: `pkg/sqltpl/binder_test.go`

实现 spec §5.1 的参数 schema 校验，把客户端 raw map 转成 `[]sql.NamedArg`，同时返回脱敏副本用于审计。

- [ ] **Step 1: 写测试用例（先红）**

```go
// pkg/sqltpl/binder_test.go
package sqltpl

import (
	"database/sql"
	"reflect"
	"testing"
)

func mustFloat(v float64) *float64 { return &v }
func mustInt(v int) *int           { return &v }

func TestBindParams_HappyPath(t *testing.T) {
	specs := []ParamSpec{
		{Name: "days", Type: "int", Required: true, Min: mustFloat(1), Max: mustFloat(365)},
		{Name: "n", Type: "int", Required: false, Default: 20.0, Max: mustFloat(1000)},
	}
	args, redacted, err := BindParams(specs, map[string]interface{}{"days": 7.0})
	if err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
	if len(args) != 2 {
		t.Fatalf("want 2 args, got %d", len(args))
	}
	// days=7, n=20 (default)
	want := map[string]interface{}{"days": int64(7), "n": int64(20)}
	got := map[string]interface{}{}
	for _, a := range args {
		got[a.Name] = a.Value
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args mismatch: got %v want %v", got, want)
	}
	if redacted["days"] != int64(7) {
		t.Fatalf("redacted days mismatch: %v", redacted)
	}
}

func TestBindParams_MissingRequired(t *testing.T) {
	specs := []ParamSpec{{Name: "id", Type: "int", Required: true}}
	if _, _, err := BindParams(specs, map[string]interface{}{}); err == nil {
		t.Fatal("应报缺失必填")
	}
}

func TestBindParams_OutOfRange(t *testing.T) {
	specs := []ParamSpec{{Name: "n", Type: "int", Required: true, Max: mustFloat(10)}}
	if _, _, err := BindParams(specs, map[string]interface{}{"n": 100.0}); err == nil {
		t.Fatal("应报超出范围")
	}
}

func TestBindParams_StringMaxLength(t *testing.T) {
	specs := []ParamSpec{{Name: "s", Type: "string", Required: true, MaxLength: mustInt(3)}}
	if _, _, err := BindParams(specs, map[string]interface{}{"s": "abcd"}); err == nil {
		t.Fatal("应报超长")
	}
}

func TestBindParams_TypeMismatch(t *testing.T) {
	specs := []ParamSpec{{Name: "n", Type: "int", Required: true}}
	if _, _, err := BindParams(specs, map[string]interface{}{"n": "abc"}); err == nil {
		t.Fatal("应报类型不匹配")
	}
}

func TestBindParams_SensitiveRedaction(t *testing.T) {
	specs := []ParamSpec{{Name: "key", Type: "string", Required: true, Sensitive: true}}
	args, redacted, err := BindParams(specs, map[string]interface{}{"key": "sk-secret"})
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	// SQL 实参保留真值
	if args[0].Value.(string) != "sk-secret" {
		t.Fatalf("sql arg should keep real value, got %v", args[0].Value)
	}
	// 脱敏副本变成 ***
	if redacted["key"] != "***" {
		t.Fatalf("redacted key should be ***, got %v", redacted["key"])
	}
}

func TestBindParams_UnknownFieldRejected(t *testing.T) {
	specs := []ParamSpec{{Name: "id", Type: "int", Required: true}}
	_, _, err := BindParams(specs, map[string]interface{}{"id": 1.0, "extra": "x"})
	if err == nil {
		t.Fatal("schema 外的字段应被拒绝")
	}
}

func TestBindParams_BoolType(t *testing.T) {
	specs := []ParamSpec{{Name: "enabled", Type: "bool", Required: true}}
	args, _, err := BindParams(specs, map[string]interface{}{"enabled": true})
	if err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	if args[0].Value.(bool) != true {
		t.Fatalf("want true, got %v", args[0].Value)
	}
	_ = sql.Named // 引用 sql 以避免 unused import
}

func TestBindParams_TimestampType(t *testing.T) {
	specs := []ParamSpec{{Name: "t", Type: "timestamp", Required: true}}
	_, _, err := BindParams(specs, map[string]interface{}{"t": "2026-05-25T10:00:00Z"})
	if err != nil {
		t.Fatalf("expected ISO8601 to parse: %v", err)
	}
}
```

- [ ] **Step 2: 运行测试，确认全部 FAIL**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./pkg/sqltpl/ -run TestBindParams -v`
Expected: 编译失败 `undefined: BindParams`

- [ ] **Step 3: 实现 `pkg/sqltpl/binder.go`**

```go
package sqltpl

import (
	"database/sql"
	"fmt"
	"time"
)

// BindParams 校验并绑定参数。
// 返回：
//   - args: GORM 可直接展开的 sql.NamedArg 列表（注意 GORM v2 的 db.Raw 接受 sql.NamedArg）
//   - redacted: 脱敏后的 map（敏感字段值替换为 "***"），用于审计日志
//   - err: 校验失败原因
func BindParams(specs []ParamSpec, raw map[string]interface{}) ([]sql.NamedArg, map[string]interface{}, error) {
	known := map[string]struct{}{}
	for _, s := range specs {
		known[s.Name] = struct{}{}
	}
	for k := range raw {
		if _, ok := known[k]; !ok {
			return nil, nil, fmt.Errorf("unknown parameter: %s", k)
		}
	}

	args := make([]sql.NamedArg, 0, len(specs))
	redacted := make(map[string]interface{}, len(specs))

	for _, s := range specs {
		v, present := raw[s.Name]
		if !present {
			if s.Required {
				return nil, nil, fmt.Errorf("missing required parameter: %s", s.Name)
			}
			if s.Default == nil {
				continue // 不必填且无默认 → 不传
			}
			v = s.Default
		}

		converted, err := coerceValue(s, v)
		if err != nil {
			return nil, nil, fmt.Errorf("param %q: %v", s.Name, err)
		}

		args = append(args, sql.Named(s.Name, converted))
		if s.Sensitive {
			redacted[s.Name] = "***"
		} else {
			redacted[s.Name] = converted
		}
	}

	return args, redacted, nil
}

// coerceValue 把 JSON 反序列化后的 interface{} 强类型转换并校验范围。
// JSON 数字默认是 float64，需要按 spec.Type 转回正确类型。
func coerceValue(s ParamSpec, v interface{}) (interface{}, error) {
	switch s.Type {
	case "int", "int64":
		f, ok := toFloat(v)
		if !ok {
			return nil, fmt.Errorf("expected int, got %T", v)
		}
		if f != float64(int64(f)) {
			return nil, fmt.Errorf("expected integer, got %v", v)
		}
		if err := checkRange(s, f); err != nil {
			return nil, err
		}
		return int64(f), nil
	case "float":
		f, ok := toFloat(v)
		if !ok {
			return nil, fmt.Errorf("expected float, got %T", v)
		}
		if err := checkRange(s, f); err != nil {
			return nil, err
		}
		return f, nil
	case "string":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("expected string, got %T", v)
		}
		if s.MaxLength != nil && len(str) > *s.MaxLength {
			return nil, fmt.Errorf("string too long: %d > %d", len(str), *s.MaxLength)
		}
		return str, nil
	case "bool":
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("expected bool, got %T", v)
		}
		return b, nil
	case "timestamp":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("expected ISO8601 string, got %T", v)
		}
		t, err := time.Parse(time.RFC3339, str)
		if err != nil {
			return nil, fmt.Errorf("invalid timestamp: %v", err)
		}
		return t, nil
	default:
		return nil, fmt.Errorf("unknown type: %s", s.Type)
	}
}

func toFloat(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	}
	return 0, false
}

func checkRange(s ParamSpec, f float64) error {
	if s.Min != nil && f < *s.Min {
		return fmt.Errorf("value %v below min %v", f, *s.Min)
	}
	if s.Max != nil && f > *s.Max {
		return fmt.Errorf("value %v above max %v", f, *s.Max)
	}
	return nil
}
```

- [ ] **Step 4: 运行测试，全部 PASS**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./pkg/sqltpl/ -v`
Expected: 全部 PASS（包括 Task 3 的 validator 测试）

- [ ] **Step 5: 提交**

```bash
git add pkg/sqltpl/binder.go pkg/sqltpl/binder_test.go
git commit -m "feat(sqltpl): 参数 schema 校验 + sql.Named 绑定 + 敏感参数脱敏"
```

---

## Task 5: SqlTemplate GORM 模型 + CRUD

**type**: backend-logic
**Files:**
- Create: `model/sql_template.go`
- Modify: `model/main.go:266`（AutoMigrate 列表加 `&SqlTemplate{}`）

- [ ] **Step 1: 创建 `model/sql_template.go`**

```go
package model

import (
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// SqlTemplate 命名 SQL 模板（参见 docs/superpowers/specs/2026-05-25-admin-sql-template-executor-design.md）
type SqlTemplate struct {
	Id            int    `json:"id" gorm:"primaryKey"`
	Name          string `json:"name" gorm:"type:varchar(128);uniqueIndex;not null"`
	DbOp          string `json:"db_op" gorm:"type:varchar(8);not null"`
	SqlText       string `json:"sql_text" gorm:"type:text;not null"`
	ParamsSchema  string `json:"params_schema" gorm:"type:text;not null;default:'[]'"`
	Description   string `json:"description" gorm:"type:varchar(512);default:''"`
	MinRole       int    `json:"min_role" gorm:"default:10"`
	AllowedIPs    string `json:"allowed_ips" gorm:"type:text;default:'[]'"`
	Enabled       bool   `json:"enabled" gorm:"index;default:true"`
	MaxRows       int    `json:"max_rows" gorm:"default:1000"`
	TimeoutMs     int    `json:"timeout_ms" gorm:"default:5000"`
	CreatedBy     int    `json:"created_by" gorm:"default:0"`
	UpdatedBy     int    `json:"updated_by" gorm:"default:0"`
	CreatedAt     int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt     int64  `json:"updated_at" gorm:"bigint;index"`
}

// 显式表名以避免 GORM 复数化（与项目其他模型保持一致风格）
func (SqlTemplate) TableName() string { return "sql_templates" }

// BeforeCreate / BeforeUpdate 自动维护毫秒时间戳
func (t *SqlTemplate) BeforeCreate(_ *gorm.DB) error {
	now := common.GetTimestamp() * 1000 // common.GetTimestamp() 返回秒；统一毫秒
	if t.CreatedAt == 0 {
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	return nil
}

func (t *SqlTemplate) BeforeUpdate(_ *gorm.DB) error {
	t.UpdatedAt = common.GetTimestamp() * 1000
	return nil
}

// GetAllSqlTemplates 取出所有模板（含 disabled），用于启动加载
func GetAllSqlTemplates() ([]*SqlTemplate, error) {
	var rows []*SqlTemplate
	if err := DB.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// GetSqlTemplateByName 按 name 取
func GetSqlTemplateByName(name string) (*SqlTemplate, error) {
	var t SqlTemplate
	if err := DB.Where("name = ?", name).First(&t).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

// GetMaxSqlTemplateUpdatedAt 用于无 Redis 模式的兜底 reload 检查
func GetMaxSqlTemplateUpdatedAt() (int64, error) {
	var maxAt int64
	err := DB.Model(&SqlTemplate{}).Select("COALESCE(MAX(updated_at), 0)").Row().Scan(&maxAt)
	return maxAt, err
}

// UpsertSqlTemplate 创建或更新（按 name），返回创建/更新后的记录
func UpsertSqlTemplate(t *SqlTemplate) error {
	if t.Name == "" {
		return errors.New("template name is required")
	}
	var existing SqlTemplate
	err := DB.Where("name = ?", t.Name).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return DB.Create(t).Error
	}
	if err != nil {
		return err
	}
	t.Id = existing.Id
	t.CreatedAt = existing.CreatedAt
	t.CreatedBy = existing.CreatedBy
	return DB.Save(t).Error
}

// DeleteSqlTemplateByName 按 name 删除
func DeleteSqlTemplateByName(name string) error {
	return DB.Where("name = ?", name).Delete(&SqlTemplate{}).Error
}

// 实施时：本文件不需要 time import，删除上面 import 块的 "time" 行即可
```

- [ ] **Step 2: 修改 `model/main.go` AutoMigrate 列表**

定位 `model/main.go:266` 的 `DB.AutoMigrate(...)` 调用，**在 `&PerfMetric{},` 之后、闭合 `)` 之前** 添加：

```go
		&SqlTemplate{},
		&SqlExecLog{},
```

（`&SqlExecLog{}` 由 Task 6 创建。Task 5 只先添加 `&SqlTemplate{}`，并在闭合括号后追加注释 `// Task 6 will add SqlExecLog`，避免 Task 5 单独跑时编译失败。**当 Task 6 提交时一并补上 SqlExecLog**。）

- [ ] **Step 3: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 无错误

- [ ] **Step 4: 提交**

```bash
git add model/sql_template.go model/main.go
git commit -m "feat(model): SqlTemplate 模型 + CRUD + AutoMigrate"
```

---

## Task 6: SqlExecLog 模型 + 写入 + 清理

**type**: backend-logic
**Files:**
- Create: `model/sql_exec_log.go`
- Modify: `model/main.go`（AutoMigrate 加 `&SqlExecLog{}`，并在 `migrateDB()` 末尾添加清理调度调用）

- [ ] **Step 1: 创建 `model/sql_exec_log.go`**

```go
package model

import (
	"github.com/QuantumNous/new-api/common"
)

// SqlExecLog 审计日志
type SqlExecLog struct {
	Id               int64  `json:"id" gorm:"primaryKey"`
	TemplateName     string `json:"template_name" gorm:"type:varchar(128);index"`
	DbOp             string `json:"db_op" gorm:"type:varchar(8)"`
	ParamsJSON       string `json:"params_json" gorm:"type:text"`
	ExecutorUserID   int    `json:"executor_user_id" gorm:"index"`
	ExecutorUsername string `json:"executor_username" gorm:"type:varchar(64)"`
	SourceIP         string `json:"source_ip" gorm:"type:varchar(64);index"`
	Status           string `json:"status" gorm:"type:varchar(16);index"`
	RowCount         int    `json:"row_count"`
	ErrorMsg         string `json:"error_msg" gorm:"type:varchar(512)"`
	DurationMs       int    `json:"duration_ms"`
	CreatedAt        int64  `json:"created_at" gorm:"bigint;index"`
}

func (SqlExecLog) TableName() string { return "sql_exec_logs" }

// 状态常量
const (
	SqlExecStatusSuccess         = "success"
	SqlExecStatusForbidden       = "forbidden"
	SqlExecStatusValidationError = "validation_error"
	SqlExecStatusSqlError        = "sql_error"
	SqlExecStatusTimeout         = "timeout"
)

// CreateSqlExecLog 写一条审计日志，自动填 created_at
func CreateSqlExecLog(l *SqlExecLog) error {
	if l.CreatedAt == 0 {
		l.CreatedAt = common.GetTimestamp() * 1000
	}
	// error_msg 截断到 512 字符
	if len(l.ErrorMsg) > 512 {
		l.ErrorMsg = l.ErrorMsg[:509] + "..."
	}
	return DB.Create(l).Error
}

// SearchSqlExecLogs 分页查询审计日志（admin 用）
func SearchSqlExecLogs(filter SqlExecLogFilter, offset, limit int) ([]*SqlExecLog, int64, error) {
	tx := DB.Model(&SqlExecLog{})
	if filter.TemplateName != "" {
		tx = tx.Where("template_name = ?", filter.TemplateName)
	}
	if filter.UserID > 0 {
		tx = tx.Where("executor_user_id = ?", filter.UserID)
	}
	if filter.Status != "" {
		tx = tx.Where("status = ?", filter.Status)
	}
	if filter.StartMs > 0 {
		tx = tx.Where("created_at >= ?", filter.StartMs)
	}
	if filter.EndMs > 0 {
		tx = tx.Where("created_at <= ?", filter.EndMs)
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []*SqlExecLog
	if err := tx.Order("created_at DESC").Offset(offset).Limit(limit).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// SqlExecLogFilter 查询过滤条件
type SqlExecLogFilter struct {
	TemplateName string
	UserID       int
	Status       string
	StartMs      int64
	EndMs        int64
}

// PurgeOldSqlExecLogs 删除 cutoffMs 之前的审计日志
func PurgeOldSqlExecLogs(cutoffMs int64) (int64, error) {
	res := DB.Where("created_at < ?", cutoffMs).Delete(&SqlExecLog{})
	return res.RowsAffected, res.Error
}
```

- [ ] **Step 2: 修改 `model/main.go` 把 `&SqlExecLog{}` 加入 `AutoMigrate`**

把 Task 5 加的 `&SqlTemplate{},` 紧接行下追加：

```go
		&SqlExecLog{},
```

- [ ] **Step 3: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 无错误

- [ ] **Step 4: 提交**

```bash
git add model/sql_exec_log.go model/main.go
git commit -m "feat(model): SqlExecLog 审计日志模型 + CRUD"
```

---

## Task 7: 模板服务 — 内存缓存

**type**: backend-logic
**Files:**
- Create: `service/sql_template.go`
- Create: `service/sql_template_test.go`

不含 Redis pub/sub（Task 8 加），先把缓存基础打牢。

- [ ] **Step 1: 写测试用例（先红）**

```go
// service/sql_template_test.go
package service

import (
	"testing"

	"github.com/QuantumNous/new-api/pkg/sqltpl"
)

func TestTemplateCache_GetAfterSet(t *testing.T) {
	c := newTemplateCache()
	tpl := &sqltpl.Template{Name: "x", Enabled: true, DbOp: sqltpl.DbOpQuery, SQLText: "SELECT 1"}
	c.set(tpl)
	got, ok := c.get("x")
	if !ok || got.Name != "x" {
		t.Fatalf("get after set failed: %v %v", got, ok)
	}
}

func TestTemplateCache_GetReturnsFalseWhenDisabled(t *testing.T) {
	c := newTemplateCache()
	tpl := &sqltpl.Template{Name: "x", Enabled: false}
	c.set(tpl)
	if _, ok := c.get("x"); ok {
		t.Fatalf("disabled template should not be returned by get")
	}
}

func TestTemplateCache_DeleteRemoves(t *testing.T) {
	c := newTemplateCache()
	c.set(&sqltpl.Template{Name: "x", Enabled: true})
	c.delete("x")
	if _, ok := c.get("x"); ok {
		t.Fatalf("deleted template should not exist")
	}
}

func TestTemplateCache_ReplaceAllAtomic(t *testing.T) {
	c := newTemplateCache()
	c.set(&sqltpl.Template{Name: "old", Enabled: true})
	c.replaceAll([]*sqltpl.Template{
		{Name: "new1", Enabled: true},
		{Name: "new2", Enabled: true},
	})
	if _, ok := c.get("old"); ok {
		t.Fatalf("old should be evicted by replaceAll")
	}
	if _, ok := c.get("new1"); !ok {
		t.Fatalf("new1 should exist")
	}
}
```

- [ ] **Step 2: 运行测试，FAIL**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./service/ -run TestTemplateCache -v`
Expected: 编译失败 `undefined: newTemplateCache`

- [ ] **Step 3: 实现 `service/sql_template.go`（缓存部分）**

```go
package service

import (
	"errors"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/sqltpl"
)

// templateCache 进程内 SQL 模板缓存，受 RWMutex 保护。
// disabled 的模板也存在 map 中（便于 ReloadByName 增量更新），但 get() 会过滤。
type templateCache struct {
	mu    sync.RWMutex
	items map[string]*sqltpl.Template
}

func newTemplateCache() *templateCache {
	return &templateCache{items: make(map[string]*sqltpl.Template)}
}

func (c *templateCache) get(name string) (*sqltpl.Template, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	t, ok := c.items[name]
	if !ok || !t.Enabled {
		return nil, false
	}
	return t, true
}

func (c *templateCache) set(t *sqltpl.Template) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items[t.Name] = t
}

func (c *templateCache) delete(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.items, name)
}

func (c *templateCache) replaceAll(list []*sqltpl.Template) {
	m := make(map[string]*sqltpl.Template, len(list))
	for _, t := range list {
		m[t.Name] = t
	}
	c.mu.Lock()
	c.items = m
	c.mu.Unlock()
}

// 全局缓存（包级）
var globalTemplateCache = newTemplateCache()

// GetTemplate 对外暴露的"按 name 取启用模板"接口
func GetTemplate(name string) (*sqltpl.Template, bool) {
	return globalTemplateCache.get(name)
}

// modelToInMemory 把 GORM 模型转成内存结构（解析 JSON 字段）
func modelToInMemory(m *model.SqlTemplate) (*sqltpl.Template, error) {
	if m == nil {
		return nil, errors.New("nil template")
	}
	var params []sqltpl.ParamSpec
	if m.ParamsSchema != "" {
		if err := common.UnmarshalJsonStr(m.ParamsSchema, &params); err != nil {
			return nil, err
		}
	}
	var ips []string
	if m.AllowedIPs != "" {
		if err := common.UnmarshalJsonStr(m.AllowedIPs, &ips); err != nil {
			return nil, err
		}
	}
	return &sqltpl.Template{
		Name:        m.Name,
		DbOp:        sqltpl.DbOp(m.DbOp),
		SQLText:     m.SqlText,
		Params:      params,
		Description: m.Description,
		MinRole:     m.MinRole,
		AllowedIPs:  ips,
		Enabled:     m.Enabled,
		MaxRows:     m.MaxRows,
		TimeoutMs:   m.TimeoutMs,
	}, nil
}

// LoadAllTemplatesFromDB 启动时全量加载
func LoadAllTemplatesFromDB() error {
	rows, err := model.GetAllSqlTemplates()
	if err != nil {
		return err
	}
	list := make([]*sqltpl.Template, 0, len(rows))
	for _, r := range rows {
		t, err := modelToInMemory(r)
		if err != nil {
			common.SysLog("sql_template: skip invalid template " + r.Name + ": " + err.Error())
			continue
		}
		list = append(list, t)
	}
	globalTemplateCache.replaceAll(list)
	common.SysLog("sql_template: loaded " + intToStr(len(list)) + " templates")
	return nil
}

// ReloadTemplateByName 按 name 从 DB 拉一次刷新缓存
func ReloadTemplateByName(name string) error {
	row, err := model.GetSqlTemplateByName(name)
	if err != nil {
		return err
	}
	t, err := modelToInMemory(row)
	if err != nil {
		return err
	}
	globalTemplateCache.set(t)
	return nil
}

// EvictTemplateByName 从缓存删除（DB 里也已经删了）
func EvictTemplateByName(name string) {
	globalTemplateCache.delete(name)
}

func intToStr(n int) string {
	// 避免引入 strconv 仅为这一处使用
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
```

- [ ] **Step 4: 运行测试 PASS**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./service/ -run TestTemplateCache -v`
Expected: 全部 PASS

- [ ] **Step 5: 提交**

```bash
git add service/sql_template.go service/sql_template_test.go
git commit -m "feat(service): SQL 模板内存缓存 + 启动加载"
```

---

## Task 8: Redis pub/sub 广播 + 60 秒兜底 reload

**type**: backend-logic
**Files:**
- Modify: `service/sql_template.go`（追加 publish/subscribe 函数 + 兜底 goroutine）

- [ ] **Step 1: 追加 pub/sub 代码到 `service/sql_template.go` 末尾**

```go
import (
	"context"
	"encoding/json" // ⚠️ 例外：Redis 消息体 marshal/unmarshal 是底层协议，不走业务 JSON。
	                // 仍需在 PR 评审中确认是否换成 common.Marshal —— 设计上倾向用 common.Marshal 保持一致。
	"time"
	// 已有 imports 保留
)

const (
	sqlTemplateInvalidateChannel = "new-api:sql_templates:invalidate"
	sqlTemplateReloadInterval    = 60 * time.Second
)

type invalidateMsg struct {
	Name   string `json:"name"`
	Action string `json:"action"` // "upsert" | "delete"
}

// PublishTemplateInvalidation 推送一条失效消息到 Redis；无 Redis 时是 no-op。
// 调用方在 DB 写成功后立即调用。
func PublishTemplateInvalidation(name, action string) {
	if !common.RedisEnabled || common.RDB == nil {
		return
	}
	payload, err := common.Marshal(&invalidateMsg{Name: name, Action: action})
	if err != nil {
		common.SysLog("sql_template: publish marshal failed: " + err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := common.RDB.Publish(ctx, sqlTemplateInvalidateChannel, payload).Err(); err != nil {
		common.SysLog("sql_template: publish failed: " + err.Error())
	}
}

// StartTemplateInvalidationSubscriber 启动后台订阅 + 兜底 reload goroutine。
// 在 main.go 启动流程中调用一次（在 LoadAllTemplatesFromDB 之后）。
func StartTemplateInvalidationSubscriber() {
	// 兜底 60s 全量 reload（无 Redis 也跑）
	go func() {
		ticker := time.NewTicker(sqlTemplateReloadInterval)
		defer ticker.Stop()
		var lastSeenMax int64
		for range ticker.C {
			cur, err := model.GetMaxSqlTemplateUpdatedAt()
			if err != nil {
				common.SysLog("sql_template: max(updated_at) check failed: " + err.Error())
				continue
			}
			if cur != lastSeenMax {
				if err := LoadAllTemplatesFromDB(); err != nil {
					common.SysLog("sql_template: fallback reload failed: " + err.Error())
				}
				lastSeenMax = cur
			}
		}
	}()

	// Redis 订阅
	if !common.RedisEnabled || common.RDB == nil {
		common.SysLog("sql_template: redis disabled, fallback reload only")
		return
	}
	go func() {
		ctx := context.Background()
		pubsub := common.RDB.Subscribe(ctx, sqlTemplateInvalidateChannel)
		defer pubsub.Close()
		ch := pubsub.Channel()
		for msg := range ch {
			var m invalidateMsg
			if err := common.UnmarshalJsonStr(msg.Payload, &m); err != nil {
				common.SysLog("sql_template: invalidation unmarshal failed: " + err.Error())
				continue
			}
			switch m.Action {
			case "delete":
				EvictTemplateByName(m.Name)
			case "upsert":
				if err := ReloadTemplateByName(m.Name); err != nil {
					common.SysLog("sql_template: reload after invalidation failed: " + err.Error())
				}
			default:
				common.SysLog("sql_template: unknown invalidation action: " + m.Action)
			}
		}
	}()
}

// 抑制 unused-import 警告（json 仅在注释中提到，实际未使用）
var _ = json.Valid
```

实际写代码时移除 `encoding/json` 这个 import（上面注释里说明保留 `common.Marshal`）。改写为以下精简版：

```go
// 真正提交的 import 块（替换上面 json 那行）
import (
	"context"
	"time"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/sqltpl"
	// 删除 encoding/json
)
```

并删除最末的 `var _ = json.Valid`。

- [ ] **Step 2: 在 `model/main.go` 启动流程中接入**

在 `migrateDB()` 函数 `AutoMigrate` 成功之后、文件后续启动调用之前，加上：

```go
// (model/main.go, migrateDB 内部)
if err := service.LoadAllTemplatesFromDB(); err != nil {
	common.SysLog("sql_template: initial load failed: " + err.Error())
}
service.StartTemplateInvalidationSubscriber()
```

⚠️ `model` 包不能直接 import `service`（会循环依赖）。改为：在 `main.go`（项目根 `main.go`）的 `setupCommon()` 之后、`router.SetRouter()` 之前调用。具体行号在执行时定位 `main.go` 中 `model.InitDB` 调用之后插入。

- [ ] **Step 3: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 无错误

- [ ] **Step 4: 提交**

```bash
git add service/sql_template.go main.go
git commit -m "feat(service): SQL 模板 Redis pub/sub 广播 + 60s 兜底 reload"
```

---

## Task 9: 系统配置（system option） — 总开关 + 全局白名单

**type**: backend-logic
**Files:**
- Create: `setting/system_setting/sql_exec.go`
- Modify: `model/option.go`（在 `InitOptionMap` 内注册新键 + 在 option update 处理处加 case）
- Modify: `common/constants.go` 或新建 `common/sql_exec_settings.go` 存放变量

按项目现有模式（参考 `common.PasswordLoginEnabled` 等），option 的真值存进 `common` 包级变量，由 `option.UpdateOption` 反射式读出。

- [ ] **Step 1: 创建 `setting/system_setting/sql_exec.go`**

```go
package system_setting

import (
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// SQL 执行接口的全局配置。
// 这些变量被 model.InitOptionMap 初始化，被 option.UpdateOption 同步更新。
var (
	SqlExecEnabled            = false
	SqlExecGlobalAllowedIPs   = []string{} // CIDR 列表
	SqlExecMaxRowsHardLimit   = 10000
	SqlExecLogRetentionDays   = 90
)

// SyncSqlExecEnabled 由 option.UpdateOption 调用
func SyncSqlExecEnabled(val string) {
	SqlExecEnabled, _ = strconv.ParseBool(val)
}

func SyncSqlExecGlobalAllowedIPs(val string) {
	SqlExecGlobalAllowedIPs = parseCsvList(val)
}

func SyncSqlExecMaxRowsHardLimit(val string) {
	if n, err := strconv.Atoi(val); err == nil && n > 0 {
		SqlExecMaxRowsHardLimit = n
	}
}

func SyncSqlExecLogRetentionDays(val string) {
	if n, err := strconv.Atoi(val); err == nil && n > 0 {
		SqlExecLogRetentionDays = n
	}
}

func parseCsvList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return []string{}
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

var _ = common.RedisEnabled // 防 unused-import
```

- [ ] **Step 2: 在 `model/option.go` 的 `InitOptionMap` 函数末尾注册键**

定位 `model/option.go:30` 附近 `InitOptionMap()`，在锁内 `common.OptionMap[...]` 的最后一批之后添加：

```go
common.OptionMap["SqlExecEnabled"] = strconv.FormatBool(system_setting.SqlExecEnabled)
common.OptionMap["SqlExecGlobalAllowedIPs"] = strings.Join(system_setting.SqlExecGlobalAllowedIPs, ",")
common.OptionMap["SqlExecMaxRowsHardLimit"] = strconv.Itoa(system_setting.SqlExecMaxRowsHardLimit)
common.OptionMap["SqlExecLogRetentionDays"] = strconv.Itoa(system_setting.SqlExecLogRetentionDays)
```

并在 `model/option.go` 顶部 import 中添加 `"github.com/QuantumNous/new-api/setting/system_setting"`。

- [ ] **Step 3: 在 option update 处理处加 case**

定位 `model/option.go` 中 `UpdateOption(key, value)`（或 `updateOptionMap`）函数，在 switch/if 链中追加：

```go
case "SqlExecEnabled":
	system_setting.SyncSqlExecEnabled(value)
case "SqlExecGlobalAllowedIPs":
	system_setting.SyncSqlExecGlobalAllowedIPs(value)
case "SqlExecMaxRowsHardLimit":
	system_setting.SyncSqlExecMaxRowsHardLimit(value)
case "SqlExecLogRetentionDays":
	system_setting.SyncSqlExecLogRetentionDays(value)
```

实施时先 `grep -n 'PasswordLoginEnabled' model/option.go` 找到它的 case，参考其形式。

- [ ] **Step 4: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 无错误

- [ ] **Step 5: 提交**

```bash
git add setting/system_setting/sql_exec.go model/option.go
git commit -m "feat(setting): SQL 执行接口的 system option（总开关+全局白名单）"
```

---

## Task 10: 全局 IP 白名单中间件

**type**: backend-logic
**Files:**
- Create: `middleware/sql_ip_whitelist.go`
- Create: `middleware/sql_ip_whitelist_test.go`

- [ ] **Step 1: 写测试用例（先红）**

```go
// middleware/sql_ip_whitelist_test.go
package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

func TestSqlIPWhitelist_AllowsListedIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	system_setting.SqlExecEnabled = true
	system_setting.SqlExecGlobalAllowedIPs = []string{"1.2.3.0/24"}
	r := gin.New()
	r.Use(SqlIPWhitelist())
	r.GET("/x", func(c *gin.Context) { c.Status(200) })

	req := httptest.NewRequest("GET", "/x", nil)
	req.RemoteAddr = "1.2.3.4:12345"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d", rec.Code)
	}
}

func TestSqlIPWhitelist_RejectsUnlistedIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	system_setting.SqlExecEnabled = true
	system_setting.SqlExecGlobalAllowedIPs = []string{"1.2.3.0/24"}
	r := gin.New()
	r.Use(SqlIPWhitelist())
	r.GET("/x", func(c *gin.Context) { c.Status(200) })

	req := httptest.NewRequest("GET", "/x", nil)
	req.RemoteAddr = "9.9.9.9:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("want 403, got %d", rec.Code)
	}
}

func TestSqlIPWhitelist_FailsClosedWhenDisabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	system_setting.SqlExecEnabled = false
	system_setting.SqlExecGlobalAllowedIPs = []string{"0.0.0.0/0"}
	r := gin.New()
	r.Use(SqlIPWhitelist())
	r.GET("/x", func(c *gin.Context) { c.Status(200) })

	req := httptest.NewRequest("GET", "/x", nil)
	req.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("disabled feature should 403, got %d", rec.Code)
	}
}

func TestSqlIPWhitelist_RejectsEmptyWhitelist(t *testing.T) {
	gin.SetMode(gin.TestMode)
	system_setting.SqlExecEnabled = true
	system_setting.SqlExecGlobalAllowedIPs = []string{} // 空白名单 = 全拒
	r := gin.New()
	r.Use(SqlIPWhitelist())
	r.GET("/x", func(c *gin.Context) { c.Status(200) })

	req := httptest.NewRequest("GET", "/x", nil)
	req.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("empty whitelist should 403, got %d", rec.Code)
	}
}
```

- [ ] **Step 2: 运行测试 FAIL**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./middleware/ -run TestSqlIPWhitelist -v`
Expected: 编译失败 `undefined: SqlIPWhitelist`

- [ ] **Step 3: 实现 `middleware/sql_ip_whitelist.go`**

```go
package middleware

import (
	"net"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
)

// SqlIPWhitelist 全局 IP 白名单中间件 (fail-closed)。
// 注意：模板级 IP 白名单由 controller 在执行时再做一次校验。
func SqlIPWhitelist() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !system_setting.SqlExecEnabled {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"code":    "feature_disabled",
				"message": "sql exec feature is disabled",
			})
			return
		}
		ipStr := c.ClientIP()
		ip := net.ParseIP(ipStr)
		if ip == nil {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"code":    "ip_forbidden",
				"message": "cannot parse client ip",
			})
			return
		}
		if !common.IsIpInCIDRList(ip, system_setting.SqlExecGlobalAllowedIPs) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success": false,
				"code":    "ip_forbidden",
				"message": "client ip not in global whitelist",
			})
			return
		}
		c.Next()
	}
}
```

- [ ] **Step 4: 运行测试 PASS**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./middleware/ -run TestSqlIPWhitelist -v`
Expected: 全部 PASS

- [ ] **Step 5: 提交**

```bash
git add middleware/sql_ip_whitelist.go middleware/sql_ip_whitelist_test.go
git commit -m "feat(middleware): SQL 接口全局 IP 白名单中间件 (fail-closed)"
```

---

## Task 11: Controller — 执行接口 ExecuteSQL

**type**: backend-logic
**Files:**
- Create: `controller/sql_exec.go`（先写 ExecuteSQL；CRUD/审计查询在后续 step 同文件追加）

- [ ] **Step 1: 创建 `controller/sql_exec.go` 框架 + ExecuteSQL**

```go
package controller

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/sqltpl"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// 请求体
type sqlExecRequest struct {
	Name   string                 `json:"name" binding:"required"`
	Params map[string]interface{} `json:"params"`
}

// 响应 data
type sqlExecQueryData struct {
	Columns    []string        `json:"columns"`
	Rows       [][]interface{} `json:"rows"`
	RowCount   int             `json:"row_count"`
	DurationMs int             `json:"duration_ms"`
	Truncated  bool            `json:"truncated"`
}

type sqlExecExecData struct {
	RowCount   int `json:"row_count"`
	DurationMs int `json:"duration_ms"`
}

// ExecuteSQL POST /api/sql/exec
func ExecuteSQL(c *gin.Context) {
	startedAt := time.Now()

	if !system_setting.SqlExecEnabled {
		writeSqlError(c, http.StatusForbidden, "feature_disabled", "sql exec is disabled", "", nil, startedAt)
		return
	}

	var req sqlExecRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		writeSqlError(c, http.StatusBadRequest, "param_invalid", "bad json: "+err.Error(), "", nil, startedAt)
		return
	}

	tpl, ok := service.GetTemplate(req.Name)
	if !ok {
		writeSqlError(c, http.StatusNotFound, "template_not_found", "template not found or disabled: "+req.Name, req.Name, nil, startedAt)
		return
	}

	// 模板级 IP 校验（白名单为空则继承全局，已被中间件过滤）
	if len(tpl.AllowedIPs) > 0 {
		if !common.IsIpInCIDRList(common.ParseIP(c.ClientIP()), tpl.AllowedIPs) {
			writeSqlError(c, http.StatusForbidden, "ip_forbidden", "ip not allowed for template", req.Name, nil, startedAt)
			return
		}
	}

	// 角色校验
	role := c.GetInt("role")
	if role < tpl.MinRole {
		writeSqlError(c, http.StatusForbidden, "role_forbidden", "role below template min_role", req.Name, nil, startedAt)
		return
	}

	// 参数绑定 + 脱敏
	args, redacted, err := sqltpl.BindParams(tpl.Params, req.Params)
	if err != nil {
		writeSqlError(c, http.StatusBadRequest, "param_invalid", err.Error(), req.Name, nil, startedAt)
		return
	}

	// 二次静态校验（双保险）
	if err := sqltpl.Validate(tpl.SQLText, tpl.DbOp); err != nil {
		writeSqlError(c, http.StatusInternalServerError, "sql_static_invalid", err.Error(), req.Name, redacted, startedAt)
		return
	}

	// 超时上下文
	timeout := time.Duration(tpl.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
	defer cancel()

	// 行数硬上限
	maxRows := tpl.MaxRows
	if maxRows <= 0 || maxRows > system_setting.SqlExecMaxRowsHardLimit {
		maxRows = system_setting.SqlExecMaxRowsHardLimit
	}

	// 把 []sql.NamedArg 转成 GORM 接受的 []interface{}
	gormArgs := make([]interface{}, 0, len(args))
	for _, a := range args {
		gormArgs = append(gormArgs, a)
	}

	switch tpl.DbOp {
	case sqltpl.DbOpQuery:
		executeQuery(c, tpl, gormArgs, ctx, maxRows, redacted, startedAt)
	case sqltpl.DbOpExec:
		executeExec(c, tpl, gormArgs, ctx, redacted, startedAt)
	default:
		writeSqlError(c, http.StatusInternalServerError, "sql_static_invalid", "unknown db_op", req.Name, redacted, startedAt)
	}
}

// executeQuery 走 db.Raw + Rows() 流式扫描，截断到 maxRows
func executeQuery(c *gin.Context, tpl *sqltpl.Template, args []interface{}, ctx context.Context, maxRows int, redacted map[string]interface{}, startedAt time.Time) {
	rows, err := model.DB.WithContext(ctx).Raw(tpl.SQLText, args...).Rows()
	if err != nil {
		status := classifySqlError(ctx, err)
		writeSqlError(c, sqlErrorHTTPStatus(status), sqlErrorCode(status), err.Error(), tpl.Name, redacted, startedAt)
		return
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		writeSqlError(c, http.StatusInternalServerError, "sql_exec_error", err.Error(), tpl.Name, redacted, startedAt)
		return
	}

	out := make([][]interface{}, 0, 64)
	truncated := false
	for rows.Next() {
		if len(out) >= maxRows {
			truncated = true
			break
		}
		holders := make([]interface{}, len(cols))
		ptrs := make([]interface{}, len(cols))
		for i := range holders {
			ptrs[i] = &holders[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			writeSqlError(c, http.StatusInternalServerError, "sql_exec_error", err.Error(), tpl.Name, redacted, startedAt)
			return
		}
		// driver 返回的 []byte 转 string，方便 JSON 序列化
		for i, v := range holders {
			if b, ok := v.([]byte); ok {
				holders[i] = string(b)
			}
		}
		out = append(out, holders)
	}
	if err := rows.Err(); err != nil {
		writeSqlError(c, http.StatusInternalServerError, "sql_exec_error", err.Error(), tpl.Name, redacted, startedAt)
		return
	}

	durationMs := int(time.Since(startedAt).Milliseconds())
	writeSqlAudit(tpl, redacted, c, model.SqlExecStatusSuccess, len(out), "", durationMs)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": sqlExecQueryData{
			Columns:    cols,
			Rows:       out,
			RowCount:   len(out),
			DurationMs: durationMs,
			Truncated:  truncated,
		},
	})
}

// executeExec 走 db.Exec
func executeExec(c *gin.Context, tpl *sqltpl.Template, args []interface{}, ctx context.Context, redacted map[string]interface{}, startedAt time.Time) {
	res := model.DB.WithContext(ctx).Exec(tpl.SQLText, args...)
	if res.Error != nil {
		status := classifySqlError(ctx, res.Error)
		writeSqlError(c, sqlErrorHTTPStatus(status), sqlErrorCode(status), res.Error.Error(), tpl.Name, redacted, startedAt)
		return
	}
	durationMs := int(time.Since(startedAt).Milliseconds())
	writeSqlAudit(tpl, redacted, c, model.SqlExecStatusSuccess, int(res.RowsAffected), "", durationMs)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": sqlExecExecData{
			RowCount:   int(res.RowsAffected),
			DurationMs: durationMs,
		},
	})
}

func classifySqlError(ctx context.Context, err error) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return model.SqlExecStatusTimeout
	}
	return model.SqlExecStatusSqlError
}

func sqlErrorHTTPStatus(status string) int {
	switch status {
	case model.SqlExecStatusTimeout:
		return http.StatusGatewayTimeout
	case model.SqlExecStatusForbidden:
		return http.StatusForbidden
	case model.SqlExecStatusValidationError:
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func sqlErrorCode(status string) string {
	switch status {
	case model.SqlExecStatusTimeout:
		return "sql_timeout"
	default:
		return "sql_exec_error"
	}
}

// writeSqlError 写错误响应 + 审计日志
func writeSqlError(c *gin.Context, http_ int, code, msg, tplName string, redacted map[string]interface{}, startedAt time.Time) {
	durationMs := int(time.Since(startedAt).Milliseconds())
	auditStatus := model.SqlExecStatusValidationError
	switch code {
	case "ip_forbidden", "role_forbidden", "feature_disabled":
		auditStatus = model.SqlExecStatusForbidden
	case "sql_timeout":
		auditStatus = model.SqlExecStatusTimeout
	case "sql_exec_error", "sql_static_invalid":
		auditStatus = model.SqlExecStatusSqlError
	}

	writeAuditByName(tplName, redacted, c, auditStatus, 0, msg, durationMs)
	c.AbortWithStatusJSON(http_, gin.H{
		"success": false,
		"code":    code,
		"message": msg,
	})
}

// writeSqlAudit 成功路径的审计写入（异步）
func writeSqlAudit(tpl *sqltpl.Template, redacted map[string]interface{}, c *gin.Context, status string, rowCount int, errMsg string, durationMs int) {
	writeAuditByName(tpl.Name, redacted, c, status, rowCount, errMsg, durationMs)
}

func writeAuditByName(tplName string, redacted map[string]interface{}, c *gin.Context, status string, rowCount int, errMsg string, durationMs int) {
	uid := c.GetInt("id")
	uname, _ := c.Get("username")
	unameStr, _ := uname.(string)

	paramsJSON := "{}"
	if redacted != nil {
		if b, err := common.Marshal(redacted); err == nil {
			paramsJSON = string(b)
		}
	}

	logRow := &model.SqlExecLog{
		TemplateName:     tplName,
		ParamsJSON:       paramsJSON,
		ExecutorUserID:   uid,
		ExecutorUsername: unameStr,
		SourceIP:         c.ClientIP(),
		Status:           status,
		RowCount:         rowCount,
		ErrorMsg:         errMsg,
		DurationMs:       durationMs,
	}

	common.SysLog("[sql-exec] template=" + tplName + " user=" + unameStr + " ip=" + c.ClientIP() + " status=" + status)

	common.SafeGoroutine(func() {
		if err := model.CreateSqlExecLog(logRow); err != nil {
			common.SysLog("sql_exec_log: write failed: " + err.Error())
		}
	})
	_ = sql.Named // 防 unused-import
}
```

⚠️ 实施时检查 `common.SafeGoroutine` 是否存在；若没有，改用 `gopool.Go(func(){ ... })`（见 `common/gopool.go`）。

- [ ] **Step 2: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 无错误

- [ ] **Step 3: 提交**

```bash
git add controller/sql_exec.go
git commit -m "feat(controller): SQL 模板执行接口 ExecuteSQL"
```

---

## Task 11.5: Controller 帮助函数（writeSqlError / writeSqlAudit / 错误分类）

**type**: backend-logic
**Files:**
- Modify: `controller/sql_exec.go`（追加帮助函数）

⚠️ Task 11 的 ExecuteSQL 引用了 `writeSqlError` / `writeSqlAudit` / `classifySqlError` / `sqlErrorHTTPStatus` / `sqlErrorCode` 5 个帮助函数。本 Task 把它们补全。

- [ ] **Step 1: 在 `controller/sql_exec.go` 末尾追加**

```go
// writeSqlError 写错误响应 + 审计日志
func writeSqlError(c *gin.Context, httpStatus int, code, message, templateName string, redacted map[string]interface{}, startedAt time.Time) {
	durationMs := int(time.Since(startedAt).Milliseconds())
	auditStatus := codeToAuditStatus(code)

	// 记审计（即使没模板也记，便于追踪）
	go func(c *gin.Context) {
		l := &model.SqlExecLog{
			TemplateName:     templateName,
			ExecutorUserID:   c.GetInt("id"),
			ExecutorUsername: c.GetString("username"),
			SourceIP:         c.ClientIP(),
			Status:           auditStatus,
			ErrorMsg:         message,
			DurationMs:       durationMs,
		}
		if templateName != "" {
			if tpl, ok := service.GetTemplate(templateName); ok {
				l.DbOp = string(tpl.DbOp)
			}
		}
		if redacted != nil {
			b, _ := common.Marshal(redacted)
			l.ParamsJSON = string(b)
		}
		_ = model.CreateSqlExecLog(l)
	}(c)

	common.SysLog("sql-exec error: tpl=" + templateName + " code=" + code + " msg=" + message)
	c.JSON(httpStatus, gin.H{
		"success": false,
		"code":    code,
		"message": message,
	})
}

// writeSqlAudit 成功路径的审计写入（异步）
func writeSqlAudit(tpl *sqltpl.Template, redacted map[string]interface{}, c *gin.Context, status string, rowCount int, errMsg string, durationMs int) {
	go func(c *gin.Context) {
		paramsJSON := ""
		if redacted != nil {
			b, _ := common.Marshal(redacted)
			paramsJSON = string(b)
		}
		l := &model.SqlExecLog{
			TemplateName:     tpl.Name,
			DbOp:             string(tpl.DbOp),
			ParamsJSON:       paramsJSON,
			ExecutorUserID:   c.GetInt("id"),
			ExecutorUsername: c.GetString("username"),
			SourceIP:         c.ClientIP(),
			Status:           status,
			RowCount:         rowCount,
			ErrorMsg:         errMsg,
			DurationMs:       durationMs,
		}
		_ = model.CreateSqlExecLog(l)
	}(c)
	common.SysLog("sql-exec ok: tpl=" + tpl.Name + " rows=" + intToStrCtl(rowCount) + " duration=" + intToStrCtl(durationMs) + "ms")
}

// classifySqlError 把 GORM/driver 报错分类为审计状态
func classifySqlError(ctx context.Context, err error) string {
	if errors.Is(err, context.DeadlineExceeded) || ctx.Err() == context.DeadlineExceeded {
		return model.SqlExecStatusTimeout
	}
	return model.SqlExecStatusSqlError
}

func sqlErrorHTTPStatus(auditStatus string) int {
	switch auditStatus {
	case model.SqlExecStatusTimeout:
		return http.StatusGatewayTimeout
	default:
		return http.StatusInternalServerError
	}
}

func sqlErrorCode(auditStatus string) string {
	switch auditStatus {
	case model.SqlExecStatusTimeout:
		return "sql_timeout"
	default:
		return "sql_exec_error"
	}
}

// codeToAuditStatus 把 HTTP 错误码（业务 code 字符串）映射到审计 status 字段
func codeToAuditStatus(code string) string {
	switch code {
	case "feature_disabled", "ip_forbidden", "role_forbidden":
		return model.SqlExecStatusForbidden
	case "param_invalid", "template_not_found", "b64_decode_error":
		return model.SqlExecStatusValidationError
	case "sql_static_invalid":
		return model.SqlExecStatusValidationError
	case "sql_timeout":
		return model.SqlExecStatusTimeout
	default:
		return model.SqlExecStatusSqlError
	}
}

func intToStrCtl(n int) string {
	// 同 service.intToStr，避免跨包；或可直接 import "strconv"
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// 实施时：如果本文件没有直接使用 database/sql 类型（仅通过 sqltpl.BindParams 间接），
// 删除 import 块的 "database/sql" 行。本兜底只是占位，下面这行也要一并删掉。

```

⚠️ 上面 `database/sql` 在 ExecuteSQL 里没直接用，但保留 `sql.Named` 引用兜底；实施时若 lint 仍报 unused，删除 `var _ = sql.Named` 并删除 `database/sql` import。

- [ ] **Step 2: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 无错误

- [ ] **Step 3: 提交**

```bash
git add controller/sql_exec.go
git commit -m "feat(controller): SQL 执行接口的错误分类 + 审计帮助函数"
```

---

## Task 12: Controller — 模板 CRUD（root）+ 审计日志查询（admin）

**type**: backend-logic
**Files:**
- Modify: `controller/sql_exec.go`（追加模板 CRUD + 审计查询）

- [ ] **Step 1: 追加模板 CRUD 代码到 `controller/sql_exec.go`**

```go
// ========= 模板管理（RootAuth） =========

type sqlTemplateUpsertReq struct {
	Name         string                 `json:"name" binding:"required"`
	DbOp         string                 `json:"db_op" binding:"required"`
	SqlTextB64   string                 `json:"sql_text_b64"`
	ParamsSchema []sqltpl.ParamSpec     `json:"params_schema"`
	Description  string                 `json:"description"`
	MinRole      *int                   `json:"min_role,omitempty"`
	AllowedIPs   []string               `json:"allowed_ips"`
	Enabled      *bool                  `json:"enabled,omitempty"`
	MaxRows      *int                   `json:"max_rows,omitempty"`
	TimeoutMs    *int                   `json:"timeout_ms,omitempty"`
}

// ListSqlTemplates GET /api/sql/templates
func ListSqlTemplates(c *gin.Context) {
	rows, err := model.GetAllSqlTemplates()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		out = append(out, gin.H{
			"name":          r.Name,
			"db_op":         r.DbOp,
			"sql_text_b64":  base64.StdEncoding.EncodeToString([]byte(r.SqlText)),
			"params_schema": rawJSONOrEmpty(r.ParamsSchema),
			"description":   r.Description,
			"min_role":      r.MinRole,
			"allowed_ips":   rawJSONOrEmpty(r.AllowedIPs),
			"enabled":       r.Enabled,
			"max_rows":      r.MaxRows,
			"timeout_ms":    r.TimeoutMs,
			"updated_at":    r.UpdatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": out})
}

// GetSqlTemplate GET /api/sql/templates/:name
func GetSqlTemplate(c *gin.Context) {
	name := c.Param("name")
	row, err := model.GetSqlTemplateByName(name)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"name":          row.Name,
		"db_op":         row.DbOp,
		"sql_text_b64":  base64.StdEncoding.EncodeToString([]byte(row.SqlText)),
		"params_schema": rawJSONOrEmpty(row.ParamsSchema),
		"description":   row.Description,
		"min_role":      row.MinRole,
		"allowed_ips":   rawJSONOrEmpty(row.AllowedIPs),
		"enabled":       row.Enabled,
		"max_rows":      row.MaxRows,
		"timeout_ms":    row.TimeoutMs,
		"updated_at":    row.UpdatedAt,
	}})
}

// UpsertSqlTemplate POST/PUT /api/sql/templates(/:name)
func UpsertSqlTemplate(c *gin.Context) {
	var req sqlTemplateUpsertReq
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "param_invalid", "message": err.Error()})
		return
	}

	// 路径参数 :name 优先（PUT 模式）
	if pn := c.Param("name"); pn != "" {
		req.Name = pn
	}

	// base64 解码
	var sqlText string
	if req.SqlTextB64 != "" {
		raw, err := base64.StdEncoding.DecodeString(req.SqlTextB64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "b64_decode_error", "message": err.Error()})
			return
		}
		sqlText = string(raw)
	}

	// 静态校验
	if err := sqltpl.Validate(sqlText, sqltpl.DbOp(req.DbOp)); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "sql_static_invalid", "message": err.Error()})
		return
	}

	// 序列化 params_schema 与 allowed_ips
	paramsBytes, err := common.Marshal(req.ParamsSchema)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "param_invalid", "message": "marshal params_schema: " + err.Error()})
		return
	}
	ipsBytes, err := common.Marshal(req.AllowedIPs)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "param_invalid", "message": "marshal allowed_ips: " + err.Error()})
		return
	}

	t := &model.SqlTemplate{
		Name:         req.Name,
		DbOp:         req.DbOp,
		SqlText:      sqlText,
		ParamsSchema: string(paramsBytes),
		Description:  req.Description,
		AllowedIPs:   string(ipsBytes),
		UpdatedBy:    c.GetInt("id"),
	}
	if req.MinRole != nil {
		t.MinRole = *req.MinRole
	} else {
		t.MinRole = 10
	}
	if req.Enabled != nil {
		t.Enabled = *req.Enabled
	} else {
		t.Enabled = true
	}
	if req.MaxRows != nil {
		t.MaxRows = *req.MaxRows
	} else {
		t.MaxRows = 1000
	}
	if req.TimeoutMs != nil {
		t.TimeoutMs = *req.TimeoutMs
	} else {
		t.TimeoutMs = 5000
	}
	if c.GetInt("id") > 0 && t.CreatedBy == 0 {
		t.CreatedBy = c.GetInt("id")
	}

	if err := model.UpsertSqlTemplate(t); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}

	// 本地刷新 + 广播
	if err := service.ReloadTemplateByName(t.Name); err != nil {
		common.SysLog("sql_template: local reload failed after upsert: " + err.Error())
	}
	service.PublishTemplateInvalidation(t.Name, "upsert")

	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"name": t.Name}})
}

// DeleteSqlTemplate DELETE /api/sql/templates/:name
func DeleteSqlTemplate(c *gin.Context) {
	name := c.Param("name")
	if err := model.DeleteSqlTemplateByName(name); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	service.EvictTemplateByName(name)
	service.PublishTemplateInvalidation(name, "delete")
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// TestSqlTemplate POST /api/sql/templates/:name/test
// 解析参数 + 静态校验 + EXPLAIN（不执行 INSERT/UPDATE/DELETE）
func TestSqlTemplate(c *gin.Context) {
	name := c.Param("name")
	tpl, ok := service.GetTemplate(name)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "not found or disabled"})
		return
	}
	var req sqlExecRequest
	_ = common.DecodeJson(c.Request.Body, &req)
	args, _, err := sqltpl.BindParams(tpl.Params, req.Params)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "param_invalid", "message": err.Error()})
		return
	}
	if err := sqltpl.Validate(tpl.SQLText, tpl.DbOp); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "sql_static_invalid", "message": err.Error()})
		return
	}
	// EXPLAIN 仅对 query 做（exec 的 EXPLAIN 在三库行为不一致，不在 dry-run 范围）
	if tpl.DbOp == sqltpl.DbOpQuery {
		gormArgs := make([]interface{}, 0, len(args))
		for _, a := range args {
			gormArgs = append(gormArgs, a)
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(tpl.TimeoutMs)*time.Millisecond)
		defer cancel()
		if err := model.DB.WithContext(ctx).Exec("EXPLAIN "+tpl.SQLText, gormArgs...).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "sql_exec_error", "message": err.Error()})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "dry run ok"})
}

// ========= 审计日志查询（AdminAuth） =========

// SearchSqlExecLogs GET /api/sql/logs?...
func SearchSqlExecLogs(c *gin.Context) {
	filter := model.SqlExecLogFilter{
		TemplateName: c.Query("template_name"),
		Status:       c.Query("status"),
	}
	if v, err := strconv.Atoi(c.Query("user_id")); err == nil {
		filter.UserID = v
	}
	if v, err := strconv.ParseInt(c.Query("start"), 10, 64); err == nil {
		filter.StartMs = v
	}
	if v, err := strconv.ParseInt(c.Query("end"), 10, 64); err == nil {
		filter.EndMs = v
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "50"))
	if page < 1 {
		page = 1
	}
	if size <= 0 || size > 200 {
		size = 50
	}
	rows, total, err := model.SearchSqlExecLogs(filter, (page-1)*size, size)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"items": rows,
		"total": total,
		"page":  page,
		"size":  size,
	}})
}

func rawJSONOrEmpty(s string) interface{} {
	if s == "" {
		return nil
	}
	var v interface{}
	if err := common.UnmarshalJsonStr(s, &v); err != nil {
		return s // 解析失败时回退为原字符串，不让接口炸
	}
	return v
}
```

并在 `controller/sql_exec.go` 顶部 import 增补：

```go
import (
	"encoding/base64"
	"strconv"
	// 已有 imports 保留
)
```

- [ ] **Step 2: 修改 `router/api-router.go` 注册路由**

定位 `apiRouter.Group("/option")` 之前，添加：

```go
// SQL 模板执行接口
sqlRoute := apiRouter.Group("/sql")
sqlRoute.Use(middleware.SqlIPWhitelist())
{
	// 执行（admin）
	sqlRoute.POST("/exec",
		middleware.CriticalRateLimit(),
		middleware.AdminAuth(),
		controller.ExecuteSQL,
	)
	// 模板 CRUD（root）
	sqlRoute.GET("/templates",
		middleware.RootAuth(),
		controller.ListSqlTemplates,
	)
	sqlRoute.GET("/templates/:name",
		middleware.RootAuth(),
		controller.GetSqlTemplate,
	)
	sqlRoute.POST("/templates",
		middleware.RootAuth(),
		controller.UpsertSqlTemplate,
	)
	sqlRoute.PUT("/templates/:name",
		middleware.RootAuth(),
		controller.UpsertSqlTemplate,
	)
	sqlRoute.DELETE("/templates/:name",
		middleware.RootAuth(),
		controller.DeleteSqlTemplate,
	)
	sqlRoute.POST("/templates/:name/test",
		middleware.RootAuth(),
		controller.TestSqlTemplate,
	)
	// 审计日志查询（admin）
	sqlRoute.GET("/logs",
		middleware.AdminAuth(),
		controller.SearchSqlExecLogs,
	)
}
```

- [ ] **Step 3: 编译验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 无错误

- [ ] **Step 4: 提交**

```bash
git add controller/sql_exec.go router/api-router.go
git commit -m "feat(controller,router): SQL 模板 CRUD + 审计日志查询 + 路由注册"
```

---

## Task 13: 首发预置模板 Seed

**type**: backend-logic
**Files:**
- Create: `model/sql_template_seed.go`
- Modify: `model/main.go`（在 AutoMigrate 之后调 `SeedSqlTemplates()`）

按 spec §10：5 个 query 报表模板 + 3 个 exec 维护模板。**不覆盖已存在 name**（仅 `FirstOrCreate`）。三库兼容用 `commonGroupCol` / `commonKeyCol` 已在 model 包内可见。

- [ ] **Step 1: 创建 `model/sql_template_seed.go`**

```go
package model

import (
	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm/clause"
)

// SeedSqlTemplates 首发预置模板。仅当 name 不存在时创建（不覆盖手改）。
func SeedSqlTemplates() error {
	seeds := []SqlTemplate{
		// ========== Query：报表 ==========
		{
			Name:        "report.consume_by_user_top_n",
			DbOp:        "query",
			SqlText:     "SELECT user_id, username, SUM(quota) AS total_quota, COUNT(*) AS request_count " +
				"FROM logs WHERE type = 2 AND created_at >= @cutoff_ms GROUP BY user_id, username " +
				"ORDER BY total_quota DESC LIMIT @n",
			ParamsSchema: `[
				{"name":"cutoff_ms","type":"int64","required":true},
				{"name":"n","type":"int","required":false,"default":20,"min":1,"max":1000}
			]`,
			Description: "最近的消费 Top N 用户（cutoff_ms 由调用方传毫秒时间戳，便于跨库统一）",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     1000,
			TimeoutMs:   5000,
		},
		{
			Name: "report.consume_by_dept_daily",
			DbOp: "query",
			SqlText: "SELECT t.dept_id, l.created_at / 86400000 AS day_ms_bucket, " +
				"SUM(l.quota) AS total_quota, COUNT(*) AS request_count " +
				"FROM logs l JOIN tokens t ON t.id = l.token_id " +
				"WHERE l.type = 2 AND l.created_at >= @cutoff_ms " +
				"GROUP BY t.dept_id, day_ms_bucket ORDER BY day_ms_bucket DESC, total_quota DESC",
			ParamsSchema: `[{"name":"cutoff_ms","type":"int64","required":true}]`,
			Description:  "按部门 + 天聚合（day_ms_bucket = epoch_ms / 86400000）",
			MinRole:      10,
			Enabled:      true,
			MaxRows:      5000,
			TimeoutMs:    5000,
		},
		{
			Name: "report.consume_by_model_daily",
			DbOp: "query",
			SqlText: "SELECT model_name, created_at / 86400000 AS day_ms_bucket, " +
				"SUM(quota) AS total_quota, COUNT(*) AS request_count " +
				"FROM logs WHERE type = 2 AND created_at >= @cutoff_ms " +
				"AND (@model_filter = '' OR model_name LIKE @model_filter) " +
				"GROUP BY model_name, day_ms_bucket ORDER BY day_ms_bucket DESC, total_quota DESC",
			ParamsSchema: `[
				{"name":"cutoff_ms","type":"int64","required":true},
				{"name":"model_filter","type":"string","required":false,"default":"","max_length":128}
			]`,
			Description: "按模型 + 天聚合，model_filter 留空 = 全部",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     5000,
			TimeoutMs:   5000,
		},
		{
			Name: "report.token_usage_distribution",
			DbOp: "query",
			SqlText: "SELECT id AS dept_id, name AS dept_name, total_quota, used_quota " +
				"FROM token_depts ORDER BY used_quota DESC LIMIT @n",
			ParamsSchema: `[{"name":"n","type":"int","required":false,"default":50,"min":1,"max":500}]`,
			Description:  "部门 token 使用率分布（used/total）",
			MinRole:      10,
			Enabled:      true,
			MaxRows:      500,
			TimeoutMs:    3000,
		},
		{
			Name: "report.error_logs_recent",
			DbOp: "query",
			SqlText: "SELECT id, created_at, user_id, username, channel_id, channel_name, model_name, content " +
				"FROM logs WHERE type = 5 AND created_at >= @cutoff_ms " +
				"ORDER BY created_at DESC LIMIT @n",
			ParamsSchema: `[
				{"name":"cutoff_ms","type":"int64","required":true},
				{"name":"n","type":"int","required":false,"default":100,"min":1,"max":1000}
			]`,
			Description: "最近错误日志（type=5）",
			MinRole:     10,
			Enabled:     true,
			MaxRows:     1000,
			TimeoutMs:   3000,
		},

		// ========== Exec：维护（无 Redis 缓存表） ==========
		{
			Name:    "maintenance.purge_old_logs",
			DbOp:    "exec",
			SqlText: "DELETE FROM logs WHERE created_at < @cutoff_ms",
			ParamsSchema: `[{"name":"cutoff_ms","type":"int64","required":true}]`,
			Description:  "删除 cutoff_ms 之前的 logs",
			MinRole:      100, // 仅 root，可手动调
			Enabled:      true,
			TimeoutMs:    30000,
		},
		{
			Name:    "maintenance.purge_old_quota_data",
			DbOp:    "exec",
			SqlText: "DELETE FROM quota_data WHERE created_at < @cutoff",
			ParamsSchema: `[{"name":"cutoff","type":"int","required":true}]`,
			Description:  "删除 quota_data（created_at 是秒级 unix）",
			MinRole:      100,
			Enabled:      true,
			TimeoutMs:    30000,
		},
		{
			Name:    "redemption.batch_disable_expired",
			DbOp:    "exec",
			SqlText: "UPDATE redemptions SET status = 3 WHERE expired_time > 0 AND expired_time < @now AND status = 1",
			ParamsSchema: `[{"name":"now","type":"int","required":true}]`,
			Description:  "批量禁用已过期的 redemption（status: 1 启用→3 过期）",
			MinRole:      10,
			Enabled:      true,
			TimeoutMs:    10000,
		},
	}

	for i := range seeds {
		s := seeds[i]
		// FirstOrCreate 仅在 name 不存在时插入
		err := DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&s).Error
		if err != nil {
			common.SysLog("sql_template seed: " + s.Name + ": " + err.Error())
		}
	}
	return nil
}
```

⚠️ Seed SQL 文本中的列名和表名引用了项目实际表（`logs`、`tokens`、`token_depts`、`redemptions`、`quota_data`）。**实施时务必先用 `\d <table>`（PG）/`SHOW COLUMNS FROM <table>`（MySQL）/`PRAGMA table_info(<table>)`（SQLite）核对每个列名**——如果实际列名与上文不符，调整 SQL 后再 commit。特别是：
- `tokens.dept_id` 是迁移后的字段，旧库可能是 `token_group_id`
- `redemptions.status` 状态值需查 model/redemption.go 确认
- `quota_data.created_at` 是秒还是毫秒需查 model/usedata.go

- [ ] **Step 2: 在 `model/main.go` 调 seed**

定位 `migrateDB()` 函数 `AutoMigrate(...)` 之后、其他 init 之前，插入：

```go
if err := SeedSqlTemplates(); err != nil {
	common.SysLog("sql_template seed failed: " + err.Error())
}
```

- [ ] **Step 3: 编译 + 单跑一次启动验证**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
然后：`./new-api --port 13700` 启动一次（如有），检查日志中无 `sql_template seed:` 错误，且 `psql` / sqlite 中 `SELECT name FROM sql_templates` 应返回 8 条记录。

- [ ] **Step 4: 提交**

```bash
git add model/sql_template_seed.go model/main.go
git commit -m "feat(model): 首发 8 条 SQL 模板 seed（5 报表 + 3 维护）"
```

---

## Task 14: 集成测试（端到端）

**type**: backend-logic
**Files:**
- Create: `controller/sql_exec_test.go`

集成测试覆盖 spec §12.2 的核心用例。用 SQLite in-memory + 项目自身的 `model.InitDB`（参考其他 controller 测试是否已有 setup helper；若没有，本测试自起一个 SQLite 实例）。

- [ ] **Step 1: 写集成测试**

```go
// controller/sql_exec_test.go
package controller_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupTestDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.SqlTemplate{}, &model.SqlExecLog{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	model.DB = db
	_ = service.LoadAllTemplatesFromDB()
}

func setupTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	sql := r.Group("/api/sql")
	sql.Use(middleware.SqlIPWhitelist())
	sql.POST("/exec", func(c *gin.Context) {
		c.Set("id", 1)
		c.Set("role", 100)
		c.Set("username", "root")
		controller.ExecuteSQL(c)
	})
	sql.POST("/templates", func(c *gin.Context) {
		c.Set("id", 1)
		c.Set("role", 100)
		controller.UpsertSqlTemplate(c)
	})
	return r
}

func enableSql() {
	system_setting.SqlExecEnabled = true
	system_setting.SqlExecGlobalAllowedIPs = []string{"0.0.0.0/0"}
	system_setting.SqlExecMaxRowsHardLimit = 10000
}

func TestExec_DisabledFeature_403(t *testing.T) {
	setupTestDB(t)
	system_setting.SqlExecEnabled = false
	system_setting.SqlExecGlobalAllowedIPs = []string{"0.0.0.0/0"}
	r := setupTestRouter()

	body := []byte(`{"name":"x","params":{}}`)
	req := httptest.NewRequest("POST", "/api/sql/exec", bytes.NewReader(body))
	req.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("want 403, got %d, body=%s", rec.Code, rec.Body.String())
	}
}

func TestExec_TemplateNotFound_404(t *testing.T) {
	setupTestDB(t)
	enableSql()
	r := setupTestRouter()

	body := []byte(`{"name":"missing","params":{}}`)
	req := httptest.NewRequest("POST", "/api/sql/exec", bytes.NewReader(body))
	req.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("want 404, got %d, body=%s", rec.Code, rec.Body.String())
	}
}

func TestUpsert_ThenExec_Query_HappyPath(t *testing.T) {
	setupTestDB(t)
	enableSql()
	r := setupTestRouter()

	// 1. 上模板
	sqlText := "SELECT @x AS v"
	upsertBody, _ := common.Marshal(map[string]interface{}{
		"name":          "t.echo",
		"db_op":         "query",
		"sql_text_b64":  base64.StdEncoding.EncodeToString([]byte(sqlText)),
		"params_schema": []map[string]interface{}{{"name": "x", "type": "int", "required": true}},
		"min_role":      10,
		"enabled":       true,
		"max_rows":      10,
		"timeout_ms":    5000,
	})
	req := httptest.NewRequest("POST", "/api/sql/templates", bytes.NewReader(upsertBody))
	req.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upsert want 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 2. 执行
	execBody := []byte(`{"name":"t.echo","params":{"x":42}}`)
	req2 := httptest.NewRequest("POST", "/api/sql/exec", bytes.NewReader(execBody))
	req2.RemoteAddr = "1.2.3.4:1"
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("exec want 200, got %d body=%s", rec2.Code, rec2.Body.String())
	}

	// 3. 审计日志应有 1 条 success
	logs, total, err := model.SearchSqlExecLogs(model.SqlExecLogFilter{TemplateName: "t.echo"}, 0, 10)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if total < 1 || logs[0].Status != model.SqlExecStatusSuccess {
		t.Fatalf("want 1 success log, got total=%d status=%v", total, logs)
	}
	_ = context.Background
}

func TestUpsert_RejectsForbiddenKeyword(t *testing.T) {
	setupTestDB(t)
	enableSql()
	r := setupTestRouter()

	upsertBody, _ := common.Marshal(map[string]interface{}{
		"name":         "bad.drop",
		"db_op":        "exec",
		"sql_text_b64": base64.StdEncoding.EncodeToString([]byte("DROP TABLE users")),
	})
	req := httptest.NewRequest("POST", "/api/sql/templates", bytes.NewReader(upsertBody))
	req.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("DROP 应被拒绝, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestExec_TemplateLevelIPDeny_403(t *testing.T) {
	setupTestDB(t)
	enableSql()
	r := setupTestRouter()

	upsertBody, _ := common.Marshal(map[string]interface{}{
		"name":          "t.iponly",
		"db_op":         "query",
		"sql_text_b64":  base64.StdEncoding.EncodeToString([]byte("SELECT 1")),
		"params_schema": []map[string]interface{}{},
		"allowed_ips":   []string{"10.0.0.0/8"},
		"enabled":       true,
		"max_rows":      10,
		"timeout_ms":    5000,
	})
	req := httptest.NewRequest("POST", "/api/sql/templates", bytes.NewReader(upsertBody))
	req.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upsert: %d body=%s", rec.Code, rec.Body.String())
	}

	// 来源 1.2.3.4 不在 10.0.0.0/8
	execBody := []byte(`{"name":"t.iponly","params":{}}`)
	req2 := httptest.NewRequest("POST", "/api/sql/exec", bytes.NewReader(execBody))
	req2.RemoteAddr = "1.2.3.4:1"
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("template-level IP deny 应 403, got %d body=%s", rec2.Code, rec2.Body.String())
	}
}

func TestExec_RowsTruncated(t *testing.T) {
	setupTestDB(t)
	enableSql()
	r := setupTestRouter()

	// 上一个会返回 5 行的模板，max_rows=3
	sqlText := "WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM c WHERE n < 5) SELECT n FROM c"
	upsertBody, _ := common.Marshal(map[string]interface{}{
		"name":          "t.5rows",
		"db_op":         "query",
		"sql_text_b64":  base64.StdEncoding.EncodeToString([]byte(sqlText)),
		"params_schema": []map[string]interface{}{},
		"max_rows":      3,
		"timeout_ms":    5000,
		"enabled":       true,
	})
	req := httptest.NewRequest("POST", "/api/sql/templates", bytes.NewReader(upsertBody))
	req.RemoteAddr = "1.2.3.4:1"
	r.ServeHTTP(httptest.NewRecorder(), req)

	execBody := []byte(`{"name":"t.5rows","params":{}}`)
	req2 := httptest.NewRequest("POST", "/api/sql/exec", bytes.NewReader(execBody))
	req2.RemoteAddr = "1.2.3.4:1"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req2)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	// 检查 truncated=true（简单 substring 匹配）
	body := rec.Body.String()
	if !bytes.Contains([]byte(body), []byte(`"truncated":true`)) {
		t.Fatalf("应 truncated=true，body=%s", body)
	}
}
```

- [ ] **Step 2: 运行集成测试**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go test ./controller/ -run 'TestExec_|TestUpsert_' -v`
Expected: 全部 PASS

- [ ] **Step 3: MySQL/PostgreSQL 矩阵（手动 / CI）**

⚠️ 三库矩阵超出本任务自动化范围，记录为手动验证清单：

```
# MySQL
SQL_DSN="root:root@tcp(127.0.0.1:3306)/test_newapi?charset=utf8mb4&parseTime=True&loc=Local" \
  go test ./controller/ -run 'TestUpsert_ThenExec_Query_HappyPath'

# PostgreSQL  
SQL_DSN="host=127.0.0.1 user=postgres dbname=test_newapi port=5432 sslmode=disable" \
  go test ./controller/ -run 'TestUpsert_ThenExec_Query_HappyPath'
```

如项目已有跨库 CI matrix（参考 `.github/workflows/`），把上面两条加进 CI job。

- [ ] **Step 4: 提交**

```bash
git add controller/sql_exec_test.go
git commit -m "test(controller): SQL 执行接口端到端集成测试"
```

---

## Task 15: 文档同步 — README + CHANGELOG

**type**: generic
**Files:**
- Modify: `README.md`
- Modify: `CHANGELOG.md`

- [ ] **Step 1: 给 `README.md` 追加章节**

定位项目其他"管理 API"章节附近（或文件末尾），追加：

```markdown
## 管理 SQL 模板执行接口

### 启用步骤

1. 以 root 用户登录，调 `GET /api/user/self/token` 获取 access token。
2. 在系统设置中开启总开关并配置全局 IP 白名单（CIDR 列表，逗号分隔）：
   - `SqlExecEnabled = true`
   - `SqlExecGlobalAllowedIPs = 10.0.0.0/8,192.168.1.0/24`
3. 默认值 `SqlExecMaxRowsHardLimit=10000`、`SqlExecLogRetentionDays=90` 可按需调整。

### 调用执行接口

```bash
curl -X POST https://your-host/api/sql/exec \
  -H "Authorization: <admin-access-token>" \
  -H "Content-Type: application/json" \
  -d '{"name":"report.consume_by_user_top_n","params":{"cutoff_ms":1716595200000,"n":10}}'
```

### 模板管理（root 限定）

```bash
# 新增/更新（sql_text 字段必须 base64 编码以绕 WAF 关键字匹配）
curl -X POST https://your-host/api/sql/templates \
  -H "Authorization: <root-access-token>" \
  -H "Content-Type: application/json" \
  -d '{
    "name":"my.template",
    "db_op":"query",
    "sql_text_b64":"U0VMRUNUIDEgQVMgdg==",
    "params_schema":[],
    "min_role":10,
    "enabled":true
  }'

# 列出所有模板
curl https://your-host/api/sql/templates -H "Authorization: <root-access-token>"

# 删除
curl -X DELETE https://your-host/api/sql/templates/my.template \
  -H "Authorization: <root-access-token>"
```

### 安全约束

- `query` 模板必须以 `SELECT` / `WITH` 开头；`exec` 模板必须以 `INSERT` / `UPDATE` / `DELETE` 开头。
- 永久禁用 `DROP` / `TRUNCATE` / `ALTER` / `CREATE` / `GRANT` / `REVOKE` / 文件 IO 函数等关键字。
- 不允许多语句、注释。
- 所有参数走 `@name` 命名占位符 + GORM `sql.Named()`，不支持字符串拼接。
- 全程审计：每次调用（包括失败）都写 `sql_exec_logs` 表。
```

- [ ] **Step 2: 在 `CHANGELOG.md` 顶部追加条目**

```markdown
## [Unreleased]

### Added
- 新增管理 SQL 模板执行接口（`POST /api/sql/exec`）
  - 支持命名查询和受控写操作模板，DB 持久化 + 内存缓存 + Redis pub/sub 热更新（无 Redis 时 60s 兜底 reload）
  - 命名占位符 `@name` + GORM `sql.Named()`，三库（SQLite/MySQL/PostgreSQL）兼容
  - IP 白名单：全局 + 模板级双层；模板级最低角色（默认 admin，可标 root）
  - SQL 静态校验：首关键字白名单 + DDL/DCL/文件 IO 黑名单 + 多语句 + 注释拒绝
  - 独立审计表 `sql_exec_logs`，敏感参数自动脱敏，默认 90 天保留
  - 模板管理接口（root 限定）`/api/sql/templates/*`，`sql_text` 字段 base64 编码以避免被 WAF 误拦
  - 默认 `SqlExecEnabled=false` fail-closed，新部署需 root 主动开启
  - 首发预置 8 条模板：5 条报表查询 + 3 条无缓存维护命令
```

- [ ] **Step 3: 提交**

```bash
git add README.md CHANGELOG.md
git commit -m "docs: README + CHANGELOG 同步管理 SQL 模板执行接口"
```

---

## 总验证（merge 前的最后一道）

- [ ] **Step A: 全量编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 无错误

- [ ] **Step B: 全量单测**

Run: `go test ./pkg/sqltpl/ ./middleware/ ./service/ ./controller/ -v`
Expected: 全部 PASS

- [ ] **Step C: 启动 + 烟测**

启动后端 → 用 root access token 上传一个 echo 模板 → 用 admin token 执行 → 检查响应 + 审计日志。

```bash
# 上传
TOKEN=<root_access_token>
SQL=$(echo -n 'SELECT @x AS v' | base64)
curl -X POST http://127.0.0.1:13700/api/sql/templates \
  -H "Authorization: $TOKEN" \
  -d "{\"name\":\"t.echo\",\"db_op\":\"query\",\"sql_text_b64\":\"$SQL\",\"params_schema\":[{\"name\":\"x\",\"type\":\"int\",\"required\":true}],\"enabled\":true}"

# 执行
curl -X POST http://127.0.0.1:13700/api/sql/exec \
  -H "Authorization: $TOKEN" \
  -d '{"name":"t.echo","params":{"x":42}}'
# 期望：{"success":true,"data":{"columns":["v"],"rows":[[42]],...}}

# 审计
curl http://127.0.0.1:13700/api/sql/logs?template_name=t.echo \
  -H "Authorization: $TOKEN"
```

- [ ] **Step D: 收尾合并**

参考 `superpowers-finishing-a-development-branch` 流程：
- `gstack-review` 预合并审查
- `gstack-qa` 真浏览器/HTTP 端到端测试（如有 UI 改动则跑）
- 合并到 main / 创建 PR（按当前 origin 走 `git-cnb-pr` 或 `gh pr create`）

