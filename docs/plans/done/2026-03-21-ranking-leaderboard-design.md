# 分类统计排行榜 — 设计文档

## 概述

在控制台新增"分类统计"菜单，提供多维度消耗排行榜功能。参考 claude-code-hub 的排行榜页面设计思路，基于本项目 `logs` 表数据实现。

## 排行维度与权限

| Tab | 管理员 | 普通用户 | 聚合字段 |
|-----|--------|---------|---------|
| 用户排行 | 可见（全局数据） | 隐藏 | `user_id`, `username` |
| 令牌排行 | 可见（全局 + 所属用户列） | 可见（仅自己的令牌） | `token_id`, `token_name` |
| 分组排行 | 可见（全局数据） | 可见（仅自己的消耗） | `group`（令牌所属分组） |
| 模型排行 | 可见（全局数据） | 可见（仅自己的消耗） | `model_name` |
| 渠道排行 | 可见（全局数据） | 隐藏 | `channel_id`（JOIN channels 取名称） |

## 时间筛选

- 快捷选项：今日 / 本周 / 本月 / 近7天 / 近30天 / 近90天 / 近180天 / 全部
- 自定义日期范围：日历选择器，选择开始和结束日期
- 默认显示"今日"

## TopN 控制

- 默认 Top 50
- 下拉切换：50 / 100 / 200
- 后端 API `limit` 参数控制，最大 200

## 表格列定义

### 用户排行（管理员）

| 排名 | 用户名 | 消耗金额 ↓ | 总Token | 请求次数 | 错误次数 | 错误率 | 平均耗时 |

### 令牌排行 — 管理员视角

| 排名 | 令牌名 | 所属用户 | 分组 | 消耗金额 ↓ | 总Token | 请求次数 | 错误次数 | 错误率 | 平均耗时 |

### 令牌排行 — 用户视角

| 排名 | 令牌名 | 分组 | 消耗金额 ↓ | 总Token | 请求次数 | 错误次数 | 错误率 | 平均耗时 |

### 分组排行

| 排名 | 分组名 | 消耗金额 ↓ | 总Token | 请求次数 | 错误次数 | 错误率 | 平均耗时 |

### 模型排行

| 排名 | 模型名称 | 消耗金额 ↓ | 总Token | 请求次数 | 错误次数 | 错误率 | 平均耗时 |

### 渠道排行（管理员）

| 排名 | 渠道名称 | 消耗金额 ↓ | 总Token | 请求次数 | 错误次数 | 错误率 | 平均耗时 |

### 通用规则

- 默认按"消耗金额"降序排列
- 点击列头切换排序：降序 → 升序 → 恢复默认（前端排序，不重新请求）
- 前三名用金银铜色 Badge 样式高亮
- 错误率 > 10% 时红色字体标注
- 金额显示跟随项目现有 quota 换算逻辑
- 总Token = prompt_tokens + completion_tokens + cache_tokens + cache_creation_tokens

## 后端 API 设计

### 路由

```
GET /api/log/ranking          AdminAuth  — 管理员排行榜（全部5个维度）
GET /api/log/self/ranking     UserAuth   — 用户排行榜（令牌/分组/模型）
```

### 请求参数

| 参数 | 类型 | 必填 | 说明 |
|------|------|------|------|
| scope | string | 是 | `user` / `token` / `group` / `model` / `channel` |
| period | string | 是 | `today` / `week` / `month` / `last7` / `last30` / `last90` / `last180` / `all` / `custom` |
| start_date | string | period=custom 时必填 | `YYYY-MM-DD` |
| end_date | string | period=custom 时必填 | `YYYY-MM-DD` |
| limit | int | 否 | 默认 50，可选 50/100/200 |

### 响应结构

```json
{
  "success": true,
  "data": [
    {
      "rank": 1,
      "name": "名称",
      "user_name": "xxx",
      "group": "xxx",
      "quota": 125000,
      "prompt_tokens": 800000,
      "completion_tokens": 300000,
      "cache_tokens": 50000,
      "cache_creation_tokens": 50000,
      "total_tokens": 1200000,
      "request_count": 3421,
      "error_count": 52,
      "error_rate": 1.52,
      "avg_use_time": 3.2
    }
  ]
}
```

- `user_name` 和 `group` 仅令牌排行时返回
- `error_rate` 由后端计算：`error_count / request_count * 100`

### 核心 SQL 逻辑

以用户排行为例：

