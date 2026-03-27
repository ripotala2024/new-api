# 排行统计 UI 改进 Implementation Plan

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 修复排序功能、所有维度增加错误细分展开、新增前端本地过滤器（名称搜索、错误率阈值、最低消耗、最低请求次数）。

**Architecture:** 后端将错误细分 SQL 从仅 channel 扩展到所有 scope。前端修复 sorter 函数、修复 ExpandableTitle 事件冒泡、扩展错误细分到所有 TAB、新增 filteredData 层做本地过滤。

**Tech Stack:** Go/Gin/GORM, React 18, Semi Design UI, i18next

---

## Task 1: 后端 — 所有维度增加错误细分 SQL

**Files:**
- Modify: `model/ranking.go:75-106`（switch scope 区域）

**Step 1: 将 extraCols 从 channel-only 移到所有 scope 共用**

将 `buildRankingSQL` 函数中 switch scope 部分替换为：

```go
	// 错误细分列（所有维度通用）
	errorDetailCols := `,
		COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id <> ''
			AND sr.request_id IS NOT NULL
			THEN 1 ELSE 0 END), 0) AS retry_success_count,
		COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id <> ''
			AND sr.request_id IS NULL
			THEN 1 ELSE 0 END), 0) AS retry_failed_count,
		COALESCE(SUM(CASE WHEN l.type = 5 AND l.request_id = ''
			THEN 1 ELSE 0 END), 0) AS direct_error_count`

	var selectCols, groupBy string
	switch scope {
	case "user":
		selectCols = fmt.Sprintf("l.user_id AS id, l.username AS name, %s%s", commonAgg, errorDetailCols)
		groupBy = "l.user_id, l.username"
	case "token":
		selectCols = fmt.Sprintf("l.token_id AS id, l.token_name AS name, l.username AS user_name, l.%s AS %s, %s%s",
			logGroupCol, logGroupCol, commonAgg, errorDetailCols)
		groupBy = fmt.Sprintf("l.token_id, l.token_name, l.username, l.%s", logGroupCol)
	case "group":
		selectCols = fmt.Sprintf("l.%s AS name, %s%s", logGroupCol, commonAgg, errorDetailCols)
		groupBy = fmt.Sprintf("l.%s", logGroupCol)
	case "model":
		selectCols = fmt.Sprintf("l.model_name AS name, %s%s", commonAgg, errorDetailCols)
		groupBy = "l.model_name"
	case "channel":
		selectCols = fmt.Sprintf("l.channel_id AS id, %s%s", commonAgg, errorDetailCols)
		groupBy = "l.channel_id"
	default:
		return "", fmt.Errorf("invalid ranking scope: %s", scope)
	}
```

同时删除原来的 `var extraCols string` 声明。

**Step 2: 更新 RankingItem 结构体注释**

将 `model/ranking.go:26` 的注释从：
```go
	// 错误细分（仅渠道排行返回非零值）
```
改为：
```go
	// 错误细分（所有维度均返回）
```

**Step 3: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api-ranking-stats && go build ./model/`
Expected: 编译通过

**Step 4: Commit**

```bash
git add model/ranking.go
git commit -m "feat(ranking): 所有维度增加错误细分 SQL

将 retry_success_count/retry_failed_count/direct_error_count
从仅 channel scope 扩展到所有 scope"
```

---

## Task 2: 前端 — 修复列排序 + 修复 ExpandableTitle 事件冒泡

**Files:**
- Modify: `web/src/pages/Ranking/index.jsx`

**Step 1: 修复 ExpandableTitle 组件，不阻止排序事件冒泡**

将 `ExpandableTitle` 组件（第 82-90 行）替换为：

```jsx
// 可折叠列标题渲染（展开按钮独立，不阻止排序事件冒泡）
const ExpandableTitle = ({ title, expanded, onToggle }) => (
  <span style={{ whiteSpace: 'nowrap' }}>
    {title}{' '}
    <span
      role="button"
      tabIndex={0}
      style={{ cursor: 'pointer', userSelect: 'none', fontSize: '0.8em' }}
      onClick={(e) => { e.stopPropagation(); onToggle(); }}
      onKeyDown={(e) => { if (e.key === 'Enter') { e.stopPropagation(); onToggle(); } }}
    >
      {expanded ? '▲' : '▼'}
    </span>
  </span>
);
```

**Step 2: 将所有 `sorter: true` 替换为实际排序函数**

在 columns useMemo 中，逐一替换：

消耗金额列（约第 157 行）：
```jsx
sorter: (a, b) => (a.quota ?? 0) - (b.quota ?? 0),
```

总Token列（约第 172 行）：
```jsx
sorter: (a, b) => (a.total_tokens ?? 0) - (b.total_tokens ?? 0),
```

输入Token列（约第 182 行）：
```jsx
sorter: (a, b) => (a.prompt_tokens ?? 0) - (b.prompt_tokens ?? 0),
```

输出Token列（约第 188 行）：
```jsx
sorter: (a, b) => (a.completion_tokens ?? 0) - (b.completion_tokens ?? 0),
```

缓存读取列（约第 194 行）：
```jsx
sorter: (a, b) => (a.cache_tokens ?? 0) - (b.cache_tokens ?? 0),
```

缓存创建列（约第 200 行）：
```jsx
sorter: (a, b) => (a.cache_creation_tokens ?? 0) - (b.cache_creation_tokens ?? 0),
```

请求次数列（约第 210 行）：
```jsx
sorter: (a, b) => (a.request_count ?? 0) - (b.request_count ?? 0),
```

错误次数列（所有出现处）：
```jsx
sorter: (a, b) => (a.error_count ?? 0) - (b.error_count ?? 0),
```

重试成功列：
```jsx
sorter: (a, b) => (a.retry_success_count ?? 0) - (b.retry_success_count ?? 0),
```

重试失败列：
```jsx
sorter: (a, b) => (a.retry_failed_count ?? 0) - (b.retry_failed_count ?? 0),
```

直接错误列：
```jsx
sorter: (a, b) => (a.direct_error_count ?? 0) - (b.direct_error_count ?? 0),
```

错误率列：
```jsx
sorter: (a, b) => (a.error_rate ?? 0) - (b.error_rate ?? 0),
```

平均耗时列：
```jsx
sorter: (a, b) => (a.avg_use_time ?? 0) - (b.avg_use_time ?? 0),
```

**Step 3: Commit**

```bash
git add web/src/pages/Ranking/index.jsx
git commit -m "fix(ranking-ui): 修复列排序 + ExpandableTitle 事件冒泡

