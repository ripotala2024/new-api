# 重试退避 + 重试避开已用渠道 — 设计文档

- 日期：2026-07-14
- 状态：待实现（brainstorm 已获用户批准）
- 关联诉求：某些渠道上游时不时报 `status_code=500 upstream error: do request failed` 与 `status_code=502 上游 500 {"message":"Encountered an unexpected error..."}`，换渠道重试后仍全部失败。

## 1. 背景与根因

### 1.1 两类错误的性质（已读代码确认）

- 第一类 `upstream error: do request failed`：new-api 向上游发起 HTTP 请求本身失败（`relay/channel/api_request.go` 中 `fmt.Errorf("do request failed: %w", err)`）。属网络/连接层：连接超时、TCP reset、DNS、TLS 握手、上游不可达。`types.NewError` 默认 `StatusCode = http.StatusInternalServerError`（500）。
- 第二类 `502 ... 上游 500 带 body`：上游真的返回 HTTP 500，new-api 透传为 502。属上游应用层错误，本端网络优化无解。

两类默认都落在自动重试范围内（`AutomaticRetryStatusCodeRanges` 含 500-503；仅 504/524 硬跳过）。

### 1.2 现状：机制在重试，但重试无效

日志实例 `渠道：84->147->147->148` 证明重试机制在工作且换了渠道，但仍全失败。读代码定位到两个根因：

1. **重试零间隔**：`controller/relay.go` 重试循环内无任何 sleep/退避。3-4 次重试可能在几十~几百毫秒内打完，全部挤在上游同一个瞬时抖动窗口内。「多个不同部署的渠道不可能同时挂」的直觉不成立——不是同时挂，是重试全打在同一抖动瞬间。

2. **档内加权随机不排除刚失败渠道**：渠道选择 `model/channel_cache.go: GetRandomSatisfiedChannel(group, model, retry, path)` 中，`retry` 被当作「优先级档位索引」：
   - 所有渠道按 priority 去重降序排序；`targetPriority = sortedUniquePriorities[retry]`；
   - 封顶逻辑 `if retry >= len(uniquePriorities) { retry = len(uniquePriorities) - 1 }`——重试次数超过优先级档数后永远卡在最低档；
   - 同档内按 weight 加权随机，**不排除本次已失败的渠道** → 解释 `147->147` 连续重复选中。

结论：优先级决定「第几次重试走哪档」，权重决定「档内选谁」，设计本身无问题；短板是「档内随机会重复选」+「重试零间隔」。

## 2. 目标与范围

治理上述两个根因：

1. **重试指数退避**：第 2 次及以后重试前 sleep，`base × 2^(retry-1)` 封顶 `max`。全局配置。
2. **重试避开已用渠道**：档内优先选未用过的；档内用尽「先降优先级档找未用的，实在都用尽才允许重复」（兜底，绝不返回 nil）。全局行为。
3. **渠道级开关**：单个渠道可开/关「退避重试」，存入已有的 `Channel.Setting` JSON 字段，**不加新列、不做三库迁移**。

### 不做（YAGNI）

- 不加重试次数（`common.RetryTimes` 用户自行配置）。
- 不改优先级/权重算法本身。
- 不做退避 jitter。
- 退避时长/max、避重行为保持全局；渠道级**仅**「是否启用退避重试」这一个开关。

## 3. 组件与数据流

### 3.1 退避（`controller/relay.go` 重试循环）

- 位置：现循环 `for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry()` 内，判定 `shouldRetry`=true、进入下一轮之前插入退避 sleep。
- 仅当 `retryParam.GetRetry() > 0`（真正的重试轮，非首次）才等待。
- 时长来自全局配置：`base × 2^(retry-1)`，封顶 `max`。
- sleep 必须 **context-aware**：`select { case <-time.After(d): case <-c.Request.Context().Done(): }`，客户端断开立即终止整个重试循环。
- 退避前查该渠道的开关（渠道级覆盖全局，见 3.3）决定是否等待。

