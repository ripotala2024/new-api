# COS 镜像仓库 + 版本化部署 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 在 manage.sh 中实现 COS 镜像推送/拉取/版本管理，并改造 k3d/k3s 部署使用版本号 tag 实现滚动更新。

**Architecture:** 新增 `cos_publish`、`cos_pull`、`cos_set_latest` 三个核心函数，替换现有 `k3s_publish`。改造 `k3d_build`/`k3d_deploy`/`k3s_upgrade` 使用版本号 tag。更新菜单系统和 CLI 路由。

**Tech Stack:** Bash, coscli, jq, podman/docker, kubectl, k3d

---

## Task 1: 添加 COS 配置常量和平台检测工具函数

**Files:**
- Modify: `manage.sh:12-32` (配置常量区)
- Modify: `manage.sh` (在 `ensure_podman_env` 之后添加工具函数)

**Step 1: 在配置常量区添加 COS 相关常量**

在 `manage.sh` 第 32 行 `MODE_FILE="./.manage-mode"` 之后添加：

```bash
# --- COS 镜像仓库 ---
COS_BUCKET="lingmiao-token-1362340643"
COS_IMAGES=("new-api" "new-api-panel")
```

**Step 2: 添加平台检测和 COS 工具函数**

在 `ensure_podman_env()` 函数之后（约第 124 行）添加：

```bash
detect_platform() {
    local os arch
    os=$(uname -s | tr '[:upper:]' '[:lower:]')
    arch=$(uname -m)
    case "$arch" in
        x86_64)  arch="amd64" ;;
        aarch64) arch="arm64" ;;
    esac
    echo "${os}-${arch}"
}

cos_check_deps() {
    local missing=()
    check_cmd coscli || missing+=("coscli")
    check_cmd jq     || missing+=("jq")
    if (( ${#missing[@]} > 0 )); then
        print_error "缺少依赖: ${missing[*]}"
        print_info "安装方法:"
        for dep in "${missing[@]}"; do
            case "$dep" in
                coscli) print_step "coscli: https://cloud.tencent.com/document/product/436/63144" ;;
                jq)     print_step "jq: brew install jq (macOS) / apt install jq (Linux)" ;;
            esac
        done
        return 1
    fi
    return 0
}

cos_url() {
    # 生成 COS 路径: cos://<bucket>/<image>/<file>
    local image="$1"
    local file="${2:-}"
    if [[ -n "$file" ]]; then
        echo "cos://${COS_BUCKET}/${image}/${file}"
    else
        echo "cos://${COS_BUCKET}/${image}/"
    fi
}

cos_download_manifest() {
    local image="$1"
    local tmp_file="/tmp/${image}-manifest.json"
    if coscli cp "$(cos_url "$image" manifest.json)" "$tmp_file" 2>/dev/null; then
        echo "$tmp_file"
    else
        # 不存在则创建空 manifest
        echo '{"latest":"","versions":[]}' > "$tmp_file"
        echo "$tmp_file"
    fi
}

cos_upload_manifest() {
    local image="$1"
    local tmp_file="/tmp/${image}-manifest.json"
    coscli cp "$tmp_file" "$(cos_url "$image" manifest.json)"
}
```

**Step 3: 验证语法**

Run: `bash -n manage.sh`
Expected: 无输出（语法正确）

