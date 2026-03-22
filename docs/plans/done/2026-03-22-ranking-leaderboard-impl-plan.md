# 分类统计排行榜 Implementation Plan

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 在控制台新增"分类统计"菜单，提供用户/令牌/分组/模型/渠道五个维度的消耗排行榜，支持时间筛选、TopN 控制、列头排序，后端 Redis 缓存。

**Architecture:** 后端新增 `model/ranking.go`（聚合查询）+ `controller/ranking.go`（API handler）+ 路由注册。前端新增 `pages/Ranking/` 页面，使用 Semi Tabs + RadioGroup + DatePicker + CardTable 组件。Redis 被动缓存策略，TTL 5 分钟。

**Tech Stack:** Go/Gin/GORM, Redis (go-redis), React 18, Semi Design UI, i18next

---

## Task 1: 后端 — 排行榜数据模型与聚合查询

**Files:**
- Create: `model/ranking.go`
- Reference: `model/token_stats.go:15-28`（缓存 token JSON 解析的跨 DB 方案）
- Reference: `model/log.go:379-383`（Stat 结构体模式）
- Reference: `model/main.go`（`commonGroupCol` 等变量）

**Step 1: 创建 `model/ranking.go`，定义排行榜结构体和聚合查询函数**

```go
package model

import (
	"fmt"
	"github.com/QuantumNous/new-api/common"
)

// RankingItem 排行榜单条记录
type RankingItem struct {
	ID                  int     `json:"id"`
	Name                string  `json:"name"`
	UserName            string  `json:"user_name,omitempty"`
	Group               string  `json:"group,omitempty"`
	Quota               int64   `json:"quota"`
	PromptTokens        int64   `json:"prompt_tokens"`
	CompletionTokens    int64   `json:"completion_tokens"`
	CacheTokens         int64   `json:"cache_tokens"`
	CacheCreationTokens int64   `json:"cache_creation_tokens"`
	TotalTokens         int64   `json:"total_tokens"`
	RequestCount        int64   `json:"request_count"`
	ErrorCount          int64   `json:"error_count"`
	ErrorRate           float64 `json:"error_rate"`
	AvgUseTime          float64 `json:"avg_use_time"`
}

// buildRankingCacheExprs 构建跨数据库兼容的缓存 token SQL 表达式
// 复用 token_stats.go 中的跨 DB 方案
func buildRankingCacheExprs() (cacheExpr, cacheCreationExpr string) {
	if common.UsingPostgreSQL {
		cacheExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(other::json->>'cache_tokens' AS INTEGER) ELSE 0 END), 0)`
		cacheCreationExpr = `COALESCE(SUM(CASE WHEN other != '' AND other != '{}' THEN CAST(other::json->>'cache_creation_tokens' AS INTEGER) ELSE 0 END), 0)`
	} else if common.UsingMySQL {
		cacheExpr = `COALESCE(SUM(CAST(JSON_EXTRACT(other, '$.cache_tokens') AS SIGNED)), 0)`
		cacheCreationExpr = `COALESCE(SUM(CAST(JSON_EXTRACT(other, '$.cache_creation_tokens') AS SIGNED)), 0)`
	} else {
		// SQLite
		cacheExpr = `COALESCE(SUM(CAST(json_extract(other, '$.cache_tokens') AS INTEGER)), 0)`
		cacheCreationExpr = `COALESCE(SUM(CAST(json_extract(other, '$.cache_creation_tokens') AS INTEGER)), 0)`
	}
	return
}

