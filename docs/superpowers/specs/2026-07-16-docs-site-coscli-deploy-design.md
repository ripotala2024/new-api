# docs-site 多站产物 coscli 部署脚本 — 设计

日期：2026-07-16
状态：已批准（待写实施计划）

## 目标

写一个部署脚本，把 docs-site 多站构建产物用 `coscli` 整站同步到对应腾讯云 COS bucket。要求 `index.html` 位于 bucket 根目录（不带外层站点目录名）。

站点 → bucket 映射（appid 1362340643，region ap-beijing，均已在 coscli 配置内）：

| 站点 id | 目标 bucket |
|---------|-------------|
| `lingmiao` | `cos://lingmiao-docs-1362340643/` |
| `zyapi` | `cos://zyapi-docs-1362340643/` |

## 背景 / 现状

- 多站构建产物已由 `scripts/build-sites.ts`（`bun run build:sites`）生成到 `docs-site/dist-sites/<site>/`。
- 各站产物顶层即整站：`index.html`、`assets/`、`api/`、`guide/` 等直接位于 `dist-sites/<site>/` 下，`index.html` 在目录顶层。
- 因此“把目录内容传到 bucket 根”只需同步 `dist-sites/<site>/`（结尾带 `/`），不含外层 `<site>/` 名。
- `coscli v1.0.8` 已安装于 `/usr/local/bin/coscli`，bucket 凭证由用户自行配置好，脚本直接用命令行。

## 方案选择

采用方案 A：新建独立 bash 脚本 `docs-site/deploy.sh`，与现有 `docs-site/build.sh` 同目录同风格。

放弃方案 B（并入 bun/TS 脚本）：需求是纯上传编排，bash 最直接；站点仅 2 个，映射写死清晰，无需引入 TS 复杂度。

## 详细设计

### 脚本形态与映射

- 新建 `docs-site/deploy.sh`，可执行，`set -euo pipefail`。
- 站点→bucket 映射写死在脚本顶部（关联数组）。
- 参数：
  - `./deploy.sh` 无参 → 两站都部署（lingmiao、zyapi）。
  - `./deploy.sh lingmiao` / `./deploy.sh zyapi` → 单站部署。
  - 非法站名 → 中文报错 + `exit 1`。

### 每站执行流程（多站时串行逐站）

1. 校验 `coscli` 命令存在，否则报错退出。
2. `bun run build:sites <site>`：先构建，保证产物最新。
3. 校验 `dist-sites/<site>/index.html` 存在，否则报错（构建异常兜底）。
4. 打印高风险提示：`即将镜像同步到 <bucket>（含删除多余文件）`。
5. 上传：`coscli sync dist-sites/<site>/ cos://<bucket>/ --delete -r`
   - 结尾 `/`：同步目录内容，`index.html` 落到 bucket 根，不含外层 `<site>/`。
   - `--delete`：镜像同步，清掉 bucket 里本地已不存在的旧文件（避免历史 hash 资源残留）。
6. 每站完成打印一行成功日志；任一步失败即 `exit 1`，不继续下一站。

### 错误处理 / 幂等 / 验证

- `set -euo pipefail`：任一命令失败立即中止，避免半成品状态。
- 失败场景明确中文报错：coscli 缺失 / 站名非法 / 构建产物缺 `index.html`。
- 幂等：重复执行结果一致（sync 比对 + `--delete` 保证 bucket 恒等于最新产物）。
- CDN：不刷新（由用户或其他流程处理）。
- 验证（人工，脚本为纯运维壳脚本，无自动化测试）：
  - 跑 `./deploy.sh zyapi`；
  - `coscli ls cos://zyapi-docs-1362340643/ | grep index.html` 确认根目录含 index.html。

## 非目标（YAGNI）

- 不做 CDN 缓存刷新。
- 不做 coscli bucket 配置写入（凭证/ bucket 由用户预先配好）。
- 不做部署前的 git 状态检查、tar 打包上传等额外流程。
- 不为壳脚本写自动化测试。
