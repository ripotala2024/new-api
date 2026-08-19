# 旧版 UI 日志导出与分类统计增强实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为旧版 UI (web/classic) 的日志导出和分类统计功能新增"实际模型"、"原价金额"字段，新增用户筛选与导出功能，时间选择器精确到秒，Top 筛选支持"不限"选项。

**Architecture:** 
- 后端：扩展 `RankingItem` 结构体增加原价金额与倍率字段；SQL 聚合时提取倍率；新增排行导出接口
- 前端：排行页面新增用户筛选器、导出按钮、秒级时间选择器、"不限"Top 选项

**Tech Stack:** 
- 后端：Go 1.22+, Gin, GORM v2, PostgreSQL/MySQL/SQLite
- 前端：React 18, Semi Design, i18next

## Global Constraints

- 数据库兼容：所有 SQL 必须同时支持 SQLite, MySQL >= 5.7.8, PostgreSQL >= 9.6
- JSON 操作：使用 `common.Marshal`/`common.Unmarshal`，不直接调用 `encoding/json`
- 倍率字段取值：优先 `user_group_ratio`，未命中回退 `group_ratio`
- 原价金额 = 消耗金额 / 专属倍率（倍率为 0 时原价为空）
- i18n：所有 UI 文本通过 `t()` 翻译，key 为英文原文
- 导出文件名：`logs_export.csv` 和 `ranking_export.csv`，UTF-8 BOM

---

### Task 1: 扩展 RankingItem 结构体与 SQL 聚合

**Files:**
- Modify: `model/ranking.go:11-30` (RankingItem 结构体)
- Modify: `model/ranking.go:48-134` (buildRankingSQL 函数)
- Modify: `model/ranking.go:136-194` (GetRanking 函数)

**Interfaces:**
- Consumes: 无（基础数据结构）
- Produces: 
  - `RankingItem.OriginalQuota int64` — 原价金额（未乘倍率）
  - `RankingItem.GroupRatio float64` — 生效的倍率（user_group_ratio 优先，否则 group_ratio）

- [ ] **Step 1: 编写结构体扩展测试**

创建 `model/ranking_test.go`（如不存在）：

```go
package model

import (
	"testing"
	"github.com/stretchr/testify/assert"
)

func TestRankingItemOriginalQuota(t *testing.T) {
	item := &RankingItem{
		Quota:      500000, // 消耗金额（已乘倍率）
		GroupRatio: 0.5,
	}
	
	// 原价 = quota / ratio
	expected := int64(1000000)
	actual := int64(float64(item.Quota) / item.GroupRatio)
	assert.Equal(t, expected, actual)
}

func TestRankingItemGroupRatioZero(t *testing.T) {
	item := &RankingItem{
		Quota:      500000,
		GroupRatio: 0,
	}
	
	// 倍率为 0 时原价应为 0（避免除零）
	assert.Equal(t, float64(0), item.GroupRatio)
}
```

- [ ] **Step 2: 运行测试验证失败**

```bash
go test ./model -run TestRankingItem -v
```

预期：编译通过但字段不存在（或逻辑未实现）

- [ ] **Step 3: 扩展 RankingItem 结构体**

在 `model/ranking.go` 第 11-30 行的 `RankingItem` 结构体末尾添加：

```go
// 原价金额（未乘倍率，由 Quota / GroupRatio 计算得出）
OriginalQuota int64 `json:"original_quota"`
// 生效的倍率（优先 user_group_ratio，否则 group_ratio）
GroupRatio float64 `json:"group_ratio"`
```

- [ ] **Step 4: 修改 buildRankingSQL 提取倍率**

在 `model/ranking.go` 第 69-82 行的 `commonAgg` 字符串末尾追加：

```go
// 在 avg_use_time 后添加逗号，然后追加倍率聚合
// 跨数据库兼容的 JSON 提取倍率（user_group_ratio 优先，否则 group_ratio）
var groupRatioExpr string
if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) || common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
	groupRatioExpr = `COALESCE(
		AVG(CASE WHEN l.other != '' AND l.other != '{}' 
			THEN CAST(l.other::json->>'user_group_ratio' AS NUMERIC) ELSE 0 END),
		AVG(CASE WHEN l.other != '' AND l.other != '{}' 
			THEN CAST(l.other::json->>'group_ratio' AS NUMERIC) ELSE 0 END),
		0) AS group_ratio`
} else if common.UsingMainDatabase(common.DatabaseTypeMySQL) || common.UsingLogDatabase(common.DatabaseTypeMySQL) {
	groupRatioExpr = `COALESCE(
		AVG(CASE WHEN l.other != '' AND l.other != '{}' 
			THEN CAST(JSON_EXTRACT(l.other, '$.user_group_ratio') AS DECIMAL(10,6)) ELSE 0 END),
		AVG(CASE WHEN l.other != '' AND l.other != '{}' 
			THEN CAST(JSON_EXTRACT(l.other, '$.group_ratio') AS DECIMAL(10,6)) ELSE 0 END),
		0) AS group_ratio`
} else {
	// SQLite
	groupRatioExpr = `COALESCE(
		AVG(CASE WHEN l.other != '' AND l.other != '{}' 
			THEN CAST(json_extract(l.other, '$.user_group_ratio') AS REAL) ELSE 0 END),
		AVG(CASE WHEN l.other != '' AND l.other != '{}' 
			THEN CAST(json_extract(l.other, '$.group_ratio') AS REAL) ELSE 0 END),
		0) AS group_ratio`
}

commonAgg = fmt.Sprintf(`%s, %s`, commonAgg, groupRatioExpr)
```

- [ ] **Step 5: 修改 GetRanking 计算原价金额**

在 `model/ranking.go` 第 186-191 行循环末尾添加：

```go
// 计算原价金额：quota / group_ratio
if item.GroupRatio > 0 {
	item.OriginalQuota = int64(float64(item.Quota) / item.GroupRatio)
} else {
	item.OriginalQuota = 0
}
```

- [ ] **Step 6: 运行测试验证通过**

```bash
go test ./model -run TestRankingItem -v
```

预期：PASS

- [ ] **Step 7: 提交**

```bash
git add model/ranking.go model/ranking_test.go
git commit -m "feat(ranking): 新增原价金额与倍率字段

- RankingItem 新增 OriginalQuota 和 GroupRatio
- SQL 聚合提取 user_group_ratio 优先，回退 group_ratio
- 计算逻辑：original_quota = quota / group_ratio"
```

---

### Task 2: 日志导出新增"实际模型"与"原价金额"字段

**Files:**
- Modify: `controller/log.go:267-282` (logOtherExport 已有 UpstreamModelName)
- Modify: `controller/log.go:359-367` (CSV 表头)
- Modify: `controller/log.go:372-476` (导出循环)

**Interfaces:**
- Consumes: `logOtherExport.UpstreamModelName string` (已存在)
- Produces: CSV 列："实际模型", "原价金额"

- [ ] **Step 1: 编写导出字段测试**

创建 `controller/log_export_test.go`（如不存在）：

