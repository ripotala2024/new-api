# 统一镜像构建推送与升级管理 — 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 在 manage.sh 中新增 `registry` 子命令实现三个镜像的统一构建推送，并扩展面板升级管理页面支持多镜像 Tab 切换和 Registry V2 版本列表。

**Architecture:** manage.sh 新增 registry 函数族处理构建推送；面板后端新增 `internal/registry` 包对接 Registry V2 API 获取 tag 列表，复用现有 `internal/k8s` 包执行滚动升级；前端改造现有 Upgrade.tsx 为多 Tab 模式。

**Tech Stack:** Bash/Podman（脚本）、Go/Gin/client-go（后端）、React/Semi Design（前端）、Docker Registry V2 HTTP API

---

## Task 1: manage.sh — 新增 registry 环境变量和辅助函数

**Files:**
- Modify: `manage.sh:34-36`（配置常量区域）

**Step 1: 在配置常量区域新增 registry 变量读取**

在 `manage.sh` 的 `COS_IMAGES` 之后（约第 36 行后）追加：

```bash
# --- Registry 镜像仓库 ---
REGISTRY_URL="${REGISTRY_URL:-}"
REGISTRY_USERNAME="${REGISTRY_USERNAME:-}"
REGISTRY_PASSWORD="${REGISTRY_PASSWORD:-}"
REGISTRY_NAMESPACE="${REGISTRY_NAMESPACE:-}"
REGISTRY_IMAGES=("new-api" "new-api-panel" "new-api-docs")
REGISTRY_DOCKERFILES=("Dockerfile" "panel/Dockerfile" "docs-site/Dockerfile")
REGISTRY_CONTEXTS=("." "./panel" "./docs-site")
```

**Step 2: 新增 registry 辅助函数**

在 `cos_set_latest` 函数之后追加：

```bash
# === Registry 镜像仓库 ===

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
    echo "${version}-$(date +'%Y%m%d')"
}

registry_full_image() {
    local name="$1" tag="$2"
    echo "${REGISTRY_URL}/${REGISTRY_NAMESPACE}/${name}:${tag}"
}
```

**Step 3: 验证语法**

Run: `bash -n manage.sh`
Expected: 无输出（语法正确）

**Step 4: Commit**

```bash
git add manage.sh
git commit -m "feat(registry): add registry env vars and helper functions"
```

---

## Task 2: manage.sh — 实现 registry publish 命令

**Files:**
- Modify: `manage.sh`（在 registry 辅助函数之后追加）

**Step 1: 实现单平台构建推送函数**

```bash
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
```

**Step 2: 实现多平台构建推送函数**

```bash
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
```

**Step 3: 实现 registry_publish 主函数**

```bash
registry_publish() {
    header "Registry 镜像构建与推送"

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
    tag=$(registry_gen_tag)
    local is_multi=false
    [[ "$platform" == *","* ]] && is_multi=true

    print_info "版本标签: ${tag}"
    print_info "目标平台: ${platform}"
    print_info "仓库地址: ${REGISTRY_URL}/${REGISTRY_NAMESPACE}"
    echo ""

    local i
    for i in "${!REGISTRY_IMAGES[@]}"; do
        local name="${REGISTRY_IMAGES[$i]}"
        local dockerfile="${REGISTRY_DOCKERFILES[$i]}"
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

        if $is_multi; then
            registry_build_push_multi "$name" "$dockerfile" "$ctx" "$platform" "$tag" || return 1
        else
            registry_build_push_single "$name" "$dockerfile" "$ctx" "$platform" "$tag" || return 1
        fi
    done

    echo ""
    print_info "全部推送完成！"
    print_info "标签: ${tag} + latest"
}
```

**Step 4: 验证语法**

Run: `bash -n manage.sh`
Expected: 无输出

**Step 5: Commit**

```bash
git add manage.sh
git commit -m "feat(registry): implement registry publish with single/multi-platform support"
```

---

## Task 3: manage.sh — 实现 registry status 命令和注册子命令

**Files:**
- Modify: `manage.sh`（registry 函数区域 + parse_args）

**Step 1: 实现 registry_status 函数**

```bash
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
```

**Step 2: 在 parse_args 中注册 registry 子命令**

在 `parse_args` 函数的 `case "$1"` 中，将 `registry` 加入命令列表：

```bash
# 修改行 2184，在命令列表中追加 registry
start|stop|restart|status|logs|build|backup|export|health|publish|pull|set-latest|upgrade|rollback|scale|k3d|k3s|registry)
```

