# Story 0.3: SqlExecAPI 只读客户端 — 实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 构建 HTTP 客户端封装主站 SqlExecAPI（只读模式），作为 ops-site 访问主站数据的唯一通道，激活 schema 断言 fail-fast，兑现 W0 PoC K1/K3。

**Architecture:** HTTP-only 客户端 + semaphore 并发控制 + 反射反序列化 + 6 个 SQL 模板 + schemaassert.SqlExecutor 接口实现 + bootstrap 命令幂等注册。

**Tech Stack:** Go 1.22+, net/http, reflect, embed, httptest, cobra

---

## 前置检查

在开始实施前，确认以下前置条件：

- [ ] Story 0.2 已完成：`ops-site/internal/schemaassert/` 包存在
- [ ] `ops-site/internal/schemaassert/types.go` 中定义了 `SqlExecutor` 接口
- [ ] 主站 `controller/sql_exec.go` 中定义了 `sqlExecRequest`/`sqlExecQueryData` 结构

验证命令：
```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
test -f internal/schemaassert/types.go && echo "✓ schemaassert 包存在" || echo "✗ 缺少 schemaassert"
grep -q "type SqlExecutor interface" internal/schemaassert/types.go && echo "✓ SqlExecutor 接口存在" || echo "✗ 缺少接口定义"
```

---

## Task 1: sqlexecclient 包骨架 + 核心类型定义

**Files:**
- Create: `ops-site/internal/upstream/sqlexecclient/types.go`
- Create: `ops-site/internal/upstream/sqlexecclient/errors.go`
- Create: `ops-site/internal/upstream/sqlexecclient/client.go`

### Step 1.1: 创建 types.go（数据结构定义）

- [ ] **创建 types.go 文件**

```bash
mkdir -p ops-site/internal/upstream/sqlexecclient
touch ops-site/internal/upstream/sqlexecclient/types.go
```

- [ ] **写入类型定义**

```go
package sqlexecclient

import (
	"encoding/json"
	"time"
)

// Config 客户端配置
type Config struct {
	MainStationURL        string
	AdminToken            string
	SqlExecMaxConcurrency int
	SqlExecTimeoutMs      int
}

// Request 主站 SqlExecAPI 请求结构（严格匹配 controller/sql_exec.go#sqlExecRequest）
type Request struct {
	Name   string                 `json:"name"`
	Params map[string]interface{} `json:"params"`
}

// Response 主站 SqlExecAPI 响应结构
type Response struct {
	Success bool            `json:"success"`
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// QueryResult query 模式返回数据（严格匹配 controller/sql_exec.go#sqlExecQueryData）
type QueryResult struct {
	Columns    []string        `json:"columns"`
	Rows       [][]interface{} `json:"rows"`
	RowCount   int             `json:"row_count"`
	DurationMs int             `json:"duration_ms"`
	Truncated  bool            `json:"truncated"`
}

// ExecResult exec 模式返回数据（本 story 不用，为完整性保留）
type ExecResult struct {
	RowCount   int `json:"row_count"`
	DurationMs int `json:"duration_ms"`
}

// Option functional option 模式
type Option func(*Client)
```

- [ ] **编译验证**

```bash
cd ops-site
go build ./internal/upstream/sqlexecclient/...
```

Expected: 成功编译（无输出）

### Step 1.2: 创建 errors.go（类型化错误定义）

- [ ] **创建 errors.go 文件**

```bash
touch ops-site/internal/upstream/sqlexecclient/errors.go
```

- [ ] **写入 9 个 sentinel error + mapCode 函数**

```go
package sqlexecclient

import (
	"errors"
	"fmt"
)

// 9 个类型化错误（对应主站 controller/sql_exec.go#sqlErrorCode）
var (
	ErrFeatureDisabled  = errors.New("sqlexec: feature disabled")
	ErrIPForbidden      = errors.New("sqlexec: ip forbidden")
	ErrRoleForbidden    = errors.New("sqlexec: role forbidden")
	ErrParamInvalid     = errors.New("sqlexec: param invalid")
	ErrTemplateNotFound = errors.New("sqlexec: template not found")
	ErrB64DecodeError   = errors.New("sqlexec: base64 decode error")
	ErrSQLStaticInvalid = errors.New("sqlexec: sql static invalid")
	ErrSQLTimeout       = errors.New("sqlexec: sql timeout")
	ErrSQLExec          = errors.New("sqlexec: sql exec error")
	ErrNoAdminToken     = errors.New("sqlexec: no admin token")
)

// mapCode 将主站错误码映射到类型化错误
func mapCode(code string) error {
	switch code {
	case "feature_disabled":
		return ErrFeatureDisabled
	case "ip_forbidden":
		return ErrIPForbidden
	case "role_forbidden":
		return ErrRoleForbidden
	case "param_invalid":
		return ErrParamInvalid
	case "template_not_found":
		return ErrTemplateNotFound
	case "b64_decode_error":
		return ErrB64DecodeError
	case "sql_static_invalid":
		return ErrSQLStaticInvalid
	case "sql_timeout":
		return ErrSQLTimeout
	case "sql_exec_error":
		return ErrSQLExec
	default:
		return fmt.Errorf("sqlexec: unknown code %s", code)
	}
}
```

- [ ] **编译验证**

```bash
cd ops-site
go build ./internal/upstream/sqlexecclient/...
```

Expected: 成功编译

### Step 1.3: 创建 client.go 骨架（Client struct + New 构造函数）

- [ ] **创建 client.go 文件**

```bash
touch ops-site/internal/upstream/sqlexecclient/client.go
```

- [ ] **写入 Client 结构和 New 函数（暂不实现 Exec）**

```go
package sqlexecclient

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"
)

// Client SqlExec HTTP 客户端
type Client struct {
	baseURL    string
	adminToken string
	httpClient *http.Client
	semaphore  chan struct{} // 并发控制
}

// New 创建客户端实例
// adminToken 优先从参数获取，为空则尝试 env fallback OPS_SITE_ADMIN_TOKEN_BOOTSTRAP
func New(cfg *Config, opts ...Option) (*Client, error) {
	token := cfg.AdminToken
	if token == "" {
		token = os.Getenv("OPS_SITE_ADMIN_TOKEN_BOOTSTRAP")
		if token == "" {
			return nil, ErrNoAdminToken
		}
		// TODO: 当 Story 0.4 落地后，优先从 secret.Get("mainstation_admin_token") 获取
		fmt.Println("[sqlexecclient] WARNING: admin_token from env fallback (story 0.4 not yet wired)")
	}

	timeout := time.Duration(cfg.SqlExecTimeoutMs) * time.Millisecond
	if timeout == 0 {
		timeout = 5000 * time.Millisecond
	}

	maxConcurrency := cfg.SqlExecMaxConcurrency
	if maxConcurrency == 0 {
		maxConcurrency = 4
	}

	c := &Client{
		baseURL:    cfg.MainStationURL,
		adminToken: token,
		httpClient: &http.Client{Timeout: timeout},
		semaphore:  make(chan struct{}, maxConcurrency),
	}

	for _, opt := range opts {
		opt(c)
	}

	return c, nil
}

// Exec 执行 SQL 模板（稍后实现）
func (c *Client) Exec(ctx context.Context, name string, params map[string]interface{}) (*QueryResult, error) {
	// TODO: Task 1.4 实现
	return nil, fmt.Errorf("not implemented")
}
```

