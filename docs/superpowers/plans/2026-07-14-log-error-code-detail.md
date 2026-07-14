# 日志错误码分布增强 + 错误码明细弹窗 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在使用日志页卡片1 错误码分布区增加「流异常」计数条目，并让每个错误码条目（含流异常）可点击弹出按 IP 逐行统计（IP/错误次数/成功次数/错误占比/来源地区）的明细弹窗。

**Architecture:** 后端复用现有 `/api/log/stat` 聚合模式：`sumVisitCounts` 加一列流异常计数；新增 `SumErrorDetailByIP` 聚合函数 + 两个鉴权 handler + 两条路由；新增 `common/ipregion` 包用 embed 的 ip2region xdb 做 IP→地区解析。前端仅改 classic 主题：卡片错误码条目加点击态、新建 Semi Modal 表格弹窗、hook 加开关状态与数据加载。

**Tech Stack:** Go 1.22 / GORM v2 / Gin / testify；ip2region (`github.com/lionsoul2014/ip2region/binding/golang`)；React18 + Semi Design (classic 前端)。

## Global Constraints

- JSON marshal/unmarshal 一律走 `common/json.go` 包装（`common.Marshal` / `common.Unmarshal` / `common.MapToJsonStr` 等），禁止直接 `encoding/json`。
- 数据库三库兼容（SQLite / MySQL >= 5.7.8 / PostgreSQL >= 9.6）：优先 GORM；raw SQL 用 `buildStatusCodeExtractExpr()` 等既有跨库表达式；PG 的 HAVING/ORDER BY 不得引用 SELECT 别名，须用完整表达式。
- 保护性标识（new-api / QuantumNous）严禁改动。
- 依赖锁定版本；ip2region xdb 内置 embed，不引入任何运行期外部网络请求。
- 新增/重写 Go 测试必须用 `github.com/stretchr/testify/require`（fatal）与 `assert`（非 fatal）；表驱动、确定性输入输出。
- 后端源码位于仓库根；classic 前端位于 `web/classic/`。

## File Structure

**后端：**
- `model/log.go`（修改）：`Stat` 结构加 `StreamErrorCount`；`sumVisitCounts` SELECT 加一列；新增 `SumErrorDetailByIP` 聚合函数 + `ErrorDetailRow` 类型。
- `model/log_stat_cards_test.go`（修改）：加流异常计数与 IP 明细聚合的表驱动测试。
- `common/ipregion/ipregion.go`（新建）：embed xdb + 单例 Searcher + `Lookup(ip) string`。
- `common/ipregion/ip2region.xdb`（新建，二进制 ~11MB）。
- `common/ipregion/ipregion_test.go`（新建）：Lookup 解析/降级测试。
- `controller/log.go`（修改）：两处 stat 响应加 `stream_error_count`；新增 `GetLogErrorDetail` / `GetLogSelfErrorDetail` 两个 handler。
- `router/api-router.go`（修改）：注册 `/log/error_detail`、`/log/self/error_detail`。
- `go.mod` / `go.sum`（修改）：加 ip2region 依赖。

**前端（classic）：**
- `web/classic/src/components/table/usage-logs/LogStatCards.jsx`（修改）：错误码条目加点击态 + 流异常条目 + `onErrorCodeClick` prop。
- `web/classic/src/components/table/usage-logs/UsageLogsActions.jsx`（修改）：透传 `onErrorCodeClick`。
- `web/classic/src/components/table/usage-logs/modals/ErrorDetailModal.jsx`（新建）：Semi Modal + Table。
- `web/classic/src/components/table/usage-logs/index.jsx`（修改）：挂载 `<ErrorDetailModal>`。
- `web/classic/src/hooks/usage-logs/useUsageLogsData.jsx`（修改）：弹窗开关状态 + `openErrorDetailModal` + 数据加载函数。
- `web/classic/src/i18n/locales/*.json`（修改）：新增文案 key。

---

## Task 1: 后端 — 卡片1 流异常计数

**Files:**
- Modify: `model/log.go`（`Stat` 结构约 735 行区；`sumVisitCounts` 约 837-863 行）
- Test: `model/log_stat_cards_test.go`

**Interfaces:**
- Consumes: 既有 `sumVisitCounts` / `SumUsedQuota(logType, start, end, model, user, token, channel, group, streamStatus)` / 常量 `streamErrorOtherPattern = '%"status":"error"%'` / `LogTypeConsume`。
- Produces: `Stat.StreamErrorCount int`（json `stream_error_count`），由 `SumUsedQuota` 填充。

- [ ] **Step 1: 写失败测试**

在 `model/log_stat_cards_test.go` 末尾追加：

