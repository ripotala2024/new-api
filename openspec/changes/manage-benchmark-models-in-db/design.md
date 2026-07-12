## Context

benchmark 模型通道现状:`internal/feature/benchmark/assets/config.yaml` 内嵌 `defaults` + `models`,`runner.newRunner` 经 `config.LoadBytes(raw, OPS_BENCH_SK)` 一次性解析进内存 `r.cfg.Models`,每个 model 的 `APIKey` 统一被赋成 `OPS_BENCH_SK`。持久层 `store.Store`(`bench_runs`/`bench_requests` 两表,经 `Deps.LocalDB(NS)` 的 SQLite)已存在。加密设施:`internal/shell/stationstore/crypto.go` 提供 AES-256-GCM(`OPS_SECRET_KEY`→SHA-256→32B 密钥,随机 nonce,GCM 认证),station feature 已在生产用它加密存 SK。

用户要求:模型通道迁入 db、完整 CRUD、**每模型强制独立 SK 加密入库**、多主站仅靠每模型自存 `base_url`。

**这是对铁律8「凭证零持久化」的知情破例**,已在 proposal「安全破例声明」记录,需专项审批。本 design 在该前提下给出最小风险实现。

## Goals / Non-Goals

**Goals:**
- 模型通道参数 + 加密 SK 持久化到 benchmark 命名空间 SQLite,支持增删改查。
- runner 从 db 加载模型(替代运行期读 yaml);db 空时以内嵌 yaml 首次种子导入。
- SK 全程加密(复用 stationstore AES-GCM)、列表/详情永不回显 SK,仅压测执行时后端内存解密。
- 管理界面遵循平台外壳、设计系统、`OpsUI`、表单模态防误触(铁律11/12)。

**Non-Goals:**
- 不引入每模型 SK 之外的凭证类型;不引用 stations 寻址(仅存 base_url)。
- 不自研加密算法/密钥管理(复用现有 AES-GCM + OPS_SECRET_KEY)。
- 不改 `bench_runs`/`bench_requests` 表与压测执行、聚合、recorder 逻辑。
- 不做 SK 轮转/审计日志的完整体系(仅保证加密存储与不回显;轮转留待后续)。

## Decisions

### 决策 1:模型表落 benchmark 命名空间(与 bench_runs 同库)

新增 `bench_models` 表,经 `Feature.Migrations()` 追加 DDL,与 `bench_runs`/`bench_requests` 共用 `Deps.LocalDB("benchmark")` 的同一 SQLite(铁律4:功能独立库、不跨功能共库)。字段:

```
bench_models(
  id INTEGER PK AUTOINCREMENT,
  name TEXT NOT NULL UNIQUE,
  base_url TEXT NOT NULL,
  workers INTEGER NOT NULL DEFAULT 1,
  qps REAL NOT NULL DEFAULT 0,
  stream INTEGER NOT NULL DEFAULT 0,
  prompt_target_tokens INTEGER NOT NULL,
  max_tokens INTEGER NOT NULL,
  temperature REAL NOT NULL DEFAULT 0,
  categories TEXT NOT NULL,          -- JSON 数组字符串
  sk_ciphertext BLOB NOT NULL,       -- AES-GCM 密文(强制非空)
  sk_nonce BLOB NOT NULL,            -- 随机 nonce
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
)
```

**理由**:模型是 benchmark 私有状态,归其命名空间;categories 用 JSON 字符串存(SQLite 无数组类型),与 config.Model 的 []string 互转。

### 决策 2:复用 stationstore AES-GCM,提取为可复用内部工具

SK 加解密复用 `stationstore/crypto.go` 的 `skCipher`(seal/open)。当前 `skCipher`/`newCipher` 是 stationstore 包私有(小写)。方案:将该 cipher 提取到一个可跨 feature 复用的内部包(如 `internal/shell/crypto` 或 `internal/shell/secretbox`),stationstore 与 benchmark 都依赖它;**避免在 benchmark 内重复实现加密**(重复实现加密是安全反模式)。若提取成本过高,退而在 benchmark 内以完全相同的方式调用(同算法、同密钥派生),但优先提取共用。