**Step 4: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): add COS config constants and platform detection utilities"
```

---

## Task 2: 实现 cos_publish 函数

**Files:**
- Modify: `manage.sh` (替换 `k3s_publish` 函数，约第 509-526 行)

**Step 1: 用 cos_publish 替换 k3s_publish**

删除 `k3s_publish()` 函数（第 509-526 行），在原位置写入：

```bash
cos_publish() {
    header "发布镜像到 COS"
    cos_check_deps || return 1
    ensure_podman_env || return 1

    local version
    version=$(get_version)
    if [[ -z "$version" || "$version" == "unknown" ]]; then
        print_error "VERSION 文件为空，请先设置版本号"
        return 1
    fi

    local platform
    platform=$(detect_platform)
    local os="${platform%-*}"
    local arch="${platform#*-}"
    local set_latest=true

    # 解析参数
    for arg in "$@"; do
        case "$arg" in
            --no-latest) set_latest=false ;;
        esac
    done

    print_info "版本: ${version} | 平台: ${platform}"
    echo ""

    for image in "${COS_IMAGES[@]}"; do
        local tar_name="${image}-${version}-${os}-${arch}.tar.gz"
        local tar_path="/tmp/${tar_name}"

        # 导出镜像
        print_step "[${image}] 导出镜像..."
        if ! podman save "${image}:local" | gzip > "$tar_path"; then
            print_error "[${image}] 导出失败，跳过"
            rm -f "$tar_path"
            continue
        fi
        local size
        size=$(du -h "$tar_path" | cut -f1 | tr -d ' ')
        print_info "[${image}] 导出完成: ${tar_name} (${size})"

        # 上传到 COS
        print_step "[${image}] 上传到 COS..."
        if ! coscli cp "$tar_path" "$(cos_url "$image" "$tar_name")"; then
            print_error "[${image}] 上传失败"
            rm -f "$tar_path"
            continue
        fi
        print_info "[${image}] 上传完成"

        # 更新 manifest
        print_step "[${image}] 更新 manifest..."
        local manifest_file
        manifest_file=$(cos_download_manifest "$image")

        # 去重：删除同版本同平台的旧条目，追加新条目
        local new_entry
        new_entry=$(jq -n \
            --arg ver "$version" \
            --arg os "$os" \
            --arg arch "$arch" \
            --arg file "$tar_name" \
            --arg date "$(date +%Y-%m-%d)" \
            --arg size "$size" \
            '{version:$ver, os:$os, arch:$arch, file:$file, date:$date, size:$size}')

        jq --arg ver "$version" --arg os "$os" --arg arch "$arch" \
            '.versions = [.versions[] | select(.version != $ver or .os != $os or .arch != $arch)]' \
            "$manifest_file" > "${manifest_file}.tmp" && mv "${manifest_file}.tmp" "$manifest_file"

        jq --argjson entry "$new_entry" \
            '.versions += [$entry]' \
            "$manifest_file" > "${manifest_file}.tmp" && mv "${manifest_file}.tmp" "$manifest_file"

        # 更新 latest
        if $set_latest; then
            jq --arg ver "$version" '.latest = $ver' \
                "$manifest_file" > "${manifest_file}.tmp" && mv "${manifest_file}.tmp" "$manifest_file"
        fi

        cos_upload_manifest "$image"
        rm -f "$tar_path"
        print_info "[${image}] 发布完成"
        echo ""
    done

    print_info "所有镜像发布完成: v${version} (${platform})"
}
```

**Step 2: 验证语法**

Run: `bash -n manage.sh`
Expected: 无输出

**Step 3: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): implement cos_publish replacing k3s_publish"
```

---

## Task 3: 实现 cos_pull 函数

**Files:**
- Modify: `manage.sh` (在 `cos_publish` 函数之后添加)

**Step 1: 添加 cos_pull 函数**

在 `cos_publish()` 之后添加：

