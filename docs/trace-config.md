# 会话轨迹配置参考

本文是轨迹功能全部环境变量的完整参考，重点说明各项资源边界的作用、默认值来源以及相互约束关系。

功能介绍、数据格式与架构设计见 [trace-feature.md](./trace-feature.md)；可直接复制的配置示例见项目根目录 `.env.trace.example`。

配置分两侧，分别由不同进程读取，配错位置不会报错、只会不生效：

- **主站侧**：由 new-api 主服务读取，负责采集与写入 Redis 队列。
- **Uploader 侧**：由 trace-uploader 读取，负责从队列消费、聚合并上传 OSS。

唯一的例外是 `TRACE_QUEUE_KEY`，两侧都会读取，必须配置成相同值。

## 主站侧

### 全局开关

`TRACE_ENABLED`（默认 `false`）关闭时主站完全不采集轨迹，下列各项均不生效。

### 独立 Trace Redis

轨迹写入默认与主业务共用 `REDIS_CONN_STRING`。共用可以跑，但生产建议分开：轨迹量突增时会挤占连接池，拖慢计费、限流等关键路径，而轨迹本身是可丢的辅助数据，不值得影响主链路。

`TRACE_REDIS_CONN_STRING` 留空即回退共享 Redis，本地开发够用。因此 `docker-compose.yml` 没有内置独立 Redis 容器——避免所有开发者都多跑一个实例。生产环境自行部署独立实例后填入此项即可，格式与 `REDIS_CONN_STRING` 相同。

`TRACE_REDIS_POOL_SIZE`（默认 `10`）与 `TRACE_REDIS_WRITE_TIMEOUT_MS`（默认 `2000`）仅在配置了独立实例时生效。写入超时后放弃当前记录，不阻塞请求主链路。

### 采集 worker

`TRACE_WORKER_POOL_SIZE`（默认 `100`）控制异步写入的并发。池满时新记录**直接丢弃并计数**，不排队、不阻塞请求——轨迹在高负载下是尽力而为，不保证不丢。这是有意的取舍：为了保住轨迹而拖慢真实请求不划算。丢弃计数会输出到日志，若持续增长说明池偏小或 Redis 写入偏慢。

### 捕获上限

`TRACE_REQUEST_MAX_BYTES` 与 `TRACE_RESPONSE_MAX_BYTES`（均默认 `1048576`，即 1 MiB）限制单条记录捕获的请求体与响应体大小。超出部分截断，记录上会带截断标记，便于查询时区分「内容本来就短」和「被截断了」。

上限是必需的：请求体要全量进内存才能写入队列，没有上限时单个大请求就能显著放大主站内存占用。

### 查询侧读取上限

`TRACE_READ_MAX_BYTES`（默认 `8388608`，即 8 MiB）限制单次查询从 OSS 读取的字节数。会话文件可能远大于此值，读取从文件**尾部**开始，优先返回最新记录。

### 实例标识

`INSTANCE_ID` 写入每条轨迹的 `instance_id` 字段，用于追溯记录来源。取值优先级为 `HOSTNAME` > `INSTANCE_ID` > hostname 系统调用。容器环境通常已自带 `HOSTNAME`，此项一般不会生效，仅在非容器部署或需覆盖来源标识时才需要设置。

## Uploader 侧

### OSS 连接

`TRACE_OSS_ENDPOINT`、`TRACE_OSS_BUCKET` 为必填。`TRACE_OSS_ACCESS_KEY_ID` 与 `TRACE_OSS_ACCESS_KEY_SECRET` 生产环境必须用 Secret 存储，不要明文写进配置文件或镜像。

### 上传触发条件

`TRACE_SESSION_TIMEOUT`（默认 `1800`，即 30 分钟）是会话空闲多久后触发上传。`TRACE_UPLOAD_INTERVAL`（默认 `3600`）是兜底扫描周期。

### 有界聚合

