# Token 分类统计看板 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 在数据看板上显示完整的 token 通讯总量（含缓存 token），悬停时展示四类 token 分解统计。

**Architecture:** 新增后端 API 从 logs 表通过 SQL 聚合查询四类 token（prompt/completion/cache_read/cache_creation），带 5 分钟内存缓存。前端在"统计Tokens"卡片上显示总量，用 Tooltip 展示分解明细，数字自动格式化为 K/M/B 单位。

**Tech Stack:** Go/Gin/GORM（后端）, React/Semi Design/i18next（前端）

**Design Doc:** `docs/plans/2026-03-21-token-stats-breakdown-design.md`

---

### Task 1: 后端 — model/token_stats.go（SQL 查询层）

**Files:**
- Create: `model/token_stats.go`

**Step 1: 创建 token_stats.go 文件**

```go
package model

import (
	"github.com/QuantumNous/new-api/common"
)

type TokenStats struct {
	PromptTokens        int64 `json:"prompt_tokens"`
	CompletionTokens    int64 `json:"completion_tokens"`
	CacheTokens         int64 `json:"cache_tokens"`
	CacheCreationTokens int64 `json:"cache_creation_tokens"`
	TotalTokens         int64 `json:"total_tokens"`
}

func buildTokenStatsSQL(whereClause string) string {
	var cacheExpr, cacheCreationExpr string
	if common.UsingPostgreSQL {
		cacheExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(other::json->>'cache_tokens' AS INTEGER) ELSE 0 END), 0)`
		cacheCreationExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(other::json->>'cache_creation_tokens' AS INTEGER) ELSE 0 END), 0)`
	} else {
		// MySQL and SQLite both support json_extract / JSON_EXTRACT
		cacheExpr = `COALESCE(SUM(CAST(json_extract(other, '$.cache_tokens') AS SIGNED)), 0)`
		cacheCreationExpr = `COALESCE(SUM(CAST(json_extract(other, '$.cache_creation_tokens') AS SIGNED)), 0)`
		if common.UsingMySQL {
			cacheExpr = `COALESCE(SUM(CAST(JSON_EXTRACT(other, '$.cache_tokens') AS SIGNED)), 0)`
			cacheCreationExpr = `COALESCE(SUM(CAST(JSON_EXTRACT(other, '$.cache_creation_tokens') AS SIGNED)), 0)`
		}
	}

	return `SELECT COALESCE(SUM(prompt_tokens), 0), COALESCE(SUM(completion_tokens), 0), ` +
		cacheExpr + `, ` + cacheCreationExpr + ` FROM logs WHERE ` + whereClause
}

func GetTokenStatsByUserId(userId int, startTime int64, endTime int64) (*TokenStats, error) {
	stats := &TokenStats{}
	sql := buildTokenStatsSQL("type = 2 AND user_id = ? AND created_at >= ? AND created_at <= ?")
	err := LOG_DB.Raw(sql, userId, startTime, endTime).Row().Scan(
		&stats.PromptTokens, &stats.CompletionTokens,
		&stats.CacheTokens, &stats.CacheCreationTokens,
	)
	if err != nil {
		return nil, err
	}
	stats.TotalTokens = stats.PromptTokens + stats.CompletionTokens + stats.CacheTokens + stats.CacheCreationTokens
	return stats, nil
}

func GetTokenStatsByUsername(username string, startTime int64, endTime int64) (*TokenStats, error) {
	stats := &TokenStats{}
	sql := buildTokenStatsSQL("type = 2 AND username = ? AND created_at >= ? AND created_at <= ?")
	err := LOG_DB.Raw(sql, username, startTime, endTime).Row().Scan(
		&stats.PromptTokens, &stats.CompletionTokens,
		&stats.CacheTokens, &stats.CacheCreationTokens,
	)
	if err != nil {
		return nil, err
	}
	stats.TotalTokens = stats.PromptTokens + stats.CompletionTokens + stats.CacheTokens + stats.CacheCreationTokens
	return stats, nil
}

func GetAllTokenStats(startTime int64, endTime int64) (*TokenStats, error) {
	stats := &TokenStats{}
	sql := buildTokenStatsSQL("type = 2 AND created_at >= ? AND created_at <= ?")
	err := LOG_DB.Raw(sql, startTime, endTime).Row().Scan(
		&stats.PromptTokens, &stats.CompletionTokens,
		&stats.CacheTokens, &stats.CacheCreationTokens,
	)
	if err != nil {
		return nil, err
	}
	stats.TotalTokens = stats.PromptTokens + stats.CompletionTokens + stats.CacheTokens + stats.CacheCreationTokens
	return stats, nil
}
```