```bash
cos_pull() {
    header "从 COS 拉取镜像"
    cos_check_deps || return 1

    local platform
    platform=$(detect_platform)
    local cur_os="${platform%-*}"
    local cur_arch="${platform#*-}"
    local show_all_arch=false

    for arg in "$@"; do
        case "$arg" in
            --all-arch) show_all_arch=true ;;
        esac
    done

    print_info "当前平台: ${platform}"
    echo ""

    # 收集所有镜像的版本信息
    local all_entries=()
    local entry_index=0

    for image in "${COS_IMAGES[@]}"; do
        local manifest_file
        manifest_file=$(cos_download_manifest "$image")
        local latest
        latest=$(jq -r '.latest // ""' "$manifest_file")

        # 过滤当前平台
        local versions_json
        if $show_all_arch; then
            versions_json=$(jq '.versions' "$manifest_file")
        else
            versions_json=$(jq --arg os "$cur_os" --arg arch "$cur_arch" \
                '[.versions[] | select(.os == $os and .arch == $arch)]' "$manifest_file")
        fi

        local count
        count=$(echo "$versions_json" | jq 'length')
        if (( count == 0 )); then
            continue
        fi

        echo -e "  ${BLUE}${image}${NC} (latest: ${latest:-无})"
        echo "  ─────────────────────────────────"

        for (( i=0; i<count; i++ )); do
            entry_index=$((entry_index + 1))
            local ver file date size entry_os entry_arch
            ver=$(echo "$versions_json" | jq -r ".[$i].version")
            file=$(echo "$versions_json" | jq -r ".[$i].file")
            date=$(echo "$versions_json" | jq -r ".[$i].date")
            size=$(echo "$versions_json" | jq -r ".[$i].size // \"?\"")
            entry_os=$(echo "$versions_json" | jq -r ".[$i].os")
            entry_arch=$(echo "$versions_json" | jq -r ".[$i].arch")

            local latest_mark=""
            [[ "$ver" == "$latest" ]] && latest_mark="  ★ latest"

            local arch_info=""
            $show_all_arch && arch_info=" ${entry_os}-${entry_arch}"

            printf "  %2d) %-8s %6s  %s%s%s\n" "$entry_index" "$ver" "$size" "$date" "$arch_info" "$latest_mark"

            # 存储条目信息: image|file|version|latest
            all_entries+=("${image}|${file}|${ver}|${latest}")
        done
        echo ""
    done

    if (( entry_index == 0 )); then
        print_warn "没有找到当前平台 (${platform}) 的镜像"
        if ! $show_all_arch; then
            print_info "尝试 --all-arch 查看所有架构"
        fi
        return 0
    fi

    echo -en "${CYAN}请选择要导入的镜像 (多选用逗号分隔, a=全部latest): ${NC}"
    read -r selection

    local selected_indices=()
    if [[ "$selection" == "a" || "$selection" == "A" ]]; then
        # 选择所有 latest 版本
        for (( i=0; i<${#all_entries[@]}; i++ )); do
            local entry_ver entry_latest
            IFS='|' read -r _ _ entry_ver entry_latest <<< "${all_entries[$i]}"
            [[ "$entry_ver" == "$entry_latest" ]] && selected_indices+=($((i)))
        done
    else
        IFS=',' read -ra nums <<< "$selection"
        for num in "${nums[@]}"; do
            num=$(echo "$num" | tr -d ' ')
            if [[ "$num" =~ ^[0-9]+$ ]] && (( num >= 1 && num <= entry_index )); then
                selected_indices+=($((num - 1)))
            fi
        done
    fi

    if (( ${#selected_indices[@]} == 0 )); then
        print_warn "未选择任何镜像"
        return 0
    fi

    echo ""
    for idx in "${selected_indices[@]}"; do
        local image file ver latest_ver
        IFS='|' read -r image file ver latest_ver <<< "${all_entries[$idx]}"

        print_step "下载 ${file}..."
        local tar_path="/tmp/${file}"
        if ! coscli cp "$(cos_url "$image" "$file")" "$tar_path"; then
            print_error "下载失败: ${file}"
            continue
        fi

        print_step "导入 ${file}..."
        cos_import_image "$image" "$ver" "$tar_path" "$latest_ver"
        rm -f "$tar_path"
        print_info "${image}:${ver} 导入完成"
        echo ""
    done

    print_info "镜像拉取完成"
}

cos_import_image() {
    local image="$1" version="$2" tar_path="$3" latest_ver="${4:-}"

    # 检测运行时并导入
    if k3d cluster list 2>/dev/null | grep -q "$K3D_CLUSTER_NAME"; then
        # k3d 环境
        print_step "检测到 k3d 集群，导入到 ${K3D_CLUSTER_NAME}..."
        k3d image import "$tar_path" -c "$K3D_CLUSTER_NAME"
    elif check_cmd ctr && ctr version &>/dev/null; then
        # k3s 环境 (containerd)
        print_step "检测到 containerd，导入..."
        ctr -n k8s.io image import "$tar_path"
    elif check_cmd podman; then
        print_step "使用 podman load..."
        podman load -i "$tar_path"
    elif check_cmd docker; then
        print_step "使用 docker load..."
        docker load -i "$tar_path"
    else
        print_error "未找到可用的容器运行时"
        return 1
    fi

    # 打 tag
    local runtime="podman"
    check_cmd podman || runtime="docker"

    if check_cmd "$runtime"; then
        $runtime tag "${image}:${version}" "${image}:local" 2>/dev/null || true
        if [[ "$version" == "$latest_ver" ]]; then
            $runtime tag "${image}:${version}" "${image}:latest" 2>/dev/null || true
        fi
    fi
}
```