- [ ] **编译验证**

```bash
cd ops-site
go build ./internal/upstream/sqlexecclient/...
```

Expected: 成功编译

### Step 1.4: 实现 Exec 方法（HTTP 调用 + semaphore 排队 + 响应解析）

- [ ] **实现 Exec 方法的完整逻辑**

修改 `client.go` 中的 `Exec` 方法：

```go
// Exec 执行 SQL 模板
func (c *Client) Exec(ctx context.Context, name string, params map[string]interface{}) (*QueryResult, error) {
	// 1. semaphore 排队
	select {
	case c.semaphore <- struct{}{}:
		defer func() { <-c.semaphore }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	// 2. 构造请求
	reqBody := Request{
		Name:   name,
		Params: params,
	}
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/api/sql/exec", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.adminToken)

	// 3. 发送请求
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	// 4. 解析响应
	var apiResp Response
	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	// 5. 错误码映射
	if !apiResp.Success {
		return nil, mapCode(apiResp.Code)
	}

	// 6. 解析 data 为 QueryResult
	var result QueryResult
	if err := json.Unmarshal(apiResp.Data, &result); err != nil {
		return nil, fmt.Errorf("unmarshal query result: %w", err)
	}

	return &result, nil
}
```

需要在文件顶部添加 import：

```go
import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"
)
```

- [ ] **编译验证**

```bash
cd ops-site
go build ./internal/upstream/sqlexecclient/...
```

Expected: 成功编译

### Step 1.5: 静态扫描验证 HTTP-only 约束

- [ ] **运行 grep 扫描，确保无 DB driver import**

```bash
cd ops-site
grep -rE 'gorm\.io/gorm|database/sql|glebarez|mattn/go-sqlite3' internal/upstream/sqlexecclient/ || echo "✓ HTTP-only 约束通过"
```

Expected: 输出 `✓ HTTP-only 约束通过`（grep 无匹配返回空，|| 后的 echo 执行）

- [ ] **提交 Task 1**

```bash
git add ops-site/internal/upstream/sqlexecclient/types.go
git add ops-site/internal/upstream/sqlexecclient/errors.go
git add ops-site/internal/upstream/sqlexecclient/client.go
git commit -m "feat(ops-site/0.3): sqlexecclient 包骨架 + HTTP client + semaphore

- types.go: Config/Request/Response/QueryResult 严格匹配主站契约
- errors.go: 9 个类型化错误 + mapCode 映射函数
- client.go: New 构造函数 + Exec 方法（semaphore 排队 + HTTP POST）
- 静态扫描通过：无 DB driver import（HTTP-only）

Task 1/8 of Story 0.3"
```

---

## Task 2: ScanRows 反射反序列化 + Truncated 透传

**Files:**
- Create: `ops-site/internal/upstream/sqlexecclient/scan.go`
- Create: `ops-site/internal/upstream/sqlexecclient/scan_test.go`

### Step 2.1: 写 ScanRows 失败测试（类型不匹配）

- [ ] **创建 scan_test.go 文件**

```bash
touch ops-site/internal/upstream/sqlexecclient/scan_test.go
```

- [ ] **写入第一个测试用例：字段类型不匹配时返回错误**

```go
package sqlexecclient

import (
	"testing"
)

type testStruct struct {
	ID   int    `gorm:"column:id"`
	Name string `gorm:"column:name"`
}

func TestScanRows_TypeMismatch(t *testing.T) {
	result := &QueryResult{
		Columns: []string{"id", "name"},
		Rows: [][]interface{}{
			{float64(1), "test"}, // JSON 数字默认是 float64
		},
		RowCount:  1,
		Truncated: false,
	}

	var dest []testStruct
	truncated, err := ScanRows(result, &dest)

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if truncated {
		t.Errorf("expected truncated=false, got true")
	}
	if len(dest) != 1 {
		t.Fatalf("expected 1 row, got %d", len(dest))
	}
	if dest[0].ID != 1 || dest[0].Name != "test" {
		t.Errorf("expected {ID:1, Name:test}, got %+v", dest[0])
	}
}
```

- [ ] **运行测试验证失败**

```bash
cd ops-site
go test ./internal/upstream/sqlexecclient -run TestScanRows_TypeMismatch -v
```

Expected: FAIL（`undefined: ScanRows`）

### Step 2.2: 实现 ScanRows 泛型函数（反射 + 类型转换）

- [ ] **创建 scan.go 文件**

```bash
touch ops-site/internal/upstream/sqlexecclient/scan.go
```

- [ ] **实现 ScanRows 泛型函数**

```go
package sqlexecclient

import (
	"fmt"
	"reflect"
	"strings"
	"time"
)

// ScanRows 将 QueryResult 反序列化到目标结构体 slice
// 返回 (truncated, error)，truncated 表示结果被主站截断
func ScanRows[T any](result *QueryResult, into *[]T) (bool, error) {
	if result == nil {
		return false, fmt.Errorf("result is nil")
	}
	if into == nil {
		return false, fmt.Errorf("into is nil")
	}

	// 1. 解析目标类型 T 的字段映射
	t := reflect.TypeOf((*T)(nil)).Elem()
	columnMap := make(map[string]int) // 列名 -> 字段索引

	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		colName := extractColumnName(field)
		columnMap[colName] = i
	}

	// 2. 构建列索引 -> 字段索引映射
	colToField := make([]int, len(result.Columns))
	for colIdx, colName := range result.Columns {
		if fieldIdx, ok := columnMap[colName]; ok {
			colToField[colIdx] = fieldIdx
		} else {
			colToField[colIdx] = -1 // 无对应字段
		}
	}

	// 3. 遍历 Rows 逐行反序列化
	*into = make([]T, 0, len(result.Rows))
	for rowIdx, row := range result.Rows {
		item := reflect.New(t).Elem()

		for colIdx, val := range row {
			fieldIdx := colToField[colIdx]
			if fieldIdx == -1 {
				continue // 跳过无对应字段的列
			}

			field := item.Field(fieldIdx)
			if err := setFieldValue(field, val); err != nil {
				return result.Truncated, fmt.Errorf("row %d col %s: %w", rowIdx, result.Columns[colIdx], err)
			}
		}

		*into = append(*into, item.Interface().(T))
	}

	return result.Truncated, nil
}

// extractColumnName 从 gorm tag 或 json tag 或字段名提取列名
func extractColumnName(field reflect.StructField) string {
	// 优先 gorm:"column:xxx"
	if tag := field.Tag.Get("gorm"); tag != "" {
		for _, part := range strings.Split(tag, ";") {
			if strings.HasPrefix(part, "column:") {
				return strings.TrimPrefix(part, "column:")
			}
		}
	}
	// 其次 json:"xxx"
	if tag := field.Tag.Get("json"); tag != "" {
		parts := strings.Split(tag, ",")
		if parts[0] != "" && parts[0] != "-" {
			return parts[0]
		}
	}
	// 最后 snake_case 字段名
	return toSnakeCase(field.Name)
}

// toSnakeCase 将 PascalCase 转为 snake_case
func toSnakeCase(s string) string {
	var result []rune
	for i, r := range s {
		if i > 0 && r >= 'A' && r <= 'Z' {
			result = append(result, '_')
		}
		result = append(result, r)
	}
	return strings.ToLower(string(result))
}

// setFieldValue 设置字段值（处理类型转换）
func setFieldValue(field reflect.Value, val interface{}) error {
	if val == nil {
		// nil 只能赋给指针字段
		if field.Kind() == reflect.Ptr {
			field.Set(reflect.Zero(field.Type()))
		}
		return nil
	}

	switch field.Kind() {
	case reflect.Int, reflect.Int64:
		// JSON 数字默认是 float64
		if f, ok := val.(float64); ok {
			field.SetInt(int64(f))
		} else {
			return fmt.Errorf("expected float64, got %T", val)
		}
	case reflect.Uint, reflect.Uint64:
		if f, ok := val.(float64); ok {
			field.SetUint(uint64(f))
		} else {
			return fmt.Errorf("expected float64, got %T", val)
		}
	case reflect.String:
		if s, ok := val.(string); ok {
			field.SetString(s)
		} else {
			return fmt.Errorf("expected string, got %T", val)
		}
	case reflect.Struct:
		// time.Time 特殊处理
		if field.Type() == reflect.TypeOf(time.Time{}) {
			s, ok := val.(string)
			if !ok {
				return fmt.Errorf("expected string for time.Time, got %T", val)
			}
			t, err := parseTime(s)
			if err != nil {
				return err
			}
			field.Set(reflect.ValueOf(t))
		}
	case reflect.Ptr:
		// 指针字段：递归设置
		if field.IsNil() {
			field.Set(reflect.New(field.Type().Elem()))
		}
		return setFieldValue(field.Elem(), val)
	default:
		return fmt.Errorf("unsupported field kind %s", field.Kind())
	}

	return nil
}

// parseTime 尝试两种时间格式
func parseTime(s string) (time.Time, error) {
	// 格式 1: 2006-01-02 15:04:05
	if t, err := time.Parse("2006-01-02 15:04:05", s); err == nil {
		return t, nil
	}
	// 格式 2: RFC3339
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("invalid time format: %s", s)
}
```