```go
// TestSumUsedQuota_StreamErrorCount 验证流异常计数：仅 type=2 且 Other.stream_status.status=error，
// 不影响成功/失败归类（流异常本身计入 success）。
func TestSumUsedQuota_StreamErrorCount(t *testing.T) {
	setupLogTestDB(t)

	streamErrOther := common.MapToJsonStr(map[string]interface{}{
		"stream_status": map[string]interface{}{"status": "error"},
	})
	streamOKOther := common.MapToJsonStr(map[string]interface{}{
		"stream_status": map[string]interface{}{"status": "ok"},
	})
	logs := []*Log{
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, Other: streamErrOther},
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, Other: streamErrOther},
		{UserId: 1, Type: LogTypeConsume, ModelName: "m", IsStream: true, Other: streamOKOther},
		{UserId: 1, Type: LogTypeConsume, ModelName: "m"},
		{UserId: 1, Type: LogTypeError, ModelName: "m", Other: buildStatusOther(t, 500)},
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}

	stat, err := SumUsedQuota(LogTypeConsume, 0, 0, "", "", "", 0, "", "")
	require.NoError(t, err)
	assert.Equal(t, 2, stat.StreamErrorCount, "只数流异常那两条")
	assert.Equal(t, 4, stat.SuccessCount, "流异常仍计入成功=type2 共4条")
	assert.Equal(t, 1, stat.FailedCount, "失败=type5")
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./model/ -run TestSumUsedQuota_StreamErrorCount -v`
Expected: FAIL（`stat.StreamErrorCount` 未定义 / 恒为 0）

- [ ] **Step 3: `Stat` 结构加字段**

在 `model/log.go` 的 `Stat` 结构里，`UnknownCount` 字段之后加：

```go
	// 流异常计数：type=2 且 Other.stream_status.status=error（算成功、只计数，不并入 error_codes）。
	StreamErrorCount int `json:"stream_error_count"`
```

- [ ] **Step 4: `sumVisitCounts` 聚合加列**

`sumVisitCounts` 中，把 SELECT 字符串扩展为再加一列（复用 `streamErrorOtherPattern`），并在内部 `row` 匿名结构体加对应字段、末尾回填：

SELECT 追加（放在 `unknown_count` 之后，注意前一行补逗号）。`streamErrorOtherPattern` 是编译期常量（无用户输入），直接用 `fmt.Sprintf` 内联进 SQL，与 `sumErrorCodes` 内联表达式风格一致，避免 `Select(query, args...)` 的参数拼接顺序问题：

```go
	q := LOG_DB.Table("logs").Select(fmt.Sprintf(
		"COUNT(*) total, "+
			"COALESCE(SUM(CASE WHEN type = %d THEN 1 ELSE 0 END), 0) success_count, "+
			"COALESCE(SUM(CASE WHEN type = %d THEN 1 ELSE 0 END), 0) failed_count, "+
			"COALESCE(SUM(CASE WHEN type NOT IN (%d, %d) THEN 1 ELSE 0 END), 0) unknown_count, "+
			"COALESCE(SUM(CASE WHEN type = %d AND other LIKE '%s' THEN 1 ELSE 0 END), 0) stream_error_count",
		LogTypeConsume, LogTypeError, LogTypeConsume, LogTypeError, LogTypeConsume, streamErrorOtherPattern))
```

> `streamErrorOtherPattern` 值为 `%"status":"error"%`，只含双引号无单引号，内联进 `'...'` 在 SQLite/MySQL/PG 均为合法字面量。

`row` 结构体加字段、回填：

```go
	var row struct {
		Total            int
		SuccessCount     int
		FailedCount      int
		UnknownCount     int
		StreamErrorCount int
	}
	if err := q.Scan(&row).Error; err != nil {
		return err
	}
	stat.Total = row.Total
	stat.SuccessCount = row.SuccessCount
	stat.FailedCount = row.FailedCount
	stat.UnknownCount = row.UnknownCount
	stat.StreamErrorCount = row.StreamErrorCount
	return nil
```

- [ ] **Step 5: 运行测试确认通过**

Run: `go test ./model/ -run TestSumUsedQuota_StreamErrorCount -v`
Expected: PASS

- [ ] **Step 6: 回归既有 stat 测试**

Run: `go test ./model/ -run TestSumUsedQuota -v`
Expected: 全部 PASS（VisitCounts / ErrorCodes / Percentile / Histogram 不受影响）

- [ ] **Step 7: Commit**

```bash
git add model/log.go model/log_stat_cards_test.go
git commit -m "feat(logs): Stat 增加流异常计数 stream_error_count"
```

---

## Task 2: 后端 — 按 IP 分组的错误明细聚合

**Files:**
- Modify: `model/log.go`（新增 `ErrorDetailRow` 类型 + `SumErrorDetailByIP` 函数，放在 `sumErrorCodes` 之后）
- Test: `model/log_stat_cards_test.go`

**Interfaces:**
- Consumes: `applyStatScopeFilters(tx, start, end, model, user, token, channel, group)` / `buildStatusCodeExtractExpr()` / `streamErrorOtherPattern` / `LogTypeError` / `LogTypeConsume`。
- Produces:
  - `type ErrorDetailRow struct { Ip string; ErrorCount int; SuccessCount int; Region string }`（Region 由 controller 层填，model 层留空）。
  - `func SumErrorDetailByIP(code string, start, end int64, modelName, username, tokenName string, channel int, group string) ([]ErrorDetailRow, error)`，`code` 为十进制错误码字符串或特殊值 `"stream_error"`；返回按 error_count 降序、最多 50 行。

- [ ] **Step 1: 写失败测试**

