#!/usr/bin/env bash
# scripts/registry.sh — 镜像仓库管理

registry_check_env() {
    local missing=()
    [[ -z "$REGISTRY_URL" ]] && missing+=("REGISTRY_URL")
    [[ -z "$REGISTRY_USERNAME" ]] && missing+=("REGISTRY_USERNAME")
    [[ -z "$REGISTRY_PASSWORD" ]] && missing+=("REGISTRY_PASSWORD")
    [[ -z "$REGISTRY_NAMESPACE" ]] && missing+=("REGISTRY_NAMESPACE")
    if [[ ${#missing[@]} -gt 0 ]]; then
        print_error "缺少环境变量: ${missing[*]}"
        print_info "请设置: export REGISTRY_URL=xxx REGISTRY_USERNAME=xxx REGISTRY_PASSWORD=xxx REGISTRY_NAMESPACE=xxx"
        return 1
    fi
}

registry_login() {
    print_step "登录镜像仓库 ${REGISTRY_URL}..."
    echo "$REGISTRY_PASSWORD" | podman login "$REGISTRY_URL" -u "$REGISTRY_USERNAME" --password-stdin
    if [[ $? -ne 0 ]]; then
        print_error "登录失败"
        return 1
    fi
    print_info "登录成功"
}

registry_detect_platform() {
    local arch
    arch=$(uname -m)
    case "$arch" in
        arm64|aarch64) echo "linux/arm64" ;;
        x86_64|amd64)  echo "linux/amd64" ;;
        *) print_error "不支持的架构: $arch"; return 1 ;;
    esac
}

registry_gen_tag() {
    local version
    version=$(get_version)
    local base="${version}-$(date +'%Y%m%d')"
    # 如果传入了平台参数且是单平台，追加架构后缀
    local platform="${1:-}"
    if [[ -n "$platform" && "$platform" != *","* ]]; then
        local arch="${platform##*/}"  # linux/arm64 → arm64
        echo "${base}-${arch}"
    else
        echo "$base"
    fi
}
registry_full_image() {
    local name="$1" tag="$2"
    echo "${REGISTRY_URL}/${REGISTRY_NAMESPACE}/${name}:${tag}"
}

registry_build_push_single() {
    local name="$1" dockerfile="$2" context="$3" platform="$4" tag="$5"
    local full_image full_latest

    full_image=$(registry_full_image "$name" "$tag")
    full_latest=$(registry_full_image "$name" "latest")

    print_step "构建 ${name} (${platform})..."
    podman build \
        --platform "$platform" \
        -f "$dockerfile" \
        -t "$full_image" \
        -t "$full_latest" \
        "$context"
    if [[ $? -ne 0 ]]; then
        print_error "${name} 构建失败"
        return 1
    fi

    print_step "推送 ${full_image}..."
    podman push "$full_image"
    print_step "推送 ${full_latest}..."
    podman push "$full_latest"
    print_info "${name} 推送完成"
}

registry_build_push_multi() {
    local name="$1" dockerfile="$2" context="$3" platforms="$4" tag="$5"
    local full_image full_latest manifest_name

    full_image=$(registry_full_image "$name" "$tag")
    full_latest=$(registry_full_image "$name" "latest")
    manifest_name="localhost/${name}-manifest:${tag}"

    # 清理旧 manifest
    podman manifest rm "$manifest_name" 2>/dev/null || true

    print_step "创建 manifest: ${name}..."
    podman manifest create "$manifest_name"

    IFS=',' read -ra PLATS <<< "$platforms"
    for plat in "${PLATS[@]}"; do
        print_step "构建 ${name} (${plat})..."
        podman build \
            --platform "$plat" \
            -f "$dockerfile" \
            --manifest "$manifest_name" \
            "$context"
        if [[ $? -ne 0 ]]; then
            print_error "${name} 构建失败 (${plat})"
            return 1
        fi
    done

    print_step "推送 manifest ${full_image}..."
    podman manifest push "$manifest_name" "docker://${full_image}"
    print_step "推送 manifest ${full_latest}..."
    podman manifest push "$manifest_name" "docker://${full_latest}"

    # 清理
    podman manifest rm "$manifest_name" 2>/dev/null || true
    print_info "${name} 多平台推送完成"
}

