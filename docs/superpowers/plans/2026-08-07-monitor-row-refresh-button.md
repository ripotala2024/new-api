# 渠道余额监控 · 单行刷新按钮 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 ops-site 渠道余额监控页（`/f/datasource/monitor`）每一行「配置」按钮前增加「刷新」按钮，只刷新该渠道余额。

**Architecture:** 纯前端改动。复用页内整页刷新与上游站点行内测试已走通的 `POST /f/datasource/api/upstream/test-connection`（body `{id}`）。后端 `TestConn` 只实时查余额、不写 history；为让表格列立刻反映新值，成功后用响应余额就地更新内存 `targets` 并 `render()`，同时保留行内 ✓/✗ 提示。与整页刷新语义对齐（同 API），但单行不扫全表。

**Tech Stack:** ops-site vanilla 内嵌 HTML/JS（`//go:embed`），无前端构建链；Go host 仅重新 embed 资源。

## Global Constraints

- 遵循 `ops-site/CLAUDE.md` 12 条铁律：禁用 `alert/confirm/prompt`，提示用 `OpsUI.toast`；不改外壳横切。
- 最小改动：只动 `ui/monitor.html`；不新增 API、不改 store/job。
- 行点击仍展开趋势；操作列已有 `event.stopPropagation()`，新按钮不得冒泡触发展开。
- 与整页刷新并发：单行按钮独立 `btn.disabled`；不阻塞整页刷新状态机（可不共享 `refreshing` 全局锁）。
- 禁用站点（`enabled=false`）：仍允许单行刷新（用户点了就是意图）；整页刷新仍只扫 enabled（既有行为不动）。

## File Map

| 文件 | 职责 |
|------|------|
| `ops-site/internal/feature/datasource/ui/monitor.html` | 表头文案、行操作列按钮、`refreshRow` 逻辑、成功后本地余额更新 |

无新建文件。后端零改动（`TestConn` / `PollByID` 已存在，本需求不接线 `PollByID`）。

### Task 1: 监控页行内「刷新」按钮

**Files:**
- Modify: `ops-site/internal/feature/datasource/ui/monitor.html`
- Test: 手工 / agent-browser；`go test` 冒烟（embed 资源编译期可见）

**Interfaces:**
- Consumes: `POST ${P}/upstream/test-connection` body `{id:number}` → `{ok:boolean, balance?:number, error?:string}`（既有）
- Consumes: 既有 `targets`、`render()`、`load()`、`OpsUI.toast`、行内 `[data-test-result="${id}"]`、`tr.is-testing`
- Produces: 全局函数 `refreshRow(id, btn)`；行操作列多一个「刷新」按钮

- [ ] **Step 1: 改表头「配置」→「操作」**

定位约 L102：

```html
<th>状态</th><th style="text-align:right">操作</th>
```

- [ ] **Step 2: 行操作列在「配置」前插入「刷新」**

定位 `render()` 内约 L201-203，改为：

```javascript
      <td style="text-align:right" onclick="event.stopPropagation()">
        <button class="ops-btn ops-btn-sm" title="立即刷新该渠道余额" onclick="refreshRow(${t.id},this)">刷新</button>
        <button class="ops-btn ops-btn-sm" onclick="openCfg(${t.id})">配置</button>
      </td></tr>`;
```

注意：不设 `data-ops-write`（只读查余额，与整页刷新按钮一致；整页 `#refreshBtn` 也无该属性）。

- [ ] **Step 3: 在 `ackAlerts` 与整页 `refreshBtn.onclick` 之间新增 `refreshRow`**

插入位置：约 L361 之后、L363 整页刷新注释之前。

