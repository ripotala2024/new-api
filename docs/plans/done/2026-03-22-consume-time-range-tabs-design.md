# 资源消耗卡片时间范围 Tabs 设计

## 概述

在 Dashboard「资源消耗」卡片标题旁添加 `今日 | 本月 | 全部` Tabs，切换时仅刷新该卡片的「统计额度」和「统计Tokens」两个指标及趋势图，不影响其他卡片和下方图表。

## 方案选择

采用方案 A：资源消耗卡片独立请求。改动范围小，职责清晰，不影响现有功能。

## UI 交互

- 在「资源消耗」section 标题右侧添加小型 Tabs 按钮组：`今日 | 本月 | 全部`
- 默认选中「今日」
- 切换时仅刷新资源消耗区域的两个数值和趋势图
- 切换过程中显示 loading 态

## 数据流

1. 新增状态 `consumeTimeRange`（`today` / `month` / `all`），默认 `today`
2. 时间范围计算：
   - `today`：当日 00:00:00 ~ 当前时间
   - `month`：本月 1 日 00:00:00 ~ 当前时间
   - `all`：不传时间参数或传足够大的范围
3. 切换 Tab 时独立调用：
   - `GET /api/data/[self/]?start_timestamp=X&end_timestamp=Y`
   - `GET /api/data/[self/]token-stats?start_timestamp=X&end_timestamp=Y`
4. 返回数据更新 `consumeQuota`、`tokenStats` 和趋势图
5. SearchModal 控制的全局时间范围不受影响

## 后端调整

`all` 模式需要放宽 `token-stats` 接口的1个月时间跨度限制（`controller/token_stats.go`），或在前端用合理范围替代。

## 涉及文件

| 文件 | 改动 |
|------|------|
| `web/src/hooks/dashboard/useDashboardData.js` | 新增 `consumeTimeRange` 状态、独立加载函数 |
| `web/src/hooks/dashboard/useDashboardStats.jsx` | 资源消耗 section 标题渲染 Tabs |
| `web/src/components/dashboard/StatsCards.jsx` | 支持 section 标题自定义元素 |
| `web/src/constants/dashboard.constants.js` | 新增时间范围常量 |
| `controller/token_stats.go` | 可能需要调整时间跨度限制 |