在 `model/log_stat_cards_test.go` 末尾追加：

```go
// TestSumErrorDetailByIP_ByStatusCode 普通错误码：按 IP 分组，错误=该码 type5，成功=该IP全部 type2。
func TestSumErrorDetailByIP_ByStatusCode(t *testing.T) {
	setupLogTestDB(t)
	logs := []*Log{
		{UserId: 1, Type: LogTypeError, Ip: "1.1.1.1", Other: buildStatusOther(t, 500)},
		{UserId: 1, Type: LogTypeError, Ip: "1.1.1.1", Other: buildStatusOther(t, 500)},
		{UserId: 1, Type: LogTypeConsume, Ip: "1.1.1.1"},
		{UserId: 1, Type: LogTypeError, Ip: "2.2.2.2", Other: buildStatusOther(t, 500)},
		{UserId: 1, Type: LogTypeError, Ip: "2.2.2.2", Other: buildStatusOther(t, 503)}, // 别的码不计入 500
		{UserId: 1, Type: LogTypeConsume, Ip: "2.2.2.2"},
		{UserId: 1, Type: LogTypeConsume, Ip: "2.2.2.2"},
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}

	rows, err := SumErrorDetailByIP("500", 0, 0, "", "", "", 0, "")
	require.NoError(t, err)
	require.Len(t, rows, 2, "两个 IP 命中 500")
	assert.Equal(t, "1.1.1.1", rows[0].Ip, "错误多的排前面")
	assert.Equal(t, 2, rows[0].ErrorCount)
	assert.Equal(t, 1, rows[0].SuccessCount)
	assert.Equal(t, "2.2.2.2", rows[1].Ip)
	assert.Equal(t, 1, rows[1].ErrorCount, "只数 500，不含 503")
	assert.Equal(t, 2, rows[1].SuccessCount)
}

// TestSumErrorDetailByIP_StreamError 流异常：错误=该IP type2且stream_status=error，成功=该IP全部type2。
func TestSumErrorDetailByIP_StreamError(t *testing.T) {
	setupLogTestDB(t)
	serr := common.MapToJsonStr(map[string]interface{}{"stream_status": map[string]interface{}{"status": "error"}})
	logs := []*Log{
		{UserId: 1, Type: LogTypeConsume, Ip: "1.1.1.1", IsStream: true, Other: serr},
		{UserId: 1, Type: LogTypeConsume, Ip: "1.1.1.1"},
		{UserId: 1, Type: LogTypeError, Ip: "1.1.1.1", Other: buildStatusOther(t, 500)}, // 非流异常不计
	}
	for _, l := range logs {
		require.NoError(t, createLog(l))
	}
	rows, err := SumErrorDetailByIP("stream_error", 0, 0, "", "", "", 0, "")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, 1, rows[0].ErrorCount, "1条流异常")
	assert.Equal(t, 2, rows[0].SuccessCount, "该IP全部type2=2条")
}

// TestSumErrorDetailByIP_EmptyIP 空 IP 归为一行，不报错。
func TestSumErrorDetailByIP_EmptyIP(t *testing.T) {
	setupLogTestDB(t)
	require.NoError(t, createLog(&Log{UserId: 1, Type: LogTypeError, Ip: "", Other: buildStatusOther(t, 500)}))
	rows, err := SumErrorDetailByIP("500", 0, 0, "", "", "", 0, "")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "", rows[0].Ip)
	assert.Equal(t, 1, rows[0].ErrorCount)
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./model/ -run TestSumErrorDetailByIP -v`
Expected: FAIL（`SumErrorDetailByIP` / `ErrorDetailRow` 未定义）

- [ ] **Step 3: 实现类型与函数**

在 `model/log.go` 的 `sumErrorCodes` 函数之后追加：

```go
// ErrorDetailRow 错误码明细弹窗按 IP 分组的一行。Region 由 controller 层用 ipregion 填充。
type ErrorDetailRow struct {
	Ip           string `json:"ip"`
	ErrorCount   int    `json:"error_count"`
	SuccessCount int    `json:"success_count"`
	Region       string `json:"region"`
}

// errorDetailTopN 明细弹窗最多返回的 IP 行数。
const errorDetailTopN = 50

// SumErrorDetailByIP 按 IP 分组统计某错误码（或流异常）的错误数与该 IP 全部 type=2 成功数，
// 按错误数降序取前 N。code 为十进制错误码字符串，或特殊值 "stream_error"。
func SumErrorDetailByIP(code string, startTimestamp, endTimestamp int64,
	modelName, username, tokenName string, channel int, group string) ([]ErrorDetailRow, error) {
	// errCond 只由编译期常量与整数拼接，无用户输入，内联进 SQL（与 sumErrorCodes 风格一致）。
	var errCond string
	if code == "stream_error" {
		errCond = fmt.Sprintf("(type = %d AND other LIKE '%s')", LogTypeConsume, streamErrorOtherPattern)
	} else {
		codeInt, err := strconv.Atoi(code)
		if err != nil {
			return nil, errors.New("invalid error code")
		}
		errCond = fmt.Sprintf("(type = %d AND %s = %d)", LogTypeError, buildStatusCodeExtractExpr(), codeInt)
	}
	errExpr := fmt.Sprintf("COALESCE(SUM(CASE WHEN %s THEN 1 ELSE 0 END), 0)", errCond)
	successExpr := fmt.Sprintf("COALESCE(SUM(CASE WHEN type = %d THEN 1 ELSE 0 END), 0)", LogTypeConsume)

	q := LOG_DB.Table("logs").
		Select(fmt.Sprintf("ip, %s AS error_count, %s AS success_count", errExpr, successExpr))
	var err error
	if q, err = applyStatScopeFilters(q, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group); err != nil {
		return nil, err
	}
	// HAVING 用完整表达式（PG 不允许 HAVING 引用 SELECT 别名）；
	// ORDER BY 用别名 error_count（SQLite/MySQL/PG 的 ORDER BY 均允许引用 SELECT 输出别名）。
	q = q.Group("ip").Having(errExpr + " > 0").Order("error_count DESC").Limit(errorDetailTopN)
	var rows []ErrorDetailRow
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./model/ -run TestSumErrorDetailByIP -v`
Expected: 三个子测试全部 PASS

