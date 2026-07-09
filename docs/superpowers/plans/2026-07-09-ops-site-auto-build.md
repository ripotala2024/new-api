# ops-site 加入自动构建 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 为内置子系统 ops-site 新增独立的 Docker 镜像自动构建流水线,产出 `calciumion/ops-site` 多架构镜像。

**Architecture:** 新建独立 workflow `ops-site-docker.yml`,由 `ops-site-v*` tag 触发,复用主站双架构矩阵但去掉 cosign/SBOM;主站 `docker-build.yml` 追加 tag 排除防误触发;ops-site Dockerfile 加 ARG 注入版本。三处改动互相解耦,可独立评审。

**Tech Stack:** GitHub Actions、docker/build-push-action@v6、docker buildx imagetools、Docker Hub、Go ldflags。

参考设计文档:`docs/superpowers/specs/2026-07-09-ops-site-auto-build-design.md`

## Global Constraints

- 镜像仓库固定 `calciumion/ops-site`(Docker Hub,复用主站账号)。
- 复用现有 secrets `DOCKERHUB_USERNAME` / `DOCKERHUB_TOKEN`,不新增 secrets。
- 双架构:amd64 跑 `ubuntu-latest`,arm64 跑 `ubuntu-24.04-arm`(原生 runner,不用 QEMU)。
- 不含 cosign 签名、不含 SBOM/provenance。
- tag 前缀专属 `ops-site-v*`;版本号 = tag 剥 `ops-site-` 前缀。
- 受保护标识 `new-api` / `QuantumNous` 一律不得改动。
- 纯 CI 配置,无单元测试;验证靠静态校验 + 本地 buildx 冒烟 + 首次 tag 隔离验证。

## Task 顺序说明

Task 1(Dockerfile 版本注入)是镜像内容的基础,先做且可独立冒烟验证。Task 2(新 workflow)依赖 Task 1 的 `ARG VERSION`。Task 3(主站排除)独立于前两者,但必须与 Task 2 同批合入,否则打 ops-site tag 会误触发主站。

---

### Task 1: ops-site Dockerfile 注入构建版本

**Files:**
- Modify: `ops-site/Dockerfile:7`(新增 `ARG VERSION=dev`)
- Modify: `ops-site/Dockerfile:25`(go build 加 ldflags 注入)

**Interfaces:**
- Consumes: 无(最底层)
- Produces: Docker build 接受 `--build-arg VERSION=<ver>`,注入到 `main` 包的 `var version`。Task 2 的 build-push-action 依赖此 build-arg。

**背景:** `ops-site/cmd/ops-site/main.go:15` 声明 `var version = "dev"`,注释「version 由 ldflags 注入,默认 dev」。现有 Dockerfile:25 的 `go build -ldflags "-s -w"` 未注入,导致镜像内 `ops-site version` 恒为 dev。

- [ ] **Step 1: 加 ARG VERSION 声明**

在 `ops-site/Dockerfile` 第 7 行 `ARG TARGETARCH=amd64` 之后新增一行:

```dockerfile
ARG TARGETARCH=amd64
ARG VERSION=dev
```

- [ ] **Step 2: go build 注入版本**

将 `ops-site/Dockerfile:25` 改为:

```dockerfile
RUN go build -ldflags "-s -w -X 'main.version=${VERSION}'" -o ops-site ./cmd/ops-site
```

注意:`-X` 目标是 `main.version`(main 包的包级变量),不是 `main.Version`。大小写与包名必须与 `main.go:15` 一致。

- [ ] **Step 3: 本地冒烟构建(注入版本)**

Run:
```bash
docker buildx build --build-arg VERSION=v0.0.0-test \
  -f ops-site/Dockerfile -t ops-site:smoke --load ops-site/
```
Expected: 构建成功,输出 `ops-site:smoke` 镜像。

- [ ] **Step 4: 验证版本注入生效**

Run:
```bash
docker run --rm ops-site:smoke version
```
Expected: 输出 `ops-site v0.0.0-test`(证明 ldflags 生效,非 dev)。
注:入口是 `ENTRYPOINT ["/app/ops-site"]`,`version` 是 cobra 子命令(见 main.go:60 `fmt.Printf("ops-site %s\n", version)`)。

- [ ] **Step 5: 清理并提交**

```bash
docker rmi ops-site:smoke
git add ops-site/Dockerfile
git commit -m "build(ops-site): Dockerfile 注入构建版本号"
```

---

### Task 2: 新增 ops-site-docker.yml workflow

**Files:**
- Create: `.github/workflows/ops-site-docker.yml`

**Interfaces:**
- Consumes: Task 1 的 `--build-arg VERSION`;secrets `DOCKERHUB_USERNAME`/`DOCKERHUB_TOKEN`。
- Produces: 镜像 `calciumion/ops-site:<ver>`、`:latest`(双架构 manifest)。

- [ ] **Step 1: 创建 workflow 文件(完整内容)**

创建 `.github/workflows/ops-site-docker.yml`:

