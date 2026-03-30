# manage.sh 依赖安装国内镜像加速 — 实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use /aib:superpowers-executing-plans to implement this plan task-by-task.

**Goal:** 让 manage.sh 在国内 Linux 服务器上通过国内镜像源自动安装 go、bun、gum 依赖。

**Architecture:** 在 common.sh 中新增 GITHUB_PROXY/GO_DL_MIRROR 配置变量和 ensure_* 系列函数，check_dependencies() 改为自动安装模式。migrate.sh 删除旧 ensure_gum() 改为调用 common.sh 统一版本。

**Tech Stack:** Bash, curl, tar/unzip

---

### Task 1: common.sh — 新增国内镜像配置变量

**Files:**
- Modify: `scripts/common.sh:27-34`（Registry 变量块之后插入）

**Step 1: 在 Registry 变量块后新增镜像配置变量**

在 `scripts/common.sh` 第 34 行（`REGISTRY_CONTEXTS=...` 之后）插入：

```bash
# --- 国内镜像加速（.env 可覆盖）---
GITHUB_PROXY="${GITHUB_PROXY:-}"
GO_DL_MIRROR="${GO_DL_MIRROR:-https://golang.google.cn/dl}"
```

**Step 2: 验证语法**

Run: `bash -n scripts/common.sh`
Expected: 无输出（无语法错误）

**Step 3: Commit**

```bash
git add scripts/common.sh
git commit -m "feat(scripts): 新增 GITHUB_PROXY/GO_DL_MIRROR 国内镜像配置变量"
```

---

### Task 2: common.sh — 新增基础设施函数

**Files:**
- Modify: `scripts/common.sh`（在 `detect_platform()` 函数之后、`ensure_podman_env()` 之前插入）

**Step 1: 在 detect_platform() 之后插入 is_china_network() 和 github_release_url()**

在 `scripts/common.sh` 第 88 行（`detect_platform()` 函数结束的 `}` 之后）插入：

```bash

# 判断是否国内网络环境（GITHUB_PROXY 非空即为国内）
is_china_network() {
    [[ -n "${GITHUB_PROXY:-}" ]]
}

# 拼接 GitHub Release 下载 URL，国内环境自动加代理前缀
# 用法: github_release_url "owner/repo" "v1.0.0" "file.tar.gz"
github_release_url() {
    local repo="$1" tag="$2" file="$3"
    local url="https://github.com/${repo}/releases/download/${tag}/${file}"
    if is_china_network; then
        echo "${GITHUB_PROXY}${url}"
    else
        echo "$url"
    fi
}
```

**Step 2: 验证语法**

Run: `bash -n scripts/common.sh`
Expected: 无输出

**Step 3: Commit**

```bash
git add scripts/common.sh
git commit -m "feat(scripts): 新增 is_china_network() 和 github_release_url() 基础设施函数"
```

---

### Task 3: common.sh — 新增 ensure_go()

**Files:**
- Modify: `scripts/common.sh`（在 `github_release_url()` 之后、`ensure_podman_env()` 之前插入）

**Step 1: 插入 ensure_go() 函数**

```bash

# 确保 Go 已安装（Linux 走国内镜像二进制安装，macOS 走 brew）
ensure_go() {
    check_cmd go && return 0

    if [[ "$(uname -s)" == "Darwin" ]]; then
        if check_cmd brew; then
            print_step "安装 go (brew)..."
            brew install go
        else
            print_error "请手动安装 Go: https://go.dev/dl/"
            return 1
        fi
    else
        local go_version="1.25.1"
        local arch
        arch=$(uname -m)
        case "$arch" in
            x86_64)  arch="amd64" ;;
            aarch64) arch="arm64" ;;
        esac
        local tarball="go${go_version}.linux-${arch}.tar.gz"
        local url="${GO_DL_MIRROR}/${tarball}"

        print_step "下载 Go ${go_version} (${arch})..."
        print_step "源: ${url}"
        curl -fSL -o "/tmp/${tarball}" "$url"
        sudo rm -rf /usr/local/go
        sudo tar -C /usr/local -xzf "/tmp/${tarball}"
        rm -f "/tmp/${tarball}"

        export PATH="/usr/local/go/bin:$PATH"
        if ! grep -q '/usr/local/go/bin' /etc/profile.d/go.sh 2>/dev/null; then
            echo 'export PATH="/usr/local/go/bin:$PATH"' | sudo tee /etc/profile.d/go.sh >/dev/null
        fi
    fi

    if ! check_cmd go; then
        print_error "Go 安装失败"
        return 1
    fi

    # 国内环境配置 GOPROXY
    if is_china_network; then
        go env -w GOPROXY=https://goproxy.cn,direct
        print_info "已配置 GOPROXY=https://goproxy.cn,direct"
    fi

    print_info "Go $(go version | awk '{print $3}') 安装完成"
}
```

