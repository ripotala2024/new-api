# 会话轨迹异步化加固 — 实施记录

**实施日期**：2026-08-18 ~ 2026-08-19
**实施计划**：`docs/superpowers/plans/2026-08-18-trace-async-implementation.md`
**缺口分析**：`docs/superpowers/reviews/2026-08-18-trace-async-gap-analysis.md`
**配置参考**：`docs/trace-config.md`

## 完成范围

Task 1-10 与 Task 12 已完成，Task 11（集成测试）按决策跳过，缺口见文末。

| Task | 内容 | 状态 |
| --- | --- | --- |
| 1 | 独立 trace Redis 客户端 | 完成 |
| 2 | 写入超时与故障隔离 | 完成 |
| 3 | 非阻塞 worker pool 与丢弃计数 | 完成 |
| 4 | 请求/响应捕获上限 | 完成 |
| 5 | 用户开关从 context 读取 | 完成 |
| 6 | `TraceRecord` 截断标记字段 | 完成 |
| 7 | uploader 配置化与队列键 | 完成 |
| 8 | 单会话有界聚合 | 完成 |
| 9 | 全局高水位与暂停消费 | 完成 |
| 10 | 配置示例与部署文件 | 完成 |
| 11 | 集成测试 | 跳过 |
| 12 | CHANGELOG 与实施记录 | 完成 |

## 与计划的偏离

**未新增独立 trace-redis 容器**（计划 Task 10 Step 2）。主站 `TRACE_REDIS_CONN_STRING`
留空即回退共享 Redis，本地开发够用，而新增容器会让所有开发者多跑一个实例。
改为在 `docs/trace-config.md` 说明生产如何部署独立实例。K8s 侧同理未加 StatefulSet。

**未采用 `BufferedRecord` 轻量结构**（计划 Task 8）。实际沿用 `SessionBuffer`，
以 `RawItems` 保留原始 JSON 字符串用于精确 ack，另加 `TotalBytes` 支撑按字节 flush。
计划设想的「不长期驻留完整解析树」目标通过字节上限达成，无需改结构。

**`INSTANCE_ID` 归属修正**（计划 Task 10）。计划把它写在 uploader 段落，
但 uploader 实际读 `TRACE_INSTANCE_ID`；`INSTANCE_ID` 属主站且优先级低于 `HOSTNAME`，
容器环境下通常不生效。两者已分开记录。

**实施记录位置**从 `specs/` 改为 `reviews/`。`specs/` 存放的均为 `-design.md`
设计文档，实施记录与同期的 gap-analysis 同属 `reviews/` 更贴合既有约定。

## 实施中发现并修复的问题

**队列键两侧错开**（提交 `44ff2c9fe`）。Task 9 只让 uploader 侧读 `TRACE_QUEUE_KEY`，
主站写入侧仍硬编码 `trace:queue`。设置该变量后两侧指向不同键：记录堆在写入侧键上
无人消费，查询侧永远为空，且两端都不报错。这比完全不支持该变量更糟——Task 10 的
文档已声明该项可配，运维照做会直接踩中。

修复时一并处理空值：向 `""` 执行 RPUSH 会成功，落在无人读取的列表上，
等于静默丢弃全部记录，因此经 `nonEmptyEnvOrDefault` 回落默认键。

该修复做了反向验证——把代码退回硬编码后
`TestAsyncWriteTraceToRedis_HonoursConfiguredQueueKey` 失败并报出预期消息。

**死配置 `TRACE_SESSION_PREFIX`**（同一提交）。它被定义、读入 `SessionPrefix` 字段、
且有测试断言默认值，但无任何生产代码使用，`trace:session:` 字面量在别处也不存在。
uploader 实际使用的是 `trace:queue`、`trace:processing:`、`trace:heartbeat:`、
`trace:lock:` 四个常量。已移除，避免运维误以为可调整会话键前缀。

## 代码评审发现并修复的问题

实施完成后做了一轮代码评审，查出两个问题，均已修复（提交 `98c59f966`）。
两者都需要驱动主循环或推进时间才能暴露，把函数单独拿出来测发现不了——
与前述队列键 bug 同一成因。