- [ ] **Step 5: Commit**

```bash
git add model/log.go model/log_stat_cards_test.go
git commit -m "feat(logs): 新增 SumErrorDetailByIP 按 IP 分组错误明细聚合"
```

---

## Task 3: 后端 — ipregion 包（embed xdb + IP→地区解析）

**Files:**
- Create: `common/ipregion/ipregion.go`
- Create: `common/ipregion/ip2region.xdb`（二进制，~11MB）
- Create: `common/ipregion/ipregion_test.go`
- Modify: `go.mod` / `go.sum`

**Interfaces:**
- Produces: `func Lookup(ip string) string` —— 返回「国家·省·市」，空 IP / 非法 / 解析失败 / 初始化失败一律返回 `""`（降级），永不 panic。并发安全。

- [ ] **Step 1: 加依赖**

Run:
```bash
go get github.com/lionsoul2014/ip2region/binding/golang@latest
```
Expected: `go.mod` 出现该依赖行，`go.sum` 更新。

- [ ] **Step 2: 下载 xdb 数据文件（内置 embed）**

用国内可达镜像下载官方预生成 IPv4 xdb（约 11MB）到包目录：
```bash
curl -fL -o common/ipregion/ip2region.xdb \
  https://gh-proxy.com/https://github.com/lionsoul2014/ip2region/raw/master/data/ip2region.xdb
ls -lh common/ipregion/ip2region.xdb   # 确认 ~11MB
```
Expected: 文件存在、大小约 11MB。若镜像失败，改用官方地址 `https://github.com/lionsoul2014/ip2region/raw/master/data/ip2region.xdb`。

- [ ] **Step 3: 写失败测试**

`common/ipregion/ipregion_test.go`：

```go
package ipregion

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLookup_EmptyAndInvalid(t *testing.T) {
	assert.Equal(t, "", Lookup(""), "空 IP 返回空")
	assert.Equal(t, "", Lookup("not-an-ip"), "非法 IP 降级为空")
}

func TestLookup_KnownPublicIP(t *testing.T) {
	// 114.114.114.114 为公网 DNS，ip2region 必有归属地。
	got := Lookup("114.114.114.114")
	assert.NotEmpty(t, got, "已知公网 IP 应解析出非空地区")
}

func TestLookup_PrivateIP(t *testing.T) {
	// 私有地址 ip2region 归为「内网IP」类，只要不 panic、返回字符串即可。
	_ = Lookup("192.168.1.1")
}
```

- [ ] **Step 4: 运行测试确认失败**

Run: `go test ./common/ipregion/ -v`
Expected: FAIL（`Lookup` 未定义 / 包不存在）

- [ ] **Step 5: 实现 ipregion 包**

`common/ipregion/ipregion.go`：

```go
package ipregion

import (
	_ "embed"
	"net"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
)

//go:embed ip2region.xdb
var xdbBytes []byte

var (
	searcher *xdb.Searcher
	initOnce sync.Once
)

func getSearcher() *xdb.Searcher {
	initOnce.Do(func() {
		s, err := xdb.NewWithBuffer(xdb.IPv4, xdbBytes)
		if err != nil {
			common.SysError("ipregion: failed to init searcher: " + err.Error())
			return
		}
		searcher = s
	})
	return searcher
}

// Lookup 返回 ip 的「国家·省·市」。空/非法 IP、解析失败或初始化失败一律返回 ""。
// NewWithBuffer 创建的 searcher 并发安全，可全局共享。
func Lookup(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" || net.ParseIP(ip) == nil {
		return ""
	}
	s := getSearcher()
	if s == nil {
		return ""
	}
	region, err := s.Search(ip)
	if err != nil {
		return ""
	}
	return formatRegion(region)
}

// formatRegion 把 ip2region 的「国家|区域|省|市|ISP」五段裁剪为「国家·省·市」，
// 跳过空段与占位符 "0"。
func formatRegion(raw string) string {
	parts := strings.Split(raw, "|")
	if len(parts) < 5 {
		return ""
	}
	pick := []string{parts[0], parts[2], parts[3]} // 国家 / 省 / 市
	out := make([]string, 0, 3)
	for _, p := range pick {
		p = strings.TrimSpace(p)
		if p != "" && p != "0" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "·")
}
```

