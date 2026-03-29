# Docker Compose → K3S 迁移 TUI 向导设计

## 背景

项目从 Docker Compose 迁移到 K3S，已有完整的 K3s YAML 配置（`deploy/k3s/`、`deploy/k3s-external-db/`）、迁移脚本（`scripts/migrate-to-k3s.sh`）和实施计划（`docs/plans/2026-03-29-compose-to-k3s-migration.md`）。

需要一个基于 gum 的交互式 TUI 向导，将整个迁移流程可视化，每步确认、自动验证、支持中断恢复。

## 目标

1. 向导式引导完成从准备到迁移的全流程
2. 根据运行环境（macOS/Linux）自动显示对应步骤
3. 每步执行前确认、执行后自动验证
4. 状态持久化，中断后可恢复进度

## 迁移策略

A+C 组合：先在 macOS 开发机用 k3d 完整验证，再在 Linux 生产服务器一步到位迁移。

- 数据层（PG/Redis）保留在 Docker Compose 中
- K3s 只管应用层（new-api、panel、docs、kuboard）
- k3d 验证使用 `k3s-external-db` overlay，完全模拟生产拓扑
- 镜像通过 Registry 拉取（`manage.sh registry publish`），不使用本地构建导入
- 可接受低峰期几分钟短暂停机

## 设计

### 1. 入口与依赖检测

入口命令：`./manage.sh migrate`

启动时自动检测 gum：

```bash
if ! command -v gum &>/dev/null; then
    echo "迁移向导需要 gum (TUI 工具)"
    if [[ "$PLATFORM" == "macos" ]]; then
        read -rp "是否自动安装? brew install gum [Y/n] " ans
        [[ "$ans" =~ ^[Nn]$ ]] || brew install gum
    else
        # Linux: 检测包管理器
        if command -v apt-get &>/dev/null; then
            # Debian/Ubuntu
            sudo mkdir -p /etc/apt/keyrings
            curl -fsSL https://repo.charm.sh/apt/gpg.key | sudo gpg --dearmor -o /etc/apt/keyrings/charm.gpg
            echo "deb [signed-by=/etc/apt/keyrings/charm.gpg] https://repo.charm.sh/apt/ * *" | sudo tee /etc/apt/sources.list.d/charm.list
            sudo apt update && sudo apt install gum
        elif command -v yum &>/dev/null; then
            # RHEL/CentOS
            echo '[charm]
name=Charm
baseurl=https://repo.charm.sh/yum/
enabled=1
gpgcheck=1
gpgkey=https://repo.charm.sh/yum/gpg.key' | sudo tee /etc/yum.repos.d/charm.repo
            sudo yum install gum
        else
            echo "请手动安装 gum: https://github.com/charmbracelet/gum#installation"
            exit 1
        fi
    fi
fi
```

### 2. 环境自适应主菜单

根据 `uname -s` 自动检测平台，显示对应菜单：

**macOS（开发机）：**

```
┌─────────────────────────────────────────┐
│  🚀 Docker Compose → K3S 迁移向导       │
│  环境: macOS (开发机)                    │
│                                         │
│  > 准备：构建推送镜像                   │
│    准备：k3d 本地验证                   │
│    状态总览                             │
│    退出                                 │
└─────────────────────────────────────────┘
```

**Linux（生产服务器）：**

```
┌─────────────────────────────────────────┐
│  🚀 Docker Compose → K3S 迁移向导       │
│  环境: Linux (生产服务器)                │
│                                         │
│  > 准备：安装 K3s + 凭证 + 预拉取      │
│    迁移：执行切换                       │
│    状态总览                             │
│    退出                                 │
└─────────────────────────────────────────┘
```

### 3. macOS 开发机流程

#### 3.1 准备：构建推送镜像

| Step | 操作 | 执行命令 | 验证方式 |
|------|------|----------|----------|
| 1 | 构建并推送镜像 | `manage.sh registry publish` | `podman images \| grep new-api` + Registry API 确认 tag |
| 2 | 验证镜像已推送 | 自动 | 列出 Registry 中的 tag 列表 |

#### 3.2 准备：k3d 本地验证

完全模拟生产拓扑，使用 `k3s-external-db` overlay，从 Registry 拉取镜像。

