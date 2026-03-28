# k3d 本地开发环境实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 在 macOS (Apple Silicon + Podman) 开发机上配置 k3d，创建本地 K3s 集群，复用现有 `deploy/k3s/` manifests 进行开发调试

**Architecture:** 新增 `deploy/k3d/` 目录存放 k3d 集群配置和 Kustomize overlay。在 `manage.sh` 中新增 `k3d` 子命令组管理集群生命周期。通过 Kustomize overlay 覆盖镜像 tag、资源限制和 Service 类型，不修改生产 manifests。

**Tech Stack:** k3d v5.7+, kubectl, Kustomize (kubectl 内置), Podman 5.7.1, K3s v1.31

**设计文档:** `docs/plans/2026-03-28-k3d-local-dev-design.md`

---

## 阶段一：k3d 集群配置文件

### Task 1: 创建 k3d 集群配置

**Files:**
- Create: `deploy/k3d/k3d-config.yaml`

**Step 1: 创建 k3d 配置文件**

```yaml
# deploy/k3d/k3d-config.yaml
# k3d 本地开发集群配置
# 使用方式: k3d cluster create --config deploy/k3d/k3d-config.yaml
apiVersion: k3d.io/v1alpha5
kind: Simple
metadata:
  name: new-api-dev
servers: 1
agents: 0
image: rancher/k3s:v1.31.4-k3s1
ports:
  # Ingress HTTP/HTTPS
  - port: 8080:80
    nodeFilters: [loadbalancer]
  - port: 8443:443
    nodeFilters: [loadbalancer]
  # NodePort 范围（用于直连服务）
  - port: 30000:30000
    nodeFilters: [loadbalancer]
  - port: 30090:30090
    nodeFilters: [loadbalancer]
options:
  k3s:
    extraArgs:
      # 禁用内置 Traefik，开发环境用 NodePort 直连
      - arg: --disable=traefik
        nodeFilters: [server:*]
  k3d:
    wait: true
    timeout: "120s"
```

**Step 2: 提交**

```bash
git add deploy/k3d/k3d-config.yaml
git commit -m "feat(k3d): add cluster config for local dev"
```

---

### Task 2: 创建 Kustomize overlay

**Files:**
- Create: `deploy/k3d/kustomization.yaml`
- Create: `deploy/k3d/patches/service-nodeport.yaml`
- Create: `deploy/k3d/patches/dev-resources.yaml`

**Step 1: 创建 kustomization.yaml**

```yaml
# deploy/k3d/kustomization.yaml
# Kustomize overlay: 覆盖生产 manifests 用于本地 k3d 开发
# 使用方式: kubectl apply -k deploy/k3d/
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

resources:
  - ../k3s/namespace.yaml
  - ../k3s/configmap.yaml
  - ../k3s/secret.yaml
  - ../k3s/postgres.yaml
  - ../k3s/redis.yaml
  - ../k3s/deployment.yaml
  - ../k3s/service.yaml
  - ../k3s/panel.yaml

# 不引入 ingress.yaml 和 hpa.yaml — 开发环境用 NodePort 直连，不需要 HPA

images:
  # new-api 镜像：生产用 calciumion/new-api:latest，开发用本地构建
  - name: calciumion/new-api
    newName: new-api
    newTag: local
  # panel 镜像
  - name: new-api-panel
    newName: new-api-panel
    newTag: local

patches:
  - path: patches/service-nodeport.yaml
  - path: patches/dev-resources.yaml
```

**Step 2: 创建 Service NodePort patch**

```yaml
# deploy/k3d/patches/service-nodeport.yaml
# 将 ClusterIP 服务改为 NodePort，方便本地直连
apiVersion: v1
kind: Service
metadata:
  name: new-api
  namespace: new-api
spec:
  type: NodePort
  ports:
    - port: 3000
      targetPort: 3000
      nodePort: 30000
---
apiVersion: v1
kind: Service
metadata:
  name: panel
  namespace: new-api
spec:
  type: NodePort
  ports:
    - port: 9090
      targetPort: 9090
      nodePort: 30090
```

**Step 3: 创建开发资源限制 patch**

