# token-portal K8s 部署说明

## 文件说明

| 文件 | 用途 |
|------|------|
| `namespace.yaml` | 创建 `token-portal` 命名空间 |
| `secret.example.yaml` | Secret 模板，含灵妙站/智源站参考配置注释；复制为 `secret.yaml` 填真值 |
| `configmap.yaml` | 非敏感配置（品牌文案、URL），顶部注释含两站完整参考值 |
| `deployment.yaml` | Deployment，镜像来自 cnb.cool registry |
| `service.yaml` | NodePort Service，默认 NodePort 30303 |

`secret.yaml`（真实凭据）在 `.gitignore` 中，不会入库。

## 部署步骤

### 1. 准备 Secret

```bash
cp k8s/secret.example.yaml k8s/secret.yaml
```

按 `secret.example.yaml` 顶部注释生成 base64 值填入。两站参考：

```bash
# 灵妙站
echo -n 'lm|灵妙|https://api.lingmiaoai.com|sk-你的令牌|1' | base64

# 智源站
echo -n 'zy|智源业务站|https://zyapi.xmsxb.com|sk-你的令牌|1' | base64
```

也可以跳过文件，直接命令行创建（凭据不落盘）：

```bash
kubectl create secret generic token-portal-secret \
  -n token-portal \
  --from-literal=TP_STATIONS='lm|灵妙|https://api.lingmiaoai.com|sk-你的令牌|1'
```

### 2. 修改 ConfigMap

`configmap.yaml` 顶部注释已列出灵妙站和智源站的完整品牌配置，按场景取用即可。核心三项：

```yaml
TP_BRAND_COMPANY: "智源大模型服务平台"
TP_BRAND_DOCS_URL: "https://docs.xmsxb.com"
TP_BRAND_PORTAL_URL: "https://portal.xmsxb.com"
```

首页的 `BaseURL` 自动取 `TP_STATIONS` 第一个站，`ConsoleURL` 由它推导，不需另配。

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

- `secret.yaml`（真实凭据）不要提交 Git，已在 `.gitignore` 中保护；仓库里只有 `secret.example.yaml` 模板
- 更新配置后 `kubectl rollout restart deployment/token-portal -n token-portal`
- 更新镜像后同上，或修改 `deployment.yaml` 的 `image` 为具体版本号（如 `:v0.2.2`）
