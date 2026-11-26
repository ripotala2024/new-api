#!/usr/bin/env bash
# scripts/manage/ops.sh — 运维工具

detect_db_type() {
    # 从 docker-compose.yml 检测数据库类型
    if docker ps --format '{{.Names}}' 2>/dev/null | grep -q "^postgres$"; then
        echo "postgres"
    elif docker ps --format '{{.Names}}' 2>/dev/null | grep -q "^mysql$"; then
        echo "mysql"
    else
        echo "unknown"
    fi
}

ops_export_db_zip() {
    mkdir -p "$EXPORT_DIR"
    local db_type
    db_type=$(detect_db_type)
    local timestamp
    timestamp=$(date +%Y%m%d_%H%M%S)
    local sql_file zip_file

    case "$db_type" in
        postgres)
            sql_file="${EXPORT_DIR}/pg_export_${timestamp}.sql"
            zip_file="${EXPORT_DIR}/pg_export_${timestamp}.sql.zip"
            print_step "正在导出 PostgreSQL 数据库..."
            docker exec postgres pg_dump -U root -d new-api > "$sql_file"
            ;;
        mysql)
            sql_file="${EXPORT_DIR}/mysql_export_${timestamp}.sql"
            zip_file="${EXPORT_DIR}/mysql_export_${timestamp}.sql.zip"
            print_step "正在导出 MySQL 数据库..."
            docker exec mysql mysqldump -uroot -p123456 new-api > "$sql_file"
            ;;
        *)
            print_error "未检测到运行中的数据库容器"
            return 1
            ;;
    esac

    print_step "正在压缩为 zip..."
    (cd "$EXPORT_DIR" && zip "$(basename "$zip_file")" "$(basename "$sql_file")" && rm "$(basename "$sql_file")")

    local size
    size=$(du -h "$zip_file" | awk '{print $1}')
    print_info "导出完成: $zip_file ($size)"
    print_info "可拷贝到 Mac 进行还原: psql -U <user> -d <db> -f <解压后的sql文件>"
}

