# New-API 蓝绿部署指南

## 概述

本项目采用蓝绿部署 (Blue-Green Deployment) 实现零停机升级。两个 new-api 服务实例交替承载流量，通过 nginx 反代端口切换完成无缝升级。

```
                    ┌─────────────┐
   api.lingmiaoai.com │   nginx     │
                    └──────┬──────┘
                           │ 反代到 3000 或 3001
              ┌────────────┼────────────┐
              ▼                         ▼
    ┌──────────────────┐     ┌──────────────────┐
    │   new-api (3000) │     │ new-api-3001     │
    │   IMAGE_TAG      │     │ IMAGE_TAG_3001   │
    └────────┬─────────┘     └────────┬─────────┘
             │                        │
             └────────┬───────────────┘
                      ▼
         ┌─────────────────────┐
         │  PostgreSQL + Redis  │
         └─────────────────────┘
```

## 核心原则

- 同一时间只有一个版本接受外部流量
- 另一个版本仅用于内部测试验证
- 两个实例共享同一个 PostgreSQL 和 Redis
- 升级过程中在线服务完全不受影响

## 服务配置

| 服务 | 端口 | 版本变量 | 数据目录 | 日志目录 |
|------|------|----------|----------|----------|
| new-api | 3000 | `IMAGE_TAG` | `./data/` | `./logs/` |
| new-api-3001 | 3001 | `IMAGE_TAG_3001` | `./data/3001/` | `./logs/3001/` |

## 管理命令

所有蓝绿部署命令仅在 docker 模式下可用。

```bash
# 镜像拉取（只拉不启动，用于预热）
manage.sh pull 3000       # 拉取 IMAGE_TAG 对应的镜像
manage.sh pull 3001       # 拉取 IMAGE_TAG_3001 对应的镜像
manage.sh pull all        # 拉取所有

# 部署（拉取 + 启动/重启）
manage.sh deploy 3000     # pull + restart new-api
manage.sh deploy 3001     # pull + restart new-api-3001

# 单独启动/停止/重启
manage.sh start 3001      # 启动 new-api-3001
manage.sh stop 3001       # 停止 new-api-3001
manage.sh restart 3001    # 重启 new-api-3001

# 状态查看
manage.sh status          # 显示两个服务的版本和健康状态
```

## 升级流程

### 第一次升级：新版部署到 3001

```bash
# 1. 更新代码
git pull

# 2. 设置新版本号
vim .env
# IMAGE_TAG_3001=0.2.0-release-20260507-amd64

# 3. 预拉取镜像（确认拉取成功再启动）
manage.sh pull 3001

# 4. 启动新版服务
manage.sh deploy 3001

# 5. 内部验证
curl http://localhost:3001/api/status
# 可进行更多功能测试...

# 6. 确认无误后切换流量
# 修改 nginx 配置: proxy_pass http://127.0.0.1:3001;
nginx -s reload
```

### 第二次升级：新版部署到 3000

```bash
# 1. 设置新版本号
vim .env
# IMAGE_TAG=0.3.0-release-20260601-amd64

# 2. 部署
manage.sh deploy 3000

# 3. 内部验证
curl http://localhost:3000/api/status

# 4. 切换流量
# 修改 nginx 配置: proxy_pass http://127.0.0.1:3000;
nginx -s reload
```

以此交替，每次升级只动一个服务，另一个持续提供服务。

### 回滚

如果新版出现问题，只需将 nginx 反代切回原端口即可立即回滚：

```bash
# nginx 改回原来的端口
nginx -s reload

# 然后停掉有问题的新版
manage.sh stop 3001  # 或 3000
```

## .env 配置示例

```env
# 镜像仓库
REGISTRY_URL=registry.cn-beijing.aliyuncs.com
REGISTRY_USERNAME=your-username
REGISTRY_PASSWORD=your-password
REGISTRY_NAMESPACE=your-namespace

# 蓝绿部署版本号
IMAGE_TAG=0.1.0-release-20260421-amd64
IMAGE_TAG_3001=0.2.0-release-20260507-amd64
```

> 注意：`manage.sh pull` 会检查版本号是否已配置。如果 `IMAGE_TAG_3001` 未设置，会自动在 `.env` 中添加空变量并提示填写，不会误拉 `latest`。

## Nginx 配置参考

```nginx
upstream new-api {
    # 当前活跃端口（升级时切换此处）
    server 127.0.0.1:3000;
}

server {
    listen 443 ssl;
    server_name api.lingmiaoai.com;

    location / {
        proxy_pass http://new-api;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        # SSE 支持
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 300s;
    }
}
```

切换时只需修改 `server 127.0.0.1:3000;` → `server 127.0.0.1:3001;`，然后 `nginx -s reload`。

## 风险与注意事项

### 数据库 Migration

这是蓝绿部署最大的风险点。新版启动时会自动执行 DB migration。

**安全规则：**
- Migration 必须向下兼容（只加字段/索引，不删不改）
- 如果新版有破坏性 migration（删字段、改类型），必须先停旧版再升级
- 升级前检查新版的 migration 内容

### Redis 缓存

两个版本共用 Redis。如果新版改了缓存 key 格式：
- 同一时间只有一个版本对外服务，影响有限
- 切换后旧缓存会自然过期

### 后台任务

新版启动后可能有后台定时任务（同步、批量更新等）在运行：
- 先验证功能正常再切流量
- 如果后台任务有冲突，可通过环境变量控制是否启用

### 本地文件

两个服务使用独立的数据目录（`./data/` vs `./data/3001/`）：
- 上传文件等本地存储不共享
- 切换后新请求的文件会写入新目录
- 建议使用对象存储（OSS）替代本地文件存储

## 后续演进

第二轮升级完成后，可将 `new-api` 服务改名为 `new-api-3000`，使两个服务命名完全对齐，形成对称的蓝绿结构。
