# manage.sh 瘦身重构设计

> 日期: 2026-03-29
> 状态: 已批准

## 背景

`manage.sh` 当前 2688 行，功能庞杂。部分功能已迁移到 panel Web UI，部分功能已废弃（COS、Swarm）。
需要综合瘦身：删除废弃/重复功能 + 拆分为模块化子脚本。

## 目标

1. 砍掉不再需要的功能（~740 行）
2. 拆分为主入口 + 子脚本，每个文件 300-500 行
3. 只保留 CLI 参数模式，砍掉交互式菜单
4. 为未来 TUI 界面预留扩展点（子脚本可被 TUI 复用）

## 砍掉的内容

| 项目 | 预估行数 | 原因 |
|------|---------|------|
| Swarm 模式 | ~100 | 不再使用 |
| COS 镜像仓库 | ~250 | 已被 registry 替代 |
| 交互式菜单 | ~280 | 只保留 CLI 参数模式 |
| 日志管理 (logs) | ~50 | panel 已覆盖 |
| 配置查看 (config) | ~60 | panel 已覆盖 |

## 保留的功能

### 服务管理
- start / stop / restart / status

### 构建
- backend / frontend / all / docker / panel / docs

### 运维
- backup / restore / export / import
- health / clean-logs / disk / clean-images

### 集群
- k3s: setup / join / traefik / deploy / status / upgrade / rollback / scale / uninstall
- k3d: setup / build / deploy / status / logs / stop / start / destroy / kuboard

### 镜像仓库
- registry: publish / status / sync-secret / clean

### 模式
- dev / docker / k3s / k3d（通过 `--mode=` 参数切换）

## 文件结构

```
manage.sh                    # 入口 (~150行)
scripts/
├── common.sh                # 公共函数
├── service.sh               # 服务管理
├── build.sh                 # 构建与编译
├── ops.sh                   # 运维工具
├── cluster.sh               # k3s + k3d 集群管理
└── registry.sh              # 镜像仓库管理
```

## manage.sh 入口设计

```bash
#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# 加载 .env
[[ -f .env ]] && { set -a; source .env; set +a; }

# 加载子脚本
for f in "$SCRIPT_DIR"/scripts/{common,service,build,ops,cluster,registry}.sh; do
    source "$f"
done

# 解析 --mode= 参数，分发命令
```

无参数时打印 help 而非进入交互菜单。

## CLI 接口

```bash
# 服务
manage.sh start|stop|restart|status

# 构建
manage.sh build [backend|frontend|all|docker|panel|docs]

# 运维
manage.sh backup|restore|export|import
manage.sh health|clean-logs|disk|clean-images

# 集群
manage.sh k3s <setup|join|traefik|deploy|status|upgrade|rollback|scale|uninstall>
manage.sh k3d <setup|build|deploy|status|logs|stop|start|destroy|kuboard>

# 镜像仓库
manage.sh registry <publish|status|sync-secret|clean>

# 全局选项
--mode=dev|docker|k3s|k3d
```

## 各子脚本职责

### common.sh (~100行)
- 配置常量（APP_NAME, APP_PORT, 路径等）
- 颜色输出函数（print_info, print_warn, print_error, print_step）
- 工具函数（confirm, get_version, check_dependencies）
- 模式检测（detect_mode, mode_label）
- Registry 环境变量

### service.sh (~100行)
- dev 模式：直接启停 Go 二进制 + 前端 dev server
- docker 模式：docker compose up/down/restart/ps
- k3s/k3d 模式：kubectl 操作 deployment

### build.sh (~200行)
- build_backend — go build
- build_frontend — bun build
- build_all — 前后端联合构建
- build_docker_image — docker build
- panel_build / docs_build

### ops.sh (~250行)
- ops_backup_db / ops_restore_db — pg_dump / pg_restore
- ops_export_db_zip / ops_import_db_zip — zip 打包导出导入
- ops_clean_logs / ops_disk_usage / ops_health_check
- ops_clean_dangling_images

### cluster.sh (~500行)
- k3s_*: setup, join, traefik, deploy_app, status, upgrade, rollback, scale, uninstall
- k3d_*: setup, build, deploy, status, logs, stop, start, destroy, kuboard_import

### registry.sh (~200行)
- registry_check_env / registry_login
- registry_detect_platform / registry_gen_tag / registry_full_image
- registry_build_push_single / registry_build_push_multi
- registry_publish / registry_status / registry_sync_secret

## 迁移策略

1. 先创建 `scripts/` 目录和各子脚本
2. 从现有 manage.sh 中提取函数到对应子脚本
3. 删除废弃代码（COS、Swarm、交互菜单、logs、config）
4. 重写 manage.sh 入口为薄路由层
5. 测试所有 CLI 命令可正常工作
6. 删除旧 manage.sh（git 保留历史）