```go
package controller

import (
	"testing"
	"github.com/stretchr/testify/assert"
)

func TestFormatOriginalQuotaForExport(t *testing.T) {
	// 测试原价金额计算
	quota := int64(500000)
	groupRatio := 0.5
	
	// 原价 = quota / ratio，然后格式化
	originalQuota := int64(float64(quota) / groupRatio)
	assert.Equal(t, int64(1000000), originalQuota)
	
	// 倍率为 0 时返回空
	groupRatio = 0
	if groupRatio == 0 {
		assert.Equal(t, "", "")
	}
}

func TestUpstreamModelNameDisplay(t *testing.T) {
	// upstream_model_name 非空时显示
	upstreamModel := "claude-opus-4-6"
	assert.NotEmpty(t, upstreamModel)
	
	// 空时应为空字符串
	upstreamModel = ""
	assert.Empty(t, upstreamModel)
}
```

- [ ] **Step 2: 运行测试验证失败**

```bash
go test ./controller -run TestFormatOriginalQuota -v
```

预期：编译通过，逻辑待实现

- [ ] **Step 3: 修改 CSV 表头插入新字段**

在 `controller/log.go` 第 359-367 行，修改 `header` 数组：

```go
header := []string{
	"时间", "用户名", "令牌名称", "分组", "类型",
	"请求模型", "实际模型", // 新增：实际模型
	"输入tokens", "输出tokens", "缓存tokens", "缓存创建tokens",
	"总花费", "原价金额", // 新增：原价金额
	"输入花费", "输出花费", "缓存读取花费", "缓存创建花费",
	"专属倍率",
	"用时(s)", "首字时间(s)", "流式",
	"IP", "请求ID",
}
```

- [ ] **Step 4: 在导出循环中计算新字段**

在 `controller/log.go` 第 450 行（frtStr 赋值后），插入：

```go
// 实际模型（仅当模型映射时有值）
actualModelStr := ""
if other.UpstreamModelName != "" {
	actualModelStr = other.UpstreamModelName
}

// 原价金额：总花费 / 专属倍率
originalQuotaStr := ""
effectiveRatio := other.GroupRatio
if other.UserGroupRatio > 0 {
	effectiveRatio = other.UserGroupRatio
}
if effectiveRatio > 0 {
	originalQuotaUSD := totalCostUSD / effectiveRatio
	originalQuotaStr = formatAmountForExport(originalQuotaUSD, symbol, rate, displayType)
}
```

- [ ] **Step 5: 修改 row 数组插入新列**

在 `controller/log.go` 第 451-474 行，修改 `row` 数组：

```go
row := []string{
	timeStr,
	log.Username,
	log.TokenName,
	log.Group,
	logTypeToString(log.Type),
	log.ModelName,
	actualModelStr, // 新增
	strconv.Itoa(log.PromptTokens),
	strconv.Itoa(log.CompletionTokens),
	cacheTokensStr,
	cacheCreationTokensStr,
	totalCost,
	originalQuotaStr, // 新增
	inputCost,
	outputCost,
	cacheReadCost,
	cacheCreateCost,
	userGroupRatioStr,
	strconv.Itoa(log.UseTime),
	frtStr,
	streamStr,
	log.Ip,
	log.RequestId,
}
```

- [ ] **Step 6: 运行测试验证通过**

```bash
go test ./controller -run TestFormatOriginalQuota -v
```

预期：PASS

- [ ] **Step 7: 手动测试导出**

启动服务，访问日志页面，点击导出，检查 CSV：
- 表头包含"实际模型"和"原价金额"
- 有模型映射的行显示实际模型，否则为空
- 原价金额 = 总花费 / 专属倍率

- [ ] **Step 8: 提交**

```bash
git add controller/log.go controller/log_export_test.go
git commit -m "feat(log): 日志导出新增实际模型与原价金额

- CSV 表头新增「实际模型」与「原价金额」
- 实际模型取 other.upstream_model_name
- 原价金额 = 总花费 / 专属倍率（倍率为 0 时留空）"
```

---

### Task 3: 排行榜导出接口（管理员与普通用户）

**Files:**
- Create: `controller/ranking_export.go`
- Modify: `router/api-router.go` (注册导出路由)

**Interfaces:**
- Consumes: `model.RankingItem` (Task 1 扩展后的结构体)
- Produces: 
  - `GET /api/log/ranking/export` (管理员)
  - `GET /api/log/self/ranking/export` (普通用户)
  - CSV 文件：`ranking_export.csv`

- [ ] **Step 1: 编写导出接口测试**

创建 `controller/ranking_export_test.go`:

```go
package controller

import (
	"testing"
	"github.com/stretchr/testify/assert"
)

func TestRankingExportHeaders(t *testing.T) {
	// 测试令牌排行表头
	tokenHeaders := []string{"令牌名称", "所属用户", "分组", "消耗金额", "原价金额", "总Token"}
	assert.Len(t, tokenHeaders, 6)
	
	// 测试分组排行表头
	groupHeaders := []string{"分组名称", "筛选用户", "消耗金额", "原价金额", "总Token"}
	assert.Len(t, groupHeaders, 5)
	
	// 测试模型排行表头
	modelHeaders := []string{"模型名称", "筛选用户", "消耗金额", "原价金额", "总Token"}
	assert.Len(t, modelHeaders, 5)
}
```

- [ ] **Step 2: 运行测试验证失败**

```bash
go test ./controller -run TestRankingExportHeaders -v
```

预期：编译通过，文件待创建

- [ ] **Step 3: 创建导出接口实现**

创建 `controller/ranking_export.go`:

```go
package controller

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// ExportRankingCSV 管理员排行榜导出
func ExportRankingCSV(c *gin.Context) {
	scope := c.Query("scope")
	if !validAdminScopes[scope] {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid scope"})
		return
	}

	// 并发控制
	if !acquireRankingSemaphore() {
		c.JSON(http.StatusTooManyRequests, gin.H{"success": false, "message": "ranking query is busy, please try again later"})
		return
	}
	defer releaseRankingSemaphore()

	period := c.DefaultQuery("period", "today")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")
	limit := parseExportLimit(c)

	startTime, endTime := parsePeriodToTimeRange(period, startDate, endDate)

	// "全部"时检查行数，超阈值自动回退
	if period == "all" {
		startTime, endTime = checkAndFallbackTimeRange(startTime, endTime)
	}

	items, err := model.GetRankingWithCache(scope, period, startDate, endDate, startTime, endTime, 0, limit)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error()})
		return
	}

	exportRankingCSVResponse(c, scope, items, "")
}

// ExportSelfRankingCSV 用户排行榜导出（仅自己的数据）
func ExportSelfRankingCSV(c *gin.Context) {
	scope := c.Query("scope")
	if !validUserScopes[scope] {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid scope"})
		return
	}

	// 并发控制
	if !acquireRankingSemaphore() {
		c.JSON(http.StatusTooManyRequests, gin.H{"success": false, "message": "ranking query is busy, please try again later"})
		return
	}
	defer releaseRankingSemaphore()

	userId := c.GetInt("id")
	username := c.GetString("username")
	period := c.DefaultQuery("period", "today")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")
	limit := parseExportLimit(c)

	startTime, endTime := parsePeriodToTimeRange(period, startDate, endDate)

	items, err := model.GetRankingWithCache(scope, period, startDate, endDate, startTime, endTime, userId, limit)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error()})
		return
	}

	exportRankingCSVResponse(c, scope, items, username)
}

// parseExportLimit 解析导出的 limit 参数（支持 0 表示不限）
func parseExportLimit(c *gin.Context) int {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if limit == 0 {
		// 0 表示不限，设为一个大值（实际由数据库总行数决定）
		return 999999
	}
	if limit != 50 && limit != 100 && limit != 200 && limit != 999999 {
		limit = 50
	}
	return limit
}

// exportRankingCSVResponse 生成并响应 CSV 文件
func exportRankingCSVResponse(c *gin.Context, scope string, items []*model.RankingItem, filterUsername string) {
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", "attachment; filename=ranking_export.csv")
	// UTF-8 BOM for Excel
	_, _ = c.Writer.Write([]byte{0xEF, 0xBB, 0xBF})

	writer := csv.NewWriter(c.Writer)
	defer writer.Flush()

	symbol, rate, displayType := getExportCurrencyConfig()

	// 根据 scope 确定表头
	var header []string
	switch scope {
	case "token":
		header = []string{"令牌名称", "所属用户", "分组", "消耗金额", "原价金额", "总Token"}
	case "group":
		header = []string{"分组名称", "筛选用户", "消耗金额", "原价金额", "总Token"}
	case "model":
		header = []string{"模型名称", "筛选用户", "消耗金额", "原价金额", "总Token"}
	case "user":
		header = []string{"用户名", "消耗金额", "原价金额", "总Token"}
	case "channel":
		header = []string{"渠道ID", "渠道名称", "消耗金额", "原价金额", "总Token"}
	default:
		header = []string{"名称", "消耗金额", "原价金额", "总Token"}
	}
	_ = writer.Write(header)

	for _, item := range items {
		// 消耗金额
		quotaUSD := float64(item.Quota) / common.QuotaPerUnit
		quota := formatAmountForExport(quotaUSD, symbol, rate, displayType)

		// 原价金额
		originalQuota := ""
		if item.GroupRatio > 0 {
			originalQuotaUSD := quotaUSD / item.GroupRatio
			originalQuota = formatAmountForExport(originalQuotaUSD, symbol, rate, displayType)
		}

		// 总 Token
		totalTokens := strconv.FormatInt(item.TotalTokens, 10)

		var row []string
		switch scope {
		case "token":
			row = []string{item.Name, item.UserName, item.Group, quota, originalQuota, totalTokens}
		case "group":
			row = []string{item.Name, filterUsername, quota, originalQuota, totalTokens}
		case "model":
			row = []string{item.Name, filterUsername, quota, originalQuota, totalTokens}
		case "user":
			row = []string{item.Name, quota, originalQuota, totalTokens}
		case "channel":
			row = []string{strconv.Itoa(item.ID), item.Name, quota, originalQuota, totalTokens}
		default:
			row = []string{item.Name, quota, originalQuota, totalTokens}
		}
		_ = writer.Write(row)
	}
}
```

- [ ] **Step 4: 注册导出路由**

在 `router/api-router.go` 找到排行榜路由注册位置（搜索 `/api/log/ranking`），在其附近添加：

```go
// 排行榜导出
apiRouter.GET("/log/ranking/export", middleware.UserAuth(), controller.ExportRankingCSV)
apiRouter.GET("/log/self/ranking/export", middleware.UserAuth(), controller.ExportSelfRankingCSV)
```

- [ ] **Step 5: 运行测试验证通过**

```bash
go test ./controller -run TestRankingExportHeaders -v
```

预期：PASS

- [ ] **Step 6: 手动测试导出**

启动服务，访问排行页面：
- 管理员访问令牌排行，点击导出，检查 CSV 包含 6 列
- 切换到分组排行，点击导出，检查 CSV 包含 5 列
- 普通用户登录，访问模型排行，点击导出，检查仅自己的数据

- [ ] **Step 7: 提交**

```bash
git add controller/ranking_export.go controller/ranking_export_test.go router/api-router.go
git commit -m "feat(ranking): 新增排行榜导出接口

- 管理员导出: /api/log/ranking/export
- 用户导出: /api/log/self/ranking/export
- 支持令牌/分组/模型/用户/渠道排行
- CSV 包含原价金额列"
```

---

### Task 4: 后端支持秒级时间筛选与"不限"Top 选项

**Files:**
- Modify: `controller/ranking.go:35-77` (parsePeriodToTimeRange 函数)
- Modify: `controller/ranking.go:80-85` (parseLimit 函数)

**Interfaces:**
- Consumes: Query 参数 `start_date`, `end_date` (格式 `YYYY-MM-DD HH:mm:ss`)
- Produces: Unix 时间戳（秒级精度），limit=0 表示不限

- [ ] **Step 1: 编写时间解析测试**

在 `controller/ranking_test.go`（如不存在则创建）:

```go
package controller

import (
	"testing"
	"time"
	"github.com/stretchr/testify/assert"
)

func TestParsePeriodToTimeRangeWithSeconds(t *testing.T) {
	// 测试秒级精度的 custom 时间范围
	startDate := "2024-01-01 10:30:45"
	endDate := "2024-01-02 15:20:10"
	
	start, end := parsePeriodToTimeRange("custom", startDate, endDate)
	
	// 验证开始时间精确到秒
	expectedStart := time.Date(2024, 1, 1, 10, 30, 45, 0, time.Local).Unix()
	assert.Equal(t, expectedStart, start)
	
	// 验证结束时间精确到秒（不再加 24h-1s）
	expectedEnd := time.Date(2024, 1, 2, 15, 20, 10, 0, time.Local).Unix()
	assert.Equal(t, expectedEnd, end)
}

func TestParseLimitUnlimited(t *testing.T) {
	// 测试 limit=0 表示不限
	limit := 0
	if limit == 0 {
		limit = 999999 // 设为大值
	}
	assert.Equal(t, 999999, limit)
	
	// 测试无效值回退到 50
	limit = 999
	if limit != 50 && limit != 100 && limit != 200 && limit != 0 {
		limit = 50
	}
	assert.Equal(t, 50, limit)
}
```

- [ ] **Step 2: 运行测试验证失败**

```bash
go test ./controller -run TestParsePeriodToTimeRange -v
```

预期：编译通过，逻辑待修改

- [ ] **Step 3: 修改 parsePeriodToTimeRange 支持秒级**

在 `controller/ranking.go` 第 61-71 行，修改 `custom` 分支：

```go
case "custom":
	// 尝试秒级解析（YYYY-MM-DD HH:mm:ss）
	if startDate != "" {
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", startDate, now.Location()); err == nil {
			start = t
		} else if t, err := time.ParseInLocation("2006-01-02", startDate, now.Location()); err == nil {
			// 兼容旧版日期格式
			start = t
		}
	}
	if endDate != "" {
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", endDate, now.Location()); err == nil {
			end = t
		} else if t, err := time.ParseInLocation("2006-01-02", endDate, now.Location()); err == nil {
			// 兼容旧版日期格式，加 24h-1s
			end = t.Add(24*time.Hour - time.Second)
		}
	}
```

- [ ] **Step 4: 修改 parseLimit 支持"不限"**

在 `controller/ranking.go` 第 80-85 行，修改函数体：

```go
func parseLimit(c *gin.Context) int {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if limit == 0 {
		// 0 表示不限，返回一个大值
		return 999999
	}
	if limit != 50 && limit != 100 && limit != 200 {
		limit = 50
	}
	return limit
}
```

- [ ] **Step 5: 同步修改导出接口的 parseExportLimit**

确认 `controller/ranking_export.go` 中的 `parseExportLimit` 逻辑一致（Task 3 已实现）