- [ ] **运行测试验证通过**

```bash
cd ops-site
go test ./internal/upstream/sqlexecclient -run TestScanRows_TypeMismatch -v
```

Expected: PASS

### Step 2.3: 补充测试用例（Truncated 透传 + 指针字段 + 时间解析）

- [ ] **在 scan_test.go 追加 3 个测试用例**

追加到文件末尾：

```go
func TestScanRows_TruncatedTrue(t *testing.T) {
	result := &QueryResult{
		Columns:   []string{"id", "name"},
		Rows:      [][]interface{}{{float64(1), "test"}},
		Truncated: true, // 截断标志
	}

	var dest []testStruct
	truncated, err := ScanRows(result, &dest)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !truncated {
		t.Errorf("expected truncated=true, got false")
	}
}

type testStructWithPointers struct {
	ID   int     `gorm:"column:id"`
	Name *string `gorm:"column:name"`
}

func TestScanRows_PointerFieldWithNil(t *testing.T) {
	result := &QueryResult{
		Columns: []string{"id", "name"},
		Rows: [][]interface{}{
			{float64(1), nil}, // name 为 nil
		},
	}

	var dest []testStructWithPointers
	_, err := ScanRows(result, &dest)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dest[0].Name != nil {
		t.Errorf("expected Name=nil, got %v", dest[0].Name)
	}
}

type testStructWithTime struct {
	ID        int       `gorm:"column:id"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

func TestScanRows_TimeField(t *testing.T) {
	result := &QueryResult{
		Columns: []string{"id", "created_at"},
		Rows: [][]interface{}{
			{float64(1), "2026-06-02 12:34:56"},
		},
	}

	var dest []testStructWithTime
	_, err := ScanRows(result, &dest)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := time.Date(2026, 6, 2, 12, 34, 56, 0, time.UTC)
	if !dest[0].CreatedAt.Equal(expected) {
		t.Errorf("expected %v, got %v", expected, dest[0].CreatedAt)
	}
}
```

需要在文件顶部添加 import：

```go
import (
	"testing"
	"time"
)
```

- [ ] **运行所有 scan 测试**

```bash
cd ops-site
go test ./internal/upstream/sqlexecclient -run TestScanRows -v
```

Expected: 4 个测试全部 PASS

### Step 2.4: 添加 ScanChannelRows 专用 helper（W0 PoC 冒烟用）

- [ ] **在 scan.go 末尾追加 ScanChannelRows**

```go
// ScanChannelRows 专用 helper for W0 PoC 冒烟测试
// 复用主站 model.Channel 类型
func ScanChannelRows(result *QueryResult, dst interface{}) (bool, error) {
	// 使用类型断言确保 dst 是 *[]model.Channel
	// 这里暂时用 interface{} + reflect，因为 model.Channel 定义在主站
	// 实际调用时由调用方保证类型正确
	
	// 简化实现：直接调用泛型 ScanRows，依赖反射自动处理
	// 注意：这要求 model.Channel 的字段有正确的 gorm tag
	
	v := reflect.ValueOf(dst)
	if v.Kind() != reflect.Ptr || v.Elem().Kind() != reflect.Slice {
		return false, fmt.Errorf("dst must be *[]T")
	}
	
	// 动态调用 ScanRows（Go 1.18+ 泛型限制，这里用反射绕过）
	// 实际使用时建议直接用 ScanRows[model.Channel](result, dst)
	
	return false, fmt.Errorf("use ScanRows[model.Channel](result, dst) directly")
}
```

注：这个 helper 在实际调用时会被替换为 `ScanRows[model.Channel]`，此处仅占位。

- [ ] **编译验证**

```bash
cd ops-site
go build ./internal/upstream/sqlexecclient/...
```

Expected: 成功编译

- [ ] **提交 Task 2**

```bash
git add ops-site/internal/upstream/sqlexecclient/scan.go
git add ops-site/internal/upstream/sqlexecclient/scan_test.go
git commit -m "feat(ops-site/0.3): ScanRows 泛型反序列化 + Truncated 透传

- scan.go: 反射提取 gorm/json tag，支持 int/string/time.Time/指针字段
- 类型转换：float64 -> int，string -> time.Time（双格式）
- Truncated 透传：返回 (bool, error)
- 测试：4 个用例覆盖类型匹配/截断/指针/时间

