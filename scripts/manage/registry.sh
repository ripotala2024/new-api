#!/usr/bin/env bash
# scripts/manage/registry.sh — 镜像仓库管理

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
    # 同步凭证到 docker config（podman-compose/docker compose 读取此文件）
    local docker_cfg="$HOME/.docker/config.json"
    local podman_cfg="$HOME/.config/containers/auth.json"
    if [[ -f "$podman_cfg" ]]; then
        mkdir -p "$(dirname "$docker_cfg")"
        cp "$podman_cfg" "$docker_cfg"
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
        # 确保 GOPROXY 已配置（即使 Go 已安装）
        if is_china_network && [[ "${GOPROXY:-}" != *"goproxy.cn"* ]]; then
            export GOPROXY=https://goproxy.cn,direct
            print_info "已配置 GOPROXY=https://goproxy.cn,direct"
        fi
        print_info "依赖检查通过 (go=$(go version | awk '{print $3}'), bun=$(bun --version), podman=$(podman --version | awk '{print $3}'))"
        return 0
    fi

    print_warn "缺少依赖: ${missing[*]}"

    for tool in "${missing[@]}"; do
        case "$tool" in
            go)     ensure_go     || return 1 ;;
            bun)    ensure_bun    || return 1 ;;
            podman)
                local os
                os=$(uname -s | tr '[:upper:]' '[:lower:]')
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
                        sudo dnf install -y --disablerepo='charm*' podman || { print_error "podman 安装失败"; return 1; }
                    elif check_cmd yum; then
                        sudo yum install -y --disablerepo='charm*' podman || { print_error "podman 安装失败"; return 1; }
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

    print_step "构建 new-api 前端 (default)..."
    (
        cd "$SCRIPT_DIR/web/default" || return 1
        NODE_OPTIONS="--max-old-space-size=4096" \
            DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION="$version" bun run build
    ) || { print_error "new-api 前端构建失败 (default)"; return 1; }

    print_step "构建 new-api 前端 (classic)..."
    (
        cd "$SCRIPT_DIR/web/classic" || return 1
        DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION="$version" bun run build
    ) || { print_error "new-api 前端构建失败 (classic)"; return 1; }

    print_step "编译 new-api 后端 (${REGISTRY_GOOS}/${REGISTRY_GOARCH})..."
    (
        cd "$SCRIPT_DIR" || return 1
        CGO_ENABLED=0 GOOS="$REGISTRY_GOOS" GOARCH="$REGISTRY_GOARCH" GOEXPERIMENT=greenteagc \
            go build -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=${version}'" -o new-api
    ) || { print_error "new-api 后端编译失败"; return 1; }
    print_info "GOPROXY=$(go env GOPROXY)"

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

    # 将 IMAGE_TAG 写入 .env，供 docker-compose 使用
    local env_file="$SCRIPT_DIR/.env"
    if [[ -f "$env_file" ]]; then
        if grep -q '^IMAGE_TAG=' "$env_file"; then
            sed -i.bak "s|^IMAGE_TAG=.*|IMAGE_TAG=${tag}|" "$env_file" && rm -f "${env_file}.bak"
        else
            echo "IMAGE_TAG=${tag}" >> "$env_file"
        fi
        print_info "已更新 .env: IMAGE_TAG=${tag}"
    fi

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

# ── K3s 基础设施镜像预拉取 ──
# 与 deploy/k3s/*.yaml 中引用的镜像保持一致
K3S_INFRA_IMAGES=(
    "postgres:15"
    "redis:latest"
    "busybox:1.36"
    "mysql:8.0"
    "eipwork/kuboard:v4"
    "rancher/mirrored-library-busybox:1.37.0"
)

# 通过 Podman 拉取镜像并导入 K3s containerd
# 用法: registry_prepull_infra [image1 image2 ...]
# 不传参则使用 K3S_INFRA_IMAGES 列表
registry_prepull_infra() {
    header "预拉取基础设施镜像到 K3s"

    local images=("$@")
    if [[ ${#images[@]} -eq 0 ]]; then
        images=("${K3S_INFRA_IMAGES[@]}")
    fi

    local mirror="${DOCKER_MIRROR:-docker.1ms.run}"
    local ctr_bin="/usr/local/bin/ctr"
    local failed=0
    local skipped=0
    local imported=0

    # 检查工具
    if ! check_cmd crictl && ! check_cmd podman; then
        print_error "crictl 和 podman 均未安装，无法预拉取镜像"
        return 1
    fi
    if [[ ! -x "$ctr_bin" ]]; then
        print_error "ctr 未找到: $ctr_bin"
        return 1
    fi

    print_info "镜像代理: ${mirror}"
    print_info "镜像数量: ${#images[@]}"
    echo ""

    for image in "${images[@]}"; do
        # 判断是 library 镜像还是带命名空间的镜像
        local full_ref="docker.io/${image}"
        if [[ "$image" != */* ]]; then
            full_ref="docker.io/library/${image}"
        fi

        # 检查 K3s containerd 中是否已存在
        if "$ctr_bin" -n k8s.io images ls -q 2>/dev/null | grep -qF "$full_ref"; then
            print_info "跳过（已存在）: ${image}"
            skipped=$((skipped + 1))
            continue
        fi

        print_step "拉取 ${image}..."

        # 优先尝试 crictl pull（走 K3s containerd + registries.yaml mirror）
        if crictl pull "$full_ref" >/dev/null 2>&1; then
            print_info "crictl 拉取成功: ${image}"
            imported=$((imported + 1))
            continue
        fi

        print_warn "crictl 拉取失败，fallback 到 podman..."

        # fallback: podman pull（通过 mirror）→ ctr import
        local mirror_ref="${mirror}/${image}"
        if ! podman pull "$mirror_ref" >/dev/null 2>&1; then
            print_error "拉取失败: ${image}"
            failed=$((failed + 1))
            continue
        fi

        print_step "导入 K3s..."
        if ! podman save "$mirror_ref" | "$ctr_bin" -n k8s.io images import --all-platforms - >/dev/null 2>&1; then
            print_error "导入失败: ${image}"
            failed=$((failed + 1))
            continue
        fi

        # 打标签：mirror_ref → docker.io/... 格式
        "$ctr_bin" -n k8s.io images tag "$mirror_ref" "$full_ref" 2>/dev/null || true
        # library 镜像额外打 docker.io/<image> 标签（K3s 可能用短名引用）
        if [[ "$image" != */* ]]; then
            "$ctr_bin" -n k8s.io images tag "$mirror_ref" "docker.io/${image}" 2>/dev/null || true
        fi

        print_info "podman 导入完成: ${image}"
        imported=$((imported + 1))
    done

    echo ""
    print_info "预拉取完成: 导入 ${imported}, 跳过 ${skipped}, 失败 ${failed}"
    [[ $failed -eq 0 ]]
}
