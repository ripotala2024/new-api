# manage.sh 瘦身重构实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 将 2688 行的 manage.sh 拆分为主入口 + 6 个子脚本，砍掉废弃功能（COS、Swarm、交互菜单、logs、config），保留 CLI 参数模式。

**Architecture:** manage.sh 作为薄路由层（~150行），source scripts/ 下的子脚本，解析参数后分发到对应函数。子脚本按职责划分：common / service / build / ops / cluster / registry。

**Tech Stack:** Bash, kubectl, docker/podman, k3d, Go, Bun

---

## Task 1: 创建 scripts/ 目录和 common.sh

**Files:**
- Create: `scripts/common.sh`

**Step 1: 创建 scripts 目录**

Run: `mkdir -p scripts`

**Step 2: 创建 common.sh**

从 manage.sh 提取以下内容到 `scripts/common.sh`：

```bash
#!/usr/bin/env bash
# scripts/common.sh — 公共函数和配置常量
```

提取内容（按 manage.sh 行号）：
- 配置常量（L19-39），删除 `SWARM_STACK_NAME`、`SWARM_STACK_FILE`、COS 相关变量（L32-33, L41-43）
- Registry 环境变量（L45-52）
- 颜色定义（L57-63）
- 输出函数（L65-68）
- 工具函数：`confirm`(L70-75), `header`(L83-89), `get_version`(L91-97), `check_cmd`(L99-101), `detect_platform`(L103-112)
- `ensure_podman_env`(L133-173)
- `check_dependencies`(L204-235)，删除 swarm 分支（L228-233）
- `detect_mode`(L237-285)，删除 swarm 自动检测（L261-271）
- `mode_label`(L287-296)，删除 swarm 分支（L293）
- `ensure_dirs`(L302-304)
- `MODE_FILE` 变量保留

**Step 3: 验证 common.sh 语法**

Run: `bash -n scripts/common.sh`
Expected: 无输出（语法正确）

**Step 4: Commit**

```bash
git add scripts/common.sh
git commit -m "refactor: extract common.sh from manage.sh"
```

---

## Task 2: 创建 service.sh

**Files:**
- Create: `scripts/service.sh`

**Step 1: 创建 service.sh**

从 manage.sh 提取以下内容到 `scripts/service.sh`：

```bash
#!/usr/bin/env bash
# scripts/service.sh — 服务管理（start/stop/restart/status）
```

提取内容：
- dev 模式函数（L307-450）：`dev_install_deps`, `dev_build`, `dev_start`, `dev_start_frontend_dev`, `dev_stop_frontend_dev`, `dev_stop`, `dev_restart`, `dev_status`
- docker 模式函数（L452-487）：`docker_start`, `docker_stop`, `docker_restart`, `docker_status`, `docker_exec_shell`
- k3s 服务函数（L490-563）：`k3s_start`, `k3s_stop`, `k3s_restart`, `k3s_status`, `k3s_exec_shell`
  - 注意：`k3s_restart` 中有交互式选择（L508-523），改为接受参数 `$1`，无参数时默认 "all"
- k3d 服务函数（L1609-1628）：`k3d_stop`, `k3d_start`
- 分发函数（L1630-1633）：`do_start`, `do_stop`, `do_restart`, `do_status`

**Step 2: 修改 k3s_restart 去掉交互式选择**

将 L507-523 的交互式菜单改为：
```bash
k3s_restart() {
    local target="${1:-all}"
    # ... 保留后续逻辑不变
}
```

**Step 3: 验证语法**

Run: `bash -n scripts/service.sh`

**Step 4: Commit**

```bash
git add scripts/service.sh
git commit -m "refactor: extract service.sh from manage.sh"
```

---

## Task 3: 创建 build.sh

**Files:**
- Create: `scripts/build.sh`

**Step 1: 创建 build.sh**

从 manage.sh 提取以下内容到 `scripts/build.sh`：

```bash
#!/usr/bin/env bash
# scripts/build.sh — 构建与编译
```

