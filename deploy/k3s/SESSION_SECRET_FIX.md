# 登录反复失效（未登录或登录已过期）排查与修复记录

- 日期：2026-06-22
- 环境：k3s，命名空间 `newapi-master`
- 现象：更新镜像后，登录进去立即提示「错误：未登录或登录已过期，请重新登录」

## 根因

代码 `main.go:179` 使用的是 **cookie store**：

```go
store := cookie.NewStore([]byte(common.SessionSecret))
server.Use(sessions.Sessions("session", store))
```

- session 数据（登录后写入的 `id/username/role/status/group`，见 `controller/user.go:134-138`）整个存在**用户浏览器的 cookie** 里，服务端不落任何文件 / 数据库 / Redis。
- 服务端只用 `SessionSecret` 给 cookie 做签名 + 加密，验证时也用它解密核对。

而 `common/constants.go:75` 的默认值：

```go
var SessionSecret = uuid.New().String()
```

每个进程启动都随机生成。只有设置了环境变量 `SESSION_SECRET` 时才会被覆盖（`common/init.go:49`）。

线上 deployment **没有注入 `SESSION_SECRET`**，且 `replicas=2`，于是两种失效叠加：

1. 多副本各持不同随机密钥 → A 签发的 cookie B 验不过 → 请求轮询到不同 pod 就掉登录。
2. 更新镜像 / 重启 → 又一个新密钥 → 旧 cookie 全部失效。

> 注意：这不是「session 存在某目录只是没挂载」的问题。cookie store 服务端不存 session 数据，挂 hostPath / PVC 也挂不到东西。正确做法是固定 `SESSION_SECRET`，让所有副本和重启后共用同一把签名/加密密钥。

## 修复（仅改 k8s 配置，不重新构建镜像）

1. 生成强随机密钥：

   ```bash
   openssl rand -hex 32
   ```

2. 写入线上 Secret（命名空间 `newapi-master`）：

   ```bash
   SS=$(openssl rand -hex 32)
   B64=$(printf '%s' "$SS" | base64 -w0)
   kubectl patch secret newapi-secret -n newapi-master --type merge \
     -p "{\"data\":{\"SESSION_SECRET\":\"$B64\"}}"
   ```

3. 给 deployment 注入 `SESSION_SECRET`（secretKeyRef 引用，非明文），触发滚动更新：

   ```bash
   kubectl patch deploy new-api -n newapi-master --type json -p \
     '[{"op":"add","path":"/spec/template/spec/containers/0/env/-",
        "value":{"name":"SESSION_SECRET","valueFrom":{"secretKeyRef":
        {"name":"newapi-secret","key":"SESSION_SECRET"}}}}]'
   kubectl rollout status deploy/new-api -n newapi-master --timeout=120s
   ```

4. 验证所有副本拿到同一密钥：

   ```bash
   for p in $(kubectl get pods -n newapi-master -l app=new-api \
       -o jsonpath='{.items[*].metadata.name}'); do
     echo -n "$p: "; kubectl exec -n newapi-master $p -- printenv SESSION_SECRET
   done
   ```

## 概念澄清

- **密钥 ≠ 用户身份。** 每个用户登录后，cookie 里装的是各自的 `id/role...`，相互隔离；`SESSION_SECRET` 只是给所有用户 cookie 盖章/验章用的同一把「公章」。固定它不会让所有人共用登录态，只是让任意副本都能认出同一张章。
- **不会泄露 session。** cookie 内容经 AES 加密 + HMAC 签名，无密钥既解不开也伪造不了（改一字节签名即失效）。前提是密钥用强随机值、且只存在 k8s Secret 里，不进代码 / 镜像 / 仓库。
- **对比现状更安全。** 原先密钥进程随机、不可控不可轮换、重启就变；改为受 Secret 管理的固定强随机值是标准做法。

## 副作用

- 本次滚动重启把密钥从旧随机值换成新固定值，**已登录用户需重新登录一次**，之后不再掉登录。
- 此后再更新镜像 / 扩缩容，登录态都会保持。

## 已同步的仓库清单（防重建丢失）

- `deploy/k3s/deployment.yaml`：新增 `SESSION_SECRET` 的 env 注入 + 注释。
- `deploy/k3s/secret.yaml`：新增 `session-secret` 字段（仓库内为**占位值** `change-me-session-secret`，未写入真实密钥）。

> 注意：仓库清单命名空间为 `new-api`、key 用连字符风格；线上实际跑在 `newapi-master`、key 用大写下划线风格（如 `SQL_DSN`、`SESSION_SECRET`）。两者不是同一套，线上以本次 patch 为准。用仓库清单重建集群时，需先用 `openssl rand -hex 32 | base64 -w0` 生成真实值替换占位值，或沿用线上 Secret。

## 可选后续加固

- `main.go:184` 的 cookie `Secure: false`。若站点为 HTTPS（如 `api.lingmiaoai.com`），建议改为 `true`，避免 cookie 在 HTTP 下被截获。此项需改代码重新构建镜像，与本次掉登录问题无关，可单独处理。
