# K3s 全栈模式优化设计

> 日期: 2026-03-30
> 状态: 待审批
> 背景: Docker Compose 已停用，PG/Redis 回归 K3s 集群，但 Panel 可视化、Kuboard 集群导入、镜像拉取三个方面存在问题

---

## 问题总结

| # | 问题 | 根因 |
|---|------|------|
| 1 | Panel 看不到 PG/Redis | Panel 只查 Deployment，不查 StatefulSet；namespace 硬编码为 `new-api` |
| 2 | Kuboard 进去是空的 | K3s 模式缺少 `k3s_import_kuboard()` 函数，无人自动导入集群 |
| 3 | K3s 镜像拉不到 | registries.yaml 写入后未重启 K3s；prepull 全走 podman 中转而非 crictl |

---

## 设计 1：Panel 增加 StatefulSet + 多 Namespace 支持

### 改动范围

| 文件 | 改动 |
|------|------|
| `panel/internal/k8s/client.go` | `Namespace` 常量 → `Namespaces []string`；K8sAPI 接口新增 `ListStatefulSets`、`GetStatefulSet` |
| `panel/internal/k8s/mock.go` | MockClient 补充对应 mock 方法 |
| `panel/internal/handler/service.go` | `GetServices` 遍历多 namespace，同时查 Deployment + StatefulSet |
| Panel 前端 | 暂不改，后端 API 向后兼容 |

### 详细设计

#### Namespace 配置化

```go
// 默认监控的 namespace 列表
var Namespaces = []string{"new-api", "new-api-tools", "kuboard"}

func init() {
    if env := os.Getenv("PANEL_NAMESPACES"); env != "" {
        Namespaces = strings.Split(env, ",")
    }
}
```

#### K8sAPI 接口扩展

```go
type K8sAPI interface {
    // ... 现有方法 ...
    ListStatefulSets(namespace string) ([]appsv1.StatefulSet, error)
    GetStatefulSet(namespace, name string) (*appsv1.StatefulSet, error)
}
```

#### GetServices 统一返回

```go
// 统一服务视图
type ServiceItem struct {
    Name      string `json:"name"`
    Namespace string `json:"namespace"`
    Kind      string `json:"kind"`       // "Deployment" | "StatefulSet"
    Replicas  int32  `json:"replicas"`
    Ready     int32  `json:"ready"`
    Image     string `json:"image"`
}
```

遍历 `k8s.Namespaces`，对每个 namespace 同时查 Deployment 和 StatefulSet，合并为 `[]ServiceItem` 返回。

#### RBAC

不需要改动。`panel.yaml` 中 ClusterRole 已包含 `statefulsets` 资源权限。

---

## 设计 2：K3s 模式 Kuboard 自动导入集群

### 改动范围

| 文件 | 改动 |
|------|------|
| `scripts/cluster.sh` | 新增 `k3s_import_kuboard()` 函数 |
| `scripts/cluster.sh` | `k3s_deploy()` 末尾调用 `k3s_import_kuboard` |
| `manage.sh` | `k3s` 子命令新增 `kuboard` 选项 |

### 详细设计

#### k3s_import_kuboard() 函数

```bash
k3s_import_kuboard() {
    local kuboard_url="http://localhost:30081"
    local cluster_name="new-api"
    local kubeconfig="/etc/rancher/k3s/k3s.yaml"

    # 1. 等待 Kuboard Pod Ready
    print_step "等待 Kuboard 就绪..."
    kubectl -n kuboard rollout status deployment/kuboard --timeout=120s || {
        print_error "Kuboard 未就绪"
        return 1
    }
    # 额外等待 API 可用
    local retries=0
    while ! curl -sf "${kuboard_url}/kuboard-api/cluster" >/dev/null 2>&1; do
        retries=$((retries + 1))
        if (( retries > 30 )); then
            print_error "Kuboard API 不可达: ${kuboard_url}"
            return 1
        fi
        sleep 2
    done

    # 2. 读取 kubeconfig
    if [[ ! -f "$kubeconfig" ]]; then
        print_error "kubeconfig 不存在: $kubeconfig"
        return 1
    fi
    local kc_content
    kc_content=$(cat "$kubeconfig")

    # 3. 获取节点内网 IP，替换 server URL
    local node_ip
    node_ip=$(kubectl get nodes -o jsonpath='{.items[0].status.addresses[?(@.type=="InternalIP")].address}')
    kc_content=$(echo "$kc_content" | sed "s|server: https://127.0.0.1:6443|server: https://${node_ip}:6443|g")

    # 4. 调 Kuboard API 导入集群
    local import_result
    import_result=$(curl -sf -X POST "${kuboard_url}/kuboard-api/cluster" \
        -H "Content-Type: application/json" \
        -d "{
            \"name\": \"${cluster_name}\",
            \"kubeconfig\": $(echo "$kc_content" | jq -Rs .)
        }" 2>&1)

    if echo "$import_result" | grep -q '"success"'; then
        print_info "集群 ${cluster_name} 已导入 Kuboard"
    else
        print_warn "集群导入返回异常: ${import_result}"
        print_info "可手动访问 ${kuboard_url} 导入"
    fi
}
```