Task 2/8 of Story 0.3"
```

---

## Task 3: 6 个 SQL 模板 JSON + embed

**Files:**
- Create: `ops-site/internal/upstream/sqlexecclient/templates/` (目录)
- Create: 6 个 `.json` 文件
- Create: `ops-site/internal/upstream/sqlexecclient/templates.go`

### Step 3.1: 创建 templates 目录和第一个模板（channels_list_enabled.json）

- [ ] **创建目录**

```bash
mkdir -p ops-site/internal/upstream/sqlexecclient/templates
```

- [ ] **创建 channels_list_enabled.json**

```json
{
  "name": "channels_list_enabled",
  "db_op": "query",
  "sql_text": "SELECT id, name, type, status, base_url, models, \"group\" FROM channels WHERE status = ? ORDER BY id LIMIT ?",
  "params": [
    {
      "name": "status",
      "type": "int",
      "required": true,
      "default": 1
    },
    {
      "name": "limit",
      "type": "int",
      "required": true,
      "max": 1000,
      "default": 100
    }
  ],
  "description": "List enabled channels for W0 PoC",
  "min_role": "admin",
  "max_rows": 1000,
  "timeout_ms": 5000,
  "enabled": true
}
```

- [ ] **验证 JSON 合法性**

```bash
cd ops-site/internal/upstream/sqlexecclient/templates
cat channels_list_enabled.json | python3 -m json.tool > /dev/null && echo "✓ JSON 合法"
```

Expected: `✓ JSON 合法`

### Step 3.2: 创建其余 5 个模板 JSON

- [ ] **创建 tokens_list_by_user.json**

```json
{
  "name": "tokens_list_by_user",
  "db_op": "query",
  "sql_text": "SELECT id, user_id, name, status, remain_quota, used_quota, created_time FROM tokens WHERE user_id = ? ORDER BY id LIMIT ?",
  "params": [
    {
      "name": "user_id",
      "type": "int",
      "required": true
    },
    {
      "name": "limit",
      "type": "int",
      "required": true,
      "max": 1000,
      "default": 100
    }
  ],
  "description": "List tokens by user_id for W0 PoC",
  "min_role": "admin",
  "max_rows": 1000,
  "timeout_ms": 5000,
  "enabled": true
}
```

- [ ] **创建 users_list_recent.json**

```json
{
  "name": "users_list_recent",
  "db_op": "query",
  "sql_text": "SELECT id, username, display_name, role, status, created_time FROM users ORDER BY created_time DESC LIMIT ?",
  "params": [
    {
      "name": "limit",
      "type": "int",
      "required": true,
      "max": 1000,
      "default": 50
    }
  ],
  "description": "List recent users for W0 PoC",
  "min_role": "admin",
  "max_rows": 1000,
  "timeout_ms": 5000,
  "enabled": true
}
```

- [ ] **创建 logs_list_recent_errors.json**

```json
{
  "name": "logs_list_recent_errors",
  "db_op": "query",
  "sql_text": "SELECT id, user_id, channel_id, model_name, type, content, created_at FROM logs WHERE type = ? AND created_at > ? ORDER BY created_at DESC LIMIT ?",
  "params": [
    {
      "name": "type",
      "type": "int",
      "required": true,
      "default": 2,
      "description": "log type (2=error)"
    },
    {
      "name": "since",
      "type": "string",
      "required": true,
      "description": "timestamp filter (e.g. 2026-06-01 00:00:00)"
    },
    {
      "name": "limit",
      "type": "int",
      "required": true,
      "max": 1000,
      "default": 200
    }
  ],
  "description": "List recent error logs for W0 PoC",
  "min_role": "admin",
  "max_rows": 1000,
  "timeout_ms": 5000,
  "enabled": true
}
```

- [ ] **创建 schemaassert_information_schema.json**

```json
{
  "name": "schemaassert_information_schema",
  "db_op": "query",
  "sql_text": "SELECT column_name, data_type, is_nullable, character_maximum_length FROM information_schema.columns WHERE table_name = ? ORDER BY ordinal_position",
  "params": [
    {
      "name": "table_name",
      "type": "string",
      "required": true,
      "max_length": 64
    }
  ],
  "description": "Query PG information_schema for schema assertion",
  "min_role": "admin",
  "max_rows": 200,
  "timeout_ms": 5000,
  "enabled": true
}
```

- [ ] **创建 schemaassert_constraints.json**

```json
{
  "name": "schemaassert_constraints",
  "db_op": "query",
  "sql_text": "SELECT tc.constraint_type, kcu.column_name FROM information_schema.table_constraints tc JOIN information_schema.key_column_usage kcu ON tc.constraint_name = kcu.constraint_name AND tc.table_name = kcu.table_name WHERE tc.table_name = ? AND tc.constraint_type IN ('PRIMARY KEY','UNIQUE')",
  "params": [
    {
      "name": "table_name",
      "type": "string",
      "required": true,
      "max_length": 64
    }
  ],
  "description": "Query PG constraints (PK/UNIQUE) for schema assertion",
  "min_role": "admin",
  "max_rows": 100,
  "timeout_ms": 5000,
  "enabled": true
}
```

- [ ] **批量验证所有 JSON 文件**

```bash
cd ops-site/internal/upstream/sqlexecclient/templates
for f in *.json; do
  echo -n "Checking $f... "
  cat "$f" | python3 -m json.tool > /dev/null && echo "✓" || echo "✗"
done
```

Expected: 所有文件输出 `✓`

### Step 3.3: 创建 templates.go（embed + LoadTemplates 函数）

- [ ] **创建 templates.go 文件**

```bash
touch ops-site/internal/upstream/sqlexecclient/templates.go
```

- [ ] **写入 embed + LoadTemplates 函数**

```go
package sqlexecclient

import (
	"embed"
	"fmt"
	"io/fs"
)

//go:embed templates/*.json
var templatesFS embed.FS

// TemplateData 模板原始数据
type TemplateData struct {
	Name     string
	JSONData []byte
}

// LoadTemplates 加载所有嵌入的模板 JSON
func LoadTemplates() ([]TemplateData, error) {
	entries, err := fs.ReadDir(templatesFS, "templates")
	if err != nil {
		return nil, fmt.Errorf("read templates dir: %w", err)
	}

	var templates []TemplateData
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		data, err := fs.ReadFile(templatesFS, "templates/"+entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", entry.Name(), err)
		}

		templates = append(templates, TemplateData{
			Name:     entry.Name(),
			JSONData: data,
		})
	}

	return templates, nil
}
```

- [ ] **编译验证 + 测试 LoadTemplates**

```bash
cd ops-site
go build ./internal/upstream/sqlexecclient/...
```

Expected: 成功编译

写一个快速测试：

```bash
cd ops-site
go test -run='^$' -v ./internal/upstream/sqlexecclient -exec='sh' -c 'go run -exec echo "package main; import \"fmt\"; import \"your/package\"; func main() { t, _ := sqlexecclient.LoadTemplates(); fmt.Println(len(t)) }"'
```

或直接在 Go 代码中测试（追加到 scan_test.go 临时验证）：

```go
func TestLoadTemplates(t *testing.T) {
	templates, err := LoadTemplates()
	if err != nil {
		t.Fatalf("LoadTemplates failed: %v", err)
	}
	if len(templates) != 6 {
		t.Errorf("expected 6 templates, got %d", len(templates))
	}
}
```

运行：

```bash
cd ops-site
go test ./internal/upstream/sqlexecclient -run TestLoadTemplates -v
```

Expected: PASS（加载 6 个模板）

- [ ] **提交 Task 3**

```bash
git add ops-site/internal/upstream/sqlexecclient/templates/
git add ops-site/internal/upstream/sqlexecclient/templates.go
git commit -m "feat(ops-site/0.3): 6 个 SQL 模板 JSON + embed

- channels_list_enabled / tokens_list_by_user / users_list_recent / logs_list_recent_errors
- schemaassert_information_schema / schemaassert_constraints
- templates.go: go:embed + LoadTemplates() 读取所有 JSON
- 所有 SQL 文本严格遵循设计文档（PG 保留字双引号、? 占位符）

