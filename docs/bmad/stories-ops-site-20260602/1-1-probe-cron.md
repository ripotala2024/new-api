---
storyKey: 1-1-probe-cron
epic: 1
story: 1
title: 周期探活 cron 与 probe_history
status: ready-for-dev
project: ops-site
date: 2026-06-02
inputs:
  - docs/bmad/epics-ops-site-20260602/epics.md#Story-1.1
  - docs/bmad/architecture/architecture-ops-site-20260602/architecture.md
  - docs/bmad/prd/prd-ops-site-20260602/prd.md
  - docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md
  - docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md
  - docs/bmad/stories-ops-site-20260602/0-5-cron-scheduler-and-runs-view.md
---

# Story 1.1: 周期探活 cron 与 probe_history

Status: ready-for-dev

## Story

As a **ops-site**，
I want **按可配置间隔（默认 1 分钟）对全部 enabled 渠道发起最小代价探活并记录历史**，
so that **替代主站每分钟探活的负载（FR-3），让 chb 可以关闭主站探活 system option 而不丢失健康监控能力，是 V1 唯一硬交付链路的第一个具体业务 story**。

## Acceptance Criteria

> 复刻自 `epics.md#Story-1.1`（3 组 Given/When/Then）。每条都已映射到下方 Tasks。

1. **AC-1（1 分钟内 100+ 渠道探完 + probe_history 字段完备）**
   - **Given** ops-site 已启动且主站现有 ≥ 100 个 enabled 渠道
   - **When** cron `probe_tick` 触发一次
   - **Then** 1 分钟内对全部 enabled 渠道完成探测；并发上限可配（默认满足 100+ 规模，从 `OPS_SITE_PROBE_CONCURRENCY` 读取，默认 32）
   - **And** 每次探测写 probe_history（channel_id / endpoint / http_status / error_msg（截断到 500 char）/ duration_ms / ts / source=`auto`）

2. **AC-2（探活只读 — 不调主站任何写接口）**
   - **Given** 探活动作执行
   - **When** 检查代码路径
   - **Then** 探活本身**不**调用主站任何写接口；元数据读取走 `internal/repo/mainstation/sqlexecclient`（C2 强约束）
   - **And** 代码仓库 grep 检查：`internal/cron/probe/` 下不存在任何 `adminclient.Disable*` / `adminclient.Update*` 调用

3. **AC-3（渠道列表来源 + 60s TTL 缓存）**
   - **Given** 渠道列表来源
   - **When** cron 拉取 enabled 渠道列表
   - **Then** 走 sqlexecclient 只读模式获取 `SELECT id, type, key, base_url, models FROM channels WHERE status = 1`
   - **And** 带 60s TTL 内存缓存（架构 D1.4），写动作（Story 1.3 自动禁用 / Story 1.5 手动恢复）主动 invalidate 该缓存

## Tasks / Subtasks

- [ ] **Task 1：probe_history 表 GORM model 与 baseline 迁移确认**（AC: 1）
  - [ ] 1.1 在 `internal/repo/opsdb/models/probe_history.go` 定义 GORM struct（字段：ID / ChannelID / Endpoint / HTTPStatus / ErrorMsg / DurationMs / TS / Source / MetadataJSON）
  - [ ] 1.2 校验 Story 0.2 的 baseline 已包含 probe_history 表 + 索引（`idx_probe_history_channel_ts` / `idx_probe_history_ts`）；如缺失，补 migration 并跑一次本地 SQLite 验证
  - [ ] 1.3 写 repo 层方法：`probeRepo.Insert(ctx, p)` / `probeRepo.LatestSuccessByChannel(ctx, channelID)`（后者供 Story 1.4 元数据比对复用）