**Step 2: 验证语法**

Run: `bash -n manage.sh`
Expected: 无输出

**Step 3: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): implement cos_pull with interactive selection and platform filtering"
```

---

## Task 4: 实现 cos_set_latest 函数

**Files:**
- Modify: `manage.sh` (在 `cos_import_image` 之后添加)

**Step 1: 添加 cos_set_latest 函数**

```bash
cos_set_latest() {
    local image="${1:-}" version="${2:-}"
    cos_check_deps || return 1

    if [[ -z "$image" ]]; then
        echo -en "${CYAN}请输入镜像名称 (${COS_IMAGES[*]}): ${NC}"
        read -r image
    fi
    if [[ -z "$version" ]]; then
        echo -en "${CYAN}请输入版本号: ${NC}"
        read -r version
    fi

    # 验证镜像名称
    local valid=false
    for img in "${COS_IMAGES[@]}"; do
        [[ "$img" == "$image" ]] && valid=true
    done
    if ! $valid; then
        print_error "无效镜像: ${image} (可选: ${COS_IMAGES[*]})"
        return 1
    fi

    # 验证版本存在
    local manifest_file
    manifest_file=$(cos_download_manifest "$image")
    local exists
    exists=$(jq --arg ver "$version" '[.versions[] | select(.version == $ver)] | length' "$manifest_file")
    if (( exists == 0 )); then
        print_error "版本 ${version} 不存在于 ${image} 的 manifest 中"
        return 1
    fi

    local old_latest
    old_latest=$(jq -r '.latest // ""' "$manifest_file")

    jq --arg ver "$version" '.latest = $ver' \
        "$manifest_file" > "${manifest_file}.tmp" && mv "${manifest_file}.tmp" "$manifest_file"

    cos_upload_manifest "$image"
    print_info "${image} latest: ${old_latest} → ${version}"
}
```

**Step 2: 验证语法**

Run: `bash -n manage.sh`
Expected: 无输出

**Step 3: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): implement cos_set_latest for version pinning"
```

---

## Task 5: 改造 k3d_build 和 k3d_deploy 使用版本号 tag

**Files:**
- Modify: `manage.sh:775-822` (k3d_build 和 k3d_deploy 函数)

**Step 1: 改造 k3d_build**

将现有 `k3d_build()`（第 775-789 行）替换为：

```bash
k3d_build() {
    header "构建本地开发镜像"
    ensure_podman_env || return 1

    local version
    version=$(get_version)
    if [[ -z "$version" || "$version" == "unknown" ]]; then
        print_warn "VERSION 文件为空，使用 'local' 作为 tag"
        version="local"
    fi

    print_step "构建 new-api 镜像 (v${version})..."
    podman build -t "new-api:${version}" -t "new-api:local" .
    print_info "new-api 镜像构建完成"

    print_step "构建 panel 镜像 (v${version})..."
    podman build -t "new-api-panel:${version}" -t "new-api-panel:local" ./panel
    print_info "panel 镜像构建完成"
}
```

**Step 2: 改造 k3d_deploy**

将现有 `k3d_deploy()`（第 791-822 行）替换为：