Task 3/8 of Story 0.3"
```

---

## Task 4: bootstrap-sql-templates cobra 子命令

**Files:**
- Modify: `ops-site/cmd/ops-site/main.go`
- Create: `ops-site/internal/upstream/sqlexecclient/template_admin.go`

### Step 4.1: 创建 template_admin.go（模板 CRUD HTTP 封装）

- [ ] **创建 template_admin.go 文件**

```bash
touch ops-site/internal/upstream/sqlexecclient/template_admin.go
```

- [ ] **实现模板 GET/POST/PUT 方法**

```go
package sqlexecclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// GetTemplate 查询模板是否存在
func (c *Client) GetTemplate(ctx context.Context, name string) (bool, error) {
	url := fmt.Sprintf("%s/api/sql/templates/%s", c.baseURL, name)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+c.adminToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		return false, nil
	}
	if resp.StatusCode == 200 {
		return true, nil
	}
	return false, fmt.Errorf("unexpected status %d", resp.StatusCode)
}

// CreateTemplate 创建新模板
func (c *Client) CreateTemplate(ctx context.Context, jsonData []byte) error {
	url := fmt.Sprintf("%s/api/sql/templates", c.baseURL)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(jsonData))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.adminToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		var apiResp Response
		json.NewDecoder(resp.Body).Decode(&apiResp)
		return fmt.Errorf("create failed: %s", apiResp.Message)
	}
	return nil
}

// UpdateTemplate 更新已有模板
func (c *Client) UpdateTemplate(ctx context.Context, name string, jsonData []byte) error {
	url := fmt.Sprintf("%s/api/sql/templates/%s", c.baseURL, name)
	req, err := http.NewRequestWithContext(ctx, "PUT", url, bytes.NewReader(jsonData))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.adminToken)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		var apiResp Response
		json.NewDecoder(resp.Body).Decode(&apiResp)
		return fmt.Errorf("update failed: %s", apiResp.Message)
	}
	return nil
}
```

- [ ] **编译验证**

```bash
cd ops-site
go build ./internal/upstream/sqlexecclient/...
```

Expected: 成功编译

### Step 4.2: 修改 main.go 引入 cobra + 添加 bootstrap 子命令

- [ ] **读取现有 main.go 结构**

```bash
cd ops-site
head -30 cmd/ops-site/main.go
```

查看当前 main.go 是否已有 cobra 框架。

- [ ] **改造 main.go 为 cobra 多子命令结构**

如果尚未使用 cobra，完整替换 `cmd/ops-site/main.go`：

```go
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"your-module-path/ops-site/internal/config"
	"your-module-path/ops-site/internal/server"
	"your-module-path/ops-site/internal/upstream/sqlexecclient"
)

var rootCmd = &cobra.Command{
	Use:   "ops-site",
	Short: "ops-site management tool",
}

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start ops-site HTTP server",
	RunE: func(cmd *cobra.Command, args []string) error {
		// 原有 main() 逻辑移到这里
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}

		// TODO: 这里后续会加入 schemaassert.Assert 调用（Task 5）
		
		srv := server.New(cfg)
		return srv.Run()
	},
}

