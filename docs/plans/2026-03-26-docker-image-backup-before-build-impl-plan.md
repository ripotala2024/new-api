# Docker 镜像构建前自动备份 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 在 `manage.sh` 的 `build_docker_image` 中，构建新镜像前自动备份当前镜像，保留最近 5 个备份，支持快速回退。

**Architecture:** 改造 `build_docker_image` 函数，在 `docker build` 前检查并 tag 当前镜像，构建后清理超出保留数量的旧备份。所有改动集中在 `manage.sh` 一个文件。

**Tech Stack:** Bash, Docker CLI

---

### Task 1: 改造 build_docker_image 函数

**Files:**
- Modify: `manage.sh:495-507`

**Step 1: 替换 `build_docker_image` 函数**

将 `manage.sh` 第 495-507 行的 `build_docker_image` 函数替换为以下内容：

```bash
build_docker_image() {
    if ! check_cmd docker; then
        print_error "docker 未安装"
        return 1
    fi
    local version
    version=$(get_version)
    local image_tag="${APP_NAME}:local"
    local backup_keep=5

    # 备份当前镜像（如果存在）
    if docker image inspect "$image_tag" &>/dev/null; then
        local backup_tag="${APP_NAME}:local-$(date +%Y%m%d-%H%M%S)"
        print_step "备份当前镜像: ${image_tag} → ${backup_tag}"
        docker tag "$image_tag" "$backup_tag"
        print_info "备份完成: ${backup_tag}"
    else
        print_step "首次构建，跳过备份"
    fi

    # 构建新镜像
    print_step "构建 Docker 镜像: ${image_tag} (v${version})..."
    docker build -t "$image_tag" .

    # 清理旧备份，保留最近 N 个
    local backup_tags=()
    while IFS= read -r tag; do
        [[ -n "$tag" ]] && backup_tags+=("$tag")
    done < <(docker images --format '{{.Tag}}' "$APP_NAME" | grep '^local-' | sort)

    if (( ${#backup_tags[@]} > backup_keep )); then
        local to_remove=$(( ${#backup_tags[@]} - backup_keep ))
        print_step "清理旧备份镜像（保留最近 ${backup_keep} 个，删除 ${to_remove} 个）..."
        for (( i=0; i<to_remove; i++ )); do
            docker rmi "${APP_NAME}:${backup_tags[$i]}" 2>/dev/null && \
                print_step "已删除: ${APP_NAME}:${backup_tags[$i]}"
        done
    fi

    print_info "Docker 镜像构建完成: ${image_tag}"
    print_info "运行 'docker compose up -d' 即可生效"

    # 打印回退提示
    if [[ -n "${backup_tag:-}" ]]; then
        echo ""
        print_info "回退命令: docker tag ${backup_tag} ${image_tag} && docker compose restart ${APP_NAME}"
    fi
}
```

**Step 2: 验证语法**

Run: `bash -n manage.sh`
Expected: 无输出（语法正确）

**Step 3: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): auto-backup docker image before build

构建 new-api:local 前自动打时间戳备份标签，保留最近 5 个，
超出的自动清理。构建完成后提示回退命令。"
```

---

### Task 2: 手动验证（可选）

以下为手动验证步骤，确认功能正常：

**验证 1: 首次构建（无现有镜像）**

```bash
# 确保没有 new-api:local 镜像
docker rmi new-api:local 2>/dev/null
./manage.sh build docker
# 预期：打印 "首次构建，跳过备份"，正常构建
```

**验证 2: 二次构建（有现有镜像）**

```bash
./manage.sh build docker
# 预期：打印 "备份当前镜像: new-api:local → new-api:local-YYYYMMDD-HHMMSS"
# 预期：构建完成后打印回退命令
```

**验证 3: 查看备份列表**

```bash
docker images new-api --format '{{.Tag}}' | grep '^local-'
# 预期：看到带时间戳的备份标签
```

**验证 4: 回退测试**

```bash
docker tag new-api:local-YYYYMMDD-HHMMSS new-api:local
docker compose restart new-api
# 预期：服务使用旧镜像正常运行
```
