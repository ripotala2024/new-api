# 分类统计页面优化与渠道质量深入分析 Implementation Plan

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 修正排行统计的错误计数（排除重试中间错误），所有维度增加 Token 细分折叠列，渠道维度增加错误细分折叠列，新增资源保护机制（SQL 超时、并发信号量、行数兜底）。

**Architecture:** 后端使用 CTE + LEFT JOIN 纯 SQL 方案修正 error_count，零侵入日志写入逻辑。渠道维度额外聚合重试成功/重试失败/直接错误三个指标。新增三层资源保护（SQL 超时、并发信号量、自动时间范围兜底）。前端在现有列基础上增加 Token 细分和错误细分的展开/折叠交互。

**Tech Stack:** Go/Gin/GORM, Redis (go-redis), React 18, Semi Design UI, i18next

---

## Task 1: 后端 — 新增资源保护环境变量

**Files:**
- Modify: `common/constants.go:106-109`（在 RelayMaxIdleConnsPerHost 附近）
- Modify: `common/init.go:100-130`（在 GetEnvOrDefault 调用区域）

**Step 1: 在 `common/constants.go` 中新增排行查询保护变量**

在文件末尾（`var RateLimitKeyExpirationDuration` 之前）添加：

```go
// Ranking query protection
var RankingQueryTimeout = 10       // SQL 语句超时（秒）
var RankingMaxConcurrent = 2       // 最大并发查询数
var RankingMaxRows = 500000        // 超过此阈值时"全部"自动回退到近180天
```

**Step 2: 在 `common/init.go` 中加载环境变量**

在 `RelayMaxIdleConnsPerHost = GetEnvOrDefault(...)` 之后添加：

```go
RankingQueryTimeout = GetEnvOrDefault("RANKING_QUERY_TIMEOUT", 10)
RankingMaxConcurrent = GetEnvOrDefault("RANKING_MAX_CONCURRENT", 2)
RankingMaxRows = GetEnvOrDefault("RANKING_MAX_ROWS", 500000)
```

**Step 3: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./common/`
Expected: 编译通过

**Step 4: Commit**

```bash
git add common/constants.go common/init.go
git commit -m "feat(common): 新增排行查询资源保护环境变量