注意: `go_version="1.25.1"` 与项目 `go.mod` 中的 `go 1.25.1` 保持一致。

**Step 2: 验证语法**

Run: `bash -n scripts/common.sh`
Expected: 无输出

**Step 3: Commit**

```bash
git add scripts/common.sh
git commit -m "feat(scripts): 新增 ensure_go() 国内镜像自动安装"
```

---

### Task 4: common.sh — 新增 ensure_bun()

**Files:**
- Modify: `scripts/common.sh`（在 `ensure_go()` 之后插入）

**Step 1: 插入 ensure_bun() 函数**

```bash

# 确保 Bun 已安装（Linux 走 GitHub Release 二进制，macOS 走 brew）
ensure_bun() {
    check_cmd bun && return 0

    if [[ "$(uname -s)" == "Darwin" ]]; then
        if check_cmd brew; then
            print_step "安装 bun (brew)..."
            brew install oven-sh/bun/bun
        else
            print_error "请手动安装 Bun: https://bun.sh/docs/installation"
            return 1
        fi
    else
        local bun_version="1.2.5"
        local arch
        arch=$(uname -m)
        case "$arch" in
            x86_64)  arch="x64" ;;
            aarch64) arch="aarch64" ;;
        esac
        local zipfile="bun-linux-${arch}.zip"
        local url
        url=$(github_release_url "oven-sh/bun" "bun-v${bun_version}" "$zipfile")

        print_step "下载 Bun ${bun_version} (${arch})..."
        print_step "源: ${url}"
        curl -fSL -o "/tmp/${zipfile}" "$url"

        if ! check_cmd unzip; then
            print_step "安装 unzip..."
            if check_cmd apt-get; then
                sudo apt-get install -y unzip
            elif check_cmd yum; then
                sudo yum install -y unzip
            fi
        fi

        unzip -o "/tmp/${zipfile}" -d /tmp/
        sudo mv "/tmp/bun-linux-${arch}/bun" /usr/local/bin/bun
        sudo chmod +x /usr/local/bin/bun
        rm -rf "/tmp/${zipfile}" "/tmp/bun-linux-${arch}"
    fi

    if ! check_cmd bun; then
        print_error "Bun 安装失败"
        return 1
    fi
    print_info "Bun $(bun --version) 安装完成"
}
```

**Step 2: 验证语法**

Run: `bash -n scripts/common.sh`
Expected: 无输出

**Step 3: Commit**

```bash
git add scripts/common.sh
git commit -m "feat(scripts): 新增 ensure_bun() 国内镜像自动安装"
```

---

### Task 5: common.sh — 新增 ensure_gum()

**Files:**
- Modify: `scripts/common.sh`（在 `ensure_bun()` 之后插入）

**Step 1: 插入 ensure_gum() 函数**

```bash

# 确保 gum 已安装（Linux 走 GitHub Release 二进制，macOS 走 brew）
ensure_gum() {
    check_cmd gum && return 0

    if [[ "$(uname -s)" == "Darwin" ]]; then
        if check_cmd brew; then
            print_step "安装 gum (brew)..."
            brew install gum
        else
            print_error "请手动安装 gum: https://github.com/charmbracelet/gum#installation"
            return 1
        fi
    else
        local gum_version="0.14.5"
        local arch
        arch=$(uname -m)
        case "$arch" in
            x86_64)  arch="x86_64" ;;
            aarch64) arch="aarch64" ;;
        esac
        local tarball="gum_${gum_version}_Linux_${arch}.tar.gz"
        local url
        url=$(github_release_url "charmbracelet/gum" "v${gum_version}" "$tarball")

        print_step "下载 gum ${gum_version} (${arch})..."
        print_step "源: ${url}"
        curl -fSL -o "/tmp/${tarball}" "$url"
        tar -xzf "/tmp/${tarball}" -C /tmp/ gum
        sudo mv /tmp/gum /usr/local/bin/gum
        sudo chmod +x /usr/local/bin/gum
        rm -f "/tmp/${tarball}"
    fi

    if ! check_cmd gum; then
        print_error "gum 安装失败"
        return 1
    fi
    print_info "gum $(gum --version) 安装完成"
}
```

**Step 2: 验证语法**

Run: `bash -n scripts/common.sh`
Expected: 无输出

**Step 3: Commit**

```bash
git add scripts/common.sh
git commit -m "feat(scripts): 新增 ensure_gum() 国内镜像自动安装"
```

---

