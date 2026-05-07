# 蓝绿部署实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 实现 new-api 蓝绿部署 — 新增 `new-api-3001` 服务，支持通过 `manage.sh pull/deploy 3000|3001` 交替升级。

**Architecture:** 在 docker-compose.yml 中保留原 `new-api`（3000）不变，新增 `new-api-3001`（3001）服务共享同一 PG/Redis。manage.sh 新增 `pull` 命令和蓝绿感知的 `deploy` 目标。

**Tech Stack:** Docker Compose, Bash (manage.sh scripts)

---

### Task 1: 修改 docker-compose.yml — 移除 panel/docs-site，新增 new-api-3001

**Files:**
- Modify: `docker-compose.yml`

**Step 1: 移除 panel 和 docs-site 服务**

删除 `docker-compose.yml` 中第 131-167 行（`panel:` 和 `docs-site:` 服务定义）。

**Step 2: 新增 new-api-3001 服务**

在 `new-api` 服务之后、`redis` 服务之前，插入：

```yaml
  new-api-3001:
    image: ${REGISTRY_URL}/${REGISTRY_NAMESPACE}/new-api:${IMAGE_TAG_3001:-latest}
    container_name: new-api-3001
    restart: always
    command: --log-dir /app/logs
    ports:
      - "3001:3000"
    volumes:
      - ./data/3001:/data
      - ./logs/3001:/app/logs
    environment:
      - SQL_DSN=postgresql://root:123456@postgres:5432/new-api
      - REDIS_CONN_STRING=redis://:123456@redis:6379
      - TZ=Asia/Shanghai
      - ERROR_LOG_ENABLED=true
      - BATCH_UPDATE_ENABLED=true
      - NODE_NAME=new-api-3001
    depends_on:
      - redis
      - postgres
    networks:
      - new-api-network
    healthcheck:
      test: ["CMD-SHELL", "wget -q -O - http://localhost:3000/api/status | grep -o '\"success\":\\s*true' || exit 1"]
      interval: 30s
      timeout: 10s
      retries: 3
```

**Step 3: 验证 compose 文件语法**

Run: `docker compose -f docker-compose.yml config --quiet`
Expected: 无输出（语法正确）

**Step 4: Commit**

```bash
git add docker-compose.yml
git commit -m "feat(deploy): 移除 panel/docs-site，新增 new-api-3001 蓝绿部署服务"
```

---

### Task 2: 修改 .env.example — 新增 IMAGE_TAG_3001 变量

**Files:**
- Modify: `.env.example`

**Step 1: 在 IMAGE_TAG 注释下方新增 IMAGE_TAG_3001**

在 `.env.example` 第 102 行 `# IMAGE_TAG=latest` 之后插入：

```env
# 蓝绿部署：3001 端口服务的镜像标签
# IMAGE_TAG_3001=latest
```

**Step 2: Commit**

```bash
git add .env.example
git commit -m "docs(env): 新增 IMAGE_TAG_3001 蓝绿部署变量说明"
```

---

### Task 3: 修改 scripts/common.sh — 新增蓝绿部署常量

**Files:**
- Modify: `scripts/common.sh`

**Step 1: 在配置常量区域新增蓝绿部署相关常量**

在 `HEALTH_URL` 行（第 20 行）之后插入：

```bash
# --- 蓝绿部署 ---
APP_PORT_3001=3001
APP_SERVICE_3001="new-api-3001"
HEALTH_URL_3001="http://localhost:${APP_PORT_3001}/api/status"
```

**Step 2: 更新 DOCKER_CORE_SERVICES 数组**

将 `scripts/service.sh` 第 392 行：
```bash
DOCKER_CORE_SERVICES=("new-api" "redis" "postgres")
```
改为：
```bash
DOCKER_CORE_SERVICES=("new-api" "new-api-3001" "redis" "postgres")
```

**Step 3: Commit**

```bash
git add scripts/common.sh scripts/service.sh
git commit -m "feat(scripts): 新增蓝绿部署常量和服务列表"
```

---

### Task 4: 修改 scripts/service.sh — 新增 docker_pull 函数

**Files:**
- Modify: `scripts/service.sh`