**Step 2: 验证编译**

Run: `go build ./model/...`
Expected: 编译通过

**Step 3: Commit**

```bash
git add model/token_stats.go
git commit -m "feat(model): 添加 token 分类统计 SQL 查询（三库兼容）"
```

---

### Task 2: 后端 — controller/token_stats.go（API handler + 缓存）

**Files:**
- Create: `controller/token_stats.go`

**Step 1: 创建 controller/token_stats.go**

```go
package controller

import (
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

type tokenStatsCacheEntry struct {
	data      *model.TokenStats
	expiredAt time.Time
}

var (
	tokenStatsCache     = sync.Map{}
	tokenStatsCacheTTL  = 5 * time.Minute
)

func getTokenStatsFromCache(key string) (*model.TokenStats, bool) {
	val, ok := tokenStatsCache.Load(key)
	if !ok {
		return nil, false
	}
	entry := val.(*tokenStatsCacheEntry)
	if time.Now().After(entry.expiredAt) {
		tokenStatsCache.Delete(key)
		return nil, false
	}
	return entry.data, true
}

func setTokenStatsCache(key string, data *model.TokenStats) {
	tokenStatsCache.Store(key, &tokenStatsCacheEntry{
		data:      data,
		expiredAt: time.Now().Add(tokenStatsCacheTTL),
	})
}

func GetAllTokenStats(c *gin.Context) {
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)
	username := c.Query("username")

	cacheKey := fmt.Sprintf("token_stats:admin:%s:%d:%d", username, startTimestamp, endTimestamp)
	if cached, ok := getTokenStatsFromCache(cacheKey); ok {
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": cached})
		return
	}

	var stats *model.TokenStats
	var err error
	if username != "" {
		stats, err = model.GetTokenStatsByUsername(username, startTimestamp, endTimestamp)
	} else {
		stats, err = model.GetAllTokenStats(startTimestamp, endTimestamp)
	}
	if err != nil {
		common.ApiError(c, err)
		return
	}

	setTokenStatsCache(cacheKey, stats)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": stats})
}

func GetUserTokenStats(c *gin.Context) {
	userId := c.GetInt("id")
	startTimestamp, _ := strconv.ParseInt(c.Query("start_timestamp"), 10, 64)
	endTimestamp, _ := strconv.ParseInt(c.Query("end_timestamp"), 10, 64)

	if endTimestamp-startTimestamp > 2592000 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "时间跨度不能超过 1 个月",
		})
		return
	}

	cacheKey := fmt.Sprintf("token_stats:user:%d:%d:%d", userId, startTimestamp, endTimestamp)
	if cached, ok := getTokenStatsFromCache(cacheKey); ok {
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": cached})
		return
	}

	stats, err := model.GetTokenStatsByUserId(userId, startTimestamp, endTimestamp)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	setTokenStatsCache(cacheKey, stats)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": stats})
}
```

**Step 2: 验证编译**

Run: `go build ./controller/...`
Expected: 编译通过

**Step 3: Commit**

```bash
git add controller/token_stats.go
git commit -m "feat(controller): 添加 token 分类统计 API handler（含 5 分钟缓存）"
```

---

### Task 3: 后端 — 注册路由

**Files:**
- Modify: `router/api-router.go:305-307`

**Step 1: 在 dataRoute 组下添加两条路由**

在 `router/api-router.go` 中找到：
```go
dataRoute := apiRouter.Group("/data")
dataRoute.GET("/", middleware.AdminAuth(), controller.GetAllQuotaDates)
dataRoute.GET("/self", middleware.UserAuth(), controller.GetUserQuotaDates)
```

在其后追加：
```go
dataRoute.GET("/token-stats", middleware.AdminAuth(), controller.GetAllTokenStats)
dataRoute.GET("/self/token-stats", middleware.UserAuth(), controller.GetUserTokenStats)
```

**Step 2: 验证编译**

Run: `go build ./...`
Expected: 编译通过

**Step 3: Commit**

```bash
git add router/api-router.go
git commit -m "feat(router): 注册 token-stats API 路由"
```

---

### Task 4: 前端 — formatTokenCount 工具函数

**Files:**
- Create: `web/src/helpers/tokenFormat.js`

**Step 1: 创建 tokenFormat.js**