这三项解决的是一个具体故障：早期空闲超时是**唯一**的上传触发条件，于是持续活跃的会话永远不会超时，记录一直堆在 uploader 内存里直到进程被 OOM 杀掉。而 OOM 的后果不止是进程重启——processing list 里的记录得不到确认，新实例启动后会重复消费同一批，重复上传。

| 变量 | 默认值 | 作用 |
| --- | --- | --- |
| `TRACE_SESSION_MAX_RECORDS` | `50` | 单会话累积多少条即上传 |
| `TRACE_SESSION_MAX_BYTES` | `4194304`（4 MiB） | 单会话累积多少字节即上传 |
| `TRACE_AGGREGATOR_MAX_BYTES` | `201326592`（192 MiB） | 全局高水位 |

记录数与字节数两个维度都需要：少量长上下文记录可能比大量短记录更占内存，只卡记录数拦不住。

全局高水位是真正约束进程的那道闸。单会话上限管不住总量——多个会话同时活跃、各自都没超标，总量仍会一直涨。达到高水位后 uploader 暂停从队列取新记录，优先把已缓冲的会话上传掉，腾出内存再恢复消费。暂停期间记录安全留在 Redis，不会丢。

三项**均只接受正整数**。填 `0` 或负数会被忽略并回落默认值,因为「上限为 0」等于取消上限，恰好恢复了要防的问题。

### 高水位与容器内存上限的关系

高水位必须显著低于容器 memory limit 才有保护意义。默认 192 MiB 是按 512 MiB limit 留足余量估的：高水位只管聚合缓冲，OSS 上传缓冲、Go runtime 开销、GC 尚未回收的对象都在它之外。

**调高 `TRACE_AGGREGATOR_MAX_BYTES` 时必须同步调高容器 memory limit**，否则会先被 OOMKill 再触发高水位，等于这道闸没装。同理，`TRACE_AGGREGATOR_MAX_BYTES` 也要显著大于 `TRACE_SESSION_MAX_BYTES`，否则单个会话就能长期顶住高水位，让 uploader 一直处于暂停消费的状态。

现有部署配置中 `docker-compose.yml` 与 `deploy/k8s/trace-uploader.yaml` 都已设 512 MiB limit。

### 队列键（两侧共读）与实例标识

`TRACE_QUEUE_KEY`（默认 `trace:queue`）由**两侧共同读取**，是主站与 uploader 唯一的交汇点。两侧必须一致，只在一侧设置会让记录堆在写入侧的键上而无人消费，且查询侧看不到数据、日志也不报错。

留空或只填空格会回落默认值，不会真的用空字符串作键——向 `""` 执行 RPUSH 是会成功的，那等于静默丢弃全部记录。

`TRACE_INSTANCE_ID` 用于隔离 processing list 与存活心跳，留空则取容器 hostname。

K8s Deployment 每次重启都会换 Pod 名，旧 processing list 会被其他副本当作「死实例遗留」接管——这是设计好的行为，在途记录不会丢。若希望 Pod 重启后仍认领自己的在途记录，需改用 StatefulSet 并将此项设为稳定的序号名。

## 排查对照

| 现象 | 优先检查 |
| --- | --- |
| 队列持续堆积，OSS 无新文件 | `TRACE_QUEUE_KEY` 两侧是否一致 |
| 轨迹有缺失且日志有丢弃计数 | `TRACE_WORKER_POOL_SIZE` 是否偏小 |
| 记录内容被截断 | `TRACE_REQUEST_MAX_BYTES` / `TRACE_RESPONSE_MAX_BYTES` |
| uploader 反复 OOMKill | `TRACE_AGGREGATOR_MAX_BYTES` 是否高于容器 limit |
| 日志持续出现高水位告警 | 上传是否受阻（OSS 凭证、网络），或高水位设置偏低 |
| 查询看不到最新记录 | 会话尚未触发上传，属预期；确认空闲超时与聚合上限 |
| 大会话查询结果不全 | `TRACE_READ_MAX_BYTES`，读取从文件尾部开始 |
