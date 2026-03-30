# K3s 全栈模式优化 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 修复 K3s 全栈模式下 Panel 看不到 PG/Redis、Kuboard 空白、镜像拉取困难三个问题

**Architecture:** Panel 后端扩展 StatefulSet + 多 Namespace 查询；cluster.sh 新增 k3s_import_kuboard()；registries.yaml 写入后增强就绪等待 + prepull 优先走 crictl

**Tech Stack:** Go (Panel)、Bash (scripts)、K8s client-go、K3s containerd、crictl

**设计文档:** `docs/plans/2026-03-30-k3s-fullstack-optimization-design.md`

---

## Task 1: Panel K8sAPI 接口扩展 — Namespace 配置化 + StatefulSet 方法

**Files:**
- Modify: `panel/internal/k8s/client.go:25` (Namespace 常量)
- Modify: `panel/internal/k8s/client.go:38-51` (K8sAPI 接口)

**Step 1: 修改 Namespace 为 Namespaces**

将 `client.go:25` 的:
```go
const Namespace = "new-api"
```

替换为:
```go
import "strings"

// DefaultNamespace 保持向后兼容
const DefaultNamespace = "new-api"

// Namespaces 是 Panel 监控的 namespace 列表，可通过 PANEL_NAMESPACES 环境变量覆盖
var Namespaces = []string{"new-api", "new-api-tools", "kuboard"}

func init() {
	if env := os.Getenv("PANEL_NAMESPACES"); env != "" {
		Namespaces = strings.Split(env, ",")
	}
}
```

注意：`os` 和 `strings` 需要加入 import 块。

**Step 2: K8sAPI 接口新增 StatefulSet 方法**

在 `K8sAPI` interface 中 `ExecInPod` 之前追加:
```go
ListStatefulSets(namespace string) ([]appsv1.StatefulSet, error)
GetStatefulSet(namespace, name string) (*appsv1.StatefulSet, error)
ScaleStatefulSet(namespace, name string, replicas int32) error
```

**Step 3: RealClient 实现 StatefulSet 方法**

在 `client.go` 的 `ListServices` 方法之后追加:
```go
func (r *RealClient) ListStatefulSets(namespace string) ([]appsv1.StatefulSet, error) {
	list, err := r.cs.AppsV1().StatefulSets(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return list.Items, nil
}

func (r *RealClient) GetStatefulSet(namespace, name string) (*appsv1.StatefulSet, error) {
	return r.cs.AppsV1().StatefulSets(namespace).Get(context.TODO(), name, metav1.GetOptions{})
}

func (r *RealClient) ScaleStatefulSet(namespace, name string, replicas int32) error {
	patch := fmt.Sprintf(`{"spec":{"replicas":%d}}`, replicas)
	_, err := r.cs.AppsV1().StatefulSets(namespace).Patch(
		context.TODO(), name, types.MergePatchType, []byte(patch), metav1.PatchOptions{},
	)
	return err
}
```

**Step 4: 编译验证**

Run: `cd panel && go build ./...`
Expected: 编译失败 — MockClient 未实现新接口方法

**Step 5: Commit**

```bash
git add panel/internal/k8s/client.go
git commit -m "feat(panel): K8sAPI 接口扩展 StatefulSet + 多 Namespace 支持"
```

---

## Task 2: MockClient 补充 StatefulSet 方法

**Files:**
- Modify: `panel/internal/k8s/mock.go`

**Step 1: MockClient 新增字段和方法**

在 `MockClient` struct 的 `ExecInPodFunc` 之前追加字段:
```go
ListStatefulSetsFunc  func(namespace string) ([]appsv1.StatefulSet, error)
GetStatefulSetFunc    func(namespace, name string) (*appsv1.StatefulSet, error)
ScaleStatefulSetFunc  func(namespace, name string, replicas int32) error
```

