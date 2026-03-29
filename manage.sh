#!/usr/bin/env bash
set -euo pipefail

# ============================================================
# new-api 管理脚本
# 支持 dev / docker / k3s / k3d 四种部署模式
# ============================================================

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$SCRIPT_DIR"

# 自动加载 .env（如果存在）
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
    echo "  restore            恢复数据库"
    echo "  export             导出数据库为 zip"
    echo "  import             从 zip 导入数据库"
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
                *) print_error "无效构建目标: $target (可选: backend|frontend|all|docker|panel|docs)"; exit 1 ;;
            esac
            ;;

        backup)       ops_backup_db ;;
        restore)      ops_restore_db ;;
        export)       ops_export_db_zip ;;
        import)       ops_import_db_zip ;;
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