```yaml
# deploy/k3d/patches/dev-resources.yaml
# 降低资源限制适配开发机（Podman machine 6-8GB）
apiVersion: apps/v1
kind: Deployment
metadata:
  name: new-api
  namespace: new-api
spec:
  replicas: 1
  template:
    spec:
      containers:
        - name: new-api
          resources:
            requests:
              cpu: 100m
              memory: 256Mi
            limits:
              cpu: 500m
              memory: 512Mi
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: panel
  namespace: new-api
spec:
  replicas: 1
  template:
    spec:
      containers:
        - name: panel
          resources:
            requests:
              cpu: 50m
              memory: 128Mi
            limits:
              cpu: 200m
              memory: 256Mi
---
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: postgres
  namespace: new-api
spec:
  template:
    spec:
      containers:
        - name: postgres
          resources:
            requests:
              cpu: 100m
              memory: 256Mi
            limits:
              cpu: 500m
              memory: 512Mi
---
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: redis
  namespace: new-api
spec:
  template:
    spec:
      containers:
        - name: redis
          resources:
            requests:
              cpu: 50m
              memory: 64Mi
            limits:
              cpu: 200m
              memory: 128Mi
```

**Step 4: 验证 Kustomize 输出**

Run: `kubectl kustomize deploy/k3d/`
Expected: 合并后的 YAML 输出，镜像为 `new-api:local` 和 `new-api-panel:local`，Service 类型为 NodePort

**Step 5: 提交**

```bash
git add deploy/k3d/
git commit -m "feat(k3d): add Kustomize overlay for local dev"
```

---

## 阶段二：manage.sh k3d 子命令

### Task 3: 添加 k3d 配置常量和 Podman 检测函数

**Files:**
- Modify: `manage.sh:12-28` (配置常量区)
- Modify: `manage.sh:75-105` (check_dependencies 区)

**Step 1: 在配置常量区添加 k3d 相关常量**

在 `manage.sh` 第 22 行 `K3S_NAMESPACE="new-api"` 之后添加：

```bash
K3D_CONFIG="./deploy/k3d/k3d-config.yaml"
K3D_CLUSTER_NAME="new-api-dev"
K3D_DEPLOY_DIR="./deploy/k3d"
```

**Step 2: 添加 Podman 环境检测函数**

在 `check_cmd()` 函数之后（约第 77 行后）添加：

```bash
# 检测并配置 Podman 环境（k3d 需要 Docker socket）
ensure_podman_env() {
    # 检查 podman machine 是否运行
    if check_cmd podman; then
        if ! podman machine inspect 2>/dev/null | grep -q '"State": "running"'; then
            print_error "Podman machine 未运行，请先执行: podman machine start"
            return 1
        fi
    fi

    # 设置 DOCKER_HOST（如果未设置且 podman 可用）
    if [[ -z "${DOCKER_HOST:-}" ]] && check_cmd podman; then
        local socket
        socket=$(podman machine inspect --format '{{.ConnectionInfo.PodmanSocket.Path}}' 2>/dev/null || true)
        if [[ -n "$socket" ]]; then
            export DOCKER_HOST="unix://${socket}"
        fi
    fi

    # 检查内存（建议 >= 6GB）
    if check_cmd podman; then
        local mem_bytes
        mem_bytes=$(podman machine inspect --format '{{.Resources.Memory}}' 2>/dev/null || echo "0")
        local mem_gb=$(( mem_bytes / 1073741824 ))
        if [[ "$mem_gb" -lt 6 ]]; then
            print_warn "Podman machine 内存为 ${mem_gb}GB，建议 >= 6GB"
            print_warn "调整方法: podman machine stop && podman machine set --memory 8192 && podman machine start"
        fi
    fi
    return 0
}
```

**Step 3: 在 check_dependencies 中添加 k3d 模式检测**

在 `check_dependencies()` 函数的 `k3s` 检测块之后添加：

```bash
    if [[ "$CURRENT_MODE" == "k3d" ]]; then
        check_cmd k3d     || { print_warn "k3d 未安装，请执行: brew install k3d"; ((warnings++)); }
        check_cmd kubectl || { print_warn "kubectl 未安装，请执行: brew install kubectl"; ((warnings++)); }
    fi
```

