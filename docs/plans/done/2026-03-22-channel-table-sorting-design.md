# 渠道管理表格列排序设计

## 需求

在渠道管理页面的表头列增加排序功能，点击列头显示上下箭头触发排序，与分类统计页面体验一致。

## 方案

纯前端当前页排序，利用 Semi-UI Table 内置 `sorter` 属性。仅修改 `web/src/components/table/channels/ChannelsColumnDefs.jsx`。

## 各列排序策略

| 列 | dataIndex | sorter | 说明 |
|---|---|---|---|
| ID | `id` | `(a, b) => a.id - b.id` | 数值比较 |
| 名称 | `name` | `(a, b) => a.name.localeCompare(b.name, 'zh-CN')` | 中文 locale |
| 分组 | `group` | `(a, b) => (a.group\|\|'').localeCompare(b.group\|\|'', 'zh-CN')` | 字符串，处理空值 |
| 类型 | `type` | `(a, b) => a.type - b.type` | 类型数值 |
| 状态 | `status` | `(a, b) => a.status - b.status` | 状态码 |
| 响应时间 | `response_time` | `(a, b) => a.response_time - b.response_time` | 毫秒数值 |
| 已用/剩余 | `expired_time` | `(a, b) => a.used_quota - b.used_quota` | 按已用额度 |
| 优先级 | `priority` | `(a, b) => a.priority - b.priority` | 数值 |
| 权重 | `weight` | `(a, b) => a.weight - b.weight` | 数值 |
| 操作 | - | 无 | 不排序 |

## 注意事项

- 不设置 `defaultSortOrder`，保持后端默认排序
- 不影响现有 `id_sort` 切换功能
- 标签聚合行由 Semi-UI 树形表格排序自动处理

## 改动范围

仅 `web/src/components/table/channels/ChannelsColumnDefs.jsx`，在各列定义中添加 `sorter` 属性。