> 关于 `xdb.IPv4`：新版 ip2region binding 的 `NewWithBuffer(version, buffer)` 首参为版本。若该常量名在拉到的版本中不同（例如旧版 `NewWithBuffer(buffer)` 无版本参），实现时以 `go doc github.com/lionsoul2014/ip2region/binding/golang/xdb` 的实际签名为准，行为不变：全量载入内存、并发安全、`Search(ip)` 返回竖线分隔地区串。

- [ ] **Step 6: 运行测试确认通过**

Run: `go test ./common/ipregion/ -v`
Expected: 全部 PASS

- [ ] **Step 7: Commit**

```bash
git add common/ipregion/ go.mod go.sum
git commit -m "feat(ipregion): 内置 ip2region xdb 提供离线 IP 归属地解析"
```

---

## Task 4: 后端 — controller handler + 路由

**Files:**
- Modify: `controller/log.go`（`GetLogsStat` 约 158-185 行、`GetLogsSelfStat` 约 205-234 行的响应 `data` 加字段；文件末尾新增两个 handler）
- Modify: `router/api-router.go`（约 300-302 行 log 路由组内）

**Interfaces:**
- Consumes: `model.SumErrorDetailByIP(...)`、`model.ErrorDetailRow`、`ipregion.Lookup`、`stat.StreamErrorCount`。
- Produces: HTTP `GET /api/log/error_detail`、`GET /api/log/self/error_detail`，响应 `{success, data:[ErrorDetailRow...]}`。

- [ ] **Step 1: stat 响应加 stream_error_count**

在 `controller/log.go` 的 `GetLogsStat` 响应 `data` map 里，`"unknown_count"` 行之后加：

```go
			"stream_error_count": stat.StreamErrorCount,
```

在 `GetLogsSelfStat` 响应 `data` map 里，`"unknown_count": quotaNum.UnknownCount,` 之后加：

```go
			"stream_error_count": quotaNum.StreamErrorCount,
```

- [ ] **Step 2: 新增两个 handler**

在 `controller/log.go` 末尾追加（确认文件已 import `github.com/QuantumNous/new-api/common/ipregion`；若无则加）：

```go
// getErrorDetailRows 解析公共查询参数、执行 IP 明细聚合并回填地区。isAdmin=false 时强制限定当前用户。
func getErrorDetailRows(c *gin.Context, isAdmin bool) ([]model.ErrorDetailRow, error) {
	code := c.Query("code")
	if code == "" {
		return nil, errors.New("missing error code")
	}
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	tokenName := c.Query("token_name")
	modelName := c.Query("model_name")
	group := c.Query("group")
	channel := 0
	username := ""
	if isAdmin {
		channel, _ = strconv.Atoi(c.Query("channel"))
		username = c.Query("username")
	} else {
		username = c.GetString("username")
	}
	rows, err := model.SumErrorDetailByIP(code, startTimestamp, endTimestamp, modelName, username, tokenName, channel, group)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].Region = ipregion.Lookup(rows[i].Ip)
	}
	return rows, nil
}

func GetLogErrorDetail(c *gin.Context) {
	rows, err := getErrorDetailRows(c, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": rows})
}

func GetLogSelfErrorDetail(c *gin.Context) {
	rows, err := getErrorDetailRows(c, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": rows})
}
```

- [ ] **Step 3: 注册路由**

在 `router/api-router.go` 的 log 路由组，`/self/stat` 行（约 302 行）之后加：

```go
		logRoute.GET("/error_detail", middleware.AdminAuth(), controller.GetLogErrorDetail)
		logRoute.GET("/self/error_detail", middleware.UserAuth(), controller.GetLogSelfErrorDetail)
```

- [ ] **Step 4: 编译校验**

Run: `go build ./...`
Expected: 无错误。

- [ ] **Step 5: 后端全量测试**

Run: `go test ./model/ ./common/ipregion/ -v`
Expected: 全部 PASS。

- [ ] **Step 6: Commit**

```bash
git add controller/log.go router/api-router.go
git commit -m "feat(logs): 新增错误码明细接口 /log/error_detail 与 self 版本"
```

---

## Task 5: 前端 — hook 弹窗状态与数据加载

**Files:**
- Modify: `web/classic/src/hooks/usage-logs/useUsageLogsData.jsx`

**Interfaces:**
- Consumes: 既有 `getFormValues()`、`isAdminUser`、`API`、`showError`、`buildLogTypeQuery`、`logType`。
- Produces（进 hook 的 return 对象，约 918 行 `return {`）：
  - `showErrorDetailModal: bool`、`setShowErrorDetailModal`
  - `errorDetailCode: string|null`、`errorDetailRows: array`、`errorDetailLoading: bool`
  - `openErrorDetailModal(code: string)` —— 打开弹窗并加载数据。

- [ ] **Step 1: 加状态**

在 `useUsageLogsData.jsx` 现有 `showParamOverrideModal` 状态附近（约 220 行）加：