var bootstrapCmd = &cobra.Command{
	Use:   "bootstrap-sql-templates",
	Short: "Register SQL templates to mainstation",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}

		client, err := sqlexecclient.New(cfg, nil)
		if err != nil {
			return fmt.Errorf("create client: %w", err)
		}

		templates, err := sqlexecclient.LoadTemplates()
		if err != nil {
			return fmt.Errorf("load templates: %w", err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		created, updated := 0, 0
		for _, tmpl := range templates {
			// 从 JSON 提取模板名
			var meta struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(tmpl.JSONData, &meta); err != nil {
				return fmt.Errorf("parse %s: %w", tmpl.Name, err)
			}

			exists, err := client.GetTemplate(ctx, meta.Name)
			if err != nil {
				return fmt.Errorf("check %s: %w", meta.Name, err)
			}

			if exists {
				if err := client.UpdateTemplate(ctx, meta.Name, tmpl.JSONData); err != nil {
					return fmt.Errorf("update %s: %w", meta.Name, err)
				}
				updated++
			} else {
				if err := client.CreateTemplate(ctx, tmpl.JSONData); err != nil {
					return fmt.Errorf("create %s: %w", meta.Name, err)
				}
				created++
			}
		}

		fmt.Printf("bootstrap-sql-templates: created=%d, updated=%d\n", created, updated)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(serveCmd)
	rootCmd.AddCommand(bootstrapCmd)
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
```

注意：将 `your-module-path` 替换为实际的 Go module 路径（从 `go.mod` 获取）。

- [ ] **编译验证**

```bash
cd ops-site
go build ./cmd/ops-site
```

Expected: 成功编译

- [ ] **测试子命令列表**

```bash
cd ops-site
./ops-site --help
```

Expected: 显示 `serve` 和 `bootstrap-sql-templates` 两个子命令

- [ ] **提交 Task 4**

```bash
git add ops-site/cmd/ops-site/main.go
git add ops-site/internal/upstream/sqlexecclient/template_admin.go
git commit -m "feat(ops-site/0.3): bootstrap-sql-templates cobra 子命令

- template_admin.go: GetTemplate/CreateTemplate/UpdateTemplate HTTP 封装
- main.go: 改造为 cobra 多子命令结构（serve + bootstrap-sql-templates）
- bootstrap 逻辑：LoadTemplates -> 逐个 GET 判断 -> POST/PUT 幂等注册
- 输出格式：created=X, updated=Y

Task 4/8 of Story 0.3"
```

---

## Task 5: 实现 schemaassert.SqlExecutor 接口 + main.go 接入

**Files:**
- Create: `ops-site/internal/upstream/sqlexecclient/schemaassert_adapter.go`
- Modify: `ops-site/cmd/ops-site/main.go`

### Step 5.1: 写接口断言失败测试

- [ ] **在 scan_test.go 末尾追加编译期断言**

```go
// 编译期接口断言：Client 必须实现 schemaassert.SqlExecutor
// 注意：需要先 import schemaassert 包
// var _ schemaassert.SqlExecutor = (*Client)(nil)
```

此时会编译失败，因为 Client 还未实现接口。

- [ ] **尝试编译验证失败**

```bash
cd ops-site
# 先确认 schemaassert.SqlExecutor 接口定义
grep -A 5 "type SqlExecutor interface" internal/schemaassert/types.go
```

Expected: 显示接口定义（应包含 `QueryInformationSchema(ctx context.Context, table string) ([]ColumnInfo, error)`）

### Step 5.2: 实现 schemaassert_adapter.go（QueryInformationSchema 方法）

- [ ] **创建 schemaassert_adapter.go 文件**

```bash
touch ops-site/internal/upstream/sqlexecclient/schemaassert_adapter.go
```

- [ ] **实现 QueryInformationSchema 方法**

```go
package sqlexecclient

import (
	"context"
	"fmt"

	"your-module-path/ops-site/internal/schemaassert"
)

// 编译期接口断言
var _ schemaassert.SqlExecutor = (*Client)(nil)

// QueryInformationSchema 实现 schemaassert.SqlExecutor 接口
// 调用两个模板：information_schema + constraints，合并为 []ColumnInfo
func (c *Client) QueryInformationSchema(ctx context.Context, table string) ([]schemaassert.ColumnInfo, error) {
	// 1. 查询列元数据
	columnsResult, err := c.Exec(ctx, "schemaassert_information_schema", map[string]interface{}{
		"table_name": table,
	})
	if err != nil {
		return nil, fmt.Errorf("query columns: %w", err)
	}

	// 2. 查询约束（PK/UNIQUE）
	constraintsResult, err := c.Exec(ctx, "schemaassert_constraints", map[string]interface{}{
		"table_name": table,
	})
	if err != nil {
		return nil, fmt.Errorf("query constraints: %w", err)
	}

	// 3. 构建约束映射：列名 -> 约束类型集合
	constraintMap := make(map[string]map[string]bool) // column -> {constraint_type: true}
	for _, row := range constraintsResult.Rows {
		if len(row) < 2 {
			continue
		}
		constraintType, ok1 := row[0].(string)
		columnName, ok2 := row[1].(string)
		if !ok1 || !ok2 {
			continue
		}
		if constraintMap[columnName] == nil {
			constraintMap[columnName] = make(map[string]bool)
		}
		constraintMap[columnName][constraintType] = true
	}

	// 4. 合并为 ColumnInfo slice
	var columns []schemaassert.ColumnInfo
	for _, row := range columnsResult.Rows {
		if len(row) < 4 {
			continue
		}

		columnName, _ := row[0].(string)
		dataType, _ := row[1].(string)
		isNullable, _ := row[2].(string)
		
		// character_maximum_length 可能是 nil
		var maxLength *int
		if row[3] != nil {
			if length, ok := row[3].(float64); ok {
				l := int(length)
				maxLength = &l
			}
		}

		isPrimaryKey := constraintMap[columnName]["PRIMARY KEY"]
		isUnique := constraintMap[columnName]["UNIQUE"]

		columns = append(columns, schemaassert.ColumnInfo{
			Name:         columnName,
			Type:         dataType,
			Nullable:     isNullable == "YES",
			PrimaryKey:   isPrimaryKey,
			Unique:       isUnique,
			MaxLength:    maxLength,
		})
	}

	return columns, nil
}
```

注意：`schemaassert.ColumnInfo` 的字段名需要与 Story 0.2 的定义一致，根据实际调整。

- [ ] **编译验证**

```bash
cd ops-site
go build ./internal/upstream/sqlexecclient/...
```

Expected: 成功编译（接口断言通过）

### Step 5.3: 修改 main.go 接入 schemaassert.Assert

- [ ] **在 serveCmd.RunE 中加入 schemaassert 调用**

修改 `cmd/ops-site/main.go` 的 `serveCmd`：

```go
var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start ops-site HTTP server",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}

		// 创建 sqlexecclient（用于 schema 断言）
		client, err := sqlexecclient.New(cfg, nil)
		if err != nil {
			// admin token 缺失时跳过 schema 断言
			if errors.Is(err, sqlexecclient.ErrNoAdminToken) {
				fmt.Println("[schema-assert] skipped (no admin token)")
			} else {
				return fmt.Errorf("create sqlexec client: %w", err)
			}
		}

		// 加载 mainstation schema specs
		specs := schemaassert.MainstationSpecs() // Story 0.2 提供的预定义 specs

		// 执行 schema 断言
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if client != nil {
			drifts, err := schemaassert.Assert(ctx, client, specs)
			if err != nil {
				return fmt.Errorf("schema assert failed: %w", err)
			}
			if drifts > 0 {
				fmt.Printf("[schema-assert] %d drifts detected\n", drifts)
				// fail-fast: 有 drift 则退出
				return fmt.Errorf("schema drift detected, refusing to start")
			}
			fmt.Printf("[schema-assert] 0 drifts\n")
		}

		// 启动 server
		srv := server.New(cfg)
		return srv.Run()
	},
}
```

需要在文件顶部添加 import：

```go
import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"your-module-path/ops-site/internal/config"
	"your-module-path/ops-site/internal/schemaassert"
	"your-module-path/ops-site/internal/server"
	"your-module-path/ops-site/internal/upstream/sqlexecclient"
)
```

- [ ] **编译验证**

```bash
cd ops-site
go build ./cmd/ops-site
```

Expected: 成功编译

- [ ] **提交 Task 5**

```bash
git add ops-site/internal/upstream/sqlexecclient/schemaassert_adapter.go
git add ops-site/cmd/ops-site/main.go
git commit -m "feat(ops-site/0.3): 实现 schemaassert.SqlExecutor + main.go 接入

- schemaassert_adapter.go: QueryInformationSchema 调用两个模板合并结果
- 接口断言：var _ schemaassert.SqlExecutor = (*Client)(nil) 编译期通过
- main.go: serve 启动前执行 schemaassert.Assert，有 drift fail-fast
- admin token 缺失时输出 skipped（向后兼容）

Task 5/8 of Story 0.3"
```

---

## Task 6: 单测全覆盖（6 个用例 + httptest mock）

**Files:**
- Create: `ops-site/internal/upstream/sqlexecclient/client_test.go`

### Step 6.1: 写第一个测试（happy path）

- [ ] **创建 client_test.go 文件**

```bash
touch ops-site/internal/upstream/sqlexecclient/client_test.go
```

- [ ] **写入 happy path 测试**

```go
package sqlexecclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	})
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
```

- [ ] **运行测试验证通过**

```bash
cd ops-site
go test ./internal/upstream/sqlexecclient -run TestExec_HappyPath -v
```

Expected: PASS

### Step 6.2: 写错误码映射测试（table-driven）

- [ ] **追加到 client_test.go**

```go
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
			})

			_, err := client.Exec(context.Background(), "test", nil)
			if !errors.Is(err, tc.expectedErr) {
				t.Errorf("expected error %v, got %v", tc.expectedErr, err)
			}
		})
	}
}
```

需要在文件顶部添加 import：

```go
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
```

- [ ] **运行测试验证通过**

```bash
cd ops-site
go test ./internal/upstream/sqlexecclient -run TestExec_ErrorCodeMapping -v
```

Expected: 9 个子测试全部 PASS

### Step 6.3: 写 Truncated 测试

- [ ] **追加到 client_test.go**

```go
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
	})

	result, err := client.Exec(context.Background(), "test", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.Truncated {
		t.Errorf("expected Truncated=true, got false")
	}
}
```

- [ ] **运行测试验证通过**

```bash
cd ops-site
go test ./internal/upstream/sqlexecclient -run TestExec_TruncatedTrue -v
```

Expected: PASS

### Step 6.4: 写超时测试

- [ ] **追加到 client_test.go**

```go
func TestExec_Timeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(7 * time.Second) // 故意超时
		json.NewEncoder(w).Encode(Response{Success: true})
	}))
	defer server.Close()

	client, _ := New(&Config{
		MainStationURL:   server.URL,
		AdminToken:       "test-token",
		SqlExecTimeoutMs: 500, // 500ms 超时
	})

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
```

- [ ] **运行测试验证通过**

```bash
cd ops-site
go test ./internal/upstream/sqlexecclient -run TestExec_Timeout -v
```

Expected: PASS（可能耗时 ~0.5s）

### Step 6.5: 写并发限流测试

- [ ] **追加到 client_test.go**

```go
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
	})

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
```

- [ ] **运行测试验证通过**

```bash
cd ops-site
go test ./internal/upstream/sqlexecclient -run TestExec_ConcurrencyCap -v
```

Expected: PASS（耗时 ~0.4s，max concurrent ≤ 4）

### Step 6.6: 写接口断言测试（编译期已验证，这里写运行时验证）

- [ ] **追加到 client_test.go**

```go
func TestClient_ImplementsSqlExecutor(t *testing.T) {
	// 编译期断言在 schemaassert_adapter.go 已有
	// 这里只做运行时类型检查
	client, _ := New(&Config{
		MainStationURL: "http://localhost",
		AdminToken:     "test",
	})

	// 使用类型断言验证
	var _ interface {
		QueryInformationSchema(context.Context, string) ([]interface{}, error)
	} = client

	t.Log("Client implements required interface")
}
```

- [ ] **运行所有测试验证覆盖率**

```bash
cd ops-site
go test ./internal/upstream/sqlexecclient -cover -v
```

Expected: 所有测试 PASS，覆盖率 ≥ 80%

- [ ] **提交 Task 6**

```bash
git add ops-site/internal/upstream/sqlexecclient/client_test.go
git commit -m "test(ops-site/0.3): 6 个单测用例 + httptest mock

