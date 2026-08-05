# Trace Uploader Kubernetes 部署指南

## 概述

trace-uploader 是独立的轨迹上传服务，从 Redis 队列消费 new-api 写入的轨迹数据，聚合后上传到阿里云 OSS。

## 架构

```
new-api Pod (TRACE_ENABLED=true)
    ↓ 写入
Redis (trace:queue)
    ↓ BLPOP 消费
trace-uploader Pod (replicas: 2-3)
    ↓ 聚合 + 上传
阿里云 OSS (traces/{token_id}/{session_id}/*.jsonl)
```

## 部署步骤

### 1. 创建 Secret（OSS 凭据）

```bash
# 方式 1: 从环境变量创建
kubectl create secret generic trace-uploader-oss \
  --namespace=newapi-master \
  --from-literal=access-key-id="${OSS_ACCESS_KEY_ID}" \
  --from-literal=access-key-secret="${OSS_ACCESS_KEY_SECRET}"

# 方式 2: 从文件创建
echo -n "LTAI5txxxxxxxxxxxxxx" > /tmp/access-key-id
echo -n "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxx" > /tmp/access-key-secret
kubectl create secret generic trace-uploader-oss \
  --namespace=newapi-master \
  --from-file=access-key-id=/tmp/access-key-id \
  --from-file=access-key-secret=/tmp/access-key-secret
rm /tmp/access-key-*
```

### 2. 修改 ConfigMap（可选）

编辑 `deploy/k8s/trace-uploader.yaml` 中的 ConfigMap，根据实际环境调整：

```yaml
data:
  oss-endpoint: "oss-cn-hangzhou.aliyuncs.com"  # 改为你的 Bucket 所在地域
  oss-bucket: "new-api-traces"                  # 改为你的 Bucket 名称
  redis-conn-string: "redis://:123456@redis:6379/0"  # 改为实际 Redis 连接串
  upload-interval: "3600"    # 1小时（根据负载调整）
  session-timeout: "1800"    # 30分钟（根据会话长度调整）
```

### 3. 部署 trace-uploader

```bash
# 应用配置
kubectl apply -f deploy/k8s/trace-uploader.yaml

# 验证部署
kubectl get pods -n newapi-master -l app=trace-uploader
kubectl logs -n newapi-master -l app=trace-uploader --tail=50
```

### 4. 启用 new-api 轨迹写入

修改 new-api Deployment，添加环境变量：

```yaml
env:
- name: TRACE_ENABLED
  value: "true"
```

或者更新 ConfigMap：

```bash
kubectl patch configmap new-api-config -n newapi-master \
  --type merge -p '{"data":{"TRACE_ENABLED":"true"}}'

# 重启 new-api Pod 使配置生效
kubectl rollout restart deployment new-api -n newapi-master
```

## 验证部署

### 1. 检查 Pod 状态

```bash
# 查看 Pod 运行状态
kubectl get pods -n newapi-master -l app=trace-uploader

# 预期输出：
# NAME                              READY   STATUS    RESTARTS   AGE
# trace-uploader-xxxxxxxxxx-xxxxx   1/1     Running   0          2m
# trace-uploader-xxxxxxxxxx-xxxxx   1/1     Running   0          2m
```

### 2. 查看日志

```bash
# 查看启动日志
kubectl logs -n newapi-master -l app=trace-uploader --tail=100

# 预期输出：
# Starting trace uploader, upload interval: 3600 seconds
# Trace uploader started, waiting for records...
```

### 3. 检查 Redis 队列

```bash
# 进入 Redis Pod
kubectl exec -it -n newapi-master redis-xxxxxx -- redis-cli -a 123456

# 检查队列长度
127.0.0.1:6379> LLEN trace:queue
(integer) 0

# 查看最近的记录（不消费）
127.0.0.1:6379> LRANGE trace:queue 0 2
```

### 4. 测试轨迹写入

```bash
# 向 new-api 发送测试请求
curl -X POST http://your-new-api/v1/chat/completions \
  -H "Authorization: Bearer your-token" \
  -H "Content-Type: application/json" \
  -H "x-claude-code-session-id: test-session-123" \
  -d '{
    "model": "gpt-4",
    "messages": [{"role": "user", "content": "Hello"}]
  }'

# 等待 30 分钟后，检查 OSS
# 预期路径: traces/{token_id}/test-session-123/2026-08-05-15-{hostname}.jsonl
```

### 5. 检查 OSS 文件

使用阿里云控制台或 ossutil 工具：

