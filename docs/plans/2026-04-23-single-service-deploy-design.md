# 单服务打包部署设计

## 背景

当前 `manage.sh` 在 docker 模式下，`restart` 命令只重启容器进程，不会拉取新镜像。推送新版镜像到 registry 后，需要手动 `docker compose pull` + `up -d` 才能生效。此外 `docker-compose.yml` 中 panel/docs-site 缺少 `profiles` 声明，导致 `docker compose up -d` 会启动所有服务，与注释描述的"只启动核心服务"行为不一致。

## 目标

- 支持单服务镜像更新：`manage.sh deploy [new-api|panel|docs|all]`
- 修复 profiles 缺失问题，让默认启动行为符合预期

## 设计

### 1. docker-compose.yml — 添加 profiles

```yaml
panel:
  profiles: ["panel"]

docs-site:
  profiles: ["docs"]
```

效果：
- `docker compose up -d` → 只启动 new-api + postgres + redis
- `docker compose --profile panel up -d` → 额外启动 panel
- `docker compose --profile panel --profile docs up -d` → 全部

### 2. service.sh — 新增 docker_deploy 函数

```bash
docker_deploy() {
    local target="${1:-}"
    # 无参数：pull + up -d 核心服务 (new-api)
    # all：带全部 profiles pull + up -d
    # 指定服务：通过 _docker_resolve_target 解析后 pull + up -d 单个服务
}
```

语义分离：
- `deploy` = 拉取最新镜像 + 重建容器（镜像有变化时）
- `restart` = 保持原语义，纯重启进程

### 3. manage.sh — 注册 deploy 命令

- `do_deploy()` 统一调度
- help 文本新增 deploy 说明
- 非 docker 模式暂不实现

## 使用流程

```
# 本机构建推送
manage.sh registry publish --only panel

# 服务器上更新
manage.sh deploy panel
```

## 改动范围

| 文件 | 改动 |
|------|------|
| docker-compose.yml | panel/docs-site 加 profiles（2 行） |
| scripts/service.sh | 新增 docker_deploy 函数（~30 行） |
| manage.sh | 注册 deploy 命令 + help + do_deploy（~5 行） |