| Step | 操作 | 执行命令 | 验证方式 |
|------|------|----------|----------|
| 1 | 创建 k3d 集群 | `manage.sh k3d setup` | `k3d cluster list` + `kubectl get nodes` → Ready |
| 2 | 配置 Registry 凭证 | `kubectl create secret docker-registry ...` | `kubectl get secret -n new-api` |
| 3 | 暴露 PG/Redis 端口 | 修改 docker-compose.yml + `docker compose up -d redis postgres` | 端口 5432/6379 监听中 |
| 4 | 部署应用（external-db） | `kubectl apply -k deploy/k3s-external-db/` | `kubectl get pods -n new-api` → Running |
| 5 | 验证 NodePort | `curl http://localhost:30000/api/status` | HTTP 200 |
| 6 | 停 Compose new-api | `docker compose stop new-api` | 容器已停止 |
| 7 | 功能验证 | API / SSE / Panel / Docs | 全部返回正常 |
| 8 | 清理 | `manage.sh k3d destroy` + 恢复 docker-compose.yml + `docker compose up -d` | 集群已删除，Compose 恢复原状 |

### 4. Linux 生产服务器流程

#### 4.1 准备：安装 K3s + 凭证 + 预拉取

| Step | 操作 | 执行命令 | 验证方式 |
|------|------|----------|----------|
| 1 | 安装 K3s | `manage.sh k3s setup` | `kubectl get nodes` → Ready |
| 2 | 配置 Registry 拉取凭证 | `manage.sh registry sync-secret` | `kubectl get secret -n new-api` |
| 3 | 预拉取镜像 | `crictl pull <image>` ×3 (new-api, panel, docs) | `crictl images \| grep new-api` |

#### 4.2 迁移：执行切换

低峰期执行，预计 ~6 分钟（其中 3 分钟等 SSE 结束）。

| Phase | 操作 | 执行命令 | 验证方式 | 耗时 |
|-------|------|----------|----------|------|
| 1 | 暴露 PG/Redis 端口 | 修改 docker-compose.yml + `docker compose up -d redis postgres` | `ss -tlnp \| grep 5432/6379` | ~5s |
| 2 | 部署 K3s 应用层 | `kubectl apply -k deploy/k3s-external-db/` | `kubectl get pods -n new-api` → Running | ~10s |
| 3 | 验证 NodePort | `curl http://localhost:30000/api/status` | HTTP 200 | ~10s |
| 4 | Nginx 切换 | 修改 `00-upstream-new-api.conf` + `nginx -s reload` | 域名访问返回 200 | ~10s |
| 5 | 停旧 Compose new-api | 等待 SSE 结束 + `docker compose stop new-api` | 容器已停止 | ~3min |
| 6 | 全面验证 | API / SSE / Panel / Docs / DB 连通性 | 全部正常 | ~2min |

### 5. 每步统一交互模式

所有步骤遵循相同的交互模式：

```
╭──────────────────────────────────────╮
│ Phase N: 步骤标题                    │
│                                      │
│ 操作说明:                            │
│   具体要执行的操作描述               │
│                                      │
│ ⚠️  风险提示（如有）                 │
╰──────────────────────────────────────╯

? 确认执行? (Y/n)

⠋ 执行中...

验证结果:
  ✅ 检查项 1 通过
  ✅ 检查项 2 通过
  ❌ 检查项 3 失败 → 显示错误信息 + 建议

? 继续下一步? (Y/n)
```

失败处理：
- 验证失败时显示错误详情和建议操作
- 提供选项：`[重试] [跳过] [回滚] [退出]`

### 6. 状态持久化

状态文件：`.migrate-state.json`（项目根目录）

