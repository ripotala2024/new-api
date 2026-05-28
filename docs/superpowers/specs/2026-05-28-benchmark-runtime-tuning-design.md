# benchmark — UI 实时调档（Workers + QPS）设计

- 状态：Design (ready for plan)
- 作者：sirius / Claude Code (via Happy)
- 日期：2026-05-28
- 范围：仅 `benchmark/` 子模块
- 上游 spec：`docs/superpowers/specs/2026-05-27-benchmark-token-stress-design.md`（原始系统设计）

## 1. 目标

在 benchmark 控制台 UI 上，允许用户**直接修改每个模型的 Workers（worker 池大小）和 QPS（限速）**，所见即所得地调整压力档位。当前这两个值是 `config.yaml` 启动加载、运行时只读的；本设计把它们做成"运行中可改 + 持久化回 YAML"。

### 非目标

- 不改其他模型参数（max_tokens / stream / temperature / prompt_target_tokens / categories）。这些字段后续如有需要单独设计
- 不做新增/删除模型条目（只调既有条目的两个字段）
- 不做 GUI 上的"批量调档"或"预设档位"

## 2. 关键决策（已与用户确认）

| 维度 | 选择 | 备注 |
|---|---|---|
| 改什么 | Workers + QPS | 一次到位，避免分两次迭代 |
| 生效方式 | 冷调（自动 Stop → Start） | 简单可预测；inflight 走完才切 |
| 持久化 | 写回 `config.yaml` | 用户明确接受"会让 config.yaml 频繁变" |
| UI 形态 | 卡片底部常驻"调档行" | 不引入弹层；与现有控制台风格一致 |
| 校验 | 软上限 + 自实现警告条 | Workers > 32 或 QPS > 100 时弹卡片内确认；硬下限 W≥1、QPS≥0 |
| UI 风格 | 全部自实现（不用 confirm/alert/原生 toast） | 项目硬规则：UI 一致性 |

## 3. 架构

涉及三层（无新增 package、无新增依赖）：

```
[ console.js ] ── PATCH /api/models/:name ──▶ [ server.go ]
        │                                          │
        │                                          ├─ 校验
        │                                          ├─ persistConfig() — 原子写 YAML
        │                                          ├─ 改内存 cfg.Models[i]
        │                                          └─ scheduler.Stop()→Start()（仅在跑时）
        │
        └── 1.5s 轮询 /api/config 同步 UI（已存在）
```

数据流不变：`/api/config`、`/api/groups`、`/api/metrics` 形状全部保留；只新增一个 PATCH 接口。

## 4. 后端

### 4.1 API

```
PATCH /api/models/{name}
Body  : {"workers": <int>, "qps": <float>}
200   : {"ok":true,"model":"<name>","workers":W,"qps":Q,"restarted":<bool>}
4xx/5xx: {"error":"<reason>"}
```

错误分支：

| 状态码 | 触发 | body |
|---|---|---|
| 400 | body 不是 JSON | `{"error":"invalid json"}` |
| 400 | workers < 1 | `{"error":"workers must be >= 1"}` |
| 400 | qps < 0 | `{"error":"qps must be >= 0"}` |
| 403 | readonly 模式（`s.cfg == nil`） | `{"error":"readonly mode"}` |
| 404 | 模型不存在 | `{"error":"model not found"}` |
| 405 | 非 PATCH | `{"error":"method not allowed"}` |
| 500 | YAML 写盘失败 | `{"error":"persist config: <reason>"}` |
| 500 | 重启 worker 失败 | `{"error":"restart group: <reason>"}` |

**QPS=0 语义**：保留现有约定，表示"不限速"（scheduler.go:46 的 `if m.QPS > 0` 分支）。校验时 `qps == 0` 合法。

**关键不变量**：① 校验 → ② 持久化 → ③ 改内存 → ④（在跑则）重启。任何一步失败都不进入下一步。这保证了"YAML 写失败时，内存和 yaml 仍然一致"。

### 4.2 持久化（YAML 写回）

新增 `internal/config/persist.go`：

```go
// Persist 把当前 Config 原子写回 path（写到 .tmp → os.Rename）。
// 调用前应自行加锁；本函数不负责并发。
func Persist(path string, cfg *Config) error
```

实现要点：

- `yaml.Marshal(cfg)` → `[]byte`
- 原子写：`os.WriteFile(path+".tmp", data, 0644)` → `os.Rename(path+".tmp", path)`
- "友好排版"：marshal 后做轻量 post-processing，每个 `- name:` 模型块前补一个空行。其他不动
- 不保留原文件注释（用户已接受此 tradeoff）

### 4.3 server.go 改动

