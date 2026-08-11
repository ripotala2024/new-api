# token-portal K8s 部署说明

## 文件说明

| 文件 | 用途 |
|------|------|
| `namespace.yaml` | 创建 `token-portal` 命名空间 |
| `secret.yaml` | 存放含 SK 的敏感配置（`TP_STATIONS`），**需手动填入 base64 值** |
| `configmap.yaml` | 非敏感配置（品牌文案、URL），按站点修改后提交 |
| `deployment.yaml` | Deployment，镜像来自 cnb.cool registry |
| `service.yaml` | NodePort Service，默认 NodePort 30303 |

## 部署步骤

### 1. 准备 Secret

`TP_STATIONS` 含管理员 SK，必须用 base64 编码后填入 `secret.yaml`：

```bash
# 单站点
echo -n 'zy|智源业务站|https://zyapi.xmsxb.com|sk-你的真实令牌|1' | base64

# 多站点（换行分隔）
printf 'zy|智源|https://zyapi.xmsxb.com|sk-aaa|1\nlm|灵妙|https://api.lingmiaoai.com|sk-bbb|1' | base64
```

将输出值填入 `secret.yaml` 的 `TP_STATIONS:` 字段。

### 2. 修改 ConfigMap

编辑 `configmap.yaml`，按部署站点填入品牌文案和 URL：

```yaml
TP_BRAND_COMPANY: "智源大模型服务平台"
TP_BRAND_DOCS_URL: "https://docs.xmsxb.com"
TP_BRAND_PORTAL_URL: "https://portal.xmsxb.com"
```

### 3. 配置镜像拉取（如需）

如果 cnb.cool registry 需要认证：

```bash
kubectl create secret docker-registry cnb-registry \
  -n token-portal \
  --docker-server=registry.cnb.cool \
  --docker-username=<用户名> \
  --docker-password=<token>
```

然后取消 `deployment.yaml` 中 `imagePullSecrets` 的注释。

### 4. 部署

```bash
kubectl apply -f k8s/namespace.yaml
kubectl apply -f k8s/configmap.yaml
kubectl apply -f k8s/secret.yaml
kubectl apply -f k8s/deployment.yaml
kubectl apply -f k8s/service.yaml
```

或一次性：

```bash
kubectl apply -f k8s/
```

### 5. 验证

```bash
kubectl -n token-portal get pods
kubectl -n token-portal get svc

# 测试品牌接口
curl http://<节点IP>:30303/api/brand

# 测试首页模板
curl http://<节点IP>:30303/prd-index.html | head -5
```

## WAF / 反代配置

Service NodePort 30303 → WAF 反代 → 对外域名（HTTPS 在 WAF 侧终结）。
new-api 后台「自定义首页 URL」填：`https://portal.你的域名/prd-index.html`

## 注意事项

- `secret.yaml` **不要提交 Git**，已加入 `.gitignore`（见下方）
- 更新配置后 `kubectl rollout restart deployment/token-portal -n token-portal`
- 更新镜像后同上，或修改 `deployment.yaml` 的 `image` 为具体版本号
