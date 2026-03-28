# COS 镜像仓库 + 版本化部署设计

## 背景

当前 `k3s_publish()` 只支持导出单个镜像到 COS，没有多镜像管理、架构区分、版本索引、下载导入等功能。k3d/k3s 部署使用固定 tag（`local`/`latest`），无法触发 k8s 滚动更新。

## 目标

1. 将构建好的镜像（多架构）推送到腾讯云 COS，按镜像名称分目录存储
2. 从 COS 列出可用版本，选择下载并导入到本地容器运行时
3. 支持 latest 标记管理
4. k3s/k3d 部署使用版本号 tag，实现滚动更新（用户无感）

## 设计

### 1. COS 存储结构

**Bucket**: `lingmiao-token-1362340643`

```
cos://lingmiao-token-1362340643/
  new-api/
    manifest.json
    new-api-0.5.1-linux-amd64.tar.gz
    new-api-0.5.1-darwin-arm64.tar.gz
    new-api-0.5.0-linux-amd64.tar.gz
  new-api-panel/
    manifest.json
    new-api-panel-0.5.1-linux-amd64.tar.gz
    new-api-panel-0.5.1-darwin-arm64.tar.gz
```

- 二级目录 = 镜像名称
- 文件名格式: `<name>-<version>-<os>-<arch>.tar.gz`
- 每个镜像目录下有独立的 `manifest.json`

### 2. manifest.json 结构

```json
{
  "latest": "0.5.1",
  "versions": [
    {
      "version": "0.5.1",
      "os": "linux",
      "arch": "amd64",
      "file": "new-api-0.5.1-linux-amd64.tar.gz",
      "date": "2026-03-28",
      "size": "156MB"
    },
    {
      "version": "0.5.1",
      "os": "darwin",
      "arch": "arm64",
      "file": "new-api-0.5.1-darwin-arm64.tar.gz",
      "date": "2026-03-28",
      "size": "148MB"
    }
  ]
}
```

### 3. 新增命令

#### `manage.sh publish`

推送当前构建的镜像到 COS。

流程：
1. 检测当前平台（`uname -s` → linux/darwin, `uname -m` → amd64/arm64）
2. 读取 VERSION 文件获取版本号
3. 对每个镜像（new-api, new-api-panel）：
   - `podman save <image>:local | gzip > /tmp/<name>-<version>-<os>-<arch>.tar.gz`
   - `coscli cp` 上传到对应二级目录
4. 下载当前 manifest.json → 追加/更新版本条目（去重）→ 上传回去
5. 默认同时更新 latest 指向当前版本（可用 `--no-latest` 跳过）

替换现有的 `k3s_publish()`，改为通用的 `cos_publish()`。

#### `manage.sh pull`

从 COS 下载并导入镜像。

交互流程：
```
$ ./manage.sh pull

[INFO] 正在获取 COS 镜像列表...
[INFO] 当前平台: darwin-arm64

════════════════════════════════════════
  可用镜像 (darwin-arm64)
════════════════════════════════════════

  new-api (latest: 0.5.1)
  ─────────────────────────────────
  1) 0.5.1  148MB  2026-03-28  ★ latest
  2) 0.5.0  145MB  2026-03-20

  new-api-panel (latest: 0.5.1)
  ─────────────────────────────────
  3) 0.5.1  39MB   2026-03-28  ★ latest
  4) 0.5.0  37MB   2026-03-20

请选择要导入的镜像 (多选用逗号分隔, a=全部latest):
```

行为：
- 自动按当前平台（os+arch）过滤，只显示匹配的版本
- 加 `--all-arch` 显示全部架构
- 输入 `a` → 下载当前架构下所有镜像的 latest 版本
- 输入 `1,3` → 下载指定的包
- 下载后自动检测容器运行时：
  - k3d 环境: `k3d image import <tar.gz> -c <cluster>`
  - k3s 环境: `ctr -n k8s.io image import <tar.gz>`
  - 其他: `podman load` / `docker load`
- 导入后打 tag: `<name>:<version>` + `<name>:local`
- 如果是 latest 版本，额外打 `<name>:latest`

#### `manage.sh set-latest <image> <version>`

更新指定镜像 manifest.json 中的 latest 字段。

```bash
./manage.sh set-latest new-api 0.5.0
# 下载 new-api/manifest.json → 修改 latest → 上传回去
```

### 4. k3s/k3d 滚动更新集成

#### 核心改动

部署时使用版本号 tag 而非固定 `local`/`latest`，k8s 检测到 image tag 变化自动触发滚动更新。

#### k3d 开发环境

- `k3d_build()`: 构建时打版本号 tag
  ```bash
  podman build -t "new-api:${version}" -t "new-api:local" .
  ```
- `k3d_deploy()`: 导入版本号 tag 的镜像，用 `kubectl set image` 更新
  ```bash
  k3d image import "new-api:${version}" -c "$K3D_CLUSTER_NAME"
  kubectl -n new-api set image deployment/new-api new-api="new-api:${version}"
  ```

#### k3s 生产环境

- `k3s_upgrade()` 改造：
  1. 如果本地没有目标版本镜像 → 自动调用 `pull` 下载
  2. `ctr -n k8s.io image import` 导入
  3. `kubectl set image` 更新 deployment → 触发滚动更新
  4. deployment 已有 `readinessProbe`，k8s 等新 Pod 就绪后才下线旧 Pod

#### Kustomization 改动

`deploy/k3d/kustomization.yaml` 中 `newTag` 从固定 `local` 改为支持动态传入：
- 开发时用 `kustomize edit set image new-api=new-api:<version>` 动态设置
- 或者直接用 `kubectl set image` 跳过 kustomize

#### 回滚

已有 `k3s_rollback()` 使用 `kubectl rollout undo`，无需改动。

### 5. 镜像注册表（可扩展）

当前支持的镜像列表硬编码在脚本中：

```bash
COS_IMAGES=("new-api" "new-api-panel")
COS_BUCKET="lingmiao-token-1362340643"
```

后续新增镜像只需追加到 `COS_IMAGES` 数组。

### 6. 依赖

- `coscli`: 腾讯云 COS 命令行工具（需预先配置好认证）
- `jq`: JSON 处理（manifest.json 读写）
- `podman` / `docker`: 容器运行时
- `kubectl`: k8s 操作

## 不做的事

- 不引入 Harbor 或其他私有镜像仓库
- 不做多架构合并镜像（manifest list），每个架构独立 tar.gz
- 不做自动 CI/CD 触发，保持手动 publish/pull 模式