RANKING_QUERY_TIMEOUT (默认10s), RANKING_MAX_CONCURRENT (默认2),
RANKING_MAX_ROWS (默认500000)"
```

---

## Task 2: 后端 — RankingItem 结构体扩展 + CTE SQL 重写

**Files:**
- Modify: `model/ranking.go`（全文重写）
- Reference: `common/database.go`（`UsingPostgreSQL`, `UsingMySQL`, `LogSqlType`）
- Reference: `model/main.go:20-59`（`logGroupCol` 等变量）

**Step 1: 在 `model/ranking.go` 的 RankingItem 结构体中新增错误细分字段**

在 `AvgUseTime` 字段之后添加：

```go
// 错误细分（仅渠道排行返回非零值）
RetrySuccessCount int64   `json:"retry_success_count"` // 重试成功：该渠道失败但最终其他渠道成功
RetryFailedCount  int64   `json:"retry_failed_count"`  // 重试失败：该渠道失败且最终也失败
DirectErrorCount  int64   `json:"direct_error_count"`  // 直接错误：未触发重试（request_id 为空）
```

**Step 2: 重写 `buildRankingSQL` 函数，使用 CTE + LEFT JOIN 修正 error_count**

将现有 `buildRankingSQL` 函数替换为：

```go
// buildRankingSQL 构建排行榜聚合 SQL（CTE + LEFT JOIN 修正 error_count）
// scope: user/token/group/model/channel
// whereClause: 时间范围和用户过滤条件（不含 WHERE 关键字）
// timeFilter: 仅时间范围条件（用于 CTE 子查询，不含用户过滤）
func buildRankingSQL(scope string, whereClause string, timeFilter string) (string, error) {
	cacheExpr, cacheCreationExpr := buildRankingCacheExprs()

	// 修正后的 error_count：只计入最终失败（排除重试成功的中间错误）
	errorCountExpr := `COALESCE(SUM(CASE WHEN l.type = 5
		AND (l.request_id = '' OR sr.request_id IS NULL)
		THEN 1 ELSE 0 END), 0)`

	// 公共聚合列
	commonAgg := fmt.Sprintf(`
		COALESCE(SUM(CASE WHEN l.type = 2 THEN l.quota ELSE 0 END), 0) AS quota,
		COALESCE(SUM(l.prompt_tokens), 0) AS prompt_tokens,
		COALESCE(SUM(l.completion_tokens), 0) AS completion_tokens,
		%s AS cache_tokens,
		%s AS cache_creation_tokens,
		COUNT(*) AS request_count,
		%s AS error_count,
		COALESCE(AVG(l.use_time), 0) AS avg_use_time`,
		// cache 表达式中的列名需要加 l. 前缀
		strings.Replace(cacheExpr, "other", "l.other", -1),
		strings.Replace(cacheCreationExpr, "other", "l.other", -1),
		errorCountExpr)

	var selectCols, groupBy string
	var extraCols string
	switch scope {
	case "user":
		selectCols = fmt.Sprintf("l.user_id AS id, l.username AS name, %s", commonAgg)
		groupBy = "l.user_id, l.username"
	case "token":
		selectCols = fmt.Sprintf("l.token_id AS id, l.token_name AS name, l.username AS user_name, l.%s AS %s, %s",
			logGroupCol, logGroupCol, commonAgg)
		groupBy = fmt.Sprintf("l.token_id, l.token_name, l.username, l.%s", logGroupCol)
	case "group":
		selectCols = fmt.Sprintf("l.%s AS name, %s", logGroupCol, commonAgg)
		groupBy = fmt.Sprintf("l.%s", logGroupCol)
	case "model":
		selectCols = fmt.Sprintf("l.model_name AS name, %s", commonAgg)
		groupBy = "l.model_name"
	case "channel":
		// 渠道维度额外聚合错误细分
		extraCols = `,
		COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id <> ''
			AND sr.request_id IS NOT NULL
			THEN 1 ELSE 0 END), 0) AS retry_success_count,
		COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id <> ''
			AND sr.request_id IS NULL
			THEN 1 ELSE 0 END), 0) AS retry_failed_count,
		COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id = ''
			THEN 1 ELSE 0 END), 0) AS direct_error_count`
		selectCols = fmt.Sprintf("l.channel_id AS id, %s%s", commonAgg, extraCols)
		groupBy = "l.channel_id"
	default:
		return "", fmt.Errorf("invalid ranking scope: %s", scope)
	}

	// CTE: 找出时间范围内所有成功的 request_id
	cte := fmt.Sprintf(`WITH success_requests AS (
		SELECT DISTINCT request_id
		FROM logs
		WHERE type = 2 AND request_id <> '' AND %s
	)`, timeFilter)

	return fmt.Sprintf(`%s
		SELECT %s
		FROM logs l
		LEFT JOIN success_requests sr
			ON l.request_id = sr.request_id AND l.type = 5
		WHERE l.type IN (2, 5) AND %s
		GROUP BY %s
		ORDER BY quota DESC
		LIMIT ?`,
		cte, selectCols, whereClause, groupBy), nil
}
```

**Step 3: 修改 `GetRanking` 函数，传递 timeFilter 参数并适配新签名**

```go
// GetRanking 获取排行榜数据
func GetRanking(scope string, startTime, endTime int64, userId, limit int) ([]*RankingItem, error) {
	var whereClause string
	var timeFilter string
	var args []interface{}

	if startTime > 0 && endTime > 0 {
		timeFilter = "created_at >= ? AND created_at <= ?"
		whereClause = "l.created_at >= ? AND l.created_at <= ?"
		args = append(args, startTime, endTime) // CTE 参数
		args = append(args, startTime, endTime) // 主查询参数
	} else if startTime > 0 {
		timeFilter = "created_at >= ?"
		whereClause = "l.created_at >= ?"
		args = append(args, startTime) // CTE 参数
		args = append(args, startTime) // 主查询参数
	} else {
		timeFilter = "1 = 1"
		whereClause = "1 = 1"
	}

	if userId > 0 {
		whereClause += " AND l.user_id = ?"
		args = append(args, userId)
	}

	args = append(args, limit)

	sql, err := buildRankingSQL(scope, whereClause, timeFilter)
	if err != nil {
		return nil, err
	}
	var items []*RankingItem
	err = LOG_DB.Raw(sql, args...).Scan(&items).Error
	if err != nil {
		return nil, err
	}

	// 计算 total_tokens 和 error_rate
	for _, item := range items {
		item.TotalTokens = item.PromptTokens + item.CompletionTokens + item.CacheTokens + item.CacheCreationTokens
		if item.RequestCount > 0 {
			item.ErrorRate = float64(item.ErrorCount) / float64(item.RequestCount) * 100
		}
	}

	return items, nil
}
```

**Step 4: 在文件顶部 import 中添加 `"strings"`**

```go
import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
)
```

**Step 5: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./model/`
Expected: 编译通过