**串行上传阻塞心跳，活实例被误判为死亡**（严重）。高水位分支中
`watermarkFlushTargets` 在无 stale 会话时返回 `GetAllSessions()`，数量无上限；
`doUploadSessions` 串行遍历，每个上传 30s 超时。OSS 缓慢时单轮 `default`
迭代最坏 N×30s，而 `heartbeatTTL` 仅 60s——三个慢会话就足以让心跳过期。

心跳原先是 `select` 的一个 case。代码卡在 `doUploadSessions` 里就回不到
`select`，ticker 到期只是让 channel ready，无人接收。`main.go` 原注释已识别
「心跳过期会让活实例被 AdoptOrphans 误判」这一风险，并为此把心跳独立成
自己的 ticker，但那个对策针对的是「间隔配得过长」，防不住同步阻塞。

后果不止是重复上传：其他副本接管本实例的 processing list 时它仍在上传同一批
记录，`errSessionLocked` 能挡住并发写坏同一对象，但 ack 归属已经错乱。
这正是 Task 9 高水位要预防的 OOM 后重复消费，换了个触发路径又回来了。

修法分两层。心跳移入独立 goroutine（`runHeartbeat`），不再依赖主循环调度，
启动时先写一次——上一个实例的 key 可能已接近过期，等满一个间隔会留出
误判窗口。这只是止血；根因是单轮 flush 无时长上限，主循环长期不回 `select`
还会让 SIGTERM 响应变慢，因此给 `doUploadSessions` 加 15s 轮次预算
（`uploadRoundBudget`），超出即中断本轮、下轮续传，未处理会话留在 aggregator
与 processing list 中不丢数据。预算检查置于每次上传之前而非之后，且跳过
`i == 0`：预算再小也必须尝试第一个会话，否则 OSS 一慢就永久停摆而非减速。

`flushAllSessions` 有独立循环、不经 `doUploadSessions`，故关闭路径天然不受
预算限制，仍会尽力传完全部会话，无需额外改动。

**丢弃计数在限频窗口末尾滞留**（观测性）。`logTraceDroppedIfNeeded` 在窗口内
提前 return，不调 `drainTraceDroppedCount`，计数留在全局变量里等下次一起报——
这部分是对的。问题在于上报的唯一调用点位于「发生丢弃」的路径上，没有定时兜底：
过载在窗口内结束、之后不再有丢弃，最后那批计数永不进日志。

短促尖峰恰是过载最常见的形态，也最容易整批漏报，而该计数是代码注释自述的
「唯一外部可见信号」——轨迹丢了没有别处能看出来。运维只见到 `dropped 1`，
实际可能丢了 31 条。修法是新增后台上报器周期排空滞留计数，
`sync.Once` 防止重复调用叠加 goroutine。

**未采纳的一项**：`oss.New` 未设客户端级超时。查证 SDK v3.0.2 默认值后
放弃改动——`ConnectTimeout` 30s、`ReadWriteTimeout` 60s 均有默认，
不存在无限期阻塞，无需额外配置。

## 关键设计约束

以下约束若被后续改动破坏，故障表现都不明显，改动前需确认：

`TRACE_QUEUE_KEY` 是主站与 uploader 唯一的交汇点，两侧必须同值。只改一侧不会报错。

`TRACE_AGGREGATOR_MAX_BYTES` 必须显著低于容器 memory limit。高水位只管聚合缓冲，
OSS 上传缓冲、Go runtime 开销、GC 未回收对象都在其之外。调高时必须同步调高 limit，
否则先 OOMKill 再触发高水位，等于这道闸没装。同时它也要显著大于
`TRACE_SESSION_MAX_BYTES`，否则单个会话就能长期顶住高水位，让 uploader 持续暂停消费。

各数值配置拒绝 0 与负数。「上限为 0」等于取消上限，恰好恢复要防的问题；
pool size 为 0 会让 `ants.NewPool` 失败，等于静默禁用轨迹。

