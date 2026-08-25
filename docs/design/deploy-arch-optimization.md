# new-api 生产部署架构优化设计

**文档版本**: v1.0  
**创建日期**: 2026-08-25  
**作者**: chb  
**状态**: 提案

---

## 一、概述

本文档旨在分析 new-api 当前生产部署架构的单点故障风险与可用性瓶颈，提出基于阿里云产品的高可用改造方案，消除所有单点，实现跨可用区容灾与滚动更新零中断。

### 1.1 背景

new-api 是一个 AI API 网关/代理，聚合 40+ 上游 AI 提供商（OpenAI、Claude、Gemini、AWS Bedrock 等）为统一 API，提供用户管理、计费、限流、令牌门户与会话轨迹归档功能。

当前生产部署在单台阿里云 ECS 上，采用自建 k3s + hostPath 存储方案。随着业务增长，单点故障风险与数据持久化隐患日益凸显，亟需向高可用架构演进。

### 1.2 优化目标

1. **消除单点故障**：任意单一节点/可用区故障时服务不中断
2. **数据持久化保障**：数据库自动备份、PITR、主从冗余
3. **滚动更新零中断**：应用发版时无用户可感知的服务中断
4. **水平扩展能力**：支持按负载自动扩缩容
5. **运维复杂度可控**：优先使用托管服务，降低自维护成本

---

##二、当前架构分析

### 2.1 拓扑结构

![当前架构](./images/deploy-arch-current.png)

当前架构特征：

- **入口层**：宿主机雷池 WAF（TLS 终结 + 反代）→ k3s NodePort
- **计算层**：单台 ECS，k3s server 与 agent 同机，应用 `replicas=1`
- **数据层**：
  - PostgreSQL 15 / Redis：自建 StatefulSet，hostPath 裸盘
  - 会话轨迹：阿里云 Redis（队列）+ OSS（归档）
- **管理**：Kuboard 部署在集群内（`deploy/k3s/kuboard.yaml`）

### 2.2 单点故障分析

| 组件 | 单点风险 | 故障影响 |
|------|---------|---------|
| **ECS 宿主机** | 硬件故障、OS 崩溃、可用区中断 | 全站不可用 |
| **雷池 WAF** | 唯一入口，无 SLB 兜底 | 南北向流量全断 |
| **k3s etcd** | 单副本，无备份 | 集群元数据丢失，需重建 |
| **new-api Pod** | `replicas=1`，滚动更新时旧 Pod 先下线 | 发版期间 503 |
| **PostgreSQL** | 单实例，无从库，hostPath 裸盘 | 数据库故障 = 全站只读或不可用 |
| **Redis 缓存** | 单实例，hostPath 裸盘 | 限流/批更/缓存全失效 |

### 2.3 数据持久化风险

| 风险点 | 现状 | 后果 |
|--------|------|------|
| **无自动备份** | PG / Redis 均无定时 dump | 数据损坏无法恢复到最近可用点 |
| **无 PITR** | 无法回溯到任意时间点 | 误操作（批量删除）后无法精确恢复 |
| **hostPath 单盘** | 数据与系统盘同盘 | 磁盘损坏 = 数据全丢 |
| **无跨可用区冗余** | 所有数据在华北2A 单个可用区 | 可用区级故障（火灾、光缆）= 数据全丢 |

### 2.4 滚动更新中断

当前 HPA 配置 `min=1/max=5`，但实际稳定在 `replicas=1`。滚动更新时：

1. 创建新 Pod（拉镜像 + 启动 ~30-60s）
2. 新 Pod Ready 后，旧 Pod 收到 SIGTERM
3. 旧 Pod 宽限期（默认 30s）内处理完飞行中请求后退出

**问题**：步骤 1-2 之间，集群只有 1 个新 Pod 在冷启动，0 个 Ready Pod，所有新请求返回 503。

---

##三、高可用架构设计

### 3.1 目标拓扑

![高可用架构](./images/deploy-arch-ha.png)

### 3.2 核心改造点

#### 3.2.1 双可用区 + 跨可用区入口

- **SLB（负载均衡）**：双可用区（华北2A + 华北2B），健康检查 + 自动摘除故障节点
- **雷池 WAF**：从宿主机单实例改为集群内 Deployment，`replicas≥2`，通过 `podAntiAffinity` 强制跨可用区分布
- **k8s 集群**：3 Master 节点（每可用区至少 1 个），etcd 集群自动选主，单 Master 故障时剩余节点继续服务