```javascript
// 单行刷新：只测该 id，成功后把余额写回内存 targets 并重绘，避免 TestConn 不落库导致表格列不更新。
async function refreshRow(id, btn){
  const row = document.querySelector(`tr[data-row-id="${id}"]`);
  const result = document.querySelector(`[data-test-result="${id}"]`);
  if (btn) btn.disabled = true;
  if (row) row.classList.add('is-testing');
  if (result) {
    clearTimeout(result._t);
    result.style.opacity = '1';
    result.innerHTML = '<span style="color:#94a3b8">刷新中…</span>';
  }
  try {
    const r = await fetch(`${P}/upstream/test-connection`, {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({id})
    });
    const d = await r.json().catch(() => ({}));
    if (!d.ok) {
      if (result) result.innerHTML = `<span style="color:#dc2626">✗ ${esc(d.error||'未知错误')}</span>`;
      OpsUI.toast(d.error || '刷新失败', {type: 'error'});
    } else {
      const bal = Number(d.balance || 0);
      if (result) result.innerHTML = `<span style="color:#16a34a">✓ 余额 $${bal.toFixed(2)}</span>`;
      const t = targets.find(x => x.id === id);
      if (t) {
        t.balance = bal;
        t.last_checked = Math.floor(Date.now() / 1000);
        t.state = bal < t.threshold ? 'below' : 'ok';
      }
      // 清该行趋势缓存，若正展开则重拉
      delete trendCache[id];
      render();
      if (expanded === id) {
        expanded = null;
        toggle(id);
      }
      OpsUI.toast('已刷新');
    }
  } catch (e) {
    if (result) result.innerHTML = '<span style="color:#dc2626">✗ 网络错误</span>';
    OpsUI.toast('网络错误', {type: 'error'});
  } finally {
    if (btn) btn.disabled = false;
    // render() 会重建 DOM，旧 row/result 引用可能失效；按 id 再取一次
    const row2 = document.querySelector(`tr[data-row-id="${id}"]`);
    if (row2) row2.classList.remove('is-testing');
    const result2 = document.querySelector(`[data-test-result="${id}"]`);
    if (result2 && result2.innerHTML) {
      result2._t = setTimeout(() => {
        result2.style.opacity = '0';
        setTimeout(() => { result2.innerHTML = ''; result2.style.opacity = '1'; }, 300);
      }, 5000);
    }
  }
}
```

实现注意：
1. `render()` 后必须用新 DOM 清 `is-testing`、挂淡出计时器（旧节点已销毁）。
2. 成功路径先改 `targets` 再 `render()`，表格「当前余额 / 最近检查 / 状态」同步变。
3. `state` 规则与后端 `StateOf` 对齐：有余额时 `bal < threshold → below`，否则 `ok`；本路径成功必有数值，不写 `unknown`。
4. 失败路径不要 `render()`，保留行内红字；仍要清 `is-testing`、恢复按钮。

- [ ] **Step 4: 自检失败路径与并发**

手工核对（代码审阅即可，无单测文件）：
- 点击「刷新」不触发展开（`td` 上已有 `stopPropagation`）。
- 请求中按钮 disabled；完成后可再点。
- 失败 toast + 行内 ✗，5s 淡出；余额列不变。
- 成功 toast + 行内 ✓ + 余额/状态/最近检查更新。
- 与整页「刷新」可交错：不共享 `refreshing` 锁（接受并发请求）。

- [ ] **Step 5: 编译冒烟**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go test ./internal/feature/datasource/ -count=1 -timeout 60s
```

Expected: PASS（本改动不改 Go 逻辑；确保 HTML 仍被 embed、包可编译）。

- [ ] **Step 6: 浏览器验收（有运行中的 ops-site 时）**

```bash
# 若本地已起 ops：打开 /f/datasource/monitor
# 1. 任选一行点「刷新」→ 行高亮 is-testing → 成功后余额列更新
# 2. 点「配置」仍打开原模态
# 3. 点行其他区域仍展开趋势
```

本地起服（如需）：`cd ops-site && ./ops-dev.sh up ops`（见 memory `opssite-dev-startup`）。

- [ ] **Step 7: Commit（仅当用户要求提交时）**

```bash
git add ops-site/internal/feature/datasource/ui/monitor.html \
  docs/superpowers/plans/2026-08-07-monitor-row-refresh-button.md
git commit -m "$(cat <<'EOF'
feat(ops-site): 渠道余额监控行内单站刷新按钮

在监控列表「配置」前增加「刷新」，复用 test-connection 查余额并回写表格列。

Co-Authored-By: Claude <noreply@anthropic.com>
EOF
)"
```

## Out of Scope

- 不新增 `POST .../targets/{id}/poll`、不调用 `PollByID`（那会写 history + 告警；整页刷新当前也未走该路径，避免本需求扩大语义）。
- 不改整页刷新实现（仍串行扫 enabled + `load(true)`）。
- 不改 classic/default 主站前端（ops-site 独立 vanilla UI）。

## Self-Review

1. **Spec coverage:** 用户要「每一行配置按钮前面加单独刷新」→ Task 1 Step 2 覆盖位置；Step 3 覆盖行为。
2. **Placeholder scan:** 无 TBD/TODO。
3. **Type consistency:** 使用既有 `id`/`balance`/`threshold`/`state`/`last_checked` 字段名。
4. **锁行为不锁实现:** 契约是「点行内刷新 → 该渠道实时查余额 → 表格与行内反馈更新」；具体用 `test-connection` 是与现页一致的路径选择，不是强制持久化采集。

## Execution Handoff

计划约 **1 个 task**、纯前端单文件，上下文轻量。

请选择执行模式（见下一条 AskUserQuestion）。