- 新增字段：`Server.cfgPath string`（启动时由 main 传入 `--config` 解析后的绝对路径）
- 新增 handler `s.patchModel(w, r)`，挂在 `mux.HandleFunc("/api/models/", s.patchModel)`
  - 路径 `/api/models/{name}` → strip prefix 取出 name；空 name → 404
  - 锁：复用 `s.mu`（已有，原本只保护 server 层），整个"校验+持久化+改内存+重启"在一把锁内完成，避免两次并发 PATCH 互相覆盖
- `Options` 结构加 `CfgPath string`；`New()` 透传

**死锁分析**：handler 持有 `s.mu` 期间会调用 `sched.Stop` / `sched.Start`，这两个内部拿 `sched.mu`。锁序固定为 `s.mu → sched.mu`，无反向调用（scheduler 不持锁回调 server），无环路，不会死锁。

### 4.4 scheduler.go 不变

复用现有的 `Stop(name)` + `Start(ctx, m, c)` 即可。Stop 内部会等 wg，inflight 自然走完。

## 5. 前端

### 5.1 卡片调档区

布局（现有结构 + 1 块新增）：

```
... 现有内容（head/conf/hero/spark/ladder/tokens-row/ladder/errs）...
─────── 调档（新增） ───────
Workers [  8]   QPS [16.0]   [应用]
⚠ 软上限警告条（按需）
✓ 调档成功提示（按需）
─────── 控制（既有） ───────
[启动] [停止]
```

DOM：

```html
<div class="tune">
  <label>Workers <input type="number" min="1" step="1" data-tune-w></label>
  <label>QPS <input type="number" min="0" step="0.5" data-tune-q></label>
  <button class="btn apply" data-act="apply" data-model="...">应用</button>
</div>
<div class="tune-warn" data-tune-warn hidden></div>
<div class="tune-toast" data-tune-toast hidden></div>
```

### 5.2 交互

| 状态 | 行为 |
|---|---|
| 初始 | 输入框值 = `/api/config` 返回值；应用按钮 disabled |
| 输入变化（与当前 cfg diff） | 按钮 enable；按钮文案：在跑 = "应用并重启"，未跑 = "应用" |
| 点击应用（未越软上限） | 立即 disable 按钮 + spinner → PATCH → 成功提示 / 失败 errBanner → enable |
| 点击应用（越软上限） | 不发请求；展开黄色 `tune-warn`：`⚠ Workers/QPS 是高负载档位 [取消] [确认应用]` |
| 点击"确认应用" | 关警告条 → 走"立即 disable + PATCH" |
| 点击"取消"或修改输入 | 关警告条 |
| 1.5s 轮询命中本卡片 | 当前没有任何调档输入框 focus → 用最新 cfg 同步输入；有 focus → 跳过本卡片同步 |
| 启动/停止按钮在转 | 应用按钮一并 disable |
| PATCH 进行中 | 启动/停止按钮一并 disable |

### 5.3 软上限阈值

- Workers > 32 或 QPS > 100 → 触发警告条
- 阈值常量定义在 console.js 顶部（`const SOFT_W = 32`、`const SOFT_Q = 100`），后续要调改一处即可

### 5.4 视觉

- 输入框：自定义样式继承 `--ink / --rule / --void-card`，不依赖浏览器默认外观
- 应用按钮：复用 `.btn` 基类，新增 `.btn.apply`（青色，复用 `--cool`）
- 警告条：黄底，复用 `--amber: #ffb547`，圆角 1px 与现有 pill 一致
- 成功提示：绿色，复用 `--hot: #d6ff5b`；2 秒淡出（CSS transition）
- 失败：复用现有 `#err-banner`（红条幅，已自实现）

### 5.5 文件分布

- `index.html` — 不需要改（DOM 由 console.js `buildSkeleton` 生成）
- `console.js` — 加 `tune` 区 DOM 渲染、事件绑定、PATCH 逻辑、软上限检查
- `console.css` — 加 `.tune / .tune-warn / .tune-toast / .btn.apply` 样式

## 6. 容器/部署影响

- 默认 docker 部署：`config.yaml` 是镜像内基线，不挂 host 文件 → PATCH 写盘成功，但容器重建后丢失。**这是符合预期的**。
- 用户在 `docker-compose.yml` 挂 `./config.yaml:/app/config.yaml:ro`：PATCH 会因 readonly 失败返回 500 `persist config: ...`。前端给明确文案，让用户知道是挂载只读不是 bug。
- 用户挂 `./config.yaml:/app/config.yaml`（可写）：PATCH 完美工作 + 重启容器保留。**推荐做法**，后续在 README 补一句。

## 7. 安全 / 鲁棒性

- 路径穿越：name 来自 URL，仅用于在 `cfg.Models[]` 里精确匹配，不参与文件路径拼接
- JSON 注入：参数都是数字，无字符串拼接到 yaml
- 拒绝服务：软上限是用户体验防御，不阻挡。后端硬下限 `W≥1、QPS≥0` 防极端值
- 并发写：`s.mu` 已有；handler 全程持锁，避免双写竞态
- 写盘失败：原子写 + 不变量保证内存与 yaml 一致