```bash
k3d_deploy() {
    header "部署到 k3d 集群"
    ensure_podman_env || return 1

    # 检查集群是否存在
    if ! k3d cluster list 2>/dev/null | grep -q "$K3D_CLUSTER_NAME"; then
        print_error "集群 ${K3D_CLUSTER_NAME} 不存在，请先执行: ./manage.sh k3d setup"
        return 1
    fi

    local version
    version=$(get_version)
    if [[ -z "$version" || "$version" == "unknown" ]]; then
        version="local"
    fi

    # 导入镜像（使用版本号 tag）
    print_step "导入镜像到 k3d 集群 (v${version})..."
    k3d image import "new-api:${version}" "new-api-panel:${version}" -c "$K3D_CLUSTER_NAME"
    print_info "镜像导入完成"

    # 首次部署用 kustomize
    if ! kubectl -n "$K3S_NAMESPACE" get deployment "$APP_NAME" &>/dev/null; then
        print_step "首次部署，应用 Kustomize overlay..."
        kubectl apply -k "$K3D_DEPLOY_DIR"
    fi

    # 滚动更新：设置新的镜像 tag
    print_step "滚动更新到 v${version}..."
    kubectl -n "$K3S_NAMESPACE" set image deployment/"$APP_NAME" "$APP_NAME=new-api:${version}"
    kubectl -n "$K3S_NAMESPACE" set image deployment/panel panel="new-api-panel:${version}"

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
```

**Step 3: 验证语法**

Run: `bash -n manage.sh`
Expected: 无输出

**Step 4: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): k3d_build/k3d_deploy use versioned image tags for rolling updates"
```

---

## Task 6: 改造 k3s_upgrade 集成 cos_pull

**Files:**
- Modify: `manage.sh:467-481` (k3s_upgrade 函数)

**Step 1: 替换 k3s_upgrade**

将现有 `k3s_upgrade()`（第 467-481 行）替换为：

```bash
k3s_upgrade() {
    local version="${1:-}"
    if [[ -z "$version" ]]; then
        # 从 COS manifest 获取 latest
        if cos_check_deps 2>/dev/null; then
            local manifest_file
            manifest_file=$(cos_download_manifest "new-api")
            local latest
            latest=$(jq -r '.latest // ""' "$manifest_file")
            if [[ -n "$latest" ]]; then
                print_info "COS 最新版本: ${latest}"
            fi
        fi
        echo -en "${CYAN}请输入目标版本号: ${NC}"
        read -r version
    fi
    if [[ -z "$version" ]]; then
        print_error "版本号不能为空"
        return 1
    fi

    if ! confirm "确认升级到 v${version}？"; then
        print_info "已取消"
        return
    fi

    # 检查本地是否有该版本镜像，没有则从 COS 拉取
    local need_pull=false
    for image in "${COS_IMAGES[@]}"; do
        if ! ctr -n k8s.io image ls -q 2>/dev/null | grep -q "${image}:${version}"; then
            need_pull=true
            break
        fi
    done

    if $need_pull; then
        print_step "本地未找到 v${version} 镜像，从 COS 拉取..."
        cos_check_deps || return 1
        local platform
        platform=$(detect_platform)
        local os="${platform%-*}"
        local arch="${platform#*-}"

        for image in "${COS_IMAGES[@]}"; do
            local tar_name="${image}-${version}-${os}-${arch}.tar.gz"
            local tar_path="/tmp/${tar_name}"
            print_step "下载 ${tar_name}..."
            if ! coscli cp "$(cos_url "$image" "$tar_name")" "$tar_path"; then
                print_error "下载失败: ${tar_name}"
                return 1
            fi
            print_step "导入 ${image}:${version}..."
            ctr -n k8s.io image import "$tar_path"
            rm -f "$tar_path"
        done
    fi

    # 滚动更新
    print_step "滚动升级到 v${version}..."
    kubectl -n "$K3S_NAMESPACE" set image deployment/"$APP_NAME" "$APP_NAME=new-api:${version}"
    kubectl -n "$K3S_NAMESPACE" set image deployment/panel panel="new-api-panel:${version}"

    kubectl -n "$K3S_NAMESPACE" rollout status deployment/"$APP_NAME" --timeout=120s
    kubectl -n "$K3S_NAMESPACE" rollout status deployment/panel --timeout=120s
    print_info "升级完成: v${version}"
}
```

**Step 2: 验证语法**

Run: `bash -n manage.sh`
Expected: 无输出

**Step 3: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): k3s_upgrade integrates COS pull for automatic image fetching"
```