**理由**:一处加密实现、一处审查面;OPS_SECRET_KEY 派生一致,station 与 benchmark 的密文体系统一。

### 决策 3:SK 强制、不回显、仅执行时解密

- 写入(新增/更新):请求带 SK 明文 → 后端 `seal` → 存 ciphertext+nonce。SK 为空时新增拒绝(强制),更新时留空表示"不改 SK"。
- 读取(列表/详情):**永不返回 SK 明文或密文**,仅返回 `has_sk: true` 之类标志。
- 压测执行:runner 加载模型时 `open` 解密到内存 `client.Client` 的 APIKey,不落日志、不回传前端。
- `OPS_SECRET_KEY` 缺失/<32B:模型写入与解密降级为不可用(handler 返回 503,与 station feature 一致),不 fallback 明文。

**理由**:满足破例的硬缓解条件,把 relay 凭证暴露面压到最小。

### 决策 4:runner 从 db 加载 + yaml 首次种子导入

`newRunner` 装配流程改为:确保 `bench_models` 表存在 → 若表空,读内嵌 `assets/config.yaml`,对每个种子 model 用 `OPS_BENCH_SK` 作为初始 SK 加密后插入(一次性迁移)→ 从 db 读全部模型构建 `r.cfg.Models` 与 `r.clients`。db 非空则直接读 db,忽略 yaml。

CRUD 变更后需让 runner 感知:新增/删除/改模型触发 runner 重建对应 client 与 cfg 条目(运行中的 group 按需 Stop→Start,与 [[restyle-benchmark-embed]] 调档一致)。runner 需加锁保护 `cfg.Models`/`clients` 的并发读写。

**理由**:平滑迁移(现有 yaml 模型不丢),之后 db 为单一来源;yaml 降级为默认模板。

### 决策 5:与 restyle-benchmark-embed 的调档衔接

restyle 变更把「单模型调档(PATCH workers/qps)」改内存 cfg。模型 db 化后,调档 MUST 改为**写库**(update bench_models 的 workers/qps)再按运行态重启 group。落地顺序建议:restyle 先合(调档写内存),本变更再把调档改为写库并纳入 CRUD 的 update 路径,避免两个变更同时改 handler 冲突。

## Risks / Trade-offs

- [破铁律8:relay SK 入库,凭证暴露面从单一 env 扩散为库内 N 条] → 强制 AES-GCM 加密、永不回显、仅执行时内存解密、OPS_SECRET_KEY 缺失即降级;proposal 显式标注需专项审批。仍属残余风险,由用户知情承担。
- [OPS_SECRET_KEY 轮转会使已存密文无法解密] → 本变更不做轮转体系;文档注明轮转需配套重加密迁移(留待后续),运维勿随意改 OPS_SECRET_KEY。
- [db 与运行中 group 状态不一致:改/删模型时该模型正在压测] → runner 加锁 + 改删触发 Stop→(按需)Start,与调档同一编排路径。
- [种子导入并发/重复:多实例同时首次启动可能重复导入] → 用 name UNIQUE 约束 + INSERT OR IGNORE,导入幂等。
- [提取共用 crypto 包影响 stationstore 现有测试] → 提取时保持 stationstore 对外行为不变,跑其既有测试回归。

## Open Questions

- 共用加密包的落点与命名(`internal/shell/crypto` vs `secretbox`)及是否值得为此重构 stationstore——实现首步评估提取成本后定。
- 种子导入时 categories/defaults 合并:是否在导入时就把 defaults 合并进每条模型(去 defaults 概念),还是 db 也保留 defaults 层——倾向导入时合并展开,db 每条模型自包含全字段,弃 defaults 层以简化 CRUD。