### 3.2 避重（`service/channel_select.go` + `model/channel_cache.go`）

- `RetryParam`（整轮重试间存活）新增 `usedChannelIds map[int]bool`。
- `getChannel` 成功选到渠道后记入该集合。
- `GetRandomSatisfiedChannel` 新增「排除集合」入参：
  - 目标档内先在「未用过」的渠道里加权随机；
  - 该档全部用过 → 往下一优先级档找未用的（先降档）；
  - 所有档都用尽 → 放开限制、允许重复（兜底，**绝不返回 nil**）。
- `usedChannelIds` 存活于**请求级**，独立于分组：`auto` 分组在 `CacheGetRandomSatisfiedChannel` 里有分组切换 + `param.SetRetry(0)` 重置逻辑，切组后不得重复选回老渠道。
- `specific_channel_id` 指定渠道路径本就不重试（`shouldRetry` 已 return false），不受影响。

### 3.3 渠道级开关（`Channel.Setting` JSON）

- 在渠道 Setting JSON 加一个布尔键，如 `backoff_retry_enabled`。
- 读取语义：渠道显式设值 → 用渠道值；未设 → 用全局默认。
- 退避 sleep 前查此值，决定该渠道是否等待。

### 3.4 全局配置（`operation_setting` + `OptionMap`）

- 仿 `AutomaticRetryStatusCodes` 先例（`model/option.go` L178/L582、`controller/option.go` L290）新增 option：退避开关、base、max。
- 走 `model/option.go` + `controller/option.go` 注册与读写。

### 3.5 数据流

```
请求失败
  → processChannelError
  → shouldRetry == true
  → 查该渠道退避开关（渠道级覆盖全局）
  → 需要则 context-aware sleep 指数退避时长（base×2^(n-1)，封顶 max）
  → getChannel(排除 usedChannelIds)
  → 记录新选中渠道到 usedChannelIds
  → 重发
```

## 4. 错误处理与边界

- **客户端断开**：退避 sleep select `c.Request.Context().Done()`，取消即终止整个重试循环，不再发起下一次。
- **流式已开始输出**：本设计只在 sleep 时机加等待，不改变「何时判定可重试」；`shouldRetry` 原有约束（`specific_channel_id`、skip-retry error、504/524 等）全部保留。
- **避重兜底**：排除集合导致某档为空时，按「先降档、再放开重复」兜底，绝不因避重返回 nil 让本可重试的请求直接失败。（测试守护）
- **配置非法值**：base/max 解析失败或为 0/负，退回安全默认（base=200ms、max=2s），不 panic。
- **退避封顶**：达到 max 后维持 max，不无限增长；总退避时间受 `RetryTimes` 天然约束。

## 5. 测试（表驱动，testify require/assert）

- 退避时长计算：给定 base/max/retry，断言精确输出（含封顶）。
- context 取消：sleep 中途取消，断言立即返回、不再重试。
- 避重选择：多渠道多优先级，断言重试不重复选已用渠道；档内用尽降档；全用尽才允许重复。
- 渠道级覆盖：全局关+渠道开、全局开+渠道关，双向断言生效。
- 兜底不返回 nil：所有渠道都在排除集合时仍能选出一个。
- 回归：`shouldRetry` 原有跳过条件（specific_channel_id / skip-retry / 504/524）不受影响。

## 6. 影响面

- 改动文件：`controller/relay.go`、`service/channel_select.go`、`model/channel_cache.go`、`setting/operation_setting/`（新 option）、`model/option.go`、`controller/option.go`；渠道级开关复用 `Channel.Setting`，前端如需暴露开关另在渠道编辑页加。
- **无数据库迁移**（复用现有 `Channel.Setting` text 字段与 `OptionMap`）。
- 向后兼容：全局退避默认可设为关闭或保守值；未配置渠道走全局默认，行为与现状一致。