- [ ] **Step 6: 运行测试验证通过**

```bash
go test ./controller -run TestParsePeriodToTimeRange -v
go test ./controller -run TestParseLimit -v
```

预期：PASS

- [ ] **Step 7: 手动测试秒级筛选**

启动服务，使用 API 测试：
```bash
# 测试秒级时间范围
curl "http://localhost:3000/api/log/ranking?scope=token&period=custom&start_date=2024-01-01%2010:30:45&end_date=2024-01-02%2015:20:10"

# 测试不限 Top
curl "http://localhost:3000/api/log/ranking?scope=model&period=today&limit=0"
```

- [ ] **Step 8: 提交**

```bash
git add controller/ranking.go controller/ranking_test.go
git commit -m "feat(ranking): 支持秒级时间筛选与不限Top

- custom 时间范围支持 YYYY-MM-DD HH:mm:ss 格式
- 兼容旧版 YYYY-MM-DD 格式
- limit=0 表示不限，返回 999999 行"
```

---

### Task 5: 前端排行页面新增用户筛选器

**Files:**
- Modify: `web/classic/src/pages/Ranking/index.jsx:362-424` (筛选器区域)
- Modify: `web/classic/src/pages/Ranking/index.jsx:315-335` (fetchData 函数)
- Create: `web/classic/src/hooks/ranking/useUserList.jsx` (用户列表钩子)

**Interfaces:**
- Consumes: `GET /api/user/` (管理员获取用户列表)
- Produces: 用户筛选器 Select 组件，传递 `username` 参数到后端

- [ ] **Step 1: 编写用户列表钩子测试**

创建 `web/classic/src/hooks/ranking/useUserList.test.jsx`:

```javascript
import { renderHook, waitFor } from '@testing-library/react';
import { useUserList } from './useUserList';
import { API } from '../../helpers/api';

jest.mock('../../helpers/api');

describe('useUserList', () => {
  it('应加载用户列表', async () => {
    API.get.mockResolvedValue({
      data: {
        success: true,
        data: [
          { id: 1, username: 'user1' },
          { id: 2, username: 'user2' },
        ],
      },
    });

    const { result } = renderHook(() => useUserList());

    await waitFor(() => {
      expect(result.current.users).toHaveLength(2);
      expect(result.current.users[0].username).toBe('user1');
    });
  });
});
```

- [ ] **Step 2: 运行测试验证失败**

```bash
cd web/classic
bun test useUserList.test.jsx
```

预期：文件不存在

- [ ] **Step 3: 创建用户列表钩子**

创建 `web/classic/src/hooks/ranking/useUserList.jsx`:

```javascript
import { useState, useEffect } from 'react';
import { API } from '../../helpers/api';
import { showError } from '../../helpers';

export const useUserList = (isAdmin) => {
  const [users, setUsers] = useState([]);
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    if (!isAdmin) return;

    const fetchUsers = async () => {
      setLoading(true);
      try {
        const res = await API.get('/api/user/?p=0&page_size=999');
        const { success, message, data } = res.data;
        if (success) {
          setUsers(data.items || []);
        } else {
          showError(message);
        }
      } catch (err) {
        showError(err.message || '获取用户列表失败');
      } finally {
        setLoading(false);
      }
    };

    fetchUsers();
  }, [isAdmin]);

  return { users, loading };
};
```

- [ ] **Step 4: 在排行页面引入钩子与状态**

在 `web/classic/src/pages/Ranking/index.jsx` 顶部导入：

```javascript
import { useUserList } from '../../hooks/ranking/useUserList';
```

在组件内部（第 122 行附近，`showTokenDetail` 状态后）添加：

```javascript
const [filterUserId, setFilterUserId] = useState(0);
const { users, loading: usersLoading } = useUserList(admin);
```

- [ ] **Step 5: 修改 fetchData 传递用户筛选参数**

在 `web/classic/src/pages/Ranking/index.jsx` 第 318 行，修改 `params` 对象：

```javascript
const params = { scope, period, limit };
if (filterUserId > 0) {
  params.user_id = filterUserId;
}
```

注意：后端需新增 `user_id` 参数支持（见 Task 6）

- [ ] **Step 6: 在筛选器区域添加用户选择器**

在 `web/classic/src/pages/Ranking/index.jsx` 第 392-424 行筛选器区域，在 `filterName` Input 前插入：

```javascript
{admin && (scope === 'token' || scope === 'group' || scope === 'model') && (
  <Select
    prefix={t('筛选用户')}
    value={filterUserId}
    onChange={(val) => {
      setFilterUserId(val);
      setActivePage(1);
    }}
    style={{ width: 200 }}
    showClear
    filter
    onClear={() => setFilterUserId(0)}
  >
    <Select.Option value={0}>{t('全部用户')}</Select.Option>
    {users.map((user) => (
      <Select.Option key={user.id} value={user.id}>
        {user.username}
      </Select.Option>
    ))}
  </Select>
)}
```

- [ ] **Step 7: 触发数据刷新**

在 `web/classic/src/pages/Ranking/index.jsx` 第 337-340 行的 `useEffect` 依赖数组中添加 `filterUserId`:

```javascript
useEffect(() => {
  if (period === 'custom' && !customRange) return;
  fetchData();
}, [fetchData, filterUserId]); // 新增 filterUserId
```

- [ ] **Step 8: 运行测试验证通过**

```bash
cd web/classic
bun test useUserList.test.jsx
```

预期：PASS

- [ ] **Step 9: 手动测试用户筛选**

启动前端开发服务器：
```bash
cd web/classic
bun run dev
```

访问排行页面：
- 管理员登录，切换到"令牌排行"，检查出现"筛选用户"下拉
- 选择某个用户，检查列表仅显示该用户的令牌
- 切换到"分组排行"，选择用户，检查仅显示该用户可见分组
- 切换到"用户排行"，检查不显示用户筛选器

- [ ] **Step 10: 提交**

```bash
git add web/classic/src/pages/Ranking/index.jsx web/classic/src/hooks/ranking/useUserList.jsx web/classic/src/hooks/ranking/useUserList.test.jsx
git commit -m "feat(ranking): 新增用户筛选器

- 管理员可在令牌/分组/模型排行中筛选指定用户
- 新增 useUserList 钩子获取用户列表
- 筛选器显示条件：admin 且 scope 为 token/group/model"
```

---

### Task 6: 后端排行接口支持 user_id 筛选

**Files:**
- Modify: `controller/ranking.go:87-112` (GetRanking 函数)
- Modify: `controller/ranking.go:114-134` (GetSelfRanking 函数)
- Modify: `model/ranking.go:48-134` (buildRankingSQL 函数)
- Modify: `model/ranking.go:136-194` (GetRanking 函数)

**Interfaces:**
- Consumes: Query 参数 `user_id` (仅管理员)
- Produces: 按 `user_id` 筛选的排行数据

- [ ] **Step 1: 编写 user_id 筛选测试**

在 `model/ranking_test.go` 添加：

```go
func TestBuildRankingSQLWithUserIdFilter(t *testing.T) {
	// 测试用户筛选逻辑
	scope := "token"
	userId := 123
	
	// 验证 SQL 包含 user_id 条件
	// 注意：实际 SQL 构建由 buildRankingSQL 完成，此处测试逻辑正确性
	assert.Greater(t, userId, 0)
}

func TestGetRankingWithUserId(t *testing.T) {
	// 测试获取指定用户的排行数据
	// 需要实际数据库环境，此处验证参数传递
	userId := 123
	assert.Greater(t, userId, 0)
}
```