```javascript
/**
 * 格式化 token 数量，自动选择合适的单位
 * @param {number} count - token 数量
 * @returns {string} 格式化后的字符串
 */
export const formatTokenCount = (count) => {
  if (count === null || count === undefined || isNaN(count)) return '0';
  const num = Number(count);
  if (num < 1000) return num.toLocaleString();
  if (num < 1_000_000) return Math.round(num / 1000).toLocaleString() + 'K';
  if (num < 1_000_000_000) return (num / 1_000_000).toFixed(1) + 'M';
  return (num / 1_000_000_000).toFixed(1) + 'B';
};
```

**Step 2: Commit**

```bash
git add web/src/helpers/tokenFormat.js
git commit -m "feat(web): 添加 token 数量动态单位格式化函数"
```

---

### Task 5: 前端 — useDashboardData 加载 token-stats

**Files:**
- Modify: `web/src/hooks/dashboard/useDashboardData.js`

**Step 1: 添加 tokenStats state**

在 `const [consumeTokens, setConsumeTokens] = useState(0);`（第 58 行）之后添加：

```javascript
const [tokenStats, setTokenStats] = useState(null);
```

**Step 2: 添加 loadTokenStats 函数**

在 `loadQuotaData` 函数之后（约第 194 行之后）添加：

```javascript
const loadTokenStats = useCallback(async () => {
  try {
    const { start_timestamp, end_timestamp, username } = inputs;
    const localStartTimestamp = Date.parse(start_timestamp) / 1000;
    const localEndTimestamp = Date.parse(end_timestamp) / 1000;

    let url = '';
    if (isAdminUser) {
      url = `/api/data/token-stats?username=${username}&start_timestamp=${localStartTimestamp}&end_timestamp=${localEndTimestamp}`;
    } else {
      url = `/api/data/self/token-stats?start_timestamp=${localStartTimestamp}&end_timestamp=${localEndTimestamp}`;
    }

    const res = await API.get(url);
    const { success, data } = res.data;
    if (success) {
      setTokenStats(data);
    }
  } catch (err) {
    console.error('loadTokenStats error:', err);
  }
}, [inputs, isAdminUser]);
```

**Step 3: 在 refresh 中并行调用 loadTokenStats**

修改 `refresh` 函数（约第 226 行），将 `loadTokenStats` 加入：

```javascript
const refresh = useCallback(async () => {
  const data = await loadQuotaData();
  await Promise.all([loadUptimeData(), loadTokenStats()]);
  return data;
}, [loadQuotaData, loadUptimeData, loadTokenStats]);
```

**Step 4: 在 return 中导出新状态和函数**

在 return 对象的 `// 数据状态` 区域添加：
```javascript
tokenStats,
```

在 `// 函数` 区域添加：
```javascript
loadTokenStats,
```

**Step 5: Commit**

```bash
git add web/src/hooks/dashboard/useDashboardData.js
git commit -m "feat(web): useDashboardData 加载 token 分类统计 API"
```

---

### Task 6: 前端 — useDashboardStats 使用 tokenStats 数据

**Files:**
- Modify: `web/src/hooks/dashboard/useDashboardStats.jsx`

**Step 1: 修改函数签名，接收 tokenStats 参数**

将函数签名从：
```javascript
export const useDashboardStats = (
  userState,
  consumeQuota,
  consumeTokens,
  times,
  trendData,
  performanceMetrics,
  navigate,
  t,
) => {
```

改为：
```javascript
export const useDashboardStats = (
  userState,
  consumeQuota,
  consumeTokens,
  times,
  trendData,
  performanceMetrics,
  navigate,
  t,
  tokenStats,
) => {
```

**Step 2: 添加 import**

在文件顶部 import 区域添加：
```javascript
import { formatTokenCount } from '../../helpers/tokenFormat';
```

**Step 3: 修改"统计Tokens"卡片的 value**

将第 104-105 行：
```javascript
title: t('统计Tokens'),
value: isNaN(consumeTokens) ? 0 : consumeTokens.toLocaleString(),
```

改为：
```javascript
title: t('统计Tokens'),
value: tokenStats
  ? formatTokenCount(tokenStats.total_tokens)
  : isNaN(consumeTokens) ? 0 : consumeTokens.toLocaleString(),
tokenStatsDetail: tokenStats,
```

**Step 4: 在 useMemo 依赖数组中添加 tokenStats**

在 `groupedStatsData` 的 useMemo 依赖数组中添加 `tokenStats`。

**Step 5: Commit**

