# manage.sh 依赖安装国内镜像加速设计

## 背景

在国内 Linux 服务器上运行 `./manage.sh`，dev 模式需要 go/bun，migrate 需要 gum/jq。
这些依赖的官方下载源（go.dev、github.com、repo.charm.sh）在国内完全无法访问，导致自动安装失败。

## 方案

方案 A：统一 GitHub 加速代理。

- Go：走 `golang.google.cn`（Google 中国官方站）
- Bun/gum：走统一 `GITHUB_PROXY` 代理变量加速 GitHub Release 下载
- jq：保持系统包管理器，不变

## 配置变量

在 `.env` 中新增（`common.sh` 读取）：

```bash
# GitHub Release 加速代理（国内服务器必填，格式须含尾部斜杠）
GITHUB_PROXY=https://ghfast.top/
# Go 下载镜像（默认 Google 中国站，可选阿里云 https://mirrors.aliyun.com/golang）
GO_DL_MIRROR=https://golang.google.cn/dl
```

## 新增函数（common.sh）

### 基础设施

| 函数 | 作用 |
|------|------|
| `is_china_network()` | 判断是否国内环境（`GITHUB_PROXY` 非空即为 true） |
| `github_release_url(repo, tag, file)` | 拼接 GitHub Release URL，自动加代理前缀 |

### 依赖安装

| 函数 | 下载源 | 安装位置 |
|------|--------|---------|
| `ensure_go()` | `${GO_DL_MIRROR}/go${ver}.linux-${arch}.tar.gz` | `/usr/local/go` + GOPROXY=goproxy.cn |
| `ensure_bun()` | `github_release_url oven-sh/bun ...` | `/usr/local/bin/bun` |
| `ensure_gum()` | `github_release_url charmbracelet/gum ...` | `/usr/local/bin/gum` |

所有 `ensure_*` 函数逻辑：已安装则跳过 → 下载二进制 → 安装到系统路径 → 验证。
仅 Linux 走二进制安装，macOS 仍走 brew。

## 改动文件

| 文件 | 改动 |
|------|------|
| `scripts/common.sh` | 新增变量、基础设施函数、ensure_* 函数；`check_dependencies()` dev 模式改为调用 ensure |
| `scripts/migrate.sh` | 删除原有 `ensure_gum()`，改为调用 common.sh 统一版本 |
| `.env.example` | 新增 `GITHUB_PROXY` 和 `GO_DL_MIRROR` 注释说明 |

## 用户体验

国内用户在 `.env` 加一行 `GITHUB_PROXY=https://ghfast.top/`，运行时自动检测缺失依赖，
一次性 confirm 确认后批量安装。拒绝则打印手动安装指引。

## 不改动

- k3s/helm/kubectl 安装逻辑（本次范围外）
- macOS 上的 brew install 路径
- jq 的系统包管理器安装
