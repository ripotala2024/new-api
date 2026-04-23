# 单服务打包部署 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 支持 `manage.sh deploy [target]` 拉取最新镜像并更新单个服务，同时修复 profiles 缺失问题

**Architecture:** 在 docker-compose.yml 中为 panel/docs-site 添加 profiles 声明；在 service.sh 新增 docker_deploy 函数（pull + up -d）；在 manage.sh 注册 deploy 命令路由

**Tech Stack:** Docker Compose, Bash

---

### Task 1: docker-compose.yml 添加 profiles

**Files:**
- Modify: `docker-compose.yml:89` (panel 服务)
- Modify: `docker-compose.yml:114` (docs-site 服务)

**Step 1: 给 panel 服务添加 profiles**

在 `docker-compose.yml` 第 89 行 `panel:` 下方（第 90 行 `image:` 之前）插入：

```yaml
    profiles: ["panel"]
```

**Step 2: 给 docs-site 服务添加 profiles**

在 `docker-compose.yml` 第 114 行 `docs-site:` 下方（第 115 行 `image:` 之前）插入：

```yaml
    profiles: ["docs"]
```

**Step 3: 验证 YAML 语法**

Run: `docker compose -f docker-compose.yml config --services`

Expected output 应只包含核心服务：
```
new-api
redis
postgres
```

Run: `docker compose -f docker-compose.yml --profile panel --profile docs config --services`

Expected output 应包含全部服务：
```
new-api
redis
postgres
panel
docs-site
```

**Step 4: Commit**

```bash
git add docker-compose.yml
git commit -m "fix: 为 panel/docs-site 添加 profiles 声明，默认只启动核心服务"
```

---

### Task 2: service.sh 新增 docker_deploy 函数

**Files:**
- Modify: `scripts/service.sh` — 在 `docker_restart()` 函数之后（第 503 行后）、`docker_status()` 之前插入

**Step 1: 添加 docker_deploy 函数**

在 `scripts/service.sh` 的 `docker_restart()` 结束（第 503 行 `}` 之后）和 `docker_status()` 开始（第 505 行）之间插入：

```bash
docker_deploy() {
    local target="${1:-}"

    if [[ -z "$target" ]]; then
        print_step "拉取并更新核心服务 (new-api)..."
        docker compose -f "$COMPOSE_FILE" pull new-api
        docker compose -f "$COMPOSE_FILE" up -d new-api
        print_info "new-api 已更新"
    elif [[ "$target" == "all" ]]; then
        print_step "拉取并更新全部服务..."
        docker compose -f "$COMPOSE_FILE" --profile panel --profile docs pull
        docker compose -f "$COMPOSE_FILE" --profile panel --profile docs up -d
        print_info "全部服务已更新"
    else
        local resolved
        resolved=$(_docker_resolve_target "$target")
        if [[ -z "$resolved" ]]; then
            print_error "未知服务: $target (可选: new-api, panel, docs, all)"
            return 1
        fi
        local svc profile
        svc=$(echo "$resolved" | awk '{print $1}')
        profile=$(echo "$resolved" | awk '{print $2}')
        if [[ -n "$profile" ]]; then
            print_step "拉取并更新 $svc..."
            docker compose -f "$COMPOSE_FILE" --profile "$profile" pull "$svc"
            docker compose -f "$COMPOSE_FILE" --profile "$profile" up -d "$svc"
        else
            print_step "拉取并更新 $svc..."
            docker compose -f "$COMPOSE_FILE" pull "$svc"
            docker compose -f "$COMPOSE_FILE" up -d "$svc"
        fi
        print_info "$svc 已更新"
    fi
}
```

**Step 2: 验证脚本语法**

Run: `bash -n scripts/service.sh`
Expected: 无输出（无语法错误）

**Step 3: Commit**

```bash
git add scripts/service.sh
git commit -m "feat: 新增 docker_deploy 函数，支持 pull + up -d 单服务更新"
```

---

### Task 3: manage.sh 注册 deploy 命令

**Files:**
- Modify: `manage.sh` — 三处改动

**Step 1: 添加 do_deploy 统一调度**

在 `manage.sh` 第 607 行 `do_status()` 之后（`scripts/service.sh` 文件末尾的统一调度区域），添加：

注意：统一调度函数 `do_start/do_stop/do_restart/do_status` 定义在 `scripts/service.sh` 末尾（第 604-607 行），在那里追加：

```bash
do_deploy() { "${CURRENT_MODE}_deploy" "$@"; }
```

**Step 2: 在 manage.sh help 文本中添加 deploy 说明**

在 `manage.sh` 的 `show_help()` 函数中，第 33 行 `echo "  status"` 之后插入：

```bash
    echo "  deploy [target]    拉取最新镜像并更新（可指定 new-api|panel|docs|all，默认 new-api）"
```

**Step 3: 在 manage.sh case 路由中注册 deploy**

在 `manage.sh` 的 `case "$cmd"` 中，第 101 行 `status)` 之后插入：

```bash
        deploy)  do_deploy "${extra_args[@]+"${extra_args[@]}"}" ;;
```

**Step 4: 验证脚本语法**

Run: `bash -n manage.sh && bash -n scripts/service.sh`
Expected: 无输出（无语法错误）

**Step 5: 验证 help 输出包含 deploy**

Run: `bash manage.sh --mode=docker help 2>&1 | grep deploy`
Expected: 包含 `deploy [target]    拉取最新镜像并更新`

**Step 6: Commit**

```bash
git add manage.sh scripts/service.sh
git commit -m "feat: 注册 deploy 命令，支持 manage.sh deploy [target] 单服务更新"
```
