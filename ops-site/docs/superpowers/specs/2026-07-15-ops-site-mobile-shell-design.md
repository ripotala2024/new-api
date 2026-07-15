# ops-site 移动端适配（外壳 + 公共样式）设计

> 日期：2026-07-15
> 状态：已获用户批准（brainstorm 对话确认）
> 范围声明：**PC 端（≥769px）零改动**；本次只做公共外壳 + 公共样式的移动端适配，17 个功能页 HTML 不动；页内内嵌样式残留问题列为后续按页迭代。

## 背景与目标

ops-site 前端为 vanilla 内嵌 UI（零构建链）：外壳（侧栏/顶栏/弹窗/toast）由 `internal/shell/server/static/shell-nav.js` 动态注入，全站公共样式集中在 `internal/shell/server/static/shell.css`。所有页面已有 viewport meta，但 `shell.css` 无任何 `@media` 规则——侧栏固定 240px、`.ops-main` 硬 `margin-left`，导致手机上内容被挤压、导航不可用。

**使用场景定位（用户确认）**：移动端以应急查看为主——看仪表盘、告警、渠道状态，偶尔点启停/重试；重录入操作仍回 PC。优化目标是「看得清 + 关键操作按得到」，不追求 App 级体验。

## 方案选型（已确认）

纯 CSS 媒体查询 + 少量 JS（方案 A）：

- 全部移动端样式收在 `shell.css` 末尾一段 `@media (max-width: 768px) { ... }` 内。
- `shell-nav.js` 新增约 30 行抽屉开关逻辑，用同一个 `matchMedia("(max-width: 768px)")` 判断；不往 body 打全局 class，不引入新的全局状态源。
- ≥769px 走现有代码路径，媒体查询天然保证 PC 分支零字节变化。

否决的备选：JS 断点检测 + body class（样式生效依赖 JS 时序，有闪跳风险，应急查看场景用不上其能力）；独立 mobile.css 按 UA 条件加载（UA 判断不可靠，且要动 Go 外壳横切代码）。

**改动面**：仅 `shell.css` + `shell-nav.js` 两个文件。功能页 HTML 一律不动，它们引用的公共 class（`ops-card` / `ops-filter-bar` / `ops-stats-grid` / table 等）随公共样式收紧自动受益。

## 断点

单断点 `768px`。`max-width: 768px` 为移动态，其余一律现状。

## 抽屉导航（外壳核心改动）

窄屏行为：

1. **侧栏默认藏起**：`.ops-sidebar` 平移出屏（`transform: translateX(-100%)`，0.2s 过渡）；`.ops-main` / `.ops-topbar` 的 `margin-left` / `left` 归零，内容占满全宽。
2. **汉堡按钮**：`shell-nav.js` 构建 topbar 时始终渲染 `☰` 按钮，CSS 控制显隐（桌面 `display:none`，窄屏显示）。点击给 `.ops-sidebar` 加 `.open` 滑入，同时显示半透明遮罩（遮罩 z-index 低于 sidebar）。
3. **关闭途径**：点遮罩关闭；点任一导航链接跳转天然关闭；再点汉堡关闭。与铁律 11 不冲突——该条只约束确认弹窗，抽屉导航是导航组件，遮罩点击关闭是标准交互。
4. **背景滚动锁**：抽屉遮罩使用 `.ops-drawer-overlay` class，复用 `shell-nav.js` 现有 `initScrollLock` 机制（已监听该选择器），零新机制。
5. **顶栏收紧**：padding 减小；时钟 `#ops-clock` 窄屏隐藏；关联系统 TAB 条保持现有横向滚动；标题过长省略号截断。

## 内容组件收紧规则

### 表格 → 横向滚动

- `.ops-card` 与 `.ops-tab-panel`（表格的两种容器）窄屏加 `overflow-x: auto` + `-webkit-overflow-scrolling: touch`。
- table 加 `min-width: max-content`，由内容自然撑宽，溢出部分左右滑。不给 17 个页面的 table 包新容器——现有 DOM 中表格全部直接位于这两种容器内。
- 单元格 padding 收紧（12px→8px），行高保持；表头 `white-space: nowrap` 维持现状。

### 筛选栏

- `.ops-filter-bar` 窄屏：padding 收小、gap 收到 8px。
- `.ops-search` 从固定 220px 改 `flex: 1 1 140px` 弹性收缩。
- `.ops-win-bar` 取消 `margin-left: auto`，自然折行。
- 目标：筛选栏从占半屏压到 2-3 行。

### 统计卡

- `.ops-stats-grid` 窄屏固定两列 `repeat(2, 1fr)`（现有 auto-fit minmax(150px) 在 375px 屏会退成单列长条，一屏仅见约 3 张卡；两列一屏可见 6-8 张）。
- 卡片 padding 与数值字号略收（`.ops-stat-value` 24px→20px）。

## 弹窗 / toast / 登录页 / 触控目标

- **弹窗（modal + confirm）**：窄屏给 overlay 加 `padding: 0 16px`；弹窗 `max-height: 85vh` + 内部 `overflow-y: auto`，footer 保持底部可见。**交互行为不变**：确认弹窗遮罩/ESC 仍不关闭（铁律 11），表单模态仍只能显式关闭（铁律 12）——本次纯尺寸适配。
- **toast**：窄屏由 `top:76px; right:24px` 改为 `left:16px; right:16px` 拉通，避免长错误信息被右缘截断。
- **登录页**：`.ops-login-card` 宽度改 `min(340px, calc(100vw - 32px))`。
- **触控目标**：窄屏 `button/.ops-btn` `min-height: 40px`；`.ops-btn-sm` 保持紧凑但 ≥32px；导航链接现有 padding 已达标不动。

## 验证

1. `python ops-site/ops-dev.py up ops` 起本地。
2. DevTools 切 375px（iPhone SE）/ 390px / 768px 三档，逐功能页检查：抽屉开合、表格横滑、筛选栏行数、弹窗滚动、toast 定位。
3. 切回 ≥769px 与 main 分支渲染逐页比对，**PC 零变化为硬验收标准**。

## 风险与后续

- 改动全部收在媒体查询与 `matchMedia` 分支内，PC 端理论零影响。
- 最大残留风险：个别页面页内内嵌样式写死宽度（如 logaggr 1173 行大页的自定义图表区），窄屏仍可能局部溢出。此类问题记录后按页后续迭代，不阻塞本次。
- 后续可选迭代方向（本次明确不做）：高频页（渠道管理等）行转卡片、页内图表宽度自适应、底部快捷操作栏。