---

## Task 7: 更新菜单系统和 CLI 路由

**Files:**
- Modify: `manage.sh:1437-1507` (menu_cluster)
- Modify: `manage.sh:1700-1835` (parse_args)

**Step 1: 更新 menu_cluster — k3d 部分**

在 k3d 菜单中，第 8 项 `destroy` 之后添加发布和拉取选项：

```
            echo "  8) 销毁集群 (destroy)"
            echo "  9) 发布镜像到 COS (publish)"
            echo "  p) 从 COS 拉取镜像 (pull)"
```

在 k3d case 分支中添加：

```bash
                9) cos_publish; pause ;;
                p|P) cos_pull; pause ;;
```

**Step 2: 更新 menu_cluster — k3s 部分**

将第 9 项从 `k3s_publish` 改为 `cos_publish`，并添加 pull：

```
            echo "  9) 发布镜像到 COS (publish)"
            echo "  p) 从 COS 拉取镜像 (pull)"
            echo "  l) 设置 latest 版本 (set-latest)"
```

在 k3s case 分支中更新：

```bash
                9) cos_publish; pause ;;
                p|P) cos_pull; pause ;;
                l|L) cos_set_latest; pause ;;
```

**Step 3: 更新 parse_args CLI 路由**

在 `parse_args` 的命令识别行（第 1715 行）添加 `pull` 和 `set-latest`：

```bash
            start|stop|restart|status|logs|build|backup|export|health|publish|pull|set-latest|upgrade|rollback|scale|k3d|k3s)
```

在 case 分支中更新：

```bash
        publish) cos_publish ;;
        pull) cos_pull "$@" ;;
        set-latest) cos_set_latest "${extra_args[0]:-}" "${extra_args[1]:-}" ;;
```

**Step 4: 更新 k3d 子命令路由**

在 k3d 子命令 case 中添加：

```bash
                publish) cos_publish ;;
                pull)    cos_pull ;;
```

以及帮助文本：

```bash
                    echo "  publish  发布镜像到 COS"
                    echo "  pull     从 COS 拉取镜像"
```

**Step 5: 更新 k3s 子命令路由**

将 `publish) k3s_publish ;;` 改为 `publish) cos_publish ;;`，并添加：

```bash
                pull)       cos_pull ;;
                set-latest) cos_set_latest "${extra_args[1]:-}" "${extra_args[2]:-}" ;;
```

**Step 6: 验证语法**

Run: `bash -n manage.sh`
Expected: 无输出

**Step 7: Commit**

```bash
git add manage.sh
git commit -m "feat(manage): update menus and CLI routing for COS publish/pull/set-latest"
```

---

## Task 8: 端到端手动验证

**Step 1: 验证 CLI 帮助**

Run: `./manage.sh k3d`
Expected: 显示包含 `publish` 和 `pull` 的命令列表

Run: `./manage.sh k3s`
Expected: 显示包含 `publish`、`pull`、`set-latest` 的命令列表

**Step 2: 验证 publish（需要已构建镜像 + coscli 配置）**

Run: `./manage.sh publish`
Expected: 导出镜像 → 上传 COS → 更新 manifest

**Step 3: 验证 pull**

Run: `./manage.sh pull`
Expected: 显示当前平台的可用镜像列表，可选择下载导入

**Step 4: 验证 set-latest**

Run: `./manage.sh set-latest new-api <version>`
Expected: 更新 manifest.json 中的 latest 字段

**Step 5: 最终 Commit**

```bash
git add -A
git commit -m "feat(manage): COS image registry with publish/pull/set-latest and versioned k8s deployments"
```
