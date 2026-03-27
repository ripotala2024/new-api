# Docker 镜像构建前自动备份设计

## 背景

`manage.sh` 中的 `build_docker_image` 函数直接执行 `docker build -t new-api:local .`，
会覆盖当前 `new-api:local` 标签。旧镜像变为虚悬镜像（dangling），无法通过标签回退。
运维菜单中的"清理虚悬镜像"功能会进一步删除这些无标签镜像，导致彻底无法回退。

## 目标

- 构建新镜像前，自动为当前 `new-api:local` 打一个带时间戳的备份标签
- 保留最近 5 个备份，自动清理更早的
- 构建完成后提示回退命令

## 设计

### 改动范围

仅修改 `manage.sh` 中的 `build_docker_image` 函数，约 20 行改动。

### 备份标签格式

```
new-api:local-YYYYMMDD-HHMMSS
```

示例：`new-api:local-20260326-143000`

### 改造后流程

```
1. 检查 docker 是否安装
2. 读取 VERSION
3. 检查 new-api:local 镜像是否存在
   ├─ 存在 → docker tag new-api:local new-api:local-YYYYMMDD-HHMMSS
   │         打印备份标签名
   └─ 不存在 → 跳过备份（首次构建）
4. docker build -t new-api:local .
5. 列出所有 new-api:local-* 标签，按标签名排序（时间戳天然有序）
   ├─ 数量 > 5 → 删除最早的，保留最近 5 个
   └─ 数量 ≤ 5 → 不清理
6. 打印构建完成信息
7. 打印回退提示：docker tag new-api:local-YYYYMMDD-HHMMSS new-api:local
```

### 关键实现细节

- 镜像存在性检查：`docker image inspect new-api:local &>/dev/null`
- 列出备份标签：`docker images --format '{{.Tag}}' new-api | grep '^local-' | sort`
- 清理逻辑：`head -n -5` 取出需要删除的旧标签，逐个 `docker rmi new-api:<tag>`
- macOS 兼容：`head -n -5` 在 macOS 不可用，改用 `tail` 反向截取或数组切片

### 回退方式

```bash
# 查看可用备份
docker images new-api --format '{{.Tag}}' | grep '^local-'

# 回退到指定版本
docker tag new-api:local-20260326-143000 new-api:local
docker compose restart new-api
```

## 不涉及的内容

- 不修改 `docker-compose.yml`
- 不修改 `build_and_push` 函数（推送到远程仓库的场景由仓库自身管理版本）
- 不新增菜单项