```sql
SELECT user_id, username AS name,
  SUM(CASE WHEN type = 2 THEN quota ELSE 0 END) AS quota,
  COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens,
  COALESCE(SUM(completion_tokens), 0) AS completion_tokens,
  {cacheExpr} AS cache_tokens,
  {cacheCreationExpr} AS cache_creation_tokens,
  COUNT(*) AS request_count,
  SUM(CASE WHEN type = 5 THEN 1 ELSE 0 END) AS error_count,
  AVG(use_time) AS avg_use_time
FROM logs
WHERE type IN (2, 5) AND created_at >= ? AND created_at <= ?
GROUP BY user_id, username
ORDER BY quota DESC
LIMIT ?
```

缓存 token 的 JSON 解析复用 `model/token_stats.go` 中 `buildTokenStatsSQL` 的跨数据库方案：
- PostgreSQL：`other::json->>'cache_tokens'`
- MySQL：`JSON_EXTRACT(other, '$.cache_tokens')`
- SQLite：`json_extract(other, '$.cache_tokens')`

`total_tokens` 在 Go 层计算：`prompt + completion + cache + cache_creation`。

### 数据库兼容性

- 所有 SQL 兼容 SQLite / MySQL / PostgreSQL
- 列引用使用 `commonGroupCol` 等变量处理保留字
- 布尔值使用 `commonTrueVal` / `commonFalseVal`

## Redis 缓存策略

- 模式：被动查询 + 缓存（用户访问时触发，非定时刷新）
- TTL：5 分钟
- 缓存键格式：`ranking:{scope}:{period}:{startDate}:{endDate}:{limit}`
- Redis 不可用时降级直接查数据库
- 不使用分布式锁

流程：
```
用户请求 → 查 Redis → 命中？直接返回 : 查DB → 写Redis(TTL 5min) → 返回
```

## 前端设计

### 文件结构

```
web/src/pages/Ranking/
├── index.jsx          # 主页面（Tab切换 + 时间筛选 + TopN选择）
└── RankingTable.jsx   # 通用排行表格组件（列头排序 + 排名样式）
```

### 页面布局

```
┌──────────────────────────────────────────────────────────┐
│ [用户排行] [令牌排行] [分组排行] [模型排行] [渠道排行]          │  Semi Tabs
├──────────────────────────────────────────────────────────┤
│ [今日][本周][本月][近7天][近30天][近90天][近180天][全部]        │  Semi RadioGroup
│ [自定义: 📅 开始日期 ~ 📅 结束日期]     [Top 50 ▾]          │  DatePicker + Select
├──────────────────────────────────────────────────────────┤
│  排名 │ 名称  │ 消耗金额↓ │ 总Token │ 请求次数 │ 错误率 │ 耗时 │  CardTable
│  🥇   │ xxx  │ ¥12.50   │ 1.2M   │ 3,421  │ 1.5% │ 3.2s │
│  🥈   │ xxx  │ ¥8.30    │ 890K   │ 2,100  │ 2.1% │ 2.8s │
│  🥉   │ xxx  │ ¥5.10    │ 650K   │ 1,800  │ 0.8% │ 4.1s │
└──────────────────────────────────────────────────────────┘
```

### 组件选型

- `Semi Tabs` — Tab 维度切换
- `Semi RadioGroup` — 时间快捷按钮
- `Semi DatePicker` — 自定义日期范围
- `Semi Select` — TopN 下拉选择
- `CardTable`（项目已有） — 表格，桌面端 Table + 移动端 Card
- `useTranslation()` — 所有文案走 i18n

### 交互细节

- Tab 切换时重新请求数据，时间筛选和 TopN 状态保持
- 选择"自定义"时展开 DateRangePicker，选好日期后自动请求
- 列头点击排序（前端排序，降序→升序→恢复默认）
- 前三名排名列用金银铜色 Badge 样式
- 错误率 > 10% 时红色字体
- 加载中显示 Skeleton 骨架屏
- 管理员/用户根据权限自动显示/隐藏对应 Tab

### 菜单注册

- `SiderBar.jsx` 新增"分类统计"菜单项（所有用户可见）
- `App.jsx` 新增路由 `/console/ranking`
- Tab 内部按权限控制可见维度

### i18n

所有文案使用 `t('中文key')` 模式，需新增的翻译 key 包括：
- 菜单名、Tab 名、列名、时间筛选选项、TopN 选项等
- 同步更新 `web/src/i18n/locales/` 下所有语言文件