```jsx
  const [showErrorDetailModal, setShowErrorDetailModal] = useState(false);
  const [errorDetailCode, setErrorDetailCode] = useState(null);
  const [errorDetailRows, setErrorDetailRows] = useState([]);
  const [errorDetailLoading, setErrorDetailLoading] = useState(false);
```

- [ ] **Step 2: 加载函数 + open 回调**

在现有 `openParamOverrideModal` 附近（约 391 行）加：

```jsx
  const openErrorDetailModal = async (code) => {
    setErrorDetailCode(code);
    setErrorDetailRows([]);
    setShowErrorDetailModal(true);
    setErrorDetailLoading(true);
    try {
      const {
        username,
        token_name,
        model_name,
        start_timestamp,
        end_timestamp,
        channel,
        group,
      } = getFormValues();
      const localStart = Date.parse(start_timestamp) / 1000;
      const localEnd = Date.parse(end_timestamp) / 1000;
      const base = isAdminUser ? '/api/log/error_detail' : '/api/log/self/error_detail';
      let url =
        `${base}?code=${encodeURIComponent(code)}` +
        `&token_name=${token_name || ''}&model_name=${model_name || ''}` +
        `&start_timestamp=${localStart}&end_timestamp=${localEnd}&group=${group || ''}`;
      if (isAdminUser) {
        url += `&username=${username || ''}&channel=${channel || ''}`;
      }
      url = encodeURI(url);
      const res = await API.get(url);
      const { success, message, data } = res.data;
      if (success) {
        setErrorDetailRows(Array.isArray(data) ? data : []);
      } else {
        showError(message);
      }
    } catch (e) {
      showError(e.message);
    } finally {
      setErrorDetailLoading(false);
    }
  };
```

- [ ] **Step 3: 加入 return 对象**

在 hook 的 `return { ... }`（约 918 行）内，`openParamOverrideModal,` 附近加：

```jsx
    showErrorDetailModal,
    setShowErrorDetailModal,
    errorDetailCode,
    errorDetailRows,
    errorDetailLoading,
    openErrorDetailModal,
```

- [ ] **Step 4: Commit**

```bash
git add web/classic/src/hooks/usage-logs/useUsageLogsData.jsx
git commit -m "feat(logs-ui): hook 增加错误码明细弹窗状态与数据加载"
```

---

## Task 6: 前端 — 卡片1 错误码条目点击态 + 流异常条目

**Files:**
- Modify: `web/classic/src/components/table/usage-logs/LogStatCards.jsx`（错误码分布区约 126-146 行）
- Modify: `web/classic/src/components/table/usage-logs/UsageLogsActions.jsx`（props 约 28-35 行，LogStatCards 调用约 139 行）

**Interfaces:**
- Consumes: `stat.stream_error_count`、`onErrorCodeClick(code)`。
- Produces: `LogStatCards` 新增 prop `onErrorCodeClick`；点击错误码条目回调 `onErrorCodeClick(String(ec.code))`，点击流异常条目回调 `onErrorCodeClick('stream_error')`。

- [ ] **Step 1: LogStatCards 接收 prop 并改错误码条目**

`LogStatCards.jsx`：函数签名加 `onErrorCodeClick`：

```jsx
const LogStatCards = ({ stat, t, fmtSec, fmtFrt, onErrorCodeClick }) => {
```

在 `errorCodes` 声明附近加流异常计数读取：

```jsx
  const streamErrorCount = Number(stat.stream_error_count) || 0;
```

把错误码分布区（现 126-146 行的 `errorCodes.length > 0 &&` 块）整体替换为：条件改为「有错误码或有流异常时都渲染」，每个错误码 `<span>` 加点击态，末尾追加流异常条目：

```jsx
        {(errorCodes.length > 0 || streamErrorCount > 0) && (
          <div style={{ marginTop: 10, paddingTop: 9, borderTop: '1px dashed var(--semi-color-border)' }}>
            <div style={{ fontSize: 11, color: 'var(--semi-color-text-2)', marginBottom: 6 }}>
              {t('错误码分布')}
            </div>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6 }}>
              {errorCodes.map((ec) => (
                <span
                  key={ec.code}
                  onClick={() => onErrorCodeClick && onErrorCodeClick(String(ec.code))}
                  style={{
                    fontSize: 12, fontWeight: 600, padding: '3px 8px', borderRadius: 6,
                    background: 'var(--semi-color-danger-light-default)',
                    color: 'var(--semi-color-danger)',
                    cursor: 'pointer',
                  }}
                >
                  {ec.code} × {ec.count}
                </span>
              ))}
              {streamErrorCount > 0 && (
                <span
                  key='stream_error'
                  onClick={() => onErrorCodeClick && onErrorCodeClick('stream_error')}
                  style={{
                    fontSize: 12, fontWeight: 600, padding: '3px 8px', borderRadius: 6,
                    background: 'var(--semi-color-warning-light-default)',
                    color: 'var(--semi-color-warning)',
                    cursor: 'pointer',
                  }}
                >
                  {t('流异常')} × {streamErrorCount}
                </span>
              )}
            </div>
          </div>
        )}
```

- [ ] **Step 2: UsageLogsActions 透传**

