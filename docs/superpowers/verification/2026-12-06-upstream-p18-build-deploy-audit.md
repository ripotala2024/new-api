# P18 构建、依赖与部署差异处置

审计起点为集成分支 `db423373bea6f6a545244c088a21dff3a6f2d6db`。对照历史等价基线 `640e3313ee9393ef37eea7d484a0c2408f56bee6` 到固定主干 `536e4a615bbadcc23035f46c43b306b4a81fd45a` 的增量，并对照当前主干 `f95abcb3743dcf13b6eb5cfa65e44a5a140b1448` 和集成源码判断保留方式。

| 历史差异路径 | 处置与证据 |
| --- | --- |
| `.env.example` | 保留私有历史错误日志的开关、401/403 记录说明和诊断说明。上游增加的可信代理、登录与刷新 Cookie、SQL 慢查询、64 位校验、异步轮询超时和流式参数均并存。独立验收明确保留 64 位校验。 |
| `.gitignore` | 保留 `/tmp/` 和 `/scripts/debug/.env`，继续屏蔽上游开发凭据 `/.env.local`。三个路径均以 `git check-ignore` 核验。 |
| `go.mod` | 私有新增的 XLSX、OSS、协程池依赖保留直接声明，实际引用在 `service/bill_export_summary.go`、`cmd/trace-uploader/object_store.go` 和 `common/trace_writer.go`。集成分支保留上游依赖图及当前 Go 版本，维持 RelayKit、TokenKit 的相对路径模块替换。 |
| `go.sum` | 历史新增的六组 XLSX 及依赖模块校验和完整保留。其余差异由集成分支的依赖图演进产生，最终候选仍用只读模式运行构建与测试。 |
| `.github/workflows/analytics-mirror.yml` | 保留原有 PG/Redis、镜像、浏览器用例和新主干加入的隔离清理验证。集成额外用真实 PG/Redis 验证 scoped PAT receipt。 |
| `.github/workflows/ops-analytics-embed.yml` | 保留 shell server 用例，并覆盖 shell upstream、tokenaggr、channel 测试包。 |
| `docs/superpowers/specs/2026-10-19-cctest-probe-portal-design.md.local-draft.bak` | 继续采用仓库内同名正式设计文件。备份设计仅有一条 SQLite 驱动选择文字与正式文件不同，运行工程不引用该备份。 |

另修复根 Docker 构建上下文会接收 `.env.local` 的问题。`dev.sh init-env` 生成的 PG/Redis 凭据及子目录的本地 dotenv 现在由 `.dockerignore` 排除，仍可传入版本化的示例文件。根 Dockerfile 的 `COPY . .` 因此只接收过滤后的上下文。

本地执行 `python3 analytics-site/deploy/package-k3s.py --check` 通过，`python3 analytics-site/deploy/k3s/test-install.py` 的 32 个用例通过。候选镜像、工作流、实际 K3s 和数据库的验收结果以各自证据为准。部署步骤、配置差异、版本核验及备份恢复见 [独立环境验收](2026-12-06-upstream-independent-acceptance.md)。
