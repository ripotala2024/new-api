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
for f in "$SCRIPT_DIR"/scripts/manage/{common,service,build,ops,cluster,registry}.sh; do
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
    echo "  start [target]     启动服务（可指定 new-api|panel|docs|all，默认 new-api）"
    echo "  stop [target]      停止服务（可指定 new-api|panel|docs|all，默认 new-api）"
    echo "  restart [target]   重启服务（可指定 new-api|panel|docs|all，默认 new-api）"
    echo "  status             查看服务状态"
    echo "  pull [target]      拉取镜像（可指定 3000|3001|all，默认 all，仅 docker 模式）"
    echo "  deploy [target]    拉取最新镜像并更新（可指定 new-api|3000|3001|all，默认 new-api）"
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
    echo "迁移:"
    echo "  migrate            Docker Compose → K3S 迁移向导（TUI）"
    echo ""
    echo "集群:"
    echo "  k3s <command>      K3s 集群管理（setup|join|traefik|deploy|status|upgrade|rollback|scale|uninstall）"
    echo "  k3d <command>      k3d 本地开发（setup|build|deploy|status|logs|stop|start|destroy|kuboard）"
    echo ""
    echo "镜像仓库:"
    echo "  registry <command> 镜像仓库管理（publish|prepull|status|sync-secret|clean）"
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
                echo "$CURRENT_MODE" > "$MODE_FILE"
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
        print_info "当前模式: $(mode_label) [${CURRENT_MODE}]"
        echo ""
        show_help
        exit 0
    fi

    case "$cmd" in
        start)   do_start "${extra_args[@]+"${extra_args[@]}"}" ;;
        stop)    do_stop "${extra_args[@]+"${extra_args[@]}"}" ;;
        restart) do_restart "${extra_args[@]+"${extra_args[@]}"}" ;;
        status)  do_status ;;
        deploy)  do_deploy "${extra_args[@]+"${extra_args[@]}"}" ;;
        pull)
            if [[ "$CURRENT_MODE" != "docker" ]]; then
                print_error "pull 命令仅支持 docker 模式 (当前: $CURRENT_MODE)"
                exit 1
            fi
            docker_pull "${extra_args[@]+"${extra_args[@]}"}"
            ;;

        build)
            local target="${extra_args[0]:-all}"
            case "$target" in
                backend)  build_backend ;;
                frontend) build_frontend ;;
                all)      build_all ;;
                docker)   build_docker_image ;;
                panel)    panel_build ;;
                docs)     docs_build ;;
                *)
                    echo "用法: manage.sh build [target]"
                    echo ""
                    echo "可用目标:"
                    echo "  backend   编译 Go 后端"
                    echo "  frontend  构建前端"
                    echo "  all       前后端联合构建（默认）"
                    echo "  docker    构建 Docker 镜像"
                    echo "  panel     构建控制面板镜像"
                    echo "  docs      构建文档站镜像"
                    ;;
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
                preflight) k3s_preflight_nginx ;;
                status)    k3s_status ;;
                upgrade)   k3s_upgrade "${extra_args[1]:-}" ;;
                rollback)  k3s_rollback ;;
                scale)     k3s_scale "${extra_args[1]:-}" ;;
                uninstall) k3s_uninstall ;;
                kuboard)     k3s_import_kuboard ;;
                *)
                    echo "用法: manage.sh k3s <command>"
                    echo ""
                    echo "可用命令:"
                    echo "  setup      安装 K3s 主节点"
                    echo "  join       加入集群（工作节点）"
                    echo "  traefik    安装 Traefik Ingress"
                    echo "  deploy     部署应用到集群"
                    echo "  preflight  Nginx 反代预检查"
                    echo "  status     查看集群状态"
                    echo "  upgrade    滚动升级（manage.sh k3s upgrade <image>）"
                    echo "  rollback   回滚到上一版本"
                    echo "  scale      扩缩容（manage.sh k3s scale <replicas>）"
                    echo "  uninstall  卸载 K3s"
                    echo "  kuboard    导入集群到 Kuboard"
                    ;;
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
                reset)   k3d_reset ;;
                kuboard) k3d_kuboard_import ;;
                *)
                    echo "用法: manage.sh k3d <command>"
                    echo ""
                    echo "可用命令:"
                    echo "  setup    一键初始化 k3d 本地开发环境"
                    echo "  build    构建本地开发镜像"
                    echo "  deploy   部署到 k3d 集群"
                    echo "  status   查看集群状态"
                    echo "  logs     查看 Pod 日志"
                    echo "  stop     暂停集群"
                    echo "  start    恢复集群"
                    echo "  destroy  销毁集群"
                    echo "  reset    重置环境（销毁集群 + 清理镜像）"
                    echo "  kuboard  导入集群到 Kuboard"
                    ;;
            esac
            ;;

        migrate)
            bash "$SCRIPT_DIR/scripts/manage/migrate.sh"
            ;;

        registry)
            local subcmd="${extra_args[0]:-}"
            case "$subcmd" in
                publish)     registry_publish "${extra_args[@]:1}" ;;
                prepull)     registry_prepull_infra "${extra_args[@]:1}" ;;
                status)      registry_status ;;
                sync-secret) registry_sync_secret ;;
                clean)       ops_clean_dangling_images ;;
                *)
                    echo "用法: manage.sh registry <command>"
                    echo ""
                    echo "可用命令:"
                    echo "  publish      构建并推送镜像到仓库"
                    echo "  prepull      预拉取基础设施镜像到 K3s"
                    echo "  status       查看仓库配置和本地镜像"
                    echo "  sync-secret  将 .env 中的 registry 配置写入 K8s Secret"
                    echo "  clean        清理虚悬镜像"
                    echo ""
                    echo "选项:"
                    echo "  --platform linux/amd64,linux/arm64  指定目标平台（默认自动检测）"
                    echo "  --only new-api|panel|docs           只构建指定镜像"
                    ;;
            esac
            ;;

        *) print_error "未知命令: $cmd"; show_help; exit 1 ;;
    esac
}

main "$@"