# ── 依赖检查与自动安装 ──
registry_ensure_deps() {
    local missing=()

    # 检查必需工具
    check_cmd go     || missing+=("go")
    check_cmd bun    || missing+=("bun")
    check_cmd podman || missing+=("podman")

    if [[ ${#missing[@]} -eq 0 ]]; then
        print_info "依赖检查通过 (go=$(go version | awk '{print $3}'), bun=$(bun --version), podman=$(podman --version | awk '{print $3}'))"
        return 0
    fi

    print_warn "缺少依赖: ${missing[*]}"

    local os
    os=$(uname -s | tr '[:upper:]' '[:lower:]')

    for tool in "${missing[@]}"; do
        print_step "安装 ${tool}..."
        case "$tool" in
            go)
                if [[ "$os" == "darwin" ]]; then
                    if check_cmd brew; then
                        brew install go || { print_error "go 安装失败"; return 1; }
                    else
                        print_error "请手动安装 Go: https://go.dev/dl/"; return 1
                    fi
                elif [[ "$os" == "linux" ]]; then
                    # 使用官方二进制安装，避免发行版仓库版本过旧
                    local go_ver="1.25.1" arch
                    arch=$(uname -m)
                    case "$arch" in
                        x86_64)       arch="amd64" ;;
                        aarch64|arm64) arch="arm64" ;;
                    esac
                    local go_tar="go${go_ver}.linux-${arch}.tar.gz"
                    print_info "下载 Go ${go_ver} (${arch})..."
                    curl -fsSL "https://go.dev/dl/${go_tar}" -o "/tmp/${go_tar}" \
                        && sudo rm -rf /usr/local/go \
                        && sudo tar -C /usr/local -xzf "/tmp/${go_tar}" \
                        && rm -f "/tmp/${go_tar}" \
                        || { print_error "Go 安装失败"; return 1; }
                    export PATH="/usr/local/go/bin:$PATH"
                fi
                ;;
            bun)
                if [[ "$os" == "darwin" ]] && check_cmd brew; then
                    brew install oven-sh/bun/bun || { print_error "bun 安装失败"; return 1; }
                else
                    curl -fsSL https://bun.sh/install | bash || { print_error "bun 安装失败"; return 1; }
                    export PATH="$HOME/.bun/bin:$PATH"
                fi
                ;;
            podman)
                if [[ "$os" == "darwin" ]]; then
                    if check_cmd brew; then
                        brew install podman || { print_error "podman 安装失败"; return 1; }
                    else
                        print_error "请手动安装 Podman: https://podman.io/"; return 1
                    fi
                elif [[ "$os" == "linux" ]]; then
                    if check_cmd apt-get; then
                        sudo apt-get update && sudo apt-get install -y podman || { print_error "podman 安装失败"; return 1; }
                    elif check_cmd dnf; then
                        sudo dnf install -y podman || { print_error "podman 安装失败"; return 1; }
                    elif check_cmd yum; then
                        sudo yum install -y podman || { print_error "podman 安装失败"; return 1; }
                    else
                        print_error "无法自动安装 podman，请手动安装"; return 1
                    fi
                fi
                ;;
        esac
        # 验证安装成功
        if ! check_cmd "$tool"; then
            print_error "${tool} 安装后仍不可用，请检查 PATH"
            return 1
        fi
        print_info "${tool} 安装成功"
    done
}

# ── 前端依赖安装（node_modules）──
registry_ensure_node_modules() {
    local dir="$1"
    if [[ ! -d "${dir}/node_modules" ]]; then
        print_step "安装前端依赖: ${dir}..."
        (cd "$dir" && bun install --frozen-lockfile) || { print_error "${dir} 依赖安装失败"; return 1; }
    fi
}

# ── 宿主机编译：解析 platform 获取 GOOS/GOARCH ──
registry_parse_platform() {
    # linux/arm64 → GOOS=linux GOARCH=arm64
    local platform="$1"
    REGISTRY_GOOS="${platform%%/*}"
    REGISTRY_GOARCH="${platform##*/}"
}