在 `case "$cmd"` 的 `k3s)` 分支之后追加：

```bash
        registry)
            local subcmd="${extra_args[0]:-}"
            case "$subcmd" in
                publish) registry_publish "${extra_args[@]:1}" ;;
                status)  registry_status ;;
                *)
                    echo "用法: manage.sh registry <command>"
                    echo ""
                    echo "可用命令:"
                    echo "  publish  构建并推送镜像到仓库"
                    echo "  status   查看仓库配置和本地镜像"
                    echo ""
                    echo "选项:"
                    echo "  --platform linux/amd64,linux/arm64  指定目标平台（默认自动检测）"
                    echo "  --only new-api|panel|docs           只构建指定镜像"
                    echo ""
                    echo "环境变量:"
                    echo "  REGISTRY_URL        仓库地址"
                    echo "  REGISTRY_USERNAME   用户名"
                    echo "  REGISTRY_PASSWORD   密码"
                    echo "  REGISTRY_NAMESPACE  命名空间"
                    ;;
            esac
            ;;
```

**Step 3: 验证语法**

Run: `bash -n manage.sh`
Expected: 无输出

**Step 4: 测试 help 输出**

Run: `./manage.sh registry`
Expected: 显示用法帮助

**Step 5: Commit**

```bash
git add manage.sh
git commit -m "feat(registry): add registry status command and register subcommands"
```

---

## Task 4: 面板后端 — 新增 registry 包对接 Registry V2 API

**Files:**
- Create: `panel/internal/registry/registry.go`

**Step 1: 创建 registry 包**

```go
package registry

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

type Config struct {
	URL       string
	Username  string
	Password  string
	Namespace string
}

type TagInfo struct {
	Tag     string `json:"tag"`
	Created string `json:"created"`
}

func LoadConfig() (*Config, error) {
	c := &Config{
		URL:       os.Getenv("REGISTRY_URL"),
		Username:  os.Getenv("REGISTRY_USERNAME"),
		Password:  os.Getenv("REGISTRY_PASSWORD"),
		Namespace: os.Getenv("REGISTRY_NAMESPACE"),
	}
	if c.URL == "" || c.Username == "" || c.Password == "" || c.Namespace == "" {
		return nil, fmt.Errorf("missing registry env vars")
	}
	return c, nil
}

// ListTags 调用 Registry V2 API 获取指定镜像的 tag 列表
func (c *Config) ListTags(image string) ([]TagInfo, error) {
	url := fmt.Sprintf("https://%s/v2/%s/%s/tags/list", c.URL, c.Namespace, image)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(c.Username, c.Password)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("registry request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("registry returned %d: %s", resp.StatusCode, string(body))
	}

	var result struct {
		Tags []string `json:"tags"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}

	var tags []TagInfo
	for _, t := range result.Tags {
		tags = append(tags, TagInfo{
			Tag:     t,
			Created: extractDateFromTag(t),
		})
	}

	// 按 tag 倒序（新版本在前）
	sort.Slice(tags, func(i, j int) bool {
		return tags[i].Tag > tags[j].Tag
	})
	return tags, nil
}

// extractDateFromTag 从 "0.1.0-dev-20260329" 格式中提取日期部分
func extractDateFromTag(tag string) string {
	parts := strings.Split(tag, "-")
	if len(parts) > 0 {
		last := parts[len(parts)-1]
		if len(last) == 8 { // YYYYMMDD
			return last[:4] + "-" + last[4:6] + "-" + last[6:8]
		}
	}
	return ""
}
```

**Step 2: 验证编译**

Run: `cd panel && go build ./...`
Expected: 编译通过

**Step 3: Commit**

```bash
git add panel/internal/registry/registry.go
git commit -m "feat(panel): add registry V2 API client for tag listing"
```

---

## Task 5: 面板后端 — 新增 registry API handler

**Files:**
- Create: `panel/internal/handler/registry.go`
- Modify: `panel/main.go`（注册路由）

**Step 1: 创建 registry handler**

```go
package handler

import (
	"net/http"

	"github.com/QuantumNous/new-api-panel/internal/k8s"
	"github.com/QuantumNous/new-api-panel/internal/registry"
	"github.com/gin-gonic/gin"
)