提取内容：
- `panel_build`(L566-572)
- `docs_build`(L575-579)
- `build_backend`(L1742-1752)
- `build_frontend`(L1754-1764)
- `build_all`(L1766-1770)
- `build_docker_image`(L1772-1828)

不提取 `build_and_push`(L1830-1845)，这个功能已被 registry_publish 替代。

**Step 2: 验证语法**

Run: `bash -n scripts/build.sh`

**Step 3: Commit**

```bash
git add scripts/build.sh
git commit -m "refactor: extract build.sh from manage.sh"
```

---

## Task 4: 创建 ops.sh

**Files:**
- Create: `scripts/ops.sh`

**Step 1: 创建 ops.sh**

从 manage.sh 提取以下内容到 `scripts/ops.sh`：

```bash
#!/usr/bin/env bash
# scripts/ops.sh — 运维工具
```

提取内容：
- `detect_db_type`(L1851-1860)
- `ops_export_db_zip`(L1862-1896)
- `ops_import_db_zip`(L1898-2020)
- `ops_backup_db`(L2022-2049)
- `ops_restore_db`(L2051-2098)
- `ops_clean_logs`(L2100-2115)
- `ops_disk_usage`(L2117-2129)
- `ops_health_check`(L2131-2148)
- `ops_clean_dangling_images`(L2150-2189)

不提取 `ops_show_config`(L2191-2207)，已被 panel 覆盖。

**Step 2: 修改 ops_clean_logs 去掉交互式输入**

改为接受参数：
```bash
ops_clean_logs() {
    local days="${1:-7}"
    # ... 保留后续逻辑
}
```

**Step 3: 修改 ops_import_db_zip 和 ops_restore_db**

这两个函数有交互式选择（选择备份文件、选择容器）。保留 `confirm` 确认（安全操作需要），但文件选择改为接受参数，无参数时使用最新的备份。

**Step 4: 验证语法**

Run: `bash -n scripts/ops.sh`

**Step 5: Commit**

```bash
git add scripts/ops.sh
git commit -m "refactor: extract ops.sh from manage.sh"
```

---

## Task 5: 创建 cluster.sh

**Files:**
- Create: `scripts/cluster.sh`

**Step 1: 创建 cluster.sh**

从 manage.sh 提取以下内容到 `scripts/cluster.sh`：

```bash
#!/usr/bin/env bash
# scripts/cluster.sh — k3s + k3d 集群管理
```

提取内容：
- k3s 升级/回滚/扩缩容（L582-622）：`k3s_upgrade`, `k3s_rollback`, `k3s_scale`, `k3s_logs`, `k3s_logs_follow`
- k3s 集群安装管理（L1170-1354）：`k3s_check_system`, `k3s_setup`, `k3s_join`, `k3s_traefik`, `k3s_deploy_app`, `k3s_uninstall`
- k3d 全套（L1355-1628）：`k3d_setup`, `k3d_build`, `k3d_deploy`, `k3d_kuboard_import`, `k3d_status`, `k3d_logs`, `k3d_logs_follow`, `k3d_stop`, `k3d_start`, `k3d_destroy`

**Step 2: 修改 k3s_upgrade 和 k3s_scale 去掉交互式输入**

```bash
k3s_upgrade() {
    local image="${1:-}"
    if [[ -z "$image" ]]; then
        print_error "用法: manage.sh k3s upgrade <image>"
        return 1
    fi
    # ... 保留后续逻辑
}

k3s_scale() {
    local replicas="${1:-}"
    if [[ -z "$replicas" ]]; then
        print_error "用法: manage.sh k3s scale <replicas>"
        return 1
    fi
    # ... 保留后续逻辑
}
```

**Step 3: 验证语法**

Run: `bash -n scripts/cluster.sh`

**Step 4: Commit**

```bash
git add scripts/cluster.sh
git commit -m "refactor: extract cluster.sh from manage.sh"
```