- sorter: true 改为实际排序函数
- ExpandableTitle 展开按钮独立，不阻止列头排序"
```

---

## Task 3: 前端 — 所有 TAB 错误细分展开

**Files:**
- Modify: `web/src/pages/Ranking/index.jsx`

**Step 1: 移除 scope === 'channel' 限制**

将错误次数列区域（约第 214-258 行）从：

```jsx
    // 错误次数（渠道维度可折叠展开细分）
    if (scope === 'channel') {
      baseColumns.push({
        title: (
          <ExpandableTitle ... />
        ),
        ...
      });

      if (showErrorDetail) {
        baseColumns.push( ... );
      }
    } else {
      baseColumns.push({
        title: t('错误次数'),
        ...
      });
    }
```

替换为（移除 if/else，所有 scope 统一）：

```jsx
    // 错误次数（所有维度可折叠展开细分）
    baseColumns.push({
      title: (
        <ExpandableTitle
          title={t('错误次数')}
          expanded={showErrorDetail}
          onToggle={() => setShowErrorDetail((v) => !v)}
        />
      ),
      dataIndex: 'error_count',
      sorter: (a, b) => (a.error_count ?? 0) - (b.error_count ?? 0),
      render: (val) => renderNumber(val),
    });

    if (showErrorDetail) {
      baseColumns.push(
        {
          title: t('重试成功'),
          dataIndex: 'retry_success_count',
          sorter: (a, b) => (a.retry_success_count ?? 0) - (b.retry_success_count ?? 0),
          render: (val) => renderNumber(val),
        },
        {
          title: t('重试失败'),
          dataIndex: 'retry_failed_count',
          sorter: (a, b) => (a.retry_failed_count ?? 0) - (b.retry_failed_count ?? 0),
          render: (val) => renderErrorNumber(val),
        },
        {
          title: t('直接错误'),
          dataIndex: 'direct_error_count',
          sorter: (a, b) => (a.direct_error_count ?? 0) - (b.direct_error_count ?? 0),
          render: (val) => renderErrorNumber(val),
        },
      );
    }
```

**Step 2: Commit**

```bash
git add web/src/pages/Ranking/index.jsx
git commit -m "feat(ranking-ui): 所有 TAB 错误次数列支持展开细分

移除 scope === 'channel' 限制，所有维度统一展开"
```

---

## Task 4: 前端 — 新增本地过滤器

**Files:**
- Modify: `web/src/pages/Ranking/index.jsx`

**Step 1: 添加 import 和过滤器常量**

在 import 区域添加 `Input` 和 `InputNumber`：

```jsx
import {
  Tabs,
  TabPane,
  RadioGroup,
  Radio,
  DatePicker,
  Select,
  Tag,
  Typography,
  Input,
  InputNumber,
} from '@douyinfe/semi-ui';
```

在 `LIMIT_OPTIONS` 之后添加错误率阈值选项：

```jsx
const ERROR_RATE_OPTIONS = [
  { value: 0, label: '不限' },
  { value: 5, label: '> 5%' },
  { value: 10, label: '> 10%' },
  { value: 20, label: '> 20%' },
  { value: 50, label: '> 50%' },
];
```

**Step 2: 添加过滤器 state**

在 `const [showErrorDetail, setShowErrorDetail] = useState(false);` 之后添加：

```jsx
const [nameFilter, setNameFilter] = useState('');
const [errorRateMin, setErrorRateMin] = useState(0);
const [quotaMin, setQuotaMin] = useState(null);
const [requestCountMin, setRequestCountMin] = useState(null);
```

**Step 3: 添加 filteredData useMemo**

在 columns useMemo 之后、fetchData 之前添加：

```jsx
  // 前端本地过滤
  const filteredData = useMemo(() => {
    return data.filter((item) => {
      if (nameFilter && !(item.name || '').toLowerCase().includes(nameFilter.toLowerCase())) {
        return false;
      }
      if (errorRateMin > 0 && (item.error_rate ?? 0) <= errorRateMin) {
        return false;
      }
      if (quotaMin != null && (item.quota ?? 0) < quotaMin) {
        return false;
      }
      if (requestCountMin != null && (item.request_count ?? 0) < requestCountMin) {
        return false;
      }
      return true;
    });
  }, [data, nameFilter, errorRateMin, quotaMin, requestCountMin]);
