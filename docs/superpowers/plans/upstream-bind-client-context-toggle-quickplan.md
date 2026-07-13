# QuickPlan：上游请求 context 绑定开关（A/B 对照）

## 背景
提交 `ebe307392` 把上游请求从 `http.NewRequest` 改成 `http.NewRequestWithContext(c.Request.Context(), ...)`，
使客户端断开时级联 cancel 上游连接。怀疑在有前置反代 idle timeout / HTTP2 流被中间层 reset 的部署下，
downstream 抖动被误判为客户端断开，主动掐断上游，放大 Claude Code 侧 `Connection closed mid-response`。
需要一个可热切换开关做 A/B 对照，快速回退旧行为，无需 revert / 重编译。

## 做什么
新增开关 `performance_setting.upstream_bind_client_context`（bool，**默认 false**）：
- `true`：绑定客户端 context（= commit ebe307392 行为，客户端断开级联 cancel 上游）
- `false`（默认）：上游用 `context.Background()`（= 改动前旧行为，downstream 抖动不掐上游）

只做二值，不引入第三态。默认 false = 先稳住，回退新行为。

## 改哪些文件
1. `common/upstream_request_config.go`（新建）— `atomic.Bool` 存开关 + `Set/GetUpstreamBindClientContext`，默认 false
2. `setting/performance_setting/config.go` — 结构体加 `UpstreamBindClientContext bool` + 默认 false + `syncToCommon` 推 common
3. `relay/channel/api_request.go` — 加 helper `upstreamRequestContext(c)`；`DoApiRequest`/`DoFormRequest` 两处用它替换硬编码 `c.Request.Context()`
4. `web/classic/src/pages/Setting/Performance/SettingsPerformance.jsx` — 监控组加 `Form.Switch` + inputs 默认值
5. `web/classic/src/components/settings/PerformanceSetting.jsx` — inputs 初值补该 key
6. `web/classic/src/i18n/locales/{zh,en}.json` — 补文案（若走 t() 硬编码中文可最小化）

不动：`api_request.go` 446/483 行 SSE ping goroutine 的 `c.Request.Context().Done()`（ping 退出信号，与本开关无关）。default 前端不动。

## 验证方式
- `go build ./...` 通过
- 开关 true/false 各手动跑非流式 + 流式请求；false 时客户端断开后上游连接不被立即 cancel
- classic 前端 `bun run build` 通过