---

## Task 6: 创建 registry.sh

**Files:**
- Create: `scripts/registry.sh`

**Step 1: 创建 registry.sh**

从 manage.sh 提取以下内容到 `scripts/registry.sh`：

```bash
#!/usr/bin/env bash
# scripts/registry.sh — 镜像仓库管理
```

提取内容：
- `registry_check_env`(L917-929)
- `registry_login`(L930-939)
- `registry_detect_platform`(L940-949)
- `registry_gen_tag`(L950-963)
- `registry_full_image`(L964-968)
- `registry_build_push_single`(L969-994)
- `registry_build_push_multi`(L995-1032)
- `registry_publish`(L1033-1094)
- `registry_status`(L1095-1117)
- `registry_sync_secret`(L1118-1168)

**Step 2: 验证语法**

Run: `bash -n scripts/registry.sh`

**Step 3: Commit**

```bash
git add scripts/registry.sh
git commit -m "refactor: extract registry.sh from manage.sh"
```

---

## Task 7: 重写 manage.sh 入口

**Files:**
- Rewrite: `manage.sh`

**Step 1: 备份旧 manage.sh**

Run: `cp manage.sh manage.sh.bak`

**Step 2: 重写 manage.sh**

新的 manage.sh 只做三件事：加载 .env → source 子脚本 → 解析参数分发命令。

