#!/usr/bin/env bash
# scripts/manage/cluster.sh — k3s + k3d 集群管理

# === k3s 升级/回滚/扩缩容/日志 ===

k3s_upgrade() {
    local image="${1:-}"
    if [[ -z "$image" ]]; then
        print_error "用法: manage.sh k3s upgrade <image>"
        return 1
    fi
    print_step "滚动升级到 ${image}..."
    kubectl -n "$K3S_NAMESPACE" set image deployment/"$APP_NAME" "$APP_NAME=$image"
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/"$APP_NAME" --timeout=120s
    print_info "升级完成: ${image}"
}

k3s_rollback() {
    print_step "回滚到上一版本..."
    kubectl -n "$K3S_NAMESPACE" rollout undo deployment/"$APP_NAME"
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/"$APP_NAME" --timeout=120s
    print_info "回滚完成"
}

k3s_scale() {
    local replicas="${1:-}"
    if [[ -z "$replicas" ]]; then
        print_error "用法: manage.sh k3s scale <replicas>"
        return 1
    fi
    kubectl -n "$K3S_NAMESPACE" scale deployment/"$APP_NAME" --replicas="$replicas"
    print_info "已调整为 ${replicas} 副本"
}

k3s_logs() {
    local lines="${1:-100}"
    kubectl -n "$K3S_NAMESPACE" logs -l app="$APP_NAME" --tail="$lines" --timestamps
}

k3s_logs_follow() {
    kubectl -n "$K3S_NAMESPACE" logs -l app="$APP_NAME" -f --tail=100 --timestamps
}

# === k3s 集群安装管理 ===
k3s_check_system() {
    if [[ "$(uname)" != "Linux" ]]; then
        print_error "K3s 仅支持 Linux 系统"
        return 1
    fi
    if [[ $EUID -ne 0 ]]; then
        print_error "请使用 root 或 sudo 运行"
        return 1
    fi
    local mem_mb
    mem_mb=$(free -m | awk '/Mem:/{print $2}')
    local cpu_count
    cpu_count=$(nproc)
    print_info "系统: $(uname -r) | CPU: ${cpu_count} 核 | 内存: ${mem_mb} MB"
    if (( mem_mb < 1024 )); then
        print_warn "内存不足 1GB，可能影响稳定性"
    fi
}