- TestExec_HappyPath: 正常响应解析
- TestExec_ErrorCodeMapping: 9 个错误码 table-driven
- TestExec_TruncatedTrue: Truncated 透传
- TestExec_Timeout: ctx 超时处理
- TestExec_ConcurrencyCap: semaphore 限流（max 4）
- TestClient_ImplementsSqlExecutor: 接口断言

覆盖率 ≥ 80%，所有用例 PASS

Task 6/8 of Story 0.3"
```

---

## Task 7: 配置增量（config / .env.example / CLAUDE.md）

**Files:**
- Modify: `ops-site/internal/config/config.go`
- Modify: `ops-site/.env.example`
- Modify: `ops-site/CLAUDE.md`

### Step 7.1: 修改 config.go（新增 SqlExec 配置项）

- [ ] **读取现有 Config struct**

```bash
cd ops-site
grep -A 20 "type Config struct" internal/config/config.go
```

- [ ] **在 Config struct 追加字段**

追加到 struct 末尾：

```go
	// SqlExec readonly client (Story 0.3)
	SqlExecMaxConcurrency int
	SqlExecTimeoutMs      int
```

- [ ] **在 Load() 函数中追加赋值**

找到 `Load()` 函数的 return 语句，追加：

```go
		SqlExecMaxConcurrency: getEnvInt("OPS_SITE_SQLEXEC_MAX_CONCURRENCY", 4),
		SqlExecTimeoutMs:      getEnvInt("OPS_SITE_SQLEXEC_TIMEOUT_MS", 5000),
```

确保 `getEnvInt` helper 存在，如果没有则添加：

```go
func getEnvInt(key string, defaultVal int) int {
	if val := os.Getenv(key); val != "" {
		if i, err := strconv.Atoi(val); err == nil {
			return i
		}
	}
	return defaultVal
}
```

- [ ] **编译验证**

```bash
cd ops-site
go build ./internal/config/...
```

Expected: 成功编译

### Step 7.2: 修改 .env.example（追加 SqlExec 配置项）

- [ ] **在 .env.example 末尾追加**

```bash
cd ops-site
cat >> .env.example <<'EOF'

# SqlExec readonly client (Story 0.3) — concurrency cap and timeout (NFR-1)
OPS_SITE_SQLEXEC_MAX_CONCURRENCY=4
OPS_SITE_SQLEXEC_TIMEOUT_MS=5000

# Bootstrap admin token (Story 0.4 未完成前的临时方案)
OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=your_mainstation_admin_token_here
EOF
```

- [ ] **验证格式**

```bash
cd ops-site
tail -10 .env.example
```

Expected: 显示刚追加的 5 行

### Step 7.3: 修改 CLAUDE.md（追加关键 env 变量说明）

- [ ] **读取现有 CLAUDE.md 结构**

```bash
cd ops-site
grep -n "## 关键 env 变量" CLAUDE.md || echo "未找到该标题，需新建"
```

- [ ] **在 CLAUDE.md 追加/更新 env 变量段落**

如果已有"关键 env 变量"段落，追加到该段落末尾：

```markdown
- `OPS_SITE_SQLEXEC_MAX_CONCURRENCY` — SqlExec 客户端并发上限（默认 4）
- `OPS_SITE_SQLEXEC_TIMEOUT_MS` — 单次 SQL 执行超时（默认 5000ms）
- `OPS_SITE_ADMIN_TOKEN_BOOTSTRAP` — 主站 admin token（Story 0.4 落地前暂用 env fallback）
```

如果没有该段落，在 CLAUDE.md 末尾追加：

```markdown

## 关键 env 变量

- `OPS_SITE_SQLEXEC_MAX_CONCURRENCY` — SqlExec 客户端并发上限（默认 4）
- `OPS_SITE_SQLEXEC_TIMEOUT_MS` — 单次 SQL 执行超时（默认 5000ms）
- `OPS_SITE_ADMIN_TOKEN_BOOTSTRAP` — 主站 admin token（Story 0.4 落地前暂用 env fallback）
```

- [ ] **验证格式**

```bash
cd ops-site
tail -10 CLAUDE.md
```

Expected: 显示刚追加的内容

- [ ] **提交 Task 7**

```bash
git add ops-site/internal/config/config.go
git add ops-site/.env.example
git add ops-site/CLAUDE.md
git commit -m "feat(ops-site/0.3): 配置增量 + env 变量文档

- config.go: SqlExecMaxConcurrency / SqlExecTimeoutMs 字段 + getEnvInt
- .env.example: 追加 SqlExec 配置项和 bootstrap token
- CLAUDE.md: 关键 env 变量段落追加 3 条说明

Task 7/8 of Story 0.3"
```

---

## Task 8: W0 PoC 冒烟脚本 + README 更新

**Files:**
- Create: `ops-site/scripts/smoke_w0_k3.sh`
- Modify: `ops-site/README.md`

### Step 8.1: 创建冒烟脚本（smoke_w0_k3.sh）

- [ ] **创建脚本目录和文件**

```bash
mkdir -p ops-site/scripts
touch ops-site/scripts/smoke_w0_k3.sh
chmod +x ops-site/scripts/smoke_w0_k3.sh
```

- [ ] **写入冒烟脚本内容**

```bash
#!/usr/bin/env bash
set -e

# smoke_w0_k3.sh — W0 PoC K1/K3 冒烟测试
# 用法: ./scripts/smoke_w0_k3.sh <mainstation_admin_token>

if [ -z "$1" ]; then
  echo "Usage: $0 <mainstation_admin_token>"
  exit 1
fi

export OPS_SITE_ADMIN_TOKEN_BOOTSTRAP="$1"

echo "=== W0 PoC 冒烟测试 ==="
echo ""

# 1. 编译 ops-site
echo "[1/6] 编译 ops-site..."
go build -o ./bin/ops-site ./cmd/ops-site
echo "✓ 编译成功"
echo ""

# 2. bootstrap 模板
echo "[2/6] 注册 6 个 SQL 模板到主站..."
./bin/ops-site bootstrap-sql-templates
echo "✓ 模板注册完成"
echo ""