- [ ] **Task 2：探活执行器 prober**（AC: 1, 2）
  - [ ] 2.1 在 `internal/cron/probe/prober.go` 实现 `Prober` interface：`Probe(ctx, channel) ProbeResult`
  - [ ] 2.2 OpenAI 兼容上游：`GET {base_url}/v1/models` + Bearer key；超时 5s（独立于主站 admin API 5s）
  - [ ] 2.3 Claude 上游：`GET {base_url}/v1/models`（Anthropic 公开 endpoint，2025 H1 已支持），fallback 探测 `POST /v1/messages` 最小 payload；具体 endpoint 由 Story 0.3 sqlexecclient 已封装的 channel.Type 路由
  - [ ] 2.4 其它上游（Azure / AWS Bedrock / Gemini / 国内厂商）：复用主站 `relay/channel/<provider>/` 已有的 endpoint 模板（仅读取常量，不 import 主站业务代码——通过 `replace ../` 引主站 `constant/` 包）
  - [ ] 2.5 错误信息截断：`if len(errMsg) > 500 { errMsg = errMsg[:500] }`，避免 probe_history 行膨胀
  - [ ] 2.6 metadata_json 字段：成功时把上游返回的 model 列表 / region / 限流配置序列化保存（Story 1.4 复用）

- [ ] **Task 3：周期 cron 注册与并发调度**（AC: 1, 3）
  - [ ] 3.1 在 `internal/cron/probe/job.go` 实现 `ProbeJob.Tick(ctx)`：拉取 enabled 渠道列表 → 切片到 worker pool → 串行写库
  - [ ] 3.2 worker pool 用 `golang.org/x/sync/errgroup` + `semaphore.NewWeighted(concurrency)`；并发数从 `cfg.Probe.Concurrency` 读取，默认 32
  - [ ] 3.3 在 `cmd/ops-site/main.go` 调 `scheduler.Register("probe_tick", "*/1 * * * *", probeJob.Tick)`（间隔从 `cfg.Probe.Interval` 读取，默认 1m）
  - [ ] 3.4 校验：100 渠道场景下，`go test -run TestProbeTickWithinOneMinute -timeout 90s` 通过；wall-clock 实测 ≤ 60s

- [ ] **Task 4：channels 列表 60s TTL 缓存 + invalidate 钩子**（AC: 3）
  - [ ] 4.1 在 `internal/repo/mainstation/channelcache/cache.go` 实现 `ChannelCache.GetEnabled(ctx)`：60s TTL 单例，命中直接返回；过期走 sqlexecclient
  - [ ] 4.2 暴露 `ChannelCache.Invalidate()` 给 Story 1.3 / 1.5 在写动作后立即调用（不等 60s）
  - [ ] 4.3 单测：fake clock + fake sqlexec，验证命中 / 过期 / invalidate 三条路径

- [ ] **Task 5：cron_run_history 联动**（AC: 1）
  - [ ] 5.1 复用 Story 0.5 的 `scheduler.Register` 自动写 cron_run_history（job 名 / 开始 / 结束 / 状态 / 错误信息）
  - [ ] 5.2 校验：手动跑一次 → cron_run_history 出现 1 行 + status=success；模拟 panic → status=failed + error_msg 含 stack

- [ ] **Task 6：集成测试 + README 更新**（AC: 全部）
  - [ ] 6.1 `internal/cron/probe/job_test.go`：用 httptest mock 上游 + fake sqlexec 注入 100 个 channel，跑 `Tick` 后断言 probe_history 新增 100 行 + 全部 source=`auto`
  - [ ] 6.2 `internal/cron/probe/prober_test.go`：分别 mock OpenAI / Claude / Azure，断言 endpoint / status / metadata 解析正确
  - [ ] 6.3 更新 `ops-site/README.md` "Probe cron" 章节：默认间隔、并发、如何关闭主站探活 system option（`SYSTEM_PROBE_CHANNEL_ENABLED=false`）

## Dev Notes

### Architecture Compliance