**Step 4: 提交**

```bash
git add manage.sh
git commit -m "feat(manage): add k3d config constants and Podman detection"
```

---

### Task 4: 添加 k3d 集群生命周期函数

**Files:**
- Modify: `manage.sh` (在 `k3s_publish()` 函数之后、`do_start()` 之前添加)

**Step 1: 添加 k3d 集群管理函数**

在 `manage.sh` 约第 459 行（`k3s_publish()` 结束后）添加：

```bash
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

    print_step "构建 new-api 镜像..."
    podman build -t "new-api:local" -t "new-api:${version}" .
    print_info "new-api 镜像构建完成"

    print_step "构建 panel 镜像..."
    podman build -t "new-api-panel:local" -t "new-api-panel:${version}" ./panel
    print_info "panel 镜像构建完成"
}

k3d_deploy() {
    header "部署到 k3d 集群"
    ensure_podman_env || return 1

    # 检查集群是否存在
    if ! k3d cluster list 2>/dev/null | grep -q "$K3D_CLUSTER_NAME"; then
        print_error "集群 ${K3D_CLUSTER_NAME} 不存在，请先执行: ./manage.sh k3d setup"
        return 1
    fi

    # 导入镜像
    print_step "导入镜像到 k3d 集群..."
    k3d image import new-api:local new-api-panel:local -c "$K3D_CLUSTER_NAME"
    print_info "镜像导入完成"

    # 部署
    print_step "应用 Kustomize overlay..."
    kubectl apply -k "$K3D_DEPLOY_DIR"
    print_info "部署已提交"

    # 等待就绪
    print_step "等待 Pod 就绪..."
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/"$APP_NAME" --timeout=120s || true
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/panel --timeout=120s || true

    echo ""
    k3d_status
    echo ""
    print_info "访问地址:"
    print_step "new-api: http://localhost:30000"
    print_step "panel:   http://localhost:30090"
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

k3d_stop() {
    print_step "暂停 k3d 集群..."
    k3d cluster stop "$K3D_CLUSTER_NAME"
    print_info "集群已暂停（数据保留）"
}

k3d_start() {
    print_step "恢复 k3d 集群..."
    ensure_podman_env || return 1
    k3d cluster start "$K3D_CLUSTER_NAME"
    print_info "集群已恢复"
}

k3d_destroy() {
    if confirm "确认销毁集群 ${K3D_CLUSTER_NAME}？（数据将丢失）"; then
        k3d cluster delete "$K3D_CLUSTER_NAME"
        print_info "集群已销毁"
    fi
}
```

**Step 2: 提交**

```bash
git add manage.sh
git commit -m "feat(manage): add k3d cluster lifecycle functions"
```

---

### Task 5: 集成 k3d 到 manage.sh 命令路由和菜单

**Files:**
- Modify: `manage.sh` (detect_mode, mode_label, switch_mode, parse_args, 菜单)

**Step 1: 更新 detect_mode() 添加 k3d 检测**

在 `detect_mode()` 函数中，`k3s` 检测块之前添加 k3d 检测：

```bash
    # 自动检测：k3d
    if check_cmd k3d && k3d cluster list 2>/dev/null | grep -q "$K3D_CLUSTER_NAME"; then
        CURRENT_MODE="k3d"
        return
    fi
```

**Step 2: 更新 mode_label()**

添加 k3d 分支：

```bash
        k3d)    echo "k3d 本地开发模式" ;;
```

**Step 3: 更新 switch_mode() 菜单**

添加 k3d 选项（在 K3s 和 Swarm 之间）：

```bash
    echo "  4) k3d 本地开发模式"
    echo "  5) Docker Swarm 模式"
```

对应 case 分支：

```bash
        4) CURRENT_MODE="k3d" ;;
        5) CURRENT_MODE="swarm" ;;
```

**Step 4: 更新 parse_args() 命令路由**

在 `--mode=*` 的正则中添加 k3d：

```bash
                if [[ ! "$CURRENT_MODE" =~ ^(dev|docker|k3s|k3d|swarm)$ ]]; then
```

添加 k3d 子命令解析。在 `parse_args()` 函数中，命令匹配行添加 `k3d`：