### Task 6: common.sh — 改造 check_dependencies()

**Files:**
- Modify: `scripts/common.sh:133-158`

**Step 1: 替换 check_dependencies() 中 dev 模式的逻辑**

将原来的：

```bash
    if [[ "$CURRENT_MODE" == "dev" ]]; then
        check_cmd go   || { print_warn "go 未安装，无法编译后端"; ((warnings++)); }
        check_cmd bun  || { print_warn "bun 未安装，无法构建前端"; ((warnings++)); }
    fi
```

替换为：

```bash
    if [[ "$CURRENT_MODE" == "dev" ]]; then
        local missing_dev=()
        check_cmd go  || missing_dev+=("go")
        check_cmd bun || missing_dev+=("bun")
        if [[ ${#missing_dev[@]} -gt 0 ]]; then
            print_warn "缺少依赖: ${missing_dev[*]}"
            if confirm "是否自动安装？"; then
                for dep in "${missing_dev[@]}"; do
                    "ensure_${dep}" || ((warnings++))
                done
            else
                print_error "请手动安装: ${missing_dev[*]}"
                print_step "Go: ${GO_DL_MIRROR}/"
                print_step "Bun: https://bun.sh/docs/installation"
                return 1
            fi
        fi
    fi
```

**Step 2: 验证语法**

Run: `bash -n scripts/common.sh`
Expected: 无输出

**Step 3: Commit**

```bash
git add scripts/common.sh
git commit -m "feat(scripts): check_dependencies() dev 模式改为自动安装缺失依赖"
```

---

### Task 7: migrate.sh — 替换 ensure_gum()

**Files:**
- Modify: `scripts/migrate.sh:54-109`

**Step 1: 删除 migrate.sh 中的 ensure_gum() 函数**

删除 `scripts/migrate.sh` 第 54-109 行（从 `# ── gum 依赖检测与安装 ──` 到 `ensure_gum()` 函数结束的 `}`），替换为：

```bash
# ── gum 依赖检测与安装（调用 common.sh 统一版本）──
# ensure_gum() 已移至 scripts/common.sh
```

注意：`migrate.sh` 第 16 行已经 `source "$SCRIPT_DIR/common.sh"`，所以可以直接调用 common.sh 中的 `ensure_gum()`。`main()` 中的 `ensure_gum` 调用（第 1176 行）无需修改。

**Step 2: 验证语法**

Run: `bash -n scripts/migrate.sh`
Expected: 无输出

**Step 3: Commit**

```bash
git add scripts/migrate.sh
git commit -m "refactor(scripts): migrate.sh ensure_gum() 改为调用 common.sh 统一版本"
```

---

### Task 8: .env.example — 新增镜像配置说明

**Files:**
- Modify: `.env.example`（末尾追加）

**Step 1: 在 .env.example 末尾追加国内镜像配置**

在文件末尾（Registry 配置块之后）追加：

```bash

# 国内镜像加速（国内服务器部署时配置）
# GitHub Release 加速代理（格式须含尾部斜杠）
# GITHUB_PROXY=https://ghfast.top/
# Go 下载镜像（默认 Google 中国站）
# GO_DL_MIRROR=https://golang.google.cn/dl
```

**Step 2: Commit**

```bash
git add .env.example
git commit -m "docs: .env.example 新增国内镜像加速配置说明"
```

---

### Task 9: 端到端验证

**Step 1: 语法检查所有改动文件**

Run:
```bash
bash -n scripts/common.sh && echo "common.sh OK"
bash -n scripts/migrate.sh && echo "migrate.sh OK"
```
Expected: 两个 OK

**Step 2: 验证 source 链路正常**

Run:
```bash
bash -c 'source scripts/common.sh; type ensure_go ensure_bun ensure_gum github_release_url is_china_network' 2>&1 | head -10
```
Expected: 每个函数都显示 `is a function`

**Step 3: 验证 github_release_url 代理拼接**

Run:
```bash
bash -c '
  source scripts/common.sh
  echo "无代理: $(github_release_url oven-sh/bun bun-v1.2.5 bun-linux-x64.zip)"
  GITHUB_PROXY="https://ghfast.top/"
  echo "有代理: $(github_release_url oven-sh/bun bun-v1.2.5 bun-linux-x64.zip)"
'
```
Expected:
```
无代理: https://github.com/oven-sh/bun/releases/download/bun-v1.2.5/bun-linux-x64.zip
有代理: https://ghfast.top/https://github.com/oven-sh/bun/releases/download/bun-v1.2.5/bun-linux-x64.zip
```

**Step 4: Commit**

```bash
git add -A
git commit -m "chore: 端到端验证通过" --allow-empty
```