// buildRankingSQL 构建排行榜聚合 SQL
// scope: user/token/group/model/channel
// whereClause: 时间范围和用户过滤条件
func buildRankingSQL(scope string, whereClause string) string {
	cacheExpr, cacheCreationExpr := buildRankingCacheExprs()

	// 公共聚合列
	commonAgg := fmt.Sprintf(`
		COALESCE(SUM(CASE WHEN type = 2 THEN quota ELSE 0 END), 0) AS quota,
		COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens,
		COALESCE(SUM(completion_tokens), 0) AS completion_tokens,
		%s AS cache_tokens,
		%s AS cache_creation_tokens,
		COUNT(*) AS request_count,
		COALESCE(SUM(CASE WHEN type != 2 THEN 1 ELSE 0 END), 0) AS error_count,
		COALESCE(AVG(use_time), 0) AS avg_use_time`,
		cacheExpr, cacheCreationExpr)

	var selectCols, groupBy string
	switch scope {
	case "user":
		selectCols = fmt.Sprintf("user_id AS id, username AS name, %s", commonAgg)
		groupBy = "user_id, username"
	case "token":
		selectCols = fmt.Sprintf("token_id AS id, token_name AS name, username AS user_name, %s AS %s, %s",
			commonGroupCol, commonGroupCol, commonAgg)
		groupBy = fmt.Sprintf("token_id, token_name, username, %s", commonGroupCol)
	case "group":
		selectCols = fmt.Sprintf("%s AS name, %s", commonGroupCol, commonAgg)
		groupBy = commonGroupCol
	case "model":
		selectCols = fmt.Sprintf("model_name AS name, %s", commonAgg)
		groupBy = "model_name"
	case "channel":
		selectCols = fmt.Sprintf("channel_id AS id, %s", commonAgg)
		groupBy = "channel_id"
	}

	return fmt.Sprintf("SELECT %s FROM logs WHERE type IN (2, 5) AND %s GROUP BY %s ORDER BY quota DESC LIMIT ?",
		selectCols, whereClause, groupBy)
}