**Step 1: 更新 _docker_resolve_image 函数**

在 `_docker_resolve_image` 函数（第 404-412 行）中，`new-api)` case 之后新增 `new-api-3001` 分支：

```bash
_docker_resolve_image() {
    local svc="$1"
    case "$svc" in
        new-api)      echo "${REGISTRY_URL}/${REGISTRY_NAMESPACE}/new-api:${IMAGE_TAG:-latest}" ;;
        new-api-3001) echo "${REGISTRY_URL}/${REGISTRY_NAMESPACE}/new-api:${IMAGE_TAG_3001:-latest}" ;;
        panel)        echo "${REGISTRY_URL}/${REGISTRY_NAMESPACE}/new-api-panel:${PANEL_IMAGE_TAG:-latest}" ;;
        docs-site)    echo "${REGISTRY_URL}/${REGISTRY_NAMESPACE}/new-api-docs:${DOCS_IMAGE_TAG:-latest}" ;;
        *)            echo "" ;;
    esac
}
```

**Step 2: 更新 _docker_resolve_target 函数**

在 `_docker_resolve_target` 函数中新增 `3000`、`3001` 和 `new-api-3001` 的映射：

```bash
_docker_resolve_target() {
    local target="$1"
    case "$target" in
        3000|new-api)    echo "new-api" ;;
        3001|new-api-3001) echo "new-api-3001" ;;
        panel)           echo "panel panel" ;;
        docs|doc)        echo "docs-site docs" ;;
        redis)           echo "redis" ;;
        postgres|pg)     echo "postgres" ;;
        *)               echo "" ;;
    esac
}
```

**Step 3: 新增 docker_pull 函数**

在 `docker_deploy` 函数之前插入：

```bash
docker_pull() {
    local target="${1:-}"

    registry_login || return 1

    if [[ -z "$target" || "$target" == "all" ]]; then
        print_step "拉取所有 new-api 镜像..."
        local svc img
        for svc in new-api new-api-3001; do
            img=$(_docker_resolve_image "$svc")
            if [[ -n "$img" ]]; then
                print_step "拉取 $svc: $img"
                docker pull "$img"
            fi
        done
        print_info "镜像拉取完成"
    else
        local resolved
        resolved=$(_docker_resolve_target "$target")
        if [[ -z "$resolved" ]]; then
            print_error "未知目标: $target (可选: 3000, 3001, all)"
            return 1
        fi
        local svc img
        svc=$(echo "$resolved" | awk '{print $1}')
        img=$(_docker_resolve_image "$svc")
        if [[ -z "$img" ]]; then
            print_error "无法解析 $svc 的镜像地址"
            return 1
        fi
        print_step "拉取 $svc: $img"
        docker pull "$img"
        print_info "$svc 镜像拉取完成"
    fi
}
```

**Step 4: 更新 docker_deploy 函数以支持 3001 目标**

现有的 `docker_deploy` 已经通过 `_docker_resolve_target` 和 `_docker_resolve_image` 解析目标。由于 Step 1-2 已更新这两个函数，`docker_deploy` 无需额外修改即可支持 `manage.sh deploy 3001`。

验证：`_docker_resolve_target "3001"` 返回 `"new-api-3001"`（无 profile），走 `else` 分支直接 `docker compose up -d new-api-3001`。

**Step 5: 更新 docker_status 函数以显示 3001 健康状态**

将 `docker_status` 函数中的健康检查部分更新为：

```bash
docker_status() {
    echo ""
    print_step "服务状态："
    docker compose -f "$COMPOSE_FILE" ps -a
    echo ""
    print_step "健康检查："
    if curl -sf "$HEALTH_URL" >/dev/null 2>&1; then
        print_info "new-api (3000) 健康检查通过"
    else
        print_warn "new-api (3000) 健康检查失败"
    fi
    if curl -sf "$HEALTH_URL_3001" >/dev/null 2>&1; then
        print_info "new-api-3001 (3001) 健康检查通过"
    else
        print_warn "new-api-3001 (3001) 健康检查失败（可能未启动）"
    fi
}
```

**Step 6: Commit**