# ── 宿主机编译：new-api 前端 + Go 后端 ──
registry_build_newapi() {
    local version
    version=$(get_version)

    registry_ensure_node_modules "$SCRIPT_DIR/web" || return 1

    print_step "构建 new-api 前端..."
    (
        cd "$SCRIPT_DIR/web" || return 1
        DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION="$version" bun run build
    ) || { print_error "new-api 前端构建失败"; return 1; }

    print_step "编译 new-api 后端 (${REGISTRY_GOOS}/${REGISTRY_GOARCH})..."
    (
        cd "$SCRIPT_DIR" || return 1
        CGO_ENABLED=0 GOOS="$REGISTRY_GOOS" GOARCH="$REGISTRY_GOARCH" GOEXPERIMENT=greenteagc \
            go build -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=${version}'" -o new-api
    ) || { print_error "new-api 后端编译失败"; return 1; }

    print_info "new-api 编译完成"
}

# ── 宿主机编译：panel 前端 + Go 后端 ──
registry_build_panel() {
    registry_ensure_node_modules "$SCRIPT_DIR/panel/web" || return 1

    print_step "构建 panel 前端..."
    (
        cd "$SCRIPT_DIR/panel/web" || return 1
        bun run build
    ) || { print_error "panel 前端构建失败"; return 1; }

    print_step "编译 panel 后端 (${REGISTRY_GOOS}/${REGISTRY_GOARCH})..."
    (
        cd "$SCRIPT_DIR/panel" || return 1
        CGO_ENABLED=0 GOOS="$REGISTRY_GOOS" GOARCH="$REGISTRY_GOARCH" \
            go build -o panel .
    ) || { print_error "panel 后端编译失败"; return 1; }

    print_info "panel 编译完成"
}

# ── 宿主机编译：docs-site (vitepress) ──
registry_build_docs() {
    registry_ensure_node_modules "$SCRIPT_DIR/docs-site" || return 1

    print_step "构建 docs-site..."
    (
        cd "$SCRIPT_DIR/docs-site" || return 1
        bun run build
    ) || { print_error "docs-site 构建失败"; return 1; }

    print_info "docs-site 构建完成"
}

# ── 清理宿主机编译产物 ──
registry_clean_artifacts() {
    rm -f "$SCRIPT_DIR/new-api" "$SCRIPT_DIR/panel/panel"
}

registry_publish() {
    header "Registry 镜像构建与推送"

    registry_ensure_deps || return 1
    registry_check_env || return 1
    registry_login || return 1

    local platform=""
    local only=""

    # 解析参数
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --platform) platform="$2"; shift ;;
            --only) only="$2"; shift ;;
            *) print_warn "未知参数: $1" ;;
        esac
        shift
    done

    # 自动检测平台
    if [[ -z "$platform" ]]; then
        platform=$(registry_detect_platform) || return 1
    fi

    local tag
    tag=$(registry_gen_tag "$platform")
    local is_multi=false
    [[ "$platform" == *","* ]] && is_multi=true
    print_info "版本标签: ${tag}"
    print_info "目标平台: ${platform}"
    print_info "仓库地址: ${REGISTRY_URL}/${REGISTRY_NAMESPACE}"
    echo ""

    # 解析目标平台的 GOOS/GOARCH
    registry_parse_platform "$platform"

    # 宿主机编译阶段
    local build_targets=("new-api" "panel" "docs")
    if [[ -n "$only" ]]; then
        build_targets=("$only")
    fi

    for target in "${build_targets[@]}"; do
        case "$target" in
            new-api) registry_build_newapi || { registry_clean_artifacts; return 1; } ;;
            panel)   registry_build_panel  || { registry_clean_artifacts; return 1; } ;;
            docs)    registry_build_docs   || { registry_clean_artifacts; return 1; } ;;
        esac
    done

    # 镜像打包 + 推送阶段（Dockerfile.registry 只做 COPY）
    local i
    for i in "${!REGISTRY_IMAGES[@]}"; do
        local name="${REGISTRY_IMAGES[$i]}"
        local ctx="${REGISTRY_CONTEXTS[$i]}"

        # --only 过滤
        if [[ -n "$only" ]]; then
            case "$only" in
                new-api) [[ "$name" != "new-api" ]] && continue ;;
                panel)   [[ "$name" != "new-api-panel" ]] && continue ;;
                docs)    [[ "$name" != "new-api-docs" ]] && continue ;;
                *) print_error "无效的 --only 值: $only (可选: new-api, panel, docs)"; return 1 ;;
            esac
        fi

        # 统一使用 Dockerfile.registry
        local dockerfile="${ctx}/Dockerfile.registry"

        if $is_multi; then
            registry_build_push_multi "$name" "$dockerfile" "$ctx" "$platform" "$tag" || return 1
        else
            registry_build_push_single "$name" "$dockerfile" "$ctx" "$platform" "$tag" || return 1
        fi
    done

    # 清理宿主机编译产物
    registry_clean_artifacts

    echo ""
    print_info "全部推送完成！"
    print_info "标签: ${tag} + latest"
}

