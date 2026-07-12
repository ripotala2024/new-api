## Why

当前 benchmark 的模型通道来自内嵌的 `assets/config.yaml`(`defaults` + `models` 段),runner 启动时经 `config.LoadBytes` 一次性解析进内存 `r.cfg.Models`,APIKey 统一注入单一 `OPS_BENCH_SK`。增删改模型必须改 yaml 并重新构建/重启,运维无法在平台内动态管理压测通道。本变更把模型通道迁入数据库,提供完整 CRUD,使模型可在运管平台内实时增删改。

## ⚠️ 安全破例声明(必读,需专项审批)

用户在知情前提下要求**每个模型通道拥有独立的 relay 调用凭证(SK)并持久化入库**。这直接触碰 ops-site 安全铁律:

- **铁律8「凭证零持久化」**:明确禁止入库任何 SK / token / url 等凭证。
- **铁律7「SK 最小权限」例外条款**:benchmark 的 relay SK 应为单一 `OPS_BENCH_SK`,*"绝不入 stations.yaml、不复用 station SK"*。

将 relay SK 入库会:(1) 违反铁律8;(2) 把 relay(真实计费调用)权限的凭证从单一 env 变量扩散为库内 N 条记录,放大攻击面——relay 凭证泄露等于真金白银损失;(3) 引入密钥生命周期管理复杂度。

**本变更据用户明确决定推进,作为对铁律8的知情破例,MUST 满足以下缓解条件,并需用户/团队专项批准后方可实现:**

- SK **绝不明文入库**。复用 ops-site 既有 `internal/shell/stationstore/crypto.go` 的 AES-256-GCM 设施(`OPS_SECRET_KEY` 经 SHA-256 派生密钥 + 随机 nonce + GCM 认证),密文与 nonce 分列存储。**不自研加密**。
- SK 明文**永不回显**:CRUD 读取/列表接口一律不返回 SK 明文或密文,仅返回"是否已配置"标志;仅在压测执行时于后端内存解密使用。
- `OPS_SECRET_KEY` 缺失或 <32 字节时,涉及 SK 的写入/解密降级为不可用(与 station feature 一致),不静默降级为明文。
- 用户已定:每模型**强制**配置独立 SK(不提供回退共用 `OPS_BENCH_SK` 的选项);每条模型记录都持有各自的加密 SK。`OPS_BENCH_SK` 的角色收敛为仅供 yaml→db 首次种子导入时给种子模型赋初始 SK(若种子需要)。

## What Changes

- 新增 benchmark 模型通道本地表(经 `Feature.Migrations()` + `Deps.LocalDB(NS)`,与既有 `bench_runs`/`bench_requests` 同库命名空间):存模型参数(name/base_url/workers/qps/stream/prompt_target_tokens/max_tokens/temperature/categories 等非敏感字段)+ **强制**加密 SK 列(密文 + nonce,非空)。多主站寻址仅靠每模型自存的 `base_url`(不引用 stations)。
- 新增模型通道 CRUD API(列表/新增/更新/删除),SK 写入走 AES-GCM 加密、读取不回显明文。
- runner 改为从 db 加载模型通道(替代 `LoadBytes` 读 embed yaml);db 为空时以内嵌 yaml 作为首次种子导入(一次性迁移),之后以 db 为准。
- 运管平台新增模型通道管理界面(增删改,遵循平台外壳与设计系统、`OpsUI` 弹窗、表单模态防误触铁律12)。
- **BREAKING**(内部):模型来源从 yaml 变为 db;`config.LoadBytes` 的 yaml→内存路径不再是运行期唯一来源。既有 `assets/config.yaml` 降级为首次种子/默认模板。

## Capabilities

### New Capabilities
- `benchmark-model-registry`: 定义 benchmark 模型通道的持久化管理契约——db 表结构与命名空间、模型参数 CRUD、relay SK 的加密存储与不回显、runner 从 db 加载模型、yaml→db 首次迁移,以及凭证安全边界(加密、降级、回退共用 SK)。

### Modified Capabilities
<!-- restyle-benchmark-embed 的 benchmark-console-ui 尚未归档进 specs/,此处不做 delta;两变更的调档持久化衔接在 design.md 说明 -->

## Impact

- 后端:
  - 新增 `internal/feature/benchmark/internal/store` 的模型表 DDL 与 CRUD 方法(或新建 modelstore),复用 store 现有 `*sql.DB`。
  - 复用 `stationstore/crypto.go` 的 AES-GCM(可能需将 `skCipher` 提取为可跨包复用的内部工具,或在 benchmark 内以相同方式实现——优先复用,避免重复实现加密)。
  - `runner.go`:`newRunner` 装配改为从 db 读模型;新增种子导入逻辑(db 空时导入 embed yaml)。
  - `handler.go` / `feature.go`:新增模型 CRUD 路由与 handler。
  - `config.go`:`Model`/`Defaults` 结构可复用;yaml 加载路径保留用于种子导入。
- 前端:benchmark 功能页新增「模型通道管理」区/页(与 [[restyle-benchmark-embed]] 的 UI 重构协调,避免冲突)。
- 安全:引入加密 SK 存储(见破例声明);依赖 `OPS_SECRET_KEY`。
- 关联变更:[[restyle-benchmark-embed]] 的「单模型调档(PATCH workers/qps)」在模型 db 化后应改为**持久化写库**而非仅改内存 cfg——两变更需协调落地顺序(建议 restyle 先合,本变更再将调档改为写库)。