**Step 6: Commit**

```bash
git add model/ranking.go
git commit -m "feat(ranking): CTE+LEFT JOIN 修正 error_count，渠道增加错误细分

- error_count 排除重试成功的中间错误，只计入最终失败
- 渠道维度新增 retry_success_count/retry_failed_count/direct_error_count
- 所有 SQL 列名加 l. 前缀适配 LEFT JOIN"
```

---

## Task 3: 后端 — Controller 增加资源保护机制

**Files:**
- Modify: `controller/ranking.go`

**Step 1: 在文件顶部添加并发信号量和初始化**

在 import 之后、`parsePeriodToTimeRange` 之前添加：

```go
import (
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// 排行查询并发信号量
var rankingSemaphore chan struct{}

func init() {
	rankingSemaphore = make(chan struct{}, common.RankingMaxConcurrent)
}

func acquireRankingSemaphore() bool {
	select {
	case rankingSemaphore <- struct{}{}:
		return true
	default:
		return false
	}
}

func releaseRankingSemaphore() {
	<-rankingSemaphore
}
```

**Step 2: 修改 `GetRanking` handler，增加并发控制和行数兜底**

```go
// GetRanking 管理员排行榜
func GetRanking(c *gin.Context) {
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
	limit := parseLimit(c)

	startTime, endTime := parsePeriodToTimeRange(period, startDate, endDate)

	// "全部"时检查行数，超阈值自动回退到近180天
	if period == "all" {
		startTime, endTime = checkAndFallbackTimeRange(startTime, endTime)
	}

	items, err := model.GetRankingWithCache(scope, period, startDate, endDate, startTime, endTime, 0, limit)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
}
```

**Step 3: 同样修改 `GetSelfRanking` handler，增加并发控制**

```go
// GetSelfRanking 用户排行榜（仅自己的数据）
func GetSelfRanking(c *gin.Context) {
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
	period := c.DefaultQuery("period", "today")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")
	limit := parseLimit(c)

	startTime, endTime := parsePeriodToTimeRange(period, startDate, endDate)

	items, err := model.GetRankingWithCache(scope, period, startDate, endDate, startTime, endTime, userId, limit)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "message": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
}
```

**Step 4: 添加行数检查兜底函数**

```go
// checkAndFallbackTimeRange 检查日志行数，超阈值自动回退到近180天
func checkAndFallbackTimeRange(startTime, endTime int64) (int64, int64) {
	var count int64
	model.LOG_DB.Table("logs").Where("type IN (2, 5)").Count(&count)
	if count > int64(common.RankingMaxRows) {
		common.SysLog(fmt.Sprintf("ranking: logs count %d exceeds threshold %d, falling back to last 180 days", count, common.RankingMaxRows))
		return time.Now().AddDate(0, 0, -180).Unix(), time.Now().Unix()
	}
	return startTime, endTime
}
```

**Step 5: 更新 import（添加 `"fmt"`）**

```go
import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)
```

**Step 6: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./controller/`
Expected: 编译通过

**Step 7: Commit**

```bash
git add controller/ranking.go
git commit -m "feat(ranking): 新增资源保护机制