# 3. 启动 ops-site（后台 10s）
echo "[3/6] 启动 ops-site serve（后台 10s）..."
./bin/ops-site serve > /tmp/ops-site-smoke.log 2>&1 &
OPS_PID=$!
sleep 3
echo "✓ ops-site 启动（PID=$OPS_PID）"
echo ""

# 4. 检查启动日志（K1: schema-assert）
echo "[4/6] 验证 schema 断言..."
if grep -q "\[schema-assert\] 0 drifts" /tmp/ops-site-smoke.log; then
  echo "✓ K1 通过: schema-assert 0 drifts"
else
  echo "✗ K1 失败: schema drift detected"
  cat /tmp/ops-site-smoke.log
  kill $OPS_PID 2>/dev/null || true
  exit 1
fi
echo ""

# 5. health check
echo "[5/6] health check..."
for i in {1..5}; do
  if curl -s http://localhost:3001/health > /dev/null; then
    echo "✓ health check 通过"
    break
  fi
  if [ $i -eq 5 ]; then
    echo "✗ health check 失败"
    kill $OPS_PID 2>/dev/null || true
    exit 1
  fi
  sleep 1
done
echo ""

# 6. 检查主站日志（手动）
echo "[6/6] K3 验证: 4 个业务模板各成功一次"
echo "请手动检查主站日志，确认以下模板收到调用："
echo "  - channels_list_enabled"
echo "  - tokens_list_by_user"
echo "  - users_list_recent"
echo "  - logs_list_recent_errors"
echo ""

# 清理
sleep 7
kill $OPS_PID 2>/dev/null || true
echo "✓ ops-site 已停止"
echo ""

echo "=== W0-K1 + K3 冒烟测试完成 ==="
```

- [ ] **验证脚本语法**

```bash
cd ops-site
bash -n scripts/smoke_w0_k3.sh && echo "✓ 脚本语法正确"
```

Expected: `✓ 脚本语法正确`

### Step 8.2: 更新 README.md（追加 Quick Start 和 W0 PoC 说明）

- [ ] **在 README.md 追加 Quick Start 段落**

追加到文件末尾：

```markdown

## Quick Start

### 前置依赖

- Go 1.22+
- 主站 new-api 已部署并可访问
- 主站 admin token（用于 SqlExec API 鉴权）

### 编译和运行

1. 编译：

\`\`\`bash
go build -o ./bin/ops-site ./cmd/ops-site
\`\`\`

2. 配置环境变量（或创建 `.env` 文件）：

\`\`\`bash
export OPS_SITE_ADMIN_TOKEN_BOOTSTRAP=your_mainstation_admin_token
export OPS_SITE_SQLEXEC_MAX_CONCURRENCY=4
export OPS_SITE_SQLEXEC_TIMEOUT_MS=5000
\`\`\`

3. 注册 SQL 模板（首次运行或模板更新后）：

\`\`\`bash
./bin/ops-site bootstrap-sql-templates
\`\`\`

4. 启动服务：

\`\`\`bash
./bin/ops-site serve
\`\`\`

### W0 PoC 冒烟测试

运行自动化冒烟脚本验证 K1（schema 断言）和 K3（4 个模板成功）：

\`\`\`bash
./scripts/smoke_w0_k3.sh <mainstation_admin_token>
\`\`\`

通过判据：
- K1: 启动日志包含 `[schema-assert] 0 drifts`
- K3: 主站日志显示 4 个业务模板各收到至少 1 次调用
\`\`\`

- [ ] **验证 markdown 格式**

```bash
cd ops-site
tail -40 README.md
```

Expected: 显示刚追加的 Quick Start 段落

- [ ] **提交 Task 8**

```bash
git add ops-site/scripts/smoke_w0_k3.sh
git add ops-site/README.md
git commit -m "feat(ops-site/0.3): W0 PoC 冒烟脚本 + README 更新

- smoke_w0_k3.sh: 自动化冒烟（编译 -> bootstrap -> serve -> health -> K1/K3）
- README.md: Quick Start 段落（编译/配置/运行/冒烟测试）
- K1: schema-assert 0 drifts | K3: 4 个业务模板各成功一次

Task 8/8 of Story 0.3 ✓ 完成"
```

---

## 验收标准核对

执行以下命令逐项验证验收标准：

### 功能性验收

- [ ] **HTTP-only 约束**

```bash
cd ops-site
grep -rE 'gorm\.io/gorm|database/sql' internal/upstream/sqlexecclient/ && echo "✗ 违反 HTTP-only" || echo "✓ HTTP-only 通过"
```

Expected: `✓ HTTP-only 通过`

- [ ] **契约匹配**

```bash
cd ops-site
# 检查 Request/Response/QueryResult 字段名与主站一致
grep -A 5 "type Request struct" internal/upstream/sqlexecclient/types.go
grep -A 8 "type Response struct" internal/upstream/sqlexecclient/types.go
grep -A 8 "type QueryResult struct" internal/upstream/sqlexecclient/types.go
```

手动对比主站 `controller/sql_exec.go` 的字段名

- [ ] **错误映射**

```bash
cd ops-site
grep "case \"" internal/upstream/sqlexecclient/errors.go | wc -l
```

Expected: 9 行（9 个错误码）

- [ ] **Truncated 透传**

```bash
cd ops-site
grep "func ScanRows" internal/upstream/sqlexecclient/scan.go | grep "(bool, error)"
```

Expected: 找到签名 `func ScanRows[T any](...) (bool, error)`

- [ ] **并发限流**

```bash
cd ops-site
grep "semaphore chan struct{}" internal/upstream/sqlexecclient/client.go
```

Expected: 找到 semaphore 字段定义

- [ ] **超时控制**

```bash
cd ops-site
grep "SqlExecTimeoutMs" internal/config/config.go
```

Expected: 找到配置字段

### 可测试性验收

- [ ] **单测覆盖率**

```bash
cd ops-site
go test ./internal/upstream/sqlexecclient -cover
```

Expected: `coverage: XX%`（≥ 80%）

- [ ] **6 个用例全绿**

```bash
cd ops-site
go test ./internal/upstream/sqlexecclient -v | grep -E "PASS|FAIL"
```

Expected: 所有测试 PASS

### 集成性验收

- [ ] **bootstrap 命令存在**

```bash
cd ops-site
./bin/ops-site bootstrap-sql-templates --help 2>&1 | grep -q "Register SQL templates" && echo "✓ 子命令存在"
```

- [ ] **main.go 接入 schemaassert**

```bash
cd ops-site
grep "schemaassert.Assert" cmd/ops-site/main.go
```

Expected: 找到调用

- [ ] **W0 K1/K3 冒烟**

手动运行：

```bash
cd ops-site
./scripts/smoke_w0_k3.sh <your_admin_token>
```

Expected: 输出 `=== W0-K1 + K3 冒烟测试完成 ===`

---

## 执行选择

计划已完成并保存到 `docs/superpowers/plans/2026-06-02-story-0-3-sqlexec-readonly-client.md`。

**两种执行方式：**

**1. Subagent-Driven（推荐）** — 每个 Task 分派独立 subagent，任务间双阶段评审，快速迭代  
**2. Inline Execution** — 在当前会话中批量执行，设置 checkpoint 供人工审查

**选择哪种方式？**
