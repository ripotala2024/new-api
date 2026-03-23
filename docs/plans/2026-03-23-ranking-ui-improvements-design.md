# 排行统计页面 UI 改进设计

## 目标

修复排序功能、扩展错误细分到所有维度、新增前端本地过滤器。

---

## 问题 1：修复列排序

**现状：** 所有可排序列点击无效。`sorter: true` 在 Semi Design Table 中仅显示排序图标，不自动排序数据。

**方案：**
- 将所有 `sorter: true` 改为实际排序函数 `sorter: (a, b) => (a.field ?? 0) - (b.field ?? 0)`
- 保留 `defaultSortOrder: 'descend'` 在消耗金额列
- 修复 `ExpandableTitle` 组件的 `e.stopPropagation()` — 展开/收回按钮使用独立可点击区域（如小图标），不阻止列头排序事件冒泡

**影响文件：** `web/src/pages/Ranking/index.jsx`

---

## 问题 2：所有维度错误细分展开

**现状：** 错误细分（重试成功/重试失败/直接错误）仅在渠道 TAB 展开，后端也仅在 channel scope 计算这三个字段。

**方案：**

### 后端
- `model/ranking.go` 的 `buildRankingSQL` 中，将 `extraCols`（retry_success_count / retry_failed_count / direct_error_count）从仅 channel scope 扩展到所有 scope（user/token/group/model/channel）
- 每个 scope 的 GROUP BY 维度不同，但 CTE + LEFT JOIN 逻辑相同，只需将 extraCols 移到 commonAgg 中

### 前端
- 移除 `if (scope === 'channel')` 的限制
- 所有 TAB 的错误次数列都显示 ExpandableTitle，展开后显示重试成功/重试失败/直接错误

**影响文件：** `model/ranking.go`, `web/src/pages/Ranking/index.jsx`

---

## 问题 3：前端本地过滤器

**现状：** 仅有时间范围和 Top N 两个筛选条件。

**方案：** 纯前端过滤，不改后端 API。

### 过滤器
| 过滤器 | 类型 | 说明 |
|--------|------|------|
| 名称搜索 | Input | 模糊匹配 name 字段，实时过滤 |
| 错误率阈值 | Select | 选项：不限 / >5% / >10% / >20% / >50% |
| 最低消耗金额 | InputNumber | 只显示 quota >= N 的记录 |
| 最低请求次数 | InputNumber | 只显示 request_count >= N 的记录 |

### 实现
- 新增 4 个 state：`nameFilter`, `errorRateMin`, `quotaMin`, `requestCountMin`
- 新增 `filteredData = useMemo(...)` 在 data 和 CardTable 之间做过滤
- UI：在时间选择器行下方新增一行，使用 flex 布局排列 4 个过滤器
- 切换 TAB 时重置过滤器状态

### i18n
新增翻译 key：搜索名称、错误率阈值、最低消耗、最低请求次数、不限

**影响文件：** `web/src/pages/Ranking/index.jsx`, `web/src/i18n/locales/en.json`, `web/src/i18n/locales/zh-CN.json`

---

## 技术要点

- Semi Design Table 的 `sorter` 必须是函数才能实现前端纯排序
- `ExpandableTitle` 的展开按钮不能阻止排序事件冒泡
- 错误细分 SQL 的 CTE + LEFT JOIN 逻辑对所有维度通用，只是 GROUP BY 列不同
- 前端过滤在 200 行数据量下性能无忧