追加方法实现:
```go
func (m *MockClient) ListStatefulSets(namespace string) ([]appsv1.StatefulSet, error) {
	if m.ListStatefulSetsFunc != nil {
		return m.ListStatefulSetsFunc(namespace)
	}
	return nil, nil
}

func (m *MockClient) GetStatefulSet(namespace, name string) (*appsv1.StatefulSet, error) {
	if m.GetStatefulSetFunc != nil {
		return m.GetStatefulSetFunc(namespace, name)
	}
	return nil, nil
}

func (m *MockClient) ScaleStatefulSet(namespace, name string, replicas int32) error {
	if m.ScaleStatefulSetFunc != nil {
		return m.ScaleStatefulSetFunc(namespace, name, replicas)
	}
	return nil
}
```

**Step 2: 编译验证**

Run: `cd panel && go build ./...`
Expected: PASS — MockClient 现在满足 K8sAPI 接口

**Step 3: Commit**

```bash
git add panel/internal/k8s/mock.go
git commit -m "feat(panel): MockClient 补充 StatefulSet 方法"
```

---

## Task 3: 测试 StatefulSet 方法

**Files:**
- Modify: `panel/internal/k8s/k8s_test.go`

**Step 1: 新增 StatefulSet 测试**

在 `TestNamespaceConstant` 之前追加:
```go
func TestListStatefulSets(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	mock.ListStatefulSetsFunc = func(ns string) ([]appsv1.StatefulSet, error) {
		return []appsv1.StatefulSet{
			{ObjectMeta: metav1.ObjectMeta{Name: "postgres", Namespace: ns}},
			{ObjectMeta: metav1.ObjectMeta{Name: "redis", Namespace: ns}},
		}, nil
	}

	sts, err := Client().ListStatefulSets("new-api")
	if err != nil {
		t.Fatalf("ListStatefulSets: %v", err)
	}
	if len(sts) != 2 {
		t.Fatalf("expected 2 statefulsets, got %d", len(sts))
	}
	if sts[0].Name != "postgres" {
		t.Errorf("expected postgres, got %s", sts[0].Name)
	}
}

func TestGetStatefulSet(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	mock.GetStatefulSetFunc = func(ns, name string) (*appsv1.StatefulSet, error) {
		return &appsv1.StatefulSet{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns},
		}, nil
	}

	sts, err := Client().GetStatefulSet("new-api", "postgres")
	if err != nil {
		t.Fatalf("GetStatefulSet: %v", err)
	}
	if sts.Name != "postgres" {
		t.Errorf("expected postgres, got %s", sts.Name)
	}
}

func TestScaleStatefulSet(t *testing.T) {
	defer ResetClient()
	mock := setupMock()

	var scaledTo int32
	mock.ScaleStatefulSetFunc = func(ns, name string, replicas int32) error {
		scaledTo = replicas
		return nil
	}

	if err := Client().ScaleStatefulSet("new-api", "postgres", 2); err != nil {
		t.Fatalf("ScaleStatefulSet: %v", err)
	}
	if scaledTo != 2 {
		t.Errorf("expected 2, got %d", scaledTo)
	}
}
```

**Step 2: 更新 TestNamespaceConstant**

将 `TestNamespaceConstant` 改为测试 `Namespaces`:
```go
func TestNamespaces(t *testing.T) {
	if len(Namespaces) != 3 {
		t.Errorf("expected 3 namespaces, got %d", len(Namespaces))
	}
	if Namespaces[0] != "new-api" {
		t.Errorf("expected first namespace new-api, got %s", Namespaces[0])
	}
}
```

**Step 3: 运行测试**

Run: `cd panel && go test ./internal/k8s/ -v`
Expected: ALL PASS

**Step 4: Commit**

```bash
git add panel/internal/k8s/k8s_test.go
git commit -m "test(panel): StatefulSet + Namespaces 单元测试"
```

---

## Task 4: handler/service.go 改造 — 多 Namespace + StatefulSet 统一视图

**Files:**
- Modify: `panel/internal/handler/service.go`

**Step 1: 定义 ServiceItem 统一结构**

