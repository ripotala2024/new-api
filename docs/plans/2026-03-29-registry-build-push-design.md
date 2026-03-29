# 统一镜像构建推送与升级管理系统设计

## 概述

统一项目中三个镜像（new-api、new-api-panel、new-api-docs）的构建、推送和版本管理流程。通过环境变量配置镜像仓库信息，manage.sh 提供 `registry` 子命令完成构建推送，面板提供升级管理页面实现 K3S 环境下的无缝滚动升级。

## 环境变量

```bash
REGISTRY_URL=registry.example.com       # 仓库地址
REGISTRY_USERNAME=your-username          # 登录用户名
REGISTRY_PASSWORD=your-password          # 登录密码
REGISTRY_NAMESPACE=lingmiao              # 命名空间
```

manage.sh 和面板 Go 代码均通过 `os.Getenv` 读取。

## 镜像清单

| 镜像名 | Dockerfile | 说明 |
|--------|-----------|------|
| new-api | `Dockerfile` | 主 API 服务 |
| new-api-panel | `panel/Dockerfile` | 控制面板 |
| new-api-docs | `docs-site/Dockerfile` | 文档站 |

## 版本标签策略

- 格式：`VERSION-YYYYMMDD`，如 `0.1.0-dev-20260329`
- VERSION 来自项目根目录 `VERSION` 文件
- 每次 publish 同时打 `latest` 标签
- 完整远端路径：`REGISTRY_URL/NAMESPACE/镜像名:标签`
  - 例：`registry.example.com/lingmiao/new-api:0.1.0-dev-20260329`

## 第一部分：manage.sh registry 子命令

### 命令设计

```bash
# 构建并推送全部三个镜像（自动登录、自动检测平台）
./manage.sh registry publish

# 只构建推送某一个镜像
./manage.sh registry publish --only new-api
./manage.sh registry publish --only panel
./manage.sh registry publish --only docs

# 手动指定全平台构建
./manage.sh registry publish --platform linux/amd64,linux/arm64

# 查看仓库配置和镜像列表
./manage.sh registry status
```

### publish 流程

1. 检查四个环境变量是否已配置，缺失则报错退出
2. 自动 `podman login $REGISTRY_URL -u $REGISTRY_USERNAME -p $REGISTRY_PASSWORD`
3. 平台检测：
   - `uname -m` = `arm64`/`aarch64` → `--platform linux/arm64`
   - `uname -m` = `x86_64` → `--platform linux/amd64`
   - `--platform` 参数可手动覆盖
4. 生成标签：读取 `VERSION` + 当前日期 `YYYYMMDD`
5. 依次构建镜像（或按 `--only` 过滤）
6. 单平台：`podman build` → `podman tag` → `podman push`
7. 多平台（`--platform` 含逗号）：
   - 对每个架构分别 `podman build --platform`
   - `podman manifest create` 合并为多架构 manifest
   - `podman manifest push` 推送
8. 每个镜像推送两个标签：`VERSION-YYYYMMDD` + `latest`

### status 命令

- 显示当前环境变量配置（密码脱敏）
- 列出本地已构建的相关镜像及标签

## 第二部分：面板升级管理页面

### 后端 API

#### 1. 获取镜像版本列表

```
GET /api/registry/images?image=new-api
```

- 调用 Registry V2 HTTP API：`GET /v2/NAMESPACE/IMAGE/tags/list`
- 使用 `REGISTRY_URL`/`REGISTRY_USERNAME`/`REGISTRY_PASSWORD` 认证
- 返回该镜像的所有版本标签列表，按时间倒序

响应示例：
```json
{
  "success": true,
  "data": {
    "image": "new-api",
    "tags": [
      { "tag": "0.1.0-dev-20260329", "created": "2026-03-29T10:00:00Z" },
      { "tag": "0.1.0-dev-20260328", "created": "2026-03-28T10:00:00Z" }
    ]
  }
}
```

#### 2. 获取当前运行版本

```
GET /api/registry/current
```

- 通过 `client-go` in-cluster 方式连接 K8s API
- 读取各 Deployment 当前使用的镜像标签
- 返回三个镜像的当前版本

响应示例：
```json
{
  "success": true,
  "data": {
    "new-api": "0.1.0-dev-20260328",
    "new-api-panel": "0.1.0-dev-20260328",
    "new-api-docs": "0.1.0-dev-20260327"
  }
}
```

#### 3. 执行滚动升级

```
POST /api/registry/upgrade
```

请求体：
```json
{
  "image": "new-api",
  "tag": "0.1.0-dev-20260329"
}
```

- 通过 `client-go` 执行 `kubectl set image deployment/new-api new-api=REGISTRY_URL/NAMESPACE/new-api:TAG`
- 返回升级状态

响应示例：
```json
{
  "success": true,
  "message": "升级已触发，正在滚动更新"
}
```

### K8s 权限（RBAC）

面板 Pod 的 ServiceAccount 需要以下权限：

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: panel-upgrade-role
  namespace: new-api
rules:
  - apiGroups: ["apps"]
    resources: ["deployments"]
    verbs: ["get", "list", "patch", "update"]
```

### 前端页面

- 路径：`/panel/upgrade`（面板内新增页面）
- 布局：三个 Tab（new-api / panel / docs）
- 每个 Tab 内容：
  - 当前运行版本（高亮标记）
  - 版本列表（表格：版本号、创建时间、操作按钮）
  - "升级"按钮 → 二次确认弹窗 → 调用 upgrade API
  - 升级中显示 loading 状态
- UI 组件：使用 Semi Design 的 `Tabs`、`Table`、`Button`、`Modal`、`Tag`

## 技术选型

| 组件 | 选型 | 说明 |
|------|------|------|
| 容器工具 | Podman | Mac/Linux 统一 |
| 多平台构建 | podman manifest | 多架构 manifest 合并 |
| Registry API | Docker Registry V2 HTTP API | 获取 tag 列表 |
| K8s 客户端 | client-go (in-cluster) | ServiceAccount 自动认证 |
| 前端 UI | Semi Design | 与项目现有 UI 一致 |

## 数据流

```
manage.sh registry publish
  → podman build → podman push → Registry

面板升级管理页面
  → GET /api/registry/images → Registry V2 API → 版本列表
  → GET /api/registry/current → K8s API → 当前版本
  → POST /api/registry/upgrade → K8s API → kubectl set image → 滚动升级
```

## 注意事项

1. `REGISTRY_PASSWORD` 在 status 命令和面板中均需脱敏显示
2. 升级操作需要管理员权限校验
3. 面板自身升级时，升级完成后前端需要提示用户刷新页面
4. Registry V2 API 认证使用 Basic Auth（base64 编码 username:password）
5. 多平台构建时 QEMU 模拟的非原生架构会较慢，属正常现象