// GetRanking 获取排行榜数据
// scope: user/token/group/model/channel
// startTime/endTime: Unix 时间戳
// userId: 非 0 时过滤指定用户（普通用户视角）
// limit: TopN 限制
func GetRanking(scope string, startTime, endTime int64, userId, limit int) ([]*RankingItem, error) {
	var whereClause string
	var args []interface{}

	if startTime > 0 && endTime > 0 {
		whereClause = "created_at >= ? AND created_at <= ?"
		args = append(args, startTime, endTime)
	} else if startTime > 0 {
		whereClause = "created_at >= ?"
		args = append(args, startTime)
	} else {
		whereClause = "1 = 1"
	}

	if userId > 0 {
		whereClause += " AND user_id = ?"
		args = append(args, userId)
	}

	args = append(args, limit)

	sql := buildRankingSQL(scope, whereClause)
	var items []*RankingItem
	err := LOG_DB.Raw(sql, args...).Scan(&items).Error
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

// GetRankingWithChannelNames 获取渠道排行并填充渠道名称
func GetRankingWithChannelNames(startTime, endTime int64, limit int) ([]*RankingItem, error) {
	items, err := GetRanking("channel", startTime, endTime, 0, limit)
	if err != nil {
		return nil, err
	}

	// 批量查询渠道名称
	channelIds := make([]int, 0, len(items))
	for _, item := range items {
		channelIds = append(channelIds, item.ID)
	}

	if len(channelIds) > 0 {
		type ChannelName struct {
			ID   int    `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		var channels []ChannelName
		DB.Table("channels").Select("id, name").Where("id IN ?", channelIds).Find(&channels)
		nameMap := make(map[int]string)
		for _, ch := range channels {
			nameMap[ch.ID] = ch.Name
		}
		for _, item := range items {
			if name, ok := nameMap[item.ID]; ok {
				item.Name = name
			} else {
				item.Name = fmt.Sprintf("Channel #%d", item.ID)
			}
		}
	}

	return items, nil
}
```

**Step 2: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./model/`
Expected: 编译通过，无错误

**Step 3: Commit**

```bash
git add model/ranking.go
git commit -m "feat(model): 新增排行榜聚合查询函数

支持 user/token/group/model/channel 五个维度
跨数据库兼容（SQLite/MySQL/PostgreSQL）
复用 token_stats.go 的缓存 token JSON 解析方案

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 2: 后端 — Redis 缓存层

**Files:**
- Create: `model/ranking_cache.go`
- Reference: `common/redis.go:64-79`（`RedisGet`/`RedisSet` 接口）

**Step 1: 创建 `model/ranking_cache.go`，实现被动缓存逻辑**

```go
package model

import (
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const rankingCacheTTL = 5 * time.Minute

// buildRankingCacheKey 构建缓存键
// 格式: ranking:{scope}:{period}:{startDate}:{endDate}:{userId}:{limit}
func buildRankingCacheKey(scope, period, startDate, endDate string, userId, limit int) string {
	return fmt.Sprintf("ranking:%s:%s:%s:%s:%d:%d", scope, period, startDate, endDate, userId, limit)
}

// GetRankingWithCache 带缓存的排行榜查询
func GetRankingWithCache(scope, period, startDate, endDate string, startTime, endTime int64, userId, limit int) ([]*RankingItem, error) {
	cacheKey := buildRankingCacheKey(scope, period, startDate, endDate, userId, limit)

	// 1. 尝试读缓存
	if common.RedisEnabled {
		cached, err := common.RedisGet(cacheKey)
		if err == nil && cached != "" {
			var items []*RankingItem
			if err := common.Unmarshal([]byte(cached), &items); err == nil {
				return items, nil
			}
		}
	}

	// 2. 查数据库
	var items []*RankingItem
	var err error
	if scope == "channel" {
		items, err = GetRankingWithChannelNames(startTime, endTime, limit)
	} else {
		items, err = GetRanking(scope, startTime, endTime, userId, limit)
	}
	if err != nil {
		return nil, err
	}

	// 3. 写缓存
	if common.RedisEnabled {
		data, marshalErr := common.Marshal(items)
		if marshalErr == nil {
			_ = common.RedisSet(cacheKey, string(data), rankingCacheTTL)
		}
	}

	return items, nil
}
```

**Step 2: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./model/`
Expected: 编译通过

**Step 3: Commit**

```bash
git add model/ranking_cache.go
git commit -m "feat(model): 排行榜 Redis 被动缓存层

TTL 5 分钟，Redis 不可用时降级直接查 DB
缓存键格式: ranking:{scope}:{period}:{startDate}:{endDate}:{userId}:{limit}

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 3: 后端 — Controller 与路由注册

**Files:**
- Create: `controller/ranking.go`
- Modify: `router/api-router.go:295-314`（logRoute 路由组）
- Reference: `controller/log.go:96-121`（GetLogsStat handler 模式）

**Step 1: 创建 `controller/ranking.go`**

```go
package controller

import (
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// parsePeriodToTimeRange 将 period 参数转换为 Unix 时间戳范围
func parsePeriodToTimeRange(period, startDate, endDate string) (int64, int64) {
	now := time.Now()
	var start time.Time
	end := now

	switch period {
	case "today":
		start = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	case "week":
		// 本周一
		weekday := int(now.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		start = time.Date(now.Year(), now.Month(), now.Day()-weekday+1, 0, 0, 0, 0, now.Location())
	case "month":
		start = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	case "last7":
		start = now.AddDate(0, 0, -7)
	case "last30":
		start = now.AddDate(0, 0, -30)
	case "last90":
		start = now.AddDate(0, 0, -90)
	case "last180":
		start = now.AddDate(0, 0, -180)
	case "all":
		return 0, 0
	case "custom":
		if startDate != "" {
			if t, err := time.ParseInLocation("2006-01-02", startDate, now.Location()); err == nil {
				start = t
			}
		}
		if endDate != "" {
			if t, err := time.ParseInLocation("2006-01-02", endDate, now.Location()); err == nil {
				end = t.Add(24*time.Hour - time.Second) // 当天 23:59:59
			}
		}
	default:
		start = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	}

	return start.Unix(), end.Unix()
}

// parseLimit 解析并校验 limit 参数
func parseLimit(c *gin.Context) int {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if limit != 50 && limit != 100 && limit != 200 {
		limit = 50
	}
	return limit
}

// validAdminScopes 管理员可用的 scope
var validAdminScopes = map[string]bool{
	"user": true, "token": true, "group": true, "model": true, "channel": true,
}

// validUserScopes 普通用户可用的 scope
var validUserScopes = map[string]bool{
	"token": true, "group": true, "model": true,
}

// GetRanking 管理员排行榜
func GetRanking(c *gin.Context) {
	scope := c.Query("scope")
	if !validAdminScopes[scope] {
		common.APIRespondWithError(c, http.StatusBadRequest, "invalid scope")
		return
	}

	period := c.DefaultQuery("period", "today")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")
	limit := parseLimit(c)

	startTime, endTime := parsePeriodToTimeRange(period, startDate, endDate)

	items, err := model.GetRankingWithCache(scope, period, startDate, endDate, startTime, endTime, 0, limit)
	if err != nil {
		common.APIRespondWithError(c, http.StatusInternalServerError, err.Error())
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
}

// GetSelfRanking 用户排行榜（仅自己的数据）
func GetSelfRanking(c *gin.Context) {
	scope := c.Query("scope")
	if !validUserScopes[scope] {
		common.APIRespondWithError(c, http.StatusBadRequest, "invalid scope")
		return
	}

	userId := c.GetInt("id")
	period := c.DefaultQuery("period", "today")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")
	limit := parseLimit(c)

	startTime, endTime := parsePeriodToTimeRange(period, startDate, endDate)

	items, err := model.GetRankingWithCache(scope, period, startDate, endDate, startTime, endTime, userId, limit)
	if err != nil {
		common.APIRespondWithError(c, http.StatusInternalServerError, err.Error())
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    items,
	})
}
```

**Step 2: 在 `router/api-router.go` 的 logRoute 路由组中注册新路由**

在 `logRoute.GET("/self/search", ...)` 之后添加：

```go
logRoute.GET("/ranking", middleware.AdminAuth(), controller.GetRanking)
logRoute.GET("/self/ranking", middleware.UserAuth(), controller.GetSelfRanking)
```

**Step 3: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译通过

**Step 4: Commit**

```bash
git add controller/ranking.go router/api-router.go
git commit -m "feat(api): 新增排行榜 API 接口

GET /api/log/ranking      — 管理员排行榜（5个维度）
GET /api/log/self/ranking — 用户排行榜（3个维度）
支持 period/scope/limit/start_date/end_date 参数

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 4: 前端 — 排行榜页面主组件

**Files:**
- Create: `web/src/pages/Ranking/index.jsx`
- Reference: `web/src/components/common/ui/CardTable.jsx`（CardTable props）
- Reference: `web/src/helpers/render.jsx:1137`（`renderQuota` 函数）
- Reference: `web/src/helpers/render.jsx:981`（`renderNumber` 函数）
- Reference: `web/src/helpers/api.js`（API 调用模式）

**Step 1: 创建 `web/src/pages/Ranking/index.jsx`**

```jsx
import React, { useState, useEffect, useMemo, useCallback } from 'react';
import {
  Tabs,
  TabPane,
  RadioGroup,
  Radio,
  DatePicker,
  Select,
  Tag,
  Spin,
  Typography,
} from '@douyinfe/semi-ui';
import { Trophy, Medal, Award } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { API } from '../../helpers/api';
import { isAdmin } from '../../helpers/utils';
import { renderQuota, renderNumber } from '../../helpers/render';
import CardTable from '../../components/common/ui/CardTable';

const { Text } = Typography;

// 时间段选项
const PERIOD_OPTIONS = [
  { value: 'today', labelKey: '今日' },
  { value: 'week', labelKey: '本周' },
  { value: 'month', labelKey: '本月' },
  { value: 'last7', labelKey: '近7天' },
  { value: 'last30', labelKey: '近30天' },
  { value: 'last90', labelKey: '近90天' },
  { value: 'last180', labelKey: '近180天' },
  { value: 'all', labelKey: '全部' },
  { value: 'custom', labelKey: '自定义' },
];

// TopN 选项
const LIMIT_OPTIONS = [
  { value: 50, label: 'Top 50' },
  { value: 100, label: 'Top 100' },
  { value: 200, label: 'Top 200' },
];

// 排名 Badge 渲染
function renderRank(rank) {
  if (rank === 1) return <Tag color="amber" prefixIcon={<Trophy size={12} />}>{rank}</Tag>;
  if (rank === 2) return <Tag color="light-blue" prefixIcon={<Medal size={12} />}>{rank}</Tag>;
  if (rank === 3) return <Tag color="orange" prefixIcon={<Award size={12} />}>{rank}</Tag>;
  return <Tag>{rank}</Tag>;
}

// 错误率渲染
function renderErrorRate(rate) {
  const style = rate > 10 ? { color: 'var(--semi-color-danger)' } : {};
  return <Text style={style}>{rate.toFixed(2)}%</Text>;
}

export default function Ranking() {
  const { t } = useTranslation();
  const admin = isAdmin();

  // 状态
  const [scope, setScope] = useState(admin ? 'user' : 'token');
  const [period, setPeriod] = useState('today');
  const [customRange, setCustomRange] = useState(null);
  const [limit, setLimit] = useState(50);
  const [data, setData] = useState([]);
  const [loading, setLoading] = useState(false);
  const [sortKey, setSortKey] = useState(null);
  const [sortOrder, setSortOrder] = useState(null); // 'ascend' | 'descend' | null

  // Tab 配置
  const tabs = useMemo(() => {
    const allTabs = [
      { key: 'user', label: t('用户排行'), adminOnly: true },
      { key: 'token', label: t('令牌排行'), adminOnly: false },
      { key: 'group', label: t('分组排行'), adminOnly: false },
      { key: 'model', label: t('模型排行'), adminOnly: false },
      { key: 'channel', label: t('渠道排行'), adminOnly: true },
    ];
    return admin ? allTabs : allTabs.filter((tab) => !tab.adminOnly);
  }, [admin, t]);

  // 列定义
  const columns = useMemo(() => {
    const baseColumns = [
      {
        title: t('排名'),
        dataIndex: 'rank',
        width: 80,
        render: (_, __, index) => renderRank(index + 1),
      },
      {
        title: t('名称'),
        dataIndex: 'name',
        ellipsis: true,
      },
    ];

    // 令牌排行管理员视角额外列
    if (scope === 'token' && admin) {
      baseColumns.push(
        { title: t('所属用户'), dataIndex: 'user_name', ellipsis: true },
        { title: t('分组'), dataIndex: 'group', ellipsis: true },
      );
    }
    // 令牌排行用户视角
    if (scope === 'token' && !admin) {
      baseColumns.push(
        { title: t('分组'), dataIndex: 'group', ellipsis: true },
      );
    }

    // 公共数据列（可排序）
    baseColumns.push(
      {
        title: t('消耗金额'),
        dataIndex: 'quota',
        sorter: true,
        defaultSortOrder: 'descend',
        render: (val) => renderQuota(val),
      },
      {
        title: t('总Token'),
        dataIndex: 'total_tokens',
        sorter: true,
        render: (val) => renderNumber(val),
      },
      {
        title: t('请求次数'),
        dataIndex: 'request_count',
        sorter: true,
        render: (val) => renderNumber(val),
      },
      {
        title: t('错误次数'),
        dataIndex: 'error_count',
        sorter: true,
        render: (val) => renderNumber(val),
      },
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
        render: (val) => `${val.toFixed(1)}s`,
      },
    );

    return baseColumns;
  }, [scope, admin, t]);

  // 数据请求
  const fetchData = useCallback(async () => {
    setLoading(true);
    try {
      const params = { scope, period, limit };
      if (period === 'custom' && customRange) {
        const [start, end] = customRange;
        params.start_date = start.toISOString().split('T')[0];
        params.end_date = end.toISOString().split('T')[0];
      }
      const url = admin ? '/api/log/ranking' : '/api/log/self/ranking';
      const res = await API.get(url, { params });
      if (res.data.success) {
        setData(res.data.data || []);
      }
    } catch (err) {
      console.error('Failed to fetch ranking data:', err);
    } finally {
      setLoading(false);
    }
  }, [scope, period, limit, customRange, admin]);

  useEffect(() => {
    if (period === 'custom' && !customRange) return;
    fetchData();
  }, [fetchData]);

  // 排序处理（Semi Table 内置排序）
  const handleSortChange = (sortInfo) => {
    if (sortInfo) {
      setSortKey(sortInfo.dataIndex);
      setSortOrder(sortInfo.order);
    } else {
      setSortKey(null);
      setSortOrder(null);
    }
  };

  return (
    <div>
      <Tabs
        type="line"
        activeKey={scope}
        onChange={(key) => setScope(key)}
      >
        {tabs.map((tab) => (
          <TabPane tab={tab.label} itemKey={tab.key} key={tab.key} />
        ))}
      </Tabs>

      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 12, alignItems: 'center', margin: '16px 0' }}>
        <RadioGroup
          type="button"
          value={period}
          onChange={(e) => setPeriod(e.target.value)}
        >
          {PERIOD_OPTIONS.map((opt) => (
            <Radio key={opt.value} value={opt.value}>
              {t(opt.labelKey)}
            </Radio>
          ))}
        </RadioGroup>

        {period === 'custom' && (
          <DatePicker
            type="dateRange"
            density="compact"
            onChange={(dates) => setCustomRange(dates)}
            style={{ width: 260 }}
          />
        )}

        <Select
          value={limit}
          onChange={setLimit}
          style={{ width: 120 }}
          optionList={LIMIT_OPTIONS}
        />
      </div>

      <CardTable
        columns={columns}
        dataSource={data}
        loading={loading}
        rowKey="name"
        hidePagination
        onChange={({ sorter }) => handleSortChange(sorter)}
      />
    </div>
  );
}
```

**Step 2: 验证前端构建**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/web && bun run build 2>&1 | tail -5`
Expected: 构建成功（页面尚未注册路由，但组件本身无语法错误）

**Step 3: Commit**

```bash
git add web/src/pages/Ranking/index.jsx
git commit -m "feat(web): 新增排行榜页面主组件

5 个维度 Tab 切换，时间筛选（快捷+自定义），TopN 下拉
列头可排序，前三名金银铜 Badge，错误率>10%红色标注

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 5: 前端 — 路由注册与菜单集成

**Files:**
- Modify: `web/src/App.jsx`（新增 Route）
- Modify: `web/src/components/layout/SiderBar.jsx`（新增菜单项 + routerMap）

**Step 1: 在 `web/src/App.jsx` 中添加 import 和 Route**

在其他 import 语句附近添加：
```jsx
import Ranking from './pages/Ranking';
```

在 console 路由区域（`/console/log` 附近）添加：
```jsx
<Route path='/console/ranking' element={<PrivateRoute><Ranking /></PrivateRoute>} />
```

**Step 2: 在 `web/src/components/layout/SiderBar.jsx` 中注册菜单**

在 `routerMap` 对象中添加：
```js
ranking: '/console/ranking',
```

在 `adminItems`（管理员菜单区块，约行 148）中合适位置添加菜单项：
```js
{
  text: t('分类统计'),
  itemKey: 'ranking',
  to: '/console/ranking',
  icon: <BarChart3 size={16} />,
},
```

注意：这个菜单项所有用户可见（Tab 内部按权限控制维度），不需要 `className: isAdmin() ? '' : 'tableHiddle'`。

**Step 3: 验证前端构建**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/web && bun run build 2>&1 | tail -5`
Expected: 构建成功

**Step 4: Commit**

```bash
git add web/src/App.jsx web/src/components/layout/SiderBar.jsx
git commit -m "feat(web): 注册排行榜路由和侧边栏菜单

路由: /console/ranking
菜单: 分类统计（所有用户可见，Tab 内部按权限控制）

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 6: 前端 — i18n 翻译 Key

**Files:**
- Modify: `web/src/i18n/locales/zh.json`
- Modify: `web/src/i18n/locales/en.json`

**Step 1: 在 `zh.json` 中添加排行榜相关翻译 key**

```json
"分类统计": "分类统计",
"用户排行": "用户排行",
"令牌排行": "令牌排行",
"分组排行": "分组排行",
"模型排行": "模型排行",
"渠道排行": "渠道排行",
"排名": "排名",
"名称": "名称",
"所属用户": "所属用户",
"分组": "分组",
"消耗金额": "消耗金额",
"总Token": "总Token",
"请求次数": "请求次数",
"错误次数": "错误次数",
"错误率": "错误率",
"平均耗时": "平均耗时",
"今日": "今日",
"本周": "本周",
"本月": "本月",
"近7天": "近7天",
"近30天": "近30天",
"近90天": "近90天",
"近180天": "近180天",
"全部": "全部",
"自定义": "自定义"
```

**Step 2: 在 `en.json` 中添加对应英文翻译**

```json
"分类统计": "Statistics",
"用户排行": "User Ranking",
"令牌排行": "Token Ranking",
"分组排行": "Group Ranking",
"模型排行": "Model Ranking",
"渠道排行": "Channel Ranking",
"排名": "Rank",
"名称": "Name",
"所属用户": "Owner",
"分组": "Group",
"消耗金额": "Cost",
"总Token": "Total Tokens",
"请求次数": "Requests",
"错误次数": "Errors",
"错误率": "Error Rate",
"平均耗时": "Avg. Latency",
"今日": "Today",
"本周": "This Week",
"本月": "This Month",
"近7天": "Last 7 Days",
"近30天": "Last 30 Days",
"近90天": "Last 90 Days",
"近180天": "Last 180 Days",
"全部": "All Time",
"自定义": "Custom"
```

**Step 3: 同步其他语言文件**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/web && bun run i18n:sync`
Expected: 其他语言文件（fr/ru/ja/vi）自动同步

**Step 4: Commit**

```bash
git add web/src/i18n/locales/
git commit -m "feat(i18n): 添加排行榜相关翻译 key

zh/en 手动添加，其他语言通过 i18n:sync 同步

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## Task 7: 集成验证

**Step 1: 后端完整编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api && go build ./...`
Expected: 编译通过

**Step 2: 前端完整构建**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/web && bun run build`
Expected: 构建成功

**Step 3: 前端 lint 检查**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/web && bun run i18n:lint`
Expected: 无缺失翻译 key

**Step 4: 手动验证清单**

- [ ] 启动后端服务，访问 `GET /api/log/ranking?scope=user&period=today&limit=50`，确认返回 JSON 数据
- [ ] 启动前端 dev server，访问 `/console/ranking`，确认页面加载
- [ ] 确认管理员可见 5 个 Tab，普通用户可见 3 个 Tab
- [ ] 确认时间筛选切换正常，自定义日期范围可用
- [ ] 确认 TopN 下拉切换正常
- [ ] 确认列头点击排序正常
- [ ] 确认前三名 Badge 样式正确
- [ ] 确认错误率 > 10% 红色显示
