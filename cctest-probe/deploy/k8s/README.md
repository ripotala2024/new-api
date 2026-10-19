# k8s 部署

单副本 + hostPath + NodePort。访问入口 `http://<节点 IP>:31760`。

## 文件

| 文件 | 内容 |
|---|---|
| `00-namespace.yaml` | 命名空间 `cctest-probe` |
| `10-configmap.yaml` | 非敏感环境变量（端口、库路径、时区） |
| `20-secret.yaml.example` | 密钥模板，**复制为 `20-secret.yaml` 填值** |
| `30-deployment.yaml` | 业务负载，挂 `/root/cctest-probe/data` |
| `40-service.yaml` | NodePort 31760 |

## 部署

```bash
# 1. 构建并推镜像（或导入节点本地）
docker build -t cctest-probe:0.1.0 .

# k3s/k3d 等本地集群可直接导入，省掉 registry
k3d image import cctest-probe:0.1.0 -c <集群名>

# 2. 准备密钥
cp deploy/k8s/20-secret.yaml.example deploy/k8s/20-secret.yaml
# 编辑填入 5 个值，然后：
kubectl apply -f deploy/k8s/00-namespace.yaml
kubectl apply -f deploy/k8s/20-secret.yaml

# 3. 其余资源
kubectl apply -f deploy/k8s/10-configmap.yaml
kubectl apply -f deploy/k8s/30-deployment.yaml
kubectl apply -f deploy/k8s/40-service.yaml

# 4. 确认
kubectl -n cctest-probe rollout status deploy/cctest-probe
kubectl -n cctest-probe logs -f deploy/cctest-probe
curl http://<节点 IP>:31760/api/healthz
```

启动日志会逐档打印 `已加载档位`，含生效的 cron 与模型清单。
密钥只打印长度，不打印值。

## 几个不能改的约束

**`replicas` 必须是 1。** SQLite 不支持多写入者，两个副本写同一个
hostPath 文件会损坏库；而且调度器在每个副本里各跑一份 cron，
N 个副本就是 N 倍的付费检测。

**策略是 `Recreate` 而非滚动更新。** 滚动更新会让新旧 Pod 短暂共存、
同时写一个 SQLite 文件。宁可有几秒不可用。

**多节点集群必须配 `nodeSelector`。** hostPath 把数据绑在某一台节点的
本地磁盘上。Pod 漂到别的节点会在那里建一个空库，看起来像"历史全丢了"。
单节点集群可以不管。

## 改配置

档位、模型、cron 在 `probe.yaml` 里，随镜像走。改完要重新构建镜像。
不想重建镜像的话，把它做成 ConfigMap 挂载覆盖：

```bash
kubectl -n cctest-probe create configmap cctest-probe-yaml \
  --from-file=probe.yaml=probe.yaml
```

然后在 `30-deployment.yaml` 里加挂载：

```yaml
          volumeMounts:
            - name: probe-config
              mountPath: /app/probe.yaml
              subPath: probe.yaml
      volumes:
        - name: probe-config
          configMap:
            name: cctest-probe-yaml
```

注意 `probe.yaml` 里的 `${CCP_SK_TIER*}` 占位符由进程在启动时从环境变量
展开，所以 ConfigMap 里仍然只有占位符，密钥照旧走 Secret。

## 上线前要确认的两件事

**公开页必须 cookie-free。** 未登录响应里不该出现 `response_model`、
`stream_channel`、`token_audit`、`error_message`，也不该出现任何
`sk-` / `cct-` 片段。`internal/httpapi` 里有端点级的守卫测试，
但线上再 `curl` 一次更稳妥：

```bash
curl -s http://<节点 IP>:31760/api/overview | grep -E 'sk-|cct-|response_model' && echo '泄漏！' || echo 'OK'
```

**iframe 嵌入范围。** 当前没有设 `X-Frame-Options`，任何站点都能嵌入
任意路径，包括带管理员入口的 `/` 和 `/history`。嵌入页用 `/embed`
（无顶栏、无菜单、无登录按钮）。要收紧的话，在入口网关上对 `/embed`
之外的路径加 `X-Frame-Options: DENY`，并用 CSP `frame-ancestors`
限定允许嵌入的域名。