```yaml
name: Publish ops-site Docker image (Multi-arch)

on:
  push:
    tags:
      - 'ops-site-v*'
  workflow_dispatch:
    inputs:
      tag:
        description: 'Tag to build (e.g. ops-site-v1.2.0)'
        required: true
        type: string

jobs:
  build:
    name: Build & push (${{ matrix.arch }})
    strategy:
      fail-fast: false
      matrix:
        include:
          - arch: amd64
            platform: linux/amd64
            runner: ubuntu-latest
          - arch: arm64
            platform: linux/arm64
            runner: ubuntu-24.04-arm
    runs-on: ${{ matrix.runner }}
    outputs:
      version: ${{ steps.version.outputs.version }}
    permissions:
      packages: write
      contents: read
    steps:
      - name: Check out
        uses: actions/checkout@v4
        with:
          ref: ${{ github.event.inputs.tag || github.ref }}

      - name: Resolve version
        id: version
        run: |
          RAW="${{ github.event.inputs.tag }}"
          if [ -z "$RAW" ]; then RAW="${GITHUB_REF#refs/tags/}"; fi
          VERSION="${RAW#ops-site-}"
          echo "version=${VERSION}" >> $GITHUB_OUTPUT
          echo "Building ops-site ${VERSION} for ${{ matrix.arch }}"

      - name: Set up Docker Buildx
        uses: docker/setup-buildx-action@v3

      - name: Log in to Docker Hub
        uses: docker/login-action@v3
        with:
          username: ${{ secrets.DOCKERHUB_USERNAME }}
          password: ${{ secrets.DOCKERHUB_TOKEN }}

      - name: Build & push single-arch
        uses: docker/build-push-action@v6
        with:
          context: ./ops-site
          file: ./ops-site/Dockerfile
          platforms: ${{ matrix.platform }}
          push: true
          build-args: |
            VERSION=${{ steps.version.outputs.version }}
          tags: |
            calciumion/ops-site:${{ steps.version.outputs.version }}-${{ matrix.arch }}
            calciumion/ops-site:latest-${{ matrix.arch }}
          cache-from: type=gha
          cache-to: type=gha,mode=max
```

在同一文件末尾继续追加 manifest job:

```yaml
  manifest:
    name: Create multi-arch manifest
    needs: build
    runs-on: ubuntu-latest
    steps:
      - name: Log in to Docker Hub
        uses: docker/login-action@v3
        with:
          username: ${{ secrets.DOCKERHUB_USERNAME }}
          password: ${{ secrets.DOCKERHUB_TOKEN }}

      - name: Create & push manifest (version)
        run: |
          VERSION="${{ needs.build.outputs.version }}"
          docker buildx imagetools create \
            -t calciumion/ops-site:${VERSION} \
            calciumion/ops-site:${VERSION}-amd64 \
            calciumion/ops-site:${VERSION}-arm64

      - name: Create & push manifest (latest)
        run: |
          docker buildx imagetools create \
            -t calciumion/ops-site:latest \
            calciumion/ops-site:latest-amd64 \
            calciumion/ops-site:latest-arm64

      - name: Manifest summary
        run: |
          VERSION="${{ needs.build.outputs.version }}"
          echo "### ops-site Multi-arch Manifest" >> $GITHUB_STEP_SUMMARY
          echo '```' >> $GITHUB_STEP_SUMMARY
          docker buildx imagetools inspect calciumion/ops-site:${VERSION} >> $GITHUB_STEP_SUMMARY
          echo '```' >> $GITHUB_STEP_SUMMARY
```

说明:matrix job 的 `outputs.version` 在两个架构里值相同(同一 tag),`needs.build.outputs.version` 取其一即可,GitHub Actions 对 matrix output 取最后完成者,值一致无歧义。

- [ ] **Step 2: 静态校验 workflow 语法**

Run(actionlint 若已安装):
```bash
actionlint .github/workflows/ops-site-docker.yml
```
若无 actionlint,退化为 YAML 解析校验:
```bash
python3 -c "import yaml,sys; yaml.safe_load(open('.github/workflows/ops-site-docker.yml')); print('YAML OK')"
```
Expected: 无 error 输出 / 打印 `YAML OK`。

- [ ] **Step 3: 人工核对触发 glob**

确认 `on.push.tags` 仅含 `ops-site-v*`,不含 `v*` 或 `*`。确认 context/file 指向 `./ops-site`。

- [ ] **Step 4: 提交**

```bash
git add .github/workflows/ops-site-docker.yml
git commit -m "ci(ops-site): 新增 ops-site 镜像多架构构建 workflow"
```

---

### Task 3: 主站 workflow 排除 ops-site tag

**Files:**
- Modify: `.github/workflows/docker-build.yml:4-7`(tag 触发列表)

**Interfaces:**
- Consumes: 无
- Produces: 主站 workflow 不再被 `ops-site-v*` tag 触发。

**背景:** 主站现为 `tags: ['*', '!nightly*']`,`'*'` glob 会吞掉 `ops-site-v*`,导致打 ops-site tag 时主站镜像被无谓重建。

- [ ] **Step 1: 追加排除规则**

将 `.github/workflows/docker-build.yml` 的:

```yaml
on:
  push:
    tags:
      - '*'
      - '!nightly*'