在 `service.go` 文件顶部 import 之后追加:
```go
// ServiceItem 统一服务视图，兼容 Deployment 和 StatefulSet
type ServiceItem struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"` // "Deployment" | "StatefulSet"
	Replicas  int32  `json:"replicas"`
	Ready     int32  `json:"ready"`
	Image     string `json:"image"`
}
```

**Step 2: 重写 GetServices**

替换现有 `GetServices` 函数:
```go
// GetServices 获取所有 Namespace 下的 Deployment + StatefulSet
func GetServices(c *gin.Context) {
	var items []ServiceItem
	client := k8s.Client()

	for _, ns := range k8s.Namespaces {
		// Deployments
		deps, err := client.ListDeployments(ns)
		if err != nil {
			continue
		}
		for _, d := range deps {
			var ready int32
			if d.Status.ReadyReplicas > 0 {
				ready = d.Status.ReadyReplicas
			}
			image := ""
			if len(d.Spec.Template.Spec.Containers) > 0 {
				image = d.Spec.Template.Spec.Containers[0].Image
			}
			items = append(items, ServiceItem{
				Name:      d.Name,
				Namespace: d.Namespace,
				Kind:      "Deployment",
				Replicas:  *d.Spec.Replicas,
				Ready:     ready,
				Image:     image,
			})
		}

		// StatefulSets
		stss, err := client.ListStatefulSets(ns)
		if err != nil {
			continue
		}
		for _, s := range stss {
			var ready int32
			if s.Status.ReadyReplicas > 0 {
				ready = s.Status.ReadyReplicas
			}
			image := ""
			if len(s.Spec.Template.Spec.Containers) > 0 {
				image = s.Spec.Template.Spec.Containers[0].Image
			}
			items = append(items, ServiceItem{
				Name:      s.Name,
				Namespace: s.Namespace,
				Kind:      "StatefulSet",
				Replicas:  *s.Spec.Replicas,
				Ready:     ready,
				Image:     image,
			})
		}
	}

	c.JSON(http.StatusOK, gin.H{"data": items})
}
```

**Step 3: 更新 GetServiceTasks 支持 StatefulSet**

替换现有 `GetServiceTasks`:
```go
// GetServiceTasks 获取 Deployment 或 StatefulSet 下的 Pod 列表
func GetServiceTasks(c *gin.Context) {
	name := c.Param("name")
	ns := c.DefaultQuery("namespace", k8s.DefaultNamespace)
	kind := c.DefaultQuery("kind", "Deployment")
	client := k8s.Client()

	var lbls map[string]string
	switch kind {
	case "StatefulSet":
		sts, err := client.GetStatefulSet(ns, name)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		lbls = sts.Spec.Selector.MatchLabels
	default:
		deploy, err := client.GetDeployment(ns, name)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		lbls = deploy.Spec.Selector.MatchLabels
	}

	pods, err := client.ListPods(ns, lbls)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": pods})
}
```

**Step 4: 更新 ScaleService 支持 StatefulSet**

替换现有 `ScaleService`:
```go
// ScaleService 调整 Deployment 或 StatefulSet 副本数
func ScaleService(c *gin.Context) {
	name := c.Param("name")
	ns := c.DefaultQuery("namespace", k8s.DefaultNamespace)
	kind := c.DefaultQuery("kind", "Deployment")
	var req struct {
		Replicas int32 `json:"replicas" form:"replicas"`
	}
	if err := c.ShouldBind(&req); err != nil || req.Replicas < 0 || req.Replicas > 10 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid replicas (0-10)"})
		return
	}

	var err error
	switch kind {
	case "StatefulSet":
		err = k8s.Client().ScaleStatefulSet(ns, name, req.Replicas)
	default:
		err = k8s.Client().ScaleDeployment(ns, name, req.Replicas)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "scaled", "replicas": req.Replicas})
}
```

**Step 5: 编译验证**

Run: `cd panel && go build ./...`
Expected: PASS

**Step 6: Commit**

```bash
git add panel/internal/handler/service.go
git commit -m "feat(panel): GetServices 支持多 Namespace + StatefulSet 统一视图"
```

---

## Task 5: K3s 模式 Kuboard 自动导入集群

**Files:**
- Modify: `scripts/cluster.sh` (新增 `k3s_import_kuboard` 函数，修改 `k3s_deploy` 末尾)
- Modify: `manage.sh` (k3s 子命令新增 kuboard)

**Step 1: 在 cluster.sh 的 `k3s_deploy()` 函数之前新增 `k3s_import_kuboard()`**

在 `k3s_traefik()` 函数之后、`k3s_deploy()` 函数之前插入:
```bash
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

    # 4. 获取 in-cluster ServiceAccount Token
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
        print_info "可手动访问 ${kuboard_url} 导入"
    fi
}
```

**Step 2: 在 `k3s_deploy()` 末尾追加自动导入调用**

在 `k3s_deploy()` 函数的最后一行（`print_info "K3s 部署完成"` 之后）追加:
```bash
    # 自动导入集群到 Kuboard
    k3s_import_kuboard || true