```bash
# 安装 ossutil
# https://help.aliyun.com/document_detail/120075.html

# 列出上传的文件
ossutil ls oss://new-api-traces/traces/ --recursive

# 下载并查看轨迹文件
ossutil cp oss://new-api-traces/traces/123/test-session-123/2026-08-05-15-hostname.jsonl ./
cat 2026-08-05-15-hostname.jsonl | jq .
```

## 扩容与调优

### 副本数调整

```bash
# 增加到 3 个副本（提高吞吐）
kubectl scale deployment trace-uploader -n newapi-master --replicas=3

# 减少到 1 个副本（降低资源消耗）
kubectl scale deployment trace-uploader -n newapi-master --replicas=1
```

### 资源配额调整

根据实际负载调整 `deploy/k8s/trace-uploader.yaml`：

```yaml
resources:
  requests:
    memory: "256Mi"  # 队列积压大时增加
    cpu: "200m"      # 上传频繁时增加
  limits:
    memory: "1Gi"
    cpu: "1000m"
```

### 上传策略调优

编辑 ConfigMap：

```bash
kubectl edit configmap trace-uploader-config -n newapi-master
```

调整参数：

- **upload-interval**: 队列积压时减少（如 1800），空闲时增加（如 7200）
- **session-timeout**: 会话短时减少（如 600），长对话时增加（如 3600）

## 监控指标

### 关键指标

1. **Redis 队列长度**
   ```bash
   kubectl exec -it -n newapi-master redis-xxxxxx -- redis-cli -a 123456 LLEN trace:queue
   ```
   - 正常: < 1000
   - 警告: > 10000（需要增加副本或调整 upload-interval）

2. **Pod 内存使用**
   ```bash
   kubectl top pods -n newapi-master -l app=trace-uploader
   ```
   - 正常: < 256Mi
   - 警告: 接近 limit（需要增加 memory limit）

3. **OSS 上传成功率**
   - 查看日志中的 "Successfully uploaded" vs "Failed to upload"
   - 失败率 > 5% 需要检查 OSS 配置和网络

### 日志收集

配置 Fluentd/Filebeat 收集日志：

```yaml
# Fluentd 配置示例
<source>
  @type tail
  path /var/log/containers/trace-uploader-*.log
  pos_file /var/log/trace-uploader.pos
  tag k8s.trace-uploader
  <parse>
    @type json
  </parse>
</source>
```

## 故障排查

### 问题 1: Pod CrashLoopBackOff

```bash
# 查看详细错误
kubectl describe pod -n newapi-master -l app=trace-uploader
kubectl logs -n newapi-master -l app=trace-uploader --previous

# 常见原因：
# 1. OSS 凭据错误 → 检查 Secret
# 2. Redis 连接失败 → 检查 redis-conn-string
# 3. OSS Bucket 不存在 → 提前创建 Bucket
```

### 问题 2: 队列积压严重

```bash
# 临时增加副本
kubectl scale deployment trace-uploader -n newapi-master --replicas=5

# 永久方案：调整 upload-interval 或 session-timeout
```

### 问题 3: 上传失败率高

```bash
# 检查日志中的错误
kubectl logs -n newapi-master -l app=trace-uploader | grep "Failed to upload"

# 常见原因：
# 1. OSS 网络不稳定 → 检查 K8s 出口网络
# 2. AccessKey 权限不足 → 赋予 PutObject 权限
# 3. Bucket 配置错误 → 检查 Bucket 名称和 Endpoint
```

## 卸载

```bash
# 删除 Deployment
kubectl delete deployment trace-uploader -n newapi-master

# 删除 ConfigMap 和 Secret
kubectl delete configmap trace-uploader-config -n newapi-master
kubectl delete secret trace-uploader-oss -n newapi-master

# 停止 new-api 写入
kubectl patch configmap new-api-config -n newapi-master \
  --type merge -p '{"data":{"TRACE_ENABLED":"false"}}'
kubectl rollout restart deployment new-api -n newapi-master
```

## 注意事项

1. **OSS 费用**: 按存储量和请求次数计费，建议配置生命周期策略自动删除旧文件
2. **JSONL 格式**: 不压缩，便于 OSS Range 请求实现在线查询，但文件较大
3. **多实例安全**: 多个 Pod 并发消费 Redis 队列，不会重复上传同一会话（session_id 作为锁）
4. **数据丢失风险**: trace-uploader 重启时，内存中的未上传会话会丢失（改进方案：持久化到 Redis Hash）
5. **Session ID 提取**: 需要客户端在 Header 中传递 `x-claude-code-session-id`，否则每个请求被视为独立会话