```

改为:

```yaml
on:
  push:
    tags:
      - '*'
      - '!nightly*'
      - '!ops-site-v*'
```

- [ ] **Step 2: 静态校验**

Run:
```bash
python3 -c "import yaml; yaml.safe_load(open('.github/workflows/docker-build.yml')); print('YAML OK')"
```
Expected: `YAML OK`。

- [ ] **Step 3: 提交**

```bash
git add .github/workflows/docker-build.yml
git commit -m "ci: 主站镜像构建排除 ops-site-v* tag 防误触发"
```

---

### Task 4: 首次真实发布 tag 隔离验证

**Files:** 无代码改动(验证任务)

**Interfaces:**
- Consumes: Task 1/2/3 全部合入 main 后执行。
- Produces: 确认双 workflow 触发隔离正确。

**前置:** Task 1-3 的 commit 已 push 到默认分支(workflow 文件必须在默认分支上才会被 tag 触发)。

- [ ] **Step 1: 打预发布测试 tag**

```bash
git tag ops-site-v0.0.0-rc.test
git push origin ops-site-v0.0.0-rc.test
```

- [ ] **Step 2: 验证 ops-site workflow 触发**

在 GitHub Actions 页面确认:`Publish ops-site Docker image` workflow 运行,build(amd64/arm64)+ manifest 全绿。
Expected: 产出 `calciumion/ops-site:v0.0.0-rc.test` 与 `:latest`。

- [ ] **Step 3: 验证主站 workflow 未触发(核心断言)**

在 Actions 页面确认:`Publish Docker image (Multi-arch)`(主站)**没有**因该 tag 运行。
Expected: 主站 workflow 无本 tag 触发的运行记录。这是 Task 3 排除规则生效的直接证据。

- [ ] **Step 4: 清理测试 tag 与镜像**

```bash
git push origin :refs/tags/ops-site-v0.0.0-rc.test
git tag -d ops-site-v0.0.0-rc.test
```
Docker Hub 上的 `v0.0.0-rc.test` 测试 tag 可在仓库设置中手动删除(GUI 操作:登录 Docker Hub → calciumion/ops-site → Tags → 删除该 tag;无 CLI 等价删除,需手动)。

---

## 自审结论

**Spec 覆盖:** spec §4 三处改动 → Task 1(Dockerfile)/Task 2(新 workflow)/Task 3(主站排除)全覆盖;spec §7 三层验证 → Task 1 Step3-4(本地冒烟)、Task 2 Step2-3(静态校验)、Task 4(tag 隔离验证)全覆盖。无遗漏。

**占位符扫描:** 无 TBD/TODO;所有 workflow/Dockerfile 内容为完整可用文本。唯一非代码操作(Docker Hub 删测试 tag)已按 GUI 步骤显式标注。

**类型/命名一致性:** `main.version`(Task 1)与 ldflags `-X 'main.version='`、`calciumion/ops-site` 镜像名、`ops-site-v*` 前缀、`steps.version.outputs.version` / `needs.build.outputs.version` 在各 Task 间一致。

**锁行为不锁实现:** workflow/Dockerfile 是声明式配置制品本身(非可替换实现),需写死;验证断言(主站不触发、版本非 dev)锁的是行为。


---

## 方案修正记录(2026-07-09,执行中发现)

**原方案作废**:本 plan 与对应 spec 原设计基于 GitHub Actions(`.github/workflows/ops-site-docker.yml` + Docker Hub `calciumion/ops-site`)。执行中确认本仓库实际发布平台为 **CNB(`.cnb.yml`)**,GitHub Actions 不使用。

**已撤销**:误建的 `ops-site-docker.yml` 及主站 `docker-build.yml` 的 tag 排除(commit e1391d76c)。
**保留**:`ops-site/Dockerfile` 的 `ARG VERSION` + ldflags 注入 `main.version`(CNB 方案复用)。

**最终方案(CNB)**:在 `.cnb.yml` 新增 `ops-site-*` 顶层 tag_push 块(commit 868c531da):
- 路由:`ops-site-*` glob 明确匹配,与主站 `$` 兜底天然互斥(CNB 语义:`$` 只匹配未被明确指定的 tag),主站块零改动。
- 镜像:非同名制品 `${CNB_DOCKER_REGISTRY}/${CNB_REPO_SLUG_LOWERCASE}/ops-site`。
- 双架构:`services.docker.options.rootlessBuildkitd.enabled` + `docker buildx build --platform linux/amd64,linux/arm64 --push`。
- 版本:`${CNB_BRANCH#ops-site-}` 剥前缀 → `--build-arg VERSION` → `main.version`。
- 上下文:`-f ops-site/Dockerfile ops-site/`。

**待真实触发验证项**:①rootlessBuildkitd 是否自动支持 buildx 多架构(官方示例未显式 `buildx create`,与本配置一致);②`CNB_BRANCH` 在 tag_push 下 = tag 全名;③CNB 是否有 arm64 构建能力。