```

**Step 4: 切换 TAB 时重置过滤器**

在现有的 `setScope` 调用处（Tabs onChange），改为同时重置过滤器。找到 Tabs 的 onChange（约第 316 行）：

```jsx
onChange={(key) => {
  setScope(key);
  setNameFilter('');
  setErrorRateMin(0);
  setQuotaMin(null);
  setRequestCountMin(null);
}}
```

**Step 5: 添加过滤器 UI**

在时间选择器 `</div>` 之后、`<CardTable` 之前添加：

```jsx
      <div style={{ display: 'flex', gap: 12, flexWrap: 'wrap', alignItems: 'center', marginBottom: 12 }}>
        <Input
          prefix={t('搜索名称')}
          value={nameFilter}
          onChange={setNameFilter}
          showClear
          style={{ width: 200 }}
        />
        <Select
          prefix={t('错误率')}
          value={errorRateMin}
          onChange={setErrorRateMin}
          style={{ width: 140 }}
          optionList={ERROR_RATE_OPTIONS.map((opt) => ({
            ...opt,
            label: opt.value === 0 ? t('不限') : opt.label,
          }))}
        />
        <InputNumber
          prefix={t('最低消耗')}
          value={quotaMin}
          onChange={setQuotaMin}
          min={0}
          style={{ width: 160 }}
          hideButtons
        />
        <InputNumber
          prefix={t('最低请求')}
          value={requestCountMin}
          onChange={setRequestCountMin}
          min={0}
          style={{ width: 160 }}
          hideButtons
        />
      </div>
```

**Step 6: 将 CardTable 的 dataSource 从 data 改为 filteredData**

```jsx
      <CardTable
        key={scope}
        columns={columns}
        dataSource={filteredData}
        loading={loading}
        rowKey={(record, index) => `${scope}-${index}`}
        hidePagination
      />
```

**Step 7: Commit**

```bash
git add web/src/pages/Ranking/index.jsx
git commit -m "feat(ranking-ui): 新增前端本地过滤器

- 名称搜索（模糊匹配）
- 错误率阈值（>5%/>10%/>20%/>50%）
- 最低消耗金额
- 最低请求次数
- 切换 TAB 自动重置过滤器"
```

---

## Task 5: i18n 翻译 + 验证

**Files:**
- Modify: `web/src/i18n/locales/en.json`
- Modify: `web/src/i18n/locales/zh-CN.json`

**Step 1: 在 en.json 排行相关区域添加新 key**

在 `"直接错误": "Direct Error"` 之后添加：

```json
    "搜索名称": "Search Name",
    "最低消耗": "Min Cost",
    "最低请求": "Min Requests",
    "不限": "All",
```

**Step 2: 在 zh-CN.json 排行相关区域添加新 key**

在 `"直接错误": "直接错误"` 之后添加：

```json
    "搜索名称": "搜索名称",
    "最低消耗": "最低消耗",
    "最低请求": "最低请求",
    "不限": "不限",
```

**Step 3: 验证编译**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api-ranking-stats && go build ./model/ ./controller/`
Expected: 编译通过

**Step 4: Commit**

```bash
git add web/src/i18n/locales/en.json web/src/i18n/locales/zh-CN.json
git commit -m "feat(i18n): 排行过滤器翻译 key

搜索名称/最低消耗/最低请求/不限"
```

---

## Task 6: 手动验证清单

- [ ] 启动后端服务，访问 `GET /api/log/ranking?scope=user&period=today&limit=50`，确认返回包含 `retry_success_count`、`retry_failed_count`、`direct_error_count` 字段
- [ ] 确认 `error_count = retry_failed_count + direct_error_count`（所有维度）
- [ ] 启动前端 dev server，访问 `/console/ranking`
- [ ] 点击"消耗金额"列头，确认排序正常（升序/降序切换）
- [ ] 点击"总Token"列头排序区域，确认排序正常
- [ ] 点击"总Token"列头的 ▼ 箭头，确认展开细分列（不触发排序）
- [ ] 切换到"用户排行" TAB，点击"错误次数"列的 ▼ 箭头，确认展开重试成功/重试失败/直接错误
- [ ] 在名称搜索框输入关键词，确认实时过滤
- [ ] 选择错误率 >10%，确认只显示错误率超过 10% 的记录
- [ ] 输入最低消耗金额，确认过滤生效
- [ ] 切换 TAB，确认过滤器自动重置