- 并发信号量（默认最大2并发）
- 全部查询行数兜底（超50万自动回退到近180天）
- 429 状态码返回繁忙提示"
```

---

## Task 4: 后端 — SQL 语句超时保护

**Files:**
- Modify: `model/ranking.go`（在 `GetRanking` 函数中添加 SQL 超时设置）

**Step 1: 在 `GetRanking` 函数执行查询前添加 SQL 超时**

在 `LOG_DB.Raw(sql, args...).Scan(&items)` 之前添加：

```go
// 设置 SQL 语句级超时
timeout := common.RankingQueryTimeout
db := LOG_DB
if common.UsingPostgreSQL || common.LogSqlType == common.DatabaseTypePostgreSQL {
	db = db.Exec(fmt.Sprintf("SET LOCAL statement_timeout = '%d'", timeout*1000))
} else if common.UsingMySQL || common.LogSqlType == common.DatabaseTypeMySQL {
	db = db.Exec(fmt.Sprintf("SET SESSION MAX_EXECUTION_TIME = %d", timeout*1000))
}
// SQLite 已有内置 busy_timeout

var items []*RankingItem
err = db.Raw(sql, args...).Scan(&items).Error
```

注意：需要删除原来的 `var items []*RankingItem` 和 `err = LOG_DB.Raw(...)` 行，替换为上面的代码。

**Step 2: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./model/`
Expected: 编译通过

**Step 3: Commit**

```bash
git add model/ranking.go
git commit -m "feat(ranking): 添加 SQL 语句级超时保护

PostgreSQL: SET LOCAL statement_timeout
MySQL: SET SESSION MAX_EXECUTION_TIME
SQLite: 依赖内置 busy_timeout"
```

---

## Task 5: 前端 — Token 细分折叠列 + 错误细分折叠列

**Files:**
- Modify: `web/src/pages/Ranking/index.jsx`

**Step 1: 添加折叠状态变量**

在 `const [loading, setLoading] = useState(false);` 之后添加：

```jsx
const [showTokenDetail, setShowTokenDetail] = useState(false);
const [showErrorDetail, setShowErrorDetail] = useState(false);
```

**Step 2: 添加折叠列标题渲染辅助函数**

在 `renderErrorRate` 函数之后、`export default function Ranking()` 之前添加：

```jsx
// 可折叠列标题渲染
const ExpandableTitle = ({ title, expanded, onToggle }) => (
  <span
    style={{ cursor: 'pointer', userSelect: 'none', whiteSpace: 'nowrap' }}
    onClick={(e) => { e.stopPropagation(); onToggle(); }}
  >
    {title} {expanded ? '▲' : '▼'}
  </span>
);

// 错误数渲染（非零红色）
const renderErrorNumber = (val) => {
  const v = val ?? 0;
  if (v > 0) {
    return <Text style={{ color: '#f5222d' }}>{renderNumber(v)}</Text>;
  }
  return renderNumber(v);
};
```

**Step 3: 重写 columns 的 useMemo，加入 Token 细分和错误细分折叠列**

将现有 `const columns = useMemo(() => { ... }, [scope, admin, t]);` 整体替换为：