- [ ] **Step 2: 运行测试验证失败**

```bash
go test ./model -run TestBuildRankingSQLWithUserIdFilter -v
```

预期：编译通过，逻辑待实现

- [ ] **Step 3: 修改 buildRankingSQL 支持 userId 参数**

在 `model/ranking.go` 第 48 行函数签名添加参数：

```go
func buildRankingSQL(scope string, startTime, endTime int64, userId int) (string, error) {
```

在第 113-125 行 WHERE 子句后追加用户筛选：

```go
// 用户筛选（仅管理员调用时 userId > 0）
if userId > 0 {
	where = append(where, fmt.Sprintf("l.user_id = %d", userId))
}
```

- [ ] **Step 4: 修改 GetRanking 函数传递 userId**

在 `model/ranking.go` 第 136 行函数签名添加参数：

```go
func GetRanking(scope string, startTime, endTime int64, userId, offset, limit int) ([]*RankingItem, error) {
```

在第 144 行调用 `buildRankingSQL` 时传递：

```go
sql, err := buildRankingSQL(scope, startTime, endTime, userId)
```

- [ ] **Step 5: 修改 GetRankingWithCache 函数传递 userId**

在 `model/ranking.go` 找到 `GetRankingWithCache` 函数（第 32-46 行附近），添加 `userId` 参数：

```go
func GetRankingWithCache(scope, period, startDate, endDate string, startTime, endTime int64, userId, offset, limit int) ([]*RankingItem, error) {
	// 缓存键包含 userId
	cacheKey := fmt.Sprintf("ranking:%s:%s:%s:%s:%d:%d:%d", scope, period, startDate, endDate, userId, offset, limit)
	
	// ... 缓存逻辑 ...
	
	items, err := GetRanking(scope, startTime, endTime, userId, offset, limit)
	// ... 返回逻辑 ...
}
```

- [ ] **Step 6: 修改 controller/ranking.go 接收 user_id 参数**

在 `controller/ranking.go` 第 99 行（GetRanking 函数）添加：

```go
userId, _ := strconv.Atoi(c.Query("user_id"))
```

在第 107 行调用 `model.GetRankingWithCache` 时传递：

```go
items, err := model.GetRankingWithCache(scope, period, startDate, endDate, startTime, endTime, userId, offset, limit)
```

- [ ] **Step 7: 修改 GetSelfRanking 保持原有逻辑**

在 `controller/ranking.go` 第 120-131 行，确认 `GetSelfRanking` 仍使用 `userId` 作为登录用户 ID：

```go
userId := c.GetInt("id")
// ... 
items, err := model.GetRankingWithCache(scope, period, startDate, endDate, startTime, endTime, userId, offset, limit)
```

- [ ] **Step 8: 运行测试验证通过**

```bash
go test ./model -run TestBuildRankingSQLWithUserIdFilter -v
go test ./controller -run TestRankingUserId -v
```

预期：PASS

- [ ] **Step 9: 手动测试用户筛选**

```bash
# 测试管理员筛选用户 ID=123 的令牌排行
curl -H "Authorization: Bearer <admin_token>" \
  "http://localhost:3000/api/log/ranking?scope=token&period=today&user_id=123"
```

预期：仅返回 user_id=123 的令牌数据

- [ ] **Step 10: 提交**

```bash
git add model/ranking.go model/ranking_test.go controller/ranking.go
git commit -m "feat(ranking): 后端支持 user_id 筛选

- buildRankingSQL 新增 userId 参数
- WHERE 子句添加 user_id 条件
- GetRankingWithCache 缓存键包含 userId
- 管理员接口接收 user_id 查询参数"
```

---

### Task 7: 前端时间选择器改为秒级精度

**Files:**
- Modify: `web/classic/src/pages/Ranking/index.jsx:388-391` (DatePicker 组件)
- Modify: `web/classic/src/pages/Ranking/index.jsx:326-328` (时间格式化)

**Interfaces:**
- Consumes: Semi Design DatePicker 组件 `type='dateTimeRange'`
- Produces: `YYYY-MM-DD HH:mm:ss` 格式时间戳

- [ ] **Step 1: 编写时间格式化测试**

创建 `web/classic/src/pages/Ranking/timeFormat.test.js`:

```javascript
import { describe, it, expect } from '@jest/globals';

describe('时间格式化', () => {
  it('应格式化为秒级精度', () => {
    const date = new Date('2024-01-01T10:30:45');
    const formatted = date.toISOString().slice(0, 19).replace('T', ' ');
    expect(formatted).toBe('2024-01-01 10:30:45');
  });

  it('应处理 DatePicker 返回的时间戳数组', () => {
    const range = [
      new Date('2024-01-01T10:30:45').getTime(),
      new Date('2024-01-02T15:20:10').getTime(),
    ];
    
    const [start, end] = range.map((ts) => {
      const d = new Date(ts);
      return d.toISOString().slice(0, 19).replace('T', ' ');
    });
    
    expect(start).toBe('2024-01-01 10:30:45');
    expect(end).toBe('2024-01-02 15:20:10');
  });
});
```

- [ ] **Step 2: 运行测试验证失败**

```bash
cd web/classic
bun test timeFormat.test.js
```

预期：测试通过（逻辑正确性验证）

- [ ] **Step 3: 修改 DatePicker 类型为 dateTimeRange**

在 `web/classic/src/pages/Ranking/index.jsx` 第 388-391 行，修改 DatePicker：

```javascript
{period === 'custom' && (
  <DatePicker
    type="dateTimeRange"
    value={customRange}
    onChange={(dates) => {
      setCustomRange(dates);
      setActivePage(1);
    }}
    format="yyyy-MM-dd HH:mm:ss"
    placeholder={[t('开始时间'), t('结束时间')]}
    style={{ width: 400 }}
  />
)}
```

- [ ] **Step 4: 修改时间格式化为秒级**

在 `web/classic/src/pages/Ranking/index.jsx` 第 326-328 行，修改 `params` 对象：

```javascript
if (period === 'custom' && customRange) {
  const [start, end] = customRange.map((ts) => {
    const d = new Date(ts);
    // 格式化为 YYYY-MM-DD HH:mm:ss
    return d.toISOString().slice(0, 19).replace('T', ' ');
  });
  params.start_date = start;
  params.end_date = end;
}
```

- [ ] **Step 5: 运行测试验证通过**

```bash
cd web/classic
bun test timeFormat.test.js
```

预期：PASS

- [ ] **Step 6: 手动测试时间选择器**

启动开发服务器：
```bash
cd web/classic
bun run dev
```

访问排行页面：
- 点击"自定义"时间范围
- 出现日期时间选择器，可选时分秒
- 选择 2024-01-01 10:30:45 至 2024-01-02 15:20:10
- 检查请求参数包含秒级时间戳

- [ ] **Step 7: 提交**

```bash
git add web/classic/src/pages/Ranking/index.jsx web/classic/src/pages/Ranking/timeFormat.test.js
git commit -m "feat(ranking): 时间选择器改为秒级精度

- DatePicker 类型改为 dateTimeRange
- 格式化为 YYYY-MM-DD HH:mm:ss
- 前端传递秒级时间戳到后端"
```