```bash
git add web/src/hooks/dashboard/useDashboardStats.jsx
git commit -m "feat(web): useDashboardStats 集成 token 分类统计数据"
```

---

### Task 7: 前端 — StatsCards 添加 Tooltip

**Files:**
- Modify: `web/src/components/dashboard/StatsCards.jsx`

**Step 1: 添加 import**

在文件顶部添加：
```javascript
import { Tooltip } from '@douyinfe/semi-ui';
import { formatTokenCount } from '../../helpers/tokenFormat';
```

**Step 2: 修改卡片值渲染逻辑**

在 `StatsCards` 组件中，找到渲染 `item.value` 的位置（约第 78 行）：

```javascript
{item.value}
```

替换为：
```javascript
{item.tokenStatsDetail ? (
  <Tooltip
    content={
      <div style={{ padding: '4px 0' }}>
        <div>{t('输入 Tokens')}: {formatTokenCount(item.tokenStatsDetail.prompt_tokens)}</div>
        <div>{t('输出 Tokens')}: {formatTokenCount(item.tokenStatsDetail.completion_tokens)}</div>
        <div>{t('缓存读取')}: {formatTokenCount(item.tokenStatsDetail.cache_tokens)}</div>
        <div>{t('缓存创建')}: {formatTokenCount(item.tokenStatsDetail.cache_creation_tokens)}</div>
      </div>
    }
    position="right"
  >
    <span style={{ cursor: 'help', borderBottom: '1px dashed currentColor' }}>
      {item.value}
    </span>
  </Tooltip>
) : (
  item.value
)}
```

**Step 3: Commit**

```bash
git add web/src/components/dashboard/StatsCards.jsx
git commit -m "feat(web): StatsCards 添加 token 分类 Tooltip 展示"
```

---

### Task 8: 前端 — Dashboard index.jsx 传递 tokenStats

**Files:**
- Modify: `web/src/components/dashboard/index.jsx`

**Step 1: 修改 useDashboardStats 调用**

找到第 77-86 行：
```javascript
const { groupedStatsData } = useDashboardStats(
  userState,
  dashboardData.consumeQuota,
  dashboardData.consumeTokens,
  dashboardData.times,
  dashboardData.trendData,
  dashboardData.performanceMetrics,
  dashboardData.navigate,
  dashboardData.t,
);
```

改为：
```javascript
const { groupedStatsData } = useDashboardStats(
  userState,
  dashboardData.consumeQuota,
  dashboardData.consumeTokens,
  dashboardData.times,
  dashboardData.trendData,
  dashboardData.performanceMetrics,
  dashboardData.navigate,
  dashboardData.t,
  dashboardData.tokenStats,
);
```

**Step 2: 修改 initChart 函数，加载 tokenStats**

找到第 89-96 行的 `initChart` 函数：
```javascript
const initChart = async () => {
  await dashboardData.loadQuotaData().then((data) => {
    if (data && data.length > 0) {
      dashboardCharts.updateChartData(data);
    }
  });
  await dashboardData.loadUptimeData();
};
```

改为：
```javascript
const initChart = async () => {
  await dashboardData.loadQuotaData().then((data) => {
    if (data && data.length > 0) {
      dashboardCharts.updateChartData(data);
    }
  });
  await Promise.all([
    dashboardData.loadUptimeData(),
    dashboardData.loadTokenStats(),
  ]);
};
```

**Step 3: Commit**

```bash
git add web/src/components/dashboard/index.jsx
git commit -m "feat(web): Dashboard 集成 token 分类统计数据流"
```

---

### Task 9: 前端 — i18n 翻译 key

**Files:**
- Modify: `web/src/i18n/locales/en.json`

**Step 1: 添加翻译 key**

在 `en.json` 中添加以下 key（按字母序插入合适位置）：

```json
"输入 Tokens": "Input Tokens",
"输出 Tokens": "Output Tokens",
"缓存读取": "Cache Read",
"缓存创建": "Cache Creation",
```

**Step 2: Commit**

```bash
git add web/src/i18n/locales/en.json
git commit -m "feat(i18n): 添加 token 分类统计翻译 key"
```

---

### Task 10: 集成验证

**Step 1: 后端编译验证**

Run: `go build ./...`
Expected: 编译通过，无错误

**Step 2: 前端编译验证**

Run: `cd web && bun run build`
Expected: 构建成功，无错误

**Step 3: 最终 Commit**

如果有任何修复，统一提交：
```bash
git add -A
git commit -m "fix: token 分类统计集成修复"
```