## 8. 测试

### 8.1 服务端单元测试（新增）

`internal/server/patch_test.go`：

1. `TestPatchModel_OK` — fake 模型 + tmp config.yaml，PATCH workers=8 qps=16；断言响应、内存 cfg、yaml 文件 round-trip
2. `TestPatchModel_RestartWhenRunning` — 先 Start，再 PATCH，断言 `sched.Info()` 返回新 workers
3. `TestPatchModel_NotRunningNoRestart` — 没 Start 时 PATCH，`restarted: false`，sched.Info() 仍空
4. `TestPatchModel_NotFound` — 404
5. `TestPatchModel_InvalidWorkers` — workers=0 → 400
6. `TestPatchModel_InvalidQPS` — qps=-1 → 400
7. `TestPatchModel_InvalidJSON` — body=`{` → 400
8. `TestPatchModel_PersistFailure` — config 路径指向只读目录 → 500；断言内存不变
9. `TestPatchModel_Readonly` — view 模式（cfg=nil）→ 403
10. `TestPatchModel_MethodNotAllowed` — GET → 405

`internal/config/persist_test.go`：

11. `TestPersist_RoundTrip` — Persist 后 Load，字段全等
12. `TestPersist_Atomic` — tmp 目录，写完无 `.tmp` 残留
13. `TestPersist_ShapePreserved` — yaml 中每个 `- name:` 前有空行（friendly format 检查）

### 8.2 前端手测清单

- [ ] 输入与 cfg 相同 → 按钮 disabled
- [ ] 输入与 cfg 不同 → 按钮 enable，文案随运行状态切换
- [ ] Workers=33 或 QPS=101 → 警告条展开，取消/改值/确认 三路径
- [ ] PATCH 成功（未跑）→ 绿条 + 卡片头部 conf 行更新
- [ ] PATCH 成功（在跑）→ 状态先 OFFLINE 再 LIVE，inflight 归零再起
- [ ] PATCH 失败（构造 500）→ 红条 + 输入框值保留
- [ ] 编辑中（输入框 focus）→ 1.5s 轮询不覆写
- [ ] 启动/停止与应用 三按钮不会并发触发

### 8.3 回归

- `go test ./benchmark/...` 全绿
- 现有 `/api/config`、`/api/groups`、`/api/metrics` 响应字段不变
- 现有"启动/停止"行为不受影响

## 9. 实现路线图

按下列顺序实施，每步可独立测：

1. **后端持久化层**：`internal/config/persist.go` + 单测
2. **后端 PATCH 接口**：`server.go` 加 handler + cfgPath 字段、`Options.CfgPath`、main.go 传入路径
3. **后端单测**：`patch_test.go`
4. **前端 DOM**：`buildSkeleton` 加 `tune` 区
5. **前端样式**：`console.css` 加 `.tune / .tune-warn / .tune-toast / .btn.apply`
6. **前端逻辑**：输入差异检测、PATCH、软上限警告、成功 toast、轮询同步保护、按钮 disabled 编排
7. **README**：补一段 "调档持久化（docker 用户）" 说明：建议把 `./config.yaml` 挂可写而不是 `:ro`
8. **手测**：跑 `./benchmark/benchmark.sh restart`，按 8.2 清单逐项过

## 10. 取舍记录（FYI）

- 没选 AST 改写保留 yaml 注释：现有 config.yaml 没有重要注释；marshal 友好排版足够
- 没选热调（动态增减 goroutine）：复杂度跳一档、bug 面变大，冷调 1-2s 停顿在压测语境无所谓
- 没选 overlay JSON 持久化：用户明确选择"直接写回"
- 没用原生 confirm/alert/toast：项目硬规则要求 UI 一致

## 11. 后续候选（不在本设计内）

- 把 `max_tokens / stream / temperature / prompt_target_tokens` 也加到调档行（同套机制扩展即可）
- "预设档位"：保存几组常用 W/Q 组合一键切换
- 调档历史记录：什么时间从哪档切到哪档（如果要做趋势归因）

## 12. 文件清单

新增：

- `benchmark/internal/config/persist.go`
- `benchmark/internal/config/persist_test.go`
- `benchmark/internal/server/patch_test.go`

修改：

- `benchmark/internal/server/server.go` — 加 `cfgPath` 字段 + `Options.CfgPath` + `patchModel` handler + 路由
- `benchmark/cmd/benchmark/run_cmd.go`（或等价的启动入口）— 把 `--config` 路径传给 `server.New`
- `benchmark/internal/server/ui/console.js` — 加调档区渲染、PATCH 逻辑、软上限警告、轮询同步保护
- `benchmark/internal/server/ui/console.css` — 加 `.tune / .tune-warn / .tune-toast / .btn.apply` 样式
- `benchmark/README.md` — 补 "调档持久化" 说明（推荐 docker 挂载 config.yaml 为可写）

