# 资源消耗卡片时间范围 Tabs 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 在 Dashboard「资源消耗」卡片标题旁添加「今日 | 本月 | 全部」Tabs，切换时独立刷新该卡片的统计额度和统计Tokens。

**Architecture:** 在 `useDashboardData` 中新增独立的时间范围状态和加载函数，与现有 SearchModal 控制的全局时间范围互不干扰。资源消耗卡片的 section title 中嵌入 Tabs 组件，StatsCards 支持渲染自定义标题元素。后端放宽普通用户 token-stats 的1个月时间限制以支持「全部」模式。

**Tech Stack:** React, Semi Design UI, Go/Gin

---

### Task 1: 新增时间范围常量

**Files:**
- Modify: `web/src/constants/dashboard.constants.js:39-57`

**Step 1: 添加 CONSUME_TIME_RANGE 常量**

在 `DEFAULT_TIME_RANGE` 之后添加：

```javascript
// ========== 资源消耗时间范围 ==========
export const CONSUME_TIME_RANGE = {
  TODAY: 'today',
  MONTH: 'month',
  ALL: 'all',
};

export const CONSUME_TIME_RANGE_OPTIONS = [
  { label: '今日', value: 'today' },
  { label: '本月', value: 'month' },
  { label: '全部', value: 'all' },
];
```

**Step 2: Commit**

```bash
git add web/src/constants/dashboard.constants.js
git commit -m "feat(dashboard): add consume time range constants"
```

---

### Task 2: 后端放宽 token-stats 时间限制

**Files:**
- Modify: `controller/token_stats.go:78-84`
- Modify: `controller/usedata.go:35-41`

**Step 1: 修改 GetUserTokenStats 时间限制**

将 `controller/token_stats.go` 第78-84行的硬性1个月限制改为：当 `start_timestamp` 为 0 时（表示「全部」），跳过时间跨度校验。

```go
	// 当 start_timestamp > 0 时才校验时间跨度
	if startTimestamp > 0 && endTimestamp-startTimestamp > 2592000 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "时间跨度不能超过 1 个月",
		})
		return
	}
```

**Step 2: 修改 GetUserQuotaDates 时间限制**

将 `controller/usedata.go` 第35行同样修改：

```go
	if startTimestamp > 0 && endTimestamp-startTimestamp > 2592000 {
```

**Step 3: Commit**

```bash
git add controller/token_stats.go controller/usedata.go
git commit -m "feat(api): allow unlimited time range when start_timestamp is 0"
```

---

### Task 3: useDashboardData 新增独立加载逻辑

**Files:**
- Modify: `web/src/hooks/dashboard/useDashboardData.js`

**Step 1: 新增 import**

在文件顶部 import 区域添加：

```javascript
import { CONSUME_TIME_RANGE } from '../../constants/dashboard.constants';
```

**Step 2: 新增状态（在 `// ========== 图表状态 ==========` 之前）**

```javascript
  // ========== 资源消耗独立时间范围 ==========
  const [consumeTimeRange, setConsumeTimeRange] = useState(CONSUME_TIME_RANGE.TODAY);
  const [consumeRangeLoading, setConsumeRangeLoading] = useState(false);
```

**Step 3: 新增时间范围计算辅助函数（在 `// ========== API 调用函数 ==========` 之前）**

```javascript
  // ========== 资源消耗时间范围计算 ==========
  const getConsumeTimeRangeTimestamps = useCallback((range) => {
    const now = Math.floor(Date.now() / 1000);
    switch (range) {
      case CONSUME_TIME_RANGE.TODAY: {
        const todayStart = new Date();
        todayStart.setHours(0, 0, 0, 0);
        return { start: Math.floor(todayStart.getTime() / 1000), end: now };
      }
      case CONSUME_TIME_RANGE.MONTH: {
        const monthStart = new Date();
        monthStart.setDate(1);
        monthStart.setHours(0, 0, 0, 0);
        return { start: Math.floor(monthStart.getTime() / 1000), end: now };
      }
      case CONSUME_TIME_RANGE.ALL:
        return { start: 0, end: now };
      default:
        return { start: 0, end: now };
    }
  }, []);
```