ops_import_db_zip() {
    local zip_files=()
    while IFS= read -r f; do
        zip_files+=("$f")
    done < <(find "$EXPORT_DIR" -maxdepth 1 -name '*.zip' -type f | sort -r)

    if [[ ${#zip_files[@]} -eq 0 ]]; then
        print_error "在 $EXPORT_DIR 下未找到 zip 文件"
        return 1
    fi

    header "选择要导入的数据库备份"
    local i=1
    for f in "${zip_files[@]}"; do
        local fname size
        fname=$(basename "$f")
        size=$(du -h "$f" | awk '{print $1}')
        echo "  ${i}) ${fname}  (${size})"
        ((i++))
    done
    echo ""
    echo "  q) 取消"
    echo ""
    echo -en "${CYAN}请选择: ${NC}"
    read -r choice

    [[ "$choice" == "q" || "$choice" == "Q" ]] && return 0
    if ! [[ "$choice" =~ ^[0-9]+$ ]] || (( choice < 1 || choice > ${#zip_files[@]} )); then
        print_error "无效选择"
        return 1
    fi

    local selected="${zip_files[$((choice - 1))]}"
    print_info "已选择: $(basename "$selected")"

    # 自动检测运行中的 PostgreSQL 容器
    local pg_containers=()
    while IFS= read -r line; do
        [[ -n "$line" ]] && pg_containers+=("$line")
    done < <(docker ps --format '{{.Names}} {{.Image}}' 2>/dev/null | grep -i 'postgres' | awk '{print $1}')

    if [[ ${#pg_containers[@]} -eq 0 ]]; then
        print_error "未检测到运行中的 PostgreSQL 容器"
        return 1
    fi

    local pg_container
    if [[ ${#pg_containers[@]} -eq 1 ]]; then
        pg_container="${pg_containers[0]}"
        print_info "检测到 PG 容器: ${pg_container}"
    else
        echo ""
        echo -e "${CYAN}检测到多个 PG 容器，请选择:${NC}"
        local j=1
        for c in "${pg_containers[@]}"; do
            local img
            img=$(docker inspect --format '{{.Config.Image}}' "$c" 2>/dev/null)
            echo "  ${j}) ${c}  (${img})"
            ((j++))
        done
        echo ""
        echo -en "${CYAN}请选择: ${NC}"
        read -r pg_choice
        if ! [[ "$pg_choice" =~ ^[0-9]+$ ]] || (( pg_choice < 1 || pg_choice > ${#pg_containers[@]} )); then
            print_error "无效选择"
            return 1
        fi
        pg_container="${pg_containers[$((pg_choice - 1))]}"
    fi

    local pg_user="${IMPORT_PG_USER:-root}"
    local pg_db="${IMPORT_PG_DB:-new-api}"

    echo ""
    print_info "目标: docker exec ${pg_container} psql -U ${pg_user} -d ${pg_db}"
    print_warn "将先删除再重建目标数据库，所有现有数据会丢失"
    if ! confirm "确认导入？"; then
        print_info "已取消"
        return 0
    fi

    # 导入策略：先灌入一个临时库，成功后再原子切换为目标库。
    # 原因：导入期间主站进程仍可能连着目标库写入（dev 栈主站常跑在 host 上，
    # 脚本无法假设能停它）。pg_dump 用 COPY 显式插入主键 id 但不同步 sequence，
    # 主站此时的写入会从低位 id 重发，与 COPY 的历史 id 相撞，导致建主键唯一索引失败
    # （现象：ERROR could not create unique index ... Key (id)=(N) is duplicated）。
    # 灌临时库可让主站全程操作旧库、脏不到新库；只有最后 rename 瞬间断连重连。
    local staging_db="${pg_db}_import_$$"

    # 兜底：尝试刷新内置库的 collation 版本元数据，失败可忽略
    # （Alpine/musl 镜像升级后常见：pg_database.datcollversion 与运行时 libc 失配）
    docker exec "${pg_container}" psql -U "$pg_user" -d postgres --quiet -v ON_ERROR_STOP=0 \
        -c "ALTER DATABASE template1 REFRESH COLLATION VERSION;" \
        -c "ALTER DATABASE postgres REFRESH COLLATION VERSION;" >/dev/null 2>&1 || true

    # 创建临时库（--template=template0 绕过 collation 版本检查）
    print_step "正在创建临时库 ${staging_db}..."
    docker exec "${pg_container}" dropdb -U "$pg_user" --if-exists "$staging_db"
    docker exec "${pg_container}" createdb -U "$pg_user" --template=template0 "$staging_db"

    # 解压到临时目录
    local tmp_dir
    tmp_dir=$(mktemp -d)
    trap "rm -rf '$tmp_dir'" RETURN

    print_step "正在解压 $(basename "$selected")..."
    unzip -q "$selected" -d "$tmp_dir"

    local sql_file
    sql_file=$(find "$tmp_dir" -name '*.sql' -type f | head -1)
    if [[ -z "$sql_file" ]]; then
        print_error "zip 中未找到 .sql 文件"
        docker exec "${pg_container}" dropdb -U "$pg_user" --if-exists "$staging_db"
        return 1
    fi

    # 拷贝 sql 文件到容器内并执行
    local container_sql="/tmp/import_$(date +%s).sql"
    print_step "正在拷贝 SQL 到容器..."
    docker cp "$sql_file" "${pg_container}:${container_sql}"

    print_step "正在导入到临时库 ${staging_db}..."
    docker exec "${pg_container}" psql -U "$pg_user" -d "$staging_db" \
        -f "$container_sql" --quiet --set ON_ERROR_STOP=1 2>&1 | tail -5
    local rc=${PIPESTATUS[0]}

    # 清理容器内临时文件
    docker exec "${pg_container}" rm -f "$container_sql" 2>/dev/null

    if [[ $rc -ne 0 ]]; then
        print_error "导入过程中出现错误，已保留原库不变，临时库将被清理"
        docker exec "${pg_container}" dropdb -U "$pg_user" --if-exists "$staging_db"
        return 1
    fi

    # 原子切换：阻断旧库新连接 -> 踢掉活连接 -> 删旧库 -> 临时库改名为目标库
    print_step "导入成功，正在切换 ${staging_db} -> ${pg_db}..."
    docker exec "${pg_container}" psql -U "$pg_user" -d postgres --quiet -v ON_ERROR_STOP=0 \
        -c "ALTER DATABASE \"${pg_db}\" WITH ALLOW_CONNECTIONS false;" >/dev/null 2>&1 || true
    docker exec "${pg_container}" psql -U "$pg_user" -d postgres --quiet \
        -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='${pg_db}' AND pid <> pg_backend_pid();" >/dev/null 2>&1 || true
    docker exec "${pg_container}" dropdb -U "$pg_user" --if-exists "$pg_db"
    if ! docker exec "${pg_container}" psql -U "$pg_user" -d postgres --quiet --set ON_ERROR_STOP=1 \
        -c "ALTER DATABASE \"${staging_db}\" RENAME TO \"${pg_db}\";" 2>&1 | tail -3; then
        print_error "切换失败：临时库 ${staging_db} 已就绪但改名失败，请手动 RENAME"
        return 1
    fi

    print_info "导入完成！"
}

ops_backup_db() {
    ensure_dirs
    local db_type
    db_type=$(detect_db_type)
    local timestamp
    timestamp=$(date +%Y%m%d_%H%M%S)
    local backup_file

    case "$db_type" in
        postgres)
            backup_file="${BACKUP_DIR}/pg_backup_${timestamp}.sql"
            print_step "备份 PostgreSQL 到 $backup_file..."
            docker exec postgres pg_dump -U root -d new-api > "$backup_file"
            ;;
        mysql)
            backup_file="${BACKUP_DIR}/mysql_backup_${timestamp}.sql"
            print_step "备份 MySQL 到 $backup_file..."
            docker exec mysql mysqldump -uroot -p123456 new-api > "$backup_file"
            ;;
        *)
            print_error "未检测到运行中的数据库容器"
            return 1
            ;;
    esac
    local size
    size=$(du -h "$backup_file" | awk '{print $1}')
    print_info "备份完成: $backup_file ($size)"
}

ops_restore_db() {
    local backups
    backups=$(ls -t "$BACKUP_DIR"/*.sql 2>/dev/null)
    if [[ -z "$backups" ]]; then
        print_warn "未找到备份文件"
        return
    fi
    echo ""
    print_info "可用备份文件："
    local i=1
    local files=()
    while IFS= read -r f; do
        local size
        size=$(du -h "$f" | awk '{print $1}')
        echo "  $i) $(basename "$f") ($size)"
        files+=("$f")
        ((i++))
    done <<< "$backups"
    echo ""
    echo -en "${CYAN}选择备份文件编号: ${NC}"
    read -r choice
    if [[ -z "$choice" ]] || [[ "$choice" -lt 1 ]] || [[ "$choice" -gt ${#files[@]} ]]; then
        print_error "无效选择"
        return 1
    fi
    local selected="${files[$((choice-1))]}"
    if ! confirm "确认从 $(basename "$selected") 恢复数据库？此操作将覆盖现有数据！"; then
        print_warn "已取消"
        return
    fi
    local db_type
    db_type=$(detect_db_type)
    case "$db_type" in
        postgres)
            print_step "恢复 PostgreSQL..."
            docker exec -i postgres psql -U root -d new-api < "$selected"
            ;;
        mysql)
            print_step "恢复 MySQL..."
            docker exec -i mysql mysql -uroot -p123456 new-api < "$selected"
            ;;
        *)
            print_error "未检测到运行中的数据库容器"
            return 1
            ;;
    esac
    print_info "数据库恢复完成"
}

ops_clean_logs() {
    local days="${1:-7}"
    local count
    count=$(find "$LOG_DIR" -name "*.log" -mtime +"$days" 2>/dev/null | wc -l | tr -d ' ')
    if [[ "$count" -eq 0 ]]; then
        print_info "没有 ${days} 天前的日志文件"
        return
    fi
    print_info "找到 $count 个日志文件"
    if confirm "确认删除？"; then
        find "$LOG_DIR" -name "*.log" -mtime +"$days" -delete
        print_info "已清理 $count 个日志文件"
    fi
}

ops_disk_usage() {
    echo ""
    print_step "磁盘总览："
    df -h . | head -2
    echo ""
    print_step "项目目录大小："
    du -sh "$DATA_DIR" "$LOG_DIR" "$BACKUP_DIR" 2>/dev/null || true
    echo ""
    if check_cmd docker; then
        print_step "Docker 磁盘使用："
        docker system df 2>/dev/null || true
    fi
}

ops_health_check() {
    echo ""
    print_step "API 健康检查..."
    local response
    if response=$(curl -sf "$HEALTH_URL" 2>/dev/null); then
        print_info "API 响应正常："
        echo "$response" | python3 -m json.tool 2>/dev/null || echo "$response"
    else
        print_error "API 无响应"
    fi
    echo ""
    print_step "端口检查..."
    if command -v lsof &>/dev/null; then
        lsof -i :"$APP_PORT" 2>/dev/null || print_warn "端口 $APP_PORT 未被监听"
    elif command -v ss &>/dev/null; then
        ss -tlnp | grep ":$APP_PORT" || print_warn "端口 $APP_PORT 未被监听"
    fi
}

ops_clean_dangling_images() {
    local runtime=""
    if check_cmd podman 2>/dev/null; then
        runtime="podman"
    elif check_cmd docker 2>/dev/null; then
        runtime="docker"
    fi

    if [[ -z "$runtime" ]]; then
        print_error "未找到 docker 或 podman"
        return 1
    fi

    print_info "使用 $runtime 清理虚悬镜像"
    local images
    images=$($runtime images -f "dangling=true" -q 2>/dev/null)
    if [[ -z "$images" ]]; then
        print_info "没有虚悬镜像"
    else
        local count
        count=$(echo "$images" | wc -l | tr -d ' ')
        echo ""
        print_info "发现 $count 个虚悬镜像："
        $runtime images -f "dangling=true" --format "  {{.ID}}  {{.Size}}  (created {{.CreatedSince}})"
        echo ""
        if confirm "确认删除这些虚悬镜像？"; then
            $runtime image prune -f
            print_info "虚悬镜像已清理"
        else
            print_info "已取消"
        fi
    fi

    # k3s/k3d 节点：用 crictl 清理
    if check_cmd crictl 2>/dev/null; then
        echo ""
        print_info "使用 crictl 清理未使用的容器镜像"
        crictl rmi --prune 2>/dev/null && print_info "crictl 清理完成" || print_warn "crictl 清理跳过"
    fi
}