registry_status() {
    header "Registry 镜像仓库状态"

    if [[ -z "$REGISTRY_URL" ]]; then
        print_warn "未配置 REGISTRY_URL 环境变量"
    else
        print_info "仓库地址:  ${REGISTRY_URL}"
        print_info "命名空间:  ${REGISTRY_NAMESPACE:-未设置}"
        print_info "用户名:    ${REGISTRY_USERNAME:-未设置}"
        print_info "密码:      ${REGISTRY_PASSWORD:+******}"
    fi
    echo ""
    print_info "本地镜像:"
    for name in "${REGISTRY_IMAGES[@]}"; do
        echo ""
        print_step "${name}:"
        podman images --format "  {{.Repository}}:{{.Tag}}  {{.Size}}  {{.Created}}" \
            --filter "reference=*${name}*" 2>/dev/null || echo "  (无)"
    done
}

# 将 .env 中的 registry 配置同步到 k8s Secret
registry_sync_secret() {
    header "同步 Registry 配置到 K8s Secret"

    registry_check_env || return 1

    local namespace="${K3S_NAMESPACE:-new-api}"
    local secret_name="new-api-secret"

    # 检查 kubectl 可用
    if ! command -v kubectl &>/dev/null; then
        print_error "kubectl 未安装"
        return 1
    fi

    # 检查集群连接
    if ! kubectl cluster-info &>/dev/null; then
        print_error "无法连接 K8s 集群"
        return 1
    fi

    # 检查 secret 是否存在
    if ! kubectl get secret "$secret_name" -n "$namespace" &>/dev/null; then
        print_error "Secret $secret_name 不存在于 $namespace 命名空间"
        return 1
    fi

    print_info "目标: $namespace/$secret_name"
    print_info "写入: REGISTRY_URL=$REGISTRY_URL"
    print_info "写入: REGISTRY_USERNAME=$REGISTRY_USERNAME"
    print_info "写入: REGISTRY_PASSWORD=******"
    print_info "写入: REGISTRY_NAMESPACE=$REGISTRY_NAMESPACE"
    echo ""

    # 用 kubectl patch 写入 base64 编码的值
    kubectl patch secret "$secret_name" -n "$namespace" --type merge -p "{
        \"data\": {
            \"registry-url\": \"$(echo -n "$REGISTRY_URL" | base64)\",
            \"registry-username\": \"$(echo -n "$REGISTRY_USERNAME" | base64)\",
            \"registry-password\": \"$(echo -n "$REGISTRY_PASSWORD" | base64)\",
            \"registry-namespace\": \"$(echo -n "$REGISTRY_NAMESPACE" | base64)\"
        }
    }"

    if [[ $? -eq 0 ]]; then
        print_info "Secret 已更新，重启 panel 以生效:"
        echo "  kubectl rollout restart deployment/panel -n $namespace"
    else
        print_error "Secret 更新失败"
        return 1
    fi
}