**Step 4: 新增独立加载函数（在 `loadTokenStats` 之后）**

```javascript
  const loadConsumeByRange = useCallback(async (range) => {
    setConsumeRangeLoading(true);
    try {
      const { start: startTs, end: endTs } = getConsumeTimeRangeTimestamps(range);
      const { username } = inputs;

      // 加载额度数据
      const quotaUrl = isAdminUser
        ? `/api/data/?username=${username}&start_timestamp=${startTs}&end_timestamp=${endTs}&default_time=hour`
        : `/api/data/self/?start_timestamp=${startTs}&end_timestamp=${endTs}&default_time=hour`;

      const quotaRes = await API.get(quotaUrl);
      if (quotaRes.data.success) {
        const data = quotaRes.data.data || [];
        let totalQuota = 0;
        let totalTokens = 0;
        data.forEach((item) => {
          totalQuota += item.quota;
          totalTokens += item.count;
        });
        setConsumeQuota(totalQuota);
        setConsumeTokens(totalTokens);
      }

      // 加载 token 统计
      const tokenUrl = isAdminUser
        ? `/api/data/token-stats?username=${username}&start_timestamp=${startTs}&end_timestamp=${endTs}`
        : `/api/data/self/token-stats?start_timestamp=${startTs}&end_timestamp=${endTs}`;

      const tokenRes = await API.get(tokenUrl);
      if (tokenRes.data.success) {
        setTokenStats(tokenRes.data.data);
      }
    } catch (err) {
      console.error('loadConsumeByRange error:', err);
    } finally {
      setConsumeRangeLoading(false);
    }
  }, [inputs.username, isAdminUser, getConsumeTimeRangeTimestamps]);

  const handleConsumeTimeRangeChange = useCallback((range) => {
    setConsumeTimeRange(range);
    loadConsumeByRange(range);
  }, [loadConsumeByRange]);
```

**Step 5: 在 return 对象中导出新状态和函数**

在 return 对象的 `// 函数` 部分之前添加：

```javascript
    // 资源消耗时间范围
    consumeTimeRange,
    consumeRangeLoading,
    handleConsumeTimeRangeChange,
```

**Step 6: Commit**

```bash
git add web/src/hooks/dashboard/useDashboardData.js
git commit -m "feat(dashboard): add independent consume time range loading logic"
```

---

### Task 4: useDashboardStats 标题中嵌入 Tabs

**Files:**
- Modify: `web/src/hooks/dashboard/useDashboardStats.jsx`

**Step 1: 更新函数签名**