```jsx
const columns = useMemo(() => {
    const baseColumns = [
      {
        title: t('排名'),
        dataIndex: '_rank',
        width: 80,
        render: (_, __, index) => renderRank(index),
      },
    ];

    // 根据 scope 添加 ID 列
    if (scope === 'user' || scope === 'channel') {
      baseColumns.push({
        title: 'ID',
        dataIndex: 'id',
        width: 80,
      });
    }

    baseColumns.push({
      title: t('名称'),
      dataIndex: 'name',
    });

    if (scope === 'token') {
      baseColumns.push(
        {
          title: t('所属用户'),
          dataIndex: 'user_name',
        },
        {
          title: t('分组'),
          dataIndex: 'group',
        },
      );
    }

    // 消耗金额
    baseColumns.push({
      title: t('消耗金额'),
      dataIndex: 'quota',
      sorter: true,
      defaultSortOrder: 'descend',
      render: (val) => renderQuota(val),
    });

    // 总 Token（可折叠展开细分）
    baseColumns.push({
      title: (
        <ExpandableTitle
          title={t('总Token')}
          expanded={showTokenDetail}
          onToggle={() => setShowTokenDetail((v) => !v)}
        />
      ),
      dataIndex: 'total_tokens',
      sorter: true,
      render: (val) => renderNumber(val),
    });

    // Token 细分列（展开时显示）
    if (showTokenDetail) {
      baseColumns.push(
        {
          title: t('输入Token'),
          dataIndex: 'prompt_tokens',
          sorter: true,
          render: (val) => renderNumber(val),
        },
        {
          title: t('输出Token'),
          dataIndex: 'completion_tokens',
          sorter: true,
          render: (val) => renderNumber(val),
        },
        {
          title: t('缓存读取'),
          dataIndex: 'cache_tokens',
          sorter: true,
          render: (val) => renderNumber(val),
        },
        {
          title: t('缓存创建'),
          dataIndex: 'cache_creation_tokens',
          sorter: true,
          render: (val) => renderNumber(val),
        },
      );
    }

    // 请求次数
    baseColumns.push({
      title: t('请求次数'),
      dataIndex: 'request_count',
      sorter: true,
      render: (val) => renderNumber(val),
    });

    // 错误次数（渠道维度可折叠展开细分）
    if (scope === 'channel') {
      baseColumns.push({
        title: (
          <ExpandableTitle
            title={t('错误次数')}
            expanded={showErrorDetail}
            onToggle={() => setShowErrorDetail((v) => !v)}
          />
        ),
        dataIndex: 'error_count',
        sorter: true,
        render: (val) => renderNumber(val),
      });

      // 错误细分列（展开时显示）
      if (showErrorDetail) {
        baseColumns.push(
          {
            title: t('重试成功'),
            dataIndex: 'retry_success_count',
            sorter: true,
            render: (val) => renderNumber(val),
          },
          {
            title: t('重试失败'),
            dataIndex: 'retry_failed_count',
            sorter: true,
            render: (val) => renderErrorNumber(val),
          },
          {
            title: t('直接错误'),
            dataIndex: 'direct_error_count',
            sorter: true,
            render: (val) => renderErrorNumber(val),
          },
        );
      }
    } else {
      baseColumns.push({
        title: t('错误次数'),
        dataIndex: 'error_count',
        sorter: true,
        render: (val) => renderNumber(val),
      });
    }

    // 错误率 + 平均耗时
    baseColumns.push(
      {
        title: t('错误率'),
        dataIndex: 'error_rate',
        sorter: true,
        render: (val) => renderErrorRate(val),
      },
      {
        title: t('平均耗时'),
        dataIndex: 'avg_use_time',
        sorter: true,
        render: (val) => `${(val ?? 0).toFixed(1)}s`,
      },
    );

    return baseColumns;
  }, [scope, admin, t, showTokenDetail, showErrorDetail]);
```

注意：`useMemo` 的依赖数组新增了 `showTokenDetail` 和 `showErrorDetail`。

**Step 4: 验证前端构建**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/web && bun run build 2>&1 | tail -5`
Expected: 构建成功

**Step 5: Commit**

```bash
git add web/src/pages/Ranking/index.jsx
git commit -m "feat(ranking): Token 细分折叠列 + 渠道错误细分折叠列

- 总Token 列标题可点击展开/折叠输入/输出/缓存读取/缓存创建
- 渠道维度错误次数列可展开重试成功/重试失败/直接错误
- 非零错误数红色高亮"
```

---

## Task 6: 前端 — i18n 翻译 Key

**Files:**
- Modify: `web/src/i18n/locales/zh-CN.json`
- Modify: `web/src/i18n/locales/en.json`

**Step 1: 在 `zh-CN.json` 的 `"translation"` 对象中添加新 key**

在文件中合适位置（按字母序或末尾）添加：

```json
"输入Token": "输入Token",
"输出Token": "输出Token",
"重试成功": "重试成功",
"重试失败": "重试失败",
"直接错误": "直接错误"
```

注意：`"缓存读取"` 和 `"缓存创建"` 在 zh-CN.json 中可能已存在，先用 grep 检查，已存在则跳过。

**Step 2: 在 `en.json` 的 `"translation"` 对象中添加新 key**

```json
"输入Token": "Input Tokens",
"输出Token": "Output Tokens",
"缓存创建": "Cache Creation",
"重试成功": "Retry Success",
"重试失败": "Retry Failed",
"直接错误": "Direct Error"
```

注意：`"缓存读取": "Cache Read"` 在 en.json 中已存在（行 2356），无需重复添加。

**Step 3: 同步其他语言文件**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/web && bun run i18n:sync`
Expected: 其他语言文件（fr/ru/ja/vi）自动同步