```bash
            start|stop|restart|status|logs|build|backup|export|health|publish|upgrade|rollback|scale|k3d)
```

在 `case "$cmd"` 的执行分支中添加：

```bash
        k3d)
            local subcmd="${extra_args[0]:-}"
            case "$subcmd" in
                setup)   k3d_setup ;;
                build)   k3d_build ;;
                deploy)  k3d_deploy ;;
                status)  k3d_status ;;
                logs)    k3d_logs "${extra_args[1]:-}" ;;
                stop)    k3d_stop ;;
                start)   k3d_start ;;
                destroy) k3d_destroy ;;
                *)
                    print_error "无效 k3d 子命令: $subcmd"
                    echo "可用命令: setup, build, deploy, status, logs, stop, start, destroy"
                    exit 1
                    ;;
            esac
            ;;
```

**Step 5: 更新交互菜单 — 在服务管理菜单中添加 k3d 入口**

在 `menu_service()` 中，当模式为 k3d 时显示对应菜单项。或者更简单地，在主菜单中添加 k3d 专用入口：

在 `show_main_menu()` 中添加：

```bash
        echo "  6) k3d 开发集群"
```

对应 case：

```bash
            6) menu_k3d ;;
```

添加 k3d 菜单函数：

```bash
menu_k3d() {
    while true; do
        header "k3d 本地开发集群"
        echo "  1) 初始化集群 (setup)"
        echo "  2) 构建镜像 (build)"
        echo "  3) 部署到集群 (deploy)"
        echo "  4) 查看状态 (status)"
        echo "  5) 查看日志 (logs)"
        echo "  6) 暂停集群 (stop)"
        echo "  7) 恢复集群 (start)"
        echo "  8) 销毁集群 (destroy)"
        echo ""
        echo "  q) 返回"
        echo ""
        echo -en "${CYAN}请选择: ${NC}"
        read -r choice
        case "$choice" in
            1) k3d_setup; pause ;;
            2) k3d_build; pause ;;
            3) k3d_deploy; pause ;;
            4) k3d_status; pause ;;
            5) k3d_logs; pause ;;
            6) k3d_stop; pause ;;
            7) k3d_start; pause ;;
            8) k3d_destroy; pause ;;
            q|Q) return ;;
            *) print_warn "无效选择" ;;
        esac
    done
}
```

**Step 6: 提交**

```bash
git add manage.sh
git commit -m "feat(manage): integrate k3d into command routing and menus"
```

---

## 阶段三：验证

### Task 6: 端到端验证

**Step 1: 验证 Kustomize 输出正确**

```bash
kubectl kustomize deploy/k3d/
```

Expected: 合并后的 YAML，镜像为 `new-api:local`/`new-api-panel:local`，Service 类型为 NodePort，无 HPA 和 Ingress

**Step 2: 验证 manage.sh k3d 命令帮助**

```bash
./manage.sh k3d
```

Expected: 显示可用子命令列表

**Step 3: 验证 k3d setup（需要 k3d 已安装）**

```bash
./manage.sh k3d setup
```

Expected: 检测环境 → 创建集群 → 显示集群信息

**Step 4: 验证完整流程**

```bash
./manage.sh k3d build
./manage.sh k3d deploy
./manage.sh k3d status
```

Expected: 镜像构建 → 导入集群 → 部署 manifests → Pod 就绪 → 可通过 localhost:30000 和 localhost:30090 访问

**Step 5: 验证集群生命周期**

```bash
./manage.sh k3d stop
./manage.sh k3d start
./manage.sh k3d destroy
```

Expected: 暂停/恢复/销毁集群正常工作

---

## 任务总览

| 阶段 | Task | 内容 | 预估 |
|------|------|------|------|
| 一 | 1 | k3d 集群配置文件 | 5min |
| 一 | 2 | Kustomize overlay + patches | 15min |
| 二 | 3 | manage.sh 常量 + Podman 检测 | 10min |
| 二 | 4 | k3d 集群生命周期函数 | 20min |
| 二 | 5 | 命令路由和菜单集成 | 15min |
| 三 | 6 | 端到端验证 | 15min |

**总计：6 个 Task，3 个阶段**
