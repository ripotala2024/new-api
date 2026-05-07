# 蓝绿部署设计方案

## 目标

实现 new-api 的零停机升级：两个服务实例交替承载流量，通过 nginx 反代端口切换完成无缝升级。

## 约束

- 仅适用于 docker 模式
- 同一时间只有一个版本接受外部流量，另一个仅用于内部测试
- 两个实例共享同一个 PostgreSQL 和 Redis
- 原有 `new-api` 服务（3000 端口）在第一次升级时完全不动

## 架构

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

## docker-compose.yml 变更

### 移除

- `panel` 服务（含 profiles）
- `docs-site` 服务（含 profiles）

### 保留不变

- `new-api` — 完全不动，IMAGE_TAG 控制版本
- `postgres` — 不变
- `redis` — 不变

### 新增

- `new-api-3001` 服务：
  - 镜像：`${REGISTRY_URL}/${REGISTRY_NAMESPACE}/new-api:${IMAGE_TAG_3001:-latest}`
  - 容器名：`new-api-3001`
  - 端口映射：`3001:3000`（容器内仍是 3000）
  - 数据目录：`./data/3001:/data`，`./logs/3001:/app/logs`
  - 环境变量：与 new-api 一致，`NODE_NAME=new-api-3001`
  - 依赖：postgres, redis
  - 健康检查：与 new-api 一致

## .env 变更

新增变量：

```env
IMAGE_TAG_3001=<新版本号>
```

原有 `IMAGE_TAG` 不变。

## manage.sh 新增命令（仅 docker 模式）

| 命令 | 说明 |
|------|------|
| `manage.sh pull 3000` | 拉取 IMAGE_TAG 对应镜像 |
| `manage.sh pull 3001` | 拉取 IMAGE_TAG_3001 对应镜像 |
| `manage.sh pull all` | 拉取所有镜像 |
| `manage.sh deploy 3000` | pull + restart new-api |
| `manage.sh deploy 3001` | pull + restart new-api-3001 |
| `manage.sh start 3001` | 启动 new-api-3001（不拉取） |
| `manage.sh stop 3001` | 停止 new-api-3001 |
| `manage.sh restart 3001` | 重启 new-api-3001 |
| `manage.sh status` | 显示两个服务的版本、端口、健康状态 |

非 docker 模式下执行蓝绿命令会提示不支持。

## 数据隔离

| 服务 | 本地数据 | 日志 |
|------|----------|------|
| new-api | `./data/` | `./logs/` |
| new-api-3001 | `./data/3001/` | `./logs/3001/` |

数据库和 Redis 共享。

## 升级操作流程

### 第一次升级（当前 → 新版上 3001）

```bash
# 1. 更新代码
git pull

# 2. 设置新版本号
vim .env  # IMAGE_TAG_3001=x.x.x

# 3. 拉取镜像
manage.sh pull 3001

# 4. 启动新版
manage.sh deploy 3001

# 5. 验证
curl http://localhost:3001/api/status

# 6. 切换流量
# nginx: proxy_pass http://127.0.0.1:3001;
nginx -s reload
```

### 第二次升级（新版上 3000）

```bash
# 1. 设置新版本号
vim .env  # IMAGE_TAG=y.y.y

# 2. 部署
manage.sh deploy 3000

# 3. 验证
curl http://localhost:3000/api/status

# 4. 切换流量
# nginx: proxy_pass http://127.0.0.1:3000;
nginx -s reload
```

## 风险评估

| 风险 | 等级 | 缓解措施 |
|------|------|----------|
| DB migration 不兼容 | 中 | 升级前检查 migration 是否向下兼容（只加不删） |
| Redis 缓存 key 格式变更 | 低 | 同一时间只有一个版本对外，影响有限 |
| 后台任务并发写入 | 低 | 新版启动后先验证再切流量 |
| 本地文件（上传等）不共享 | 低 | 各自独立目录，切换后新请求走新目录 |

## 后续演进

第二轮升级后，可将 `new-api` 改名为 `new-api-3000`，使两个服务命名对齐。