// 三个镜像对应的 deployment 名和容器名
var imageDeploymentMap = map[string]struct {
	Deployment string
	Container  string
}{
	"new-api":       {Deployment: "new-api", Container: "new-api"},
	"new-api-panel": {Deployment: "new-api-panel", Container: "panel"},
	"new-api-docs":  {Deployment: "new-api-docs", Container: "docs"},
}

// GetRegistryTags 获取指定镜像的版本标签列表
func GetRegistryTags(c *gin.Context) {
	image := c.Query("image")
	if image == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "image parameter required"})
		return
	}

	cfg, err := registry.LoadConfig()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "registry not configured: " + err.Error()})
		return
	}

	tags, err := cfg.ListTags(image)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"image": image,
			"tags":  tags,
		},
	})
}

// GetRegistryCurrentVersions 获取各 deployment 当前运行的镜像版本
func GetRegistryCurrentVersions(c *gin.Context) {
	result := make(map[string]string)

	for imageName, dm := range imageDeploymentMap {
		deploy, err := k8s.Client().GetDeployment(k8s.Namespace, dm.Deployment)
		if err != nil {
			result[imageName] = "unknown"
			continue
		}
		for _, container := range deploy.Spec.Template.Spec.Containers {
			if container.Name == dm.Container {
				result[imageName] = container.Image
				break
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{"data": result})
}

// RegistryUpgrade 升级指定镜像到目标版本
func RegistryUpgrade(c *gin.Context) {
	var req struct {
		Image string `json:"image" binding:"required"`
		Tag   string `json:"tag" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	dm, ok := imageDeploymentMap[req.Image]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unknown image: " + req.Image})
		return
	}

	cfg, err := registry.LoadConfig()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "registry not configured"})
		return
	}

	fullImage := cfg.URL + "/" + cfg.Namespace + "/" + req.Image + ":" + req.Tag

	if err := k8s.Client().UpdateDeploymentImage(k8s.Namespace, dm.Deployment, dm.Container, fullImage); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "升级已触发",
		"image":   fullImage,
	})
}
```

**Step 2: 在 main.go 中注册路由**

在 `panel/main.go` 的认证路由组中，`// 配置` 之前追加：

```go
		// Registry 镜像管理
		api.GET("/registry/tags", handler.GetRegistryTags)
		api.GET("/registry/current", handler.GetRegistryCurrentVersions)
		api.POST("/registry/upgrade", handler.RegistryUpgrade)
```

**Step 3: 验证编译**

Run: `cd panel && go build ./...`
Expected: 编译通过

**Step 4: Commit**

```bash
git add panel/internal/handler/registry.go panel/main.go
git commit -m "feat(panel): add registry API endpoints for tag listing and upgrade"
```

---

## Task 6: 面板前端 — 改造 Upgrade.tsx 为多镜像 Tab 模式

**Files:**
- Modify: `panel/web/src/pages/Upgrade.tsx`

**Step 1: 重写 Upgrade.tsx**

```tsx
import { useEffect, useState, useCallback } from 'react'
import { Card, Button, Table, Toast, Spin, Tag, Tabs, TabPane, Modal } from '@douyinfe/semi-ui'
import axios from 'axios'

interface TagInfo {
  tag: string
  created: string
}

interface CurrentVersions {
  [key: string]: string
}

const IMAGE_TABS = [
  { key: 'new-api', label: 'New API' },
  { key: 'new-api-panel', label: 'Panel' },
  { key: 'new-api-docs', label: 'Docs' },
]

function ImageTab({ image, currentImage }: { image: string; currentImage: string }) {
  const [tags, setTags] = useState<TagInfo[]>([])
  const [loading, setLoading] = useState(true)
  const [upgrading, setUpgrading] = useState(false)

  const fetchTags = useCallback(() => {
    setLoading(true)
    axios.get('/api/registry/tags', { params: { image } })
      .then(res => setTags(res.data.data?.tags || []))
      .catch(() => Toast.error(`获取 ${image} 版本列表失败`))
      .finally(() => setLoading(false))
  }, [image])

  useEffect(() => { fetchTags() }, [fetchTags])

  const handleUpgrade = (tag: string) => {
    Modal.confirm({
      title: '确认升级',
      content: `确定将 ${image} 升级到 ${tag}？`,
      onOk: async () => {
        setUpgrading(true)
        try {
          await axios.post('/api/registry/upgrade', { image, tag })
          Toast.success(`${image} 升级到 ${tag} 已触发`)
        } catch {
          Toast.error('升级失败')
        } finally {
          setUpgrading(false)
        }
      },
    })
  }

  // 从完整镜像路径中提取 tag
  const currentTag = currentImage?.split(':').pop() || ''

  const columns = [
    {
      title: '版本',
      dataIndex: 'tag',
      key: 'tag',
      render: (tag: string) => (
        <span>
          {tag} {tag === currentTag && <Tag color="green">当前</Tag>}
        </span>
      ),
    },
    { title: '日期', dataIndex: 'created', key: 'created' },
    {
      title: '操作',
      key: 'action',
      render: (_: unknown, record: TagInfo) =>
        record.tag === currentTag ? null : (
          <Button
            size="small"
            loading={upgrading}
            onClick={() => handleUpgrade(record.tag)}
          >
            升级到此版本
          </Button>
        ),
    },
  ]

  if (loading) return <Spin size="large" />

  return (
    <Table
      dataSource={tags}
      columns={columns}
      rowKey="tag"
      pagination={{ pageSize: 20 }}
    />
  )
}

export default function Upgrade() {
  const [currentVersions, setCurrentVersions] = useState<CurrentVersions>({})
  const [loading, setLoading] = useState(true)

  useEffect(() => {
    axios.get('/api/registry/current')
      .then(res => setCurrentVersions(res.data.data || {}))
      .catch(() => Toast.error('获取当前版本失败'))
      .finally(() => setLoading(false))
  }, [])

  if (loading) return <Spin size="large" />

  return (
    <div>
      <h2>升级管理</h2>
      <Card style={{ marginBottom: 16 }}>
        <Tabs type="line">
          {IMAGE_TABS.map(tab => (
            <TabPane
              tab={`${tab.label} (${currentVersions[tab.key]?.split(':').pop() || '未知'})`}
              itemKey={tab.key}
              key={tab.key}
            >
              <ImageTab
                image={tab.key}
                currentImage={currentVersions[tab.key] || ''}
              />
            </TabPane>
          ))}
        </Tabs>
      </Card>
    </div>
  )
}
```

**Step 2: 验证前端编译**

Run: `cd panel/web && bun run build`
Expected: 编译通过

**Step 3: Commit**

```bash
git add panel/web/src/pages/Upgrade.tsx
git commit -m "feat(panel-ui): redesign upgrade page with multi-image tabs and registry integration"
```

---

## Task 7: K8s RBAC 配置

**Files:**
- Create: `deploy/k3d/panel-rbac.yaml`

**Step 1: 创建 RBAC 配置文件**

```yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: panel-sa
  namespace: new-api
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: panel-upgrade-role
  namespace: new-api
rules:
  - apiGroups: ["apps"]
    resources: ["deployments"]
    verbs: ["get", "list", "patch", "update"]
  - apiGroups: ["apps"]
    resources: ["replicasets"]
    verbs: ["get", "list"]
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["get", "list"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: panel-upgrade-binding
  namespace: new-api
subjects:
  - kind: ServiceAccount
    name: panel-sa
    namespace: new-api
roleRef:
  kind: Role
  name: panel-upgrade-role
  apiGroup: rbac.authorization.k8s.io
```

**Step 2: Commit**

```bash
git add deploy/k3d/panel-rbac.yaml
git commit -m "feat(k8s): add RBAC for panel service account to manage deployments"
```

---

## Task 8: 集成测试与文档更新

**Files:**
- Modify: `docker-compose.yml`（添加 registry 环境变量注释示例）

**Step 1: 在 docker-compose.yml 中添加 registry 环境变量注释**

在 `new-api` service 的 environment 部分末尾追加：

```yaml
#      - REGISTRY_URL=registry.example.com
#      - REGISTRY_USERNAME=your-username
#      - REGISTRY_PASSWORD=your-password
#      - REGISTRY_NAMESPACE=lingmiao
```

**Step 2: 端到端验证清单**

手动验证：
1. `export REGISTRY_URL=... REGISTRY_USERNAME=... REGISTRY_PASSWORD=... REGISTRY_NAMESPACE=...`
2. `./manage.sh registry status` — 应显示配置信息
3. `./manage.sh registry publish --only docs` — 应构建并推送 docs 镜像
4. `./manage.sh registry publish` — 应构建并推送全部三个镜像
5. 面板 `/upgrade` 页面 — 应显示三个 Tab，每个 Tab 列出版本列表
6. 点击"升级到此版本" — 应触发滚动升级

**Step 3: Commit**

```bash
git add docker-compose.yml
git commit -m "docs: add registry env vars example to docker-compose.yml"
```