将 `useDashboardStats` 的参数列表改为接收额外参数：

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
  consumeTimeRange,
  consumeRangeLoading,
  onConsumeTimeRangeChange,
) => {
```

**Step 2: 新增 import**

在文件顶部添加：

```javascript
import { RadioGroup, Radio } from '@douyinfe/semi-ui';
import { CONSUME_TIME_RANGE_OPTIONS } from '../../constants/dashboard.constants';
```

**Step 3: 创建资源消耗标题（含 Tabs）**

在 `const groupedStatsData = useMemo(` 之前添加：

```javascript
  const consumeTitle = useMemo(() => (
    <div className="flex items-center justify-between w-full">
      {createSectionTitle(Zap, t('资源消耗'))}
      <RadioGroup
        type="button"
        buttonSize="small"
        value={consumeTimeRange}
        onChange={(e) => onConsumeTimeRangeChange(e.target.value)}
        style={{ marginLeft: 'auto' }}
      >
        {CONSUME_TIME_RANGE_OPTIONS.map((opt) => (
          <Radio key={opt.value} value={opt.value}>
            {t(opt.label)}
          </Radio>
        ))}
      </RadioGroup>
    </div>
  ), [consumeTimeRange, onConsumeTimeRangeChange, t]);
```

**Step 4: 替换资源消耗 section 的 title**

将第94行的：
```javascript
        title: createSectionTitle(Zap, t('资源消耗')),
```
替换为：
```javascript
        title: consumeTitle,
```

**Step 5: 添加 loading 标记到资源消耗 group**

在资源消耗 section 中添加 `loading` 属性：

```javascript
      {
        title: consumeTitle,
        color: 'bg-yellow-50',
        loading: consumeRangeLoading,
        items: [
```

**Step 6: 更新 useMemo 依赖数组**

在依赖数组中添加 `consumeTimeRange`, `consumeRangeLoading`, `onConsumeTimeRangeChange`：

```javascript
    [
      userState?.user?.quota,
      userState?.user?.used_quota,
      userState?.user?.request_count,
      times,
      consumeQuota,
      consumeTokens,
      tokenStats,
      trendData,
      performanceMetrics,
      navigate,
      t,
      consumeTitle,
    ],
```

**Step 7: Commit**

```bash
git add web/src/hooks/dashboard/useDashboardStats.jsx
git commit -m "feat(dashboard): embed time range tabs in consume section title"
```

---

### Task 5: StatsCards 支持 group 级别 loading

**Files:**
- Modify: `web/src/components/dashboard/StatsCards.jsx`

**Step 1: 修改 loading 逻辑**

在 StatsCards 组件中，每个 group 的 items 渲染部分，将 `loading` 替换为 `group.loading !== undefined ? group.loading : loading`。

将第64行的：
```javascript
                        <Skeleton
                          loading={loading}
```
替换为：
```javascript
                        <Skeleton
                          loading={group.loading !== undefined ? group.loading : loading}
```

同样将第115行的趋势图 loading 判断：
```javascript
                    (loading ||
```
替换为：
```javascript
                    ((group.loading !== undefined ? group.loading : loading) ||
```

**Step 2: Commit**

```bash
git add web/src/components/dashboard/StatsCards.jsx
git commit -m "feat(dashboard): support group-level loading in StatsCards"
```

---

### Task 6: Dashboard index 传递新参数

**Files:**
- Modify: `web/src/components/dashboard/index.jsx:77-87`

**Step 1: 更新 useDashboardStats 调用**

将第77-87行替换为：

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
    dashboardData.consumeTimeRange,
    dashboardData.consumeRangeLoading,
    dashboardData.handleConsumeTimeRangeChange,
  );
```

**Step 2: 在 initChart 中触发初始加载**

在 `initChart` 函数末尾（第99行 `]);` 之后）添加：

```javascript
    // 初始加载资源消耗（今日）
    await dashboardData.loadConsumeByRange(dashboardData.consumeTimeRange);
```

注意：需要在 `useDashboardData` 的 return 中也导出 `loadConsumeByRange`。

**Step 3: Commit**

```bash
git add web/src/components/dashboard/index.jsx
git commit -m "feat(dashboard): wire consume time range tabs to dashboard"
```

---

### Task 7: 验证与测试

**Step 1: 构建前端**

```bash
cd web && bun run build
```

确认无编译错误。

**Step 2: 构建后端**

```bash
go build ./...
```

确认无编译错误。

**Step 3: 手动验证**

启动开发环境，验证：
1. Dashboard 资源消耗卡片标题旁显示「今日 | 本月 | 全部」Tabs
2. 默认选中「今日」，显示当日消耗数据
3. 切换到「本月」，数据刷新为本月消耗
4. 切换到「全部」，数据刷新为全部消耗
5. 切换过程中显示 loading 态
6. 其他卡片和下方图表不受影响
7. SearchModal 的时间范围筛选仍正常工作

**Step 4: Final commit**

```bash
git add -A
git commit -m "feat(dashboard): complete consume time range tabs feature"
```
