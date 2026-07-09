# ops-site 加入自动构建 — 设计文档

- 日期: 2026-07-09
- 状态: 待实现
- 范围: 为内置子系统 ops-site 新增独立的 Docker 镜像自动构建流水线

## 1. 背景与目标

ops-site 是本仓库内置的运维子系统:独立 Go module(自带 `ops-site/go.mod`),纯 Go
`//go:embed` 打包静态资源,已有自己的多阶段 Dockerfile(`golang:alpine` → `debian:bookworm-slim`,
`EXPOSE 3002`,`serve` 入口)。它有独立的 `CHANGELOG.md` 与版本节奏。

当前主项目已有三条产出线,但都**未**引用任何子系统(panel/docs-site/ops-site):

- `docker-build.yml` — tag `*`(排除 `nightly*`)触发,产出多架构镜像 `calciumion/new-api`,含 cosign 签名 + SBOM。
- `docker-image-branch.yml` — 手动分支镜像构建。
- `release.yml` — tag 触发,产出 Linux/macOS/Windows 二进制。

目标:把 ops-site 接入自动构建,作为**另一个制品**产出——仅 Docker 镜像,与主站版本节奏解耦。

## 2. 需求确认(已澄清)

| 决策项 | 结论 |
|--------|------|
| 制品形态 | 仅 Docker 镜像(不做二进制 release) |
| 触发时机 | 独立 tag 触发,与主站版本节奏解耦 |
| 镜像仓库 | Docker Hub,`calciumion/ops-site`,复用主站账号 |
| 镜像能力 | amd64 + arm64 双架构 manifest,**不含** cosign 签名 / SBOM |
| tag 命名 | 专属前缀 `ops-site-v*` |

## 3. 方案选择

采用**方案 A:独立 workflow + 主站排除 ops-site tag**。

- 新建 `.github/workflows/ops-site-docker.yml`,`on.push.tags: ['ops-site-v*']`。
- 主站 `docker-build.yml` 触发列表追加 `'!ops-site-v*'`,根治其 `'*'` glob 误吞 ops-site tag 的冲突。
- workflow 结构复用主站双架构矩阵,去掉 cosign / SBOM。

被否方案:

- 方案 B(主站 job 加 `if` 守卫不动触发列表)—— 主站仍被无谓触发空跑,`if` 守卫易被后续改动绕过。
- 方案 C(合并进主站 docker-build.yml)—— 与"版本节奏解耦"初衷相悖,tag 语义混乱、文件膨胀。

## 4. 架构与文件改动

新增 1 个文件,改动 2 个文件:

```
.github/workflows/
  ops-site-docker.yml   [新增] ops-site 镜像构建 workflow
  docker-build.yml      [改 1 行] tag 触发列表追加 '!ops-site-v*'
ops-site/
  Dockerfile            [改 2 行] 加 ARG VERSION + ldflags 注入 main.version
```

### 数据流(tag → 制品)

```
开发者打 tag: ops-site-v1.2.0
        │
        ├─→ docker-build.yml   '*' 命中,但 '!ops-site-v*' 排除 → 不运行 ✓
        │
        └─→ ops-site-docker.yml  'ops-site-v*' 命中 → 运行
                │
                ├─ job: build (matrix: amd64 / arm64)
                │    剥前缀 ops-site-v1.2.0 → VERSION=v1.2.0
                │    docker buildx build --build-arg VERSION → ldflags 注入 main.version
                │    context=./ops-site  file=./ops-site/Dockerfile
                │    push → calciumion/ops-site:v1.2.0-amd64 / -arm64
                │                        + :latest-amd64 / latest-arm64
                │
                └─ job: manifest (needs: build)
                     合并双架构 → calciumion/ops-site:v1.2.0
                                 → calciumion/ops-site:latest
```

对照主站 `docker-build.yml`:去掉 cosign 签名与 SBOM 两步,其余双架构矩阵 + manifest 合并结构一致。

## 5. 详细设计

### 5.1 触发条件

```yaml
on:
  push:
    tags:
      - 'ops-site-v*'
  workflow_dispatch:
    inputs:
      tag:
        description: 'Tag to build (e.g. ops-site-v1.2.0)'
        required: true
```

### 5.2 job: build(双架构矩阵)

