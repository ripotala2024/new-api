# 上游站点列表行内测试按钮 — QuickPlan

设计文档：`docs/superpowers/specs/2026-07-14-upstream-row-test-button-design.md`

## 做什么

上游站点列表每行操作列加「测试」按钮，点击用已保存凭据实时查余额，结果就地浮现在同行 Base URL 单元格下方，约 5 秒淡出。后端零改动。

## 改哪些文件

- `ops-site/internal/feature/datasource/ui/upstream.html`
  1. `.row-test-result` 样式（`<style>` 内）
  2. 行渲染：Base URL 单元格加结果承载 div；操作列「编辑」前加「测试」按钮
  3. 新增 `testRow(id, btn)` 函数（复用 `/test-connection`，逐行独立计时器淡出）

## 验证方式

- `go build ./...`（ops-site）确保未破坏（HTML 为 embed 资源）
- agent-browser / 手动：点测试 → 测试中→成功/失败流转，多行并发互不干扰，几秒淡出
