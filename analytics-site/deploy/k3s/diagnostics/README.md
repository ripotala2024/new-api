# analytics-site K3s 只读诊断包

这个目录提供两台机器都可以执行的离线诊断工具：

- `bin/diagnose-analytics-k3s.sh`：使用当前 kubeconfig 的 `kubectl` 做只读采集，输出脱敏结果目录和 `.tar.gz`。
- `bin/compare-results.py`：离线比较正常机和故障机的两个结果目录或结果包。
- `lib/redact.py`、`lib/derive.py`：敏感字段脱敏、cgroup/事件/退出原因提取和自动分类。

## 采集

在每台机器上分别执行。`kubectl` context 必须指向目标 K3s 集群，调用者需要对目标 namespace 有 Pod、事件、节点、ConfigMap 和 StatefulSet 的只读权限；缺少某项权限时脚本会记录 `capability-matrix.tsv` 并继续采集。

```bash
chmod +x bin/diagnose-analytics-k3s.sh
bin/diagnose-analytics-k3s.sh \
  --label normal-1 \
  --namespace newapi-master \
  --out ./diagnostics

bin/diagnose-analytics-k3s.sh \
  --label faulty-1 \
  --namespace newapi-master \
  --out ./diagnostics
```

如果希望避免通过 selector 选择到其他 Pod，可以指定 Pod；如果需要 Portal 运行时的预热状态，可以显式提供一个已经可访问的只读地址：

```bash
bin/diagnose-analytics-k3s.sh \
  --label faulty-1 \
  --pod analytics-site-0 \
  --portal-url https://analytics.example.invalid/api
```

`--portal-url` 应填写分析站 API 前缀（例如 `https://analytics.example.invalid/api`），脚本只发送 `GET /preaggregates`，不自动 port-forward、不附加 Authorization、Cookie 或任何 Secret。没有地址时不会访问 Portal；ConfigMap 默认值和 Portal 持久化覆盖会在报告中明确区分。该接口受应用认证保护，未附加凭据时返回 401 只表示“Portal 状态未读取”，不会影响其他 K3s 证据采集。

## 对比

```bash
bin/compare-results.py \
  ./diagnostics/analytics-k3s-normal-1-<timestamp> \
  ./diagnostics/analytics-k3s-faulty-1-<timestamp> \
  --json-out ./diagnostics/comparison.json \
  --markdown-out ./diagnostics/comparison.md
```

对比工具不会调用 Kubernetes。它会对照退出原因、Previous 日志错误签名、重启计数、探针、Warning 事件、节点压力、cgroup 内存/oom 计数、临时盘字节与 inode、资源限制和 live ConfigMap 观测值，并把证据分为 OOM、驱逐、探针失败、应用崩溃、SIGKILL/未知或未知。单独的退出码 137、`CrashLoopBackOff` 或应用内 400 MB DuckDB 预算不会被自动当作 OOM。

## 采集边界

脚本只使用 `get`、`describe`、`logs`、`exec`、`auth can-i`、`version` 和 `top`。`exec` 只读取固定的 `/proc`、`/sys/fs/cgroup`、`/proc/pressure`、`df/stat` 路径以及 `/data/warm-resource.json`；`--include-du` 只对 `/tmp` 和 `/data/spill` 执行受限 `du`。脚本不会调用 `apply`、`patch`、`create`、`replace`、`delete`、`rollout`、`restart`、`set` 或 `scale`，不会重启 Pod 或修改生产配置。

脚本不会请求或读取 Kubernetes Secret，不读取完整进程环境、`/proc/*/environ`、投射 ServiceAccount token、kubeconfig 内容或运行时加密配置。Pod spec 中的 Secret 引用只保留引用结构（不读取值，标识默认哈希）；日志、事件、ConfigMap 和 JSON 还会经过第二层正则脱敏，节点/Pod/IP 等标识默认稳定哈希。结果包只保留上限内的 current/previous 日志，原始临时文件会在退出时删除。

如果容器运行时把 cgroup v2 挂载在非标准可见路径，固定路径采集会记录 `unavailable`；脚本不会通过动态路径或宿主 root cgroup 猜测容器内存。

默认结果会对 namespace、Pod、容器、节点、IP 和 selector 做稳定哈希；只有在受控内部传输且确实需要原始标识时才使用 `--keep-identifiers`。

## 当前源码基线

脚本记录 `ripotala2024/new-api` `main` 的源码引用。部署模板默认 `ANALYTICS_DUCKDB_MEMORY_MB=400`、`ANALYTICS_DUCKDB_THREADS=1`、`ANALYTICS_DUCKDB_SPILL_MB=4096`、自动预热开启且历史回看 60 天；StatefulSet 默认内存 limit 为 1 GiB、ephemeral-storage limit 为 512 MiB、`/tmp` emptyDir 为 128 MiB。400 MB 是 DuckDB 单引擎预算，不等于容器 RSS 上限。`admin_cache.go` 的历史预热按最多 60 个自然日生成目标，每个目标有 5 分钟任务上下文，资源守护会依据 cgroup v2 working set 和 pressure 让行或取消低优先级预热。

结果包是诊断证据，不是对生产安全或持续可用性的保证。两个结果的 Pod 身份如果不同，Previous 日志和 cgroup 计数不能当成连续时间序列；缺少权限或资源已经被 kubelet 回收时，应以 `capability-matrix.tsv` 的 `unavailable` 为准。