矩阵照抄主站:amd64 跑 `ubuntu-latest`,arm64 跑 `ubuntu-24.04-arm`(原生 arm runner,不用 QEMU)。
`fail-fast: false`。关键 step:

1. checkout(`ref: inputs.tag || github.ref`)
2. 解析版本:`RAW=${TAG#refs/tags/}` → `VERSION=${RAW#ops-site-}`,得到 `v1.2.0`;并导出 `tag=$RAW` 供 manifest 用。
3. `docker/setup-buildx-action`
4. `docker/login-action`(复用 `secrets.DOCKERHUB_USERNAME` / `DOCKERHUB_TOKEN`)
5. `docker/build-push-action`:
   - `context: ./ops-site`
   - `file: ./ops-site/Dockerfile`
   - `platforms: ${{ matrix.platform }}`
   - `build-args: VERSION=${VERSION}`
   - `tags: calciumion/ops-site:${VERSION}-${arch}` 与 `calciumion/ops-site:latest-${arch}`
   - `cache-from: type=gha` / `cache-to: type=gha,mode=max`
   - 不带 `provenance` / `sbom`

### 5.3 job: manifest(needs: build)

登录 → `docker buildx imagetools create` 合并双架构成 `calciumion/ops-site:${VERSION}` 与 `:latest` →
写 `$GITHUB_STEP_SUMMARY`。结构对齐主站 `create_manifests`,去掉 cosign。

### 5.4 版本注入(改 ops-site/Dockerfile)

现状:ops-site 的 Dockerfile 编译时未注入版本,`cmd/ops-site/main.go` 的 `var version = "dev"` 恒为 dev。
补丁(两行):

```dockerfile
ARG VERSION=dev
RUN go build -ldflags "-s -w -X 'main.version=${VERSION}'" -o ops-site ./cmd/ops-site
```

workflow 传 `--build-arg VERSION=v1.2.0`,二进制即可报正确版本。

## 6. 错误处理与边界

- **tag 前缀冲突(核心风险):** 主站 `docker-build.yml` 现为 `tags: ['*', '!nightly*']`,会吞 `ops-site-v*`。
  改为 `['*', '!nightly*', '!ops-site-v*']`。反向安全:ops-site workflow 只监听 `ops-site-v*`,不会被主站 `v*` 触发。
- **版本剥离健壮性:** `${RAW#ops-site-}` 只剥一次前缀。误打 `ops-site-1.2.0`(漏 v)仍能构建,镜像 tag 无 v。
  不做强校验,与主站宽松策略一致。
- **manifest 依赖失败:** `manifest` job `needs: build`,任一架构失败则不合并,不产出半残 manifest。
  `fail-fast: false` 便于定位挂在哪个架构。
- **secrets 缺失:** 复用主站已验证的 secrets,无新增。缺失时 login step 直接失败,信息明确。
- **`latest` 语义:** ops-site 的 `latest` 与主站 `latest` 属不同镜像名,互不覆盖。预发布 tag
  (`ops-site-v*-rc.*`)也刷 `latest`,与主站当前行为一致,不额外做 rc 判定。

## 7. 验证方式

纯 CI 配置,无法本地跑真实 GitHub Actions。分三层验证:

1. **静态校验:** `actionlint`(若可用)或 YAML 语法检查两个 workflow;人工核对 tag glob。
2. **本地构建冒烟:** `docker buildx build --build-arg VERSION=v0.0.0-test -f ops-site/Dockerfile ops-site/`
   确认 Dockerfile 加 ARG 后能编过,且 `docker run ... --version` 输出注入版本(证明 ldflags 生效)。
3. **首次真实发布验证:** 打预发布 tag(如 `ops-site-v1.0.0-rc.test`)推上去,确认
   ① ops-site workflow 触发并产出 `calciumion/ops-site:v1.0.0-rc.test`;
   ② 主站 workflow **未**被触发。验证后删除该测试 tag。

不写单元测试(无业务逻辑,纯声明式配置)。回归保障靠第 3 层 tag 隔离验证。

## 8. 非目标(YAGNI)

- 不产出二进制 release(后续如需可另起增量)。
- 不加 cosign 签名 / SBOM。
- 不接 ghcr.io。
- 不改动 panel / docs-site 的构建(本次只接 ops-site)。
