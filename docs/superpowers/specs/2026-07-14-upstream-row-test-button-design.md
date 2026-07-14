# 上游站点列表行内测试按钮 — 设计文档

日期：2026-07-14
范围：ops-site 数据源 · 上游站点列表页

## 背景

「上游站点」列表页（`ops-site/internal/feature/datasource/ui/upstream.html`）当前每行操作列只有「编辑」「删除」两个按钮。测试连接能力只存在于编辑 modal 内部（`testConn()` + `/test-connection` 端点）。用户希望在列表里对每一行上游站点直接一键测试，无需先打开编辑弹窗。

## 目标

列表每行操作列增加「测试」按钮，点击后用该站点已保存的凭据实时查询余额，结果就地浮现在同行 Base URL 单元格下方，几秒后自动淡出。

## 非目标

- 不改动余额监控页（本列表无余额列，实时结果不写库、不落历史）。
- 不新增后端端点、不改后端逻辑。
- 不做批量「测试全部」（YAGNI，未提出）。

## 后端

无需改动。

现有端点 `POST /f/datasource/api/upstream/test-connection`（`upstream_handler.go` `TestConn`）在请求只带 `{id}`、留空 `base_url`/`sk`/`user_id` 时，会从库补全已保存凭据后调用 `queryFn` 查余额（`upstream_handler.go:295-307`），响应形如：

```json
{ "ok": true, "balance": 12.34, "base_url": "...", "used_saved_url": true }
```

失败时 `ok:false` + `error`。这正好满足行内测试语义。

## 前端（仅 `upstream.html`）

### 1. 表格行按钮

在操作列「编辑」按钮之前插入：

```html
<button class="ops-btn ops-btn-sm"
        onclick="event.stopPropagation();testRow(${t.id},this)">测试</button>
```

结果承载元素放在同行 Base URL 单元格内，作为 URL 下方一小行：

```html
<div class="row-test-result" data-rt="${t.id}"></div>
```

### 2. `testRow(id, btn)` 函数

- 复用现有 `testConn` 的请求逻辑，body 仅 `{id}`，`POST ${P}/test-connection`。
- 请求期间禁用按钮（`btn.disabled=true`）防重复点击，结束后恢复。
- 结果写入对应 `.row-test-result[data-rt=id]`：
  - 进行中：`测试中…`（灰 `#94a3b8`）
  - 成功：`✓ 余额 $X.XX`（绿 `#16a34a`）
  - 失败：`✗ <原因>`（红 `#dc2626`，`esc()` 转义）
  - 网络异常：`✗ 网络错误`（红）
- 约 5 秒后淡出清空（沿用 toast 的 `setTimeout` 模式，逐行独立计时器，互不覆盖）。

### 3. 样式

复用现有 `.test-result` 基调，新增轻量类：

```css
.row-test-result{font-size:11px;margin-top:3px;min-height:0;transition:opacity .3s;}
```

## 边界与错误处理

- 逐行独立结果，多行并发测试互不干扰（不用全局 toast）。
- 列表行均为已保存记录，`base_url`/`sk` 必然存在；handler 补全后若上游查询失败，走红色失败原因分支，符合预期。
- 结果元素 `esc()` 转义失败原因，避免 XSS。

## 测试策略

- 后端零改动，无需新增 Go 测试。
- 前端为纯 UI 交互，本项目前端无测试框架，通过手动 / agent-browser 验证：点击测试按钮出现「测试中→成功/失败」流转，多行并发互不干扰，几秒后淡出。

## 预估

小改动，纯前端 UI，约 15-20 分钟。不触及安全 / 权限 / 数据处理 / 架构等高风险面。