k3s_probe_mirrors() {
    local mirrors=("docker.1ms.run" "docker.xuanyuan.me" "dockerhub.icu")
    local reachable=()
    local unreachable=()

    for m in "${mirrors[@]}"; do
        if curl -sf --max-time 5 "https://${m}/v2/" >/dev/null 2>&1; then
            reachable+=("$m")
        else
            print_warn "镜像代理不可达: ${m}"
            unreachable+=("$m")
        fi
    done

    # 可达的排前面，不可达的排后面
    PROBED_MIRRORS=("${reachable[@]}" "${unreachable[@]}")
    if [[ ${#reachable[@]} -eq 0 ]]; then
        print_warn "所有镜像代理均不可达，将使用默认列表"
        PROBED_MIRRORS=("${mirrors[@]}")
    fi
}

k3s_setup_registries() {
    local registries_file="/etc/rancher/k3s/registries.yaml"

    print_step "探测镜像代理可达性..."
    k3s_probe_mirrors

    print_step "配置 K3s 镜像代理..."
    mkdir -p /etc/rancher/k3s

    # 生成 endpoint 列表
    local endpoints=""
    for m in "${PROBED_MIRRORS[@]}"; do
        endpoints="${endpoints}      - \"https://${m}\"\n"
    done

    cat > "$registries_file" <<EOF
mirrors:
  "docker.io":
    endpoint:
$(echo -e "$endpoints")
EOF

    # 如果配置了阿里云仓库凭证，追加 configs 段
    if [[ -n "${REGISTRY_URL:-}" && -n "${REGISTRY_USERNAME:-}" ]]; then
        cat >> "$registries_file" <<EOF
  "${REGISTRY_URL}":
    endpoint:
      - "https://${REGISTRY_URL}"
configs:
  "${REGISTRY_URL}":
    auth:
      username: "${REGISTRY_USERNAME}"
      password: "${REGISTRY_PASSWORD}"
EOF
    fi

    print_info "已写入 ${registries_file}"

    # 如果 K3s 已在运行，重启使配置生效并等待就绪
    if systemctl is-active k3s &>/dev/null; then
        print_step "重启 K3s 使镜像代理配置生效..."
        systemctl restart k3s
        sleep 5
        local retries=0
        while ! kubectl get nodes &>/dev/null; do
            retries=$((retries + 1))
            if (( retries > 30 )); then
                print_error "K3s 重启后未恢复就绪"
                return 1
            fi
            sleep 2
        done
        print_info "K3s 已重启，镜像代理配置已生效"
    fi
}

k3s_setup() {
    header "安装 K3s 主节点"
    k3s_check_system || return 1

    if ! confirm "开始安装 K3s 主节点？"; then
        print_info "已取消"; return
    fi

    local install_args="--disable=traefik"

    # 禁用 Charm 仓库避免 yum/dnf 卡死
    if [[ -f /etc/yum.repos.d/charm.repo ]]; then
        sudo dnf config-manager --set-disabled charm 2>/dev/null || true
    fi

    print_step "下载并安装 K3s..."
    # 国内使用 rancher 镜像加速，跳过 SELinux RPM（仓库不可达）
    curl -sfL https://rancher-mirror.rancher.cn/k3s/k3s-install.sh | \
        INSTALL_K3S_MIRROR=cn \
        INSTALL_K3S_SKIP_SELINUX_RPM=true \
        INSTALL_K3S_EXEC="server ${install_args}" sh -

    print_step "等待集群就绪..."
    local retries=30
    while (( retries > 0 )); do
        if kubectl get nodes &>/dev/null; then break; fi
        sleep 2
        (( retries-- ))
    done

    if (( retries == 0 )); then
        print_error "K3s 启动超时"
        return 1
    fi

    mkdir -p ~/.kube
    cp /etc/rancher/k3s/k3s.yaml ~/.kube/config
    chmod 600 ~/.kube/config
    print_info "K3s 主节点安装完成"

    # 配置镜像代理加速
    k3s_setup_registries

    local token master_ip
    token=$(cat /var/lib/rancher/k3s/server/node-token)
    master_ip=$(hostname -I | awk '{print $1}')

    echo ""
    print_info "加入集群信息:"
    print_step "主节点 IP: ${master_ip}"
    print_step "Token: ${token}"
    echo ""
    print_info "在工作节点上运行: ./manage.sh k3s join"
}

k3s_join() {
    header "加入 K3s 集群"
    k3s_check_system || return 1

    local master_ip token
    echo -en "${CYAN}请输入主节点 IP 地址: ${NC}"
    read -r master_ip
    echo -en "${CYAN}请输入节点 Token: ${NC}"
    read -r token

    if [[ -z "$master_ip" || -z "$token" ]]; then
        print_error "IP 和 Token 不能为空"
        return 1
    fi

    if ! confirm "确认加入集群 ${master_ip}？"; then
        print_info "已取消"; return
    fi

    print_step "加入集群中..."
    curl -sfL https://rancher-mirror.rancher.cn/k3s/k3s-install.sh | \
        INSTALL_K3S_MIRROR=cn \
        INSTALL_K3S_SKIP_SELINUX_RPM=true \
        K3S_URL="https://${master_ip}:6443" K3S_TOKEN="${token}" sh -

    print_info "工作节点已加入集群"
}

k3s_traefik() {
    header "安装 Traefik Ingress"

    if ! check_cmd kubectl; then
        print_error "kubectl 未找到，请先安装 K3s"
        return 1
    fi

    if ! check_cmd helm; then
        if confirm "Helm 未安装，是否自动安装？"; then
            curl -sfL https://mirrors.huaweicloud.com/helm/get-helm-3 | bash
        else
            print_error "需要 Helm 来安装 Traefik"
            return 1
        fi
    fi
    print_step "添加 Traefik Helm 仓库..."
    helm repo add traefik https://traefik.github.io/charts 2>/dev/null || true
    helm repo update

    print_step "安装 Traefik..."
    helm upgrade --install traefik traefik/traefik \
        --namespace kube-system \
        --set ports.web.port=80 \
        --set ports.websecure.port=443 \
        --set ingressRoute.dashboard.enabled=true \
        --set providers.kubernetesIngress.enabled=true \
        --set logs.general.level=INFO

    print_info "Traefik 安装完成"
}

# Nginx 反代预检查：验证配置文件存在且端口正确
# 配置文件名跟生产一致，域名根据环境区分（api-dev / api）
k3s_preflight_nginx() {
    header "Nginx 反代预检查"

    # 检测环境：如果当前域名含 api-dev 则为预发环境
    local domain_suffix="api.lingmiaoai.com"
    if nginx -T 2>/dev/null | grep -q "api-dev.lingmiaoai.com"; then
        domain_suffix="api-dev.lingmiaoai.com"
    fi

    local -A checks=(
        ["api.lingmiaoai.com.conf"]="api.${domain_suffix}|30000"
        ["doc.lingmiaoai.com.conf"]="doc.${domain_suffix}|30080"
        ["panel.api.lingmiaoai.com.conf"]="panel.${domain_suffix}|30090"
        ["kuboard.api.lingmiaoai.com.conf"]="kuboard.${domain_suffix}|30081"
    )

    local nginx_dir="/etc/nginx/conf.d"
    local ssl_cert="/etc/nginx/ssl/${domain_suffix%%.*}-${domain_suffix#*.}.crt"
    local errors=0

    # SSL 证书检查
    # 尝试匹配 api-dev.lingmiaoai.crt 或 api.lingmiaoai.crt
    local found_cert=false
    for pattern in /etc/nginx/ssl/*lingmiaoai*crt; do
        if [[ -f "$pattern" ]]; then
            found_cert=true
            break
        fi
    done
    if $found_cert; then
        print_info "SSL 证书: 已找到"
    else
        print_error "SSL 证书: 未找到 /etc/nginx/ssl/*lingmiaoai*"
        errors=$((errors + 1))
    fi

    for conf in "${!checks[@]}"; do
        local filepath="${nginx_dir}/${conf}"
        local expected="${checks[$conf]}"
        local expected_domain="${expected%|*}"
        local expected_port="${expected#*|}"

        # 配置文件存在性
        if [[ ! -f "$filepath" ]]; then
            print_error "缺少配置: ${conf} (域名: ${expected_domain}, 端口: ${expected_port})"
            errors=$((errors + 1))
            continue
        fi

        # 检查 server_name
        if ! grep -q "server_name.*${expected_domain}" "$filepath"; then
            print_warn "${conf}: server_name 未匹配 ${expected_domain}"
            errors=$((errors + 1))
        fi

        # 检查 proxy_pass 端口
        if ! grep -q "proxy_pass.*127.0.0.1:${expected_port}" "$filepath"; then
            local actual_port
            actual_port=$(grep "proxy_pass" "$filepath" | grep -oP ':\K\d+' | head -1)
            print_error "${conf}: 端口 ${actual_port:-未知} → 应为 ${expected_port}"
            errors=$((errors + 1))
        else
            print_info "${conf}: ${expected_domain} → :${expected_port}"
        fi
    done

    # nginx 语法检查
    if check_cmd nginx; then
        if nginx -t 2>/dev/null; then
            print_info "Nginx 语法检查: 通过"
        else
            print_error "Nginx 语法检查: 失败"
            errors=$((errors + 1))
        fi
    fi

    echo ""
    if [[ $errors -gt 0 ]]; then
        print_error "预检查发现 ${errors} 个问题，请修复后再部署"
        return 1
    fi
    print_info "Nginx 预检查全部通过"
}

k3s_import_kuboard() {
    header "导入集群到 Kuboard"

    local kuboard_url="http://localhost:30081"
    local cluster_name="new-api"
    local kuboard_user="admin"
    local kuboard_pass="Kuboard123"

    # 1. 等待 Kuboard Pod Ready
    print_step "等待 Kuboard 就绪..."
    kubectl -n kuboard rollout status deployment/kuboard --timeout=120s 2>/dev/null || {
        print_error "Kuboard 未就绪"
        return 1
    }

    # 等待 API 可用
    local retries=0
    while ! curl -sf "${kuboard_url}" >/dev/null 2>&1; do
        retries=$((retries + 1))
        if (( retries > 30 )); then
            print_error "Kuboard API 不可达: ${kuboard_url}"
            return 1
        fi
        sleep 2
    done
    print_info "Kuboard API 已就绪"

    # 2. 登录获取 Token
    local login_result
    login_result=$(curl -sf -X POST "${kuboard_url}/api/login.kuboard.cn/v4/login" \
        -H 'Content-Type: application/json' \
        -d "{\"username\":\"${kuboard_user}\",\"password\":\"$(echo -n "${kuboard_pass}" | base64)\"}" 2>/dev/null) || {
        print_warn "Kuboard 登录失败，跳过集群导入（默认密码可能已修改）"
        return 0
    }

    local token
    token=$(echo "$login_result" | python3 -c "import sys,json; print(json.load(sys.stdin)['data']['accessToken'])" 2>/dev/null) || {
        print_warn "无法解析 Kuboard Token，跳过集群导入"
        return 0
    }

    # 3. 检查集群是否已存在
    local cluster_list
    cluster_list=$(curl -sf "${kuboard_url}/api/cluster.kuboard.cn/v4/cluster" \
        -H "Authorization: Bearer ${token}" 2>/dev/null)
    if echo "$cluster_list" | grep -q "\"name\":\"${cluster_name}\"" 2>/dev/null; then
        print_info "Kuboard 已导入集群 ${cluster_name}，跳过"
        return 0
    fi

    # 4. 获取 ServiceAccount Token
    local sa_token
    sa_token=$(kubectl exec deployment/kuboard -n kuboard -- \
        cat /var/run/secrets/kubernetes.io/serviceaccount/token 2>/dev/null) || {
        print_warn "无法获取 ServiceAccount Token，跳过集群导入"
        return 0
    }

    # 5. 导入集群
    print_step "导入 K3s 集群到 Kuboard..."
    local import_result
    import_result=$(curl -sf -X POST "${kuboard_url}/api/cluster.kuboard.cn/v4/cluster" \
        -H "Content-Type: application/json" \
        -H "Authorization: Bearer ${token}" \
        -d "{
            \"apiVersion\": \"cluster.kuboard.cn/v4\",
            \"kind\": \"Cluster\",
            \"metadata\": {\"name\": \"${cluster_name}\"},
            \"spec\": {
                \"description\": \"K3s production cluster (auto-imported)\",
                \"importType\": \"token\",
                \"importSecretInfo\": \"${sa_token}\",
                \"apiServerUrl\": \"https://kubernetes.default.svc\",
                \"apiServerSkipVerifyHostname\": true,
                \"timeZone\": \"Asia/Shanghai\"
            },
            \"status\": {\"status\": \"unknown\"}
        }" 2>/dev/null) || {
        print_warn "集群导入请求失败"
        return 0
    }

    if echo "$import_result" | grep -q '"code":200' 2>/dev/null; then
        print_info "集群 ${cluster_name} 已成功导入 Kuboard"
    else
        print_warn "集群导入返回异常: ${import_result}"
    fi
}

k3s_deploy_app() {
    header "部署应用到 K3s 集群"

    if ! check_cmd kubectl; then
        print_error "kubectl 未找到"
        return 1
    fi
    if [[ ! -d "$K3S_DEPLOY_DIR" ]]; then
        print_error "部署目录不存在: ${K3S_DEPLOY_DIR}"
        return 1
    fi

    print_warn "请确认以下配置已修改："
    print_step "deploy/k3s/secret.yaml    — 数据库密码、JWT Secret"
    print_step "deploy/k3s/ingress.yaml   — 域名配置"
    print_step "deploy/k3s/configmap.yaml — 环境变量"
    echo ""

    if ! confirm "配置已就绪，开始部署？"; then
        print_info "已取消"; return
    fi

    # Nginx 反代预检查
    if ! k3s_preflight_nginx; then
        if ! confirm "Nginx 预检查未通过，是否继续部署？"; then
            print_info "已取消"; return
        fi
    fi

    # 预拉取基础设施镜像
    print_step "预拉取基础设施镜像..."
    registry_prepull_infra || print_warn "部分镜像预拉取失败，将依赖 K3s 在线拉取"

    local files=(namespace.yaml secret.yaml configmap.yaml postgres.yaml redis.yaml deployment.yaml service.yaml ingress.yaml hpa.yaml panel.yaml)
    for f in "${files[@]}"; do
        local filepath="${K3S_DEPLOY_DIR}/${f}"
        if [[ -f "$filepath" ]]; then
            print_step "部署 ${f}..."
            kubectl apply -f "$filepath"
        fi
    done

    print_step "等待 Pod 就绪..."
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/"$APP_NAME" --timeout=120s || true
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/panel --timeout=120s || true

    echo ""
    k3s_status
    print_info "部署完成"

    # 自动导入集群到 Kuboard
    k3s_import_kuboard || true
}

k3s_uninstall() {
    header "卸载 K3s"

    if ! confirm "确认卸载 K3s？所有数据将丢失！"; then
        print_info "已取消"; return
    fi

    if [[ -f /usr/local/bin/k3s-uninstall.sh ]]; then
        print_step "卸载 K3s Server..."
        /usr/local/bin/k3s-uninstall.sh
    elif [[ -f /usr/local/bin/k3s-agent-uninstall.sh ]]; then
        print_step "卸载 K3s Agent..."
        /usr/local/bin/k3s-agent-uninstall.sh
    else
        print_warn "未找到 K3s 卸载脚本"
        return 1
    fi

    print_info "K3s 已卸载"
}

# === k3d 本地开发集群 ===

k3d_setup() {
    header "k3d 本地开发环境初始化"

    # 1. 检测工具
    print_step "检测必要工具..."
    local missing=()
    check_cmd k3d     || missing+=("k3d")
    check_cmd kubectl || missing+=("kubectl")

    if [[ ${#missing[@]} -gt 0 ]]; then
        print_warn "缺少工具: ${missing[*]}"
        if check_cmd brew; then
            if confirm "是否通过 Homebrew 安装？"; then
                for tool in "${missing[@]}"; do
                    print_step "安装 ${tool}..."
                    brew install "$tool"
                done
            else
                print_error "请手动安装: brew install ${missing[*]}"
                return 1
            fi
        else
            print_error "请手动安装: ${missing[*]}"
            return 1
        fi
    fi
    print_info "工具检测通过"

    # 2. 检测 Podman 环境
    print_step "检测 Podman 环境..."
    ensure_podman_env || return 1
    print_info "Podman 环境就绪"

    # 3. 创建集群
    if k3d cluster list 2>/dev/null | grep -q "$K3D_CLUSTER_NAME"; then
        print_warn "集群 ${K3D_CLUSTER_NAME} 已存在"
        if confirm "是否删除并重建？"; then
            k3d cluster delete "$K3D_CLUSTER_NAME"
        else
            print_info "跳过集群创建"
            return 0
        fi
    fi

    print_step "创建 k3d 集群: ${K3D_CLUSTER_NAME}..."
    k3d cluster create --config "$K3D_CONFIG"
    print_info "集群创建成功"

    # 3.5 导入 K3s sandbox 镜像（国内无法直接拉取 Docker Hub）
    print_step "导入 K3s sandbox 镜像..."
    local pause_img="rancher/mirrored-pause:3.6"
    if ! podman image exists "$pause_img" 2>/dev/null; then
        print_step "拉取 ${pause_img}..."
        podman pull "$pause_img" || { print_warn "拉取失败，集群可能无法正常启动 Pod"; }
    fi
    local tmp_pause
    tmp_pause=$(mktemp -d)
    podman save "$pause_img" -o "${tmp_pause}/pause.tar" 2>/dev/null && \
        k3d image import "${tmp_pause}/pause.tar" -c "$K3D_CLUSTER_NAME" && \
        print_info "sandbox 镜像导入完成" || \
        print_warn "sandbox 镜像导入失败"
    rm -rf "$tmp_pause"

    # 同时导入 K3s 系统组件镜像
    print_step "导入 K3s 系统组件镜像..."
    local sys_images=(
        "rancher/mirrored-coredns-coredns:1.12.0"
        "rancher/mirrored-library-traefik:2.11.24"
        "rancher/mirrored-metrics-server:v0.7.2"
        "rancher/local-path-provisioner:v0.0.30"
    )
    local tmp_sys
    tmp_sys=$(mktemp -d)
    for img in "${sys_images[@]}"; do
        if ! podman image exists "$img" 2>/dev/null; then
            print_step "  拉取 ${img}..."
            podman pull "$img" 2>/dev/null || { print_warn "  拉取 ${img} 失败，跳过"; continue; }
        fi
        local tar_name
        tar_name=$(echo "$img" | tr '/:' '_')
        podman save "$img" -o "${tmp_sys}/${tar_name}.tar" 2>/dev/null || continue
    done
    local sys_tars=("${tmp_sys}"/*.tar)
    if [[ -f "${sys_tars[0]}" ]]; then
        k3d image import "${sys_tars[@]}" -c "$K3D_CLUSTER_NAME" 2>/dev/null && \
            print_info "系统组件镜像导入完成" || \
            print_warn "部分系统镜像导入失败"
    fi
    rm -rf "$tmp_sys"

    # 4. 验证
    print_step "验证集群连接..."
    kubectl cluster-info
    echo ""
    print_info "k3d 本地开发环境初始化完成！"
    echo ""
    print_info "后续步骤:"
    print_step "构建镜像:  ./manage.sh k3d build"
    print_step "部署服务:  ./manage.sh k3d deploy"
    print_step "查看状态:  ./manage.sh k3d status"
}

k3d_build() {
    header "构建本地开发镜像"
    ensure_podman_env || return 1

    local version
    version=$(get_version)
    if [[ -z "$version" || "$version" == "unknown" ]]; then
        print_error "VERSION 文件为空，请先设置版本号"
        return 1
    fi

    # 交叉编译：宿主机编译 linux/arm64 二进制 + 前端
    registry_parse_platform "linux/arm64"
    registry_build_newapi || { registry_clean_artifacts; return 1; }
    registry_build_panel  || { registry_clean_artifacts; return 1; }
    registry_build_docs   || { registry_clean_artifacts; return 1; }

    # 用 Dockerfile.registry 打包镜像（纯 COPY 模式）
    print_step "构建 new-api 镜像 (v${version})..."
    podman build -f Dockerfile.registry -t "new-api:${version}" -t "new-api:local" .
    print_info "new-api 镜像构建完成: new-api:${version}"

    print_step "构建 panel 镜像 (v${version})..."
    podman build -f panel/Dockerfile.registry -t "new-api-panel:${version}" -t "new-api-panel:local" ./panel
    print_info "panel 镜像构建完成: new-api-panel:${version}"

    print_step "构建 docs 镜像 (v${version})..."
    podman build -f docs-site/Dockerfile.registry -t "new-api-docs:${version}" -t "new-api-docs:local" ./docs-site
    print_info "docs 镜像构建完成: new-api-docs:${version}"

    # 清理编译产物
    registry_clean_artifacts
}

k3d_deploy() {
    header "部署到 k3d 集群"
    ensure_podman_env || return 1

    local version
    version=$(get_version)
    if [[ -z "$version" || "$version" == "unknown" ]]; then
        print_error "VERSION 文件为空，请先设置版本号"
        return 1
    fi

    # 检查集群是否存在
    if ! k3d cluster list 2>/dev/null | grep -q "$K3D_CLUSTER_NAME"; then
        print_error "集群 ${K3D_CLUSTER_NAME} 不存在，请先执行: ./manage.sh k3d setup"
        return 1
    fi

    # ── 导入基础设施镜像 ──
    # 从 deploy/k3s/ 的 yaml 中自动解析镜像，排除自建镜像（由 kustomize images 替换）
    print_step "解析基础设施镜像..."
    local infra_images=()
    while IFS= read -r img; do
        # 跳过自建镜像（registry.cn-beijing...），这些由 k3d overlay 替换为本地构建
        [[ "$img" == registry.cn-beijing* ]] && continue
        infra_images+=("$img")
    done < <(grep -rh 'image:' "$K3S_DEPLOY_DIR"/*.yaml | sed 's/.*image:\s*//' | sort -u)

    if [[ ${#infra_images[@]} -gt 0 ]]; then
        local tmp_dir
        tmp_dir=$(mktemp -d)

        print_step "拉取并导入基础设施镜像到 k3d..."
        for img in "${infra_images[@]}"; do
            local tar_name
            tar_name=$(echo "$img" | tr '/:' '_')
            if podman image exists "$img" 2>/dev/null; then
                print_info "  ${img} (本地已有)"
            else
                print_step "  拉取 ${img}..."
                podman pull "$img" || { print_warn "  拉取 ${img} 失败，跳过"; continue; }
            fi
            podman save "$img" -o "${tmp_dir}/${tar_name}.tar"
        done

        local tar_files=("${tmp_dir}"/*.tar)
        if [[ -f "${tar_files[0]}" ]]; then
            print_step "导入到 k3d 集群..."
            k3d image import "${tar_files[@]}" -c "$K3D_CLUSTER_NAME"
            print_info "基础设施镜像导入完成"
        fi
        rm -rf "$tmp_dir"
    fi

    # ── 导入本地构建镜像 ──
    local tmp_dir
    tmp_dir=$(mktemp -d)
    trap "rm -rf '$tmp_dir'" RETURN

    print_step "导出 Podman 镜像为 tar..."
    podman save "new-api:local" -o "${tmp_dir}/new-api.tar"
    podman save "new-api-panel:local" -o "${tmp_dir}/panel.tar"
    podman save "new-api-docs:local" -o "${tmp_dir}/docs.tar"

    print_step "导入镜像到 k3d 集群..."
    k3d image import "${tmp_dir}/new-api.tar" "${tmp_dir}/panel.tar" "${tmp_dir}/docs.tar" -c "$K3D_CLUSTER_NAME"
    print_info "镜像导入完成"

    # Podman 镜像带 localhost/ 前缀，k8s 短名解析为 docker.io/library/
    # 需要在 k3d 节点内重 tag 以匹配 kustomize 生成的 Pod spec
    local k3d_node="k3d-${K3D_CLUSTER_NAME}-server-0"
    print_step "修正 containerd 镜像标签..."
    docker exec "$k3d_node" ctr -n k8s.io images tag "localhost/new-api:local" "docker.io/library/new-api:local" 2>/dev/null || true
    docker exec "$k3d_node" ctr -n k8s.io images tag "localhost/new-api-panel:local" "docker.io/library/new-api-panel:local" 2>/dev/null || true
    docker exec "$k3d_node" ctr -n k8s.io images tag "localhost/new-api-docs:local" "docker.io/library/new-api-docs:local" 2>/dev/null || true

    # 使用 kustomize 部署（--load-restrictor 解决跨目录引用）
    print_step "应用 Kustomize overlay..."
    kubectl kustomize "$K3D_DEPLOY_DIR" --load-restrictor=LoadRestrictionsNone | kubectl apply -f -

    # 重启 deployment 以拉取最新镜像
    print_step "重启 deployment..."
    kubectl -n "$K3S_NAMESPACE" rollout restart deployment/"$APP_NAME"
    kubectl -n new-api-tools rollout restart deployment/panel
    kubectl -n new-api-tools rollout restart deployment/docs

    # 等待就绪
    print_step "等待 Pod 就绪..."
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/"$APP_NAME" --timeout=120s || true
    kubectl -n new-api-tools rollout status deployment/panel --timeout=120s || true
    kubectl -n new-api-tools rollout status deployment/docs --timeout=120s || true

    # 等待 Kuboard 就绪并自动导入集群
    kubectl -n kuboard rollout status deployment/kuboard --timeout=120s || true
    k3d_kuboard_import

    echo ""
    k3d_status
    echo ""
    print_info "部署完成: v${version}"
    print_info "访问地址:"
    print_step "new-api:  http://localhost:30000"
    print_step "panel:    http://localhost:30090"
    print_step "docs:     http://localhost:30080"
    print_step "kuboard:  http://localhost:30081"
}

# 自动将当前 k3d 集群导入 Kuboard v4
k3d_kuboard_import() {
    local kuboard_url="http://localhost:30081"
    local kuboard_user="admin"
    local kuboard_pass="Kuboard123"
    local cluster_name="k3d-dev"

    # 等待 Kuboard 就绪
    print_step "等待 Kuboard 就绪..."
    local retries=0
    while ! curl -sf "${kuboard_url}/" >/dev/null 2>&1; do
        retries=$((retries + 1))
        if [[ $retries -ge 30 ]]; then
            print_warn "Kuboard 未就绪，跳过集群导入（可稍后手动访问 ${kuboard_url} 导入）"
            return 0
        fi
        sleep 2
    done

    # 检查是否已导入
    local login_result
    login_result=$(curl -sf -X POST "${kuboard_url}/api/login.kuboard.cn/v4/login" \
        -H 'Content-Type: application/json' \
        -d "{\"username\":\"${kuboard_user}\",\"password\":\"$(echo -n "${kuboard_pass}" | base64)\"}" 2>/dev/null) || {
        print_warn "Kuboard 登录失败，跳过集群导入（默认密码可能已修改）"
        return 0
    }

    local token
    token=$(echo "$login_result" | python3 -c "import sys,json; print(json.load(sys.stdin)['data']['accessToken'])" 2>/dev/null) || {
        print_warn "无法解析 Kuboard Token，跳过集群导入"
        return 0
    }

    # 检查集群是否已存在
    local cluster_list
    cluster_list=$(curl -sf "${kuboard_url}/api/cluster.kuboard.cn/v4/cluster" \
        -H "Authorization: Bearer ${token}" 2>/dev/null)
    if echo "$cluster_list" | grep -q "\"name\":\"${cluster_name}\"" 2>/dev/null; then
        print_info "Kuboard 已导入集群 ${cluster_name}，跳过"
        return 0
    fi

    # 获取 in-cluster ServiceAccount Token
    local sa_token
    sa_token=$(kubectl exec deployment/kuboard -n "$K3S_NAMESPACE" -- \
        cat /var/run/secrets/kubernetes.io/serviceaccount/token 2>/dev/null) || {
        print_warn "无法获取 ServiceAccount Token，跳过集群导入"
        return 0
    }

    # 导入集群
    print_step "导入 k3d 集群到 Kuboard..."
    local import_result
    import_result=$(curl -sf -X POST "${kuboard_url}/api/cluster.kuboard.cn/v4/cluster" \
        -H "Content-Type: application/json" \
        -H "Authorization: Bearer ${token}" \
        -d "{
            \"apiVersion\": \"cluster.kuboard.cn/v4\",
            \"kind\": \"Cluster\",
            \"metadata\": {\"name\": \"${cluster_name}\"},
            \"spec\": {
                \"description\": \"k3d local dev cluster (auto-imported)\",
                \"importType\": \"token\",
                \"importSecretInfo\": \"${sa_token}\",
                \"apiServerUrl\": \"https://kubernetes.default.svc\",
                \"apiServerSkipVerifyHostname\": true,
                \"timeZone\": \"Asia/Shanghai\"
            },
            \"status\": {\"status\": \"unknown\"}
        }" 2>/dev/null) || {
        print_warn "集群导入请求失败"
        return 0
    }

    if echo "$import_result" | grep -q '"code":200' 2>/dev/null; then
        print_info "集群 ${cluster_name} 已成功导入 Kuboard"
    else
        print_warn "集群导入返回异常: ${import_result}"
    fi
}

k3d_status() {
    if ! k3d cluster list 2>/dev/null | grep -q "$K3D_CLUSTER_NAME"; then
        print_error "集群 ${K3D_CLUSTER_NAME} 不存在"
        return 1
    fi

    echo ""
    print_step "集群信息："
    k3d cluster list
    echo ""
    print_step "Pods："
    kubectl -n "$K3S_NAMESPACE" get pods -o wide 2>/dev/null || print_warn "namespace ${K3S_NAMESPACE} 不存在或无 Pod"
    echo ""
    print_step "Services："
    kubectl -n "$K3S_NAMESPACE" get svc 2>/dev/null || true
}

k3d_logs() {
    local target="${1:-$APP_NAME}"
    kubectl -n "$K3S_NAMESPACE" logs -l "app=${target}" --tail=100 --timestamps
}

k3d_logs_follow() {
    local target="${1:-$APP_NAME}"
    kubectl -n "$K3S_NAMESPACE" logs -l "app=${target}" -f --tail=100 --timestamps
}

k3d_destroy() {
    if confirm "确认销毁集群 ${K3D_CLUSTER_NAME}？（数据将丢失）"; then
        k3d cluster delete "$K3D_CLUSTER_NAME"
        print_info "集群已销毁"
    fi
}

k3d_reset() {
    header "重置 k3d 开发环境"

    # 1. 销毁集群
    if k3d cluster list 2>/dev/null | grep -q "$K3D_CLUSTER_NAME"; then
        print_step "销毁集群 ${K3D_CLUSTER_NAME}..."
        k3d cluster delete "$K3D_CLUSTER_NAME"
        print_info "集群已销毁"
    else
        print_info "集群不存在，跳过"
    fi

    # 2. 清理本地构建镜像
    if check_cmd podman; then
        print_step "清理本地构建镜像..."
        for img in new-api new-api-panel new-api-docs; do
            podman rmi -f "${img}:local" 2>/dev/null || true
        done
        # 清理 dangling 镜像
        podman image prune -f 2>/dev/null || true
        print_info "本地镜像已清理"
    fi

    echo ""
    print_info "重置完成！重新初始化："
    print_step "  ./manage.sh k3d setup"
    print_step "  ./manage.sh k3d build"
    print_step "  ./manage.sh k3d deploy"
}