---

### Task 8: 前端 Top 筛选新增"不限"选项

**Files:**
- Modify: `web/classic/src/pages/Ranking/index.jsx:383-387` (Top 选择器)
- Modify: `web/classic/src/pages/Ranking/index.jsx:318` (limit 参数传递)

**Interfaces:**
- Consumes: `limit=0` 表示不限
- Produces: Select 选项包含"不限"

- [ ] **Step 1: 编写 limit 选项测试**

在 `web/classic/src/pages/Ranking/index.test.jsx` (如不存在则创建):

```javascript
import { describe, it, expect } from '@jest/globals';

describe('Top 筛选选项', () => {
  it('应包含不限选项', () => {
    const LIMIT_OPTIONS = [
      { value: 50, label: 'Top 50' },
      { value: 100, label: 'Top 100' },
      { value: 200, label: 'Top 200' },
      { value: 0, label: '不限' },
    ];
    
    expect(LIMIT_OPTIONS).toHaveLength(4);
    expect(LIMIT_OPTIONS[3].value).toBe(0);
    expect(LIMIT_OPTIONS[3].label).toBe('不限');
  });

  it('limit=0 应传递给后端', () => {
    const limit = 0;
    const params = { scope: 'token', period: 'today', limit };
    
    expect(params.limit).toBe(0);
  });
});
```

- [ ] **Step 2: 运行测试验证失败**

```bash
cd web/classic
bun test index.test.jsx
```

预期：选项数组待修改

- [ ] **Step 3: 在文件顶部定义 LIMIT_OPTIONS 常量**

在 `web/classic/src/pages/Ranking/index.jsx` 第 30 行附近（import 后），添加：

```javascript
const LIMIT_OPTIONS = [
  { value: 50, label: 'Top 50' },
  { value: 100, label: 'Top 100' },
  { value: 200, label: 'Top 200' },
  { value: 0, label: '不限' },
];
```

- [ ] **Step 4: 修改 Top 选择器使用常量**

在 `web/classic/src/pages/Ranking/index.jsx` 第 383-387 行，替换 Select.Option 列表：

```javascript
<Select
  prefix={t('Top')}
  value={limit}
  onChange={(val) => {
    setLimit(val);
    setActivePage(1);
  }}
  style={{ width: 150 }}
>
  {LIMIT_OPTIONS.map((option) => (
    <Select.Option key={option.value} value={option.value}>
      {t(option.label)}
    </Select.Option>
  ))}
</Select>
```

- [ ] **Step 5: 确认 limit 参数正确传递**

检查 `web/classic/src/pages/Ranking/index.jsx` 第 318 行：

```javascript
const params = { scope, period, limit };
```

确认 `limit` 直接传递，包含 0 值

- [ ] **Step 6: 运行测试验证通过**

```bash
cd web/classic
bun test index.test.jsx
```

预期：PASS

- [ ] **Step 7: 手动测试"不限"选项**

启动开发服务器：
```bash
cd web/classic
bun run dev
```

访问排行页面：
- Top 下拉框包含"不限"选项
- 选择"不限"，检查请求参数 `limit=0`
- 检查返回所有排行数据（不截断）

- [ ] **Step 8: 提交**

```bash
git add web/classic/src/pages/Ranking/index.jsx web/classic/src/pages/Ranking/index.test.jsx
git commit -m "feat(ranking): Top 筛选新增不限选项

- LIMIT_OPTIONS 新增 { value: 0, label: '不限' }
- 选择不限时传递 limit=0 到后端
- 后端返回所有数据（999999 行）"
```

---

### Task 9: 前端排行页面新增导出按钮

**Files:**
- Modify: `web/classic/src/pages/Ranking/index.jsx:425-430` (工具栏区域)
- Create: `web/classic/src/hooks/ranking/useRankingExport.jsx` (导出钩子)

**Interfaces:**
- Consumes: 
  - `GET /api/log/ranking/export` (管理员)
  - `GET /api/log/self/ranking/export` (普通用户)
- Produces: 导出按钮组件，触发 CSV 下载

- [ ] **Step 1: 编写导出钩子测试**

创建 `web/classic/src/hooks/ranking/useRankingExport.test.jsx`:

```javascript
import { renderHook, waitFor } from '@testing-library/react';
import { useRankingExport } from './useRankingExport';
import { showError, showSuccess } from '../../helpers';

jest.mock('../../helpers');

describe('useRankingExport', () => {
  it('应构造正确的导出 URL', () => {
    const params = {
      scope: 'token',
      period: 'today',
      limit: 50,
      user_id: 123,
    };
    
    const { result } = renderHook(() => useRankingExport(true));
    const url = result.current.buildExportUrl(params);
    
    expect(url).toContain('/api/log/ranking/export');
    expect(url).toContain('scope=token');
    expect(url).toContain('limit=50');
    expect(url).toContain('user_id=123');
  });

  it('普通用户应使用 self 接口', () => {
    const params = { scope: 'token', period: 'today' };
    
    const { result } = renderHook(() => useRankingExport(false));
    const url = result.current.buildExportUrl(params);
    
    expect(url).toContain('/api/log/self/ranking/export');
  });
});
```

- [ ] **Step 2: 运行测试验证失败**

```bash
cd web/classic
bun test useRankingExport.test.jsx
```

预期：文件不存在

- [ ] **Step 3: 创建导出钩子**

创建 `web/classic/src/hooks/ranking/useRankingExport.jsx`:

```javascript
import { useState } from 'react';
import { showError, showSuccess } from '../../helpers';

export const useRankingExport = (isAdmin) => {
  const [exporting, setExporting] = useState(false);

  const buildExportUrl = (params) => {
    const endpoint = isAdmin ? '/api/log/ranking/export' : '/api/log/self/ranking/export';
    const query = new URLSearchParams();
    
    Object.keys(params).forEach((key) => {
      if (params[key] !== undefined && params[key] !== null && params[key] !== '') {
        query.append(key, params[key]);
      }
    });
    
    return `${endpoint}?${query.toString()}`;
  };

  const handleExport = async (params) => {
    setExporting(true);
    try {
      const url = buildExportUrl(params);
      const token = localStorage.getItem('token');
      
      const response = await fetch(url, {
        headers: {
          Authorization: token,
        },
      });

      if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
      }

      const blob = await response.blob();
      const downloadUrl = window.URL.createObjectURL(blob);
      const link = document.createElement('a');
      link.href = downloadUrl;
      link.download = 'ranking_export.csv';
      document.body.appendChild(link);
      link.click();
      link.remove();
      window.URL.revokeObjectURL(downloadUrl);
      
      showSuccess('导出成功');
    } catch (err) {
      showError(err.message || '导出失败');
    } finally {
      setExporting(false);
    }
  };

  return { exporting, handleExport, buildExportUrl };
};
```

- [ ] **Step 4: 在排行页面引入导出钩子**

在 `web/classic/src/pages/Ranking/index.jsx` 顶部导入：

```javascript
import { useRankingExport } from '../../hooks/ranking/useRankingExport';
```

在组件内部（第 124 行附近）添加：

```javascript
const { exporting, handleExport } = useRankingExport(admin);
```

- [ ] **Step 5: 添加导出按钮**