**Step 4: 验证翻译完整性**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/web && bun run i18n:lint`
Expected: 无缺失翻译 key

**Step 5: Commit**

```bash
git add web/src/i18n/locales/
git commit -m "feat(i18n): 添加排行统计优化相关翻译 key

新增: 输入Token/输出Token/缓存创建/重试成功/重试失败/直接错误
zh-CN/en 手动添加，其他语言通过 i18n:sync 同步"
```

---

## Task 7: 后端 — 完整编译验证

**Step 1: 完整后端编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译通过，无错误

**Step 2: 如有编译错误，逐一修复**

常见问题检查清单：
- `strings` 包是否已 import
- `buildRankingSQL` 签名变更后，`GetRanking` 调用是否匹配
- CTE SQL 中的参数占位符 `?` 数量是否与 `args` 切片长度一致
- `logGroupCol` 在 `l.%s` 格式化中是否正确（注意 logGroupCol 本身已包含引号如 `` `group` ``）
- `common.RankingQueryTimeout` 等变量是否在 `common/constants.go` 中正确声明

---

## Task 8: 集成验证

**Step 1: 前端完整构建**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/web && bun run build`
Expected: 构建成功

**Step 2: 前端 lint 检查**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/web && bun run i18n:lint`
Expected: 无缺失翻译 key

**Step 3: 数据库验证 — 在 Docker PostgreSQL 中测试 CTE SQL**

Run:
```bash
docker exec -i $(docker ps --filter "ancestor=postgres" -q | head -1) psql -U postgres -d one-api -c "
WITH success_requests AS (
  SELECT DISTINCT request_id
  FROM logs
  WHERE type = 2 AND request_id <> '' AND created_at >= EXTRACT(EPOCH FROM NOW() - INTERVAL '1 day')
)
SELECT
  l.channel_id AS id,
  COUNT(*) AS request_count,
  COALESCE(SUM(CASE WHEN l.type = 5
    AND (l.request_id = '' OR sr.request_id IS NULL)
    THEN 1 ELSE 0 END), 0) AS error_count,
  COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id <> ''
    AND sr.request_id IS NOT NULL
    THEN 1 ELSE 0 END), 0) AS retry_success_count,
  COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id <> ''
    AND sr.request_id IS NULL
    THEN 1 ELSE 0 END), 0) AS retry_failed_count,
  COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id = ''
    THEN 1 ELSE 0 END), 0) AS direct_error_count
FROM logs l
LEFT JOIN success_requests sr
  ON l.request_id = sr.request_id AND l.type = 5
WHERE l.type IN (2, 5) AND l.created_at >= EXTRACT(EPOCH FROM NOW() - INTERVAL '1 day')
GROUP BY l.channel_id
ORDER BY request_count DESC
LIMIT 10;
"
```
Expected: 查询成功返回结果，`error_count = retry_failed_count + direct_error_count`

**Step 4: 手动验证清单**

- [ ] 启动后端服务，访问 `GET /api/log/ranking?scope=channel&period=today&limit=50`，确认返回包含 `retry_success_count`、`retry_failed_count`、`direct_error_count` 字段
- [ ] 确认 `error_count = retry_failed_count + direct_error_count`（不含 retry_success_count）
- [ ] 确认非渠道维度（scope=user）返回的 `retry_success_count` 等字段为 0
- [ ] 启动前端 dev server，访问 `/console/ranking`
- [ ] 点击"总Token"列标题旁的 ▼ 箭头，确认展开输入Token/输出Token/缓存读取/缓存创建 4 列
- [ ] 再次点击 ▲ 箭头，确认折叠回只显示总Token
- [ ] 切换到"渠道排行" Tab，点击"错误次数"列标题旁的 ▼ 箭头，确认展开重试成功/重试失败/直接错误 3 列
- [ ] 确认重试失败和直接错误的非零值显示为红色
- [ ] 设置环境变量 `RANKING_MAX_CONCURRENT=1`，同时发起 2 个排行查询，确认第 2 个返回 429
- [ ] 确认 Redis 缓存正常工作（第二次请求命中缓存，响应更快）