#### manage.sh 集成

`k3s kuboard` 子命令调用 `k3s_import_kuboard`。

#### 与 k3d 版本的差异

| 项目 | k3d 版本 | k3s 版本 |
|------|---------|---------|
| kubeconfig 来源 | `k3d kubeconfig get` | `/etc/rancher/k3s/k3s.yaml` |
| server URL | `host.k3d.internal:6443` | 节点 InternalIP:6443 |
| 触发时机 | `k3d_kuboard()` 手动 | `k3s_deploy()` 自动 + `k3s kuboard` 手动 |

---

## 设计 3：K3s 镜像拉取优化

### 改动范围

| 文件 | 改动 |
|------|------|
| `scripts/cluster.sh` | `k3s_setup_registries()` 末尾重启 K3s + mirror 可达性探测 |
| `scripts/registry.sh` | `registry_prepull_infra()` 优先 crictl pull |

### 详细设计

#### 第一层：registries.yaml 写入后重启 K3s

```bash
k3s_setup_registries() {
    # ... 现有写入逻辑 ...

    # 重启 K3s 使 registries.yaml 生效
    if systemctl is-active k3s &>/dev/null; then
        print_step "重启 K3s 使镜像代理配置生效..."
        systemctl restart k3s
        sleep 5
        # 等待 K3s 恢复就绪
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
```

#### 第二层：mirror 可达性探测

在写入 registries.yaml 前，探测各 mirror 的可达性，按响应速度排序：

```bash
k3s_probe_mirrors() {
    local mirrors=("docker.1ms.run" "docker.xuanyuan.me" "dockerhub.icu")
    local reachable=()
    local unreachable=()

    for m in "${mirrors[@]}"; do
        if curl -sf --max-time 5 "https://${m}/v2/" >/dev/null 2>&1; then
            reachable+=("$m")
        else
            unreachable+=("$m")
            print_warn "镜像代理不可达: ${m}"
        fi
    done

    if [[ ${#reachable[@]} -eq 0 ]]; then
        print_warn "所有镜像代理均不可达，将使用默认列表"
        echo "${mirrors[@]}"
    else
        echo "${reachable[@]} ${unreachable[@]}"
    fi
}
```

registries.yaml 的 endpoint 列表按探测结果排序生成。

#### 第三层：prepull 优先 crictl

```bash
# registry_prepull_infra() 中的拉取逻辑改为：
pull_single_image() {
    local image="$1"
    local full_ref="docker.io/${image}"

    # 优先尝试 crictl pull（走 K3s containerd + registries.yaml）
    if crictl pull "$full_ref" >/dev/null 2>&1; then
        print_info "crictl 拉取成功: ${image}"
        return 0
    fi

    print_warn "crictl 拉取失败，fallback 到 podman..."

    # fallback: podman pull → ctr import
    local mirror="${DOCKER_MIRROR:-docker.1ms.run}"
    local mirror_ref="${mirror}/${image}"

    if ! podman pull "$mirror_ref" >/dev/null 2>&1; then
        print_error "拉取失败: ${image}"
        return 1
    fi

    if ! podman save "$mirror_ref" | "$ctr_bin" -n k8s.io images import --all-platforms - >/dev/null 2>&1; then
        print_error "导入失败: ${image}"
        return 1
    fi

    # 打标签
    "$ctr_bin" -n k8s.io images tag "$mirror_ref" "$full_ref" 2>/dev/null || true
    print_info "podman 导入完成: ${image}"
}
```

#### k3s_install() 中的顺序保证

```
1. k3s_setup_registries()    ← 写入 + 不重启（K3s 还没装）
2. K3s 安装                   ← 安装时自动读取 registries.yaml
3. k3s_setup_registries()    ← 再调一次确保配置未被覆盖 + 重启
```

---

## 不改动的部分

- `deploy/k3s/*.yaml` — 清单文件不需要改动
- `docker-compose.yml` — 已废弃，不动
- `scripts/migrate.sh` — 迁移脚本不受影响
- Panel RBAC — 已有足够权限

---

## 风险与注意事项

1. K3s 重启会导致短暂服务中断（约 5-10s），在 `k3s_setup_registries` 中加了就绪等待
2. Kuboard API 导入接口可能因版本差异有变化，需在实际环境验证
3. `crictl pull` 依赖 registries.yaml 已生效，所以必须确保 K3s 重启完成后再 prepull