`UsageLogsActions.jsx`：props 解构（约 28-35 行）加 `onErrorCodeClick`：

```jsx
const LogsActions = ({
  stat,
  loadingStat,
  showStat,
  compactMode,
  setCompactMode,
  onErrorCodeClick,
  t,
}) => {
```

LogStatCards 调用（约 139 行）加 prop：

```jsx
      <LogStatCards stat={stat} t={t} fmtSec={fmtSec} fmtFrt={fmtFrt} onErrorCodeClick={onErrorCodeClick} />
```

- [ ] **Step 3: 接线 open 回调**

`LogsActions` 由 `<LogsActions {...logsData} />` 渲染（index.jsx:48），`logsData` 已含 `openErrorDetailModal`，但 props 名需匹配。在 `index.jsx` 的 `statsArea` 显式传：

```jsx
        statsArea={<LogsActions {...logsData} onErrorCodeClick={logsData.openErrorDetailModal} />}
```

- [ ] **Step 4: 构建校验（编译 + 类型）**

Run（在 `web/classic/`）: `bun run build`
Expected: 构建成功，无报错。

- [ ] **Step 5: Commit**

```bash
git add web/classic/src/components/table/usage-logs/LogStatCards.jsx \
        web/classic/src/components/table/usage-logs/UsageLogsActions.jsx \
        web/classic/src/components/table/usage-logs/index.jsx
git commit -m "feat(logs-ui): 错误码条目可点击 + 流异常条目"
```

---

## Task 7: 前端 — 错误码明细 Modal 表格 + i18n

**Files:**
- Create: `web/classic/src/components/table/usage-logs/modals/ErrorDetailModal.jsx`
- Modify: `web/classic/src/components/table/usage-logs/index.jsx`（import + 挂载）
- Modify: `web/classic/src/i18n/locales/en.json`
- Modify: `web/classic/src/i18n/locales/zh-CN.json`
- Modify: `web/classic/src/i18n/locales/zh.json`
- Modify: `web/classic/src/i18n/locales/zh-TW.json`
- Modify: `web/classic/src/i18n/locales/fr.json`
- Modify: `web/classic/src/i18n/locales/ru.json`
- Modify: `web/classic/src/i18n/locales/ja.json`
- Modify: `web/classic/src/i18n/locales/vi.json`

**Interfaces:**
- Consumes from hook: `showErrorDetailModal`、`setShowErrorDetailModal`、`errorDetailCode`、`errorDetailRows`、`errorDetailLoading`、`t`。
- Produces: `ErrorDetailModal`（Semi `Modal` + `Table`），5 列；错误占比前端计算 `error/(error+success)`。

- [ ] **Step 1: 新建 Modal 组件**

创建 `web/classic/src/components/table/usage-logs/modals/ErrorDetailModal.jsx`：

```jsx
/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published by
the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.
*/

import React, { useMemo } from 'react';
import { Modal, Table, Tag } from '@douyinfe/semi-ui';

const ErrorDetailModal = ({
  showErrorDetailModal,
  setShowErrorDetailModal,
  errorDetailCode,
  errorDetailRows,
  errorDetailLoading,
  t,
}) => {
  const columns = useMemo(
    () => [
      {
        title: t('IP'),
        dataIndex: 'ip',
        render: (value) => value || <span style={{ color: 'var(--semi-color-text-2)' }}>{t('未记录 IP')}</span>,
      },
      {
        title: t('错误次数'),
        dataIndex: 'error_count',
        align: 'right',
        render: (value) => <Tag color='red'>{Number(value || 0).toLocaleString()}</Tag>,
      },
      {
        title: t('成功次数'),
        dataIndex: 'success_count',
        align: 'right',
        render: (value) => Number(value || 0).toLocaleString(),
      },
      {
        title: t('错误占比'),
        dataIndex: 'error_rate',
        align: 'right',
        render: (_, row) => {
          const errors = Number(row.error_count) || 0;
          const success = Number(row.success_count) || 0;
          const total = errors + success;
          return total > 0 ? `${((errors / total) * 100).toFixed(1)}%` : '--';
        },
      },
      {
        title: t('来源地区'),
        dataIndex: 'region',
        render: (value) => value || '—',
      },
    ],
    [t],
  );
```

```jsx
  const title =
    errorDetailCode === 'stream_error'
      ? t('流异常明细')
      : `${t('错误码明细')} · ${errorDetailCode || ''}`;

  return (
    <Modal
      title={title}
      visible={showErrorDetailModal}
      onCancel={() => setShowErrorDetailModal(false)}
      footer={null}
      centered
      closable
      maskClosable
      width={720}
    >
      <div style={{ padding: '8px 4px 16px' }}>
        <Table
          columns={columns}
          dataSource={errorDetailRows}
          loading={errorDetailLoading}
          pagination={false}
          rowKey={(row) => row.ip || 'empty-ip'}
          size='small'
          scroll={{ y: 420 }}
          empty={t('暂无数据')}
        />
      </div>
    </Modal>
  );
};

export default ErrorDetailModal;
```

> `t('暂无数据')` 若 classic 已有同名 key 直接复用；确认 en.json 是否已存在该 key，存在则不新增。