```

**Step 3: manage.sh 新增 k3s kuboard 子命令**

在 `manage.sh` 的 `k3s)` case 分支中，`status)` 之后追加:
```bash
                kuboard) k3s_import_kuboard ;;
```

并在 help 文本中追加:
```bash
                    echo "  kuboard  导入集群到 Kuboard"
```

**Step 4: 验证语法**

Run: `bash -n scripts/cluster.sh && bash -n manage.sh && echo OK`
Expected: OK

**Step 5: Commit**

```bash
git add scripts/cluster.sh manage.sh
git commit -m "feat(cluster): K3s 模式 Kuboard 自动导入集群"
```

---

## Task 6: K3s 镜像拉取优化 — registries.yaml 就绪等待 + mirror 探测

**Files:**
- Modify: `scripts/cluster.sh` (`k3s_setup_registries` 函数)

**Step 1: 新增 `k3s_probe_mirrors()` 函数**

在 `k3s_setup_registries()` 之前插入:
```bash
k3s_probe_mirrors() {
    local mirrors=("docker.1ms.run" "docker.xuanyuan.me" "dockerhub.icu")
    local reachable=()
    local unreachable=()

    for m in "${mirrors[@]}"; do
        if curl -sf --max-time 5 "https://${m}/v2/" >/dev/null 2>&1; then
            reachable+=("$m")
            print_info "镜像代理可达: ${m}"
        else
            unreachable+=("$m")
            print_warn "镜像代理不可达: ${m}"
        fi
    done

    # 可达的排前面，不可达的排后面
    PROBED_MIRRORS=("${reachable[@]}" "${unreachable[@]}")
    if [[ ${#reachable[@]} -eq 0 ]]; then
        print_warn "所有镜像代理均不可达，将使用默认列表"
        PROBED_MIRRORS=("${mirrors[@]}")
    fi
}
```

**Step 2: 重写 `k3s_setup_registries()` 函数**

替换现有函数:
```bash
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
        print_step "重启 K3s 使镜像代理生效..."
        systemctl restart k3s
        local retries=30
        while (( retries > 0 )); do
            if kubectl get nodes &>/dev/null 2>&1; then
                break
            fi
            sleep 2
            (( retries-- ))
        done
        if (( retries == 0 )); then
            print_error "K3s 重启后未恢复就绪"
            return 1
        fi
        print_info "K3s 已重启，镜像代理配置已生效"
    fi
}
```

**Step 3: 验证语法**

Run: `bash -n scripts/cluster.sh && echo OK`
Expected: OK

**Step 4: Commit**

```bash
git add scripts/cluster.sh
git commit -m "feat(cluster): registries.yaml mirror 可达性探测 + 重启就绪等待"
```

---

## Task 7: prepull 优先 crictl，fallback podman

**Files:**
- Modify: `scripts/registry.sh` (`registry_prepull_infra` 函数)

**Step 1: 重写 `registry_prepull_infra()` 的拉取逻辑**

替换现有函数中 `for image in "${images[@]}"; do` 循环体:
```bash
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

        # 优先尝试 crictl pull（走 K3s containerd + registries.yaml）
        if command -v crictl &>/dev/null && crictl pull "$full_ref" >/dev/null 2>&1; then
            print_info "crictl 拉取成功: ${image}"
            imported=$((imported + 1))
            continue
        fi

        # fallback: podman pull → ctr import
        print_warn "crictl 拉取失败，fallback 到 podman..."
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
        # library 镜像额外打 docker.io/<image> 标签
        if [[ "$image" != */* ]]; then
            "$ctr_bin" -n k8s.io images tag "$mirror_ref" "docker.io/${image}" 2>/dev/null || true
        fi

        print_info "完成: ${image}"
        imported=$((imported + 1))
    done
```

注意：已存在检查从 `mirror_ref` 改为 `full_ref`（docker.io 格式），因为 crictl pull 成功后镜像以 docker.io 格式存储。

**Step 2: 移除 podman 强制依赖检查**

将函数开头的 podman 检查改为可选:
```bash
    # 检查工具
    local has_podman=false
    if check_cmd podman; then
        has_podman=true
    fi
    if [[ ! -x "$ctr_bin" ]]; then
        print_error "ctr 未找到: $ctr_bin"
        return 1
    fi
```

在 fallback 分支中加判断:
```bash
        if [[ "$has_podman" != "true" ]]; then
            print_error "crictl 和 podman 均不可用，跳过: ${image}"
            failed=$((failed + 1))
            continue
        fi
```

**Step 3: 验证语法**

Run: `bash -n scripts/registry.sh && echo OK`
Expected: OK

**Step 4: Commit**

```bash
git add scripts/registry.sh
git commit -m "feat(registry): prepull 优先 crictl pull，fallback podman 导入"
```

---

## Task 8: 最终验证 + 汇总提交

**Step 1: Panel 编译验证**

Run: `cd panel && go build ./... && go test ./... -v`
Expected: ALL PASS

**Step 2: 脚本语法验证**

Run: `bash -n manage.sh && bash -n scripts/cluster.sh && bash -n scripts/registry.sh && echo ALL OK`
Expected: ALL OK

**Step 3: 检查所有改动**

Run: `git diff --stat HEAD~7`
Expected: 显示以下文件改动:
- `panel/internal/k8s/client.go`
- `panel/internal/k8s/mock.go`
- `panel/internal/k8s/k8s_test.go`
- `panel/internal/handler/service.go`
- `scripts/cluster.sh`
- `scripts/registry.sh`
- `manage.sh`

**Step 4: 生产环境验证清单（手动）**

在 Linux 生产测试机上依次验证：

1. Panel 服务列表页能看到 PG（StatefulSet）和 Redis（StatefulSet）
2. Panel 能看到 `new-api-tools` 和 `kuboard` namespace 下的服务
3. `./manage.sh k3s kuboard` 能自动导入集群到 Kuboard
4. Kuboard 进入后能看到集群节点和所有 namespace
5. `./manage.sh registry prepull` 优先走 crictl pull，不再全部依赖 podman
6. K3s registries.yaml 修改后自动重启并等待就绪

---

## 任务总览

| Task | 描述 | 改动文件 |
|------|------|---------|
| 1 | K8sAPI 接口扩展 | `panel/internal/k8s/client.go` |
| 2 | MockClient 补充 | `panel/internal/k8s/mock.go` |
| 3 | StatefulSet 测试 | `panel/internal/k8s/k8s_test.go` |
| 4 | handler 多 NS + StatefulSet | `panel/internal/handler/service.go` |
| 5 | Kuboard 自动导入 | `scripts/cluster.sh`, `manage.sh` |
| 6 | registries.yaml 就绪等待 + mirror 探测 | `scripts/cluster.sh` |
| 7 | prepull 优先 crictl | `scripts/registry.sh` |
| 8 | 最终验证 | 全部文件 |