```bash
git add scripts/service.sh
git commit -m "feat(scripts): 新增 docker_pull 函数，支持蓝绿部署 pull/deploy 3000|3001"
```

---

### Task 5: 修改 manage.sh — 新增 pull 命令路由

**Files:**
- Modify: `manage.sh`

**Step 1: 新增 pull 命令到 case 分支**

在 `manage.sh` 的 `case "$cmd" in` 块中，`deploy)` 行之后新增：

```bash
        pull)
            if [[ "$CURRENT_MODE" != "docker" ]]; then
                print_error "pull 命令仅支持 docker 模式（当前: $CURRENT_MODE）"
                exit 1
            fi
            docker_pull "${extra_args[@]+"${extra_args[@]}"}"
            ;;
```

**Step 2: 更新 show_help 函数**

在 `show_help` 的 "服务管理" 区域新增 pull 说明，并更新 deploy 说明：

```bash
    echo "  pull [target]      拉取镜像（可指定 3000|3001|all，默认 all，仅 docker 模式）"
    echo "  deploy [target]    拉取最新镜像并更新（可指定 new-api|3000|3001|all，默认 new-api）"
```

**Step 3: 验证**

Run: `bash manage.sh --help`
Expected: 输出中包含 `pull [target]` 行

**Step 4: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): 新增 pull 命令路由，支持蓝绿部署镜像预拉取"
```

---

### Task 6: 更新 scripts/common.sh — 移除 panel/docs 相关常量（可选清理）

**Files:**
- Modify: `scripts/common.sh`

**Step 1: 移除 REGISTRY_IMAGES 中的 panel 和 docs 条目**

将第 43-45 行：
```bash
REGISTRY_IMAGES=("new-api" "new-api-panel" "new-api-docs")
REGISTRY_DOCKERFILES=("Dockerfile" "panel/Dockerfile" "docs-site/Dockerfile")
REGISTRY_CONTEXTS=("." "./panel" "./docs-site")
```
改为：
```bash
REGISTRY_IMAGES=("new-api")
REGISTRY_DOCKERFILES=("Dockerfile")
REGISTRY_CONTEXTS=(".")
```

**Step 2: 移除 DOCKER_PROFILE_SERVICES**

将 `scripts/service.sh` 第 391 行：
```bash
DOCKER_PROFILE_SERVICES=("panel" "docs-site")
```
改为：
```bash
DOCKER_PROFILE_SERVICES=()
```

**Step 3: Commit**

```bash
git add scripts/common.sh scripts/service.sh
git commit -m "chore(scripts): 移除 panel/docs 相关常量（已从 compose 移除）"
```

---

### Task 7: 端到端验证

**Step 1: 验证 compose 配置**

Run: `docker compose -f docker-compose.yml config --services`
Expected: 输出包含 `new-api`、`new-api-3001`、`redis`、`postgres`（不含 panel、docs-site）

**Step 2: 验证 manage.sh help**

Run: `bash manage.sh --help`
Expected: 包含 `pull [target]` 和更新后的 `deploy [target]` 说明

**Step 3: 验证 pull 命令（dry-run 检查逻辑）**

Run: `bash -x manage.sh pull 3001 2>&1 | grep -E "(docker pull|拉取)"`
Expected: 输出中包含正确的镜像地址 `${REGISTRY_URL}/${REGISTRY_NAMESPACE}/new-api:${IMAGE_TAG_3001}`

**Step 4: 最终 Commit（如有遗漏修复）**

```bash
git add -A
git commit -m "feat(deploy): 蓝绿部署完整实现 — 双服务交替升级"
```

---

## 操作速查

| 场景 | 命令 |
|------|------|
| 首次部署新版到 3001 | `vim .env` → 设 `IMAGE_TAG_3001=x.x.x` → `manage.sh pull 3001` → `manage.sh deploy 3001` |
| 验证新版 | `curl http://localhost:3001/api/status` |
| 切换流量到 3001 | nginx 改 `proxy_pass http://127.0.0.1:3001;` → `nginx -s reload` |
| 下次升级回 3000 | `vim .env` → 改 `IMAGE_TAG=y.y.y` → `manage.sh deploy 3000` → 验证 → nginx 切回 3000 |
