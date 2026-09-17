# 令牌会话轨迹追踪 - 快速启动指南

> 5 分钟部署轨迹追踪功能

## 🎯 功能简介

自动保存每个令牌的完整请求-响应历史到阿里云 OSS，支持 Web 页面查询。

**架构**: new-api → Redis 队列 → trace-uploader → OSS

## ⚡ 快速启动（Docker Compose）

### 1. 配置 OSS 凭据

```bash
# 创建环境变量文件
cat > .env.trace << EOF
TRACE_OSS_ENDPOINT=oss-cn-hangzhou.aliyuncs.com
TRACE_OSS_ACCESS_KEY_ID=你的AccessKeyID
TRACE_OSS_ACCESS_KEY_SECRET=你的AccessKeySecret
TRACE_OSS_BUCKET=new-api-traces
REDIS_CONN_STRING=redis://:123456@redis:6379/0
EOF
```

### 2. 启动服务

```bash
# 启动全栈（new-api + trace-uploader + Redis + PG）
docker compose --profile trace up -d

# 查看 trace-uploader 日志
docker compose logs trace-uploader --tail=50
```

### 3. 启用轨迹写入

编辑 `docker-compose.yml` 中 new-api 的环境变量：

```yaml
services:
  new-api:
    environment:
      - TRACE_ENABLED=true  # 改为 true
```

重启 new-api：

```bash
docker compose restart new-api
```

### 4. 发送测试请求

```bash
curl -X POST http://localhost:3000/v1/chat/completions \
  -H "Authorization: Bearer your-token" \
  -H "x-claude-code-session-id: test-session-123" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gpt-4",
    "messages": [{"role": "user", "content": "Hello"}]
  }'
```

### 5. 验证数据

**检查 Redis 队列**:
```bash
docker exec -it redis redis-cli -a 123456 LLEN trace:queue
# 预期: (integer) 1
```

**等待 30 秒后检查 OSS**:
```bash
# 使用 ossutil 或 OSS 控制台查看
ossutil ls oss://new-api-traces/traces/
```

## 🚀 Kubernetes 部署

### 1. 创建 Secret

```bash
kubectl create secret generic trace-uploader-oss \
  --namespace=newapi-master \
  --from-literal=access-key-id="你的AccessKeyID" \
  --from-literal=access-key-secret="你的AccessKeySecret"
```

### 2. 部署 trace-uploader

```bash
# 修改 ConfigMap（可选）
vi deploy/k8s/trace-uploader.yaml
# 调整: oss-endpoint, oss-bucket, redis-conn-string

# 应用配置
kubectl apply -f deploy/k8s/trace-uploader.yaml

# 验证
kubectl get pods -n newapi-master -l app=trace-uploader
```

### 3. 启用 new-api 写入

```bash
kubectl patch configmap new-api-config -n newapi-master \
  --type merge -p '{"data":{"TRACE_ENABLED":"true"}}'

kubectl rollout restart deployment new-api -n newapi-master
```

### 4. 检查日志

```bash
kubectl logs -n newapi-master -l app=trace-uploader --tail=50 -f
```

## 🔧 配置参数

### 必填参数

| 参数 | 说明 | 示例 |
|------|------|------|
| `TRACE_OSS_ENDPOINT` | OSS Endpoint | `oss-cn-hangzhou.aliyuncs.com` |
| `TRACE_OSS_ACCESS_KEY_ID` | OSS AccessKeyID | `LTAI5t...` |
| `TRACE_OSS_ACCESS_KEY_SECRET` | OSS AccessKeySecret | `xxx...` |
| `TRACE_OSS_BUCKET` | OSS Bucket 名称 | `new-api-traces` |

### 可选参数

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `TRACE_UPLOAD_INTERVAL` | 3600 秒 | 上传间隔（兜底机制） |
| `TRACE_SESSION_TIMEOUT` | 1800 秒 | 会话超时（触发上传） |

## 📊 查看轨迹数据

### Web 页面查询

访问: `http://your-new-api/trace-query`

输入 Token ID 或 Session ID 即可查询历史记录。

### OSS 直接下载

```bash
# 使用 ossutil
# 按天列举：traces/{令牌名称}_{token_id}/{YYYYMM}/{DD}/
ossutil ls oss://new-api-traces/traces/prod-key_123/202609/17/

# 下载文件
ossutil cp oss://new-api-traces/traces/prod-key_123/202609/17/session_sess-abc.jsonl ./

# 查看内容（JSONL 格式，每行一个 JSON）
cat session_sess-abc.jsonl | jq .
```