- [ ] **Step 2: index.jsx 挂载**

`index.jsx` 顶部 import（约 28 行 ParamOverrideModal 之后）：

```jsx
import ErrorDetailModal from './modals/ErrorDetailModal';
```

Modals 区（约 43 行 `<ParamOverrideModal {...logsData} />` 之后）：

```jsx
      <ErrorDetailModal {...logsData} />
```

- [ ] **Step 3: 补 i18n key**

在 8 个 locale 文件补齐以下 key（key = 英文源串，classic 约定）。zh 系（zh-CN/zh/zh-TW）值用中文，en 值=key 本身，其余语言可暂填英文（i18n:sync 后续补全）。

需要新增的中文文案 key（源串按现有中文 key 风格，classic 直接用中文串作 key）：
`流异常`、`错误码明细`、`流异常明细`、`未记录 IP`、`来源地区`、`错误次数`、`成功次数`、`错误占比`、`IP`。

由于 classic 的 key 直接是展示串，若 zh-CN.json 中这些串尚无条目，则在各 locale 补 `"流异常": "<对应语言译文>"` 等。英文 en.json 示例：

```json
  "流异常": "Stream Error",
  "错误码明细": "Error Code Detail",
  "流异常明细": "Stream Error Detail",
  "未记录 IP": "IP not recorded",
  "来源地区": "Region",
  "错误次数": "Errors",
  "成功次数": "Successes",
  "错误占比": "Error Rate",
  "IP": "IP"
```

> 实施时先 grep 每个 key 是否已存在（如 `IP`、`来源地区` 可能已有），已存在的跳过，只补缺失项，避免重复键。

- [ ] **Step 4: 构建校验**

Run（在 `web/classic/`）: `bun run build`
Expected: 构建成功。

- [ ] **Step 5: Commit**

```bash
git add web/classic/src/components/table/usage-logs/modals/ErrorDetailModal.jsx \
        web/classic/src/components/table/usage-logs/index.jsx \
        web/classic/src/i18n/locales/
git commit -m "feat(logs-ui): 错误码明细弹窗表格 + i18n"
```

---

## Task 8: 端到端验证（手动 + 全量回归）

**Files:** 无（验证任务）

- [ ] **Step 1: 后端全量测试**

Run: `go test ./model/ ./common/ipregion/ ./controller/... 2>&1 | tail -30`
Expected: 全部 PASS。

- [ ] **Step 2: 后端编译**

Run: `go build ./...`
Expected: 无错误。

- [ ] **Step 3: 起 dev 栈（PG）**

Run: `docker compose -f docker-compose.dev.yml up -d`（如已在跑则跳过）
确认主站 :3000、PG :5432 就绪。

- [ ] **Step 4: 造测试数据**

在 PG 容器内插入若干日志（或通过实际请求产生）：
- 3 条 type=5、`other={"status_code":500}`、不同 IP（含一条空 IP）；
- 2 条 type=2、`is_stream=true`、`other={"stream_status":{"status":"error"}}`（需目标用户开启 RecordIpLog 才会有 IP）；
- 若干 type=2 正常成功。

用 docker ps 找到 PG 容器后执行 SQL 插入（参照项目 CLAUDE.md dev-specs：PG 在本机 docker，用 docker ps 定位容器执行 SQL）。

- [ ] **Step 5: 前端验证**

浏览器打开使用日志页 → 展开「详细统计」→ 卡片1：
- 确认错误码分布出现 `500 × N` 与橙色 `流异常 × 2`。
- 点击 `500 × N`：弹窗标题「错误码明细 · 500」，表格按 IP 逐行，含错误次数/成功次数/错误占比/来源地区；空 IP 行显示「未记录 IP」，无地区显示「—」。
- 点击 `流异常 × 2`：弹窗标题「流异常明细」，口径为流异常条数 + 该 IP 全部成功数。
- 用 agent-browser 或手动确认无 console 报错。

> 前端真实浏览器验证按 aib-guard-browser 约定，用 agent-browser CLI 操作真实浏览器，不臆测。

- [ ] **Step 6: 清理临时数据**

删除 Step 4 插入的测试日志行（按插入时记录的 id 范围或特征字段删除），避免污染 dev 库。

- [ ] **Step 7: 最终提交（如验证中有微调）**

```bash
git add -A && git commit -m "test(logs): 错误码明细弹窗端到端验证与微调"
```

---

## 完成标准

- 卡片1 错误码分布出现「流异常」条目（橙色，算成功不算失败，仅计数）。
- 每个错误码条目 + 流异常条目可点击，弹出按 IP 逐行的明细表（IP/错误次数/成功次数/错误占比/来源地区），Top 50 降序。
- IP 归属地由内置 ip2region xdb 离线解析，无运行期外部请求；空/非法 IP 与初始化失败均降级为空、不 panic。
- 后端跨三库兼容（聚合 SQL 在 SQLite 测试通过，PG 的 HAVING 用完整表达式、ORDER BY 用别名规避方言差异）。
- 全量后端测试通过、`go build ./...` 通过、classic `bun run build` 通过。
- 仅改 classic 主题，未触碰 default 主题；未改动保护性标识。