```json
{
  "platform": "darwin",
  "started_at": "2026-03-29T22:00:00+08:00",
  "updated_at": "2026-03-29T22:15:00+08:00",
  "macos": {
    "registry_publish": { "status": "completed", "at": "2026-03-29T20:00:00+08:00" },
    "k3d_setup": { "status": "completed", "at": "2026-03-29T20:05:00+08:00" },
    "k3d_registry_secret": { "status": "completed", "at": "2026-03-29T20:06:00+08:00" },
    "k3d_expose_ports": { "status": "completed", "at": "2026-03-29T20:07:00+08:00" },
    "k3d_deploy": { "status": "completed", "at": "2026-03-29T20:08:00+08:00" },
    "k3d_verify_nodeport": { "status": "completed", "at": "2026-03-29T20:09:00+08:00" },
    "k3d_stop_compose": { "status": "completed", "at": "2026-03-29T20:10:00+08:00" },
    "k3d_functional_test": { "status": "completed", "at": "2026-03-29T20:12:00+08:00" },
    "k3d_cleanup": { "status": "completed", "at": "2026-03-29T20:13:00+08:00" }
  },
  "linux": {
    "k3s_setup": { "status": "completed", "at": "2026-03-29T22:00:00+08:00" },
    "k3s_registry_secret": { "status": "completed", "at": "2026-03-29T22:02:00+08:00" },
    "k3s_pull_images": { "status": "completed", "at": "2026-03-29T22:05:00+08:00" },
    "migrate_expose_ports": { "status": "pending" },
    "migrate_deploy": { "status": "pending" },
    "migrate_verify_nodeport": { "status": "pending" },
    "migrate_nginx_switch": { "status": "pending" },
    "migrate_stop_compose": { "status": "pending" },
    "migrate_full_verify": { "status": "pending" }
  }
}
```

- 每步完成后立即写入状态
- 重新进入向导时读取状态，已完成的步骤标记 ✅
- 支持重置状态（从头开始）

### 7. 状态总览（两端通用）

```
┌─ 状态总览 ──────────────────────────────┐
│                                         │
│  开发机（macOS）:                       │
│    ✅ 镜像推送    ✅ k3d 集群           │
│    ✅ k3d 凭证    ✅ 暴露端口           │
│    ✅ k3d 部署    ✅ NodePort            │
│    ✅ 停 Compose  ✅ 功能验证           │
│    ✅ 清理恢复                          │
│                                         │
│  生产服务器（Linux）:                   │
│    ✅ K3s 安装    ✅ Registry 凭证      │
│    ✅ 镜像预拉取  ○  暴露端口           │
│    ○  部署应用    ○  NodePort            │
│    ○  Nginx 切换  ○  停旧服务           │
│    ○  全面验证                          │
│                                         │
│  进度: 12/18 (67%)                      │
└─────────────────────────────────────────┘
```

### 8. 回滚方案

迁移阶段任何步骤失败，可一键回滚：

```bash
# 1. Nginx 切回 Compose
#    upstream 改回 server 127.0.0.1:3000
#    nginx -s reload

# 2. 重启 Compose new-api
#    docker compose up -d new-api

# 3. 停 K3s 应用（可选）
#    kubectl -n new-api scale deploy/new-api --replicas=0
```

回滚耗时 < 1 分钟。向导中提供 `[回滚]` 选项，自动执行以上步骤。

### 9. 迁移完成后最终状态

```
Docker Compose:  只跑 PG + Redis（数据层）
K3s:            跑 new-api + panel + docs + kuboard（应用层）
Nginx:          反代到 K3s NodePort 30000
```

### 10. 文件结构

```
scripts/
  migrate.sh          ← 新增：TUI 向导主脚本
  migrate-to-k3s.sh   ← 保留：被 migrate.sh 调用的底层执行逻辑
.migrate-state.json   ← 运行时生成：状态持久化
```

`migrate.sh` 作为 TUI 层，调用 `migrate-to-k3s.sh` 中已有的函数执行实际操作，避免重复实现。

### 11. 操作时间线

```
═══ 提前准备（随时做，不占迁移窗口）═══

  [macOS] 构建推送镜像         manage.sh registry publish
  [macOS] k3d 全流程验证       manage.sh migrate → k3d 验证
  [Linux] 安装 K3s             manage.sh k3s setup
  [Linux] 配置 Registry 凭证   manage.sh registry sync-secret
  [Linux] 预拉取镜像           crictl pull

═══ 迁移当晚，低峰期（~6 分钟）═══

  [Linux] Phase 1: 暴露 PG/Redis 端口     ~5s
  [Linux] Phase 2: 部署 K3s 应用层         ~10s（镜像已缓存）
  [Linux] Phase 3: 验证 NodePort           ~10s
  [Linux] Phase 4: Nginx 切换              ~10s
  [Linux] Phase 5: 停旧 Compose new-api    ~3min（等 SSE 结束）
  [Linux] Phase 6: 全面验证               ~2min

═══ 迁移完成 ═══
```
