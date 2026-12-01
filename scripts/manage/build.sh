#!/usr/bin/env bash
# scripts/manage/build.sh — 构建与编译

# --- panel 镜像构建 ---
panel_build() {
    local version
    version=$(get_version)
    print_step "构建控制面板镜像 (${version})..."
    podman build -t new-api-panel:local -t "new-api-panel:${version}" ./panel
    print_info "控制面板镜像构建完成: new-api-panel:${version}"
}

# --- 文档站镜像构建 ---
docs_build() {
    print_step "构建文档站镜像..."
    podman build -t new-api-docs:local ./docs-site
    print_info "文档站镜像构建完成: new-api-docs:local"
}

build_backend() {
    if ! check_cmd go; then
        print_error "go 未安装，无法编译后端"
        return 1
    fi
    local version
    version=$(get_version)
    print_step "编译后端 (version: $version)..."
    go build -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=${version}'" -o "$APP_NAME"
    print_info "后端编译完成: ./$APP_NAME"
}

build_frontend() {
    if ! check_cmd bun; then
        print_error "bun 未安装，无法构建前端"
        return 1
    fi
    local version
    version=$(get_version)
    print_step "构建前端 (version: $version)..."
    (cd web && bun install && VITE_REACT_APP_VERSION="$version" bun run build)
    print_info "前端构建完成: web/dist/"
}

build_all() {
    build_frontend
    build_backend
    print_info "全量构建完成"
}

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
    if ! DOCKER_BUILDKIT=1 docker build -t "$image_tag" .; then
        print_error "Docker 镜像构建失败"
        if [[ -n "${backup_tag:-}" ]]; then
            print_info "旧镜像备份仍在: ${backup_tag}"
        fi
        return 1
    fi

    # 清理旧备份，保留最近 N 个
    local backup_tags=()
    while IFS= read -r tag; do
        [[ -n "$tag" ]] && backup_tags+=("$tag")
    done < <(docker images --format '{{.Tag}}' "$APP_NAME" | grep '^local-' | sort)

    if (( ${#backup_tags[@]} > backup_keep )); then
        local to_remove=$(( ${#backup_tags[@]} - backup_keep ))
        print_step "清理旧备份镜像（保留最近 ${backup_keep} 个，删除 ${to_remove} 个）..."
        for (( i=0; i<to_remove; i++ )); do
            if docker rmi "${APP_NAME}:${backup_tags[$i]}" 2>/dev/null; then
                print_step "已删除: ${APP_NAME}:${backup_tags[$i]}"
            else
                print_warn "无法删除: ${APP_NAME}:${backup_tags[$i]}（可能被容器引用）"
            fi
        done
    fi

    print_info "Docker 镜像构建完成: ${image_tag}"
    print_info "运行 'docker compose up -d' 即可生效"

    # 打印回退提示
    if [[ -n "${backup_tag:-}" ]]; then
        echo ""
        print_info "回退命令: docker tag ${backup_tag} ${image_tag} && docker compose up -d ${APP_NAME}"
    fi
}