#### 3.2.2 应用层多副本跨节点

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: new-api
spec:
  replicas: 2  # 最小 2 副本，HPA 可扩至 10
  strategy:
    type: RollingUpdate
    rollingUpdate:
      maxUnavailable: 0      # 滚动更新时始终保证至少 2 个 Ready
      maxSurge: 1
  template:
    spec:
      affinity:
        podAntiAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
          - labelSelector:
              matchLabels:
                app: new-api
            topologyKey: kubernetes.io/hostname  # 强制跨节点
      containers:
      - name: new-api
        readinessProbe:
          httpGet:
            path: /health
            port: 3000
          initialDelaySeconds: 10
          periodSeconds: 5
        lifecycle:
          preStop:
            exec:
              command: ["/bin/sh", "-c", "sleep 15"]  # 优雅下线
```

**零中断保障**：
- `maxUnavailable=0`：新 Pod Ready 之前，旧 Pod 不会被删除
- `readinessProbe`：新 Pod 通过健康检查后才加入 Service 后端
- `preStop` + 宽限期：旧 Pod 收到 SIGTERM 后 sleep 15s，确保 iptables 规则更新完成后再停止接受新连接

#### 3.2.3 数据层全托管

| 组件 | 现状 | 改造方案 | 可用性提升 |
|------|------|---------|-----------|
| **PostgreSQL** | 自建 StatefulSet，hostPath | RDS PostgreSQL 高可用版（主从） | 自动故障切换 <30s，自动备份 + 7 天 PITR |
| **Redis 缓存** | 自建 StatefulSet，hostPath | 云数据库 Redis 主从版 | 持久化 + AOF，自动故障切换，数据可靠性 99.95% |
| **应用存储 /data /logs** | hostPath 绑定宿主机目录 | NAS 或云盘 PVC | 跨节点共享，自动快照，三副本冗余 |
| **会话轨迹队列** | 已使用云 Redis | 保持不变 | 已托管 |
| **轨迹归档** | 已使用 OSS | 保持不变 | 数据可靠性 99.995% |

**RDS PostgreSQL 高可用版**：
- 主从架构，跨可用区部署
- 自动备份：每天全量 + binlog 实时归档
- PITR：支持恢复到 7 天内任意秒级时间点
- 故障切换：主库故障时自动提升从库为主，切换时间 <30s

**云数据库 Redis 主从版**：
- 主从架构，AOF 持久化
- 自动故障切换，切换时间 <30s
- 数据可靠性 99.95%（三副本存储）

**NAS PVC**：
- 阿里云 NAS 文件系统，挂载为 k8s PVC
- 多个 Pod 可同时读写（ReadWriteMany）
- 自动快照，支持跨可用区挂载
- 适合日志、上传文件等共享存储场景

#### 3.2.4 trace-uploader 并发安全

现状：单消费者，无并发保护。改造为多副本 + 消费者锁：

```go
// 伪代码：消费者锁实现
func (u *Uploader) Run(ctx context.Context) {
    lockKey := "trace:uploader:lock"
    lockTTL := 30 * time.Second
    instanceID := uuid.New().String()

    for {
        // SETNX 获取锁
        ok := redis.SetNX(lockKey, instanceID, lockTTL)
        if !ok {
            time.Sleep(5 * time.Second)
            continue
        }

        // 获得锁，开始消费
        for ctx.Err() == nil {
            // BLPOP trace:queue
            item := redis.BLPop("trace:queue", 5*time.Second)
            if item != nil {
                u.processItem(item)
            }
            // 续租锁
            redis.Expire(lockKey, lockTTL)
        }

        // 释放锁
        redis.Del(lockKey)
        break
    }
}
```

- 多副本（`replicas≥2`）同时运行，但同一时刻只有一个实例持有锁在消费
- 持锁实例故障时，锁 TTL 过期后其他实例自动接管
- 避免重复消费同一 session 的轨迹事件

### 3.3 成本估算（华北2 区域，按量付费）

| 资源 | 规格 | 月成本（元） | 备注 |
|------|------|-------------|------|
| **SLB 标准版** | 公网 10Mbps | ~200 | 流量费另计 |
| **ECS（k8s Master）** | 2C4G × 3 台 | ~900 | 高可用 etcd 集群 |
| **ECS（k8s Worker）** | 4C8G × 2 台 | ~1200 | 应用 Pod 运行节点 |
| **RDS PostgreSQL 高可用版** | 4C16G，500GB | ~2800 | 主从架构 |
| **云 Redis 主从版** | 4GB | ~400 | 缓存 + 限流 |
| **云 Redis 标准版** | 2GB | ~200 | 轨迹队列（已在用） |
| **NAS 容量型** | 100GB | ~35 | 应用共享存储 |
| **OSS 标准存储** | 500GB | ~60 | 轨迹归档（已在用） |
| **合计** | - | **~5795** | 不含流量费与快照费 |

**对比现状成本**：
- 当前单 ECS（8C16G）：~600 元/月
- 改造后增量成本：~5200 元/月
- **换取**：99.95% 可用性（从 95% 单点提升）、数据可靠性 99.995%、滚动更新零中断

---

## 四、实施计划

### 4.1 阶段划分

#### 阶段 0：准备期（1 周）

- [ ] 申请华北2B 可用区配额（ECS、RDS、NAS）
- [ ] 创建 RDS PostgreSQL 高可用版实例（主华北2A，从华北2B）
- [ ] 创建云 Redis 主从版实例
- [ ] 创建 NAS 文件系统
- [ ] 准备 3 台 ECS 作为 k8s Master 节点
- [ ] 编写数据迁移脚本（PG dump + Redis RDB）

#### 阶段 1：数据层迁移（灰度验证，2 周）

**目标**：将 PostgreSQL 与 Redis 迁移到托管服务，现有业务不中断。

1. **PG 数据迁移**
   - 使用 `pg_dump` 导出现有数据
   - 导入到 RDS 实例
   - 开启 RDS → 自建 PG 的双写（应用层改造）
   - 灰度验证 1 周，确认数据一致性
   - 切换读流量到 RDS
   - 停止自建 PG，删除 hostPath 卷

2. **Redis 数据迁移**
   - 使用 `redis-cli --rdb` 导出
   - 导入到云 Redis
   - 开启双写（应用层改造）
   - 灰度验证 1 周
   - 切换读流量到云 Redis
   - 停止自建 Redis

3. **应用存储迁移**
   - 创建 NAS PVC
   - 拷贝 `/data` 与 `/app/logs` 到 NAS
   - 修改 Deployment volumeMounts 指向 NAS PVC
   - 重启 Pod 验证

**回滚预案**：
- 保留自建 PG / Redis Pod 不删除，问题时秒级切回
- 双写期间数据以自建实例为准

#### 阶段 2：控制平面高可用（1 周）

**目标**：k3s 单 Master 改造为 k8s 3 Master 高可用集群。

1. 在华北2A 创建 2 台 ECS，华北2B 创建 1 台 ECS（2C4G）
2. 使用 `kubeadm` 初始化 3 Master 高可用集群
3. 配置外部 etcd 或使用 stacked etcd（3 副本）
4. 将现有 k3s 工作负载迁移到新集群：
   - 导出 YAML：`kubectl get all --all-namespaces -o yaml > backup.yaml`
   - 修改 `nodeSelector`/`nodeAffinity`（如有）
   - 在新集群 `kubectl apply -f backup.yaml`
5. 验证所有 Pod Running
6. 切换 DNS 到新集群 Ingress 入口
7. 停止旧 k3s 集群

**回滚预案**：
- DNS 切回旧集群
- 新集群保留 1 周后销毁

#### 阶段 3：应用层多副本改造（1 周）

**目标**：应用 Pod 改为多副本跨节点，SLB 入口替代宿主机 WAF。

1. **SLB 创建**
   - 创建公网 SLB（华北2，多可用区）
   - 后端挂载 2 个可用区的 k8s Worker 节点
   - 配置健康检查：`GET /health` 返回 200

2. **WAF 集群化**
   - 将雷池 WAF 从宿主机迁移到 k8s Deployment
   - `replicas=2`，`podAntiAffinity` 强制跨可用区
   - Service 类型改为 NodePort，SLB 后端指向 NodePort

3. **应用多副本**
   - `new-api`：`replicas: 2`，加 `podAntiAffinity`
   - `token-portal`：`replicas: 2`
   - `trace-uploader`：`replicas: 2`，加消费者锁逻辑（见 3.2.4）

4. **滚动更新验证**
   - 模拟发版：`kubectl set image deployment/new-api ...`
   - 监控 Service 后端 Pod 数量，确保始终 ≥1 个 Ready
   - 并发压测，确认无 503

**回滚预案**：
- DNS 切回宿主机 WAF IP
- `replicas` 改回 1

#### 阶段 4：监控与演练（持续）

1. **监控接入**
   - Prometheus + Grafana 采集 k8s / RDS / Redis 指标
   - 配置告警：Pod 不健康、RDS 主从切换、Redis 内存 >80%

2. **故障演练**
   - 手动停止 1 台 k8s Master，验证集群可用
   - 手动停止 1 个可用区的 Worker 节点，验证流量切换
   - 手动触发 RDS 主从切换，验证应用重连

3. **文档沉淀**
   - 编写 Runbook：常见故障处理 SOP
   - 记录架构决策（ADR）

### 4.2 风险与缓解

| 风险 | 概率 | 影响 | 缓解措施 |
|------|------|------|---------|
| **数据迁移丢失** | 低 | 高 | 双写验证 + 1 周灰度 + 保留旧实例 |
| **RDS 性能不如自建** | 中 | 中 | 提前压测，规格不足时升配 |
| **多副本引入数据竞争** | 低 | 中 | trace-uploader 加消费者锁 |
| **成本超预算** | 高 | 低 | 分阶段实施，按需开启 HPA |
| **新集群稳定性未知** | 中 | 高 | 灰度期保留旧集群 1 周，DNS 秒级切回 |

---

## 五、验收标准

1. **可用性指标**
   - [ ] 月度可用率 ≥99.95%（允许月故障时间 ≤21.6 分钟）
   - [ ] 单可用区故障时服务不中断
   - [ ] RTO（恢复时间目标）≤ 5 分钟
   - [ ] RPO（恢复点目标）≤ 5 分钟

2. **滚动更新零中断**
   - [ ] 并发 100 QPS 压测，发版期间 5xx 率 = 0
   - [ ] P99 延迟增幅 <10%

3. **数据持久化**
   - [ ] RDS 自动备份已开启，保留 7 天
   - [ ] 执行一次 PITR 演练，成功恢复到指定时间点
   - [ ] Redis AOF 已开启，手动重启实例后数据完整

4. **可观测性**
   - [ ] Grafana 大盘展示所有核心指标（QPS、延迟、错误率、Pod 健康）
   - [ ] 告警规则已配置并验证触发

---

## 六、附录

### A. 参考文档

- [阿里云 RDS PostgreSQL 高可用版](https://help.aliyun.com/document_detail/96772.html)
- [阿里云 Redis 主从版](https://help.aliyun.com/document_detail/26350.html)
- [Kubernetes Pod Anti-Affinity](https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/#affinity-and-anti-affinity)
- [Kubernetes Rolling Update Best Practices](https://kubernetes.io/docs/tutorials/kubernetes-basics/update/update-intro/)

### B. 变更记录

| 版本 | 日期 | 作者 | 变更说明 |
|------|------|------|---------|
| v1.0 | 2026-08-25 | chb | 初始版本 |

### C. 架构决策记录（ADR）

#### ADR-001: 数据库选型 — RDS vs 自建

**上下文**：现有 PostgreSQL 自建在 k8s StatefulSet，hostPath 存储，无自动备份。

**决策**：迁移到 RDS PostgreSQL 高可用版。

**理由**：
- 自动备份 + PITR 开箱即用
- 主从自动故障切换，RTO <30s
- 性能监控与慢查询分析工具完善
- 运维成本低于自建（无需人工值守、打补丁、调优）

**代价**：
- 月成本增加 ~2800 元
- 锁定云厂商（迁移成本高）

**替代方案**：
- Patroni + Consul：自建 HA，复杂度高，需专人维护
- Crunchy Data Operator：云原生方案，但需深度调优

#### ADR-002: 应用存储选型 — NAS vs 云盘

**上下文**：应用需要持久化日志与上传文件，多 Pod 需同时读写。

**决策**：使用 NAS（容量型）+ ReadWriteMany PVC。

**理由**：
- 支持多 Pod 同时挂载（云盘仅支持单 Pod）
- 容量弹性扩展，无需提前规划
- 性能满足日志写入场景（顺序写 150MB/s）

**代价**：
- IOPS 低于 SSD 云盘（不适合数据库）
- 跨可用区访问有轻微延迟（<5ms）

**替代方案**：
- 云盘：需为每个 Pod 分配独立 PVC，日志收集复杂化
- OSS-FUSE：适合冷数据，不适合热日志（元数据操作慢）

---

## 七、总结

本设计方案通过双可用区 + 全托管数据层 + 应用多副本改造，将 new-api 从单点架构演进为高可用架构，消除所有单点故障风险，实现滚动更新零中断与数据持久化保障。

**核心收益**：
- 可用性从 95%（单点）提升至 99.95%（双可用区 + 主从冗余）
- 数据可靠性从无保障提升至 99.995%（RDS 自动备份 + OSS）
- 滚动更新从分钟级中断降至零中断
- 水平扩展能力：支持 HPA 自动扩缩容，应对流量峰值

**实施周期**：约 5 周（数据迁移 2 周 + 控制平面 1 周 + 应用层 1 周 + 演练 1 周）

**增量成本**：约 5200 元/月，换取 4 个 9 的可用性承诺与数据安全保障。

---

**批准签名**：

- 技术负责人：____________  日期：______
- 运维负责人：____________  日期：______
- 产品负责人：____________  日期：______