worker pool 满时丢弃而非排队，是有意的取舍：轨迹是可丢的辅助数据，
为保住它而拖慢真实请求不划算。因此轨迹在高负载下不保证不丢。

`uploadRoundBudget`（15s）必须明显小于 `heartbeatInterval`（20s），使主循环每个
心跳周期内能多次回到 `select`。心跳虽已独立于主循环，但 SIGTERM 与两个 ticker
case 仍依赖主循环回到 `select`：预算调大到接近或超过上传总耗时，等于取消这道闸，
关闭会显得卡死、周期上传检查也被推迟。

不要把心跳挪回 `select` 的 case。它看起来更简洁，但主循环内的工作是同步的，
任何一次长时间阻塞都会让心跳静默失效，进而触发 `AdoptOrphans` 误接管。
ticker 按时触发不代表代码会执行它。

## 已知缺口

**集成测试覆盖不足**（Task 11 跳过）。现有 `test/integration/trace_e2e_test.go`
仅覆盖「主站采集 → 写入 Redis 队列」，其后的 uploader 消费、OSS 上传、查询回读
在代码注释中明确标注为 simulation 占位。Task 8/9 的上限与高水位目前只有单元测试：
测的是 `shouldPauseClaim` 与 `watermarkFlushTargets` 两个抽出的纯函数，
未验证「主循环真的在高水位下暂停消费又恢复」这一组合行为。

上述队列键 bug 正是这一空白导致的——两侧单元测试各自通过，唯独没有测过两侧接得上。

补齐的主要障碍是 uploader 主循环内联在 `cmd/trace-uploader/main.go` 的 `main()` 中，
测试无法驱动。需先抽出可调用的 `runLoop`。所需依赖均已就绪：
`traceObjectStore` 接口已有 fake 实现，`miniredis` 已是 go.mod 正式依赖，
因此集成测试可不依赖外部 Redis 进程、不碰真实 OSS。

**测试静默跳过**。`test/integration/` 用 `-tags=integration` 加 `SKIP_REDIS_TESTS`
控制，`TestNewConsumer_*` 在无 Redis 环境会 SKIP。跳过不失败，CI 中漏设变量
不会有任何提示。建议改用 miniredis 消除外部依赖。

**worker pool 过载的集成验证**有意未做。「池满即丢弃并计数」已有单元覆盖，
集成层要稳定造出池满状态须依赖并发压时序，会成为随机失败的来源。

## 验证状态

`go build` 与 `go test ./cmd/... ./common/... ./middleware/...` 全部通过
（`main.go` 报 `web/classic/dist` 缺失，为前端未构建所致，已确认基线同样存在）。
`go vet` 的 5 项告警位于 `common/email_test.go` 与 `common/custom-event.go`，
均未被本次工作改动，属基线既有。

`docker compose config` 校验通过。K8s 清单经 YAML 解析核对，
ConfigMap 9 个键与 env 引用完全对应，无悬空引用也无未使用键。

评审修复的验证：轮次预算做了反向验证——把条件改为永假以模拟原先的无预算行为，
测试耗时 0.25s（6 个会话 ×40ms 全部跑完）并失败；恢复后 0.08s 通过。
时间相关测试连跑 5 次无偶发。

`-race` 未能执行：本机无 gcc，`CGO_ENABLED=1` 下 cgo 构建失败。
新增的两个 goroutine 改以人工审查确认并发安全——后台上报器仅访问
`traceDroppedCount`（`atomic.AddInt64`/`SwapInt64`）与
`traceDropLastLoggedUnixNano`（`atomic.Int64`），心跳 goroutine 仅读
`Consumer` 的 `rdb` 与 `heartbeatKey` 两个不可变字段，go-redis 客户端自身
并发安全。有 gcc 的环境值得补跑一次 `-race` 复核。

`gofmt -l` 报告的 `common/constants.go`、`common/ssrf_protection.go`、
`cmd/trace-uploader/consumer.go` 均为基线既有（后者缺文件末尾换行，
已核对基线版本末字节为 `}`），本次未改动这三处格式。
