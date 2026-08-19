# userbalance 功能页冒烟验证

Go 单测覆盖不到前端：页面能否渲染、DOM 选择器是否写对、`app.js` 的字段名与后端 JSON
是否一致、交互是否发出正确请求。本脚本用 jsdom 真实渲染 `ui/index.html` + `ui/app.js`，
用桩后端驱动一遍主要交互并断言渲染结果。

**可选手工执行，不参与 ops-site 构建。** ops-site 的架构约定是零前端构建链，
故这里的 `node_modules` 不进 git，也不接入 CI。

## 运行

```bash
cd ops-site/qa/userbalance-ui
bun install          # 或 npm install
node smoke.mjs
```

期望输出：

```
=== 运行期 JS 错误 ===
(无)
=== 断言失败 ===
(全部通过)

结果: ✓ PASS (0 断言失败, 0 JS 错误)
```

退出码非 0 即失败。可用 `UB_UI=/path/to/ui` 覆盖被测目录。

## 覆盖内容

- 初始化调用 `/api/stations` 与 `/api/overview`
- 站点汇总卡：正常站、`truncated` 站提示、采集失败站（含「配置阈值」入口仍可用）
- 表格渲染：USD/人民币双显、汇率缺失不编造人民币、无限额度、告警/临期/已过期徽标、
  剩余天数、覆盖阈值标注、用户行过期列为 `—`
- 无 `undefined` / `NaN` 泄漏到页面（字段名与后端 JSON tag 不一致的主要症状）
- 交互：站点阈值配置保存（校验 PUT body）、加入监控（校验 POST body 带对象名快照）、
  改覆盖阈值（PUT 到正确 watch_id）、移出监控（DELETE）、筛选参数透传、表头排序、刷新
- 铁律 11/12 静态检查：无原生 `alert`/`confirm`、模态未绑遮罩关闭

## 已发现并修复的问题

- `Feature.Mount` 在 `deps.LocalDB == nil` 时裸调导致 panic（`feature.go` 已加判空，
  并补 `mount_test.go` 用真 `ServeMux` 覆盖降级路径与静态资源路由）