```bash
#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# 加载 .env
[[ -f "$SCRIPT_DIR/.env" ]] && { set -a; source "$SCRIPT_DIR/.env"; set +a; }

# 加载子脚本
for f in "$SCRIPT_DIR"/scripts/{common,service,build,ops,cluster,registry}.sh; do
    source "$f"
done

# --- help ---
show_help() {
    local version
    version=$(get_version)
    echo ""
    echo "new-api 管理工具 v${version} [$(mode_label)]"
    echo ""
    echo "用法: manage.sh [--mode=dev|docker|k3s|k3d] <command> [args...]"
    echo ""
    echo "服务管理:"
    echo "  start              启动服务"
    echo "  stop               停止服务"
    echo "  restart [target]   重启服务（k3s 模式可指定 new-api|panel|docs|all）"
    echo "  status             查看服务状态"
    echo ""
    echo "构建:"
    echo "  build [target]     构建（backend|frontend|all|docker|panel|docs，默认 all）"
    echo ""
    echo "运维:"
    echo "  backup             备份数据库"
    echo "  restore [file]     恢复数据库"
    echo "  export             导出数据库为 zip"
    echo "  import [file]      从 zip 导入数据库"
    echo "  health             健康检查"
    echo "  clean-logs [days]  清理日志（默认 7 天前）"
    echo "  disk               磁盘使用情况"
    echo "  clean-images       清理虚悬镜像"
    echo ""
    echo "集群:"
    echo "  k3s <command>      K3s 集群管理（setup|join|traefik|deploy|status|upgrade|rollback|scale|uninstall）"
    echo "  k3d <command>      k3d 本地开发（setup|build|deploy|status|logs|stop|start|destroy|kuboard）"
    echo ""
    echo "镜像仓库:"
    echo "  registry <command> 镜像仓库管理（publish|status|sync-secret|clean）"
    echo ""
    echo "选项:"
    echo "  --mode=MODE        指定模式（dev|docker|k3s|k3d）"
    echo "  help, -h, --help   显示此帮助"
}

# --- 参数解析 ---
main() {
    local cmd=""
    local extra_args=()

    while [[ $# -gt 0 ]]; do
        case "$1" in
            --mode=*)
                CURRENT_MODE="${1#*=}"
                if [[ ! "$CURRENT_MODE" =~ ^(dev|docker|k3s|k3d)$ ]]; then
                    print_error "无效模式: $CURRENT_MODE (可选: dev, docker, k3s, k3d)"
                    exit 1
                fi
                ;;
            help|-h|--help) show_help; exit 0 ;;
            *)
                if [[ -z "$cmd" ]]; then
                    cmd="$1"
                else
                    extra_args+=("$1")
                fi
                ;;
        esac
        shift
    done

    detect_mode
    check_dependencies

    if [[ -z "$cmd" ]]; then
        show_help
        exit 0
    fi

    case "$cmd" in
        start)   do_start ;;
        stop)    do_stop ;;
        restart) do_restart "${extra_args[@]}" ;;
        status)  do_status ;;

        build)
            local target="${extra_args[0]:-all}"
            case "$target" in
                backend)  build_backend ;;
                frontend) build_frontend ;;
                all)      build_all ;;
                docker)   build_docker_image ;;
                panel)    panel_build ;;
                docs)     docs_build ;;
                *) print_error "无效构建目标: $target"; exit 1 ;;
            esac
            ;;

        backup)       ops_backup_db ;;
        restore)      ops_restore_db "${extra_args[@]}" ;;
        export)       ops_export_db_zip ;;
        import)       ops_import_db_zip "${extra_args[@]}" ;;
        health)       ops_health_check ;;
        clean-logs)   ops_clean_logs "${extra_args[0]:-7}" ;;
        disk)         ops_disk_usage ;;
        clean-images) ops_clean_dangling_images ;;

        k3s)
            local subcmd="${extra_args[0]:-}"
            case "$subcmd" in
                setup)     k3s_setup ;;
                join)      k3s_join ;;
                traefik)   k3s_traefik ;;
                deploy)    k3s_deploy_app ;;
                status)    k3s_status ;;
                upgrade)   k3s_upgrade "${extra_args[1]:-}" ;;
                rollback)  k3s_rollback ;;
                scale)     k3s_scale "${extra_args[1]:-}" ;;
                uninstall) k3s_uninstall ;;
                *) print_error "用法: manage.sh k3s <setup|join|traefik|deploy|status|upgrade|rollback|scale|uninstall>"; exit 1 ;;
            esac
            ;;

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
                kuboard) k3d_kuboard_import ;;
                *) print_error "用法: manage.sh k3d <setup|build|deploy|status|logs|stop|start|destroy|kuboard>"; exit 1 ;;
            esac
            ;;

        registry)
            local subcmd="${extra_args[0]:-}"
            case "$subcmd" in
                publish)     registry_publish "${extra_args[@]:1}" ;;
                status)      registry_status ;;
                sync-secret) registry_sync_secret ;;
                clean)       ops_clean_dangling_images ;;
                *) print_error "用法: manage.sh registry <publish|status|sync-secret|clean>"; exit 1 ;;
            esac
            ;;

        *) print_error "未知命令: $cmd"; show_help; exit 1 ;;
    esac
}

main "$@"
```

**Step 3: 验证语法**

Run: `bash -n manage.sh`

**Step 4: Commit**

```bash
git add manage.sh
git commit -m "refactor: rewrite manage.sh as thin router"
```

---

## Task 8: 测试和清理

**Step 1: 验证所有子脚本语法**

```bash
for f in scripts/*.sh; do bash -n "$f" && echo "OK: $f" || echo "FAIL: $f"; done
bash -n manage.sh && echo "OK: manage.sh" || echo "FAIL: manage.sh"
```

**Step 2: 测试 help 输出**

Run: `bash manage.sh --help`
Expected: 显示完整帮助信息

**Step 3: 测试模式检测**

Run: `bash manage.sh status`
Expected: 自动检测模式并显示状态

**Step 4: 测试构建命令**

Run: `bash manage.sh build backend`
Expected: 执行 go build

**Step 5: 删除备份文件**

Run: `rm manage.sh.bak`

**Step 6: Final commit**

```bash
git add -A
git commit -m "refactor: complete manage.sh slim-down

- Split 2688-line manage.sh into 6 modular scripts
- Remove COS, Swarm, interactive menus, logs, config
- CLI-only interface with help output
- ~740 lines removed, remaining code organized by responsibility"
```