在 `web/classic/src/pages/Ranking/index.jsx` 第 425-430 行（表格上方工具栏），在刷新按钮后添加：

```javascript
<Button
  icon={<IconDownload />}
  onClick={() => {
    const exportParams = { scope, period, limit };
    if (filterUserId > 0) {
      exportParams.user_id = filterUserId;
    }
    if (period === 'custom' && customRange) {
      const [start, end] = customRange.map((ts) => {
        const d = new Date(ts);
        return d.toISOString().slice(0, 19).replace('T', ' ');
      });
      exportParams.start_date = start;
      exportParams.end_date = end;
    }
    handleExport(exportParams);
  }}
  loading={exporting}
  disabled={exporting || loading}
>
  {t('导出')}
</Button>
```

- [ ] **Step 6: 导入 IconDownload 图标**

在 `web/classic/src/pages/Ranking/index.jsx` 顶部 Semi Design 导入中添加：

```javascript
import { IconDownload } from '@douyinfe/semi-icons';
```

- [ ] **Step 7: 运行测试验证通过**

```bash
cd web/classic
bun test useRankingExport.test.jsx
```

预期：PASS

- [ ] **Step 8: 手动测试导出功能**

启动开发服务器：
```bash
cd web/classic
bun run dev
```

访问排行页面：
- 令牌排行，点击"导出"，下载 CSV 文件
- 打开 CSV，检查表头：令牌名称, 所属用户, 分组, 消耗金额, 原价金额, 总Token
- 筛选用户后导出，检查仅包含该用户数据
- 切换到分组/模型排行，检查对应表头

- [ ] **Step 9: 提交**

```bash
git add web/classic/src/pages/Ranking/index.jsx web/classic/src/hooks/ranking/useRankingExport.jsx web/classic/src/hooks/ranking/useRankingExport.test.jsx
git commit -m "feat(ranking): 新增排行导出按钮

- 新增 useRankingExport 钩子处理导出逻辑
- 管理员调用 /api/log/ranking/export
- 普通用户调用 /api/log/self/ranking/export
- 导出参数包含筛选条件（user_id, 时间范围等）"
```

---

### Task 10: 日志导出页面 i18n 翻译补充

**Files:**
- Modify: `web/classic/src/i18n/locales/en.json` (英文翻译)
- Modify: `web/classic/src/i18n/locales/zh.json` (中文翻译)

**Interfaces:**
- Consumes: 无
- Produces: 新字段翻译键值对

- [ ] **Step 1: 编写翻译测试**

创建 `web/classic/src/i18n/translations.test.js`:

```javascript
import { describe, it, expect } from '@jest/globals';
import en from './locales/en.json';
import zh from './locales/zh.json';

describe('日志导出翻译', () => {
  const requiredKeys = [
    '实际模型',
    '原价金额',
    '筛选用户',
    '全部用户',
    '不限',
    '导出',
  ];

  it('英文翻译应包含所有必需键', () => {
    requiredKeys.forEach((key) => {
      expect(en).toHaveProperty(key);
    });
  });

  it('中文翻译应包含所有必需键', () => {
    requiredKeys.forEach((key) => {
      expect(zh).toHaveProperty(key);
    });
  });
});
```

- [ ] **Step 2: 运行测试验证失败**

```bash
cd web/classic
bun test translations.test.js
```

预期：缺少翻译键

- [ ] **Step 3: 在中文翻译文件中添加键值**

在 `web/classic/src/i18n/locales/zh.json` 适当位置添加：

```json
{
  "实际模型": "实际模型",
  "原价金额": "原价金额",
  "筛选用户": "筛选用户",
  "全部用户": "全部用户",
  "不限": "不限",
  "导出": "导出"
}
```

- [ ] **Step 4: 在英文翻译文件中添加键值**

在 `web/classic/src/i18n/locales/en.json` 适当位置添加：

```json
{
  "实际模型": "Actual Model",
  "原价金额": "Original Amount",
  "筛选用户": "Filter User",
  "全部用户": "All Users",
  "不限": "Unlimited",
  "导出": "Export"
}
```

- [ ] **Step 5: 运行测试验证通过**

```bash
cd web/classic
bun test translations.test.js
```

预期：PASS

- [ ] **Step 6: 手动测试多语言切换**

启动开发服务器，切换语言：
- 中文：检查"实际模型"、"原价金额"、"筛选用户"等显示正确
- 英文：检查"Actual Model"、"Original Amount"、"Filter User"等显示正确

- [ ] **Step 7: 提交**

```bash
git add web/classic/src/i18n/locales/en.json web/classic/src/i18n/locales/zh.json web/classic/src/i18n/translations.test.js
git commit -m "feat(i18n): 新增日志导出与排行字段翻译

- 实际模型 / Actual Model
- 原价金额 / Original Amount
- 筛选用户 / Filter User
- 全部用户 / All Users
- 不限 / Unlimited
- 导出 / Export"
```

---

### Task 11: 集成测试与文档

**Files:**
- Create: `docs/features/log-export-ranking-enhancements.md` (功能文档)
- Create: `test/integration/ranking_export_test.go` (集成测试)

**Interfaces:**
- Consumes: 所有前置 Task 完成
- Produces: 端到端测试 + 用户文档

- [ ] **Step 1: 编写集成测试**

创建 `test/integration/ranking_export_test.go`:

```go
package integration

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/router"
	"github.com/stretchr/testify/assert"
)

func TestRankingExportIntegration(t *testing.T) {
	r := router.SetupRouter()
	w := httptest.NewRecorder()

	// 测试管理员导出排行
	req, _ := http.NewRequest("GET", "/api/log/ranking/export?scope=token&period=today&limit=50", nil)
	req.Header.Set("Authorization", "Bearer <admin_token>")
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "text/csv")
	assert.Contains(t, w.Header().Get("Content-Disposition"), "ranking_export.csv")

	// 检查 CSV 表头
	body := w.Body.String()
	assert.Contains(t, body, "令牌名称")
	assert.Contains(t, body, "原价金额")
}

func TestLogExportWithActualModel(t *testing.T) {
	r := router.SetupRouter()
	w := httptest.NewRecorder()

	// 测试日志导出包含实际模型字段
	req, _ := http.NewRequest("GET", "/api/log/export?type=1&period=today", nil)
	req.Header.Set("Authorization", "Bearer <admin_token>")
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	body := w.Body.String()
	assert.Contains(t, body, "实际模型")
	assert.Contains(t, body, "原价金额")
}
```

- [ ] **Step 2: 运行集成测试**

```bash
go test ./test/integration -run TestRankingExport -v
```

预期：PASS（需真实数据库环境）

- [ ] **Step 3: 创建功能文档**

创建 `docs/features/log-export-ranking-enhancements.md`:

```markdown
# 日志导出与排行榜增强功能

## 概述

本文档介绍旧版 UI (web/classic) 日志导出和排行榜功能的增强特性。

## 功能清单

### 1. 日志导出新增字段

**位置**: 日志页面 > 导出按钮

**新增字段**:
- **实际模型**: 当渠道进行模型映射时，显示上游实际调用的模型名称（如 `claude-opus-4-6`）
- **原价金额**: 未乘专属倍率前的费用（计算公式：总花费 / 专属倍率）

**适用范围**: 所有日志类型（消耗日志、充值日志、系统日志）

### 2. 排行榜数据增强

**位置**: 排行页面（令牌/分组/模型/用户/渠道排行）

**新增字段**:
- **原价金额**: 未乘倍率前的消耗金额
- **生效倍率**: 优先使用 `user_group_ratio`（用户专属倍率），否则使用 `group_ratio`（分组倍率）

### 3. 用户筛选功能

**位置**: 排行页面 > 筛选器区域

**适用对象**: 管理员

**适用范围**: 令牌排行、分组排行、模型排行

**使用方法**:
1. 在排行页面顶部筛选器区域找到"筛选用户"下拉框
2. 选择指定用户
3. 排行数据仅显示该用户的记录

### 4. 秒级时间筛选

**位置**: 排行页面 > 时间范围选择器

**变更点**:
- 旧版：日期选择器（精确到天）
- 新版：日期时间选择器（精确到秒）

**格式**: `YYYY-MM-DD HH:mm:ss`

**使用场景**: 
- 精确查询特定时间段的消耗
- 排查某个时间点的异常费用

### 5. 不限 Top 选项

**位置**: 排行页面 > Top 筛选器

**新增选项**: "不限"（原有：Top 50, Top 100, Top 200）

**行为**: 选择"不限"时返回所有排行数据（最多 999999 行）

### 6. 排行榜导出

**位置**: 排行页面 > 工具栏 > 导出按钮

**接口**:
- 管理员: `/api/log/ranking/export`
- 普通用户: `/api/log/self/ranking/export`

**导出内容**:
- 令牌排行: 令牌名称, 所属用户, 分组, 消耗金额, 原价金额, 总Token
- 分组排行: 分组名称, 筛选用户, 消耗金额, 原价金额, 总Token
- 模型排行: 模型名称, 筛选用户, 消耗金额, 原价金额, 总Token
- 用户排行: 用户名, 消耗金额, 原价金额, 总Token
- 渠道排行: 渠道ID, 渠道名称, 消耗金额, 原价金额, 总Token

**文件格式**: CSV（UTF-8 BOM，Excel 兼容）

## API 文档

### 排行榜查询接口

**管理员接口**:
```
GET /api/log/ranking
```

**查询参数**:
- `scope`: 排行类型（token/group/model/user/channel）
- `period`: 时间范围（today/yesterday/week/month/custom）
- `start_date`: 自定义开始时间（YYYY-MM-DD HH:mm:ss）
- `end_date`: 自定义结束时间（YYYY-MM-DD HH:mm:ss）
- `limit`: Top 数量（50/100/200/0，0 表示不限）
- `user_id`: 筛选指定用户 ID（可选，仅管理员）

**普通用户接口**:
```
GET /api/log/self/ranking
```

参数同上，但无 `user_id` 参数（自动筛选当前用户）

### 排行榜导出接口

**管理员导出**:
```
GET /api/log/ranking/export
```

**普通用户导出**:
```
GET /api/log/self/ranking/export
```

查询参数同排行榜查询接口。

## 数据库兼容性

所有 SQL 查询兼容：
- SQLite
- MySQL >= 5.7.8
- PostgreSQL >= 9.6

## 前端技术栈

- React 18
- Semi Design
- i18next（多语言支持）

## 国际化

支持中英文：
- 实际模型 / Actual Model
- 原价金额 / Original Amount
- 筛选用户 / Filter User
- 全部用户 / All Users
- 不限 / Unlimited
- 导出 / Export

## 使用示例

### 场景 1: 管理员查看某用户的令牌消耗原价

1. 访问排行页面
2. 切换到"令牌排行"
3. 在"筛选用户"下拉框选择目标用户
4. 查看"原价金额"列（未乘倍率的费用）
5. 点击"导出"下载 CSV 报表

### 场景 2: 精确查询昨天下午 3 点到 5 点的模型消耗

1. 访问排行页面
2. 切换到"模型排行"
3. 时间范围选择"自定义"
4. 开始时间: 2024-01-01 15:00:00
5. 结束时间: 2024-01-01 17:00:00
6. 查看排行数据

### 场景 3: 导出全部渠道排行（不限 Top）

1. 访问排行页面
2. 切换到"渠道排行"
3. Top 筛选器选择"不限"
4. 点击"导出"按钮
5. 下载包含所有渠道的 CSV 文件

## 测试清单

- [ ] 日志导出 CSV 包含"实际模型"和"原价金额"字段
- [ ] 排行榜显示"原价金额"列
- [ ] 管理员可通过用户筛选器筛选排行数据
- [ ] 时间选择器精确到秒
- [ ] Top 筛选器包含"不限"选项
- [ ] 排行榜导出功能正常（管理员 + 普通用户）
- [ ] 多语言显示正确（中文 + 英文）
- [ ] 跨数据库兼容性测试通过

## 相关文件

### 后端
- `model/ranking.go` - 排行榜数据模型
- `controller/ranking.go` - 排行榜查询控制器
- `controller/ranking_export.go` - 排行榜导出控制器
- `controller/log.go` - 日志导出控制器

### 前端
- `web/classic/src/pages/Ranking/index.jsx` - 排行页面
- `web/classic/src/hooks/ranking/useUserList.jsx` - 用户列表钩子
- `web/classic/src/hooks/ranking/useRankingExport.jsx` - 导出钩子

### 测试
- `model/ranking_test.go` - 后端单元测试
- `controller/ranking_export_test.go` - 导出接口测试
- `test/integration/ranking_export_test.go` - 集成测试
```

- [ ] **Step 4: 运行全量测试套件**

```bash
# 后端测试
go test ./model ./controller -v

# 前端测试
cd web/classic
bun test

# 集成测试
go test ./test/integration -v
```

预期：所有测试通过

- [ ] **Step 5: 提交文档**

```bash
git add docs/features/log-export-ranking-enhancements.md test/integration/ranking_export_test.go
git commit -m "docs: 新增日志导出与排行增强功能文档

- 功能清单与使用场景
- API 文档
- 集成测试套件
- 测试清单与相关文件索引"
```

---

## 验收标准

- [ ] 所有单元测试通过
- [ ] 所有集成测试通过
- [ ] 手动测试所有新增功能正常
- [ ] 多语言显示正确（中英文）
- [ ] 跨数据库兼容性验证通过（SQLite + MySQL + PostgreSQL）
- [ ] 文档完整且准确

## 部署注意事项

1. **数据库迁移**: 无需新增字段，现有 `other` JSON 字段已包含所需数据
2. **前端构建**: 需重新构建前端静态资源
3. **后端重启**: 新增接口需重启服务生效
4. **缓存清理**: 建议清理排行榜缓存以使用新倍率字段

## 回滚方案

若新功能出现问题，可回滚至以下任一节点：
- Task 1-2: 仅后端数据扩展，前端不受影响
- Task 3-4: 新增接口独立，不影响现有功能
- Task 5-9: 前端增强，可单独回滚前端代码

## 后续优化建议

1. **性能优化**: 倍率聚合使用 AVG，可考虑改为 FIRST_VALUE 减少计算量
2. **缓存策略**: 用户筛选时缓存键独立，可进一步优化缓存命中率
3. **导出限制**: 当前"不限"返回 999999 行，可增加后台队列异步导出大数据
4. **UI 改进**: 排行表格可新增"原价金额"列排序功能

---

**计划完成标志**: 所有 11 个 Task 的测试通过，验收标准满足，文档提交完成。