- **C1（主站零代码改动）**：本 story 仅读主站 channels 表元数据，不改主站 Go 源码 / API / schema
- **C2（直连主站 PG 仅只读）**：所有主站读取走 `internal/repo/mainstation/sqlexecclient`（Story 0.3）；禁止任何 ORM/raw SQL 直连主站 PG
- **C3（写动作走 admin API）**：本 story **不**包含写动作；Story 1.3 才会引入 `adminclient.DisableChannel`
- **NFR-2（性能预算）**：100+ 渠道 1 分钟内探完——并发 32 + 单次 5s timeout 算最差情况 100/32 ≈ 4 批 × 5s = 20s，留足 buffer

### Library Framework Requirements

- **HTTP client**：`net/http` 默认 client + `http.Transport{ MaxIdleConnsPerHost: 4, IdleConnTimeout: 30s }`；不引入 resty / req 等三方库
- **并发原语**：`golang.org/x/sync@v0.6.0`（errgroup + semaphore）——主站已有，复用版本
- **timeout 控制**：`context.WithTimeout(ctx, 5*time.Second)` 包每次 HTTP 调用；prober 自身不 retry

### File Structure Requirements

```
ops-site/
├── internal/
│   ├── cron/
│   │   └── probe/
│   │       ├── job.go          (NEW — Tick 主入口)
│   │       ├── job_test.go     (NEW)
│   │       ├── prober.go       (NEW — 各上游探测策略)
│   │       └── prober_test.go  (NEW)
│   ├── repo/
│   │   ├── opsdb/
│   │   │   └── models/
│   │   │       └── probe_history.go  (NEW — GORM struct)
│   │   └── mainstation/
│   │       └── channelcache/
│   │           ├── cache.go      (NEW — 60s TTL)
│   │           └── cache_test.go (NEW)
│   └── config/
│       └── config.go           (UPDATE — 添加 Probe.Concurrency / Probe.Interval)
└── .env.example                (UPDATE — 添加 OPS_SITE_PROBE_CONCURRENCY / OPS_SITE_PROBE_INTERVAL)
```

### Testing Requirements

- 单测覆盖：prober 每个上游 1 个用例 + Tick 100 渠道用例 + cache 三态（命中 / 过期 / invalidate）
- 不写 e2e 真上游测试（CI 跑不到 OpenAI / Claude）；e2e 留给 Story 0-9 W0 PoC sign-off + Story 1.3 自动禁用闭环
- 使用 `httptest.NewServer` 起本地假上游，避免 flaky

### Project Structure Notes

- 与 architecture.md §Naming Patterns 一致：`internal/cron/<job>/{job.go,prober.go}` + `internal/repo/<scope>/<table>.go`
- Story 1.2 / 1.3 / 1.5 都依赖本 story 的 probe_history + ChannelCache.Invalidate，**勿改公开签名**
- **绝对不能**在本 story 提前实现：degradation rule 评估（Story 1.2）/ 自动禁用（Story 1.3）/ 元数据比对页（Story 1.4）/ 手动探活 endpoint（Story 1.5）

### References

- [Source: docs/bmad/epics-ops-site-20260602/epics.md#Story-1.1]
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#C2-数据流约束]
- [Source: docs/bmad/architecture/architecture-ops-site-20260602/architecture.md#D1.4-缓存策略]
- [Source: docs/bmad/stories-ops-site-20260602/0-2-opsdb-init-and-schema-assert.md]（probe_history baseline schema）
- [Source: docs/bmad/stories-ops-site-20260602/0-3-sqlexec-readonly-client.md]（sqlexecclient 接口）
- [Source: docs/bmad/stories-ops-site-20260602/0-5-cron-scheduler-and-runs-view.md]（scheduler.Register 签名）

## Dev Agent Record

### Agent Model Used

（dev-story 阶段填入）

### Debug Log References

（dev-story 阶段填入）

### Completion Notes List

（dev-story 阶段填入）

### File List

（dev-story 阶段填入）