### API 查询

```bash
# 查询指定 token 的所有会话
curl http://localhost:3000/api/trace/query?token_id=123

# 查询指定 session 的详细记录
curl http://localhost:3000/api/trace/detail?token_id=123&session_id=sess-abc
```

## 🔍 故障排查

### 问题 1: trace-uploader Pod CrashLoopBackOff

**检查日志**:
```bash
kubectl logs -n newapi-master -l app=trace-uploader --previous
```

**常见原因**:
- OSS 凭据错误 → 检查 Secret
- Redis 连接失败 → 检查 redis-conn-string
- OSS Bucket 不存在 → 提前创建 Bucket

### 问题 2: Redis 队列积压

**检查队列长度**:
```bash
redis-cli LLEN trace:queue
```

**解决方案**:
```bash
# 临时增加副本
kubectl scale deployment trace-uploader -n newapi-master --replicas=3

# 或调整上传策略
kubectl edit configmap trace-uploader-config -n newapi-master
# 减少 session-timeout 或 upload-interval
```

### 问题 3: 没有生成轨迹文件

**检查清单**:
1. ✅ new-api 的 `TRACE_ENABLED=true`
2. ✅ 客户端请求带 `x-claude-code-session-id` Header
3. ✅ Redis 队列有数据 (`LLEN trace:queue > 0`)
4. ✅ trace-uploader 日志无错误
5. ✅ OSS AccessKey 有 `PutObject` 权限

## 📈 性能调优

### 副本数建议

| 场景 | 副本数 | 说明 |
|------|--------|------|
| 测试环境 | 1 | 足够 |
| 小规模生产（<1000 req/s） | 2 | 高可用 |
| 中等规模（1000-5000 req/s） | 3-5 | 并行消费 |
| 大规模（>5000 req/s） | 5-10 | 根据队列积压调整 |

### 资源配额建议

```yaml
resources:
  requests:
    memory: "128Mi"  # 启动基础
    cpu: "100m"
  limits:
    memory: "512Mi"  # 队列积压时
    cpu: "500m"      # 上传频繁时
```

### 上传策略调优

```yaml
configmap:
  # 会话短 (平均 5 分钟) → 减少 timeout
  session-timeout: "600"  # 10 分钟

  # 队列积压 → 减少 interval
  upload-interval: "1800"  # 30 分钟
```

## 🎓 进阶功能

### 自定义 Session ID

客户端可自定义 Session ID：

```bash
curl -X POST http://localhost:3000/v1/chat/completions \
  -H "x-claude-code-session-id: my-custom-session-$(date +%s)" \
  ...
```

### OSS 生命周期策略

配置 OSS Bucket 自动删除旧文件（降低费用）：

```json
{
  "Rules": [
    {
      "ID": "DeleteOldTraces",
      "Prefix": "traces/",
      "Status": "Enabled",
      "Expiration": {
        "Days": 30
      }
    }
  ]
}
```

### 监控告警

使用 Prometheus 监控 Redis 队列长度：

```yaml
# ServiceMonitor 示例（需要先暴露 metrics 接口）
apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  name: trace-uploader
spec:
  selector:
    matchLabels:
      app: trace-uploader
  endpoints:
  - port: metrics
    interval: 30s
```

## 📚 更多文档

- [完整功能文档](./trace-feature.md)
- [完整交付清单](./trace-feature-summary.md)
- [K8s 部署详细指南](../deploy/k8s/README.md)
- [环境变量完整说明](../.env.trace.example)

## ❓ 常见问题

**Q: 会影响 new-api 性能吗？**  
A: 轨迹写入是异步的（写 Redis 队列），对主请求延迟影响 <1ms。

**Q: 流式响应也会保存吗？**  
A: 是的，流式响应会被重组成完整的 response 后保存。

**Q: 数据会丢失吗？**  
A: trace-uploader 重启时内存中未上传的会话会丢失。改进方案：持久化到 Redis Hash。

**Q: 支持其他对象存储吗？**  
A: 目前仅支持阿里云 OSS，后续可扩展 S3/MinIO（改 uploader.go）。

**Q: OSS 费用怎么算？**  
A: 按存储量（GB/月）+ 请求次数（PUT/GET）计费，建议配置生命周期策略自动删除旧文件。

---

**需要帮助？** 查看 [故障排查手册](../deploy/k8s/README.md#故障排查) 或提 Issue。
